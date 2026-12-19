package gateway

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/agilegeeks/pias-simulator/internal/auth"
	"github.com/agilegeeks/pias-simulator/internal/civil"
	"github.com/agilegeeks/pias-simulator/internal/config"
	"github.com/agilegeeks/pias-simulator/internal/contracts"
	"github.com/agilegeeks/pias-simulator/internal/faults"
	"github.com/agilegeeks/pias-simulator/internal/profile"
	"github.com/agilegeeks/pias-simulator/internal/refdata"
	"github.com/agilegeeks/pias-simulator/internal/reports"
	"github.com/agilegeeks/pias-simulator/internal/siui"
	"github.com/agilegeeks/pias-simulator/internal/soap"
	"github.com/agilegeeks/pias-simulator/internal/store"
)

var (
	pidRe = regexp.MustCompile(`^[0-9]{13}$`)
	cidRe = regexp.MustCompile(`^[0-9]{20}$`)
)

func internalFault(c *callCtx, err error) *soap.Fault {
	c.g.Log.Error("eroare interna", "trace_id", c.trace, "operation", c.op.Name, "err", err.Error())
	f := soap.ServerFault("SIM_INTERNAL", "eroare interna neasteptata")
	f.Class = "internal"
	f.Detail = err.Error()
	return f
}

// d02 implements the documented "no result" state per profile (spec 3, D02).
func (g *Gateway) d02(c *callCtx) (soap.Result, *soap.Fault) {
	c.rec.outcome = "business"
	if g.Cfg.Profile == config.ProfileStrict {
		f := soap.ClientFault("SIM_D02_UNREPRESENTABLE", "stare nereprezentabila in schema WSDL (profil schema-strict, D02)")
		f.Class = "profile_strict"
		return soap.Result{}, f
	}
	c.rec.detail = "D02: raspuns fara elemente Return (profil local-v1)"
	return soap.Result{Empty: true}, nil
}

func (g *Gateway) execute(c *callCtx) (soap.Result, *soap.Fault) {
	switch c.op.Name {
	case "getInsured", "getInsuredByCID":
		return g.opInsured(c)
	case "getCatalogues":
		return g.opCatalogues(c)
	case "getProviderInfo", "getProviderInfoForPhysician":
		return g.opProviderInfo(c)
	case "validateEnlisted", "validateReport":
		return g.opValidate(c)
	case "sendReport":
		return g.opSendReport(c)
	case "getReportFeedback":
		return g.opReportFeedback(c)
	case "generatePrescriptionSeries", "getPrescriptionSeriesInfo":
		return g.opSeries(c)
	case "validatePrescription":
		return g.opValidatePrescription(c)
	case "processPrescribedPrescription":
		return g.opProcessPrescription(c)
	case "getPrescribedPrescription", "cancelPrescribedPrescription":
		return g.opRxByRef(c)
	case "getStatusForPrescriptions":
		return g.opRxStatus(c)
	}
	return soap.Result{}, soap.ClientFault("SIM_UNSUPPORTED_OPERATION", "operatie nesuportata")
}

func (g *Gateway) parseDT(v string) (time.Time, *soap.Fault) {
	t, err := civil.ParseDateTime(v, g.Cfg.Location)
	if err != nil {
		return time.Time{}, soap.ClientFault("SIM_BAD_PARAMS", "valoare xs:dateTime invalida: "+err.Error())
	}
	return t, nil
}

// ---------------------------------------------------------------- MF01 / MF02

func (g *Gateway) opInsured(c *callCtx) (soap.Result, *soap.Fault) {
	t, f := g.parseDT(c.params["requestDate"])
	if f != nil {
		return soap.Result{}, f
	}
	date := t.In(g.Cfg.Location).Format("2006-01-02")
	var pid, cid string
	if c.op.Name == "getInsured" {
		pid = c.params["pid"]
		if !pidRe.MatchString(pid) {
			return soap.Result{}, soap.ClientFault("SIM_INVALID_IDENTIFIER", "pid cu format invalid")
		}
	} else {
		cid = c.params["cid"]
		if !cidRe.MatchString(cid) {
			return soap.Result{}, soap.ClientFault("SIM_INVALID_IDENTIFIER", "cid cu format invalid")
		}
	}
	ver, err := g.St.DataVersion(c.ctx, c.sess.GenID)
	if err != nil {
		return soap.Result{}, internalFault(c, err)
	}
	snap, err := refdata.Load(c.ctx, g.St.Pool, c.sess.GenID, ver, 0)
	if err != nil {
		return soap.Result{}, internalFault(c, err)
	}
	var p *refdata.Person
	if pid != "" {
		p = snap.PersonByPID(pid)
	} else {
		p = snap.PersonByCID(cid)
	}
	var force *int
	if ap := c.applyFault(faults.PhaseBeforeResponse, ""); ap != nil {
		switch ap.Effect.Type {
		case "insured_state_error":
			v := -1
			force = &v
			c.rec.detail = "D08: stare -1 injectata (" + ap.RuleID + "); detaliile ramin in jurnalul administrativ, nu in XML"
			c.rec.outcome = "business"
		case "soap_fault":
			return soap.Result{}, soap.ServerFault("SIM_INJECTED_FAULT", "defect simulat")
		case "truncated_xml":
			return soap.Result{Str: "<insuredResponse", Mutated: true}, nil
		}
	}
	out := siui.InsuredXML(p, pid, cid, date, force)
	schema, err := g.Reg.Schema(contracts.Key{Service: "SiuiInsuredWS", Operation: c.op.Name, Direction: "response"})
	if err != nil {
		return soap.Result{}, internalFault(c, err)
	}
	if err := schema.Validate(out); err != nil {
		f := internalFault(c, err)
		f.Schema = schema.Name
		return soap.Result{}, f
	}
	return soap.Result{Str: string(out)}, nil
}

// ---------------------------------------------------------------- artifacts and grants

func (g *Gateway) newGrant(ctx context.Context, tx pgx.Tx, sess *auth.Session, artifact uuid.UUID, kind string, expires *time.Time, catVer *int, simNow time.Time) (string, error) {
	token, digest := auth.NewToken()
	_, err := tx.Exec(ctx, `INSERT INTO download_grants (token_digest,generation_id,provider_id,artifact_id,kind,expires_sim,catalogue_version,created_sim) VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`,
		digest, sess.GenID, sess.ProviderID, artifact, kind, expires, catVer, simNow)
	if err != nil {
		return "", err
	}
	return strings.TrimRight(g.Cfg.PublicURL, "/") + "/downloads/" + token, nil
}

func (g *Gateway) quotaOK(ctx context.Context, tx pgx.Tx, gen int64) (bool, error) {
	var used int64
	if err := tx.QueryRow(ctx, `SELECT COALESCE(sum(size_bytes),0) FROM artifacts WHERE generation_id=$1`, gen).Scan(&used); err != nil {
		return false, err
	}
	return used < g.Cfg.Limits.ArtifactQuotaBytes, nil
}

// ---------------------------------------------------------------- MF03

func (g *Gateway) opCatalogues(c *callCtx) (soap.Result, *soap.Fault) {
	pf := profile.ByCataloguePartner(c.params["partnerCategory"])
	if pf == nil {
		return soap.Result{}, rfault(reports.CodeUnsupported, "SIM_UNSUPPORTED_PARTNER_CATEGORY", profile.Hint("getCatalogues", c.params["partnerCategory"]))
	}
	if f := g.requireCategory(c, pf); f != nil {
		return soap.Result{}, f
	}
	start, f := g.parseDT(c.params["start"])
	if f != nil {
		return soap.Result{}, f
	}
	meta, err := siui.LatestPublished(c.ctx, g.St.Pool, c.sess.GenID, pf.CatalogueStore, c.simNow)
	if err != nil {
		return soap.Result{}, internalFault(c, err)
	}
	if meta == nil || !meta.IssueDate.After(start) {
		return g.d02(c)
	}
	var url string
	var size int
	var fault *soap.Fault
	err = g.St.WithTx(c.ctx, func(tx pgx.Tx) error {
		fault = nil
		if err := store.RequireActive(c.ctx, tx, c.sess.GenID); err != nil {
			return err
		}
		var artID uuid.UUID
		err := tx.QueryRow(c.ctx, `SELECT id, size_bytes FROM artifacts WHERE generation_id=$1 AND kind='catalogue' AND (meta->>'version')::int=$2 ORDER BY created_real LIMIT 1`, c.sess.GenID, meta.ID).Scan(&artID, &size)
		if errors.Is(err, pgx.ErrNoRows) {
			if ok, err := g.quotaOK(c.ctx, tx, c.sess.GenID); err != nil {
				return err
			} else if !ok {
				fault = rfault(reports.CodeQuota, "SIM_QUOTA_EXCEEDED", "cota de stocare a instantei a fost depasita")
				return nil
			}
			xmlDoc, err := siui.NomenclaturesFor(c.ctx, tx, pf, c.sess.GenID, meta, g.Cfg.Location)
			if err != nil {
				return err
			}
			schema, err := g.Reg.Schema(contracts.Key{Service: "SiuiWS", Operation: "getCatalogues", ReportType: pf.CataloguePartner, Direction: "response"})
			if err != nil {
				return err
			}
			if err := schema.Validate(xmlDoc); err != nil {
				c.rec.schema = schema.Name
				return fmt.Errorf("catalog propriu invalid: %w", err)
			}
			zipBytes, err := reports.BuildZip(fmt.Sprintf("%s_%s.xml", pf.NomenclatureMember, meta.IssueDate.In(g.Cfg.Location).Format("20060102")), xmlDoc)
			if err != nil {
				return err
			}
			artID = uuid.New()
			size = len(zipBytes)
			h := sha256.Sum256(zipBytes)
			if _, err := tx.Exec(c.ctx, `INSERT INTO artifacts (id,generation_id,provider_id,kind,sha256,size_bytes,content,created_sim,meta) VALUES ($1,$2,NULL,'catalogue',$3,$4,$5,$6,$7)`,
				artID, c.sess.GenID, h[:], size, zipBytes, c.simNow, map[string]any{"version": meta.ID}); err != nil {
				return err
			}
		} else if err != nil {
			return err
		}
		ver := meta.ID
		u, err := g.newGrant(c.ctx, tx, c.sess, artID, "catalogue", nil, &ver, c.simNow)
		url = u
		return err
	})
	if err != nil {
		return soap.Result{}, g.mapTxErr(c, err)
	}
	if fault != nil {
		return soap.Result{}, fault
	}
	return soap.Result{Strs: []string{url, strconv.Itoa(size)}}, nil
}

// requireCategory refuses a profile for a provider that holds no contract of its category
// (access is per profile: an MF contract gives no right on CLIN or RECA).
func (g *Gateway) requireCategory(c *callCtx, pf *profile.Profile) *soap.Fault {
	var n int
	if err := g.St.Pool.QueryRow(c.ctx, `SELECT count(*) FROM contracts WHERE generation_id=$1 AND provider_id=$2 AND category=$3`, c.sess.GenID, c.sess.ProviderID, pf.ContractCategory).Scan(&n); err != nil {
		return internalFault(c, err)
	}
	if n == 0 {
		_ = g.auditDenied(c, "category")
		f := rfault(reports.CodeNoContract, "SIM_NO_CONTRACT_FOR_CATEGORY", "furnizorul nu are contract "+pf.ContractCategory+": fara drepturi pe acest profil")
		f.Class = "access"
		return f
	}
	return nil
}

func rfault(code int, local, msg string) *soap.Fault {
	return &soap.Fault{HTTP: 500, Code: "Client", Message: msg, Local: local, Class: "soap_client", Raportari: &soap.Raportari{ErrorCode: code, Message: local + ": " + msg}}
}

func (g *Gateway) mapTxErr(c *callCtx, err error) *soap.Fault {
	if errors.Is(err, store.ErrGenerationChanged) {
		return soap.ClientFault("SIM_GENERATION_CHANGED", "setul de date a fost resetat; reautentifica-te")
	}
	return internalFault(c, err)
}

// ---------------------------------------------------------------- MF04 / MF05

func (g *Gateway) opProviderInfo(c *callCtx) (soap.Result, *soap.Fault) {
	pf := profile.ByProviderPartner(c.params["partnerCategory"])
	if pf == nil {
		return soap.Result{}, rfault(reports.CodeUnsupported, "SIM_UNSUPPORTED_PARTNER_CATEGORY", profile.Hint("getProviderInfo", c.params["partnerCategory"]))
	}
	if pf.Code != "MF" && c.op.Name == "getProviderInfoForPhysician" {
		return soap.Result{}, rfault(reports.CodeUnsupported, "SIM_UNSUPPORTED_PARTNER_CATEGORY", "getProviderInfoForPhysician este livrata doar pentru MF")
	}
	if f := g.requireCategory(c, pf); f != nil {
		return soap.Result{}, f
	}
	start, f := g.parseDT(c.params["start"])
	if f != nil {
		return soap.Result{}, f
	}
	stop, f := g.parseDT(c.params["stop"])
	if f != nil {
		return soap.Result{}, f
	}
	if stop.Before(start) {
		return soap.Result{}, rfault(reports.CodeDatesOrder, "SIM_DATES_ORDER", "start trebuie sa fie anterior sau egal cu stop")
	}
	if c.params["uic"] != c.sess.UIC {
		// Same answer whether or not the other UIC exists: no disclosure.
		_ = g.auditDenied(c, "uic")
		return soap.Result{}, rfault(reports.CodeUICDenied, "SIM_ACCESS_DENIED", "acces refuzat")
	}
	ver, err := g.St.DataVersion(c.ctx, c.sess.GenID)
	if err != nil {
		return soap.Result{}, internalFault(c, err)
	}
	catID := 0
	if pf.Code == "RECA" { // the personalization lists the contracted services with their tariffs
		if meta, err := siui.LatestPublished(c.ctx, g.St.Pool, c.sess.GenID, pf.CatalogueStore, c.simNow); err == nil && meta != nil {
			catID = meta.ID
		}
	}
	snap, err := refdata.Load(c.ctx, g.St.Pool, c.sess.GenID, ver, catID)
	if err != nil {
		return soap.Result{}, internalFault(c, err)
	}
	stencil := ""
	if c.op.Name == "getProviderInfoForPhysician" {
		stencil = c.params["stencilNo"]
		linked := false
		for _, cp := range snap.ContractPhys {
			if cp.Stencil == stencil {
				if ct := snap.Contracts[cp.Contract]; ct != nil && ct.Provider == c.sess.ProviderID {
					linked = true
				}
			}
		}
		if !linked {
			_ = g.auditDenied(c, "stencil")
			return soap.Result{}, rfault(reports.CodeStencilDenied, "SIM_ACCESS_DENIED", "acces refuzat")
		}
	}
	s, e := g.St.CivilDate(start), g.St.CivilDate(stop)
	var xmlDoc []byte
	if pf.Code == "MF" {
		xmlDoc = siui.PersonalizedXML(snap, c.sess.ProviderID, s, e, stencil, c.simNow, g.Cfg.Location)
	} else {
		xmlDoc = siui.PersonalizedFor(pf, snap, c.sess.ProviderID, s, e, c.simNow, g.Cfg.Location)
	}
	schema, err := g.Reg.Schema(contracts.Key{Service: "SiuiWS", Operation: c.op.Name, ReportType: pf.ProviderPartner, Direction: "response"})
	if err != nil {
		return soap.Result{}, internalFault(c, err)
	}
	if err := schema.Validate(xmlDoc); err != nil {
		f := internalFault(c, err)
		f.Schema = schema.Name
		return soap.Result{}, f
	}
	zipBytes, err := reports.BuildZip(fmt.Sprintf("%s_%s.xml", pf.PersonalizedMember, c.sess.UIC), xmlDoc)
	if err != nil {
		return soap.Result{}, internalFault(c, err)
	}
	var url string
	var fault *soap.Fault
	err = g.St.WithTx(c.ctx, func(tx pgx.Tx) error {
		fault = nil
		if err := store.RequireActive(c.ctx, tx, c.sess.GenID); err != nil {
			return err
		}
		if ok, err := g.quotaOK(c.ctx, tx, c.sess.GenID); err != nil {
			return err
		} else if !ok {
			fault = rfault(reports.CodeQuota, "SIM_QUOTA_EXCEEDED", "cota de stocare a instantei a fost depasita")
			return nil
		}
		art := uuid.New()
		h := sha256.Sum256(zipBytes)
		if _, err := tx.Exec(c.ctx, `INSERT INTO artifacts (id,generation_id,provider_id,kind,sha256,size_bytes,content,created_sim,meta) VALUES ($1,$2,$3,'personalized',$4,$5,$6,$7,'{}')`,
			art, c.sess.GenID, c.sess.ProviderID, h[:], len(zipBytes), zipBytes, c.simNow); err != nil {
			return err
		}
		exp := c.simNow.Add(g.Cfg.DownloadTTL)
		u, err := g.newGrant(c.ctx, tx, c.sess, art, "personalized", &exp, nil, c.simNow)
		url = u
		return err
	})
	if err != nil {
		return soap.Result{}, g.mapTxErr(c, err)
	}
	if fault != nil {
		return soap.Result{}, fault
	}
	return soap.Result{Strs: []string{url, strconv.Itoa(len(zipBytes))}}, nil
}

func (g *Gateway) auditDenied(c *callCtx, what string) error {
	// Redacted: no requested identifiers are written.
	return store.Audit(c.ctx, g.St.Pool, c.sess.GenID, c.trace, c.sess.PrincipalID, "access.denied", map[string]any{"operation": c.op.Name, "reason": what}, &c.simNow)
}

// ---------------------------------------------------------------- MF06 / MF07

func (g *Gateway) opValidate(c *callCtx) (soap.Result, *soap.Fault) {
	var xmlText, rt, qt string
	if c.op.Name == "validateEnlisted" {
		xmlText, rt, qt = c.params["enlistedXml"], "MF", "RQ_MF_ENLISTED"
	} else {
		xmlText, rt, qt = c.params["reportXml"], c.params["reportType"], c.params["requestType"]
	}
	body, outcome, fault := g.Validator.Validate(c.ctx, c.sess, c.trace, c.op.Name, xmlText, rt, qt)
	if fault != nil {
		return soap.Result{}, fault
	}
	c.rec.schema = outcome.Schema
	c.rec.rules = validationRuleIDs(outcome.Findings)
	if outcome.State != 1 {
		c.rec.outcome = "business"
	}
	if ap := c.applyFault(faults.PhaseBeforeResponse, ""); ap != nil {
		switch ap.Effect.Type {
		case "soap_fault":
			return soap.Result{}, soap.ServerFault("SIM_INJECTED_FAULT", "defect simulat")
		case "truncated_xml":
			return soap.Result{Str: string(body), Mutated: true}, nil
		}
	}
	return soap.Result{Str: string(body)}, nil
}

// ---------------------------------------------------------------- MF08

func (g *Gateway) opSendReport(c *callCtx) (soap.Result, *soap.Fault) {
	prep, fault := g.Reports.Prepare(c.ctx, c.sess, c.params["reportType"], c.params["reportXML"])
	if fault != nil {
		return soap.Result{}, fault
	}
	if pf := profile.ByReportType(prep.ReportType); pf != nil {
		c.rec.schema = pf.ImportSchema
	}
	// Fault phase before_commit (rollback + transport abort) is evaluated inside the tx.
	beforeCommit := func() error {
		if ap := c.applyFault(faults.PhaseBeforeCommit, prep.FileName); ap != nil && ap.Effect.Type == "rollback_abort" {
			return reports.ErrAbort
		}
		return nil
	}
	res, fault := g.Reports.Commit(c.ctx, c.sess, prep, beforeCommit)
	if fault != nil {
		return soap.Result{}, fault
	}
	rid := res.ReportID
	c.rec.reportID = &rid
	if res.Duplicate {
		c.rec.detail = "retrimitere sub aceeasi cheie si acelasi continut: confirmare salvata, fara job nou"
	}
	// Phase after_commit_before_headers: the resource is already durable.
	if ap := c.applyFault(faults.PhaseAfterCommit, prep.FileName); ap != nil {
		switch ap.Effect.Type {
		case "close_connection":
			c.abort()
			return soap.Result{}, nil
		case "latency":
			sleepCtx(c.ctx, time.Duration(ap.Effect.LatencyMs)*time.Millisecond)
		}
	}
	ack := res.Ack
	if ap := c.applyFault(faults.PhaseBeforeResponse, prep.FileName); ap != nil {
		switch ap.Effect.Type {
		case "unknown_code":
			ack = 7 // documented as an unknown code; clients must reconcile via MF09
			c.rec.detail = "cod de confirmare necunoscut injectat"
		case "soap_fault":
			return soap.Result{}, soap.ServerFault("SIM_INJECTED_FAULT", "defect simulat dupa commit")
		case "truncated_xml":
			return soap.Result{Int: ack, Mutated: true}, nil
		}
	}
	return soap.Result{Int: ack}, nil
}

// ---------------------------------------------------------------- MF09

func (g *Gateway) opReportFeedback(c *callCtx) (soap.Result, *soap.Fault) {
	name := c.params["fileName"]
	if len(name) == 0 || len(name) > 200 {
		return g.d02(c)
	}
	var artID uuid.UUID
	var size int
	var found bool
	var reportType string
	err := g.St.Pool.QueryRow(c.ctx, `SELECT a.id, a.size_bytes, r.report_type FROM reports r JOIN report_outcomes o ON o.report_id=r.id JOIN artifacts a ON a.id=o.artifact_id
		WHERE r.generation_id=$1 AND r.provider_id=$2 AND r.file_name=$3`, c.sess.GenID, c.sess.ProviderID, name).Scan(&artID, &size, &reportType)
	if err == nil {
		found = true
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return soap.Result{}, internalFault(c, err)
	}
	if !found {
		return g.d02(c)
	}
	var url string
	err = g.St.WithTx(c.ctx, func(tx pgx.Tx) error {
		if err := store.RequireActive(c.ctx, tx, c.sess.GenID); err != nil {
			return err
		}
		exp := c.simNow.Add(g.Cfg.DownloadTTL)
		u, err := g.newGrant(c.ctx, tx, c.sess, artID, "feedback", &exp, nil, c.simNow)
		url = u
		return err
	})
	if err != nil {
		return soap.Result{}, g.mapTxErr(c, err)
	}
	c.rec.schema = "FeedbackPhysicianReport.xsd"
	if pf := profile.ByReportType(reportType); pf != nil {
		c.rec.schema = pf.FeedbackSchema
	}
	return soap.Result{Strs: []string{url, strconv.Itoa(size)}}, nil
}

// ---------------------------------------------------------------- downloads

func (g *Gateway) handleDownload(w http.ResponseWriter, r *http.Request) {
	started := time.Now()
	trace := newTrace()
	rec := &record{service: "downloads", op: "get"}
	var simNow time.Time
	defer func() {
		var sn *time.Time
		if !simNow.IsZero() {
			sn = &simNow
		}
		g.save(rec, trace, started, sn)
	}()
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		rec.status, rec.outcome, rec.errorClass = 405, "http_error", "method"
		textError(w, trace, 405, "metoda nepermisa")
		return
	}
	gen, err := g.St.ActiveGeneration(r.Context())
	if err != nil {
		rec.status, rec.outcome = 503, "http_error"
		textError(w, trace, 503, "set de date indisponibil")
		return
	}
	rec.gen = gen.ID
	simNow, _ = g.St.SimNow(r.Context(), gen.ID)
	ar := g.authenticate(r, gen.ID, simNow)
	if ar.sess == nil {
		rec.status, rec.outcome, rec.errorClass = ar.status, "http_error", "auth"
		textError(w, trace, ar.status, ar.msg)
		return
	}
	sess := ar.sess
	rec.provider = sess.ProviderID
	token := strings.TrimPrefix(r.URL.Path, "/downloads/")
	var provider, kind string
	var expires *time.Time
	var catVer *int
	var artID uuid.UUID
	err = g.St.Pool.QueryRow(r.Context(), `SELECT provider_id, kind, expires_sim, catalogue_version, artifact_id FROM download_grants WHERE token_digest=$1 AND generation_id=$2`, auth.Digest(token), gen.ID).
		Scan(&provider, &kind, &expires, &catVer, &artID)
	if err != nil || provider != sess.ProviderID {
		rec.status, rec.outcome, rec.errorClass = 404, "http_error", "not_found"
		textError(w, trace, 404, "resursa inexistenta")
		return
	}
	rec.op = kind
	if expires != nil && !simNow.Before(*expires) {
		rec.status, rec.outcome, rec.errorClass = 410, "http_error", "expired"
		textError(w, trace, 410, "linkul a expirat")
		return
	}
	if kind == "catalogue" && catVer != nil {
		category := "MF"
		_ = g.St.Pool.QueryRow(r.Context(), `SELECT category FROM catalogue_versions WHERE generation_id=$1 AND id=$2`, gen.ID, *catVer).Scan(&category)
		latest, err := siui.LatestPublished(r.Context(), g.St.Pool, gen.ID, category, simNow)
		if err == nil && latest != nil && latest.ID != *catVer {
			rec.status, rec.outcome, rec.errorClass = 410, "http_error", "superseded"
			textError(w, trace, 410, "editia a fost inlocuita; linkul nu mai este valid")
			return
		}
	}
	var content []byte
	if err := g.St.Pool.QueryRow(r.Context(), `SELECT content FROM artifacts WHERE id=$1 AND generation_id=$2`, artID, gen.ID).Scan(&content); err != nil {
		rec.status, rec.outcome = 500, "http_error"
		textError(w, trace, 500, "eroare interna")
		return
	}
	data := content
	declared := len(content)
	interrupt := false
	if ap, err := g.Faults.Apply(r.Context(), gen.ID, faults.PhaseDuringDownload, faults.MatchCtx{Service: "downloads", Operation: kind, Provider: sess.ProviderID}, trace, &simNow); err == nil && ap != nil {
		rec.faultID, rec.phase = ap.RuleID, faults.PhaseDuringDownload
		g.Metrics.FaultHit()
		switch ap.Effect.Type {
		case "corrupt_zip":
			data = append([]byte(nil), content...)
			for i := len(data) / 3; i < len(data)/3+8 && i < len(data); i++ {
				data[i] ^= 0xFF
			}
		case "wrong_length":
			declared = len(content) + 17
		case "interrupt":
			interrupt = true
		}
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Sim-Trace-Id", trace)
	w.Header().Set("Content-Length", strconv.Itoa(declared))
	rec.status, rec.outcome = 200, "ok"
	if interrupt {
		w.WriteHeader(200)
		w.Write(data[:len(data)/2]) //nolint:errcheck
		rec.outcome = "transport_aborted"
		panic(http.ErrAbortHandler)
	}
	w.WriteHeader(200)
	w.Write(data) //nolint:errcheck
	if declared != len(content) {
		rec.outcome = "transport_aborted"
		panic(http.ErrAbortHandler)
	}
}

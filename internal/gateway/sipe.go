package gateway

import (
	"crypto/sha256"
	"fmt"
	"strconv"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/agilegeeks/pias-simulator/internal/contracts"
	"github.com/agilegeeks/pias-simulator/internal/faults"
	"github.com/agilegeeks/pias-simulator/internal/profile"
	"github.com/agilegeeks/pias-simulator/internal/reports"
	"github.com/agilegeeks/pias-simulator/internal/sipe"
	"github.com/agilegeeks/pias-simulator/internal/soap"
	"github.com/agilegeeks/pias-simulator/internal/store"
)

// ---------------------------------------------------------------- M6: series (SiuiWS)

func parseBool(v string) (bool, bool) {
	switch v {
	case "true", "1":
		return true, true
	case "false", "0":
		return false, true
	}
	return false, false
}

// opSeries serves generatePrescriptionSeries (allocates) and getPrescriptionSeriesInfo
// (reads, never allocates). Both answer with the URL/size pair of a ZIP holding one
// ePrescriptionSeries.xsd document.
func (g *Gateway) opSeries(c *callCtx) (soap.Result, *soap.Fault) {
	generate := c.op.Name == "generatePrescriptionSeries"
	if c.params["categoryCode"] != sipe.PrescriberCategory {
		return soap.Result{}, rfault(sipe.CodeCategory, "SIM_UNSUPPORTED_PARTNER_CATEGORY", "categoryCode nesuportat: seriile se aloca doar pentru "+sipe.PrescriberCategory)
	}
	if f := g.requireCategory(c, profile.ByReportType(sipe.PrescriberCategory)); f != nil {
		return soap.Result{}, f
	}
	if c.params["uic"] != c.sess.UIC {
		_ = g.auditDenied(c, "uic")
		return soap.Result{}, rfault(reports.CodeUICDenied, "SIM_ACCESS_DENIED", "acces refuzat")
	}
	var n int
	if err := g.St.Pool.QueryRow(c.ctx, `SELECT count(*) FROM contracts WHERE generation_id=$1 AND provider_id=$2 AND category=$3 AND org_unit_code=$4`,
		c.sess.GenID, c.sess.ProviderID, sipe.PrescriberCategory, c.params["orgUnitCode"]).Scan(&n); err != nil {
		return soap.Result{}, internalFault(c, err)
	}
	if n == 0 {
		return soap.Result{}, rfault(sipe.CodeOrgUnit, "SIM_ORG_UNIT_MISMATCH", "orgUnitCode nu corespunde contractului furnizorului")
	}
	sub := c.params["subUnitCode"]
	if sub != "" && !subUnitOK(sub) {
		return soap.Result{}, rfault(sipe.CodeSubUnit, "SIM_SUBUNIT_UNKNOWN", "subUnitCode necunoscut (subunitatile de test au forma SUB<cifre>)")
	}
	var a sipe.Alloc
	if generate {
		from, f := g.parseDT(c.params["validFrom"])
		if f != nil {
			return soap.Result{}, f
		}
		online, ok := parseBool(c.params["isOnLine"])
		if !ok {
			return soap.Result{}, soap.ClientFault("SIM_BAD_PARAMS", "isOnLine trebuie sa fie boolean (true/false)")
		}
		q, err := strconv.Atoi(c.params["quantity"])
		if err != nil {
			return soap.Result{}, soap.ClientFault("SIM_BAD_PARAMS", "quantity trebuie sa fie intreg")
		}
		if q < 1 || q > sipe.MaxQuantity {
			return soap.Result{}, rfault(sipe.CodeQuantity, "SIM_QUANTITY_RANGE", fmt.Sprintf("quantity trebuie sa fie intre 1 si %d", sipe.MaxQuantity))
		}
		a = sipe.Alloc{Gen: c.sess.GenID, Provider: c.sess.ProviderID, Category: sipe.PrescriberCategory, OrgUnit: c.params["orgUnitCode"], SubUnit: sub, Online: online, Quantity: q, ValidFrom: g.St.CivilDate(from)}
	}
	who, err := g.RX.Party(c.ctx, c.sess.GenID, c.sess.ProviderID)
	if err != nil {
		return soap.Result{}, internalFault(c, err)
	}
	schema, err := g.Reg.Schema(contracts.Key{Service: "SiuiWS", Operation: c.op.Name, Direction: "response"})
	if err != nil {
		return soap.Result{}, internalFault(c, err)
	}
	c.rec.schema = schema.Name
	var url string
	var size int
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
		var rows []sipe.SeriesRow
		if generate {
			row, err := sipe.Allocate(c.ctx, tx, a, c.simNow, g.Cfg.Location)
			if err != nil {
				if err == sipe.ErrExhausted {
					fault = rfault(sipe.CodeSeriesFull, "SIM_SERIES_EXHAUSTED", err.Error())
					return nil
				}
				return err
			}
			rows = []sipe.SeriesRow{row}
		} else {
			var err error
			if rows, err = sipe.ListSeries(c.ctx, tx, c.sess.GenID, c.sess.ProviderID, sipe.PrescriberCategory, c.params["orgUnitCode"], sub, g.Cfg.Location); err != nil {
				return err
			}
		}
		xmlDoc := sipe.SeriesXML(who.UIC, who.Name, rows, c.simNow, g.Cfg.Location)
		if err := schema.Validate(xmlDoc); err != nil {
			return fmt.Errorf("export de serii propriu invalid: %w", err)
		}
		zipBytes, err := reports.BuildZip(fmt.Sprintf("SERIES_%s_%s.xml", who.UIC, g.St.CivilDate(c.simNow)), xmlDoc)
		if err != nil {
			return err
		}
		art := uuid.New()
		size = len(zipBytes)
		h := sha256.Sum256(zipBytes)
		if _, err := tx.Exec(c.ctx, `INSERT INTO artifacts (id,generation_id,provider_id,kind,sha256,size_bytes,content,created_sim,meta) VALUES ($1,$2,$3,'series',$4,$5,$6,$7,'{}')`,
			art, c.sess.GenID, c.sess.ProviderID, h[:], size, zipBytes, c.simNow); err != nil {
			return err
		}
		exp := c.simNow.Add(g.Cfg.DownloadTTL)
		u, err := g.newGrant(c.ctx, tx, c.sess, art, "series", &exp, nil, c.simNow)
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

func subUnitOK(s string) bool {
	if len(s) < 4 || len(s) > 9 || s[:3] != "SUB" {
		return false
	}
	for _, r := range s[3:] {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// ---------------------------------------------------------------- M6: prescriptions

func (g *Gateway) rxFault(c *callCtx, f *soap.Fault) (soap.Result, *soap.Fault) {
	return soap.Result{}, f
}

func (g *Gateway) injectBeforeResponse(c *callCtx, body []byte) (*soap.Result, *soap.Fault) {
	if ap := c.applyFault(faults.PhaseBeforeResponse, ""); ap != nil {
		switch ap.Effect.Type {
		case "soap_fault":
			return nil, soap.ServerFault("SIM_INJECTED_FAULT", "defect simulat")
		case "truncated_xml":
			return &soap.Result{Str: string(body), Mutated: true}, nil
		}
	}
	return nil, nil
}

func (g *Gateway) opValidatePrescription(c *callCtx) (soap.Result, *soap.Fault) {
	res, fault := g.RX.ValidatePrescription(c.ctx, c.sess, c.trace, c.params["reportXml"], c.params["reportType"], c.simNow)
	if fault != nil {
		return soap.Result{}, fault
	}
	c.rec.schema = res.Schema
	c.rec.rules = validationRuleIDs(res.Findings)
	if res.State != 1 {
		c.rec.outcome = "business"
	}
	if r, f := g.injectBeforeResponse(c, res.Body); f != nil || r != nil {
		if r != nil {
			return *r, nil
		}
		return soap.Result{}, f
	}
	return soap.Result{Str: string(res.Body)}, nil
}

func (g *Gateway) opProcessPrescription(c *callCtx) (soap.Result, *soap.Fault) {
	out, fault := g.RX.Process(c.ctx, c.sess, c.trace, c.params["reportXml"], c.simNow)
	if fault != nil {
		return soap.Result{}, fault
	}
	c.rec.schema = out.Schema
	c.rec.rules = validationRuleIDs(out.Findings)
	switch {
	case out.Replay:
		c.rec.detail = "retrimitere identica a unui numar deja prescris: raspuns din registru, fara tranzitie noua"
	case !out.Prescribed:
		c.rec.outcome = "business"
		c.rec.detail = "reteta cu erori: numarul ramane neschimbat"
	}
	if r, f := g.injectBeforeResponse(c, out.Body); f != nil || r != nil {
		if r != nil {
			return *r, nil
		}
		return soap.Result{}, f
	}
	return soap.Result{Str: string(out.Body)}, nil
}

func (g *Gateway) opRxByRef(c *callCtx) (soap.Result, *soap.Fault) {
	date, f := g.parseDT(c.params["prescriptionDate"])
	if f != nil {
		return soap.Result{}, f
	}
	ref := sipe.Ref{ProviderCode: c.params["providerCode"], Stencil: c.params["physicianStencilNo"], ContractNo: c.params["contractNo"], ContractType: c.params["contractType"],
		House: c.params["insuranceHouseCode"], Series: c.params["series"], No: c.params["no"], Date: g.St.CivilDate(date)}
	if c.op.Name == "cancelPrescribedPrescription" {
		if fault := g.RX.Cancel(c.ctx, c.sess, c.trace, ref, c.params["cancellationReason"], c.simNow); fault != nil {
			return soap.Result{}, fault
		}
		return soap.Result{Int: 1}, nil
	}
	out, fault := g.RX.Get(c.ctx, c.sess, c.trace, ref, c.simNow)
	if fault != nil {
		return soap.Result{}, fault
	}
	c.rec.schema = out.Schema
	return soap.Result{Str: string(out.Body)}, nil
}

func (g *Gateway) opRxStatus(c *callCtx) (soap.Result, *soap.Fault) {
	from, f := g.parseDT(c.params["startFrom"])
	if f != nil {
		return soap.Result{}, f
	}
	to, f := g.parseDT(c.params["endTo"])
	if f != nil {
		return soap.Result{}, f
	}
	out, fault := g.RX.Status(c.ctx, c.sess, c.trace, sipe.StatusReq{House: c.params["insuranceHouseCode"], ProviderCode: c.params["providerCode"], ContractNo: c.params["contractNo"],
		ContractType: c.params["contractType"], From: g.St.CivilDate(from), To: g.St.CivilDate(to), WorkPlace: c.params["workPlaceCode"]}, c.simNow)
	if fault != nil {
		return soap.Result{}, fault
	}
	c.rec.schema = out.Schema
	return soap.Result{Str: string(out.Body)}, nil
}

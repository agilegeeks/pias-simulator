// Package gateway is the SOAP/HTTPS front of the simulator: session endpoint, the PIAS
// service routes, ZIP downloads and WSDL, with the fault-injection phases wired in.
package gateway

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"mime"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/agilegeeks/pias-simulator/internal/auth"
	"github.com/agilegeeks/pias-simulator/internal/config"
	"github.com/agilegeeks/pias-simulator/internal/contracts"
	"github.com/agilegeeks/pias-simulator/internal/faults"
	"github.com/agilegeeks/pias-simulator/internal/metrics"
	"github.com/agilegeeks/pias-simulator/internal/reports"
	"github.com/agilegeeks/pias-simulator/internal/rules"
	"github.com/agilegeeks/pias-simulator/internal/sipe"
	"github.com/agilegeeks/pias-simulator/internal/soap"
	"github.com/agilegeeks/pias-simulator/internal/store"
	"github.com/agilegeeks/pias-simulator/internal/validation"
	"github.com/agilegeeks/pias-simulator/internal/xmlx"
)

type Gateway struct {
	Cfg       *config.Config
	St        *store.Store
	Reg       *contracts.Registry
	WSDL      *contracts.WSDL
	Rules     func() *rules.Set
	Validator *validation.Validator
	Reports   *reports.Service
	RX        *sipe.Service
	Faults    *faults.Engine
	Metrics   *metrics.Registry
	Log       *slog.Logger

	sem     chan struct{}
	pwMu    sync.Mutex
	pwCache map[[32]byte]pwEntry
}

type pwEntry struct {
	gen       int64
	exp       time.Time
	principal principalRow
}

func New(g *Gateway) *Gateway {
	g.sem = make(chan struct{}, g.Cfg.Limits.MaxConcurrent)
	g.pwCache = map[[32]byte]pwEntry{}
	return g
}

// record is one admin-visible timeline entry (redacted by construction).
type record struct {
	gen        int64
	service    string
	op         string
	provider   string
	status     int
	outcome    string
	errorClass string
	schema     string
	xmlPath    string
	phase      string
	rules      []string
	faultID    string
	reportID   *uuid.UUID
	detail     string
}

type principalRow struct {
	ID, Provider, UIC, Hash, FP string
	Perms                       []string
}

// TLSConfig builds the mTLS server configuration.
func (g *Gateway) TLSConfig() (*tls.Config, error) {
	cert, err := tls.LoadX509KeyPair(g.Cfg.KeyDir+"/server.pem", g.Cfg.KeyDir+"/server-key.pem")
	if err != nil {
		return nil, err
	}
	pool, err := reports.LoadCAPool(g.Cfg.KeyDir + "/ca.pem")
	if err != nil {
		return nil, err
	}
	return &tls.Config{Certificates: []tls.Certificate{cert}, ClientCAs: pool, ClientAuth: tls.RequireAndVerifyClientCert,
		MinVersion: tls.VersionTLS12, NextProtos: []string{"http/1.1"}}, nil
}

func (g *Gateway) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/OCSP/validator", g.handleSession)
	mux.HandleFunc("/svapntws/services/", g.handleService)
	mux.HandleFunc("/downloads/", g.handleDownload)
	return mux
}

func newTrace() string { return "sim-" + strings.ReplaceAll(uuid.NewString(), "-", "")[:20] }

func textError(w http.ResponseWriter, trace string, status int, msg string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("X-Sim-Trace-Id", trace)
	if status == http.StatusUnauthorized {
		w.Header().Set("WWW-Authenticate", `Basic realm="pias-simulator"`)
	}
	w.WriteHeader(status)
	fmt.Fprintln(w, msg)
}

func (g *Gateway) save(rec *record, trace string, started time.Time, simNow *time.Time) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var gen any
	if rec.gen != 0 {
		gen = rec.gen
	}
	ids := rec.rules
	if ids == nil {
		ids = []string{}
	}
	_, err := g.St.Pool.Exec(ctx, `INSERT INTO requests (trace_id,generation_id,at_sim,service,operation,provider_id,http_status,outcome,error_class,schema_name,xml_path,phase,duration_ms,rule_ids,fault_id,report_id,detail)
		VALUES ($1,$2,$3,$4,$5,NULLIF($6,''),$7,$8,NULLIF($9,''),NULLIF($10,''),NULLIF($11,''),NULLIF($12,''),$13,$14,NULLIF($15,''),$16,NULLIF($17,''))`,
		trace, gen, simNow, rec.service, rec.op, rec.provider, rec.status, rec.outcome, rec.errorClass, rec.schema, rec.xmlPath, rec.phase,
		int(time.Since(started)/time.Millisecond), ids, rec.faultID, rec.reportID, truncate(rec.detail, 600))
	if err != nil {
		g.Log.Error("jurnalul de cereri nu a putut fi scris", "trace_id", trace, "err", err.Error())
	}
	g.Log.Info("cerere", "trace_id", trace, "generation", rec.gen, "service", rec.service, "operation", rec.op,
		"outcome", rec.outcome, "status", rec.status, "duration_ms", int(time.Since(started)/time.Millisecond), "fault_id", rec.faultID)
	g.Metrics.ObserveSOAP(rec.service, rec.op, rec.outcome, time.Since(started).Seconds())
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// ------------------------------------------------------------------ authentication

type authResult struct {
	sess   *auth.Session
	status int
	msg    string
}

// basicPrincipal verifies mTLS + HTTP Basic and returns the principal row. Verified
// credentials are cached briefly to keep PBKDF2 off the hot path.
func (g *Gateway) basicPrincipal(r *http.Request, gen int64) (*principalRow, *authResult) {
	if r.TLS == nil || len(r.TLS.PeerCertificates) == 0 {
		return nil, &authResult{status: 401, msg: "certificat client lipsa"}
	}
	fpSum := sha256.Sum256(r.TLS.PeerCertificates[0].Raw)
	fp := hex.EncodeToString(fpSum[:])
	user, pass, ok := r.BasicAuth()
	if !ok {
		return nil, &authResult{status: 401, msg: "autentificare Basic lipsa"}
	}
	ck := sha256.Sum256([]byte(user + "\x00" + pass))
	g.pwMu.Lock()
	e, hit := g.pwCache[ck]
	g.pwMu.Unlock()
	var pr principalRow
	if hit && e.gen == gen && time.Now().Before(e.exp) {
		pr = e.principal
	} else {
		err := g.St.Pool.QueryRow(r.Context(), `SELECT p.id, p.provider_id, v.uic, p.password_hash, p.cert_fingerprint, p.permissions FROM principals p JOIN providers v ON v.generation_id=p.generation_id AND v.id=p.provider_id WHERE p.generation_id=$1 AND p.username=$2`, gen, user).
			Scan(&pr.ID, &pr.Provider, &pr.UIC, &pr.Hash, &pr.FP, &pr.Perms)
		if err != nil || !auth.VerifyPassword(pr.Hash, pass) {
			return nil, &authResult{status: 401, msg: "credentiale invalide"}
		}
		g.pwMu.Lock()
		if len(g.pwCache) > 256 {
			g.pwCache = map[[32]byte]pwEntry{}
		}
		g.pwCache[ck] = pwEntry{gen: gen, exp: time.Now().Add(30 * time.Second), principal: pr}
		g.pwMu.Unlock()
	}
	if pr.FP != fp {
		return nil, &authResult{status: 401, msg: "certificatul nu corespunde principalului"}
	}
	return &pr, nil
}

// authenticate performs mTLS + Basic + token verification for POST SOAP and GET ZIP.
func (g *Gateway) authenticate(r *http.Request, gen int64, simNow time.Time) *authResult {
	pr, bad := g.basicPrincipal(r, gen)
	if bad != nil {
		return bad
	}
	token := r.Header.Get(g.Cfg.AuthHeader)
	if token == "" {
		return &authResult{status: 401, msg: "token de sesiune lipsa"}
	}
	var sess auth.Session
	var expires time.Time
	var invalidated bool
	err := g.St.Pool.QueryRow(r.Context(), `SELECT principal_id, provider_id, cert_fingerprint, data_version, expires_sim, invalidated FROM sessions WHERE token_digest=$1 AND generation_id=$2`, auth.Digest(token), gen).
		Scan(&sess.PrincipalID, &sess.ProviderID, &sess.CertFP, &sess.DataVersion, &expires, &invalidated)
	if err != nil || invalidated || sess.PrincipalID != pr.ID || sess.CertFP != pr.FP {
		return &authResult{status: 401, msg: "sesiune invalida"}
	}
	if !simNow.Before(expires) { // valid until the exclusive limit expires_at
		return &authResult{status: 401, msg: "sesiune expirata"}
	}
	sess.GenID, sess.UIC, sess.Perms = gen, pr.UIC, pr.Perms
	return &authResult{sess: &sess}
}

func (g *Gateway) handleSession(w http.ResponseWriter, r *http.Request) {
	started := time.Now()
	trace := newTrace()
	rec := &record{service: "session", op: "validator"}
	defer func() { g.save(rec, trace, started, nil) }()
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
	pr, bad := g.basicPrincipal(r, gen.ID)
	if bad == nil {
		if u, _, _ := r.BasicAuth(); r.URL.Query().Get("username") != u {
			bad = &authResult{status: 401, msg: "username diferit de credentiale"}
		}
	}
	if bad != nil {
		rec.status, rec.outcome, rec.errorClass = bad.status, "http_error", "auth"
		textError(w, trace, bad.status, bad.msg)
		return
	}
	rec.provider = pr.Provider
	simNow, _ := g.St.SimNow(r.Context(), gen.ID)
	ver, _ := g.St.DataVersion(r.Context(), gen.ID)
	token, digest := auth.NewToken()
	_, err = g.St.Pool.Exec(r.Context(), `INSERT INTO sessions (token_digest,generation_id,principal_id,provider_id,cert_fingerprint,data_version,created_sim,expires_sim) VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`,
		digest, gen.ID, pr.ID, pr.Provider, pr.FP, ver, simNow, simNow.Add(g.Cfg.SessionTTL))
	if err != nil {
		rec.status, rec.outcome = 500, "http_error"
		textError(w, trace, 500, "eroare interna")
		return
	}
	w.Header().Set(g.Cfg.AuthHeader, token)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Sim-Trace-Id", trace)
	w.WriteHeader(200)
	rec.status, rec.outcome = 200, "ok"
}

// ------------------------------------------------------------------ SOAP dispatch

var opPerm = map[string]string{
	"getInsured": "insured.read", "getInsuredByCID": "insured.read",
	"getCatalogues": "catalogue.read", "getProviderInfo": "personalization.read", "getProviderInfoForPhysician": "personalization.read",
	"validateEnlisted": "validate", "validateReport": "validate", "sendReport": "report.send", "getReportFeedback": "report.feedback",
	// M6: SIPE. The prescriber and the pharmacy roles are disjoint permissions.
	"generatePrescriptionSeries": "rx.series", "getPrescriptionSeriesInfo": "rx.series",
	"validatePrescription": "rx.prescribe", "processPrescribedPrescription": "rx.prescribe", "cancelPrescribedPrescription": "rx.prescribe",
	"getPrescribedPrescription": "rx.pharmacy", "getStatusForPrescriptions": "rx.pharmacy",
}

type callCtx struct {
	g        *Gateway
	r        *http.Request
	w        http.ResponseWriter
	ctx      context.Context
	trace    string
	sess     *auth.Session
	svc      soap.ServiceDef
	op       soap.OpDef
	params   map[string]string
	rec      *record
	simNow   time.Time
	hijacked bool
}

func (c *callCtx) mc() faults.MatchCtx {
	return faults.MatchCtx{Service: c.svc.Name, Operation: c.op.Name, Provider: c.sess.ProviderID}
}

func (c *callCtx) applyFault(phase string, fileName string) *faults.Applied {
	mc := c.mc()
	mc.FileName = fileName
	ap, err := c.g.Faults.Apply(c.ctx, c.sess.GenID, phase, mc, c.trace, &c.simNow)
	if err != nil {
		c.g.Log.Error("aplicarea defectului a esuat", "trace_id", c.trace, "err", err.Error())
		return nil
	}
	if ap != nil {
		c.rec.faultID, c.rec.phase = ap.RuleID, phase
		c.g.Metrics.FaultHit()
	}
	return ap
}

// abort drops the TCP connection without writing any HTTP bytes.
func (c *callCtx) abort() {
	if hj, ok := c.w.(http.Hijacker); ok {
		if conn, _, err := hj.Hijack(); err == nil {
			conn.Close()
			c.hijacked = true
			return
		}
	}
	panic(http.ErrAbortHandler)
}

func (g *Gateway) handleService(w http.ResponseWriter, r *http.Request) {
	started := time.Now()
	trace := newTrace()
	svcName := strings.TrimPrefix(r.URL.Path, "/svapntws/services/")
	rec := &record{service: svcName, op: "-"}
	var simNow time.Time
	var cc *callCtx
	defer func() {
		if cc != nil && cc.hijacked {
			rec.outcome, rec.status = "transport_aborted", 0
		}
		var sn *time.Time
		if !simNow.IsZero() {
			sn = &simNow
		}
		g.save(rec, trace, started, sn)
	}()
	svc, known := soap.ServiceDefs[svcName]
	if !known || strings.Contains(svcName, "/") {
		rec.service = "unknown"
		rec.status, rec.outcome, rec.errorClass = 404, "http_error", "route"
		textError(w, trace, 404, "serviciu necunoscut")
		return
	}
	// WSDL: local copy with rewritten addresses.
	if r.Method == http.MethodGet {
		if _, ok := r.URL.Query()["wsdl"]; ok {
			if b, ok := g.WSDL.Localized(svcName, g.Cfg.PublicURL); ok {
				rec.op, rec.status, rec.outcome = "wsdl", 200, "ok"
				w.Header().Set("Content-Type", "text/xml; charset=utf-8")
				w.Header().Set("X-Sim-Trace-Id", trace)
				w.Write(b) //nolint:errcheck
				return
			}
		}
		w.Header().Set("Allow", "POST")
		rec.status, rec.outcome, rec.errorClass = 405, "http_error", "method"
		textError(w, trace, 405, "metoda nepermisa")
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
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
	rec.provider = ar.sess.ProviderID
	if mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mt != "text/xml" {
		rec.status, rec.outcome, rec.errorClass = 415, "http_error", "media_type"
		textError(w, trace, 415, "Content-Type trebuie sa fie text/xml")
		return
	}
	select {
	case g.sem <- struct{}{}:
		defer func() { <-g.sem }()
	case <-time.After(5 * time.Second):
		rec.status, rec.outcome, rec.errorClass = 503, "http_error", "overload"
		textError(w, trace, 503, "server ocupat")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, g.Cfg.Limits.MaxBodyBytes)
	doc, perr := xmlx.Parse(r.Body, g.Cfg.Limits.MaxXMLDepth)
	if perr != nil {
		var mbe *http.MaxBytesError
		if errors.As(perr, &mbe) || strings.Contains(perr.Error(), "request body too large") {
			rec.status, rec.outcome, rec.errorClass = 413, "http_error", "too_large"
			textError(w, trace, 413, "continut peste limita")
			return
		}
		rec.status, rec.outcome, rec.errorClass, rec.detail = 400, "http_error", "xml_unreadable", perr.Error()
		textError(w, trace, 400, "XML imposibil de citit")
		return
	}
	cc = &callCtx{g: g, r: r, w: w, ctx: r.Context(), trace: trace, sess: ar.sess, svc: svc, rec: rec, simNow: simNow}
	g.dispatch(cc, doc)
}

func (g *Gateway) writeFault(c *callCtx, f *soap.Fault) {
	c.rec.errorClass = f.Class
	c.rec.schema, c.rec.xmlPath, c.rec.detail = f.Schema, f.XMLPath, strings.TrimSpace(f.Local+" "+f.Detail)
	status := f.HTTP
	if status == 0 {
		status = 500
	}
	body := soap.BuildFault(c.svc, f)
	c.rec.status, c.rec.outcome = status, "soap_fault"
	c.w.Header().Set("Content-Type", "text/xml; charset=utf-8")
	c.w.Header().Set("X-Sim-Trace-Id", c.trace)
	c.w.WriteHeader(status)
	c.w.Write(body) //nolint:errcheck
}

func (g *Gateway) dispatch(c *callCtx, doc *xmlx.Node) {
	env, fault := soap.ParseEnvelope(doc)
	if fault != nil {
		g.writeFault(c, fault)
		return
	}
	bc := env.BodyChild
	opDef, implemented := soap.Ops[c.svc.Name][bc.Local]
	c.rec.op = bc.Local
	if !g.WSDL.HasOperation(c.svc.Name, bc.Local) || bc.Space != c.svc.NS {
		c.rec.op = "-"
		g.writeFault(c, soap.ClientFault("SIM_UNKNOWN_OPERATION", "operatie necunoscuta pentru acest serviciu si namespace"))
		return
	}
	if !implemented {
		g.writeFault(c, soap.ClientFault("SIM_UNSUPPORTED_OPERATION", "operatie existenta in WSDL, dar in afara livrarii curente"))
		return
	}
	c.op = opDef
	if !c.sess.Can(opPerm[opDef.Name]) {
		c.rec.status, c.rec.outcome, c.rec.errorClass = 403, "http_error", "permission"
		textError(c.w, c.trace, 403, "drepturi insuficiente")
		return
	}
	params, fault := soap.ExtractParams(c.svc, opDef, bc)
	if fault != nil {
		g.writeFault(c, fault)
		return
	}
	c.params = params
	// Phase before_dispatch.
	if ap := c.applyFault(faults.PhaseBeforeDispatch, ""); ap != nil {
		switch ap.Effect.Type {
		case "http_503", "service_unavailable":
			c.rec.status, c.rec.outcome, c.rec.errorClass = 503, "http_error", "fault_injected"
			textError(c.w, c.trace, 503, "serviciu indisponibil (defect simulat)")
			return
		case "session_expired":
			c.rec.status, c.rec.outcome, c.rec.errorClass = 401, "http_error", "fault_injected"
			textError(c.w, c.trace, 401, "sesiune expirata (defect simulat)")
			return
		case "latency":
			sleepCtx(c.ctx, time.Duration(ap.Effect.LatencyMs)*time.Millisecond)
		}
	}
	res, fault := g.execute(c)
	if c.hijacked {
		return
	}
	if fault != nil {
		if fault.Class == "fault_injected" && fault.HTTP == 0 {
			c.abort()
			return
		}
		g.writeFault(c, fault)
		return
	}
	if res.Mutated { // truncated response requested by a before_response fault
		c.rec.status, c.rec.outcome = 200, "ok"
		body := soap.BuildResponse(c.svc, c.op, res)
		c.w.Header().Set("Content-Type", "text/xml; charset=utf-8")
		c.w.Header().Set("Content-Length", fmt.Sprint(len(body)))
		c.w.WriteHeader(200)
		c.w.Write(body[:len(body)/2]) //nolint:errcheck
		c.abortAfterWrite()
		return
	}
	body := soap.BuildResponse(c.svc, c.op, res)
	c.rec.status = 200
	if c.rec.outcome == "" {
		c.rec.outcome = "ok"
	}
	c.w.Header().Set("Content-Type", "text/xml; charset=utf-8")
	c.w.Header().Set("X-Sim-Trace-Id", c.trace)
	c.w.Header().Set("Content-Length", fmt.Sprint(len(body)))
	c.w.WriteHeader(200)
	c.w.Write(body) //nolint:errcheck
}

func (c *callCtx) abortAfterWrite() {
	if f, ok := c.w.(http.Flusher); ok {
		f.Flush()
	}
	c.rec.outcome = "transport_aborted"
	panic(http.ErrAbortHandler) // Content-Length promised more than was written: close
}

func sleepCtx(ctx context.Context, d time.Duration) {
	if d <= 0 {
		return
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
	case <-t.C:
	}
}

func validationRuleIDs(fs []rules.Finding) []string { return validation.RuleIDs(fs) }

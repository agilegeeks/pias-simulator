// Package admin serves the versioned /api/v1 control API plus health and metrics on the
// administrative listener. It never shares routes, tokens or ports with the SOAP gateway.
package admin

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/agilegeeks/pias-simulator/internal/card"
	"github.com/agilegeeks/pias-simulator/internal/config"
	"github.com/agilegeeks/pias-simulator/internal/contracts"
	"github.com/agilegeeks/pias-simulator/internal/egress"
	"github.com/agilegeeks/pias-simulator/internal/faults"
	"github.com/agilegeeks/pias-simulator/internal/metrics"
	"github.com/agilegeeks/pias-simulator/internal/refdata"
	"github.com/agilegeeks/pias-simulator/internal/rules"
	"github.com/agilegeeks/pias-simulator/internal/scenarios"
	"github.com/agilegeeks/pias-simulator/internal/store"
)

const Banner = "SIMULATOR LOCAL · DATE SINTETICE"

type Admin struct {
	Cfg      *config.Config
	St       *store.Store
	Reg      *contracts.Registry
	Faults   *faults.Engine
	Metrics  *metrics.Registry
	Log      *slog.Logger
	RuleSet  func() *rules.Set
	Matrix   []contracts.Entry
	Card     *card.Service
	Operator string
	Viewer   string
	Version  string
	Commit   string
}

type role int

const (
	roleNone role = iota
	roleViewer
	roleOperator
)

func newTrace() string { return "sim-" + strings.ReplaceAll(uuid.NewString(), "-", "")[:20] }

type apiErr struct {
	Status  int
	Code    string
	Message string
	Details map[string]any
}

func (e *apiErr) Error() string { return e.Code + ": " + e.Message }

func bad(status int, code, msg string) *apiErr {
	return &apiErr{Status: status, Code: code, Message: msg}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, trace string, e *apiErr) {
	d := e.Details
	if d == nil {
		d = map[string]any{}
	}
	w.Header().Set("X-Sim-Trace-Id", trace)
	writeJSON(w, e.Status, map[string]any{"code": e.Code, "message": e.Message, "trace_id": trace, "details": d})
}

func (a *Admin) bearerRole(h string) role {
	tok, ok := strings.CutPrefix(h, "Bearer ")
	if !ok || tok == "" {
		return roleNone
	}
	eq := func(x string) bool { return len(x) > 0 && subtle.ConstantTimeCompare([]byte(tok), []byte(x)) == 1 }
	switch {
	case eq(a.Operator):
		return roleOperator
	case eq(a.Viewer):
		return roleViewer
	}
	return roleNone
}

// roleOf resolves the caller (Bearer for the CLI, session cookie for the UI).
func (a *Admin) roleOf(r *http.Request) role {
	rl, _ := a.principal(r)
	return rl
}

type handlerFn func(r *http.Request, trace string) (int, any, *apiErr)

func (a *Admin) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /livez", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, 200, map[string]string{"status": "live"}) })
	mux.HandleFunc("GET /readyz", a.readyz)
	mux.HandleFunc("GET /metrics", a.metrics)
	read := func(pattern string, f handlerFn) { mux.HandleFunc("GET "+pattern, a.wrap(roleViewer, false, f)) }
	mut := func(method, pattern string, needsMatch bool, f handlerFn) {
		mux.HandleFunc(method+" "+pattern, a.wrap(roleOperator, needsMatch, f))
	}
	read("/api/v1/status", a.status)
	read("/api/v1/capabilities", a.capabilities)
	read("/api/v1/scenarios", a.scenariosList)
	mut("POST", "/api/v1/scenarios/reset", false, a.reset)
	read("/api/v1/clock", a.clockGet)
	mut("POST", "/api/v1/clock/advance", true, a.clockAdvance)
	mut("POST", "/api/v1/jobs/drain", true, a.drain)
	read("/api/v1/persons", a.personsList)
	read("/api/v1/persons/{alias}", a.personGet)
	mut("POST", "/api/v1/persons/{alias}/insurance-periods", true, a.insurancePeriod)
	read("/api/v1/providers", a.providers)
	read("/api/v1/providers/{id}/contracts", a.providerContracts)
	read("/api/v1/catalogues", a.cataloguesList)
	mut("POST", "/api/v1/catalogues/publish", true, a.cataloguePublish)
	read("/api/v1/reports", a.reportsList)
	read("/api/v1/reports/{id}", a.reportGet)
	mut("POST", "/api/v1/reports/{id}/retry", true, a.reportRetry)
	read("/api/v1/requests", a.requestsList)
	read("/api/v1/requests/{trace}", a.requestGet)
	read("/api/v1/faults", a.faultsList)
	mut("POST", "/api/v1/faults", true, a.faultArm)
	mut("DELETE", "/api/v1/faults/{id}", true, a.faultDisarm)
	read("/api/v1/rules", a.rulesList)
	read("/api/v1/rules/{id}", a.ruleGet)
	read("/api/v1/readers", a.readersList)
	read("/api/v1/readers/{id}", a.readerGet)
	mut("POST", "/api/v1/readers/{id}/events", true, a.readerEvent)
	read("/api/v1/card/pairings", a.pairingsList)
	mut("POST", "/api/v1/card/pairings", true, a.pairingCreate)
	mux.HandleFunc("POST /api/v1/session", a.sessionLogin)
	mux.HandleFunc("GET /api/v1/session", a.sessionGet)
	mux.HandleFunc("DELETE /api/v1/session", a.sessionLogout)
	mux.Handle("GET /ui/", a.uiHandler())
	mux.Handle("GET /{$}", http.RedirectHandler("/ui/", http.StatusFound))
	read("/api/v1/prescriptions", func(*http.Request, string) (int, any, *apiErr) {
		return 0, nil, bad(501, "SIM_NOT_IN_SCOPE", "Prescrierea electronica apartine etapei M6 (nelivrata in acest MVP)")
	})
	read("/api/v1/prescriptions/{id}", func(*http.Request, string) (int, any, *apiErr) {
		return 0, nil, bad(501, "SIM_NOT_IN_SCOPE", "Prescrierea electronica apartine etapei M6 (nelivrata in acest MVP)")
	})
	return mux
}

// wrap authenticates, enforces the role, replays idempotent mutations and checks If-Match.
func (a *Admin) wrap(min role, needsMatch bool, f handlerFn) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		trace := newTrace()
		got, ui := a.principal(r)
		if got == roleNone {
			w.Header().Set("WWW-Authenticate", `Bearer realm="pias-admin"`)
			writeErr(w, trace, bad(401, "SIM_UNAUTHENTICATED", "Token administrativ lipsa sau invalid"))
			return
		}
		if got < min {
			writeErr(w, trace, bad(403, "SIM_FORBIDDEN", "Rolul viewer nu poate face modificari"))
			return
		}
		if ui != nil && r.Method != http.MethodGet && !csrfOK(r, ui) {
			writeErr(w, trace, bad(403, "SIM_CSRF", "Protectia CSRF a respins cererea (antet X-CSRF-Token si Origin)"))
			return
		}
		if err := checkParams(r); err != nil {
			writeErr(w, trace, err)
			return
		}
		mutating := r.Method != http.MethodGet
		var idemKey string
		var hash []byte
		if mutating {
			r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
			body, err := io.ReadAll(r.Body)
			if err != nil {
				writeErr(w, trace, bad(413, "SIM_BODY_TOO_LARGE", "Corp JSON prea mare"))
				return
			}
			r.Body = io.NopCloser(bytes.NewReader(body))
			idemKey = r.Header.Get("Idempotency-Key")
			if idemKey == "" || len(idemKey) > 128 {
				writeErr(w, trace, bad(400, "SIM_IDEMPOTENCY_KEY_REQUIRED", "Antetul Idempotency-Key este obligatoriu"))
				return
			}
			h := sha256.Sum256([]byte(r.Method + " " + r.URL.Path + "?" + r.URL.RawQuery + "\n" + string(body)))
			hash = h[:]
			operator := "operator"
			var storedHash []byte
			var status int
			var resp []byte
			err = a.St.Pool.QueryRow(r.Context(), `SELECT request_hash, status, response::text FROM admin_idempotency WHERE operator=$1 AND idem_key=$2`, operator, idemKey).Scan(&storedHash, &status, &resp)
			if err == nil {
				if !bytes.Equal(storedHash, hash) {
					writeErr(w, trace, bad(409, "SIM_IDEMPOTENCY_CONFLICT", "Aceeasi cheie de idempotenta a fost folosita cu alt corp"))
					return
				}
				w.Header().Set("Idempotent-Replay", "true")
				w.Header().Set("Content-Type", "application/json; charset=utf-8")
				w.WriteHeader(status)
				w.Write(resp) //nolint:errcheck
				return
			}
			if needsMatch {
				gen, err := a.St.ActiveGeneration(r.Context())
				if err != nil {
					writeErr(w, trace, bad(503, "SIM_NO_ACTIVE_GENERATION", "Nu exista un set de date activ"))
					return
				}
				im := strings.Trim(r.Header.Get("If-Match"), `"`)
				if im == "" {
					writeErr(w, trace, bad(428, "SIM_PRECONDITION_REQUIRED", `Antetul If-Match (de ex. "gen-7") este obligatoriu`))
					return
				}
				if im != fmt.Sprintf("gen-%d", gen.ID) {
					e := bad(412, "SIM_GENERATION_CHANGED", "Scenariul a fost resetat. Reincarca starea curenta.")
					e.Details = map[string]any{"expected": im, "current": gen.ID}
					writeErr(w, trace, e)
					return
				}
			}
		}
		status, payload, e := f(r, trace)
		if e != nil {
			writeErr(w, trace, e)
			return
		}
		if mutating {
			b, _ := json.Marshal(payload)
			if _, err := a.St.Pool.Exec(r.Context(), `INSERT INTO admin_idempotency (operator,idem_key,request_hash,status,response) VALUES ('operator',$1,$2,$3,$4) ON CONFLICT DO NOTHING`, idemKey, hash, status, b); err != nil {
				a.Log.Warn("idempotenta nu a putut fi salvata", "trace_id", trace)
			}
		}
		if status == 204 {
			w.Header().Set("X-Sim-Trace-Id", trace)
			w.WriteHeader(204)
			return
		}
		w.Header().Set("X-Sim-Trace-Id", trace)
		writeJSON(w, status, payload)
	}
}

var allowedParams = map[string]map[string]bool{
	"/api/v1/persons/{alias}": {"at": true}, "/api/v1/persons": {"at": true, "limit": true, "cursor": true},
	"/api/v1/reports":    {"state": true, "file_name": true, "provider": true, "from": true, "to": true, "limit": true, "cursor": true, "result": true},
	"/api/v1/requests":   {"service": true, "operation": true, "trace_id": true, "outcome": true, "fault_id": true, "from": true, "to": true, "limit": true, "cursor": true},
	"/api/v1/jobs/drain": {"timeout": true}, "/api/v1/faults": {"limit": true, "cursor": true}, "/api/v1/rules": {"source": true, "scope": true},
}

func checkParams(r *http.Request) *apiErr {
	if len(r.URL.Query()) == 0 {
		return nil
	}
	pat := r.Pattern
	if i := strings.Index(pat, " "); i >= 0 {
		pat = pat[i+1:]
	}
	allowed := allowedParams[pat]
	for k := range r.URL.Query() {
		if !allowed[k] {
			return bad(400, "SIM_UNKNOWN_PARAMETER", "Parametru necunoscut: "+k)
		}
	}
	return nil
}

func decodeBody(r *http.Request, v any) *apiErr {
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		if errors.Is(err, io.EOF) {
			return bad(400, "SIM_BAD_JSON", "Corp JSON lipsa")
		}
		return bad(400, "SIM_BAD_JSON", "Corp JSON invalid: "+err.Error())
	}
	return nil
}

// ---------------------------------------------------------------------- paging

type page struct {
	limit int
	after int64
}

func pageOf(r *http.Request) (page, *apiErr) {
	p := page{limit: 25}
	if v := r.URL.Query().Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 100 {
			return p, bad(400, "SIM_BAD_PARAMETER", "limit trebuie sa fie intre 1 si 100")
		}
		p.limit = n
	}
	if v := r.URL.Query().Get("cursor"); v != "" {
		b, err := base64.RawURLEncoding.DecodeString(v)
		if err != nil {
			return p, bad(400, "SIM_BAD_PARAMETER", "cursor invalid")
		}
		n, err := strconv.ParseInt(string(b), 10, 64)
		if err != nil {
			return p, bad(400, "SIM_BAD_PARAMETER", "cursor invalid")
		}
		p.after = n
	}
	return p, nil
}

func nextCursor(id int64) string {
	return base64.RawURLEncoding.EncodeToString([]byte(strconv.FormatInt(id, 10)))
}

// ---------------------------------------------------------------------- health, metrics

func (a *Admin) readyz(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	checks := map[string]string{}
	ok := true
	set := func(name string, err error) {
		if err != nil {
			checks[name] = "esec: " + err.Error()
			ok = false
		} else {
			checks[name] = "ok"
		}
	}
	set("db", a.St.Pool.Ping(ctx))
	mig, err := a.St.MigrationsApplied(ctx)
	if err == nil && !mig {
		err = errors.New("migrari neaplicate")
	}
	set("migrations", err)
	if a.Reg == nil || a.Reg.Count() == 0 {
		set("schemas", errors.New("scheme necompilate"))
	} else {
		set("schemas", nil)
	}
	_, err = a.St.ActiveGeneration(ctx)
	set("active_generation", err)
	status := 200
	if !ok {
		status = 503
	}
	// The worker state is reported separately and never gates readiness.
	var age float64
	_ = a.St.Pool.QueryRow(ctx, `SELECT COALESCE(min(EXTRACT(EPOCH FROM clock_timestamp()-beat_real)),-1) FROM worker_heartbeats`).Scan(&age)
	writeJSON(w, status, map[string]any{"ready": ok, "checks": checks, "worker_heartbeat_age_seconds": age})
}

func (a *Admin) metrics(w http.ResponseWriter, r *http.Request) {
	if a.roleOf(r) == roleNone {
		w.Header().Set("WWW-Authenticate", `Bearer realm="pias-admin"`)
		writeErr(w, newTrace(), bad(401, "SIM_UNAUTHENTICATED", "Token administrativ lipsa sau invalid"))
		return
	}
	g := metrics.Gauges{ReportsByResult: map[string]int64{}, HeartbeatAge: -1, ExternalDials: egress.Attempts()}
	ctx := r.Context()
	if gen, err := a.St.ActiveGeneration(ctx); err == nil {
		_ = a.St.Pool.QueryRow(ctx, `SELECT count(*) FROM report_jobs WHERE generation_id=$1 AND status IN ('queued','processing','retry_wait')`, gen.ID).Scan(&g.JobsPending)
		_ = a.St.Pool.QueryRow(ctx, `SELECT count(*) FROM report_attempts a JOIN report_jobs j ON j.id=a.job_id WHERE j.generation_id=$1 AND a.outcome='temp_failure'`, gen.ID).Scan(&g.Retries)
		g.FaultHits, _ = a.Faults.TotalHits(ctx, gen.ID)
		rows, err := a.St.Pool.Query(ctx, `SELECT COALESCE(result,'pending'), count(*) FROM reports WHERE generation_id=$1 GROUP BY 1`, gen.ID)
		if err == nil {
			for rows.Next() {
				var k string
				var n int64
				if rows.Scan(&k, &n) == nil {
					g.ReportsByResult[k] = n
				}
			}
			rows.Close()
		}
	}
	_ = a.St.Pool.QueryRow(ctx, `SELECT COALESCE(min(EXTRACT(EPOCH FROM clock_timestamp()-beat_real)),-1) FROM worker_heartbeats`).Scan(&g.HeartbeatAge)
	w.Header().Set("Content-Type", "text/plain; version=0.0.4")
	a.Metrics.Write(w, g)
}

// ---------------------------------------------------------------------- status & friends

func (a *Admin) status(r *http.Request, _ string) (int, any, *apiErr) {
	ctx := r.Context()
	gen, err := a.St.ActiveGeneration(ctx)
	if err != nil {
		return 0, nil, bad(503, "SIM_NO_ACTIVE_GENERATION", "Nu exista un set de date activ")
	}
	sim, _ := a.St.SimNow(ctx, gen.ID)
	queue := map[string]int64{"queued": 0, "processing": 0, "retry_wait": 0, "ready": 0, "failed": 0}
	rows, _ := a.St.Pool.Query(ctx, `SELECT status, count(*) FROM report_jobs WHERE generation_id=$1 GROUP BY 1`, gen.ID)
	for rows != nil && rows.Next() {
		var k string
		var n int64
		if rows.Scan(&k, &n) == nil {
			queue[k] = n
		}
	}
	if rows != nil {
		rows.Close()
	}
	var workers []map[string]any
	wr, _ := a.St.Pool.Query(ctx, `SELECT worker_id, EXTRACT(EPOCH FROM clock_timestamp()-beat_real) FROM worker_heartbeats ORDER BY worker_id`)
	for wr != nil && wr.Next() {
		var id string
		var age float64
		if wr.Scan(&id, &age) == nil {
			workers = append(workers, map[string]any{"id": id, "heartbeat_age_seconds": age})
		}
	}
	if wr != nil {
		wr.Close()
	}
	var mode string
	_ = a.St.Pool.QueryRow(ctx, `SELECT mode FROM scenario_clock WHERE generation_id=$1`, gen.ID).Scan(&mode)
	hits, _ := a.Faults.TotalHits(ctx, gen.ID)
	return 200, map[string]any{
		"banner": Banner, "version": a.Version, "profile": a.Cfg.Profile, "generation": gen.ID, "scenario": gen.Scenario,
		"sim_time": sim.In(a.Cfg.Location).Format(time.RFC3339), "real_time": time.Now().UTC().Format(time.RFC3339),
		"clock_mode": mode, "queue": queue, "workers": workers, "known_discrepancies": 8,
		"contracts_revision": a.Commit, "rule_version": a.RuleSet().Version, "fault_hits": hits, "external_dial_attempts": egress.Attempts(),
	}, nil
}

func (a *Admin) capabilities(r *http.Request, _ string) (int, any, *apiErr) {
	counts := map[string]int{}
	for _, e := range a.Matrix {
		counts[e.Status]++
	}
	return 200, map[string]any{"revision": a.Commit, "profile": a.Cfg.Profile, "entries": a.Matrix, "summary": counts,
		"discrepancies": discrepancies}, nil
}

func (a *Admin) scenariosList(r *http.Request, _ string) (int, any, *apiErr) {
	gen, _ := a.St.ActiveGeneration(r.Context())
	return 200, map[string]any{"items": scenarios.List(), "active": gen.Scenario, "generation": gen.ID, "next_cursor": nil}, nil
}

type resetReq struct {
	Scenario           string `json:"scenario"`
	ExpectedGeneration int64  `json:"expected_generation"`
}

func (a *Admin) reset(r *http.Request, trace string) (int, any, *apiErr) {
	var rq resetReq
	if e := decodeBody(r, &rq); e != nil {
		return 0, nil, e
	}
	if !scenarios.Valid(rq.Scenario) {
		return 0, nil, bad(422, "SIM_UNKNOWN_SCENARIO", "Scenariu necunoscut: "+rq.Scenario)
	}
	cur, err := a.St.ActiveGeneration(r.Context())
	if err != nil {
		return 0, nil, bad(503, "SIM_NO_ACTIVE_GENERATION", "Nu exista un set de date activ")
	}
	if rq.ExpectedGeneration != cur.ID {
		e := bad(412, "SIM_GENERATION_CHANGED", "Scenariul a fost resetat. Reincarca starea curenta.")
		e.Details = map[string]any{"expected": rq.ExpectedGeneration, "current": cur.ID}
		return 0, nil, e
	}
	id, err := scenarios.Reset(r.Context(), a.St, a.Cfg, rq.Scenario, "operator", trace)
	if err != nil {
		return 0, nil, bad(500, "SIM_RESET_FAILED", "Resetarea a esuat; generatia veche ramane activa: "+err.Error())
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := scenarios.Cleanup(ctx, a.St); err != nil {
			a.Log.Warn("curatarea generatiilor inactive a esuat", "err", err.Error())
		}
	}()
	return 201, map[string]any{"generation": id, "previous_generation": cur.ID, "scenario": rq.Scenario}, nil
}

func (a *Admin) clockGet(r *http.Request, _ string) (int, any, *apiErr) {
	gen, err := a.St.ActiveGeneration(r.Context())
	if err != nil {
		return 0, nil, bad(503, "SIM_NO_ACTIVE_GENERATION", "Nu exista un set de date activ")
	}
	sim, _ := a.St.SimNow(r.Context(), gen.ID)
	var mode string
	_ = a.St.Pool.QueryRow(r.Context(), `SELECT mode FROM scenario_clock WHERE generation_id=$1`, gen.ID).Scan(&mode)
	return 200, map[string]any{"mode": mode, "sim_time": sim.In(a.Cfg.Location).Format(time.RFC3339), "real_time": time.Now().UTC().Format(time.RFC3339), "generation": gen.ID}, nil
}

func (a *Admin) clockAdvance(r *http.Request, trace string) (int, any, *apiErr) {
	var rq struct {
		Seconds int64 `json:"seconds"`
	}
	if e := decodeBody(r, &rq); e != nil {
		return 0, nil, e
	}
	if rq.Seconds < 1 || rq.Seconds > 31*24*3600 {
		return 0, nil, bad(422, "SIM_BAD_CLOCK", "seconds trebuie sa fie un intreg pozitiv (maxim 31 de zile); ceasul nu poate merge inapoi")
	}
	gen, err := a.St.ActiveGeneration(r.Context())
	if err != nil {
		return 0, nil, bad(503, "SIM_NO_ACTIVE_GENERATION", "Nu exista un set de date activ")
	}
	var newTime time.Time
	err = a.St.WithTx(r.Context(), func(tx pgx.Tx) error {
		if err := store.RequireActive(r.Context(), tx, gen.ID); err != nil {
			return err
		}
		var mode string
		if err := tx.QueryRow(r.Context(), `SELECT mode FROM scenario_clock WHERE generation_id=$1 FOR UPDATE`, gen.ID).Scan(&mode); err != nil {
			return err
		}
		if mode != "frozen" {
			return errNotFrozen
		}
		if err := tx.QueryRow(r.Context(), `UPDATE scenario_clock SET sim_time=sim_time + make_interval(secs => $2) WHERE generation_id=$1 RETURNING sim_time`, gen.ID, float64(rq.Seconds)).Scan(&newTime); err != nil {
			return err
		}
		return store.Audit(r.Context(), tx, gen.ID, trace, "operator", "clock.advance", map[string]any{"seconds": rq.Seconds}, &newTime)
	})
	if errors.Is(err, errNotFrozen) {
		return 0, nil, bad(409, "SIM_CLOCK_NOT_FROZEN", "Ceasul avanseaza prin API doar in modul inghetat")
	}
	if err != nil {
		return 0, nil, bad(500, "SIM_INTERNAL", "Eroare interna")
	}
	return 200, map[string]any{"sim_time": newTime.In(a.Cfg.Location).Format(time.RFC3339), "advanced_seconds": rq.Seconds}, nil
}

var errNotFrozen = errors.New("not frozen")

func (a *Admin) drain(r *http.Request, _ string) (int, any, *apiErr) {
	timeout := 30 * time.Second
	if v := r.URL.Query().Get("timeout"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d <= 0 || d > 5*time.Minute {
			return 0, nil, bad(400, "SIM_BAD_PARAMETER", "timeout invalid (de exemplu 10s)")
		}
		timeout = d
	}
	gen, err := a.St.ActiveGeneration(r.Context())
	if err != nil {
		return 0, nil, bad(503, "SIM_NO_ACTIVE_GENERATION", "Nu exista un set de date activ")
	}
	ctx := r.Context()
	simAtStart, _ := a.St.SimNow(ctx, gen.ID)
	// Eligible = due at request time and not finished. Future jobs are reported separately.
	var eligible []int64
	rows, err := a.St.Pool.Query(ctx, `SELECT id FROM report_jobs WHERE generation_id=$1 AND ((status IN ('queued','retry_wait') AND due_at <= $2) OR status='processing') ORDER BY id`, gen.ID, simAtStart)
	if err != nil {
		return 0, nil, bad(500, "SIM_INTERNAL", "Eroare interna")
	}
	for rows.Next() {
		var id int64
		_ = rows.Scan(&id)
		eligible = append(eligible, id)
	}
	rows.Close()
	deadline := time.Now().Add(timeout)
	started := time.Now()
	for {
		var open int
		err := a.St.Pool.QueryRow(ctx, `SELECT count(*) FROM report_jobs WHERE id = ANY($1) AND (status='processing' OR (status IN ('queued','retry_wait') AND due_at <= $2))`, eligible, simAtStart).Scan(&open)
		if err != nil {
			return 0, nil, bad(500, "SIM_INTERNAL", "Eroare interna")
		}
		if open == 0 {
			break
		}
		if time.Now().After(deadline) {
			e := bad(504, "SIM_DRAIN_TIMEOUT", "Joburile eligibile nu s-au finalizat in termenul real")
			e.Details = map[string]any{"still_open": open, "timeout": timeout.String()}
			return 0, nil, e
		}
		select {
		case <-ctx.Done():
			return 0, nil, bad(499, "SIM_CANCELLED", "Cerere anulata")
		case <-time.After(50 * time.Millisecond):
		}
	}
	var future int
	_ = a.St.Pool.QueryRow(ctx, `SELECT count(*) FROM report_jobs WHERE generation_id=$1 AND status IN ('queued','retry_wait') AND due_at > $2`, gen.ID, simAtStart).Scan(&future)
	return 200, map[string]any{"drained": len(eligible), "pending_future": future, "waited_ms": time.Since(started).Milliseconds()}, nil
}

// ---------------------------------------------------------------------- persons & providers

func validDate(s string) bool { _, err := time.Parse("2006-01-02", s); return err == nil }

func (a *Admin) loadSnap(ctx context.Context, gen int64) (*refdata.Snapshot, error) {
	ver, err := a.St.DataVersion(ctx, gen)
	if err != nil {
		return nil, err
	}
	return refdata.Load(ctx, a.St.Pool, gen, ver, 0)
}

func personView(p *refdata.Person, at string) map[string]any {
	var cats []map[string]string
	for _, c := range p.CategoriesAt(at) {
		cats = append(cats, map[string]string{"code": c.Code, "valid_from": c.Range.From, "valid_to": c.Range.InclusiveEnd()})
	}
	var enr []map[string]string
	for _, e := range p.Enrollments {
		if e.Range.Contains(at) {
			enr = append(enr, map[string]string{"contract": e.Contract, "stencil": e.Stencil, "provider": e.Provider})
		}
	}
	return map[string]any{"alias": p.Alias, "pid": p.PID, "cid": p.CID, "state": p.InsuranceState(at), "at": at, "categories": cats, "enrollments": enr, "deceased_on": p.Deceased}
}

func atParam(r *http.Request, a *Admin) (string, *apiErr) {
	at := r.URL.Query().Get("at")
	if at == "" {
		return "", nil
	}
	if !validDate(at) {
		return "", bad(400, "SIM_BAD_PARAMETER", "at trebuie sa fie YYYY-MM-DD")
	}
	return at, nil
}

func (a *Admin) personsList(r *http.Request, _ string) (int, any, *apiErr) {
	gen, _ := a.St.ActiveGeneration(r.Context())
	at, e := atParam(r, a)
	if e != nil {
		return 0, nil, e
	}
	snap, err := a.loadSnap(r.Context(), gen.ID)
	if err != nil {
		return 0, nil, bad(500, "SIM_INTERNAL", "Eroare interna")
	}
	if at == "" {
		sim, _ := a.St.SimNow(r.Context(), gen.ID)
		at = a.St.CivilDate(sim)
	}
	var aliases []string
	for k := range snap.Persons {
		aliases = append(aliases, k)
	}
	sortStrings(aliases)
	var items []any
	for _, k := range aliases {
		items = append(items, personView(snap.Persons[k], at))
	}
	return 200, map[string]any{"items": items, "next_cursor": nil}, nil
}

func (a *Admin) personGet(r *http.Request, _ string) (int, any, *apiErr) {
	gen, _ := a.St.ActiveGeneration(r.Context())
	at, e := atParam(r, a)
	if e != nil {
		return 0, nil, e
	}
	snap, err := a.loadSnap(r.Context(), gen.ID)
	if err != nil {
		return 0, nil, bad(500, "SIM_INTERNAL", "Eroare interna")
	}
	alias := r.PathValue("alias")
	if alias == "P99" {
		return 200, map[string]any{"alias": "P99", "state": 0, "note": "cheie rezervata, fara rand de persoana"}, nil
	}
	p := snap.Persons[alias]
	if p == nil {
		return 0, nil, bad(404, "SIM_NOT_FOUND", "Alias necunoscut")
	}
	if at == "" {
		sim, _ := a.St.SimNow(r.Context(), gen.ID)
		at = a.St.CivilDate(sim)
	}
	return 200, personView(p, at), nil
}

func (a *Admin) insurancePeriod(r *http.Request, trace string) (int, any, *apiErr) {
	var rq struct {
		From string `json:"from"`
		To   string `json:"to"`
	}
	if e := decodeBody(r, &rq); e != nil {
		return 0, nil, e
	}
	if !validDate(rq.From) || (rq.To != "" && !validDate(rq.To)) || (rq.To != "" && rq.To < rq.From) {
		return 0, nil, bad(422, "SIM_BAD_PERIOD", "Perioada invalida (from/to inclusiv, YYYY-MM-DD)")
	}
	gen, _ := a.St.ActiveGeneration(r.Context())
	alias := r.PathValue("alias")
	var newVer int
	err := a.St.WithTx(r.Context(), func(tx pgx.Tx) error {
		if err := store.RequireActive(r.Context(), tx, gen.ID); err != nil {
			return err
		}
		var exists bool
		if err := tx.QueryRow(r.Context(), `SELECT EXISTS (SELECT 1 FROM persons WHERE generation_id=$1 AND alias=$2)`, gen.ID, alias).Scan(&exists); err != nil || !exists {
			return errNotFound
		}
		if err := tx.QueryRow(r.Context(), `SELECT COALESCE(max(version),1)+1 FROM reference_versions WHERE generation_id=$1`, gen.ID).Scan(&newVer); err != nil {
			return err
		}
		if _, err := tx.Exec(r.Context(), `INSERT INTO reference_versions (generation_id,version,reason) VALUES ($1,$2,$3)`, gen.ID, newVer, "insurance-period "+alias); err != nil {
			return err
		}
		var to any
		if rq.To != "" {
			to = rq.To
		}
		if _, err := tx.Exec(r.Context(), `INSERT INTO insurance_periods (generation_id,alias,period,created_version) VALUES ($1,$2,daterange($3::date, ($4::date + 1), '[)'),$5)`, gen.ID, alias, rq.From, to, newVer); err != nil {
			return err
		}
		return store.Audit(r.Context(), tx, gen.ID, trace, "operator", "person.insurance_period", map[string]any{"alias": alias, "from": rq.From, "to": rq.To, "version": newVer}, nil)
	})
	if errors.Is(err, errNotFound) {
		return 0, nil, bad(404, "SIM_NOT_FOUND", "Alias necunoscut")
	}
	if err != nil {
		if strings.Contains(err.Error(), "conflicting key value violates exclusion") || strings.Contains(err.Error(), "23P01") {
			return 0, nil, bad(422, "SIM_PERIOD_OVERLAP", "Perioada se suprapune cu o acoperire existenta")
		}
		return 0, nil, bad(500, "SIM_INTERNAL", "Eroare interna")
	}
	return 201, map[string]any{"alias": alias, "reference_version": newVer}, nil
}

var errNotFound = errors.New("not found")

func (a *Admin) providers(r *http.Request, _ string) (int, any, *apiErr) {
	gen, _ := a.St.ActiveGeneration(r.Context())
	snap, err := a.loadSnap(r.Context(), gen.ID)
	if err != nil {
		return 0, nil, bad(500, "SIM_INTERNAL", "Eroare interna")
	}
	var ids []string
	for k := range snap.Providers {
		ids = append(ids, k)
	}
	sortStrings(ids)
	var items []any
	for _, id := range ids {
		p := snap.Providers[id]
		items = append(items, map[string]any{"id": p.ID, "uic": p.UIC, "name": p.Name, "insurance_house": p.House})
	}
	return 200, map[string]any{"items": items, "next_cursor": nil}, nil
}

func (a *Admin) providerContracts(r *http.Request, _ string) (int, any, *apiErr) {
	gen, _ := a.St.ActiveGeneration(r.Context())
	snap, err := a.loadSnap(r.Context(), gen.ID)
	if err != nil {
		return 0, nil, bad(500, "SIM_INTERNAL", "Eroare interna")
	}
	id := r.PathValue("id")
	if snap.Providers[id] == nil {
		return 0, nil, bad(404, "SIM_NOT_FOUND", "Furnizor necunoscut")
	}
	var cids []string
	for k, c := range snap.Contracts {
		if c.Provider == id {
			cids = append(cids, k)
		}
	}
	sortStrings(cids)
	var items []any
	for _, cid := range cids {
		c := snap.Contracts[cid]
		var phys []map[string]string
		for _, cp := range snap.ContractPhys {
			if cp.Contract == cid {
				phys = append(phys, map[string]string{"stencil": cp.Stencil, "valid_from": cp.Range.From, "valid_to": cp.Range.InclusiveEnd()})
			}
		}
		items = append(items, map[string]any{"contract": cid, "category": c.Category, "valid_from": c.Range.From, "valid_to": c.Range.InclusiveEnd(), "physicians": phys})
	}
	return 200, map[string]any{"items": items, "next_cursor": nil}, nil
}

func sortStrings(s []string) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j] < s[j-1]; j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}

// discrepancies mirrors docs/compatibility-gaps.md (D01-D08). They are local decisions
// where the sources disagree or are silent; none is an observed production behaviour.
var discrepancies = []map[string]string{
	{"id": "D01", "title": "Confirmarea sendReport: boolean in S1, xsd:int in WSDL", "decision": "Intreg pe fir: 1 receptionat, 0 refuz controlat; cod necunoscut injectabil, nu este succes", "evidence": "WSDL + S1 5.5", "test": "test_d01"},
	{"id": "D02", "title": "Raspuns nul / catalog neschimbat / feedback indisponibil", "decision": "local-v1: wrapper fara elemente Return; schema-strict: Fault SIM_D02_UNREPRESENTABLE", "evidence": "S1 vs WSDL minOccurs=1", "test": "test_d02, T07, T24"},
	{"id": "D03", "title": "Antet de sesiune OSCP_RESPONSE pe cale OCSP", "decision": "Antet exact OSCP_RESPONSE, fara alias si fara cookie", "evidence": "S1 5.1 (exemple)", "test": "test_d03"},
	{"id": "D04", "title": "Pachet periodic: CMS + ZIP + Base64", "decision": "Un singur membru .xml, CMS atasat; XML nesemnat refuzat (9102)", "evidence": "S1, Anexa A11", "test": "test_d04, T13, T14"},
	{"id": "D05", "title": "Stare numerica la prevalidare vs boolean la feedback", "decision": "Doua serializatoare; 2 nu apare niciodata in feedback", "evidence": "XSD-uri validare/raportare", "test": "test_d05"},
	{"id": "D06", "title": "Lista inscrisilor in fisierul personalizat", "decision": "Liste complete, goale si filtrate pe medic", "evidence": "PersonalizedFileMF.xsd", "test": "test_d06, T08"},
	{"id": "D07", "title": "Politica de retrimitere si ordinea erorilor", "decision": "Politica izolata in reguli YAML; prevalidarea nu modifica lista permanenta", "evidence": "S1 (nespecificat)", "test": "test_d07, T11, T12, T15"},
	{"id": "D08", "title": "Starea -1 fara text de eroare in GetInsuredResponse", "decision": "Se respecta XSD; detaliul apare doar in jurnalul administrativ", "evidence": "GetInsuredResponse.xsd", "test": "test_d08, T06"},
}

package card

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
)

func newTrace() string { return "sim-" + strings.ReplaceAll(uuid.NewString(), "-", "")[:20] }

type handler func(r *http.Request, c *Call, body []byte) (int, any, *Error)

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// Handler is the agent listener (local project protocol, api/card.openapi.yaml).
func (s *Service) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /livez", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]string{"status": "live", "service": "card-agent", "banner": "SIMULATOR LOCAL · DATE SINTETICE"})
	})
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		if _, err := s.St.ActiveGeneration(ctx); err != nil {
			writeJSON(w, 503, map[string]string{"status": "not_ready"})
			return
		}
		writeJSON(w, 200, map[string]string{"status": "ready"})
	})
	mux.HandleFunc("OPTIONS /v1/{rest...}", s.preflight)
	mux.HandleFunc("GET /v1/readers", s.guard("readers", s.readers))
	mux.HandleFunc("GET /v1/readers/{id}/card", s.guard("card", s.cardGet))
	mux.HandleFunc("GET /v1/readers/{id}/pending", s.guard("pending", s.pending))
	mux.HandleFunc("POST /v1/readers/{id}/authenticate", s.guard("authenticate", s.authenticate))
	mux.HandleFunc("POST /v1/readers/{id}/sign-service", s.guard("sign-service", s.sign))
	mux.HandleFunc("POST /v1/readers/{id}/logout", s.guard("logout", s.logout))
	mux.HandleFunc("POST /v1/readers/{id}/reconcile", s.guard("reconcile", s.reconcile))
	mux.HandleFunc("POST /v1/artifacts/verify", s.guard("verify", s.verify))
	return mux
}

// preflight answers CORS only for a declared origin, with that exact origin (never "*").
func (s *Service) preflight(w http.ResponseWriter, r *http.Request) {
	origin := r.Header.Get("Origin")
	if !s.HostAllowed(r.Host) || origin == "" || !s.OriginAllowed(origin) {
		writeJSON(w, 403, map[string]any{"code": "SIM_ORIGIN_FORBIDDEN", "message": "Origine sau gazda neasteptata", "details": map[string]any{}})
		return
	}
	h := w.Header()
	h.Set("Access-Control-Allow-Origin", origin)
	h.Set("Vary", "Origin")
	h.Set("Access-Control-Allow-Methods", "GET, POST")
	h.Set("Access-Control-Allow-Headers", "Authorization, Content-Type")
	h.Set("Access-Control-Max-Age", "60")
	w.WriteHeader(204)
}

// guard enforces Host/Origin/pairing before any handler and records the request.
func (s *Service) guard(op string, h handler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		started := time.Now()
		c := &Call{Trace: newTrace()}
		status, outcome, class := 0, "ok", ""
		var detail string
		defer func() {
			s.record(c, op, status, outcome, class, detail, started)
		}()
		respond := func(st int, payload any, e *Error) {
			if e != nil {
				status, outcome, class, detail = e.Status, "business", e.Code, e.Message
				if e.Status == 403 || (e.Status == 401 && strings.HasPrefix(e.Code, "SIM_PAIRING")) {
					outcome = "http_error"
				}
				d := e.Details
				if d == nil {
					d = map[string]any{}
				}
				w.Header().Set("X-Sim-Trace-Id", c.Trace)
				writeJSON(w, e.Status, map[string]any{"code": e.Code, "message": e.Message, "trace_id": c.Trace, "simulated": true, "details": d})
				return
			}
			status = st
			w.Header().Set("X-Sim-Trace-Id", c.Trace)
			writeJSON(w, st, payload)
		}
		if !s.HostAllowed(r.Host) {
			respond(0, nil, fail(403, "SIM_HOST_FORBIDDEN", "Gazda cererii nu este declarata pentru acest agent"))
			return
		}
		origin := r.Header.Get("Origin")
		if origin == "" || !s.OriginAllowed(origin) {
			respond(0, nil, fail(403, "SIM_ORIGIN_FORBIDDEN", "Origine lipsa sau nedeclarata"))
			return
		}
		w.Header().Set("Access-Control-Allow-Origin", origin)
		w.Header().Add("Vary", "Origin")
		gen, err := s.St.ActiveGeneration(r.Context())
		if err != nil {
			respond(0, nil, fail(503, "SIM_NO_ACTIVE_GENERATION", "Nu exista un set de date activ"))
			return
		}
		c.Gen = gen.ID
		tok, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok {
			respond(0, nil, fail(401, "SIM_PAIRING_INVALID", "Token de imperechere lipsa sau invalid"))
			return
		}
		if e := s.CheckPairing(r.Context(), gen.ID, tok, origin); e != nil {
			respond(0, nil, e)
			return
		}
		var body []byte
		if r.Method == http.MethodPost {
			r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
			b, err := io.ReadAll(r.Body)
			if err != nil {
				respond(0, nil, fail(413, "SIM_BODY_TOO_LARGE", "Corp prea mare"))
				return
			}
			body = b
			if e := rejectSecrets(body); e != nil {
				respond(0, nil, e)
				return
			}
		}
		st, payload, e := h(r, c, body)
		respond(st, payload, e)
	}
}

// rejectSecrets refuses any body that tries to carry a PIN-like secret.
func rejectSecrets(body []byte) *Error {
	if len(bytes.TrimSpace(body)) == 0 {
		return nil
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(body, &m); err != nil {
		return nil // reported later as a bad request by the strict decoder
	}
	for k := range m {
		switch strings.ToLower(k) {
		case "pin", "puk", "password", "passcode", "secret":
			return fail(400, "SIM_PIN_NOT_ACCEPTED", "Simulatorul nu primeste si nu stocheaza PIN-uri; rezultatul PIN provine din scenariu")
		}
	}
	return nil
}

func decode(body []byte, v any) *Error {
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		if errors.Is(err, io.EOF) {
			return fail(400, "SIM_BAD_REQUEST", "Corp JSON lipsa")
		}
		return fail(400, "SIM_BAD_REQUEST", "Corp JSON invalid")
	}
	if dec.More() {
		return fail(400, "SIM_BAD_REQUEST", "Corp JSON invalid")
	}
	return nil
}

// record writes the redacted request log row and the JSON log line. It never sees
// tokens, sessions, artifacts or request bodies.
func (s *Service) record(c *Call, op string, status int, outcome, class, detail string, started time.Time) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var gen any
	var simNow *time.Time
	if c.Gen != 0 {
		gen = c.Gen
		if t, err := s.St.SimNow(ctx, c.Gen); err == nil {
			simNow = &t
		}
	}
	dur := int(time.Since(started) / time.Millisecond)
	_, err := s.St.Pool.Exec(ctx, `INSERT INTO requests (trace_id,generation_id,at_sim,service,operation,http_status,outcome,error_class,duration_ms,fault_id,detail)
		VALUES ($1,$2,$3,'card',$4,$5,$6,NULLIF($7,''),$8,NULLIF($9,''),NULLIF($10,''))`, c.Trace, gen, simNow, op, status, outcome, class, dur, c.FaultID, detail)
	if err != nil && s.Log != nil {
		s.Log.Error("jurnalul de cereri card nu a putut fi scris", "trace_id", c.Trace, "err", err.Error())
	}
	if s.Log != nil {
		s.Log.Info("cerere", "trace_id", c.Trace, "generation", c.Gen, "service", "card", "operation", op, "outcome", outcome, "status", status,
			"error_code", class, "duration_ms", dur, "fault_id", c.FaultID)
	}
}

// ---------------------------------------------------------------------- handlers

func (s *Service) readers(r *http.Request, c *Call, _ []byte) (int, any, *Error) {
	rs, e := s.Readers(r.Context(), c.Gen)
	if e != nil {
		return 0, nil, e
	}
	type item struct {
		ID           string   `json:"id"`
		Label        string   `json:"label"`
		State        string   `json:"state"`
		Connected    bool     `json:"connected"`
		Network      string   `json:"network"`
		CardPresent  bool     `json:"card_present"`
		Capabilities []string `json:"capabilities"`
		Simulated    bool     `json:"simulated"`
	}
	items := []item{}
	for _, v := range rs {
		items = append(items, item{v.ID, v.Label, v.State, v.Connected, v.Network, v.CardPresent, v.Capabilities, true})
	}
	return 200, map[string]any{"items": items, "generation_id": c.Gen}, nil
}

func (s *Service) cardGet(r *http.Request, c *Call, _ []byte) (int, any, *Error) {
	v, e := s.Reader(r.Context(), c.Gen, r.PathValue("id"))
	if e != nil {
		return 0, nil, e
	}
	out := map[string]any{"simulated": true, "reader_id": v.ID, "reader_state": v.State, "card_present": v.CardPresent, "insertion_generation": v.InsertionSeq, "generation_id": c.Gen}
	if v.Card != nil && v.Connected {
		out["card_state"], out["card_alias"], out["card_kind"], out["insertion_id"] = v.Card.State, v.Card.Alias, v.Card.Kind, v.InsertionID
	}
	return 200, out, nil
}

func (s *Service) pending(r *http.Request, c *Call, _ []byte) (int, any, *Error) {
	if _, e := s.Reader(r.Context(), c.Gen, r.PathValue("id")); e != nil {
		return 0, nil, e
	}
	l, e := s.LocalServices(r.Context(), c.Gen, r.PathValue("id"))
	if e != nil {
		return 0, nil, e
	}
	return 200, map[string]any{"items": l, "simulated": true}, nil
}

func (s *Service) authenticate(r *http.Request, c *Call, body []byte) (int, any, *Error) {
	var in AuthIn
	if e := decode(body, &in); e != nil {
		return 0, nil, e
	}
	out, e := s.Authenticate(r.Context(), c, r.PathValue("id"), in)
	if e != nil {
		return 0, nil, e
	}
	return 200, out, nil
}

func (s *Service) sign(r *http.Request, c *Call, body []byte) (int, any, *Error) {
	var in SignIn
	if e := decode(body, &in); e != nil {
		return 0, nil, e
	}
	out, st, e := s.SignService(r.Context(), c, r.PathValue("id"), in)
	if e != nil {
		return 0, nil, e
	}
	return st, out, nil
}

func (s *Service) logout(r *http.Request, c *Call, body []byte) (int, any, *Error) {
	var in LogoutIn
	if e := decode(body, &in); e != nil {
		return 0, nil, e
	}
	out, e := s.Logout(r.Context(), c, r.PathValue("id"), in)
	if e != nil {
		return 0, nil, e
	}
	return 200, out, nil
}

func (s *Service) reconcile(r *http.Request, c *Call, body []byte) (int, any, *Error) {
	var in ReconcileIn
	if e := decode(body, &in); e != nil {
		return 0, nil, e
	}
	out, e := s.Reconcile(r.Context(), c, r.PathValue("id"), in)
	if e != nil {
		return 0, nil, e
	}
	return 200, out, nil
}

func (s *Service) verify(r *http.Request, c *Call, body []byte) (int, any, *Error) {
	var in VerifyIn
	if e := decode(body, &in); e != nil {
		return 0, nil, e
	}
	out, e := s.Verify(r.Context(), c, in)
	if e != nil {
		return 0, nil, e
	}
	return 200, out, nil
}

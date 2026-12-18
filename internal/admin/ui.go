package admin

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// UI sessions (spec 11): a Secure/HttpOnly/SameSite=Strict cookie plus a CSRF value that
// the page keeps in memory only. The pasted token is verified once and never stored.

const uiCookie = "pias_ui"

type uiSession struct {
	Role    role
	CSRF    string
	Expires time.Time
}

func sha(b string) []byte {
	h := sha256.Sum256([]byte(b))
	return h[:]
}

func randB64(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

func roleName(r role) string {
	switch r {
	case roleOperator:
		return "operator"
	case roleViewer:
		return "viewer"
	}
	return ""
}

// cookieSession resolves the UI cookie of a request, if any.
func (a *Admin) cookieSession(r *http.Request) *uiSession {
	c, err := r.Cookie(uiCookie)
	if err != nil || len(c.Value) < 20 || len(c.Value) > 128 {
		return nil
	}
	var role string
	var csrf string
	var exp time.Time
	err = a.St.Pool.QueryRow(r.Context(), `SELECT role, csrf, expires_real FROM ui_sessions WHERE id_digest=$1`, sha(c.Value)).Scan(&role, &csrf, &exp)
	if err != nil || time.Now().After(exp) {
		return nil
	}
	s := &uiSession{CSRF: csrf, Expires: exp}
	switch role {
	case "operator":
		s.Role = roleOperator
	case "viewer":
		s.Role = roleViewer
	default:
		return nil
	}
	return s
}

// principal returns the caller's role. A Bearer token wins; otherwise the UI cookie.
func (a *Admin) principal(r *http.Request) (role, *uiSession) {
	if h := r.Header.Get("Authorization"); h != "" {
		return a.bearerRole(h), nil
	}
	if s := a.cookieSession(r); s != nil {
		return s.Role, s
	}
	return roleNone, nil
}

// csrfOK checks the CSRF header and the same-origin Origin of a cookie-authenticated mutation.
func csrfOK(r *http.Request, s *uiSession) bool {
	got := r.Header.Get("X-CSRF-Token")
	if len(got) == 0 || subtle.ConstantTimeCompare([]byte(got), []byte(s.CSRF)) != 1 {
		return false
	}
	return r.Header.Get("Origin") == "https://"+r.Host
}

// ---- login rate limit (in memory, per process)

var (
	failMu sync.Mutex
	fails  []time.Time
)

func tooManyFails() bool {
	failMu.Lock()
	defer failMu.Unlock()
	cut := time.Now().Add(-time.Minute)
	keep := fails[:0]
	for _, t := range fails {
		if t.After(cut) {
			keep = append(keep, t)
		}
	}
	fails = keep
	return len(fails) >= 10
}

func noteFail() {
	failMu.Lock()
	fails = append(fails, time.Now())
	failMu.Unlock()
}

func (a *Admin) sessionInfo(rl role, s *uiSession) map[string]any {
	m := map[string]any{"banner": Banner, "role": roleName(rl), "profile": a.Cfg.Profile, "version": a.Version, "contracts_revision": a.Commit}
	if s != nil {
		m["csrf_token"] = s.CSRF
		m["expires_at"] = s.Expires.UTC().Format(time.RFC3339)
	}
	return m
}

func (a *Admin) sessionLogin(w http.ResponseWriter, r *http.Request) {
	trace := newTrace()
	if o := r.Header.Get("Origin"); o != "" && o != "https://"+r.Host {
		writeErr(w, trace, bad(403, "SIM_CSRF", "Origine neasteptata"))
		return
	}
	if tooManyFails() {
		writeErr(w, trace, bad(429, "SIM_TOO_MANY_ATTEMPTS", "Prea multe incercari esuate; reincearca peste un minut"))
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	var rq struct {
		Token string `json:"token"`
	}
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&rq); err != nil || rq.Token == "" {
		writeErr(w, trace, bad(400, "SIM_BAD_JSON", "Corp JSON invalid: este necesar campul token"))
		return
	}
	eq := func(x string) bool { return len(x) > 0 && subtle.ConstantTimeCompare([]byte(rq.Token), []byte(x)) == 1 }
	var rl role
	switch {
	case eq(a.Operator):
		rl = roleOperator
	case eq(a.Viewer):
		rl = roleViewer
	default:
		noteFail()
		time.Sleep(300 * time.Millisecond)
		writeErr(w, trace, bad(401, "SIM_UNAUTHENTICATED", "Token invalid"))
		return
	}
	id, csrf := randB64(32), randB64(24)
	exp := time.Now().Add(a.Cfg.UISessionTTL)
	if _, err := a.St.Pool.Exec(r.Context(), `INSERT INTO ui_sessions (id_digest, role, csrf, expires_real) VALUES ($1,$2,$3,$4)`, sha(id), roleName(rl), csrf, exp); err != nil {
		writeErr(w, trace, bad(500, "SIM_INTERNAL", "Eroare interna"))
		return
	}
	go a.pruneSessions()
	http.SetCookie(w, &http.Cookie{Name: uiCookie, Value: id, Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode, Expires: exp, MaxAge: int(a.Cfg.UISessionTTL.Seconds())})
	w.Header().Set("X-Sim-Trace-Id", trace)
	writeJSON(w, 201, a.sessionInfo(rl, &uiSession{CSRF: csrf, Expires: exp}))
}

func (a *Admin) sessionGet(w http.ResponseWriter, r *http.Request) {
	trace := newTrace()
	rl, s := a.principal(r)
	if rl == roleNone {
		writeErr(w, trace, bad(401, "SIM_UNAUTHENTICATED", "Nu exista o sesiune activa"))
		return
	}
	w.Header().Set("X-Sim-Trace-Id", trace)
	writeJSON(w, 200, a.sessionInfo(rl, s))
}

func (a *Admin) sessionLogout(w http.ResponseWriter, r *http.Request) {
	trace := newTrace()
	rl, s := a.principal(r)
	if rl == roleNone {
		writeErr(w, trace, bad(401, "SIM_UNAUTHENTICATED", "Nu exista o sesiune activa"))
		return
	}
	if s != nil {
		if !csrfOK(r, s) {
			writeErr(w, trace, bad(403, "SIM_CSRF", "Protectia CSRF a respins cererea"))
			return
		}
		if c, err := r.Cookie(uiCookie); err == nil {
			_, _ = a.St.Pool.Exec(r.Context(), `DELETE FROM ui_sessions WHERE id_digest=$1`, sha(c.Value))
		}
	}
	http.SetCookie(w, &http.Cookie{Name: uiCookie, Value: "", Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: -1})
	w.Header().Set("X-Sim-Trace-Id", trace)
	w.WriteHeader(204)
}

func (a *Admin) pruneSessions() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, _ = a.St.Pool.Exec(ctx, `DELETE FROM ui_sessions WHERE expires_real < now()`)
}

// ---- static UI

const csp = "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data:; connect-src 'self'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'"

func secureHeaders(h http.Header) {
	h.Set("Content-Security-Policy", csp)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Cache-Control", "no-store")
}

// uiHandler serves the built React bundle with an SPA fallback to index.html.
func (a *Admin) uiHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		secureHeaders(w.Header())
		dir := a.Cfg.WebDir
		index := filepath.Join(dir, "index.html")
		if _, err := os.Stat(index); err != nil {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(Banner + "\nInterfata nu este construita in aceasta imagine (rulati make web-build si make build).\n"))
			return
		}
		rel := strings.TrimPrefix(path.Clean("/"+strings.TrimPrefix(r.URL.Path, "/ui")), "/")
		if rel != "" && !strings.HasPrefix(rel, "..") {
			full := filepath.Join(dir, filepath.FromSlash(rel))
			if st, err := os.Stat(full); err == nil && !st.IsDir() {
				http.ServeFile(w, r, full)
				return
			}
			if strings.Contains(path.Base(rel), ".") { // a missing asset must not fall back to the page
				http.NotFound(w, r)
				return
			}
		}
		http.ServeFile(w, r, index)
	})
}

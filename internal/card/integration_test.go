package card

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/agilegeeks/pias-simulator/internal/faults"
	"github.com/agilegeeks/pias-simulator/internal/testutil"
)

func newSvc(t *testing.T) (*Service, *testutil.Env, context.Context) {
	t.Helper()
	env := testutil.New(t)
	ctx := context.Background()
	cfg := DefaultConfig(env.Cfg.Location)
	return &Service{St: env.St, Faults: &faults.Engine{St: env.St, MaxLatency: 5 * time.Second}, Cfg: cfg}, env, ctx
}

func ev(t *testing.T, s *Service, ctx context.Context, gen int64, typ, alias string) *ReaderView {
	t.Helper()
	v, e := s.ApplyEvent(ctx, gen, "reader-1", Event{Type: typ, CardAlias: alias}, "test", "tr")
	if e != nil {
		t.Fatalf("%s: %v", typ, e)
	}
	return v
}

func code(e *Error) string {
	if e == nil {
		return ""
	}
	return e.Code
}

func login(t *testing.T, s *Service, ctx context.Context, gen int64, ins string) *AuthOut {
	t.Helper()
	out, e := s.Authenticate(ctx, &Call{Gen: gen, Trace: "t"}, "reader-1", AuthIn{InsertionID: ins, Context: "test"})
	if e != nil {
		t.Fatalf("authenticate: %v", e)
	}
	return out
}

func signIn(sess, ins, svc string) SignIn {
	return SignIn{Session: sess, InsertionID: ins, ServiceID: svc, PatientAlias: "P01", PhysicianStencil: "SIM001", Digest: strings.Repeat("b", 64)}
}

func TestCardLifecycleAndArtifactBinding(t *testing.T) {
	s, env, ctx := newSvc(t)
	gen := env.Gen
	if _, e := s.ApplyEvent(ctx, gen, "reader-1", Event{Type: "insert", CardAlias: "CARD-NEVER-ISSUED"}, "t", ""); code(e) != "SIM_CARD_NOT_ISSUED" {
		t.Fatalf("card neemis: %v", e)
	}
	v := ev(t, s, ctx, gen, "insert", "CARD-P01")
	if v.State != StateInserted || v.InsertionID == "" {
		t.Fatalf("stare dupa inserare: %+v", v)
	}
	a := login(t, s, ctx, gen, v.InsertionID)
	c := &Call{Gen: gen, Trace: "t"}
	out, st, e := s.SignService(ctx, c, "reader-1", signIn(a.Session, v.InsertionID, "SVC-1"))
	if e != nil || st != 200 {
		t.Fatalf("semnare: %v %d", e, st)
	}
	art := out.(*SignOut)
	if !art.Simulated || art.GenerationID != gen || art.InsertionID != v.InsertionID || art.CardAlias != "CARD-P01" || art.ServiceID != "SVC-1" || art.Digest != strings.Repeat("b", 64) {
		t.Fatalf("artefact nelegat de datele cerute: %+v", art)
	}
	// replay is idempotent and does not create a second artifact
	out2, _, e := s.SignService(ctx, c, "reader-1", signIn(a.Session, v.InsertionID, "SVC-1"))
	if e != nil || out2.(*SignOut).Artifact != art.Artifact || !out2.(*SignOut).Replayed {
		t.Fatalf("replay: %v %+v", e, out2)
	}
	var n int
	_ = env.St.Pool.QueryRow(ctx, `SELECT count(*) FROM card_artifacts WHERE generation_id=$1`, gen).Scan(&n)
	if n != 1 {
		t.Fatalf("artefacte: %d", n)
	}
	// the same service with another digest conflicts
	bad := signIn(a.Session, v.InsertionID, "SVC-1")
	bad.Digest = strings.Repeat("c", 64)
	if _, _, e := s.SignService(ctx, c, "reader-1", bad); code(e) != "SIM_SERVICE_CONFLICT" {
		t.Fatalf("conflict: %v", e)
	}
	// wrong patient / inactive physician
	wp := signIn(a.Session, v.InsertionID, "SVC-2")
	wp.PatientAlias = "P02"
	if _, _, e := s.SignService(ctx, c, "reader-1", wp); code(e) != "SIM_PATIENT_MISMATCH" {
		t.Fatalf("pacient: %v", e)
	}
	wph := signIn(a.Session, v.InsertionID, "SVC-3")
	wph.PhysicianStencil = "NOPE"
	if _, _, e := s.SignService(ctx, c, "reader-1", wph); code(e) != "SIM_PHYSICIAN_NOT_ACTIVE" {
		t.Fatalf("medic: %v", e)
	}
	// verifier accepts only what this generation produced
	if r, _ := s.Verify(ctx, c, VerifyIn{Artifact: art.Artifact, ServiceID: "SVC-1", Digest: art.Digest}); r["valid"] != true {
		t.Fatalf("verificator: %v", r)
	}
	if r, _ := s.Verify(ctx, c, VerifyIn{Artifact: "SIMCARD-1.forged-value", ServiceID: "SVC-1", Digest: art.Digest}); r["valid"] != false {
		t.Fatalf("verificator a acceptat o valoare falsa: %v", r)
	}
}

func TestRemovalDuringSigningLeavesNoArtifactAndInvalidatesSession(t *testing.T) {
	s, env, ctx := newSvc(t)
	gen := env.Gen
	v := ev(t, s, ctx, gen, "insert", "CARD-P01")
	a := login(t, s, ctx, gen, v.InsertionID)
	// the card is pulled in the signing window by an armed card_action fault
	if err := s.Faults.Arm(ctx, gen, faults.Rule{ID: "pull", Phase: faults.PhaseCardAction, Match: faults.Match{Service: "card", Operation: "sign-service"},
		Effect: faults.Effect{Type: "card_removed"}, MaxHits: ptr(1), Enabled: true}); err != nil {
		t.Fatal(err)
	}
	_, _, e := s.SignService(ctx, &Call{Gen: gen, Trace: "t1"}, "reader-1", signIn(a.Session, v.InsertionID, "SVC-9"))
	if code(e) != "SIM_CARD_ABSENT" {
		t.Fatalf("asteptat SIM_CARD_ABSENT, primit %v", e)
	}
	var n int
	_ = env.St.Pool.QueryRow(ctx, `SELECT count(*) FROM card_artifacts WHERE generation_id=$1`, gen).Scan(&n)
	if n != 0 {
		t.Fatal("exista artefact dupa scoaterea cardului")
	}
	// re-insert: new ID, old session is dead
	v2 := ev(t, s, ctx, gen, "insert", "CARD-P01")
	if v2.InsertionID == v.InsertionID || v2.InsertionSeq != v.InsertionSeq+1 {
		t.Fatalf("ID de inserare reutilizat: %s %s", v.InsertionID, v2.InsertionID)
	}
	_, _, e = s.SignService(ctx, &Call{Gen: gen, Trace: "t2"}, "reader-1", signIn(a.Session, v2.InsertionID, "SVC-9"))
	if code(e) != "SIM_SESSION_INVALID" {
		t.Fatalf("sesiune veche: %v", e)
	}
	_, _, e = s.SignService(ctx, &Call{Gen: gen, Trace: "t3"}, "reader-1", signIn(a.Session, v.InsertionID, "SVC-9"))
	if code(e) != "SIM_SESSION_INVALID" && code(e) != "SIM_INSERTION_STALE" {
		t.Fatalf("ID vechi: %v", e)
	}
}

func ptr[T any](v T) *T { return &v }

func TestThreeWrongPinsBlockAndOnlyAdminResetUnblocks(t *testing.T) {
	s, env, ctx := newSvc(t)
	gen := env.Gen
	v := ev(t, s, ctx, gen, "insert", "CARD-P01")
	ev(t, s, ctx, gen, "pin_wrong", "")
	var last *Error
	var codes []string
	for i := 0; i < 3; i++ {
		_, last = s.Authenticate(ctx, &Call{Gen: gen, Trace: "t"}, "reader-1", AuthIn{InsertionID: v.InsertionID, Context: "x"})
		codes = append(codes, code(last))
	}
	if strings.Join(codes, ",") != "SIM_PIN_WRONG,SIM_PIN_WRONG,SIM_CARD_BLOCKED" {
		t.Fatalf("secventa: %v", codes)
	}
	ev(t, s, ctx, gen, "pin_ok", "")
	if _, e := s.Authenticate(ctx, &Call{Gen: gen, Trace: "t"}, "reader-1", AuthIn{InsertionID: v.InsertionID, Context: "x"}); code(e) != "SIM_CARD_BLOCKED" {
		t.Fatalf("cardul blocat trebuie sa ramana blocat si cu pin_ok: %v", e)
	}
	// removal and re-insertion do not unblock it
	ev(t, s, ctx, gen, "remove", "")
	v = ev(t, s, ctx, gen, "insert", "CARD-P01")
	if _, e := s.Authenticate(ctx, &Call{Gen: gen, Trace: "t"}, "reader-1", AuthIn{InsertionID: v.InsertionID, Context: "x"}); code(e) != "SIM_CARD_BLOCKED" {
		t.Fatalf("scoaterea nu deblocheaza: %v", e)
	}
	ev(t, s, ctx, gen, "reset_card", "")
	login(t, s, ctx, gen, v.InsertionID)
}

func TestExpiredAndInactiveCards(t *testing.T) {
	s, env, ctx := newSvc(t)
	gen := env.Gen
	v := ev(t, s, ctx, gen, "insert", "CARD-P05")
	if _, e := s.Authenticate(ctx, &Call{Gen: gen, Trace: "t"}, "reader-1", AuthIn{InsertionID: v.InsertionID, Context: "x"}); code(e) != "SIM_CARD_EXPIRED" {
		t.Fatalf("expirat: %v", e)
	}
	ev(t, s, ctx, gen, "remove", "")
	v = ev(t, s, ctx, gen, "insert", "CARD-P07")
	if _, e := s.Authenticate(ctx, &Call{Gen: gen, Trace: "t"}, "reader-1", AuthIn{InsertionID: v.InsertionID, Context: "x"}); code(e) != "SIM_CARD_INACTIVE" {
		t.Fatalf("inactiv: %v", e)
	}
}

func TestSessionExpiresWithSimulatedClockAndDisconnectInvalidates(t *testing.T) {
	s, env, ctx := newSvc(t)
	gen := env.Gen
	v := ev(t, s, ctx, gen, "insert", "CARD-P01")
	a := login(t, s, ctx, gen, v.InsertionID)
	if _, err := env.St.Pool.Exec(ctx, `UPDATE scenario_clock SET sim_time=sim_time + interval '6 minutes' WHERE generation_id=$1`, gen); err != nil {
		t.Fatal(err)
	}
	if _, _, e := s.SignService(ctx, &Call{Gen: gen, Trace: "t"}, "reader-1", signIn(a.Session, v.InsertionID, "S1")); code(e) != "SIM_SESSION_EXPIRED" {
		t.Fatalf("expirare: %v", e)
	}
	a = login(t, s, ctx, gen, v.InsertionID)
	ev(t, s, ctx, gen, "disconnect", "")
	if _, _, e := s.SignService(ctx, &Call{Gen: gen, Trace: "t"}, "reader-1", signIn(a.Session, v.InsertionID, "S2")); code(e) != "SIM_READER_DISCONNECTED" {
		t.Fatalf("deconectat: %v", e)
	}
	v2 := ev(t, s, ctx, gen, "connect", "")
	if v2.InsertionID == v.InsertionID || v2.State != StateInserted {
		t.Fatalf("reconectarea trebuie sa produca o inserare noua si sa ceara autentificare: %+v", v2)
	}
}

func TestConcurrentRequestsGetReaderBusy(t *testing.T) {
	s, env, ctx := newSvc(t)
	gen := env.Gen
	v := ev(t, s, ctx, gen, "insert", "CARD-P01")
	a := login(t, s, ctx, gen, v.InsertionID)
	if err := s.Faults.Arm(ctx, gen, faults.Rule{ID: "slow", Phase: faults.PhaseCardAction, Match: faults.Match{Service: "card", Operation: "sign-service"},
		Effect: faults.Effect{Type: "latency", LatencyMs: 1200}, MaxHits: ptr(1), Enabled: true}); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	wg.Add(1)
	var firstErr *Error
	go func() {
		defer wg.Done()
		_, _, firstErr = s.SignService(ctx, &Call{Gen: gen, Trace: "slow"}, "reader-1", signIn(a.Session, v.InsertionID, "SLOW"))
	}()
	time.Sleep(400 * time.Millisecond)
	_, _, e := s.SignService(ctx, &Call{Gen: gen, Trace: "second"}, "reader-1", signIn(a.Session, v.InsertionID, "OTHER"))
	if code(e) != "SIM_READER_BUSY" || e.Status != 409 {
		t.Fatalf("asteptat 409 SIM_READER_BUSY: %v", e)
	}
	wg.Wait()
	if firstErr != nil {
		t.Fatalf("prima cerere trebuia sa reuseasca: %v", firstErr)
	}
}

func TestOfflineDeferralAndSingleReconciliation(t *testing.T) {
	s, env, ctx := newSvc(t)
	gen := env.Gen
	v := ev(t, s, ctx, gen, "insert", "CARD-P01")
	a := login(t, s, ctx, gen, v.InsertionID)
	ev(t, s, ctx, gen, "network_loss", "")
	c := &Call{Gen: gen, Trace: "t"}
	for i := 0; i < 2; i++ { // repeated offline attempts keep exactly one pending service
		out, st, e := s.SignService(ctx, c, "reader-1", signIn(a.Session, v.InsertionID, "OFF-1"))
		if e != nil || st != 202 || out.(*PendingOut).Code != "SIM_CARD_OFFLINE_DEFERRED" {
			t.Fatalf("offline: %v %d %+v", e, st, out)
		}
	}
	var art, pend int
	_ = env.St.Pool.QueryRow(ctx, `SELECT count(*) FROM card_artifacts WHERE generation_id=$1`, gen).Scan(&art)
	_ = env.St.Pool.QueryRow(ctx, `SELECT count(*) FROM card_local_services WHERE generation_id=$1 AND status='pending_reconciliation'`, gen).Scan(&pend)
	if art != 0 || pend != 1 {
		t.Fatalf("artefacte=%d in asteptare=%d", art, pend)
	}
	if _, e := s.Reconcile(ctx, c, "reader-1", ReconcileIn{ServiceID: "OFF-1"}); code(e) != "SIM_NETWORK_UNAVAILABLE" {
		t.Fatalf("reconciliere fara conectivitate: %v", e)
	}
	ev(t, s, ctx, gen, "network_return", "")
	if _, _, e := s.SignService(ctx, c, "reader-1", signIn(a.Session, v.InsertionID, "OFF-1")); code(e) != "SIM_RECONCILIATION_REQUIRED" {
		t.Fatalf("revenirea conectivitatii nu transforma automat serviciul: %v", e)
	}
	r1, e := s.Reconcile(ctx, c, "reader-1", ReconcileIn{ServiceID: "OFF-1"})
	if e != nil || r1.Via != "reconciliation" || r1.Replayed {
		t.Fatalf("reconciliere: %v %+v", e, r1)
	}
	r2, e := s.Reconcile(ctx, c, "reader-1", ReconcileIn{ServiceID: "OFF-1"})
	if e != nil || r2.Artifact != r1.Artifact || !r2.Replayed {
		t.Fatalf("a doua reconciliere trebuie sa returneze acelasi artefact: %v %+v", e, r2)
	}
	_ = env.St.Pool.QueryRow(ctx, `SELECT count(*) FROM card_artifacts WHERE generation_id=$1`, gen).Scan(&art)
	if art != 1 {
		t.Fatalf("dubluri dupa reconciliere: %d", art)
	}
}

func TestPairingBoundToOriginAndResetInvalidates(t *testing.T) {
	s, env, ctx := newSvc(t)
	gen := env.Gen
	if _, e := s.CreatePairing(ctx, gen, "https://evil.example"); code(e) != "SIM_ORIGIN_NOT_DECLARED" {
		t.Fatalf("origine nedeclarata: %v", e)
	}
	p, e := s.CreatePairing(ctx, gen, "https://localhost:3000")
	if e != nil {
		t.Fatal(e)
	}
	if e := s.CheckPairing(ctx, gen, p.Token, "https://localhost:3000"); e != nil {
		t.Fatalf("token valid: %v", e)
	}
	s.Cfg.AllowedOrigins = append(s.Cfg.AllowedOrigins, "https://localhost:3001")
	if e := s.CheckPairing(ctx, gen, p.Token, "https://localhost:3001"); code(e) != "SIM_PAIRING_ORIGIN_MISMATCH" {
		t.Fatalf("token legat de alta origine: %v", e)
	}
	if e := s.CheckPairing(ctx, gen+1, p.Token, "https://localhost:3000"); code(e) != "SIM_PAIRING_INVALID" {
		t.Fatalf("alta generatie: %v", e)
	}
}

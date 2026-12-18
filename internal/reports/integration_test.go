package reports

import (
	"context"
	"errors"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/agilegeeks/pias-simulator/internal/auth"
	"github.com/agilegeeks/pias-simulator/internal/contracts"
	"github.com/agilegeeks/pias-simulator/internal/rules"
	"github.com/agilegeeks/pias-simulator/internal/scenarios"
	"github.com/agilegeeks/pias-simulator/internal/testutil"
)

func newService(t *testing.T, env *testutil.Env) *Service {
	t.Helper()
	root := testutil.Root()
	m, err := contracts.LoadManifest(root + "/contracts/manifest.lock")
	if err != nil {
		t.Fatal(err)
	}
	reg, err := contracts.NewRegistry(root+"/contracts", m)
	if err != nil {
		t.Fatal(err)
	}
	raw := mustRead(t, root+"/rules/mf.yaml")
	set, err := rules.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return &Service{St: env.St, Cfg: env.Cfg, Reg: reg, Rules: func() *rules.Set { return set }}
}

func session(env *testutil.Env) *auth.Session {
	return &auth.Session{GenID: env.Gen, PrincipalID: "sim-a", ProviderID: "SIM-A", UIC: "99000001", CertFP: "x"}
}

func prepared(name string, appID string) *Prepared {
	h := sha(append([]byte(name), []byte(appID)...))
	return &Prepared{FileName: name, ReportType: "MF", ContractID: "C001", XMLHash: h, ZipHash: h, XMLSize: 10,
		Snap: ReportSnapshot{AppID: appID, StartFrom: "2026-12-01", EndTo: "2026-12-31", ContractNo: "C001", Physicians: []PhysSnap{{
			Stencil: "SIM001", ContractNo: "C001", FiscalCode: "99000001",
			Services: []SvcSnap{{AppID: "A1", PID: "0000000000001", CID: "00000000000000000001", Code: "S01", Pack: "BASE", Date: "2026-12-10", Stencil: "SIM001", Quantity: 1, Path: "/report/physician[1]/services/service[1]"}}}}}}
}

func counts(t *testing.T, env *testutil.Env) (reports, jobs int) {
	t.Helper()
	ctx := context.Background()
	if err := env.St.Pool.QueryRow(ctx, `SELECT count(*) FROM reports WHERE generation_id=$1`, env.Gen).Scan(&reports); err != nil {
		t.Fatal(err)
	}
	if err := env.St.Pool.QueryRow(ctx, `SELECT count(*) FROM report_jobs WHERE generation_id=$1`, env.Gen).Scan(&jobs); err != nil {
		t.Fatal(err)
	}
	return
}

func TestCommitRollbackLeavesNothing(t *testing.T) {
	env := testutil.New(t)
	svc := newService(t, env)
	_, fault := svc.Commit(context.Background(), session(env), prepared("MF_99000001_20261218_1000.xml", "R1"), func() error { return ErrAbort })
	if fault == nil || fault.Local != "SIM_FAULT_ABORT" {
		t.Fatalf("asteptat abort injectat, primit %+v", fault)
	}
	if r, j := counts(t, env); r != 0 || j != 0 {
		t.Fatalf("rollback incomplet: %d rapoarte, %d joburi", r, j)
	}
	var audits int
	_ = env.St.Pool.QueryRow(context.Background(), `SELECT count(*) FROM audit_events WHERE generation_id=$1 AND action LIKE 'report.%'`, env.Gen).Scan(&audits)
	if audits != 0 {
		t.Fatalf("auditul de recepție a supraviețuit rollback-ului: %d", audits)
	}
}

func TestConcurrentSameKeySingleReportAndJob(t *testing.T) {
	env := testutil.New(t)
	svc := newService(t, env)
	var wg sync.WaitGroup
	acks := make(chan int, 20)
	faults := make(chan string, 20)
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, f := svc.Commit(context.Background(), session(env), prepared("MF_99000001_20261218_1000.xml", "R1"), nil)
			if f != nil {
				faults <- f.Local
				return
			}
			acks <- res.Ack
		}()
	}
	wg.Wait()
	close(acks)
	close(faults)
	for f := range faults {
		t.Fatalf("eroare neasteptata: %s", f)
	}
	n := 0
	for a := range acks {
		n++
		if a != env.Cfg.AckReceived {
			t.Fatalf("confirmare incompatibila: %d", a)
		}
	}
	if n != 20 {
		t.Fatalf("%d confirmari", n)
	}
	if r, j := counts(t, env); r != 1 || j != 1 {
		t.Fatalf("asteptat 1/1, primit %d rapoarte si %d joburi", r, j)
	}
}

func TestFilenameConflictKeepsPreviousResult(t *testing.T) {
	env := testutil.New(t)
	svc := newService(t, env)
	if _, f := svc.Commit(context.Background(), session(env), prepared("MF_99000001_20261218_1000.xml", "R1"), nil); f != nil {
		t.Fatal(f.Local)
	}
	_, f := svc.Commit(context.Background(), session(env), prepared("MF_99000001_20261218_1000.xml", "R2"), nil)
	if f == nil || f.Local != "SIM_FILENAME_CONFLICT" {
		t.Fatalf("asteptat conflict, primit %+v", f)
	}
	var app string
	_ = env.St.Pool.QueryRow(context.Background(), `SELECT app_id FROM reports WHERE generation_id=$1`, env.Gen).Scan(&app)
	if app != "R1" {
		t.Fatalf("rezultatul anterior a fost modificat: %s", app)
	}
	if r, j := counts(t, env); r != 1 || j != 1 {
		t.Fatalf("%d/%d", r, j)
	}
}

func TestSamePayloadDifferentNameIsFlaggedPossibleDuplicate(t *testing.T) {
	env := testutil.New(t)
	svc := newService(t, env)
	a := prepared("MF_99000001_20261218_1000.xml", "R1")
	b := prepared("MF_99000001_20261218_1001.xml", "R1")
	b.XMLHash = a.XMLHash
	if _, f := svc.Commit(context.Background(), session(env), a, nil); f != nil {
		t.Fatal(f.Local)
	}
	res, f := svc.Commit(context.Background(), session(env), b, nil)
	if f != nil || !res.Possible {
		t.Fatalf("asteptat posibil duplicat: %+v %+v", res, f)
	}
	if r, j := counts(t, env); r != 2 || j != 2 {
		t.Fatalf("%d/%d", r, j)
	}
}

func newWorker(env *testutil.Env, id string) *Worker {
	return &Worker{ID: id, St: env.St, Cfg: env.Cfg}
}

func TestLeaseFencingAndRecovery(t *testing.T) {
	env := testutil.New(t)
	svc := newService(t, env)
	ctx := context.Background()
	res, f := svc.Commit(ctx, session(env), prepared("MF_99000001_20261218_1000.xml", "R1"), nil)
	if f != nil {
		t.Fatal(f.Local)
	}
	// ceasul simulat trece de due_at
	if _, err := env.St.Pool.Exec(ctx, `UPDATE scenario_clock SET sim_time=sim_time + interval '10 seconds' WHERE generation_id=$1`, env.Gen); err != nil {
		t.Fatal(err)
	}
	w1, w2 := newWorker(env, "w1"), newWorker(env, "w2")
	r1, err := w1.reserve(ctx)
	if err != nil || r1 == nil {
		t.Fatalf("w1 nu a rezervat: %v", err)
	}
	if r1.ReportID != res.ReportID || r1.Lease != 1 {
		t.Fatalf("rezervare neasteptata: %+v", r1)
	}
	// al doilea worker nu poate lua un job aflat sub lease valid
	if r, _ := w2.reserve(ctx); r != nil {
		t.Fatal("w2 a luat un job cu lease valid")
	}
	// expira lease-ul lui w1 (worker mort)
	if _, err := env.St.Pool.Exec(ctx, `UPDATE report_jobs SET lease_until=clock_timestamp()-interval '1 second' WHERE id=$1`, r1.JobID); err != nil {
		t.Fatal(err)
	}
	r2, err := w2.reserve(ctx)
	if err != nil || r2 == nil || r2.Lease != 2 || r2.Attempts != 2 {
		t.Fatalf("w2 trebuia sa preia jobul cu versiunea 2: %+v %v", r2, err)
	}
	fb := &Feedback{Result: "accepted", XML: []byte(`<report xmlns="http://www.cnas.ro/siui/2.0"/>`)}
	// worker-ul intarziat nu poate publica
	if err := w1.publish(ctx, r1, fb, nil); !errors.Is(err, ErrLostLease) {
		t.Fatalf("versiunea expirata a scris: %v", err)
	}
	if err := w2.publish(ctx, r2, fb, nil); err != nil {
		t.Fatalf("proprietarul curent nu a putut publica: %v", err)
	}
	// o a doua publicare (chiar a proprietarului) este refuzata: exact un feedback
	if err := w2.publish(ctx, r2, fb, nil); err == nil {
		t.Fatal("a doua publicare a reusit")
	}
	var outcomes, abandoned, ok int
	_ = env.St.Pool.QueryRow(ctx, `SELECT count(*) FROM report_outcomes o JOIN reports r ON r.id=o.report_id WHERE r.generation_id=$1`, env.Gen).Scan(&outcomes)
	_ = env.St.Pool.QueryRow(ctx, `SELECT count(*) FROM report_attempts WHERE job_id=$1 AND outcome='abandoned'`, r1.JobID).Scan(&abandoned)
	_ = env.St.Pool.QueryRow(ctx, `SELECT count(*) FROM report_attempts WHERE job_id=$1 AND outcome='ok'`, r1.JobID).Scan(&ok)
	if outcomes != 1 || abandoned != 1 || ok != 1 {
		t.Fatalf("outcomes=%d abandoned=%d ok=%d", outcomes, abandoned, ok)
	}
}

func TestPublishAfterResetIsRejectedAndNothingLeaks(t *testing.T) {
	env := testutil.New(t)
	svc := newService(t, env)
	ctx := context.Background()
	if _, f := svc.Commit(ctx, session(env), prepared("MF_99000001_20261218_1000.xml", "R1"), nil); f != nil {
		t.Fatal(f.Local)
	}
	_, _ = env.St.Pool.Exec(ctx, `UPDATE scenario_clock SET sim_time=sim_time + interval '10 seconds' WHERE generation_id=$1`, env.Gen)
	w := newWorker(env, "w1")
	r, err := w.reserve(ctx)
	if err != nil || r == nil {
		t.Fatalf("rezervare: %v", err)
	}
	newGen := resetTo(t, env)
	fb := &Feedback{Result: "accepted", XML: []byte(`<report xmlns="http://www.cnas.ro/siui/2.0"/>`)}
	if err := w.publish(ctx, r, fb, nil); !errors.Is(err, ErrLostLease) {
		t.Fatalf("scrierea din generatia veche a reusit: %v", err)
	}
	var n int
	_ = env.St.Pool.QueryRow(ctx, `SELECT count(*) FROM report_outcomes WHERE report_id=$1`, r.ReportID).Scan(&n)
	if n != 0 {
		t.Fatalf("contaminare intre generatii: %d rezultate", n)
	}
	// o scriere noua pe sesiunea veche este refuzata
	_, f := svc.Commit(ctx, session(env), prepared("MF_99000001_20261218_1002.xml", "R3"), nil)
	if f == nil || f.Local != "SIM_GENERATION_CHANGED" {
		t.Fatalf("sesiunea veche a putut scrie: %+v", f)
	}
	// worker-ul nu rezerva joburi din generatia noua (inexistente) si nu atinge cea veche
	if r2, _ := w.reserve(ctx); r2 != nil {
		t.Fatalf("job rezervat dupa resetare (generatia %d)", newGen)
	}
	_ = uuid.Nil
	_ = time.Second
}

func resetTo(t *testing.T, env *testutil.Env) int64 {
	t.Helper()
	g, err := scenarios.Reset(context.Background(), env.St, env.Cfg, "mf-baseline", "test", "")
	if err != nil {
		t.Fatal(err)
	}
	return g
}

func mustRead(t *testing.T, p string) []byte {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

package sipe

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/agilegeeks/pias-simulator/internal/auth"
	"github.com/agilegeeks/pias-simulator/internal/contracts"
	"github.com/agilegeeks/pias-simulator/internal/rules"
	"github.com/agilegeeks/pias-simulator/internal/scenarios"
	"github.com/agilegeeks/pias-simulator/internal/siui"
	"github.com/agilegeeks/pias-simulator/internal/testutil"
)

func newSvc(t *testing.T, scenario string) (*Service, *testutil.Env, context.Context) {
	t.Helper()
	env := testutil.New(t)
	ctx := context.Background()
	if scenario != "" && scenario != "mf-baseline" {
		gen, err := scenarios.Reset(ctx, env.St, env.Cfg, scenario, "test", "")
		if err != nil {
			t.Fatal(err)
		}
		env.Gen = gen
	}
	man, err := contracts.LoadManifest(filepath.Join(env.Cfg.ContractsDir, "manifest.lock"))
	if err != nil {
		t.Fatal(err)
	}
	reg, err := contracts.NewRegistry(env.Cfg.ContractsDir, man)
	if err != nil {
		t.Fatal(err)
	}
	rawRules, err := os.ReadFile(filepath.Join(env.Cfg.RulesDir, "mf.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	rs, err := rules.Parse(rawRules)
	if err != nil {
		t.Fatal(err)
	}
	return &Service{St: env.St, Cfg: env.Cfg, Reg: reg, Rules: func() *rules.Set { return rs }}, env, ctx
}

func sessFor(gen int64, principal, provider, uic string) *auth.Session {
	return &auth.Session{GenID: gen, PrincipalID: principal, ProviderID: provider, UIC: uic}
}

func allocBlock(t *testing.T, env *testutil.Env, ctx context.Context, provider string, qty int, online bool) SeriesRow {
	t.Helper()
	now, _ := env.St.SimNow(ctx, env.Gen)
	var row SeriesRow
	err := env.St.WithTx(ctx, func(tx pgx.Tx) error {
		var err error
		row, err = Allocate(ctx, tx, Alloc{Gen: env.Gen, Provider: provider, Category: PrescriberCategory, OrgUnit: "SIMCAS", Online: online, Quantity: qty, ValidFrom: "2026-12-01"}, now, env.Cfg.Location)
		return err
	})
	if err != nil {
		t.Fatalf("allocate: %v", err)
	}
	return row
}

func peXML(appID, series string, no int64, drugCode string) string {
	return fmt.Sprintf(`<request xmlns="%s" providerCode="99000001" providerName="Clinica SIM A" insuranceHouse="SIMCAS" contractNo="C001" contractType="MF" reportDate="2026-12-17">`+
		`<prescription AppID="%s" series="%s" no="%s" physicianStencilNo="SIM001" physicianContract="C001" physicianContractType="MF" physicianUIC="99000001" source="0" pacientType="ASIGURAT" prescriptionDate="2026-12-17" personCID="00000000000000000001" sex="1" birthdate="1990-01-01" citizenship="RO" merNo="SYNMER1" reportedOnline="1" issuedType="0" houseCallPrescription="false" physicianValidated="2">`+
		`<prescriptionDrug AppID="%sd1" pos="1" drugCode="%s" activeSubstance="SYNSUBST" dose="1" byProtocol="false" supplyType="2" issuedType="0"/>`+
		`</prescription></request>`, NSPE, appID, series, Pad(no), appID, drugCode)
}

func TestConcurrentSeriesAllocationDisjointAndExclusionConstraint(t *testing.T) {
	_, env, ctx := newSvc(t, "mf-baseline")
	now, _ := env.St.SimNow(ctx, env.Gen)

	const workers = 16
	rows := make([]SeriesRow, workers)
	errs := make([]error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			prov := "SIM-A"
			if i%2 == 1 {
				prov = "SIM-B"
			}
			errs[i] = env.St.WithTx(ctx, func(tx pgx.Tx) error {
				r, err := Allocate(ctx, tx, Alloc{Gen: env.Gen, Provider: prov, Category: PrescriberCategory, OrgUnit: "SIMCAS", Online: true, Quantity: 5, ValidFrom: "2026-12-01"}, now, env.Cfg.Location)
				rows[i] = r
				return err
			})
		}(i)
	}
	wg.Wait()

	seen := map[string]bool{}
	for i, err := range errs {
		if err != nil {
			t.Fatalf("worker %d: %v", i, err)
		}
		for n := rows[i].First; n <= rows[i].Last; n++ {
			k := fmt.Sprintf("%s/%d", rows[i].Series, n)
			if seen[k] {
				t.Fatalf("numar suprapus: %s", k)
			}
			seen[k] = true
		}
	}
	if len(seen) != workers*5 {
		t.Fatalf("numere alocate = %d, asteptat %d", len(seen), workers*5)
	}

	// Database exclusion constraint must reject an overlapping interval even on direct SQL insert.
	_, err := env.St.Pool.Exec(ctx, `INSERT INTO rx_series (generation_id,provider_id,category_code,org_unit_code,sub_unit_code,is_online,series,first_no,last_no,valid_from,generated_sim)
		VALUES ($1,'SIM-A','MF','SIMCAS','',true,$2,$3,$4,'2026-12-01',$5)`, env.Gen, rows[0].Series, rows[0].First, rows[0].Last, now)
	if err == nil {
		t.Fatal("constrangerea EXCLUDE nu a respins un interval suprapus")
	}
}

func TestConcurrentProcessSameNumberSingleWinnerAndReplay(t *testing.T) {
	svc, env, ctx := newSvc(t, "mf-baseline")
	row := allocBlock(t, env, ctx, "SIM-A", 3, true)
	now, _ := env.St.SimNow(ctx, env.Gen)
	sa := sessFor(env.Gen, "sim-a", "SIM-A", "99000001")

	const n = 12
	outs := make([]*Outcome, n)
	faults := make([]error, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			xml := peXML(fmt.Sprintf("APP%d", i), row.Series, row.First, fmt.Sprintf("SYNDRG%02d", i+1))
			o, f := svc.Process(ctx, sa, fmt.Sprintf("tr-%d", i), xml, now)
			outs[i] = o
			if f != nil {
				faults[i] = fmt.Errorf("%s: %s", f.Local, f.Message)
			}
		}(i)
	}
	wg.Wait()

	winners := 0
	winnerIdx := -1
	used := 0
	for i := 0; i < n; i++ {
		if faults[i] != nil {
			t.Fatalf("worker %d fault: %v", i, faults[i])
		}
		if outs[i].Prescribed {
			winners++
			winnerIdx = i
		} else if len(outs[i].Findings) == 1 && outs[i].Findings[0].LocalCode == "SIM_RX_ALREADY_USED" {
			used++
		} else {
			t.Errorf("worker %d rezultat neasteptat: %+v", i, outs[i].Findings)
		}
	}
	if winners != 1 || used != n-1 {
		t.Fatalf("castigatori=%d, already_used=%d (asteptat 1 / %d)", winners, used, n-1)
	}

	// Identical resubmission of the winning payload is an idempotent replay with no new event.
	winXML := peXML(fmt.Sprintf("APP%d", winnerIdx), row.Series, row.First, fmt.Sprintf("SYNDRG%02d", winnerIdx+1))
	rep, f := svc.Process(ctx, sa, "tr-replay", winXML, now)
	if f != nil || !rep.Replay || !rep.Prescribed {
		t.Fatalf("replay esuat: %+v %+v", rep, f)
	}

	var rxCount, evCount int
	_ = env.St.Pool.QueryRow(ctx, `SELECT count(*) FROM prescriptions WHERE generation_id=$1 AND series=$2 AND no=$3`, env.Gen, row.Series, row.First).Scan(&rxCount)
	_ = env.St.Pool.QueryRow(ctx, `SELECT count(*) FROM rx_events WHERE generation_id=$1 AND series=$2 AND no=$3`, env.Gen, row.Series, row.First).Scan(&evCount)
	if rxCount != 1 || evCount != 1 {
		t.Fatalf("prescriptions=%d rx_events=%d, asteptat 1 si 1", rxCount, evCount)
	}
}

func TestCancelTransitionsRefusalsAndGenerationReset(t *testing.T) {
	svc, env, ctx := newSvc(t, "sipe-baseline")
	now, _ := env.St.SimNow(ctx, env.Gen)
	sa := sessFor(env.Gen, "sim-a", "SIM-A", "99000001")

	var series string
	if err := env.St.Pool.QueryRow(ctx, `SELECT series FROM rx_series WHERE generation_id=$1 AND provider_id='SIM-A' LIMIT 1`, env.Gen).Scan(&series); err != nil {
		t.Fatal(err)
	}
	ref := func(no int64) Ref {
		return Ref{ProviderCode: "99000001", Stencil: "SIM001", ContractNo: "C001", ContractType: "MF", House: "SIMCAS", Series: series, No: Pad(no), Date: "2026-12-17"}
	}

	// #1 is prescribed -> cancels once; second attempt refused with SIM_RX_ALREADY_CANCELLED
	if f := svc.Cancel(ctx, sa, "tr-c1", ref(1), "SIM-motiv", now); f != nil {
		t.Fatalf("anulare #1: %+v", f)
	}
	if f := svc.Cancel(ctx, sa, "tr-c2", ref(1), "SIM-motiv", now); f == nil || f.Local != "SIM_RX_ALREADY_CANCELLED" {
		t.Fatalf("anulare repetata: %+v", f)
	}

	// #2 is dispensed_fixture -> refused with SIM_RX_DISPENSED
	if f := svc.Cancel(ctx, sa, "tr-c3", ref(2), "SIM-motiv", now); f == nil || f.Local != "SIM_RX_DISPENSED" {
		t.Fatalf("anulare dispensed_fixture: %+v", f)
	}

	// Resetting the generation invalidates the stale session.
	if _, err := scenarios.Reset(ctx, env.St, env.Cfg, "mf-baseline", "test", ""); err != nil {
		t.Fatal(err)
	}
	if f := svc.Cancel(ctx, sa, "tr-stale", ref(3), "SIM-motiv", now); f == nil || f.Local != "SIM_GENERATION_CHANGED" {
		t.Fatalf("anulare pe generatie veche: %+v", f)
	}
}

func TestShareAndPharmacyIsolation(t *testing.T) {
	svc, env, ctx := newSvc(t, "sipe-baseline")
	now, _ := env.St.SimNow(ctx, env.Gen)
	sfarm := sessFor(env.Gen, "sim-farm", "SIM-FARM", "99000003")

	var series string
	var id3 uuid.UUID
	if err := env.St.Pool.QueryRow(ctx, `SELECT series, id FROM prescriptions WHERE generation_id=$1 AND no=3`, env.Gen).Scan(&series, &id3); err != nil {
		t.Fatal(err)
	}
	ref3 := Ref{ProviderCode: "99000001", Stencil: "SIM001", ContractNo: "C001", ContractType: "MF", House: "SIMCAS", Series: series, No: Pad(3), Date: "2026-12-17"}
	refUnknown := Ref{ProviderCode: "99000001", Stencil: "SIM001", ContractNo: "C001", ContractType: "MF", House: "SIMCAS", Series: series, No: Pad(19), Date: "2026-12-17"}

	// Unshared #3 and unknown #19 return the exact same SIM_ACCESS_DENIED refusal.
	_, f3 := svc.Get(ctx, sfarm, "tr-g3", ref3, now)
	_, fU := svc.Get(ctx, sfarm, "tr-gU", refUnknown, now)
	if f3 == nil || fU == nil || f3.Local != "SIM_ACCESS_DENIED" || f3.Local != fU.Local || f3.Message != fU.Message {
		t.Fatalf("refuzuri divergente: %+v vs %+v", f3, fU)
	}

	// Sharing with a non-pharmacy provider is rejected.
	if err := Share(ctx, env.St.Pool, env.Gen, id3, "SIM-B", now); !errors.Is(err, ErrNotPharmacy) {
		t.Fatalf("Share SIM-B: asteptat ErrNotPharmacy, primit %v", err)
	}
	// Explicit share grants pharmacy read access.
	if err := Share(ctx, env.St.Pool, env.Gen, id3, "SIM-FARM", now); err != nil {
		t.Fatalf("Share SIM-FARM: %v", err)
	}
	out, f := svc.Get(ctx, sfarm, "tr-g3-ok", ref3, now)
	if f != nil || len(out.Body) == 0 {
		t.Fatalf("Get dupa share: %+v %+v", out, f)
	}
}

func TestValidatePrescriptionNeverMutatesRegistry(t *testing.T) {
	svc, env, ctx := newSvc(t, "mf-baseline")
	row := allocBlock(t, env, ctx, "SIM-A", 2, true)
	now, _ := env.St.SimNow(ctx, env.Gen)
	sa := sessFor(env.Gen, "sim-a", "SIM-A", "99000001")

	req := fmt.Sprintf(`<request xmlns="%s" reportType="MF" providerCode="99000001" providerName="Clinica SIM A" insuranceHouse="SIMCAS" contractNo="C001" contractType="MF" reportDate="2026-12-17">`+
		`<prescription AppID="VP1" stencilNo="SIM001" personPID="0000000000001" patientInsuranceHouse="SIMCAS" serialNo="%s" serialCode="%s" contractNo="C001" prescriptionDate="2026-12-17" prescriptionType="1" patientType="ASIGURAT" merNo="SYNMER1" cid="00000000000000000001">`+
		`<prescriptionDrug AppID="VP1d1" no="1" drugCode="SYNDRG01" dose="1"/>`+
		`</prescription></request>`, siui.NS, Pad(row.First), row.Series)

	for i := 0; i < 3; i++ {
		res, f := svc.ValidatePrescription(ctx, sa, fmt.Sprintf("tr-v%d", i), req, "MF", now)
		if f != nil || res.State != 1 {
			t.Fatalf("prevalidare %d: %+v %+v", i, res, f)
		}
	}
	var state string
	var rxCount int
	_ = env.St.Pool.QueryRow(ctx, `SELECT state FROM rx_numbers WHERE generation_id=$1 AND series=$2 AND no=$3`, env.Gen, row.Series, row.First).Scan(&state)
	_ = env.St.Pool.QueryRow(ctx, `SELECT count(*) FROM prescriptions WHERE generation_id=$1`, env.Gen).Scan(&rxCount)
	if state != "allocated" || rxCount != 0 {
		t.Fatalf("prevalidarea a modificat registrul: state=%q rxCount=%d", state, rxCount)
	}
}

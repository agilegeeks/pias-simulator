package store_test

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/agilegeeks/pias-simulator/internal/scenarios"
	"github.com/agilegeeks/pias-simulator/internal/store"
	"github.com/agilegeeks/pias-simulator/internal/testutil"
)

func sqlState(err error) string {
	var pe *pgconn.PgError
	if errors.As(err, &pe) {
		return pe.Code
	}
	return ""
}

func TestDatabaseConstraints(t *testing.T) {
	env := testutil.New(t)
	ctx := context.Background()
	// perioade de asigurare suprapuse pentru aceeasi persoana: exclusion violation (23P01)
	_, err := env.St.Pool.Exec(ctx, `INSERT INTO insurance_periods (generation_id,alias,period) VALUES ($1,'P01',daterange('2026-06-01','2026-07-01','[)'))`, env.Gen)
	if sqlState(err) != "23P01" {
		t.Errorf("suprapunere asigurare acceptata: %v", err)
	}
	// persoana duplicata
	_, err = env.St.Pool.Exec(ctx, `INSERT INTO persons (generation_id,alias,pid,cid,first_name,last_name,birth_date,gender) VALUES ($1,'PX','0000000000001','00000000000000000099','a','b','1990-01-01',1)`, env.Gen)
	if sqlState(err) != "23505" {
		t.Errorf("PID duplicat acceptat: %v", err)
	}
	// medic suprapus pe acelasi contract
	_, err = env.St.Pool.Exec(ctx, `INSERT INTO contract_physicians (generation_id,contract_id,provider_id,stencil,valid_during) VALUES ($1,'C001','SIM-A','SIM001',daterange('2026-05-01','2026-06-01','[)'))`, env.Gen)
	if sqlState(err) != "23P01" {
		t.Errorf("suprapunere medic/contract acceptata: %v", err)
	}
	// raport pentru un contract al altui furnizor (cheie externa compusa)
	_, err = env.St.Pool.Exec(ctx, `INSERT INTO reports (id,generation_id,provider_id,file_name,report_type,contract_id,app_id,xml_sha256,zip_sha256,xml_size,period_from,period_to,snapshot,ref_version,rule_version,ack_value,received_sim)
		VALUES (gen_random_uuid(),$1,'SIM-A','x.xml','MF','C002','R','\x00','\x00',1,'2026-12-01','2026-12-31','{}',1,'v',1,now())`, env.Gen)
	if err == nil {
		t.Error("raport al furnizorului A pe contractul furnizorului B acceptat")
	}
	// nicio cheie externa nu leaga generatii diferite
	_, err = env.St.Pool.Exec(ctx, `INSERT INTO enrollments (generation_id,alias,contract_id,provider_id,stencil,period) VALUES ($1,'P04','C001','SIM-A','SIM001',daterange('2026-01-01',NULL,'[)'))`, env.Gen+1000)
	if err == nil {
		t.Error("inscriere intr-o generatie inexistenta acceptata")
	}
}

func TestResetBuildsIsolatedGenerationAndRetiresTheOld(t *testing.T) {
	env := testutil.New(t)
	ctx := context.Background()
	old := env.Gen
	g2, err := scenarios.Reset(ctx, env.St, env.Cfg, "mf-empty-list", "test", "")
	if err != nil || g2 == old {
		t.Fatalf("reset: %d %v", g2, err)
	}
	active, err := env.St.ActiveGeneration(ctx)
	if err != nil || active.ID != g2 || active.Scenario != "mf-empty-list" {
		t.Fatalf("generatie activa: %+v %v", active, err)
	}
	if err := env.St.WithTx(ctx, func(tx pgx.Tx) error { return store.RequireActive(ctx, tx, old) }); err == nil {
		t.Error("generatia veche mai este considerata activa")
	}
	var nOld, nNew int
	_ = env.St.Pool.QueryRow(ctx, `SELECT count(*) FROM persons WHERE generation_id=$1`, old).Scan(&nOld)
	_ = env.St.Pool.QueryRow(ctx, `SELECT count(*) FROM persons WHERE generation_id=$1`, g2).Scan(&nNew)
	if nOld != 7 || nNew != 7 {
		t.Errorf("persoane: veche %d, noua %d (asteptat 7 in fiecare, fara amestec)", nOld, nNew)
	}
	// un set nevalid nu schimba generatia activa
	if _, err := scenarios.Reset(ctx, env.St, env.Cfg, "nu-exista", "test", ""); err == nil {
		t.Error("scenariu necunoscut acceptat")
	}
	if a2, _ := env.St.ActiveGeneration(ctx); a2.ID != g2 {
		t.Errorf("generatia activa s-a schimbat dupa un reset esuat: %d", a2.ID)
	}
	if err := scenarios.Cleanup(ctx, env.St); err != nil {
		t.Errorf("curatare: %v", err)
	}
}

func TestMigrationsAreIdempotent(t *testing.T) {
	env := testutil.New(t)
	ctx := context.Background()
	applied, err := env.St.Migrate(ctx)
	if err != nil || len(applied) != 0 {
		t.Fatalf("a doua rulare nu trebuie sa aplice nimic: %v %v", applied, err)
	}
	ok, err := env.St.MigrationsApplied(ctx)
	if err != nil || !ok {
		t.Fatalf("migrari: %v %v", ok, err)
	}
}

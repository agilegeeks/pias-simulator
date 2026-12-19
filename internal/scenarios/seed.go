// Package scenarios builds synthetic data sets (generations), controls the scenario
// clock and performs atomic resets (spec sections 6 and 10).
package scenarios

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/agilegeeks/pias-simulator/internal/auth"
	"github.com/agilegeeks/pias-simulator/internal/config"
	"github.com/agilegeeks/pias-simulator/internal/pki"
	"github.com/agilegeeks/pias-simulator/internal/rxdata"
	"github.com/agilegeeks/pias-simulator/internal/store"
)

// Installed scenarios. mf-baseline is the reference; the others are single deltas.
var Names = []string{"mf-baseline", "mf-physician-ended", "mf-empty-list", "clin-reca-baseline", "sipe-baseline"}

type ScenarioInfo struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

func List() []ScenarioInfo {
	return []ScenarioInfo{
		{"mf-baseline", "Doi furnizori, trei medici, P01-P07, nomenclator nov/dec 2026 (set de referinta)"},
		{"mf-physician-ended", "Ca mf-baseline, dar SIM002 inceteaza la 30.11.2026"},
		{"mf-empty-list", "Ca mf-baseline, dar medicul SIM002 nu are pacienti inscrisi (lista goala)"},
		{"clin-reca-baseline", "Ca mf-baseline, plus contracte CLIN (C101) si RECA (C201) pentru SIM-A; SIM-B ramane doar cu MF (fara drepturi CLIN/RECA)"},
		{"sipe-baseline", "Ca mf-baseline, plus un bloc de 20 de numere de reteta pentru SIM-A: #1 prescrisa si partajata cu farmacia SIM-FARM, #2 dispensed_fixture partajata, #3 prescrisa nepartajata"},
	}
}

func Valid(name string) bool {
	for _, n := range Names {
		if n == name {
			return true
		}
	}
	return false
}

type person struct {
	alias, pid, cid, first, last, birth string
	gender                              int
	deceased                            string
	ins                                 [][2]string // [from, toExclusive] ("" = open)
	cats                                [][3]string // code, from, toExclusive
	enroll                              [][4]string // contract, stencil, from, toExclusive
}

func pidOf(n int) string { return fmt.Sprintf("%013d", n) }
func cidOf(n int) string { return fmt.Sprintf("%020d", n) }

func people(name string) []person {
	open := ""
	ps := []person{
		{"P01", pidOf(1), cidOf(1), "Test", "Unu", "1990-01-01", 1, "", [][2]string{{"2026-01-01", open}}, [][3]string{{"SIM", "2026-01-01", open}}, [][4]string{{"C001", "SIM001", "2026-01-01", open}}},
		{"P02", pidOf(2), cidOf(2), "Test", "Doi", "1985-05-15", 2, "", [][2]string{{"2026-01-01", "2026-12-01"}}, [][3]string{{"SIM", "2026-01-01", "2026-12-01"}}, [][4]string{{"C001", "SIM001", "2026-01-01", open}}},
		{"P03", pidOf(3), cidOf(3), "Test", "Trei", "1978-03-20", 1, "", [][2]string{{"2026-01-01", open}}, [][3]string{{"SIM", "2026-01-01", open}}, [][4]string{{"C001", "SIM002", "2026-01-01", open}}},
		{"P04", pidOf(4), cidOf(4), "Test", "Patru", "2001-07-07", 2, "", [][2]string{{"2026-01-01", open}}, [][3]string{{"SIM", "2026-01-01", open}}, nil},
		{"P05", pidOf(5), cidOf(5), "Test", "Cinci", "1969-11-30", 1, "", [][2]string{{"2026-01-01", open}}, [][3]string{{"SIM", "2026-01-01", open}}, [][4]string{{"C002", "SIM003", "2026-01-01", open}}},
		{"P06", pidOf(6), cidOf(6), "Test", "Sase", "1950-02-02", 2, "2026-12-05", [][2]string{{"2026-01-01", "2026-12-05"}}, [][3]string{{"SIM", "2026-01-01", "2026-12-05"}}, [][4]string{{"C001", "SIM001", "2026-01-01", "2026-12-05"}}},
		{"P07", pidOf(7), cidOf(7), "Test", "Sapte", "1995-09-09", 1, "", [][2]string{{"2026-01-01", open}}, [][3]string{{"SIM", "2026-01-01", open}, {"CRON", "2026-01-01", open}}, [][4]string{{"C001", "SIM002", "2026-01-01", open}}},
	}
	if name == "mf-empty-list" {
		for i := range ps {
			var keep [][4]string
			for _, e := range ps[i].enroll {
				if e[1] != "SIM002" {
					keep = append(keep, e)
				}
			}
			ps[i].enroll = keep
		}
	}
	return ps
}

func dr(from, to string) (any, any) {
	var f, t any
	if from != "" {
		f = from
	}
	if to != "" {
		t = to
	}
	return f, t
}

// build seeds one generation inside tx.
func build(ctx context.Context, tx pgx.Tx, gen int64, name string, cfg *config.Config, principals []pki.Principal) error {
	exec := func(sql string, args ...any) error {
		_, err := tx.Exec(ctx, sql, args...)
		return err
	}
	if err := exec(`INSERT INTO scenario_clock (generation_id, mode, sim_time) VALUES ($1,$2,$3)`, gen, cfg.ClockMode, cfg.ClockStart); err != nil {
		return err
	}
	if err := exec(`INSERT INTO reference_versions (generation_id, version, reason) VALUES ($1,1,'seed')`, gen); err != nil {
		return err
	}
	for _, p := range []struct{ id, uic, name string }{{"SIM-A", "99000001", "Clinica SIM A"}, {"SIM-B", "99000002", "Clinica SIM B"}, {"SIM-FARM", "99000003", "Farmacia SIM"}} {
		if err := exec(`INSERT INTO providers (generation_id,id,uic,name,insurance_house) VALUES ($1,$2,$3,$4,'SIMCAS')`, gen, p.id, p.uic, p.name); err != nil {
			return err
		}
	}
	for _, p := range principals {
		hash, err := auth.HashPassword(p.Password)
		if err != nil {
			return err
		}
		if err := exec(`INSERT INTO principals (generation_id,id,provider_id,username,password_hash,cert_fingerprint,permissions) VALUES ($1,$2,$3,$4,$5,$6,$7)`,
			gen, p.ID, p.Provider, p.Username, hash, p.Fingerprint, p.Permissions); err != nil {
			return err
		}
	}
	for _, c := range []struct{ id, prov string }{{"C001", "SIM-A"}, {"C002", "SIM-B"}} {
		if err := exec(`INSERT INTO contracts (generation_id,id,provider_id,category,contract_date,valid_during,org_unit_code) VALUES ($1,$2,$3,'MF','2025-12-10',daterange('2026-01-01','2027-01-01','[)'),'SIMCAS')`, gen, c.id, c.prov); err != nil {
			return err
		}
	}
	// M6: the fictional pharmacy holds a contract of its own category and nothing else (no MF right).
	if err := exec(`INSERT INTO contracts (generation_id,id,provider_id,category,contract_date,valid_during,org_unit_code) VALUES ($1,'C301','SIM-FARM','FRM','2025-12-10',daterange('2026-01-01','2027-01-01','[)'),'SIMCAS')`, gen); err != nil {
		return err
	}
	for _, ph := range []struct{ st, first, last string }{{"SIM001", "Medic", "Unu"}, {"SIM002", "Medic", "Doi"}, {"SIM003", "Medic", "Trei"}} {
		if err := exec(`INSERT INTO physicians (generation_id,stencil,first_name,last_name) VALUES ($1,$2,$3,$4)`, gen, ph.st, ph.first, ph.last); err != nil {
			return err
		}
	}
	for _, cp := range []struct{ contract, prov, st, from, to string }{
		{"C001", "SIM-A", "SIM001", "2026-01-01", ""},
		{"C001", "SIM-A", "SIM002", "2026-01-01", map[bool]string{true: "2026-12-01", false: ""}[name == "mf-physician-ended"]},
		{"C002", "SIM-B", "SIM003", "2026-01-01", ""},
	} {
		f, t := dr(cp.from, cp.to)
		if err := exec(`INSERT INTO contract_physicians (generation_id,contract_id,provider_id,stencil,valid_during) VALUES ($1,$2,$3,$4,daterange($5::date,$6::date,'[)'))`, gen, cp.contract, cp.prov, cp.st, f, t); err != nil {
			return err
		}
	}
	for _, p := range people(name) {
		if err := exec(`INSERT INTO persons (generation_id,alias,pid,cid,first_name,last_name,birth_date,gender,deceased_on) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,NULLIF($9,'')::date)`,
			gen, p.alias, p.pid, p.cid, p.first, p.last, p.birth, p.gender, p.deceased); err != nil {
			return err
		}
		for _, i := range p.ins {
			f, t := dr(i[0], i[1])
			if err := exec(`INSERT INTO insurance_periods (generation_id,alias,period) VALUES ($1,$2,daterange($3::date,$4::date,'[)'))`, gen, p.alias, f, t); err != nil {
				return err
			}
		}
		for _, c := range p.cats {
			f, t := dr(c[1], c[2])
			if err := exec(`INSERT INTO person_categories (generation_id,alias,code,period) VALUES ($1,$2,$3,daterange($4::date,$5::date,'[)'))`, gen, p.alias, c[0], f, t); err != nil {
				return err
			}
		}
		for _, e := range p.enroll {
			prov := "SIM-A"
			if e[0] == "C002" {
				prov = "SIM-B"
			}
			f, t := dr(e[2], e[3])
			if err := exec(`INSERT INTO enrollments (generation_id,alias,contract_id,provider_id,stencil,period) VALUES ($1,$2,$3,$4,$5,daterange($6::date,$7::date,'[)'))`, gen, p.alias, e[0], prov, e[1], f, t); err != nil {
				return err
			}
		}
	}
	if err := buildCards(ctx, tx, gen); err != nil {
		return err
	}
	if err := buildCatalogues(ctx, tx, gen, cfg); err != nil {
		return err
	}
	if name == "clin-reca-baseline" {
		return buildProfiles(ctx, tx, gen, cfg)
	}
	if name == "sipe-baseline" {
		return rxdata.SeedFixtures(ctx, tx, gen, cfg.ClockStart, cfg.Location)
	}
	return nil
}

// buildCards seeds the synthetic cards and the two virtual readers (M4). A card that is
// not listed here was never issued and cannot be inserted.
func buildCards(ctx context.Context, tx pgx.Tx, gen int64) error {
	for _, c := range []struct{ alias, kind, state, person string }{
		{"CARD-P01", "EHC", "active", "P01"},
		{"CARD-P02", "CEI", "active", "P02"},
		{"CARD-P03", "EHC", "active", "P03"},
		{"CARD-P05", "EHC", "expired", "P05"},
		{"CARD-P07", "CEI", "inactive", "P07"},
	} {
		if _, err := tx.Exec(ctx, `INSERT INTO card_cards (generation_id,alias,kind,state,person_alias) VALUES ($1,$2,$3,$4,$5)`, gen, c.alias, c.kind, c.state, c.person); err != nil {
			return err
		}
	}
	for _, r := range []struct{ id, label string }{{"reader-1", "Cititor virtual 1"}, {"reader-2", "Cititor virtual 2"}} {
		if _, err := tx.Exec(ctx, `INSERT INTO card_readers (generation_id,id,label) VALUES ($1,$2,$3)`, gen, r.id, r.label); err != nil {
			return err
		}
	}
	return nil
}

// buildProfiles seeds the M5 data: a CLIN contract (annex 007) and a RECA contract (annex
// 011) for SIM-A, their physicians and specialities and the two nomenclatures. SIM-B keeps
// only its MF contract, which gives no right on either profile.
func buildProfiles(ctx context.Context, tx pgx.Tx, gen int64, cfg *config.Config) error {
	exec := func(sql string, args ...any) error {
		_, err := tx.Exec(ctx, sql, args...)
		return err
	}
	loc := cfg.Location
	issue := func(d string) time.Time {
		t, _ := time.ParseInLocation("2006-01-02", d, loc)
		return t
	}
	for _, c := range []struct{ id, cat string }{{"C101", "CLIN"}, {"C201", "RECA"}} {
		if err := exec(`INSERT INTO contracts (generation_id,id,provider_id,category,contract_date,valid_during,org_unit_code) VALUES ($1,$2,'SIM-A',$3,'2025-12-10',daterange('2026-01-01','2027-01-01','[)'),'SIMCAS')`, gen, c.id, c.cat); err != nil {
			return err
		}
	}
	for _, ph := range []struct{ st, first, last string }{{"SIM101", "Medic", "Cardiolog"}, {"SIM102", "Medic", "Ortoped"}, {"SIM201", "Medic", "Recuperare"}} {
		if err := exec(`INSERT INTO physicians (generation_id,stencil,first_name,last_name) VALUES ($1,$2,$3,$4)`, gen, ph.st, ph.first, ph.last); err != nil {
			return err
		}
	}
	for _, cp := range []struct{ contract, st, spec string }{{"C101", "SIM101", "CARD"}, {"C101", "SIM102", "ORTO"}, {"C201", "SIM201", "FIZIO"}} {
		if err := exec(`INSERT INTO contract_physicians (generation_id,contract_id,provider_id,stencil,valid_during) VALUES ($1,$2,'SIM-A',$3,daterange('2026-01-01',NULL,'[)'))`, gen, cp.contract, cp.st); err != nil {
			return err
		}
		if err := exec(`INSERT INTO physician_specialities (generation_id,contract_id,provider_id,stencil,speciality_code,valid_during) VALUES ($1,$2,'SIM-A',$3,$4,daterange('2026-01-01',NULL,'[)'))`, gen, cp.contract, cp.st, cp.spec); err != nil {
			return err
		}
	}
	always := `daterange('2026-01-01',NULL,'[)')`
	item := func(ver int, typ, code, name, desc, attrs, period string) error {
		return exec(`INSERT INTO catalogue_items (generation_id,version_id,item_type,code,name,description,attrs,period) VALUES ($1,$2,$3,$4,$5,$6,$7::jsonb,`+period+`)`, gen, ver, typ, code, name, desc, attrs)
	}
	// ---- CLIN nomenclature: two editions, the second one is not yet published.
	for _, v := range []struct {
		id        int
		issue     string
		published bool
		extra     bool
	}{{11, "2026-12-01", true, false}, {12, "2026-12-17", false, true}} {
		var pub any
		if v.published {
			pub = issue(v.issue)
		}
		if err := exec(`INSERT INTO catalogue_versions (generation_id,id,category,issue_date,published_at) VALUES ($1,$2,'CLIN',$3,$4)`, gen, v.id, issue(v.issue), pub); err != nil {
			return err
		}
		if err := item(v.id, "pack", "BASE", "Pachet clinic de baza simulat", "", "{}", always); err != nil {
			return err
		}
		for _, sp := range [][2]string{{"CARD", "Cardiologie sintetica"}, {"ORTO", "Ortopedie sintetica"}} {
			if err := item(v.id, "speciality", sp[0], sp[1], "", "{}", always); err != nil {
				return err
			}
		}
		for _, gr := range [][3]string{{"GC", "Servicii de cardiologie", "CARD"}, {"GO", "Servicii de ortopedie", "ORTO"}} {
			if err := item(v.id, "group", gr[0], gr[1], "", "{}", always); err != nil {
				return err
			}
			if err := item(v.id, "group_specialty", gr[0]+"-"+gr[2], gr[0]+" - "+gr[2], "", fmt.Sprintf(`{"group":%q,"specialty":%q}`, gr[0], gr[2]), always); err != nil {
				return err
			}
		}
		svcs := []struct{ code, name, group, to string }{
			{"CL01", "Consultatie cardiologie simulata", "GC", ""},
			{"CL02", "Ecografie cardiaca simulata", "GC", ""},
			{"CL03", "Consultatie ortopedie simulata", "GO", ""},
			{"CL04", "Serviciu ortopedie simulat expirat la 01.12", "GO", "2026-12-01"},
		}
		if v.extra {
			svcs = append(svcs, struct{ code, name, group, to string }{"CL05", "Serviciu nou in editia din 17.12", "GC", ""})
		}
		for _, sv := range svcs {
			f, t := dr("2026-01-01", sv.to)
			if err := exec(`INSERT INTO catalogue_items (generation_id,version_id,item_type,code,name,description,attrs,period) VALUES ($1,$2,'service',$3,$4,'',$5::jsonb,daterange($6::date,$7::date,'[)'))`,
				gen, v.id, sv.code, sv.name, fmt.Sprintf(`{"group":%q,"isExam":true}`, sv.group), f, t); err != nil {
				return err
			}
			if err := exec(`INSERT INTO service_packages (generation_id,version_id,service_code,pack_code,period) VALUES ($1,$2,$3,'BASE',daterange($4::date,$5::date,'[)'))`, gen, v.id, sv.code, f, t); err != nil {
				return err
			}
		}
	}
	// ---- REC nomenclature (getCatalogues partnerCategory=REC; the contract category is RECA).
	if err := exec(`INSERT INTO catalogue_versions (generation_id,id,category,issue_date,published_at) VALUES ($1,21,'REC',$2,$2)`, gen, issue("2026-12-01")); err != nil {
		return err
	}
	if err := item(21, "speciality", "FIZIO", "Fizioterapie sintetica", "", "{}", always); err != nil {
		return err
	}
	for _, sv := range []struct{ code, name, tariff, typ, to string }{
		{"RC01", "Kinetoterapie simulata", "25.00", "RC", ""},
		{"RC02", "Electroterapie simulata", "30.00", "RECI", ""},
		{"RC03", "Masaj simulat expirat la 01.12", "20.00", "RC", "2026-12-01"},
	} {
		f, t := dr("2026-01-01", sv.to)
		if err := exec(`INSERT INTO catalogue_items (generation_id,version_id,item_type,code,name,description,attrs,period) VALUES ($1,21,'service',$2,$3,'',$4::jsonb,daterange($5::date,$6::date,'[)'))`,
			gen, sv.code, sv.name, fmt.Sprintf(`{"tariff":%q,"serviceType":%q}`, sv.tariff, sv.typ), f, t); err != nil {
			return err
		}
	}
	return nil
}

type svcRow struct{ code, name, desc, from, to string }

func buildCatalogues(ctx context.Context, tx pgx.Tx, gen int64, cfg *config.Config) error {
	exec := func(sql string, args ...any) error {
		_, err := tx.Exec(ctx, sql, args...)
		return err
	}
	loc := cfg.Location
	issue := func(d string) time.Time {
		t, _ := time.ParseInLocation("2006-01-02", d, loc)
		return t
	}
	type version struct {
		id        int
		issue     string
		published bool
		services  []svcRow
	}
	s01 := svcRow{"S01", "Consultatie simulata", "Consultatie de baza simulata", "2026-01-01", ""}
	versions := []version{
		{1, "2026-11-01", true, []svcRow{s01,
			{"S02", "Serviciu simulat S02", "Serviciu simulat expirat la 30.11", "2026-01-01", ""},
			{"S03", "Serviciu simulat S03", "S03 descriere initiala", "2026-01-01", ""}}},
		{2, "2026-12-01", true, []svcRow{s01,
			{"S02", "Serviciu simulat S02", "Serviciu simulat expirat la 30.11", "2026-01-01", "2026-12-01"},
			{"S03", "Serviciu simulat S03", "S03 descriere initiala", "2026-01-01", "2026-07-01"},
			{"S03", "Serviciu simulat S03", "S03 descriere revizuita", "2026-07-01", ""}}},
		{3, "2026-12-17", false, []svcRow{s01,
			{"S02", "Serviciu simulat S02", "Serviciu simulat expirat la 30.11", "2026-01-01", "2026-12-01"},
			{"S03", "Serviciu simulat S03", "S03 descriere initiala", "2026-01-01", "2026-07-01"},
			{"S03", "Serviciu simulat S03", "S03 descriere revizuita", "2026-07-01", ""},
			{"S04", "Serviciu simulat S04", "Serviciu nou in editia din 17.12", "2026-12-17", ""}}},
	}
	for _, v := range versions {
		var pub any
		if v.published {
			pub = issue(v.issue)
		}
		if err := exec(`INSERT INTO catalogue_versions (generation_id,id,category,issue_date,published_at) VALUES ($1,$2,'MF',$3,$4)`, gen, v.id, issue(v.issue), pub); err != nil {
			return err
		}
		if err := exec(`INSERT INTO catalogue_items (generation_id,version_id,item_type,code,name,description,period) VALUES ($1,$2,'pack','BASE','Pachet de baza simulat','',daterange('2026-01-01',NULL,'[)'))`, gen, v.id); err != nil {
			return err
		}
		if err := exec(`INSERT INTO catalogue_items (generation_id,version_id,item_type,code,name,description,attrs,period) VALUES ($1,$2,'event','SIM','Eveniment simulat','','{"isInput":true,"isOutput":true}',daterange('2026-01-01',NULL,'[)'))`, gen, v.id); err != nil {
			return err
		}
		for _, c := range []struct{ code, desc string }{{"SIM", "Categoria sintetica SIM"}, {"CRON", "Categoria sintetica CRON"}} {
			if err := exec(`INSERT INTO catalogue_items (generation_id,version_id,item_type,code,name,description,period) VALUES ($1,$2,'person_category',$3,$4,$4,daterange('2026-01-01',NULL,'[)'))`, gen, v.id, c.code, c.desc); err != nil {
				return err
			}
		}
		for _, s := range v.services {
			f, t := dr(s.from, s.to)
			if err := exec(`INSERT INTO catalogue_items (generation_id,version_id,item_type,code,name,description,period) VALUES ($1,$2,'service',$3,$4,$5,daterange($6::date,$7::date,'[)'))`, gen, v.id, s.code, s.name, s.desc, f, t); err != nil {
				return err
			}
			if err := exec(`INSERT INTO service_packages (generation_id,version_id,service_code,pack_code,period) VALUES ($1,$2,$3,'BASE',daterange($4::date,$5::date,'[)'))`, gen, v.id, s.code, f, t); err != nil {
				return err
			}
		}
	}
	return nil
}

// Reset builds a new generation completely, then switches the active one in a single
// short transaction. A failure while building leaves the previous generation untouched.
func Reset(ctx context.Context, st *store.Store, cfg *config.Config, scenario, actor, trace string) (int64, error) {
	if !Valid(scenario) {
		return 0, fmt.Errorf("scenariu necunoscut: %q", scenario)
	}
	principals, err := pki.LoadPrincipals(cfg.KeyDir)
	if err != nil {
		return 0, fmt.Errorf("principali sintetici indisponibili (ruleaza make init): %w", err)
	}
	var gen int64
	if err := st.Pool.QueryRow(ctx, `INSERT INTO generations (scenario,status) VALUES ($1,'building') RETURNING id`, scenario).Scan(&gen); err != nil {
		return 0, err
	}
	buildErr := st.WithTx(ctx, func(tx pgx.Tx) error { return build(ctx, tx, gen, scenario, cfg, principals) })
	if buildErr != nil {
		st.Pool.Exec(context.Background(), `UPDATE generations SET status='retired', note='build failed' WHERE id=$1`, gen) //nolint:errcheck
		return 0, buildErr
	}
	err = st.WithTx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE generations SET status='retired' WHERE status='active'`); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE generations SET status='active', activated_at=now() WHERE id=$1`, gen); err != nil {
			return err
		}
		// Armed faults, sessions and links belong to the retired generation; the admin
		// token is generation-independent and keeps working.
		return store.Audit(ctx, tx, gen, trace, actor, "scenario.reset", map[string]any{"scenario": scenario, "generation": gen}, &cfg.ClockStart)
	})
	return gen, err
}

// EnsureSeeded creates the first generation only if none exists (seed never resets).
func EnsureSeeded(ctx context.Context, st *store.Store, cfg *config.Config) (int64, bool, error) {
	g, err := st.ActiveGeneration(ctx)
	if err == nil {
		return g.ID, false, nil
	}
	if err != store.ErrNoActiveGeneration {
		return 0, false, err
	}
	id, err := Reset(ctx, st, cfg, cfg.Scenario, "seed", "seed")
	return id, true, err
}

// Cleanup drops the data of retired generations once no job of theirs is still being
// worked on, and prunes technical audit/requests older than the 7-day dev retention.
func Cleanup(ctx context.Context, st *store.Store) error {
	rows, err := st.Pool.Query(ctx, `SELECT g.id FROM generations g WHERE g.status='retired' AND NOT EXISTS (SELECT 1 FROM report_jobs j WHERE j.generation_id=g.id AND j.status='processing') AND EXISTS (SELECT 1 FROM scenario_clock c WHERE c.generation_id=g.id)`)
	if err != nil {
		return err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	rows.Close()
	tables := []string{"rx_events", "rx_shares", "prescriptions", "rx_numbers", "rx_series", "card_pairings", "card_local_services", "card_artifacts", "card_sessions", "card_insertions", "card_readers", "card_cards", "fault_hits", "fault_rules", "download_grants", "report_items", "report_outcomes", "report_attempts", "report_jobs", "reports", "artifacts",
		"validation_findings", "validation_runs", "sessions", "enrollments", "person_categories", "insurance_periods", "persons", "physician_specialities", "contract_physicians", "physicians",
		"contracts", "service_packages", "catalogue_items", "catalogue_versions", "principals", "providers", "reference_versions", "scenario_clock"}
	for _, id := range ids {
		err := st.WithTx(ctx, func(tx pgx.Tx) error {
			for _, t := range tables {
				var q string
				switch t {
				case "report_items", "report_outcomes":
					q = fmt.Sprintf(`DELETE FROM %s WHERE report_id IN (SELECT id FROM reports WHERE generation_id=$1)`, t)
				case "report_attempts":
					q = `DELETE FROM report_attempts WHERE job_id IN (SELECT id FROM report_jobs WHERE generation_id=$1)`
				case "validation_findings":
					q = `DELETE FROM validation_findings WHERE run_id IN (SELECT id FROM validation_runs WHERE generation_id=$1)`
				default:
					q = fmt.Sprintf(`DELETE FROM %s WHERE generation_id=$1`, t)
				}
				if _, err := tx.Exec(ctx, q, id); err != nil {
					return fmt.Errorf("%s: %w", t, err)
				}
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	_, err = st.Pool.Exec(ctx, `DELETE FROM requests WHERE at_real < now() - interval '7 days'`)
	if err != nil {
		return err
	}
	_, err = st.Pool.Exec(ctx, `DELETE FROM audit_events WHERE at_real < now() - interval '7 days'`)
	return err
}

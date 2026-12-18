package rules

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/agilegeeks/pias-simulator/internal/refdata"
	"github.com/agilegeeks/pias-simulator/internal/testutil"
)

func loadSet(t *testing.T) *Set {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(testutil.Root(), "rules", "mf.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	s, err := Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func rg(from, to string) refdata.DateRange { return refdata.DateRange{From: from, ToExcl: to} }

func fixture() *refdata.Snapshot {
	p1 := &refdata.Person{Alias: "P01", PID: "0000000000001", CID: "00000000000000000001", Insurance: []refdata.DateRange{rg("2026-01-01", "")},
		Enrollments: []refdata.Enrollment{{Contract: "C001", Provider: "SIM-A", Stencil: "SIM001", Range: rg("2026-01-01", "")}}}
	p2 := &refdata.Person{Alias: "P02", PID: "0000000000002", CID: "00000000000000000002", Insurance: []refdata.DateRange{rg("2026-01-01", "2026-12-01")}}
	p6 := &refdata.Person{Alias: "P06", PID: "0000000000006", CID: "00000000000000000006", Deceased: "2026-12-05", Insurance: []refdata.DateRange{rg("2026-01-01", "2026-12-05")}}
	services := map[string][]refdata.ServiceVersion{
		"S01": {{Code: "S01", Range: rg("2026-01-01", ""), Packs: []refdata.PackRange{{Pack: "BASE", Range: rg("2026-01-01", "")}}}},
		"S02": {{Code: "S02", Range: rg("2026-01-01", "2026-12-01"), Packs: []refdata.PackRange{{Pack: "BASE", Range: rg("2026-01-01", "")}}}},
		"S05": {{Code: "S05", Range: rg("2026-01-01", ""), Packs: []refdata.PackRange{{Pack: "ALTA", Range: rg("2026-01-01", "")}}}},
		// doua versiuni la fel de aplicabile in aceeasi zi: eroare de configurare, nu "prima versiune"
		"S09": {{Code: "S09", Range: rg("2026-01-01", ""), Packs: []refdata.PackRange{{Pack: "BASE", Range: rg("2026-01-01", "")}}},
			{Code: "S09", Range: rg("2026-06-01", ""), Packs: []refdata.PackRange{{Pack: "BASE", Range: rg("2026-06-01", "")}}}},
	}
	contracts := map[string]*refdata.Contract{"C001": {ID: "C001", Provider: "SIM-A", Category: "MF", Range: rg("2026-01-01", "2027-01-01")}}
	cps := []refdata.ContractPhysician{{Contract: "C001", Stencil: "SIM001", Range: rg("2026-01-01", "")}, {Contract: "C001", Stencil: "SIM002", Range: rg("2026-01-01", "2026-12-01")}}
	return refdata.NewSnapshot([]*refdata.Person{p1, p2, p6}, contracts, cps, services)
}

func svc(app, pid, code, pack, date string, qty int) Item {
	return Item{Kind: "service", Path: "/s/" + app, AppID: app, PID: pid, CID: "", Code: code, Pack: pack, Date: date, Stencil: "SIM001", Quantity: qty}
}

func codes(fs []Finding) []string {
	var out []string
	for _, f := range fs {
		out = append(out, f.RuleID+":"+f.LocalCode)
	}
	return out
}

func has(fs []Finding, rule, code string) bool {
	for _, f := range fs {
		if f.RuleID == rule && f.LocalCode == code {
			return true
		}
	}
	return false
}

func TestRuleFileParsesAndCodesAreUnique(t *testing.T) {
	s := loadSet(t)
	if !strings.HasPrefix(s.Version, "mf-rules-") || len(s.Rules) < 10 {
		t.Fatalf("set neasteptat: %s, %d reguli", s.Version, len(s.Rules))
	}
	if s.Get("LOC10") == nil || !s.Get("LOC10").Enabled {
		t.Error("LOC10 trebuie sa existe si sa fie activa din M4")
	}
}

func s0(t *testing.T) *Set { return loadSet(t) }

func TestLOC10FlagsOnlyDeferredServices(t *testing.T) {
	loc10 := s0(t).Get("LOC10")
	s, err := Parse([]byte("rules:\n  - id: LOC10\n    version: 1\n    source: SCENARIO\n    source_ref: r\n    evaluator: " + loc10.Evaluator + "\n    scope: [MF_PREVALIDATION]\n    severity: " + loc10.Severity + "\n    local_code: " + loc10.LocalCode + "\n    message: m\n    enabled: true\n"))
	if err != nil {
		t.Fatal(err)
	}
	rq := &Request{Scope: "MF_PREVALIDATION", Deferred: map[string]bool{"A1": true},
		Items: []Item{{Kind: "service", AppID: "A1", Path: "/request/service[1]"}, {Kind: "service", AppID: "A2", Path: "/request/service[2]"}}}
	var got []Finding
	for _, f := range s.Evaluate(rq, nil) {
		if f.RuleID == "LOC10" {
			got = append(got, f)
		}
	}
	if len(got) != 1 || got[0].AppID != "A1" || got[0].LocalCode != "SIM_CARD_OFFLINE_DEFERRED" || got[0].Severity != "warning" {
		t.Fatalf("LOC10: %+v", got)
	}
}

func TestParseRejectsBadRuleFiles(t *testing.T) {
	base := "rules:\n  - id: X1\n    version: 1\n    source: INFERRED\n    source_ref: r\n    evaluator: %s\n    scope: [MF_PREVALIDATION]\n    severity: error\n    local_code: %s\n    message: m\n    enabled: true\n"
	mk := func(ev, code string) []byte { return []byte(sprintf(base, ev, code)) }
	if _, err := Parse(mk("active_service_in_package", "SIM_A")); err != nil {
		t.Fatalf("regula valida respinsa: %v", err)
	}
	if _, err := Parse(mk("cod_arbitrar_din_yaml", "SIM_A")); err == nil {
		t.Error("evaluator necunoscut acceptat")
	}
	dup := string(mk("active_service_in_package", "SIM_A")) + "  - id: X2\n    version: 1\n    source: INFERRED\n    source_ref: r\n    evaluator: duplicate_key\n    scope: [MF_PREVALIDATION]\n    severity: warning\n    local_code: SIM_A\n    message: m\n    enabled: true\n"
	if _, err := Parse([]byte(dup)); err == nil {
		t.Error("cod local duplicat acceptat")
	}
	if _, err := Parse([]byte(strings.Replace(string(mk("duplicate_key", "SIM_A")), "INFERRED", "OBSERVED", 1))); err == nil {
		t.Error("OBSERVED fara dovada acceptat")
	}
	if _, err := Parse([]byte(strings.Replace(string(mk("duplicate_key", "SIM_A")), "INFERRED", "MAGIE", 1))); err == nil {
		t.Error("sursa inexistenta acceptata")
	}
}

func sprintf(f string, a ...string) string {
	out := f
	for _, v := range a {
		out = strings.Replace(out, "%s", v, 1)
	}
	return out
}

func eval(t *testing.T, items ...Item) []Finding {
	t.Helper()
	rq := &Request{Scope: "MF_PREVALIDATION", ProviderID: "SIM-A", UIC: "99000001", ContractNo: "C001", Stencil: "SIM001", ReportDate: "2026-12-10", PeriodFrom: "2026-12-01", PeriodTo: "2026-12-31", Items: items}
	return loadSet(t).Evaluate(rq, fixture())
}

func TestLOC03UnknownInactiveAndPackage(t *testing.T) {
	fs := eval(t, svc("A1", "0000000000001", "S01", "BASE", "2026-12-10", 1), svc("A2", "0000000000001", "S99", "BASE", "2026-12-10", 1),
		svc("A3", "0000000000001", "S02", "BASE", "2026-12-10", 1), svc("A4", "0000000000001", "S05", "BASE", "2026-12-10", 1))
	if has(fs, "LOC03", "SIM_UNKNOWN_SERVICE") != true || !has(fs, "LOC03", "SIM_SERVICE_NOT_ACTIVE") || !has(fs, "LOC03", "SIM_PACKAGE_NOT_ALLOWED") {
		t.Fatalf("variante LOC03: %v", codes(fs))
	}
	for _, f := range fs {
		if f.AppID == "A1" && f.RuleID == "LOC03" {
			t.Fatalf("A1 valid a primit LOC03: %v", codes(fs))
		}
	}
}

func TestLOC04AmbiguityIsNeverResolvedByPickingFirst(t *testing.T) {
	fs := eval(t, svc("A1", "0000000000001", "S09", "BASE", "2026-12-10", 1))
	if !has(fs, "LOC04", "SIM_AMBIGUOUS_CATALOGUE") {
		t.Fatalf("ambiguitate nedetectata: %v", codes(fs))
	}
	if has(fs, "LOC03", "SIM_UNKNOWN_SERVICE") {
		t.Fatal("ambiguitatea nu este cod necunoscut")
	}
	// inainte de a doua versiune, codul este neambiguu
	fs = eval(t, svc("A1", "0000000000001", "S09", "BASE", "2026-03-10", 1))
	if has(fs, "LOC04", "SIM_AMBIGUOUS_CATALOGUE") {
		t.Fatalf("fals pozitiv LOC04: %v", codes(fs))
	}
}

func TestLOC05QuantityAndInterval(t *testing.T) {
	fs := eval(t, svc("A1", "0000000000001", "S01", "BASE", "2026-12-10", 0), svc("A2", "0000000000001", "S01", "BASE", "2026-12-10", -2),
		svc("A3", "0000000000001", "S01", "BASE", "2027-01-02", 1), svc("A4", "0000000000001", "S01", "BASE", "2026-12-31", 1))
	if !has(fs, "LOC05", "SIM_INVALID_QUANTITY") || !has(fs, "LOC05", "SIM_DATE_OUT_OF_INTERVAL") {
		t.Fatalf("%v", codes(fs))
	}
	for _, f := range fs {
		if f.RuleID == "LOC05" && f.AppID == "A4" {
			t.Fatal("limita inclusiva a intervalului raportat respinsa")
		}
	}
}

func TestLOC06DuplicateIsWarningOnSecondOccurrenceOnly(t *testing.T) {
	fs := eval(t, svc("A1", "0000000000001", "S01", "BASE", "2026-12-10", 1), svc("A2", "0000000000001", "S01", "BASE", "2026-12-10", 1))
	n := 0
	for _, f := range fs {
		if f.RuleID == "LOC06" {
			n++
			if f.AppID != "A2" || f.Severity != "warning" {
				t.Fatalf("%+v", f)
			}
		}
	}
	if n != 1 {
		t.Fatalf("%d constatari LOC06", n)
	}
}

func TestLOC07PersonStateVariants(t *testing.T) {
	fs := eval(t, svc("A1", "0000000000001", "S01", "BASE", "2026-12-10", 1), svc("A2", "0000000000002", "S01", "BASE", "2026-12-10", 1),
		svc("A3", "0000000000006", "S01", "BASE", "2026-12-10", 1), svc("A4", "0000000000099", "S01", "BASE", "2026-12-10", 1))
	want := map[string]string{"A2": "SIM_PERSON_NOT_INSURED", "A3": "SIM_PERSON_DECEASED", "A4": "SIM_PERSON_UNKNOWN"}
	got := map[string]string{}
	for _, f := range fs {
		if f.RuleID == "LOC07" {
			got[f.AppID] = f.LocalCode
			if f.Severity != "warning" {
				t.Errorf("LOC07 nu trebuie sa respinga automat: %s", f.Severity)
			}
		}
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s: %q, asteptat %q", k, got[k], v)
		}
	}
	if _, ok := got["A1"]; ok {
		t.Error("persoana asigurata a primit LOC07")
	}
}

func TestLOC02ContractAndPhysicianActiveOnServiceDay(t *testing.T) {
	ended := svc("A1", "0000000000001", "S01", "BASE", "2026-12-10", 1)
	ended.Stencil = "SIM002" // contractul medicului SIM002 s-a incheiat la 2026-12-01
	fs := eval(t, ended)
	found := false
	for _, f := range fs {
		if f.RuleID == "LOC02" {
			found = true
		}
	}
	if !found {
		t.Fatalf("medic inactiv nedetectat: %v", codes(fs))
	}
	before := svc("A2", "0000000000001", "S01", "BASE", "2026-11-30", 1)
	before.Stencil = "SIM002"
	for _, f := range eval(t, before) {
		if f.RuleID == "LOC02" {
			t.Fatalf("medic activ la 30.11 respins: %v", f)
		}
	}
}

func TestFindingsAreOrderedByItemThenRuleID(t *testing.T) {
	fs := eval(t, svc("A1", "0000000000002", "S99", "BASE", "2027-02-02", 0), svc("A2", "0000000000001", "S01", "BASE", "2026-12-10", 1))
	last := -1
	lastRule := ""
	for _, f := range fs {
		if f.ItemIndex < last {
			t.Fatalf("ordine pe element incalcata: %v", codes(fs))
		}
		if f.ItemIndex == last && f.RuleID < lastRule {
			t.Fatalf("ordine pe regula incalcata: %v", codes(fs))
		}
		last, lastRule = f.ItemIndex, f.RuleID
	}
}

func TestEnlistedMovementVariants(t *testing.T) {
	mv := func(app, pid, move string) Item {
		return Item{Kind: "operation", Path: "/o/" + app, AppID: app, PID: pid, MoveType: move, Date: "2026-12-10", Stencil: "SIM001"}
	}
	rq := &Request{Scope: "MF_PREVALIDATION", ProviderID: "SIM-A", UIC: "99000001", ContractNo: "C001", Stencil: "SIM001", ReportDate: "2026-12-10",
		Items: []Item{mv("O1", "0000000000001", "1"), mv("O2", "0000000000001", "3"), mv("O3", "0000000000002", "2"), mv("O4", "0000000000002", "1"), mv("O5", "0000000000099", "1")}}
	fs := loadSet(t).Evaluate(rq, fixture())
	got := map[string]string{}
	for _, f := range fs {
		if f.RuleID == "LOC08" {
			got[f.AppID] = f.LocalCode
		}
	}
	if got["O1"] != "SIM_ALREADY_ENLISTED" || got["O3"] != "SIM_NOT_ENLISTED" || got["O5"] != "SIM_ENLISTED_PERSON_UNKNOWN" {
		t.Fatalf("%v", got)
	}
	if _, bad := got["O2"]; bad {
		t.Error("modificare valida respinsa")
	}
	if _, bad := got["O4"]; bad {
		t.Error("intrare valida respinsa")
	}
}

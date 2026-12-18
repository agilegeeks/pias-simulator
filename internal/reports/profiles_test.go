package reports

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/agilegeeks/pias-simulator/internal/auth"
	"github.com/agilegeeks/pias-simulator/internal/contracts"
	"github.com/agilegeeks/pias-simulator/internal/refdata"
	"github.com/agilegeeks/pias-simulator/internal/rules"
	"github.com/agilegeeks/pias-simulator/internal/testutil"
	"github.com/agilegeeks/pias-simulator/internal/xmlx"
)

func rg(from, to string) refdata.DateRange { return refdata.DateRange{From: from, ToExcl: to} }

func fixtureRules(t *testing.T) *rules.Set {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(testutil.Root(), "rules", "mf.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	s, err := rules.Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func registry(t *testing.T) *contracts.Registry {
	t.Helper()
	dir := filepath.Join(testutil.Root(), "contracts")
	m, err := contracts.LoadManifest(filepath.Join(dir, "manifest.lock"))
	if err != nil {
		t.Fatal(err)
	}
	r, err := contracts.NewRegistry(dir, m)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func profileSnapshot() *refdata.Snapshot {
	p1 := &refdata.Person{Alias: "P01", PID: "0000000000001", CID: "00000000000000000001", Insurance: []refdata.DateRange{rg("2026-01-01", "")}}
	contractsM := map[string]*refdata.Contract{
		"C101": {ID: "C101", Provider: "SIM-A", Category: "CLIN", Range: rg("2026-01-01", "2027-01-01")},
		"C201": {ID: "C201", Provider: "SIM-A", Category: "RECA", Range: rg("2026-01-01", "2027-01-01")},
	}
	cps := []refdata.ContractPhysician{{Contract: "C101", Stencil: "SIM101", Range: rg("2026-01-01", "")}, {Contract: "C101", Stencil: "SIM102", Range: rg("2026-01-01", "")},
		{Contract: "C201", Stencil: "SIM201", Range: rg("2026-01-01", "")}}
	pack := []refdata.PackRange{{Pack: "BASE", Range: rg("2026-01-01", "")}}
	services := map[string][]refdata.ServiceVersion{
		"CL01": {{Code: "CL01", Range: rg("2026-01-01", ""), Packs: pack}},
		"CL03": {{Code: "CL03", Range: rg("2026-01-01", ""), Packs: pack}},
		"RC01": {{Code: "RC01", Range: rg("2026-01-01", ""), Tariff: "25.00"}},
		"RC03": {{Code: "RC03", Range: rg("2026-01-01", "2026-12-01"), Tariff: "20.00"}},
	}
	s := refdata.NewSnapshot([]*refdata.Person{p1}, contractsM, cps, services)
	s.Providers["SIM-A"] = &refdata.Provider{ID: "SIM-A", UIC: "99000001", Name: "Clinica SIM A", House: "SIMCAS"}
	s.PhysSpecialities = []refdata.PhysicianSpeciality{{Contract: "C101", Stencil: "SIM101", Code: "CARD", Range: rg("2026-01-01", "")},
		{Contract: "C101", Stencil: "SIM102", Code: "ORTO", Range: rg("2026-01-01", "")}}
	s.ServiceGroup = map[string]string{"CL01": "GC", "CL03": "GO"}
	s.GroupSpecialties = map[string][]string{"GC": {"CARD"}, "GO": {"ORTO"}}
	return s
}

func TestClinFeedbackIsSchemaValidAndExplainsEachRejection(t *testing.T) {
	snap := ReportSnapshot{Profile: "CLIN", AppID: "9001", RapDate: "2026-12-18", StartFrom: "2026-12-01", EndTo: "2026-12-18", ContractNo: "C101",
		Clin: []ClinSvc{
			{AppID: "1", PID: "0000000000001", Code: "CL01", Pack: "BASE", Date: "2026-12-10", Stencil: "SIM101", Speciality: "CARD", Quantity: 1, Path: "/report/clinicServices/clinicService[1]"},
			{AppID: "2", PID: "0000000000001", Code: "CL03", Pack: "BASE", Date: "2026-12-10", Stencil: "SIM101", Speciality: "CARD", Quantity: 1, Path: "/report/clinicServices/clinicService[2]"},
			{AppID: "3", PID: "0000000000001", Code: "CL01", Pack: "BASE", Date: "2026-12-10", Stencil: "SIM102", Speciality: "CARD", Quantity: 1, Path: "/report/clinicServices/clinicService[3]"},
		}}
	fb := Evaluate(fixtureRules(t), snap, "SIM-A", "99000001", profileSnapshot())
	if err := mustSchema(t, "CLIN").Validate(fb.XML); err != nil {
		t.Fatalf("feedback invalid: %v\n%s", err, fb.XML)
	}
	if fb.Result != "partial" {
		t.Fatalf("rezultat %s", fb.Result)
	}
	codes := map[string]string{}
	for _, it := range fb.Items {
		for _, f := range it.Findings {
			codes[it.AppID] = f.LocalCode
		}
	}
	if codes["2"] != "SIM_SPECIALITY_NOT_ALLOWED" || codes["3"] != "SIM_PHYSICIAN_SPECIALITY_MISSING" || codes["1"] != "" {
		t.Fatalf("coduri: %v", codes)
	}
	if !strings.Contains(string(fb.XML), "<laboratoriesServices/>") {
		t.Error("laboratoriesServices este obligatoriu in Feedback_Clinic.xsd")
	}
}

func mustSchema(t *testing.T, rt string) interface{ Validate([]byte) error } {
	t.Helper()
	s, err := FeedbackSchema(registry(t), rt)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestRecaFeedbackIsSchemaValidWithSeries(t *testing.T) {
	snap := ReportSnapshot{Profile: "RECA", AppID: "8001", RapDate: "2026-12-18", StartFrom: "2026-12-01", EndTo: "2026-12-18", ContractNo: "C201",
		Reca: []RecaEp{{AppID: "100", PID: "0000000000001", CID: "00000000000000000001", MerDate: "2026-12-10", MerEnd: "2026-12-20", Path: "/report/recoveryAmbServices/recoveryAmbService[1]",
			Services: []RecaSvc{{AppID: "101", Code: "RC01", Date: "2026-12-10", Path: "/p/s[1]",
				Days: []RecaDay{{Date: "2026-12-10", Path: "/p/s[1]/d[1]"}, {Date: "2026-12-10", Path: "/p/s[1]/d[2]"}, {Date: "2026-12-30", Path: "/p/s[1]/d[3]"}}},
				{AppID: "102", Code: "RC03", Date: "2026-12-10", Path: "/p/s[2]"}}}}}
	fb := Evaluate(fixtureRules(t), snap, "SIM-A", "99000001", profileSnapshot())
	if err := mustSchema(t, "RECA").Validate(fb.XML); err != nil {
		t.Fatalf("feedback invalid: %v\n%s", err, fb.XML)
	}
	got := map[string]string{}
	for _, it := range fb.Items {
		for _, f := range it.Findings {
			got[it.Path] = f.LocalCode
		}
	}
	if got["/p/s[1]/d[2]"] != "SIM_SERIES_DAY_REPEATED" || got["/p/s[1]/d[3]"] != "SIM_SERIES_DAY_OUT_OF_RANGE" || got["/p/s[2]"] != "SIM_SERVICE_NOT_ACTIVE" {
		t.Fatalf("coduri: %v", got)
	}
	if fb.Result != "partial" {
		t.Fatalf("rezultat %s", fb.Result)
	}
}

func parseRoot(t *testing.T, xml string) *xmlx.Node {
	t.Helper()
	n, err := xmlx.ParseBytes([]byte(xml), 64)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func report(root, body string) string {
	return "<report xmlns=\"http://www.cnas.ro/siui/2.0\" " + root + ">" + body + "</report>"
}

const clinRoot = `AppID="1" fiscalCode="99000001" contractNo="C101" reportingDate="2026-12-18" startFrom="2026-12-01" endTo="2026-12-18"`
const recaRoot = `AppID="1" fiscalCode="99000001" contractNo="C201" reportingDate="2026-12-18" startFrom="2026-12-01" endTo="2026-12-18"`

func TestClinNormalizeRefusesUnsupportedAndKeepsEmptyContainers(t *testing.T) {
	sess := &auth.Session{UIC: "99000001"}
	for _, c := range []struct{ name, body, want string }{
		{"card pe serviciu", `<clinicServices><clinicService AppID="1" cardNo="1234567890123456"/></clinicServices>`, "SIM_UNSUPPORTED_SUBTYPE"},
		{"AppID nenumeric", `<clinicServices><clinicService AppID="x1"/></clinicServices>`, "SIM_APPID_NOT_DECIMAL"},
		{"AppID duplicat", `<clinicServices><clinicService AppID="1"/><clinicService AppID="1"/></clinicServices>`, "SIM_AMBIGUOUS_APPID"},
		{"laborator", `<laboratoriesServices><laboratoriesService AppID="1"/></laboratoriesServices>`, "SIM_UNSUPPORTED_SUBTYPE"},
	} {
		if _, f := normalizeClin(parseRoot(t, report(clinRoot, c.body)), sess); f == nil || f.Local != c.want {
			t.Errorf("%s: %+v", c.name, f)
		}
	}
	snap, f := normalizeClin(parseRoot(t, report(clinRoot, `<laboratoriesServices/>`)), sess)
	if f != nil || snap.Profile != "CLIN" {
		t.Errorf("container gol: %+v", f)
	}
}

func TestRecaNormalizeRefusesNominalDataAndOtherPersonTypes(t *testing.T) {
	sess := &auth.Session{UIC: "99000001"}
	for _, ep := range []string{`personType="ASIGURAT" personFirstName="X"`, `personType="ASIGURAT" birthDate="1990-01-01"`, `personType="CARD_EURO"`} {
		body := `<recoveryAmbServices><recoveryAmbService AppID="9" ` + ep + `/></recoveryAmbServices>`
		if _, f := normalizeReca(parseRoot(t, report(recaRoot, body)), sess); f == nil || f.Local != "SIM_UNSUPPORTED_SUBTYPE" {
			t.Errorf("%s: %+v", ep, f)
		}
	}
	other := report(`AppID="1" fiscalCode="99000002" contractNo="C201" reportingDate="2026-12-18" startFrom="2026-12-01" endTo="2026-12-18"`, `<recoveryAmbServices/>`)
	if _, f := normalizeReca(parseRoot(t, other), sess); f == nil || f.Local != "SIM_ACCESS_DENIED" {
		t.Errorf("alt furnizor: %+v", f)
	}
}

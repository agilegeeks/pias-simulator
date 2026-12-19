package contracts

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/agilegeeks/pias-simulator/internal/testutil"
)

func dir() string { return filepath.Join(testutil.Root(), "contracts") }

func TestManifestVerifyAndByteFlip(t *testing.T) {
	m, err := LoadManifest(filepath.Join(dir(), "manifest.lock"))
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Artifacts) != 38 {
		t.Fatalf("%d artefacte", len(m.Artifacts))
	}
	if err := m.Verify(filepath.Join(dir(), "sources")); err != nil {
		t.Fatalf("surse nealterate: %v", err)
	}
	// copie cu un octet modificat: verificarea trebuie sa se opreasca
	tmp := t.TempDir()
	for _, a := range m.Artifacts {
		b, err := os.ReadFile(filepath.Join(dir(), "sources", a.Path))
		if err != nil {
			t.Fatal(err)
		}
		dst := filepath.Join(tmp, a.Path)
		_ = os.MkdirAll(filepath.Dir(dst), 0o755)
		if a.Path == "xsd/validare/GetInsuredResponse.xsd" {
			b[len(b)/2] ^= 0x01
		}
		if err := os.WriteFile(dst, b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := m.Verify(tmp); err == nil {
		t.Fatal("modificarea unui octet nu a oprit verificarea")
	}
}

func TestRegistryCompilesAndRoutes(t *testing.T) {
	m, _ := LoadManifest(filepath.Join(dir(), "manifest.lock"))
	reg, err := NewRegistry(dir(), m)
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []Key{
		{Service: "SiuiInsuredWS", Operation: "getInsured", Direction: "response"},
		{Service: "SiuiWS", Operation: "sendReport", ReportType: "MF", Direction: "request"},
		{Service: "SiuiValidateWS", Operation: "validateReport", ReportType: "MF", RequestType: "RQ_MF_SERVICES", Direction: "request"},
	} {
		if _, err := reg.Schema(k); err != nil {
			t.Errorf("%+v: %v", k, err)
		}
	}
	// M5: CLIN and RECA have their own routes; REC is the getCatalogues partner code only.
	for _, k := range []Key{
		{Service: "SiuiWS", Operation: "sendReport", ReportType: "CLIN", Direction: "request"},
		{Service: "SiuiWS", Operation: "sendReport", ReportType: "RECA", Direction: "request"},
		{Service: "SiuiWS", Operation: "getCatalogues", ReportType: "REC", Direction: "response"},
		{Service: "SiuiWS", Operation: "getProviderInfo", ReportType: "RECA", Direction: "response"},
		{Service: "SiuiValidateWS", Operation: "validateReport", ReportType: "CLIN", RequestType: "RQ_CLIN_SRV", Direction: "response"},
		{Service: "SiuiValidateWS", Operation: "validateReport", ReportType: "RECA", RequestType: "RQ_RECA_SRV", Direction: "request"},
	} {
		if _, err := reg.Schema(k); err != nil {
			t.Errorf("%+v: %v", k, err)
		}
	}
	for _, k := range []Key{
		{Service: "SiuiWS", Operation: "getCatalogues", ReportType: "RECA", Direction: "response"}, // REC is not RECA
		{Service: "SiuiWS", Operation: "getProviderInfo", ReportType: "REC", Direction: "response"},
		{Service: "SiuiWS", Operation: "sendReport", ReportType: "REC", Direction: "request"},
		{Service: "SiuiWS", Operation: "sendReport", ReportType: "PARA", Direction: "request"},
		{Service: "SiuiValidateWS", Operation: "validateReport", ReportType: "CLIN", RequestType: "RQ_RECA_SRV", Direction: "request"},
		{Service: "SiuiValidateWS", Operation: "validateReport", ReportType: "MF", RequestType: "RQ_CLIN_SRV", Direction: "request"},
	} {
		if _, err := reg.Schema(k); err == nil {
			t.Errorf("ruta %+v nu trebuie sa existe (REC si RECA nu sunt sinonime)", k)
		}
	}
	// M6: SIPE routes. The PE documents (pel/1.0) and the prevalidation documents (siui/2.0) are distinct files.
	for _, k := range []Key{
		{Service: "SiuiWS", Operation: "generatePrescriptionSeries", Direction: "response"},
		{Service: "SiuiWS", Operation: "getPrescriptionSeriesInfo", Direction: "response"},
		{Service: "SiuiValidateWS", Operation: "validatePrescription", ReportType: "MF", Direction: "request"},
		{Service: "SiuiValidateWS", Operation: "validatePrescription", ReportType: "MF", Direction: "response"},
		{Service: "EPrescriptionWS", Operation: "processPrescribedPrescription", Direction: "request"},
		{Service: "EPrescriptionWS", Operation: "processPrescribedPrescription", Direction: "response"},
		{Service: "EPrescriptionWS", Operation: "getPrescribedPrescription", Direction: "response"},
		{Service: "EPrescriptionWS", Operation: "getStatusForPrescriptions", Direction: "response"},
	} {
		if _, err := reg.Schema(k); err != nil {
			t.Errorf("%+v: %v", k, err)
		}
	}
	for _, k := range []Key{
		{Service: "EPrescriptionWS", Operation: "processIssuedPrescription", Direction: "request"}, // pharmacy side: not delivered
		{Service: "EPrescriptionWS", Operation: "cancelPrescribedPrescription", Direction: "request"},
	} {
		if _, err := reg.Schema(k); err == nil {
			t.Errorf("ruta %+v nu trebuie sa existe", k)
		}
	}
	// the six routes of the same name share no compiled schema: distinct files per profile
	a, _ := reg.Schema(Key{Service: "SiuiWS", Operation: "sendReport", ReportType: "CLIN", Direction: "request"})
	b, _ := reg.Schema(Key{Service: "SiuiWS", Operation: "sendReport", ReportType: "RECA", Direction: "request"})
	if a == b || a.Name == b.Name {
		t.Errorf("CLIN si RECA trebuie sa foloseasca scheme diferite: %s / %s", a.Name, b.Name)
	}
}

func TestWSDLLocalizationKeepsEverythingButLocation(t *testing.T) {
	w, err := LoadWSDL(dir())
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range Services {
		loc, ok := w.Localized(s, "https://pias:8443")
		if !ok {
			t.Fatalf("%s: WSDL lipsa", s)
		}
		if same, why := SemanticallyEqualExceptLocation(w.Raw[s], loc); !same {
			t.Errorf("%s: WSDL-ul localizat difera in afara atributului location: %s", s, why)
		}
		if string(loc) == string(w.Raw[s]) {
			t.Errorf("%s: adresa nu a fost rescrisa", s)
		}
	}
	// o modificare in afara adresei trebuie detectata
	loc, _ := w.Localized("SiuiWS", "https://pias:8443")
	tampered := append([]byte(nil), loc...)
	tampered = []byte(string(tampered[:len(tampered)/2]) + "X" + string(tampered[len(tampered)/2+1:]))
	if same, _ := SemanticallyEqualExceptLocation(w.Raw["SiuiWS"], tampered); same {
		t.Error("alterarea nu a fost detectata")
	}
}

func TestMatrixListsEveryWSDLOperationHonestly(t *testing.T) {
	w, _ := LoadWSDL(dir())
	entries := BuildMatrix(w, "rev", map[string]bool{})
	impl, unsup := 0, 0
	for _, e := range entries {
		switch e.Status {
		case "implemented":
			impl++
		case "unsupported":
			unsup++
		case "contract_tested":
			t.Error("fara teste, nu poate exista contract_tested")
		}
	}
	if impl < 9 || unsup == 0 {
		t.Fatalf("implemented=%d unsupported=%d", impl, unsup)
	}
}

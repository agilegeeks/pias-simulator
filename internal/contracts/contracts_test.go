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
	if len(m.Artifacts) != 16 {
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
	if _, err := reg.Schema(Key{Service: "SiuiWS", Operation: "sendReport", ReportType: "CLIN", Direction: "request"}); err == nil {
		t.Error("ruta CLIN nu trebuie sa existe in MVP")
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

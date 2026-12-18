package card

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/agilegeeks/pias-simulator/internal/testutil"
)

func TestRejectSecrets(t *testing.T) {
	for _, body := range []string{`{"pin":"1234"}`, `{"PIN":"x"}`, `{"insertion_id":"ins-0000000000000000","Password":"p"}`, `{"puk":"1"}`} {
		if e := rejectSecrets([]byte(body)); e == nil || e.Code != "SIM_PIN_NOT_ACCEPTED" {
			t.Errorf("%s: asteptat SIM_PIN_NOT_ACCEPTED, primit %v", body, e)
		}
	}
	if e := rejectSecrets([]byte(`{"insertion_id":"ins-0000000000000000","context":"test"}`)); e != nil {
		t.Errorf("corp valid respins: %v", e)
	}
}

func TestOriginAndHostAllowlists(t *testing.T) {
	s := &Service{Cfg: DefaultConfig(nil)}
	if !s.OriginAllowed("https://localhost:3000") || s.OriginAllowed("https://evil.example") || s.OriginAllowed("*") || s.OriginAllowed("") {
		t.Error("lista de origini declarate nu se comporta exact")
	}
	if !s.HostAllowed("localhost:8090") || s.HostAllowed("evil.example:8090") || s.HostAllowed("localhost") {
		t.Error("lista de gazde declarate nu se comporta exact")
	}
}

func TestInputPatterns(t *testing.T) {
	s := &Service{Cfg: DefaultConfig(nil)}
	ok := SignIn{InsertionID: "ins-0123456789abcdef", ServiceID: "SVC-1", PatientAlias: "P01", PhysicianStencil: "SIM001", Digest: strings.Repeat("a", 64)}
	if e := s.validateSign(ok); e != nil {
		t.Fatalf("cerere valida respinsa: %v", e)
	}
	for name, mut := range map[string]func(*SignIn){
		"digest scurt":     func(x *SignIn) { x.Digest = "abc" },
		"digest majuscule": func(x *SignIn) { x.Digest = strings.Repeat("A", 64) },
		"serviciu rau":     func(x *SignIn) { x.ServiceID = "a b" },
		"inserare rea":     func(x *SignIn) { x.InsertionID = "x" },
	} {
		in := ok
		mut(&in)
		if e := s.validateSign(in); e == nil || e.Status != 400 {
			t.Errorf("%s: asteptat 400, primit %v", name, e)
		}
	}
}

// TestCardOpenAPIMatchesRoutes keeps api/card.openapi.yaml and the agent routes in step.
func TestCardOpenAPIMatchesRoutes(t *testing.T) {
	root := testutil.Root()
	src, err := os.ReadFile(filepath.Join(root, "internal", "card", "http.go"))
	if err != nil {
		t.Fatal(err)
	}
	routes := map[string]bool{}
	for _, m := range regexp.MustCompile(`mux\.HandleFunc\("(GET|POST) (/[^"]+)"`).FindAllStringSubmatch(string(src), -1) {
		routes[m[1]+" "+m[2]] = true
	}
	raw, err := os.ReadFile(filepath.Join(root, "api", "card.openapi.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Paths map[string]map[string]any `yaml:"paths"`
	}
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	spec := map[string]bool{}
	for p, ops := range doc.Paths {
		for m := range ops {
			spec[strings.ToUpper(m)+" "+p] = true
		}
	}
	for r := range routes {
		if !spec[r] {
			t.Errorf("ruta fara descriere OpenAPI: %s", r)
		}
	}
	for s := range spec {
		if !routes[s] {
			t.Errorf("descriere OpenAPI fara ruta: %s", s)
		}
	}
	if len(routes) < 9 {
		t.Errorf("prea putine rute detectate: %d", len(routes))
	}
}

func TestPinFieldAbsentFromProtocolSchemas(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join(testutil.Root(), "api", "card.openapi.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Components struct {
			Schemas map[string]struct {
				Properties map[string]any `yaml:"properties"`
			} `yaml:"schemas"`
		} `yaml:"components"`
	}
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	for name, sc := range doc.Components.Schemas {
		for p := range sc.Properties {
			if strings.EqualFold(p, "pin") || strings.EqualFold(p, "puk") {
				t.Errorf("schema %s contine campul %s: protocolul nu primeste PIN", name, p)
			}
		}
	}
}

package admin

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/agilegeeks/pias-simulator/internal/testutil"
)

// TestOpenAPIMatchesRoutes keeps api/admin.openapi.yaml and the registered routes in step.
func TestOpenAPIMatchesRoutes(t *testing.T) {
	root := testutil.Root()
	src, err := os.ReadFile(filepath.Join(root, "internal", "admin", "admin.go"))
	if err != nil {
		t.Fatal(err)
	}
	routes := map[string]bool{}
	for _, m := range regexp.MustCompile(`read\("([^"]+)"`).FindAllStringSubmatch(string(src), -1) {
		routes["GET "+m[1]] = true
	}
	for _, m := range regexp.MustCompile(`mut\("([A-Z]+)", "([^"]+)"`).FindAllStringSubmatch(string(src), -1) {
		routes[m[1]+" "+m[2]] = true
	}
	for _, m := range regexp.MustCompile(`mux\.HandleFunc\("GET (/[^"]+)"`).FindAllStringSubmatch(string(src), -1) {
		routes["GET "+m[1]] = true
	}
	for _, m := range regexp.MustCompile(`mux\.HandleFunc\("(POST|DELETE) (/[^"]+)"`).FindAllStringSubmatch(string(src), -1) {
		routes[m[1]+" "+m[2]] = true
	}
	raw, err := os.ReadFile(filepath.Join(root, "api", "admin.openapi.yaml"))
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
	if len(routes) < 25 {
		t.Errorf("prea putine rute detectate: %d", len(routes))
	}
}

// Package contracts verifies the pinned PIAS sources, compiles XML Schemas under an
// explicit routing key, and serves localized WSDL copies.
package contracts

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"

	"github.com/agilegeeks/pias-simulator/internal/xmlx"
)

type Artifact struct {
	Path         string   `json:"path"`
	SHA256       string   `json:"sha256"`
	Commit       string   `json:"commit"`
	Provenance   string   `json:"provenance"`
	Kind         string   `json:"kind"`
	Dependencies []string `json:"dependencies"`
}

type Manifest struct {
	Repository string     `json:"repository"`
	Commit     string     `json:"commit"`
	Artifacts  []Artifact `json:"artifacts"`
}

func LoadManifest(path string) (*Manifest, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var m Manifest
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, fmt.Errorf("manifest.lock invalid: %w", err)
	}
	if m.Commit == "" || len(m.Artifacts) == 0 {
		return nil, fmt.Errorf("manifest.lock incomplet")
	}
	return &m, nil
}

// Verify checks every artifact byte-for-byte (SHA-256 over the original bytes) under
// sourcesDir and that every declared dependency is itself in the manifest.
func (m *Manifest) Verify(sourcesDir string) error {
	known := map[string]bool{}
	for _, a := range m.Artifacts {
		known[a.Path] = true
	}
	for _, a := range m.Artifacts {
		b, err := os.ReadFile(filepath.Join(sourcesDir, filepath.FromSlash(a.Path)))
		if err != nil {
			return fmt.Errorf("sursa lipsa: %s", a.Path)
		}
		sum := sha256.Sum256(b)
		if hex.EncodeToString(sum[:]) != a.SHA256 {
			return fmt.Errorf("sursa neverificata (hash diferit): %s", a.Path)
		}
		if a.Commit != m.Commit {
			return fmt.Errorf("commit diferit in manifest pentru %s", a.Path)
		}
		for _, d := range a.Dependencies {
			if !known[filepath.ToSlash(d)] {
				return fmt.Errorf("dependenta lipsa din manifest: %s (din %s)", d, a.Path)
			}
		}
	}
	return nil
}

// Key identifies a schema binding (spec 5.2): shared roots such as request/response
// across routes must never collapse into a single compiled schema.
type Key struct {
	Service     string
	Operation   string
	ReportType  string
	RequestType string
	Direction   string // request | response
	Revision    string
}

type route struct {
	Key  Key
	File string // relative to sources/xsd
}

type Registry struct {
	Revision string
	dir      string
	mu       sync.Mutex
	files    map[string]*xmlx.Schema
	routes   map[Key]string
}

// NewRegistry compiles the schemas needed for the delivered operations.
func NewRegistry(contractsDir string, m *Manifest) (*Registry, error) {
	sources := filepath.Join(contractsDir, "sources")
	if err := xmlx.InitLibxml(sources); err != nil {
		return nil, err
	}
	r := &Registry{Revision: m.Commit, dir: filepath.Join(sources, "xsd"), files: map[string]*xmlx.Schema{}, routes: map[Key]string{}}
	rev := m.Commit
	add := func(svc, op, rt, qt, dir, file string) {
		r.routes[Key{svc, op, rt, qt, dir, rev}] = file
	}
	for _, op := range []string{"getInsured", "getInsuredByCID"} {
		add("SiuiInsuredWS", op, "", "", "response", "validare/GetInsuredResponse.xsd")
	}
	add("SiuiWS", "getCatalogues", "MF", "", "response", "raportare/NomenclaturesMF.xsd")
	add("SiuiWS", "getProviderInfo", "MF", "", "response", "raportare/PersonalizedFileMF.xsd")
	add("SiuiWS", "getProviderInfoForPhysician", "MF", "", "response", "raportare/PersonalizedFileMF.xsd")
	add("SiuiWS", "sendReport", "MF", "", "request", "raportare/ImportPhysicianReport.xsd")
	add("SiuiWS", "getReportFeedback", "MF", "", "response", "raportare/FeedbackPhysicianReport.xsd")
	for _, op := range []string{"validateEnlisted", "validateReport"} {
		add("SiuiValidateWS", op, "MF", "RQ_MF_ENLISTED", "request", "validare/PrimaryCareEnlistedValidateRequest.xsd")
		add("SiuiValidateWS", op, "MF", "RQ_MF_ENLISTED", "response", "validare/PrimaryCareEnlistedValidateResponse.xsd")
	}
	add("SiuiValidateWS", "validateReport", "MF", "RQ_MF_SERVICES", "request", "validare/PrimaryCareServicesValidateRequest.xsd")
	add("SiuiValidateWS", "validateReport", "MF", "RQ_MF_SERVICES", "response", "validare/PrimaryCareServicesValidateResponse.xsd")
	// M5: distinct document profiles with their own routing. REC (getCatalogues) and RECA
	// (everything else) are different codes and are never mapped to each other.
	add("SiuiWS", "getCatalogues", "CLIN", "", "response", "raportare/NomenclatoareClinic.xsd")
	add("SiuiWS", "getCatalogues", "REC", "", "response", "raportare/NomenclatoareRecuperare.xsd")
	add("SiuiWS", "getProviderInfo", "CLIN", "", "response", "raportare/PersonalizedFileClinic.xsd")
	add("SiuiWS", "getProviderInfo", "RECA", "", "response", "raportare/PersonalizedFileRecoveryAmb.xsd")
	add("SiuiWS", "sendReport", "CLIN", "", "request", "raportare/ImportClinicReport.xsd")
	add("SiuiWS", "sendReport", "RECA", "", "request", "raportare/ImportRecoveryAmbReport.xsd")
	add("SiuiWS", "getReportFeedback", "CLIN", "", "response", "raportare/Feedback_Clinic.xsd")
	add("SiuiWS", "getReportFeedback", "RECA", "", "response", "raportare/Feedback_RECA_RECS.xsd")
	add("SiuiValidateWS", "validateReport", "CLIN", "RQ_CLIN_SRV", "request", "validare/ClinicSpecialityServicesValidateRequest.xsd")
	add("SiuiValidateWS", "validateReport", "CLIN", "RQ_CLIN_SRV", "response", "validare/ClinicSpecialityServicesValidateResponse.xsd")
	add("SiuiValidateWS", "validateReport", "RECA", "RQ_RECA_SRV", "request", "validare/RecoveryAmbulatoryServicesValidateRequest.xsd")
	add("SiuiValidateWS", "validateReport", "RECA", "RQ_RECA_SRV", "response", "validare/RecoveryAmbulatoryServicesValidateResponse.xsd")
	// M6: SIPE. The series export, the prevalidation (siui/2.0 namespace) and the PE documents
	// (pel/1.0 namespace) are distinct routes: the same root names never collapse.
	for _, op := range []string{"generatePrescriptionSeries", "getPrescriptionSeriesInfo"} {
		add("SiuiWS", op, "", "", "response", "prescriere/ePrescriptionSeries.xsd")
	}
	add("SiuiValidateWS", "validatePrescription", "MF", "", "request", "validare/PhysicianPrescriptionsValidateRequest.xsd")
	add("SiuiValidateWS", "validatePrescription", "MF", "", "response", "validare/PhysicianPrescriptionsValidateResponse.xsd")
	add("EPrescriptionWS", "processPrescribedPrescription", "", "", "request", "prescriere/PhysicianDrugPERequest.xsd")
	add("EPrescriptionWS", "processPrescribedPrescription", "", "", "response", "prescriere/PhysicianDrugPEResponse.xsd")
	add("EPrescriptionWS", "getPrescribedPrescription", "", "", "response", "prescriere/PhysicianDrugPEResponse.xsd")
	add("EPrescriptionWS", "getStatusForPrescriptions", "", "", "response", "prescriere/getStatusForPrescriptionsResponse.xsd")
	files := map[string]bool{}
	for _, f := range r.routes {
		files[f] = true
	}
	var names []string
	for f := range files {
		names = append(names, f)
	}
	sort.Strings(names)
	for _, f := range names {
		s, err := xmlx.CompileSchema(filepath.Join(r.dir, filepath.FromSlash(f)))
		if err != nil {
			return nil, err
		}
		r.files[f] = s
	}
	return r, nil
}

func (r *Registry) Schema(k Key) (*xmlx.Schema, error) {
	k.Revision = r.Revision
	f, ok := r.routes[k]
	if !ok {
		return nil, fmt.Errorf("nicio schema pentru ruta %s/%s/%s/%s/%s", k.Service, k.Operation, k.ReportType, k.RequestType, k.Direction)
	}
	return r.files[f], nil
}

func (r *Registry) Count() int { return len(r.files) }

// Routes lists the keys (for /capabilities).
func (r *Registry) Routes() map[Key]string {
	out := make(map[Key]string, len(r.routes))
	for k, v := range r.routes {
		out[k] = v
	}
	return out
}

// ---------------------------------------------------------------- WSDL

var Services = []string{"SiuiWS", "SiuiInsuredWS", "SiuiValidateWS", "EPrescriptionWS"}

var locRe = regexp.MustCompile(`location="https?://[^"]*/svapntws/services/(\w+)"`)

type WSDL struct {
	Raw   map[string][]byte
	Ops   map[string][]string // service -> operation names
	NS    map[string]string   // service -> target namespace
	Style map[string]string   // service -> style
}

func LoadWSDL(contractsDir string) (*WSDL, error) {
	w := &WSDL{Raw: map[string][]byte{}, Ops: map[string][]string{}, NS: map[string]string{}, Style: map[string]string{}}
	for _, s := range Services {
		b, err := os.ReadFile(filepath.Join(contractsDir, "sources", "wsdl", s+".wsdl"))
		if err != nil {
			return nil, err
		}
		w.Raw[s] = b
		doc, err := xmlx.ParseBytes(b, 128)
		if err != nil {
			return nil, fmt.Errorf("%s.wsdl: %w", s, err)
		}
		w.NS[s] = doc.A("targetNamespace")
		const wsdlNS = "http://schemas.xmlsoap.org/wsdl/"
		for _, pt := range doc.ChildrenNamed(wsdlNS, "portType") {
			for _, op := range pt.ChildrenNamed(wsdlNS, "operation") {
				w.Ops[s] = append(w.Ops[s], op.A("name"))
			}
		}
		for _, bnd := range doc.ChildrenNamed(wsdlNS, "binding") {
			for _, c := range bnd.Children {
				if c.Local == "binding" {
					w.Style[s] = c.A("style")
				}
			}
		}
	}
	return w, nil
}

func (w *WSDL) HasOperation(service, op string) bool {
	for _, o := range w.Ops[service] {
		if o == op {
			return true
		}
	}
	return false
}

// Localized returns the WSDL with service addresses rewritten to the configured public
// URL. Only the soap:address location attribute changes; namespaces stay intact.
func (w *WSDL) Localized(service, publicURL string) ([]byte, bool) {
	raw, ok := w.Raw[service]
	if !ok {
		return nil, false
	}
	base := strings.TrimRight(publicURL, "/")
	out := locRe.ReplaceAllFunc(raw, func(m []byte) []byte {
		sub := locRe.FindSubmatch(m)
		return []byte(`location="` + base + `/svapntws/services/` + string(sub[1]) + `"`)
	})
	return out, true
}

// SemanticallyEqualExceptLocation reports whether two WSDL documents differ only in the
// soap:address location attribute (the only permitted difference).
func SemanticallyEqualExceptLocation(a, b []byte) (bool, string) {
	na, err := xmlx.ParseBytes(a, 256)
	if err != nil {
		return false, err.Error()
	}
	nb, err := xmlx.ParseBytes(b, 256)
	if err != nil {
		return false, err.Error()
	}
	return eqNode(na, nb)
}

func eqNode(a, b *xmlx.Node) (bool, string) {
	if a.Space != b.Space || a.Local != b.Local {
		return false, "element diferit: " + a.Path()
	}
	if len(a.Attrs) != len(b.Attrs) || len(a.Children) != len(b.Children) {
		return false, "structura diferita: " + a.Path()
	}
	if !bytes.Equal(bytes.TrimSpace([]byte(a.Text)), bytes.TrimSpace([]byte(b.Text))) {
		return false, "text diferit: " + a.Path()
	}
	for i, at := range a.Attrs {
		bt := b.Attrs[i]
		if at.Space != bt.Space || at.Local != bt.Local {
			return false, "atribut diferit: " + a.Path()
		}
		if at.Value != bt.Value && !(a.Local == "address" && at.Local == "location") {
			return false, "valoare diferita: " + a.Path() + "@" + at.Local
		}
	}
	for i := range a.Children {
		if ok, why := eqNode(a.Children[i], b.Children[i]); !ok {
			return false, why
		}
	}
	return true, ""
}

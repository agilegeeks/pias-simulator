// Package rules is the declarative MF rule engine. YAML selects a compiled evaluator
// from a fixed list; no code or external data source can be reached from the YAML.
package rules

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/agilegeeks/pias-simulator/internal/refdata"
)

type Variant struct {
	LocalCode string `yaml:"local_code" json:"local_code"`
	Message   string `yaml:"message" json:"message"`
}

type Rule struct {
	ID        string             `yaml:"id" json:"id"`
	Version   int                `yaml:"version" json:"version"`
	Source    string             `yaml:"source" json:"source"`
	SourceRef string             `yaml:"source_ref" json:"source_ref"`
	Evidence  string             `yaml:"evidence" json:"evidence,omitempty"`
	Evaluator string             `yaml:"evaluator" json:"evaluator"`
	Scope     []string           `yaml:"scope" json:"scope"`
	Severity  string             `yaml:"severity" json:"severity"`
	LocalCode string             `yaml:"local_code" json:"local_code"`
	Message   string             `yaml:"message" json:"message"`
	Enabled   bool               `yaml:"enabled" json:"enabled"`
	Variants  map[string]Variant `yaml:"variants" json:"variants,omitempty"`
	Tests     []string           `yaml:"tests" json:"tests,omitempty"`
	Notes     string             `yaml:"notes" json:"notes,omitempty"`
}

type fileDoc struct {
	Rules []Rule `yaml:"rules"`
}

// Set is an immutable, versioned rule set.
type Set struct {
	Version string
	SHA256  string
	Source  string // raw YAML (stored so referenced versions survive file changes)
	Rules   []Rule // sorted by ID
	byID    map[string]*Rule
}

var validSources = map[string]bool{"SCHEMA": true, "DOCUMENTED": true, "OBSERVED": true, "INFERRED": true, "SCENARIO": true}
var validScopes = map[string]bool{"MF_PREVALIDATION": true, "MF_PERIODIC": true, "MF_INGEST": true, "ACCESS": true,
	"CLIN_PREVALIDATION": true, "CLIN_PERIODIC": true, "CLIN_INGEST": true, "RECA_PREVALIDATION": true, "RECA_PERIODIC": true, "RECA_INGEST": true}

// Parse validates and builds a rule set from YAML.
func Parse(yamlText []byte) (*Set, error) {
	var doc fileDoc
	dec := yaml.NewDecoder(strings.NewReader(string(yamlText)))
	dec.KnownFields(true)
	if err := dec.Decode(&doc); err != nil {
		return nil, fmt.Errorf("reguli YAML invalide: %w", err)
	}
	seen := map[string]bool{}
	codes := map[string]string{}
	for i := range doc.Rules {
		r := &doc.Rules[i]
		if r.ID == "" {
			return nil, fmt.Errorf("regula #%d fara id", i+1)
		}
		if seen[r.ID] {
			return nil, fmt.Errorf("regula duplicata: %s", r.ID)
		}
		seen[r.ID] = true
		if !validSources[r.Source] {
			return nil, fmt.Errorf("%s: sursa inexistenta %q", r.ID, r.Source)
		}
		if r.Source == "OBSERVED" && r.Evidence == "" {
			return nil, fmt.Errorf("%s: OBSERVED necesita dovada autorizata (niciun comportament nu este OBSERVED la pornire)", r.ID)
		}
		if _, ok := evaluators[r.Evaluator]; !ok {
			return nil, fmt.Errorf("%s: evaluator necunoscut %q", r.ID, r.Evaluator)
		}
		if r.Severity != "error" && r.Severity != "warning" && r.Severity != "structural" {
			return nil, fmt.Errorf("%s: severitate invalida %q", r.ID, r.Severity)
		}
		for _, sc := range r.Scope {
			if !validScopes[sc] {
				return nil, fmt.Errorf("%s: domeniu necunoscut %q", r.ID, sc)
			}
		}
		for _, code := range append([]string{r.LocalCode}, variantCodes(r)...) {
			if code == "" {
				continue
			}
			if prev, ok := codes[code]; ok && prev != r.ID {
				return nil, fmt.Errorf("cod local duplicat %s (%s si %s)", code, prev, r.ID)
			}
			codes[code] = r.ID
		}
	}
	sort.Slice(doc.Rules, func(i, j int) bool { return doc.Rules[i].ID < doc.Rules[j].ID })
	sum := sha256.Sum256(yamlText)
	s := &Set{SHA256: hex.EncodeToString(sum[:]), Source: string(yamlText), Rules: doc.Rules, byID: map[string]*Rule{}}
	s.Version = "mf-rules-" + s.SHA256[:12]
	for i := range s.Rules {
		s.byID[s.Rules[i].ID] = &s.Rules[i]
	}
	return s, nil
}

func variantCodes(r *Rule) []string {
	var out []string
	for _, v := range r.Variants {
		out = append(out, v.LocalCode)
	}
	sort.Strings(out)
	return out
}

func (s *Set) Get(id string) *Rule { return s.byID[id] }

// ---------------------------------------------------------------------------- input

type Item struct {
	Kind          string // service | operation | dailyCure (RECA series day)
	Path          string
	AppID         string
	PID, CID      string
	Code, Pack    string
	Date          string
	Stencil       string
	Quantity      int
	MoveType      string
	Event         string
	ParentStencil string
	ParentAppID   string
	// M5: reported speciality (CLIN) and the series a day belongs to (RECA).
	Speciality string
	Series     string // path of the owning service for dailyCure items
	SeriesFrom string // first admissible day of the series (service date)
	SeriesTo   string // last admissible day (end of the medical recommendation), "" = open
	// M6: facts of a prescription (kind "rx") or of one of its drugs (kind "rxdrug").
	Rx *RxItem
}

type Request struct {
	Scope      string
	ProviderID string
	UIC        string
	ContractNo string
	Stencil    string // request- or physician-level stencil
	ReportDate string
	PeriodFrom string
	PeriodTo   string
	Items      []Item
	// NoPack is true for profiles whose services carry no package (RECA).
	NoPack bool
	// M6: registry state of the numbers named by the request and the current civil day.
	RxNumbers map[string]RxNumber
	Today     string
	// Deferred holds service IDs kept pending by the virtual card while offline (LOC10).
	Deferred map[string]bool
}

type Finding struct {
	RuleID     string `json:"rule_id"`
	Severity   string `json:"severity"`
	Source     string `json:"source"`
	SourceRef  string `json:"source_ref"`
	EntityPath string `json:"entity_path"`
	AppID      string `json:"app_id"`
	LocalCode  string `json:"local_code"`
	Message    string `json:"message"`
	ItemIndex  int    `json:"item_index"`
}

type hit struct {
	variant string
	detail  string
}

type evalFn func(rq *Request, it *Item, idx int, snap *refdata.Snapshot, r *Rule) []hit

var evaluators = map[string]evalFn{
	"contract_physician_active":     evalContractPhysician,
	"active_service_in_package":     evalActiveService,
	"single_applicable_version":     evalSingleVersion,
	"positive_quantity_in_interval": evalQuantity,
	"duplicate_key":                 evalDuplicate,
	"person_state_at_service":       evalPersonState,
	"enlisted_movement":             evalMovement,
	"parent_child_consistency":      evalParentChild,
	"card_unavailable_deferred":     evalCardDeferred,
	"speciality_allows_service":     evalSpeciality,
	"series_days":                   evalSeriesDays,
}

// Evaluate returns the findings ordered by element order, then by rule ID.
func (s *Set) Evaluate(rq *Request, snap *refdata.Snapshot) []Finding {
	var out []Finding
	for i := range rq.Items {
		it := &rq.Items[i]
		for ri := range s.Rules {
			r := &s.Rules[ri]
			if !r.Enabled || !contains(r.Scope, rq.Scope) {
				continue
			}
			for _, h := range evaluators[r.Evaluator](rq, it, i, snap, r) {
				code, msg := r.LocalCode, r.Message
				if v, ok := r.Variants[h.variant]; ok && h.variant != "" {
					code, msg = v.LocalCode, v.Message
				}
				out = append(out, Finding{RuleID: r.ID, Severity: r.Severity, Source: r.Source, SourceRef: r.SourceRef,
					EntityPath: it.Path, AppID: it.AppID, LocalCode: code, Message: msg, ItemIndex: i})
			}
		}
	}
	return out
}

func contains(xs []string, v string) bool {
	for _, x := range xs {
		if x == v {
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------------------- evaluators

// evalCardDeferred flags services whose card confirmation is pending reconciliation.
func evalCardDeferred(rq *Request, it *Item, _ int, _ *refdata.Snapshot, _ *Rule) []hit {
	if it.Kind == "service" && it.AppID != "" && rq.Deferred[it.AppID] {
		return []hit{{}}
	}
	return nil
}

func evalContractPhysician(rq *Request, it *Item, _ int, snap *refdata.Snapshot, _ *Rule) []hit {
	if it.Date == "" {
		return nil
	}
	exists, active := snap.ContractActive(rq.ProviderID, rq.ContractNo, it.Date)
	if !exists || !active {
		return []hit{{variant: "contract"}}
	}
	st := it.Stencil
	if st == "" {
		st = rq.Stencil
	}
	if st != "" && !snap.PhysicianActive(rq.ContractNo, st, it.Date) {
		return []hit{{variant: "physician"}}
	}
	return nil
}

func evalActiveService(rq *Request, it *Item, _ int, snap *refdata.Snapshot, _ *Rule) []hit {
	if it.Kind != "service" {
		return nil
	}
	m := snap.LookupService(it.Code, it.Pack, it.Date)
	switch {
	case !m.Exists:
		return []hit{{variant: ""}} // default: SIM_UNKNOWN_SERVICE
	case len(m.Active) == 0:
		return []hit{{variant: "inactive"}}
	case rq.NoPack:
		return nil // the profile has no package: only existence and activity are checked
	case len(m.PackOK) == 0:
		return []hit{{variant: "package"}}
	case len(m.PackOK) > 1:
		return nil // ambiguity is LOC04's finding; never pick the first version
	}
	return nil
}

func evalSingleVersion(rq *Request, it *Item, _ int, snap *refdata.Snapshot, _ *Rule) []hit {
	if it.Kind != "service" {
		return nil
	}
	m := snap.LookupService(it.Code, it.Pack, it.Date)
	if rq.NoPack {
		if len(m.Active) > 1 {
			return []hit{{}}
		}
		return nil
	}
	if len(m.PackOK) > 1 {
		return []hit{{}}
	}
	return nil
}

func evalQuantity(rq *Request, it *Item, _ int, _ *refdata.Snapshot, _ *Rule) []hit {
	if it.Kind != "service" {
		return nil
	}
	if it.Quantity <= 0 {
		return []hit{{variant: "quantity"}}
	}
	if rq.PeriodFrom != "" && rq.PeriodTo != "" && (it.Date < rq.PeriodFrom || it.Date > rq.PeriodTo) {
		return []hit{{variant: "interval"}}
	}
	return nil
}

func evalDuplicate(rq *Request, it *Item, idx int, _ *refdata.Snapshot, _ *Rule) []hit {
	if it.Kind != "service" {
		return nil
	}
	key := func(x *Item) string { return x.PID + "|" + x.CID + "|" + x.Code + "|" + x.Date + "|" + x.Stencil }
	k := key(it)
	for j := 0; j < idx; j++ {
		if rq.Items[j].Kind == "service" && key(&rq.Items[j]) == k {
			return []hit{{}}
		}
	}
	return nil
}

func evalPersonState(rq *Request, it *Item, _ int, snap *refdata.Snapshot, _ *Rule) []hit {
	if it.Kind != "service" || it.Date == "" {
		return nil
	}
	p := snap.PersonFor(it.PID, it.CID)
	switch st := p.InsuranceState(it.Date); st {
	case 1:
		return nil
	case 0:
		return []hit{{variant: "unknown"}}
	case 2:
		return []hit{{variant: "uninsured"}}
	default:
		return []hit{{variant: "deceased"}}
	}
}

func evalMovement(rq *Request, it *Item, _ int, snap *refdata.Snapshot, _ *Rule) []hit {
	if it.Kind != "operation" {
		return nil
	}
	p := snap.PersonFor(it.PID, it.CID)
	if p == nil {
		return []hit{{variant: "unknown_person"}}
	}
	e := p.EnrollmentAt(rq.ContractNo, it.Date)
	switch it.MoveType {
	case "1":
		if e != nil {
			return []hit{{variant: "already"}}
		}
	case "2", "3":
		if e == nil {
			return []hit{{variant: "not_enlisted"}}
		}
	}
	return nil
}

func evalParentChild(rq *Request, it *Item, _ int, _ *refdata.Snapshot, _ *Rule) []hit {
	parent := it.ParentStencil
	if parent == "" {
		parent = rq.Stencil
	}
	if it.Kind == "service" && it.Stencil != "" && parent != "" && it.Stencil != parent {
		return []hit{{}}
	}
	return nil
}

// evalSpeciality (LOC11, CLIN): a service of a group may only be reported by a physician
// whose speciality is one the group admits. The group-to-speciality map comes from the
// edition of the clinic nomenclature; the physician's specialities come from the
// personalization of the contract.
func evalSpeciality(rq *Request, it *Item, _ int, snap *refdata.Snapshot, _ *Rule) []hit {
	if it.Kind != "service" || it.Code == "" || it.Date == "" {
		return nil
	}
	group := snap.ServiceGroup[it.Code]
	allowed := snap.GroupSpecialties[group]
	if group == "" || len(allowed) == 0 {
		return nil // the service is not constrained by a speciality
	}
	held := snap.SpecialitiesOf(rq.ContractNo, it.Stencil, it.Date)
	if it.Speciality != "" {
		if !containsStr(held, it.Speciality) {
			return []hit{{variant: "physician"}} // declared speciality not held by the physician
		}
		held = []string{it.Speciality}
	}
	for _, h := range held {
		if containsStr(allowed, h) {
			return nil
		}
	}
	return []hit{{variant: ""}}
}

// evalSeriesDays (LOC12, RECA): the days of one series stay inside the interval of the
// medical recommendation and are not repeated. Scenario policy, not an observed rule.
func evalSeriesDays(rq *Request, it *Item, idx int, _ *refdata.Snapshot, _ *Rule) []hit {
	if it.Kind != "dailyCure" || it.Date == "" {
		return nil
	}
	if (it.SeriesFrom != "" && it.Date < it.SeriesFrom) || (it.SeriesTo != "" && it.Date > it.SeriesTo) {
		return []hit{{variant: "range"}}
	}
	for j := 0; j < idx; j++ {
		o := &rq.Items[j]
		if o.Kind == "dailyCure" && o.Series == it.Series && o.Date == it.Date {
			return []hit{{variant: "repeated"}}
		}
	}
	return nil
}

func containsStr(xs []string, v string) bool {
	for _, x := range xs {
		if x == v {
			return true
		}
	}
	return false
}

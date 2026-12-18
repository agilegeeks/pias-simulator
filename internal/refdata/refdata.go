// Package refdata loads an in-memory snapshot of the generation's reference data so that
// rule evaluation is a pure function of (request, snapshot, rule version).
package refdata

import (
	"context"
	"fmt"
	"sort"
	"time"

	"github.com/jackc/pgx/v5"
)

// DateRange is a half-open civil range [From, ToExcl). Empty strings mean unbounded.
type DateRange struct{ From, ToExcl string }

func (r DateRange) Contains(d string) bool {
	if r.From != "" && d < r.From {
		return false
	}
	if r.ToExcl != "" && d >= r.ToExcl {
		return false
	}
	return true
}

// Overlaps reports whether two ranges intersect.
func (r DateRange) Overlaps(o DateRange) bool {
	if r.ToExcl != "" && o.From != "" && r.ToExcl <= o.From {
		return false
	}
	if o.ToExcl != "" && r.From != "" && o.ToExcl <= r.From {
		return false
	}
	return true
}

// InclusiveEnd returns the last civil day (inclusive) or "" when open.
func (r DateRange) InclusiveEnd() string {
	if r.ToExcl == "" {
		return ""
	}
	t, _ := time.Parse("2006-01-02", r.ToExcl)
	return t.AddDate(0, 0, -1).Format("2006-01-02")
}

type Provider struct{ ID, UIC, Name, House string }

type Contract struct {
	ID, Provider, Category, OrgUnit, ContractDate string
	Range                                         DateRange
}

type ContractPhysician struct {
	Contract, Stencil string
	Range             DateRange
}

type Physician struct{ Stencil, First, Last string }

type CategoryPeriod struct {
	Code  string
	Range DateRange
}

type Enrollment struct {
	Contract, Provider, Stencil string
	Range                       DateRange
}

type Person struct {
	Alias, PID, CID, First, Last, Birth string
	Gender                              int
	Deceased                            string
	Insurance                           []DateRange
	Categories                          []CategoryPeriod
	Enrollments                         []Enrollment
}

type PackRange struct {
	Pack  string
	Range DateRange
}

type ServiceVersion struct {
	Code, Name, Description string
	Tariff                  string // synthetic tariff, RECA catalogue only
	Range                   DateRange
	Packs                   []PackRange
}

// PhysicianSpeciality links a physician to a speciality on a contract for a period (M5).
type PhysicianSpeciality struct {
	Contract, Stencil, Code string
	Range                   DateRange
}

type Snapshot struct {
	Gen              int64
	DataVersion      int
	CatalogueVersion int
	Providers        map[string]*Provider
	Contracts        map[string]*Contract
	ContractPhys     []ContractPhysician
	Physicians       map[string]*Physician
	Persons          map[string]*Person
	byPID, byCID     map[string]*Person
	Services         map[string][]ServiceVersion
	// M5 (CLIN/RECA): speciality model of the clinic profile.
	PhysSpecialities []PhysicianSpeciality
	ServiceGroup     map[string]string   // service code -> group
	GroupSpecialties map[string][]string // group -> allowed speciality codes
}

// Load builds a snapshot. dataVersion bounds the versioned person tables; catalogueVersion
// selects the installed edition used for service lookups (0 = none).
func Load(ctx context.Context, q interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}, gen int64, dataVersion, catalogueVersion int) (*Snapshot, error) {
	s := &Snapshot{Gen: gen, DataVersion: dataVersion, CatalogueVersion: catalogueVersion,
		Providers: map[string]*Provider{}, Contracts: map[string]*Contract{}, Physicians: map[string]*Physician{},
		Persons: map[string]*Person{}, byPID: map[string]*Person{}, byCID: map[string]*Person{}, Services: map[string][]ServiceVersion{},
		ServiceGroup: map[string]string{}, GroupSpecialties: map[string][]string{}}

	const dr = `COALESCE(lower(%[1]s)::text,''), COALESCE(upper(%[1]s)::text,'')`
	rows, err := q.Query(ctx, `SELECT id, uic, name, insurance_house FROM providers WHERE generation_id=$1 ORDER BY id`, gen)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var p Provider
		if err := rows.Scan(&p.ID, &p.UIC, &p.Name, &p.House); err != nil {
			return nil, err
		}
		s.Providers[p.ID] = &p
	}
	rows.Close()

	rows, err = q.Query(ctx, fmt.Sprintf(`SELECT id, provider_id, category, org_unit_code, contract_date::text, `+dr+` FROM contracts WHERE generation_id=$1 ORDER BY id`, "valid_during"), gen)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var c Contract
		if err := rows.Scan(&c.ID, &c.Provider, &c.Category, &c.OrgUnit, &c.ContractDate, &c.Range.From, &c.Range.ToExcl); err != nil {
			return nil, err
		}
		s.Contracts[c.ID] = &c
	}
	rows.Close()

	rows, err = q.Query(ctx, `SELECT stencil, first_name, last_name FROM physicians WHERE generation_id=$1 ORDER BY stencil`, gen)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var p Physician
		if err := rows.Scan(&p.Stencil, &p.First, &p.Last); err != nil {
			return nil, err
		}
		s.Physicians[p.Stencil] = &p
	}
	rows.Close()

	rows, err = q.Query(ctx, fmt.Sprintf(`SELECT contract_id, stencil, `+dr+` FROM contract_physicians WHERE generation_id=$1 ORDER BY id`, "valid_during"), gen)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var c ContractPhysician
		if err := rows.Scan(&c.Contract, &c.Stencil, &c.Range.From, &c.Range.ToExcl); err != nil {
			return nil, err
		}
		s.ContractPhys = append(s.ContractPhys, c)
	}
	rows.Close()

	rows, err = q.Query(ctx, fmt.Sprintf(`SELECT contract_id, stencil, speciality_code, `+dr+` FROM physician_specialities WHERE generation_id=$1 ORDER BY id`, "valid_during"), gen)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var x PhysicianSpeciality
		if err := rows.Scan(&x.Contract, &x.Stencil, &x.Code, &x.Range.From, &x.Range.ToExcl); err != nil {
			return nil, err
		}
		s.PhysSpecialities = append(s.PhysSpecialities, x)
	}
	rows.Close()

	rows, err = q.Query(ctx, `SELECT alias, COALESCE(pid,''), COALESCE(cid,''), first_name, last_name, birth_date::text, gender, COALESCE(deceased_on::text,'') FROM persons WHERE generation_id=$1 ORDER BY alias`, gen)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var p Person
		if err := rows.Scan(&p.Alias, &p.PID, &p.CID, &p.First, &p.Last, &p.Birth, &p.Gender, &p.Deceased); err != nil {
			return nil, err
		}
		pp := p
		s.Persons[p.Alias] = &pp
		if p.PID != "" {
			s.byPID[p.PID] = &pp
		}
		if p.CID != "" {
			s.byCID[p.CID] = &pp
		}
	}
	rows.Close()

	rows, err = q.Query(ctx, fmt.Sprintf(`SELECT alias, `+dr+` FROM insurance_periods WHERE generation_id=$1 AND created_version<=$2 ORDER BY lower(period)`, "period"), gen, dataVersion)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var a string
		var r DateRange
		if err := rows.Scan(&a, &r.From, &r.ToExcl); err != nil {
			return nil, err
		}
		if p := s.Persons[a]; p != nil {
			p.Insurance = append(p.Insurance, r)
		}
	}
	rows.Close()

	rows, err = q.Query(ctx, fmt.Sprintf(`SELECT alias, code, `+dr+` FROM person_categories WHERE generation_id=$1 AND created_version<=$2 ORDER BY id`, "period"), gen, dataVersion)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var a string
		var c CategoryPeriod
		if err := rows.Scan(&a, &c.Code, &c.Range.From, &c.Range.ToExcl); err != nil {
			return nil, err
		}
		if p := s.Persons[a]; p != nil {
			p.Categories = append(p.Categories, c)
		}
	}
	rows.Close()

	rows, err = q.Query(ctx, fmt.Sprintf(`SELECT alias, contract_id, provider_id, stencil, `+dr+` FROM enrollments WHERE generation_id=$1 ORDER BY id`, "period"), gen)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var a string
		var e Enrollment
		if err := rows.Scan(&a, &e.Contract, &e.Provider, &e.Stencil, &e.Range.From, &e.Range.ToExcl); err != nil {
			return nil, err
		}
		if p := s.Persons[a]; p != nil {
			p.Enrollments = append(p.Enrollments, e)
		}
	}
	rows.Close()

	if catalogueVersion > 0 {
		rows, err = q.Query(ctx, fmt.Sprintf(`SELECT code, name, COALESCE(description,''), COALESCE(attrs->>'tariff',''), `+dr+` FROM catalogue_items WHERE generation_id=$1 AND version_id=$2 AND item_type='service' ORDER BY code, lower(period)`, "period"), gen, catalogueVersion)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var v ServiceVersion
			if err := rows.Scan(&v.Code, &v.Name, &v.Description, &v.Tariff, &v.Range.From, &v.Range.ToExcl); err != nil {
				return nil, err
			}
			s.Services[v.Code] = append(s.Services[v.Code], v)
		}
		rows.Close()
		rows, err = q.Query(ctx, fmt.Sprintf(`SELECT service_code, pack_code, `+dr+` FROM service_packages WHERE generation_id=$1 AND version_id=$2 ORDER BY id`, "period"), gen, catalogueVersion)
		if err != nil {
			return nil, err
		}
		type sp struct {
			code string
			p    PackRange
		}
		var sps []sp
		for rows.Next() {
			var x sp
			if err := rows.Scan(&x.code, &x.p.Pack, &x.p.Range.From, &x.p.Range.ToExcl); err != nil {
				return nil, err
			}
			sps = append(sps, x)
		}
		rows.Close()
		for code, vs := range s.Services {
			for i := range vs {
				for _, x := range sps {
					if x.code == code {
						vs[i].Packs = append(vs[i].Packs, x.p)
					}
				}
			}
			s.Services[code] = vs
		}
		rows, err = q.Query(ctx, `SELECT item_type, COALESCE(attrs->>'group',''), COALESCE(attrs->>'specialty',''), code FROM catalogue_items WHERE generation_id=$1 AND version_id=$2 AND item_type IN ('service','group_specialty') ORDER BY item_type, code`, gen, catalogueVersion)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var typ, group, spec, code string
			if err := rows.Scan(&typ, &group, &spec, &code); err != nil {
				return nil, err
			}
			switch {
			case typ == "service" && group != "":
				s.ServiceGroup[code] = group
			case typ == "group_specialty" && group != "" && spec != "":
				s.GroupSpecialties[group] = append(s.GroupSpecialties[group], spec)
			}
		}
		rows.Close()
	}
	return s, nil
}

func (s *Snapshot) PersonByPID(pid string) *Person { return s.byPID[pid] }
func (s *Snapshot) PersonByCID(cid string) *Person { return s.byCID[cid] }

// PersonFor resolves a person by pid and/or cid; it returns nil when absent. If both are
// given and disagree, it returns nil too.
func (s *Snapshot) PersonFor(pid, cid string) *Person {
	var a, b *Person
	if pid != "" {
		a = s.byPID[pid]
	}
	if cid != "" {
		b = s.byCID[cid]
	}
	switch {
	case a != nil && b != nil && a != b:
		return nil
	case a != nil:
		return a
	default:
		return b
	}
}

// InsuranceState: 0 absent (nil person), 1 insured, 2 uninsured, 3 deceased (deceased wins).
func (p *Person) InsuranceState(date string) int {
	if p == nil {
		return 0
	}
	if p.Deceased != "" && date >= p.Deceased {
		return 3
	}
	for _, r := range p.Insurance {
		if r.Contains(date) {
			return 1
		}
	}
	return 2
}

func (p *Person) CategoriesAt(date string) []CategoryPeriod {
	var out []CategoryPeriod
	for _, c := range p.Categories {
		if c.Range.Contains(date) {
			out = append(out, c)
		}
	}
	return out
}

func (p *Person) EnrollmentAt(contract, date string) *Enrollment {
	for i := range p.Enrollments {
		e := &p.Enrollments[i]
		if e.Contract == contract && e.Range.Contains(date) {
			return e
		}
	}
	return nil
}

// ContractActive reports whether the contract exists for the provider and covers the date.
func (s *Snapshot) ContractActive(provider, contract, date string) (exists, active bool) {
	c := s.Contracts[contract]
	if c == nil || c.Provider != provider {
		return false, false
	}
	return true, c.Range.Contains(date)
}

func (s *Snapshot) PhysicianActive(contract, stencil, date string) bool {
	for _, cp := range s.ContractPhys {
		if cp.Contract == contract && cp.Stencil == stencil && cp.Range.Contains(date) {
			return true
		}
	}
	return false
}

// PhysicianOnContract reports whether the physician has any link to the contract.
func (s *Snapshot) PhysicianOnContract(contract, stencil string) bool {
	for _, cp := range s.ContractPhys {
		if cp.Contract == contract && cp.Stencil == stencil {
			return true
		}
	}
	return false
}

// ServiceMatch is the outcome of a catalogue lookup.
type ServiceMatch struct {
	Exists   bool             // code present in the edition under any interval
	Active   []ServiceVersion // versions active at the date
	PackOK   []ServiceVersion // active versions whose pack is permitted at the date
	Versions int
}

func (s *Snapshot) LookupService(code, pack, date string) ServiceMatch {
	vs, ok := s.Services[code]
	m := ServiceMatch{Exists: ok, Versions: len(vs)}
	for _, v := range vs {
		if !v.Range.Contains(date) {
			continue
		}
		m.Active = append(m.Active, v)
		for _, p := range v.Packs {
			if p.Pack == pack && p.Range.Contains(date) {
				m.PackOK = append(m.PackOK, v)
				break
			}
		}
	}
	return m
}

// SpecialitiesOf lists the speciality codes held by a physician on a contract at a date.
func (s *Snapshot) SpecialitiesOf(contract, stencil, date string) []string {
	var out []string
	for _, x := range s.PhysSpecialities {
		if x.Contract == contract && x.Stencil == stencil && x.Range.Contains(date) {
			out = append(out, x.Code)
		}
	}
	return out
}

// PhysiciansOf lists stencils linked to a contract, ordered.
func (s *Snapshot) PhysiciansOf(contract string) []string {
	seen := map[string]bool{}
	var out []string
	for _, cp := range s.ContractPhys {
		if cp.Contract == contract && !seen[cp.Stencil] {
			seen[cp.Stencil] = true
			out = append(out, cp.Stencil)
		}
	}
	sort.Strings(out)
	return out
}

// NewSnapshot builds an in-memory snapshot (used by unit tests of the rule engine).
func NewSnapshot(persons []*Person, contracts map[string]*Contract, cps []ContractPhysician, services map[string][]ServiceVersion) *Snapshot {
	s := &Snapshot{Providers: map[string]*Provider{}, Contracts: contracts, ContractPhys: cps, Physicians: map[string]*Physician{},
		Persons: map[string]*Person{}, byPID: map[string]*Person{}, byCID: map[string]*Person{}, Services: services,
		ServiceGroup: map[string]string{}, GroupSpecialties: map[string][]string{}}
	if s.Contracts == nil {
		s.Contracts = map[string]*Contract{}
	}
	if s.Services == nil {
		s.Services = map[string][]ServiceVersion{}
	}
	for _, p := range persons {
		s.Persons[p.Alias] = p
		s.byPID[p.PID] = p
		s.byCID[p.CID] = p
	}
	return s
}

// Package siui builds the PIAS SIUI documents (insured response, catalogue, personalization)
// from the generation's reference data.
package siui

import (
	"bytes"
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/agilegeeks/pias-simulator/internal/refdata"
	"github.com/agilegeeks/pias-simulator/internal/xmlx"
)

const NS = "http://www.cnas.ro/siui/2.0"

func attr(b *bytes.Buffer, name, val string) {
	if val != "" {
		fmt.Fprintf(b, ` %s="%s"`, name, xmlx.EscapeAttr(val))
	}
}

// InsuredXML renders GetInsuredResponse.xsd. state -1 means "error" (D08: details stay
// in the administrative log; the XSD has no free-text attribute).
func InsuredXML(p *refdata.Person, qPID, qCID, date string, forceState *int) []byte {
	var b bytes.Buffer
	state := 0
	if p != nil {
		state = p.InsuranceState(date)
	}
	if forceState != nil {
		state = *forceState
	}
	b.WriteString(`<insuredResponse xmlns="` + NS + `"><insured`)
	if p != nil {
		attr(&b, "pid", p.PID)
		attr(&b, "cid", p.CID)
	} else {
		attr(&b, "pid", qPID)
		attr(&b, "cid", qCID)
	}
	fmt.Fprintf(&b, ` state="%d"`, state)
	var cats []refdata.CategoryPeriod
	if p != nil && forceState == nil {
		cats = p.CategoriesAt(date)
	}
	if len(cats) == 0 {
		b.WriteString(`/>`)
	} else {
		b.WriteString(`><categories>`)
		for _, c := range cats {
			b.WriteString(`<category`)
			attr(&b, "code", c.Code)
			attr(&b, "validFrom", c.Range.From)
			attr(&b, "validTo", c.Range.InclusiveEnd())
			b.WriteString(`/>`)
		}
		b.WriteString(`</categories></insured>`)
	}
	b.WriteString(`</insuredResponse>`)
	return b.Bytes()
}

// ---------------------------------------------------------------- catalogue

type CatalogueMeta struct {
	ID          int
	IssueDate   time.Time
	PublishedAt *time.Time
}

// LatestPublished returns the newest edition published at or before simNow.
func LatestPublished(ctx context.Context, q interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}, gen int64, category string, simNow time.Time) (*CatalogueMeta, error) {
	var m CatalogueMeta
	err := q.QueryRow(ctx, `SELECT id, issue_date, published_at FROM catalogue_versions WHERE generation_id=$1 AND category=$2 AND published_at IS NOT NULL AND published_at <= $3 ORDER BY issue_date DESC LIMIT 1`, gen, category, simNow).Scan(&m.ID, &m.IssueDate, &m.PublishedAt)
	if err == pgx.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &m, nil
}

// NomenclaturesXML renders NomenclaturesMF.xsd for one edition.
func NomenclaturesXML(ctx context.Context, q interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}, gen int64, meta *CatalogueMeta, loc *time.Location) ([]byte, error) {
	type item struct {
		typ, code, name, desc, from, toIncl string
		attrs                               string
	}
	rows, err := q.Query(ctx, `SELECT item_type, code, name, COALESCE(description,''), COALESCE(lower(period)::text,''), COALESCE((upper(period)-1)::text,''), attrs::text FROM catalogue_items WHERE generation_id=$1 AND version_id=$2 ORDER BY item_type, code, lower(period)`, gen, meta.ID)
	if err != nil {
		return nil, err
	}
	byType := map[string][]item{}
	for rows.Next() {
		var it item
		if err := rows.Scan(&it.typ, &it.code, &it.name, &it.desc, &it.from, &it.toIncl, &it.attrs); err != nil {
			rows.Close()
			return nil, err
		}
		byType[it.typ] = append(byType[it.typ], it)
	}
	rows.Close()
	prows, err := q.Query(ctx, `SELECT service_code, pack_code, COALESCE(lower(period)::text,''), COALESCE((upper(period)-1)::text,'') FROM service_packages WHERE generation_id=$1 AND version_id=$2 ORDER BY service_code, lower(period), id`, gen, meta.ID)
	if err != nil {
		return nil, err
	}
	type sp struct{ svc, pack, from, to string }
	var sps []sp
	for prows.Next() {
		var x sp
		if err := prows.Scan(&x.svc, &x.pack, &x.from, &x.to); err != nil {
			prows.Close()
			return nil, err
		}
		sps = append(sps, x)
	}
	prows.Close()

	var b bytes.Buffer
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n")
	fmt.Fprintf(&b, `<Catalogues xmlns="%s" issueDate="%s">`, NS, meta.IssueDate.In(loc).Format("2006-01-02T15:04:05-07:00"))
	if evs := byType["event"]; len(evs) > 0 {
		b.WriteString(`<Events>`)
		for _, e := range evs {
			b.WriteString(`<Event`)
			attr(&b, "code", e.code)
			attr(&b, "name", e.name)
			if strings.Contains(e.attrs, `"isInput":true`) {
				b.WriteString(` isInput="true"`)
			}
			if strings.Contains(e.attrs, `"isOutput":true`) {
				b.WriteString(` isOutput="true"`)
			}
			attr(&b, "validFrom", e.from)
			attr(&b, "validTo", e.toIncl)
			b.WriteString(`/>`)
		}
		b.WriteString(`</Events>`)
	}
	if ps := byType["pack"]; len(ps) > 0 {
		b.WriteString(`<MedSrvPacks>`)
		for _, p := range ps {
			b.WriteString(`<MedSrvPack`)
			attr(&b, "code", p.code)
			attr(&b, "name", p.name)
			attr(&b, "validFrom", p.from)
			attr(&b, "validTo", p.toIncl)
			b.WriteString(`/>`)
		}
		b.WriteString(`</MedSrvPacks>`)
	}
	if ss := byType["service"]; len(ss) > 0 {
		b.WriteString(`<MedicalServices>`)
		for _, s := range ss {
			b.WriteString(`<MedicalService`)
			attr(&b, "code", s.code)
			attr(&b, "name", s.name)
			attr(&b, "description", s.desc)
			attr(&b, "validFrom", s.from)
			attr(&b, "validTo", s.toIncl)
			b.WriteString(`/>`)
		}
		b.WriteString(`</MedicalServices>`)
	}
	if cs := byType["person_category"]; len(cs) > 0 {
		b.WriteString(`<PersonCategories>`)
		for _, c := range cs {
			b.WriteString(`<PersonCategory`)
			attr(&b, "code", c.code)
			attr(&b, "description", c.desc)
			attr(&b, "validFrom", c.from)
			attr(&b, "validTo", c.toIncl)
			b.WriteString(`/>`)
		}
		b.WriteString(`</PersonCategories>`)
	}
	if len(sps) > 0 {
		b.WriteString(`<ServiceMedSrvPackages>`)
		for _, x := range sps {
			b.WriteString(`<ServiceMedSrvPackage`)
			attr(&b, "serviceCode", x.svc)
			attr(&b, "packageCode", x.pack)
			attr(&b, "validFrom", x.from)
			attr(&b, "validTo", x.to)
			b.WriteString(`/>`)
		}
		b.WriteString(`</ServiceMedSrvPackages>`)
	}
	b.WriteString(`</Catalogues>`)
	return b.Bytes(), nil
}

// ---------------------------------------------------------------- personalization

// PersonalizedXML renders PersonalizedFileMF.xsd for one provider. contracts are those
// intersecting [start, stop]; enlisteds are the enrolments active at stop. stencil, when
// not empty, restricts the whole document to that physician (MF05).
func PersonalizedXML(snap *refdata.Snapshot, providerID string, start, stop string, stencil string, issue time.Time, loc *time.Location) []byte {
	prov := snap.Providers[providerID]
	var contracts []*refdata.Contract
	for _, c := range snap.Contracts {
		if c.Provider == providerID && c.Category == "MF" && c.Range.Overlaps(refdata.DateRange{From: start, ToExcl: nextDay(stop)}) {
			contracts = append(contracts, c)
		}
	}
	sort.Slice(contracts, func(i, j int) bool { return contracts[i].ID < contracts[j].ID })

	var b bytes.Buffer
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n")
	fmt.Fprintf(&b, `<provider xmlns="%s"`, NS)
	attr(&b, "code", prov.ID)
	attr(&b, "uic", prov.UIC)
	attr(&b, "name", prov.Name)
	attr(&b, "issueDate", issue.In(loc).Format("2006-01-02T15:04:05-07:00"))
	b.WriteString(`><addresses/><contracts>`)
	for _, c := range contracts {
		b.WriteString(`<contract`)
		attr(&b, "contractNo", c.ID)
		attr(&b, "contractDate", c.ContractDate)
		attr(&b, "validFrom", c.Range.From)
		attr(&b, "validTo", c.Range.InclusiveEnd())
		attr(&b, "orgUnitCode", c.OrgUnit)
		attr(&b, "companyCode", prov.ID)
		attr(&b, "categoryCode", c.Category)
		b.WriteString(`/>`)
	}
	b.WriteString(`</contracts><employees/><physicians>`)
	window := refdata.DateRange{From: start, ToExcl: nextDay(stop)}
	done := map[string]bool{}
	for _, c := range contracts {
		for _, st := range snap.PhysiciansOf(c.ID) {
			if (stencil != "" && st != stencil) || done[st] {
				continue
			}
			linked := false
			for _, cp := range snap.ContractPhys {
				if cp.Contract == c.ID && cp.Stencil == st && cp.Range.Overlaps(window) {
					linked = true
				}
			}
			if !linked {
				continue
			}
			done[st] = true
			fmt.Fprintf(&b, `<physician stencil="%s"><enlisteds>`, xmlx.EscapeAttr(st))
			var people []*refdata.Person
			for _, p := range snap.Persons {
				if e := p.EnrollmentAt(c.ID, stop); e != nil && e.Stencil == st && e.Provider == providerID {
					people = append(people, p)
				}
			}
			sort.Slice(people, func(i, j int) bool { return people[i].Alias < people[j].Alias })
			for _, p := range people {
				b.WriteString(`<enlisted`)
				attr(&b, "pid", p.PID)
				attr(&b, "cid", p.CID)
				attr(&b, "firstName", p.First)
				attr(&b, "lastName", p.Last)
				attr(&b, "birthDate", p.Birth)
				fmt.Fprintf(&b, ` gender="%d"`, p.Gender)
				cats := p.CategoriesAt(stop)
				if len(cats) == 0 {
					b.WriteString(`/>`)
					continue
				}
				b.WriteString(`><categories>`)
				for _, cp := range cats {
					b.WriteString(`<category`)
					attr(&b, "code", cp.Code)
					attr(&b, "validFrom", cp.Range.From)
					attr(&b, "validTo", cp.Range.InclusiveEnd())
					b.WriteString(`/>`)
				}
				b.WriteString(`</categories></enlisted>`)
			}
			b.WriteString(`</enlisteds></physician>`)
		}
	}
	b.WriteString(`</physicians></provider>`)
	return b.Bytes()
}

func nextDay(d string) string {
	t, err := time.Parse("2006-01-02", d)
	if err != nil {
		return d
	}
	return t.AddDate(0, 0, 1).Format("2006-01-02")
}

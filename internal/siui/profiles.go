package siui

import (
	"bytes"
	"context"
	"fmt"
	"sort"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/agilegeeks/pias-simulator/internal/profile"
	"github.com/agilegeeks/pias-simulator/internal/refdata"
	"github.com/agilegeeks/pias-simulator/internal/xmlx"
)

// NomenclaturesFor renders the nomenclature of a profile for one edition. MF keeps its own
// serializer; CLIN and RECA have distinct ones (NomenclatoareClinic / NomenclatoareRecuperare).
func NomenclaturesFor(ctx context.Context, q interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}, p *profile.Profile, gen int64, meta *CatalogueMeta, loc *time.Location) ([]byte, error) {
	switch p.Code {
	case "CLIN":
		return clinNomenclature(ctx, q, gen, meta, loc)
	case "RECA":
		return recaNomenclature(ctx, q, gen, meta, loc)
	}
	return NomenclaturesXML(ctx, q, gen, meta, loc)
}

type nitem struct {
	typ, code, name, desc, from, toIncl string
	attrs                               map[string]any
}

func loadItems(ctx context.Context, q interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}, gen int64, version int) (map[string][]nitem, error) {
	rows, err := q.Query(ctx, `SELECT item_type, code, name, COALESCE(description,''), COALESCE(lower(period)::text,''), COALESCE((upper(period)-1)::text,''), attrs FROM catalogue_items WHERE generation_id=$1 AND version_id=$2 ORDER BY item_type, code, lower(period), id`, gen, version)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]nitem{}
	for rows.Next() {
		var it nitem
		if err := rows.Scan(&it.typ, &it.code, &it.name, &it.desc, &it.from, &it.toIncl, &it.attrs); err != nil {
			return nil, err
		}
		out[it.typ] = append(out[it.typ], it)
	}
	return out, rows.Err()
}

func str(m map[string]any, k string) string {
	if v, ok := m[k]; ok {
		return fmt.Sprint(v)
	}
	return ""
}

type spk struct{ svc, pack, from, to string }

func loadPacks(ctx context.Context, q interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}, gen int64, version int) ([]spk, error) {
	rows, err := q.Query(ctx, `SELECT service_code, pack_code, COALESCE(lower(period)::text,''), COALESCE((upper(period)-1)::text,'') FROM service_packages WHERE generation_id=$1 AND version_id=$2 ORDER BY service_code, lower(period), id`, gen, version)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []spk
	for rows.Next() {
		var x spk
		if err := rows.Scan(&x.svc, &x.pack, &x.from, &x.to); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

func head(b *bytes.Buffer, meta *CatalogueMeta, loc *time.Location) {
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n")
	fmt.Fprintf(b, `<Catalogues xmlns="%s" issueDate="%s">`, NS, meta.IssueDate.In(loc).Format("2006-01-02T15:04:05-07:00"))
}

func simple(b *bytes.Buffer, wrap, el string, xs []nitem, f func(it nitem)) {
	if len(xs) == 0 {
		return
	}
	b.WriteString("<" + wrap + ">")
	for _, x := range xs {
		b.WriteString("<" + el)
		f(x)
		b.WriteString("/>")
	}
	b.WriteString("</" + wrap + ">")
}

func clinNomenclature(ctx context.Context, q interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}, gen int64, meta *CatalogueMeta, loc *time.Location) ([]byte, error) {
	items, err := loadItems(ctx, q, gen, meta.ID)
	if err != nil {
		return nil, err
	}
	packs, err := loadPacks(ctx, q, gen, meta.ID)
	if err != nil {
		return nil, err
	}
	var b bytes.Buffer
	head(&b, meta, loc)
	// Element order follows the xs:sequence of NomenclatoareClinic.xsd.
	simple(&b, "Specialities", "Speciality", items["speciality"], func(it nitem) {
		attr(&b, "code", it.code)
		attr(&b, "name", it.name)
		attr(&b, "validFrom", it.from)
		attr(&b, "validTo", it.toIncl)
	})
	simple(&b, "PersonCategories", "PersonCategory", items["person_category"], func(it nitem) {
		attr(&b, "code", it.code)
		attr(&b, "description", it.desc)
		attr(&b, "validFrom", it.from)
		attr(&b, "validTo", it.toIncl)
	})
	simple(&b, "MedSrvPacks", "MedSrvPack", items["pack"], func(it nitem) {
		attr(&b, "code", it.code)
		attr(&b, "name", it.name)
		attr(&b, "validFrom", it.from)
		attr(&b, "validTo", it.toIncl)
	})
	simple(&b, "ClinicServiceGroups", "ClinicServiceGroup", items["group"], func(it nitem) {
		attr(&b, "code", it.code)
		attr(&b, "description", it.name)
		attr(&b, "validFrom", it.from)
		attr(&b, "validTo", it.toIncl)
	})
	simple(&b, "ClinSrvGrpSpecialties", "ClinSrvGrpSpecialty", items["group_specialty"], func(it nitem) {
		attr(&b, "serviceGroup", str(it.attrs, "group"))
		attr(&b, "specialty", str(it.attrs, "specialty"))
		attr(&b, "validFrom", it.from)
		attr(&b, "validTo", it.toIncl)
	})
	simple(&b, "ClinicServices", "ClinicService", items["service"], func(it nitem) {
		attr(&b, "code", it.code)
		attr(&b, "name", it.name)
		attr(&b, "serviceGroup", str(it.attrs, "group"))
		fmt.Fprintf(&b, ` isExam="%t" opRoom="false" isConnectedService="false"`, str(it.attrs, "isExam") == "true")
		attr(&b, "validFrom", it.from)
		attr(&b, "validTo", it.toIncl)
	})
	if len(packs) > 0 {
		b.WriteString(`<ClinSrvMedPacks>`)
		for _, x := range packs {
			b.WriteString(`<ClinSrvMedPack`)
			attr(&b, "service", x.svc)
			attr(&b, "medSrvPack", x.pack)
			attr(&b, "validFrom", x.from)
			attr(&b, "validTo", x.to)
			b.WriteString(`/>`)
		}
		b.WriteString(`</ClinSrvMedPacks>`)
	}
	b.WriteString(`</Catalogues>`)
	return b.Bytes(), nil
}

func recaNomenclature(ctx context.Context, q interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}, gen int64, meta *CatalogueMeta, loc *time.Location) ([]byte, error) {
	items, err := loadItems(ctx, q, gen, meta.ID)
	if err != nil {
		return nil, err
	}
	var b bytes.Buffer
	head(&b, meta, loc)
	// RecServices precedes Specialities in the xs:sequence of NomenclatoareRecuperare.xsd.
	simple(&b, "RecServices", "RecService", items["service"], func(it nitem) {
		attr(&b, "code", it.code)
		attr(&b, "name", it.name)
		attr(&b, "tariff", str(it.attrs, "tariff"))
		attr(&b, "validFrom", it.from)
		attr(&b, "validTo", it.toIncl)
		attr(&b, "serviceType", str(it.attrs, "serviceType"))
	})
	simple(&b, "RecServiceDetails", "RecServiceDetail", items["service_detail"], func(it nitem) {
		attr(&b, "code", it.code)
		attr(&b, "description", it.name)
		attr(&b, "validFrom", it.from)
		attr(&b, "validTo", it.toIncl)
		attr(&b, "serviceCode", str(it.attrs, "service"))
	})
	simple(&b, "Specialities", "Speciality", items["speciality"], func(it nitem) {
		attr(&b, "code", it.code)
		attr(&b, "name", it.name)
		attr(&b, "validFrom", it.from)
		attr(&b, "validTo", it.toIncl)
	})
	b.WriteString(`</Catalogues>`)
	return b.Bytes(), nil
}

// PersonalizedFor renders the personalization of a profile for one provider. Only the
// contracts of the profile's own category are listed: a provider without a CLIN or RECA
// contract gets nothing here (access is refused earlier, by the gateway).
func PersonalizedFor(p *profile.Profile, snap *refdata.Snapshot, providerID, start, stop string, issue time.Time, loc *time.Location) []byte {
	if p.Code == "MF" {
		return PersonalizedXML(snap, providerID, start, stop, "", issue, loc)
	}
	prov := snap.Providers[providerID]
	window := refdata.DateRange{From: start, ToExcl: nextDay(stop)}
	var contracts []*refdata.Contract
	for _, c := range snap.Contracts {
		if c.Provider == providerID && c.Category == p.ContractCategory && c.Range.Overlaps(window) {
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
	b.WriteString(`</contracts><employees>`)
	done := map[string]bool{}
	for _, c := range contracts {
		for _, st := range snap.PhysiciansOf(c.ID) {
			if done[st] {
				continue
			}
			var from, to string
			for _, cp := range snap.ContractPhys {
				if cp.Contract == c.ID && cp.Stencil == st && cp.Range.Overlaps(window) {
					from, to = cp.Range.From, cp.Range.InclusiveEnd()
				}
			}
			if from == "" {
				continue
			}
			done[st] = true
			ph := snap.Physicians[st]
			b.WriteString(`<employee`)
			if p.Code == "RECA" {
				attr(&b, "cid", "SYN-"+st) // synthetic employee identifier (required by the schema)
			}
			attr(&b, "firstName", ph.First)
			attr(&b, "lastName", ph.Last)
			attr(&b, "validFrom", from)
			attr(&b, "validTo", to)
			attr(&b, "stencilNo", st)
			var specs []refdata.PhysicianSpeciality
			seen := map[string]bool{}
			for _, x := range snap.PhysSpecialities {
				if x.Contract == c.ID && x.Stencil == st && x.Range.Overlaps(window) && !seen[x.Code] {
					seen[x.Code] = true
					specs = append(specs, x)
				}
			}
			sort.Slice(specs, func(i, j int) bool { return specs[i].Code < specs[j].Code })
			if len(specs) == 0 {
				b.WriteString(`/>`)
				continue
			}
			b.WriteString(`><specialities>`)
			for _, sc := range specs {
				b.WriteString(`<speciality`)
				attr(&b, "code", sc.Code)
				if p.Code == "RECA" { // PersonalizedFileRecoveryAmb.xsd requires the validity of the speciality
					attr(&b, "validFrom", sc.Range.From)
					attr(&b, "validTo", sc.Range.InclusiveEnd())
				}
				b.WriteString(`/>`)
			}
			b.WriteString(`</specialities></employee>`)
		}
	}
	b.WriteString(`</employees>`)
	switch p.Code {
	case "CLIN":
		b.WriteString(`<labServices/><dailyServices/>`)
	case "RECA":
		b.WriteString(`<services>`)
		var codes []string
		for code := range snap.Services {
			codes = append(codes, code)
		}
		sort.Strings(codes)
		for _, code := range codes {
			for _, v := range snap.Services[code] {
				if !v.Range.Overlaps(window) {
					continue
				}
				b.WriteString(`<service`)
				attr(&b, "code", code)
				attr(&b, "tariff", v.Tariff)
				attr(&b, "validFrom", v.Range.From)
				attr(&b, "validTo", v.Range.InclusiveEnd())
				b.WriteString(`/>`)
			}
		}
		b.WriteString(`</services>`)
	}
	b.WriteString(`</provider>`)
	return b.Bytes()
}

var _ = xmlx.EscapeAttr

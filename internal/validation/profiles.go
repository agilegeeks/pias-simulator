package validation

import (
	"bytes"
	"fmt"
	"time"

	"github.com/agilegeeks/pias-simulator/internal/civil"
	"github.com/agilegeeks/pias-simulator/internal/rules"
	"github.com/agilegeeks/pias-simulator/internal/siui"
	"github.com/agilegeeks/pias-simulator/internal/soap"
	"github.com/agilegeeks/pias-simulator/internal/xmlx"
)

var clinAllowed = map[string]bool{"AppID": true, "stencilNo": true, "specialityCode": true, "personPID": true, "CID": true, "certificateDate": true,
	"patientInsuranceHouse": true, "reportedService": true, "medSrvPack": true, "quantity": true, "serviceDate": true, "serviceValue": true, "merNo": true,
	"merDate": true, "initialDiagnostic": true, "confirmedDiagnostic": true, "presentationMode": true, "serviceType": true, "serviceHour": true,
	"diseaseType": true, "personType": true}

var recaEpisodeAllowed = map[string]bool{"AppID": true, "personType": true, "personIdentifier": true, "cid": true, "presentationMode": true, "merNo": true,
	"merDate": true, "merEndDate": true, "diagnosticDate": true, "hospitalizationExitDate": true, "interruptedCure": true, "recDailyCure": true, "interruptedCureReason": true}
var recaServiceAllowed = map[string]bool{"AppID": true, "code": true, "date": true, "stencilNo": true, "reportedPrice": true}
var recaDayAllowed = map[string]bool{"AppID": true, "date": true}

func ambiguous() *soap.Fault {
	return soap.ClientFault("SIM_AMBIGUOUS_APPID", "AppID duplicat pentru acelasi tip si parinte")
}

// buildClin turns RQ_CLIN_SRV into rule items (clinicService only; other variants refused).
func buildClin(root *xmlx.Node, rq *rules.Request) ([]itemRef, *soap.Fault) {
	var refs []itemRef
	seen := map[string]bool{}
	for i, c := range root.Children {
		if c.Local != "clinicService" {
			return nil, unsupported(c.Local)
		}
		if len(c.Children) > 0 {
			return nil, unsupported("clinicService/" + c.Children[0].Local)
		}
		for _, a := range c.Attrs {
			if a.Space == "" && !clinAllowed[a.Local] {
				return nil, unsupported("atribut " + a.Local)
			}
		}
		id := c.A("AppID")
		if seen[id] {
			return nil, ambiguous()
		}
		seen[id] = true
		q := 0
		fmt.Sscanf(c.A("quantity"), "%d", &q)
		d := c.A("serviceDate")
		if len(d) > 10 {
			d = d[:10]
		}
		rq.Items = append(rq.Items, rules.Item{Kind: "service", Path: fmt.Sprintf("/request/clinicService[%d]", i+1), AppID: id, PID: c.A("personPID"), CID: c.A("CID"),
			Code: c.A("reportedService"), Pack: c.A("medSrvPack"), Date: d, Stencil: c.A("stencilNo"), Speciality: c.A("specialityCode"), Quantity: q})
		refs = append(refs, itemRef{Kind: "clinicService", AppID: id, Parent: -1, RuleIdx: len(rq.Items) - 1})
	}
	if len(refs) == 0 {
		return nil, soap.ClientFault("SIM_EMPTY_REQUEST", "cererea nu contine servicii aplicabile")
	}
	return refs, nil
}

// buildReca turns RQ_RECA_SRV into episode > service > dailyCure items.
func buildReca(root *xmlx.Node, rq *rules.Request) ([]itemRef, *soap.Fault) {
	var refs []itemRef
	seen := map[string]bool{}
	nSvc := 0
	for ei, ep := range root.Children {
		if ep.Local != "recoveryAmbService" {
			return nil, unsupported(ep.Local)
		}
		for _, a := range ep.Attrs {
			if a.Space == "" && !recaEpisodeAllowed[a.Local] {
				return nil, unsupported("atribut " + a.Local)
			}
		}
		if ep.A("personType") != "ASIGURAT" {
			return nil, unsupported("personType " + ep.A("personType"))
		}
		eid := ep.A("AppID")
		if seen["e|"+eid] {
			return nil, ambiguous()
		}
		seen["e|"+eid] = true
		refs = append(refs, itemRef{Kind: "episode", AppID: eid, Parent: -1, RuleIdx: -1})
		epIdx := len(refs) - 1
		epPath := fmt.Sprintf("/request/recoveryAmbService[%d]", ei+1)
		for _, ch := range ep.Children {
			switch ch.Local {
			case "diagnostics", "initialConsultDiagnostics":
				continue
			case "services":
			default:
				return nil, unsupported("recoveryAmbService/" + ch.Local)
			}
			for si, sv := range ch.Children {
				if sv.Local != "service" {
					return nil, unsupported("services/" + sv.Local)
				}
				for _, a := range sv.Attrs {
					if a.Space == "" && !recaServiceAllowed[a.Local] {
						return nil, unsupported("atribut " + a.Local)
					}
				}
				sid := sv.A("AppID")
				if seen["s|"+sid] {
					return nil, ambiguous()
				}
				seen["s|"+sid] = true
				nSvc++
				spath := fmt.Sprintf("%s/services/service[%d]", epPath, si+1)
				rq.Items = append(rq.Items, rules.Item{Kind: "service", Path: spath, AppID: sid, PID: ep.A("personIdentifier"), CID: ep.A("cid"),
					Code: sv.A("code"), Date: sv.A("date"), Stencil: sv.A("stencilNo"), Quantity: 1})
				refs = append(refs, itemRef{Kind: "service", AppID: sid, Parent: epIdx, RuleIdx: len(rq.Items) - 1})
				svcIdx := len(refs) - 1
				refs[epIdx].Children = append(refs[epIdx].Children, svcIdx)
				seenDay := map[string]bool{}
				for di, d := range sv.Children {
					if d.Local != "dailyCure" {
						return nil, unsupported("service/" + d.Local)
					}
					if len(d.Children) > 0 {
						return nil, unsupported("dailyCure/" + d.Children[0].Local)
					}
					for _, a := range d.Attrs {
						if a.Space == "" && !recaDayAllowed[a.Local] {
							return nil, unsupported("atribut " + a.Local)
						}
					}
					did := d.A("AppID")
					if seenDay[did] {
						return nil, ambiguous()
					}
					seenDay[did] = true
					rq.Items = append(rq.Items, rules.Item{Kind: "dailyCure", Path: fmt.Sprintf("%s/dailyCure[%d]", spath, di+1), AppID: did, Date: d.A("date"),
						Stencil: sv.A("stencilNo"), Series: spath, SeriesFrom: sv.A("date"), SeriesTo: ep.A("merEndDate")})
					refs = append(refs, itemRef{Kind: "dailyCure", AppID: did, Parent: svcIdx, RuleIdx: len(rq.Items) - 1})
					refs[svcIdx].Children = append(refs[svcIdx].Children, len(refs)-1)
				}
			}
		}
	}
	if nSvc == 0 {
		return nil, soap.ClientFault("SIM_EMPTY_REQUEST", "cererea nu contine servicii aplicabile")
	}
	return refs, nil
}

func renderClin(refs []itemRef, fs []rules.Finding, now time.Time, loc *time.Location) ([]byte, int) {
	var states []int
	for _, r := range refs {
		st, _ := itemState(fs, r.RuleIdx)
		states = append(states, st)
	}
	overall := aggregate(states)
	var b bytes.Buffer
	fmt.Fprintf(&b, `<response xmlns="%s" validationDate="%s" state="%d">`, siui.NS, civil.FormatDateTime(now, loc), overall)
	for _, r := range refs {
		st, mine := itemState(fs, r.RuleIdx)
		fmt.Fprintf(&b, `<clinicService AppID="%s" state="%d"`, xmlx.EscapeAttr(r.AppID), st)
		if len(mine) == 0 {
			b.WriteString(`/>`)
			continue
		}
		b.WriteString(`>`)
		errorsXML(&b, mine)
		b.WriteString(`</clinicService>`)
	}
	b.WriteString(`</response>`)
	return b.Bytes(), overall
}

// recaState combines the item's own state with those of its children: all ok = 1,
// all failed = 0, otherwise 2 (partially accepted), as for the MF enlisted aggregate.
func recaState(refs []itemRef, fs []rules.Finding, i int) int {
	own, _ := itemState(fs, refs[i].RuleIdx)
	if refs[i].RuleIdx < 0 {
		own = -1
	}
	var all []int
	if own >= 0 {
		all = append(all, own)
	}
	for _, c := range refs[i].Children {
		all = append(all, recaState(refs, fs, c))
	}
	return aggregate(all)
}

func renderReca(refs []itemRef, fs []rules.Finding, now time.Time, loc *time.Location) ([]byte, int) {
	var top []int
	for i, r := range refs {
		if r.Kind == "episode" {
			top = append(top, recaState(refs, fs, i))
		}
	}
	overall := aggregate(top)
	var b bytes.Buffer
	fmt.Fprintf(&b, `<response xmlns="%s" validationDate="%s" state="%d">`, siui.NS, civil.FormatDateTime(now, loc), overall)
	var walk func(i int)
	walk = func(i int) {
		r := refs[i]
		name := map[string]string{"episode": "recoveryAmbService", "service": "service", "dailyCure": "dailyCure"}[r.Kind]
		_, mine := itemState(fs, r.RuleIdx)
		fmt.Fprintf(&b, `<%s AppID="%s" state="%d">`, name, xmlx.EscapeAttr(r.AppID), recaState(refs, fs, i))
		errorsXML(&b, mine)
		if len(r.Children) > 0 {
			wrap := map[string]string{"episode": "services", "service": ""}[r.Kind]
			if wrap != "" {
				b.WriteString("<" + wrap + ">")
			}
			for _, c := range r.Children {
				walk(c)
			}
			if wrap != "" {
				b.WriteString("</" + wrap + ">")
			}
		}
		b.WriteString("</" + name + ">")
	}
	for i, r := range refs {
		if r.Kind == "episode" {
			walk(i)
		}
	}
	b.WriteString(`</response>`)
	return b.Bytes(), overall
}

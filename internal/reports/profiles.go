package reports

import (
	"bytes"
	"fmt"
	"regexp"
	"strconv"

	"github.com/agilegeeks/pias-simulator/internal/auth"
	"github.com/agilegeeks/pias-simulator/internal/refdata"
	"github.com/agilegeeks/pias-simulator/internal/rules"
	"github.com/agilegeeks/pias-simulator/internal/siui"
	"github.com/agilegeeks/pias-simulator/internal/soap"
	"github.com/agilegeeks/pias-simulator/internal/xmlx"
)

// ---------------------------------------------------------------- snapshots

// ClinSvc is one normalized clinicService (CLIN, annex 007).
type ClinSvc struct {
	AppID      string `json:"app_id"`
	PID        string `json:"pid"`
	CID        string `json:"cid"`
	Code       string `json:"code"`
	Pack       string `json:"pack"`
	Date       string `json:"date"` // civil date of serviceDate
	Stencil    string `json:"stencil"`
	Speciality string `json:"speciality"`
	Quantity   int    `json:"quantity"`
	Path       string `json:"path"`
}

// RecaEp is one recoveryAmbService (an episode/medical recommendation) with its series.
type RecaEp struct {
	AppID    string    `json:"app_id"`
	PID      string    `json:"pid"`
	CID      string    `json:"cid"`
	MerNo    string    `json:"mer_no"`
	MerDate  string    `json:"mer_date"`
	MerEnd   string    `json:"mer_end"`
	Services []RecaSvc `json:"services"`
	Path     string    `json:"path"`
}

type RecaSvc struct {
	AppID   string    `json:"app_id"`
	Code    string    `json:"code"`
	Date    string    `json:"date"`
	Stencil string    `json:"stencil"`
	Days    []RecaDay `json:"days"`
	Path    string    `json:"path"`
}

type RecaDay struct {
	Date string `json:"date"`
	Path string `json:"path"`
}

// ---------------------------------------------------------------- normalization

var decimalRe = regexp.MustCompile(`^[+-]?([0-9]+(\.[0-9]*)?|\.[0-9]+)$`)

var clinAllowed = set("AppID", "stencilNo", "specialityCode", "personPID", "CID", "certificateDate", "patientInsuranceHouse", "reportedService",
	"medSrvPack", "quantity", "serviceDate", "serviceValue", "merNo", "merDate", "initialDiagnostic", "confirmedDiagnostic", "presentationMode",
	"serviceType", "serviceHour", "diseaseType", "personType")

var recaEpisodeAllowed = set("AppID", "personType", "personIdentifier", "cid", "presentationMode", "merNo", "merDate", "merEndDate", "diagnosticDate",
	"hospitalizationExitDate", "interruptedCure", "recDailyCure", "interruptedCureReason")
var recaServiceAllowed = set("AppID", "code", "date", "stencilNo", "reportedPrice")

func set(xs ...string) map[string]bool {
	m := map[string]bool{}
	for _, x := range xs {
		m[x] = true
	}
	return m
}

func unsupportedAttr(a string) *soap.Fault {
	return rf(CodeUnsupported, "SIM_UNSUPPORTED_SUBTYPE", "atributul "+a+" nu este suportat in aceasta livrare")
}

// emptyOnly refuses a container that carries content the delivered subset does not model.
func emptyOnly(sec *xmlx.Node) *soap.Fault {
	if len(sec.Children) > 0 {
		return rf(CodeUnsupported, "SIM_UNSUPPORTED_SUBTYPE", "varianta "+sec.Local+"/"+sec.Children[0].Local+" nu este suportata in aceasta livrare")
	}
	return nil
}

func commonRoot(root *xmlx.Node, sess *auth.Session, prof string) (*ReportSnapshot, *soap.Fault) {
	snap := &ReportSnapshot{Profile: prof, AppID: root.A("AppID"), RapDate: root.A("reportingDate"), StartFrom: root.A("startFrom"), EndTo: root.A("endTo"), ContractNo: root.A("contractNo")}
	if root.A("fiscalCode") != sess.UIC {
		return nil, rf(CodeIdentity, "SIM_ACCESS_DENIED", "identitatea din document nu corespunde sesiunii")
	}
	if snap.StartFrom > snap.EndTo {
		return nil, rf(CodeBadXSD, "SIM_PERIOD_ORDER", "startFrom este dupa endTo")
	}
	return snap, nil
}

func normalizeClin(root *xmlx.Node, sess *auth.Session) (*ReportSnapshot, *soap.Fault) {
	snap, f := commonRoot(root, sess, "CLIN")
	if f != nil {
		return nil, f
	}
	// feedback (Feedback_Clinic.xsd) types AppID as xs:decimal while the import schema
	// allows any string: the simulator refuses a non-numeric identifier up front (D09).
	if !decimalRe.MatchString(snap.AppID) {
		return nil, rf(CodeBadXSD, "SIM_APPID_NOT_DECIMAL", "AppID trebuie sa fie numeric pentru a putea fi corelat in feedback")
	}
	seen := map[string]bool{}
	for _, sec := range root.Children {
		if sec.Local != "clinicServices" {
			if f := emptyOnly(sec); f != nil {
				return nil, f
			}
			continue
		}
		for i, c := range sec.Children {
			if c.Local != "clinicService" {
				return nil, rf(CodeUnsupported, "SIM_UNSUPPORTED_SUBTYPE", "varianta clinicServices/"+c.Local+" nu este suportata")
			}
			if len(c.Children) > 0 {
				return nil, rf(CodeUnsupported, "SIM_UNSUPPORTED_SUBTYPE", "varianta clinicService/"+c.Children[0].Local+" nu este suportata")
			}
			for _, a := range c.Attrs {
				if a.Space == "" && !clinAllowed[a.Local] {
					return nil, unsupportedAttr(a.Local)
				}
			}
			id := c.A("AppID")
			if !decimalRe.MatchString(id) {
				return nil, rf(CodeBadXSD, "SIM_APPID_NOT_DECIMAL", "AppID trebuie sa fie numeric pentru a putea fi corelat in feedback")
			}
			if seen[id] {
				return nil, rf(CodeBadXSD, "SIM_AMBIGUOUS_APPID", "AppID duplicat in raport")
			}
			seen[id] = true
			q, _ := strconv.Atoi(c.A("quantity"))
			snap.Clin = append(snap.Clin, ClinSvc{AppID: id, PID: c.A("personPID"), CID: c.A("CID"), Code: c.A("reportedService"), Pack: c.A("medSrvPack"),
				Date: civilPrefix(c.A("serviceDate")), Stencil: c.A("stencilNo"), Speciality: c.A("specialityCode"), Quantity: q,
				Path: fmt.Sprintf("/report/clinicServices/clinicService[%d]", i+1)})
		}
	}
	return snap, nil
}

func civilPrefix(s string) string {
	if len(s) >= 10 {
		return s[:10]
	}
	return s
}

func normalizeReca(root *xmlx.Node, sess *auth.Session) (*ReportSnapshot, *soap.Fault) {
	snap, f := commonRoot(root, sess, "RECA")
	if f != nil {
		return nil, f
	}
	seen := map[string]bool{}
	for _, sec := range root.Children {
		if sec.Local != "recoveryAmbServices" {
			if f := emptyOnly(sec); f != nil {
				return nil, f
			}
			continue
		}
		for ei, ep := range sec.Children {
			if ep.Local != "recoveryAmbService" {
				return nil, rf(CodeUnsupported, "SIM_UNSUPPORTED_SUBTYPE", "varianta recoveryAmbServices/"+ep.Local+" nu este suportata")
			}
			for _, a := range ep.Attrs {
				if a.Space != "" {
					continue
				}
				if !recaEpisodeAllowed[a.Local] {
					return nil, unsupportedAttr(a.Local) // includes nominal data: only synthetic identifiers are accepted
				}
			}
			if ep.A("personType") != "ASIGURAT" {
				return nil, rf(CodeUnsupported, "SIM_UNSUPPORTED_SUBTYPE", "personType "+ep.A("personType")+" nu este suportat (doar ASIGURAT)")
			}
			e := RecaEp{AppID: ep.A("AppID"), PID: ep.A("personIdentifier"), CID: ep.A("cid"), MerNo: ep.A("merNo"), MerDate: ep.A("merDate"), MerEnd: ep.A("merEndDate"),
				Path: fmt.Sprintf("/report/recoveryAmbServices/recoveryAmbService[%d]", ei+1)}
			if seen[e.AppID] {
				return nil, rf(CodeBadXSD, "SIM_AMBIGUOUS_APPID", "AppID duplicat in raport")
			}
			seen[e.AppID] = true
			for _, ch := range ep.Children {
				switch ch.Local {
				case "diagnostics", "initialConsultDiagnostics":
					// diagnosis codes are accepted and not interpreted
				case "services":
					for si, sv := range ch.Children {
						if sv.Local != "service" {
							return nil, rf(CodeUnsupported, "SIM_UNSUPPORTED_SUBTYPE", "varianta services/"+sv.Local+" nu este suportata")
						}
						for _, a := range sv.Attrs {
							if a.Space == "" && !recaServiceAllowed[a.Local] {
								return nil, unsupportedAttr(a.Local)
							}
						}
						rs := RecaSvc{AppID: sv.A("AppID"), Code: sv.A("code"), Date: sv.A("date"), Stencil: sv.A("stencilNo"),
							Path: fmt.Sprintf("%s/services/service[%d]", e.Path, si+1)}
						if seen[rs.AppID] {
							return nil, rf(CodeBadXSD, "SIM_AMBIGUOUS_APPID", "AppID duplicat in raport")
						}
						seen[rs.AppID] = true
						for di, d := range sv.Children {
							if d.Local != "dailyCure" {
								return nil, rf(CodeUnsupported, "SIM_UNSUPPORTED_SUBTYPE", "varianta service/"+d.Local+" nu este suportata")
							}
							if len(d.Children) > 0 {
								return nil, rf(CodeUnsupported, "SIM_UNSUPPORTED_SUBTYPE", "varianta dailyCure/"+d.Children[0].Local+" nu este suportata")
							}
							for _, a := range d.Attrs {
								if a.Space == "" && a.Local != "date" {
									return nil, unsupportedAttr(a.Local)
								}
							}
							rs.Days = append(rs.Days, RecaDay{Date: d.A("date"), Path: fmt.Sprintf("%s/dailyCure[%d]", rs.Path, di+1)})
						}
						e.Services = append(e.Services, rs)
					}
				default:
					return nil, rf(CodeUnsupported, "SIM_UNSUPPORTED_SUBTYPE", "varianta recoveryAmbService/"+ch.Local+" nu este suportata")
				}
			}
			snap.Reca = append(snap.Reca, e)
		}
	}
	return snap, nil
}

// ---------------------------------------------------------------- evaluation and feedback

type fbState struct {
	byItem map[int][]rules.Finding
}

func (f fbState) ok(idx int) bool {
	for _, x := range f.byItem[idx] {
		if x.Severity != "warning" {
			return false
		}
	}
	return true
}

func group(fs []rules.Finding) fbState {
	m := map[int][]rules.Finding{}
	for _, f := range fs {
		m[f.ItemIndex] = append(m[f.ItemIndex], f)
	}
	return fbState{byItem: m}
}

func errorsXML(b *bytes.Buffer, fs []rules.Finding, always bool) {
	if len(fs) == 0 && !always {
		return
	}
	b.WriteString(`<errors>`)
	for _, f := range fs {
		t := 1
		if f.Severity == "warning" {
			t = 0
		}
		fmt.Fprintf(b, `<error code="%s" errorType="%d">%s</error>`, xmlx.EscapeAttr(f.LocalCode), t, xmlx.EscapeText(f.Message))
	}
	b.WriteString(`</errors>`)
}

func result(pass, fail int) string {
	switch {
	case pass == 0 && fail > 0:
		return "rejected"
	case fail > 0:
		return "partial"
	}
	return "accepted"
}

func evaluateClin(set *rules.Set, snap ReportSnapshot, providerID, uic string, ref *refdata.Snapshot) *Feedback {
	rq := &rules.Request{Scope: "CLIN_PERIODIC", ProviderID: providerID, UIC: uic, ContractNo: snap.ContractNo, ReportDate: snap.RapDate, PeriodFrom: snap.StartFrom, PeriodTo: snap.EndTo}
	for _, c := range snap.Clin {
		rq.Items = append(rq.Items, rules.Item{Kind: "service", Path: c.Path, AppID: c.AppID, PID: c.PID, CID: c.CID, Code: c.Code, Pack: c.Pack,
			Date: c.Date, Stencil: c.Stencil, Quantity: c.Quantity, Speciality: c.Speciality})
	}
	g := group(set.Evaluate(rq, ref))
	var b bytes.Buffer
	var items []ItemResult
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n")
	fmt.Fprintf(&b, `<report xmlns="%s" AppID="%s"><clinicServices>`, siui.NS, xmlx.EscapeAttr(snap.AppID))
	pass, fail := 0, 0
	for i, c := range snap.Clin {
		ok := g.ok(i)
		if ok {
			pass++
		} else {
			fail++
		}
		fmt.Fprintf(&b, `<clinicService AppID="%s" state="%t">`, xmlx.EscapeAttr(c.AppID), ok)
		errorsXML(&b, g.byItem[i], true) // Feedback_Clinic.xsd requires the errors element
		b.WriteString(`</clinicService>`)
		items = append(items, ItemResult{Path: c.Path, Type: "clinicService", AppID: c.AppID, State: ok, Findings: g.byItem[i]})
	}
	b.WriteString(`</clinicServices><laboratoriesServices/></report>`)
	return &Feedback{XML: b.Bytes(), Result: result(pass, fail), Items: items}
}

func evaluateReca(set *rules.Set, snap ReportSnapshot, providerID, uic string, ref *refdata.Snapshot) *Feedback {
	rq := &rules.Request{Scope: "RECA_PERIODIC", ProviderID: providerID, UIC: uic, ContractNo: snap.ContractNo, ReportDate: snap.RapDate, PeriodFrom: snap.StartFrom, PeriodTo: snap.EndTo, NoPack: true}
	type pos struct{ ep, sv, day int }
	var at []pos
	idxSvc := map[[2]int]int{}
	idxDay := map[[3]int]int{}
	for ei, e := range snap.Reca {
		for si, s := range e.Services {
			rq.Items = append(rq.Items, rules.Item{Kind: "service", Path: s.Path, AppID: s.AppID, PID: e.PID, CID: e.CID, Code: s.Code, Date: s.Date, Stencil: s.Stencil, Quantity: 1})
			idxSvc[[2]int{ei, si}] = len(rq.Items) - 1
			at = append(at, pos{ei, si, -1})
			for di, d := range s.Days {
				rq.Items = append(rq.Items, rules.Item{Kind: "dailyCure", Path: d.Path, Date: d.Date, Stencil: s.Stencil, Series: s.Path, SeriesFrom: s.Date, SeriesTo: e.MerEnd})
				idxDay[[3]int{ei, si, di}] = len(rq.Items) - 1
				at = append(at, pos{ei, si, di})
			}
		}
	}
	g := group(set.Evaluate(rq, ref))
	prov := ref.Providers[providerID]
	name, house := providerID, ""
	if prov != nil {
		name, house = prov.Name, prov.House
	}
	var b bytes.Buffer
	var items []ItemResult
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n")
	fmt.Fprintf(&b, `<report xmlns="%s" AppID="%s" medicalUnit="%s" fiscalCode="%s" contractNo="%s" insuranceHouse="%s" reportingDate="%s" startFrom="%s" endTo="%s"><recoveryAmbServices>`,
		siui.NS, xmlx.EscapeAttr(snap.AppID), xmlx.EscapeAttr(name), xmlx.EscapeAttr(uic), xmlx.EscapeAttr(snap.ContractNo), xmlx.EscapeAttr(house), snap.RapDate, snap.StartFrom, snap.EndTo)
	pass, fail := 0, 0
	for ei, e := range snap.Reca {
		epOK := true
		var inner bytes.Buffer
		if len(e.Services) > 0 {
			inner.WriteString(`<services>`)
			for si, s := range e.Services {
				six := idxSvc[[2]int{ei, si}]
				svcOK := g.ok(six)
				var days bytes.Buffer
				for di, d := range s.Days {
					dix := idxDay[[3]int{ei, si, di}]
					dok := g.ok(dix)
					if !dok {
						svcOK = false
					}
					fmt.Fprintf(&days, `<dailyCure state="%t">`, dok)
					errorsXML(&days, g.byItem[dix], false)
					days.WriteString(`</dailyCure>`)
					items = append(items, ItemResult{Path: d.Path, Type: "dailyCure", AppID: "", State: dok, Findings: g.byItem[dix]})
					if dok {
						pass++
					} else {
						fail++
					}
				}
				if g.ok(six) {
					pass++
				} else {
					fail++
				}
				if !svcOK {
					epOK = false
				}
				fmt.Fprintf(&inner, `<service AppID="%s" state="%t">`, xmlx.EscapeAttr(s.AppID), svcOK)
				errorsXML(&inner, g.byItem[six], false)
				inner.Write(days.Bytes())
				inner.WriteString(`</service>`)
				items = append(items, ItemResult{Path: s.Path, Type: "service", AppID: s.AppID, State: g.ok(six), Findings: g.byItem[six]})
			}
			inner.WriteString(`</services>`)
		}
		fmt.Fprintf(&b, `<recoveryAmbService AppID="%s" state="%t">`, xmlx.EscapeAttr(e.AppID), epOK)
		b.Write(inner.Bytes())
		b.WriteString(`</recoveryAmbService>`)
		items = append(items, ItemResult{Path: e.Path, Type: "recoveryAmbService", AppID: e.AppID, State: epOK})
	}
	b.WriteString(`</recoveryAmbServices><prescriptions/><medicalNotes/></report>`)
	_ = at
	return &Feedback{XML: b.Bytes(), Result: result(pass, fail), Items: items}
}

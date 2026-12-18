package reports

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/agilegeeks/pias-simulator/internal/contracts"
	"github.com/agilegeeks/pias-simulator/internal/refdata"
	"github.com/agilegeeks/pias-simulator/internal/rules"
	"github.com/agilegeeks/pias-simulator/internal/siui"
	"github.com/agilegeeks/pias-simulator/internal/xmlx"
)

// ItemResult is one evaluated report element, correlated by path and AppID.
type ItemResult struct {
	Path     string          `json:"path"`
	Type     string          `json:"type"`
	AppID    string          `json:"app_id"`
	State    bool            `json:"state"`
	Findings []rules.Finding `json:"findings"`
}

type Feedback struct {
	XML    []byte
	Result string // accepted | partial | rejected
	Items  []ItemResult
}

// Evaluate runs MF_PERIODIC rules against the stored snapshot and renders the feedback
// document (FeedbackPhysicianReport.xsd). state attributes are booleans per the schema;
// the aggregate result lives only in the admin view.
func Evaluate(set *rules.Set, snapshot ReportSnapshot, providerID, uic string, ref *refdata.Snapshot) *Feedback {
	switch snapshot.Profile {
	case "CLIN":
		return evaluateClin(set, snapshot, providerID, uic, ref)
	case "RECA":
		return evaluateReca(set, snapshot, providerID, uic, ref)
	}
	return evaluateMF(set, snapshot, providerID, uic, ref)
}

func evaluateMF(set *rules.Set, snapshot ReportSnapshot, providerID, uic string, ref *refdata.Snapshot) *Feedback {
	rq := &rules.Request{Scope: "MF_PERIODIC", ProviderID: providerID, UIC: uic, ContractNo: snapshot.ContractNo,
		ReportDate: snapshot.RapDate, PeriodFrom: snapshot.StartFrom, PeriodTo: snapshot.EndTo}
	type loc struct {
		phys   int
		kind   string
		idx    int
		opIdx  int
		ruleIx int
	}
	var locs []loc
	for pi, ph := range snapshot.Physicians {
		for si, sv := range ph.Services {
			rq.Items = append(rq.Items, rules.Item{Kind: "service", Path: sv.Path, AppID: sv.AppID, PID: sv.PID, CID: sv.CID, Code: sv.Code, Pack: sv.Pack,
				Date: sv.Date, Stencil: sv.Stencil, Quantity: sv.Quantity, ParentStencil: ph.Stencil})
			locs = append(locs, loc{phys: pi, kind: "service", idx: si, ruleIx: len(rq.Items) - 1})
		}
		for ei, e := range ph.Enlisted {
			for oi, o := range e.Ops {
				rq.Items = append(rq.Items, rules.Item{Kind: "operation", Path: fmt.Sprintf("%s/operations/operation[%d]", e.Path, oi+1), AppID: o.AppID, PID: e.PID, CID: e.CID,
					Date: o.Date, MoveType: o.MoveType, Event: o.Event, Stencil: ph.Stencil, ParentStencil: ph.Stencil, ParentAppID: e.AppID})
				locs = append(locs, loc{phys: pi, kind: "operation", idx: ei, opIdx: oi, ruleIx: len(rq.Items) - 1})
			}
		}
	}
	// Physician-level items inherit their own stencil for LOC02.
	findings := set.Evaluate(rq, ref)
	byItem := map[int][]rules.Finding{}
	for _, f := range findings {
		byItem[f.ItemIndex] = append(byItem[f.ItemIndex], f)
	}
	state := func(idx int) bool {
		for _, f := range byItem[idx] {
			if f.Severity != "warning" {
				return false
			}
		}
		return true
	}
	ruleIdxOf := func(pi int, kind string, idx, opIdx int) int {
		for _, l := range locs {
			if l.phys == pi && l.kind == kind && l.idx == idx && l.opIdx == opIdx {
				return l.ruleIx
			}
		}
		return -1
	}
	var items []ItemResult
	var b bytes.Buffer
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n")
	fmt.Fprintf(&b, `<report xmlns="%s" AppID="%s" rapDate="%s" startFrom="%s" endTo="%s">`, siui.NS, xmlx.EscapeAttr(snapshot.AppID), snapshot.RapDate, snapshot.StartFrom, snapshot.EndTo)
	errs := func(fs []rules.Finding) {
		if len(fs) == 0 {
			return
		}
		b.WriteString(`<errors>`)
		for _, f := range fs {
			t := 1
			if f.Severity == "warning" {
				t = 0
			}
			fmt.Fprintf(&b, `<error code="%s" errorType="%d">%s</error>`, xmlx.EscapeAttr(f.LocalCode), t, xmlx.EscapeText(f.Message))
		}
		b.WriteString(`</errors>`)
	}
	pass, fail := 0, 0
	count := func(ok bool) {
		if ok {
			pass++
		} else {
			fail++
		}
	}
	for pi, ph := range snapshot.Physicians {
		fmt.Fprintf(&b, `<physician stencil="%s" contractNo="%s" fiscalCode="%s">`, xmlx.EscapeAttr(ph.Stencil), xmlx.EscapeAttr(ph.ContractNo), xmlx.EscapeAttr(ph.FiscalCode))
		if len(ph.Enlisted) == 0 {
			b.WriteString(`<capita/>`)
		} else {
			b.WriteString(`<capita>`)
			for ei, e := range ph.Enlisted {
				allOK := true
				for oi := range e.Ops {
					if !state(ruleIdxOf(pi, "operation", ei, oi)) {
						allOK = false
					}
				}
				fmt.Fprintf(&b, `<enlisted AppID="%s" state="%t">`, xmlx.EscapeAttr(e.AppID), allOK)
				if len(e.Ops) > 0 {
					b.WriteString(`<operations>`)
					for oi, o := range e.Ops {
						ix := ruleIdxOf(pi, "operation", ei, oi)
						ok := state(ix)
						count(ok)
						fmt.Fprintf(&b, `<operation AppID="%s" state="%t">`, xmlx.EscapeAttr(o.AppID), ok)
						errs(byItem[ix])
						b.WriteString(`</operation>`)
						items = append(items, ItemResult{Path: rq.Items[ix].Path, Type: "operation", AppID: o.AppID, State: ok, Findings: byItem[ix]})
					}
					b.WriteString(`</operations>`)
				}
				b.WriteString(`</enlisted>`)
			}
			b.WriteString(`</capita>`)
		}
		b.WriteString(`<services>`)
		for si, sv := range ph.Services {
			ix := ruleIdxOf(pi, "service", si, 0)
			ok := state(ix)
			count(ok)
			fmt.Fprintf(&b, `<service AppID="%s" state="%t">`, xmlx.EscapeAttr(sv.AppID), ok)
			errs(byItem[ix])
			b.WriteString(`</service>`)
			items = append(items, ItemResult{Path: sv.Path, Type: "service", AppID: sv.AppID, State: ok, Findings: byItem[ix]})
		}
		b.WriteString(`</services></physician>`)
	}
	b.WriteString(`</report>`)
	result := "accepted"
	switch {
	case pass == 0 && fail > 0:
		result = "rejected"
	case fail > 0:
		result = "partial"
	}
	return &Feedback{XML: b.Bytes(), Result: result, Items: items}
}

// FeedbackSchema returns the schema used to verify the generated document.
func FeedbackSchema(reg *contracts.Registry, reportType string) (interface{ Validate([]byte) error }, error) {
	return reg.Schema(contracts.Key{Service: "SiuiWS", Operation: "getReportFeedback", ReportType: reportType, Direction: "response"})
}

func feedbackName(fileName string) string {
	return "Feedback_" + strings.TrimSuffix(fileName, ".xml") + ".xml"
}

func sha(b []byte) []byte { s := sha256.Sum256(b); return s[:] }

var _ = json.Marshal

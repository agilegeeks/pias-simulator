// Package validation implements MF06/MF07 prevalidation: routing by schema pair, a model
// restricted to supported variants, rule evaluation and XML result serialization.
package validation

import (
	"bytes"
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/agilegeeks/pias-simulator/internal/auth"
	"github.com/agilegeeks/pias-simulator/internal/civil"
	"github.com/agilegeeks/pias-simulator/internal/config"
	"github.com/agilegeeks/pias-simulator/internal/contracts"
	"github.com/agilegeeks/pias-simulator/internal/profile"
	"github.com/agilegeeks/pias-simulator/internal/refdata"
	"github.com/agilegeeks/pias-simulator/internal/rules"
	"github.com/agilegeeks/pias-simulator/internal/siui"
	"github.com/agilegeeks/pias-simulator/internal/soap"
	"github.com/agilegeeks/pias-simulator/internal/store"
	"github.com/agilegeeks/pias-simulator/internal/xmlx"
)

type Validator struct {
	St    *store.Store
	Cfg   *config.Config
	Reg   *contracts.Registry
	Rules func() *rules.Set
}

type Route struct {
	RequestType string
	Enlisted    bool
}

const (
	RqEnlisted = "RQ_MF_ENLISTED"
	RqServices = "RQ_MF_SERVICES"
)

// Outcome is the structured result besides the XML (used for admin inspection).
type Outcome struct {
	RunID    uuid.UUID
	State    int
	Findings []rules.Finding
	Route    string
	Schema   string
}

// Validate runs a prevalidation. op is validateEnlisted or validateReport.
func (v *Validator) Validate(ctx context.Context, sess *auth.Session, trace, op, reportXML, reportType, requestType string) ([]byte, *Outcome, *soap.Fault) {
	pf := profile.ByReportType(reportType)
	if pf == nil {
		return nil, nil, soap.ClientFault("SIM_UNSUPPORTED_REPORT_TYPE", "reportType nesuportat in aceasta livrare (MF, CLIN, RECA)")
	}
	// The request type must belong to the report type: RQ_CLIN_SRV is never an alias of
	// RQ_MF_SERVICES and RQ_RECA_SRV is never an alias of RQ_CLIN_SRV.
	if !(requestType == pf.RequestType || (pf.Code == "MF" && requestType == RqEnlisted)) {
		return nil, nil, soap.ClientFault("SIM_UNSUPPORTED_REQUEST_TYPE", "requestType nesuportat pentru reportType "+reportType+" (asteptat "+pf.RequestType+")")
	}
	if op == "validateEnlisted" && requestType != RqEnlisted {
		return nil, nil, soap.ClientFault("SIM_UNSUPPORTED_REQUEST_TYPE", "validateEnlisted accepta doar RQ_MF_ENLISTED")
	}
	if int64(len(reportXML)) > v.Cfg.Limits.MaxZipDecoded {
		return nil, nil, soap.ClientFault("SIM_PAYLOAD_TOO_LARGE", "document prea mare")
	}
	root, err := xmlx.ParseBytes([]byte(reportXML), v.Cfg.Limits.MaxXMLDepth)
	if err != nil {
		f := soap.ClientFault("SIM_XML_REJECTED", "documentul XML a fost respins")
		f.Detail = err.Error()
		return nil, nil, f
	}
	reqSchema, err := v.Reg.Schema(contracts.Key{Service: "SiuiValidateWS", Operation: op, ReportType: pf.Code, RequestType: requestType, Direction: "request"})
	if err != nil {
		return nil, nil, soap.ServerFault("SIM_SCHEMA_ROUTE", "ruta de schema indisponibila")
	}
	if err := reqSchema.Validate([]byte(reportXML)); err != nil {
		f := soap.ClientFault("SIM_XSD_INVALID", "documentul nu respecta schema rutei")
		f.Schema = reqSchema.Name
		f.Detail = err.Error()
		return nil, nil, f
	}
	if root.Space != siui.NS || root.Local != "request" {
		return nil, nil, soap.ClientFault("SIM_XSD_INVALID", "radacina documentului este neasteptata")
	}

	// Request-level identity and contract checks (LOC01, route concordance).
	if root.A("reportType") != reportType {
		return nil, nil, soap.ClientFault("SIM_REPORT_TYPE_MISMATCH", "reportType difera intre parametru si document")
	}
	if root.A("contractType") != pf.ContractCategory {
		return nil, nil, soap.ClientFault("SIM_UNSUPPORTED_REPORT_TYPE", "contractType nesuportat")
	}
	if root.A("providerCode") != sess.UIC {
		return nil, nil, accessDenied()
	}
	now, err := v.St.SimNow(ctx, sess.GenID)
	if err != nil {
		return nil, nil, soap.ServerFault("SIM_INTERNAL", "eroare interna")
	}
	ver, err := v.St.DataVersion(ctx, sess.GenID)
	if err != nil {
		return nil, nil, soap.ServerFault("SIM_INTERNAL", "eroare interna")
	}
	cat, err := siui.LatestPublished(ctx, v.St.Pool, sess.GenID, pf.CatalogueStore, now)
	if err != nil {
		return nil, nil, soap.ServerFault("SIM_INTERNAL", "eroare interna")
	}
	catID := 0
	if cat != nil {
		catID = cat.ID
	}
	snap, err := refdata.Load(ctx, v.St.Pool, sess.GenID, ver, catID)
	if err != nil {
		return nil, nil, soap.ServerFault("SIM_INTERNAL", "eroare interna")
	}
	contractNo := root.A("contractNo")
	if !providerHolds(snap, sess.ProviderID, pf.ContractCategory) {
		f := soap.ClientFault("SIM_NO_CONTRACT_FOR_CATEGORY", "furnizorul nu are contract "+pf.ContractCategory+": fara drepturi pe acest profil")
		f.Class = "access"
		return nil, nil, f
	}
	if exists, _ := snap.ContractActive(sess.ProviderID, contractNo, "0001-01-01"); !exists {
		return nil, nil, soap.ClientFault("SIM_UNKNOWN_CONTRACT", "contract necunoscut pentru furnizor")
	}
	if c := snap.Contracts[contractNo]; c.Category != pf.ContractCategory {
		return nil, nil, soap.ClientFault("SIM_UNSUPPORTED_REPORT_TYPE", "contractul nu este "+pf.ContractCategory)
	}

	rq := &rules.Request{Scope: pf.Scope("PREVALIDATION"), ProviderID: sess.ProviderID, UIC: sess.UIC, ContractNo: contractNo,
		Stencil: root.A("stencil"), ReportDate: root.A("reportDate"), NoPack: !pf.PackRequired}
	var itemKinds []itemRef
	var fault *soap.Fault
	switch {
	case pf.Code == "CLIN":
		itemKinds, fault = buildClin(root, rq)
	case pf.Code == "RECA":
		itemKinds, fault = buildReca(root, rq)
	case requestType == RqServices:
		itemKinds, fault = buildServices(root, rq)
	default:
		itemKinds, fault = buildEnlisted(root, rq)
	}
	if fault != nil {
		return nil, nil, fault
	}
	if rq.Deferred, err = v.deferredServices(ctx, sess.GenID); err != nil {
		return nil, nil, soap.ServerFault("SIM_INTERNAL", "eroare interna")
	}
	rs := v.Rules()
	findings := rs.Evaluate(rq, snap)

	respKey := contracts.Key{Service: "SiuiValidateWS", Operation: op, ReportType: pf.Code, RequestType: requestType, Direction: "response"}
	respSchema, err := v.Reg.Schema(respKey)
	if err != nil {
		return nil, nil, soap.ServerFault("SIM_SCHEMA_ROUTE", "ruta de schema indisponibila")
	}
	var out []byte
	var state int
	switch pf.Code {
	case "CLIN":
		out, state = renderClin(itemKinds, findings, now, v.Cfg.Location)
	case "RECA":
		out, state = renderReca(itemKinds, findings, now, v.Cfg.Location)
	default:
		out, state = render(requestType, itemKinds, findings, now, v.Cfg.Location)
	}
	if err := respSchema.Validate(out); err != nil {
		f := soap.ServerFault("SIM_OWN_RESPONSE_INVALID", "eroare interna la generarea raspunsului")
		f.Detail = err.Error()
		f.Schema = respSchema.Name
		return nil, nil, f
	}
	oc := &Outcome{RunID: uuid.New(), State: state, Findings: findings, Route: requestType, Schema: respSchema.Name}
	if err := v.record(ctx, sess, trace, oc, ver, rs.Version, now); err != nil {
		return nil, nil, soap.ServerFault("SIM_INTERNAL", "eroare interna")
	}
	return out, oc, nil
}

func accessDenied() *soap.Fault {
	f := soap.ClientFault("SIM_ACCESS_DENIED", "acces refuzat")
	f.Class = "access"
	return f
}

type itemRef struct {
	Kind     string // service | enlisted | operation
	AppID    string
	Parent   int // index of the parent enlisted for operations, -1 otherwise
	RuleIdx  int // index in rq.Items for evaluated items; -1 for containers
	Children []int
}

var serviceAllowed = map[string]bool{"AppID": true, "pid": true, "cid": true, "code": true, "packCode": true, "date": true, "stencil": true, "quantity": true, "diagnostic": true, "diagnosticType": true, "personType": true}
var serviceUnsupportedAttrs = map[string]bool{"cardNo": true, "authorizedPersonCid": true, "signature": true, "signHash": true, "certificateDate": true}

func unsupported(what string) *soap.Fault {
	return soap.ClientFault("SIM_UNSUPPORTED_SUBTYPE", "varianta "+what+" nu este suportata in aceasta livrare")
}

func buildServices(root *xmlx.Node, rq *rules.Request) ([]itemRef, *soap.Fault) {
	var refs []itemRef
	seen := map[string]bool{}
	n := 0
	for _, c := range root.Children {
		if c.Local != "service" {
			return nil, unsupported(c.Local)
		}
		n++
		if len(c.Children) > 0 {
			return nil, unsupported("service/" + c.Children[0].Local)
		}
		for _, a := range c.Attrs {
			if a.Space != "" {
				continue
			}
			if serviceUnsupportedAttrs[a.Local] {
				return nil, unsupported("atribut " + a.Local)
			}
			if !serviceAllowed[a.Local] {
				return nil, unsupported("atribut " + a.Local)
			}
		}
		appID := c.A("AppID")
		if seen[appID] {
			return nil, soap.ClientFault("SIM_AMBIGUOUS_APPID", "AppID duplicat pentru acelasi tip si parinte")
		}
		seen[appID] = true
		qty, _ := strconv.Atoi(c.A("quantity"))
		rq.Items = append(rq.Items, rules.Item{Kind: "service", Path: fmt.Sprintf("/request/service[%d]", n), AppID: appID,
			PID: c.A("pid"), CID: c.A("cid"), Code: c.A("code"), Pack: c.A("packCode"), Date: c.A("date"), Stencil: c.A("stencil"),
			Quantity: qty, ParentStencil: rq.Stencil})
		refs = append(refs, itemRef{Kind: "service", AppID: appID, Parent: -1, RuleIdx: len(rq.Items) - 1})
	}
	if n == 0 {
		return nil, soap.ClientFault("SIM_EMPTY_REQUEST", "cererea nu contine servicii aplicabile")
	}
	return refs, nil
}

var enlistedUnsupported = map[string]bool{"categories": true, "allergies": true, "states": true, "NHPs": true, "citizenships": true, "IDCards": true, "chronics": true, "relatives": true}

func buildEnlisted(root *xmlx.Node, rq *rules.Request) ([]itemRef, *soap.Fault) {
	var refs []itemRef
	seenE := map[string]bool{}
	nOps := 0
	for ei, e := range root.Children {
		if e.Local != "enlisted" {
			return nil, unsupported(e.Local)
		}
		eAppID := e.A("AppID")
		if seenE[eAppID] {
			return nil, soap.ClientFault("SIM_AMBIGUOUS_APPID", "AppID duplicat pentru acelasi tip si parinte")
		}
		seenE[eAppID] = true
		refs = append(refs, itemRef{Kind: "enlisted", AppID: eAppID, Parent: -1, RuleIdx: -1})
		parent := len(refs) - 1
		seenO := map[string]bool{}
		for _, ch := range e.Children {
			if enlistedUnsupported[ch.Local] {
				return nil, unsupported("enlisted/" + ch.Local)
			}
			if ch.Local != "operations" {
				return nil, unsupported("enlisted/" + ch.Local)
			}
			for oi, o := range ch.Children {
				if o.Local != "operation" {
					return nil, unsupported("operations/" + o.Local)
				}
				for _, a := range o.Attrs {
					if a.Space == "" && (a.Local == "cardNo" || a.Local == "authorizedPersonCid" || a.Local == "signature" || a.Local == "signHash") {
						return nil, unsupported("atribut " + a.Local)
					}
				}
				oAppID := o.A("AppID")
				if seenO[oAppID] {
					return nil, soap.ClientFault("SIM_AMBIGUOUS_APPID", "AppID duplicat pentru acelasi tip si parinte")
				}
				seenO[oAppID] = true
				nOps++
				rq.Items = append(rq.Items, rules.Item{Kind: "operation", Path: fmt.Sprintf("/request/enlisted[%d]/operations/operation[%d]", ei+1, oi+1),
					AppID: oAppID, PID: e.A("pid"), CID: e.A("cid"), Date: o.A("date"), MoveType: o.A("moveType"), Event: o.A("event"),
					Stencil: rq.Stencil, ParentAppID: eAppID, ParentStencil: rq.Stencil})
				refs = append(refs, itemRef{Kind: "operation", AppID: oAppID, Parent: parent, RuleIdx: len(rq.Items) - 1})
				refs[parent].Children = append(refs[parent].Children, len(refs)-1)
			}
		}
	}
	if nOps == 0 {
		return nil, soap.ClientFault("SIM_EMPTY_REQUEST", "cererea nu contine operatii aplicabile")
	}
	return refs, nil
}

func errType(sev string) int {
	if sev == "warning" {
		return 0
	}
	return 1
}

func itemState(fs []rules.Finding, idx int) (int, []rules.Finding) {
	var mine []rules.Finding
	state := 1
	for _, f := range fs {
		if f.ItemIndex == idx {
			mine = append(mine, f)
			if f.Severity != "warning" {
				state = 0
			}
		}
	}
	return state, mine
}

func errorsXML(b *bytes.Buffer, fs []rules.Finding) {
	if len(fs) == 0 {
		return
	}
	b.WriteString(`<errors>`)
	for _, f := range fs {
		fmt.Fprintf(b, `<error code="%s" errorType="%d">%s</error>`, xmlx.EscapeAttr(f.LocalCode), errType(f.Severity), xmlx.EscapeText(f.Message))
	}
	b.WriteString(`</errors>`)
}

func aggregate(states []int) int {
	if len(states) == 0 {
		return 0
	}
	all1, all0 := true, true
	for _, s := range states {
		if s != 1 {
			all1 = false
		}
		if s != 0 {
			all0 = false
		}
	}
	switch {
	case all1:
		return 1
	case all0:
		return 0
	}
	return 2
}

func render(requestType string, refs []itemRef, fs []rules.Finding, now time.Time, loc *time.Location) ([]byte, int) {
	var b bytes.Buffer
	var top []int
	if requestType == RqServices {
		for _, r := range refs {
			st, _ := itemState(fs, r.RuleIdx)
			top = append(top, st)
		}
	} else {
		for i, r := range refs {
			if r.Kind != "enlisted" {
				continue
			}
			var cs []int
			for _, ci := range refs[i].Children {
				st, _ := itemState(fs, refs[ci].RuleIdx)
				cs = append(cs, st)
			}
			top = append(top, aggregate(cs))
		}
	}
	overall := aggregate(top)
	fmt.Fprintf(&b, `<response xmlns="%s" validationDate="%s" state="%d">`, siui.NS, civil.FormatDateTime(now, loc), overall)
	if requestType == RqServices {
		for _, r := range refs {
			st, mine := itemState(fs, r.RuleIdx)
			fmt.Fprintf(&b, `<service AppID="%s" state="%d"`, xmlx.EscapeAttr(r.AppID), st)
			if len(mine) == 0 {
				b.WriteString(`/>`)
				continue
			}
			b.WriteString(`>`)
			errorsXML(&b, mine)
			b.WriteString(`</service>`)
		}
	} else {
		for i, r := range refs {
			if r.Kind != "enlisted" {
				continue
			}
			var cs []int
			for _, ci := range refs[i].Children {
				st, _ := itemState(fs, refs[ci].RuleIdx)
				cs = append(cs, st)
			}
			fmt.Fprintf(&b, `<enlisted AppID="%s" state="%d">`, xmlx.EscapeAttr(r.AppID), aggregate(cs))
			if len(r.Children) > 0 {
				b.WriteString(`<operations>`)
				for _, ci := range r.Children {
					st, mine := itemState(fs, refs[ci].RuleIdx)
					fmt.Fprintf(&b, `<operation AppID="%s" state="%d"`, xmlx.EscapeAttr(refs[ci].AppID), st)
					if len(mine) == 0 {
						b.WriteString(`/>`)
						continue
					}
					b.WriteString(`>`)
					errorsXML(&b, mine)
					b.WriteString(`</operation>`)
				}
				b.WriteString(`</operations>`)
			}
			b.WriteString(`</enlisted>`)
		}
	}
	b.WriteString(`</response>`)
	return b.Bytes(), overall
}

// record stores an audit row of the run; it never changes lists, services or reports (D07).
func (v *Validator) record(ctx context.Context, sess *auth.Session, trace string, oc *Outcome, ver int, ruleVer string, now time.Time) error {
	return v.St.WithTx(ctx, func(tx pgx.Tx) error {
		if err := store.RequireActive(ctx, tx, sess.GenID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO validation_runs (id,generation_id,provider_id,trace_id,route,state,ref_version,rule_version,created_sim) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)`,
			oc.RunID, sess.GenID, sess.ProviderID, trace, oc.Route, oc.State, ver, ruleVer, now); err != nil {
			return err
		}
		for i, f := range oc.Findings {
			if _, err := tx.Exec(ctx, `INSERT INTO validation_findings (run_id,ord,rule_id,severity,source,source_ref,entity_path,app_id,local_code,message) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`,
				oc.RunID, i, f.RuleID, f.Severity, f.Source, f.SourceRef, f.EntityPath, f.AppID, f.LocalCode, f.Message); err != nil {
				return err
			}
		}
		return nil
	})
}

// RuleIDs lists distinct rule IDs of the findings (for request correlation).
func RuleIDs(fs []rules.Finding) []string {
	seen := map[string]bool{}
	var out []string
	for _, f := range fs {
		if !seen[f.RuleID] {
			seen[f.RuleID] = true
			out = append(out, f.RuleID)
		}
	}
	return out
}

// deferredServices lists the service IDs the virtual card kept pending while offline (LOC10).
func (v *Validator) deferredServices(ctx context.Context, gen int64) (map[string]bool, error) {
	rows, err := v.St.Pool.Query(ctx, `SELECT service_id FROM card_local_services WHERE generation_id=$1 AND status='pending_reconciliation'`, gen)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

func providerHolds(snap *refdata.Snapshot, provider, category string) bool {
	for _, c := range snap.Contracts {
		if c.Provider == provider && c.Category == category {
			return true
		}
	}
	return false
}

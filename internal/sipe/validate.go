package sipe

import (
	"bytes"
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/agilegeeks/pias-simulator/internal/auth"
	"github.com/agilegeeks/pias-simulator/internal/civil"
	"github.com/agilegeeks/pias-simulator/internal/contracts"
	"github.com/agilegeeks/pias-simulator/internal/rules"
	"github.com/agilegeeks/pias-simulator/internal/siui"
	"github.com/agilegeeks/pias-simulator/internal/soap"
	"github.com/agilegeeks/pias-simulator/internal/store"
	"github.com/agilegeeks/pias-simulator/internal/xmlx"
)

// RouteName labels the validation run of a prescription prevalidation.
const RouteName = "RQ_PRESCRIPTION"

var (
	vRxAllowed = map[string]bool{"AppID": true, "stencilNo": true, "personPID": true, "patientInsuranceHouse": true, "serialNo": true, "serialCode": true, "contractNo": true,
		"prescriptionDate": true, "prescriptionType": true, "patientType": true, "cid": true, "merNo": true}
	vDrugAllowed = map[string]bool{"AppID": true, "no": true, "drugCode": true, "activeSubstance": true, "concentration": true, "pharmaceuticalForm": true, "diseaseCode": true,
		"diseaseCategory": true, "diagnosticType": true, "copaymentListType": true, "copaymentListPercent": true, "quantity": true, "dose": true}
	pidRe = regexp.MustCompile(`^[0-9]{13}$`)
)

// ValidateResult is what the gateway needs besides the XML.
type ValidateResult struct {
	Body     []byte
	Findings []rules.Finding
	State    int
	Schema   string
}

func plain(local, msg string) *soap.Fault { return soap.ClientFault(local, msg) }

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

func errorsXML(b *bytes.Buffer, fs []rules.Finding) {
	if len(fs) == 0 {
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

// ValidatePrescription implements SiuiValidateWS.validatePrescription. It evaluates the
// same rules as the processing call but never changes the registry (D07): the number stays
// in the state it had.
func (s *Service) ValidatePrescription(ctx context.Context, sess *auth.Session, trace, xmlText, reportType string, now time.Time) (*ValidateResult, *soap.Fault) {
	if reportType != PrescriberCategory {
		return nil, plain("SIM_UNSUPPORTED_REPORT_TYPE", "reportType nesuportat pentru validatePrescription (doar "+PrescriberCategory+")")
	}
	if int64(len(xmlText)) > s.Cfg.Limits.MaxZipDecoded {
		return nil, plain("SIM_PAYLOAD_TOO_LARGE", "document prea mare")
	}
	root, err := xmlx.ParseBytes([]byte(xmlText), s.Cfg.Limits.MaxXMLDepth)
	if err != nil {
		f := plain("SIM_XML_REJECTED", "documentul XML a fost respins")
		f.Detail = err.Error()
		return nil, f
	}
	reqSchema, err := s.Reg.Schema(contracts.Key{Service: "SiuiValidateWS", Operation: "validatePrescription", ReportType: "MF", Direction: "request"})
	if err != nil {
		return nil, soap.ServerFault("SIM_SCHEMA_ROUTE", "ruta de schema indisponibila")
	}
	if err := reqSchema.Validate([]byte(xmlText)); err != nil {
		f := plain("SIM_XSD_INVALID", "documentul nu respecta schema rutei")
		f.Schema, f.Detail = reqSchema.Name, err.Error()
		return nil, f
	}
	if root.Space != siui.NS || root.Local != "request" {
		return nil, plain("SIM_XSD_INVALID", "radacina documentului este neasteptata")
	}
	if root.A("reportType") != reportType {
		return nil, plain("SIM_REPORT_TYPE_MISMATCH", "reportType difera intre parametru si document")
	}
	if root.A("contractType") != PrescriberCategory {
		return nil, plain("SIM_UNSUPPORTED_REPORT_TYPE", "contractType nesuportat")
	}
	if root.A("providerCode") != sess.UIC {
		f := plain("SIM_ACCESS_DENIED", "acces refuzat")
		f.Class = "access"
		return nil, f
	}
	snap, err := s.snapshot(ctx, sess.GenID)
	if err != nil {
		return nil, internal(err)
	}
	contractNo := root.A("contractNo")
	if c := snap.Contracts[contractNo]; c == nil || c.Provider != sess.ProviderID {
		return nil, plain("SIM_UNKNOWN_CONTRACT", "contract necunoscut pentru furnizor")
	} else if c.Category != PrescriberCategory {
		f := plain("SIM_NO_CONTRACT_FOR_CATEGORY", "contractul nu este "+PrescriberCategory+": fara drepturi pe acest profil")
		f.Class = "access"
		return nil, f
	}
	rq := &rules.Request{Scope: "RX_PREVALIDATION", ProviderID: sess.ProviderID, UIC: sess.UIC, ContractNo: contractNo, ReportDate: root.A("reportDate"), Stencil: root.A("stencil"),
		RxNumbers: map[string]rules.RxNumber{}, Today: now.In(s.Cfg.Location).Format("2006-01-02")}
	type group struct {
		appID string
		own   int   // item index of the prescription
		kids  []int // item indexes of the drugs
	}
	var groups []group
	seen := map[string]bool{}
	for pi, p := range root.Children {
		if p.Local != "prescription" {
			return nil, unsupportedPlain(p.Local)
		}
		for _, a := range p.Attrs {
			if a.Space == "" && !vRxAllowed[a.Local] {
				return nil, unsupportedPlain("atribut prescription/" + a.Local)
			}
		}
		appID := p.A("AppID")
		if seen[appID] {
			return nil, plain("SIM_AMBIGUOUS_APPID", "AppID duplicat pentru acelasi tip si parinte")
		}
		seen[appID] = true
		series, no := strings.ToUpper(p.A("serialCode")), Number(p.A("serialNo"))
		pid := p.A("personPID")
		if !pidRe.MatchString(pid) {
			return nil, plain("SIM_INVALID_IDENTIFIER", "personPID cu format invalid")
		}
		key := rules.RxKey(series, fmt.Sprint(no))
		if _, done := rq.RxNumbers[key]; !done && no >= 1 {
			cur, found, err := loadNumber(ctx, s.St.Pool, sess.GenID, sess.ProviderID, series, no)
			if err != nil {
				return nil, internal(err)
			}
			if found {
				rq.RxNumbers[key] = cur.RxNumber
			}
		}
		rq.Items = append(rq.Items, rules.Item{Kind: "rx", Path: fmt.Sprintf("/request/prescription[%d]", pi+1), AppID: appID, PID: pid, CID: p.A("cid"), Date: p.A("prescriptionDate"),
			Stencil: p.A("stencilNo"), Rx: &rules.RxItem{Series: series, No: fmt.Sprint(no)}})
		g := group{appID: appID, own: len(rq.Items) - 1}
		seenDrug := map[string]bool{}
		for di, d := range p.Children {
			if d.Local != "prescriptionDrug" {
				return nil, unsupportedPlain("prescription/" + d.Local) // e.g. prescriptionTest
			}
			for _, a := range d.Attrs {
				if a.Space == "" && !vDrugAllowed[a.Local] {
					return nil, unsupportedPlain("atribut prescriptionDrug/" + a.Local)
				}
			}
			if seenDrug[d.A("AppID")] {
				return nil, plain("SIM_AMBIGUOUS_APPID", "AppID duplicat pentru acelasi tip si parinte")
			}
			seenDrug[d.A("AppID")] = true
			rq.Items = append(rq.Items, rules.Item{Kind: "rxdrug", Path: fmt.Sprintf("/request/prescription[%d]/prescriptionDrug[%d]", pi+1, di+1), AppID: d.A("AppID"), Code: d.A("drugCode"),
				Date: p.A("prescriptionDate"), ParentAppID: appID, Rx: &rules.RxItem{Pos: d.A("no"), Substance: d.A("activeSubstance")}})
			g.kids = append(g.kids, len(rq.Items)-1)
		}
		groups = append(groups, g)
	}
	if len(groups) == 0 {
		return nil, plain("SIM_EMPTY_REQUEST", "cererea nu contine retete")
	}
	rs := s.Rules()
	fs := rs.Evaluate(rq, snap)
	own := func(idx int) (int, []rules.Finding) {
		state := 1
		var mine []rules.Finding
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
	var b bytes.Buffer
	var tops []int
	var inner bytes.Buffer
	for _, g := range groups {
		ownState, ownF := own(g.own)
		var ks []int
		var kb bytes.Buffer
		for _, ki := range g.kids {
			st, mine := own(ki)
			ks = append(ks, st)
			fmt.Fprintf(&kb, `<prescriptionDrug AppID="%s" state="%d"`, xmlx.EscapeAttr(rq.Items[ki].AppID), st)
			if len(mine) == 0 {
				kb.WriteString(`/>`)
				continue
			}
			kb.WriteString(`>`)
			errorsXML(&kb, mine)
			kb.WriteString(`</prescriptionDrug>`)
		}
		// A prescription with an error of its own is not valid whatever its drugs say; otherwise
		// the state is the aggregate of its drugs (1 all valid, 0 none, 2 mixed) (D13).
		st := aggregate(ks)
		if ownState == 0 {
			st = 0
		}
		tops = append(tops, st)
		fmt.Fprintf(&inner, `<prescription AppID="%s" state="%d">`, xmlx.EscapeAttr(g.appID), st)
		errorsXML(&inner, ownF)
		inner.Write(kb.Bytes())
		inner.WriteString(`</prescription>`)
	}
	overall := aggregate(tops)
	fmt.Fprintf(&b, `<response xmlns="%s" validationDate="%s" state="%d">`, siui.NS, civil.FormatDateTime(now, s.Cfg.Location), overall)
	b.Write(inner.Bytes())
	b.WriteString(`</response>`)
	respSchema, err := s.Reg.Schema(contracts.Key{Service: "SiuiValidateWS", Operation: "validatePrescription", ReportType: "MF", Direction: "response"})
	if err != nil {
		return nil, soap.ServerFault("SIM_SCHEMA_ROUTE", "ruta de schema indisponibila")
	}
	if err := respSchema.Validate(b.Bytes()); err != nil {
		f := soap.ServerFault("SIM_OWN_RESPONSE_INVALID", "eroare interna la generarea raspunsului")
		f.Detail, f.Schema = err.Error(), respSchema.Name
		return nil, f
	}
	// Audit row of the run: it never changes the registry.
	run := uuid.New()
	ver, _ := s.St.DataVersion(ctx, sess.GenID)
	if err := s.St.WithTx(ctx, func(tx pgx.Tx) error {
		if err := store.RequireActive(ctx, tx, sess.GenID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO validation_runs (id,generation_id,provider_id,trace_id,route,state,ref_version,rule_version,created_sim) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)`,
			run, sess.GenID, sess.ProviderID, trace, RouteName, overall, ver, rs.Version, now); err != nil {
			return err
		}
		for i, f := range fs {
			if _, err := tx.Exec(ctx, `INSERT INTO validation_findings (run_id,ord,rule_id,severity,source,source_ref,entity_path,app_id,local_code,message) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`,
				run, i, f.RuleID, f.Severity, f.Source, f.SourceRef, f.EntityPath, f.AppID, f.LocalCode, f.Message); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return nil, internal(err)
	}
	return &ValidateResult{Body: b.Bytes(), Findings: fs, State: overall, Schema: respSchema.Name}, nil
}

func unsupportedPlain(what string) *soap.Fault {
	return soap.ClientFault("SIM_UNSUPPORTED_SUBTYPE", "varianta "+what+" nu este suportata in aceasta livrare")
}

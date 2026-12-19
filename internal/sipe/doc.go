package sipe

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/agilegeeks/pias-simulator/internal/rules"
	"github.com/agilegeeks/pias-simulator/internal/soap"
	"github.com/agilegeeks/pias-simulator/internal/xmlx"
)

// NSPE is the namespace of the PE documents (PhysicianDrugPE*.xsd, getStatus...).
const NSPE = "http://www.cnas.ro/pel/1.0"

var (
	safe20  = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,20}$`)
	safe40  = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,40}$`)
	cidRe   = regexp.MustCompile(`^[0-9]{20}$`)
	doseRe  = regexp.MustCompile(`^[0-9A-Za-z ./,x+-]{1,20}$`)
	concRe  = regexp.MustCompile(`^[0-9A-Za-z ./,%+-]{1,30}$`)
	formRe  = regexp.MustCompile(`^[A-Za-z ._-]{1,100}$`)
	icdRe   = regexp.MustCompile(`^[A-Za-z0-9._,-]{1,50}$`)
	anyText = regexp.MustCompile(`^.*$`)
)

type attrSpec struct{ re *regexp.Regexp }

var (
	reqAllowed = map[string]bool{"providerCode": true, "providerName": true, "insuranceHouse": true, "contractNo": true, "contractType": true, "reportDate": true, "workPlace": true, "senderType": true}
	// Prescription attributes. Everything else (card, signature, free text, phones, e-mails,
	// addresses, foreign documents, decisions) is refused: SIM_UNSUPPORTED_SUBTYPE.
	rxSpec = map[string]*regexp.Regexp{
		"AppID": safe20, "series": nil, "no": nil, "physicianStencilNo": nil, "physicianContract": safe40, "physicianContractType": safe20, "physicianUIC": safe20,
		"source": nil, "pacientType": safe20, "prescriptionDate": nil, "personCID": cidRe, "sex": nil, "birthdate": nil, "citizenship": safe20, "merNo": safe20,
		"reportedOnline": nil, "issuedType": nil, "houseCallPrescription": nil, "physicianValidated": nil, "prescriptionType": safe20, "isPrinted": nil, "isCancelled": nil,
	}
	drugSpec = map[string]*regexp.Regexp{
		"AppID": safe20, "pos": nil, "drugCode": safe20, "diseaseCode": safe20, "diseaseCodeCIM": icdRe, "diseaseCategoryCode": safe20, "diagnosticType": nil,
		"copaymentListTypeCode": safe20, "copaymentListPercent": nil, "testMonthNo": nil, "testPatientType": nil, "isInitialTreatment": nil, "byProtocol": nil,
		"supplyType": nil, "issuedType": nil, "isRecommended": nil, "noDaysTreatment": nil, "noDaysAdministered": nil,
		"activeSubstance": anyText, "concentration": concRe, "pharmaceuticalForm": formRe, "dose": doseRe, "prescriptedQuantity": nil,
	}
)

func unsupported(what string) *soap.Fault {
	return Fault(CodeUnsupAttr, "SIM_UNSUPPORTED_SUBTYPE", "varianta "+what+" nu este suportata in aceasta livrare")
}

func collect(n *xmlx.Node, spec map[string]*regexp.Regexp, where string) (map[string]string, *soap.Fault) {
	out := map[string]string{}
	for _, a := range n.Attrs {
		if a.Space != "" {
			continue
		}
		re, ok := spec[a.Local]
		if !ok {
			return nil, unsupported("atribut " + where + "/" + a.Local)
		}
		if re != nil && !re.MatchString(a.Value) {
			return nil, Fault(CodeUnsupAttr, "SIM_VALUE_NOT_ALLOWED", "valoare in afara setului permis pentru "+where+"/"+a.Local)
		}
		out[a.Local] = a.Value
	}
	return out, nil
}

// ParseRequest normalizes a PhysicianDrugPERequest (already valid against the XSD).
func ParseRequest(root *xmlx.Node) (*Doc, *soap.Fault) {
	if root.Space != NSPE || root.Local != "request" {
		return nil, Fault(CodeXML, "SIM_XSD_INVALID", "radacina documentului este neasteptata")
	}
	d := &Doc{Req: map[string]string{}}
	for _, a := range root.Attrs {
		if a.Space != "" {
			continue
		}
		if !reqAllowed[a.Local] {
			return nil, unsupported("atribut request/" + a.Local) // e.g. AppKey
		}
		switch a.Local {
		case "providerName", "workPlace":
			continue // identity comes from the session, never from free text
		}
		d.Req[a.Local] = a.Value
	}
	var rx *xmlx.Node
	for _, c := range root.Children {
		if c.Local != "prescription" || rx != nil {
			return nil, unsupported(c.Local)
		}
		rx = c
	}
	if rx == nil {
		return nil, Fault(CodeXML, "SIM_EMPTY_REQUEST", "cererea nu contine o reteta")
	}
	var err *soap.Fault
	// series, no, stencil, dates and enumerations were already checked by the XSD.
	if d.Rx, err = collect(rx, rxSpec, "prescription"); err != nil {
		return nil, err
	}
	for i, c := range rx.Children {
		if c.Local != "prescriptionDrug" {
			return nil, unsupported("prescription/" + c.Local)
		}
		m, err := collect(c, drugSpec, fmt.Sprintf("prescriptionDrug[%d]", i+1))
		if err != nil {
			return nil, err
		}
		if len(c.Children) > 0 {
			return nil, unsupported("prescriptionDrug/" + c.Children[0].Local)
		}
		d.Drugs = append(d.Drugs, m)
	}
	if len(d.Drugs) == 0 {
		return nil, Fault(CodeXML, "SIM_EMPTY_REQUEST", "reteta nu contine medicamente")
	}
	seen := map[string]bool{}
	for _, m := range d.Drugs {
		if seen[m["AppID"]] {
			return nil, soap.ClientFault("SIM_AMBIGUOUS_APPID", "AppID duplicat pentru medicamente ale aceleiasi retete")
		}
		seen[m["AppID"]] = true
	}
	return d, nil
}

// Items converts a Doc into rule items: element 0 is the prescription, then its drugs.
func Items(d *Doc, pid string) []rules.Item {
	rx := rules.Item{Kind: "rx", Path: "/request/prescription", AppID: d.Rx["AppID"], CID: d.Rx["personCID"], PID: pid, Date: d.Rx["prescriptionDate"], Stencil: d.Rx["physicianStencilNo"],
		Rx: &rules.RxItem{Series: strings.ToUpper(d.Rx["series"]), No: fmt.Sprint(Number(d.Rx["no"])), Sex: d.Rx["sex"], Birth: d.Rx["birthdate"], ReportedOnline: d.Rx["reportedOnline"]}}
	items := []rules.Item{rx}
	for i, m := range d.Drugs {
		items = append(items, rules.Item{Kind: "rxdrug", Path: fmt.Sprintf("/request/prescription/prescriptionDrug[%d]", i+1), AppID: m["AppID"], Code: m["drugCode"], Date: d.Rx["prescriptionDate"],
			ParentAppID: d.Rx["AppID"], Rx: &rules.RxItem{Pos: m["pos"], Substance: m["activeSubstance"]}})
	}
	return items
}

func sortedKeys(m map[string]string) []string {
	ks := make([]string, 0, len(m))
	for k := range m {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return ks
}

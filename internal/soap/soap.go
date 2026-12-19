// Package soap implements the SOAP 1.1 envelope handling for the four PIAS services:
// strict operation recognition by QName and parameter shape, RPC/encoded and
// document/literal serialization, and fault construction.
package soap

import (
	"bytes"
	"fmt"
	"strconv"
	"strings"

	"github.com/agilegeeks/pias-simulator/internal/xmlx"
)

const (
	NSEnv    = "http://schemas.xmlsoap.org/soap/envelope/"
	NSEnv12  = "http://www.w3.org/2003/05/soap-envelope"
	NSEnc    = "http://schemas.xmlsoap.org/soap/encoding/"
	NSXSI    = "http://www.w3.org/2001/XMLSchema-instance"
	NSXSD    = "http://www.w3.org/2001/XMLSchema"
	NSExcept = "http://exceptions.webservices.utils.svapnt.siveco.ro"
)

type Style int

const (
	RPC Style = iota
	Document
)

type ServiceDef struct {
	Name  string
	NS    string
	Style Style
}

var ServiceDefs = map[string]ServiceDef{
	"SiuiWS":          {"SiuiWS", "http://webservices.utils.svapnt.siveco.ro", Document},
	"SiuiInsuredWS":   {"SiuiInsuredWS", "http://webservices.utils.svapnt.siveco.ro", RPC},
	"SiuiValidateWS":  {"SiuiValidateWS", "http://siuiValidate.webservices.utils.svapnt.siveco.ro", RPC},
	"EPrescriptionWS": {"EPrescriptionWS", "http://processPrescription.webservices.utils.svapnt.siveco.ro", RPC},
}

type ResultKind int

const (
	ResString  ResultKind = iota // one xsd:string / soapenc:string
	ResStrings                   // repeated Return elements (string[])
	ResInt                       // xsd:int
)

type ParamDef struct {
	Name string
	Type string // string | dateTime | boolean | int
}

type OpDef struct {
	Service       string
	Name          string
	Params        []ParamDef
	Result        ResultKind
	RaportariFlow bool // operation declares RaportariException in the WSDL
}

func (o OpDef) ReturnName() string { return o.Name + "Return" }

// Ops lists the delivered operations (exact parameter order of the contract): the nine MF
// operations of M0-M3, the M5 profiles share them, and the M6 SIPE operations.
var Ops = map[string]map[string]OpDef{
	"SiuiInsuredWS": {
		"getInsured":      {"SiuiInsuredWS", "getInsured", []ParamDef{{"pid", "string"}, {"requestDate", "dateTime"}}, ResString, false},
		"getInsuredByCID": {"SiuiInsuredWS", "getInsuredByCID", []ParamDef{{"cid", "string"}, {"requestDate", "dateTime"}}, ResString, false},
	},
	"SiuiWS": {
		"getCatalogues":               {"SiuiWS", "getCatalogues", []ParamDef{{"partnerCategory", "string"}, {"start", "dateTime"}}, ResStrings, true},
		"getProviderInfo":             {"SiuiWS", "getProviderInfo", []ParamDef{{"partnerCategory", "string"}, {"start", "dateTime"}, {"stop", "dateTime"}, {"uic", "string"}}, ResStrings, true},
		"getProviderInfoForPhysician": {"SiuiWS", "getProviderInfoForPhysician", []ParamDef{{"partnerCategory", "string"}, {"start", "dateTime"}, {"stop", "dateTime"}, {"uic", "string"}, {"stencilNo", "string"}}, ResStrings, true},
		"sendReport":                  {"SiuiWS", "sendReport", []ParamDef{{"reportType", "string"}, {"reportXML", "string"}}, ResInt, true},
		"getReportFeedback":           {"SiuiWS", "getReportFeedback", []ParamDef{{"fileName", "string"}}, ResStrings, true},
		// M6: prescription series (document/literal; the answer is the URL/size pair of a ZIP).
		"generatePrescriptionSeries": {"SiuiWS", "generatePrescriptionSeries", []ParamDef{{"categoryCode", "string"}, {"orgUnitCode", "string"}, {"uic", "string"}, {"subUnitCode", "string"}, {"validFrom", "dateTime"}, {"isOnLine", "boolean"}, {"quantity", "int"}}, ResStrings, true},
		"getPrescriptionSeriesInfo":  {"SiuiWS", "getPrescriptionSeriesInfo", []ParamDef{{"categoryCode", "string"}, {"orgUnitCode", "string"}, {"uic", "string"}, {"subUnitCode", "string"}}, ResStrings, true},
	},
	"SiuiValidateWS": {
		"validateEnlisted": {"SiuiValidateWS", "validateEnlisted", []ParamDef{{"enlistedXml", "string"}}, ResString, false},
		"validateReport":   {"SiuiValidateWS", "validateReport", []ParamDef{{"reportXml", "string"}, {"reportType", "string"}, {"requestType", "string"}}, ResString, false},
		// M6: prevalidation of a prescription (no state transition in the SIPE registry).
		"validatePrescription": {"SiuiValidateWS", "validatePrescription", []ParamDef{{"reportXml", "string"}, {"reportType", "string"}}, ResString, false},
	},
	"EPrescriptionWS": {
		"processPrescribedPrescription": {"EPrescriptionWS", "processPrescribedPrescription", []ParamDef{{"reportXml", "string"}}, ResString, true},
		"getPrescribedPrescription": {"EPrescriptionWS", "getPrescribedPrescription", []ParamDef{{"providerCode", "string"}, {"physicianStencilNo", "string"}, {"contractNo", "string"}, {"contractType", "string"},
			{"insuranceHouseCode", "string"}, {"series", "string"}, {"no", "string"}, {"prescriptionDate", "dateTime"}}, ResString, true},
		"cancelPrescribedPrescription": {"EPrescriptionWS", "cancelPrescribedPrescription", []ParamDef{{"providerCode", "string"}, {"physicianStencilNo", "string"}, {"contractNo", "string"}, {"contractType", "string"},
			{"insuranceHouseCode", "string"}, {"series", "string"}, {"no", "string"}, {"prescriptionDate", "dateTime"}, {"cancellationReason", "string"}}, ResInt, true},
		"getStatusForPrescriptions": {"EPrescriptionWS", "getStatusForPrescriptions", []ParamDef{{"insuranceHouseCode", "string"}, {"providerCode", "string"}, {"contractNo", "string"}, {"contractType", "string"},
			{"startFrom", "dateTime"}, {"endTo", "dateTime"}, {"workPlaceCode", "string"}}, ResString, true},
	},
}

// Fault is a SOAP 1.1 fault or an HTTP-level refusal. Local is the simulator code (SIM_*),
// never inserted into PIAS business documents.
type Fault struct {
	HTTP      int
	Code      string // Client | Server | VersionMismatch
	Message   string
	Local     string
	Class     string // error class for the admin timeline
	Raportari *Raportari
	Detail    string // admin-only detail (never put on the wire)
	Schema    string
	XMLPath   string
}

// Raportari is the documented RaportariException (S3): errorCode int + message.
type Raportari struct {
	ErrorCode int
	Message   string
}

func (f *Fault) Error() string { return f.Local + ": " + f.Message }

func ClientFault(local, msg string) *Fault {
	return &Fault{HTTP: 500, Code: "Client", Message: msg, Local: local, Class: "soap_client"}
}

func ServerFault(local, msg string) *Fault {
	return &Fault{HTTP: 500, Code: "Server", Message: msg, Local: local, Class: "soap_server"}
}

// Envelope is the parsed request.
type Envelope struct {
	BodyChild *xmlx.Node
}

// ParseEnvelope validates the SOAP 1.1 envelope and returns the single Body child.
func ParseEnvelope(root *xmlx.Node) (*Envelope, *Fault) {
	if root.Local != "Envelope" {
		return nil, ClientFault("SIM_BAD_ENVELOPE", "radacina nu este un Envelope SOAP")
	}
	if root.Space == NSEnv12 {
		f := ClientFault("SIM_SOAP12_UNSUPPORTED", "SOAP 1.2 nu este suportat; se foloseste SOAP 1.1")
		f.Code = "VersionMismatch"
		return nil, f
	}
	if root.Space != NSEnv {
		f := ClientFault("SIM_BAD_ENVELOPE", "namespace Envelope necunoscut")
		f.Code = "VersionMismatch"
		return nil, f
	}
	var body *xmlx.Node
	for _, c := range root.Children {
		switch {
		case c.Space == NSEnv && c.Local == "Header":
			// headers are ignored; mustUnderstand is refused below
			for _, h := range c.Children {
				if v, ok := h.AttrNS(NSEnv, "mustUnderstand"); ok && (v == "1" || v == "true") {
					return nil, ClientFault("SIM_MUST_UNDERSTAND", "antet SOAP obligatoriu nesuportat")
				}
			}
		case c.Space == NSEnv && c.Local == "Body":
			if body != nil {
				return nil, ClientFault("SIM_BAD_ENVELOPE", "mai multe elemente Body")
			}
			body = c
		default:
			return nil, ClientFault("SIM_BAD_ENVELOPE", "element necunoscut in Envelope")
		}
	}
	if body == nil || len(body.Children) != 1 {
		return nil, ClientFault("SIM_BAD_ENVELOPE", "Body trebuie sa contina exact un element")
	}
	return &Envelope{BodyChild: body.Children[0]}, nil
}

// ExtractParams enforces exact namespace, order, cardinality and simple-value shape.
func ExtractParams(svc ServiceDef, op OpDef, n *xmlx.Node) (map[string]string, *Fault) {
	if len(n.Children) != len(op.Params) {
		return nil, ClientFault("SIM_BAD_PARAMS", fmt.Sprintf("operatia %s asteapta %d parametri", op.Name, len(op.Params)))
	}
	out := make(map[string]string, len(op.Params))
	for i, p := range op.Params {
		c := n.Children[i]
		wantNS := ""
		if svc.Style == Document {
			wantNS = svc.NS
		}
		if c.Local != p.Name || c.Space != wantNS {
			return nil, ClientFault("SIM_BAD_PARAMS", fmt.Sprintf("parametrul %d trebuie sa fie %q in ordinea contractului", i+1, p.Name))
		}
		if len(c.Children) > 0 {
			return nil, ClientFault("SIM_BAD_PARAMS", fmt.Sprintf("parametrul %q trebuie sa fie o valoare simpla", p.Name))
		}
		if _, ok := c.Attr("href"); ok {
			return nil, ClientFault("SIM_UNSUPPORTED_ENCODING", "trimiterile href nu sunt suportate")
		}
		if v, ok := c.AttrNS(NSXSI, "nil"); ok && (v == "true" || v == "1") {
			return nil, ClientFault("SIM_BAD_PARAMS", fmt.Sprintf("parametrul %q nu poate fi nil", p.Name))
		}
		if t, ok := c.AttrNS(NSXSI, "type"); ok && svc.Style == RPC {
			sp, loc := c.ResolveQName(t)
			okType := false
			switch p.Type {
			case "string":
				okType = loc == "string" && (sp == NSXSD || sp == NSEnc)
			case "dateTime":
				okType = loc == "dateTime" && sp == NSXSD
			case "boolean", "int":
				okType = loc == p.Type && sp == NSXSD
			}
			if !okType {
				return nil, ClientFault("SIM_BAD_PARAMS", fmt.Sprintf("tip xsi:type necorespunzator pentru %q", p.Name))
			}
		}
		out[p.Name] = c.Text
	}
	return out, nil
}

// Result carries a handler's output.
type Result struct {
	Str     string
	Strs    []string
	Int     int
	Empty   bool // D02: wrapper without Return elements
	Raw     []byte
	Mutated bool
}

const xmlDecl = `<?xml version="1.0" encoding="UTF-8"?>` + "\n"

func envelopeOpen() string {
	return xmlDecl + `<soapenv:Envelope xmlns:soapenv="` + NSEnv + `" xmlns:xsd="` + NSXSD + `" xmlns:xsi="` + NSXSI + `" xmlns:soapenc="` + NSEnc + `"><soapenv:Body>`
}

const envelopeClose = `</soapenv:Body></soapenv:Envelope>`

// BuildResponse serializes a result in the service style.
func BuildResponse(svc ServiceDef, op OpDef, res Result) []byte {
	var b bytes.Buffer
	b.WriteString(envelopeOpen())
	if svc.Style == RPC {
		fmt.Fprintf(&b, `<ns1:%sResponse soapenv:encodingStyle="%s" xmlns:ns1="%s">`, op.Name, NSEnc, svc.NS)
		if op.Result == ResInt {
			fmt.Fprintf(&b, `<%s xsi:type="xsd:int">%s</%s>`, op.ReturnName(), strconv.Itoa(res.Int), op.ReturnName())
		} else {
			fmt.Fprintf(&b, `<%s xsi:type="soapenc:string">%s</%s>`, op.ReturnName(), xmlx.EscapeText(res.Str), op.ReturnName())
		}
		fmt.Fprintf(&b, `</ns1:%sResponse>`, op.Name)
	} else {
		fmt.Fprintf(&b, `<ns1:%sResponse xmlns:ns1="%s">`, op.Name, svc.NS)
		switch op.Result {
		case ResInt:
			fmt.Fprintf(&b, `<ns1:%s>%s</ns1:%s>`, op.ReturnName(), strconv.Itoa(res.Int), op.ReturnName())
		case ResStrings:
			if !res.Empty {
				for _, s := range res.Strs {
					fmt.Fprintf(&b, `<ns1:%s>%s</ns1:%s>`, op.ReturnName(), xmlx.EscapeText(s), op.ReturnName())
				}
			}
		default:
			fmt.Fprintf(&b, `<ns1:%s>%s</ns1:%s>`, op.ReturnName(), xmlx.EscapeText(res.Str), op.ReturnName())
		}
		fmt.Fprintf(&b, `</ns1:%sResponse>`, op.Name)
	}
	b.WriteString(envelopeClose)
	return b.Bytes()
}

// BuildFault serializes a SOAP 1.1 Fault. A documented RaportariException goes in
// detail using the namespaces of the WSDL (S3).
func BuildFault(svc ServiceDef, f *Fault) []byte {
	var b bytes.Buffer
	b.WriteString(envelopeOpen())
	code := f.Code
	if code == "" {
		code = "Server"
	}
	b.WriteString(`<soapenv:Fault><faultcode>soapenv:` + code + `</faultcode>`)
	msg := f.Message
	if f.Local != "" && !strings.HasPrefix(msg, f.Local) {
		msg = f.Local + ": " + msg
	}
	b.WriteString(`<faultstring>` + xmlx.EscapeText(msg) + `</faultstring>`)
	if f.Raportari != nil {
		b.WriteString(`<detail><ns1:fault xmlns:ns1="` + svc.NS + `"><ns2:errorCode xmlns:ns2="` + NSExcept + `">` + strconv.Itoa(f.Raportari.ErrorCode) +
			`</ns2:errorCode><ns2:message xmlns:ns2="` + NSExcept + `">` + xmlx.EscapeText(f.Raportari.Message) + `</ns2:message></ns1:fault></detail>`)
	}
	b.WriteString(`</soapenv:Fault>`)
	b.WriteString(envelopeClose)
	return b.Bytes()
}

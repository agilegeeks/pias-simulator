package sipe

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/agilegeeks/pias-simulator/internal/contracts"
	"github.com/agilegeeks/pias-simulator/internal/rules"
	"github.com/agilegeeks/pias-simulator/internal/testutil"
	"github.com/agilegeeks/pias-simulator/internal/xmlx"
)

func TestNumberAndPad(t *testing.T) {
	if got := Number("0000000001"); got != 1 {
		t.Fatalf("Number(0000000001) = %d", got)
	}
	if got := Number("9999999999"); got != 9999999999 {
		t.Fatalf("Number(max) = %d", got)
	}
	for _, bad := range []string{"", "0", "0000000000", "-1", "abc", "10000000000"} {
		if got := Number(bad); got != -1 {
			t.Errorf("Number(%q) = %d, asteptat -1", bad, got)
		}
	}
	if got := Pad(42); got != "0000000042" {
		t.Fatalf("Pad(42) = %q", got)
	}
}

func samplePE(extraReq, extraRx, extraDrug string) string {
	return `<request xmlns="` + NSPE + `" providerCode="99000001" providerName="Clinica Ignorata" insuranceHouse="SIMCAS" contractNo="C001" contractType="MF" reportDate="2026-12-17" workPlace="WP"` + extraReq + `>` +
		`<prescription AppID="RX1" series="SIMAAA" no="0000000001" physicianStencilNo="SIM001" physicianContract="C001" physicianContractType="MF" physicianUIC="99000001" source="0" pacientType="ASIGURAT" prescriptionDate="2026-12-17" personCID="00000000000000000001" sex="1" birthdate="1990-01-01" citizenship="RO" merNo="SYNMER1" reportedOnline="1" issuedType="0" houseCallPrescription="false" physicianValidated="2"` + extraRx + `>` +
		`<prescriptionDrug AppID="RX1d1" pos="1" drugCode="SYNDRG01" activeSubstance="SYNSUBST" dose="1" byProtocol="false" supplyType="2" issuedType="0"` + extraDrug + `/>` +
		`</prescription></request>`
}

func TestParseRequestAndRefusals(t *testing.T) {
	root, err := xmlx.ParseBytes([]byte(samplePE("", "", "")), 32)
	if err != nil {
		t.Fatal(err)
	}
	doc, fault := ParseRequest(root)
	if fault != nil {
		t.Fatalf("cerere valida respinsa: %+v", fault)
	}
	if _, ok := doc.Req["providerName"]; ok {
		t.Error("providerName din cerere nu trebuie retinut")
	}
	if _, ok := doc.Req["workPlace"]; ok {
		t.Error("workPlace din cerere nu trebuie retinut")
	}
	if len(doc.Drugs) != 1 || doc.Drugs[0]["drugCode"] != "SYNDRG01" {
		t.Fatalf("medicamente neasteptate: %+v", doc.Drugs)
	}

	// disallowed attributes must produce explicit SIM_UNSUPPORTED_SUBTYPE
	for name, xml := range map[string]string{
		"AppKey":     samplePE(` AppKey="x"`, "", ""),
		"cardNo":     samplePE("", ` cardNo="1234567890123456"`, ""),
		"signature":  samplePE("", ` signature="QUJD"`, ""),
		"diagnostic": samplePE("", ` diagnostic="text liber"`, ""),
		"drugExtra":  samplePE("", "", ` comment="text"`),
	} {
		r, err := xmlx.ParseBytes([]byte(xml), 32)
		if err != nil {
			t.Fatalf("%s parse: %v", name, err)
		}
		if _, f := ParseRequest(r); f == nil || f.Local != "SIM_UNSUPPORTED_SUBTYPE" {
			t.Errorf("%s: asteptat SIM_UNSUPPORTED_SUBTYPE, primit %+v", name, f)
		}
	}

	// duplicate drug AppID
	dup := strings.Replace(samplePE("", "", ""), `</prescription>`, `<prescriptionDrug AppID="RX1d1" pos="2" drugCode="SYNDRG02" activeSubstance="SYNSUBST" dose="1" byProtocol="false" supplyType="2" issuedType="0"/></prescription>`, 1)
	r, err := xmlx.ParseBytes([]byte(dup), 32)
	if err != nil {
		t.Fatal(err)
	}
	if _, f := ParseRequest(r); f == nil || f.Local != "SIM_AMBIGUOUS_APPID" {
		t.Fatalf("AppID duplicat: asteptat SIM_AMBIGUOUS_APPID, primit %+v", f)
	}
}

func TestRenderedXMLValidatesAgainstSchemas(t *testing.T) {
	cdir := filepath.Join(testutil.Root(), "contracts")
	man, err := contracts.LoadManifest(filepath.Join(cdir, "manifest.lock"))
	if err != nil {
		t.Fatal(err)
	}
	reg, err := contracts.NewRegistry(cdir, man)
	if err != nil {
		t.Fatal(err)
	}
	loc, _ := time.LoadLocation("Europe/Bucharest")
	now := time.Date(2026, 12, 18, 10, 0, 0, 0, loc)
	who := Party{UIC: "99000001", Name: "Clinica SIM A", House: "SIMCAS"}

	// ePrescriptionSeries.xsd
	serXML := SeriesXML(who.UIC, who.Name, []SeriesRow{{Series: "SIMAAA", First: 1, Last: 10, ValidFrom: "2026-12-01", Generated: "2026-12-18", OrgUnit: "SIMCAS", Online: true}}, now, loc)
	serSchema, err := reg.Schema(contracts.Key{Service: "SiuiWS", Operation: "generatePrescriptionSeries", Direction: "response"})
	if err != nil {
		t.Fatal(err)
	}
	if err := serSchema.Validate(serXML); err != nil {
		t.Fatalf("SeriesXML invalid: %v\n%s", err, serXML)
	}

	// PhysicianDrugPEResponse.xsd (both accepted and with findings)
	root, _ := xmlx.ParseBytes([]byte(samplePE("", "", "")), 32)
	doc, fault := ParseRequest(root)
	if fault != nil {
		t.Fatal(fault)
	}
	peSchema, err := reg.Schema(contracts.Key{Service: "EPrescriptionWS", Operation: "processPrescribedPrescription", Direction: "response"})
	if err != nil {
		t.Fatal(err)
	}
	okXML := RenderResponse(doc, who, nil, ResponseState{RefID: 700001})
	if err := peSchema.Validate(okXML); err != nil {
		t.Fatalf("RenderResponse ok invalid: %v\n%s", err, okXML)
	}
	errXML := RenderResponse(doc, who, []rules.Finding{
		{ItemIndex: 0, Severity: "warning", LocalCode: "SIM_RX_MODE_MISMATCH", Message: "avertisment"},
		{ItemIndex: 1, Severity: "error", LocalCode: "SIM_DRUG_NOT_SYNTH", Message: "eroare"},
	}, ResponseState{})
	if err := peSchema.Validate(errXML); err != nil {
		t.Fatalf("RenderResponse findings invalid: %v\n%s", err, errXML)
	}

	// getStatusForPrescriptionsResponse.xsd
	stSchema, err := reg.Schema(contracts.Key{Service: "EPrescriptionWS", Operation: "getStatusForPrescriptions", Direction: "response"})
	if err != nil {
		t.Fatal(err)
	}
	stXML := StatusXML(Party{UIC: "99000003", Name: "Farmacia SIM", House: "SIMCAS"}, "C003", "FRM", "SIMCAS", "2026-12-01", "2026-12-31", "WP1", []StatusRow{
		{Series: "SIMAAA", No: 1, RefID: 700001, State: "prescribed", IssuedType: "0"},
		{Series: "SIMAAA", No: 2, RefID: 700002, State: "dispensed_fixture", IssuedType: "1"},
		{Series: "SIMAAA", No: 3, RefID: 700003, State: "cancelled", IssuedType: "0"},
	})
	if err := stSchema.Validate(stXML); err != nil {
		t.Fatalf("StatusXML invalid: %v\n%s", err, stXML)
	}

	// StatusCode mapping
	if f, c := StatusCode("prescribed"); !f || c != "1" {
		t.Errorf("prescribed: %v %s", f, c)
	}
	if f, c := StatusCode("dispensed_fixture"); !f || c != "3" {
		t.Errorf("dispensed_fixture: %v %s", f, c)
	}
	if f, c := StatusCode("cancelled"); f || c != "4" {
		t.Errorf("cancelled: %v %s", f, c)
	}
}

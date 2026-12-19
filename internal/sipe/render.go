package sipe

import (
	"bytes"
	"fmt"
	"strings"

	"github.com/agilegeeks/pias-simulator/internal/rules"
	"github.com/agilegeeks/pias-simulator/internal/xmlx"
)

// Party is the identity echoed in a response. It always comes from the registry, never
// from free text of the request.
type Party struct{ UIC, Name, House string }

func attrs(b *bytes.Buffer, m map[string]string, skip ...string) {
	for _, k := range sortedKeys(m) {
		drop := false
		for _, s := range skip {
			if s == k {
				drop = true
			}
		}
		if !drop {
			fmt.Fprintf(b, ` %s="%s"`, k, xmlx.EscapeAttr(m[k]))
		}
	}
}

func alert(sev string) string {
	if sev == "warning" {
		return "W"
	}
	return "E"
}

func errorsPE(b *bytes.Buffer, fs []rules.Finding) {
	if len(fs) == 0 {
		return
	}
	b.WriteString(`<errors>`)
	for _, f := range fs {
		fmt.Fprintf(b, `<error code="%s" alertLevel="%s">%s</error>`, xmlx.EscapeAttr(f.LocalCode), alert(f.Severity), xmlx.EscapeText(f.Message))
	}
	b.WriteString(`</errors>`)
}

// ResponseState describes what the response says about the stored prescription.
type ResponseState struct {
	RefID     int64 // 0 = not registered
	Cancelled bool
	Dispensed bool // dispensed_fixture: issuedType 1 (released in full)
}

// RenderResponse writes PhysicianDrugPEResponse.xsd. Finding.ItemIndex 0 is the
// prescription, i >= 1 the i-th drug (see Doc.Items).
func RenderResponse(d *Doc, who Party, fs []rules.Finding, st ResponseState) []byte {
	byItem := map[int][]rules.Finding{}
	for _, f := range fs {
		byItem[f.ItemIndex] = append(byItem[f.ItemIndex], f)
	}
	var b bytes.Buffer
	fmt.Fprintf(&b, `<response xmlns="%s" providerCode="%s" providerName="%s" insuranceHouse="%s" contractNo="%s" contractType="%s" reportDate="%s">`,
		NSPE, xmlx.EscapeAttr(who.UIC), xmlx.EscapeAttr(who.Name), xmlx.EscapeAttr(who.House), xmlx.EscapeAttr(d.Req["contractNo"]), xmlx.EscapeAttr(d.Req["contractType"]), xmlx.EscapeAttr(d.Req["reportDate"]))
	rx := map[string]string{}
	for k, v := range d.Rx {
		rx[k] = v
	}
	if st.Cancelled {
		rx["isCancelled"] = "true"
	}
	if st.Dispensed {
		rx["issuedType"] = "1"
	}
	b.WriteString(`<prescription`)
	attrs(&b, rx)
	if st.RefID > 0 {
		fmt.Fprintf(&b, ` RefID="%d"`, st.RefID)
	}
	b.WriteString(` fractionNo="0" isSigned="false">`)
	for i, m := range d.Drugs {
		b.WriteString(`<prescriptionDrug`)
		attrs(&b, m)
		if st.RefID > 0 {
			fmt.Fprintf(&b, ` RefID="%d-%s"`, st.RefID, xmlx.EscapeAttr(m["pos"]))
		}
		if fl := byItem[i+1]; len(fl) > 0 {
			b.WriteString(`>`)
			errorsPE(&b, fl)
			b.WriteString(`</prescriptionDrug>`)
		} else {
			b.WriteString(`/>`)
		}
	}
	errorsPE(&b, byItem[0])
	b.WriteString(`</prescription></response>`)
	return b.Bytes()
}

// StatusRow is one line of the pharmacy status report.
type StatusRow struct {
	Series     string
	No         int64
	RefID      int64
	State      string
	IssuedType string
}

// StatusCode maps a state to the statusCode of getStatusForPrescriptions. The mapping is
// local and provisional (D14): the sources define the four values but not their meaning.
func StatusCode(state string) (flag bool, code string) {
	switch state {
	case "prescribed":
		return true, "1"
	case "dispensed_fixture":
		return true, "3"
	case "cancelled":
		return false, "4"
	}
	return false, "2"
}

// StatusXML writes getStatusForPrescriptionsResponse.xsd.
func StatusXML(who Party, contractNo, contractType, house, from, to, workPlace string, rows []StatusRow) []byte {
	var b bytes.Buffer
	fmt.Fprintf(&b, `<report xmlns="%s" fiscalCode="%s" contractNo="%s" contractType="%s" insuranceHouse="%s" startFrom="%s" endTo="%s"`,
		NSPE, xmlx.EscapeAttr(who.UIC), xmlx.EscapeAttr(contractNo), xmlx.EscapeAttr(contractType), xmlx.EscapeAttr(house), from, to)
	if strings.TrimSpace(workPlace) != "" {
		fmt.Fprintf(&b, ` workPlace="%s"`, xmlx.EscapeAttr(workPlace))
	}
	b.WriteString(`>`)
	for _, r := range rows {
		flag, code := StatusCode(r.State)
		fmt.Fprintf(&b, `<prescriptions series="%s" no="%s" issuedType="%s" fractionNo="0" prescriptionRefID="%d" statusFlag="%t" statusCode="%s"/>`, r.Series, Pad(r.No), r.IssuedType, r.RefID, flag, code)
	}
	b.WriteString(`</report>`)
	return b.Bytes()
}

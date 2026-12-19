package contracts

import (
	"fmt"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// Entry is one row of contracts/compatibility.yaml (spec 2.1). Status values:
// unsupported, implemented, contract_tested, sandbox_observed, divergent.
type Entry struct {
	Service        string   `yaml:"service" json:"service"`
	Operation      string   `yaml:"operation" json:"operation"`
	Variant        string   `yaml:"variant" json:"variant"`
	SourcePath     string   `yaml:"source_path" json:"source_path"`
	SourceRevision string   `yaml:"source_revision" json:"source_revision"`
	Evidence       string   `yaml:"evidence" json:"evidence"`
	Status         string   `yaml:"status" json:"status"`
	Profile        string   `yaml:"profile" json:"profile"`
	Tests          []string `yaml:"tests" json:"tests"`
	Limitations    string   `yaml:"limitations" json:"limitations"`
	Gaps           []string `yaml:"gaps,omitempty" json:"gaps,omitempty"`
	Milestone      string   `yaml:"milestone,omitempty" json:"milestone,omitempty"`
}

var ValidStatus = map[string]bool{"unsupported": true, "implemented": true, "contract_tested": true, "sandbox_observed": true, "divergent": true}

type delivered struct {
	svc, op, variant, wsdl, evidence, status, limits string
	tests                                            []string
	gaps                                             []string
}

// deliveredEntries lists the MF operations and variants of M0-M3. A status is raised to
// contract_tested only when its tests are green in tests/blackbox (docs/implementation-status.md).
func deliveredEntries(tested map[string]bool) []delivered {
	st := func(id string) string {
		if tested[id] {
			return "contract_tested"
		}
		return "implemented"
	}
	return []delivered{
		{"SiuiInsuredWS", "getInsured", "pid", "wsdl/SiuiInsuredWS.wsdl", "SCHEMA+DOCUMENTED (WSDL, GetInsuredResponse.xsd, S2 2.1.2)", st("MF01"), "Subset: stari 0..3 si -1 injectat; categorii la data cererii", []string{"T05", "T06", "T04"}, []string{"D08"}},
		{"SiuiInsuredWS", "getInsuredByCID", "cid", "wsdl/SiuiInsuredWS.wsdl", "SCHEMA+DOCUMENTED (WSDL, GetInsuredResponse.xsd)", st("MF02"), "Subset ca getInsured; echivalenta semantica verificata cu MF01", []string{"T05", "T06", "T04"}, []string{"D08"}},
		{"SiuiWS", "getCatalogues", "MF/zip", "wsdl/SiuiWS.wsdl", "SCHEMA (NomenclaturesMF.xsd)", st("MF03"), "Doar partnerCategory=MF; D02 pe local-v1", []string{"T07", "T24"}, []string{"D02"}},
		{"SiuiWS", "getProviderInfo", "MF/zip", "wsdl/SiuiWS.wsdl", "SCHEMA (PersonalizedFileMF.xsd)", st("MF04"), "Lista = inscrieri active la stop; fara exhaustivitate garantata (D06)", []string{"T08", "T09"}, []string{"D06"}},
		{"SiuiWS", "getProviderInfoForPhysician", "MF/zip", "wsdl/SiuiWS.wsdl", "SCHEMA (PersonalizedFileMF.xsd)", st("MF05"), "Filtrare pe parafa titularului; lista goala distincta de refuz", []string{"T08", "T09"}, []string{"D06"}},
		{"SiuiValidateWS", "validateEnlisted", "RQ_MF_ENLISTED", "wsdl/SiuiValidateWS.wsdl", "SCHEMA (PrimaryCareEnlisted*.xsd)", st("MF06"), "Numai enlisted/operations; celelalte subtipuri refuzate explicit", []string{"T12", "T24"}, []string{"D05", "D07"}},
		{"SiuiValidateWS", "validateReport", "RQ_MF_ENLISTED", "wsdl/SiuiValidateWS.wsdl", "SCHEMA (PrimaryCareEnlisted*.xsd)", st("MF07-ENL"), "Aceeasi cale semantica ca validateEnlisted", []string{"T12"}, []string{"D05", "D07"}},
		{"SiuiValidateWS", "validateReport", "RQ_MF_SERVICES", "wsdl/SiuiValidateWS.wsdl", "SCHEMA (PrimaryCareServices*.xsd)", st("MF07-SRV"), "Numai service general; immunization/pregnancy refuzate explicit", []string{"T11", "T24"}, []string{"D05", "D07"}},
		{"SiuiWS", "sendReport", "MF/CMS+ZIP+Base64", "wsdl/SiuiWS.wsdl", "SCHEMA+DOCUMENTED (ImportPhysicianReport.xsd, S1 cap. 5.5)", st("MF08"), "Un membru .xml cu CMS atasat (D04); cod int local 1/0 (D01)", []string{"T13", "T14", "T15", "T16", "T17", "T20"}, []string{"D01", "D04"}},
		{"SiuiWS", "getReportFeedback", "MF/zip", "wsdl/SiuiWS.wsdl", "SCHEMA (FeedbackPhysicianReport.xsd)", st("MF09"), "D02 pentru necunoscut/in lucru; state boolean (D05)", []string{"T10", "T14", "T17"}, []string{"D02", "D05"}},
		// M5: distinct profiles. REC (getCatalogues) and RECA (the rest) are different codes.
		{"SiuiWS", "getCatalogues", "CLIN/zip", "wsdl/SiuiWS.wsdl", "SCHEMA (NomenclatoareClinic.xsd, anexa 007)", st("CLIN03"), "Subset: specialitati, grupuri, servicii, pachete; nomenclator sintetic", []string{"T27"}, []string{"D02"}},
		{"SiuiWS", "getCatalogues", "REC/zip", "wsdl/SiuiWS.wsdl", "SCHEMA (NomenclatoareRecuperare.xsd, anexa 011)", st("RECA03"), "partnerCategory=REC (nu RECA); subset: servicii cu tarif sintetic si specialitati", []string{"T27"}, []string{"D02", "D10"}},
		{"SiuiWS", "getProviderInfo", "CLIN/zip", "wsdl/SiuiWS.wsdl", "SCHEMA (PersonalizedFileClinic.xsd)", st("CLIN04"), "Contracte CLIN, medici si specialitati; fara lista de inscrisi; acces doar cu contract CLIN", []string{"T27"}, []string{"D06"}},
		{"SiuiWS", "getProviderInfo", "RECA/zip", "wsdl/SiuiWS.wsdl", "SCHEMA (PersonalizedFileRecoveryAmb.xsd)", st("RECA04"), "partnerCategory=RECA (nu REC); contracte RECA, medici, servicii contractate cu tarif", []string{"T27"}, []string{"D06", "D10"}},
		{"SiuiValidateWS", "validateReport", "RQ_CLIN_SRV", "wsdl/SiuiValidateWS.wsdl", "SCHEMA (ClinicSpecialityServicesValidate*.xsd)", st("CLIN07"), "Numai clinicService; foreignPerson, card, semnatura si trimiteri refuzate explicit", []string{"T27"}, []string{"D05", "D07"}},
		{"SiuiValidateWS", "validateReport", "RQ_RECA_SRV", "wsdl/SiuiValidateWS.wsdl", "SCHEMA (RecoveryAmbulatoryServicesValidate*.xsd)", st("RECA07"), "Numai recoveryAmbService/services/service/dailyCure (personType=ASIGURAT); details refuzat explicit", []string{"T27"}, []string{"D05", "D07", "D10"}},
		{"SiuiWS", "sendReport", "CLIN/CMS+ZIP+Base64", "wsdl/SiuiWS.wsdl", "SCHEMA (ImportClinicReport.xsd, anexa 007)", st("CLIN08"), "Numai clinicServices; AppID numeric (D09); prefix CLIN_{UIC}_{data}_{HHMM}.xml", []string{"T27"}, []string{"D01", "D04", "D09"}},
		{"SiuiWS", "sendReport", "RECA/CMS+ZIP+Base64", "wsdl/SiuiWS.wsdl", "SCHEMA (ImportRecoveryAmbReport.xsd, anexa 011)", st("RECA08"), "Numai recoveryAmbServices; reteta, nota medicala si boli cronice refuzate explicit; prefix RECA_", []string{"T27"}, []string{"D01", "D04", "D10"}},
		{"SiuiWS", "getReportFeedback", "CLIN/zip", "wsdl/SiuiWS.wsdl", "SCHEMA (Feedback_Clinic.xsd)", st("CLIN09"), "Feedback_Clinic.xsd: errors obligatoriu, AppID zecimal (D09)", []string{"T27"}, []string{"D02", "D09"}},
		{"SiuiWS", "getReportFeedback", "RECA/zip", "wsdl/SiuiWS.wsdl", "SCHEMA (Feedback_RECA_RECS.xsd)", st("RECA09"), "state este sir de caractere in schema (true/false); dailyCure fara AppID, corelat dupa ordine", []string{"T27"}, []string{"D02", "D10"}},
		// M6: SIPE. Local state machine allocated/prescribed/cancelled; no real drugs, no pharmacy-usable document.
		{"SiuiWS", "generatePrescriptionSeries", "RX/series-zip", "wsdl/SiuiWS.wsdl", "SCHEMA+DOCUMENTED (ePrescriptionSeries.xsd, S1 cap. 5.21.1)", st("RX01"), "Alocare tranzactionala de intervale disjuncte pe furnizor/categorie/subunitate/mod; categoria MF; ZIP cu un singur XML (D12)", []string{"T28"}, []string{"D12"}},
		{"SiuiWS", "getPrescriptionSeriesInfo", "RX/series-zip", "wsdl/SiuiWS.wsdl", "SCHEMA+DOCUMENTED (ePrescriptionSeries.xsd, S1 cap. 5.21.2)", st("RX02"), "Citire fara alocare; aceeasi forma ca la generare (D12)", []string{"T28"}, []string{"D12"}},
		{"SiuiValidateWS", "validatePrescription", "RX/MF", "wsdl/SiuiValidateWS.wsdl", "SCHEMA (PhysicianPrescriptionsValidate*.xsd, S1 cap. 5.12.1)", st("RX03"), "Validare fara tranzitie definitiva; reportType MF; medicamente numai cu cod sintetic", []string{"T28"}, []string{"D05", "D13"}},
		{"EPrescriptionWS", "processPrescribedPrescription", "RX/xml", "wsdl/EPrescriptionWS.wsdl", "SCHEMA (PhysicianDrugPERequest/Response.xsd, S1 cap. 5.18.1)", st("RX04"), "XML simplu (fara CMS/ZIP, D12); allocated→prescribed o singura data; atribute in afara listei permise refuzate explicit", []string{"T28"}, []string{"D12", "D13"}},
		{"EPrescriptionWS", "getPrescribedPrescription", "RX/xml", "wsdl/EPrescriptionWS.wsdl", "SCHEMA (PhysicianDrugPEResponse.xsd, S1 cap. 5.20.1)", st("RX05"), "Numai farmacia sintetica careia reteta i-a fost partajata explicit; serie, numar, emitent si data verificate", []string{"T28"}, []string{"D13"}},
		{"EPrescriptionWS", "cancelPrescribedPrescription", "RX/int", "wsdl/EPrescriptionWS.wsdl", "DOCUMENTED (S1 cap. 5.19.1: intreg 1 la succes)", st("RX06"), "Numai emitentul, numai din starea prescribed; repetarea si dispensed_fixture sunt refuzate cu cod local", []string{"T28"}, []string{"D13"}},
		{"EPrescriptionWS", "getStatusForPrescriptions", "RX/xml", "wsdl/EPrescriptionWS.wsdl", "SCHEMA (getStatusForPrescriptionsResponse.xsd; PDF: ImportPrescriptionStatusResponse.xsd)", st("RX07"), "Numai rolul de farmacie; prescriptii partajate; statusCode local; lista goala = Fault (schema cere minim o prescriptie)", []string{"T28"}, []string{"D14"}},
	}
}

// BuildMatrix produces the full matrix: delivered variants + every other WSDL operation
// marked unsupported (never answered with a fake success).
func BuildMatrix(w *WSDL, revision string, tested map[string]bool) []Entry {
	var out []Entry
	have := map[string]bool{}
	for _, d := range deliveredEntries(tested) {
		have[d.svc+"/"+d.op] = true
		prof := "local-v1,schema-strict"
		ms := "M0-M3"
		if strings.Contains(d.variant, "CLIN") || strings.Contains(d.variant, "REC") {
			ms = "M5"
		}
		if strings.HasPrefix(d.variant, "RX/") {
			ms = "M6"
		}
		out = append(out, Entry{Service: d.svc, Operation: d.op, Variant: d.variant, SourcePath: d.wsdl, SourceRevision: revision, Evidence: d.evidence,
			Status: d.status, Profile: prof, Tests: d.tests, Limitations: d.limits, Gaps: d.gaps, Milestone: ms})
	}
	for _, s := range Services {
		ops := append([]string(nil), w.Ops[s]...)
		sort.Strings(ops)
		for _, op := range ops {
			if have[s+"/"+op] {
				continue
			}
			ms := "outside v1" // the M6 targets are delivered entries above; the other WSDL operations stay unsupported
			out = append(out, Entry{Service: s, Operation: op, Variant: "*", SourcePath: "wsdl/" + s + ".wsdl", SourceRevision: revision,
				Evidence: "SCHEMA (existenta in WSDL)", Status: "unsupported", Profile: "local-v1,schema-strict", Tests: []string{"T24"},
				Limitations: "Raspunde Fault Client SIM_UNSUPPORTED_OPERATION", Milestone: ms})
		}
	}
	return out
}

func MarshalMatrix(es []Entry) ([]byte, error) {
	b, err := yaml.Marshal(map[string]any{"entries": es})
	if err != nil {
		return nil, err
	}
	return append([]byte("# Generated by `pias-sim contracts matrix`; edit tools in internal/contracts/compat.go.\n"), b...), nil
}

func ParseMatrix(b []byte) ([]Entry, error) {
	var doc struct {
		Entries []Entry `yaml:"entries"`
	}
	if err := yaml.Unmarshal(b, &doc); err != nil {
		return nil, err
	}
	for _, e := range doc.Entries {
		if !ValidStatus[e.Status] {
			return nil, fmt.Errorf("status invalid %q la %s.%s", e.Status, e.Service, e.Operation)
		}
	}
	return doc.Entries, nil
}

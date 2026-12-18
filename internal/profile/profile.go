// Package profile describes the document profiles of the simulator (spec 14.1): each
// report type has its own routing, schemas, serializer and rule scope. MF is the baseline;
// CLIN (annex 007) and RECA (annex 011) are distinct profiles, never aliases of MF.
// REC and RECA are deliberately different codes: getCatalogues uses REC, while
// getProviderInfo, reportType and the file prefix use RECA.
package profile

import "strings"

type Profile struct {
	Code string // internal profile code, equal to the reportType and file prefix
	// Partner categories used by the two operations that take one.
	CataloguePartner string // getCatalogues.partnerCategory
	ProviderPartner  string // getProviderInfo.partnerCategory
	ContractCategory string // contracts.category and PersonalizedFile categoryCode
	CatalogueStore   string // catalogue_versions.category
	RequestType      string // validateReport.requestType for services
	// Schema file names (relative to xsd/), for operator-facing messages.
	ImportSchema, FeedbackSchema, NomenclatureSchema, PersonalizedSchema string
	ValidateRequestSchema, ValidateResponseSchema                        string
	// Member names of the ZIP archives.
	NomenclatureMember, PersonalizedMember string
	// RuleScope is the prefix of the rule scopes (PREVALIDATION / PERIODIC).
	RuleScope string
	// PackRequired tells whether the service references a medical package.
	PackRequired bool
}

var (
	MF = &Profile{Code: "MF", CataloguePartner: "MF", ProviderPartner: "MF", ContractCategory: "MF", CatalogueStore: "MF",
		RequestType: "RQ_MF_SERVICES", ImportSchema: "ImportPhysicianReport.xsd", FeedbackSchema: "FeedbackPhysicianReport.xsd",
		NomenclatureSchema: "NomenclaturesMF.xsd", PersonalizedSchema: "PersonalizedFileMF.xsd",
		ValidateRequestSchema: "PrimaryCareServicesValidateRequest.xsd", ValidateResponseSchema: "PrimaryCareServicesValidateResponse.xsd",
		NomenclatureMember: "NomenclaturesMF", PersonalizedMember: "PersonalizedFileMF", RuleScope: "MF", PackRequired: true}
	CLIN = &Profile{Code: "CLIN", CataloguePartner: "CLIN", ProviderPartner: "CLIN", ContractCategory: "CLIN", CatalogueStore: "CLIN",
		RequestType: "RQ_CLIN_SRV", ImportSchema: "ImportClinicReport.xsd", FeedbackSchema: "Feedback_Clinic.xsd",
		NomenclatureSchema: "NomenclatoareClinic.xsd", PersonalizedSchema: "PersonalizedFileClinic.xsd",
		ValidateRequestSchema: "ClinicSpecialityServicesValidateRequest.xsd", ValidateResponseSchema: "ClinicSpecialityServicesValidateResponse.xsd",
		NomenclatureMember: "NomenclatoareClinic", PersonalizedMember: "PersonalizedFileClinic", RuleScope: "CLIN", PackRequired: true}
	RECA = &Profile{Code: "RECA", CataloguePartner: "REC", ProviderPartner: "RECA", ContractCategory: "RECA", CatalogueStore: "REC",
		RequestType: "RQ_RECA_SRV", ImportSchema: "ImportRecoveryAmbReport.xsd", FeedbackSchema: "Feedback_RECA_RECS.xsd",
		NomenclatureSchema: "NomenclatoareRecuperare.xsd", PersonalizedSchema: "PersonalizedFileRecoveryAmb.xsd",
		ValidateRequestSchema: "RecoveryAmbulatoryServicesValidateRequest.xsd", ValidateResponseSchema: "RecoveryAmbulatoryServicesValidateResponse.xsd",
		NomenclatureMember: "NomenclatoareRecuperare", PersonalizedMember: "PersonalizedFileRecoveryAmb", RuleScope: "RECA", PackRequired: false}
)

var all = []*Profile{MF, CLIN, RECA}

func All() []*Profile { return all }

// ByReportType resolves reportType (and the file-name prefix). The match is exact.
func ByReportType(t string) *Profile {
	for _, p := range all {
		if p.Code == t {
			return p
		}
	}
	return nil
}

// ByCataloguePartner resolves getCatalogues.partnerCategory (MF, CLIN, REC).
func ByCataloguePartner(t string) *Profile {
	for _, p := range all {
		if p.CataloguePartner == t {
			return p
		}
	}
	return nil
}

// ByProviderPartner resolves getProviderInfo.partnerCategory (MF, CLIN, RECA).
func ByProviderPartner(t string) *Profile {
	for _, p := range all {
		if p.ProviderPartner == t {
			return p
		}
	}
	return nil
}

// ByCatalogueStore resolves a catalogue_versions.category.
func ByCatalogueStore(t string) *Profile {
	for _, p := range all {
		if p.CatalogueStore == t {
			return p
		}
	}
	return nil
}

// ByRequestType resolves a services request type (RQ_MF_SERVICES, RQ_CLIN_SRV, RQ_RECA_SRV).
func ByRequestType(t string) *Profile {
	for _, p := range all {
		if p.RequestType == t {
			return p
		}
	}
	return nil
}

// Scope returns the rule scope for a phase (PREVALIDATION | PERIODIC | INGEST).
func (p *Profile) Scope(phase string) string { return p.RuleScope + "_" + phase }

// Hint explains the REC/RECA distinction when the wrong code is used (never aliases them).
func Hint(op, got string) string {
	switch {
	case op == "getCatalogues" && got == "RECA":
		return "pentru nomenclator recuperarea ambulatorie se cere partnerCategory=REC (RECA este categoria din getProviderInfo)"
	case op == "getProviderInfo" && got == "REC":
		return "pentru personalizare recuperarea ambulatorie se cere partnerCategory=RECA (REC este categoria din getCatalogues)"
	}
	return "categorie nesuportata (MF, CLIN, REC pentru getCatalogues; MF, CLIN, RECA pentru getProviderInfo)"
}

// ParseDate returns the civil date prefix (YYYY-MM-DD) of a date or dateTime literal.
func CivilPrefix(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 10 {
		return s[:10]
	}
	return s
}

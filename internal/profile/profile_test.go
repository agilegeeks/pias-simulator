package profile

import "testing"

func TestRECDistinctFromRECA(t *testing.T) {
	if ByCataloguePartner("REC") != RECA || ByCataloguePartner("RECA") != nil {
		t.Error("getCatalogues: REC este recuperarea ambulatorie, RECA nu este acceptat")
	}
	if ByProviderPartner("RECA") != RECA || ByProviderPartner("REC") != nil {
		t.Error("getProviderInfo: RECA este recuperarea ambulatorie, REC nu este acceptat")
	}
	if ByReportType("RECA") != RECA || ByReportType("REC") != nil || ByReportType("RECS") != nil {
		t.Error("reportType: doar RECA")
	}
	if Hint("getCatalogues", "RECA") == Hint("getProviderInfo", "REC") {
		t.Error("indiciile pentru REC/RECA trebuie sa difere")
	}
}

func TestRequestTypesBelongToOneProfile(t *testing.T) {
	for _, c := range []struct {
		rt string
		p  *Profile
	}{{"RQ_MF_SERVICES", MF}, {"RQ_CLIN_SRV", CLIN}, {"RQ_RECA_SRV", RECA}} {
		if ByRequestType(c.rt) != c.p {
			t.Errorf("%s -> %v", c.rt, ByRequestType(c.rt))
		}
	}
	if ByRequestType("RQ_CLIN_SERVICES") != nil {
		t.Error("tip de cerere inventat")
	}
}

func TestScopesAndSchemasAreDistinct(t *testing.T) {
	seen := map[string]string{}
	for _, p := range All() {
		for _, f := range []string{p.ImportSchema, p.FeedbackSchema, p.NomenclatureSchema, p.PersonalizedSchema, p.ValidateRequestSchema, p.ValidateResponseSchema} {
			if prev, ok := seen[f]; ok {
				t.Errorf("%s este folosit de %s si %s", f, prev, p.Code)
			}
			seen[f] = p.Code
		}
		if p.Scope("PERIODIC") != p.Code+"_PERIODIC" {
			t.Errorf("scope %s", p.Scope("PERIODIC"))
		}
	}
}

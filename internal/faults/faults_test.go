package faults

import "testing"

func TestRuleValidation(t *testing.T) {
	one := 1
	good := Rule{ID: "ok-1", Phase: PhaseBeforeDispatch, Effect: Effect{Type: "http_503", Status: 503}, MaxHits: &one, Enabled: true}
	if err := good.Validate(); err != nil {
		t.Fatal(err)
	}
	bad := []Rule{
		{ID: "BAD ID", Phase: PhaseBeforeDispatch, Effect: Effect{Type: "http_503"}},
		{ID: "x", Phase: "inexistenta", Effect: Effect{Type: "http_503"}},
		{ID: "x", Phase: PhaseBeforeCommit, Effect: Effect{Type: "http_503"}}, // efect nepermis in faza
		{ID: "x", Phase: PhaseWorker, Effect: Effect{Type: "defer"}},          // defer cere seconds
		{ID: "x", Phase: PhaseBeforeDispatch, Effect: Effect{Type: "http_503", Status: 200}},
		{ID: "x", Phase: PhaseBeforeDispatch, Effect: Effect{Type: "latency", LatencyMs: -5}},
	}
	zero := 0
	bad = append(bad, Rule{ID: "x", Phase: PhaseBeforeDispatch, Effect: Effect{Type: "http_503"}, MaxHits: &zero})
	for i, r := range bad {
		if err := r.Validate(); err == nil {
			t.Errorf("regula %d acceptata: %+v", i, r)
		}
	}
}

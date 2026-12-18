package admin

import (
	"net/http"

	"github.com/agilegeeks/pias-simulator/internal/card"
)

func cardErr(e *card.Error) *apiErr {
	if e == nil {
		return nil
	}
	return &apiErr{Status: e.Status, Code: e.Code, Message: e.Message, Details: e.Details}
}

func (a *Admin) cardSvc() (*card.Service, *apiErr) {
	if a.Card == nil {
		return nil, bad(503, "SIM_CARD_DISABLED", "Motorul de card nu este configurat")
	}
	return a.Card, nil
}

func (a *Admin) readersList(r *http.Request, _ string) (int, any, *apiErr) {
	cs, e := a.cardSvc()
	if e != nil {
		return 0, nil, e
	}
	gen, err := a.St.ActiveGeneration(r.Context())
	if err != nil {
		return 0, nil, bad(503, "SIM_NO_ACTIVE_GENERATION", "Nu exista un set de date activ")
	}
	rs, ce := cs.Readers(r.Context(), gen.ID)
	if ce != nil {
		return 0, nil, cardErr(ce)
	}
	cards, ce := cs.Cards(r.Context(), gen.ID)
	if ce != nil {
		return 0, nil, cardErr(ce)
	}
	return 200, map[string]any{"items": rs, "cards": cards, "event_types": card.EventTypes(), "agent_url": a.Cfg.CardURL,
		"allowed_origins": a.Cfg.CardAllowedOrigins, "next_cursor": nil}, nil
}

func (a *Admin) readerGet(r *http.Request, _ string) (int, any, *apiErr) {
	cs, e := a.cardSvc()
	if e != nil {
		return 0, nil, e
	}
	gen, err := a.St.ActiveGeneration(r.Context())
	if err != nil {
		return 0, nil, bad(503, "SIM_NO_ACTIVE_GENERATION", "Nu exista un set de date activ")
	}
	v, ce := cs.Reader(r.Context(), gen.ID, r.PathValue("id"))
	if ce != nil {
		return 0, nil, cardErr(ce)
	}
	l, ce := cs.LocalServices(r.Context(), gen.ID, v.ID)
	if ce != nil {
		return 0, nil, cardErr(ce)
	}
	return 200, map[string]any{"reader": v, "local_services": l}, nil
}

func (a *Admin) readerEvent(r *http.Request, trace string) (int, any, *apiErr) {
	cs, e := a.cardSvc()
	if e != nil {
		return 0, nil, e
	}
	var ev card.Event
	if e := decodeBody(r, &ev); e != nil {
		return 0, nil, e
	}
	gen, err := a.St.ActiveGeneration(r.Context())
	if err != nil {
		return 0, nil, bad(503, "SIM_NO_ACTIVE_GENERATION", "Nu exista un set de date activ")
	}
	v, ce := cs.ApplyEvent(r.Context(), gen.ID, r.PathValue("id"), ev, "operator", trace)
	if ce != nil {
		return 0, nil, cardErr(ce)
	}
	return 200, map[string]any{"reader": v, "event": ev.Type}, nil
}

func (a *Admin) pairingsList(r *http.Request, _ string) (int, any, *apiErr) {
	cs, e := a.cardSvc()
	if e != nil {
		return 0, nil, e
	}
	gen, _ := a.St.ActiveGeneration(r.Context())
	items, ce := cs.Pairings(r.Context(), gen.ID)
	if ce != nil {
		return 0, nil, cardErr(ce)
	}
	return 200, map[string]any{"items": items, "allowed_origins": a.Cfg.CardAllowedOrigins, "next_cursor": nil}, nil
}

func (a *Admin) pairingCreate(r *http.Request, trace string) (int, any, *apiErr) {
	cs, e := a.cardSvc()
	if e != nil {
		return 0, nil, e
	}
	var rq struct {
		Origin string `json:"origin"`
	}
	if e := decodeBody(r, &rq); e != nil {
		return 0, nil, e
	}
	gen, _ := a.St.ActiveGeneration(r.Context())
	p, ce := cs.CreatePairing(r.Context(), gen.ID, rq.Origin)
	if ce != nil {
		return 0, nil, cardErr(ce)
	}
	return 201, p, nil
}

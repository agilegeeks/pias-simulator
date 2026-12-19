package admin

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/agilegeeks/pias-simulator/internal/sipe"
)

// prescriptionsList is paginated by offset over (series, no); the cursor carries the offset.
func (a *Admin) prescriptionsList(r *http.Request, _ string) (int, any, *apiErr) {
	p, e := pageOf(r)
	if e != nil {
		return 0, nil, e
	}
	gen, _ := a.St.ActiveGeneration(r.Context())
	q := r.URL.Query()
	conds := []string{"generation_id=$1"}
	args := []any{gen.ID}
	add := func(col string, v string) {
		args = append(args, v)
		conds = append(conds, fmt.Sprintf("%s=$%d", col, len(args)))
	}
	if v := q.Get("state"); v != "" {
		add("state", v)
	}
	if v := q.Get("provider"); v != "" {
		add("provider_id", v)
	}
	if v := q.Get("series"); v != "" {
		add("series", strings.ToUpper(v))
	}
	args = append(args, p.limit+1, p.after)
	sql := fmt.Sprintf(`SELECT id, provider_id, series, no, state, ref_id, prescription_date, created_sim, updated_sim, version
		FROM prescriptions WHERE %s ORDER BY series, no LIMIT $%d OFFSET $%d`, strings.Join(conds, " AND "), len(args)-1, len(args))
	rows, err := a.St.Pool.Query(r.Context(), sql, args...)
	if err != nil {
		return 0, nil, bad(500, "SIM_INTERNAL", "Eroare interna")
	}
	defer rows.Close()
	items := []any{}
	n := 0
	for rows.Next() {
		var id uuid.UUID
		var prov, series, state string
		var no, ref int64
		var date, created, updated time.Time
		var ver int
		if err := rows.Scan(&id, &prov, &series, &no, &state, &ref, &date, &created, &updated, &ver); err != nil {
			return 0, nil, bad(500, "SIM_INTERNAL", "Eroare interna")
		}
		n++
		if n > p.limit {
			break
		}
		items = append(items, map[string]any{"id": id, "provider": prov, "series": series, "no": sipe.Pad(no), "state": state, "ref_id": ref,
			"prescription_date": date.Format("2006-01-02"), "created_sim": created.In(a.Cfg.Location).Format(time.RFC3339),
			"updated_sim": updated.In(a.Cfg.Location).Format(time.RFC3339), "version": ver})
	}
	var next any
	if n > p.limit {
		next = nextCursor(p.after + int64(p.limit))
	}
	return 200, map[string]any{"items": items, "next_cursor": next}, nil
}

func (a *Admin) prescriptionGet(r *http.Request, _ string) (int, any, *apiErr) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		return 0, nil, bad(404, "SIM_NOT_FOUND", "Reteta necunoscuta")
	}
	gen, _ := a.St.ActiveGeneration(r.Context())
	var prov, series, state, stencil, contractNo string
	var cancel *string
	var no, ref int64
	var date, created, updated time.Time
	var ver int
	var docJSON []byte
	err = a.St.Pool.QueryRow(r.Context(), `SELECT provider_id, series, no, state, stencil, contract_no, prescription_date, ref_id, doc, cancel_reason, version, created_sim, updated_sim
		FROM prescriptions WHERE id=$1 AND generation_id=$2`, id, gen.ID).
		Scan(&prov, &series, &no, &state, &stencil, &contractNo, &date, &ref, &docJSON, &cancel, &ver, &created, &updated)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil, bad(404, "SIM_NOT_FOUND", "Reteta necunoscuta")
	}
	if err != nil {
		return 0, nil, bad(500, "SIM_INTERNAL", "Eroare interna")
	}
	var doc any
	_ = json.Unmarshal(docJSON, &doc)
	events := []any{}
	rows, _ := a.St.Pool.Query(r.Context(), `SELECT kind, COALESCE(from_state,''), COALESCE(to_state,''), actor, COALESCE(reason,''), COALESCE(trace_id,''), at_sim
		FROM rx_events WHERE generation_id=$1 AND series=$2 AND no=$3 ORDER BY id`, gen.ID, series, no)
	for rows != nil && rows.Next() {
		var kind, from, to, actor, reason, trace string
		var at time.Time
		if rows.Scan(&kind, &from, &to, &actor, &reason, &trace, &at) == nil {
			events = append(events, map[string]any{"kind": kind, "from": from, "to": to, "actor": actor, "reason": reason, "trace_id": trace, "at_sim": at.In(a.Cfg.Location).Format(time.RFC3339)})
		}
	}
	if rows != nil {
		rows.Close()
	}
	shares := []any{}
	rows, _ = a.St.Pool.Query(r.Context(), `SELECT pharmacy_provider_id FROM rx_shares WHERE generation_id=$1 AND prescription_id=$2 ORDER BY 1`, gen.ID, id)
	for rows != nil && rows.Next() {
		var ph string
		if rows.Scan(&ph) == nil {
			shares = append(shares, ph)
		}
	}
	if rows != nil {
		rows.Close()
	}
	out := map[string]any{"id": id, "provider": prov, "series": series, "no": sipe.Pad(no), "state": state, "stencil": stencil, "contract_no": contractNo,
		"prescription_date": date.Format("2006-01-02"), "ref_id": ref, "document": doc, "history": events, "shared_with": shares, "version": ver,
		"created_sim": created.In(a.Cfg.Location).Format(time.RFC3339), "updated_sim": updated.In(a.Cfg.Location).Format(time.RFC3339), "synthetic": true}
	if cancel != nil {
		out["cancel_reason"] = *cancel
	}
	return 200, out, nil
}

func (a *Admin) rxSeriesList(r *http.Request, _ string) (int, any, *apiErr) {
	gen, _ := a.St.ActiveGeneration(r.Context())
	rows, err := a.St.Pool.Query(r.Context(), `SELECT id, provider_id, category_code, org_unit_code, sub_unit_code, is_online, series, first_no, last_no, valid_from::text
		FROM rx_series WHERE generation_id=$1 AND ($2='' OR provider_id=$2) ORDER BY id`, gen.ID, r.URL.Query().Get("provider"))
	if err != nil {
		return 0, nil, bad(500, "SIM_INTERNAL", "Eroare interna")
	}
	defer rows.Close()
	items := []any{}
	for rows.Next() {
		var id, first, last int64
		var prov, cat, org, sub, series, from string
		var online bool
		if err := rows.Scan(&id, &prov, &cat, &org, &sub, &online, &series, &first, &last, &from); err != nil {
			return 0, nil, bad(500, "SIM_INTERNAL", "Eroare interna")
		}
		items = append(items, map[string]any{"id": id, "provider": prov, "category": cat, "org_unit": org, "sub_unit": sub, "online": online,
			"series": series, "first_no": sipe.Pad(first), "last_no": sipe.Pad(last), "valid_from": from})
	}
	return 200, map[string]any{"items": items, "next_cursor": nil}, nil
}

type shareReq struct {
	Pharmacy string `json:"pharmacy"`
}

func (a *Admin) prescriptionShare(r *http.Request, _ string) (int, any, *apiErr) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		return 0, nil, bad(404, "SIM_NOT_FOUND", "Reteta necunoscuta")
	}
	var rq shareReq
	if e := decodeBody(r, &rq); e != nil {
		return 0, nil, e
	}
	gen, _ := a.St.ActiveGeneration(r.Context())
	sim, _ := a.St.SimNow(r.Context(), gen.ID)
	switch err := sipe.Share(r.Context(), a.St.Pool, gen.ID, id, rq.Pharmacy, sim); {
	case errors.Is(err, sipe.ErrNoPrescription):
		return 0, nil, bad(404, "SIM_NOT_FOUND", "Reteta necunoscuta")
	case errors.Is(err, sipe.ErrNotPharmacy):
		return 0, nil, bad(422, "SIM_NOT_PHARMACY", err.Error())
	case err != nil:
		return 0, nil, bad(500, "SIM_INTERNAL", "Eroare interna")
	}
	return 200, map[string]any{"prescription": id, "shared_with": rq.Pharmacy}, nil
}

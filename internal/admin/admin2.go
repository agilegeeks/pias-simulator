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

	"github.com/agilegeeks/pias-simulator/internal/faults"
	"github.com/agilegeeks/pias-simulator/internal/store"
)

func (a *Admin) cataloguesList(r *http.Request, _ string) (int, any, *apiErr) {
	gen, _ := a.St.ActiveGeneration(r.Context())
	rows, err := a.St.Pool.Query(r.Context(), `SELECT id, category, issue_date, published_at FROM catalogue_versions WHERE generation_id=$1 ORDER BY issue_date, id`, gen.ID)
	if err != nil {
		return 0, nil, bad(500, "SIM_INTERNAL", "Eroare interna")
	}
	defer rows.Close()
	items := []any{}
	for rows.Next() {
		var id int
		var cat string
		var issue time.Time
		var pub *time.Time
		if err := rows.Scan(&id, &cat, &issue, &pub); err != nil {
			return 0, nil, bad(500, "SIM_INTERNAL", "Eroare interna")
		}
		m := map[string]any{"version_id": id, "category": cat, "issue_date": issue.In(a.Cfg.Location).Format(time.RFC3339), "published": pub != nil}
		if pub != nil {
			m["published_at"] = pub.In(a.Cfg.Location).Format(time.RFC3339)
		}
		items = append(items, m)
	}
	return 200, map[string]any{"items": items, "next_cursor": nil}, nil
}

func (a *Admin) cataloguePublish(r *http.Request, trace string) (int, any, *apiErr) {
	var rq struct {
		VersionID int `json:"version_id"`
	}
	if e := decodeBody(r, &rq); e != nil {
		return 0, nil, e
	}
	gen, _ := a.St.ActiveGeneration(r.Context())
	var pubAt time.Time
	err := a.St.WithTx(r.Context(), func(tx pgx.Tx) error {
		if err := store.RequireActive(r.Context(), tx, gen.ID); err != nil {
			return err
		}
		var published *time.Time
		err := tx.QueryRow(r.Context(), `SELECT published_at FROM catalogue_versions WHERE generation_id=$1 AND id=$2 FOR UPDATE`, gen.ID, rq.VersionID).Scan(&published)
		if errors.Is(err, pgx.ErrNoRows) {
			return errNotFound
		}
		if err != nil {
			return err
		}
		if published != nil {
			return errConflict
		}
		sim, err := store.SimNow(r.Context(), tx, gen.ID)
		if err != nil {
			return err
		}
		pubAt = sim
		if _, err := tx.Exec(r.Context(), `UPDATE catalogue_versions SET published_at=$3 WHERE generation_id=$1 AND id=$2`, gen.ID, rq.VersionID, sim); err != nil {
			return err
		}
		return store.Audit(r.Context(), tx, gen.ID, trace, "operator", "catalogue.publish", map[string]any{"version_id": rq.VersionID}, &sim)
	})
	switch {
	case errors.Is(err, errNotFound):
		return 0, nil, bad(422, "SIM_UNKNOWN_EDITION", "Editia nu este instalata")
	case errors.Is(err, errConflict):
		return 0, nil, bad(409, "SIM_ALREADY_PUBLISHED", "Editia este deja publicata")
	case err != nil:
		return 0, nil, bad(500, "SIM_INTERNAL", "Eroare interna")
	}
	return 200, map[string]any{"version_id": rq.VersionID, "published_at": pubAt.In(a.Cfg.Location).Format(time.RFC3339)}, nil
}

var errConflict = errors.New("conflict")

// ---------------------------------------------------------------------- reports

func (a *Admin) reportsList(r *http.Request, _ string) (int, any, *apiErr) {
	p, e := pageOf(r)
	if e != nil {
		return 0, nil, e
	}
	gen, _ := a.St.ActiveGeneration(r.Context())
	q := r.URL.Query()
	conds := []string{"r.generation_id=$1"}
	args := []any{gen.ID}
	add := func(cond string, v any) {
		args = append(args, v)
		conds = append(conds, fmt.Sprintf(cond, len(args)))
	}
	if v := q.Get("state"); v != "" {
		add("j.status=$%d", v)
	}
	if v := q.Get("result"); v != "" {
		add("r.result=$%d", v)
	}
	if v := q.Get("file_name"); v != "" {
		add("r.file_name=$%d", v)
	}
	if v := q.Get("provider"); v != "" {
		add("r.provider_id=$%d", v)
	}
	if v := q.Get("from"); v != "" {
		t, err := time.Parse(time.RFC3339, v)
		if err != nil {
			return 0, nil, bad(400, "SIM_BAD_PARAMETER", "from trebuie sa fie RFC3339")
		}
		add("r.received_real>=$%d", t)
	}
	if v := q.Get("to"); v != "" {
		t, err := time.Parse(time.RFC3339, v)
		if err != nil {
			return 0, nil, bad(400, "SIM_BAD_PARAMETER", "to trebuie sa fie RFC3339")
		}
		add("r.received_real<$%d", t)
	}
	args = append(args, p.after)
	conds = append(conds, fmt.Sprintf("j.id>$%d", len(args)))
	args = append(args, p.limit+1)
	sql := fmt.Sprintf(`SELECT j.id, r.id, r.provider_id, r.file_name, r.report_type, r.contract_id, j.status, COALESCE(r.result,''), j.attempts, j.cycle, r.possible_duplicate, r.received_sim, r.rule_version, r.ref_version, COALESCE(j.last_error,'')
		FROM reports r JOIN report_jobs j ON j.report_id=r.id WHERE %s ORDER BY j.id LIMIT $%d`, strings.Join(conds, " AND "), len(args))
	rows, err := a.St.Pool.Query(r.Context(), sql, args...)
	if err != nil {
		return 0, nil, bad(500, "SIM_INTERNAL", "Eroare interna")
	}
	defer rows.Close()
	items := []any{}
	var lastID int64
	n := 0
	for rows.Next() {
		var jid int64
		var rid uuid.UUID
		var prov, fn, rt, cid, status, result, rv, lastErr string
		var attempts, cycle, refv int
		var dup bool
		var recv time.Time
		if err := rows.Scan(&jid, &rid, &prov, &fn, &rt, &cid, &status, &result, &attempts, &cycle, &dup, &recv, &rv, &refv, &lastErr); err != nil {
			return 0, nil, bad(500, "SIM_INTERNAL", "Eroare interna")
		}
		n++
		if n > p.limit {
			break
		}
		lastID = jid
		items = append(items, map[string]any{"id": rid, "provider": prov, "file_name": fn, "report_type": rt, "contract": cid, "state": status, "result": result,
			"attempts": attempts, "cycle": cycle, "possible_duplicate": dup, "received_sim": recv.In(a.Cfg.Location).Format(time.RFC3339), "rule_version": rv, "reference_version": refv, "last_error": lastErr})
	}
	var next any
	if n > p.limit {
		next = nextCursor(lastID)
	}
	return 200, map[string]any{"items": items, "next_cursor": next}, nil
}

func (a *Admin) reportGet(r *http.Request, _ string) (int, any, *apiErr) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		return 0, nil, bad(404, "SIM_NOT_FOUND", "Raport necunoscut")
	}
	gen, _ := a.St.ActiveGeneration(r.Context())
	var jid int64
	var prov, fn, rt, cid, appID, status, result, rv, lastErr string
	var cycle, attempts, refv int
	var dup bool
	var xmlHash, zipHash []byte
	var recv time.Time
	var due time.Time
	err = a.St.Pool.QueryRow(r.Context(), `SELECT j.id, r.provider_id, r.file_name, r.report_type, r.contract_id, r.app_id, j.status, COALESCE(r.result,''), j.cycle, j.attempts, r.possible_duplicate, r.xml_sha256, r.zip_sha256, r.received_sim, r.rule_version, r.ref_version, j.due_at, COALESCE(j.last_error,'')
		FROM reports r JOIN report_jobs j ON j.report_id=r.id WHERE r.id=$1 AND r.generation_id=$2`, id, gen.ID).
		Scan(&jid, &prov, &fn, &rt, &cid, &appID, &status, &result, &cycle, &attempts, &dup, &xmlHash, &zipHash, &recv, &rv, &refv, &due, &lastErr)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil, bad(404, "SIM_NOT_FOUND", "Raport necunoscut")
	}
	if err != nil {
		return 0, nil, bad(500, "SIM_INTERNAL", "Eroare interna")
	}
	atts := []any{}
	rows, _ := a.St.Pool.Query(r.Context(), `SELECT cycle, attempt_no, lease_version, worker_id, COALESCE(outcome,'in_curs'), COALESCE(error,''), retry_due_at FROM report_attempts WHERE job_id=$1 ORDER BY id`, jid)
	for rows != nil && rows.Next() {
		var c, no, lv int
		var wk, out, er string
		var rd *time.Time
		if rows.Scan(&c, &no, &lv, &wk, &out, &er, &rd) == nil {
			m := map[string]any{"cycle": c, "attempt": no, "lease_version": lv, "worker": wk, "outcome": out, "error": er}
			if rd != nil {
				m["retry_due_at"] = rd.In(a.Cfg.Location).Format(time.RFC3339)
			}
			atts = append(atts, m)
		}
	}
	if rows != nil {
		rows.Close()
	}
	items := []any{}
	rows, _ = a.St.Pool.Query(r.Context(), `SELECT path, item_type, app_id, state, findings FROM report_items WHERE report_id=$1 ORDER BY id`, id)
	for rows != nil && rows.Next() {
		var path, typ, app string
		var st bool
		var fj []byte
		if rows.Scan(&path, &typ, &app, &st, &fj) == nil {
			var fs any
			_ = json.Unmarshal(fj, &fs)
			items = append(items, map[string]any{"path": path, "type": typ, "app_id": app, "state": st, "findings": fs})
		}
	}
	if rows != nil {
		rows.Close()
	}
	return 200, map[string]any{"id": id, "provider": prov, "file_name": fn, "report_type": rt, "contract": cid, "app_id": appID, "state": status, "result": result,
		"cycle": cycle, "attempts_in_cycle": attempts, "possible_duplicate": dup, "xml_sha256": fmt.Sprintf("%x", xmlHash), "archive_sha256": fmt.Sprintf("%x", zipHash),
		"received_sim": recv.In(a.Cfg.Location).Format(time.RFC3339), "due_at": due.In(a.Cfg.Location).Format(time.RFC3339), "rule_version": rv, "reference_version": refv,
		"last_error": lastErr, "attempts": atts, "items": items}, nil
}

func (a *Admin) reportRetry(r *http.Request, trace string) (int, any, *apiErr) {
	var rq struct {
		Reason string `json:"reason"`
	}
	if e := decodeBody(r, &rq); e != nil {
		return 0, nil, e
	}
	if strings.TrimSpace(rq.Reason) == "" || len(rq.Reason) > 300 {
		return 0, nil, bad(422, "SIM_REASON_REQUIRED", "Motivul este obligatoriu (maxim 300 de caractere)")
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		return 0, nil, bad(404, "SIM_NOT_FOUND", "Raport necunoscut")
	}
	gen, _ := a.St.ActiveGeneration(r.Context())
	err = a.St.WithTx(r.Context(), func(tx pgx.Tx) error {
		if err := store.RequireActive(r.Context(), tx, gen.ID); err != nil {
			return err
		}
		var status string
		var jid int64
		err := tx.QueryRow(r.Context(), `SELECT j.id, j.status FROM report_jobs j WHERE j.report_id=$1 AND j.generation_id=$2 FOR UPDATE`, id, gen.ID).Scan(&jid, &status)
		if errors.Is(err, pgx.ErrNoRows) {
			return errNotFound
		}
		if err != nil {
			return err
		}
		if status != "failed" {
			return errConflict
		}
		sim, err := store.SimNow(r.Context(), tx, gen.ID)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(r.Context(), `UPDATE report_jobs SET status='queued', cycle=cycle+1, attempts=0, due_at=$2, lease_owner=NULL, lease_until=NULL, last_error=NULL WHERE id=$1`, jid, sim); err != nil {
			return err
		}
		return store.Audit(r.Context(), tx, gen.ID, trace, "operator", "report.retry", map[string]any{"report_id": id.String(), "reason": rq.Reason}, &sim)
	})
	switch {
	case errors.Is(err, errNotFound):
		return 0, nil, bad(404, "SIM_NOT_FOUND", "Raport necunoscut")
	case errors.Is(err, errConflict):
		return 0, nil, bad(409, "SIM_INVALID_TRANSITION", "Reincercarea este permisa numai pentru joburi in starea failed")
	case err != nil:
		return 0, nil, bad(500, "SIM_INTERNAL", "Eroare interna")
	}
	return 202, map[string]any{"id": id, "state": "queued"}, nil
}

// ---------------------------------------------------------------------- requests

func (a *Admin) requestsList(r *http.Request, _ string) (int, any, *apiErr) {
	p, e := pageOf(r)
	if e != nil {
		return 0, nil, e
	}
	gen, _ := a.St.ActiveGeneration(r.Context())
	q := r.URL.Query()
	conds := []string{"(generation_id=$1 OR generation_id IS NULL)"}
	args := []any{gen.ID}
	add := func(cond string, v any) {
		args = append(args, v)
		conds = append(conds, fmt.Sprintf(cond, len(args)))
	}
	for _, kv := range [][2]string{{"service", "service=$%d"}, {"operation", "operation=$%d"}, {"trace_id", "trace_id=$%d"}, {"outcome", "outcome=$%d"}, {"fault_id", "fault_id=$%d"}} {
		if v := q.Get(kv[0]); v != "" {
			add(kv[1], v)
		}
	}
	for _, kv := range [][2]string{{"from", "at_real>=$%d"}, {"to", "at_real<$%d"}} {
		if v := q.Get(kv[0]); v != "" {
			t, err := time.Parse(time.RFC3339, v)
			if err != nil {
				return 0, nil, bad(400, "SIM_BAD_PARAMETER", kv[0]+" trebuie sa fie RFC3339")
			}
			add(kv[1], t)
		}
	}
	if p.after > 0 {
		args = append(args, p.after)
		conds = append(conds, fmt.Sprintf("id<$%d", len(args)))
	}
	args = append(args, p.limit+1)
	rows, err := a.St.Pool.Query(r.Context(), fmt.Sprintf(`SELECT id, trace_id, at_real, at_sim, service, operation, COALESCE(provider_id,''), http_status, outcome, COALESCE(error_class,''), COALESCE(schema_name,''), COALESCE(xml_path,''), COALESCE(phase,''), duration_ms, rule_ids, COALESCE(fault_id,''), report_id, COALESCE(detail,'')
		FROM requests WHERE %s ORDER BY id DESC LIMIT $%d`, strings.Join(conds, " AND "), len(args)), args...)
	if err != nil {
		return 0, nil, bad(500, "SIM_INTERNAL", "Eroare interna")
	}
	defer rows.Close()
	items := []any{}
	var last int64
	n := 0
	for rows.Next() {
		m, id, err := scanRequest(rows, a.Cfg.Location)
		if err != nil {
			return 0, nil, bad(500, "SIM_INTERNAL", "Eroare interna")
		}
		n++
		if n > p.limit {
			break
		}
		last = id
		items = append(items, m)
	}
	var next any
	if n > p.limit {
		next = nextCursor(last)
	}
	return 200, map[string]any{"items": items, "next_cursor": next}, nil
}

func scanRequest(rows pgx.Rows, loc *time.Location) (map[string]any, int64, error) {
	var id int64
	var trace, svc, op, prov, outcome, class, schema, path, phase, fault, detail string
	var real time.Time
	var sim *time.Time
	var status, dur int
	var ruleIDs []string
	var report *uuid.UUID
	if err := rows.Scan(&id, &trace, &real, &sim, &svc, &op, &prov, &status, &outcome, &class, &schema, &path, &phase, &dur, &ruleIDs, &fault, &report, &detail); err != nil {
		return nil, 0, err
	}
	m := map[string]any{"trace_id": trace, "real_time": real.UTC().Format(time.RFC3339Nano), "service": svc, "operation": op, "provider": prov, "http_status": status,
		"outcome": outcome, "error_class": class, "schema": schema, "xml_path": path, "phase": phase, "duration_ms": dur, "rule_ids": ruleIDs, "fault_id": fault, "detail": detail,
		"layer": layerOf(outcome, status)}
	if sim != nil {
		m["sim_time"] = sim.In(loc).Format(time.RFC3339)
	}
	if report != nil {
		m["report_id"] = report.String()
	}
	return m, id, nil
}

// layerOf distinguishes HTTP errors, SOAP faults and business results (spec 15).
func layerOf(outcome string, status int) string {
	switch outcome {
	case "http_error":
		return "http"
	case "soap_fault":
		return "soap"
	case "business":
		return "business"
	case "transport_aborted":
		return "transport"
	}
	return "ok"
}

func (a *Admin) requestGet(r *http.Request, _ string) (int, any, *apiErr) {
	rows, err := a.St.Pool.Query(r.Context(), `SELECT id, trace_id, at_real, at_sim, service, operation, COALESCE(provider_id,''), http_status, outcome, COALESCE(error_class,''), COALESCE(schema_name,''), COALESCE(xml_path,''), COALESCE(phase,''), duration_ms, rule_ids, COALESCE(fault_id,''), report_id, COALESCE(detail,'')
		FROM requests WHERE trace_id=$1`, r.PathValue("trace"))
	if err != nil {
		return 0, nil, bad(500, "SIM_INTERNAL", "Eroare interna")
	}
	defer rows.Close()
	if !rows.Next() {
		return 0, nil, bad(404, "SIM_NOT_FOUND", "Trace necunoscut")
	}
	m, _, err := scanRequest(rows, a.Cfg.Location)
	if err != nil {
		return 0, nil, bad(500, "SIM_INTERNAL", "Eroare interna")
	}
	return 200, m, nil
}

// ---------------------------------------------------------------------- faults & rules

func (a *Admin) faultsList(r *http.Request, _ string) (int, any, *apiErr) {
	gen, _ := a.St.ActiveGeneration(r.Context())
	fs, err := a.Faults.List(r.Context(), gen.ID)
	if err != nil {
		return 0, nil, bad(500, "SIM_INTERNAL", "Eroare interna")
	}
	if fs == nil {
		fs = []faults.Rule{}
	}
	return 200, map[string]any{"items": fs, "next_cursor": nil}, nil
}

func (a *Admin) faultArm(r *http.Request, trace string) (int, any, *apiErr) {
	var rq faults.Rule
	rq.Enabled = true
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&rq); err != nil {
		return 0, nil, bad(400, "SIM_BAD_JSON", "Corp JSON invalid: "+err.Error())
	}
	gen, _ := a.St.ActiveGeneration(r.Context())
	if err := a.Faults.Arm(r.Context(), gen.ID, rq); err != nil {
		if strings.Contains(err.Error(), "exista deja") {
			return 0, nil, bad(409, "SIM_FAULT_EXISTS", err.Error())
		}
		return 0, nil, bad(422, "SIM_BAD_FAULT", err.Error())
	}
	_ = store.Audit(r.Context(), a.St.Pool, gen.ID, trace, "operator", "fault.arm", map[string]any{"id": rq.ID, "phase": rq.Phase, "effect": rq.Effect.Type}, nil)
	return 201, map[string]any{"id": rq.ID, "armed": true}, nil
}

func (a *Admin) faultDisarm(r *http.Request, trace string) (int, any, *apiErr) {
	gen, _ := a.St.ActiveGeneration(r.Context())
	id := r.PathValue("id")
	ok, err := a.Faults.Disarm(r.Context(), gen.ID, id)
	if err != nil {
		return 0, nil, bad(500, "SIM_INTERNAL", "Eroare interna")
	}
	if !ok {
		return 0, nil, bad(404, "SIM_NOT_FOUND", "Defect necunoscut")
	}
	_ = store.Audit(r.Context(), a.St.Pool, gen.ID, trace, "operator", "fault.disarm", map[string]any{"id": id}, nil)
	return 204, nil, nil
}

func (a *Admin) rulesList(r *http.Request, _ string) (int, any, *apiErr) {
	set := a.RuleSet()
	q := r.URL.Query()
	items := []any{}
	for _, ru := range set.Rules {
		if v := q.Get("source"); v != "" && ru.Source != v {
			continue
		}
		if v := q.Get("scope"); v != "" {
			found := false
			for _, s := range ru.Scope {
				if s == v {
					found = true
				}
			}
			if !found {
				continue
			}
		}
		items = append(items, ru)
	}
	return 200, map[string]any{"version": set.Version, "items": items, "next_cursor": nil}, nil
}

func (a *Admin) ruleGet(r *http.Request, _ string) (int, any, *apiErr) {
	set := a.RuleSet()
	ru := set.Get(r.PathValue("id"))
	if ru == nil {
		return 0, nil, bad(404, "SIM_NOT_FOUND", "Regula necunoscuta")
	}
	return 200, map[string]any{"version": set.Version, "rule": ru}, nil
}

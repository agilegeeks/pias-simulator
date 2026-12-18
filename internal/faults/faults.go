// Package faults arms and applies reproducible fault rules (spec 12). Budget is consumed
// by one atomic UPDATE, independent of the domain transaction, so a rolled-back request
// still burns its hit. Administrative attributes never come from SOAP payloads.
package faults

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/agilegeeks/pias-simulator/internal/store"
)

const (
	PhaseBeforeDispatch = "before_dispatch"
	PhaseBeforeCommit   = "before_commit"
	PhaseAfterCommit    = "after_commit_before_headers"
	PhaseWorker         = "worker_before_publish"
	PhaseBeforeResponse = "before_response"
	PhaseDuringDownload = "during_download"
	PhaseCardAction     = "card_action"
)

var phaseEffects = map[string][]string{
	PhaseBeforeDispatch: {"http_503", "session_expired", "latency", "service_unavailable"},
	PhaseBeforeCommit:   {"rollback_abort"},
	PhaseAfterCommit:    {"close_connection", "latency"},
	PhaseWorker:         {"defer", "temp_failure", "stop_worker"},
	PhaseBeforeResponse: {"soap_fault", "truncated_xml", "unknown_code", "insured_state_error"},
	PhaseDuringDownload: {"corrupt_zip", "wrong_length", "interrupt"},
	PhaseCardAction:     {"reader_disconnected", "card_removed", "pin_wrong", "unavailable", "latency"},
}

type Match struct {
	Service   string `json:"service,omitempty"`
	Operation string `json:"operation,omitempty"`
	Provider  string `json:"provider,omitempty"`
	FileName  string `json:"file_name,omitempty"`
}

type Effect struct {
	Type      string `json:"type"`
	Status    int    `json:"status,omitempty"`
	LatencyMs int    `json:"latency_ms,omitempty"`
	Seconds   int    `json:"seconds,omitempty"`
	Message   string `json:"message,omitempty"`
}

type Rule struct {
	ID       string `json:"id"`
	Priority int    `json:"priority"`
	Match    Match  `json:"match"`
	Phase    string `json:"phase"`
	Effect   Effect `json:"effect"`
	MaxHits  *int   `json:"max_hits"`
	Enabled  bool   `json:"enabled"`
	Hits     int    `json:"hits"`
	Created  string `json:"created_at,omitempty"`
	Disarmed string `json:"disarmed_at,omitempty"`
}

var idRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`)

func (r *Rule) Validate() error {
	if !idRe.MatchString(r.ID) {
		return fmt.Errorf("id invalid (litere mici, cifre, - si _)")
	}
	effs, ok := phaseEffects[r.Phase]
	if !ok {
		return fmt.Errorf("faza necunoscuta %q", r.Phase)
	}
	found := false
	for _, e := range effs {
		if e == r.Effect.Type {
			found = true
		}
	}
	if !found {
		return fmt.Errorf("efectul %q nu este permis in faza %q", r.Effect.Type, r.Phase)
	}
	if r.MaxHits != nil && *r.MaxHits < 1 {
		return fmt.Errorf("max_hits trebuie sa fie >= 1")
	}
	if r.Effect.LatencyMs < 0 || r.Effect.Seconds < 0 || r.Effect.Seconds > 3600 {
		return fmt.Errorf("parametri de efect in afara limitelor")
	}
	if r.Effect.Type == "defer" && r.Effect.Seconds == 0 {
		return fmt.Errorf("defer necesita seconds > 0")
	}
	if r.Effect.Status != 0 && (r.Effect.Status < 400 || r.Effect.Status > 599) {
		return fmt.Errorf("status HTTP invalid")
	}
	return nil
}

// MatchCtx describes the point of application. Empty fields never match conditions that
// require them.
type MatchCtx struct {
	Service, Operation, Provider, FileName string
}

type Applied struct {
	RuleID string
	Effect Effect
	Hits   int
}

type Engine struct {
	St         *store.Store
	MaxLatency time.Duration
}

func (e *Engine) Arm(ctx context.Context, gen int64, r Rule) error {
	if err := r.Validate(); err != nil {
		return err
	}
	mj, _ := json.Marshal(r.Match)
	ej, _ := json.Marshal(r.Effect)
	_, err := e.St.Pool.Exec(ctx, `INSERT INTO fault_rules (generation_id,id,priority,match,phase,effect,max_hits) VALUES ($1,$2,$3,$4,$5,$6,$7)`,
		gen, r.ID, r.Priority, mj, r.Phase, ej, r.MaxHits)
	if store.IsUniqueViolation(err) {
		return fmt.Errorf("regula %q exista deja", r.ID)
	}
	return err
}

func (e *Engine) List(ctx context.Context, gen int64) ([]Rule, error) {
	rows, err := e.St.Pool.Query(ctx, `SELECT id,priority,match,phase,effect,max_hits,hits,enabled,to_char(created_real,'YYYY-MM-DD"T"HH24:MI:SS"Z"'),COALESCE(to_char(disarmed_real,'YYYY-MM-DD"T"HH24:MI:SS"Z"'),'') FROM fault_rules WHERE generation_id=$1 ORDER BY created_real, id`, gen)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Rule
	for rows.Next() {
		var r Rule
		var mj, ej []byte
		if err := rows.Scan(&r.ID, &r.Priority, &mj, &r.Phase, &ej, &r.MaxHits, &r.Hits, &r.Enabled, &r.Created, &r.Disarmed); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(mj, &r.Match)
		_ = json.Unmarshal(ej, &r.Effect)
		out = append(out, r)
	}
	return out, rows.Err()
}

// Disarm turns a rule off; the row and its hit history stay.
func (e *Engine) Disarm(ctx context.Context, gen int64, id string) (bool, error) {
	ct, err := e.St.Pool.Exec(ctx, `UPDATE fault_rules SET enabled=false, disarmed_real=COALESCE(disarmed_real,now()) WHERE generation_id=$1 AND id=$2`, gen, id)
	return ct.RowsAffected() == 1, err
}

func matches(m Match, c MatchCtx) bool {
	if m.Service != "" && m.Service != c.Service {
		return false
	}
	if m.Operation != "" && m.Operation != c.Operation {
		return false
	}
	if m.Provider != "" && m.Provider != c.Provider {
		return false
	}
	if m.FileName != "" && m.FileName != c.FileName {
		return false
	}
	return true
}

// Apply returns the single rule applied for this stage, or nil. The hit counter is
// incremented atomically; concurrent callers cannot exceed max_hits.
func (e *Engine) Apply(ctx context.Context, gen int64, phase string, mc MatchCtx, trace string, simNow *time.Time) (*Applied, error) {
	rows, err := e.St.Pool.Query(ctx, `SELECT id, match, effect FROM fault_rules WHERE generation_id=$1 AND phase=$2 AND enabled AND (max_hits IS NULL OR hits<max_hits) ORDER BY priority DESC, id`, gen, phase)
	if err != nil {
		return nil, err
	}
	type cand struct {
		id string
		m  Match
		ef Effect
	}
	var cands []cand
	for rows.Next() {
		var c cand
		var mj, ej []byte
		if err := rows.Scan(&c.id, &mj, &ej); err != nil {
			rows.Close()
			return nil, err
		}
		_ = json.Unmarshal(mj, &c.m)
		_ = json.Unmarshal(ej, &c.ef)
		if matches(c.m, mc) {
			cands = append(cands, c)
		}
	}
	rows.Close()
	for _, c := range cands {
		var hits int
		err := e.St.Pool.QueryRow(ctx, `UPDATE fault_rules SET hits=hits+1 WHERE generation_id=$1 AND id=$2 AND enabled AND (max_hits IS NULL OR hits<max_hits) RETURNING hits`, gen, c.id).Scan(&hits)
		if err == pgx.ErrNoRows {
			continue
		}
		if err != nil {
			return nil, err
		}
		if _, err := e.St.Pool.Exec(ctx, `INSERT INTO fault_hits (generation_id,rule_id,trace_id,phase,at_sim) VALUES ($1,$2,$3,$4,$5) ON CONFLICT DO NOTHING`, gen, c.id, trace, phase, simNow); err != nil {
			return nil, err
		}
		if c.ef.LatencyMs > int(e.MaxLatency/time.Millisecond) {
			c.ef.LatencyMs = int(e.MaxLatency / time.Millisecond)
		}
		return &Applied{RuleID: c.id, Effect: c.ef, Hits: hits}, nil
	}
	return nil, nil
}

// TotalHits counts injected hits for a generation (metric/status).
func (e *Engine) TotalHits(ctx context.Context, gen int64) (int64, error) {
	var n int64
	err := e.St.Pool.QueryRow(ctx, `SELECT count(*) FROM fault_hits WHERE generation_id=$1`, gen).Scan(&n)
	return n, err
}

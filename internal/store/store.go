// Package store wraps PostgreSQL access: pool, migrations, transactions and the
// generation/clock primitives every other package depends on.
package store

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/*.sql
var migrationFS embed.FS

var (
	ErrNoActiveGeneration = errors.New("nu exista un set de date activ")
	ErrGenerationChanged  = errors.New("generatia activa s-a schimbat")
)

type Store struct {
	Pool *pgxpool.Pool
	Loc  *time.Location
}

func Open(ctx context.Context, dsn string, loc *time.Location) (*Store, error) {
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, fmt.Errorf("DSN invalid: %w", err)
	}
	cfg.MaxConns = 24
	cfg.ConnConfig.RuntimeParams["application_name"] = "pias-sim"
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}
	deadline := time.Now().Add(60 * time.Second)
	for {
		if err = pool.Ping(ctx); err == nil {
			break
		}
		if time.Now().After(deadline) || ctx.Err() != nil {
			pool.Close()
			return nil, fmt.Errorf("baza de date nu raspunde: %w", err)
		}
		time.Sleep(500 * time.Millisecond)
	}
	return &Store{Pool: pool, Loc: loc}, nil
}

func (s *Store) Close() { s.Pool.Close() }

// Migrate applies numbered SQL migrations under an advisory lock.
func (s *Store) Migrate(ctx context.Context) ([]string, error) {
	conn, err := s.Pool.Acquire(ctx)
	if err != nil {
		return nil, err
	}
	defer conn.Release()
	if _, err := conn.Exec(ctx, `SELECT pg_advisory_lock(727001)`); err != nil {
		return nil, err
	}
	defer conn.Exec(context.Background(), `SELECT pg_advisory_unlock(727001)`) //nolint:errcheck
	if _, err := conn.Exec(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (version text PRIMARY KEY, applied_at timestamptz NOT NULL DEFAULT now())`); err != nil {
		return nil, err
	}
	entries, err := migrationFS.ReadDir("migrations")
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	sort.Strings(names)
	var applied []string
	for _, n := range names {
		var exists bool
		if err := conn.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM schema_migrations WHERE version=$1)`, n).Scan(&exists); err != nil {
			return nil, err
		}
		if exists {
			continue
		}
		sqlText, err := migrationFS.ReadFile("migrations/" + n)
		if err != nil {
			return nil, err
		}
		tx, err := conn.Begin(ctx)
		if err != nil {
			return nil, err
		}
		if _, err := tx.Exec(ctx, string(sqlText)); err != nil {
			tx.Rollback(ctx) //nolint:errcheck
			return nil, fmt.Errorf("migrare %s: %w", n, err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO schema_migrations (version) VALUES ($1)`, n); err != nil {
			tx.Rollback(ctx) //nolint:errcheck
			return nil, err
		}
		if err := tx.Commit(ctx); err != nil {
			return nil, err
		}
		applied = append(applied, n)
	}
	return applied, nil
}

// MigrationsApplied reports whether every embedded migration is recorded.
func (s *Store) MigrationsApplied(ctx context.Context) (bool, error) {
	entries, err := migrationFS.ReadDir("migrations")
	if err != nil {
		return false, err
	}
	var n int
	if err := s.Pool.QueryRow(ctx, `SELECT count(*) FROM schema_migrations`).Scan(&n); err != nil {
		return false, nil
	}
	return n >= len(entries), nil
}

// IsRetryable reports serialization failures and deadlocks.
func IsRetryable(err error) bool {
	var pe *pgconn.PgError
	if errors.As(err, &pe) {
		return pe.Code == "40001" || pe.Code == "40P01"
	}
	return false
}

// IsUniqueViolation reports SQLSTATE 23505.
func IsUniqueViolation(err error) bool {
	var pe *pgconn.PgError
	return errors.As(err, &pe) && pe.Code == "23505"
}

// WithTx runs fn in a transaction, retrying a bounded number of times on
// serialization conflicts. Callers must not use it for writes whose confirmation
// may be lost (no blind retry).
func (s *Store) WithTx(ctx context.Context, fn func(tx pgx.Tx) error) error {
	var err error
	for attempt := 0; attempt < 3; attempt++ {
		err = s.withTxOnce(ctx, fn)
		if err == nil || !IsRetryable(err) {
			return err
		}
		time.Sleep(time.Duration(10*(attempt+1)) * time.Millisecond)
	}
	return err
}

func (s *Store) withTxOnce(ctx context.Context, fn func(tx pgx.Tx) error) error {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		tx.Rollback(context.Background()) //nolint:errcheck
		return err
	}
	return tx.Commit(ctx)
}

type Generation struct {
	ID       int64
	Scenario string
	Seed     int64
}

func (s *Store) ActiveGeneration(ctx context.Context) (Generation, error) {
	var g Generation
	err := s.Pool.QueryRow(ctx, `SELECT id, scenario, seed FROM generations WHERE status='active'`).Scan(&g.ID, &g.Scenario, &g.Seed)
	if errors.Is(err, pgx.ErrNoRows) {
		return g, ErrNoActiveGeneration
	}
	return g, err
}

// RequireActive locks the generation row in share mode and fails when it is no
// longer the active one. Every domain write calls it before commit so that a
// concurrent reset (which updates the row) serializes with it.
func RequireActive(ctx context.Context, tx pgx.Tx, gen int64) error {
	var id int64
	err := tx.QueryRow(ctx, `SELECT id FROM generations WHERE id=$1 AND status='active' FOR SHARE`, gen).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrGenerationChanged
	}
	return err
}

// DataVersion returns the highest reference-data version of a generation.
func (s *Store) DataVersion(ctx context.Context, gen int64) (int, error) {
	var v int
	err := s.Pool.QueryRow(ctx, `SELECT COALESCE(max(version),1) FROM reference_versions WHERE generation_id=$1`, gen).Scan(&v)
	return v, err
}

// Clock is the scenario clock. Frozen mode only advances through the API.
type Querier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

func SimNow(ctx context.Context, q Querier, gen int64) (time.Time, error) {
	var mode string
	var simTime, anchor time.Time
	var nowReal time.Time
	err := q.QueryRow(ctx, `SELECT mode, sim_time, real_anchor, clock_timestamp() FROM scenario_clock WHERE generation_id=$1`, gen).Scan(&mode, &simTime, &anchor, &nowReal)
	if err != nil {
		return time.Time{}, err
	}
	if mode == "realtime" {
		return simTime.Add(nowReal.Sub(anchor)), nil
	}
	return simTime, nil
}

func (s *Store) SimNow(ctx context.Context, gen int64) (time.Time, error) {
	return SimNow(ctx, s.Pool, gen)
}

// CivilDate converts an instant into the provider-local civil date (YYYY-MM-DD).
func (s *Store) CivilDate(t time.Time) string { return t.In(s.Loc).Format("2006-01-02") }

// Audit appends an audit event. details must not contain secrets.
func Audit(ctx context.Context, q interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}, gen int64, trace, actor, kind string, details map[string]any, atSim *time.Time) error {
	var g any
	if gen != 0 {
		g = gen
	}
	_, err := q.Exec(ctx, `INSERT INTO audit_events (generation_id, trace_id, actor, kind, details, at_sim) VALUES ($1,$2,$3,$4,$5,$6)`,
		g, trace, actor, kind, details, atSim)
	return err
}

func Placeholders(n int, offset int) string {
	parts := make([]string, n)
	for i := range parts {
		parts[i] = fmt.Sprintf("$%d", i+1+offset)
	}
	return strings.Join(parts, ",")
}

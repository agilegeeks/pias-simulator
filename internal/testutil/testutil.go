// Package testutil prepares a real PostgreSQL-backed environment for integration tests.
// Tests are skipped (and reported as skipped, never as passed) when PIAS_TEST_DSN is unset.
package testutil

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/agilegeeks/pias-simulator/internal/config"
	"github.com/agilegeeks/pias-simulator/internal/pki"
	"github.com/agilegeeks/pias-simulator/internal/scenarios"
	"github.com/agilegeeks/pias-simulator/internal/store"
)

type Env struct {
	St  *store.Store
	Cfg *config.Config
	Gen int64
	Dir string
}

// Root returns the repository root.
func Root() string {
	_, f, _, _ := runtime.Caller(0)
	return filepath.Join(filepath.Dir(f), "..", "..")
}

// New migrates the database, creates a temporary PKI and seeds a fresh mf-baseline generation.
func New(t *testing.T) *Env {
	t.Helper()
	dsn := os.Getenv("PIAS_TEST_DSN")
	if dsn == "" {
		t.Skip("PIAS_TEST_DSN nu este setat: testul de integrare a fost omis")
	}
	dir := t.TempDir()
	root := Root()
	t.Setenv("PIAS_KEY_DIR", dir)
	t.Setenv("PIAS_CONTRACTS_DIR", filepath.Join(root, "contracts"))
	t.Setenv("PIAS_RULES_DIR", filepath.Join(root, "rules"))
	t.Setenv("PIAS_FIXTURES_DIR", filepath.Join(root, "fixtures"))
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pki.Init(pki.Options{Dir: dir}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	st, err := store.Open(ctx, dsn, cfg.Location)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(st.Close)
	if _, err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	gen, err := scenarios.Reset(ctx, st, cfg, "mf-baseline", "test", "")
	if err != nil {
		t.Fatal(err)
	}
	return &Env{St: st, Cfg: cfg, Gen: gen, Dir: dir}
}

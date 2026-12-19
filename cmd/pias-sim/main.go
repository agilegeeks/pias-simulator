// Command pias-sim is the PIAS simulator executable: serve, worker, migrate, seed, pki,
// contracts and healthcheck run from the same image. SIMULATOR LOCAL - DATE SINTETICE.
package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/agilegeeks/pias-simulator/internal/admin"
	"github.com/agilegeeks/pias-simulator/internal/card"
	"github.com/agilegeeks/pias-simulator/internal/config"
	"github.com/agilegeeks/pias-simulator/internal/contracts"
	"github.com/agilegeeks/pias-simulator/internal/faults"
	"github.com/agilegeeks/pias-simulator/internal/gateway"
	"github.com/agilegeeks/pias-simulator/internal/metrics"
	"github.com/agilegeeks/pias-simulator/internal/pki"
	"github.com/agilegeeks/pias-simulator/internal/reports"
	"github.com/agilegeeks/pias-simulator/internal/rules"
	"github.com/agilegeeks/pias-simulator/internal/scenarios"
	"github.com/agilegeeks/pias-simulator/internal/sipe"
	"github.com/agilegeeks/pias-simulator/internal/store"
	"github.com/agilegeeks/pias-simulator/internal/validation"
)

var version = "0.4.0-m4"

func main() {
	if len(os.Args) < 2 {
		usage()
	}
	cmd, args := os.Args[1], os.Args[2:]
	var err error
	switch cmd {
	case "serve":
		err = cmdServe()
	case "worker":
		err = cmdWorker()
	case "card":
		err = cmdCard()
	case "migrate":
		err = cmdMigrate()
	case "seed":
		err = cmdSeed()
	case "pki":
		err = cmdPKI(args)
	case "contracts":
		err = cmdContracts(args)
	case "healthcheck":
		err = cmdHealth(args)
	case "version":
		fmt.Println(version)
	default:
		usage()
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "eroare:", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "utilizare: pias-sim {serve|worker|card|migrate|seed|pki|contracts|healthcheck|version}")
	os.Exit(2)
}

func logger() *slog.Logger {
	return slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
}

type runtime struct {
	cfg      *config.Config
	st       *store.Store
	log      *slog.Logger
	manifest *contracts.Manifest
	reg      *contracts.Registry
	set      *rules.Set
}

func (rt *runtime) ruleSet() *rules.Set { return rt.set }

func bootstrap(ctx context.Context, needSchemas bool) (*runtime, error) {
	cfg, err := config.Load()
	if err != nil {
		return nil, err
	}
	if err := cfg.ReadDSN(); err != nil {
		return nil, err
	}
	rt := &runtime{cfg: cfg, log: logger()}
	if rt.st, err = store.Open(ctx, cfg.DSN, cfg.Location); err != nil {
		return nil, err
	}
	if needSchemas {
		if rt.manifest, err = contracts.LoadManifest(filepath.Join(cfg.ContractsDir, "manifest.lock")); err != nil {
			return nil, err
		}
		if err := rt.manifest.Verify(filepath.Join(cfg.ContractsDir, "sources")); err != nil {
			return nil, fmt.Errorf("contracte neverificate: %w", err)
		}
		if rt.reg, err = contracts.NewRegistry(cfg.ContractsDir, rt.manifest); err != nil {
			return nil, err
		}
		raw, err := os.ReadFile(filepath.Join(cfg.RulesDir, "mf.yaml"))
		if err != nil {
			return nil, err
		}
		if rt.set, err = rules.Parse(raw); err != nil {
			return nil, err
		}
		if _, err := rt.st.Pool.Exec(ctx, `INSERT INTO rule_sets (version,sha256,source) VALUES ($1,$2,$3) ON CONFLICT DO NOTHING`, rt.set.Version, rt.set.SHA256, map[string]any{"yaml": rt.set.Source}); err != nil {
			return nil, fmt.Errorf("rule_sets: %w (ruleaza migrate)", err)
		}
	}
	return rt, nil
}

func rulesFor(st *store.Store, current func() *rules.Set) func(context.Context, string) (*rules.Set, error) {
	return func(ctx context.Context, version string) (*rules.Set, error) {
		if c := current(); c.Version == version {
			return c, nil
		}
		var src map[string]any
		if err := st.Pool.QueryRow(ctx, `SELECT source FROM rule_sets WHERE version=$1`, version).Scan(&src); err != nil {
			return nil, fmt.Errorf("versiune de reguli indisponibila %s: %w", version, err)
		}
		y, _ := src["yaml"].(string)
		return rules.Parse([]byte(y))
	}
}

func cmdMigrate() error {
	ctx := context.Background()
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	if err := cfg.ReadDSN(); err != nil {
		return err
	}
	st, err := store.Open(ctx, cfg.DSN, cfg.Location)
	if err != nil {
		return err
	}
	defer st.Close()
	applied, err := st.Migrate(ctx)
	if err != nil {
		return err
	}
	fmt.Printf("migrari aplicate: %d %v\n", len(applied), applied)
	return nil
}

func cmdSeed() error {
	ctx := context.Background()
	rt, err := bootstrap(ctx, false)
	if err != nil {
		return err
	}
	defer rt.st.Close()
	id, created, err := scenarios.EnsureSeeded(ctx, rt.st, rt.cfg)
	if err != nil {
		return err
	}
	if created {
		fmt.Printf("set de date creat: generatia %d (%s)\n", id, rt.cfg.Scenario)
	} else {
		fmt.Printf("set de date existent pastrat: generatia %d (seed nu reseteaza)\n", id)
	}
	return nil
}

func cmdPKI(args []string) error {
	if len(args) == 0 {
		return errors.New("pki init|export")
	}
	fs := flag.NewFlagSet("pki", flag.ExitOnError)
	dir := fs.String("dir", os.Getenv("PIAS_KEY_DIR"), "director PKI")
	san := fs.String("san", os.Getenv("PIAS_EXTRA_SAN"), "SAN suplimentare, separate prin virgula")
	out := fs.String("out", "", "director de export (client)")
	rotate := fs.Bool("rotate", false, "roteste CA (explicit)")
	_ = fs.Parse(args[1:])
	if *dir == "" {
		*dir = "/run/pias-pki"
	}
	switch args[0] {
	case "init":
		var sans []string
		for _, s := range strings.Split(*san, ",") {
			if s = strings.TrimSpace(s); s != "" {
				sans = append(sans, s)
			}
		}
		created, err := pki.Init(pki.Options{Dir: *dir, ExtraSAN: sans, Rotate: *rotate})
		if err != nil {
			return err
		}
		if len(created) == 0 {
			fmt.Println("PKI: nimic de generat (resursele exista deja)")
		} else {
			fmt.Printf("PKI: generate %d fisiere\n", len(created))
		}
		return nil
	case "export":
		if *out == "" {
			return errors.New("--out este obligatoriu")
		}
		return pki.Export(*dir, *out)
	}
	return errors.New("subcomanda pki necunoscuta")
}

func cmdContracts(args []string) error {
	if len(args) == 0 {
		return errors.New("contracts verify|matrix")
	}
	fs := flag.NewFlagSet("contracts", flag.ExitOnError)
	dir := fs.String("dir", env("PIAS_CONTRACTS_DIR", "contracts"), "director contracts")
	examples := fs.String("examples", "", "director cu cele 9 exemple XML (A1-A9)")
	tested := fs.String("tested", "", "operatii cu teste verzi (MF01,MF02,...)")
	_ = fs.Parse(args[1:])
	m, err := contracts.LoadManifest(filepath.Join(*dir, "manifest.lock"))
	if err != nil {
		return err
	}
	switch args[0] {
	case "verify":
		if err := m.Verify(filepath.Join(*dir, "sources")); err != nil {
			return err
		}
		reg, err := contracts.NewRegistry(*dir, m)
		if err != nil {
			return err
		}
		valid := 0
		if *examples != "" {
			byFile := map[string]contracts.Key{
				"GetInsuredResponse.xml":                  {Service: "SiuiInsuredWS", Operation: "getInsured", Direction: "response"},
				"NomenclaturesMF.xml":                     {Service: "SiuiWS", Operation: "getCatalogues", ReportType: "MF", Direction: "response"},
				"PersonalizedFileMF.xml":                  {Service: "SiuiWS", Operation: "getProviderInfo", ReportType: "MF", Direction: "response"},
				"PrimaryCareEnlistedValidateRequest.xml":  {Service: "SiuiValidateWS", Operation: "validateEnlisted", ReportType: "MF", RequestType: "RQ_MF_ENLISTED", Direction: "request"},
				"PrimaryCareEnlistedValidateResponse.xml": {Service: "SiuiValidateWS", Operation: "validateEnlisted", ReportType: "MF", RequestType: "RQ_MF_ENLISTED", Direction: "response"},
				"PrimaryCareServicesValidateRequest.xml":  {Service: "SiuiValidateWS", Operation: "validateReport", ReportType: "MF", RequestType: "RQ_MF_SERVICES", Direction: "request"},
				"PrimaryCareServicesValidateResponse.xml": {Service: "SiuiValidateWS", Operation: "validateReport", ReportType: "MF", RequestType: "RQ_MF_SERVICES", Direction: "response"},
				"ImportPhysicianReport.xml":               {Service: "SiuiWS", Operation: "sendReport", ReportType: "MF", Direction: "request"},
				"FeedbackPhysicianReport.xml":             {Service: "SiuiWS", Operation: "getReportFeedback", ReportType: "MF", Direction: "response"},
			}
			for name, key := range byFile {
				b, err := os.ReadFile(filepath.Join(*examples, name))
				if err != nil {
					return fmt.Errorf("exemplu lipsa: %s", name)
				}
				s, err := reg.Schema(key)
				if err != nil {
					return err
				}
				if err := s.Validate(b); err != nil {
					return fmt.Errorf("%s: %w", name, err)
				}
				valid++
			}
		}
		fmt.Printf("%d SHA-256 OK | %d XSD compilate | %d XML valide\n", len(m.Artifacts), reg.Count(), valid)
		return nil
	case "matrix":
		w, err := contracts.LoadWSDL(*dir)
		if err != nil {
			return err
		}
		t := map[string]bool{}
		for _, id := range strings.Split(*tested, ",") {
			if id = strings.TrimSpace(id); id != "" {
				t[id] = true
			}
		}
		b, err := contracts.MarshalMatrix(contracts.BuildMatrix(w, m.Commit, t))
		if err != nil {
			return err
		}
		os.Stdout.Write(b)
		return nil
	}
	return errors.New("subcomanda contracts necunoscuta")
}

func env(k, d string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return d
}

func cmdHealth(args []string) error {
	fs := flag.NewFlagSet("healthcheck", flag.ExitOnError)
	url := fs.String("url", "https://127.0.0.1:9443/readyz", "")
	ca := fs.String("ca", "/run/pias-pki/ca.pem", "")
	_ = fs.Parse(args)
	pem, err := os.ReadFile(*ca)
	if err != nil {
		return err
	}
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(pem)
	c := &http.Client{Timeout: 4 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, ServerName: "localhost"}}}
	resp, err := c.Get(*url)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("stare HTTP %d", resp.StatusCode)
	}
	return nil
}

func cmdServe() error {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	rt, err := bootstrap(ctx, true)
	if err != nil {
		return err
	}
	defer rt.st.Close()
	cfg := rt.cfg
	wsdl, err := contracts.LoadWSDL(cfg.ContractsDir)
	if err != nil {
		return err
	}
	matrixRaw, err := os.ReadFile(filepath.Join(cfg.ContractsDir, "compatibility.yaml"))
	if err != nil {
		return err
	}
	matrix, err := contracts.ParseMatrix(matrixRaw)
	if err != nil {
		return err
	}
	pool, err := reports.LoadCAPool(filepath.Join(cfg.KeyDir, "ca.pem"))
	if err != nil {
		return err
	}
	operator, err := config.ReadSecretFile(cfg.AdminTokenFile)
	if err != nil {
		return err
	}
	viewer, err := config.ReadSecretFile(cfg.ViewerTokenFile)
	if err != nil {
		return err
	}
	mx := metrics.New()
	fe := &faults.Engine{St: rt.st, MaxLatency: cfg.Limits.MaxFaultLatency}
	gw := gateway.New(&gateway.Gateway{
		Cfg: cfg, St: rt.st, Reg: rt.reg, WSDL: wsdl, Rules: rt.ruleSet, Faults: fe, Metrics: mx, Log: rt.log,
		Validator: &validation.Validator{St: rt.st, Cfg: cfg, Reg: rt.reg, Rules: rt.ruleSet},
		Reports:   &reports.Service{St: rt.st, Cfg: cfg, Reg: rt.reg, Rules: rt.ruleSet, CA: pool},
		RX:        &sipe.Service{St: rt.st, Cfg: cfg, Reg: rt.reg, Rules: rt.ruleSet},
	})
	ad := &admin.Admin{Cfg: cfg, St: rt.st, Reg: rt.reg, Faults: fe, Metrics: mx, Log: rt.log, RuleSet: rt.ruleSet, Matrix: matrix,
		Card: newCardService(rt, fe), Operator: operator, Viewer: viewer, Version: version, Commit: rt.manifest.Commit}

	tlsSOAP, err := gw.TLSConfig()
	if err != nil {
		return err
	}
	cert, err := tls.LoadX509KeyPair(filepath.Join(cfg.KeyDir, "server.pem"), filepath.Join(cfg.KeyDir, "server-key.pem"))
	if err != nil {
		return err
	}
	soapSrv := &http.Server{Addr: cfg.SOAPListen, Handler: gw.Handler(), TLSConfig: tlsSOAP, ReadHeaderTimeout: cfg.Limits.ReadHeaderTimeout,
		ReadTimeout: cfg.Limits.RequestTimeout, WriteTimeout: 2 * cfg.Limits.RequestTimeout, IdleTimeout: 60 * time.Second,
		TLSNextProto: map[string]func(*http.Server, *tls.Conn, http.Handler){}, ErrorLog: slog.NewLogLogger(rt.log.Handler(), slog.LevelWarn)}
	adminSrv := &http.Server{Addr: cfg.AdminListen, Handler: ad.Handler(), TLSConfig: &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12},
		ReadHeaderTimeout: cfg.Limits.ReadHeaderTimeout, ReadTimeout: 30 * time.Second, WriteTimeout: 3 * time.Minute, IdleTimeout: 60 * time.Second,
		ErrorLog: slog.NewLogLogger(rt.log.Handler(), slog.LevelWarn)}

	errc := make(chan error, 2)
	go func() { errc <- soapSrv.ListenAndServeTLS("", "") }()
	go func() { errc <- adminSrv.ListenAndServeTLS("", "") }()
	go func() {
		t := time.NewTicker(time.Hour)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				if err := scenarios.Cleanup(ctx, rt.st); err != nil {
					rt.log.Warn("curatare", "err", err.Error())
				}
			}
		}
	}()
	rt.log.Info("simulator pornit", "banner", admin.Banner, "profile", cfg.Profile, "soap", cfg.SOAPListen, "admin", cfg.AdminListen, "contracts_revision", rt.manifest.Commit, "rule_version", rt.set.Version)
	select {
	case <-ctx.Done():
	case err := <-errc:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	}
	sctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = soapSrv.Shutdown(sctx)
	_ = adminSrv.Shutdown(sctx)
	return nil
}

func cmdWorker() error {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	rt, err := bootstrap(ctx, true)
	if err != nil {
		return err
	}
	defer rt.st.Close()
	host, _ := os.Hostname()
	id := fmt.Sprintf("worker-%s-%d", host, os.Getpid())
	fe := &faults.Engine{St: rt.st, MaxLatency: rt.cfg.Limits.MaxFaultLatency}
	w := &reports.Worker{ID: id, St: rt.st, Cfg: rt.cfg, Reg: rt.reg, Rules: rt.ruleSet, RulesFor: rulesFor(rt.st, rt.ruleSet), Faults: fe, Log: rt.log}
	rt.log.Info("worker pornit", "worker_id", id, "rule_version", rt.set.Version)
	w.Run(ctx)
	rt.log.Info("worker oprit controlat", "worker_id", id)
	return nil
}

func newCardService(rt *runtime, fe *faults.Engine) *card.Service {
	cfg := rt.cfg
	return &card.Service{St: rt.st, Faults: fe, Log: rt.log, Cfg: card.Config{
		SessionTTL: cfg.CardSessionTTL, MaxWrongPIN: cfg.CardMaxWrongPIN, PairingTTL: cfg.CardPairingTTL,
		AllowedOrigins: cfg.CardAllowedOrigins, AllowedHosts: cfg.CardAllowedHosts, Location: cfg.Location,
	}}
}

// cmdCard runs the virtual card agent (spec 13): a local project protocol on :8090.
func cmdCard() error {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	rt, err := bootstrap(ctx, false)
	if err != nil {
		return err
	}
	defer rt.st.Close()
	cfg := rt.cfg
	cert, err := tls.LoadX509KeyPair(filepath.Join(cfg.KeyDir, "server.pem"), filepath.Join(cfg.KeyDir, "server-key.pem"))
	if err != nil {
		return err
	}
	fe := &faults.Engine{St: rt.st, MaxLatency: cfg.Limits.MaxFaultLatency}
	svc := newCardService(rt, fe)
	srv := &http.Server{Addr: cfg.CardListen, Handler: svc.Handler(), TLSConfig: &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12},
		ReadHeaderTimeout: cfg.Limits.ReadHeaderTimeout, ReadTimeout: 30 * time.Second, WriteTimeout: 60 * time.Second, IdleTimeout: 60 * time.Second,
		ErrorLog: slog.NewLogLogger(rt.log.Handler(), slog.LevelWarn)}
	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServeTLS("", "") }()
	rt.log.Info("agent card pornit", "banner", admin.Banner, "listen", cfg.CardListen, "origins", len(cfg.CardAllowedOrigins), "protocol", "local-project-v1")
	select {
	case <-ctx.Done():
	case err := <-errc:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	}
	sctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return srv.Shutdown(sctx)
}

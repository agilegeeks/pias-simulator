// Package config loads and validates runtime configuration from the environment.
// Validation happens at startup; invalid or public (non-local) URLs are rejected.
package config

import (
	"fmt"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

const (
	ProfileLocal  = "local-v1"
	ProfileStrict = "schema-strict"
)

// Limits are the configurable local request limits (spec 5.3).
type Limits struct {
	MaxBodyBytes       int64
	MaxZipDecoded      int64
	MaxUncompressed    int64
	MaxXMLDepth        int
	MaxConcurrent      int
	ReadHeaderTimeout  time.Duration
	RequestTimeout     time.Duration
	MaxFaultLatency    time.Duration
	ArtifactQuotaBytes int64
}

type Config struct {
	Profile         string
	PublicURL       string
	AdminURL        string
	CardURL         string
	Timezone        string
	Location        *time.Location
	ClockMode       string
	ClockStart      time.Time
	Scenario        string
	SessionTTL      time.Duration
	DownloadTTL     time.Duration
	ReportDelay     time.Duration
	AuthHeader      string
	DSNFile         string
	DSN             string
	KeyDir          string
	AdminTokenFile  string
	ViewerTokenFile string
	ContractsDir    string
	RulesDir        string
	FixturesDir     string

	SOAPListen  string
	AdminListen string

	// M4: virtual card agent and operator UI.
	CardListen         string
	CardAllowedOrigins []string
	CardAllowedHosts   []string
	CardSessionTTL     time.Duration // simulated time
	CardPairingTTL     time.Duration // real time
	CardMaxWrongPIN    int
	WebDir             string
	UISessionTTL       time.Duration

	LeaseDuration time.Duration
	LeaseRenew    time.Duration
	WorkerPoll    time.Duration
	RetryBackoff  []time.Duration // simulated delays after failures 1..3
	MaxAttempts   int

	AckReceived int
	AckRefused  int

	Limits Limits
}

func env(key, def string) string {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		return v
	}
	return def
}

func envDur(key string, def time.Duration) (time.Duration, error) {
	v := env(key, "")
	if v == "" {
		return def, nil
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", key, err)
	}
	return d, nil
}

func envInt(key string, def int) (int, error) {
	v := env(key, "")
	if v == "" {
		return def, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", key, err)
	}
	return n, nil
}

// Load reads the environment. It never reads secrets from the command line.
func Load() (*Config, error) {
	c := &Config{
		Profile:         env("PIAS_PROFILE", ProfileLocal),
		PublicURL:       env("PIAS_PUBLIC_URL", "https://localhost:8443"),
		AdminURL:        env("PIAS_ADMIN_URL", "https://localhost:9443"),
		CardURL:         env("PIAS_CARD_URL", "https://localhost:8090"),
		Timezone:        env("PIAS_TIMEZONE", "Europe/Bucharest"),
		ClockMode:       env("PIAS_CLOCK_MODE", "frozen"),
		Scenario:        env("PIAS_SCENARIO", "mf-baseline"),
		AuthHeader:      env("PIAS_AUTH_HEADER", "OSCP_RESPONSE"),
		DSNFile:         env("PIAS_DATABASE_DSN_FILE", "/run/pias-pki/db_dsn"),
		KeyDir:          env("PIAS_KEY_DIR", "/run/pias-pki"),
		AdminTokenFile:  env("PIAS_ADMIN_TOKEN_FILE", "/run/pias-pki/admin_operator_token"),
		ViewerTokenFile: env("PIAS_VIEWER_TOKEN_FILE", "/run/pias-pki/admin_viewer_token"),
		ContractsDir:    env("PIAS_CONTRACTS_DIR", "/opt/pias/contracts"),
		RulesDir:        env("PIAS_RULES_DIR", "/opt/pias/rules"),
		FixturesDir:     env("PIAS_FIXTURES_DIR", "/opt/pias/fixtures"),
		SOAPListen:      env("PIAS_SOAP_LISTEN", ":8443"),
		AdminListen:     env("PIAS_ADMIN_LISTEN", ":9443"),
		CardListen:      env("PIAS_CARD_LISTEN", ":8090"),
		WebDir:          env("PIAS_WEB_DIR", "/opt/pias/web"),
		MaxAttempts:     4,
		RetryBackoff:    []time.Duration{2 * time.Second, 10 * time.Second, 30 * time.Second},
	}
	var err error
	if c.Location, err = time.LoadLocation(c.Timezone); err != nil {
		return nil, fmt.Errorf("PIAS_TIMEZONE: %w", err)
	}
	start := env("PIAS_CLOCK_START", "2026-12-18T10:00:00+02:00")
	if c.ClockStart, err = time.Parse(time.RFC3339, start); err != nil {
		return nil, fmt.Errorf("PIAS_CLOCK_START: %w", err)
	}
	if c.SessionTTL, err = envDur("PIAS_SESSION_TTL", 15*time.Minute); err != nil {
		return nil, err
	}
	if c.DownloadTTL, err = envDur("PIAS_DOWNLOAD_TTL", 5*time.Minute); err != nil {
		return nil, err
	}
	if c.ReportDelay, err = envDur("PIAS_REPORT_DELAY", 2*time.Second); err != nil {
		return nil, err
	}
	if c.LeaseDuration, err = envDur("PIAS_LEASE_DURATION", 30*time.Second); err != nil {
		return nil, err
	}
	if c.LeaseRenew, err = envDur("PIAS_LEASE_RENEW", 10*time.Second); err != nil {
		return nil, err
	}
	if c.WorkerPoll, err = envDur("PIAS_WORKER_POLL", 150*time.Millisecond); err != nil {
		return nil, err
	}
	c.Limits = Limits{
		MaxBodyBytes:       32 << 20,
		MaxZipDecoded:      20 << 20,
		MaxUncompressed:    64 << 20,
		MaxXMLDepth:        128,
		MaxConcurrent:      64,
		ReadHeaderTimeout:  10 * time.Second,
		RequestTimeout:     60 * time.Second,
		MaxFaultLatency:    10 * time.Second,
		ArtifactQuotaBytes: 1 << 30,
	}
	for _, o := range []struct {
		key string
		dst *int64
	}{{"PIAS_MAX_BODY_BYTES", &c.Limits.MaxBodyBytes}, {"PIAS_MAX_ZIP_DECODED", &c.Limits.MaxZipDecoded}, {"PIAS_MAX_UNCOMPRESSED", &c.Limits.MaxUncompressed}} {
		if v := env(o.key, ""); v != "" {
			n, perr := strconv.ParseInt(v, 10, 64)
			if perr != nil {
				return nil, fmt.Errorf("%s: %w", o.key, perr)
			}
			*o.dst = n
		}
	}
	c.CardAllowedOrigins = splitCSV(env("PIAS_CARD_ALLOWED_ORIGINS", "https://localhost:3000"))
	c.CardAllowedHosts = splitCSV(env("PIAS_CARD_ALLOWED_HOSTS", "localhost:8090,127.0.0.1:8090,card:8090"))
	if c.CardSessionTTL, err = envDur("PIAS_CARD_SESSION_TTL", 5*time.Minute); err != nil {
		return nil, err
	}
	if c.CardPairingTTL, err = envDur("PIAS_CARD_PAIRING_TTL", 10*time.Minute); err != nil {
		return nil, err
	}
	if c.UISessionTTL, err = envDur("PIAS_UI_SESSION_TTL", 8*time.Hour); err != nil {
		return nil, err
	}
	if c.CardMaxWrongPIN, err = envInt("PIAS_CARD_MAX_WRONG_PIN", 3); err != nil {
		return nil, err
	}
	if c.AckReceived, err = envInt("PIAS_ACK_RECEIVED", 1); err != nil {
		return nil, err
	}
	if c.AckRefused, err = envInt("PIAS_ACK_REFUSED", 0); err != nil {
		return nil, err
	}
	if err := c.Validate(); err != nil {
		return nil, err
	}
	return c, nil
}

// Validate enforces the local-only constraints of spec 4.2.
func (c *Config) Validate() error {
	if c.Profile != ProfileLocal && c.Profile != ProfileStrict {
		return fmt.Errorf("PIAS_PROFILE: valoare necunoscuta %q (local-v1 sau schema-strict)", c.Profile)
	}
	if c.ClockMode != "frozen" && c.ClockMode != "realtime" {
		return fmt.Errorf("PIAS_CLOCK_MODE: valoare necunoscuta %q", c.ClockMode)
	}
	if strings.TrimSpace(c.AuthHeader) == "" || strings.ContainsAny(c.AuthHeader, " :\r\n") {
		return fmt.Errorf("PIAS_AUTH_HEADER invalid")
	}
	for _, kv := range [][2]string{{"PIAS_PUBLIC_URL", c.PublicURL}, {"PIAS_ADMIN_URL", c.AdminURL}, {"PIAS_CARD_URL", c.CardURL}} {
		if err := RequireLocalURL(kv[1]); err != nil {
			return fmt.Errorf("%s: %w", kv[0], err)
		}
	}
	if c.CardMaxWrongPIN < 1 || c.CardMaxWrongPIN > 10 {
		return fmt.Errorf("PIAS_CARD_MAX_WRONG_PIN trebuie sa fie intre 1 si 10")
	}
	if c.CardSessionTTL <= 0 || c.CardPairingTTL <= 0 {
		return fmt.Errorf("duratele cardului trebuie sa fie pozitive")
	}
	for _, o := range c.CardAllowedOrigins {
		if err := RequireLocalURL(o); err != nil {
			return fmt.Errorf("PIAS_CARD_ALLOWED_ORIGINS (%s): %w", o, err)
		}
		if o == "*" || strings.Contains(o, "*") {
			return fmt.Errorf("PIAS_CARD_ALLOWED_ORIGINS: wildcard interzis")
		}
	}
	return nil
}

func splitCSV(v string) []string {
	var out []string
	for _, p := range strings.Split(v, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// RequireLocalURL rejects any URL that could point outside the local test environment:
// only https, with host localhost, a loopback/private IP, or a dot-less container name.
func RequireLocalURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return err
	}
	if u.Scheme != "https" {
		return fmt.Errorf("este necesar https, nu %q", u.Scheme)
	}
	if u.User != nil || u.RawQuery != "" || (u.Path != "" && u.Path != "/") {
		return fmt.Errorf("URL-ul trebuie sa contina doar schema si gazda")
	}
	h := u.Hostname()
	if h == "" {
		return fmt.Errorf("gazda lipseste")
	}
	if ip := net.ParseIP(h); ip != nil {
		if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() {
			return nil
		}
		return fmt.Errorf("adresa IP publica %s este respinsa (simulator strict local)", h)
	}
	if h == "localhost" || !strings.Contains(h, ".") {
		return nil
	}
	if strings.HasSuffix(h, ".localhost") || strings.HasSuffix(h, ".internal") || strings.HasSuffix(h, ".local") || strings.HasSuffix(h, ".test") {
		return nil
	}
	return fmt.Errorf("gazda publica %q este respinsa (simulator strict local)", h)
}

// ReadDSN loads the DSN from its file (never from the command line).
func (c *Config) ReadDSN() error {
	if v := os.Getenv("PIAS_DATABASE_DSN"); v != "" && os.Getenv("PIAS_ALLOW_DSN_ENV") == "1" {
		c.DSN = v
		return nil
	}
	b, err := os.ReadFile(c.DSNFile)
	if err != nil {
		return fmt.Errorf("DSN: %w", err)
	}
	c.DSN = strings.TrimSpace(string(b))
	return nil
}

// ReadSecretFile reads a one-line secret file.
func ReadSecretFile(path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(b)), nil
}

// Command piasctl is the operator CLI of the PIAS simulator. It only talks to the local
// admin API (never to any external service). Tokens are read from a file, never from argv.
package main

import (
	"bytes"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

type client struct {
	base  string
	token string
	http  *http.Client
	json  bool
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "eroare:", err)
		os.Exit(1)
	}
}

func usage() error {
	return errors.New(`utilizare: piasctl [--url U] [--ca F] [--token-file F] [--json] <comanda>
  status
  scenario reset <nume> --confirm-local
  person show <alias> [--at AAAA-LL-ZZ]
  fault arm --file F.json | fault list | fault disarm <id>
  clock advance <secunde>
  jobs drain [--timeout 20s]
  report list [--file-name N]
  rx list [--state S] [--provider P] | rx show <id> | rx series [--provider P] | rx share <id> <farmacie>
  reader list | reader show <id> | reader event <id> <tip> [--card ALIAS]
    tipuri: insert remove pin_ok pin_wrong disconnect connect block reset_card network_loss network_return`)
}

func run(args []string) error {
	g := flag.NewFlagSet("piasctl", flag.ContinueOnError)
	urlF := g.String("url", envd("PIAS_ADMIN_URL", "https://localhost:9443"), "URL admin")
	caF := g.String("ca", envd("PIAS_CA_FILE", ".local/pki/ca.pem"), "CA")
	tokF := g.String("token-file", envd("PIAS_ADMIN_TOKEN_FILE", ".local/pki/admin_operator_token"), "fisier token")
	jsonF := g.Bool("json", false, "iesire JSON")
	g.SetOutput(io.Discard)
	if err := g.Parse(args); err != nil {
		return usage()
	}
	rest := g.Args()
	if len(rest) == 0 {
		return usage()
	}
	tb, err := os.ReadFile(*tokF)
	if err != nil {
		return fmt.Errorf("token indisponibil (ruleaza make init): %w", err)
	}
	ca, err := os.ReadFile(*caF)
	if err != nil {
		return fmt.Errorf("CA indisponibil: %w", err)
	}
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(ca)
	c := &client{base: strings.TrimRight(*urlF, "/"), token: strings.TrimSpace(string(tb)), json: *jsonF,
		http: &http.Client{Timeout: 3 * time.Minute, Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}}}}
	sub := func(n int) error {
		if len(rest) < n {
			return usage()
		}
		return nil
	}
	switch rest[0] {
	case "status":
		return c.show("GET", "/api/v1/status", nil, nil)
	case "scenario":
		if err := sub(3); err != nil || rest[1] != "reset" {
			return usage()
		}
		fs := flag.NewFlagSet("reset", flag.ContinueOnError)
		confirm := fs.Bool("confirm-local", false, "confirma ca este mediul local")
		if err := fs.Parse(rest[3:]); err != nil {
			return err
		}
		if !*confirm {
			return errors.New("resetarea cere --confirm-local")
		}
		gen, err := c.generation()
		if err != nil {
			return err
		}
		return c.show("POST", "/api/v1/scenarios/reset", map[string]any{"scenario": rest[2], "expected_generation": gen}, map[string]string{"Idempotency-Key": newKey()})
	case "person":
		if err := sub(3); err != nil || rest[1] != "show" {
			return usage()
		}
		fs := flag.NewFlagSet("person", flag.ContinueOnError)
		at := fs.String("at", "", "data")
		if err := fs.Parse(rest[3:]); err != nil {
			return err
		}
		p := "/api/v1/persons/" + url.PathEscape(rest[2])
		if *at != "" {
			p += "?at=" + url.QueryEscape(*at)
		}
		return c.show("GET", p, nil, nil)
	case "fault":
		if err := sub(2); err != nil {
			return err
		}
		switch rest[1] {
		case "list":
			return c.show("GET", "/api/v1/faults", nil, nil)
		case "disarm":
			if err := sub(3); err != nil {
				return err
			}
			return c.mutate("DELETE", "/api/v1/faults/"+url.PathEscape(rest[2]), nil)
		case "arm":
			fs := flag.NewFlagSet("arm", flag.ContinueOnError)
			file := fs.String("file", "", "fisier JSON")
			if err := fs.Parse(rest[2:]); err != nil {
				return err
			}
			if *file == "" {
				return errors.New("--file este obligatoriu")
			}
			b, err := os.ReadFile(*file)
			if err != nil {
				return err
			}
			var body any
			if err := json.Unmarshal(b, &body); err != nil {
				return fmt.Errorf("JSON invalid: %w", err)
			}
			return c.mutate("POST", "/api/v1/faults", body)
		}
		return usage()
	case "clock":
		if err := sub(3); err != nil || rest[1] != "advance" {
			return usage()
		}
		var n int64
		if _, err := fmt.Sscan(rest[2], &n); err != nil {
			return errors.New("secundele trebuie sa fie un intreg")
		}
		return c.mutate("POST", "/api/v1/clock/advance", map[string]any{"seconds": n})
	case "jobs":
		if err := sub(2); err != nil || rest[1] != "drain" {
			return usage()
		}
		fs := flag.NewFlagSet("drain", flag.ContinueOnError)
		to := fs.String("timeout", "20s", "timp maxim")
		if err := fs.Parse(rest[2:]); err != nil {
			return err
		}
		return c.mutate("POST", "/api/v1/jobs/drain?timeout="+url.QueryEscape(*to), map[string]any{})
	case "reader":
		if err := sub(2); err != nil {
			return err
		}
		switch rest[1] {
		case "list":
			return c.show("GET", "/api/v1/readers", nil, nil)
		case "show":
			if err := sub(3); err != nil {
				return err
			}
			return c.show("GET", "/api/v1/readers/"+url.PathEscape(rest[2]), nil, nil)
		case "event":
			if err := sub(4); err != nil {
				return err
			}
			fs := flag.NewFlagSet("event", flag.ContinueOnError)
			cardAlias := fs.String("card", "", "alias card sintetic (insert, block, reset_card)")
			if err := fs.Parse(rest[4:]); err != nil {
				return err
			}
			body := map[string]any{"type": rest[3]}
			if *cardAlias != "" {
				body["card_alias"] = *cardAlias
			}
			return c.mutate("POST", "/api/v1/readers/"+url.PathEscape(rest[2])+"/events", body)
		}
		return usage()
	case "rx":
		if err := sub(2); err != nil {
			return err
		}
		switch rest[1] {
		case "list", "series":
			fs := flag.NewFlagSet("rx", flag.ContinueOnError)
			state := fs.String("state", "", "stare")
			prov := fs.String("provider", "", "furnizor")
			if err := fs.Parse(rest[2:]); err != nil {
				return err
			}
			q := url.Values{}
			if *state != "" {
				q.Set("state", *state)
			}
			if *prov != "" {
				q.Set("provider", *prov)
			}
			p := "/api/v1/prescriptions"
			if rest[1] == "series" {
				p = "/api/v1/rx/series"
			}
			if len(q) > 0 {
				p += "?" + q.Encode()
			}
			return c.show("GET", p, nil, nil)
		case "show":
			if err := sub(3); err != nil {
				return err
			}
			return c.show("GET", "/api/v1/prescriptions/"+url.PathEscape(rest[2]), nil, nil)
		case "share":
			if err := sub(4); err != nil {
				return err
			}
			return c.mutate("POST", "/api/v1/prescriptions/"+url.PathEscape(rest[2])+"/share", map[string]any{"pharmacy": rest[3]})
		}
		return usage()
	case "report":
		if err := sub(2); err != nil || rest[1] != "list" {
			return usage()
		}
		fs := flag.NewFlagSet("rlist", flag.ContinueOnError)
		fn := fs.String("file-name", "", "nume fisier")
		if err := fs.Parse(rest[2:]); err != nil {
			return err
		}
		p := "/api/v1/reports"
		if *fn != "" {
			p += "?file_name=" + url.QueryEscape(*fn)
		}
		return c.show("GET", p, nil, nil)
	}
	return usage()
}

func envd(k, d string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return d
}

func (c *client) do(method, path string, body any, hdr map[string]string) (int, []byte, http.Header, error) {
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, c.base+path, rd)
	if err != nil {
		return 0, nil, nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return 0, nil, nil, err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	return resp.StatusCode, b, resp.Header, nil
}

func (c *client) generation() (int64, error) {
	code, b, _, err := c.do("GET", "/api/v1/status", nil, nil)
	if err != nil {
		return 0, err
	}
	if code != 200 {
		return 0, fmt.Errorf("status HTTP %d", code)
	}
	var s struct {
		Generation int64 `json:"generation"`
	}
	if err := json.Unmarshal(b, &s); err != nil {
		return 0, err
	}
	return s.Generation, nil
}

func (c *client) print(code int, b []byte) error {
	var v any
	if json.Unmarshal(b, &v) == nil {
		out, _ := json.MarshalIndent(v, "", "  ")
		b = out
	}
	fmt.Println(string(b))
	if code >= 400 {
		return fmt.Errorf("HTTP %d", code)
	}
	return nil
}

func (c *client) show(method, path string, body any, hdr map[string]string) error {
	code, b, _, err := c.do(method, path, body, hdr)
	if err != nil {
		return err
	}
	return c.print(code, b)
}

// mutate adds a fresh Idempotency-Key and the current If-Match generation.
func (c *client) mutate(method, path string, body any) error {
	gen, err := c.generation()
	if err != nil {
		return err
	}
	return c.show(method, path, body, map[string]string{"Idempotency-Key": newKey(), "If-Match": fmt.Sprintf(`"gen-%d"`, gen)})
}

func newKey() string {
	k := make([]byte, 16)
	_, _ = rand.Read(k)
	return hex.EncodeToString(k)
}

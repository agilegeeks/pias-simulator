// Package pki generates the local, synthetic PKI (CA, server and client certificates),
// the synthetic principals and the admin tokens. Everything is created inside a private
// volume; nothing here is a real credential.
package pki

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"time"
)

// Principal is a synthetic client identity (certificate + Basic credentials).
type Principal struct {
	ID          string   `json:"id"`
	Provider    string   `json:"provider"`
	Username    string   `json:"username"`
	Password    string   `json:"password"`
	Fingerprint string   `json:"fingerprint"`
	Permissions []string `json:"permissions"`
}

type Options struct {
	Dir      string
	ExtraSAN []string
	Rotate   bool
}

var basePerms = []string{"insured.read", "catalogue.read", "personalization.read", "validate", "report.send", "report.feedback"}

// M6: a prescriber and the fictional pharmacy hold disjoint SIPE permissions; the MF provider
// never gets the pharmacy role and the pharmacy never gets a prescriber or an MF permission.
var fullPerms = append(append([]string(nil), basePerms...), "rx.series", "rx.prescribe")
var pharmacyPerms = []string{"rx.pharmacy"}

func RandomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

func writePEM(path, typ string, der []byte, mode os.FileMode) error {
	return os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: typ, Bytes: der}), mode)
}

func serial() *big.Int {
	n, _ := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120))
	return n
}

// Init creates what is missing and returns the files created. Existing material is kept
// unless Rotate is set.
func Init(o Options) ([]string, error) {
	if o.Dir == "" {
		return nil, errors.New("director PKI lipsa")
	}
	if err := os.MkdirAll(o.Dir, 0o700); err != nil {
		return nil, err
	}
	var created []string
	p := func(n string) string { return filepath.Join(o.Dir, n) }
	if o.Rotate {
		ents, _ := os.ReadDir(o.Dir)
		for _, e := range ents {
			_ = os.Remove(p(e.Name()))
		}
	}
	now := time.Now().Add(-time.Hour)
	end := now.AddDate(5, 0, 0)

	var caCert *x509.Certificate
	var caKey *ecdsa.PrivateKey
	if !exists(p("ca.pem")) || !exists(p("ca-key.pem")) {
		k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			return nil, err
		}
		tpl := &x509.Certificate{SerialNumber: serial(), Subject: pkix.Name{CommonName: "PIAS Simulator Local CA (SYNTHETIC)", Organization: []string{"SIMULATOR LOCAL"}},
			NotBefore: now, NotAfter: end, IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageCRLSign}
		der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &k.PublicKey, k)
		if err != nil {
			return nil, err
		}
		kd, _ := x509.MarshalECPrivateKey(k)
		if err := writePEM(p("ca.pem"), "CERTIFICATE", der, 0o644); err != nil {
			return nil, err
		}
		if err := writePEM(p("ca-key.pem"), "EC PRIVATE KEY", kd, 0o600); err != nil {
			return nil, err
		}
		created = append(created, "ca.pem", "ca-key.pem")
	}
	caCert, caKey, err := loadCA(o.Dir)
	if err != nil {
		return nil, err
	}

	if !exists(p("server.pem")) || !exists(p("server-key.pem")) {
		k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			return nil, err
		}
		tpl := &x509.Certificate{SerialNumber: serial(), Subject: pkix.Name{CommonName: "pias.local", Organization: []string{"SIMULATOR LOCAL"}},
			NotBefore: now, NotAfter: end, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
			DNSNames: []string{"localhost", "pias", "pias-serve", "serve", "serve-strict", "card"}, IPAddresses: []net.IP{net.ParseIP("127.0.0.1"), net.ParseIP("::1")}}
		for _, s := range o.ExtraSAN {
			if ip := net.ParseIP(s); ip != nil {
				tpl.IPAddresses = append(tpl.IPAddresses, ip)
			} else {
				tpl.DNSNames = append(tpl.DNSNames, s)
			}
		}
		der, err := x509.CreateCertificate(rand.Reader, tpl, caCert, &k.PublicKey, caKey)
		if err != nil {
			return nil, err
		}
		kd, _ := x509.MarshalECPrivateKey(k)
		if err := writePEM(p("server.pem"), "CERTIFICATE", der, 0o644); err != nil {
			return nil, err
		}
		if err := writePEM(p("server-key.pem"), "EC PRIVATE KEY", kd, 0o600); err != nil {
			return nil, err
		}
		created = append(created, "server.pem", "server-key.pem")
	}

	// principals.json is reconciled, not only created: an instance initialized by an earlier
	// milestone gets the missing principals and permissions, and keeps its existing secrets.
	var existing []Principal
	if exists(p("principals.json")) {
		b, err := os.ReadFile(p("principals.json"))
		if err != nil {
			return nil, err
		}
		if err := json.Unmarshal(b, &existing); err != nil {
			return nil, err
		}
	}
	defs := []Principal{
		{ID: "sim-a", Provider: "SIM-A", Username: "sim-a", Permissions: fullPerms},
		{ID: "sim-b", Provider: "SIM-B", Username: "sim-b", Permissions: fullPerms},
		{ID: "sim-a-limited", Provider: "SIM-A", Username: "sim-a-limited", Permissions: []string{"insured.read"}},
		{ID: "sim-farm", Provider: "SIM-FARM", Username: "sim-farm", Permissions: pharmacyPerms},
	}
	changed := false
	for _, d := range defs {
		idx := -1
		for i := range existing {
			if existing[i].ID == d.ID {
				idx = i
			}
		}
		if idx >= 0 {
			for _, want := range d.Permissions {
				has := false
				for _, have := range existing[idx].Permissions {
					has = has || have == want
				}
				if !has && d.ID != "sim-a-limited" {
					existing[idx].Permissions = append(existing[idx].Permissions, want)
					changed = true
				}
			}
			continue
		}
		d.Password = "syn-" + RandomHex(12)
		k, err := rsa.GenerateKey(rand.Reader, 2048)
		if err != nil {
			return nil, err
		}
		tpl := &x509.Certificate{SerialNumber: serial(), Subject: pkix.Name{CommonName: d.ID + ".synthetic", Organization: []string{"SIMULATOR LOCAL"}},
			NotBefore: now, NotAfter: end, KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageContentCommitment, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth, x509.ExtKeyUsageEmailProtection}}
		der, err := x509.CreateCertificate(rand.Reader, tpl, caCert, &k.PublicKey, caKey)
		if err != nil {
			return nil, err
		}
		sum := sha256.Sum256(der)
		d.Fingerprint = hex.EncodeToString(sum[:])
		if err := writePEM(p(d.ID+".pem"), "CERTIFICATE", der, 0o644); err != nil {
			return nil, err
		}
		if err := writePEM(p(d.ID+"-key.pem"), "RSA PRIVATE KEY", x509.MarshalPKCS1PrivateKey(k), 0o600); err != nil {
			return nil, err
		}
		created = append(created, d.ID+".pem", d.ID+"-key.pem")
		existing = append(existing, d)
		changed = true
	}
	if changed {
		b, _ := json.MarshalIndent(existing, "", "  ")
		if err := os.WriteFile(p("principals.json"), b, 0o600); err != nil {
			return nil, err
		}
		created = append(created, "principals.json")
	}

	for _, f := range []string{"admin_operator_token", "admin_viewer_token", "db_password"} {
		if !exists(p(f)) {
			if err := os.WriteFile(p(f), []byte(RandomHex(24)), 0o600); err != nil {
				return nil, err
			}
			created = append(created, f)
		}
	}
	if !exists(p("db_dsn")) {
		pw, _ := os.ReadFile(p("db_password"))
		dsn := fmt.Sprintf("postgres://pias:%s@db:5432/pias?sslmode=disable", string(pw))
		if err := os.WriteFile(p("db_dsn"), []byte(dsn), 0o600); err != nil {
			return nil, err
		}
		created = append(created, "db_dsn")
	}
	// The runtime user (uid 10001) must read these files; the directory is private to the volume.
	ents, _ := os.ReadDir(o.Dir)
	_ = os.Chown(o.Dir, 10001, 10001)
	for _, e := range ents {
		_ = os.Chown(p(e.Name()), 10001, 10001)
	}
	return created, nil
}

func loadCA(dir string) (*x509.Certificate, *ecdsa.PrivateKey, error) {
	cb, err := os.ReadFile(filepath.Join(dir, "ca.pem"))
	if err != nil {
		return nil, nil, err
	}
	kb, err := os.ReadFile(filepath.Join(dir, "ca-key.pem"))
	if err != nil {
		return nil, nil, err
	}
	cp, _ := pem.Decode(cb)
	kp, _ := pem.Decode(kb)
	if cp == nil || kp == nil {
		return nil, nil, errors.New("PEM invalid pentru CA")
	}
	c, err := x509.ParseCertificate(cp.Bytes)
	if err != nil {
		return nil, nil, err
	}
	k, err := x509.ParseECPrivateKey(kp.Bytes)
	if err != nil {
		return nil, nil, err
	}
	return c, k, nil
}

// LoadPrincipals reads principals.json.
func LoadPrincipals(dir string) ([]Principal, error) {
	b, err := os.ReadFile(filepath.Join(dir, "principals.json"))
	if err != nil {
		return nil, err
	}
	var ps []Principal
	if err := json.Unmarshal(b, &ps); err != nil {
		return nil, err
	}
	return ps, nil
}

// Export copies the client-side material (never the CA key or the server key) to out.
func Export(dir, out string) error {
	if err := os.MkdirAll(out, 0o700); err != nil {
		return err
	}
	files := []string{"ca.pem", "principals.json", "admin_operator_token", "admin_viewer_token"}
	ps, err := LoadPrincipals(dir)
	if err != nil {
		return err
	}
	for _, pr := range ps {
		files = append(files, pr.ID+".pem", pr.ID+"-key.pem")
	}
	for _, f := range files {
		b, err := os.ReadFile(filepath.Join(dir, f))
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(out, f), b, 0o600); err != nil {
			return err
		}
	}
	return nil
}

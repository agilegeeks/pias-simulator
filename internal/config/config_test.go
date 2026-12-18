package config

import "testing"

func TestRequireLocalURL(t *testing.T) {
	ok := []string{"https://localhost:8443", "https://127.0.0.1:8443", "https://pias:8443", "https://10.1.2.3", "https://host.local:9443", "https://[::1]:8443"}
	for _, u := range ok {
		if err := RequireLocalURL(u); err != nil {
			t.Errorf("%s ar trebui acceptat: %v", u, err)
		}
	}
	bad := []string{"http://localhost:8443", "https://example.com", "https://8.8.8.8", "https://portal.cnas.ro", "https://user:pw@localhost", "https://localhost/path?x=1", "ftp://localhost", "https://", ""}
	for _, u := range bad {
		if err := RequireLocalURL(u); err == nil {
			t.Errorf("%q ar fi trebuit respins", u)
		}
	}
}

func TestLoadRejectsPublicURLsAndBadProfile(t *testing.T) {
	t.Setenv("PIAS_PUBLIC_URL", "https://pias.cnas.ro")
	if _, err := Load(); err == nil {
		t.Fatal("URL public acceptat")
	}
	t.Setenv("PIAS_PUBLIC_URL", "https://localhost:8443")
	t.Setenv("PIAS_PROFILE", "altceva")
	if _, err := Load(); err == nil {
		t.Fatal("profil necunoscut acceptat")
	}
	t.Setenv("PIAS_PROFILE", "schema-strict")
	t.Setenv("PIAS_AUTH_HEADER", "X Y")
	if _, err := Load(); err == nil {
		t.Fatal("antet invalid acceptat")
	}
	t.Setenv("PIAS_AUTH_HEADER", "OSCP_RESPONSE")
	c, err := Load()
	if err != nil || c.AuthHeader != "OSCP_RESPONSE" || c.Profile != ProfileStrict {
		t.Fatalf("incarcare: %+v %v", c, err)
	}
}

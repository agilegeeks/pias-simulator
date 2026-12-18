package auth

import "testing"

func TestPasswordHashing(t *testing.T) {
	h, err := HashPassword("sintetic-123")
	if err != nil {
		t.Fatal(err)
	}
	if !VerifyPassword(h, "sintetic-123") || VerifyPassword(h, "sintetic-124") || VerifyPassword("", "x") || VerifyPassword("garbage", "x") {
		t.Fatal("verificare parola")
	}
	h2, _ := HashPassword("sintetic-123")
	if h == h2 {
		t.Fatal("sare identica")
	}
}

func TestTokens(t *testing.T) {
	a, da := NewToken()
	b, db := NewToken()
	if a == b || len(a) < 32 || string(da) == string(db) {
		t.Fatal("token predictibil")
	}
	if string(Digest(a)) != string(da) {
		t.Fatal("digest")
	}
	s := &Session{Perms: []string{"insured.read"}}
	if !s.Can("insured.read") || s.Can("validate") {
		t.Fatal("permisiuni")
	}
}

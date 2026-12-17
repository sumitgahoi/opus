package inventory

import (
	"opus/internal/testdb"
	"testing"
)

func TestOIDCIdentityBindAndLookup(t *testing.T) {
	s, err := Open(testdb.URL(t), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	issuer := "https://id.example.com"
	if _, ok, err := s.LookupOIDCIdentity(issuer, "sub-ada"); err != nil || ok {
		t.Fatalf("empty lookup ok=%v err=%v", ok, err)
	}
	if err := s.BindOIDCIdentity(issuer, "sub-ada", "ada"); err != nil {
		t.Fatal(err)
	}
	user, ok, err := s.LookupOIDCIdentity(issuer, "sub-ada")
	if err != nil || !ok || user != "ada" {
		t.Fatalf("lookup user=%q ok=%v err=%v", user, ok, err)
	}
	if err := s.BindOIDCIdentity(issuer, "sub-ada", "ada"); err != nil {
		t.Fatalf("idempotent bind: %v", err)
	}
	if err := s.BindOIDCIdentity(issuer, "sub-ada", "bea"); err == nil {
		t.Fatal("expected subject conflict")
	}
	if err := s.BindOIDCIdentity(issuer, "sub-other", "ada"); err == nil {
		t.Fatal("expected user conflict")
	}
}

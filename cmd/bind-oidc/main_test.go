package main

import (
	"opus/internal/inventory"
	"opus/internal/testdb"
	"testing"
)

func TestBindingPlansAndIdempotency(t *testing.T) {
	s, err := inventory.Open(testdb.URL(t), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	plan := map[string]any{}
	issuer := "https://id.example.com"
	if code := reportBindPlan(s, plan, issuer, "subject", "ada", true); code != 0 {
		t.Fatal(code)
	}
	if _, ok, err := s.LookupOIDCIdentity(issuer, "subject"); err != nil || ok {
		t.Fatal("dry run wrote identity")
	}
	if code := applyBind(s, plan, issuer, "subject", "ada"); code != 0 {
		t.Fatal(code)
	}
	if code := applyBind(s, plan, issuer, "subject", "ada"); code != 0 {
		t.Fatal("retry not idempotent")
	}
	if code := reportBindPlan(s, plan, issuer, "subject", "bea", true); code == 0 {
		t.Fatal("subject rebound")
	}
	if code := reportBindPlan(s, plan, issuer, "other", "ada", true); code == 0 {
		t.Fatal("user rebound")
	}
}

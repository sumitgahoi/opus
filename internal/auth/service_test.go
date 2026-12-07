package auth

import (
	"strings"
	"testing"
	"time"
)

func testConfig(t *testing.T) Config {
	t.Helper()
	return Config{
		JWTSecret:       "test-secret-at-least-32-bytes-long!!",
		AuthMode:        "dev",
		JWTIssuer:       "opus",
		JWTAudience:     "opus-clients",
		AccessTokenTTL:  30 * 24 * time.Hour,
		AuthorizedUsers: map[string]struct{}{"ada": {}, "bea": {}},
	}
}

func TestMintDevTokenAndBearer(t *testing.T) {
	svc := New(testConfig(t))
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	svc.Now = func() time.Time { return now }

	tok, exp, err := svc.MintDevToken("ada")
	if err != nil || tok == "" {
		t.Fatalf("mint: tok=%q err=%v", tok, err)
	}
	if !exp.Equal(now.Add(30 * 24 * time.Hour)) {
		t.Fatalf("exp = %v", exp)
	}
	got, err := svc.UserFromBearer("Bearer " + tok)
	if err != nil || got != "ada" {
		t.Fatalf("bearer = %q %v", got, err)
	}
}

func TestMintDevTokenRejects(t *testing.T) {
	cfg := testConfig(t)
	svc := New(cfg)
	if _, _, err := svc.MintDevToken("eve"); err != ErrNotAllowlisted {
		t.Fatalf("allowlist: %v", err)
	}
	if _, _, err := svc.MintDevToken(""); err != ErrInvalidToken {
		t.Fatalf("empty: %v", err)
	}
	cfg.AuthMode = "production"
	svc = New(cfg)
	if _, _, err := svc.MintDevToken("ada"); err != ErrDevMintDisabled {
		t.Fatalf("disabled: %v", err)
	}
}

func TestUserFromBearerRejects(t *testing.T) {
	svc := New(testConfig(t))
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	svc.Now = func() time.Time { return now }
	tok, _, err := svc.MintDevToken("ada")
	if err != nil {
		t.Fatal(err)
	}

	if _, err := svc.UserFromBearer(""); err != ErrUnauthorized {
		t.Fatalf("empty header: %v", err)
	}
	if _, err := svc.UserFromBearer("Bearer "); err != ErrUnauthorized {
		t.Fatalf("empty token: %v", err)
	}
	if _, err := svc.UserFromBearer("Bearer " + tok + "x"); err != ErrUnauthorized {
		t.Fatalf("bad sig: %v", err)
	}

	svc.Now = func() time.Time { return now.Add(40 * 24 * time.Hour) }
	if _, err := svc.UserFromBearer("Bearer " + tok); err != ErrUnauthorized {
		t.Fatalf("expired: %v", err)
	}

	// Wrong issuer/audience: mint under other settings, verify with defaults.
	other := New(Config{
		JWTSecret:       testConfig(t).JWTSecret,
		AuthMode:        "dev",
		JWTIssuer:       "other",
		JWTAudience:     "opus-clients",
		AccessTokenTTL:  time.Hour,
		AuthorizedUsers: map[string]struct{}{"ada": {}},
	})
	other.Now = func() time.Time { return now }
	badIss, _, err := other.MintDevToken("ada")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.UserFromBearer("Bearer " + badIss); err != ErrUnauthorized {
		t.Fatalf("issuer: %v", err)
	}

	// Valid token but sub removed from allowlist after mint.
	svc2 := New(testConfig(t))
	svc2.Now = func() time.Time { return now }
	tok2, _, err := svc2.MintDevToken("ada")
	if err != nil {
		t.Fatal(err)
	}
	svc2.Config.AuthorizedUsers = map[string]struct{}{"bea": {}}
	if _, err := svc2.UserFromBearer("Bearer " + tok2); err != ErrUnauthorized {
		t.Fatalf("revoked allowlist: %v", err)
	}

	_ = strings.TrimSpace
}

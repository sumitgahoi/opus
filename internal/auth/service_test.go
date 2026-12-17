package auth_test

import (
	"errors"
	"testing"

	"opus/internal/auth"
	"opus/internal/authtest"
)

func TestUserFromBearerMapsBoundIdentity(t *testing.T) {
	ids := authtest.NewMemoryIdentities()
	if err := ids.BindOIDCIdentity(authtest.Settings().Issuer, "pocket-ada", "ada"); err != nil {
		t.Fatal(err)
	}
	svc := authtest.Service(t, ids)
	token := authtest.Mint(t, map[string]any{"sub": "pocket-ada"})
	user, err := svc.UserFromBearer("Bearer " + token)
	if err != nil || user != "ada" {
		t.Fatalf("user=%q err=%v", user, err)
	}
	user, err = svc.UserFromBearer("bearer " + token)
	if err != nil || user != "ada" {
		t.Fatalf("case-insensitive bearer: user=%q err=%v", user, err)
	}
}

func TestUserFromBearerRejectsUnboundAndDisallowed(t *testing.T) {
	ids := authtest.NewMemoryIdentities()
	svc := authtest.Service(t, ids)
	token := authtest.Mint(t, map[string]any{"sub": "pocket-ada"})
	if _, err := svc.UserFromBearer("Bearer " + token); !errors.Is(err, auth.ErrNotEnrolled) {
		t.Fatalf("unbound: %v", err)
	}
	if err := ids.BindOIDCIdentity(authtest.Settings().Issuer, "pocket-zoe", "zoe"); err != nil {
		t.Fatal(err)
	}
	svc.Config.AuthorizedUsers = map[string]struct{}{"ada": {}}
	token = authtest.Mint(t, map[string]any{"sub": "pocket-zoe"})
	if _, err := svc.UserFromBearer("Bearer " + token); !errors.Is(err, auth.ErrNotAllowlisted) {
		t.Fatalf("not allowlisted: %v", err)
	}
}

func TestResolveSessionMatchesLibraryMapping(t *testing.T) {
	ids := authtest.NewMemoryIdentities()
	_ = ids.BindOIDCIdentity(authtest.Settings().Issuer, "pocket-ada", "ada")
	svc := authtest.Service(t, ids)
	token := authtest.Mint(t, map[string]any{"sub": "pocket-ada"})
	user, err := svc.ResolveSession("Bearer " + token)
	if err != nil || user != "ada" {
		t.Fatalf("user=%q err=%v", user, err)
	}
}

func TestMalformedBearer(t *testing.T) {
	svc := authtest.Service(t, authtest.NewMemoryIdentities())
	for _, header := range []string{"", "Bearer", "Basic x", "Bearer "} {
		if _, err := svc.UserFromBearer(header); !errors.Is(err, auth.ErrUnauthorized) {
			t.Fatalf("%q: %v", header, err)
		}
	}
}

func TestConfigValidateRejectsRemovedAndInvalid(t *testing.T) {
	cfg := authtest.TestConfig()
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	cfg.AuthorizedUsers = nil
	if err := cfg.Validate(); err == nil {
		t.Fatal("empty authorized_users")
	}
}

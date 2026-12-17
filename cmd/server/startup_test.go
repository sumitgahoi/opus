package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestEnvironmentModeWiresAuthentication(t *testing.T) {
	setEnvironmentConfig(t)
	cfg, err := resolveConfig("", "")
	if err != nil {
		t.Fatal(err)
	}
	if configuredAuth(cfg, false, nil) == nil {
		t.Fatal("environment mode disabled auth")
	}
	if configuredAuth(cfg, true, nil) != nil {
		t.Fatal("inventory mode enabled user auth")
	}
}
func TestHealthUsesConfiguredAddressAndRejectsRedirect(t *testing.T) {
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:1")
	status := 200
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/health" {
			t.Error(r.URL.Path)
		}
		w.WriteHeader(status)
	}))
	defer server.Close()
	addr := strings.TrimPrefix(server.URL, "http://")
	if err := checkHealth(addr); err != nil {
		t.Fatal(err)
	}
	status = 302
	if err := checkHealth(addr); err == nil {
		t.Fatal("accepted redirect as healthy")
	}
}
func TestExplicitZeroJWKSCacheRejectedInFile(t *testing.T) {
	if _, err := parseConfig("test", strings.NewReader(validConfig+"oidc_jwks_cache_seconds=0\n")); err == nil {
		t.Fatal("accepted zero")
	}
}
func TestEnvironmentWhitespaceTrimmed(t *testing.T) {
	setEnvironmentConfig(t)
	t.Setenv("OPUS_OIDC_ISSUER", " https://id.example.org \n")
	cfg, err := resolveConfig("", "")
	if err != nil || cfg.Auth.OIDC.Issuer != "https://id.example.org" {
		t.Fatalf("%+v %v", cfg, err)
	}
}

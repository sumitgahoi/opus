package auth_test

import (
	"context"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"errors"
	"github.com/golang-jwt/jwt/v5"
	"math/big"
	"net/http"
	"net/http/httptest"
	"opus/internal/auth"
	"opus/internal/authtest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func rsaDocument(key *rsa.PrivateKey, kid, alg, use string) map[string]string {
	return map[string]string{"kty": "RSA", "kid": kid, "alg": alg, "use": use, "n": base64.RawURLEncoding.EncodeToString(key.N.Bytes()), "e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(key.E)).Bytes())}
}
func signedProviderToken(t *testing.T, key *rsa.PrivateKey, issuer, kid string, patch map[string]any) string {
	t.Helper()
	claims := jwt.MapClaims{"sub": "person", "iss": issuer, "aud": authtest.Settings().Audience, "exp": time.Now().Add(time.Hour).Unix(), "scope": "opus:access"}
	for k, v := range patch {
		claims[k] = v
	}
	token := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
	if kid != "" {
		token.Header["kid"] = kid
	}
	out, err := token.SignedString(key)
	if err != nil {
		t.Fatal(err)
	}
	return out
}
func TestProductionJWKSVerifierClaimsRotationAndMetadata(t *testing.T) {
	for _, kind := range []string{"claims", "keyless", "algorithm", "encryption", "rotation"} {
		t.Run(kind, func(t *testing.T) {
			key := authtest.RSAKey(t)
			var rotated atomic.Bool
			var issuer string
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.Contains(r.URL.Path, "openid-configuration") {
					json.NewEncoder(w).Encode(map[string]string{"issuer": issuer, "jwks_uri": issuer + "/jwks"})
					return
				}
				kid, alg, use := "known", "RS256", "sig"
				if kind == "keyless" {
					kid = ""
				}
				if kind == "algorithm" {
					alg = "RS512"
				}
				if kind == "encryption" {
					use = "enc"
				}
				keys := []map[string]string{rsaDocument(key, kid, alg, use)}
				if rotated.Load() {
					keys = append(keys, rsaDocument(key, "next", "RS256", "sig"))
				}
				json.NewEncoder(w).Encode(map[string]any{"keys": keys})
			}))
			defer server.Close()
			issuer = server.URL
			cfg := authtest.Settings()
			cfg.Issuer = issuer
			v := auth.NewPocketIDTokenVerifier(cfg)
			v.SetHTTPClient(server.Client())
			kid := "known"
			if kind == "keyless" {
				kid = ""
			}
			_, err := v.Verify(context.Background(), signedProviderToken(t, key, issuer, kid, nil))
			if kind == "algorithm" || kind == "encryption" {
				if err == nil {
					t.Fatal("accepted unusable JWK")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if kind == "rotation" {
				rotated.Store(true)
				if _, err := v.Verify(context.Background(), signedProviderToken(t, key, issuer, "next", nil)); err != nil {
					t.Fatal(err)
				}
				return
			}
			for _, patch := range []map[string]any{{"aud": "https://other.example.com"}, {"iss": "https://other.example.com"}, {"scope": "openid"}, {"exp": time.Now().Add(-time.Hour).Unix()}, {"sub": ""}} {
				if _, err := v.Verify(context.Background(), signedProviderToken(t, key, issuer, kid, patch)); !errors.Is(err, auth.ErrUnauthorized) {
					t.Fatalf("invalid claims: %v", err)
				}
			}
		})
	}
}
func TestConcurrentDiscoveryFailsSoftWithoutBlocking(t *testing.T) {
	entered := make(chan struct{})
	release := make(chan struct{})
	var issuer string
	key := authtest.RSAKey(t)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "openid-configuration") {
			close(entered)
			<-release
			json.NewEncoder(w).Encode(map[string]string{"issuer": issuer, "jwks_uri": issuer + "/jwks"})
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{rsaDocument(key, "known", "RS256", "sig")}})
	}))
	defer server.Close()
	issuer = server.URL
	cfg := authtest.Settings()
	cfg.Issuer = issuer
	v := auth.NewPocketIDTokenVerifier(cfg)
	v.SetHTTPClient(server.Client())
	token := signedProviderToken(t, key, issuer, "known", nil)
	first := make(chan error, 1)
	go func() { _, err := v.Verify(context.Background(), token); first <- err }()
	<-entered
	second := make(chan error, 1)
	go func() { _, err := v.Verify(context.Background(), token); second <- err }()
	select {
	case err := <-second:
		if !errors.Is(err, auth.ErrOIDCUnavailable) {
			close(release)
			t.Fatalf("concurrent refresh: %v", err)
		}
	case <-time.After(time.Second):
		close(release)
		t.Fatal("cache mutex blocked behind discovery")
	}
	close(release)
	if err := <-first; err != nil {
		t.Fatal(err)
	}
}

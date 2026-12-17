package auth_test

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"errors"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"opus/internal/auth"
	"opus/internal/authtest"
)

func TestStaticVerifierAcceptsAudienceArrayAndScopes(t *testing.T) {
	v := authtest.Verifier(t)
	token := authtest.Mint(t, map[string]any{
		"sub": "pocket-ada",
		"aud": []string{authtest.Settings().Audience, authtest.Settings().Issuer},
	})
	claims, err := v.Verify(context.Background(), token)
	if err != nil || claims.Subject != "pocket-ada" {
		t.Fatalf("got %#v err=%v", claims, err)
	}
}

func TestStaticVerifierRejectsBadClaims(t *testing.T) {
	v := authtest.Verifier(t)
	cases := []struct {
		name   string
		claims map[string]any
	}{
		{"wrong audience", map[string]any{"sub": "pocket-ada", "aud": "https://ledger.example.com"}},
		{"client id only audience", map[string]any{"sub": "pocket-ada", "aud": "3697bc3f-4fe6-4692-ad8e-64cae2e4162e"}},
		{"missing permission", map[string]any{"sub": "pocket-ada", "scope": "openid", "scp": []string{"openid"}}},
		{"service subject", map[string]any{"sub": "client-abc"}},
		{"wrong issuer", map[string]any{"sub": "pocket-ada", "iss": "https://evil.example"}},
		{"expired", map[string]any{"sub": "pocket-ada", "exp": time.Now().Add(-time.Hour).Unix()}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			token := authtest.Mint(t, tc.claims)
			if _, err := v.Verify(context.Background(), token); !errors.Is(err, auth.ErrUnauthorized) {
				t.Fatalf("err=%v", err)
			}
		})
	}
}

func TestStaticVerifierRejectsAlgorithms(t *testing.T) {
	v := authtest.Verifier(t)
	for _, alg := range []string{"none", "HS256"} {
		header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"` + alg + `","typ":"JWT"}`))
		payload := base64.RawURLEncoding.EncodeToString([]byte(`{"sub":"pocket-ada","iss":"https://id.example.com","aud":"https://opus.example.com","exp":4102444800}`))
		token := header + "." + payload + ".x"
		if _, err := v.Verify(context.Background(), token); !errors.Is(err, auth.ErrUnauthorized) {
			t.Fatalf("alg %s: err=%v", alg, err)
		}
	}
}

func TestPocketIDVerifierUnknownKidBounded(t *testing.T) {
	key := authtest.RSAKey(t)
	var discoveryHits atomic.Int32
	var jwksHits atomic.Int32
	var serverURL string
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/.well-known/openid-configuration"):
			discoveryHits.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]string{
				"issuer":   serverURL,
				"jwks_uri": serverURL + "/jwks",
			})
		case strings.HasSuffix(r.URL.Path, "/jwks"):
			jwksHits.Add(1)
			n := base64.RawURLEncoding.EncodeToString(key.N.Bytes())
			e := base64.RawURLEncoding.EncodeToString(big.NewInt(int64(key.E)).Bytes())
			_ = json.NewEncoder(w).Encode(map[string]any{
				"keys": []map[string]string{{
					"kty": "RSA", "kid": "known", "alg": "RS256", "n": n, "e": e,
				}},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	serverURL = server.URL

	settings := authtest.Settings()
	settings.Issuer = server.URL
	settings.JWKSCacheSeconds = 60
	verifier := auth.NewPocketIDTokenVerifier(settings)
	verifier.SetHTTPClient(server.Client())

	mintUnknown := func() string {
		token := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{
			"sub":   "pocket-ada",
			"iss":   server.URL,
			"aud":   []string{settings.Audience},
			"exp":   time.Now().Add(time.Hour).Unix(),
			"iat":   time.Now().Unix(),
			"scope": "opus:access",
			"scp":   []string{"opus:access"},
		})
		token.Header["kid"] = "missing-kid"
		signed, err := token.SignedString(key)
		if err != nil {
			t.Fatal(err)
		}
		return signed
	}

	if _, err := verifier.Verify(context.Background(), mintUnknown()); !errors.Is(err, auth.ErrUnauthorized) {
		t.Fatalf("first unknown kid: %v", err)
	}
	firstDiscovery := discoveryHits.Load()
	firstJWKS := jwksHits.Load()
	if firstDiscovery < 1 || firstJWKS < 1 {
		t.Fatalf("expected discovery/jwks fetch, got %d/%d", firstDiscovery, firstJWKS)
	}
	for i := 0; i < 5; i++ {
		if _, err := verifier.Verify(context.Background(), mintUnknown()); !errors.Is(err, auth.ErrUnauthorized) {
			t.Fatalf("repeat %d: %v", i, err)
		}
	}
	if discoveryHits.Load() > firstDiscovery+1 || jwksHits.Load() > firstJWKS+1 {
		t.Fatalf("unknown kid stampeded discovery/jwks: discovery %d→%d jwks %d→%d",
			firstDiscovery, discoveryHits.Load(), firstJWKS, jwksHits.Load())
	}
}

func TestPocketIDVerifierOutageIsUnavailable(t *testing.T) {
	settings := authtest.Settings()
	settings.Issuer = "https://127.0.0.1:1"
	settings.HTTPTimeoutSeconds = 0.2
	verifier := auth.NewPocketIDTokenVerifier(settings)
	other, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	token := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{
		"sub":   "pocket-ada",
		"iss":   settings.Issuer,
		"aud":   []string{settings.Audience},
		"exp":   time.Now().Add(time.Hour).Unix(),
		"scope": "opus:access",
	})
	token.Header["kid"] = "x"
	signed, err := token.SignedString(other)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := verifier.Verify(context.Background(), signed); !errors.Is(err, auth.ErrOIDCUnavailable) {
		t.Fatalf("err=%v", err)
	}
}

func TestOIDCSettingsValidation(t *testing.T) {
	good := authtest.Settings()
	if err := good.Validate(); err != nil {
		t.Fatal(err)
	}
	badIssuer := good
	badIssuer.Issuer = "http://id.example"
	if err := badIssuer.Validate(); err == nil {
		t.Fatal("accepted http issuer")
	}
	badPerm := good
	badPerm.RequiredPermission = "opus access"
	if err := badPerm.Validate(); err == nil {
		t.Fatal("accepted spaced permission")
	}
}

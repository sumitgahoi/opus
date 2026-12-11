package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

const testSecret = "test-secret-at-least-32-bytes-long!!"

func testConfig() Config {
	return Config{JWTSecret: testSecret, AuthMode: "dev", AuthorizedUsers: map[string]struct{}{"ada": {}, "bea": {}}}
}

func TestMintDevTokenAndBearer(t *testing.T) {
	svc := New(testConfig())
	now := time.Unix(1767323045, 0)
	svc.Now = func() time.Time { return now }
	token, exp, err := svc.MintDevToken("ada")
	if err != nil {
		t.Fatal(err)
	}
	if exp.Unix() != 1769915045 {
		t.Fatalf("expiry = %v", exp)
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		t.Fatal("expected compact JWT")
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		t.Fatal(err)
	}
	var claims map[string]any
	if err := json.Unmarshal(raw, &claims); err != nil {
		t.Fatal(err)
	}
	if claims["sub"] != "ada" || claims["iss"] != "opus" || claims["aud"] != "opus-clients" || claims["iat"] != float64(1767323045) || claims["exp"] != float64(1769915045) {
		t.Fatal("incorrect JWT claims")
	}
	mac := hmac.New(sha256.New, []byte(testSecret))
	mac.Write([]byte(parts[0] + "." + parts[1]))
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil || !hmac.Equal(sig, mac.Sum(nil)) {
		t.Fatal("incorrect HS256 signature")
	}
	for _, prefix := range []string{"Bearer ", "bearer "} {
		user, err := svc.UserFromBearer(prefix + token)
		if err != nil || user != "ada" {
			t.Fatalf("bearer user=%q err=%v", user, err)
		}
	}
	svc.Now = func() time.Time { return exp }
	if _, err := svc.UserFromBearer("Bearer " + token); err != ErrUnauthorized {
		t.Fatalf("expiry boundary: %v", err)
	}
}

func TestMintDevTokenRejects(t *testing.T) {
	svc := New(testConfig())
	for _, user := range []string{"", " ", "\t"} {
		if _, _, err := svc.MintDevToken(user); err != ErrInvalidToken {
			t.Fatalf("empty user: %v", err)
		}
	}
	if _, _, err := svc.MintDevToken("eve"); err != ErrNotAllowlisted {
		t.Fatalf("allowlist: %v", err)
	}
	svc.Config.AuthMode = "production"
	if _, _, err := svc.MintDevToken("ada"); err != ErrDevMintDisabled {
		t.Fatalf("disabled: %v", err)
	}
}

func rawToken(t *testing.T, algorithm, secret string, claims map[string]any) string {
	t.Helper()
	header, err := json.Marshal(map[string]string{"alg": algorithm, "typ": "JWT"})
	if err != nil {
		t.Fatal(err)
	}
	payload, err := json.Marshal(claims)
	if err != nil {
		t.Fatal(err)
	}
	signed := base64.RawURLEncoding.EncodeToString(header) + "." + base64.RawURLEncoding.EncodeToString(payload)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(signed))
	return signed + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func TestBearerValidatesClaimsAndSignature(t *testing.T) {
	svc := New(testConfig())
	svc.Now = func() time.Time { return time.Unix(1000, 0) }
	valid := func() map[string]any {
		return map[string]any{"sub": "ada", "iss": "opus", "aud": "opus-clients", "iat": 900, "exp": 1100}
	}
	token := rawToken(t, "HS256", testSecret, valid())
	if user, err := svc.UserFromBearer("Bearer " + token); err != nil || user != "ada" {
		t.Fatalf("external token: %q %v", user, err)
	}
	tests := []struct {
		name, field string
		value       any
		remove      bool
	}{
		{name: "missing sub", field: "sub", remove: true},
		{name: "missing issuer", field: "iss", remove: true},
		{name: "missing audience", field: "aud", remove: true},
		{name: "missing issued time", field: "iat", remove: true},
		{name: "missing expiry", field: "exp", remove: true},
		{name: "wrong issuer", field: "iss", value: "elsewhere"},
		{name: "wrong audience", field: "aud", value: "elsewhere"},
		{name: "unlisted subject", field: "sub", value: "eve"},
		{name: "nonstring subject", field: "sub", value: 123},
		{name: "null issued time", field: "iat", value: nil},
		{name: "future issued time", field: "iat", value: 1001},
		{name: "expiry boundary", field: "exp", value: 1000},
		{name: "expired", field: "exp", value: 999},
		{name: "nonnumeric expiry", field: "exp", value: "1100"},
		{name: "future not before", field: "nbf", value: 1001},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			claims := valid()
			if tt.remove {
				delete(claims, tt.field)
			} else {
				claims[tt.field] = tt.value
			}
			if _, err := svc.UserFromBearer("Bearer " + rawToken(t, "HS256", testSecret, claims)); err != ErrUnauthorized {
				t.Fatalf("accepted invalid claims: %v", err)
			}
		})
	}
	for _, header := range []string{"", "Bearer ", "Basic " + token, "Bearer opaque-session-token", "Bearer a.b.c", "Bearer " + token + ".extra", "Bearer " + rawToken(t, "none", testSecret, valid()), "Bearer " + rawToken(t, "RS256", testSecret, valid()), "Bearer " + rawToken(t, "HS256", "different-secret", valid())} {
		if _, err := svc.UserFromBearer(header); err != ErrUnauthorized {
			t.Fatalf("accepted invalid bearer: %v", err)
		}
	}
	parts := strings.Split(token, ".")
	changed, _ := json.Marshal(map[string]any{"sub": "bea", "iss": "opus", "aud": "opus-clients", "iat": 900, "exp": 1100})
	parts[1] = base64.RawURLEncoding.EncodeToString(changed)
	if _, err := svc.UserFromBearer("Bearer " + strings.Join(parts, ".")); err != ErrUnauthorized {
		t.Fatal("accepted tampered payload")
	}
	delete(svc.Config.AuthorizedUsers, "ada")
	if _, err := svc.UserFromBearer("Bearer " + token); err != ErrUnauthorized {
		t.Fatal("accepted removed user")
	}
}

func TestCustomIssuerAudienceAndDisabledMintVerification(t *testing.T) {
	cfg := testConfig()
	cfg.JWTIssuer = "my-opus"
	cfg.JWTAudience = "my-clients"
	svc := New(cfg)
	token, _, err := svc.MintDevToken("ada")
	if err != nil {
		t.Fatal(err)
	}
	svc.Config.AuthMode = "production"
	if _, err := svc.UserFromBearer("Bearer " + token); err != nil {
		t.Fatal(err)
	}
	if _, err := New(testConfig()).UserFromBearer("Bearer " + token); err != ErrUnauthorized {
		t.Fatal("accepted custom claims with default settings")
	}
}

func TestWeakSecretFailsClosed(t *testing.T) {
	for _, secret := range []string{"", "short"} {
		cfg := testConfig()
		cfg.JWTSecret = secret
		svc := New(cfg)
		if _, _, err := svc.MintDevToken("ada"); err == nil {
			t.Fatal("minted with weak secret")
		}
		token := rawToken(t, "HS256", secret, map[string]any{"sub": "ada", "iss": "opus", "aud": "opus-clients", "iat": 1, "exp": 4102444800})
		if _, err := svc.UserFromBearer("Bearer " + token); err != ErrUnauthorized {
			t.Fatal("verified with weak secret")
		}
	}
}

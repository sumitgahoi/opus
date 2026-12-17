package auth

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

var (
	ErrOIDCUnavailable = errors.New("identity provider unavailable")
)

var allowedAlgorithms = map[string]struct{}{
	"RS256": {}, "RS384": {}, "RS512": {},
	"ES256": {}, "ES384": {}, "ES512": {},
	"EdDSA": {},
}

// AccessTokenClaims are the Pocket ID API access-token fields Opus relies on.
type AccessTokenClaims struct {
	Issuer    string   `json:"iss"`
	Subject   string   `json:"sub"`
	Audience  audience `json:"aud"`
	ExpiresAt int64    `json:"exp"`
	IssuedAt  *int64   `json:"iat,omitempty"`
	Scope     string   `json:"scope,omitempty"`
	Scp       []string `json:"scp,omitempty"`
	ClientID  string   `json:"client_id,omitempty"`
}

func (c AccessTokenClaims) audiences() []string {
	return c.Audience.values()
}

func (c AccessTokenClaims) scopes() map[string]struct{} {
	out := make(map[string]struct{})
	for _, part := range strings.Fields(c.Scope) {
		out[part] = struct{}{}
	}
	for _, part := range c.Scp {
		if part != "" {
			out[part] = struct{}{}
		}
	}
	return out
}

type audience []string

func (a *audience) UnmarshalJSON(b []byte) error {
	var one string
	if err := json.Unmarshal(b, &one); err == nil {
		*a = []string{one}
		return nil
	}
	var many []string
	if err := json.Unmarshal(b, &many); err != nil {
		return err
	}
	*a = many
	return nil
}

func (a audience) values() []string {
	return []string(a)
}

// TokenVerifier verifies Pocket ID access tokens.
type TokenVerifier interface {
	Verify(ctx context.Context, token string) (AccessTokenClaims, error)
}

// OIDCSettings are required OIDC verification parameters.
type OIDCSettings struct {
	Issuer             string
	Audience           string
	RequiredPermission string
	JWKSCacheSeconds   int
	HTTPTimeoutSeconds float64
}

func (s OIDCSettings) Validate() error {
	if err := validateHTTPSOrigin(s.Issuer, "oidc_issuer"); err != nil {
		return err
	}
	if err := validateHTTPSURI(s.Audience, "oidc_audience"); err != nil {
		return err
	}
	if s.RequiredPermission == "" || strings.ContainsAny(s.RequiredPermission, " \t\n") {
		return errors.New("oidc_required_permission must be a single non-empty token")
	}
	if s.JWKSCacheSeconds != 0 && s.JWKSCacheSeconds < 60 {
		return errors.New("oidc_jwks_cache_seconds must be at least 60")
	}
	return nil
}

func (s OIDCSettings) cacheTTL() time.Duration {
	sec := s.JWKSCacheSeconds
	if sec == 0 {
		sec = 3600
	}
	return time.Duration(sec) * time.Second
}

func (s OIDCSettings) httpTimeout() time.Duration {
	if s.HTTPTimeoutSeconds <= 0 {
		return 10 * time.Second
	}
	return time.Duration(s.HTTPTimeoutSeconds * float64(time.Second))
}

func validateHTTPSOrigin(raw, name string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.Path != "" && u.Path != "/" || u.RawQuery != "" || u.Fragment != "" {
		return fmt.Errorf("%s must be an https origin with no path", name)
	}
	return nil
}

func validateHTTPSURI(raw, name string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return fmt.Errorf("%s must be an https URI with a host", name)
	}
	return nil
}

// PocketIDTokenVerifier verifies access tokens using discovery + JWKS from settings.Issuer only.
type PocketIDTokenVerifier struct {
	settings OIDCSettings
	client   *http.Client

	refreshMu           sync.Mutex
	mu                  sync.Mutex
	keys                map[string]crypto.PublicKey
	fetchedAt           time.Time
	lastForcedRefreshAt time.Time
	jwksURI             string
}

func NewPocketIDTokenVerifier(settings OIDCSettings) *PocketIDTokenVerifier {
	return &PocketIDTokenVerifier{
		settings: settings,
		client:   &http.Client{Timeout: settings.httpTimeout()},
		keys:     make(map[string]crypto.PublicKey),
	}
}

// SetHTTPClient replaces the discovery/JWKS client (tests inject httptest TLS clients).
func (v *PocketIDTokenVerifier) SetHTTPClient(client *http.Client) {
	if client == nil {
		return
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	v.client = client
}

func (v *PocketIDTokenVerifier) Verify(ctx context.Context, token string) (AccessTokenClaims, error) {
	parser := jwt.NewParser(jwt.WithoutClaimsValidation())
	unverified, _, err := parser.ParseUnverified(token, jwt.MapClaims{})
	if err != nil {
		return AccessTokenClaims{}, ErrUnauthorized
	}
	alg, _ := unverified.Header["alg"].(string)
	if _, ok := allowedAlgorithms[alg]; !ok {
		return AccessTokenClaims{}, ErrUnauthorized
	}
	kid, _ := unverified.Header["kid"].(string)

	key, err := v.signingKey(ctx, kid)
	if err != nil {
		return AccessTokenClaims{}, err
	}

	if jwk, ok := key.(jwkSigningKey); ok {
		if jwk.algorithm != "" && jwk.algorithm != alg {
			return AccessTokenClaims{}, ErrUnauthorized
		}
		key = jwk.key
	}
	claims := jwt.MapClaims{}
	parsed, err := jwt.ParseWithClaims(token, claims, func(t *jwt.Token) (any, error) {
		if t.Method == nil || t.Method.Alg() != alg {
			return nil, ErrUnauthorized
		}
		return key, nil
	}, jwt.WithValidMethods([]string{alg}), jwt.WithIssuer(strings.TrimRight(v.settings.Issuer, "/")), jwt.WithExpirationRequired())
	if err != nil || !parsed.Valid {
		return AccessTokenClaims{}, ErrUnauthorized
	}

	raw, err := json.Marshal(claims)
	if err != nil {
		return AccessTokenClaims{}, ErrUnauthorized
	}
	var out AccessTokenClaims
	if err := json.Unmarshal(raw, &out); err != nil {
		return AccessTokenClaims{}, ErrUnauthorized
	}
	if out.Subject == "" || out.Issuer == "" || out.ExpiresAt == 0 || len(out.Audience) == 0 {
		return AccessTokenClaims{}, ErrUnauthorized
	}
	if !containsString(out.audiences(), v.settings.Audience) {
		return AccessTokenClaims{}, ErrUnauthorized
	}
	if _, ok := out.scopes()[v.settings.RequiredPermission]; !ok {
		return AccessTokenClaims{}, ErrUnauthorized
	}
	if strings.HasPrefix(out.Subject, "client-") {
		return AccessTokenClaims{}, ErrUnauthorized
	}
	return out, nil
}

func (v *PocketIDTokenVerifier) signingKey(ctx context.Context, kid string) (crypto.PublicKey, error) {
	keys, err := v.keysFresh(ctx, false)
	if err != nil {
		return nil, err
	}
	if kid != "" {
		if key, ok := keys[kid]; ok {
			return key, nil
		}
	} else if len(keys) == 1 {
		for _, key := range keys {
			return key, nil
		}
	}

	if !v.allowForcedRefresh() {
		return nil, ErrUnauthorized
	}
	keys, err = v.keysFresh(ctx, true)
	if err != nil {
		return nil, err
	}
	if kid != "" {
		if key, ok := keys[kid]; ok {
			return key, nil
		}
		return nil, ErrUnauthorized
	}
	if len(keys) == 1 {
		for _, key := range keys {
			return key, nil
		}
	}
	return nil, ErrUnauthorized
}

func (v *PocketIDTokenVerifier) allowForcedRefresh() bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	now := time.Now()
	if now.Sub(v.lastForcedRefreshAt) < v.settings.cacheTTL() {
		return false
	}
	v.lastForcedRefreshAt = now
	return true
}

func (v *PocketIDTokenVerifier) keysFresh(ctx context.Context, force bool) (map[string]crypto.PublicKey, error) {
	v.mu.Lock()
	stale := force || v.fetchedAt.IsZero() || time.Since(v.fetchedAt) >= v.settings.cacheTTL() || len(v.keys) == 0
	keys := copyKeyMap(v.keys)
	v.mu.Unlock()
	if !stale {
		return keys, nil
	}
	if !v.refreshMu.TryLock() {
		return nil, ErrOIDCUnavailable
	}
	defer v.refreshMu.Unlock()
	uri, err := v.resolveJWKSURILocked(ctx)
	if err != nil {
		return nil, err
	}
	keys, err = v.fetchJWKS(ctx, uri)
	if err != nil {
		return nil, err
	}
	v.mu.Lock()
	v.keys = keys
	v.fetchedAt = time.Now()
	v.jwksURI = uri
	v.mu.Unlock()
	return copyKeyMap(keys), nil
}

func (v *PocketIDTokenVerifier) resolveJWKSURILocked(ctx context.Context) (string, error) {
	issuer := strings.TrimRight(v.settings.Issuer, "/")
	discoveryURL := issuer + "/.well-known/openid-configuration"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, discoveryURL, nil)
	if err != nil {
		return "", ErrOIDCUnavailable
	}
	res, err := v.client.Do(req)
	if err != nil {
		return "", ErrOIDCUnavailable
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return "", ErrOIDCUnavailable
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return "", ErrOIDCUnavailable
	}
	var doc struct {
		Issuer  string `json:"issuer"`
		JWKSURI string `json:"jwks_uri"`
	}
	if err := json.Unmarshal(body, &doc); err != nil {
		return "", ErrOIDCUnavailable
	}
	if strings.TrimRight(doc.Issuer, "/") != issuer {
		return "", ErrOIDCUnavailable
	}
	if !strings.HasPrefix(doc.JWKSURI, "https://") {
		return "", ErrOIDCUnavailable
	}
	return doc.JWKSURI, nil
}

func (v *PocketIDTokenVerifier) fetchJWKS(ctx context.Context, jwksURI string) (map[string]crypto.PublicKey, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, jwksURI, nil)
	if err != nil {
		return nil, ErrOIDCUnavailable
	}
	res, err := v.client.Do(req)
	if err != nil {
		return nil, ErrOIDCUnavailable
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, ErrOIDCUnavailable
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return nil, ErrOIDCUnavailable
	}
	var doc struct {
		Keys []json.RawMessage `json:"keys"`
	}
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, ErrOIDCUnavailable
	}
	out := make(map[string]crypto.PublicKey)
	for _, raw := range doc.Keys {
		kid, key, err := parseJWK(raw)
		if err != nil || key == nil {
			continue
		}

		var metadata struct {
			Use string `json:"use"`
			Alg string `json:"alg"`
		}
		if json.Unmarshal(raw, &metadata) != nil || (metadata.Use != "" && metadata.Use != "sig") {
			continue
		}
		if metadata.Alg != "" {
			if _, ok := allowedAlgorithms[metadata.Alg]; !ok {
				continue
			}
		}
		if _, exists := out[kid]; exists {
			return nil, ErrOIDCUnavailable
		}
		out[kid] = jwkSigningKey{key: key, algorithm: metadata.Alg}
	}
	if len(out) == 0 {
		return nil, ErrOIDCUnavailable
	}
	return out, nil
}

func parseJWK(raw json.RawMessage) (string, crypto.PublicKey, error) {
	var meta struct {
		Kty string `json:"kty"`
		Kid string `json:"kid"`
		Alg string `json:"alg"`
		Crv string `json:"crv"`
		N   string `json:"n"`
		E   string `json:"e"`
		X   string `json:"x"`
		Y   string `json:"y"`
	}
	if err := json.Unmarshal(raw, &meta); err != nil {
		return "", nil, err
	}
	switch meta.Kty {
	case "RSA":
		nBytes, err := base64.RawURLEncoding.DecodeString(meta.N)
		if err != nil {
			return "", nil, err
		}
		eBytes, err := base64.RawURLEncoding.DecodeString(meta.E)
		if err != nil {
			return "", nil, err
		}
		var eInt int
		for _, b := range eBytes {
			eInt = eInt<<8 + int(b)
		}
		return meta.Kid, &rsa.PublicKey{N: new(big.Int).SetBytes(nBytes), E: eInt}, nil
	case "EC":
		xBytes, err := base64.RawURLEncoding.DecodeString(meta.X)
		if err != nil {
			return "", nil, err
		}
		yBytes, err := base64.RawURLEncoding.DecodeString(meta.Y)
		if err != nil {
			return "", nil, err
		}
		var curve elliptic.Curve
		switch meta.Crv {
		case "P-256":
			curve = elliptic.P256()
		case "P-384":
			curve = elliptic.P384()
		case "P-521":
			curve = elliptic.P521()
		default:
			return "", nil, errors.New("unsupported curve")
		}
		return meta.Kid, &ecdsa.PublicKey{Curve: curve, X: new(big.Int).SetBytes(xBytes), Y: new(big.Int).SetBytes(yBytes)}, nil
	case "OKP":
		if meta.Crv != "Ed25519" {
			return "", nil, errors.New("unsupported OKP curve")
		}
		xBytes, err := base64.RawURLEncoding.DecodeString(meta.X)
		if err != nil {
			return "", nil, err
		}
		if len(xBytes) != ed25519.PublicKeySize {
			return "", nil, errors.New("invalid Ed25519 key")
		}
		return meta.Kid, ed25519.PublicKey(xBytes), nil
	default:
		return "", nil, errors.New("unsupported kty")
	}
}

func copyKeyMap(in map[string]crypto.PublicKey) map[string]crypto.PublicKey {
	out := make(map[string]crypto.PublicKey, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func containsString(list []string, want string) bool {
	for _, v := range list {
		if v == want {
			return true
		}
	}
	return false
}

// StaticKeyTokenVerifier verifies with a fixed public key (tests; no network).
type StaticKeyTokenVerifier struct {
	PublicKey  crypto.PublicKey
	Settings   OIDCSettings
	Algorithms map[string]struct{}
}

func (v StaticKeyTokenVerifier) Verify(ctx context.Context, token string) (AccessTokenClaims, error) {
	_ = ctx
	algs := v.Algorithms
	if len(algs) == 0 {
		algs = map[string]struct{}{"RS256": {}}
	}
	parser := jwt.NewParser(jwt.WithoutClaimsValidation())
	unverified, _, err := parser.ParseUnverified(token, jwt.MapClaims{})
	if err != nil {
		return AccessTokenClaims{}, ErrUnauthorized
	}
	alg, _ := unverified.Header["alg"].(string)
	if _, ok := allowedAlgorithms[alg]; !ok {
		return AccessTokenClaims{}, ErrUnauthorized
	}
	if _, ok := algs[alg]; !ok {
		return AccessTokenClaims{}, ErrUnauthorized
	}
	claims := jwt.MapClaims{}
	parsed, err := jwt.ParseWithClaims(token, claims, func(t *jwt.Token) (any, error) {
		return v.PublicKey, nil
	}, jwt.WithValidMethods([]string{alg}), jwt.WithIssuer(strings.TrimRight(v.Settings.Issuer, "/")), jwt.WithExpirationRequired())
	if err != nil || !parsed.Valid {
		return AccessTokenClaims{}, ErrUnauthorized
	}
	raw, err := json.Marshal(claims)
	if err != nil {
		return AccessTokenClaims{}, ErrUnauthorized
	}
	var out AccessTokenClaims
	if err := json.Unmarshal(raw, &out); err != nil {
		return AccessTokenClaims{}, ErrUnauthorized
	}
	if out.Subject == "" || out.Issuer == "" || out.ExpiresAt == 0 || len(out.Audience) == 0 {
		return AccessTokenClaims{}, ErrUnauthorized
	}
	if !containsString(out.audiences(), v.Settings.Audience) {
		return AccessTokenClaims{}, ErrUnauthorized
	}
	if _, ok := out.scopes()[v.Settings.RequiredPermission]; !ok {
		return AccessTokenClaims{}, ErrUnauthorized
	}
	if strings.HasPrefix(out.Subject, "client-") {
		return AccessTokenClaims{}, ErrUnauthorized
	}
	return out, nil
}

type jwkSigningKey struct {
	key       crypto.PublicKey
	algorithm string
}

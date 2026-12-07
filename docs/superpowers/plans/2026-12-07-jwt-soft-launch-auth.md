# Soft-launch JWT Auth Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Replace Apple/Google IdP sign-in with finance-server-shaped HS256 JWT soft-launch auth while keeping the Go + SQLite Opus server.

**Architecture:** `internal/auth` mints and verifies HS256 JWTs (`sub`/`iss`/`aud`/`iat`/`exp`). `POST /auth/dev/token` mints only when `auth_mode=dev`. Library routes verify `Authorization: Bearer` locally with no session table. Config rejects removed Apple/Google keys.

**Tech Stack:** Go 1.26, stdlib `crypto/hmac` + `sha256` for HS256, `net/http`, SQLite inventory store unchanged.

## Global Constraints

- Product rules live in `REQUIREMENTS.md` (Authentication section already updated).
- Do not modify, retag, move, or delete source music.
- Do not drop the existing `sessions` table (leave orphan rows/table if present).
- Do not log `jwt_secret` or access tokens.
- Prefer Go standard library; do not add a JWT dependency.
- Run `gofmt`, `go test ./...`, and `go vet ./...` when applicable.
- Keep inventory/sync behavior untouched.
- Do not mix unrelated working-tree WIP into auth commits.

## File map

| File | Responsibility |
|---|---|
| `internal/auth/jwt.go` | Parse JWT; HS256 sign + verify; claim helpers |
| `internal/auth/service.go` | Config, mint, Bearer verify, allowlist |
| `internal/auth/service_test.go` | Unit tests for mint/verify |
| `internal/auth/jwks.go` | **Delete** (IdP JWKS) |
| `internal/auth/session.go` | **Delete** (opaque sessions; do not DROP TABLE in DB) |
| `cmd/server/config.go` | Parse `jwt_secret`, `auth_mode`, issuer/audience |
| `cmd/server/config_test.go` | Config accept/reject cases |
| `cmd/server/main.go` | Construct auth without Sessions |
| `internal/web/server.go` | `POST /auth/dev/token`; remove Apple/Google routes |
| `internal/web/server_test.go` | HTTP auth tests; bearer helpers |
| `deploy/opus.conf` | Template keys for soft-launch JWT |

---

### Task 1: HS256 mint and verify in `internal/auth`

**Files:**
- Modify: `internal/auth/jwt.go`
- Modify: `internal/auth/service.go`
- Modify: `internal/auth/service_test.go`
- Delete: `internal/auth/jwks.go`
- Delete: `internal/auth/session.go`

**Interfaces:**
- Consumes: none (first task)
- Produces:
  - `type Config struct { JWTSecret string; AuthMode string; JWTIssuer string; JWTAudience string; AuthorizedUsers map[string]struct{}; AccessTokenTTL time.Duration }`
  - `func New(cfg Config) *Service`
  - `func (s *Service) MintDevToken(userID string) (accessToken string, expiresAt time.Time, err error)`
  - `func (s *Service) UserFromBearer(header string) (userID string, err error)`
  - Errors: `ErrUnauthorized`, `ErrNotAllowlisted`, `ErrDevMintDisabled`, `ErrInvalidToken` (keep names used by web where possible)

- [ ] **Step 1: Write failing unit tests**

Replace `internal/auth/service_test.go` with:

```go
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
```

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./internal/auth/ -count=1`

Expected: FAIL (missing types/methods / old IdP API).

- [ ] **Step 3: Implement JWT HS256 helpers**

Rewrite `internal/auth/jwt.go` to keep `parseJWT` / claim helpers and add:

```go
func signHS256(secret []byte, claims map[string]any) (string, error) {
	hb, err := json.Marshal(map[string]string{"alg": "HS256", "typ": "JWT"})
	if err != nil {
		return "", err
	}
	cb, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}
	header := base64.RawURLEncoding.EncodeToString(hb)
	payload := base64.RawURLEncoding.EncodeToString(cb)
	signed := header + "." + payload
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(signed))
	sig := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	return signed + "." + sig, nil
}

func verifyHS256(secret []byte, token string) (jwtClaims, error) {
	header, claims, signed, sig, err := parseJWT(token)
	if err != nil {
		return nil, err
	}
	if header.Alg != "HS256" {
		return nil, errors.New("jwt: unexpected alg")
	}
	mac := hmac.New(sha256.New, secret)
	mac.Write(signed)
	if !hmac.Equal(sig, mac.Sum(nil)) {
		return nil, errors.New("jwt: bad signature")
	}
	return claims, nil
}
```

Remove RS256 / IdP-only helpers that nothing else needs.

- [ ] **Step 4: Implement `Service`**

Rewrite `internal/auth/service.go` roughly as:

```go
package auth

import (
	"errors"
	"strings"
	"time"
)

var (
	ErrUnauthorized     = errors.New("unauthorized")
	ErrNotAllowlisted   = errors.New("not allowlisted")
	ErrInvalidToken     = errors.New("invalid identity token")
	ErrDevMintDisabled  = errors.New("dev token minting is disabled")
)

type Config struct {
	JWTSecret       string
	AuthMode        string
	JWTIssuer       string
	JWTAudience     string
	AuthorizedUsers map[string]struct{}
	AccessTokenTTL  time.Duration
}

type Service struct {
	Config Config
	Now    func() time.Time
}

func New(cfg Config) *Service {
	if cfg.JWTIssuer == "" {
		cfg.JWTIssuer = "opus"
	}
	if cfg.JWTAudience == "" {
		cfg.JWTAudience = "opus-clients"
	}
	if cfg.AccessTokenTTL == 0 {
		cfg.AccessTokenTTL = 30 * 24 * time.Hour
	}
	return &Service{Config: cfg, Now: time.Now}
}

func (s *Service) MintDevToken(userID string) (string, time.Time, error) {
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return "", time.Time{}, ErrInvalidToken
	}
	if s.Config.AuthMode != "dev" {
		return "", time.Time{}, ErrDevMintDisabled
	}
	if _, ok := s.Config.AuthorizedUsers[userID]; !ok {
		return "", time.Time{}, ErrNotAllowlisted
	}
	now := s.Now().UTC()
	exp := now.Add(s.Config.AccessTokenTTL)
	tok, err := signHS256([]byte(s.Config.JWTSecret), map[string]any{
		"sub": userID,
		"iss": s.Config.JWTIssuer,
		"aud": s.Config.JWTAudience,
		"iat": now.Unix(),
		"exp": exp.Unix(),
	})
	return tok, exp, err
}

func (s *Service) UserFromBearer(header string) (string, error) {
	const prefix = "Bearer "
	if !strings.HasPrefix(header, prefix) {
		return "", ErrUnauthorized
	}
	raw := strings.TrimSpace(header[len(prefix):])
	if raw == "" {
		return "", ErrUnauthorized
	}
	claims, err := verifyHS256([]byte(s.Config.JWTSecret), raw)
	if err != nil {
		return "", ErrUnauthorized
	}
	if claimString(claims, "iss") != s.Config.JWTIssuer {
		return "", ErrUnauthorized
	}
	aud := claimString(claims, "aud")
	if aud != s.Config.JWTAudience {
		return "", ErrUnauthorized
	}
	sub := claimString(claims, "sub")
	if sub == "" {
		return "", ErrUnauthorized
	}
	exp, ok := claimTime(claims, "exp")
	if !ok || !s.Now().UTC().Before(exp) {
		return "", ErrUnauthorized
	}
	if _, ok := s.Config.AuthorizedUsers[sub]; !ok {
		return "", ErrUnauthorized
	}
	return sub, nil
}
```

Reuse or restore `claimTime` from the previous `jwt.go` (it already existed for IdP verify). Ensure `aud` as a JSON string works (mint as string, not array).

- [ ] **Step 5: Delete IdP files**

Delete `internal/auth/jwks.go` and `internal/auth/session.go`. Do **not** run SQL `DROP TABLE sessions`.

- [ ] **Step 6: Run auth tests**

Run: `gofmt -w internal/auth/*.go && go test ./internal/auth/ -count=1`

Expected: PASS

- [ ] **Step 7: Commit**

```bash
git add internal/auth/
git commit -m "$(cat <<'EOF'
Replace IdP sessions with HS256 JWT mint and verify.

Soft-launch tokens carry sub/iss/aud and need no session rows.
EOF
)"
```

---

### Task 2: Config keys for JWT soft-launch

**Files:**
- Modify: `cmd/server/config.go`
- Modify: `cmd/server/config_test.go`

**Interfaces:**
- Consumes: `auth.Config` fields from Task 1
- Produces: `loadConfig` / `parseConfig` populate `JWTSecret`, `AuthMode`, `JWTIssuer`, `JWTAudience`, `AuthorizedUsers`; reject `google_client_id` / `apple_client_ids`

- [ ] **Step 1: Rewrite failing config tests**

Replace provider-focused tests in `cmd/server/config_test.go` with:

```go
func TestLoadConfigJWT(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "opus.conf")
	body := "# site\n\nmusic_root = /srv/my music\nauthorized_users=ada,bea\njwt_secret=test-secret-at-least-32-bytes-long!!\nauth_mode=dev\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := loadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.MusicRoot != "/srv/my music" {
		t.Fatalf("root = %q", cfg.MusicRoot)
	}
	if cfg.Auth.JWTSecret == "" || cfg.Auth.AuthMode != "dev" {
		t.Fatalf("auth = %#v", cfg.Auth)
	}
	if _, ok := cfg.Auth.AuthorizedUsers["ada"]; !ok {
		t.Fatalf("authorized = %#v", cfg.Auth.AuthorizedUsers)
	}
}

func TestLoadConfigOptionalIssuerAudience(t *testing.T) {
	body := "music_root=/a\nauthorized_users=ada\njwt_secret=test-secret-at-least-32-bytes-long!!\nauth_mode=dev\njwt_issuer=custom-iss\njwt_audience=custom-aud\n"
	cfg, err := parseConfig("opus.conf", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Auth.JWTIssuer != "custom-iss" || cfg.Auth.JWTAudience != "custom-aud" {
		t.Fatalf("iss/aud = %#v", cfg.Auth)
	}
}

func TestLoadConfigRejects(t *testing.T) {
	cases := []string{
		"",
		"music_root=\n",
		"music_root=/a\nmusic_root=/b\n",
		"port=80\nmusic_root=/a\n",
		"music_root\n",
		"music_root=/a\n",
		"music_root=/a\nauthorized_users=ada\n",
		"music_root=/a\nauthorized_users=ada\njwt_secret=x\n",
		"music_root=/a\nauthorized_users=\njwt_secret=test-secret-at-least-32-bytes-long!!\nauth_mode=dev\n",
		"music_root=/a\nauthorized_users=ada\njwt_secret=test-secret-at-least-32-bytes-long!!\nauth_mode=dev\ngoogle_client_id=g\n",
		"music_root=/a\nauthorized_users=ada\njwt_secret=test-secret-at-least-32-bytes-long!!\nauth_mode=dev\napple_client_ids=app.x\n",
	}
	for _, body := range cases {
		_, err := parseConfig("opus.conf", strings.NewReader(body))
		if err == nil {
			t.Fatalf("accepted %q", body)
		}
	}
}
```

Keep `TestResolveRootFlag` unchanged.

- [ ] **Step 2: Run config tests (expect fail)**

Run: `go test ./cmd/server/ -count=1 -run 'TestLoadConfig|TestResolveRoot'`

Expected: FAIL on old keys / missing fields.

- [ ] **Step 3: Update `parseConfig`**

In `cmd/server/config.go`:

- Parse `jwt_secret`, `auth_mode`, optional `jwt_issuer`, `jwt_audience`.
- On `google_client_id` or `apple_client_ids`: return error naming the removed key.
- Require non-empty `authorized_users`, `jwt_secret`, and `auth_mode`.
- Stop requiring Apple/Google client ids.
- Keep `splitAuthorizedUsers` (opaque ids without `@` stay as written).

- [ ] **Step 4: Run config tests**

Run: `gofmt -w cmd/server/config.go cmd/server/config_test.go && go test ./cmd/server/ -count=1`

Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add cmd/server/config.go cmd/server/config_test.go
git commit -m "$(cat <<'EOF'
Parse jwt_secret and auth_mode; reject Apple/Google conf keys.

Soft-launch config matches the Authentication requirements.
EOF
)"
```

---

### Task 3: HTTP mint route and server wiring

**Files:**
- Modify: `internal/web/server.go`
- Modify: `internal/web/server_test.go`
- Modify: `cmd/server/main.go`
- Modify: `deploy/opus.conf`

**Interfaces:**
- Consumes: `auth.Service.MintDevToken`, `auth.Service.UserFromBearer`
- Produces: `POST /auth/dev/token` JSON `{"accessToken","expiresAt"}` with `expiresAt` unix seconds; library routes unchanged aside from bearer source

- [ ] **Step 1: Update test helpers and auth HTTP test**

In `internal/web/server_test.go`:

1. Change `serve` / `testAuth` to build `auth.New(auth.Config{...})` with JWT fields (`AuthMode: "dev"`, secret, authorized users `ada` / `bea` — match whatever user ids existing action tests use; if they used emails, either keep those strings as opaque ids in the allowlist or update fixtures consistently).
2. Change `bearer` to:

```go
func bearer(t *testing.T, h *Handler, user string) string {
	t.Helper()
	tok, _, err := h.Auth.MintDevToken(user)
	if err != nil {
		t.Fatal(err)
	}
	return tok
}
```

3. Replace `TestAuthGoogleAndApple` with:

```go
func TestAuthDevToken(t *testing.T) {
	store := openStore(t)
	ts, _ := serve(t, t.TempDir(), store)

	bad := postAuth(t, ts.URL+"/auth/dev/token", `{"userId":""}`)
	bad.Body.Close()
	if bad.StatusCode != http.StatusBadRequest {
		t.Fatalf("empty status %s", bad.Status)
	}

	blocked := postAuth(t, ts.URL+"/auth/dev/token", `{"userId":"eve"}`)
	blocked.Body.Close()
	if blocked.StatusCode != http.StatusForbidden {
		t.Fatalf("blocked status %s", blocked.Status)
	}

	ok := postAuth(t, ts.URL+"/auth/dev/token", `{"userId":"ada"}`)
	defer ok.Body.Close()
	if ok.StatusCode != http.StatusOK {
		t.Fatalf("mint status %s", ok.Status)
	}
	var doc struct {
		AccessToken string `json:"accessToken"`
		ExpiresAt   int64  `json:"expiresAt"`
	}
	if err := json.NewDecoder(ok.Body).Decode(&doc); err != nil {
		t.Fatal(err)
	}
	if doc.AccessToken == "" || doc.ExpiresAt == 0 {
		t.Fatalf("doc = %+v", doc)
	}
	snap := getAuthed(t, ts.URL+"/snapshot.json", doc.AccessToken)
	snap.Body.Close()
	if snap.StatusCode != http.StatusOK {
		t.Fatalf("snapshot status %s", snap.Status)
	}

	stray, err := http.NewRequest(http.MethodGet, ts.URL+"/snapshot.json", nil)
	if err != nil {
		t.Fatal(err)
	}
	stray.Header.Set("Authorization", "Bearer "+doc.AccessToken)
	stray.Header.Set("X-User-Id", "other")
	ignoredHeader, err := http.DefaultClient.Do(stray)
	if err != nil {
		t.Fatal(err)
	}
	ignoredHeader.Body.Close()
	if ignoredHeader.StatusCode != http.StatusOK {
		t.Fatalf("stray user header status %s", ignoredHeader.Status)
	}
}

func TestAuthDevTokenDisabled(t *testing.T) {
	store := openStore(t)
	svc := auth.New(auth.Config{
		JWTSecret:       "test-secret-at-least-32-bytes-long!!",
		AuthMode:        "production",
		AuthorizedUsers: map[string]struct{}{"ada": {}},
	})
	handler := New(t.TempDir(), store, svc)
	ts := httptest.NewServer(handler.Routes())
	t.Cleanup(ts.Close)
	res := postAuth(t, ts.URL+"/auth/dev/token", `{"userId":"ada"}`)
	res.Body.Close()
	if res.StatusCode != http.StatusNotFound {
		t.Fatalf("status %s", res.Status)
	}
}
```

Align allowlisted user ids with the rest of `server_test.go` (grep for `ada@` / `bearer(` and make one consistent set).

- [ ] **Step 2: Run web tests (expect fail)**

Run: `go test ./internal/web/ -count=1 -run 'TestAuth|TestSnapshot|TestAccept'`

Expected: FAIL (old constructors / routes).

- [ ] **Step 3: Wire HTTP handlers**

In `internal/web/server.go`:

- Register `POST /auth/dev/token` only (remove Apple/Google).
- Handler:

```go
func (h *Handler) authDevToken(w http.ResponseWriter, r *http.Request) {
	if h.Auth == nil {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	var body struct {
		UserID string `json:"userId"`
	}
	dec := json.NewDecoder(io.LimitReader(r.Body, 1<<20))
	if err := dec.Decode(&body); err != nil || strings.TrimSpace(body.UserID) == "" {
		writeError(w, http.StatusBadRequest, "invalid user id")
		return
	}
	tok, exp, err := h.Auth.MintDevToken(strings.TrimSpace(body.UserID))
	switch {
	case errors.Is(err, auth.ErrDevMintDisabled):
		writeError(w, http.StatusNotFound, "not found")
	case errors.Is(err, auth.ErrNotAllowlisted):
		writeError(w, http.StatusForbidden, "account not allowed")
	case errors.Is(err, auth.ErrInvalidToken):
		writeError(w, http.StatusBadRequest, "invalid user id")
	case err != nil:
		log.Printf("auth: mint failed")
		writeError(w, http.StatusInternalServerError, "sign-in failed")
	default:
		writeJSON(w, http.StatusOK, map[string]any{
			"accessToken": tok,
			"expiresAt":   exp.Unix(),
		})
	}
}
```

- Remove `authGoogle`, `authApple`, `signIn`, and `authSessionDocument` if unused.
- Keep `requireUser` calling `UserFromBearer`.

- [ ] **Step 4: Wire `main.go`**

```go
var authSvc *auth.Service
if *configFlag != "" {
	authSvc = auth.New(cfg.Auth)
}
```

Remove `NewSessions` / `EnsureSchema` / `Enabled()` check (config load already requires JWT fields).

- [ ] **Step 5: Update `deploy/opus.conf`**

```conf
# folder of audio files (read-only; never modified)
# music_root=/srv/music
music_root=

# opaque user ids allowed to mint and call library routes
# authorized_users=ada,bea
authorized_users=

# HS256 secret (required; strong and unique; never log)
# jwt_secret=
jwt_secret=

# dev enables POST /auth/dev/token; use only on LAN/WireGuard
# auth_mode=dev
auth_mode=

# optional; defaults are opus / opus-clients
# jwt_issuer=opus
# jwt_audience=opus-clients
```

- [ ] **Step 6: Run focused + full tests**

Run:

```bash
gofmt -w internal/web/*.go cmd/server/main.go
go test ./internal/web/ ./cmd/server/ ./internal/auth/ -count=1
go test ./... -count=1
go vet ./...
```

Expected: all PASS

- [ ] **Step 7: Commit**

```bash
git add internal/web/server.go internal/web/server_test.go cmd/server/main.go deploy/opus.conf
git commit -m "$(cat <<'EOF'
Expose POST /auth/dev/token and drop Apple/Google routes.

Library callers mint a Bearer JWT when auth_mode=dev.
EOF
)"
```

---

### Task 4: Spec coverage check and cleanup

**Files:**
- Modify only if greps find leftovers: any Apple/Google auth references in deploy scripts, README install notes, or comments that would mislead operators

**Interfaces:**
- Consumes: completed Tasks 1–3
- Produces: repo matches REQUIREMENTS Authentication section

- [ ] **Step 1: Grep for leftover IdP auth**

Run:

```bash
rg -n 'auth/apple|auth/google|google_client_id|apple_client_ids|SignInGoogle|SignInApple|NewSessions|jwks' --glob '!**/*.md' .
```

Expected: no matches outside historical notes you intentionally keep. Fix any code/conf hits.

- [ ] **Step 2: Confirm REQUIREMENTS bullets have code**

Checklist against `REQUIREMENTS.md` Authentication:

- HS256 JWT with `sub`/`iss`/`aud`/`iat`/`exp` → Task 1
- No session table on request path → Task 1/3
- `POST /auth/dev/token` + status codes → Task 3
- Library Bearer verify + allowlist → Task 1/3
- Config keys + reject removed keys → Task 2
- Secrets not logged → Task 3 mint error path logs no token
- `sessions` not dropped → Task 1

- [ ] **Step 3: Final verification**

Run: `go test ./... -count=1 && go vet ./...`

Expected: PASS

- [ ] **Step 4: Commit only if Step 1 produced fixes**

```bash
git add -A  # only the leftover auth cleanup files
git commit -m "$(cat <<'EOF'
Remove leftover Apple/Google auth references.

EOF
)"
```

If grep was clean, skip commit.

---

## Plan self-review

1. **Spec coverage:** Auth REQUIREMENTS bullets map to Tasks 1–3; Task 4 is verification. No Python rewrite work included.
2. **Placeholders:** None intentionally left; implementers use concrete signatures above.
3. **Type consistency:** `MintDevToken(userID string) (string, time.Time, error)`, `UserFromBearer(header string) (string, error)`, JSON `accessToken` / `expiresAt` unix seconds throughout.

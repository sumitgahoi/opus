# Pocket ID OIDC authentication (Opus + Cove)

## Status

Approved for implementation (paired with Cove).

## Goal

Replace development HS256 JWT login with Pocket ID passkey authentication. OIDC is the sole runtime authentication mechanism. Preserve existing Opus user ids, action history, analytics, likes, and Cove offline library semantics.

## Decisions

### Identity mapping

- Pocket ID access-token `sub` is the IdP subject, not the Opus user id.
- Opus maps `(issuer, subject)` → durable Opus `user_id` via table `oidc_identities`.
- Do not rewrite historical `user_id` values in actions, analytics, or likes.
- Do not auto-merge by email. Operator binds existing soft-launch ids with a reviewed dry-run script.
- First login with an unbound `(issuer, subject)` does **not** create a user. Enrollment is operator-explicit (authorized_users + bind).
- `POST /auth/session` verifies the access token, resolves an existing binding, and returns `{ "userId" }`. It does not mint tokens. Unbound or non-allowlisted identities are `403`.
- Authenticated library routes require a binding whose Opus user id is in `authorized_users`. Possession of any valid Pocket ID login does not grant library access.

### Token verification

- Configure `oidc_issuer`, `oidc_audience` (`https://opus.sumitgahoi.me`), and `oidc_required_permission` (`opus:access`). Fail startup when missing or invalid.
- Resolve JWKS only from the configured issuer’s discovery document (never from unverified token claims).
- Verify signature, allowed asymmetric algorithms, `iss`, `exp`, `aud` (string or array containing the API resource), and `opus:access` in `scope` / `scp`.
- Reject tokens whose `sub` starts with `client-` (service/client-credentials).
- Reject ID tokens and tokens audienced only for another API (e.g. Ledger) or the Cove client id alone.
- Bound JWKS cache; unknown `kid` allows at most one forced refresh per cache window.
- Invalid credentials → `401`. Temporary discovery/JWKS outages → `503`.

### Removed surface

- `auth_mode`, `POST /auth/dev/token`, HS256/`jwt_secret` minting and verification, `jwt_issuer` / `jwt_audience` soft-launch defaults.
- Tests inject a controlled verifier or static signing keys; no runtime auth bypass.

### Cove (paired client)

- AppAuth-iOS (≥3.1) authorization-code + S256 PKCE via `ASWebAuthenticationSession`.
- Redirect exactly `https://cove.sumitgahoi.me/oauth/callback` with Associated Domains `webcredentials:cove.sumitgahoi.me` (applinks alone is insufficient).
- Scopes: `openid profile email offline_access opus:access` plus `resource=https://opus.sumitgahoi.me`.
- Store `OIDAuthState` + resolved Opus user id as one Keychain bundle. Pending browser credentials stay separate until `POST /auth/session` succeeds.
- Coordinate refresh; on 401 reuse an already-refreshed token for the same session; force exchange only when the rejected token is still current. Bind API clients to user/session generation.
- Logout clears/revokes Cove credentials only; do not call RP-initiated logout that signs the user out of other Pocket ID apps.
- Same-user reauthentication preserves offline music, pending events, pins, and playback. Account switch stops playback first, commits the new Keychain bundle, then clears the prior library so a failed commit cannot destroy the previous account’s data. Mid-switch crash recovery discards any on-disk library whose owner differs from the signed-in Opus user before sync. Media retries bind to the session that started the request (checked before and after refresh). Sign In Again is dismissible for offline playback.
- Intended API base `https://opus.sumitgahoi.me`; soft-launch builds may keep `http://opus.home.arpa` until the HTTPS cutover. UITests retain `-library.serverURL`.

### Operator hosting (prepared, not deployed)

- Publish AASA with `webcredentials` for `cove.sumitgahoi.me`.
- Serve `/oauth/callback` fallback that never displays, logs, or persists authorization codes.
- Caddy (LXC 106, `10.10.0.13`) serves static association/callback assets and will later proxy Opus HTTPS; do not introduce Nginx.
- Pocket ID remains LXC 109 (`10.10.0.14`). Report IdP setting gaps; do not change live Pocket ID config from this repo.
- Bind existing soft-launch user ids before cutover so dogfood libraries survive re-auth.
- Backup automation is deferred (P1 TODO).

## Explicitly out of scope

- Live migrations, live identity binding, public ingress, deploying Caddy/tunnel/static assets
- Pocket ID admin/config changes (report needed settings only)
- Modifying Glance, Ledger, or source music

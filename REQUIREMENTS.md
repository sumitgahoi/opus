# Local-first music system

## Purpose

Build Opus, a personal music library server in Go with PostgreSQL.
Reliability, simplicity, and maintainability matter more than features.

Clients read the catalog, send user actions, and keep their own
playback, offline caches, and search indexes. Those are not Opus's job.

## Scale

Worst case across the music-* system is about **one million songs**.
Design for that: indexed inventory and log reads, bounded pages,
no full-library walks on request paths, and sync/bootstrap that stay
responsive at that size. Prefer the path that stays fluent at 1M over
the path that is only fine for a few thousand.

## Architecture decisions

- Server: Go and PostgreSQL, deployed as one Docker Compose service.
- A song is its song_id. Paths are not sent to devices. Hash identifies
the current bytes, with the in-place update in Library and identity.
- Catalog changes and user actions share one append-only log.
A device keeps one cursor.
- Clients work locally and synchronize asynchronously.
- The server durably stores accepted actions and canonical state.
- A device hydrates from one consistent read, then applies actions
after that cursor.
- Opus is a portable self-hosted service for homelabs or cloud hosts. Operators supply a PostgreSQL database, OIDC settings, and a read-only directory of music. Host storage may be local, NAS, or a cloud-mounted filesystem; provisioning and mounting storage belong to the deployment. Artwork cache is separate from durable database state.
- The server does not search, play audio, cache songs for offline
playback, or ship a native client.

## Product requirements

### Library and identity

- Renaming or moving a file inside the root keeps its identity and
user state when the bytes are unchanged.
- Identical copies at different paths are the same asset, still found
at each path.
- A byte change at a path the song already occupies keeps the song
and updates its hash, when those bytes are not already another song
and the previous bytes are no longer in the library.
- A missing file is reported missing. Its row and history stay.
- Rescanning an unchanged library adds nothing.
- Read music files without modifying their contents or tags.
- A scan keeps MP3, AAC, Apple Lossless, FLAC, WAV, AIFF, and Dolby
Digital. Other files are left out.
- Each song has added_at_ms: when the server first created that
song_id. It is set once and does not change on rescans, moves, hash
updates, metadata edits, or availability changes. Bootstrap and
song_upsert carry it as addedAtMs.

MVP limitations, deferred to a later milestone:

- A move and a byte change between two scans, including a retag while
moving, are a new song. The old song stays missing and keeps its history.
- Replacing a file with bytes that already belong to another song
follows that song. The previous song becomes missing when it has no
copy left.
- Retagging one copy, while another copy of the old bytes remains,
splits that path into a new song.
- When one scan makes several songs newly byte-identical, or retags
several copies of one song into different bytes, the old songs stay
missing and new songs are created.

### User state

- Preserve plays, finishes, skips, likes, and playlists across device
changes.
- Keep each user's state isolated.
- Record offline changes in a durable local queue of actions.
- Give actions stable IDs so retries cannot apply them twice.
- Preserve distinct legitimate plays, including simultaneous plays
from different devices.
- A play counts when the listener has played the song for more than
30 seconds. Spotify counts a stream at 30 seconds or more. Apple
records a play at more than 30 seconds. More than 30 seconds is both.
A second action id is a second play. listenedMs is required and is
added to listened_ms. A song of 30 seconds or less never becomes a
play, including when it is heard through. occurred_at_ms is
descriptive and does not order anything.
- A finish counts when playback reaches the natural end of the song.
Spotify records that end as trackdone. Apple records it as
NATURAL_END_OF_TRACK. Each accepted finish adds one to finished_count.
- A skip counts when the listener skips forward to the next song.
Spotify records that as a skip to the next song. Apple records a
forward skip. Stopping, going back, scrubbing, or choosing a
different song is not a skip. Each accepted skip adds one to
skip_count.
- A play, a finish, and a skip are separate actions. Hearing the end
after 30 seconds is a play and a finish. Skipping forward after 30
seconds is a play and a skip. Skipping forward before that is only a
skip. One action does not imply the others.
- liked is the heart: Spotify's like and Apple's love.
- Every song in the catalog is already in the user's library.
- Like and unlike fold in server accept order. That order is the only
conflict rule. Client clocks are descriptive. Define playlist conflict
behavior before implementing playlists.
- Liked songs are an ordered list, not an analytics field, most
recently liked first. A like adds the song at the top. A like for a
song already liked changes nothing, so it keeps its place. An unlike
removes it, and a later like adds it at the top again. Bootstrap sends
that list as liked, in that order, separate from per-song analytics.
- Acknowledge events only after durable server persistence.
- Freeze these action types and payloads for launch. Catalog:
song_upsert `{hash, available, metadata, artwork?, addedAtMs}`,
song_unavailable `{"available": false}`. Listening: play
`{"listenedMs": N}` with
N > 30000, finish `{}`, skip `{}`. Membership: like `{}`, unlike `{}`.
Do not overload them. Playlists get new types after their conflict
rules are written. Analytics is per-user counters only
(play_count, finished_count, skip_count, listened_ms,
last_played_at_ms), folded from the log for bootstrap. Recently played
is not a table; it is a query over play actions when that screen
exists.

### Wishlist (To Buy)

- Users may maintain a per-user To Buy list keyed by `(user_id, itunes_track_id)` via Bearer-authenticated `GET /wishlist`, `PUT /wishlist/{trackId}`, and `DELETE /wishlist/{trackId}`. Wishlist mutations are separate from the frozen `actions` log because unowned tracks have no `song_id`.
- Server accept order under the per-schema write advisory lock is the sole cross-device conflict rule.
- `PUT` and `DELETE` require a durable client-generated `X-Wishlist-Op-Id` header stored in `wishlist_ops (user_id, op_id)`. Replaying an already-accepted `(user_id, op_id)` with the same `(itunes_track_id, op)` returns idempotent success without re-applying the mutation, so a lost response cannot resurrect a fulfilled or remotely deleted item. Reusing an `op_id` with a different `(itunes_track_id, op)` returns `409`.
- `PUT` checks indexed `asset_itunes_ids` joined with present `locations`; if the track is already available in Opus, Opus records the `op_id`, inserts no wishlist row, and returns `{"alreadyOwned": true}`.
- During `Scan`, assets that newly appear, become available, or gain/change `itunesTrackId` automatically delete matching `wishlist_items` rows by exact `cnID` inside the same commit transaction.
- `/to-buy`, `/to-buy/remove`, and `/to-buy/rescan` are LAN/operator maintenance routes under the same ingress boundary as `/inventory.json` and `/rescan`, hardened with strict same-origin and double-submit CSRF checks.

### Authentication

The deployment supplies a public HTTPS endpoint and ingress controls. `/inventory.json` and `/rescan` are unauthenticated maintenance endpoints exposing catalog paths or triggering scans; restrict them to trusted operators at ingress. They must not be publicly exposed.

- OIDC is the sole runtime authentication mechanism. Clients present
Pocket ID API access tokens (`Authorization: Bearer`). Opus verifies
signature, allowed asymmetric algorithms, issuer, expiry, audience
(configured `oidc_audience`, string or array), and permission
`opus:access` via discovery/JWKS from the configured issuer only.
Invalid credentials are `401`. Temporary database lookup or discovery/JWKS outages are
`503` so clients keep offline data instead of forcing re-sign-in.
- Access-token `sub` is the Pocket ID subject, not the Opus user id.
Opus maps `(issuer, subject)` to a durable Opus user id via
`oidc_identities`. Do not rewrite historical user ids. Do not
auto-merge by email. Operator binding: `docker compose exec opus /app/opus-bind-oidc -database-url-file /run/secrets/database-url`
(dry-run supported). Possession of any valid Pocket ID login does not
grant library access; the mapped user id must be in
`authorized_users`. New enrollment is operator-explicit.
- `POST /auth/session` verifies the access token, resolves an existing
binding, and returns `{"userId"}`. It does not mint tokens. Unbound
identities are `403` (`identity not enrolled`). Non-allowlisted
mapped users are `403`. Authenticated library routes require a
binding and allowlist membership; unbound or disallowed identities receive 403, and these routes do not create users. A user id
in an action body is not the binding. `X-User-Id` is not an identity.
There is no opaque session table on the request path. There is no
`POST /auth/dev/token`.
- Library routes (`/snapshot.json`, `/actions`, `/songs/{id}`,
`/artwork/{hash}`) require `Authorization: Bearer <accessToken>`.
- Config: `music_root`, `database_url_file`, `authorized_users` (comma-separated opaque
user ids the operator chooses), `oidc_issuer`, `oidc_audience`,
`oidc_required_permission`, and optional `oidc_jwks_cache_seconds`
(default 3600, minimum 60). Fail startup when OIDC settings are
missing or invalid. Reject unknown or removed keys (`jwt_secret`,
`auth_mode`, `jwt_issuer`, `jwt_audience`, `google_client_id`,
`apple_client_ids`). Tokens and secrets are not written to logs. An
existing unused `sessions` table is left in place; do not drop it
without explicit authorization. Spec:
[Pocket ID OIDC](docs/superpowers/archive/specs/2026-12-14-pocket-id-oidc-auth-design.md).

### Synchronization and recovery

- PostgreSQL writers acquire one transaction-scoped advisory lock per library schema before reading or allocating action sequences. Sequence allocation and commit are ordered so a client cannot advance past a later-committing action. Bootstrap uses a read-only REPEATABLE READ transaction.

- Support retries after timeouts, disconnects, and process restarts.
- One server sequence orders catalog changes and user actions.
- Commit action acceptance, derived state, and ordering consistently.
- Advance the client cursor only with the actions it has stored.
- Bootstrap reads the catalog and that user's analytics in one
database snapshot, at one seq, then applies later actions. That read
must not double-count a play already included in analytics, and must
not miss a song added after it.
- Preserve pending local actions during bootstrap or recovery.
- A successful retry must return an unambiguous acknowledgement.
- A cursor past the greatest seq means this server history does not
match the client. The client bootstraps again instead of skipping
data.
- A new device must recover synchronized user state from the server.
Unsynchronized events cannot be recovered from a lost device.
- library_id stays fixed for the life of one PostgreSQL database. A fresh database has a new library_id and requires client bootstrap. The PostgreSQL cutover starts with a fresh catalog; SQLite history is not imported. Later resets require explicit operator authorization.
- A later optional SSE endpoint may nudge open clients when seq
advances. Nudge only: latest seq or keepalive comments, never action
bodies. Clients still catch up with GET /actions?since=. A missed
nudge is harmless. Do not stream the log over SSE, and do not add a
seq-returning keepalive for clients that already pull on foreground.

### Release and service

- Go 1.26 is the minimum development toolchain; the container build pins Go 1.27.3 and CI also tests the declared minimum.
- Opus owns its Dockerfile, portable `compose.yml`, configuration example, PostgreSQL schema/migrations, and CI checks. The application has no dependency on a particular homelab, IP address, domain, proxy, tunnel, or SMB implementation.
- Compose accepts `OPUS_MUSIC_PATH` as the existing host directory and mounts it read-only at `/mnt/music`. It must not create a missing directory. NAS-backed deployments disable Docker restarts under a mount-ordered supervisor that checks the mountpoint before each start and stops the container if the mount disappears. The deployment mounts NAS storage before starting Opus and keeps that mount available; Opus never mounts shares or handles NAS credentials.
- Without `-config` or `-root`, the server reads `OPUS_MUSIC_ROOT`, `OPUS_DATABASE_URL_FILE`, `OPUS_AUTHORIZED_USERS`, `OPUS_OIDC_ISSUER`, `OPUS_OIDC_AUDIENCE`, `OPUS_OIDC_REQUIRED_PERMISSION`, and optional `OPUS_OIDC_JWKS_CACHE_SECONDS`. Invalid or missing authentication settings fail startup. `-config` selects file configuration instead; `-root` remains inventory-only and refuses user API access.
- Compose reads deployment values from an untracked `.env`, uses a protected connection file mounted at `/run/secrets/database-url`, and stores disposable artwork in a named volume. The image runs as UID/GID 65532 with read-only source music and root filesystem.
- `OPUS_IMAGE` selects the image tag; operators may build it with Compose or use an image from their own registry. The default is a local build; no public registry image is currently published. `OPUS_BIND_ADDRESS` and `OPUS_PORT` select the host binding (defaults `127.0.0.1:8080`); public HTTPS belongs to the deployment's proxy or ingress.
- `homelab-server` owns only this operator's environment values, secret provisioning, NAS mount, startup ordering, ingress, DNS, and backup/recovery procedures. Its Compose override references the application Compose file and does not duplicate application service configuration. A new checkout configuration is applied deliberately; changing repository files does not change an existing deployment.
- PostgreSQL integration tests require `OPUS_TEST_DATABASE_URL_FILE`, naming a protected connection file for the separate `opus_test` database. Each test gets an isolated temporary schema. Tests never use production databases.
- The versioned PostgreSQL schema is embedded in the binary and applied transactionally at startup. Unsupported schema versions fail startup. Future changes preserve existing data through explicit migrations.
- Docker Compose is the only supported deployment. There is no native installer, uninstaller, systemd application unit, or GitHub binary-release pipeline. CI tests and builds the container without publishing it.

Run a checkout with `cp .env.example .env`, edit its deployment values, create the protected connection file readable by UID 65532, then `docker compose --env-file .env up -d --build`. The existing music directory must already be mounted and readable. PostgreSQL must be reachable from the container; its localhost is not the host. Review `docker compose --env-file .env config --quiet` first. Use `/app/opus-bind-oidc` inside the container to enroll explicit issuer/subject bindings; the issuer defaults only to `OPUS_OIDC_ISSUER`, never to a personal domain.

## Development strategy

Prove architecture risks before adding operations around them.

### Milestone 1: library inventory

Choose one music folder, scan it, and keep a durable inventory.
Programs read that inventory as JSON.

Acceptance:

- Initial import assigns stable asset identities.
- An unchanged rescan creates no duplicate assets.
- Moving or renaming a file inside the root preserves identity when
the bytes are unchanged, and reports neither a new asset nor a deletion.
- Replacing the bytes at a song's path keeps the identity and updates
the hash, when those bytes are new and the previous bytes are gone.
- A move together with a byte change is a new song. The old song is
reported missing and its row is kept.
- Identical copies share identity while remaining at each path.
- Missing files are reported without deleting history.
- An inventory that fails or stops early does not report files as
added or removed.
- Source files are never modified.
- The JSON lists each asset once, where it is now, and which files
are missing.

Use copied sample files, not the production music collection.
No accounts or synchronization in this milestone.

### Milestone 2: synchronization spike

Use one Go server and two lightweight simulated clients with separate
SQLite databases and durable event queues.

Begin with play events and a like/unlike operation. Defer playlists
until the core protocol works. Finish and skip are accepted in
Milestone 3.

Prove:

- Two offline clients of one user converge after reconnecting. A second
server-bound user stays isolated. A user ID in the payload is not
that binding.
- A song added after bootstrap arrives as a later action on the same
cursor as plays and likes.
- Resending an accepted action, or reapplying a received one, does not
apply it twice.
- A lost response after server commit is safe to retry.
- Pending client actions survive restart.
- Server state survives restart.
- Conflicting likes resolve by server accept order.
- Bootstrap reads catalog and analytics at one seq during concurrent
writes, then catches up from the action log.
- Client recovery preserves pending local actions.

### Milestone 3: accounts, finish and skip, and running the server — current task

- Accept play, finish, and skip with the definitions above. A retry
of the same action id does not apply twice.
- Pocket ID OIDC auth: verify access tokens via discovery/JWKS;
map (issuer, subject) to Opus user ids; POST /auth/session resolves
bindings; library routes require a bound allowlisted user.
- CI validates and builds the Docker image.
- Docker Compose runs the server on the application VM.

### Day 2

- A replaced database with a different library_id forces a new
bootstrap.

### Later

- Playlists, only after their conflict rules are written down.
playlistAdds, the count of songs added to a playlist, comes with that.

## Non-goals

- Search or a full-text index on the server. Each client builds its
own index.
- Playback, an offline song cache, and a native iPhone client.
- Replacing or adapting the standalone OpenSubsonic client.
- Spotify Connect-style remote playback.
- Recommendations, YouTube integration, or polished UI.
- Microservices, brokers, distributed databases, or plugin frameworks.
- Importing the retired SQLite server database.

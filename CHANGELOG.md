# Changelog

## [Unreleased]

### Added

- SQL and Redis spans under each request (otelpgx, redisotel; ADR 0009): a booking trace shows
  `GetEventForUpdate`, the conditional update and `COMMIT` with their durations. Probes and
  `/metrics` are not traced.
- `aforo probe` and a HEALTHCHECK in the API image; HEALTHCHECKs in every derived image.
- PostgreSQL backend for the service (ADR 0007): `AFORO_DB_URL=postgres://…` (password from
  `AFORO_DB_PASSWORD_FILE`) runs the same use cases through one store port; migrations under an
  advisory lock; the two-replica `compose.yaml` stack runs (full conformance 379/379 through Caddy).
- `AFORO_TEST_DB_URL` runs the Go suite on PostgreSQL; two-replica tests (`replicas_test.go`).

### Changed

- Edge: HAProxy 3.2 LTS replaces Caddy (ADR 0010); PostgreSQL, Redis, Jaeger and the receiver
  run Alpine-based official images with `apk upgrade`; the API runs on distroless Debian 13. Trivy:
  0 Critical / 0 High on every image except Jaeger's own binary (docs/security-notes.md).
- No OTLP exporter without an endpoint (`OTEL_EXPORTER_OTLP_TRACES_ENDPOINT`, then
  `OTEL_EXPORTER_OTLP_ENDPOINT`; `OTEL_TRACES_EXPORTER=none` turns it off); compose sets it only
  through `AFORO_OTLP_ENDPOINT` (replicas no longer log a failed export every 5 s).
- Webhook deliveries are leased with `FOR UPDATE SKIP LOCKED`.
- `pool_max_conns` in `AFORO_DB_URL` sets the pool size (default 25, kept after measuring, ADR 0012).
- An event's bookings, a webhook's deliveries and the audit page by keyset (ADR 0011).
- Bookings on PostgreSQL take a shared lock on their organization and an exclusive lock on their
  event (ADR 0008): about four times the booking throughput of one organization (measured).
- Caddy: passive health checks and GET/HEAD retry on the other replica (a killed replica no longer
  gives 502s); memory limit 192 MiB from its measured peak.
- `make test-pg`: the Go suite and the docker-tagged tests on a throwaway PostgreSQL.

### Fixed

- One Idempotency-Key sent to two events at once through two replicas could book both: an
  unexpired idempotency record is no longer deleted before the insert (E033).
- The edge sets `Cross-Origin-Resource-Policy: same-origin` (ZAP 90004).

- The compose webhook receiver (profile `full`) exited at start: `receiver.py` has no entry point (E027).
- Test mode on PostgreSQL no longer reseeds the shared database when a replica restarts (E024).
- The pre-push hook skips the gate for pushes that only touch devlog/ (E023).

- Two replicas on one database: mutations lock their organization row, refresh-token rotation and
  webhook attempt records lock their row; a concurrent cancel no longer applies twice.
- Concurrent register / create-organization answer `409` instead of `500` on a unique violation;
  accepting an invitation re-reads it under the organization lock.
- An unreadable `*_FILE` secret stops the start instead of running without the secret.
- Caddy probes the replicas every 2 s and retries on the other one (was 30 s of `503` after a cold
  start).

## [1.1.0] — 2026-11-21

Follows contract r1-aforo-spec 2.0.0 (pin `v2.0.0`, embedded OpenAPI 2.0.0, `conformsTo: 2.x`).
Issue #3: `addMember` becomes a uniform invitation (RN-15), so no owner can probe which emails
have an account.

### Changed (breaking for API clients)

- `POST /orgs/{orgId}/members` always answers `202` with an `Invitation` (`Location:
  /api/v1/orgs/{orgId}/invitations/{id}`, no `ETag`), whatever the email: known, unknown or
  already a member. It never reads the users table. A repeat while pending returns the same
  invitation (same id, role unchanged, not audited). The `422 /email user_unknown` and
  `409 member-exists` answers and the `membership.create` audit at add time are gone; it writes
  `invitation.create`.
- New per-user limit `invite`: 20 `addMember` requests per 600 s, counted for every request
  that passes the `user` limit whatever its outcome, listed with `user` in the RateLimit headers;
  the 21st is `429 rate-limited` with `Retry-After`. `/__test__/reset` clears it.

### Added

- `GET /orgs/{orgId}/invitations` (owner, newest first, `?status=` on the wire status, `expired`
  derived) and `DELETE /orgs/{orgId}/invitations/{id}` (pending `204` audited
  `invitation.revoke`; revoked or expired `204` with no audit; accepted `409
  invalid-transition`; unknown or foreign `404`).
- `GET /me/invitations` (the caller's pending, unexpired invitations with `orgName`) and
  `POST /me/invitations/{id}/accept` (`201 Membership` with `ETag` and `Location`; audits
  `invitation.accept` and `membership.create` with the invitee as actor; anything else `404`;
  already a member `409 member-exists`).
- Migration `00003_invitations` (SQLite) and `00002_invitations` (PostgreSQL design, schema.sql
  in step); `/__test__/reset` empties the table.

### Unchanged, pinned

- Calendar tokens stay organization-scoped (2.0.0 erratum to #16): any owner may revoke any
  token of the organization.

## [1.0.1] — 2026-11-21

Follows contract r1-aforo-spec 1.1.0 (pin `v1.1.0`, embedded OpenAPI 1.1.0).

### Changed

- #7 (RN-09, RN-12): a `PATCH` of an event, a venue or a member that changes no field is a
  no-op. After the same checks (auth, validation, `If-Match`, editability) it answers `200` with
  the current representation, keeps `version` and the ETag, writes no audit entry and emits no
  webhook.
- #15 (RN-13): the iCal feed writes `DTSTART`/`DTEND` in UTC (`YYYYMMDDTHHMMSSZ`) with no
  `TZID` and no `VTIMEZONE`.

### Already compliant, now pinned by tests

- #16: revoking a revoked calendar token answers `204` with no second audit entry.
- #17: delivery `lastAttemptAt`/`nextAttemptAt` use the business clock.
- #18: a replay keeps its recorded `Content-Language`; `Accept-Language` is ranked by q.

## [1.0.0] — 2026-11-21

### Added

- Full Aforo contract 1.0.0 in Go 1.27 / Gin 1.12: 41 `/api/v1` operations plus health,
  readiness, metrics, OpenAPI, JWKS and the test-mode endpoints.
- Concurrency by one conditional `UPDATE … RETURNING` per booking (ADR 0001), RN-02 also enforced
  by a partial unique index.
- sqlc-typed SQL and goose migrations on SQLite (local-lite, single writer); PostgreSQL 18 schema
  for the docker phase (ADR 0002).
- Redis (embedded miniredis in local-lite) for fixed-window rate limits and idempotency in-flight
  markers (ADR 0003); durable idempotency records with byte-identical replays.
- Transactional outbox with an ordered, leased webhook dispatcher, HMAC signatures, SSRF guard,
  retries 1–32 min; audit log with JSON Patch; CSV export with injection escaping; iCal feed.
- OpenTelemetry (when configured), Prometheus metrics, readiness with migration and version,
  graceful shutdown.
- Conformance: full profile 344/344, fast profile 246/246; own tests (500-goroutine race, fuzzing,
  ≥ 85 % lines), golangci-lint strict, govulncheck, gitleaks, local ci and pre-push gate.

### Changed after the independent reviews

- Cursors and calendar tokens are signed with a key derived from the persistent key material.
- Webhook dispatcher: independent slots, fair across organizations, bad rows skipped, SSRF check
  before the TCP connect; DNS checks never run inside the write lock.
- Redis failures degrade gracefully (rate limits fail open, readiness `degraded`).
- PostgreSQL 18 migrations, queries (including the `SKIP LOCKED` claim) and pgx adapter generated
  and compiled, with Testcontainers tests tagged `docker`.
- Hardening: test mode only on loopback, required key material outside test mode, `aforo keygen`,
  bounded metric labels, capped argon2 concurrency, compose secrets and profiles.
- Resolution of every finding: `docs/reviews/README.md`.

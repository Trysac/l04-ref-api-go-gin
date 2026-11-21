# Changelog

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

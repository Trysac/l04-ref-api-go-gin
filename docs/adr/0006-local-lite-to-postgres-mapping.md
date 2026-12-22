# ADR-0006: How local-lite maps to the PostgreSQL design, and what each test proves

- Status: accepted
- Amended by: ADR-0007 (the service is wired to PostgreSQL through one port, 2026-12-21)
- Amended by: ADR-0011 (keyset pages for an event's bookings, deliveries and the audit, 2026-12-22)
- Date: 2026-11-21
- Deciders: L04 principal engineer (agent)
- Tags: revisable-por-miguel

## Context and problem statement

The independent reviews (docs/reviews) asked for the PostgreSQL code to exist now (protocol
§3.0.2), and for honest statements about what the local tests prove on SQLite.

## Decision

**Both stores are written; one runs today.**

| Concern | Local-lite (runs today) | PostgreSQL 18 (docker phase) |
|---|---|---|
| Schema | `db/migrations` (goose, SQLite) | `db/postgres/migrations` (goose, PostgreSQL) = `db/postgres/schema.sql` |
| Queries | `db/queries` → sqlc `sqlite` → `internal/store/db` | `db/postgres/queries` → sqlc `postgresql` + pgx v5 → `internal/store/pg` (compiled by every build) |
| Booking guard | conditional `UPDATE … RETURNING` | the same statement |
| Writers | one connection, `BEGIN IMMEDIATE` | pgx pool of 25 per replica, READ COMMITTED |
| Outbox leasing | `UPDATE … lease_until` on the queue head | `ClaimDueDeliveries`: one `UPDATE … WHERE id IN (SELECT … FOR UPDATE SKIP LOCKED)` |
| RN-02 safety net | partial unique index, violation → `409 booking-exists` | same index, SQLSTATE 23505 → `409 booking-exists` |
| Tests | everything in `make ci` | `go test -tags docker ./internal/store/pg/` (Testcontainers): 300 concurrent conditional UPDATEs, two dispatchers claiming with SKIP LOCKED; `make ci` compiles them (`vet-docker`) |

**What the local race tests prove.** On SQLite every mutation runs on the single writer, so the
300-client race of the suite and the own 500-goroutine race prove that the use cases keep RN-03,
RN-04 and RN-05 exact under concurrent HTTP traffic, with the transaction boundaries and the error
precedence of the real service. They do **not** prove the conditional UPDATE against concurrent
transactions: `TestConditionalUpdateRaceOnPostgres` does, in the docker phase.

**Wiring the service onto `internal/store/pg`** (a port over the two generated query sets, so the
API stops depending on the SQLite structs) is docker-phase task D1: without a database to run it
against, a port would only be tested through the SQLite adapter.

**Other recorded choices.**

- Gin rather than `net/http` with Go 1.22+ patterns (sheet §13): kept for the sheet's
  showcase, but nothing depends on Gin beyond routing and the context; 405 with `Allow`, 404,
  body limits and the precedence are the service's own code. A `net/http` port would be ~1 file.
- Problem titles come from the embedded `problems.yaml`, not `golang.org/x/text` catalogs;
  `Accept-Language` follows the oracle's q-value ranking (ADR 0004).
- `GOMAXPROCS` follows cgroup limits by default since Go 1.25; nothing to set.
- Footprint: the stripped binary is 43.4 MB. Most of it is local-lite (the pure-Go SQLite and
  miniredis) and quic-go, which Gin 1.12 links for HTTP/3. The distroless image size is measured in
  D3.
- Lists page by offset over the organization's rows behind a signed cursor bound to the filters,
  like the oracle. Per-organization data is small in this demo; keyset pagination is the change if
  it grows.
- A manual redeliver of an older delivery can run while a newer one of the same resource is in
  flight: redelivery is an operator action outside the automatic order of spec §3.6.

## Consequences

- Good: the PostgreSQL code is real, typed and compiled today; only its execution waits for Docker.
- Bad: two query sets to keep in step (`sqlc-drift` regenerates both).

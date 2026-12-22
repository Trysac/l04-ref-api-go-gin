# ADR-0007: One store port, SQLite and PostgreSQL behind it; mutations lock their organization

- Status: accepted
- Date: 2026-12-21
- Deciders: L04 principal engineer (agent), green light from Miguel (wave 2, backlog item 5)
- Amends: ADR-0006 (wiring), ADR-0001 (behaviour on PostgreSQL)
- Amended by: ADR-0008 (bookings take a shared organization lock and lock their event; measured ~4× booking throughput of one organization)

## Context and problem statement

The handlers used the SQLite sqlc types (`internal/store/db`) directly, so the PostgreSQL code of
ADR-0006 (`internal/store/pg`) compiled but never ran under the API: the two generated query sets
differ in 77 methods (`pgtype.Timestamptz` instead of fixed-width text, `int32`/`bool` instead of
`int64`, `pgtype.Text`/`*string` instead of `sql.NullString`), and `internal/config` refused a
`postgres://` URL. The two-replica stack of `compose.yaml` therefore could not run.

Local-lite also hides a correctness question: on SQLite every mutation runs on one writer, so
check-then-act code in the use cases (cancel a booking, promote the waitlist, last-owner checks,
refresh-token rotation, If-Match versions, accept versus revoke an invitation) is serialized for
free. Two replicas on PostgreSQL under READ COMMITTED are not.

## Decision drivers

- Correctness under two replicas: RN-02..RN-06, RN-09, RN-15 and the refresh-token rotation must
  stay exact, with or without the shared Redis markers.
- One set of use cases: no fork of 26 write transactions per engine.
- Mechanical, checked mapping: a schema change must not drift silently between engines.

## Considered options

1. Domain types plus two hand-written adapters (a repository per aggregate).
2. **The SQLite sqlc types as the port's value types** (`db.Querier`, emitted by sqlc), a
   PostgreSQL adapter generated from the two sqlc packages by reflection.
3. sqlc for PostgreSQL with overrides so both engines emit identical Go types (text timestamps,
   integer booleans in PostgreSQL): rejected, it would degrade the PostgreSQL schema.

For concurrency on PostgreSQL:

a. SERIALIZABLE everywhere with retries: the 300-client booking race on one row turns into
   hundreds of serialization failures and reruns.
b. Per-handler audit and a lock for each check-then-act: precise, but 26 transactions to get
   right and easy to break with the next change.
c. **Lock the aggregate root every mutation starts from**: inside a write transaction, the first
   read of the organization (`member`, used by every org-scoped mutation) is
   `SELECT … FOR UPDATE`; the refresh token and the webhook delivery are locked the same way.

## Decision

Options 2 and c.

- `store.Queries` (= `db.Querier` + `ClearAll`) is the port; `store.Store` holds either the SQLite
  writer/readers or a `pg.Store`. `AFORO_DB_URL=postgres://…` (password from
  `AFORO_DB_PASSWORD_FILE`) selects PostgreSQL.
- `internal/store/pg/port_gen.go` is written by `gen_port.go` (`go generate ./internal/store/pg/`):
  one method per port method, field-by-field conversions from a fixed table of type pairs; an
  unknown pair or a missing field stops the generator. When a generated query has a
  `…ForUpdate` twin, the method uses it inside write transactions (`GetOrg`, `GetRefreshToken`,
  `GetDelivery`). `pgx.ErrNoRows` and an invalid UUID (SQLSTATE 22P02) become `sql.ErrNoRows`, as
  on SQLite.
- Write transactions are READ COMMITTED; a deadlock or serialization failure (40P01, 40001) reruns
  the transaction up to 4 times with fresh transaction state. Migrations run through goose's
  provider under a PostgreSQL session advisory lock (replicas start together); the seed reset is
  one `TRUNCATE` of every table, so concurrent resets serialize.
- Within one organization mutations serialize on its row, the same guarantee local-lite gives
  globally; different organizations proceed in parallel. The booking guard is still the
  conditional `UPDATE` of ADR-0001 (and the partial unique index), now uncontended within an
  organization.
- Use-case fixes found while auditing for two replicas: `createBooking` re-reads the idempotency
  record after the organization lock; `acceptInvitation` locks the invitation's organization and
  reads the invitation again; a unique violation on register / test users is `email-taken` and on
  create-organization `slug-taken` instead of a 500.

## Consequences

- Good: the same use-case code and the same Go test suite run on both engines
  (`AFORO_TEST_DB_URL=postgres://… go test ./internal/api/`); the two-replica stack runs.
- Good: concurrency is reasoned about in one place (the organization row) instead of per handler.
- Bad: bookings of one organization serialize on PostgreSQL for the length of a transaction (a few
  milliseconds); a busy single tenant is bounded by that. Finer locks (event row for bookings) are
  the next step if a bench shows it matters.
- Bad: the port's value types carry SQLite's shapes (text timestamps, integer booleans); the
  adapter converts on every call.
- Bad: `jsonb` normalises whitespace and key order of stored JSON (audit patches, webhook event
  lists); the API parses them, so nothing on the wire depends on the original bytes.

## Validation

Measured on 2026-12-21 (Windows laptop, PostgreSQL 18.7 in Docker, `go test -p 1`):

- The whole `internal/api` suite on PostgreSQL: green (one assertion made engine-aware: the
  migration version is 3 on SQLite and 2 on PostgreSQL).
- `replicas_test.go`, two servers on one database, each with its own embedded Redis:
  300-client race 50/25/225 exact; 20 concurrent cancels of one booking give one 200 and 19 409,
  one promotion; one Idempotency-Key on both replicas gives one original.
- Before (the same tests with the `FOR UPDATE` reads switched off): the concurrent cancel applied
  twice (two 200, eighteen 500) and the shared-key test failed; the booking race still passed
  (the conditional UPDATE alone guards RN-03/RN-04).
- Stack figures (conformance, race, bench) are in `docs/docker-phase.md` (wave 2).

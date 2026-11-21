# ADR-0002: sqlc instead of an ORM, on SQLite in local-lite

- Status: accepted
- Date: 2026-11-21
- Deciders: L04 principal engineer (agent)
- Tags: revisable-por-miguel

## Context and problem statement

The sheet asks for typed SQL with sqlc and pgx on PostgreSQL 18 (sheet §3, ADR "sqlc en lugar de
ORM"). The protocol forbids Docker on the development laptop (§3.0), so PostgreSQL cannot run here.

## Decision

- **sqlc, no ORM.** Queries are plain SQL in `db/queries/*.sql`; sqlc generates the typed Go in
  `internal/store/db` (committed, checked by the `sqlc-drift` ci step). Migrations are goose files
  embedded in the binary, which migrates itself at start.
- **Local-lite on SQLite** through the pure-Go `modernc.org/sqlite` driver (no cgo, no install):
  WAL mode, one writer connection that runs every mutation in a `BEGIN IMMEDIATE` transaction,
  and a pool of eight readers. Mutating requests are therefore serialized, like the spec's own
  reference oracle (one global lock), which also keeps the error precedence of spec §3.1
  consistent within a request.
- **PostgreSQL 18 is the production design**: `db/postgres/schema.sql` keeps the same tables and
  constraints with native types. The pgx adapter (sqlc `postgresql` engine) is docker-phase task D1.

## Consequences

- Good: the whole contract runs today with no external service; the suite is green on it.
- Good: SQL stays visible and reviewable; a contract change that breaks a query fails to compile.
- Bad: two dialects. The local-lite SQL avoids PostgreSQL-only features, and the PostgreSQL schema
  must follow every migration (review checklist item).
- Bad: one writer caps write throughput on one process; the bench figures (RPS with 1 and 2
  replicas) are only meaningful on PostgreSQL (docker phase).

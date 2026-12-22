# Aforo API · Go / Gin (l04-ref-api-go-gin)

The Aforo booking API (contract r1-aforo-spec v2.0.0, pinned in `.aforo-spec`) in Go / Gin. One
conditional UPDATE decides every booking (ADR 0001). This file is context for coding agents, not a
security boundary.

Tracking: follow seguimiento-v2 (private tracking standard).
Keep mirador.yaml, STATE.md and odd/tasks/*.md in that exact shape; update them in the same
commit that changes the state. Anything that needs Miguel is `needs-miguel`, never a note
inside `done`. No secrets or client data in these files.

## Hard rules

- The contract wins: never edit `.aforo-spec`; ambiguities become issues on Trysac/r1-aforo-spec.
  Where the spec is open, follow its reference oracle (ADR 0004).
- Error precedence of spec §3.1 is explicit in each handler; keep it.
- Local-lite needs no Docker: SQLite + embedded miniredis. A `postgres://` AFORO_DB_URL selects
  PostgreSQL through the same store port (ADR 0007); `AFORO_TEST_DB_URL=postgres://…` runs the Go
  suite (and the two-replica tests) on it. Keep every use case on the port (`store.Queries`), and
  after changing a query run `sqlc generate` and `go generate ./internal/store/pg/`.
  `make test-pg` (Docker, ~90 s) runs that suite and the `docker`-tagged tests on a throwaway
  PostgreSQL; run it before pushing a change to SQL, the store, transactions or locking (it is
  not part of `ci`, which must work without Docker — ADR 0008).
- Validation is local: `python scripts/run_ci.py ci` (pre-push runs it); `e2e` before merging.
- Commits: repo-local identity (Miguel, GitHub noreply address); no co-author trailers.
- Every session, error and validation goes to `devlog/` (schema `devlog.v1`).
- Ports: 20480 test mode, 20481 non-test probe, 20490 local receiver (block 20400-20499).

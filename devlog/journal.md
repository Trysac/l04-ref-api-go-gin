# Journal

## 2026-11-21

- Session S001 starts at 02:31 -05:00, right after L51 closed, in the same conversation (Miguel
  confirmed the line L51 → L04 → L02 → L08 and approved per-project toolchains: Go, .NET, Ruby,
  sqlc, uv + Python 3.13, the spec's npm packages).
- Created `Trysac/l04-ref-api-go-gin` (private) with the repo-local noreply identity; spec pinned
  in `.aforo-spec` at v1.0.0 (`4e54c02`), suite installed with uv 0.13.9 and Python 3.13.
- Read the R1 sheets, the spec (`docs/spec.md`, OpenAPI components) and the reference oracle
  (`src/aforo_oracle`). Where L01 and the oracle disagree on an open issue (#3 addMember with an
  unknown email, #16 revoking a revoked calendar token, #18 language negotiation by q-value), L04
  follows the oracle, the spec's executable reference (ADR 0004).
- Local-lite decision (no Docker, protocol §3.0): SQLite through the pure-Go modernc driver, with
  one writer connection, and Redis through go-redis against an in-process miniredis. PostgreSQL 18,
  Redis 8, two replicas behind Caddy, k6 and the distroless image go to `odd/tasks/docker-phase.md`.

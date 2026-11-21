# L04 Aforo API in Go / Gin

Objective: Implement the full Aforo contract 1.0.0 in Go / Gin with one atomic conditional UPDATE, green on the shared conformance suite.
Branch: `main`
Delivery: direct merge to main after local `make ci` (protocol §2.1, no pull requests)
Runner: `python scripts/run_ci.py ci`

## Specs
Sources: `00a/01-planificacion/27b-portafolio-fichas/L04-ref-api-go-gin.md` (piece), `R1-comun.md` (family), contract `r1-aforo-spec` tag `v1.0.0` (`contract/openapi.yaml`, `docs/spec.md`), reference oracle `src/aforo_oracle`. Quoted verbatim where marked.
- S1 Repo per protocol §2 and wave 2 §2.3: `l04-ref-api-go-gin`, MIT, private until §9 (kept private by Miguel's instruction); ports `20400–20499`.
- S2 Stack (verbatim): "Go 1.25+ · Gin 1.11 · pgx v5 · sqlc · goose · PostgreSQL 18 · Redis 8 · imagen distroless" (latest stable wins: Go 1.27.4, Gin 1.12; ADR 0005).
- S3 Concurrency (verbatim): "una sola sentencia `UPDATE events SET seats_taken = seats_taken + $2 WHERE id = $1 AND status = 'published' AND seats_taken + $2 <= capacity RETURNING seats_taken` dentro de la transacción de reserva" (ADR 0001).
- S4 Redis: rate limit shared by replicas and idempotency "en curso" with `SET NX PX 30000` (ADR 0003; fixed windows per spec §3.5).
- S5 Server interfaces generated with oapi-codegen strict-server: replaced by hand-written handlers to keep spec §3.1 precedence (ADR 0004).
- S6 Outbox with `SELECT … FOR UPDATE SKIP LOCKED` in a worker goroutine (local-lite: leases on SQLite; SKIP LOCKED in the PostgreSQL phase); OTel (`otelgin`); `/metrics` with `prometheus/client_golang`.
- S7 Tests (verbatim): "carrera propia con 500 goroutines y `-race` activado en toda la suite; fuzzing nativo (`go test -fuzz`) sobre el decodificador de cursor y el verificador de firmas; `golangci-lint` (perfil estricto con `gosec`, `errorlint`, `exhaustive`); cobertura ≥ 85 %; `govulncheck` en CI".
- S8 Security: ES256 with `WithValidMethods`, argon2id, parameterized SQL (sqlc), distroless non-root image.
- S9 Conformance (family §6): 100 % Hurl, 0 Schemathesis failures, exact race invariants, ZAP without High, own line coverage ≥ 85 %.
- S10 Docs: ADRs "UPDATE condicional frente a FOR UPDATE", "sqlc en lugar de ORM", "Redis solo para lo que se puede perder"; README EN/ES; `aforo.impl.yaml`.
- S11 Protocol obligations: devlog v1, seguimiento-v2, `portfolio.yaml`, local gates, §9.
- S12 Contract 1.1.0 (`r1-aforo-spec` tag `v1.1.0`, `docs/spec.md` RN-09, RN-12, RN-13, RN-14, §3.8): #7 a `PATCH` (event, venue or member) that changes no field is a no-op that keeps `version` and the ETag, writes no audit entry and emits no webhook; #15 `DTSTART`/`DTEND` in UTC, `YYYYMMDDTHHMMSSZ`, with no `TZID` and no `VTIMEZONE`; #16, #17, #18 already compliant, proved by the suite.
- S13 Contract 2.0.0 (`r1-aforo-spec` tag `v2.0.0`, `docs/spec.md` RN-15, RN-12, §3.1, §3.5, §3.9; `docs/migration-2.0.md`; issue #3): `addMember` "ALWAYS answers `202` with an `Invitation`" and "MUST NOT look up whether the email has an account"; per-user `invite` limit 20 per 600 s, every outcome counts; owner list and revoke of invitations; invitee list and accept (`201 Membership`); audit `invitation.create`, `invitation.revoke`, `invitation.accept` + `membership.create`; reset clears invitations; calendar tokens stay organization-scoped (2.0.0 erratum to #16).

## Tasks
| ID | Task | Specs | Route | Status | Commit |
|---|---|---|---|---|---|
| T1 | Bootstrap repo, tracking, devlog, pinned spec, suite installed | S1, S11 | inline | done | 0dc8360 |
| T2 | Schema, sqlc queries, goose, seed loader, single-writer store | S2, S3 | inline | done | 0dc8360 |
| T3 | Auth, JWT ES256, argon2id, refresh rotation, rate limits on Redis | S4, S8 | inline | done | 0dc8360 |
| T4 | Orgs, members, venues, events with ETag and RBAC | S5 | inline | done | 0dc8360 |
| T5 | Bookings with the conditional UPDATE, idempotency PG + Redis, waitlist, promotion | S3, S4 | inline | done | 0dc8360 |
| T6 | Outbox dispatcher, webhooks, audit, CSV, iCal, metrics, OTel | S6 | inline | done | 0dc8360 |
| T7 | Conformance green (fast and full) | S9 | inline | done (fast 246/246, full 344/344) | 0dc8360 |
| T8 | Unit and integration tests, own race, fuzzing, lint, govulncheck, coverage gate | S7 | inline | done (85.4 % lines, 76 tests) | 4c627cc, 1ec2487 |
| T9 | README EN/ES, ADRs, manifests, reviews, release | S10, S11 | inline | done (reviews resolved, full 344/344 on 1ec2487, tag v1.0.0) | 4c627cc, 1ec2487 |
| T12 | Follow contract 1.1.0: #7 no-op PATCH, #15 UTC iCal, pin #16-#18 with tests, spec pin and results | S12 | inline | done (RED then GREEN; ci green; full 350/350 on 8d9151c; tag v1.0.1) | 7366137, 8d9151c |
| T13 | Follow contract 2.0.0: uniform invitations (RN-15), `invite` limit, owner and invitee invitation operations, migration, spec pin and results | S13 | inline | done (RED 7 failing then GREEN; ci green, fast 273/273; full 379/379 on 5e034a1; tag v1.1.0) | 5e034a1 |
| T10 | Review ADRs tagged revisable-por-miguel (0002-0006) | S10 | user | needs-miguel (accept or change each ADR) | |
| T11 | Make the repository public when decided | S1 | user | needs-miguel (kept private by Miguel's instruction) | |

## Log
- L1 (2026-11-21) Request (Miguel, AskUserQuestion), verbatim: "Yes, L51 → L04 → L02 → L08".
- L2 (2026-11-21) Toolchains approved by Miguel: Go, .NET, Ruby per project; then sqlc, uv + Python 3.13 and the spec's npm packages ("Yes, all of them").
- L3 (2026-11-21) Git identity decided by Miguel (AskUserQuestion), verbatim: "Keep the noreply" (repo-local `Miguel <id+Trysac@users.noreply.github.com>`).
- L4 (2026-11-21) Brief from the R1 manager session: bring L04 to spec 1.1.0 (#7 and #15 change; #16, #17, #18 expected compliant), branch `feat/spec-1.1`, tag the next patch. Kept the noreply identity per L3. Pre-existing fuzz finding fixed in 8d9151c (E008). Gate green; full suite 350/350 (acceptance 59, security 135, webhooks 6, race 5, contract 47, newman 98).
- L5 (2026-11-21) Brief from the R1 manager session: bring L04 to spec 2.0.0 (uniform invitations, issue #3), branch `feat/spec-2.0`, tag the next minor (`v1.1.0`) because the API changed. Kept the noreply identity per L3 and the organization-scoped calendar-token revoke (#16 erratum). New tests failed first (7), then passed. sqlc is not installed on this machine, so the invitation queries were written in the generated style and `sqlc-drift` skipped (E012). Gate green (coverage 85.4 %); full suite 379/379 (acceptance 63, security 148 including SEC-ENUM-01, webhooks 6, race 5, contract 51, newman 106).

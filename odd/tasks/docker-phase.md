# Docker phase

Objective: Run every check that needs containers once Miguel authorizes Docker for this repo.
Branch: `main`
Delivery: direct merge to main after local `make ci`
Runner: `docker compose -f compose.yaml -f compose.lite.yaml -f compose.test.yaml up -d --wait`, then conformance with `AFORO_CONFORMANCE_TARGET` (docs/docker-phase.md)

## Specs
- S1 Protocol §3.0.5: every task that needs Docker is listed here as `needs-miguel` with the RAM estimate.

## Tasks
| ID | Task | Specs | Route | Status | Commit |
|---|---|---|---|---|---|
| D1 | PostgreSQL 18 adapter: sqlc `postgresql` engine + pgx v5 pool (25 per replica) on `db/postgres/schema.sql`; outbox with `FOR UPDATE SKIP LOCKED`; integration tests with Testcontainers-go | S1 | inline | done (Testcontainers 2/2 on postgres:18.7: 300-way race exact, SKIP LOCKED never shares). Wave 2 (2026-12-21): API wired through one store port, ADR 0007; the Go API suite and the two-replica tests pass on PostgreSQL 18.7 |  |
| D2 | `compose.yaml`: two replicas behind Caddy, Redis 8, PostgreSQL 18; full suite against it (shared rate limits and in-flight keys) | S1 | inline | done (2026-12-21, wave 2: API on PostgreSQL through one store port, ADR 0007; full conformance **379/379** through Caddy against two replicas on PostgreSQL; Caddy health probes every 2 s, E020) |  |
| D3 | Distroless image (`Dockerfile`), size, Trivy scan, read-only filesystem | S1 | inline | done (distroless 67.5 MB nonroot; Trivy image and fs 0 High/Critical; wave 2: 73 MB with the PostgreSQL backend linked, Trivy image and fs still 0) |  |
| D4 | OWASP ZAP API scan against the compose stack (0 High) | S1 | inline | done (ZAP 2.17.1 authenticated: 0 High, 0 Medium, 1 Low CORP; wave 2 against two replicas on PostgreSQL: the same, 61 URLs imported, 161 visited) |  |
| D5 | `go test -race` over the whole suite in a Linux container (needs cgo) | S1 | inline | done (go test -race in Linux: 8/8 packages, no data race; wave 2: 8/8 on SQLite and internal/api + internal/store on PostgreSQL, no data race) |  |
| D6 | k6 bench with 1 and 2 replicas (max RPS with p99 < 250 ms, Redis latency on the rate limit) and lock contention sampling | S1 | inline | done (1 replica 12-17: ~1,940/s at p99 164 ms on the rate-limited path; 2 replicas on PostgreSQL 12-21: 3,000/s at p99 4.6 ms on that path, and on the 200-only path over 2,500 members ~2,950/s at p99 52 ms, 0 failed; lock sampling under the booking bench showed the organization lock as the bottleneck (~160/s), bookings now lock their event: 658/s at 800/s target, ADR 0008; failover 0 failed with stop or kill; docs/docker-phase.md) |  |
| D7 | Jaeger and the webhook receiver in compose; OTLP traces end to end | S1 | inline | done (Jaeger 2.11.0 receives aforo-l04; HTTP spans only; wave 2: both replicas report, told apart by service.instance.id) |  |

## Wave 3 (2026-12-22): vulnerabilities, tracing, lease, pagination

Miguel: every vulnerability has to be fixed; the other decisions are delegated. Each decision below is
"Accepted (decision delegated by Miguel, 2026-12-22)" with its reason in the ADR named.

| ID | Task | Route | Status | Commit |
|---|---|---|---|---|
| W3-1 | Vulnerability sweep: govulncheck, osv-scanner, `trivy fs` and `trivy image` on every image, all severities; fix everything with a fix | inline | done (before: 14 Critical / 444 High over the compose images, API 0 / 0 / 4 Unknown, 1 Low misconfig; after: 0 / 0 everywhere except the Jaeger binary 0 / 9 / 6 Medium / 1 Unknown, listed by ID in docs/security-notes.md; ADR 0010) |  |
| W3-2 | SQL (otelpgx) and Redis (redisotel) spans; Jaeger shows a booking trace with SQL spans; overhead on vs off | inline | done (ADR 0009; 492 of 492 booking traces read back from Jaeger have `GetEventForUpdate`; reads at 1,000/s p99 11.6 -> 19.4 ms, bookings below saturation within noise, 800/s target 754 -> 689/s; probes not traced; Jaeger bounded, E032) |  |
| W3-3 | No OTLP exporter without an endpoint | inline | done (0 export errors per replica in the default profile) |  |
| W3-4 | Lease webhook deliveries with `FOR UPDATE SKIP LOCKED`; booking bench before and after | inline | done (`LeaseDelivery` waits 9 / 62 / 36 -> 0 / 0 / 0 at 200 / 400 / 800 per s; `TestLeaseSkipsALockedDelivery` on PostgreSQL) |  |
| W3-5 | Keyset pagination where the contract allows it | inline | done (ADR 0011: bookings of an event, deliveries, audit; conformance 379/379) |  |
| W3-6 | Coverage above 85.0 % with real tests | inline | done (85.5 %, 108 tests) |  |
| W3-7 | Small fixes found on the way | inline | done (receiver never ran, E027; Redis read-only + snapshots, E031; Jaeger memory, E032; HEALTHCHECKs; `aforo probe`) |  |
| W3-8 | Re-scan the final images after the HEALTHCHECK rebuild | inline | done (API, edge, PostgreSQL, Redis, receiver 0; Jaeger the same 9 High / 6 Medium / 1 Unknown IDs; `trivy fs` 0) |  |
| W3-9 | ZAP and `-race` again after the edge swap | inline | done (ZAP 1 Low CORP -> header at the edge -> 0 alerts; `-race` found E033 on PostgreSQL, fixed, clean, replica tests x20) |  |
| W3-10 | Pool size against `max_connections` | inline | done (25 / 10 / 40 / 48 / 25 measured; no gain, 25 stays, ADR 0012; `pool_max_conns` in the URL) |  |
| W3-11 | Newer Jaeger release | inline | done (none newer than 2.23.0 on 2026-12-22; residue documented by ID) |  |
| W3-12 | Full conformance and failover on the final image (after E033 and CORP) | inline | done (379/379 through HAProxy in 413 s; failover kill/stop 0 failed of 40,001 / 40,000) |  |

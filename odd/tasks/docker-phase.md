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
| D2 | `compose.yaml`: two replicas behind Caddy, Redis 8, PostgreSQL 18; full suite against it (shared rate limits and in-flight keys) | S1 | inline | in-progress (2026-12-17: Caddy + 1 replica on SQLite + Redis 8, fast 273/273. Wave 2: API on PostgreSQL (ADR 0007); full profile against the two-replica stack pending) |  |
| D3 | Distroless image (`Dockerfile`), size, Trivy scan, read-only filesystem | S1 | inline | done (distroless 67.5 MB nonroot; Trivy image and fs 0 High/Critical) |  |
| D4 | OWASP ZAP API scan against the compose stack (0 High) | S1 | inline | done (ZAP 2.17.1 authenticated: 0 High, 0 Medium, 1 Low CORP) |  |
| D5 | `go test -race` over the whole suite in a Linux container (needs cgo) | S1 | inline | done (go test -race in Linux: 8/8 packages, no data race) |  |
| D6 | k6 bench with 1 and 2 replicas (max RPS with p99 < 250 ms, Redis latency on the rate limit) and lock contention sampling | S1 | inline | in-progress (1 replica, rate-limited read path: ~1,940/s at p99 164 ms; 2 replicas need PostgreSQL wiring) |  |
| D7 | Jaeger and the webhook receiver in compose; OTLP traces end to end | S1 | inline | done (Jaeger 2.11.0 receives aforo-l04; HTTP spans only) |  |

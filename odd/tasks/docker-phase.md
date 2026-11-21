# Docker phase

Objective: Run every check that needs containers once Miguel authorizes Docker for this repo.
Branch: `main`
Delivery: direct merge to main after local `make ci`
Runner: `docker compose up -d --wait && make conformance`

## Specs
- S1 Protocol §3.0.5: every task that needs Docker is listed here as `needs-miguel` with the RAM estimate.

## Tasks
| ID | Task | Specs | Route | Status | Commit |
|---|---|---|---|---|---|
| D1 | PostgreSQL 18 adapter: sqlc `postgresql` engine + pgx v5 pool (25 per replica) on `db/postgres/schema.sql`; outbox with `FOR UPDATE SKIP LOCKED`; integration tests with Testcontainers-go | S1 | inline | needs-miguel (authorize Docker; estimated RAM: 1.5 GB) | |
| D2 | `compose.yaml`: two replicas behind Caddy, Redis 8, PostgreSQL 18; full suite against it (shared rate limits and in-flight keys) | S1 | inline | needs-miguel (authorize Docker; estimated RAM: 2.5 GB) | |
| D3 | Distroless image (`Dockerfile`), size, Trivy scan, read-only filesystem | S1 | inline | needs-miguel (authorize Docker; estimated RAM: 1 GB) | |
| D4 | OWASP ZAP API scan against the compose stack (0 High) | S1 | inline | needs-miguel (authorize Docker; estimated RAM: 2 GB) | |
| D5 | `go test -race` over the whole suite in a Linux container (needs cgo) | S1 | inline | needs-miguel (authorize Docker; estimated RAM: 1.5 GB) | |
| D6 | k6 bench with 1 and 2 replicas (max RPS with p99 < 250 ms, Redis latency on the rate limit) and lock contention sampling | S1 | inline | needs-miguel (authorize Docker; estimated RAM: 3 GB) | |
| D7 | Jaeger and the webhook receiver in compose; OTLP traces end to end | S1 | inline | needs-miguel (authorize Docker; estimated RAM: 1 GB) | |

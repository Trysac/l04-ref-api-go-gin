# ADR-0005: Toolchain versions, operations defaults and what waits for the docker phase

- Status: accepted
- Amended by: ADR-0010 (HAProxy edge instead of Caddy; Alpine-based derived images; distroless Debian 13, 2026-12-22)
- Date: 2026-11-21
- Deciders: L04 principal engineer (agent)
- Tags: revisable-por-miguel

## Context and problem statement

Wave 2 §2.8: the latest stable versions win over the sheet and are recorded in an ADR. The
protocol forbids global installs (§5) and Docker (§3.0).

## Decision

| Piece | Version | Sheet said |
|---|---|---|
| Go | 1.27.4 (per user in `~/.toolchains`, `GOTOOLCHAIN=local`) | 1.25+ |
| Gin | 1.12.0 | 1.11 |
| sqlc / goose | 1.31.1 / 3.30.1 | — |
| SQLite driver (modernc) | 1.62.0 | (PostgreSQL 18, docker phase) |
| go-redis / miniredis | 9.23.0 / 2.40.0 | Redis 8 (docker phase) |
| golang-jwt | 5.3.1 | v5 |
| OpenTelemetry (otelgin) | 0.72.0 | otelgin, otelpgx |

Operations defaults:

- Outside test mode the binary refuses to start without `AFORO_WEBHOOK_SECRET_KEY` (or
  `_FILE`); without `AFORO_JWT_PRIVATE_KEY_FILE` it warns and uses an ephemeral key.
- No seed is loaded outside test mode; test mode always starts from a fresh database.
- OpenTelemetry is on only when `OTEL_EXPORTER_OTLP_ENDPOINT` is set; `traceparent` is accepted,
  propagated in responses and sent with every webhook attempt.
- `/readyz` reports the store, the applied migration, Redis, the outbox worker and the version.
- Graceful shutdown drains in-flight requests (15 s), then stops the dispatcher.
- `pprof` only on an internal address given by `AFORO_PPROF_ADDR` (off by default).

Waiting for the docker phase (`odd/tasks/docker-phase.md`):

- `go test -race` needs cgo and a C compiler, absent on this Windows laptop; the race detector
  runs in the Linux container. Concurrency is covered today by the suite's race layer and
  `TestOwnRaceRN04` (500 goroutines).
- PostgreSQL 18, Redis 8, two replicas behind Caddy, k6 bench, distroless image, Trivy, ZAP.

## Consequences

- Good: everything that can run without Docker runs in `make ci` today.
- Bad: no `-race` evidence until the docker phase.

# ADR-0009: SQL and Redis spans under each request; no exporter without an endpoint

- Status: accepted
- Date: 2026-12-22
- Deciders: L04 principal engineer (agent). Accepted (decision delegated by Miguel, 2026-12-22): proposal 2 of the wave 2 follow-up, kept because the measured overhead is small (below).

## Context and problem statement

Jaeger showed HTTP server spans only (docs/docker-phase.md D7): a request that waited 600 ms on
`GetEventForUpdate` looked like 600 ms of "handler". Finding the booking bench's bottleneck in
wave 2 took a separate `pg_locks` sampler. Separately, `compose.yaml` always set
`OTEL_EXPORTER_OTLP_ENDPOINT=http://jaeger:4318`, but Jaeger only runs with `--profile full`: in
the default profile both replicas started the exporter and logged a failed export every 5 s.

## Decision drivers

- A slow statement or a slow Redis round trip must be visible inside the request that waited.
- No cost and no noise when nobody collects traces.
- Small overhead when tracing is on (measured, not assumed).

## Considered options

1. HTTP spans only (as before).
2. **otelpgx on the pgx pool and redisotel on the go-redis client**, wired only with an endpoint.
3. Manual spans around each use case.

## Decision

Option 2, in `internal/telemetry`.

- One span per SQL statement, named after the sqlc query (`-- name: GetEventForUpdate` →
  `GetEventForUpdate`; `BEGIN`/`COMMIT` by keyword), with `db.query.text`; one span per pool
  acquire (a full pool shows up as time before the first query). otelpgx starts a span only under
  a recording parent, so the webhook worker's outbox poll (every 250 ms per replica) adds none.
- One span per Redis command or pipeline, without arguments (`WithDBStatement(false)`: the
  rate-limit keys carry user ids and client addresses).
- SQLite (local-lite) is not instrumented: one process, no network, the HTTP span is enough.
- No endpoint, no tracing: `OTEL_EXPORTER_OTLP_TRACES_ENDPOINT`, else
  `OTEL_EXPORTER_OTLP_ENDPOINT`; `OTEL_TRACES_EXPORTER=none` turns it off. Without an endpoint no
  exporter, batcher, middleware or hook is created. `compose.yaml` passes
  `${AFORO_OTLP_ENDPOINT:-}`, empty unless the caller sets it with `--profile full`.

## Consequences

- Good: a booking trace in Jaeger shows `BEGIN`, `GetOrgForShare`, `GetEventForUpdate`, the
  conditional update (`ReserveSeats`), the inserts and `COMMIT` with their durations, plus the
  Redis rate-limit and in-flight calls. The first bench with it showed where a booking waits at
  an 800/s target: ~660 ms in `pool.acquire` before the transaction (docs/docker-phase.md, wave 3).
- Measured overhead (one run per cell, shared laptop): reads at 1,000/s p50 3.70 -> 4.43 ms, p99
  11.56 -> 19.41 ms; bookings below saturation within noise; at an 800/s target 754 -> 689
  bookings/s. Small enough for an opt-in diagnostic that costs nothing when off; under load,
  `OTEL_TRACES_SAMPLER` samples it.
- Good: the default profile starts no exporter and logs no export errors.
- Bad: two more dependencies (`github.com/exaring/otelpgx`, `github.com/redis/go-redis/extra/redisotel/v9`);
  spans carry SQL text (parameters are not recorded).

## Validation

- `internal/telemetry` tests: a request's SQL and Redis spans are children of its server span, a
  statement outside a request makes no span, Redis spans carry no arguments, nothing starts without
  an endpoint; `internal/config` tests for the endpoint precedence.
- Jaeger 2.23.0 on the stack and the k6 overhead runs: docs/docker-phase.md, wave 3.

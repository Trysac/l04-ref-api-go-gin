# Docker phase (2026-12-17)

Run on the development laptop (Windows 11, Docker Desktop 4.103.0, WSL2 engine 29.10.2) once Miguel
authorized Docker. Figures are from this run only.

## Images (official, tag and digest)

| Use | Image |
|---|---|
| PostgreSQL (D1 tests, compose) | `postgres:18.7-trixie@sha256:768da55bc59463b98ff61568830df30af8bd092a37cd58b96de65ce3ceb8b2a1` |
| Redis (compose) | `redis:8.6.10@sha256:4c41cbb77010dfba6ef03ec6c76c031f898cc4e619c9223860deb1ccf8a13728` |
| Edge (compose) | `caddy:2.10.2@sha256:c3d7ee5d2b11f9dc54f947f68a734c84e9c9666c92c88a7f30b9cba5da182adb` |
| Build stage, `-race` | `golang:1.27.5-bookworm@sha256:d4287285014a0f2664e06158c254c19ac707abbdc2120e66cf6a5b6b6d29ed8f` |
| Runtime | `gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab` |
| Traces (profile `full`) | `jaegertracing/jaeger:2.11.0@sha256:b585df1b6299bbbd16bf7c679da30389349736e4b6bc8f4f500142a75bf26ca8` |
| Webhook receiver (profile `full`) | `python:3.13.18-slim@sha256:168d3a5d10f2152f8e8d77b6843ac82c22a846cfefeef7afdf9aa630404e82a7` |
| Trivy (D3) | `aquasec/trivy:0.77.0@sha256:6c905f47039ccead7e05e9c452b9a880e02d5a410d7eb6b70fa71fd9f7f54a36` |
| ZAP (D4) | `zaproxy/zap-stable:2.17.1@sha256:d0fa70b1d435b883ed66ab97f8b50a5406dc75e9fbaeef80a8884293c8f9437c` |
| k6 (D6) | `grafana/k6:1.8.3@sha256:2cd9cd09e4119340a122aaf06f30cf3009c19db23b87954909fba0d3eda58e08` |

## D1 — PostgreSQL adapter

`TESTCONTAINERS_RYUK_DISABLED=true go test -count=1 -tags docker ./internal/store/pg/`: **2/2 passed in
46 s**: the conditional UPDATE under 300 concurrent transactions gives exactly 50 confirmed, 25
waitlisted, 225 full; two dispatchers claiming 20 due deliveries with `FOR UPDATE SKIP LOCKED` never
share one.

The API itself is not wired to PostgreSQL yet: the handlers use the SQLite sqlc types
(`internal/store/db`), and the PostgreSQL ones (`internal/store/pg`) differ in 77 generated methods
(`pgtype.Timestamptz` instead of RFC 3339 strings, `int32`/`bool` instead of `int64`), and
`internal/config` refuses a `postgres://` URL. Wiring it is a scope decision (Miguel); see D2.

## D2 — compose stack (partial)

`compose.lite.yaml` runs Caddy → one replica on SQLite (tmpfs) → the real Redis 8 (rate limits and
in-flight keys in Redis, not miniredis); `compose.test.yaml` adds test mode
(`AFORO_TEST_BIND_ANY=true`, honoured only with test mode; the port stays on 127.0.0.1).
Secrets: `python scripts/compose_secrets.py` (random, git-ignored, values not printed).

- Fixes found on the way: Redis took Caddy's fixed address (E015, dynamic `ip_range` now starts at
  .128); the edge hid `/metrics`, which the contract documents (E016, `AFORO_EDGE_HIDDEN`).
- `AFORO_CONFORMANCE_TARGET=http://127.0.0.1:20480 AFORO_CONFORMANCE_RECEIVER_URL=http://host.docker.internal:29101 python scripts/conformance.py --fast`:
  **273/273** through Caddy and Redis (acceptance 63, security 148, webhooks 6, race 5, contract 51).
- Not run: two replicas on PostgreSQL (needs the wiring above) and the full profile (300-client race
  layer, waits for the WSL memory limit after the l02 reboot).

## D3 — image

Distroless static, `nonroot:nonroot`, read-only in compose. **67.5 MB**, build 1 min 56 s (cold).
Trivy 0.77.0: image (Debian 12.15 packages and the Go binary) **0** High/Critical; `fs` on the
repository (vuln, secret, misconfig; ignored `reports/`, `bin/`, `deploy/secrets/` skipped) **0**:
`go.mod` 0, Dockerfile 0. Without skipping `reports/`, Trivy flags the throwaway key the
conformance non-test probe writes there (git-ignored, never committed).

## D4 — OWASP ZAP API scan

Production-like stack (no test mode), scanned from the compose network through Caddy, OpenAPI from
`/openapi.json`, authenticated as a user registered through the API with one organization.
61 imported URLs, 161 visited, 38 s. **0 High, 0 Medium**; FAIL 0, WARN 1, PASS 119. Low:
`Cross-Origin-Resource-Policy` missing (90004) on 4 responses. Informational: expected 4xx, the
calendar feed token in the URL (by contract), non-storable content, auth and session responses.

## D5 — `go test -race` on Linux

`go test -race -count=1 ./...` in the pinned golang image (cgo on): **8/8 packages ok, no data race**,
113 s including the module download.

## D6 — bench (partial)

`bench/k6-read.js`, one replica, k6 on the same laptop, 20 s per rate, the events list of one
organization with one owner token. The contract's per-user quota (120/min) answers most requests
429, so this measures the whole path with the Redis rate-limit round trip (200 and 429 expected,
0 unexpected):

| Target rate | Achieved | p50 | p95 | p99 |
|---|---|---|---|---|
| 500/s | 500/s | 2.8 ms | 4.0 ms | 10.3 ms |
| 1,000/s | 999/s | 3.0 ms | 5.7 ms | 12.3 ms |
| 2,000/s | 1,938/s | 17.1 ms | 103.2 ms | 164.2 ms |
| 3,000/s | 2,507/s | 16.7 ms | 245.6 ms | 677.0 ms |

Highest measured rate with p99 < 250 ms: about 1,940/s. Memory under load: API 68 MiB, Redis 5 MiB.
Not run: the same with 2 replicas (PostgreSQL wiring), a 200-only read run (needs a pool of about
1,000 users to stay under the quota) and lock-contention sampling.

## D7 — Jaeger

`--profile full`: Jaeger receives the service `aforo-l04` (`OTEL_SERVICE_NAME` added to compose;
without it the SDK reported `unknown_service:aforo`). Spans are HTTP server spans; Redis and SQL
calls are not instrumented.

## Teardown

`docker compose --profile full --profile postgres-wiring -f compose.yaml -f compose.lite.yaml -f compose.test.yaml down -v`,
Trivy cache volume and local images removed; `docker ps -a` and `docker volume ls` empty. Peak system
RAM during the phase 70.4 %; largest container ZAP 1,045 MiB.

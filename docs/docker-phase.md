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

## Wave 2 (2026-12-21) — two replicas on PostgreSQL

Miguel's green light for backlog item 5. The API now runs on PostgreSQL through one store port
(ADR 0007); `compose.yaml` is the real stack: Caddy → api1 + api2 (image `aforo-l04:local`, built
from 94f3409, 73 MB, 93 s with a warm base) → PostgreSQL 18.7 + Redis 8.6. Test mode:
`docker compose -f compose.yaml -f compose.test.yaml up -d --wait --no-build`.

| Check | Before (2026-12-17) | Wave 2 (2026-12-21) |
|---|---|---|
| Stack under test | Caddy + 1 replica on SQLite + Redis | Caddy + **2 replicas on PostgreSQL** + Redis |
| Conformance through Caddy | fast 273/273 | **full 379/379** (acceptance 63, security 148, webhooks 6, race 5 incl. 300 clients on 50 seats, contract 51, Newman 106; 404 s) — `evidence/2026-12-21/conformance-L04.json` |
| Go suite on PostgreSQL | not possible | `AFORO_TEST_DB_URL=… go test ./internal/api/` green, incl. three two-replica tests |
| `go test -race` (Linux, golang 1.27.5) | 8/8 packages, SQLite | 8/8 packages on SQLite (142 s) **and** `internal/api` + `internal/store` on PostgreSQL (255 s): no data race |
| Trivy 0.77.0 High/Critical | image 0, fs 0 | image 0 (Debian 12.15 + Go binary), fs 0 (`go.mod`, Dockerfile) |

Correctness under two replicas (ADR 0007, `internal/api/replicas_test.go`, two servers on one
database with separate Redis instances): with the organization row locked the 300-client race is
50/25/225, 20 concurrent cancels of one booking give one 200 and 19 409 with one promotion, and one
Idempotency-Key gives one original. With the `FOR UPDATE` reads switched off the cancel applied
twice (two 200, eighteen 500).

Problems found on the stack: Caddy's default 30 s active health interval kept the edge at 503 for
~30 s after a cold start (E020; now 2 s probes and a 3 s retry on the other replica: the edge
answered 200 88 ms after a Caddy restart); the Docker engine restarted under memory pressure while
waiting for the lock (E021, stack brought up again).

ZAP 2.17.1 against a production-like copy of the stack (second compose project, own subnet, no
published ports; two replicas on PostgreSQL), authenticated as a user registered through the API:
61 URLs imported, 161 visited, 152 s; **0 High, 0 Medium**, 1 Low (`Cross-Origin-Resource-Policy`
missing, 5 responses), 4 informational; FAIL 0, WARN 1, PASS 119. Jaeger 2.11.0 (`--profile full`)
receives `aforo-l04` from both replicas; `OTEL_RESOURCE_ATTRIBUTES=service.instance.id=api1|api2`
(compose) tells them apart (65 recent traces: 33 api1, 32 api2). Spans are still HTTP only.

### D6 bench, two replicas (k6 1.8.3 from the compose network, 20 s per rate)

Rate-limited path (one owner token, mostly `429` from the Redis quota, as on 2026-12-17):

| Target rate | Achieved | p50 | p95 | p99 | Before p99 (1 replica, 12-17) |
|---|---|---|---|---|---|
| 500/s | 500/s | 1.92 ms | 2.37 ms | 3.18 ms | 10.3 ms |
| 1,000/s | 1,000/s | 1.88 ms | 2.45 ms | 2.87 ms | 12.3 ms |
| 2,000/s | 2,000/s | 2.09 ms | 2.82 ms | 3.73 ms | 164.2 ms |
| 3,000/s | 3,000/s | 2.44 ms | 3.42 ms | 4.61 ms | 677.0 ms (2,507/s achieved) |

No request failed. Not a clean A/B: on 12-17 the laptop also ran other agents' stacks, and the
path barely touches the database; the 12-17 ceiling (~1,940/s at p99 < 250 ms) is not reached
at 3,000/s now. Memory after the runs: api1 43 MiB, api2 44 MiB, PostgreSQL 206 MiB, Redis 8 MiB,
Caddy 25 MiB.

200-only read path: the same list spread over a pool of 2,500 members of the organization, so
every request reaches PostgreSQL through one of the two replicas; any non-200 counts as failed.
Each row is a 20 s run on a fresh pool (reset, new members), and requests go round-robin over the
pool with a test-wide counter, so each member stays far under its 120/min quota:

| Target rate | Achieved | p50 | p95 | p99 | Failed | Dropped (k6 out of VUs) |
|---|---|---|---|---|---|---|
| 500/s | 500/s | 3.32 ms | 4.66 ms | 5.28 ms | 0 of 10,000 (0 × 429) | 0 |
| 1,000/s | 1,000/s | 4.13 ms | 5.78 ms | 7.45 ms | 0 of 20,001 (0 × 429) | 0 |
| 2,000/s | 1,998/s | 4.78 ms | 8.48 ms | 13.27 ms | 0 of 39,971 (0 × 429) | 29 |
| 3,000/s | 2,950/s | 10.28 ms | 33.69 ms | 52.27 ms | 0 of 59,032 (0 × 429) | 970 |
| 4,000/s | 2,708/s | 79.97 ms | 265.53 ms | 344.67 ms | 0 of 54,337 (0 × 429) | 25,658 |

Highest rate with p99 < 250 ms on the 200-only path: about 2,950/s (p99 52 ms); at a 4,000/s
target the laptop tops out near 2,700/s. k6, Caddy, both replicas, PostgreSQL and Redis share one
laptop, so the top rows measure the laptop as much as the service. Memory after the series: api1
63 MiB, api2 83 MiB, PostgreSQL 199 MiB, Redis 12 MiB, Caddy 55 MiB of its then 64 MiB limit (raised to
192 MiB below, E026). Two earlier series were discarded: one ran all rates on one pool
(members carried quota from run to run), and one picked tokens with a per-VU counter that
overlapped between VUs and pushed some members over the quota (2,406 × 429 at 3,000/s, E022).

### Follow-up (2026-12-21, evening): contention, failover, Caddy memory, PostgreSQL tests

**Booking contention (D6 lock sampling).** `bench/k6-book.js`: one organization, 20 published
events, 2,000 members, every request a real booking (201, 0 failed in every run), 20 s per rate;
`pg_stat_activity` and `pg_locks` sampled every 100 ms. With every mutation locking its
organization (ADR 0007) bookings of one organization topped out near 160/s, with ~40 of the 50
pooled connections queued on `GetOrgForUpdate` (`tuple:organizations`). Bookings now take a shared
organization lock and lock their event (ADR 0008):

| Target | Before: achieved / p50 / p99 | After: achieved / p50 / p99 | Waiting on a lock, before → after (avg) |
|---|---|---|---|
| 100/s | 93/s / 8.8 ms / 17 ms | 90/s / 11 ms / 21 ms | 0.01 → 0 |
| 200/s | 159/s / 861 ms / 1.83 s | 169/s / 15 ms / 30 ms | 40.6 → 0.12 |
| 400/s | 122/s / 2.45 s / 5.93 s | 354/s / 15 ms / 60 ms | 38.8 → 0.11 |
| 800/s | 161/s / 2.22 s / 4.04 s | 658/s / 270 ms / 609 ms | 40.2 → 13.6 (on `GetEventForUpdate`) |

**Failover.** k6 at 1,000/s for 40 s over the member pool (200 expected), api2 taken down at
+10 s and started at +25 s:

| Run | Caddy | Failed | Notes |
|---|---|---|---|
| `docker stop` (graceful) | health 2 s | 8,835 × 401 + 1 × 404 after the restart | the restarted replica reseeded the shared database (E024) |
| `docker stop` | after E024 | 0 of 39,686 | stop drains in 7.4 s; api2 ready 1.5 s after start |
| `docker kill` | health 2 s | 198 × 502 within ~1 s, then 0 | routed to the dead replica until the next probe (E025) |
| `docker kill` | + passive health, GET/HEAD retry | 0 of 39,936 | |
| `docker stop` | + passive health, GET/HEAD retry | 0 of 40,001 | stop 5.2 s; api2 ready 1.2 s after start |

**Caddy memory.** With its 64 MiB limit the cgroup peak reached the cap (67.3 MB) at 3,000-4,000/s.
Measured again with a 256 MiB limit: 56 MiB idle, 97 MiB after 3,000/s, 126 MiB after a 4,000/s
target (3,192/s achieved, p99 266 ms; the laptop was also running another agent's stack). The
limit is now 192 MiB (E026).

**PostgreSQL tests.** `make test-pg` starts a throwaway PostgreSQL (pinned image, 512 MiB, random
password, removed at the end), runs the `docker`-tagged adapter tests (Testcontainers, 512 MiB,
reaper off) and the whole Go suite with `AFORO_TEST_DB_URL`: green in 90 s. Not in `make ci`
(1.6 min, no Docker needed): reasons in ADR 0008.

**Full conformance after these changes**, through Caddy against the two replicas on PostgreSQL
(event locks, E024/E025 fixes, Caddy 128 MiB at the time): **379/379** in 411 s (acceptance 63,
security 148, webhooks 6, race 5 incl. RACE-01 with 300 clients, contract 51, newman 106). Memory
after the run: api1 81 MiB, api2 68 MiB, PostgreSQL 207 MiB, Redis 4 MiB, Caddy 20 MiB (peak 29 MiB).

## Teardown

`docker compose --profile full --profile postgres-wiring -f compose.yaml -f compose.lite.yaml -f compose.test.yaml down -v`,
Trivy cache volume and local images removed; `docker ps -a` and `docker volume ls` empty. Peak system
RAM during the phase 70.4 %; largest container ZAP 1,045 MiB.

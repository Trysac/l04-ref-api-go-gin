# Docker phase (2026-12-17)

Run on the development laptop (Windows 11, Docker Desktop 4.103.0, WSL2 engine 29.10.2) once Miguel
authorized Docker. Figures are from this run only.

## Images (official, tag and digest)

Wave 3 (2026-12-22, ADR 0010) replaced the first seven rows; the wave 1-2 rows below are kept as
the record of what those runs used. Current images (each `deploy/<service>/Dockerfile` adds
`apk upgrade` and a HEALTHCHECK on top of the pinned official base):

| Use | Image |
|---|---|
| Edge (compose), `deploy/haproxy` | `haproxy:3.2.29-alpine3.25@sha256:b0277d2d1dd31051fc74fe5f81b3ed1c9df10046b43a5ec3cf7eb3ce1e7a7d62` |
| PostgreSQL (compose, `make test-pg`), `deploy/postgres` | `postgres:18.7-alpine3.25@sha256:8b91ad9fee480dd9c050dd82285299bd6922db2a7cf19afb00fdb936ec561ce5` |
| Redis (compose), `deploy/redis` | `redis:8.6.10-alpine3.23@sha256:5624857f9a20b7d187dcf8d14b2aa7a5e4bf853ffb8658ceb83b6dfa74d6ab22` |
| Traces (profile `full`), `deploy/jaeger` | `jaegertracing/jaeger:2.23.0@sha256:3823829974ccfc2485d2e48b165579091f32295022ae80ca49704e2f4834116e` |
| Webhook receiver (profile `full`), `deploy/receiver` | `python:3.13.18-alpine3.25@sha256:2dafa4c95926379dcc636436837cce19e084c7c42cf65f141e011529febca06e` |
| Build stage | `golang:1.27.5-trixie@sha256:9e90ede802d84ae4c908cea5ebd9751386bd5c925d94e51c45b38844341e4e50` |
| Runtime | `gcr.io/distroless/static-debian13:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5` |

Wave 1-2 images:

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

## Wave 3 (2026-12-22) — vulnerabilities, HAProxy edge, spans, SKIP LOCKED

Same laptop, other agents' stacks running at the same time (so latencies compare within one run,
not with wave 2). Every decision: "Accepted (decision delegated by Miguel, 2026-12-22)", ADR 0009-0011.

### Vulnerabilities (W3-1, ADR 0010)

Trivy 0.77.0, all severities: 14 Critical / 444 High over the compose images before, 0 / 0 after on
every image except the Jaeger 2.23.0 binary (0 / 9, profile `full`); per-image counts and residual
IDs in docs/security-notes.md. Image sizes after: API 73.8 MB, edge 60.4 MB, PostgreSQL 453 MB,
Redis 146 MB, Jaeger 192 MB, receiver 81.1 MB.

### SKIP LOCKED lease A/B (W3-4)

The wave 2 compose (Caddy, `postgres:18.7-trixie`) with the HEAD image (`before`) and the wave 3
image (`after`), tracing off on both, `bench/book_bench.py` (one organization, k6-book.js, 20 s per
rate, `pg_stat_activity` sampled every 100 ms):

| Target/s | Image | Achieved/s | p50 ms | p99 ms | Failed | Lock waits (avg / max) | Waiting statements (samples) |
|---|---|---|---|---|---|---|---|
| 200 | before | 200.1 | 12.2 | 23.5 | 0 | 0.04 / 1 | LeaseDelivery 9 |
| 200 | after | 200.1 | 12.5 | 38.4 | 0 | 0 / 0 | — |
| 400 | before | 399.9 | 16.4 | 57.7 | 0 | 0.4 / 15 | LeaseDelivery 62, GetEventForUpdate 17 |
| 400 | after | 399.4 | 19.6 | 95.5 | 0 | 0.2 / 15 | GetEventForUpdate 41 |
| 800 | before | 795.4 | 37.8 | 142.3 | 0 | 6.34 / 24 | GetEventForUpdate 1,226, LeaseDelivery 36, GetMembership 4, GetDeliveryForUpdate 2 |
| 800 | after | 797.6 | 22.6 | 100.2 | 0 | 1.68 / 20 | GetEventForUpdate 336 |

The `LeaseDelivery` waits are gone. Latency moved both ways (p99 higher at 200 and 400, lower at
800) with one run per cell on a shared laptop: no latency claim either way, kept for the lock waits.

### Stack on the new images (W3-1, ADR 0010)

- Full conformance through HAProxy against two replicas on `postgres:18.7-alpine3.25`: **379/379**
  in 417 s (acceptance 63, security 148, webhooks 6, race 5, contract 51 in 361 s, newman 106),
  `evidence/2026-12-22/conformance-L04.json`. The first attempt stopped at the newman layer with
  `reset answered 500` after the other layers passed: Redis refused writes on its read-only
  filesystem (E031), fixed and re-run.
- Default profile, tracing off: 0 export errors in both replicas' logs (`tracing:false` in the
  start line).
- Reads (k6-read.js, pool of 2,500 members, through the edge): 1,000/s target: p99 6.69 ms, 0 failed
  of 30,001; 3,000/s target: 2,897/s, p99 82.8 ms, 0 failed, 2,052 dropped; 4,000/s target: 3,136/s,
  p99 267.5 ms, 0 failed, 16,989 dropped. Edge cgroup peak 38.5 MB (limit 128 MiB, no OOM).
- Booking bench on this stack, tracing off: 200/s p99 23.1 ms, 400/s p99 38.8 ms, 800/s target
  765.8/s p99 612.3 ms (lock waits on `GetEventForUpdate`, 0 failed).
- Failover at 1,000/s for 40 s, api2 killed or stopped at +10 s and started at +25 s: **0 failed**
  of 40,000 (kill) and 40,002 (stop), slowest request 1 s in both runs; api2 healthy
  1.19 s / 1.30 s after its start. Edge peak after both 40.2 MB.
- Memory after the runs: edge 28 MiB, api1 42 MiB, api2 26 MiB, PostgreSQL 259 MiB, Redis 6 MiB.

### Traces (W3-2, ADR 0009)

- A booking trace in Jaeger 2.23.0 (`/api/v3/traces`) has the server span and, under it, every
  statement of the use case: in the bounded run 500 traces were read back, 492 of them bookings,
  all 492 with a `GetEventForUpdate` span. The slowest one (952 ms at an 800/s target) spent
  ~660 ms in six `pool.acquire` spans before its transaction and 244 ms in `GetEventForUpdate`:
  at that rate the 25-connection pool per replica, not only the event lock, is where a booking
  waits (proposal in STATE.md).
- Default profile: no exporter, 0 export errors; with the endpoint: 0 export errors.
- Overhead, tracing off then on back to back in one lock hold (Jaeger on the same laptop, bounded
  to 2,000 traces; one run per cell):

| Bench | Off | On |
|---|---|---|
| Reads 1,000/s, 30 s | p50 3.70 ms, p99 11.56 ms, 0 failed, 118 dropped | p50 4.43 ms, p99 19.41 ms, 0 failed, 77 dropped |
| Bookings 200/s | p50 15.3 ms, p99 249.2 ms | p50 14.1 ms, p99 27.8 ms |
| Bookings 400/s | p50 17.5 ms, p99 106.0 ms | p50 17.9 ms, p99 36.2 ms |
| Bookings 800/s target | 754.0/s, p50 325.2 ms, p99 641.1 ms | 688.9/s, p50 523.5 ms, p99 755.0 ms |

  Reads pay about 0.7 ms at the median and 8 ms at p99; the booking rows below saturation move
  both ways (the laptop was shared, the off run's 200/s p99 is an outlier), and at the 800/s
  target, already past the pool, tracing costs about 9 % of the achieved rate. An earlier run
  (Jaeger unbounded, 256 MiB) gave reads p99 6.69 ms off and 32.4 ms on. Kept (ADR 0009): it
  costs nothing unless an endpoint is set, and it found the pool wait above; under load it can be
  sampled with the standard `OTEL_TRACES_SAMPLER=parentbased_traceidratio` (not measured here).
- Jaeger: in the first run it was gone by the end of the booking bench (25 failed exports per
  replica; the container was removed before its exit state was read) with its default
  100,000-trace memory store and a 256 MiB limit. Now `max_traces=2000` and 512 MiB: peak
  331 MB after the bench and the trace query, no OOM kill, 0 failed exports (E032).

### Closing checks after the edge swap (2026-12-22)

- `go test -race -count=1 ./...` in `golang:1.27.5-trixie` (the build stage image, cgo on): 10/10
  packages ok on SQLite (135 s). On PostgreSQL (`aforo-l04-postgres:local`, `-p 1 ./internal/api/
  ./internal/store/...`) the first run failed `TestTwoReplicasEventLocks`: one key sent to two
  events through two replicas booked both (E033, a real defect from ADR 0008 that the race
  detector's slowdown exposed; `make test-pg` had passed). Fixed (an unexpired idempotency record
  is never deleted); re-run: ok (317 s), and `-count=20 -run TestTwoReplicas` ok (291 s); no data race.
- OWASP ZAP 2.17.1 authenticated API scan against a production-like copy of the stack (HAProxy
  edge, test mode off, own subnet, no published ports): first 0 High, 0 Medium, 1 Low (90004 CORP
  header missing, x5) — the same result as wave 2 through Caddy. The edge now sets
  `Cross-Origin-Resource-Policy: same-origin`; re-run: **0 alerts, 120 rules passed**.

- Pool size (ADR 0012): 25 (current), 10, 40, 48 and 25 again per replica via `pool_max_conns`,
  `max_connections` 100. At the 800/s target: 784.4/s p99 313.6 ms (25), 723.6/s p99 681.0 ms (10),
  760.1/s p99 730.2 ms (40), 722.8/s p99 991.0 ms (48), 770.5/s p99 480.4 ms (25 again); 0 failed.
  Bigger pools raise the sampled lock waits on `GetEventForUpdate` (avg 15 -> 42 -> 62): 25 stays.

- Final image from `6636493` (after E033 and the CORP header; API `sha256:ef424c1776de`, edge
  `sha256:2e96bb333f14`), built under the build lock, then run under the FIFO lock (not timed),
  default profile, HAProxy edge, two replicas on PostgreSQL:
  - Full conformance through HAProxy: **379/379** in 413 s (acceptance 63, security 148, webhooks 6,
    race 5, contract 51 in 357 s with 23,879 generated cases, newman 106),
    `evidence/2026-12-22/conformance-L04.json`. The edge answers `cross-origin-resource-policy: same-origin`.
  - Failover at 1,000/s for 40 s, api2 killed or stopped at +10 s and started at +25 s: **0 failed**
    of 40,001 (kill) and 40,000 (stop), p99 6.48 ms in both, slowest request 1 s; api2 healthy
    1,071 ms / 1,150 ms after its start. Edge cgroup peak 33.6 MB, no OOM kill.
  - Memory after the runs: edge 19 MiB, api1 32 MiB, api2 19 MiB, PostgreSQL 166 MiB, Redis 7 MiB.

## Teardown

`docker compose --profile full --profile postgres-wiring -f compose.yaml -f compose.lite.yaml -f compose.test.yaml down -v`,
Trivy cache volume and local images removed; `docker ps -a` and `docker volume ls` empty. Peak system
RAM during the phase 70.4 %; largest container ZAP 1,045 MiB.

Wave 3: `docker compose -f compose.yaml -f compose.test.yaml --profile full down -v` after each run;
the wave 2 A/B stack (Caddy, trixie) down with `-v`; this repo's images (`aforo-l04:*` and the five
derived `aforo-l04-*:local`) and the old Caddy, Redis and Python base images removed; no container,
volume or network of the project left. The PostgreSQL trixie and Jaeger 2.11 base images stay: other
repos' stacks use them. Trivy used the shared `trivy-shared-cache` volume only.

Wave 3 closing checks: the stacks (`l04-ref-api-go-gin`, the ZAP copy `l04zap`) down with `-v`;
the six `aforo-l04*` images, the `golang:1.27.5-trixie` image pulled for `-race` and the
`l04-w3-gomod` module cache volume removed; no container, volume, network or image of this repo left.

Final-image run: stack down with `-v`, the four images built for it removed; no container, volume,
network or image of this repo left.

# Aforo API · Go / Gin

[Español](README.es.md)

> **The contract is not public yet.** It lives with its conformance suite in `r1-aforo-spec`, a private
> repository for now: links to it return 404, and the commands that download it (`make setup`, the conformance
> profiles) only work for its owner. The results below come from local runs, with their evidence in this repository.

![conformance](https://img.shields.io/badge/aforo%20conformance-379%2F379-brightgreen)
![coverage](https://img.shields.io/badge/coverage-%E2%89%A585%25-brightgreen)
![go](https://img.shields.io/badge/go-1.27-blue)
![license](https://img.shields.io/badge/license-MIT-blue)

A booking API for events with limited seats (talks, workshops, rooms) that never sells a seat it
does not have. It implements the shared [Aforo contract 2.0.0](https://github.com/Trysac/r1-aforo-spec)
(OpenAPI 3.1, 45 operations) in Go and is graded by the family's black-box conformance suite.
This is the R1 twin of **performance and minimal footprint**: one atomic SQL `UPDATE` decides
every booking, typed SQL with sqlc, and Redis for rate limits shared by replicas.

## Result on the conformance suite

| Profile | Result | Evidence |
|---|---|---|
| Full (acceptance, security, webhooks, race with 300 clients on 50 seats, Schemathesis with 500 examples per operation, Newman) | **379 / 379** | [`evidence/2026-11-21/conformance-L04.json`](evidence/2026-11-21/conformance-L04.json) |
| Fast (`make ci`) | 273 / 273 | `devlog/ci.jsonl` |
| Own tests | Go unit and integration tests, own race with 500 goroutines, fuzzing, ≥ 85 % lines | `make test` |

What the races prove today: locally every mutation runs on SQLite's single writer, so they prove the
use cases stay exact under concurrent HTTP traffic. The conditional UPDATE against concurrent
PostgreSQL transactions is proven by the `docker`-tagged tests ([ADR 0006](docs/adr/0006-local-lite-to-postgres-mapping.md)).
On 2026-12-21 the full profile also passed **379/379 through Caddy against two replicas on
PostgreSQL 18** ([ADR 0007](docs/adr/0007-one-store-port-two-backends.md),
[`evidence/2026-12-21/conformance-L04.json`](evidence/2026-12-21/conformance-L04.json)); latency
figures with 1 and 2 replicas are in [`docs/docker-phase.md`](docs/docker-phase.md).

## Start in 3 commands

Go 1.27 (per user), Python 3 and `uv` for the suite. No Docker needed for local-lite.

```bash
make spec            # pin r1-aforo-spec v2.0.0 in .aforo-spec and install the suite
make up              # API in test mode on 127.0.0.1:20480 (SQLite + embedded Redis)
make e2e             # full conformance profile against two fresh instances
```

Without `make`: `python scripts/run_ci.py ci | e2e | eval | load`. `make doctor` explains what is
missing.

| Port (127.0.0.1) | Use |
|---|---|
| 20480 | API in test mode (`make up`, conformance target); the HAProxy edge in the docker phase |
| 20481 | non-test probe instance (`--non-test-target`) |
| 20486 | Jaeger UI (docker phase, `--profile full`) |
| 20490 | local webhook receiver (reserved) |

## Architecture

```mermaid
flowchart LR
  c[client] --> g[Gin router: 405, 413, 401, 429]
  g --> h[handlers: 404, 403, 400, 422, 428/412, 409]
  h -->|reads| r[(SQLite readers, WAL)]
  h -->|one transaction per mutation| w[(SQLite single writer)]
  h --> rd[(Redis: rate limits, in-flight keys)]
  w -->|outbox rows| o[dispatcher goroutine]
  o -->|HMAC-signed POST| hook[webhook receivers]
```

- `cmd/aforo`: process wiring, graceful shutdown, OpenTelemetry when configured.
- `internal/api`: one handler per contract operation, problems (RFC 9457), validation against the
  embedded OpenAPI, pagination, views.
- `internal/domain`: pure rules RN-01…RN-08, JSON Patch, CSV, iCal.
- `internal/store`: sqlc queries (`db/queries`), goose migrations (`db/migrations`), seed loader.
- `internal/redisx`, `internal/webhook`, `internal/security`, `internal/config`.
- Production design: PostgreSQL 18 (`db/postgres/schema.sql`), Redis 8, two replicas behind an HAProxy
  edge (`compose.yaml`, [ADR 0010](docs/adr/0010-edge-and-images-without-high-findings.md)), distroless image (`Dockerfile`).

## Concurrency strategy

```sql
UPDATE events SET seats_taken = seats_taken + @seats
WHERE id = @id AND status = 'published' AND seats_taken + @seats <= capacity
RETURNING seats_taken;
```

No row back means the seats do not fit: a second conditional `UPDATE` tries the waitlist, and no
row there is `409 event-full`. A `CHECK (seats_taken <= capacity)` is the safety net and a partial
unique index enforces one active booking per user. Idempotency keys are claimed in Redis
(`SET NX PX 30000`) and recorded, with the exact response bytes, in the booking transaction.
Why this and not `SELECT … FOR UPDATE` (L01's choice): [ADR 0001](docs/adr/0001-conditional-update.md).

## Decisions

| ADR | Decision |
|---|---|
| [0001](docs/adr/0001-conditional-update.md) | One conditional UPDATE instead of a row lock |
| [0002](docs/adr/0002-sqlc-and-local-lite.md) | sqlc instead of an ORM; SQLite single writer in local-lite |
| [0003](docs/adr/0003-redis-only-for-what-can-be-lost.md) | Redis only for what can be lost (fixed windows, in-flight markers) |
| [0004](docs/adr/0004-hand-written-handlers.md) | Hand-written handlers to keep the spec's error precedence |
| [0005](docs/adr/0005-toolchain-and-operations.md) | Versions, operations defaults, what waits for Docker |
| [0006](docs/adr/0006-local-lite-to-postgres-mapping.md) | How local-lite maps to PostgreSQL, and what each test proves |
| [0007](docs/adr/0007-one-store-port-two-backends.md) | One store port, SQLite and PostgreSQL behind it; mutations lock their organization |
| [0008](docs/adr/0008-bookings-lock-their-event.md) | Bookings lock their event, not their organization (measured) |

## How it was built

All code and docs were written by an AI coding agent (Claude) in one session (100 % generated),
from the R1 sheets, the contract and the spec's reference oracle; the owner's review is limited to
the ADRs marked `revisable-por-miguel`. Every step is logged in [`devlog/`](devlog/) (tokens, time, errors):
see [`docs/development-report.md`](docs/development-report.md). Independent agent reviews are in
[`docs/reviews/`](docs/reviews/). The owner reviews the ADRs marked `revisable-por-miguel`.

## Limitations

- Local-lite runs on SQLite with one writer; PostgreSQL (`AFORO_DB_URL=postgres://…`), Redis 8 and
  the two-replica stack need Docker (`compose.yaml`, [`docs/docker-phase.md`](docs/docker-phase.md)).
  On PostgreSQL bookings lock their event and organization-wide mutations their organization
  (ADR 0007, 0008); `make test-pg` runs the Go suite there (not part of `make ci`).
- `go test -race` needs cgo, which this Windows setup lacks; it runs in the pinned Linux golang
  image (docs/docker-phase.md).
- No public deployment: the API is a local demo (R1 sheet).

## Work with me

Need a backend that holds up under concurrency, or a second opinion on one? See the
[portfolio hub](https://github.com/Trysac).

## How to verify

Prerequisites: Go (go.mod pins 1.27.5), Python 3.12, uv, Node 24 and `make` (on Windows, Git Bash).

```bash
make setup   # clone r1-aforo-spec at the pinned tag into .aforo-spec, install its suite and the pre-push hook
make ci      # gofmt, vet, fuzz, lint, sqlc drift, unit tests with the 85 % gate, fast conformance, govulncheck
```

Expected: `make ci` ends with `conclusion: success`; the fast conformance profile reports 273 passed, 0 failed. Notes: if `go` is older than the `go.mod` toolchain, export `GOTOOLCHAIN=auto` (the scripts default to `local`). On Windows the Hurl layer passes about 65 file paths to `hurl`; on a long checkout path `hurl.cmd` hits the 8191-character `cmd.exe` limit. Put `hurl.exe` (from `.aforo-spec/node_modules/@orangeopensource/hurl/dist`) on `PATH` and move the `.cmd` shims aside.

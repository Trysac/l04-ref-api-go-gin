# ADR-0008: Bookings lock their event, not their organization

- Status: accepted
- Amended by: ADR-0012 (pool size measured: stays 25; at saturation the wait is the event row, 2026-12-22)
- Amended by: ADR-0010 (the edge is HAProxy; the wave 3 booking bench also measures the SKIP LOCKED lease, 2026-12-22)
- Date: 2026-12-21
- Deciders: L04 principal engineer (agent), wave 2 follow-up from the coordinator
- Amends: ADR-0007 (concurrency on PostgreSQL)

## Context and problem statement

ADR-0007 made every mutation lock its organization row (`SELECT … FOR UPDATE`), and said finer
locks were the next step "if a bench shows it matters". The booking bench of
`bench/k6-book.js` (one organization, 20 events, 2,000 members, each request a real booking,
two replicas on PostgreSQL 18, sampling `pg_stat_activity` and `pg_locks` every 100 ms) shows it
does:

| Target | Achieved | p50 | p99 | Waiting on a lock (avg / max of 50 connections) | Waiting query |
|---|---|---|---|---|---|
| 100/s | 93/s | 8.8 ms | 17 ms | 0.01 / 1 | `GetOrgForUpdate` |
| 200/s | 159/s | 861 ms | 1.83 s | 40.6 / 49 | `GetOrgForUpdate` (7,102 of 7,102 samples) |
| 400/s | 122/s | 2.45 s | 5.93 s | 38.8 / 49 | `GetOrgForUpdate` |
| 800/s | 161/s | 2.22 s | 4.04 s | 40.2 / 49 | `GetOrgForUpdate` |

Bookings of one organization topped out near 160/s: almost every pooled connection was queued on
the organization row (`tuple:organizations` was the ungranted lock), while the events they booked
were different.

## Decision drivers

- Keep every guarantee of ADR-0007 for two replicas (the tests in `replicas_test.go`).
- Keep the reasoning simple: one lock order for everything.
- Measure before adopting; keep the change only if the numbers say so.

## Considered options

1. Keep ADR-0007 (one exclusive lock per organization).
2. **Bookings take a shared lock on the organization and an exclusive lock on their event**.
3. No organization lock for bookings, only the event: a membership removal or an event-wide
   change could then interleave with a booking of the same organization.

## Decision

Option 2. Lock order everywhere: organization, then event, then that event's bookings.

- `createBooking`, `cancelBooking` and `checkIn` read the organization with `GetOrgForShare`
  (`FOR SHARE` on PostgreSQL, a plain read on SQLite's single writer). Organization-wide
  mutations keep `GetOrg` → `FOR UPDATE`, which still waits for every booking in flight and
  blocks new ones.
- `GetEvent` inside a write transaction uses its new `GetEventForUpdate` twin (the generator's
  `…ForUpdate` rule of ADR-0007), so the mutations of one event serialize: seat counters, the
  waitlist promotion, the per-member `booking-exists` check and the idempotency record of a key
  sent twice to the same event.
- Cancel and check-in read the booking, lock its event, then read the booking again: the first
  read may predate a concurrent cancel that committed while they waited.
- `createBooking` locks the event before re-checking the idempotency record, and still answers a
  replay before a not-found event. The same key sent to two different events at once is caught by
  the unique `(user, key)` record: the second transaction rolls back with
  `idempotency-in-progress` and its retry replays the first answer.

## Consequences

- Good (measured, same bench and laptop, image rebuilt with only this change and E024):

  | Target | Achieved | p50 | p99 | Waiting on a lock (avg / max) | Waiting query |
  |---|---|---|---|---|---|
  | 100/s | 90/s | 11 ms | 21 ms | 0 / 0 | — |
  | 200/s | 169/s | 15 ms | 30 ms | 0.12 / 1 | `LeaseDelivery` (webhook worker) |
  | 400/s | 354/s | 15 ms | 60 ms | 0.11 / 3 | `LeaseDelivery`, `GetEventForUpdate` |
  | 800/s | 658/s | 270 ms | 609 ms | 13.6 / 28 | `GetEventForUpdate` (1,677), `tuple:events` |

  About four times the booking throughput of one organization, and p99 at 400/s from 5.9 s to
  60 ms. At 800/s the queue is on the event rows (20 events), which is the real contention: two
  bookings of one event must serialize.
- Good: everything else is unchanged; organization-wide mutations exclude bookings as before.
- Bad: three lock levels instead of one; the order (organization, event, bookings) must hold in
  any new transaction. Deadlocks, if a future change breaks it, are retried (40P01) but cost
  latency.
- Bad: `make test-pg` (the Go suite on PostgreSQL, ~90 s, needs Docker) is the only check of the
  PostgreSQL path; it is not in `make ci`, which must run without Docker on local-lite and takes
  ~1.6 min (adding it would roughly double it and make ci depend on the Docker engine, which
  restarted twice on this laptop on 2026-12-21). It is required before pushing changes to SQL,
  the store, transactions or locking (CLAUDE.md).

## Validation

- `make test-pg`: the docker-tagged adapter tests and the whole suite on PostgreSQL green,
  including `TestTwoReplicasEventLocks` (one member with 20 keys on one event across both replicas
  gets one booking; one key sent to two events books one) and the ADR-0007 tests (300-client
  race 50/25/225, 20 concurrent cancels → one 200, one promotion; one key on both replicas → one
  original).
- Full conformance through Caddy against the two replicas: see docs/docker-phase.md.

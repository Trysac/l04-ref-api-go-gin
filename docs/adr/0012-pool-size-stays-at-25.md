# ADR-0012: The PostgreSQL pool stays at 25 connections per replica

- Status: accepted
- Date: 2026-12-22
- Deciders: L04 principal engineer (agent). Accepted (decision delegated to the coordinator by Miguel, 2026-12-22): pool tuning is development work; keep a size only with a measured gain.
- Amends: ADR-0008 (where a booking waits at saturation)

## Context and problem statement

With SQL spans (ADR 0009) the slowest booking at an 800/s target spent ~660 ms in six
`pool.acquire` spans before its transaction: the 25-connection pgx pool per replica (sheet §9) was
full. A bigger pool would let more bookings into PostgreSQL at once; a smaller one would queue
them in Go instead. PostgreSQL runs with `max_connections` 100 (measured with `SHOW`), shared by
two replicas plus maintenance connections.

## Decision drivers

- Throughput and p99 of the booking bench at 400/s and at the 800/s target (the saturated case).
- Stay below `max_connections` with both replicas full (2 × size + the samplers and `psql`).
- Measure; keep a change only for a measured gain.

## Considered options

`pool_max_conns` in `AFORO_DB_URL` (the store keeps 25 unless the URL sets it; `TestPoolSizeFromURL`),
both replicas, the same stack, one lock hold, sizes in this order: 25, 10, 40, 48, 25 again.
`bench/book_bench.py`, 20 s per rate, one organization:

| Pool per replica | Peak client connections | 400/s: achieved, p99 | 800/s target: achieved, p50, p99 | Lock waits at 800 (avg / max) |
|---|---|---|---|---|
| 25 | 53 | 398.9/s, 132.4 ms | 784.4/s, 116.7 ms, 313.6 ms | 15.2 / 29 |
| 10 | 23 | 399.7/s, 84.0 ms | 723.6/s, 415.4 ms, 681.0 ms | 0.65 / 4 |
| 40 | 83 | 397.4/s, 250.9 ms | 760.1/s, 248.1 ms, 730.2 ms | 42.4 / 56 |
| 48 | 99 | 395.6/s, 346.8 ms | 722.8/s, 415.6 ms, 991.0 ms | 62.5 / 73 |
| 25 (repeat) | 53 | 399.0/s, 102.3 ms | 770.5/s, 211.4 ms, 480.4 ms | 16.9 / 28 |

## Decision

Keep 25. No alternative gained: at the saturated rate every other size booked fewer per second
with a higher p99. A bigger pool does not remove the wait, it moves it into PostgreSQL: the
sampled lock waits on `GetEventForUpdate` grow with the pool (15 → 42 → 62 on average), because the
bookings of one event serialize on its row by design (ADR 0008). A smaller pool moves it back
into `pool.acquire` and loses throughput. The 400/s row is below saturation and within noise
(one run per cell; 10 had the lowest p99 once).

## Consequences

- Good: the pool size is now a deploy-time knob (`?pool_max_conns=N`) without a rebuild.
- Bad: at saturation a booking still waits, in the pool or on the event row; the next step for
  throughput is fewer statements inside the booking transaction, not more connections.

## Validation

Bench output kept in docs/docker-phase.md (wave 3, pool sizes); `TestPoolSizeFromURL` on PostgreSQL.

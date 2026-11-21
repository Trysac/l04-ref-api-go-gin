# ADR-0003: Redis only for what can be lost

- Status: accepted
- Date: 2026-11-21
- Deciders: L04 principal engineer (agent)
- Tags: revisable-por-miguel

## Context and problem statement

L04 is the only twin with Redis (sheet §1): rate limits shared by replicas and a hot idempotency
cache. The sheet asks for a sliding window in Lua; spec 1.0 §3.5 says fixed 60-second windows.

## Decision

- Redis holds only data whose loss is harmless:
  - `rl:<policy>:<subject>`, fixed-window counters (one `EVALSHA` per request: `INCR`, `PEXPIRE` on
    the first hit, `PTTL`). The spec wins over the sheet: windows are fixed, start at the first
    hit, and use real time.
  - `idem:<user>:<key>`, the "in progress" marker of an idempotency key (`SET NX PX 30000`).
    A second request with the same key while the first runs answers `409 idempotency-in-progress`.
- The durable truth stays in the database: the idempotency record (status and exact response
  bytes) is written in the booking transaction. If Redis is lost, rate limits reset and a 30-second
  window of in-progress detection is lost; the database's check inside the transaction still
  prevents a second booking.
- Local-lite: without `AFORO_REDIS_URL` the process starts an in-process **miniredis** and talks
  to it with the same go-redis client and Lua script, so the Redis code path is exercised without
  Docker. A ticker advances miniredis' clock with real time so TTLs expire as in Redis.

## Consequences

- Good: two replicas share limits and in-flight markers (docker phase, compose.yaml).
- Good: no data loss scenario depends on Redis persistence.
- Bad: miniredis is not Redis 8; the docker phase re-runs the suite against a real Redis (D2).

# ADR-0001: One conditional UPDATE instead of SELECT … FOR UPDATE

- Status: accepted
- Amended by: ADR-0007 (on PostgreSQL, mutations of one organization also serialize on its row; the conditional UPDATE stays the guard)
- Date: 2026-11-21
- Deciders: L04 principal engineer (agent)

## Context and problem statement

RN-04: with 300 simultaneous single-seat requests on a 50-seat event with a waitlist, exactly 50
must be confirmed, 25 waitlisted and 225 refused. Each R1 twin uses a different concurrency
strategy so readers can compare them (R1-comun §1). L01 locks the event row (`SELECT … FOR UPDATE`).

## Considered options

1. Pessimistic row lock, then decide in code (L01).
2. Optimistic version and retry.
3. **One conditional `UPDATE … RETURNING`** that only succeeds while the seats still fit (sheet §1).

## Decision

Option 3. The booking transaction runs:

```sql
UPDATE events SET seats_taken = seats_taken + @seats
WHERE id = @id AND status = 'published' AND seats_taken + @seats <= capacity
RETURNING seats_taken;
```

No row back means "does not fit": a second conditional UPDATE tries the waitlist
(`waitlist_taken + @seats <= (capacity + 1) / 2`), and no row there means `409 event-full`.
The counters are stored on the event, so the check and the increment are one atomic statement;
a `CHECK (seats_taken <= capacity)` constraint is the safety net. The pure version of the rule
(`domain.Decide`) documents RN-03 and drives a property test.

RN-02 (one active booking per user) is checked before the UPDATE in the same transaction and is
also enforced by a partial unique index `(event_id, user_id) WHERE status IN ('confirmed',
'waitlisted', 'checked_in')`.

## Consequences

- Good: the decision needs no lock held across round trips; the database does the arithmetic.
  On PostgreSQL concurrent bookings only serialize on the row for the duration of one statement.
- Good: verified by the suite's race layer (300 clients, exact split) and by an own race with 500
  goroutines (`TestOwnRaceRN04`).
- Bad: the counters are denormalized. The fingerprint recomputes them from the bookings, and a
  store test compares both for every event, so any drift is visible.
- In local-lite SQLite has a single writer (ADR 0002), which serializes the transactions anyway;
  the statement is still the guard, and it is unchanged in the PostgreSQL schema
  (`db/postgres/schema.sql`). Measuring it under PostgreSQL contention is docker-phase task D6.

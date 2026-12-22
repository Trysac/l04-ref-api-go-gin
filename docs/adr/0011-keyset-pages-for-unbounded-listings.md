# ADR-0011: Keyset pages for the listings that grow without bound

- Status: accepted
- Date: 2026-12-22
- Deciders: L04 principal engineer (agent). Accepted (decision delegated by Miguel, 2026-12-22): proposal 4 of the wave 2 follow-up, taken because the contract allows it (spec §3.3: cursors are opaque and signed) and the full fast conformance profile passes with it.
- Amends: ADR-0006 ("lists page by offset … keyset pagination is the change if it grows")

## Context and problem statement

Every list read all rows of its scope and sliced them in Go behind a signed offset cursor
(ADR-0006). Three listings grow with use and never shrink: an event's bookings (up to its
capacity plus the waitlist, 10,000 seats in the booking bench), a subscription's deliveries (one
per event per subscription, kept as history) and the organization's audit (one entry per
mutation). Reading page 1 of the audit of a busy organization read the whole audit. Offset pages
are also unstable under writes: the audit and deliveries are newest-first, so every new entry
shifts the next page by one and a client sees one row twice.

## Decision drivers

- The contract: `?limit=1..100`, `?cursor=` opaque and HMAC-signed, a modified cursor is
  `400 invalid-cursor`, stable order with ties broken by creation order (spec §3.3).
- Bounded work per page on both engines, using indexes that already exist.
- No change for the client: same parameters, same body, same ordering.

## Considered options

1. Keep offset pages (ADR-0006).
2. **Keyset pages for the three unbounded listings**: the cursor carries the key of the last row
   served; the query returns the rows after it, at most `limit + 1`.
3. Keyset pages for every listing.

## Decision

Option 2.

- The cursor payload is `{s: listing+filters, k: {t, q}}` (sort timestamp and `seq`), signed as
  before; a cursor of another listing, other filters or the old offset format is `400 invalid-cursor`.
- Event bookings: `(created_at, seq) > (t, q)` in `(created_at, seq)` order, the status filter in
  SQL (`bookings_event` index). Deliveries and audit: `seq < q`, newest first (`deliveries_webhook`,
  `audit_org`). New queries `ListEventBookingsPage`, `ListDeliveriesPage`, `ListAuditPage` on both
  engines; `ListAudit` and `ListDeliveries` are gone.
- The other listings stay on offset pages: their size is bounded by the organization (venues,
  webhooks, invitations, an organization's memberships of one user) or they filter on a derived
  value in Go (events: `status` mixes the stored status with the clock and the counters), which a
  keyset query cannot push down without moving that rule into SQL. Members are the next candidate
  if an organization grows past a few thousand (it needs an `(org_id, created_at, seq)` index).

## Consequences

- Good: a page reads at most `limit + 1` rows; a walk over a listing that is being written never
  serves a row twice or skips one that existed when the walk started
  (`TestKeysetPagesAreStableUnderWrites`).
- Good: same wire format and order; the conformance suite (fast profile, through `make ci`) passes.
- Bad: cursors issued before this change for these three listings are now `400 invalid-cursor`
  (they are short-lived page tokens; the client starts the walk again).
- Bad: two pagination helpers (`page` and `keyPage`) instead of one.

## Validation

- `TestKeysetPagesAreStableUnderWrites`: audit walked with pages of 2 equals the full listing, also
  while new entries are written between pages; bookings with and without the status filter walked
  with pages of 1; cursors of other listings, other filters and the old offset format are refused.
- `make ci` (fast conformance through the binary) and `make test-pg` (the same tests on PostgreSQL).

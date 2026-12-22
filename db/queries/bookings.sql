-- name: CreateBooking :exec
INSERT INTO bookings (id, org_id, event_id, user_id, seats, status, created_at, updated_at,
                      cancelled_at, checked_in_at)
VALUES (@id, @org_id, @event_id, @user_id, @seats, @status, @created_at, @updated_at,
        @cancelled_at, @checked_in_at);

-- name: GetBooking :one
SELECT * FROM bookings WHERE id = @id;

-- name: HasActiveBooking :one
-- RN-02 (checked_in counts as active, issue #2).
SELECT EXISTS (
    SELECT 1 FROM bookings
    WHERE event_id = @event_id AND user_id = @user_id
      AND status IN ('confirmed', 'waitlisted', 'checked_in')
) AS active;

-- name: ListEventBookings :many
SELECT * FROM bookings WHERE event_id = @event_id ORDER BY created_at, seq;

-- name: ListUserBookings :many
SELECT * FROM bookings WHERE org_id = @org_id AND user_id = @user_id
ORDER BY created_at DESC, seq DESC;

-- name: Waitlist :many
-- FIFO by createdAt, then creation order (RN-06, spec section 1).
SELECT * FROM bookings WHERE event_id = @event_id AND status = 'waitlisted'
ORDER BY created_at, seq;

-- name: SetBookingStatus :exec
UPDATE bookings
SET status = @status,
    updated_at = @updated_at,
    cancelled_at = @cancelled_at,
    checked_in_at = @checked_in_at
WHERE id = @id;

-- name: BookingCountsByStatus :many
SELECT status, COUNT(*) AS n FROM bookings GROUP BY status ORDER BY status;

-- name: SeatTotals :one
-- Recomputed from the bookings themselves (the source of truth), so the fingerprint also
-- proves that the stored counters never drift.
SELECT CAST(COALESCE(SUM(CASE WHEN status IN ('confirmed', 'checked_in') THEN seats END), 0) AS INTEGER) AS seats_taken,
       CAST(COALESCE(SUM(CASE WHEN status = 'waitlisted' THEN seats END), 0) AS INTEGER) AS waitlist_taken
FROM bookings;

-- name: EventSeatTotals :one
SELECT CAST(COALESCE(SUM(CASE WHEN status IN ('confirmed', 'checked_in') THEN seats END), 0) AS INTEGER) AS seats_taken,
       CAST(COALESCE(SUM(CASE WHEN status = 'waitlisted' THEN seats END), 0) AS INTEGER) AS waitlist_taken
FROM bookings WHERE event_id = @event_id;

-- name: ListEventBookingsPage :many
-- Keyset page (ADR 0011): the rows after (after_created_at, after_seq) in list order, at most
-- max_rows; served by bookings_event when filtered by status.
SELECT * FROM bookings
WHERE event_id = @event_id
  AND (CAST(sqlc.narg(status) AS TEXT) IS NULL OR status = sqlc.narg(status))
  AND (created_at > @after_created_at OR (created_at = @after_created_at AND seq > @after_seq))
ORDER BY created_at, seq
LIMIT @max_rows;

-- name: ReserveSeats :one
-- RN-03/RN-04, the concurrency strategy of L04 (ADR 0001): one conditional UPDATE. It only
-- succeeds while the seats still fit; no row back means "does not fit" (try the waitlist).
UPDATE events
SET seats_taken = seats_taken + @seats
WHERE id = @id
  AND status = 'published'
  AND seats_taken + @seats <= capacity
RETURNING seats_taken;

-- name: ReserveWaitlist :one
-- Second chance of RN-03: the waitlist holds ceil(capacity / 2) seats when enabled.
UPDATE events
SET waitlist_taken = waitlist_taken + @seats
WHERE id = @id
  AND status = 'published'
  AND waitlist_enabled = true
  AND waitlist_taken + @seats <= (capacity + 1) / 2
RETURNING waitlist_taken;

-- name: AdjustCounters :exec
UPDATE events
SET seats_taken = seats_taken + @seats_delta,
    waitlist_taken = waitlist_taken + @waitlist_delta
WHERE id = @id;

-- name: SetCounters :exec
UPDATE events SET seats_taken = @seats_taken, waitlist_taken = @waitlist_taken WHERE id = @id;

-- name: CreateEvent :exec
INSERT INTO events (id, org_id, venue_id, title, description, start_at, end_at, capacity,
                    waitlist_enabled, cancellation_window_minutes, status, version, created_at,
                    updated_at)
VALUES (@id, @org_id, @venue_id, @title, @description, @start_at, @end_at, @capacity,
        @waitlist_enabled, @cancellation_window_minutes, @status, @version, @created_at,
        @updated_at);

-- name: GetEvent :one
SELECT * FROM events WHERE id = @id;

-- name: GetEventForUpdate :one
-- GetEvent inside a write transaction (ADR 0008): locks the event row, so booking mutations of
-- one event serialize (lock order: organization, then event, then its bookings).
SELECT * FROM events WHERE id = @id FOR UPDATE;

-- name: ListOrgEvents :many
SELECT * FROM events WHERE org_id = @org_id ORDER BY start_at, seq;

-- name: ListPublishedEvents :many
SELECT * FROM events WHERE org_id = @org_id AND status = 'published' ORDER BY start_at, seq;

-- name: UpdateEvent :exec
UPDATE events
SET title = @title,
    description = @description,
    start_at = @start_at,
    end_at = @end_at,
    capacity = @capacity,
    waitlist_enabled = @waitlist_enabled,
    cancellation_window_minutes = @cancellation_window_minutes,
    version = version + 1,
    updated_at = @updated_at
WHERE id = @id;

-- name: SetEventStatus :exec
UPDATE events SET status = @status, version = version + 1, updated_at = @updated_at WHERE id = @id;

-- name: AllEvents :many
SELECT * FROM events ORDER BY seq;

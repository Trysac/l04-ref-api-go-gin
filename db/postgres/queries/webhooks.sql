-- name: CreateWebhook :exec
INSERT INTO webhook_subscriptions (id, org_id, url, events, description, sealed_secret, active, version, created_at)
VALUES (@id, @org_id, @url, @events, @description, @sealed_secret, @active, @version, @created_at);

-- name: GetWebhook :one
SELECT * FROM webhook_subscriptions WHERE id = @id;

-- name: ListWebhooks :many
SELECT * FROM webhook_subscriptions WHERE org_id = @org_id ORDER BY created_at, seq;

-- name: ActiveWebhooks :many
SELECT * FROM webhook_subscriptions WHERE org_id = @org_id AND active = true ORDER BY seq;

-- name: DeleteWebhook :exec
DELETE FROM webhook_subscriptions WHERE id = @id;

-- name: DeleteWebhookDeliveries :exec
DELETE FROM webhook_deliveries WHERE webhook_id = @webhook_id;

-- name: CreateDelivery :exec
INSERT INTO webhook_deliveries (id, webhook_id, org_id, event_type, payload_id, resource_id, body,
                                trace_id, status, next_attempt_at, due_unix_ms, created_at)
VALUES (@id, @webhook_id, @org_id, @event_type, @payload_id, @resource_id, @body, @trace_id,
        'pending', @next_attempt_at, @due_unix_ms, @created_at);

-- name: GetDelivery :one
SELECT * FROM webhook_deliveries WHERE id = @id;

-- name: GetDeliveryForUpdate :one
-- GetDelivery inside a write transaction (ADR 0007): the attempt record and a redeliver request
-- of the same delivery do not interleave.
SELECT * FROM webhook_deliveries WHERE id = @id FOR UPDATE;

-- name: DueDeliveries :many
-- Heads of each (subscription, resource) queue that are due and not leased: deliveries of one
-- resource keep commit order (spec section 3.6, issue #14); different resources run in parallel.
SELECT d.* FROM webhook_deliveries d
WHERE d.status = 'pending'
  AND d.due_unix_ms <= @now_ms
  AND d.lease_until_unix_ms < @now_ms
  AND d.seq = (SELECT MIN(x.seq) FROM webhook_deliveries x
               WHERE x.status = 'pending' AND x.webhook_id = d.webhook_id
                 AND x.resource_id = d.resource_id)
ORDER BY d.seq
LIMIT @max_jobs;

-- name: LeaseDelivery :one
-- The row is taken with SKIP LOCKED: when the other replica's worker is leasing it, or an attempt
-- is being recorded, this one moves on instead of queueing on the row lock (it was the most frequent
-- lock wait under the booking bench at 200-400/s, ADR 0008). No row means "not yours", as before.
UPDATE webhook_deliveries SET lease_until_unix_ms = @lease_until
WHERE id = (SELECT x.id FROM webhook_deliveries x
            WHERE x.id = @id AND x.status = 'pending' AND x.lease_until_unix_ms < @now_ms
            FOR UPDATE SKIP LOCKED)
RETURNING id;

-- name: RecordAttempt :exec
UPDATE webhook_deliveries
SET attempts = attempts + 1,
    response_status = @response_status,
    last_attempt_at = @last_attempt_at,
    status = @status,
    next_attempt_at = @next_attempt_at,
    due_unix_ms = @due_unix_ms,
    lease_until_unix_ms = 0,
    redeliver_requested = false
WHERE id = @id;

-- name: Redeliver :exec
UPDATE webhook_deliveries
SET status = 'pending', next_attempt_at = @next_attempt_at, due_unix_ms = @due_unix_ms
WHERE id = @id;

-- name: RequestRedeliver :exec
UPDATE webhook_deliveries SET redeliver_requested = true WHERE id = @id;

-- name: CountPendingDeliveries :one
SELECT COUNT(*) FROM webhook_deliveries WHERE status = 'pending';

-- name: ClaimDueDeliveries :many
-- PostgreSQL leasing (replaces DueDeliveries + LeaseDelivery of local-lite): heads of each
-- (subscription, resource) queue are claimed with FOR UPDATE SKIP LOCKED, so replicas never
-- take the same delivery and never wait for each other.
UPDATE webhook_deliveries d
SET lease_until_unix_ms = @lease_until
WHERE d.id IN (
    SELECT x.id FROM webhook_deliveries x
    WHERE x.status = 'pending'
      AND x.due_unix_ms <= @now_ms
      AND x.lease_until_unix_ms < @now_ms
      AND x.seq = (SELECT MIN(y.seq) FROM webhook_deliveries y
                   WHERE y.status = 'pending' AND y.webhook_id = x.webhook_id
                     AND y.resource_id = x.resource_id)
    ORDER BY x.seq
    LIMIT @max_jobs
    FOR UPDATE SKIP LOCKED
)
RETURNING d.*;

-- name: ListDeliveriesPage :many
-- Keyset page (ADR 0011): newest first, the deliveries before before_seq, at most max_rows.
SELECT * FROM webhook_deliveries WHERE webhook_id = @webhook_id AND seq < @before_seq::bigint
ORDER BY seq DESC
LIMIT @max_rows;

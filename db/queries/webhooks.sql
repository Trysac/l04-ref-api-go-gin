-- name: CreateWebhook :exec
INSERT INTO webhook_subscriptions (id, org_id, url, events, description, sealed_secret, active, version, created_at)
VALUES (@id, @org_id, @url, @events, @description, @sealed_secret, @active, @version, @created_at);

-- name: GetWebhook :one
SELECT * FROM webhook_subscriptions WHERE id = @id;

-- name: ListWebhooks :many
SELECT * FROM webhook_subscriptions WHERE org_id = @org_id ORDER BY created_at, seq;

-- name: ActiveWebhooks :many
SELECT * FROM webhook_subscriptions WHERE org_id = @org_id AND active = 1 ORDER BY seq;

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
UPDATE webhook_deliveries SET lease_until_unix_ms = @lease_until
WHERE id = @id AND status = 'pending' AND lease_until_unix_ms < @now_ms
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
    redeliver_requested = 0
WHERE id = @id;

-- name: Redeliver :exec
UPDATE webhook_deliveries
SET status = 'pending', next_attempt_at = @next_attempt_at, due_unix_ms = @due_unix_ms
WHERE id = @id;

-- name: RequestRedeliver :exec
UPDATE webhook_deliveries SET redeliver_requested = 1 WHERE id = @id;

-- name: CountPendingDeliveries :one
SELECT COUNT(*) FROM webhook_deliveries WHERE status = 'pending';

-- name: ListDeliveriesPage :many
-- Keyset page (ADR 0011): newest first, the deliveries before before_seq, at most max_rows.
SELECT * FROM webhook_deliveries WHERE webhook_id = @webhook_id AND seq < @before_seq
ORDER BY seq DESC
LIMIT @max_rows;

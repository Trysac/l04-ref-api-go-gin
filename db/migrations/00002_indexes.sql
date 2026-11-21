-- +goose Up
-- Review C6/C8: outbox fan-out reads the active subscriptions of an organization on every change.
CREATE INDEX webhook_subscriptions_org ON webhook_subscriptions (org_id, active, seq);
CREATE INDEX idempotency_expiry ON idempotency_records (expires_at);
CREATE INDEX refresh_expiry ON refresh_tokens (expires_at);

-- +goose Down
DROP INDEX refresh_expiry;
DROP INDEX idempotency_expiry;
DROP INDEX webhook_subscriptions_org;

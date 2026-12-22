-- name: InsertRefreshToken :exec
INSERT INTO refresh_tokens (token_hash, user_id, family_id, expires_at) VALUES (@token_hash, @user_id, @family_id, @expires_at);

-- name: GetRefreshToken :one
SELECT * FROM refresh_tokens WHERE token_hash = @token_hash;

-- name: GetRefreshTokenForUpdate :one
-- GetRefreshToken inside a write transaction (ADR 0007): one rotation per token.
SELECT * FROM refresh_tokens WHERE token_hash = @token_hash FOR UPDATE;

-- name: MarkRefreshUsed :exec
UPDATE refresh_tokens SET used = true WHERE token_hash = @token_hash;

-- name: RevokeFamily :exec
INSERT INTO revoked_families (family_id) VALUES (@family_id) ON CONFLICT DO NOTHING;

-- name: FamilyRevoked :one
SELECT EXISTS (SELECT 1 FROM revoked_families WHERE family_id = @family_id) AS revoked;

-- name: GetIdempotency :one
SELECT * FROM idempotency_records WHERE user_id = @user_id AND idem_key = @idem_key;

-- name: DeleteIdempotency :exec
-- Only an expired record is replaced (E033): an unexpired one belongs to a concurrent request
-- with the same key that committed first, and the insert must then fail on the unique key.
DELETE FROM idempotency_records WHERE user_id = @user_id AND idem_key = @idem_key AND expires_at <= @now;

-- name: InsertIdempotency :exec
INSERT INTO idempotency_records (user_id, idem_key, body_hash, status, response_body,
                                 content_language, location, expires_at)
VALUES (@user_id, @idem_key, @body_hash, @status, @response_body, @content_language, @location,
        @expires_at);

-- name: InsertAudit :exec
INSERT INTO audit_entries (id, org_id, at, actor_id, action, resource_type, resource_id, patch, trace_id)
VALUES (@id, @org_id, @at, @actor_id, @action, @resource_type, @resource_id, @patch, @trace_id);

-- name: InsertCalendarToken :exec
INSERT INTO calendar_tokens (id, org_id, created_at) VALUES (@id, @org_id, @created_at);

-- name: GetCalendarToken :one
SELECT * FROM calendar_tokens WHERE id = @id;

-- name: RevokeCalendarToken :exec
UPDATE calendar_tokens SET revoked = true WHERE id = @id;

-- name: PurgeIdempotency :exec
DELETE FROM idempotency_records WHERE expires_at <= @now;

-- name: PurgeRefreshTokens :exec
DELETE FROM refresh_tokens WHERE expires_at <= @now;

-- name: ListAuditPage :many
-- Keyset page (ADR 0011): newest first, the entries before before_seq, at most max_rows.
SELECT * FROM audit_entries
WHERE org_id = @org_id
  AND (sqlc.narg(resource_type)::text IS NULL OR resource_type = sqlc.narg(resource_type))
  AND (sqlc.narg(resource_id)::uuid IS NULL OR resource_id = sqlc.narg(resource_id)::uuid)
  AND seq < @before_seq::bigint
ORDER BY seq DESC
LIMIT @max_rows;

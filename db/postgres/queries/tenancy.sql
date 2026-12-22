-- name: CreateUser :exec
INSERT INTO users (id, email, email_lower, display_name, locale, password_hash, created_at)
VALUES (@id, @email, @email_lower, @display_name, @locale, @password_hash, @created_at);

-- name: GetUser :one
SELECT * FROM users WHERE id = @id;

-- name: GetUserByEmail :one
SELECT * FROM users WHERE email_lower = @email_lower;

-- name: CreateOrg :exec
INSERT INTO organizations (id, name, slug, locale, created_at)
VALUES (@id, @name, @slug, @locale, @created_at);

-- name: GetOrg :one
SELECT * FROM organizations WHERE id = @id;

-- name: GetOrgForUpdate :one
-- GetOrg inside a write transaction (ADR 0007): locks the organization row, so mutations of one
-- organization serialize like on the local-lite single writer.
SELECT * FROM organizations WHERE id = @id FOR UPDATE;

-- name: GetOrgForShare :one
-- Booking mutations (ADR 0008): a shared lock, so bookings of one organization run in parallel
-- (each locks its event instead) while organization-wide mutations, which take FOR UPDATE above,
-- still exclude them.
SELECT * FROM organizations WHERE id = @id FOR SHARE;

-- name: SlugTaken :one
SELECT EXISTS (SELECT 1 FROM organizations WHERE slug = @slug) AS taken;

-- name: ListUserOrgs :many
SELECT o.* FROM organizations o
JOIN memberships m ON m.org_id = o.id
WHERE m.user_id = @user_id
ORDER BY o.created_at, o.seq;

-- name: CreateMembership :exec
INSERT INTO memberships (org_id, user_id, role, version, created_at)
VALUES (@org_id, @user_id, @role, @version, @created_at);

-- name: GetMembership :one
SELECT m.seq, m.org_id, m.user_id, m.role, m.version, m.created_at, u.display_name, u.email
FROM memberships m JOIN users u ON u.id = m.user_id
WHERE m.org_id = @org_id AND m.user_id = @user_id;

-- name: ListMembers :many
SELECT m.seq, m.org_id, m.user_id, m.role, m.version, m.created_at, u.display_name, u.email
FROM memberships m JOIN users u ON u.id = m.user_id
WHERE m.org_id = @org_id
ORDER BY m.created_at, m.seq;

-- name: ListUserMemberships :many
SELECT m.org_id, m.role FROM memberships m
JOIN organizations o ON o.id = m.org_id
WHERE m.user_id = @user_id
ORDER BY o.seq;

-- name: SetMemberRole :exec
UPDATE memberships SET role = @role, version = version + 1 WHERE org_id = @org_id AND user_id = @user_id;

-- name: DeleteMembership :exec
DELETE FROM memberships WHERE org_id = @org_id AND user_id = @user_id;

-- name: CountOwners :one
SELECT COUNT(*) FROM memberships WHERE org_id = @org_id AND role = 'owner';

-- name: CreateVenue :exec
INSERT INTO venues (id, org_id, name, address, timezone, version, created_at, updated_at)
VALUES (@id, @org_id, @name, @address, @timezone, @version, @created_at, @updated_at);

-- name: GetVenue :one
SELECT * FROM venues WHERE id = @id;

-- name: ListVenues :many
SELECT * FROM venues WHERE org_id = @org_id ORDER BY created_at, seq;

-- name: UpdateVenue :exec
UPDATE venues
SET name = @name, address = @address, timezone = @timezone, version = version + 1,
    updated_at = @updated_at
WHERE id = @id;

-- name: Counts :one
SELECT (SELECT COUNT(*) FROM organizations) AS organizations,
       (SELECT COUNT(*) FROM users) AS users,
       (SELECT COUNT(*) FROM memberships) AS memberships,
       (SELECT COUNT(*) FROM venues) AS venues,
       (SELECT COUNT(*) FROM events) AS events,
       (SELECT COUNT(*) FROM bookings) AS bookings,
       (SELECT COUNT(*) FROM webhook_subscriptions) AS webhook_subscriptions;

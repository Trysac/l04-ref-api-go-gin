-- name: CreateInvitation :exec
INSERT INTO invitations (id, org_id, email, role, status, created_at, expires_at)
VALUES (@id, @org_id, @email, @role, 'pending', @created_at, @expires_at);

-- name: GetInvitation :one
SELECT * FROM invitations WHERE id = @id;

-- name: PendingInvitation :one
SELECT * FROM invitations
WHERE org_id = @org_id AND email = @email AND status = 'pending' AND expires_at > @now
ORDER BY seq DESC
LIMIT 1;

-- name: ListOrgInvitations :many
SELECT * FROM invitations WHERE org_id = @org_id ORDER BY created_at DESC, seq DESC;

-- name: ListMyInvitations :many
SELECT i.seq, i.id, i.org_id, i.email, i.role, i.status, i.created_at, i.expires_at, o.name AS org_name
FROM invitations i JOIN organizations o ON o.id = i.org_id
WHERE i.email = @email AND i.status = 'pending' AND i.expires_at > @now
ORDER BY i.created_at DESC, i.seq DESC;

-- name: SetInvitationStatus :exec
UPDATE invitations SET status = @status WHERE id = @id;

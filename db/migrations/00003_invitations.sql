-- +goose Up
-- Spec 2.0 (RN-15, issue #3): membership is by invitation. An invitation is keyed by
-- (org_id, lower-case email) and holds no user id: addMember never looks the account up.
-- `expired` is not stored: it is a `pending` row whose expires_at is not after the business clock.
CREATE TABLE invitations (
    seq        INTEGER PRIMARY KEY AUTOINCREMENT,
    id         TEXT    NOT NULL UNIQUE,
    org_id     TEXT    NOT NULL REFERENCES organizations (id),
    email      TEXT    NOT NULL,
    role       TEXT    NOT NULL CHECK (role IN ('owner', 'staff', 'member')),
    status     TEXT    NOT NULL CHECK (status IN ('pending', 'accepted', 'revoked')),
    created_at TEXT    NOT NULL,
    expires_at TEXT    NOT NULL
);
CREATE INDEX invitations_org_email ON invitations (org_id, email, status);
CREATE INDEX invitations_org ON invitations (org_id, created_at, seq);
CREATE INDEX invitations_email ON invitations (email, status);

-- +goose Down
DROP TABLE invitations;

-- +goose Up
-- Spec 2.0 (RN-15, issue #3): same table as db/migrations/00003_invitations.sql (local-lite).
CREATE TABLE invitations (
    seq        bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    id         uuid        NOT NULL UNIQUE,
    org_id     uuid        NOT NULL REFERENCES organizations (id),
    email      text        NOT NULL,
    role       text        NOT NULL CHECK (role IN ('owner', 'staff', 'member')),
    status     text        NOT NULL CHECK (status IN ('pending', 'accepted', 'revoked')),
    created_at timestamptz NOT NULL,
    expires_at timestamptz NOT NULL
);
CREATE INDEX invitations_org_email ON invitations (org_id, email, status);
CREATE INDEX invitations_org ON invitations (org_id, created_at, seq);
CREATE INDEX invitations_email ON invitations (email, status);

-- +goose Down
DROP TABLE invitations;

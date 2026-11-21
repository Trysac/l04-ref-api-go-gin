-- Aforo schema on PostgreSQL 18: the production design (docker phase, odd/tasks/docker-phase.md D1).
-- Same tables, columns and constraints as db/migrations/00001_init.sql (local-lite on SQLite),
-- with native types. The concurrency strategy does not change (ADR 0001): bookings run
--   UPDATE events SET seats_taken = seats_taken + $2
--   WHERE id = $1 AND status = 'published' AND seats_taken + $2 <= capacity
--   RETURNING seats_taken;
-- inside the booking transaction. Docker-phase task D1 ports db/queries to sqlc's postgresql
-- engine (booleans as true/false, timestamptz instead of fixed-width text, $n parameters) and
-- replaces the local-lite lease UPDATE with SELECT ... FOR UPDATE SKIP LOCKED.

CREATE TABLE users (
    seq           bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    id            uuid        NOT NULL UNIQUE,
    email         text        NOT NULL,
    email_lower   text        NOT NULL UNIQUE,
    display_name  text        NOT NULL,
    locale        text        NOT NULL,
    password_hash text        NOT NULL,
    created_at    timestamptz NOT NULL
);

CREATE TABLE organizations (
    seq        bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    id         uuid        NOT NULL UNIQUE,
    name       text        NOT NULL,
    slug       text        NOT NULL UNIQUE,
    locale     text        NOT NULL,
    created_at timestamptz NOT NULL
);

CREATE TABLE memberships (
    seq        bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    org_id     uuid        NOT NULL REFERENCES organizations (id),
    user_id    uuid        NOT NULL REFERENCES users (id),
    role       text        NOT NULL CHECK (role IN ('owner', 'staff', 'member')),
    version    integer     NOT NULL,
    created_at timestamptz NOT NULL,
    UNIQUE (org_id, user_id)
);
CREATE INDEX memberships_user ON memberships (user_id);

CREATE TABLE venues (
    seq        bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    id         uuid        NOT NULL UNIQUE,
    org_id     uuid        NOT NULL REFERENCES organizations (id),
    name       text        NOT NULL,
    address    text,
    timezone   text        NOT NULL,
    version    integer     NOT NULL,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL
);
CREATE INDEX venues_org ON venues (org_id, created_at, seq);

CREATE TABLE events (
    seq                         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    id                          uuid        NOT NULL UNIQUE,
    org_id                      uuid        NOT NULL REFERENCES organizations (id),
    venue_id                    uuid        NOT NULL REFERENCES venues (id),
    title                       text        NOT NULL,
    description                 text,
    start_at                    timestamptz NOT NULL,
    end_at                      timestamptz NOT NULL,
    capacity                    integer     NOT NULL CHECK (capacity BETWEEN 1 AND 10000),
    waitlist_enabled            boolean     NOT NULL,
    cancellation_window_minutes integer     NOT NULL,
    status                      text        NOT NULL CHECK (status IN ('draft', 'published', 'cancelled')),
    seats_taken                 integer     NOT NULL DEFAULT 0,
    waitlist_taken              integer     NOT NULL DEFAULT 0,
    version                     integer     NOT NULL,
    created_at                  timestamptz NOT NULL,
    updated_at                  timestamptz NOT NULL,
    CHECK (seats_taken >= 0 AND seats_taken <= capacity),
    CHECK (waitlist_taken >= 0)
);
CREATE INDEX events_org_start ON events (org_id, start_at, seq);

CREATE TABLE bookings (
    seq           bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    id            uuid        NOT NULL UNIQUE,
    org_id        uuid        NOT NULL REFERENCES organizations (id),
    event_id      uuid        NOT NULL REFERENCES events (id),
    user_id       uuid        NOT NULL REFERENCES users (id),
    seats         integer     NOT NULL CHECK (seats BETWEEN 1 AND 6),
    status        text        NOT NULL CHECK (status IN ('confirmed', 'waitlisted', 'cancelled', 'checked_in')),
    created_at    timestamptz NOT NULL,
    updated_at    timestamptz NOT NULL,
    cancelled_at  timestamptz,
    checked_in_at timestamptz
);
CREATE INDEX bookings_event ON bookings (event_id, status, created_at, seq);
CREATE INDEX bookings_user ON bookings (org_id, user_id, created_at, seq);
CREATE UNIQUE INDEX bookings_one_active ON bookings (event_id, user_id)
    WHERE status IN ('confirmed', 'waitlisted', 'checked_in');

CREATE TABLE refresh_tokens (
    token_hash text PRIMARY KEY,
    user_id    uuid        NOT NULL,
    family_id  uuid        NOT NULL,
    expires_at timestamptz NOT NULL,
    used       boolean     NOT NULL DEFAULT false
);
CREATE TABLE revoked_families (family_id uuid PRIMARY KEY);

CREATE TABLE idempotency_records (
    user_id          uuid        NOT NULL,
    idem_key         uuid        NOT NULL,
    body_hash        text        NOT NULL,
    status           integer     NOT NULL,
    response_body    bytea       NOT NULL,
    content_language text,
    location         text,
    expires_at       timestamptz NOT NULL,
    PRIMARY KEY (user_id, idem_key)
);
CREATE INDEX idempotency_expiry ON idempotency_records (expires_at);

CREATE TABLE webhook_subscriptions (
    seq           bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    id            uuid        NOT NULL UNIQUE,
    org_id        uuid        NOT NULL REFERENCES organizations (id),
    url           text        NOT NULL,
    events        jsonb       NOT NULL,
    description   text,
    sealed_secret bytea       NOT NULL,
    active        boolean     NOT NULL,
    version       integer     NOT NULL,
    created_at    timestamptz NOT NULL
);
CREATE INDEX webhook_subscriptions_org ON webhook_subscriptions (org_id, active, seq);

CREATE TABLE webhook_deliveries (
    seq                 bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    id                  uuid        NOT NULL UNIQUE,
    webhook_id          uuid        NOT NULL,
    org_id              uuid        NOT NULL,
    event_type          text        NOT NULL,
    payload_id          uuid        NOT NULL,
    resource_id         uuid        NOT NULL,
    body                bytea       NOT NULL,
    trace_id            text        NOT NULL,
    status              text        NOT NULL CHECK (status IN ('pending', 'succeeded', 'failed')),
    attempts            integer     NOT NULL DEFAULT 0,
    response_status     integer,
    last_attempt_at     timestamptz,
    next_attempt_at     timestamptz,
    due_unix_ms         bigint      NOT NULL,
    lease_until_unix_ms bigint      NOT NULL DEFAULT 0,
    redeliver_requested boolean     NOT NULL DEFAULT false,
    created_at          timestamptz NOT NULL
);
CREATE INDEX deliveries_webhook ON webhook_deliveries (webhook_id, seq);
CREATE INDEX deliveries_pending ON webhook_deliveries (webhook_id, resource_id, seq) WHERE status = 'pending';

CREATE TABLE audit_entries (
    seq           bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    id            uuid        NOT NULL UNIQUE,
    org_id        uuid        NOT NULL,
    at            timestamptz NOT NULL,
    actor_id      uuid,
    action        text        NOT NULL,
    resource_type text        NOT NULL,
    resource_id   uuid        NOT NULL,
    patch         jsonb       NOT NULL,
    trace_id      text        NOT NULL
);
CREATE INDEX audit_org ON audit_entries (org_id, seq DESC);

CREATE TABLE calendar_tokens (
    seq        bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    id         uuid        NOT NULL UNIQUE,
    org_id     uuid        NOT NULL,
    created_at timestamptz NOT NULL,
    revoked    boolean     NOT NULL DEFAULT false
);

-- Spec 2.0 (RN-15): db/postgres/migrations/00002_invitations.sql.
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

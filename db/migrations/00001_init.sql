-- +goose Up
-- Aforo schema (local-lite, SQLite). The PostgreSQL 18 design for the docker phase is in
-- db/postgres/schema.sql; both keep the same tables, columns and constraints (ADR 0002).
-- Timestamps are fixed-width UTC text (2006-01-02T15:04:05.000000Z): lexical order = time order.
-- `seq` is the creation order that breaks ties (spec section 3.3).

CREATE TABLE users (
    seq           INTEGER PRIMARY KEY AUTOINCREMENT,
    id            TEXT    NOT NULL UNIQUE,
    email         TEXT    NOT NULL,
    email_lower   TEXT    NOT NULL UNIQUE,
    display_name  TEXT    NOT NULL,
    locale        TEXT    NOT NULL,
    password_hash TEXT    NOT NULL,
    created_at    TEXT    NOT NULL
);

CREATE TABLE organizations (
    seq        INTEGER PRIMARY KEY AUTOINCREMENT,
    id         TEXT    NOT NULL UNIQUE,
    name       TEXT    NOT NULL,
    slug       TEXT    NOT NULL UNIQUE,
    locale     TEXT    NOT NULL,
    created_at TEXT    NOT NULL
);

CREATE TABLE memberships (
    seq        INTEGER PRIMARY KEY AUTOINCREMENT,
    org_id     TEXT    NOT NULL REFERENCES organizations (id),
    user_id    TEXT    NOT NULL REFERENCES users (id),
    role       TEXT    NOT NULL CHECK (role IN ('owner', 'staff', 'member')),
    version    INTEGER NOT NULL,
    created_at TEXT    NOT NULL,
    UNIQUE (org_id, user_id)
);
CREATE INDEX memberships_user ON memberships (user_id);

CREATE TABLE venues (
    seq        INTEGER PRIMARY KEY AUTOINCREMENT,
    id         TEXT    NOT NULL UNIQUE,
    org_id     TEXT    NOT NULL REFERENCES organizations (id),
    name       TEXT    NOT NULL,
    address    TEXT,
    timezone   TEXT    NOT NULL,
    version    INTEGER NOT NULL,
    created_at TEXT    NOT NULL,
    updated_at TEXT    NOT NULL
);
CREATE INDEX venues_org ON venues (org_id, created_at, seq);

CREATE TABLE events (
    seq                         INTEGER PRIMARY KEY AUTOINCREMENT,
    id                          TEXT    NOT NULL UNIQUE,
    org_id                      TEXT    NOT NULL REFERENCES organizations (id),
    venue_id                    TEXT    NOT NULL REFERENCES venues (id),
    title                       TEXT    NOT NULL,
    description                 TEXT,
    start_at                    TEXT    NOT NULL,
    end_at                      TEXT    NOT NULL,
    capacity                    INTEGER NOT NULL CHECK (capacity BETWEEN 1 AND 10000),
    waitlist_enabled            INTEGER NOT NULL,
    cancellation_window_minutes INTEGER NOT NULL,
    status                      TEXT    NOT NULL CHECK (status IN ('draft', 'published', 'cancelled')),
    -- Counters maintained in the booking transaction by one conditional UPDATE (ADR 0001).
    seats_taken                 INTEGER NOT NULL DEFAULT 0,
    waitlist_taken              INTEGER NOT NULL DEFAULT 0,
    version                     INTEGER NOT NULL,
    created_at                  TEXT    NOT NULL,
    updated_at                  TEXT    NOT NULL,
    -- Safety net: the database refuses overbooking even if the code were wrong.
    CHECK (seats_taken >= 0 AND seats_taken <= capacity),
    CHECK (waitlist_taken >= 0)
);
CREATE INDEX events_org_start ON events (org_id, start_at, seq);

CREATE TABLE bookings (
    seq           INTEGER PRIMARY KEY AUTOINCREMENT,
    id            TEXT    NOT NULL UNIQUE,
    org_id        TEXT    NOT NULL REFERENCES organizations (id),
    event_id      TEXT    NOT NULL REFERENCES events (id),
    user_id       TEXT    NOT NULL REFERENCES users (id),
    seats         INTEGER NOT NULL CHECK (seats BETWEEN 1 AND 6),
    status        TEXT    NOT NULL CHECK (status IN ('confirmed', 'waitlisted', 'cancelled', 'checked_in')),
    created_at    TEXT    NOT NULL,
    updated_at    TEXT    NOT NULL,
    cancelled_at  TEXT,
    checked_in_at TEXT
);
CREATE INDEX bookings_event ON bookings (event_id, status, created_at, seq);
CREATE INDEX bookings_user ON bookings (org_id, user_id, created_at, seq);
-- RN-02 in the database: one active booking per user and event (checked_in counts, issue #2).
CREATE UNIQUE INDEX bookings_one_active ON bookings (event_id, user_id)
    WHERE status IN ('confirmed', 'waitlisted', 'checked_in');

CREATE TABLE refresh_tokens (
    token_hash TEXT    PRIMARY KEY,
    user_id    TEXT    NOT NULL,
    family_id  TEXT    NOT NULL,
    expires_at TEXT    NOT NULL,
    used       INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE revoked_families (
    family_id TEXT PRIMARY KEY
);

CREATE TABLE idempotency_records (
    user_id          TEXT    NOT NULL,
    idem_key         TEXT    NOT NULL,
    body_hash        TEXT    NOT NULL,
    status           INTEGER NOT NULL,
    response_body    BLOB    NOT NULL,
    content_language TEXT,
    location         TEXT,
    expires_at       TEXT    NOT NULL,
    PRIMARY KEY (user_id, idem_key)
);

CREATE TABLE webhook_subscriptions (
    seq           INTEGER PRIMARY KEY AUTOINCREMENT,
    id            TEXT    NOT NULL UNIQUE,
    org_id        TEXT    NOT NULL REFERENCES organizations (id),
    url           TEXT    NOT NULL,
    events        TEXT    NOT NULL, -- JSON array of event types
    description   TEXT,
    sealed_secret BLOB    NOT NULL, -- AES-GCM (nonce || ciphertext)
    active        INTEGER NOT NULL,
    version       INTEGER NOT NULL,
    created_at    TEXT    NOT NULL
);

-- Transactional outbox: one row per (subscription, change), written with the change (section 3.6).
CREATE TABLE webhook_deliveries (
    seq                 INTEGER PRIMARY KEY AUTOINCREMENT,
    id                  TEXT    NOT NULL UNIQUE,
    webhook_id          TEXT    NOT NULL,
    org_id              TEXT    NOT NULL,
    event_type          TEXT    NOT NULL,
    payload_id          TEXT    NOT NULL,
    resource_id         TEXT    NOT NULL,
    body                BLOB    NOT NULL,
    trace_id            TEXT    NOT NULL,
    status              TEXT    NOT NULL CHECK (status IN ('pending', 'succeeded', 'failed')),
    attempts            INTEGER NOT NULL DEFAULT 0,
    response_status     INTEGER,
    last_attempt_at     TEXT,
    next_attempt_at     TEXT,
    -- Real-clock due time in Unix milliseconds (retry back-off never follows the fixed clock).
    due_unix_ms         INTEGER NOT NULL,
    -- Lease of the dispatcher holding the attempt (0 = free); replicas never double-send.
    lease_until_unix_ms INTEGER NOT NULL DEFAULT 0,
    redeliver_requested INTEGER NOT NULL DEFAULT 0,
    created_at          TEXT    NOT NULL
);
CREATE INDEX deliveries_pending ON webhook_deliveries (status, webhook_id, resource_id, seq);
CREATE INDEX deliveries_webhook ON webhook_deliveries (webhook_id, seq);

CREATE TABLE audit_entries (
    seq           INTEGER PRIMARY KEY AUTOINCREMENT,
    id            TEXT    NOT NULL UNIQUE,
    org_id        TEXT    NOT NULL,
    at            TEXT    NOT NULL,
    actor_id      TEXT,
    action        TEXT    NOT NULL,
    resource_type TEXT    NOT NULL,
    resource_id   TEXT    NOT NULL,
    patch         TEXT    NOT NULL, -- RFC 6902 JSON
    trace_id      TEXT    NOT NULL
);
CREATE INDEX audit_org ON audit_entries (org_id, seq);

CREATE TABLE calendar_tokens (
    seq        INTEGER PRIMARY KEY AUTOINCREMENT,
    id         TEXT    NOT NULL UNIQUE,
    org_id     TEXT    NOT NULL,
    created_at TEXT    NOT NULL,
    revoked    INTEGER NOT NULL DEFAULT 0
);

-- +goose Down
DROP TABLE calendar_tokens;
DROP TABLE audit_entries;
DROP TABLE webhook_deliveries;
DROP TABLE webhook_subscriptions;
DROP TABLE idempotency_records;
DROP TABLE revoked_families;
DROP TABLE refresh_tokens;
DROP TABLE bookings;
DROP TABLE events;
DROP TABLE venues;
DROP TABLE memberships;
DROP TABLE organizations;
DROP TABLE users;

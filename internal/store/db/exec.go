package db

import "context"

// Hand-written; sqlc leaves this file alone.

// ResetOrder lists every table, children first (the seed reset empties them in this order).
var ResetOrder = []string{
	"webhook_deliveries", "audit_entries", "calendar_tokens", "idempotency_records",
	"refresh_tokens", "revoked_families", "bookings", "events", "venues", "invitations", "memberships",
	"webhook_subscriptions", "organizations", "users",
}

// ClearAll empties every table (the seed reset, spec §3.9). Inside the single writer's
// transaction nothing else can interleave.
func (q *Queries) ClearAll(ctx context.Context) error {
	for _, table := range ResetOrder {
		if _, err := q.db.ExecContext(ctx, "DELETE FROM "+table); err != nil { //nolint:gosec // fixed table names
			return err
		}
	}
	return nil
}

// Exec runs a statement without parameters (tests that need a raw change). Not part of the port.
func (q *Queries) Exec(ctx context.Context, query string) error {
	_, err := q.db.ExecContext(ctx, query)
	return err
}

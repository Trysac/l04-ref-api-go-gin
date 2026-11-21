package db

import "context"

// Exec runs a statement without parameters (reset). Hand-written; sqlc leaves this file alone.
func (q *Queries) Exec(ctx context.Context, query string) error {
	_, err := q.db.ExecContext(ctx, query)
	return err
}

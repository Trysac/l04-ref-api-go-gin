package pg

// Hand-written; sqlc leaves this file alone. The PostgreSQL side of the store port (ADR 0007):
// Port implements db.Querier (the local-lite types are the port's value types) on top of the
// generated pgx queries; port_gen.go holds the mechanical part and is regenerated with
//
//	go generate ./internal/store/pg/   (delete port_gen.go first if it no longer compiles)
//
//go:generate go run gen_port.go

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/Trysac/l04-ref-api-go-gin/internal/domain"
	"github.com/Trysac/l04-ref-api-go-gin/internal/store/db"
)

// Port is the store port on PostgreSQL. Inside a write transaction (tx = true) the reads that
// open a mutation lock their row (GetOrg, GetRefreshToken, GetDelivery: the *ForUpdate queries).
type Port struct {
	q    *Queries
	conn DBTX
	tx   bool
}

// NewPort wraps a pool (reads) or a transaction (tx = true).
func NewPort(conn DBTX, tx bool) Port { return Port{q: New(conn), conn: conn, tx: tx} }

// ClearAll empties every table in one TRUNCATE (the seed reset): its locks are taken in a fixed
// order, so two replicas resetting at once serialize instead of colliding.
func (p Port) ClearAll(ctx context.Context) error {
	_, err := p.conn.Exec(ctx, "TRUNCATE TABLE "+strings.Join(db.ResetOrder, ", "))
	return portErr(err)
}

// portErr gives errors the meaning the use cases test for: no row is sql.ErrNoRows, and a value
// that is not a UUID (an unknown id in a path) is also "no row", as it is on SQLite.
func portErr(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return sql.ErrNoRows
	}
	var pe *pgconn.PgError
	if errors.As(err, &pe) && pe.Code == "22P02" { // invalid_text_representation (uuid)
		return sql.ErrNoRows
	}
	return err
}

// Retryable reports a serialization failure or a deadlock: the whole transaction can run again.
func Retryable(err error) bool {
	var pe *pgconn.PgError
	return errors.As(err, &pe) && (pe.Code == "40001" || pe.Code == "40P01")
}

// ---------------------------------------------------------------- value conversions

func tsOf(s string) pgtype.Timestamptz {
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return pgtype.Timestamptz{}
	}
	return pgtype.Timestamptz{Time: t.UTC(), Valid: true}
}

func strOfTS(t pgtype.Timestamptz) string {
	if !t.Valid {
		return ""
	}
	return domain.FormatStore(t.Time)
}

func tsOfNull(n sql.NullString) pgtype.Timestamptz {
	if !n.Valid {
		return pgtype.Timestamptz{}
	}
	return tsOf(n.String)
}

func nullOfTS(t pgtype.Timestamptz) sql.NullString {
	if !t.Valid {
		return sql.NullString{}
	}
	return sql.NullString{String: domain.FormatStore(t.Time), Valid: true}
}

func textOf(n sql.NullString) pgtype.Text { return pgtype.Text{String: n.String, Valid: n.Valid} }

func nullOfText(t pgtype.Text) sql.NullString {
	return sql.NullString{String: t.String, Valid: t.Valid}
}

func ptrOf(n sql.NullString) *string {
	if !n.Valid {
		return nil
	}
	v := n.String
	return &v
}

func nullOfPtr(p *string) sql.NullString {
	if p == nil {
		return sql.NullString{}
	}
	return sql.NullString{String: *p, Valid: true}
}

func int4Of(n sql.NullInt64) pgtype.Int4 { return pgtype.Int4{Int32: i32(n.Int64), Valid: n.Valid} }

func nullOfInt4(v pgtype.Int4) sql.NullInt64 {
	return sql.NullInt64{Int64: int64(v.Int32), Valid: v.Valid}
}

// i32 narrows a local-lite integer; the contract bounds every such value far below 2^31, and
// out-of-range input saturates so a CHECK constraint rejects it instead of wrapping around.
func i32(v int64) int32 {
	switch {
	case v > math.MaxInt32:
		return math.MaxInt32
	case v < math.MinInt32:
		return math.MinInt32
	}
	return int32(v)
}

func boolOf(v int64) bool { return v != 0 }

func intOfBool(b bool) int64 {
	if b {
		return 1
	}
	return 0
}

// mapSlice converts every row (never nil: sqlc's emit_empty_slices).
func mapSlice[A, B any](xs []A, f func(A) B) []B {
	out := make([]B, 0, len(xs))
	for _, x := range xs {
		out = append(out, f(x))
	}
	return out
}

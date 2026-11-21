package pg

// Hand-written; sqlc leaves this file alone. The PostgreSQL 18 adapter of the production design
// (ADR 0002, docker-phase task D1): a pgx v5 pool, goose migrations embedded in the binary, and
// the same transaction discipline as local-lite (one function per mutation).

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	dbfiles "github.com/Trysac/l04-ref-api-go-gin/db"
)

// PoolSize is the pgx pool per replica (sheet §9).
const PoolSize = 25

// Store is a pgx pool plus the generated queries.
type Store struct {
	Pool *pgxpool.Pool
	Q    *Queries
}

// Open connects to url, applies the migrations and returns the store.
func Open(ctx context.Context, url string) (*Store, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, fmt.Errorf("AFORO_DB_URL: %w", err)
	}
	cfg.MaxConns = PoolSize
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}
	sqlDB := stdlib.OpenDBFromPool(pool)
	defer func() { _ = sqlDB.Close() }()
	goose.SetBaseFS(dbfiles.PostgresMigrations)
	if err := goose.SetDialect("postgres"); err != nil {
		return nil, err
	}
	if err := goose.UpContext(ctx, sqlDB, "postgres/migrations"); err != nil {
		pool.Close()
		return nil, fmt.Errorf("migrate: %w", err)
	}
	return &Store{Pool: pool, Q: New(pool)}, nil
}

// Write runs fn in one transaction (READ COMMITTED; the conditional UPDATE needs no more).
func (s *Store) Write(ctx context.Context, fn func(q *Queries) error) error {
	tx, err := s.Pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := fn(s.Q.WithTx(tx)); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// ErrNoRows is pgx's "no rows" (a conditional UPDATE that did not apply).
var ErrNoRows = pgx.ErrNoRows

// IsNoRows reports whether err means "no row matched".
func IsNoRows(err error) bool { return errors.Is(err, pgx.ErrNoRows) }

// Close releases the pool.
func (s *Store) Close() { s.Pool.Close() }

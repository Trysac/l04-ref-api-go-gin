package pg

// Hand-written; sqlc leaves this file alone. The PostgreSQL 18 backend of the store (ADR 0002,
// ADR 0007): a pgx v5 pool, goose migrations embedded in the binary and applied under a session
// advisory lock (two replicas start together), and write transactions in READ COMMITTED that run
// the same use-case code as local-lite through Port.

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/lock"

	dbfiles "github.com/Trysac/l04-ref-api-go-gin/db"
)

// PoolSize is the pgx pool per replica (sheet §9) unless the URL sets pool_max_conns.
const PoolSize = 25

// maxTxAttempts bounds the reruns of a transaction that lost a deadlock or a serialization
// check (SQLSTATE 40P01 / 40001).
const maxTxAttempts = 4

// Store is a pgx pool plus the generated queries.
type Store struct {
	Pool *pgxpool.Pool
	Q    *Queries
}

// Open connects to url, applies the migrations and returns the store.
func Open(ctx context.Context, url string) (*Store, error) { return OpenWithPassword(ctx, url, "") }

// OpenWithPassword is Open with the password kept out of the URL (AFORO_DB_PASSWORD_FILE). A
// tracer, when given, sees every statement and pool acquire (telemetry, ADR 0009).
func OpenWithPassword(ctx context.Context, url, password string, tracer ...pgx.QueryTracer) (*Store, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, errors.New("AFORO_DB_URL: not a valid PostgreSQL URL") // never echo the URL
	}
	if password != "" {
		cfg.ConnConfig.Password = password
	}
	if !strings.Contains(url, "pool_max_conns=") {
		cfg.MaxConns = PoolSize
	}
	if len(tracer) > 0 && tracer[0] != nil {
		cfg.ConnConfig.Tracer = tracer[0]
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}
	if err := migrate(ctx, pool); err != nil {
		pool.Close()
		return nil, fmt.Errorf("migrate: %w", err)
	}
	return &Store{Pool: pool, Q: New(pool)}, nil
}

func migrate(ctx context.Context, pool *pgxpool.Pool) error {
	sqlDB := stdlib.OpenDBFromPool(pool)
	defer func() { _ = sqlDB.Close() }()
	files, err := fs.Sub(dbfiles.PostgresMigrations, "postgres/migrations")
	if err != nil {
		return err
	}
	locker, err := lock.NewPostgresSessionLocker()
	if err != nil {
		return err
	}
	p, err := goose.NewProvider(goose.DialectPostgres, sqlDB, files, goose.WithSessionLocker(locker))
	if err != nil {
		return err
	}
	_, err = p.Up(ctx)
	return err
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

// WritePort runs fn through the port in one READ COMMITTED transaction. An error for which keep
// is true still commits (and is returned); a deadlock or serialization failure reruns fn.
func (s *Store) WritePort(ctx context.Context, keep func(error) bool, fn func(Port) error) error {
	var err error
	for range maxTxAttempts {
		if err = s.writeOnce(ctx, keep, fn); !Retryable(err) {
			return err
		}
	}
	return err
}

func (s *Store) writeOnce(ctx context.Context, keep func(error) bool, fn func(Port) error) error {
	tx, err := s.Pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	ferr := fn(NewPort(tx, true))
	if ferr != nil && !keep(ferr) {
		return ferr
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	return ferr
}

// Reader is the port outside transactions.
func (s *Store) Reader() Port { return NewPort(s.Pool, false) }

// Ping checks the pool (readiness).
func (s *Store) Ping(ctx context.Context) error { return s.Pool.Ping(ctx) }

// MigrationVersion is the applied goose version (readiness).
func (s *Store) MigrationVersion(ctx context.Context) (int64, error) {
	var v int64
	err := s.Pool.QueryRow(ctx,
		"SELECT COALESCE(MAX(version_id), 0) FROM goose_db_version WHERE is_applied").Scan(&v)
	return v, err
}

// ErrNoRows is pgx's "no rows" (a conditional UPDATE that did not apply).
var ErrNoRows = pgx.ErrNoRows

// IsNoRows reports whether err means "no row matched".
func IsNoRows(err error) bool { return errors.Is(err, pgx.ErrNoRows) }

// Close releases the pool.
func (s *Store) Close() { s.Pool.Close() }

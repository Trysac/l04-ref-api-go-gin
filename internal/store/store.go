// Package store is the persistence of Aforo on SQLite (local-lite, ADR 0002): one writer
// connection runs every mutation in a single BEGIN IMMEDIATE transaction, and a pool of readers
// serves reads in WAL mode. Queries are typed by sqlc (internal/store/db).
package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/pressly/goose/v3"
	_ "modernc.org/sqlite" // pure-Go SQLite driver (no cgo)

	dbfiles "github.com/Trysac/l04-ref-api-go-gin/db"
	"github.com/Trysac/l04-ref-api-go-gin/internal/contract"
	"github.com/Trysac/l04-ref-api-go-gin/internal/domain"
	"github.com/Trysac/l04-ref-api-go-gin/internal/store/db"
)

// Store bundles the writer and the reader pool.
type Store struct {
	writer *sql.DB
	reader *sql.DB
	// R runs reads outside a transaction.
	R *db.Queries
	// Path is the database file.
	Path string
}

func dsn(path string, write bool) string {
	params := []string{
		"_pragma=busy_timeout(30000)",
		"_pragma=journal_mode(WAL)",
		"_pragma=foreign_keys(1)",
		"_pragma=synchronous(NORMAL)",
	}
	if write {
		params = append(params, "_txlock=immediate")
	}
	return "file:" + strings.ReplaceAll(path, `\`, "/") + "?" + strings.Join(params, "&")
}

// Open opens (and migrates) the database at path.
func Open(ctx context.Context, path string) (*Store, error) {
	w, err := sql.Open("sqlite", dsn(path, true))
	if err != nil {
		return nil, err
	}
	w.SetMaxOpenConns(1) // the single writer (ADR 0002)
	w.SetConnMaxLifetime(0)
	goose.SetBaseFS(dbfiles.Migrations)
	goose.SetLogger(goose.NopLogger())
	if err := goose.SetDialect("sqlite3"); err != nil {
		return nil, err
	}
	if err := goose.UpContext(ctx, w, "migrations"); err != nil {
		return nil, fmt.Errorf("migrate: %w", err)
	}
	r, err := sql.Open("sqlite", dsn(path, false))
	if err != nil {
		return nil, err
	}
	r.SetMaxOpenConns(8)
	return &Store{writer: w, reader: r, R: db.New(r), Path: path}, nil
}

// OpenFresh deletes any previous file at path first (test mode: every start is a clean seed).
func OpenFresh(ctx context.Context, path string) (*Store, error) {
	for _, suffix := range []string{"", "-wal", "-shm"} {
		if err := os.Remove(path + suffix); err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
	}
	return Open(ctx, path)
}

// Close closes both pools.
func (s *Store) Close() error {
	return errors.Join(s.reader.Close(), s.writer.Close())
}

// Ping checks the reader pool (readiness): the single writer may be busy with a long write,
// which is not a reason to take the instance out of rotation (code review C5).
func (s *Store) Ping(ctx context.Context) error { return s.reader.PingContext(ctx) }

// MigrationVersion is the applied goose version (readiness), read through the reader pool.
func (s *Store) MigrationVersion(ctx context.Context) (int64, error) {
	var v int64
	err := s.reader.QueryRowContext(ctx,
		"SELECT COALESCE(MAX(version_id), 0) FROM goose_db_version WHERE is_applied = 1").Scan(&v)
	return v, err
}

// Write runs fn inside the writer transaction; any error rolls back. Errors of kind *Keep
// commit what fn did and still return the wrapped error (refresh-token reuse revokes the family).
func (s *Store) Write(ctx context.Context, fn func(q *db.Queries) error) error {
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	committed := false
	defer func() { // a panic in fn must not leave the single writer inside a transaction (C12)
		if !committed {
			_ = tx.Rollback()
		}
	}()
	ferr := fn(db.New(tx))
	var keep *Keep
	if ferr != nil && !errors.As(ferr, &keep) {
		return ferr
	}
	committed = true
	if err := tx.Commit(); err != nil {
		return err
	}
	if keep != nil {
		return keep.Err
	}
	return nil
}

// Keep marks an error whose transaction must still commit.
type Keep struct{ Err error }

func (k *Keep) Error() string { return k.Err.Error() }

// Unwrap exposes the kept error.
func (k *Keep) Unwrap() error { return k.Err }

// ---------------------------------------------------------------- seed (spec §3.9, §4)

func nullStr(p *string) sql.NullString {
	if p == nil {
		return sql.NullString{}
	}
	return sql.NullString{String: *p, Valid: true}
}

func storeTS(wire string) string {
	t, ok := domain.ParseWire(wire)
	if !ok {
		return wire
	}
	return domain.FormatStore(t)
}

var resetOrder = []string{
	"webhook_deliveries", "audit_entries", "calendar_tokens", "idempotency_records",
	"refresh_tokens", "revoked_families", "bookings", "events", "venues", "invitations", "memberships",
	"webhook_subscriptions", "organizations", "users",
}

// Reset replaces every row with the seed. seal encrypts webhook secrets; every seed user shares
// passwordHash (computed once at start: the race layer asks for hundreds of users).
func (s *Store) Reset(ctx context.Context, seed *contract.Seed, passwordHash string,
	seal func(string) ([]byte, error),
) error {
	return s.Write(ctx, func(q *db.Queries) error {
		return LoadSeed(ctx, q, seed, passwordHash, seal)
	})
}

// LoadSeed empties every table and inserts the seed in file order, so `seq` keeps the creation
// order the seed lists (spec §3.3).
func LoadSeed(ctx context.Context, q *db.Queries, seed *contract.Seed, passwordHash string,
	seal func(string) ([]byte, error),
) error {
	for _, table := range resetOrder {
		if err := q.Exec(ctx, "DELETE FROM "+table); err != nil { //nolint:gosec // fixed table names
			return fmt.Errorf("reset %s: %w", table, err)
		}
	}
	seedClock := storeTS(seed.Clock)
	for _, u := range seed.Users {
		if err := q.CreateUser(ctx, db.CreateUserParams{
			ID: u.ID, Email: u.Email, EmailLower: strings.ToLower(u.Email), DisplayName: u.DisplayName,
			Locale: u.Locale, PasswordHash: passwordHash, CreatedAt: seedClock,
		}); err != nil {
			return fmt.Errorf("seed user %s: %w", u.ID, err)
		}
	}
	for _, o := range seed.Organizations {
		if err := q.CreateOrg(ctx, db.CreateOrgParams{
			ID: o.ID, Name: o.Name, Slug: o.Slug, Locale: o.Locale, CreatedAt: storeTS(o.CreatedAt),
		}); err != nil {
			return fmt.Errorf("seed org: %w", err)
		}
	}
	for _, m := range seed.Memberships {
		if err := q.CreateMembership(ctx, db.CreateMembershipParams{
			OrgID: m.OrgID, UserID: m.UserID, Role: m.Role, Version: 1, CreatedAt: storeTS(m.CreatedAt),
		}); err != nil {
			return fmt.Errorf("seed membership: %w", err)
		}
	}
	for _, v := range seed.Venues {
		if err := q.CreateVenue(ctx, db.CreateVenueParams{
			ID: v.ID, OrgID: v.OrgID, Name: v.Name, Address: nullStr(v.Address), Timezone: v.Timezone,
			Version: 1, CreatedAt: storeTS(v.CreatedAt), UpdatedAt: storeTS(v.UpdatedAt),
		}); err != nil {
			return fmt.Errorf("seed venue: %w", err)
		}
	}
	type counters struct{ seats, waitlist int64 }
	totals := map[string]*counters{}
	for _, e := range seed.Events {
		wl := int64(0)
		if e.WaitlistEnabled {
			wl = 1
		}
		if err := q.CreateEvent(ctx, db.CreateEventParams{
			ID: e.ID, OrgID: e.OrgID, VenueID: e.VenueID, Title: e.Title, Description: nullStr(e.Description),
			StartAt: storeTS(e.Start), EndAt: storeTS(e.End), Capacity: e.Capacity, WaitlistEnabled: wl,
			CancellationWindowMinutes: e.CancellationWindowMinutes, Status: e.Status, Version: 1,
			CreatedAt: storeTS(e.CreatedAt), UpdatedAt: storeTS(e.UpdatedAt),
		}); err != nil {
			return fmt.Errorf("seed event: %w", err)
		}
		totals[e.ID] = &counters{}
	}
	for _, b := range seed.Bookings {
		var cancelled, checked *string
		if b.CancelledAt != nil {
			v := storeTS(*b.CancelledAt)
			cancelled = &v
		}
		if b.CheckedInAt != nil {
			v := storeTS(*b.CheckedInAt)
			checked = &v
		}
		if err := q.CreateBooking(ctx, db.CreateBookingParams{
			ID: b.ID, OrgID: b.OrgID, EventID: b.EventID, UserID: b.UserID, Seats: b.Seats,
			Status: b.Status, CreatedAt: storeTS(b.CreatedAt), UpdatedAt: storeTS(b.UpdatedAt),
			CancelledAt: nullStr(cancelled), CheckedInAt: nullStr(checked),
		}); err != nil {
			return fmt.Errorf("seed booking: %w", err)
		}
		if c := totals[b.EventID]; c != nil {
			if domain.Seated(b.Status) {
				c.seats += b.Seats
			} else if b.Status == domain.Waitlisted {
				c.waitlist += b.Seats
			}
		}
	}
	for _, e := range seed.Events {
		c := totals[e.ID]
		if err := q.SetCounters(ctx, db.SetCountersParams{ID: e.ID, SeatsTaken: c.seats, WaitlistTaken: c.waitlist}); err != nil {
			return fmt.Errorf("seed counters: %w", err)
		}
	}
	for _, w := range seed.WebhookSubscriptions {
		sealed, err := seal(w.Secret)
		if err != nil {
			return err
		}
		events, _ := json.Marshal(w.Events)
		active := int64(0)
		if w.Active {
			active = 1
		}
		if err := q.CreateWebhook(ctx, db.CreateWebhookParams{
			ID: w.ID, OrgID: w.OrgID, Url: w.URL, Events: string(events), Description: nullStr(w.Description),
			SealedSecret: sealed, Active: active, Version: 1, CreatedAt: storeTS(w.CreatedAt),
		}); err != nil {
			return fmt.Errorf("seed webhook: %w", err)
		}
	}
	return nil
}

// Purge deletes expired idempotency records and refresh tokens (code review C13). Deliveries
// and audit entries are kept: they are the organization's history.
func (s *Store) Purge(ctx context.Context, now time.Time) error {
	stamp := domain.FormatStore(now)
	return s.Write(ctx, func(q *db.Queries) error {
		if err := q.PurgeIdempotency(ctx, stamp); err != nil {
			return err
		}
		return q.PurgeRefreshTokens(ctx, stamp)
	})
}

package store

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/Trysac/l04-ref-api-go-gin/internal/contract"
	"github.com/Trysac/l04-ref-api-go-gin/internal/store/db"
)

func open(t *testing.T) (*Store, *contract.Seed) {
	t.Helper()
	st, err := OpenFresh(context.Background(), filepath.Join(t.TempDir(), "s.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = st.Close() })
	seed, err := contract.LoadSeed()
	require.NoError(t, err)
	seal := func(s string) ([]byte, error) { return []byte(s), nil }
	require.NoError(t, st.Reset(context.Background(), seed, "hash", seal))
	return st, seed
}

func TestSeedAndCounters(t *testing.T) {
	st, seed := open(t)
	ctx := context.Background()
	counts, err := st.R.Counts(ctx)
	require.NoError(t, err)
	require.Equal(t, int64(420), counts.Bookings)
	totals, err := st.R.SeatTotals(ctx)
	require.NoError(t, err)
	require.Equal(t, int64(500), totals.SeatsTaken)
	// Stored counters equal the sums over bookings for every event.
	events, err := st.R.AllEvents(ctx)
	require.NoError(t, err)
	for _, e := range events {
		sum, err := st.R.EventSeatTotals(ctx, e.ID)
		require.NoError(t, err)
		require.Equal(t, sum.SeatsTaken, e.SeatsTaken, e.Title)
		require.Equal(t, sum.WaitlistTaken, e.WaitlistTaken, e.Title)
	}
	v, err := st.MigrationVersion(ctx)
	require.NoError(t, err)
	require.Equal(t, int64(3), v)
	require.NoError(t, st.Ping(ctx))
	require.NotEmpty(t, seed.Fixtures.Events["northwindFull"])
}

// The conditional UPDATE is the overbooking guard (ADR 0001).
func TestConditionalUpdates(t *testing.T) {
	st, seed := open(t)
	ctx := context.Background()
	full := seed.Fixtures.Events["northwindFull"]
	err := st.Write(ctx, func(q Queries) error {
		_, err := q.ReserveSeats(ctx, db.ReserveSeatsParams{Seats: 1, ID: full})
		return err
	})
	require.ErrorIs(t, err, sql.ErrNoRows, "a full event refuses the seat")
	open := seed.Fixtures.Events["northwindOpen"]
	var taken int64
	require.NoError(t, st.Write(ctx, func(q Queries) error {
		var err error
		taken, err = q.ReserveSeats(ctx, db.ReserveSeatsParams{Seats: 2, ID: open})
		return err
	}))
	require.Equal(t, int64(14), taken)
	err = st.Write(ctx, func(q Queries) error {
		_, err := q.ReserveWaitlist(ctx, db.ReserveWaitlistParams{Seats: 1, ID: open})
		return err
	})
	require.ErrorIs(t, err, sql.ErrNoRows, "no waitlist on this event")
	// The CHECK constraint refuses an overbooking even if code bypassed the guard.
	err = st.Write(ctx, func(q Queries) error {
		return q.AdjustCounters(ctx, db.AdjustCountersParams{SeatsDelta: 1000, ID: open})
	})
	require.Error(t, err)
	require.True(t, strings.Contains(strings.ToLower(err.Error()), "check"), err.Error())
}

func TestWriteRollsBackAndKeep(t *testing.T) {
	st, seed := open(t)
	ctx := context.Background()
	open := seed.Fixtures.Events["northwindOpen"]
	boom := errors.New("boom")
	err := st.Write(ctx, func(q Queries) error {
		if _, err := q.ReserveSeats(ctx, db.ReserveSeatsParams{Seats: 1, ID: open}); err != nil {
			return err
		}
		return boom
	})
	require.ErrorIs(t, err, boom)
	e, _ := st.R.GetEvent(ctx, open)
	require.Equal(t, int64(12), e.SeatsTaken, "rolled back")
	err = st.Write(ctx, func(q Queries) error {
		if _, err := q.ReserveSeats(ctx, db.ReserveSeatsParams{Seats: 1, ID: open}); err != nil {
			return err
		}
		return &Keep{Err: boom}
	})
	require.ErrorIs(t, err, boom)
	e, _ = st.R.GetEvent(ctx, open)
	require.Equal(t, int64(13), e.SeatsTaken, "Keep commits and still reports the error")
	require.Equal(t, "boom", (&Keep{Err: boom}).Error())
	require.NotEmpty(t, e.CreatedAt)
}

func TestPurgeAndPanicRollback(t *testing.T) {
	st, seed := open(t)
	ctx := context.Background()
	require.NoError(t, st.Write(ctx, func(q Queries) error {
		if err := q.InsertRefreshToken(ctx, db.InsertRefreshTokenParams{TokenHash: "h", UserID: "u", FamilyID: "f", ExpiresAt: "2000-01-01T00:00:00.000000Z"}); err != nil {
			return err
		}
		return q.InsertIdempotency(ctx, db.InsertIdempotencyParams{UserID: "u", IdemKey: "k", BodyHash: "x", Status: 201, ResponseBody: []byte("{}"), ExpiresAt: "2000-01-01T00:00:00.000000Z"})
	}))
	require.NoError(t, st.Purge(ctx, time.Date(2027, 3, 1, 0, 0, 0, 0, time.UTC)))
	_, err := st.R.GetRefreshToken(ctx, "h")
	require.ErrorIs(t, err, sql.ErrNoRows)
	_, err = st.R.GetIdempotency(ctx, db.GetIdempotencyParams{UserID: "u", IdemKey: "k"})
	require.ErrorIs(t, err, sql.ErrNoRows)
	open := seed.Fixtures.Events["northwindOpen"]
	require.Panics(t, func() {
		_ = st.Write(ctx, func(q Queries) error {
			_, _ = q.ReserveSeats(ctx, db.ReserveSeatsParams{Seats: 1, ID: open})
			panic("boom")
		})
	})
	e, err := st.R.GetEvent(ctx, open)
	require.NoError(t, err, "the writer is usable again after a panic")
	require.Equal(t, int64(12), e.SeatsTaken, "the panicking transaction rolled back")
}

// The backend follows AFORO_TEST_DB_URL (ADR 0007): SQLite without it; a bad PostgreSQL URL is
// refused without echoing it (it may carry a password).
func TestBackendSelection(t *testing.T) {
	ctx := context.Background()
	t.Setenv("AFORO_TEST_DB_URL", "")
	st, err := OpenForTest(ctx, filepath.Join(t.TempDir(), "b.db"))
	require.NoError(t, err)
	require.Equal(t, "sqlite", st.Engine())
	require.NoError(t, st.Ping(ctx))
	require.NoError(t, st.Close())

	bad := "postgres://aforo:s3cret@host:notaport/db"
	_, err = OpenPostgres(ctx, bad, "")
	require.Error(t, err)
	require.NotContains(t, err.Error(), "s3cret")
	t.Setenv("AFORO_TEST_DB_URL", bad)
	_, err = OpenForTest(ctx, filepath.Join(t.TempDir(), "c.db"))
	require.Error(t, err)
}

func TestKeepIsRecognised(t *testing.T) {
	inner := errors.New("refresh-reused")
	k := &Keep{Err: inner}
	require.True(t, isKeep(k))
	require.False(t, isKeep(inner))
	require.ErrorIs(t, k, inner)
}

// DeleteIdempotency replaces only an expired record (E033): an unexpired one was committed by a
// concurrent request with the same key, so the following insert must fail on the unique key
// instead of the request booking a second time.
func TestDeleteIdempotencyKeepsAnUnexpiredRecord(t *testing.T) {
	st, _ := open(t)
	ctx := context.Background()
	rec := db.InsertIdempotencyParams{UserID: "u", IdemKey: "k", BodyHash: "x", Status: 201, ResponseBody: []byte("{}"),
		ExpiresAt: "2027-03-02T12:00:00.000000Z"}
	require.NoError(t, st.Write(ctx, func(q Queries) error { return q.InsertIdempotency(ctx, rec) }))
	del := func(now string) error {
		return st.Write(ctx, func(q Queries) error {
			return q.DeleteIdempotency(ctx, db.DeleteIdempotencyParams{UserID: "u", IdemKey: "k", Now: now})
		})
	}
	require.NoError(t, del("2027-03-01T12:00:00.000000Z"))
	_, err := st.R.GetIdempotency(ctx, db.GetIdempotencyParams{UserID: "u", IdemKey: "k"})
	require.NoError(t, err, "unexpired: kept")
	require.Error(t, st.Write(ctx, func(q Queries) error { return q.InsertIdempotency(ctx, rec) }), "the second insert hits the unique key")
	require.NoError(t, del("2027-03-02T12:00:00.000000Z"))
	_, err = st.R.GetIdempotency(ctx, db.GetIdempotencyParams{UserID: "u", IdemKey: "k"})
	require.ErrorIs(t, err, sql.ErrNoRows, "expired: replaced")
}

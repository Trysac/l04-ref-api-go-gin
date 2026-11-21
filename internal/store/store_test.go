package store

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"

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
	require.Equal(t, int64(1), v)
	require.NoError(t, st.Ping(ctx))
	require.NotEmpty(t, seed.Fixtures.Events["northwindFull"])
}

// The conditional UPDATE is the overbooking guard (ADR 0001).
func TestConditionalUpdates(t *testing.T) {
	st, seed := open(t)
	ctx := context.Background()
	full := seed.Fixtures.Events["northwindFull"]
	err := st.Write(ctx, func(q *db.Queries) error {
		_, err := q.ReserveSeats(ctx, db.ReserveSeatsParams{Seats: 1, ID: full})
		return err
	})
	require.ErrorIs(t, err, sql.ErrNoRows, "a full event refuses the seat")
	open := seed.Fixtures.Events["northwindOpen"]
	var taken int64
	require.NoError(t, st.Write(ctx, func(q *db.Queries) error {
		var err error
		taken, err = q.ReserveSeats(ctx, db.ReserveSeatsParams{Seats: 2, ID: open})
		return err
	}))
	require.Equal(t, int64(14), taken)
	err = st.Write(ctx, func(q *db.Queries) error {
		_, err := q.ReserveWaitlist(ctx, db.ReserveWaitlistParams{Seats: 1, ID: open})
		return err
	})
	require.ErrorIs(t, err, sql.ErrNoRows, "no waitlist on this event")
	// The CHECK constraint refuses an overbooking even if code bypassed the guard.
	err = st.Write(ctx, func(q *db.Queries) error {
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
	err := st.Write(ctx, func(q *db.Queries) error {
		if _, err := q.ReserveSeats(ctx, db.ReserveSeatsParams{Seats: 1, ID: open}); err != nil {
			return err
		}
		return boom
	})
	require.ErrorIs(t, err, boom)
	e, _ := st.R.GetEvent(ctx, open)
	require.Equal(t, int64(12), e.SeatsTaken, "rolled back")
	err = st.Write(ctx, func(q *db.Queries) error {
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

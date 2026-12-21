package api

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
)

// With Redis gone, rate limits and in-flight markers fail open: the API keeps answering and
// bookings stay exact through the database (ADR 0003, reviews C9/A6).
func TestRedisOutageDegradesGracefully(t *testing.T) {
	e := newEnv(t, true)
	u := e.users(e.org("northwind"), "redis", "member", 1)[0]["accessToken"].(string)
	require.NoError(t, e.s.Redis.Close())
	r := e.expect(e.do("GET", "/readyz", nil), 200)
	require.Equal(t, "degraded", r.str("status"))
	require.Equal(t, "down", r.str("checks", "redis"))
	e.expect(e.do("GET", "/api/v1/me", nil, "auth", u), 200)
	key := newKey()
	open := e.nw("/events/" + e.event("northwindOpen") + "/bookings")
	e.expect(e.do("POST", open, map[string]any{"seats": 1}, "auth", u, "Idempotency-Key", key), 201)
	replay := e.expect(e.do("POST", open, map[string]any{"seats": 1}, "auth", u, "Idempotency-Key", key), 201)
	require.Equal(t, "true", replay.h.Get("Idempotency-Replayed"))
}

func TestDrainingReadiness(t *testing.T) {
	e := newEnv(t, true)
	e.s.DispatcherAlive = func() bool { return false }
	r := e.expect(e.do("GET", "/readyz", nil), 503)
	require.Equal(t, "down", r.str("checks", "outbox"))
	e.s.Drain()
	r = e.expect(e.do("GET", "/readyz", nil), 503)
	require.Equal(t, "draining", r.str("checks", "shutdown"))
}

func TestUniqueViolation(t *testing.T) {
	require.True(t, uniqueViolation(errors.New("constraint failed: UNIQUE constraint failed: bookings.event_id (2067)")))
	require.True(t, uniqueViolation(errors.New(`ERROR: duplicate key value violates unique constraint "bookings_one_active" (SQLSTATE 23505)`)))
	require.False(t, uniqueViolation(errors.New("disk I/O error")))
}

// With the database gone the instance leaves rotation (503, store down) and requests that need
// it answer a problem 500 instead of hanging or panicking.
func TestDatabaseOutageTakesTheInstanceOutOfRotation(t *testing.T) {
	e := newEnv(t, true)
	u := e.users(e.org("northwind"), "dbdown", "member", 1)[0]["accessToken"].(string)
	require.NoError(t, e.s.Store.Close())
	r := e.expect(e.do("GET", "/readyz", nil), 503)
	require.Equal(t, "down", r.str("checks", "store"))
	e.expect(e.do("GET", e.nw(""), nil, "auth", u), 500)
	e.expect(e.do("POST", "/api/v1/orgs", map[string]any{"name": "Down", "slug": "down-co"}, "auth", u), 500)
}

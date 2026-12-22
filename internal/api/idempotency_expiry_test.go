package api

import (
	"testing"

	"github.com/Trysac/l04-ref-api-go-gin/internal/config"
	"github.com/stretchr/testify/require"
)

// An idempotency record lives 24 h on the business clock (spec §3.3): within it the same key
// replays the stored answer and a different body is idempotency-mismatch; once it has expired the
// key is free again, so the request is processed as new (here: booking-exists, the first booking
// is still active) and the expired record is replaced.
func TestExpiredIdempotencyKeyIsProcessedAgain(t *testing.T) {
	e := newEnv(t, true)
	people := e.users(e.org("northwind"), "idx", "member", 1)
	tok := people[0]["accessToken"].(string)
	open := e.nw("/events/" + e.event("northwindOpen") + "/bookings")
	key := newKey()

	first := e.expect(e.do("POST", open, map[string]any{"seats": 1}, "auth", tok, "Idempotency-Key", key), 201)
	replay := e.expect(e.do("POST", open, map[string]any{"seats": 1}, "auth", tok, "Idempotency-Key", key), 201)
	require.Equal(t, "true", replay.h.Get("Idempotency-Replayed"))
	require.Equal(t, first.str("id"), replay.str("id"))
	e.expect(e.do("POST", open, map[string]any{"seats": 2}, "auth", tok, "Idempotency-Key", key), 422, "idempotency-mismatch")

	later := seedClock.Add(idempotencyTTL)
	e.s.Clock = config.FixedClock{T: later}
	tok, err := e.s.Issuer.Issue(people[0]["id"].(string), later)
	require.NoError(t, err)
	again := e.expect(e.do("POST", open, map[string]any{"seats": 2}, "auth", tok, "Idempotency-Key", key), 409, "booking-exists")
	require.Empty(t, again.h.Get("Idempotency-Replayed"))
}

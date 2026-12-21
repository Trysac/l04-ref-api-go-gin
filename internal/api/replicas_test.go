package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Trysac/l04-ref-api-go-gin/internal/redisx"
	"github.com/Trysac/l04-ref-api-go-gin/internal/store"
)

// Two replicas on one PostgreSQL (ADR 0007). Each replica has its own pool and its own embedded
// Redis, so the in-flight idempotency markers are NOT shared: what keeps these exact is the
// database alone (the case of a Redis outage on a real two-replica stack). Runs only with
// AFORO_TEST_DB_URL (docs/docker-phase.md); SQLite has a single writer per process.
func replicas(t *testing.T) (*env, *env) {
	t.Helper()
	url := os.Getenv("AFORO_TEST_DB_URL")
	if url == "" {
		t.Skip("AFORO_TEST_DB_URL not set: the two-replica tests need PostgreSQL")
	}
	a := newEnv(t, true)
	ctx := context.Background()
	st, err := store.OpenPostgres(ctx, url, "")
	require.NoError(t, err)
	rds, err := redisx.Open("")
	require.NoError(t, err)
	d := a.s.Deps
	d.Store, d.Redis, d.Wake = st, rds, func() {}
	srv, err := New(ctx, d)
	require.NoError(t, err)
	b := &env{t: t, s: srv, http: httptest.NewServer(srv.Handler()), fx: srv.seed}
	t.Cleanup(func() { b.http.Close(); _ = rds.Close(); _ = st.Close() })
	return a, b
}

func TestTwoReplicasBookingRace(t *testing.T) {
	a, b := replicas(t)
	ava := a.token("ava")
	r := a.expect(a.do("POST", a.nw("/events"), map[string]any{"venueId": a.venue("nw-hall"), "title": "Race",
		"start": "2027-05-01T15:00:00Z", "end": "2027-05-01T17:00:00Z", "capacity": 50, "waitlistEnabled": true}, "auth", ava), 201)
	path := a.nw("/events/" + r.str("id"))
	a.expect(a.do("POST", path+"/publish", nil, "auth", ava), 200)
	people := a.users(a.org("northwind"), "race", "member", 300)
	var mu sync.Mutex
	counts := map[string]int{}
	var wg sync.WaitGroup
	for i, p := range people {
		wg.Add(1)
		go func(e *env, token string) {
			defer wg.Done()
			res := e.do("POST", path+"/bookings", map[string]any{"seats": 1}, "auth", token, "Idempotency-Key", newKey())
			outcome := res.str("status")
			if res.status == http.StatusConflict {
				outcome = res.str("code")
			}
			mu.Lock()
			counts[outcome]++
			mu.Unlock()
		}([]*env{a, b}[i%2], p["accessToken"].(string))
	}
	wg.Wait()
	require.Equal(t, map[string]int{"confirmed": 50, "waitlisted": 25, "event-full": 225}, counts)
	av := b.expect(b.do("GET", path+"/availability", nil, "auth", ava), 200)
	require.Equal(t, float64(50), av.num("seatsTaken"))
	require.Equal(t, float64(25), av.num("waitlistTaken"))
}

// The same cancel on both replicas at once: one 200, the rest 409, the seat freed exactly once
// and the first waitlisted booking promoted exactly once.
func TestTwoReplicasConcurrentCancel(t *testing.T) {
	a, b := replicas(t)
	ava := a.token("ava")
	r := a.expect(a.do("POST", a.nw("/events"), map[string]any{"venueId": a.venue("nw-hall"), "title": "Small",
		"start": "2027-05-01T15:00:00Z", "end": "2027-05-01T17:00:00Z", "capacity": 1, "waitlistEnabled": true}, "auth", ava), 201)
	path := a.nw("/events/" + r.str("id"))
	a.expect(a.do("POST", path+"/publish", nil, "auth", ava), 200)
	people := a.users(a.org("northwind"), "cancel", "member", 2)
	first := a.expect(a.do("POST", path+"/bookings", map[string]any{"seats": 1}, "auth",
		people[0]["accessToken"].(string), "Idempotency-Key", newKey()), 201)
	a.expect(a.do("POST", path+"/bookings", map[string]any{"seats": 1}, "auth",
		people[1]["accessToken"].(string), "Idempotency-Key", newKey()), 201)
	cancel := a.nw("/bookings/" + first.str("id") + "/cancel")
	var mu sync.Mutex
	statuses := map[int]int{}
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Add(1)
		go func(e *env) {
			defer wg.Done()
			res := e.do("POST", cancel, nil, "auth", ava)
			mu.Lock()
			statuses[res.status]++
			mu.Unlock()
		}([]*env{a, b}[i%2])
	}
	wg.Wait()
	require.Equal(t, map[int]int{200: 1, 409: 19}, statuses)
	av := b.expect(b.do("GET", path+"/availability", nil, "auth", ava), 200)
	require.Equal(t, float64(1), av.num("seatsTaken"), "the waitlisted booking took the freed seat once")
	require.Equal(t, float64(0), av.num("waitlistTaken"))
	audit := a.expect(a.do("GET", a.nw("/audit?limit=100"), nil, "auth", ava), 200)
	promotions := 0
	for _, entry := range audit.data() {
		if entry["action"] == "booking.promote" {
			promotions++
		}
	}
	require.Equal(t, 1, promotions)
}

// One Idempotency-Key on both replicas, each with its own Redis: exactly one original.
func TestTwoReplicasSameKeyWithoutSharedRedis(t *testing.T) {
	a, b := replicas(t)
	u := a.users(a.org("northwind"), "same", "member", 1)[0]["accessToken"].(string)
	open := a.nw("/events/" + a.event("northwindOpen") + "/bookings")
	key := newKey()
	var mu sync.Mutex
	originals, others := 0, 0
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Add(1)
		go func(e *env) {
			defer wg.Done()
			r := e.do("POST", open, map[string]any{"seats": 1}, "auth", u, "Idempotency-Key", key)
			mu.Lock()
			defer mu.Unlock()
			switch {
			case r.status == 201 && r.h.Get("Idempotency-Replayed") == "":
				originals++
			case r.status == 201 || r.str("code") == "idempotency-in-progress":
				others++
			}
		}([]*env{a, b}[i%2])
	}
	wg.Wait()
	require.Equal(t, 1, originals)
	require.Equal(t, 19, others)
	mine := a.expect(a.do("GET", a.nw("/me/bookings"), nil, "auth", u), 200)
	require.Len(t, mine.data(), 1)
}

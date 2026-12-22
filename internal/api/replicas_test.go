package api

import (
	"context"
	"fmt"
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
	return a, replica(t, a, url)
}

// replica starts another server on a's PostgreSQL with its own pool and embedded Redis.
func replica(t *testing.T, a *env, url string) *env {
	t.Helper()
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
	return b
}

// A replica that (re)starts in test mode joins the shared database without reseeding it (E024):
// before, a restart wiped what the other replica was serving and every token answered 401.
func TestReplicaRestartKeepsSharedData(t *testing.T) {
	a, _ := replicas(t)
	ava := a.token("ava")
	r := a.expect(a.do("POST", a.nw("/events"), map[string]any{"venueId": a.venue("nw-hall"), "title": "Survives",
		"start": "2027-05-01T15:00:00Z", "end": "2027-05-01T17:00:00Z", "capacity": 5}, "auth", ava), 201)
	c := replica(t, a, os.Getenv("AFORO_TEST_DB_URL"))
	c.expect(c.do("GET", a.nw("/events/"+r.str("id")), nil, "auth", ava), 200)
}

// Bookings of one organization lock their event, not the organization (ADR 0008). One member
// with many keys on one event across both replicas still gets exactly one booking; one key sent
// to two events at once books at most one of them.
func TestTwoReplicasEventLocks(t *testing.T) {
	a, b := replicas(t)
	ava := a.token("ava")
	var paths []string
	for i := range 2 {
		r := a.expect(a.do("POST", a.nw("/events"), map[string]any{"venueId": a.venue("nw-hall"),
			"title": fmt.Sprintf("Lock %d", i), "start": "2027-05-01T15:00:00Z", "end": "2027-05-01T17:00:00Z",
			"capacity": 10}, "auth", ava), 201)
		path := a.nw("/events/" + r.str("id"))
		a.expect(a.do("POST", path+"/publish", nil, "auth", ava), 200)
		paths = append(paths, path)
	}
	people := a.users(a.org("northwind"), "locks", "member", 2)
	one, two := people[0]["accessToken"].(string), people[1]["accessToken"].(string)
	key := newKey()
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Add(2)
		go func(e *env) { // same member, a new key each time, same event
			defer wg.Done()
			e.do("POST", paths[0]+"/bookings", map[string]any{"seats": 1}, "auth", one, "Idempotency-Key", newKey())
		}([]*env{a, b}[i%2])
		go func(e *env, path string) { // other member, one key, two events
			defer wg.Done()
			e.do("POST", path+"/bookings", map[string]any{"seats": 1}, "auth", two, "Idempotency-Key", key)
		}([]*env{a, b}[i%2], paths[i%2])
	}
	wg.Wait()
	require.Len(t, a.expect(a.do("GET", a.nw("/me/bookings"), nil, "auth", one), 200).data(), 1)
	require.Len(t, a.expect(a.do("GET", a.nw("/me/bookings"), nil, "auth", two), 200).data(), 1)
	taken := 0.0
	for _, path := range paths {
		taken += b.expect(b.do("GET", path+"/availability", nil, "auth", ava), 200).num("seatsTaken")
	}
	require.Equal(t, 2.0, taken)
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

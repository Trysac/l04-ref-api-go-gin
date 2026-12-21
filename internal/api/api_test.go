package api

import (
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
)

const nwBase = "/api/v1/orgs/"

func (e *env) nw(path string) string { return nwBase + e.org("northwind") + path }

// users creates n test users of org with role and returns their tokens.
func (e *env) users(org, prefix, role string, n int) []map[string]any {
	r := e.expect(e.do("POST", "/__test__/users", map[string]any{"orgId": org, "role": role, "count": n, "emailPrefix": prefix}), 201)
	raw := r.body["users"].([]any)
	out := make([]map[string]any, len(raw))
	for i, u := range raw {
		out[i] = u.(map[string]any)
	}
	return out
}

func TestOperationalEndpoints(t *testing.T) {
	e := newEnv(t, true)
	e.expect(e.do("GET", "/healthz", nil), 200)
	r := e.expect(e.do("GET", "/readyz", nil), 200)
	require.Equal(t, "ok", r.str("checks", "store"))
	latest := map[string]string{"sqlite": "3", "postgres": "2"}[e.s.Store.Engine()] // db/migrations, db/postgres/migrations
	require.Equal(t, latest, r.str("checks", "migration"))
	r = e.expect(e.do("GET", "/openapi.json", nil), 200)
	require.Equal(t, "Aforo API", r.str("info", "title"))
	r = e.expect(e.do("GET", "/.well-known/jwks.json", nil), 200)
	require.Len(t, r.body["keys"], 1)
	r = e.expect(e.do("GET", "/metrics", nil), 200)
	require.Contains(t, string(r.raw), "aforo_outbox_pending")
	// Unknown path → 404; known path, undeclared method → 405 with the declared methods.
	e.expect(e.do("GET", "/nope", nil), 404, "not-found")
	e.expect(e.do("GET", "/api/v1/orgs/", nil), 404, "not-found")
	r = e.expect(e.do("PUT", e.nw("/events"), nil), 405, "method-not-allowed")
	require.Equal(t, "GET, POST", r.h.Get("Allow"))
	r = e.expect(e.do("OPTIONS", "/healthz", nil), 405, "method-not-allowed")
	require.Equal(t, "GET", r.h.Get("Allow"))
	require.Equal(t, "nosniff", r.h.Get("X-Content-Type-Options"))
	// HEAD works wherever GET does.
	r = e.do("HEAD", e.nw(""), nil, "auth", e.token("ava"))
	require.Equal(t, 200, r.status)
	require.Empty(t, r.raw)
	// X-Request-Id is echoed when printable, generated otherwise; traceparent is propagated.
	r = e.do("GET", "/api/v1/me", nil, "auth", e.token("ava"), "X-Request-Id", "abc-123",
		"traceparent", "00-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-01")
	require.Equal(t, "abc-123", r.h.Get("X-Request-Id"))
	require.Contains(t, r.h.Get("traceparent"), "0af7651916cd43dd8448eb211c80319c")
	require.NotEqual(t, "", e.do("GET", "/healthz", nil, "X-Request-Id", strings.Repeat("x", 200)).h.Get("X-Request-Id"))
}

func TestAuthLifecycle(t *testing.T) {
	e := newEnv(t, true)
	reg := map[string]any{"email": "New.User@aforo.example", "password": "a-long-password", "displayName": "New", "locale": "es"}
	r := e.expect(e.do("POST", "/api/v1/auth/register", reg), 201)
	require.Equal(t, "no-store", r.h.Get("Cache-Control"))
	require.Equal(t, "es", r.str("user", "locale"))
	reg["email"] = "new.user@AFORO.example"
	e.expect(e.do("POST", "/api/v1/auth/register", reg), 409, "email-taken")
	r = e.expect(e.do("POST", "/api/v1/auth/register", map[string]any{"email": "x@aforo.example", "password": "short", "displayName": "x", "extra": 1}), 422, "validation-failed")
	fields := fmt.Sprint(r.body["errors"])
	require.Contains(t, fields, "/password")
	require.Contains(t, fields, "/extra")
	e.expect(e.do("POST", "/api/v1/auth/register", "{not json"), 400, "malformed-request")

	login := func(pw string) resp {
		return e.do("POST", "/api/v1/auth/login", map[string]any{"email": "ava@aforo.example", "password": pw})
	}
	r = e.expect(login("Aforo-Demo-2027!"), 200)
	require.Equal(t, `"login";q=10;w=60`, r.h.Get("RateLimit-Policy"))
	first := r.str("refreshToken")
	e.expect(login("wrong-password!"), 401, "invalid-credentials")
	e.expect(e.do("POST", "/api/v1/auth/login", map[string]any{"email": "ghost@aforo.example", "password": "x"}), 401, "invalid-credentials")

	// Rotation, then reuse of the rotated token revokes the family.
	r = e.expect(e.do("POST", "/api/v1/auth/refresh", map[string]any{"refreshToken": first}), 200)
	second := r.str("refreshToken")
	e.expect(e.do("POST", "/api/v1/auth/refresh", map[string]any{"refreshToken": first}), 401, "refresh-reused")
	r = e.expect(e.do("POST", "/api/v1/auth/refresh", map[string]any{"refreshToken": second}), 401, "unauthorized")
	require.Equal(t, "Bearer", r.h.Get("WWW-Authenticate"))
	e.expect(e.do("POST", "/api/v1/auth/refresh", map[string]any{"refreshToken": strings.Repeat("z", 43)}), 401, "unauthorized")

	// Logout revokes the presented family.
	tok := e.expect(login("Aforo-Demo-2027!"), 200)
	e.expect(e.do("POST", "/api/v1/auth/logout", map[string]any{"refreshToken": tok.str("refreshToken")}, "auth", tok.str("accessToken")), 204)
	e.expect(e.do("POST", "/api/v1/auth/refresh", map[string]any{"refreshToken": tok.str("refreshToken")}), 401, "unauthorized")

	r = e.expect(e.do("GET", "/api/v1/me", nil, "auth", e.token("ava")), 200)
	require.NotEmpty(t, r.body["memberships"])
	e.expect(e.do("GET", "/api/v1/me", nil), 401, "unauthorized")
	e.expect(e.do("GET", "/api/v1/me", nil, "Authorization", "Basic abc"), 401, "unauthorized")
	e.expect(e.do("GET", "/api/v1/me", nil, "auth", "x.y.z"), 401, "unauthorized")

	// 10 logins per minute per IP; the 11th (and later) is 429 with Retry-After.
	for range 6 {
		login("wrong-password!")
	}
	r = e.expect(login("Aforo-Demo-2027!"), 429, "rate-limited")
	require.NotEmpty(t, r.h.Get("Retry-After"))
	require.Contains(t, r.h.Get("RateLimit"), "r=0")
	// X-Forwarded-For from a trusted proxy (127.0.0.1 in this env) selects another client IP.
	e.expect(e.do("POST", "/api/v1/auth/login", map[string]any{"email": "ava@aforo.example", "password": "Aforo-Demo-2027!"}, "X-Forwarded-For", "203.0.113.9"), 200)
}

func TestTenancyAndMembers(t *testing.T) {
	e := newEnv(t, true)
	ava, noah, emma := e.token("ava"), e.token("noah"), e.token("emma")
	r := e.expect(e.do("GET", "/api/v1/orgs?limit=1", nil, "auth", ava), 200)
	require.Len(t, r.data(), 1)
	if next, ok := r.body["nextCursor"].(string); ok {
		e.expect(e.do("GET", "/api/v1/orgs?limit=1&cursor="+next, nil, "auth", ava), 200)
		e.expect(e.do("GET", "/api/v1/orgs?limit=1&cursor=x"+next, nil, "auth", ava), 400, "invalid-cursor")
		e.expect(e.do("GET", "/api/v1/orgs?limit=2&cursor="+next, nil, "auth", ava), 400, "invalid-cursor")
	}
	e.expect(e.do("GET", "/api/v1/orgs?limit=0", nil, "auth", ava), 400, "malformed-request")
	e.expect(e.do("GET", "/api/v1/orgs?limit=abc", nil, "auth", ava), 400, "malformed-request")

	r = e.expect(e.do("POST", "/api/v1/orgs", map[string]any{"name": "Taller", "slug": "taller-nuevo"}, "auth", ava), 201)
	newOrg := r.str("id")
	require.Equal(t, "/api/v1/orgs/"+newOrg, r.h.Get("Location"))
	e.expect(e.do("POST", "/api/v1/orgs", map[string]any{"name": "Taller", "slug": "taller-nuevo"}, "auth", ava), 409, "slug-taken")
	e.expect(e.do("GET", "/api/v1/orgs/"+newOrg, nil, "auth", emma), 404, "not-found") // RN-11
	e.expect(e.do("GET", "/api/v1/orgs/not-a-uuid", nil, "auth", emma), 404, "not-found")

	e.expect(e.do("GET", e.nw("/members"), nil, "auth", emma), 403, "forbidden")
	r = e.expect(e.do("GET", e.nw("/members?limit=100"), nil, "auth", noah), 200)
	require.GreaterOrEqual(t, len(r.data()), 10)
	e.expect(e.do("GET", e.nw("/members/"+e.user("emma")), nil, "auth", emma), 200) // own membership
	e.expect(e.do("GET", e.nw("/members/"+e.user("liam")), nil, "auth", emma), 403, "forbidden")
	e.expect(e.do("GET", e.nw("/members/"+e.user("lucia")), nil, "auth", emma), 404, "not-found")

	// Spec 2.0 (RN-15): addMember invites; the invitee accepts (spec20_test.go covers it all).
	e.expect(e.do("POST", e.nw("/members"), map[string]any{"email": "nobody@aforo.example", "role": "member"}, "auth", ava), 202)
	e.expect(e.do("POST", e.nw("/members"), map[string]any{"email": "emma@aforo.example", "role": "member"}, "auth", ava), 202)
	e.expect(e.do("POST", e.nw("/members"), map[string]any{"email": "lucia@aforo.example", "role": "member"}, "auth", noah), 403, "forbidden")
	r = e.expect(e.do("POST", e.nw("/members"), map[string]any{"email": "lucia@aforo.example", "role": "staff"}, "auth", ava), 202)
	r = e.expect(e.do("POST", "/api/v1/me/invitations/"+r.str("id")+"/accept", nil, "auth", e.token("lucia")), 201)
	tag := r.h.Get("ETag")
	lucia := e.nw("/members/" + e.user("lucia"))

	e.expect(e.do("PATCH", lucia, map[string]any{"role": "member"}, "auth", ava), 428, "precondition-required")
	e.expect(e.do("PATCH", lucia, map[string]any{"role": "member"}, "auth", ava, "If-Match", `"stale"`), 412, "precondition-failed")
	e.expect(e.do("PATCH", lucia, map[string]any{"role": "boss"}, "auth", ava), 422, "validation-failed") // 422 before 428
	e.expect(e.do("PATCH", lucia, "[", "auth", ava), 400, "malformed-request")
	e.expect(e.do("PATCH", lucia, map[string]any{"role": "member"}, "auth", ava, "If-Match", strings.Repeat("x", 200)), 400, "malformed-request")
	r = e.expect(e.do("PATCH", lucia, map[string]any{"role": "member"}, "auth", ava, "If-Match", "W/"+tag), 200)
	require.Equal(t, "member", r.str("role"))
	e.expect(e.do("DELETE", lucia, nil, "auth", ava, "If-Match", r.h.Get("ETag")), 204)
	e.expect(e.do("DELETE", lucia, nil, "auth", ava, "If-Match", "*"), 404, "not-found")

	// The last owner can be neither demoted nor removed.
	owner := e.nw("/members/" + e.user("ava"))
	e.expect(e.do("PATCH", owner, map[string]any{"role": "staff"}, "auth", ava, "If-Match", "*"), 409, "last-owner")
	e.expect(e.do("DELETE", owner, nil, "auth", ava, "If-Match", "*"), 409, "last-owner")

	// Venues.
	e.expect(e.do("POST", e.nw("/venues"), map[string]any{"name": "Sala", "timezone": "Mars/Olympus"}, "auth", ava), 422, "validation-failed")
	e.expect(e.do("POST", e.nw("/venues"), map[string]any{"name": "Sala", "timezone": "America/Lima"}, "auth", noah), 403, "forbidden")
	r = e.expect(e.do("POST", e.nw("/venues"), map[string]any{"name": "Sala", "address": nil, "timezone": "America/Lima"}, "auth", ava), 201)
	venue := e.nw("/venues/" + r.str("id"))
	e.expect(e.do("GET", venue, nil, "auth", emma), 200)
	e.expect(e.do("GET", e.nw("/venues"), nil, "auth", emma), 200)
	e.expect(e.do("PATCH", venue, map[string]any{}, "auth", ava, "If-Match", "*"), 422, "validation-failed")
	e.expect(e.do("PATCH", venue, map[string]any{"timezone": "Nowhere/Zone"}, "auth", ava, "If-Match", "*"), 422, "validation-failed")
	r = e.expect(e.do("PATCH", venue, map[string]any{"name": "Sala B", "address": "Av. 1", "timezone": "UTC"}, "auth", ava, "If-Match", r.h.Get("ETag")), 200)
	require.Equal(t, float64(2), r.num("version"))
	// A venue of another organization through this organization's path is 404 (RN-11).
	e.expect(e.do("GET", e.nw("/venues/"+e.venue("aa-sala")), nil, "auth", emma), 404, "not-found")
	e.expect(e.do("PATCH", e.nw("/venues/"+e.venue("aa-sala")), map[string]any{"name": "x"}, "auth", ava, "If-Match", "*"), 404, "not-found")
}

func TestEventsLifecycle(t *testing.T) {
	e := newEnv(t, true)
	ava, emma := e.token("ava"), e.token("emma")
	ev := map[string]any{"venueId": e.venue("nw-hall"), "title": "Go workshop", "start": "2027-04-01T15:00:00Z",
		"end": "2027-04-01T17:00:00Z", "capacity": 4, "waitlistEnabled": true}
	e.expect(e.do("POST", e.nw("/events"), map[string]any{"venueId": e.venue("aa-sala"), "title": "x", "start": "2027-04-01T15:00:00Z", "end": "2027-04-01T17:00:00Z", "capacity": 1}, "auth", ava), 422, "validation-failed")
	r := e.expect(e.do("POST", e.nw("/events"), map[string]any{"venueId": e.venue("nw-hall"), "title": "x", "start": "2027-02-01T15:00:00Z", "end": "2027-01-01T17:00:00Z", "capacity": 1}, "auth", ava), 422, "validation-failed")
	require.Len(t, r.body["errors"], 2)
	e.expect(e.do("POST", e.nw("/events"), map[string]any{"venueId": e.venue("nw-hall"), "title": "x", "start": "soon", "end": "later", "capacity": 0}, "auth", ava), 422, "validation-failed")
	r = e.expect(e.do("POST", e.nw("/events"), ev, "auth", ava), 201)
	id := r.str("id")
	path := e.nw("/events/" + id)
	require.Equal(t, "draft", r.str("status"))
	e.expect(e.do("GET", path, nil, "auth", emma), 404, "not-found") // drafts are invisible to members
	e.expect(e.do("POST", path+"/publish", nil, "auth", emma), 404, "not-found")
	e.expect(e.do("POST", path+"/publish", nil, "auth", e.token("noah")), 403, "forbidden")
	r = e.expect(e.do("POST", path+"/publish", nil, "auth", ava), 200)
	require.Equal(t, float64(2), r.num("version"))
	e.expect(e.do("POST", path+"/publish", nil, "auth", ava), 409, "invalid-transition")

	// Listing filters, validation of every query parameter.
	r = e.expect(e.do("GET", e.nw("/events?q=GO%20WORK&status=published&from=2027-04-01T00:00:00Z&to=2027-04-02T00:00:00Z&venueId="+e.venue("nw-hall")), nil, "auth", emma), 200)
	require.Len(t, r.data(), 1)
	for _, bad := range []string{"status=open", "from=yesterday", "venueId=nope", "q=" + strings.Repeat("a", 101), "limit=101"} {
		e.expect(e.do("GET", e.nw("/events?"+bad), nil, "auth", emma), 400, "malformed-request")
	}
	all := e.expect(e.do("GET", e.nw("/events?limit=100"), nil, "auth", ava), 200)
	members := e.expect(e.do("GET", e.nw("/events?limit=100"), nil, "auth", emma), 200)
	require.Greater(t, len(all.data()), len(members.data()), "owners also see drafts")
	e.expect(e.do("GET", e.nw("/events?status=finished"), nil, "auth", emma), 200)

	// PATCH: 422 (merged start/end) before 428/412 before 409.
	e.expect(e.do("PATCH", path, map[string]any{"end": "2027-04-01T14:00:00Z"}, "auth", ava), 422, "validation-failed")
	e.expect(e.do("PATCH", path, map[string]any{"start": "2027-04-01T18:00:00Z"}, "auth", ava), 422, "validation-failed")
	e.expect(e.do("PATCH", path, map[string]any{"capacity": 5}, "auth", ava), 428, "precondition-required")
	e.expect(e.do("PATCH", path, "{", "auth", ava), 400, "malformed-request")
	etag := e.expect(e.do("GET", path, nil, "auth", ava), 200).h.Get("ETag")
	r = e.expect(e.do("PATCH", path, map[string]any{"title": "Go workshop II", "description": "d", "capacity": 6,
		"waitlistEnabled": false, "cancellationWindowMinutes": 60, "start": "2027-04-01T14:00:00Z", "end": "2027-04-01T18:00:00Z"},
		"auth", ava, "If-Match", etag), 200)
	require.Equal(t, "Go workshop II", r.str("title"))

	// Availability with its own ETag and 304.
	r = e.expect(e.do("GET", path+"/availability", nil, "auth", emma), 200)
	require.Equal(t, "no-cache", r.h.Get("Cache-Control"))
	require.Equal(t, float64(6), r.num("seatsAvailable"))
	e.expect(e.do("GET", path+"/availability", nil, "auth", emma, "If-None-Match", r.h.Get("ETag")), 304)
	e.expect(e.do("GET", path+"/availability", nil, "auth", emma, "If-None-Match", strings.Repeat("x", 200)), 400, "malformed-request")
	e.expect(e.do("GET", path+"/availability", nil, "auth", emma, "If-None-Match", `"other"`), 200)

	// Capacity below the seats taken; cancelled and finished events are not editable.
	full := e.nw("/events/" + e.event("northwindFull"))
	e.expect(e.do("PATCH", full, map[string]any{"capacity": 2}, "auth", ava, "If-Match", "*"), 409, "capacity-below-taken")
	e.expect(e.do("PATCH", e.nw("/events/"+e.event("northwindCancelled")), map[string]any{"title": "x"}, "auth", ava, "If-Match", "*"), 409, "event-not-editable")
	e.expect(e.do("PATCH", e.nw("/events/"+e.event("northwindFinished")), map[string]any{"title": "x"}, "auth", ava, "If-Match", "*"), 409, "event-not-editable")
	e.expect(e.do("POST", e.nw("/events/"+e.event("northwindFinished"))+"/cancel", nil, "auth", ava), 409, "invalid-transition")
	e.expect(e.do("POST", e.nw("/events/"+e.event("northwindDraft"))+"/cancel", nil, "auth", ava), 200)
}

func TestBookingRulesAndIdempotency(t *testing.T) {
	e := newEnv(t, true)
	nw := e.org("northwind")
	ava, noah := e.token("ava"), e.token("noah")
	people := e.users(nw, "bk", "member", 6)
	tok := func(i int) string { return people[i]["accessToken"].(string) }
	wl := e.nw("/events/" + e.event("northwindWaitlist") + "/bookings") // cap 10 full, waitlist 4 of 5
	open := e.nw("/events/" + e.event("northwindOpen") + "/bookings")

	// Precedence: 404 (draft for a member) before 400 key; key before body; body before mismatch.
	e.expect(e.do("POST", e.nw("/events/"+e.event("northwindDraft")+"/bookings"), map[string]any{"seats": 1}, "auth", tok(0)), 404, "not-found")
	e.expect(e.do("POST", open, map[string]any{"seats": 1}, "auth", tok(0)), 400, "idempotency-key-required")
	e.expect(e.do("POST", open, "{", "auth", tok(0), "Idempotency-Key", "not-a-uuid"), 400, "idempotency-key-required")
	e.expect(e.do("POST", open, "{", "auth", tok(0), "Idempotency-Key", newKey()), 400, "malformed-request")
	r := e.expect(e.do("POST", open, map[string]any{"seats": 7}, "auth", tok(0), "Idempotency-Key", newKey()), 422, "validation-failed")
	require.Contains(t, fmt.Sprint(r.body["errors"]), "/seats")

	// RN-03 confirmed + RN-05 replay and mismatch.
	key := newKey()
	r = e.expect(e.do("POST", open, map[string]any{"seats": 2}, "auth", tok(0), "Idempotency-Key", key), 201)
	require.Equal(t, "confirmed", r.str("status"))
	first := r.raw
	replay := e.expect(e.do("POST", open, map[string]any{"seats": 2}, "auth", tok(0), "Idempotency-Key", strings.ToUpper(key)), 201)
	require.Equal(t, "true", replay.h.Get("Idempotency-Replayed"))
	require.Equal(t, string(first), string(replay.raw), "replays are byte-identical")
	require.Equal(t, r.h.Get("Location"), replay.h.Get("Location"))
	e.expect(e.do("POST", open, map[string]any{"seats": 3}, "auth", tok(0), "Idempotency-Key", key), 422, "idempotency-mismatch")
	// RN-02: a second active booking with another key.
	r = e.expect(e.do("POST", open, map[string]any{"seats": 1}, "auth", tok(0), "Idempotency-Key", newKey(), "Accept-Language", "es"), 409, "booking-exists")
	require.Equal(t, "es", r.h.Get("Content-Language"))

	// RN-03 waitlisted with position, then full.
	r = e.expect(e.do("POST", wl, map[string]any{"seats": 1}, "auth", tok(1), "Idempotency-Key", newKey()), 201)
	require.Equal(t, "waitlisted", r.str("status"))
	require.NotNil(t, r.body["waitlistPosition"])
	waitlisted := r.str("id")
	fullKey := newKey()
	r = e.expect(e.do("POST", wl, map[string]any{"seats": 1}, "auth", tok(2), "Idempotency-Key", fullKey), 409, "event-full")
	again := e.expect(e.do("POST", wl, map[string]any{"seats": 1}, "auth", tok(2), "Idempotency-Key", fullKey), 409, "event-full")
	require.Equal(t, "true", again.h.Get("Idempotency-Replayed"), "recorded 409s replay too")
	require.Equal(t, string(r.raw), string(again.raw))

	// RN-01: owners booking a draft get 409; finished and cancelled are not bookable.
	e.expect(e.do("POST", e.nw("/events/"+e.event("northwindDraft")+"/bookings"), map[string]any{"seats": 1}, "auth", ava, "Idempotency-Key", newKey()), 409, "event-not-bookable")
	e.expect(e.do("POST", e.nw("/events/"+e.event("northwindFinished")+"/bookings"), map[string]any{"seats": 1}, "auth", tok(3), "Idempotency-Key", newKey()), 409, "event-not-bookable")

	// Visibility of bookings (RN-07) and lists.
	own := e.nw("/bookings/" + waitlisted)
	e.expect(e.do("GET", own, nil, "auth", tok(1)), 200)
	e.expect(e.do("GET", own, nil, "auth", tok(0)), 404, "not-found")
	e.expect(e.do("GET", own, nil, "auth", noah), 200)
	r = e.expect(e.do("GET", e.nw("/me/bookings?status=waitlisted"), nil, "auth", tok(1)), 200)
	require.Len(t, r.data(), 1)
	e.expect(e.do("GET", e.nw("/me/bookings?status=nope"), nil, "auth", tok(1)), 400, "malformed-request")
	e.expect(e.do("GET", wl, nil, "auth", tok(1)), 403, "forbidden")
	r = e.expect(e.do("GET", wl+"?status=waitlisted&limit=100", nil, "auth", noah), 200)
	require.Len(t, r.data(), 3)
	e.expect(e.do("GET", wl+"?status=zzz", nil, "auth", noah), 400, "malformed-request")

	// Cancelling the waitlisted booking frees waitlist seats only.
	e.expect(e.do("POST", own+"/cancel", nil, "auth", tok(1)), 200)
	e.expect(e.do("POST", own+"/cancel", nil, "auth", tok(1)), 409, "invalid-transition")

	// RN-06: staff cancels a confirmed booking → FIFO promotion, audited with a null actor.
	confirmed := e.expect(e.do("GET", wl+"?status=confirmed&limit=100", nil, "auth", noah), 200).data()
	var two string
	for _, b := range confirmed {
		if b["seats"].(float64) == 2 {
			two = b["id"].(string)
			break
		}
	}
	require.NotEmpty(t, two)
	e.expect(e.do("POST", e.nw("/bookings/"+two+"/cancel"), nil, "auth", noah), 200)
	promoted := e.expect(e.do("GET", e.nw("/audit?resourceType=booking&limit=100"), nil, "auth", ava), 200).data()
	var nullActor bool
	for _, a := range promoted {
		if a["action"] == "booking.promote" && a["actorId"] == nil {
			nullActor = true
		}
	}
	require.True(t, nullActor, "promotion audited with a null actor")
	avail := e.expect(e.do("GET", e.nw("/events/"+e.event("northwindWaitlist")+"/availability"), nil, "auth", noah), 200)
	require.Equal(t, float64(10), avail.num("seatsTaken"))
	require.Equal(t, float64(2), avail.num("waitlistTaken"))

	// RN-08 check-in: member 403, wrong status 409, outside the window 409.
	mine := e.expect(e.do("GET", e.nw("/me/bookings"), nil, "auth", tok(0)), 200).data()[0]["id"].(string)
	e.expect(e.do("POST", e.nw("/bookings/"+mine+"/check-in"), nil, "auth", tok(0)), 403, "forbidden")
	e.expect(e.do("POST", e.nw("/bookings/"+mine+"/check-in"), nil, "auth", tok(1)), 404, "not-found")
	e.expect(e.do("POST", e.nw("/bookings/"+mine+"/check-in"), nil, "auth", noah), 409, "check-in-window-closed")
	e.expect(e.do("POST", own+"/check-in", nil, "auth", noah), 409, "invalid-transition")

	// CSV export: staff only, injection-safe.
	csv := e.expect(e.do("GET", e.nw("/events/"+e.event("northwindOpen")+"/bookings.csv"), nil, "auth", noah), 200)
	require.Equal(t, "text/csv; charset=utf-8", csv.h.Get("Content-Type"))
	require.True(t, strings.HasPrefix(string(csv.raw), "bookingId,displayName,email,seats,status,createdAt,checkedInAt\r\n"))
	e.expect(e.do("GET", e.nw("/events/"+e.event("northwindOpen")+"/bookings.csv"), nil, "auth", tok(0)), 403, "forbidden")
}

func TestMemberCancellationWindowAndCheckIn(t *testing.T) {
	e := newEnv(t, true)
	ava, noah := e.token("ava"), e.token("noah")
	// An event starting in 90 minutes: inside the default 120-minute window, outside check-in.
	r := e.expect(e.do("POST", e.nw("/events"), map[string]any{"venueId": e.venue("nw-hall"), "title": "Soon",
		"start": "2027-03-01T13:30:00Z", "end": "2027-03-01T15:00:00Z", "capacity": 5}, "auth", ava), 201)
	path := e.nw("/events/" + r.str("id"))
	e.expect(e.do("POST", path+"/publish", nil, "auth", ava), 200)
	u := e.users(e.org("northwind"), "win", "member", 1)[0]
	b := e.expect(e.do("POST", path+"/bookings", map[string]any{"seats": 1}, "auth", u["accessToken"].(string), "Idempotency-Key", newKey()), 201)
	e.expect(e.do("POST", e.nw("/bookings/"+b.str("id")+"/cancel"), nil, "auth", u["accessToken"].(string)), 409, "cancellation-window-closed")
	// An event starting in 20 minutes opens check-in.
	r = e.expect(e.do("POST", e.nw("/events"), map[string]any{"venueId": e.venue("nw-hall"), "title": "Now",
		"start": "2027-03-01T12:20:00Z", "end": "2027-03-01T13:00:00Z", "capacity": 5}, "auth", ava), 201)
	now := e.nw("/events/" + r.str("id"))
	e.expect(e.do("POST", now+"/publish", nil, "auth", ava), 200)
	b = e.expect(e.do("POST", now+"/bookings", map[string]any{"seats": 2}, "auth", u["accessToken"].(string), "Idempotency-Key", newKey()), 201)
	ci := e.expect(e.do("POST", e.nw("/bookings/"+b.str("id")+"/check-in"), nil, "auth", noah), 200)
	require.Equal(t, "checked_in", ci.str("status"))
	e.expect(e.do("POST", e.nw("/bookings/"+b.str("id")+"/cancel"), nil, "auth", noah), 409, "invalid-transition")
	e.expect(e.do("POST", now+"/bookings", map[string]any{"seats": 1}, "auth", u["accessToken"].(string), "Idempotency-Key", newKey()), 409, "booking-exists") // checked_in counts (#2)
	// RN-10 keeps the checked-in booking when the event is cancelled.
	e.expect(e.do("POST", now+"/cancel", nil, "auth", ava), 200)
	kept := e.expect(e.do("GET", e.nw("/bookings/"+b.str("id")), nil, "auth", noah), 200)
	require.Equal(t, "checked_in", kept.str("status"))
}

func TestCalendarWebhooksAndAudit(t *testing.T) {
	e := newEnv(t, true)
	ava, emma := e.token("ava"), e.token("emma")
	e.expect(e.do("POST", e.nw("/calendar-tokens"), nil, "auth", emma), 403, "forbidden")
	r := e.expect(e.do("POST", e.nw("/calendar-tokens"), nil, "auth", ava), 201)
	require.Equal(t, "no-store", r.h.Get("Cache-Control"))
	feed := r.str("url")
	cal := e.expect(e.do("GET", feed, nil), 200)
	require.Contains(t, string(cal.raw), "BEGIN:VCALENDAR\r\n")
	require.Contains(t, string(cal.raw), "@aforo\r\n")
	e.expect(e.do("GET", feed+"x", nil), 404, "not-found")
	e.expect(e.do("GET", nwBase+e.org("ateneo-andino")+"/calendar.ics?token="+r.str("token"), nil), 404, "not-found")
	e.expect(e.do("GET", nwBase+e.newOrgID()+"/calendar.ics?token="+r.str("token"), nil), 404, "not-found")
	revoke := e.nw("/calendar-tokens/" + r.str("id"))
	e.expect(e.do("DELETE", e.nw("/calendar-tokens/"+newKey()), nil, "auth", emma), 404, "not-found") // lookup before role
	e.expect(e.do("DELETE", revoke, nil, "auth", emma), 403, "forbidden")
	e.expect(e.do("DELETE", revoke, nil, "auth", ava), 204)
	e.expect(e.do("DELETE", revoke, nil, "auth", ava), 204) // spec 1.1, #16
	e.expect(e.do("GET", feed, nil), 404, "not-found")

	// Webhooks: owner only, URL validation, secret shown once, deliveries and redeliver.
	e.expect(e.do("GET", e.nw("/webhooks"), nil, "auth", emma), 403, "forbidden")
	e.expect(e.do("POST", e.nw("/webhooks"), map[string]any{"url": "ftp://x.example/h", "events": []string{"booking.confirmed"}}, "auth", ava), 422, "validation-failed")
	e.expect(e.do("POST", e.nw("/webhooks"), map[string]any{"url": "https://x.example/h", "events": []string{}}, "auth", ava), 422, "validation-failed")
	r = e.expect(e.do("POST", e.nw("/webhooks"), map[string]any{"url": "http://127.0.0.1:9/hook", "events": []string{"event.updated"}, "description": "d"}, "auth", ava), 201)
	require.Regexp(t, `^whsec_.{26,}$`, r.str("secret"))
	hook := e.nw("/webhooks/" + r.str("id"))
	got := e.expect(e.do("GET", hook, nil, "auth", ava), 200)
	require.Nil(t, got.body["secret"], "the secret is shown only on creation")
	list := e.expect(e.do("GET", e.nw("/webhooks"), nil, "auth", ava), 200)
	require.GreaterOrEqual(t, len(list.data()), 2)

	// A change emits deliveries in the same transaction, visible at once.
	before := e.wakes
	ev := e.expect(e.do("GET", e.nw("/events/"+e.event("northwindOpen")), nil, "auth", ava), 200)
	e.expect(e.do("PATCH", e.nw("/events/"+e.event("northwindOpen")), map[string]any{"title": "Renamed"}, "auth", ava, "If-Match", ev.h.Get("ETag")), 200)
	require.Greater(t, e.wakes, before, "the dispatcher is woken after the commit")
	ds := e.expect(e.do("GET", hook+"/deliveries", nil, "auth", ava), 200).data()
	require.Len(t, ds, 1)
	require.Equal(t, "pending", ds[0]["status"])
	re := e.expect(e.do("POST", hook+"/deliveries/"+ds[0]["id"].(string)+"/redeliver", nil, "auth", ava), 202)
	require.Equal(t, ds[0]["id"], re.str("id"))
	e.expect(e.do("POST", hook+"/deliveries/"+newKey()+"/redeliver", nil, "auth", ava), 404, "not-found")
	e.expect(e.do("DELETE", hook, nil, "auth", ava), 428, "precondition-required")
	e.expect(e.do("DELETE", hook, nil, "auth", ava, "If-Match", got.h.Get("ETag")), 204)
	e.expect(e.do("GET", hook, nil, "auth", ava), 404, "not-found")

	// Audit: owner only, filters validated.
	e.expect(e.do("GET", e.nw("/audit"), nil, "auth", emma), 403, "forbidden")
	e.expect(e.do("GET", e.nw("/audit?resourceType=planet"), nil, "auth", ava), 400, "malformed-request")
	e.expect(e.do("GET", e.nw("/audit?resourceId=zzz"), nil, "auth", ava), 400, "malformed-request")
	a := e.expect(e.do("GET", e.nw("/audit?resourceType=event&resourceId="+e.event("northwindOpen")), nil, "auth", ava), 200).data()
	require.Equal(t, "event.update", a[0]["action"])
	require.Regexp(t, `^[0-9a-f]{32}$`, a[0]["traceId"])
	require.Equal(t, []any{map[string]any{"op": "replace", "path": "/title", "value": "Renamed"}}, onlyTitle(a[0]["patch"]))
}

func onlyTitle(patch any) []any {
	var out []any
	for _, op := range patch.([]any) {
		if op.(map[string]any)["path"] == "/title" {
			out = append(out, op)
		}
	}
	return out
}

func (e *env) newOrgID() string { return newKey() }

func TestTestModeEndpoints(t *testing.T) {
	e := newEnv(t, true)
	r := e.expect(e.do("GET", "/__test__/fingerprint", nil), 200)
	require.Equal(t, float64(500), r.body["checksums"].(map[string]any)["seatsTaken"])
	e.expect(e.do("POST", "/__test__/users", map[string]any{"orgId": newKey(), "count": 1, "emailPrefix": "x"}), 404, "not-found")
	e.expect(e.do("POST", "/__test__/users", map[string]any{"orgId": e.org("northwind"), "count": 0, "emailPrefix": "x"}), 422, "validation-failed")
	e.users(e.org("northwind"), "dup", "staff", 2)
	e.expect(e.do("POST", "/__test__/users", map[string]any{"orgId": e.org("northwind"), "count": 1, "emailPrefix": "dup"}), 409, "email-taken")
	e.expect(e.do("POST", "/__test__/reset", nil), 204)
	r = e.expect(e.do("GET", "/__test__/fingerprint", nil), 200)
	require.Equal(t, float64(14), r.body["counts"].(map[string]any)["users"], "reset discards created users")
	e.expect(e.do("POST", "/api/v1/auth/login", strings.Repeat("x", MaxBody+1)), 413, "payload-too-large")
}

func TestWithoutTestMode(t *testing.T) {
	e := newEnv(t, false)
	e.expect(e.do("POST", "/__test__/reset", nil), 404, "not-found")
	e.expect(e.do("GET", "/__test__/fingerprint", nil), 404, "not-found")
	e.expect(e.do("POST", "/__test__/users", map[string]any{}), 404, "not-found")
	r := e.expect(e.do("POST", "/api/v1/auth/register", map[string]any{"email": "a@aforo.example", "password": "long-enough-pw", "displayName": "A"}), 201)
	tok := r.str("accessToken")
	org := e.expect(e.do("POST", "/api/v1/orgs", map[string]any{"name": "Real", "slug": "real-org"}, "auth", tok), 201).str("id")
	// Outside test mode only public https URLs are accepted (SSRF guard).
	e.expect(e.do("POST", "/api/v1/orgs/"+org+"/webhooks", map[string]any{"url": "http://127.0.0.1/h", "events": []string{"event.updated"}}, "auth", tok), 422, "validation-failed")
	e.expect(e.do("POST", "/api/v1/orgs/"+org+"/webhooks", map[string]any{"url": "https://10.0.0.1/h", "events": []string{"event.updated"}}, "auth", tok), 422, "validation-failed")
}

// TestOwnRaceRN04 is the sheet's own race (§7): 500 goroutines, 50 seats, waitlist of 25.
func TestOwnRaceRN04(t *testing.T) {
	e := newEnv(t, true)
	ava := e.token("ava")
	r := e.expect(e.do("POST", e.nw("/events"), map[string]any{"venueId": e.venue("nw-hall"), "title": "Race",
		"start": "2027-05-01T15:00:00Z", "end": "2027-05-01T17:00:00Z", "capacity": 50, "waitlistEnabled": true}, "auth", ava), 201)
	path := e.nw("/events/" + r.str("id"))
	e.expect(e.do("POST", path+"/publish", nil, "auth", ava), 200)
	people := e.users(e.org("northwind"), "race", "member", 500)
	var mu sync.Mutex
	counts := map[string]int{}
	var wg sync.WaitGroup
	for _, p := range people {
		wg.Add(1)
		go func(token string) {
			defer wg.Done()
			res := e.do("POST", path+"/bookings", map[string]any{"seats": 1}, "auth", token, "Idempotency-Key", newKey())
			outcome := res.str("status")
			if res.status == http.StatusConflict {
				outcome = res.str("code")
			}
			mu.Lock()
			counts[outcome]++
			mu.Unlock()
		}(p["accessToken"].(string))
	}
	wg.Wait()
	require.Equal(t, map[string]int{"confirmed": 50, "waitlisted": 25, "event-full": 425}, counts)
	a := e.expect(e.do("GET", path+"/availability", nil, "auth", ava), 200)
	require.Equal(t, float64(50), a.num("seatsTaken"))
	require.Equal(t, float64(25), a.num("waitlistTaken"))
}

// TestConcurrentSameKey: one original 201, every other answer a replay or in-progress (RN-05).
func TestConcurrentSameKey(t *testing.T) {
	e := newEnv(t, true)
	u := e.users(e.org("northwind"), "same", "member", 1)[0]["accessToken"].(string)
	open := e.nw("/events/" + e.event("northwindOpen") + "/bookings")
	key := newKey()
	var mu sync.Mutex
	originals, replays, inProgress := 0, 0, 0
	var wg sync.WaitGroup
	for range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := e.do("POST", open, map[string]any{"seats": 1}, "auth", u, "Idempotency-Key", key)
			mu.Lock()
			defer mu.Unlock()
			switch {
			case r.status == 201 && r.h.Get("Idempotency-Replayed") == "":
				originals++
			case r.status == 201:
				replays++
			case r.str("code") == "idempotency-in-progress":
				inProgress++
			}
		}()
	}
	wg.Wait()
	require.Equal(t, 1, originals)
	require.Equal(t, 19, replays+inProgress)
	mine := e.expect(e.do("GET", e.nw("/me/bookings"), nil, "auth", u), 200)
	require.Len(t, mine.data(), 1)
}

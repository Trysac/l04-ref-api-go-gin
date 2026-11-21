package api

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// auditCount is the number of audit entries of one resource (newest first, one page).
func (e *env) auditCount(token, resourceType, id string) int {
	e.t.Helper()
	path := e.nw("/audit?resourceType=" + resourceType + "&resourceId=" + id)
	return len(e.expect(e.do("GET", path, nil, "auth", token), 200).data())
}

// Spec 1.1 (#7, RN-09, RN-12): a PATCH that changes no field keeps version and ETag, writes no
// audit entry and emits no webhook; a real change still bumps, audits and emits.
func TestPatchNoOpEvent(t *testing.T) {
	e := newEnv(t, true)
	ava := e.token("ava")
	hook := e.expect(e.do("POST", e.nw("/webhooks"), map[string]any{"url": "http://127.0.0.1:9/hook",
		"events": []string{"event.updated"}}, "auth", ava), 201)
	deliveries := e.nw("/webhooks/" + hook.str("id") + "/deliveries")
	path := e.nw("/events/" + e.event("northwindOpen"))
	cur := e.expect(e.do("GET", path, nil, "auth", ava), 200)
	audits := e.auditCount(ava, "event", e.event("northwindOpen"))

	same := map[string]any{"title": cur.str("title"), "capacity": cur.num("capacity"), "start": cur.str("start")}
	for range 2 { // the old ETag stays current
		r := e.expect(e.do("PATCH", path, same, "auth", ava, "If-Match", cur.h.Get("ETag")), 200)
		require.Equal(t, cur.h.Get("ETag"), r.h.Get("ETag"))
		require.Equal(t, cur.num("version"), r.num("version"))
		require.Equal(t, cur.str("updatedAt"), r.str("updatedAt"))
	}
	require.Equal(t, audits, e.auditCount(ava, "event", e.event("northwindOpen")), "no audit entry")
	require.Empty(t, e.expect(e.do("GET", deliveries, nil, "auth", ava), 200).data(), "no webhook")
	// The same checks still run first: a stale ETag is 412 even for a no-op.
	e.expect(e.do("PATCH", path, same, "auth", ava, "If-Match", `"stale"`), 412, "precondition-failed")

	r := e.expect(e.do("PATCH", path, map[string]any{"title": "Renamed"}, "auth", ava, "If-Match", cur.h.Get("ETag")), 200)
	require.NotEqual(t, cur.h.Get("ETag"), r.h.Get("ETag"))
	require.Equal(t, cur.num("version")+1, r.num("version"))
	require.Equal(t, audits+1, e.auditCount(ava, "event", e.event("northwindOpen")))
	require.Len(t, e.expect(e.do("GET", deliveries, nil, "auth", ava), 200).data(), 1)
}

func TestPatchNoOpVenue(t *testing.T) {
	e := newEnv(t, true)
	ava := e.token("ava")
	path := e.nw("/venues/" + e.venue("nw-hall"))
	cur := e.expect(e.do("GET", path, nil, "auth", ava), 200)
	audits := e.auditCount(ava, "venue", e.venue("nw-hall"))
	same := map[string]any{"name": cur.str("name"), "timezone": cur.str("timezone")}
	r := e.expect(e.do("PATCH", path, same, "auth", ava, "If-Match", cur.h.Get("ETag")), 200)
	require.Equal(t, cur.h.Get("ETag"), r.h.Get("ETag"))
	require.Equal(t, cur.num("version"), r.num("version"))
	require.Equal(t, audits, e.auditCount(ava, "venue", e.venue("nw-hall")))

	r = e.expect(e.do("PATCH", path, map[string]any{"name": "New hall"}, "auth", ava, "If-Match", cur.h.Get("ETag")), 200)
	require.Equal(t, cur.num("version")+1, r.num("version"))
	require.Equal(t, audits+1, e.auditCount(ava, "venue", e.venue("nw-hall")))
}

func TestPatchNoOpMember(t *testing.T) {
	e := newEnv(t, true)
	ava := e.token("ava")
	emma := e.user("emma")
	path := e.nw("/members/" + emma)
	cur := e.expect(e.do("GET", path, nil, "auth", ava), 200)
	audits := e.auditCount(ava, "membership", emma)
	r := e.expect(e.do("PATCH", path, map[string]any{"role": cur.str("role")}, "auth", ava, "If-Match", cur.h.Get("ETag")), 200)
	require.Equal(t, cur.h.Get("ETag"), r.h.Get("ETag"))
	require.Equal(t, cur.num("version"), r.num("version"))
	require.Equal(t, audits, e.auditCount(ava, "membership", emma))

	role := "staff"
	if cur.str("role") == "staff" {
		role = "member"
	}
	r = e.expect(e.do("PATCH", path, map[string]any{"role": role}, "auth", ava, "If-Match", cur.h.Get("ETag")), 200)
	require.NotEqual(t, cur.h.Get("ETag"), r.h.Get("ETag"))
	require.Equal(t, audits+1, e.auditCount(ava, "membership", emma))
}

// Spec 1.1 (#16, RN-13): revoking a revoked token is 204 with no second audit entry.
func TestRevokeTwiceWritesOneAudit(t *testing.T) {
	e := newEnv(t, true)
	ava := e.token("ava")
	tok := e.expect(e.do("POST", e.nw("/calendar-tokens"), nil, "auth", ava), 201)
	revoke := e.nw("/calendar-tokens/" + tok.str("id"))
	e.expect(e.do("DELETE", revoke, nil, "auth", ava), 204)
	require.Equal(t, 2, e.auditCount(ava, "calendar_token", tok.str("id")), "create + revoke")
	e.expect(e.do("DELETE", revoke, nil, "auth", ava), 204)
	require.Equal(t, 2, e.auditCount(ava, "calendar_token", tok.str("id")), "no second revoke entry")
	e.expect(e.do("DELETE", e.nw("/calendar-tokens/"+newKey()), nil, "auth", ava), 404, "not-found")
}

// Spec 1.1 (#18, RN-05, RN-14): a replay keeps the recorded Content-Language.
func TestReplayKeepsRecordedLanguage(t *testing.T) {
	e := newEnv(t, true)
	tok := e.token("emma")
	open := e.nw("/events/" + e.event("northwindOpen") + "/bookings")
	e.expect(e.do("POST", open, map[string]any{"seats": 1}, "auth", tok, "Idempotency-Key", newKey()), 201)
	key := newKey()
	first := e.expect(e.do("POST", open, map[string]any{"seats": 1}, "auth", tok, "Idempotency-Key", key,
		"Accept-Language", "es"), 409, "booking-exists")
	require.Equal(t, "es", first.h.Get("Content-Language"))
	replay := e.do("POST", open, map[string]any{"seats": 1}, "auth", tok, "Idempotency-Key", key, "Accept-Language", "en")
	require.Equal(t, "true", replay.h.Get("Idempotency-Replayed"))
	require.Equal(t, "es", replay.h.Get("Content-Language"))
	require.Equal(t, string(first.raw), string(replay.raw))
}

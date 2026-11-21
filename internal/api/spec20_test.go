package api

import (
	"fmt"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/Trysac/l04-ref-api-go-gin/internal/config"
)

// Spec 2.0 (RN-15, issue #3): membership is by invitation, and the invitation never reveals
// whether an email has an account.

func (e *env) invite(token, email, role string) resp {
	e.t.Helper()
	return e.do("POST", e.nw("/members"), map[string]any{"email": email, "role": role}, "auth", token)
}

func keys(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// auditEntries is the audit of one resource (newest first, one page).
func (e *env) auditEntries(token, resourceType, id string) []map[string]any {
	e.t.Helper()
	path := e.nw("/audit?resourceType=" + resourceType + "&resourceId=" + id)
	return e.expect(e.do("GET", path, nil, "auth", token), 200).data()
}

func TestInvitationIsUniform(t *testing.T) {
	e := newEnv(t, true)
	ava := e.token("ava")
	members := len(e.expect(e.do("GET", e.nw("/members?limit=100"), nil, "auth", ava), 200).data())

	// RN-15.1: a known non-member (lucia), an unknown email and a member (emma) get the same
	// status, header set and body shape.
	cases := []string{"Lucia@Aforo.Example", "nobody-" + newKey()[:8] + "@aforo.example", "emma@aforo.example"}
	var headerSets [][]string
	for _, email := range cases {
		r := e.expect(e.invite(ava, email, "staff"), 202)
		require.Equal(t, []string{"createdAt", "email", "expiresAt", "id", "orgId", "role", "status"}, keys(r.body))
		require.Equal(t, strings.ToLower(email), r.str("email"))
		require.Equal(t, "pending", r.str("status"))
		require.Equal(t, "staff", r.str("role"))
		require.Equal(t, e.org("northwind"), r.str("orgId"))
		require.Equal(t, nwBase+e.org("northwind")+"/invitations/"+r.str("id"), r.h.Get("Location"))
		require.Empty(t, r.h.Get("ETag"))
		created, err := time.Parse(time.RFC3339, r.str("createdAt"))
		require.NoError(t, err)
		expires, err := time.Parse(time.RFC3339, r.str("expiresAt"))
		require.NoError(t, err)
		require.True(t, created.Equal(seedClock), "business clock")
		require.Equal(t, 7*24*time.Hour, expires.Sub(created))
		names := []string{}
		for name := range r.h {
			if name != "Date" && name != "Content-Length" {
				names = append(names, name)
			}
		}
		sort.Strings(names)
		headerSets = append(headerSets, names)
		// RN-12: invitation.create, actor the owner; no membership.create at add time.
		audit := e.auditEntries(ava, "invitation", r.str("id"))
		require.Len(t, audit, 1)
		require.Equal(t, "invitation.create", audit[0]["action"])
		require.Equal(t, e.user("ava"), audit[0]["actorId"])
	}
	require.Equal(t, headerSets[0], headerSets[1])
	require.Equal(t, headerSets[0], headerSets[2])
	require.Len(t, e.expect(e.do("GET", e.nw("/members?limit=100"), nil, "auth", ava), 200).data(), members,
		"no membership is created at add time")
	require.Empty(t, e.auditEntries(ava, "membership", e.user("lucia")))

	// RN-15.3: a repeat while pending returns the same invitation, role unchanged, not audited.
	first := e.expect(e.invite(ava, "lucia@aforo.example", "staff"), 202)
	again := e.expect(e.invite(ava, "LUCIA@aforo.example", "member"), 202)
	require.Equal(t, first.str("id"), again.str("id"))
	require.Equal(t, "staff", again.str("role"))
	require.Len(t, e.auditEntries(ava, "invitation", first.str("id")), 1)

	// RN-15.4: shape validation and precedence are unchanged.
	e.expect(e.invite(ava, "not-an-email", "member"), 422, "validation-failed")
	e.expect(e.invite(ava, "x@aforo.example", "boss"), 422, "validation-failed")
	e.expect(e.do("POST", e.nw("/members"), "{", "auth", ava), 400, "malformed-request")
	e.expect(e.invite(e.token("noah"), "x@aforo.example", "member"), 403, "forbidden")
	e.expect(e.invite(e.token("lucia"), "x@aforo.example", "member"), 404, "not-found")
}

func TestInviteRateLimit(t *testing.T) {
	e := newEnv(t, true)
	ava := e.token("ava")
	for i := range 20 {
		var r resp
		if i == 5 {
			r = e.expect(e.invite(ava, "bad", "member"), 422, "validation-failed") // every outcome counts
		} else {
			r = e.expect(e.invite(ava, fmt.Sprintf("rl-%d@aforo.example", i), "member"), 202)
		}
		require.Equal(t, `"user";q=120;w=60, "invite";q=20;w=600`, r.h.Get("RateLimit-Policy"))
		require.Contains(t, r.h.Get("RateLimit"), fmt.Sprintf(`"invite";r=%d;t=`, 19-i))
	}
	r := e.expect(e.invite(ava, "rl-21@aforo.example", "member"), 429, "rate-limited")
	require.NotEmpty(t, r.h.Get("Retry-After"))
	// Other operations of the same user are not limited by invite.
	e.expect(e.do("GET", e.nw("/members"), nil, "auth", ava), 200)
	// Another user has its own window; the test-mode reset clears it.
	e.expect(e.do("POST", "/__test__/reset", nil), 204)
	e.expect(e.invite(ava, "after-reset@aforo.example", "member"), 202)
}

func TestOwnerInvitations(t *testing.T) {
	e := newEnv(t, true)
	ava, noah, lucia := e.token("ava"), e.token("noah"), e.token("lucia")
	a := e.expect(e.invite(ava, "a@aforo.example", "member"), 202).str("id")
	b := e.expect(e.invite(ava, "b@aforo.example", "staff"), 202).str("id")
	c := e.expect(e.invite(ava, "c@aforo.example", "member"), 202).str("id")
	list := e.nw("/invitations")

	r := e.expect(e.do("GET", list, nil, "auth", ava), 200)
	ids := []string{}
	for _, it := range r.data() {
		ids = append(ids, it["id"].(string))
	}
	require.Equal(t, []string{c, b, a}, ids, "newest first")
	page := e.expect(e.do("GET", list+"?limit=2", nil, "auth", ava), 200)
	require.Len(t, page.data(), 2)
	require.NotEmpty(t, page.str("nextCursor"))
	e.expect(e.do("GET", list+"?status=bogus", nil, "auth", ava), 400, "malformed-request")
	e.expect(e.do("GET", list, nil, "auth", noah), 403, "forbidden")
	e.expect(e.do("GET", list, nil, "auth", lucia), 404, "not-found")

	// Revoke: pending → 204 audited; repeat → 204, no second entry; status filter sees it.
	revoke := list + "/" + b
	e.expect(e.do("DELETE", revoke, nil, "auth", noah), 403, "forbidden")
	e.expect(e.do("DELETE", revoke, nil, "auth", ava), 204)
	e.expect(e.do("DELETE", revoke, nil, "auth", ava), 204)
	audit := e.auditEntries(ava, "invitation", b)
	require.Len(t, audit, 2)
	require.Equal(t, "invitation.revoke", audit[0]["action"])
	r = e.expect(e.do("GET", list+"?status=revoked", nil, "auth", ava), 200)
	require.Len(t, r.data(), 1)
	require.Equal(t, b, r.data()[0]["id"])
	// Unknown, malformed or another organization's invitation → 404.
	e.expect(e.do("DELETE", list+"/"+newKey(), nil, "auth", ava), 404, "not-found")
	e.expect(e.do("DELETE", list+"/not-a-uuid", nil, "auth", ava), 404, "not-found")
	foreign := e.expect(e.do("POST", nwBase+e.org("ateneo-andino")+"/members",
		map[string]any{"email": "z@aforo.example", "role": "member"}, "auth", lucia), 202).str("id")
	e.expect(e.do("DELETE", list+"/"+foreign, nil, "auth", ava), 404, "not-found")

	// Accepted → 409 invalid-transition.
	toAva := e.expect(e.do("POST", nwBase+e.org("ateneo-andino")+"/members",
		map[string]any{"email": "ava@aforo.example", "role": "staff"}, "auth", lucia), 202).str("id")
	e.expect(e.do("POST", "/api/v1/me/invitations/"+toAva+"/accept", nil, "auth", ava), 201)
	e.expect(e.do("DELETE", nwBase+e.org("ateneo-andino")+"/invitations/"+toAva, nil, "auth", lucia), 409, "invalid-transition")

	// Expired is derived on the wire; revoking it is a 204 with no audit; a new invite is new.
	later := seedClock.Add(7 * 24 * time.Hour)
	e.s.Clock = config.FixedClock{T: later}
	ava, err := e.s.Issuer.Issue(e.user("ava"), later) // the old token expired with the clock
	require.NoError(t, err)
	r = e.expect(e.do("GET", list+"?status=expired", nil, "auth", ava), 200)
	require.Len(t, r.data(), 2)
	e.expect(e.do("DELETE", list+"/"+a, nil, "auth", ava), 204)
	require.Len(t, e.auditEntries(ava, "invitation", a), 1)
	fresh := e.expect(e.invite(ava, "a@aforo.example", "member"), 202)
	require.NotEqual(t, a, fresh.str("id"))
	require.Equal(t, "pending", fresh.str("status"))
}

func TestAcceptInvitation(t *testing.T) {
	e := newEnv(t, true)
	ava, lucia, emma := e.token("ava"), e.token("lucia"), e.token("emma")
	inv := e.expect(e.invite(ava, "LUCIA@aforo.example", "staff"), 202).str("id")
	accept := "/api/v1/me/invitations/" + inv + "/accept"

	// The invitee lists it (case-insensitive email) with orgName; another user sees nothing.
	r := e.expect(e.do("GET", "/api/v1/me/invitations", nil, "auth", lucia), 200)
	require.Len(t, r.data(), 1)
	item := r.data()[0]
	require.Equal(t, inv, item["id"])
	require.Equal(t, []string{"createdAt", "email", "expiresAt", "id", "orgId", "orgName", "role", "status"}, keys(item))
	require.Equal(t, e.fx.Organizations[0].Name, item["orgName"])
	require.Empty(t, e.expect(e.do("GET", "/api/v1/me/invitations", nil, "auth", emma), 200).data())
	e.expect(e.do("POST", accept, nil, "auth", emma), 404, "not-found")
	e.expect(e.do("POST", "/api/v1/me/invitations/"+newKey()+"/accept", nil, "auth", lucia), 404, "not-found")

	r = e.expect(e.do("POST", accept, nil, "auth", lucia), 201)
	require.Equal(t, "staff", r.str("role"))
	require.Equal(t, e.user("lucia"), r.str("userId"))
	require.NotEmpty(t, r.h.Get("ETag"))
	require.Equal(t, e.nw("/members/"+e.user("lucia")), r.h.Get("Location"))
	e.expect(e.do("GET", e.nw("/members/"+e.user("lucia")), nil, "auth", ava), 200)
	e.expect(e.do("POST", accept, nil, "auth", lucia), 404, "not-found") // already accepted
	require.Empty(t, e.expect(e.do("GET", "/api/v1/me/invitations", nil, "auth", lucia), 200).data())
	r = e.expect(e.do("GET", e.nw("/invitations"), nil, "auth", ava), 200)
	require.Equal(t, "accepted", r.data()[0]["status"])
	audit := e.auditEntries(ava, "invitation", inv)
	require.Equal(t, "invitation.accept", audit[0]["action"])
	require.Equal(t, e.user("lucia"), audit[0]["actorId"])
	membership := e.auditEntries(ava, "membership", e.user("lucia"))
	require.Len(t, membership, 1)
	require.Equal(t, "membership.create", membership[0]["action"])
	require.Equal(t, e.user("lucia"), membership[0]["actorId"])

	// A member's invitation can be accepted only to learn 409 member-exists.
	member := e.expect(e.invite(ava, "emma@aforo.example", "staff"), 202).str("id")
	e.expect(e.do("POST", "/api/v1/me/invitations/"+member+"/accept", nil, "auth", emma), 409, "member-exists")

	// Revoked and expired invitations answer 404.
	revoked := e.expect(e.invite(ava, "liam-x@aforo.example", "member"), 202).str("id")
	e.expect(e.do("DELETE", e.nw("/invitations/"+revoked), nil, "auth", ava), 204)

	// A user who registers after the invitation was sent can accept it.
	email := "late-" + newKey()[:8] + "@aforo.example"
	late := e.expect(e.invite(ava, email, "member"), 202).str("id")
	reg := e.expect(e.do("POST", "/api/v1/auth/register", map[string]any{"email": email,
		"password": "correct horse battery", "displayName": "Late"}), 201)
	token := reg.str("accessToken")
	require.NotEmpty(t, token)
	e.expect(e.do("POST", "/api/v1/me/invitations/"+late+"/accept", nil, "auth", token), 201)

	stale := e.expect(e.invite(ava, "sofia-x@aforo.example", "member"), 202).str("id")
	e.s.Clock = config.FixedClock{T: seedClock.Add(7*24*time.Hour + time.Second)}
	other := e.expect(e.do("POST", "/api/v1/auth/register", map[string]any{"email": "sofia-x@aforo.example",
		"password": "correct horse battery", "displayName": "Sofia X"}), 201).str("accessToken")
	require.Empty(t, e.expect(e.do("GET", "/api/v1/me/invitations", nil, "auth", other), 200).data())
	e.expect(e.do("POST", "/api/v1/me/invitations/"+stale+"/accept", nil, "auth", other), 404, "not-found")
	revokedReg := e.expect(e.do("POST", "/api/v1/auth/register", map[string]any{"email": "liam-x@aforo.example",
		"password": "correct horse battery", "displayName": "Liam X"}), 201).str("accessToken")
	e.expect(e.do("POST", "/api/v1/me/invitations/"+revoked+"/accept", nil, "auth", revokedReg), 404, "not-found")
}

func TestResetClearsInvitations(t *testing.T) {
	e := newEnv(t, true)
	ava := e.token("ava")
	e.expect(e.invite(ava, "gone@aforo.example", "member"), 202)
	e.expect(e.do("POST", "/__test__/reset", nil), 204)
	require.Empty(t, e.expect(e.do("GET", e.nw("/invitations"), nil, "auth", ava), 200).data())
}

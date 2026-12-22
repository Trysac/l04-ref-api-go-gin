package api

import (
	"net/url"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"
)

// walk follows nextCursor from path with the given page size and returns the ids in order;
// between pages it runs between (to change the listing while it is being read).
func (e *env) walk(path, token string, size int, between func()) []string {
	e.t.Helper()
	var ids []string
	sep := "?"
	if u, _ := url.Parse(path); u.RawQuery != "" {
		sep = "&"
	}
	next := path + sep + "limit=" + strconv.Itoa(size)
	for range 1000 {
		r := e.expect(e.do("GET", next, nil, "auth", token), 200)
		for _, row := range r.data() {
			ids = append(ids, row["id"].(string))
		}
		require.LessOrEqual(e.t, len(r.data()), size)
		c, _ := r.body["nextCursor"].(string)
		if c == "" {
			return ids
		}
		if between != nil {
			between()
		}
		next = path + sep + "limit=" + strconv.Itoa(size) + "&cursor=" + url.QueryEscape(c)
	}
	e.t.Fatal("cursor never ended")
	return nil
}

// Keyset pages (ADR 0011): walking the audit with small pages gives exactly the full listing, and
// entries written while it is being read never repeat or shift a row into the next page (the
// offset pages could not: a new entry at the head pushes the last row of a page onto the next one).
func TestKeysetPagesAreStableUnderWrites(t *testing.T) {
	e := newEnv(t, true)
	ava := e.token("ava")
	ev := e.nw("/events/" + e.event("northwindOpen"))
	touch := func() {
		cur := e.expect(e.do("GET", ev, nil, "auth", ava), 200)
		e.expect(e.do("PATCH", ev, map[string]any{"title": "T" + newKey()[:6]}, "auth", ava, "If-Match", cur.h.Get("ETag")), 200)
	}
	for range 5 {
		touch()
	}
	full := e.walk(e.nw("/audit"), ava, 50, nil)
	require.Equal(t, full, e.walk(e.nw("/audit"), ava, 2, nil), "small pages give the same listing")

	during := e.walk(e.nw("/audit"), ava, 2, touch)
	seen := map[string]bool{}
	for _, id := range during {
		require.False(t, seen[id], "an entry was served twice")
		seen[id] = true
	}
	require.Equal(t, full, during, "rows written during the walk are newer than the cursor: not served")

	// an event's bookings, filtered and not, in creation order
	bookings := e.nw("/events/" + e.event("northwindOpen") + "/bookings")
	all := e.walk(bookings, ava, 50, nil)
	require.NotEmpty(t, all)
	require.Equal(t, all, e.walk(bookings, ava, 1, nil))
	confirmed := e.walk(bookings+"?status=confirmed", ava, 50, nil)
	require.Equal(t, confirmed, e.walk(bookings+"?status=confirmed", ava, 1, nil))

	// a cursor is bound to its listing and filters; an offset cursor of the old format is refused
	first := e.expect(e.do("GET", bookings+"?limit=1", nil, "auth", ava), 200)
	c := url.QueryEscape(first.body["nextCursor"].(string))
	e.expect(e.do("GET", bookings+"?status=confirmed&limit=1&cursor="+c, nil, "auth", ava), 400, "invalid-cursor")
	e.expect(e.do("GET", e.nw("/audit?limit=1&cursor="+c), nil, "auth", ava), 400, "invalid-cursor")
	old := url.QueryEscape(e.s.signer.Sign([]byte(`{"s":"audit:` + e.org("northwind") + `?","o":1}`)))
	e.expect(e.do("GET", e.nw("/audit?limit=1&cursor="+old), nil, "auth", ava), 400, "invalid-cursor")
}

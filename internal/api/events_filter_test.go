package api

import (
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// The events list filters (spec §3.3 listing of events): from is inclusive, to exclusive, venueId
// exact, q a case-insensitive substring of the title, and they combine. Expected results are
// computed from the unfiltered list, so the test holds for any seed.
func TestEventListFilters(t *testing.T) {
	e := newEnv(t, true)
	ava := e.token("ava")
	all := e.expect(e.do("GET", e.nw("/events?limit=100"), nil, "auth", ava), 200).data()
	require.GreaterOrEqual(t, len(all), 3)
	ids := func(path string) []string {
		var out []string
		for _, ev := range e.expect(e.do("GET", e.nw(path), nil, "auth", ava), 200).data() {
			out = append(out, ev["id"].(string))
		}
		return out
	}
	where := func(keep func(map[string]any) bool) []string {
		var out []string
		for _, ev := range all {
			if keep(ev) {
				out = append(out, ev["id"].(string))
			}
		}
		return out
	}
	start := func(ev map[string]any) time.Time {
		ts, err := time.Parse(time.RFC3339, ev["start"].(string))
		require.NoError(t, err)
		return ts
	}

	pivot := all[len(all)/2]
	at := pivot["start"].(string)
	require.Equal(t, where(func(ev map[string]any) bool { return start(ev).Before(start(pivot)) }),
		ids("/events?limit=100&to="+url.QueryEscape(at)), "to is exclusive")
	require.Equal(t, where(func(ev map[string]any) bool { return !start(ev).Before(start(pivot)) }),
		ids("/events?limit=100&from="+url.QueryEscape(at)), "from is inclusive")

	venue := pivot["venueId"].(string)
	require.Equal(t, where(func(ev map[string]any) bool { return ev["venueId"] == venue }),
		ids("/events?limit=100&venueId="+venue))
	require.Empty(t, ids("/events?limit=100&venueId="+newKey()))

	title := pivot["title"].(string)
	needle := strings.ToUpper(title[1 : len(title)-1])
	require.Contains(t, ids("/events?limit=100&q="+url.QueryEscape(needle)), pivot["id"])
	require.Equal(t, where(func(ev map[string]any) bool {
		return strings.Contains(strings.ToLower(ev["title"].(string)), strings.ToLower(needle))
	}), ids("/events?limit=100&q="+url.QueryEscape(needle)))

	require.Equal(t, where(func(ev map[string]any) bool { return ev["venueId"] == venue && !start(ev).Before(start(pivot)) }),
		ids("/events?limit=100&venueId="+venue+"&from="+url.QueryEscape(at)), "filters combine")

	e.expect(e.do("GET", e.nw("/events?q="), nil, "auth", ava), 400, "malformed-request")
	e.expect(e.do("GET", e.nw("/events?q="+strings.Repeat("x", 101)), nil, "auth", ava), 400, "malformed-request")
	e.expect(e.do("GET", e.nw("/events?venueId=nope"), nil, "auth", ava), 400, "malformed-request")
}

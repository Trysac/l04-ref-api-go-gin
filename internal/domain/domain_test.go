package domain

import (
	"math/rand/v2"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

var t0 = time.Date(2027, 3, 1, 12, 0, 0, 0, time.UTC)

func TestDecideRN03(t *testing.T) {
	require.Equal(t, Confirmed, Decide(10, false, 8, 0, 2))
	require.Equal(t, "", Decide(10, false, 9, 0, 2))
	require.Equal(t, Waitlisted, Decide(10, true, 9, 3, 2)) // waitlist cap ceil(10/2) = 5
	require.Equal(t, "", Decide(10, true, 9, 4, 2))
	require.Equal(t, int64(3), WaitlistCapacity(5, true))
	require.Equal(t, int64(0), WaitlistCapacity(5, false))
}

// Property (RN-04 invariants): any sequence of decisions keeps both counters within bounds.
func TestDecideNeverOverbooks(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	for range 2000 {
		capacity := int64(r.IntN(60) + 1)
		wl := r.IntN(2) == 0
		var taken, waiting int64
		for range 200 {
			seats := int64(r.IntN(6) + 1)
			switch Decide(capacity, wl, taken, waiting, seats) {
			case Confirmed:
				taken += seats
			case Waitlisted:
				waiting += seats
			}
			require.LessOrEqual(t, taken, capacity)
			require.LessOrEqual(t, waiting, WaitlistCapacity(capacity, wl))
		}
	}
}

func TestSelectPromotionsRN06(t *testing.T) {
	wl := []Candidate{{"a", 3}, {"b", 1}, {"c", 2}, {"d", 1}}
	require.Equal(t, []string{"b", "d"}, SelectPromotions(2, wl)) // a does not fit, skipped
	require.Equal(t, []string{"a", "b", "c", "d"}, SelectPromotions(7, wl))
	require.Nil(t, SelectPromotions(0, wl))
}

func TestWindowsAndStatus(t *testing.T) {
	start := t0.Add(3 * time.Hour)
	require.True(t, MemberCancellationOpen(t0, start, 120))
	require.False(t, MemberCancellationOpen(t0, start, 180)) // now == start − window → closed
	require.True(t, CheckInOpen(start.Add(-30*time.Minute), start, start.Add(time.Hour)))
	require.False(t, CheckInOpen(start.Add(-31*time.Minute), start, start.Add(time.Hour)))
	require.True(t, CheckInOpen(start.Add(time.Hour), start, start.Add(time.Hour)))
	require.Equal(t, Finished, WireStatus(Published, t0, t0))
	require.Equal(t, Published, WireStatus(Published, t0.Add(time.Second), t0))
	require.Equal(t, "cancelled", WireStatus("cancelled", t0.Add(-time.Hour), t0))
	require.True(t, Bookable(Published, t0.Add(time.Second), t0))
	require.False(t, Bookable(Published, t0, t0))
	require.False(t, Bookable(Draft, t0.Add(time.Hour), t0))
	require.True(t, ActiveForUniqueness(CheckedIn)) // issue #2
	require.False(t, ActiveForUniqueness(Cancelled))
	require.True(t, CancelledWithEvent(Waitlisted))
	require.False(t, CancelledWithEvent(CheckedIn)) // RN-10 keeps checked_in
}

func TestTimestamps(t *testing.T) {
	require.Equal(t, "2027-03-01T12:00:00Z", FormatWire(t0))
	require.Equal(t, "2027-03-01T12:00:00.250Z", FormatWire(t0.Add(250*time.Millisecond)))
	require.Equal(t, "2027-03-01T12:00:00.000000Z", FormatStore(t0))
	require.Equal(t, t0, ParseStore(FormatStore(t0)))
	require.True(t, ParseStore("garbage").IsZero())
	for in, ok := range map[string]bool{
		"2027-03-01T12:00:00Z": true, "2027-03-01t12:00:00.5z": true, "2027-03-01T07:00:00-05:00": true,
		"2027-03-01": false, "2027-03-01T12:00:00": false, "2027-13-01T12:00:00Z": false,
		"2027-03-01T12:00:00.Z": false, "2027-03-01T12:00:00+0500": false,
	} {
		_, got := ParseWire(in)
		require.Equal(t, ok, got, in)
	}
	got, _ := ParseWire("2027-03-01T07:00:00-05:00")
	require.Equal(t, t0, got)
}

func TestDiffAndPatches(t *testing.T) {
	old := map[string]any{"a": 1, "b": "x", "gone": true, "n": map[string]any{"k": 1}}
	cur := map[string]any{"a": 2, "b": "x", "new/key": "~", "n": map[string]any{"k": 2}}
	require.Equal(t, []map[string]any{
		{"op": "remove", "path": "/gone"},
		{"op": "replace", "path": "/a", "value": 2},
		{"op": "replace", "path": "/n/k", "value": 2},
		{"op": "add", "path": "/new~1key", "value": "~"},
	}, Diff(old, cur, ""))
	require.Nil(t, Diff(old, old, ""))
	require.Equal(t, "add", CreationPatch(cur)[0]["op"])
	require.Equal(t, "remove", RemovalPatch()[0]["op"])
}

func TestCSVInjectionAndQuoting(t *testing.T) {
	out := RenderCSV([][]string{
		{"b1", `=HYPERLINK("http://evil.example")`, "e@x", "1", "confirmed", "t", ""},
		{"b2", "+1", "-2", "@3", "\tx", "\ry", "a,b"},
	})
	lines := strings.Split(out, "\r\n")
	require.Equal(t, CSVHeader, lines[0])
	require.Equal(t, `b1,"'=HYPERLINK(""http://evil.example"")",e@x,1,confirmed,t,`, lines[1])
	require.Equal(t, "b2,'+1,'-2,'@3,'\tx,\"'\ry\",\"a,b\"", lines[2])
	require.Equal(t, "", lines[3])
}

func TestICal(t *testing.T) {
	desc := "Line one\nline; two, three \\ end"
	cal := RenderCalendar("Org, Inc.", []FeedEvent{
		{ID: "e1", Title: strings.Repeat("Título largo ", 10), Description: &desc, Start: t0, End: t0.Add(time.Hour),
			Timezone: "America/Toronto", VenueName: "Hall", UpdatedAt: t0},
		{ID: "e2", Title: "Lima", Start: t0, End: t0.Add(time.Hour), Timezone: "America/Lima", VenueName: "Sala", UpdatedAt: t0},
	}, t0)
	require.Contains(t, cal, "X-WR-CALNAME:Org\\, Inc.\r\n")
	require.Contains(t, cal, "UID:e1@aforo\r\n")
	require.Contains(t, cal, "DTSTART;TZID=America/Toronto:20270301T070000\r\n")
	require.Contains(t, cal, "DTSTART;TZID=America/Lima:20270301T070000\r\n")
	require.Contains(t, cal, "TZOFFSETTO:-0500")
	require.Contains(t, cal, `DESCRIPTION:Line one\nline\; two\, three \\ end`)
	for _, line := range strings.Split(cal, "\r\n") {
		require.LessOrEqual(t, len(line), 75, line)
	}
	require.True(t, strings.HasSuffix(cal, "END:VCALENDAR\r\n"))
	require.Equal(t, "+0530", formatOffset(5*3600+30*60))
}

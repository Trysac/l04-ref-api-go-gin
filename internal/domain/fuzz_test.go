package domain

import "testing"

// FuzzParseWire: the RFC 3339 parser never panics, and what it accepts round-trips.
func FuzzParseWire(f *testing.F) {
	for _, s := range []string{"2027-03-01T12:00:00Z", "2027-03-01T12:00:00.123-05:00", "2027-02-30T00:00:00Z", "x"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		parsed, ok := ParseWire(s)
		if !ok {
			return
		}
		// What we accept, we can write back and read again at millisecond precision.
		again, ok := ParseWire(FormatWire(parsed))
		if !ok || !again.Equal(parsed.Truncate(1e6)) {
			t.Fatalf("round trip failed for %q: %v vs %v", s, parsed, again)
		}
	})
}

package domain

import (
	"strings"
	"time"
)

// FeedEvent is one VEVENT of the organization feed (RN-13).
type FeedEvent struct {
	ID          string
	Title       string
	Description *string
	Start, End  time.Time
	VenueName   string
	UpdatedAt   time.Time
}

// EscapeText is RFC 5545 §3.3.11 TEXT escaping.
func EscapeText(v string) string {
	r := strings.NewReplacer(`\`, `\\`, ";", `\;`, ",", `\,`, "\r\n", `\n`, "\n", `\n`, "\r", `\n`)
	return r.Replace(v)
}

// Fold folds a content line at 75 octets (RFC 5545 §3.1), never splitting a UTF-8 sequence.
func Fold(line string) []string {
	var out []string
	var cur strings.Builder
	size := 0
	for _, ch := range line {
		w := len(string(ch))
		if size+w > 75 {
			out = append(out, cur.String())
			cur.Reset()
			cur.WriteByte(' ')
			size = 1
		}
		cur.WriteRune(ch)
		size += w
	}
	return append(out, cur.String())
}

// RenderCalendar renders the VCALENDAR, one VEVENT per event. DTSTART and DTEND are UTC with
// no TZID and no VTIMEZONE (spec 1.1, #15): clients show them in the reader's local time and
// they stay right across daylight-saving changes.
func RenderCalendar(orgName string, events []FeedEvent, now time.Time) string {
	utc := func(t time.Time) string { return t.UTC().Format("20060102T150405Z") }
	lines := []string{
		"BEGIN:VCALENDAR", "VERSION:2.0", "PRODID:-//Aforo//L04 Go Gin 1.0//EN",
		"CALSCALE:GREGORIAN", "X-WR-CALNAME:" + EscapeText(orgName),
	}
	for _, e := range events {
		lines = append(lines,
			"BEGIN:VEVENT",
			"UID:"+e.ID+"@aforo",
			"DTSTAMP:"+utc(now),
			"DTSTART:"+utc(e.Start),
			"DTEND:"+utc(e.End),
			"SUMMARY:"+EscapeText(e.Title),
			"LOCATION:"+EscapeText(e.VenueName),
			"LAST-MODIFIED:"+utc(e.UpdatedAt),
		)
		if e.Description != nil && *e.Description != "" {
			lines = append(lines, "DESCRIPTION:"+EscapeText(*e.Description))
		}
		lines = append(lines, "END:VEVENT")
	}
	lines = append(lines, "END:VCALENDAR")
	var b strings.Builder
	for _, l := range lines {
		for _, f := range Fold(l) {
			b.WriteString(f + "\r\n")
		}
	}
	return b.String()
}

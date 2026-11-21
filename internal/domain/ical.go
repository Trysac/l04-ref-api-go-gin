package domain

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

// FeedEvent is one VEVENT of the organization feed (RN-13).
type FeedEvent struct {
	ID          string
	Title       string
	Description *string
	Start, End  time.Time
	Timezone    string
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

// vtimezones are the RFC 5545 bodies of the DST zones used by the seed (RRULE form).
var vtimezones = map[string][]string{
	"America/Toronto": {
		"BEGIN:DAYLIGHT", "TZOFFSETFROM:-0500", "TZOFFSETTO:-0400", "TZNAME:EDT",
		"DTSTART:19700308T020000", "RRULE:FREQ=YEARLY;BYMONTH=3;BYDAY=2SU", "END:DAYLIGHT",
		"BEGIN:STANDARD", "TZOFFSETFROM:-0400", "TZOFFSETTO:-0500", "TZNAME:EST",
		"DTSTART:19701101T020000", "RRULE:FREQ=YEARLY;BYMONTH=11;BYDAY=1SU", "END:STANDARD",
	},
	"Europe/Madrid": {
		"BEGIN:DAYLIGHT", "TZOFFSETFROM:+0100", "TZOFFSETTO:+0200", "TZNAME:CEST",
		"DTSTART:19700329T020000", "RRULE:FREQ=YEARLY;BYMONTH=3;BYDAY=-1SU", "END:DAYLIGHT",
		"BEGIN:STANDARD", "TZOFFSETFROM:+0200", "TZOFFSETTO:+0100", "TZNAME:CET",
		"DTSTART:19701025T030000", "RRULE:FREQ=YEARLY;BYMONTH=10;BYDAY=-1SU", "END:STANDARD",
	},
}

func formatOffset(seconds int) string {
	sign := '+'
	if seconds < 0 {
		sign, seconds = '-', -seconds
	}
	return fmt.Sprintf("%c%02d%02d", sign, seconds/3600, seconds/60%60)
}

func vtimezone(zone string, sample time.Time) []string {
	lines := []string{"BEGIN:VTIMEZONE", "TZID:" + zone}
	if body, ok := vtimezones[zone]; ok {
		lines = append(lines, body...)
	} else {
		offset := 0
		if loc, err := time.LoadLocation(zone); err == nil {
			_, offset = sample.In(loc).Zone()
		}
		o := formatOffset(offset)
		lines = append(lines, "BEGIN:STANDARD", "TZOFFSETFROM:"+o, "TZOFFSETTO:"+o,
			"DTSTART:19700101T000000", "END:STANDARD")
	}
	return append(lines, "END:VTIMEZONE")
}

func local(zone string, t time.Time) string {
	loc, err := time.LoadLocation(zone)
	if err != nil {
		loc = time.UTC
	}
	return t.In(loc).Format("20060102T150405")
}

// RenderCalendar renders the VCALENDAR (one VTIMEZONE per TZID, one VEVENT per event).
func RenderCalendar(orgName string, events []FeedEvent, now time.Time) string {
	utc := func(t time.Time) string { return t.UTC().Format("20060102T150405Z") }
	lines := []string{
		"BEGIN:VCALENDAR", "VERSION:2.0", "PRODID:-//Aforo//L04 Go Gin 1.0//EN",
		"CALSCALE:GREGORIAN", "X-WR-CALNAME:" + EscapeText(orgName),
	}
	samples := map[string]time.Time{}
	for _, e := range events {
		if _, ok := samples[e.Timezone]; !ok {
			samples[e.Timezone] = e.Start
		}
	}
	zones := make([]string, 0, len(samples))
	for z := range samples {
		zones = append(zones, z)
	}
	sort.Strings(zones)
	for _, z := range zones {
		lines = append(lines, vtimezone(z, samples[z])...)
	}
	for _, e := range events {
		lines = append(lines,
			"BEGIN:VEVENT",
			"UID:"+e.ID+"@aforo",
			"DTSTAMP:"+utc(now),
			"DTSTART;TZID="+e.Timezone+":"+local(e.Timezone, e.Start),
			"DTEND;TZID="+e.Timezone+":"+local(e.Timezone, e.End),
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

package domain

import (
	"reflect"
	"sort"
	"strings"
	"time"
)

// ---------------------------------------------------------------- timestamps (spec §3.8)

// StoreLayout is the fixed-width UTC text used in the database (lexical order = time order).
const StoreLayout = "2006-01-02T15:04:05.000000Z"

// FormatStore renders a time for the database.
func FormatStore(t time.Time) string { return t.UTC().Format(StoreLayout) }

// ParseStore reads a database timestamp (also accepts any RFC 3339 value).
func ParseStore(s string) time.Time {
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return time.Time{}
	}
	return t.UTC()
}

// FormatWire renders UTC RFC 3339 with Z; milliseconds only when present (like the oracle).
func FormatWire(t time.Time) string {
	t = t.UTC()
	if t.Nanosecond()/int(time.Microsecond) != 0 {
		return t.Format("2006-01-02T15:04:05.000Z")
	}
	return t.Format("2006-01-02T15:04:05Z")
}

// ParseWire parses an RFC 3339 date-time with an offset (contract `format: date-time`).
func ParseWire(s string) (time.Time, bool) {
	if !rfc3339Shape(s) {
		return time.Time{}, false
	}
	t, err := time.Parse(time.RFC3339Nano, strings.ToUpper(s))
	if err != nil {
		return time.Time{}, false
	}
	// An offset can move year 0000 or 9999 out of the four-digit range in UTC, which the wire
	// format cannot write back (found by FuzzParseWire; Python datetime rejects it too).
	if u := t.UTC(); u.Year() < 1 || u.Year() > 9999 {
		return time.Time{}, false
	}
	return t.UTC(), true
}

// rfc3339Shape mirrors the oracle's regex: date T time [.frac] (Z | ±hh:mm).
func rfc3339Shape(s string) bool {
	if len(s) < 20 {
		return false
	}
	digits := func(part string) bool {
		for _, r := range part {
			if r < '0' || r > '9' {
				return false
			}
		}
		return part != ""
	}
	if !digits(s[0:4]) || s[4] != '-' || !digits(s[5:7]) || s[7] != '-' || !digits(s[8:10]) ||
		(s[10] != 'T' && s[10] != 't') || !digits(s[11:13]) || s[13] != ':' || !digits(s[14:16]) ||
		s[16] != ':' || !digits(s[17:19]) {
		return false
	}
	rest := s[19:]
	if strings.HasPrefix(rest, ".") {
		i := 1
		for i < len(rest) && rest[i] >= '0' && rest[i] <= '9' {
			i++
		}
		if i == 1 {
			return false
		}
		rest = rest[i:]
	}
	if rest == "Z" || rest == "z" {
		return true
	}
	return len(rest) == 6 && (rest[0] == '+' || rest[0] == '-') && digits(rest[1:3]) && rest[3] == ':' && digits(rest[4:6])
}

// ---------------------------------------------------------------- JSON Patch (RN-12)

// PatchOp is one RFC 6902 operation.
type PatchOp struct {
	Op    string `json:"op"`
	Path  string `json:"path"`
	Value any    `json:"value,omitempty"`
}

// CreationPatch is the patch of a creation: add the whole document at the root.
func CreationPatch(doc map[string]any) []map[string]any {
	return []map[string]any{{"op": "add", "path": "", "value": doc}}
}

// RemovalPatch is the patch of a deletion.
func RemovalPatch() []map[string]any { return []map[string]any{{"op": "remove", "path": ""}} }

func escapeToken(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "~", "~0"), "/", "~1")
}

// Diff is the minimal patch turning old into new: objects recursively, anything else replaced.
// Keys are visited in sorted order so audit entries are deterministic.
func Diff(old, new any, path string) []map[string]any {
	om, okOld := old.(map[string]any)
	nm, okNew := new.(map[string]any)
	if okOld && okNew {
		var ops []map[string]any
		for _, k := range sortedKeys(om) {
			if _, ok := nm[k]; !ok {
				ops = append(ops, map[string]any{"op": "remove", "path": path + "/" + escapeToken(k)})
			}
		}
		for _, k := range sortedKeys(nm) {
			child := path + "/" + escapeToken(k)
			if ov, ok := om[k]; !ok {
				ops = append(ops, map[string]any{"op": "add", "path": child, "value": nm[k]})
			} else {
				ops = append(ops, Diff(ov, nm[k], child)...)
			}
		}
		return ops
	}
	if reflect.DeepEqual(old, new) {
		return nil
	}
	return []map[string]any{{"op": "replace", "path": path, "value": new}}
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// ---------------------------------------------------------------- CSV (RN-13)

// CSVHeader is the attendee export header.
const CSVHeader = "bookingId,displayName,email,seats,status,createdAt,checkedInAt"

// EscapeCell prefixes ' to a cell starting with = + - @ TAB or CR (CSV injection).
func EscapeCell(v string) string {
	if v != "" && strings.ContainsRune("=+-@\t\r", rune(v[0])) {
		return "'" + v
	}
	return v
}

// QuoteCell applies RFC 4180 quoting.
func QuoteCell(v string) string {
	if strings.ContainsAny(v, ",\"\r\n") {
		return `"` + strings.ReplaceAll(v, `"`, `""`) + `"`
	}
	return v
}

// RenderCSV renders the header and rows with CRLF line endings, each cell escaped then quoted.
func RenderCSV(rows [][]string) string {
	var b strings.Builder
	b.WriteString(CSVHeader + "\r\n")
	for _, row := range rows {
		for i, cell := range row {
			if i > 0 {
				b.WriteByte(',')
			}
			b.WriteString(QuoteCell(EscapeCell(cell)))
		}
		b.WriteString("\r\n")
	}
	return b.String()
}

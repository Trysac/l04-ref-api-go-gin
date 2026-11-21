package api

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

// Canonical JSON for RN-05: key order and number spelling never change the hash.
func TestCanonicalBody(t *testing.T) {
	a := map[string]any{"seats": json.Number("2"), "nested": []any{map[string]any{"b": 1.5, "a": json.Number("1")}}}
	b := map[string]any{"nested": []any{map[string]any{"a": json.Number("1.0"), "b": json.Number("1.5")}}, "seats": json.Number("2")}
	require.Equal(t, `{"nested":[{"a":1,"b":1.5}],"seats":2}`, canonical(a))
	require.Equal(t, canonical(a), canonical(b))
}

func TestObjAccessors(t *testing.T) {
	o := obj{"n": json.Number("3"), "f": json.Number("2.0"), "x": 4.0, "s": "v", "b": true, "l": []any{"a", 1, "b"}}
	require.Equal(t, int64(3), o.int("n", 0))
	require.Equal(t, int64(2), o.int("f", 0))
	require.Equal(t, int64(4), o.int("x", 0))
	require.Equal(t, int64(9), o.int("missing", 9))
	require.Equal(t, "v", o.str("s"))
	require.Nil(t, o.nstr("missing"))
	require.True(t, o.boolean("b", false))
	require.Equal(t, []string{"a", "b"}, o.strings("l"))
	require.Equal(t, "not-found", errNotFound().Error())
}

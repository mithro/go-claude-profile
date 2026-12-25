package layers

import (
	"encoding/json"
	"strings"
	"testing"
)

// Numbers are the same by value, within reason: a very long one, or one
// too large or too small to hold, is the same only as written.
func TestEqualNumbers(t *testing.T) {
	n := func(s string) any { return json.Number(s) }
	long := strings.Repeat("9", 5<<20)
	for _, tc := range []struct {
		a, b string
		want bool
	}{
		{"1", "1.0", true}, {"100", "1e2", true}, {"-0", "0", true}, {"0.0", "0e5", true}, {"1.50", "1.5", true},
		{"1", "2", false}, {"0", "1e-999999999", false},
		{"1e999999999", "2e999999999", false}, {"1e999999999", "1e999999999", true},
		{"1e-999999999", "2e-999999999", false},
		{long, long, true}, {long, long + "0", false},
	} {
		if got := Equal(n(tc.a), n(tc.b)); got != tc.want {
			t.Errorf("Equal(%.20s, %.20s) = %v, want %v", tc.a, tc.b, got, tc.want)
		}
	}
	if Equal(n("1"), "1") || !Equal(map[string]any{"a": []any{n("1.0")}}, map[string]any{"a": []any{n("1")}}) {
		t.Errorf("Equal across kinds, or inside a list")
	}
}

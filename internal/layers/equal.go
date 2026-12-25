package layers

import (
	"encoding/json"
	"math/big"
	"reflect"
	"strings"
)

// Equal compares two decoded JSON values. Numbers are compared by value:
// Claude Code rewrites 1.0 as 1, and that is no difference.
func Equal(a, b any) bool {
	switch a := a.(type) {
	case map[string]any:
		b, ok := b.(map[string]any)
		if !ok || len(a) != len(b) {
			return false
		}
		for k, v := range a {
			if w, ok := b[k]; !ok || !Equal(v, w) {
				return false
			}
		}
		return true
	case []any:
		b, ok := b.([]any)
		if !ok || len(a) != len(b) {
			return false
		}
		for i := range a {
			if !Equal(a[i], b[i]) {
				return false
			}
		}
		return true
	case json.Number:
		b, ok := b.(json.Number)
		if !ok {
			return false
		}
		if a == b {
			return true
		}
		// Only numbers of an ordinary size are worked out: a very long
		// one is slow to read, and a very large or small one is no
		// longer told from another. Those are the same only as written.
		if len(a) > 64 || len(b) > 64 {
			return false
		}
		x, ok1 := new(big.Float).SetPrec(512).SetString(a.String())
		y, ok2 := new(big.Float).SetPrec(512).SetString(b.String())
		if !ok1 || !ok2 || x.IsInf() || y.IsInf() {
			return false
		}
		if x.Sign() == 0 || y.Sign() == 0 {
			// Zero, or too small to hold: equal only if both are written
			// as zero.
			return isZero(a.String()) && isZero(b.String())
		}
		return x.Cmp(y) == 0
	}
	return reflect.DeepEqual(a, b)
}

// isZero reports whether a JSON number is written as zero: no digit of
// its mantissa is other than 0.
func isZero(n string) bool {
	mantissa, _, _ := strings.Cut(strings.ToLower(n), "e")
	return !strings.ContainsAny(mantissa, "123456789")
}

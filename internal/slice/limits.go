package slice

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
)

// Props are the limits a running session's scope can be given live, in the
// order they are shown: systemd's names. CPUWeight is not one: it is a
// share, not a limit.
var Props = []string{"MemoryHigh", "MemoryMax", "MemorySwapMax", "CPUQuota", "TasksMax"}

// Infinity is no limit.
const Infinity = "infinity"

var (
	sizeRe    = regexp.MustCompile(`^([0-9]+(?:\.[0-9]+)?)([KMGTkmgt]?)$`)
	percentRe = regexp.MustCompile(`^[0-9]+%$`)
	countRe   = regexp.MustCompile(`^[0-9]+$`)
)

// ParseLimit checks value as typed for the property prop and gives it as
// systemctl set-property is to have it: a size with K, M, G or T (the unit
// upper case: 2g is 2G), a whole percentage for CPUQuota, a whole number
// for TasksMax, or infinity (max is read as infinity). Nothing with a space
// in it is read: 2 G and 150 % are refused, with the forms expected named.
func ParseLimit(prop, value string) (string, error) {
	kind, ok := propKind(prop)
	if !ok {
		return "", fmt.Errorf("unknown limit %q: one of %s", prop, strings.Join(Props, ", "))
	}
	if strings.EqualFold(value, "max") || strings.EqualFold(value, Infinity) {
		return Infinity, nil
	}
	switch kind {
	case 's':
		if m := sizeRe.FindStringSubmatch(value); m != nil {
			return m[1] + strings.ToUpper(m[2]), nil
		}
		return "", fmt.Errorf("%s: %q is not a size: give a number with K, M, G or T (512M, 2G), or infinity", prop, value)
	case '%':
		if percentRe.MatchString(value) {
			return value, nil
		}
		return "", fmt.Errorf("%s: %q is not a percentage: give a whole number with %% (150%% is one and a half CPUs), or infinity", prop, value)
	default:
		if countRe.MatchString(value) {
			return value, nil
		}
		return "", fmt.Errorf("%s: %q is not a number: give a whole number of tasks (4096), or infinity", prop, value)
	}
}

// propKind is how prop's values are written: 's' a size, '%' a percentage,
// 'n' a count.
func propKind(prop string) (byte, bool) {
	switch prop {
	case "MemoryHigh", "MemoryMax", "MemorySwapMax":
		return 's', true
	case "CPUQuota":
		return '%', true
	case "TasksMax":
		return 'n', true
	}
	return 0, false
}

// amount is a value ParseLimit gave, as a number to compare: bytes, a
// percentage or a count; +Inf for infinity; ok false for anything else.
func amount(prop, value string) (float64, bool) {
	v, err := ParseLimit(prop, value)
	if err != nil {
		return 0, false
	}
	if v == Infinity {
		return math.Inf(1), true
	}
	if m := sizeRe.FindStringSubmatch(v); m != nil {
		n, err := strconv.ParseFloat(m[1], 64)
		if err != nil {
			return 0, false
		}
		exp := 0
		if m[2] != "" {
			exp = strings.Index("KMGT", m[2]) + 1
		}
		return n * float64(int64(1)<<(10*exp)), true
	}
	n, err := strconv.ParseFloat(strings.TrimSuffix(v, "%"), 64)
	return n, err == nil
}

// Above reports whether value is above the slice's own value for prop:
// the slice's limit holds for everything in it, so the session's is then
// of no effect beyond it. False when either cannot be read.
func Above(prop, value, slice string) bool {
	v, ok1 := amount(prop, value)
	s, ok2 := amount(prop, slice)
	return ok1 && ok2 && v > s
}

// FormatBytes is a size limit as ParseLimit writes it: in the largest unit
// that holds it whole; infinity for nil.
func FormatBytes(n *int64) string {
	if n == nil {
		return Infinity
	}
	v := *n
	for i := 4; i > 0; i-- {
		unit := int64(1) << (10 * i)
		if v != 0 && v%unit == 0 {
			return strconv.FormatInt(v/unit, 10) + string(" KMGT"[i])
		}
	}
	return strconv.FormatInt(v, 10)
}

// FormatCount is a count limit; infinity for nil.
func FormatCount(n *int64) string {
	if n == nil {
		return Infinity
	}
	return strconv.FormatInt(*n, 10)
}

// FormatPercent is CPUQuota as ParseLimit writes it; infinity for nil.
func FormatPercent(p *float64) string {
	if p == nil {
		return Infinity
	}
	return strconv.FormatFloat(math.Round(*p), 'f', -1, 64) + "%"
}

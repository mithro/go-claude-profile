package slice

import (
	"strings"
	"testing"
)

// TestParseLimit: ParseLimit reads a value's form; ParseLiveLimit, for a
// value set on a running session's scope, also needs a size's unit (a bare
// 5 is 5 bytes: MemoryMax=5 would stop Claude at once) and the floor.
func TestParseLimit(t *testing.T) {
	for _, c := range []struct {
		live           bool // ParseLiveLimit, else ParseLimit
		prop, in, want string
		refused        string // in the error, when refused
	}{
		// Review Focus 4.
		{false, "MemoryMax", "2g", "2G", ""},
		{false, "MemoryMax", "2 G", "", "K, M, G or T"},
		{false, "CPUQuota", "150%", "150%", ""},
		{false, "CPUQuota", "150 %", "", "whole number with %"},
		{false, "MemoryHigh", "max", "infinity", ""},
		{false, "CPUQuota", "max", "infinity", ""},
		{false, "TasksMax", "MAX", "infinity", ""},
		{false, "MemorySwapMax", "infinity", "infinity", ""},
		{false, "MemoryHigh", "512m", "512M", ""},
		{false, "MemoryHigh", "1.5G", "1.5G", ""},
		{false, "MemoryHigh", "1t", "1T", ""},
		{false, "MemoryHigh", "4096", "4096", ""},
		{false, "MemoryHigh", "2GB", "", "not a size"},
		{false, "MemoryHigh", "", "", "not a size"},
		{false, "MemoryHigh", "-1G", "", "not a size"},
		{false, "CPUQuota", "150", "", "not a percentage"},
		{false, "CPUQuota", "1.5%", "", "not a percentage"},
		{false, "TasksMax", "4096", "4096", ""},
		{false, "TasksMax", "4k", "", "whole number of tasks"},
		{false, "TasksMax", "50%", "", "not a number"},
		{false, "CPUWeight", "100", "", "unknown limit"},
		// Ruling 15: live values.
		{true, "MemoryMax", "5", "", "has no unit"},
		{true, "MemoryMax", "4096", "", "at least 64M"},
		{true, "MemoryHigh", "4096", "", "K, M, G or T"},
		{true, "MemorySwapMax", "512", "", "0 for no swap"},
		{true, "MemorySwapMax", "0", "0", ""},
		{true, "MemorySwapMax", "0M", "0M", ""},
		{true, "MemorySwapMax", "1k", "1K", ""},
		{true, "MemoryMax", "63M", "", "below 64M"},
		{true, "MemoryMax", "64m", "64M", ""},
		{true, "MemoryHigh", "0.05G", "", "below 64M"},
		{true, "MemoryHigh", "1.5G", "1.5G", ""},
		{true, "MemoryMax", "max", "infinity", ""},
		{true, "TasksMax", "15", "", "at least 16"},
		{true, "TasksMax", "16", "16", ""},
		{true, "CPUQuota", "0%", "", "at least 1%"},
		{true, "CPUQuota", "1%", "1%", ""},
		{true, "CPUQuota", "150", "", "not a percentage"},
		{true, "MemoryMax", "2 G", "", "K, M, G or T"},
		{true, "CPUWeight", "100", "", "unknown limit"},
	} {
		parse := ParseLimit
		if c.live {
			parse = ParseLiveLimit
		}
		got, err := parse(c.prop, c.in)
		switch {
		case c.refused == "" && (err != nil || got != c.want):
			t.Errorf("live %v, %s=%q: %q, %v; want %q", c.live, c.prop, c.in, got, err, c.want)
		case c.refused != "" && (err == nil || !strings.Contains(err.Error(), c.refused)):
			t.Errorf("live %v, %s=%q: %q, %v; want refused with %q", c.live, c.prop, c.in, got, err, c.refused)
		case c.refused != "" && !strings.Contains(err.Error(), "infinity") && !strings.Contains(err.Error(), "unknown"):
			t.Errorf("live %v, %s=%q: %v does not name infinity", c.live, c.prop, c.in, err)
		}
	}
}

func TestAbove(t *testing.T) {
	for _, c := range []struct {
		prop, v, slice string
		want           bool
	}{
		{"MemoryMax", "9G", "8G", true},
		{"MemoryMax", "8G", "8G", false},
		{"MemoryMax", "8193M", "8G", true},
		{"MemoryMax", "infinity", "8G", true},
		{"MemoryMax", "100G", "infinity", false},
		{"CPUQuota", "300%", "200%", true},
		{"TasksMax", "100", "4096", false},
		{"TasksMax", "oops", "1", false},
	} {
		if got := Above(c.prop, c.v, c.slice); got != c.want {
			t.Errorf("Above(%s, %s, %s) = %v", c.prop, c.v, c.slice, got)
		}
	}
}

func TestFormat(t *testing.T) {
	n := func(v int64) *int64 { return &v }
	p := func(v float64) *float64 { return &v }
	for i, c := range [][2]string{
		{FormatBytes(n(8 << 30)), "8G"}, {FormatBytes(n(1536 << 20)), "1536M"}, {FormatBytes(n(4096)), "4K"},
		{FormatBytes(n(1000)), "1000"}, {FormatBytes(nil), "infinity"}, {FormatCount(n(4096)), "4096"},
		{FormatCount(nil), "infinity"}, {FormatPercent(p(150.0000001)), "150%"}, {FormatPercent(nil), "infinity"},
	} {
		if c[0] != c[1] {
			t.Errorf("%d: %q, want %q", i, c[0], c[1])
		}
	}
}

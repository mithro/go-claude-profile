package slice

import (
	"strings"
	"testing"
)

func TestParseLimit(t *testing.T) {
	for _, c := range []struct {
		prop, in, want string
		refused        string // in the error, when refused
	}{
		// Review Focus 4.
		{"MemoryMax", "2g", "2G", ""},
		{"MemoryMax", "2 G", "", "K, M, G or T"},
		{"CPUQuota", "150%", "150%", ""},
		{"CPUQuota", "150 %", "", "whole number with %"},
		{"MemoryHigh", "max", "infinity", ""},
		{"CPUQuota", "max", "infinity", ""},
		{"TasksMax", "MAX", "infinity", ""},
		{"MemorySwapMax", "infinity", "infinity", ""},
		{"MemoryHigh", "512m", "512M", ""},
		{"MemoryHigh", "1.5G", "1.5G", ""},
		{"MemoryHigh", "1t", "1T", ""},
		{"MemoryHigh", "4096", "4096", ""},
		{"MemoryHigh", "2GB", "", "not a size"},
		{"MemoryHigh", "", "", "not a size"},
		{"MemoryHigh", "-1G", "", "not a size"},
		{"CPUQuota", "150", "", "not a percentage"},
		{"CPUQuota", "1.5%", "", "not a percentage"},
		{"TasksMax", "4096", "4096", ""},
		{"TasksMax", "4k", "", "whole number of tasks"},
		{"TasksMax", "50%", "", "not a number"},
		{"CPUWeight", "100", "", "unknown limit"},
	} {
		got, err := ParseLimit(c.prop, c.in)
		switch {
		case c.refused == "" && (err != nil || got != c.want):
			t.Errorf("%s=%q: %q, %v; want %q", c.prop, c.in, got, err, c.want)
		case c.refused != "" && (err == nil || !strings.Contains(err.Error(), c.refused)):
			t.Errorf("%s=%q: %q, %v; want refused with %q", c.prop, c.in, got, err, c.refused)
		case c.refused != "" && !strings.Contains(err.Error(), "infinity") && !strings.Contains(err.Error(), "unknown"):
			t.Errorf("%s=%q: %v does not name infinity", c.prop, c.in, err)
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

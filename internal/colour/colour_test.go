package colour

import (
	"fmt"
	"math"
	"strings"
	"testing"
)

func TestParseHex(t *testing.T) {
	ok := map[string]uint32{"#2a78d6": 0x2a78d6, "#ABCDEF": 0xabcdef, "#000000": 0}
	for in, want := range ok {
		if got, err := ParseHex(in); err != nil || got != want {
			t.Errorf("ParseHex(%q) = %#x, %v; want %#x", in, got, err, want)
		}
	}
	for _, in := range []string{"2a78d6", "#2a78d", "#2a78d6f", "#gggggg", "", "#fff"} {
		if _, err := ParseHex(in); err == nil {
			t.Errorf("ParseHex(%q) succeeded", in)
		}
	}
}

func TestValidate(t *testing.T) {
	good := Colour{Light: "#eb6834", Dark: "#f07a4a", Xterm: 208}
	if err := good.Validate(); err != nil {
		t.Fatalf("Validate(good) = %v", err)
	}
	cases := map[string]struct {
		c    Colour
		want string
	}{
		"light missing": {Colour{Dark: "#000000", Xterm: 20}, "light is required"},
		"light bad":     {Colour{Light: "#12345", Dark: "#000000", Xterm: 20}, "light:"},
		"dark missing":  {Colour{Light: "#000000", Xterm: 20}, "dark is required"},
		"dark bad":      {Colour{Light: "#000000", Dark: "red", Xterm: 20}, "dark:"},
		"xterm missing": {Colour{Light: "#000000", Dark: "#000000"}, "xterm"},
		"xterm low":     {Colour{Light: "#000000", Dark: "#000000", Xterm: 15}, "xterm: 15"},
		"xterm high":    {Colour{Light: "#000000", Dark: "#000000", Xterm: 256}, "xterm: 256"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if err := tc.c.Validate(); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("Validate = %v, want it to contain %q", err, tc.want)
			}
		})
	}
}

func TestChromeUserColor(t *testing.T) {
	for in, want := range map[string]int32{"#2a78d6": -13993770, "#000000": -16777216, "#ffffff": -1, "#eb6834": -1349580} {
		if got, err := ChromeUserColor(in); err != nil || got != want {
			t.Errorf("ChromeUserColor(%q) = %d, %v; want %d", in, got, err, want)
		}
	}
	if _, err := ChromeUserColor("#2a78d"); err == nil {
		t.Error("ChromeUserColor of a bad colour succeeded")
	}
}

// luminance is the WCAG relative luminance of "#rrggbb".
func luminance(t *testing.T, hex string) float64 {
	t.Helper()
	v, err := ParseHex(hex)
	if err != nil {
		t.Fatal(err)
	}
	lin := func(c uint32) float64 {
		x := float64(c&0xff) / 255
		if x <= 0.03928 {
			return x / 12.92
		}
		return math.Pow((x+0.055)/1.055, 2.4)
	}
	return 0.2126*lin(v>>16) + 0.7152*lin(v>>8) + 0.0722*lin(v)
}

// TestReserved pins the one colour of every account without a configured
// colour. The README states these values, and other tools (the status line)
// hold their own copy of them: change both together.
func TestReserved(t *testing.T) {
	if want := (Colour{Light: "#767676", Dark: "#767676", Xterm: 243}); Reserved != want {
		t.Fatalf("Reserved = %+v, want %+v", Reserved, want)
	}
	if ReservedXterm != 243 || ReservedHex != "#767676" {
		t.Errorf("ReservedXterm, ReservedHex = %d, %q", ReservedXterm, ReservedHex)
	}
	if err := Reserved.Validate(); err != nil {
		t.Errorf("Reserved does not validate: %v", err)
	}
	// The hex value is the xterm index's own: the greyscale ramp, 232 to
	// 255, is 8 + 10 per step on each channel.
	level := 8 + 10*(ReservedXterm-232)
	if want := fmt.Sprintf("#%02x%02x%02x", level, level, level); ReservedHex != want {
		t.Errorf("ReservedHex = %s, but xterm %d is %s", ReservedHex, ReservedXterm, want)
	}
	// It reads on a black and on a white background alike (WCAG AA, 4.5:1).
	l := luminance(t, ReservedHex)
	if onBlack, onWhite := (l+0.05)/0.05, 1.05/(l+0.05); onBlack < 4.5 || onWhite < 4.5 {
		t.Errorf("contrast of %s: %.2f on black, %.2f on white, want both at least 4.5", ReservedHex, onBlack, onWhite)
	}
}

func TestCheckNotReserved(t *testing.T) {
	for name, c := range map[string]Colour{
		"an ordinary colour":    {Light: "#eb6834", Dark: "#f07a4a", Xterm: 208},
		"the next grey":         {Light: "#808080", Dark: "#808080", Xterm: 244},
		"one off in each field": {Light: "#767677", Dark: "#757676", Xterm: 242},
	} {
		if err := c.CheckNotReserved(); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	for name, tc := range map[string]struct {
		c    Colour
		want string
	}{
		"the reserved colour": {Reserved, "xterm: 243"},
		"only the xterm":      {Colour{Light: "#eb6834", Dark: "#f07a4a", Xterm: 243}, "xterm: 243"},
		"only light":          {Colour{Light: "#767676", Dark: "#f07a4a", Xterm: 208}, "light: #767676"},
		"only dark":           {Colour{Light: "#eb6834", Dark: "#767676", Xterm: 208}, "dark: #767676"},
	} {
		err := tc.c.CheckNotReserved()
		if err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "reserved for accounts without a configured colour") {
			t.Errorf("%s: CheckNotReserved = %v, want it to contain %q", name, err, tc.want)
		}
	}
}

// A light or dark value that only looks like the reserved one is refused
// by CheckNotNearReserved, which a command's writes go through, and not by
// CheckNotReserved, which a file written by hand goes through.
func TestCheckNotNearReserved(t *testing.T) {
	for name, c := range map[string]Colour{
		"an ordinary colour":        {Light: "#eb6834", Dark: "#f07a4a", Xterm: 208},
		"the next grey up":          {Light: "#808080", Dark: "#939393", Xterm: 244},
		"the next grey down":        {Light: "#6c6c6c", Dark: "#808080", Xterm: 242},
		"a grey seen to be another": {Light: "#7e7e7e", Dark: "#6e6e6e", Xterm: 244},
	} {
		if err := c.CheckNotNearReserved(); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	for name, tc := range map[string]struct {
		c    Colour
		want string
	}{
		"the reserved colour": {Reserved, "xterm: 243 is reserved for accounts without a configured colour"},
		"only light":          {Colour{Light: "#767676", Dark: "#f07a4a", Xterm: 208}, "light: #767676 is reserved"},
		"light one off":       {Colour{Light: "#777777", Dark: "#f07a4a", Xterm: 100}, "light: #777777 looks like #767676, the colour reserved for accounts without one"},
		"dark one off":        {Colour{Light: "#eb6834", Dark: "#757676", Xterm: 208}, "dark: #757676 looks like #767676, the colour reserved for accounts without one"},
		"in capitals":         {Colour{Light: "#7A7A7A", Dark: "#f07a4a", Xterm: 208}, "light: #7A7A7A looks like"},
		"tinted":              {Colour{Light: "#eb6834", Dark: "#76767a", Xterm: 208}, "dark: #76767a looks like"},
		"the last grey up":    {Colour{Light: "#7d7d7d", Dark: "#f07a4a", Xterm: 208}, "light: #7d7d7d looks like"},
		"the last grey down":  {Colour{Light: "#eb6834", Dark: "#6f6f6f", Xterm: 208}, "dark: #6f6f6f looks like"},
	} {
		err := tc.c.CheckNotNearReserved()
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: CheckNotNearReserved = %v, want it to contain %q", name, err, tc.want)
		}
	}
	// Each of these is refused by the one check only.
	for _, c := range []Colour{{Light: "#777777", Dark: "#f07a4a", Xterm: 100}, {Light: "#eb6834", Dark: "#757676", Xterm: 208}} {
		if err := c.CheckNotReserved(); err != nil {
			t.Errorf("CheckNotReserved(%+v) = %v: a file written by hand may have it", c, err)
		}
	}
	if LooksReserved("nope") || LooksReserved("") || !LooksReserved(ReservedHex) || !LooksReserved("#777777") || LooksReserved("#808080") {
		t.Error("LooksReserved")
	}
}

// ReservedNear is over the least difference that is seen, and under the
// distance of every value an allowed xterm index has of its own: no index
// but the reserved one gives a light value that is refused.
func TestReservedNear(t *testing.T) {
	if ReservedNear <= 2 {
		t.Errorf("ReservedNear is %v: a difference of 2 is about the least that is seen", ReservedNear)
	}
	nearest, at := 0, 1000.0
	for n := 16; n <= 255; n++ {
		if n == ReservedXterm {
			continue
		}
		hex, err := XtermHex(n)
		if err != nil {
			t.Fatal(err)
		}
		if d, _ := Distance(hex, ReservedHex); d < at {
			nearest, at = n, d
		}
		if LooksReserved(hex) {
			t.Errorf("xterm %d's own value %s looks reserved", n, hex)
		}
	}
	if nearest != 244 || at < 3.9 || at > 4 || ReservedNear >= at {
		t.Errorf("the nearest xterm colour to the reserved one is %d, at %.2f; ReservedNear is %v", nearest, at, ReservedNear)
	}
}

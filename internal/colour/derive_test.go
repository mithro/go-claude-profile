package colour

import (
	"math"
	"testing"
)

func TestXtermHex(t *testing.T) {
	for n, want := range map[int]string{
		16: "#000000", 21: "#0000ff", 46: "#00ff00", 196: "#ff0000", 208: "#ff8700", 231: "#ffffff",
		232: "#080808", 243: "#767676", 255: "#eeeeee", 141: "#af87ff",
	} {
		if got, err := XtermHex(n); err != nil || got != want {
			t.Errorf("XtermHex(%d) = %q, %v; want %q", n, got, err, want)
		}
	}
	// 0 to 15 are whatever the terminal's theme makes them: they have no
	// value of their own.
	for _, n := range []int{-1, 0, 15, 256} {
		if got, err := XtermHex(n); err == nil {
			t.Errorf("XtermHex(%d) = %q, want an error", n, got)
		}
	}
	if got, _ := XtermHex(ReservedXterm); got != ReservedHex {
		t.Errorf("the reserved index's value is %s, and ReservedHex is %s", got, ReservedHex)
	}
}

// Each of the 240 colours has its own value, so each is its own nearest.
func TestNearestXtermOfThePalettesOwnColours(t *testing.T) {
	seen := map[string]int{}
	for n := 16; n <= 255; n++ {
		hex, err := XtermHex(n)
		if err != nil {
			t.Fatal(err)
		}
		if m, twice := seen[hex]; twice {
			t.Errorf("%d and %d are both %s", m, n, hex)
		}
		seen[hex] = n
		if got, err := NearestXterm(hex); err != nil || got != n {
			t.Errorf("NearestXterm(%s) = %d, %v; want %d", hex, got, err, n)
		}
	}
}

func TestNearestXtermKnownPairs(t *testing.T) {
	for hex, want := range map[string]int{
		"#fe0000": 196, // a red one step from pure red
		"#ff8800": 208, // an orange one step from 208's #ff8700
		"#000001": 16,
		"#fefefe": 231,
		"#FFFFFF": 231, // case is ignored
		"#777777": 243, // a grey beside the reserved one: the caller refuses it
		"#0000f0": 21,
		"#808080": 244,
		"#eb6834": 166, // the README's example: #d75f00, darker like it, not 208's brighter #ff8700
		"#2a78d6": 68,  // #5f87d7, as light as it, not the more vivid #0087d7 (32)
	} {
		if got, err := NearestXterm(hex); err != nil || got != want {
			t.Errorf("NearestXterm(%s) = %d, %v; want %d", hex, got, err, want)
		}
	}
	for _, bad := range []string{"", "ff0000", "#ff00", "red"} {
		if got, err := NearestXterm(bad); err == nil {
			t.Errorf("NearestXterm(%q) = %d, want an error", bad, got)
		}
	}
}

// The distance is CIELAB's: it follows what is seen, not the numbers. Black
// and a very dark grey differ by much in sRGB (73) and look alike; a mid
// grey and a greenish one differ by less than half that (32) and do not.
func TestDistanceIsPerceptual(t *testing.T) {
	d := func(a, b string) float64 {
		t.Helper()
		v, err := Distance(a, b)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	if got := d("#123456", "#123456"); got != 0 {
		t.Errorf("a colour is %v from itself", got)
	}
	if got := d("#000000", "#ffffff"); math.Abs(got-100) > 0.01 {
		t.Errorf("black to white = %v, want 100 (the whole of L*)", got)
	}
	if a, b := d("#ff0000", "#00ff00"), d("#00ff00", "#ff0000"); a != b {
		t.Errorf("not symmetric: %v, %v", a, b)
	}
	if darks, green := d("#000000", "#2a2a2a"), d("#808080", "#80a080"); darks >= green {
		t.Errorf("black to dark grey %v, grey to green %v", darks, green)
	}
}

func TestLighten(t *testing.T) {
	for in, want := range map[string]string{
		"#000000": "#262626", // 0 + 15% of 255 = 38.25
		"#ffffff": "#ffffff",
		"#ff8700": "#ff9926", // 135 + 0.15*120 = 153; 0 + 38.25 = 38
		"#eb6834": "#ee7f52", // the README's example colour
		"#0087AF": "#2699bb",
	} {
		if got, err := Lighten(in); err != nil || got != want {
			t.Errorf("Lighten(%s) = %q, %v; want %q", in, got, err, want)
		}
	}
	if got, err := Lighten("nope"); err == nil {
		t.Errorf("Lighten(nope) = %q, want an error", got)
	}
}

func TestFromHexAndFromXterm(t *testing.T) {
	c, err := FromHex("#EB6834")
	if err != nil || c != (Colour{Light: "#eb6834", Dark: "#ee7f52", Xterm: 166}) {
		t.Errorf("FromHex = %+v, %v", c, err)
	}
	c, err = FromXterm(208)
	if err != nil || c != (Colour{Light: "#ff8700", Dark: "#ff9926", Xterm: 208}) {
		t.Errorf("FromXterm = %+v, %v", c, err)
	}
	if err := c.Validate(); err != nil {
		t.Error(err)
	}
	if _, err := FromXterm(7); err == nil {
		t.Error("FromXterm(7) succeeded")
	}
	if _, err := FromHex("#12"); err == nil {
		t.Error("FromHex(#12) succeeded")
	}
}

// The floors the list's colours are held to. The light values are the
// xterm colours' own, which is what a terminal shows and what they were
// picked by; the dark values are made from them (Lighten), which brings
// them nearer to the grey (tan's is 28.7 from it) and leaves them a little
// further from each other (the nearest two are 38.8 apart).
const (
	paletteApart        = 35.0 // light from light, and dark from dark
	paletteFromGrey     = 30.0 // light from the reserved grey
	paletteDarkFromGrey = 28.0 // dark from the reserved grey
	paletteContrast     = 3.0  // light with black and with white
	paletteDarkOnBlack  = 3.0  // dark with black, the background it is for
)

// The list's colours: each one what FromXterm gives, none the reserved
// one or near it, all far apart, and all readable on black and on white.
func TestPalette(t *testing.T) {
	if len(Palette) < 8 {
		t.Fatalf("%d colours", len(Palette))
	}
	want := map[int]string{196: "#ff0000", 166: "#d75f00", 137: "#af875f", 100: "#878700", 28: "#008700", 30: "#008787",
		32: "#0087d7", 27: "#005fff", 93: "#8700ff", 171: "#d75fff", 162: "#d70087", 132: "#af5f87"}
	if len(Palette) != len(want) {
		t.Errorf("%d colours, want %d", len(Palette), len(want))
	}
	for i, p := range Palette {
		if p.Name == "" || len(p.Name) > PaletteNameWidth {
			t.Errorf("%d: name %q (at most %d columns)", p.Xterm, p.Name, PaletteNameWidth)
		}
		if p.Light != want[p.Xterm] {
			t.Errorf("%d is %s, want %s", p.Xterm, p.Light, want[p.Xterm])
		}
		if c, err := FromXterm(p.Xterm); err != nil || c != p.Colour {
			t.Errorf("%d: %+v, and FromXterm gives %+v, %v", p.Xterm, p.Colour, c, err)
		}
		if err := p.Validate(); err != nil {
			t.Errorf("%d: %v", p.Xterm, err)
		}
		if err := p.CheckNotReserved(); err != nil {
			t.Errorf("%d: %v", p.Xterm, err)
		}
		if err := p.CheckNotNearReserved(); err != nil {
			t.Errorf("%d: %v", p.Xterm, err)
		}
		if d, _ := Distance(p.Light, ReservedHex); d < paletteFromGrey {
			t.Errorf("%d is %.1f from the reserved grey", p.Xterm, d)
		}
		if d, _ := Distance(p.Dark, ReservedHex); d < paletteDarkFromGrey {
			t.Errorf("%d's dark value is %.1f from the reserved grey", p.Xterm, d)
		}
		for _, bg := range []string{"#000000", "#ffffff"} {
			if r := contrast(t, p.Light, bg); r < paletteContrast {
				t.Errorf("%d on %s: contrast %.2f", p.Xterm, bg, r)
			}
		}
		if r := contrast(t, p.Dark, "#000000"); r < paletteDarkOnBlack {
			t.Errorf("%d's dark value on black: contrast %.2f", p.Xterm, r)
		}
		for _, q := range Palette[i+1:] {
			if d, _ := Distance(p.Light, q.Light); d < paletteApart {
				t.Errorf("%d and %d are %.1f apart", p.Xterm, q.Xterm, d)
			}
			if d, _ := Distance(p.Dark, q.Dark); d < paletteApart {
				t.Errorf("the dark values of %d and %d are %.1f apart", p.Xterm, q.Xterm, d)
			}
		}
	}
}

// contrast is the WCAG contrast ratio of two colours.
func contrast(t *testing.T, a, b string) float64 {
	t.Helper()
	lum := func(hex string) float64 {
		v, err := ParseHex(hex)
		if err != nil {
			t.Fatal(err)
		}
		return 0.2126*linear(uint8(v>>16)) + 0.7152*linear(uint8(v>>8)) + 0.0722*linear(uint8(v))
	}
	la, lb := lum(a), lum(b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

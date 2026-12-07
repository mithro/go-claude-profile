package colour

import (
	"fmt"
	"math"
	"strings"
)

// What follows makes a whole Colour from one of its three values, for the
// command that sets an account's colour: the xterm-256 colours' own values,
// the nearest of them to a hex value, and the dark-background value made
// from the light one.

// cubeLevels are the six levels of each channel of xterm's 6×6×6 colour
// cube (indices 16 to 231).
var cubeLevels = [6]uint8{0, 95, 135, 175, 215, 255}

// xtermRGB is the value of xterm-256 index n, 16 to 255: the colour cube,
// then the 24 greys (232 to 255: 8, 18, … 238).
func xtermRGB(n int) (r, g, b uint8) {
	if n >= 232 {
		v := uint8(8 + 10*(n-232))
		return v, v, v
	}
	n -= 16
	return cubeLevels[n/36], cubeLevels[n/6%6], cubeLevels[n%6]
}

func checkXterm(n int) error {
	if n < 16 || n > 255 {
		return fmt.Errorf("%d is not an xterm-256 colour from 16 to 255 (0 to 15 are the terminal's own colours, which differ from one terminal to the next)", n)
	}
	return nil
}

func hexOf(r, g, b uint8) string { return fmt.Sprintf("#%02x%02x%02x", r, g, b) }

func rgbOf(hex string) (r, g, b uint8, err error) {
	v, err := ParseHex(hex)
	return uint8(v >> 16), uint8(v >> 8), uint8(v), err
}

// XtermHex is the "#rrggbb" value of xterm-256 index n, 16 to 255.
func XtermHex(n int) (string, error) {
	if err := checkXterm(n); err != nil {
		return "", err
	}
	return hexOf(xtermRGB(n)), nil
}

// linear is an sRGB channel as linear light, 0 to 1.
func linear(c uint8) float64 {
	v := float64(c) / 255
	if v <= 0.04045 {
		return v / 12.92
	}
	return math.Pow((v+0.055)/1.055, 2.4)
}

// lab is an sRGB colour in CIELAB (D65 white): L* 0 to 100.
func lab(r, g, b uint8) [3]float64 {
	lr, lg, lb := linear(r), linear(g), linear(b)
	// The rows of the sRGB matrix sum to the white point, so that grey
	// has a* = b* = 0 exactly enough.
	x := (0.4124564*lr + 0.3575761*lg + 0.1804375*lb) / (0.4124564 + 0.3575761 + 0.1804375)
	y := (0.2126729*lr + 0.7151522*lg + 0.0721750*lb) / (0.2126729 + 0.7151522 + 0.0721750)
	z := (0.0193339*lr + 0.1191920*lg + 0.9503041*lb) / (0.0193339 + 0.1191920 + 0.9503041)
	f := func(t float64) float64 {
		if t > 216.0/24389 {
			return math.Cbrt(t)
		}
		return (24389.0/27*t + 16) / 116
	}
	fx, fy, fz := f(x), f(y), f(z)
	return [3]float64{116*fy - 16, 500 * (fx - fy), 200 * (fy - fz)}
}

func labDistance(a, b [3]float64) float64 {
	return math.Sqrt((a[0]-b[0])*(a[0]-b[0]) + (a[1]-b[1])*(a[1]-b[1]) + (a[2]-b[2])*(a[2]-b[2]))
}

// Distance is how far apart two "#rrggbb" colours look: the distance
// between them in CIELAB (ΔE*ab of CIE 1976). Black to white is 100, and
// about 2 is the least difference that is seen.
func Distance(a, b string) (float64, error) {
	ar, ag, ab, err := rgbOf(a)
	if err != nil {
		return 0, err
	}
	br, bg, bb, err := rgbOf(b)
	if err != nil {
		return 0, err
	}
	return labDistance(lab(ar, ag, ab), lab(br, bg, bb)), nil
}

// NearestXterm is the xterm-256 index, 16 to 255, whose colour looks most
// like hex: the least Distance, and the lower index of two equally near.
// 0 to 15 are never the answer (a terminal's theme sets them), and the
// reserved index may be: the caller refuses it (CheckNotReserved).
func NearestXterm(hex string) (int, error) {
	r, g, b, err := rgbOf(hex)
	if err != nil {
		return 0, err
	}
	want := lab(r, g, b)
	best, bestD := 0, math.Inf(1)
	for n := 16; n <= 255; n++ {
		if d := labDistance(want, lab(xtermRGB(n))); d < bestD {
			best, bestD = n, d
		}
	}
	return best, nil
}

// lightenBy is how far Lighten moves each channel towards white.
const lightenBy = 0.15

// Lighten is hex for a dark background: each of its three sRGB channels
// moved 15% of the way to 255, rounded to the nearest whole number. The
// hue stays, and a colour dark enough to sink into a dark background
// gains the most.
func Lighten(hex string) (string, error) {
	r, g, b, err := rgbOf(hex)
	if err != nil {
		return "", err
	}
	up := func(c uint8) uint8 { return uint8(math.Round(float64(c) + lightenBy*float64(255-c))) }
	return hexOf(up(r), up(g), up(b)), nil
}

// FromHex is the whole colour made from one hex value: that value on
// light backgrounds (in lower case), Lighten of it on dark ones, and the
// nearest xterm-256 colour.
func FromHex(hex string) (Colour, error) {
	n, err := NearestXterm(hex)
	if err != nil {
		return Colour{}, err
	}
	dark, err := Lighten(hex)
	if err != nil {
		return Colour{}, err
	}
	return Colour{Light: strings.ToLower(hex), Dark: dark, Xterm: n}, nil
}

// FromXterm is the whole colour made from an xterm-256 index, 16 to 255:
// the index's own value on light backgrounds, and Lighten of it on dark
// ones.
func FromXterm(n int) (Colour, error) {
	light, err := XtermHex(n)
	if err != nil {
		return Colour{}, err
	}
	dark, err := Lighten(light)
	if err != nil {
		return Colour{}, err
	}
	return Colour{Light: light, Dark: dark, Xterm: n}, nil
}

// PaletteColour is one colour of Palette.
type PaletteColour struct {
	Name string
	Colour
}

// PaletteNameWidth is the most columns a Palette colour's name takes.
const PaletteNameWidth = 12

// Palette is the colours offered to choose an account's colour from, in
// the order of the rainbow. Each is an xterm-256 colour as FromXterm makes
// it, so choosing one is giving its number. They were picked from the
// colour cube by their own values, the light ones, to be far apart (at
// least 35 by Distance from each other, and 30 from the reserved grey)
// and to read on black and on white alike (a contrast of at least 3:1
// with both). The dark values are made from those and were not picked:
// they too are at least 35 apart, and at least 28 from the grey (tan's is
// 28.7). The tests hold both to that.
var Palette = palette(
	196, "red",
	166, "orange",
	137, "tan",
	100, "olive",
	28, "green",
	30, "teal",
	32, "blue",
	27, "royal blue",
	93, "violet",
	171, "orchid",
	162, "magenta",
	132, "mauve",
)

func palette(pairs ...any) []PaletteColour {
	out := make([]PaletteColour, 0, len(pairs)/2)
	for i := 0; i+1 < len(pairs); i += 2 {
		c, err := FromXterm(pairs[i].(int))
		if err != nil {
			panic(err)
		}
		out = append(out, PaletteColour{Name: pairs[i+1].(string), Colour: c})
	}
	return out
}

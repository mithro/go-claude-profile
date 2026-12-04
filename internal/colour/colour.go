// Package colour holds the per-account colours that the status line, the
// usage page and claude-chrome's Chrome themes share, the fallback palette
// for accounts without one, and the conversions those consumers need.
package colour

import (
	"errors"
	"fmt"
	"hash/fnv"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Colour is one account's colour: a hex value for light backgrounds, one for
// dark backgrounds, and an xterm-256 index for terminals.
type Colour struct {
	Light string `json:"light"`
	Dark  string `json:"dark"`
	Xterm int    `json:"xterm"`
}

var hexRE = regexp.MustCompile(`^#[0-9A-Fa-f]{6}$`)

// ParseHex parses "#rrggbb".
func ParseHex(s string) (uint32, error) {
	if !hexRE.MatchString(s) {
		return 0, fmt.Errorf("%q is not a #rrggbb colour", s)
	}
	v, err := strconv.ParseUint(s[1:], 16, 32)
	return uint32(v), err
}

// Validate checks that all three fields are present and well formed.
func (c Colour) Validate() error {
	if c.Light == "" {
		return errors.New("light is required")
	}
	if _, err := ParseHex(c.Light); err != nil {
		return fmt.Errorf("light: %w", err)
	}
	if c.Dark == "" {
		return errors.New("dark is required")
	}
	if _, err := ParseHex(c.Dark); err != nil {
		return fmt.Errorf("dark: %w", err)
	}
	if c.Xterm < 16 || c.Xterm > 255 {
		return fmt.Errorf("xterm: %d is not an xterm-256 colour from 16 to 255 (it is required)", c.Xterm)
	}
	return nil
}

// ChromeUserColor converts "#rrggbb" to the value of Chrome's
// browser.theme.user_color2 preference: opaque ARGB as a signed 32-bit int.
func ChromeUserColor(hex string) (int32, error) {
	rgb, err := ParseHex(hex)
	if err != nil {
		return 0, err
	}
	return int32(0xFF000000 | rgb), nil
}

// Palette is the fallback for accounts without a configured colour. The xterm
// indexes are the status line's existing fallback list; Dark is each index's
// own RGB value, Light a darker shade of the same hue that reads on white.
var Palette = []Colour{
	{Light: "#7a52cc", Dark: "#af87ff", Xterm: 141},
	{Light: "#d6336c", Dark: "#ff5f87", Xterm: 204},
	{Light: "#a68a00", Dark: "#ffd700", Xterm: 220},
	{Light: "#008b8b", Dark: "#00ffff", Xterm: 51},
	{Light: "#a63ca6", Dark: "#d75fd7", Xterm: 170},
	{Light: "#4c9900", Dark: "#87ff00", Xterm: 118},
}

// Fallback picks a palette colour for email. It starts at Palette[i], where
// i is the 32-bit FNV-1a hash of the trimmed, lower-cased email (as UTF-8
// bytes) modulo len(Palette), and steps forward (wrapping) past every entry
// that shares an xterm index or a hex value with a taken (configured)
// colour. So configuring a colour only moves the accounts whose own entry it
// took. If every entry clashes, it returns Palette[i].
//
// Other consumers (the status line, the usage page) reimplement this; keep
// it exactly as documented in the README.
func Fallback(email string, taken []Colour) Colour {
	h := fnv.New32a()
	h.Write([]byte(strings.ToLower(strings.TrimSpace(email))))
	start := int(h.Sum32() % uint32(len(Palette)))
	for step := range len(Palette) {
		p := Palette[(start+step)%len(Palette)]
		if !slices.ContainsFunc(taken, func(t Colour) bool { return clash(p, t) }) {
			return p
		}
	}
	return Palette[start]
}

func clash(a, b Colour) bool {
	if a.Xterm == b.Xterm {
		return true
	}
	for _, x := range []string{a.Light, a.Dark} {
		for _, y := range []string{b.Light, b.Dark} {
			if y != "" && strings.EqualFold(x, y) {
				return true
			}
		}
	}
	return false
}

// Package colour holds the per-account colours that the status line, the
// usage page and claude-chrome's Chrome themes share, the one reserved
// colour of every account without one, and the conversions those consumers
// need.
package colour

import (
	"errors"
	"fmt"
	"regexp"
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

// The reserved colour: the one colour of every account without a configured
// colour. It is a neutral grey that reads on a black and on a white
// background alike (4.6:1 and 4.5:1), and ReservedHex is xterm index
// ReservedXterm's own value. The README states both, and other tools (the
// status line) hold their own copy: change them together.
const (
	ReservedXterm = 243
	ReservedHex   = "#767676"
)

// Reserved is the reserved colour as a Colour: the same grey on light and
// on dark backgrounds. No configured account may use it (CheckNotReserved),
// so an account shown in it is one that has no colour yet.
var Reserved = Colour{Light: ReservedHex, Dark: ReservedHex, Xterm: ReservedXterm}

// CheckNotReserved refuses a colour that would be mistaken for the reserved
// one: one whose xterm index is the reserved index, or whose light or dark
// value is the reserved hex value (ignoring case).
func (c Colour) CheckNotReserved() error {
	const why = "is reserved for accounts without a configured colour"
	if c.Xterm == ReservedXterm {
		return fmt.Errorf("xterm: %d %s", c.Xterm, why)
	}
	if strings.EqualFold(c.Light, ReservedHex) {
		return fmt.Errorf("light: %s %s", c.Light, why)
	}
	if strings.EqualFold(c.Dark, ReservedHex) {
		return fmt.Errorf("dark: %s %s", c.Dark, why)
	}
	return nil
}

// ReservedNear is the Distance from ReservedHex under which a light or dark
// value looks like the reserved colour, and is refused when a command sets
// it (CheckNotNearReserved). It is above 2, about the least difference that
// is seen, which is also about where the greys beside it stop having the
// reserved index as their nearest xterm colour (#717171 and #7a7a7a still
// do); and it is under 3.9, the distance of the nearest xterm-256 colours'
// own values (244, #808080, at 3.95; 242, #6c6c6c, at 4.01): those indices
// are allowed, so the values made from them must be. The tests hold it to
// both.
const ReservedNear = 3.0

// LooksReserved reports whether a "#rrggbb" value is the reserved hex
// value or within ReservedNear of it. A value that is not a colour does
// not.
func LooksReserved(hex string) bool {
	d, err := Distance(hex, ReservedHex)
	return err == nil && d < ReservedNear
}

// CheckNotNearReserved is CheckNotReserved for a colour a command is about
// to write: it also refuses a light or dark value that only looks like the
// reserved hex value (LooksReserved). The xterm value has no such rule
// here: an index is the reserved one or it is not, and a hex value whose
// nearest index is the reserved one is refused where the index is made
// from it.
func (c Colour) CheckNotNearReserved() error {
	if err := c.CheckNotReserved(); err != nil {
		return err
	}
	const why = "the colour reserved for accounts without one"
	if LooksReserved(c.Light) {
		return fmt.Errorf("light: %s looks like %s, %s", c.Light, ReservedHex, why)
	}
	if LooksReserved(c.Dark) {
		return fmt.Errorf("dark: %s looks like %s, %s", c.Dark, ReservedHex, why)
	}
	return nil
}

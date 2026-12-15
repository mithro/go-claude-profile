package colour

import "strings"

// NamedColour is one colour of Named.
type NamedColour struct {
	Name string
	Colour
	// Frame and Toolbar are what Chrome draws, in dark mode, with this
	// colour picked: the tab strip, and the toolbar with the active tab.
	// They are far darker than the swatch and nothing uses them yet: an
	// account's Chromes have the theme made from Light and Dark.
	Frame, Toolbar string
	// Default says the colour is told apart from the others at a glance in
	// a terminal, so it is one that the colour command's --next gives.
	// The five that are not look too much like a neighbour there; each
	// can still be given by its name.
	Default bool
}

// Named is the colours that have a name the colour command takes as VALUE:
// the fifteen of Chrome's theme picker ("Pick a theme color"), in the
// picker's order. Light is the top of the picker's swatch, Dark its accent,
// and Xterm a terminal colour chosen by eye to look like the swatch and to
// read on a dark background: unlike a colour made from one value, none of
// the three is made from another. docs/chrome-theme-colours.md shows each.
//
// The names are descriptions, not Chrome's labels. Six are also names in
// Palette (orange, green, teal, blue, violet, mauve), which is another set
// of colours: the list the command shows is Palette, a name given to it is
// one of these.
var Named = []NamedColour{
	{Name: "blue", Colour: Colour{Light: "#0842a0", Dark: "#a8c7fa", Xterm: 33}, Frame: "#1f2020", Toolbar: "#3d3e3d", Default: true},
	{Name: "grey", Colour: Colour{Light: "#474747", Dark: "#a8c7fa", Xterm: 250}, Frame: "#1f2020", Toolbar: "#3c3c3c", Default: false},
	{Name: "navy", Colour: Colour{Light: "#1f467e", Dark: "#aac7ff", Xterm: 68}, Frame: "#172030", Toolbar: "#333c4d", Default: false},
	{Name: "steel-blue", Colour: Colour{Light: "#3b475e", Dark: "#bac7e3", Xterm: 110}, Frame: "#1c2027", Toolbar: "#383b43", Default: false},
	{Name: "slate", Colour: Colour{Light: "#39494c", Dark: "#b8cacd", Xterm: 109}, Frame: "#182123", Toolbar: "#343d3f", Default: true},
	{Name: "teal", Colour: Colour{Light: "#005049", Dark: "#74d7cb", Xterm: 43}, Frame: "#092421", Toolbar: "#27403c", Default: true},
	{Name: "green", Colour: Colour{Light: "#23501b", Dark: "#a0d490", Xterm: 70}, Frame: "#162312", Toolbar: "#313f2c", Default: true},
	{Name: "sage", Colour: Colour{Light: "#3f4a3c", Dark: "#becab8", Xterm: 151}, Frame: "#1b211a", Toolbar: "#373d35", Default: false},
	{Name: "citron", Colour: Colour{Light: "#544600", Dark: "#dec663", Xterm: 178}, Frame: "#251f07", Toolbar: "#423b20", Default: true},
	{Name: "orange", Colour: Colour{Light: "#713704", Dark: "#ffb787", Xterm: 208}, Frame: "#2f1b0c", Toolbar: "#4f3625", Default: true},
	{Name: "brown", Colour: Colour{Light: "#574236", Dark: "#dec1b1", Xterm: 137}, Frame: "#281d16", Toolbar: "#463931", Default: true},
	{Name: "rose", Colour: Colour{Light: "#753041", Dark: "#ffb1c0", Xterm: 204}, Frame: "#30191e", Toolbar: "#4f3439", Default: true},
	{Name: "mauve", Colour: Colour{Light: "#574145", Dark: "#ddbfc3", Xterm: 181}, Frame: "#281c1f", Toolbar: "#46383a", Default: false},
	{Name: "pink", Colour: Colour{Light: "#693364", Dark: "#f6b0ea", Xterm: 213}, Frame: "#2b1a28", Toolbar: "#493545", Default: true},
	{Name: "violet", Colour: Colour{Light: "#513a7a", Dark: "#d4bbff", Xterm: 141}, Frame: "#231c2f", Toolbar: "#3f384c", Default: true},
}

// nameKey is a name as ByName compares it: in lower case, without the
// space, dashes and underscores in and around it, and gray as grey.
func nameKey(name string) string {
	key := strings.NewReplacer(" ", "", "-", "", "_", "").Replace(strings.ToLower(strings.TrimSpace(name)))
	if key == "gray" {
		return "grey"
	}
	return key
}

// ByName is the colour of Named with that name, however it is spelled:
// "steel-blue", "Steel Blue", "steelblue" and "steel_blue" are one name,
// and "gray" is "grey". A name of two words is also found by its first
// ("steel"), when that is no name itself and the first word of no other.
func ByName(name string) (Colour, bool) {
	key := nameKey(name)
	if key == "" {
		return Colour{}, false
	}
	for _, n := range Named {
		if nameKey(n.Name) == key {
			return n.Colour, true
		}
	}
	var found *NamedColour
	for i, n := range Named {
		if first, _, two := strings.Cut(n.Name, "-"); two && first == key {
			if found != nil {
				return Colour{}, false
			}
			found = &Named[i]
		}
	}
	if found == nil {
		return Colour{}, false
	}
	return found.Colour, true
}

// Names is the names of Named, in its order.
func Names() []string {
	out := make([]string, len(Named))
	for i, n := range Named {
		out[i] = n.Name
	}
	return out
}

// NameOf is the name of the colour of Named that has all three of c's
// values, "" when none has: a colour set by name and not changed since.
func NameOf(c Colour) string {
	for _, n := range Named {
		if n.Xterm == c.Xterm && strings.EqualFold(n.Light, c.Light) && strings.EqualFold(n.Dark, c.Dark) {
			return n.Name
		}
	}
	return ""
}

// NextDefault is the first colour of Named with Default that taken does not
// report as another account's.
func NextDefault(taken func(Colour) bool) (NamedColour, bool) {
	for _, n := range Named {
		if n.Default && !taken(n.Colour) {
			return n, true
		}
	}
	return NamedColour{}, false
}

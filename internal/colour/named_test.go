package colour

import (
	"regexp"
	"strings"
	"testing"
)

func TestNamedColoursAreValid(t *testing.T) {
	if len(Named) != 15 {
		t.Errorf("%d named colours, want the 15 of Chrome's picker", len(Named))
	}
	lower := regexp.MustCompile(`^#[0-9a-f]{6}$`)
	names, xterms := map[string]bool{}, map[int]string{}
	for _, n := range Named {
		if err := n.Colour.Validate(); err != nil {
			t.Errorf("%s: %v", n.Name, err)
		}
		// What the colour command refuses to write, it must not offer.
		if err := n.Colour.CheckNotNearReserved(); err != nil {
			t.Errorf("%s: %v", n.Name, err)
		}
		if !lower.MatchString(n.Light) || !lower.MatchString(n.Dark) {
			t.Errorf("%s: %s and %s are written in lower case in config.json", n.Name, n.Light, n.Dark)
		}
		if !regexp.MustCompile(`^[a-z]+(-[a-z]+)*$`).MatchString(n.Name) {
			t.Errorf("%q: a name is lower-case words joined by dashes, so it is one shell word", n.Name)
		}
		if names[nameKey(n.Name)] {
			t.Errorf("%s is there twice", n.Name)
		}
		names[nameKey(n.Name)] = true
		// Two names with one terminal colour would be one colour there.
		if other, ok := xterms[n.Xterm]; ok {
			t.Errorf("%s and %s both have xterm %d", n.Name, other, n.Xterm)
		}
		xterms[n.Xterm] = n.Name
	}
}

func TestNamedDefaults(t *testing.T) {
	var defaults []NamedColour
	for _, n := range Named {
		if _, err := ParseHex(n.Frame); err != nil {
			t.Errorf("%s: frame: %v", n.Name, err)
		}
		if _, err := ParseHex(n.Toolbar); err != nil {
			t.Errorf("%s: toolbar: %v", n.Name, err)
		}
		if n.Default {
			defaults = append(defaults, n)
		}
	}
	if len(defaults) != 10 {
		t.Errorf("%d default colours, want 10", len(defaults))
	}
	// Two accounts given defaults must be told apart everywhere: no two
	// share a value.
	for i, a := range defaults {
		for _, b := range defaults[i+1:] {
			if a.Light == b.Light || a.Dark == b.Dark || a.Xterm == b.Xterm {
				t.Errorf("%s and %s share a value", a.Name, b.Name)
			}
		}
	}
	// In Named's order, without the ones taken and the ones not Default
	// (grey, navy and steel-blue come between blue and slate).
	var got []string
	seen := map[int]bool{}
	for {
		n, ok := NextDefault(func(c Colour) bool { return seen[c.Xterm] })
		if !ok {
			break
		}
		seen[n.Xterm] = true
		got = append(got, n.Name)
	}
	want := "blue slate teal green citron orange brown rose pink violet"
	if strings.Join(got, " ") != want {
		t.Errorf("NextDefault gives %v, want %s", got, want)
	}
}

func TestNameOf(t *testing.T) {
	for _, n := range Named {
		if got := NameOf(n.Colour); got != n.Name {
			t.Errorf("NameOf(%+v) = %q, want %q", n.Colour, got, n.Name)
		}
	}
	green, _ := ByName("green")
	upper := Colour{Light: "#23501B", Dark: "#A0D490", Xterm: green.Xterm}
	if got := NameOf(upper); got != "green" {
		t.Errorf("in upper case: %q", got)
	}
	// One value changed, the reserved colour, and a colour of the list
	// that has a name of Named with other values: none is a named colour.
	other := green
	other.Xterm = 34
	for _, c := range []Colour{other, Reserved, {}} {
		if got := NameOf(c); got != "" {
			t.Errorf("NameOf(%+v) = %q, want none", c, got)
		}
	}
	for _, p := range Palette {
		if got := NameOf(p.Colour); got != "" {
			t.Errorf("%s of the list is named %q", p.Name, got)
		}
	}
}

func TestByName(t *testing.T) {
	green := Colour{Light: "#23501b", Dark: "#a0d490", Xterm: 70}
	steel := Colour{Light: "#3b475e", Dark: "#bac7e3", Xterm: 110}
	grey := Colour{Light: "#474747", Dark: "#a8c7fa", Xterm: 250}
	for name, want := range map[string]Colour{
		"green": green, "Green": green, " GREEN\n": green,
		"steel-blue": steel, "steel blue": steel, "SteelBlue": steel, "steel_blue": steel,
		"steel": steel, " Steel ": steel,
		"grey": grey, "gray": grey, "Gray": grey,
	} {
		if got, ok := ByName(name); !ok || got != want {
			t.Errorf("ByName(%q) = %+v, %v; want %+v", name, got, ok, want)
		}
	}
	// red is a name of Palette only; the others are not names at all.
	for _, name := range []string{"", " ", "-", "red", "greens", "d75f00", "93", "#23501b", "ste", "steelb", "blue-steel"} {
		if got, ok := ByName(name); ok {
			t.Errorf("ByName(%q) = %+v, want none", name, got)
		}
	}
	for _, n := range Named {
		if got, ok := ByName(n.Name); !ok || got != n.Colour {
			t.Errorf("ByName(%q) = %+v, %v", n.Name, got, ok)
		}
	}
	if names := Names(); len(names) != len(Named) || names[0] != "blue" || names[3] != "steel-blue" {
		t.Errorf("Names() = %v", names)
	}
}

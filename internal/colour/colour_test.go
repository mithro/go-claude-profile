package colour

import (
	"fmt"
	"slices"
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

func TestPalette(t *testing.T) {
	var xterms []int
	for _, p := range Palette {
		xterms = append(xterms, p.Xterm)
		if err := p.Validate(); err != nil {
			t.Errorf("palette %d: %v", p.Xterm, err)
		}
	}
	if want := []int{141, 204, 220, 51, 170, 118}; !slices.Equal(xterms, want) {
		t.Errorf("palette xterms = %v, want %v", xterms, want)
	}
}

func TestFallbackStable(t *testing.T) {
	a := Fallback("me@example.com", nil)
	if b := Fallback(" ME@Example.com", nil); b != a {
		t.Errorf("case or space changed the fallback: %v vs %v", a, b)
	}
	if !slices.Contains(Palette, a) {
		t.Errorf("fallback %v is not in the palette", a)
	}
	seen := map[int]bool{}
	for i := range 50 {
		seen[Fallback(fmt.Sprintf("user%d@example.com", i), nil).Xterm] = true
	}
	if len(seen) < 3 {
		t.Errorf("50 emails used only %d palette entries", len(seen))
	}
}

func TestFallbackDisjoint(t *testing.T) {
	for _, p := range Palette {
		takenSets := map[string][]Colour{
			"same entry": {p},
			"same xterm": {{Light: "#010101", Dark: "#020202", Xterm: p.Xterm}},
			"same hex":   {{Light: strings.ToUpper(p.Dark), Dark: "#010101", Xterm: 17}},
		}
		for name, taken := range takenSets {
			for i := range 50 {
				got := Fallback(fmt.Sprintf("user%d@example.com", i), taken)
				if got.Xterm == p.Xterm {
					t.Fatalf("%s %d: fallback %v clashes with %v", name, p.Xterm, got, taken)
				}
			}
		}
	}
}

func TestFallbackAllTaken(t *testing.T) {
	if got := Fallback("me@example.com", Palette); !slices.Contains(Palette, got) {
		t.Errorf("fallback with every entry taken = %v", got)
	}
}

package config

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/mithro/go-claude-profile/internal/colour"
)

func TestLoadAccounts(t *testing.T) {
	f, err := Load(writeConfig(t, `{"accounts": ["me@example.com",
		{"email": "claude@example.com", "color": {"light": "#eb6834", "dark": "#f07a4a", "xterm": 208}},
		{"email": "claude@example.org"}]}`), "/home/u")
	if err != nil {
		t.Fatal(err)
	}
	want := []Account{
		{Email: "me@example.com"},
		{Email: "claude@example.com", Color: &colour.Colour{Light: "#eb6834", Dark: "#f07a4a", Xterm: 208}},
		{Email: "claude@example.org"},
	}
	if !reflect.DeepEqual([]Account(f.Accounts), want) {
		t.Errorf("Accounts = %+v, want %+v", f.Accounts, want)
	}
	if got, want := f.AccountEmails(), []string{"me@example.com", "claude@example.com", "claude@example.org"}; !reflect.DeepEqual(got, want) {
		t.Errorf("AccountEmails = %q, want %q", got, want)
	}
}

func TestIsUnknownField(t *testing.T) {
	_, unknown := Load(writeConfig(t, `{"x": 1}`), "/home/u")
	_, nested := Load(writeConfig(t, `{"accounts": [{"email": "a@example.com", "colour": {}}]}`), "/home/u")
	_, limit := Load(writeConfig(t, `{"session_limits": {"Nice": "1"}}`), "/home/u")
	for name, tc := range map[string]struct {
		err  error
		want bool
	}{
		"unknown": {unknown, true}, "nested": {nested, true}, "rewrapped": {errors.New("wrapped: " + unknown.Error()), true},
		"limit": {limit, false}, "nil": {nil, false},
	} {
		if got := IsUnknownField(tc.err); got != tc.want {
			t.Errorf("%s: IsUnknownField(%v) = %v", name, tc.err, got)
		}
	}
}

func TestLoadAccountsTrimmed(t *testing.T) {
	f, err := Load(writeConfig(t, `{"accounts": [" me@example.com ",
		{"email": "\tclaude@example.com", "color": {"light": "#eb6834", "dark": "#f07a4a", "xterm": 208}}]}`), "/home/u")
	if err != nil {
		t.Fatal(err)
	}
	if got, want := f.AccountEmails(), []string{"me@example.com", "claude@example.com"}; !reflect.DeepEqual(got, want) {
		t.Errorf("AccountEmails = %q, want %q", got, want)
	}
	if _, src := f.ColourFor(" Claude@Example.com\n"); src != ColourFromConfig {
		t.Errorf("ColourFor with spaces: source %q", src)
	}
	a, _ := f.ColourFor("me@example.com")
	if b, _ := f.ColourFor("  ME@example.com "); a != b {
		t.Errorf("fallback differs with spaces: %v vs %v", a, b)
	}
}

func TestUnknownField(t *testing.T) {
	_, err := Load(writeConfig(t, `{"display": {"modes": "auto"}}`), "/home/u")
	if key, ok := UnknownField(err); !ok || key != "modes" {
		t.Errorf("UnknownField(%v) = %q, %v", err, key, ok)
	}
	if key, ok := UnknownField(errors.New("x")); ok || key != "" {
		t.Errorf("UnknownField(x) = %q, %v", key, ok)
	}
}

// An account may not be given the colour reserved for accounts without one,
// in any of its three fields; the error names the account.
func TestLoadRefusesTheReservedColour(t *testing.T) {
	for name, tc := range map[string]struct {
		color, want string
	}{
		"the reserved colour": {`{"light": "#767676", "dark": "#767676", "xterm": 243}`, "xterm: 243"},
		"only the xterm":      {`{"light": "#eb6834", "dark": "#f07a4a", "xterm": 243}`, "xterm: 243"},
		"only light":          {`{"light": "#767676", "dark": "#f07a4a", "xterm": 208}`, "light: #767676"},
		"only dark":           {`{"light": "#eb6834", "dark": "#767676", "xterm": 208}`, "dark: #767676"},
	} {
		_, err := Load(writeConfig(t, `{"accounts": ["me@example.com", {"email": " Claude@Example.com", "color": `+tc.color+`}]}`), "/home/u")
		if err == nil {
			t.Errorf("%s: loaded", name)
			continue
		}
		for _, want := range []string{"accounts[1].color (Claude@Example.com)", tc.want, "reserved for accounts without a configured colour"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("%s: error %q does not contain %q", name, err, want)
			}
		}
	}
	// The neighbouring grey is an ordinary colour.
	if _, err := Load(writeConfig(t, `{"accounts": [{"email": "a@example.com", "color": {"light": "#6c6c6c", "dark": "#808080", "xterm": 244}}]}`), "/home/u"); err != nil {
		t.Errorf("xterm 244: %v", err)
	}
}

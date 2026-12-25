package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mithro/go-claude-profile/internal/colour"
)

var (
	orange = colour.Colour{Light: "#d75f00", Dark: "#dd7726", Xterm: 166}
	violet = colour.Colour{Light: "#8700ff", Dark: "#9926ff", Xterm: 93}
)

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// Only the account's entry changes: every key keeps its place and value,
// a bare email becomes an object, an object keeps its email as written.
func TestSetAccountColourKeepsTheFile(t *testing.T) {
	path, home := editConfig(t, editBefore)
	if err := SetAccountColour(path, home, "w@example.com", orange); err != nil {
		t.Fatal(err)
	}
	const want = `{
` + commentLine + `  "tmp_dir": "/x/tmp",
  "chromes": {
    "work": {
      "account": "w@example.com"
    },
    "disc": {
      "purpose": "discord",
      "account": "w@example.com",
      "hosts": ["discord.com"]
    },
    "home": {
      "account": "h@example.com"
    }
  },
  "accounts": [
    {
      "email": "w@example.com",
      "color": {
        "light": "#d75f00",
        "dark": "#dd7726",
        "xterm": 166
      }
    },
    {
      "email": "h@example.com",
      "color": {
        "light": "#eb6834",
        "dark": "#f07a4a",
        "xterm": 208
      }
    }
  ],
  "profiles": {
    "zed": {
      "account": "w@example.com",
      "chromes": ["work", "disc"]
    },
    "default": {
      "slice_limits": {
        "MemoryMax": "24G"
      }
    }
  },
  "display": {
    "mode": "auto",
    "vnc_display": 55
  }
}
`
	if got := readFile(t, path); got != want {
		t.Errorf("config.json:\n%s\nwant:\n%s", got, want)
	}
	if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != 0o640 {
		t.Errorf("mode: %v, %v, want 0640 kept", fi, err)
	}

	// An entry that has a colour gets the new one in the old one's place;
	// the account is found whatever the case and the space around it.
	if err := SetAccountColour(path, home, "  H@Example.COM ", violet); err != nil {
		t.Fatal(err)
	}
	want2 := strings.Replace(want, `"light": "#eb6834",
        "dark": "#f07a4a",
        "xterm": 208`, `"light": "#8700ff",
        "dark": "#9926ff",
        "xterm": 93`, 1)
	if got := readFile(t, path); got != want2 {
		t.Errorf("config.json:\n%s\nwant:\n%s", got, want2)
	}
	f, err := Load(path, home)
	if err != nil {
		t.Fatal(err)
	}
	if c, src := f.ColourFor("h@example.com"); c != violet || src != ColourFromConfig {
		t.Errorf("h: %+v from %s", c, src)
	}
	if c, src := f.ColourFor("w@example.com"); c != orange || src != ColourFromConfig {
		t.Errorf("w: %+v from %s", c, src)
	}
}

// Clearing leaves the account in the list, as a bare email, and touches
// no other entry.
func TestClearAccountColour(t *testing.T) {
	path, home := editConfig(t, `{"accounts": ["a@example.com", {"color": {"light": "#eb6834", "dark": "#f07a4a", "xterm": 208}, "email": "H@example.com"}, {"email": "c@example.com"}], "link_dir": "/x"}`)
	if err := ClearAccountColour(path, home, "h@EXAMPLE.com"); err != nil {
		t.Fatal(err)
	}
	const want = "{\n" + commentLine + "  \"accounts\": [\n    \"a@example.com\",\n    \"H@example.com\",\n    {\n      \"email\": \"c@example.com\"\n    }\n  ],\n  \"link_dir\": \"/x\"\n}\n"
	if got := readFile(t, path); got != want {
		t.Errorf("config.json:\n%s\nwant:\n%s", got, want)
	}
	// An account without a colour, and one that is not listed: nothing to
	// clear, and nothing is written.
	for _, email := range []string{"a@example.com", "c@example.com", "nobody@example.com", ""} {
		if err := ClearAccountColour(path, home, email); err == nil {
			t.Errorf("clearing %q succeeded", email)
		}
		if got := readFile(t, path); got != want {
			t.Errorf("clearing %q changed config.json:\n%s", email, got)
		}
	}
	// Set and clear again: the bare string comes back.
	if err := SetAccountColour(path, home, "a@example.com", orange); err != nil {
		t.Fatal(err)
	}
	if err := ClearAccountColour(path, home, "a@example.com"); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, path); got != want {
		t.Errorf("after set and clear:\n%s\nwant:\n%s", got, want)
	}
}

// An account that is not in the list is added at its end; a file, or a
// list, that is not there is made.
func TestSetAccountColourAddsTheAccount(t *testing.T) {
	const entry = "    {\n      \"email\": \"me@example.com\",\n      \"color\": {\n        \"light\": \"#d75f00\",\n        \"dark\": \"#dd7726\",\n        \"xterm\": 166\n      }\n    }\n"
	home := t.TempDir()
	path := filepath.Join(home, ".config", "claude-profile", "config.local.json")
	if err := SetAccountColour(path, home, " me@example.com ", orange); err != nil {
		t.Fatal(err)
	}
	want := "{\n" + commentLine + "  \"accounts\": [\n" + entry + "  ]\n}\n"
	if got := readFile(t, path); got != want {
		t.Errorf("a new config.json:\n%s\nwant:\n%s", got, want)
	}
	if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != 0o644 {
		t.Errorf("a new config.json: %v, %v, want mode 0644", fi, err)
	}

	for body, want := range map[string]string{
		`{"link_dir": "/x"}`:                   "{\n" + commentLine + "  \"link_dir\": \"/x\",\n  \"accounts\": [\n" + entry + "  ]\n}\n",
		`{"accounts": [], "link_dir": "/x"}`:   "{\n" + commentLine + "  \"accounts\": [\n" + entry + "  ],\n  \"link_dir\": \"/x\"\n}\n",
		`{"accounts": null, "link_dir": "/x"}`: "{\n" + commentLine + "  \"accounts\": [\n" + entry + "  ],\n  \"link_dir\": \"/x\"\n}\n",
		`{"Accounts": ["a@example.com"]}`:      "{\n" + commentLine + "  \"Accounts\": [\n    \"a@example.com\",\n" + entry + "  ]\n}\n",
		`{"_comment": "mine", "accounts": [{"Email": "ME@example.com", "Color": null}]}`: "{\n" + commentLine +
			"  \"accounts\": [\n" + strings.NewReplacer(`"email": "me@`, `"Email": "ME@`, `"color"`, `"Color"`).Replace(entry) + "  ]\n}\n",
	} {
		path, home := editConfig(t, body)
		if err := SetAccountColour(path, home, "me@example.com", orange); err != nil {
			t.Fatalf("%s: %v", body, err)
		}
		if got := readFile(t, path); got != want {
			t.Errorf("%s became:\n%s\nwant:\n%s", body, got, want)
		}
	}
}

// What Load would refuse is refused before anything is written, and so is
// the colour reserved for accounts without one, and a light or dark value
// that looks like it.
func TestSetAccountColourRefusals(t *testing.T) {
	path, home := editConfig(t, editBefore)
	before := readFile(t, path)
	for name, tc := range map[string]struct {
		email string
		c     colour.Colour
		want  string
	}{
		"no email":       {"  ", orange, "email"},
		"reserved xterm": {"w@example.com", colour.Colour{Light: "#d75f00", Dark: "#dd7726", Xterm: 243}, "reserved"},
		"reserved light": {"w@example.com", colour.Colour{Light: "#767676", Dark: "#dd7726", Xterm: 166}, "reserved"},
		"reserved dark":  {"w@example.com", colour.Colour{Light: "#d75f00", Dark: "#767676", Xterm: 166}, "reserved"},
		"near light":     {"w@example.com", colour.Colour{Light: "#777777", Dark: "#dd7726", Xterm: 100}, "light: #777777 looks like #767676, the colour reserved for accounts without one"},
		"near dark":      {"w@example.com", colour.Colour{Light: "#d75f00", Dark: "#747474", Xterm: 166}, "dark: #747474 looks like #767676"},
		"xterm 7":        {"w@example.com", colour.Colour{Light: "#d75f00", Dark: "#dd7726", Xterm: 7}, "xterm"},
		"bad light":      {"w@example.com", colour.Colour{Light: "d75f00", Dark: "#dd7726", Xterm: 166}, "light"},
		"no dark":        {"new@example.com", colour.Colour{Light: "#d75f00", Xterm: 166}, "dark"},
	} {
		err := SetAccountColour(path, home, tc.email, tc.c)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, want an error with %q", name, err, tc.want)
		}
		if got := readFile(t, path); got != before {
			t.Errorf("%s: config.json was changed:\n%s", name, got)
		}
	}
	// accounts that is not a list, and a file that does not load.
	for _, body := range []string{`{"accounts": "a@example.com"}`, `{"accounts": ["a@example.com"], "nope": 1}`, `{"accounts": [{"email": "a@example.com", "email": "b@example.com"}]}`} {
		path, home := editConfig(t, body)
		if err := SetAccountColour(path, home, "a@example.com", orange); err == nil {
			t.Errorf("%s: no error", body)
		}
		if got := readFile(t, path); got != body {
			t.Errorf("%s was changed:\n%s", body, got)
		}
	}
}

func TestSetAccountColourWritesThroughASymlink(t *testing.T) {
	home := t.TempDir()
	real := filepath.Join(home, "dotfiles", "config.local.json")
	if err := os.MkdirAll(filepath.Dir(real), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(real, []byte(`{"accounts": ["a@example.com"]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(home, ".config", "claude-profile", "config.local.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, path); err != nil {
		t.Fatal(err)
	}
	if err := SetAccountColour(path, home, "a@example.com", orange); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Lstat(path); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Errorf("config.json is no longer a symlink: %v, %v", fi, err)
	}
	if got := readFile(t, real); !strings.Contains(got, `"xterm": 166`) {
		t.Errorf("the file the link leads to:\n%s", got)
	}
}

// A file written by hand may hold a light or dark value that looks like
// the reserved one: Load takes it, as it did before the command refused
// to write one, and the account's other values can still be changed.
func TestLoadAcceptsANearReservedColourWrittenByHand(t *testing.T) {
	path, home := editConfig(t, `{"accounts": [{"email": "a@example.com", "color": {"light": "#777777", "dark": "#747474", "xterm": 100}}]}`)
	f, err := Load(path, home)
	if err != nil {
		t.Fatal(err)
	}
	if c, src := f.ColourFor("a@example.com"); c != (colour.Colour{Light: "#777777", Dark: "#747474", Xterm: 100}) || src != ColourFromConfig {
		t.Errorf("%+v (%s)", c, src)
	}
	if err := ClearAccountColour(path, home, "a@example.com"); err != nil {
		t.Errorf("clearing it: %v", err)
	}
}

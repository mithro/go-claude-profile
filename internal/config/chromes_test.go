package config

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/mithro/go-claude-profile/internal/colour"
)

// specExample is the example config from the claude-chrome design.
const specExample = `{
  "accounts": [
    "me@example.com",
    {"email": "claude@example.com",
     "color": {"light": "#eb6834", "dark": "#f07a4a", "xterm": 208}},
    {"email": "claude@example.org",
     "color": {"light": "#2a78d6", "dark": "#3987e5", "xterm": 39}}
  ],
  "profiles": {
    "default": {"account": "claude@example.com",
                "chromes": ["claude-example-com", "discord"]},
    "work":    {"account": "claude@example.com",
                "chromes": ["claude-example-com"]}
  },
  "chromes": {
    "claude-example-com": {"account": "claude@example.com"},
    "discord": {"purpose": "discord", "account": "claude@example.com",
                "hosts": ["discord.com", "discordapp.com", "discord.gg"],
                "home": "https://discord.com/channels/@me"}
  },
  "display": {"mode": "auto", "limits": {"CPUQuota": "25%", "MemoryMax": "2G"}}
}`

func TestLoadChromesExample(t *testing.T) {
	f, err := Load(writeConfig(t, specExample), "/home/u")
	if err != nil {
		t.Fatal(err)
	}
	if got := f.ChromeNames(); !reflect.DeepEqual(got, []string{"claude-example-com", "discord"}) {
		t.Errorf("ChromeNames = %q", got)
	}
	if k := f.Chromes["claude-example-com"].Kind(); k != ChromeAccount {
		t.Errorf("account Chrome kind = %q", k)
	}
	d := f.Chromes["discord"]
	if d.Kind() != ChromePurpose || d.Purpose != "discord" || len(d.Hosts) != 3 || d.Home != "https://discord.com/channels/@me" {
		t.Errorf("discord = %+v", d)
	}
	if got := f.ProfileChromes("default"); !reflect.DeepEqual(got, []string{"claude-example-com", "discord"}) {
		t.Errorf("ProfileChromes(default) = %q", got)
	}
	if got := f.ProfileChromes("nobody"); got == nil || len(got) != 0 {
		t.Errorf("ProfileChromes(nobody) = %#v, want an empty non-nil list", got)
	}
	if f.Display.Mode != "auto" || f.Display.Limits["CPUQuota"] != "25%" || f.Display.VNCDisplay != nil {
		t.Errorf("Display = %+v", f.Display)
	}
}

func TestLoadDisplayDefaults(t *testing.T) {
	f, err := Load(writeConfig(t, `{"display": {"vnc_display": 51}}`), "/home/u")
	if err != nil {
		t.Fatal(err)
	}
	if f.Display.Mode != DisplayAuto || f.Display.VNCDisplay == nil || *f.Display.VNCDisplay != 51 {
		t.Errorf("Display = %+v", f.Display)
	}
	f, err = Load(writeConfig(t, `{}`), "/home/u")
	if err != nil {
		t.Fatal(err)
	}
	if f.Display.Mode != DisplayAuto {
		t.Errorf("default mode = %q", f.Display.Mode)
	}
	for _, mode := range []string{"xephyr", "vnc"} {
		if _, err := Load(writeConfig(t, `{"display": {"mode": "`+mode+`"}}`), "/home/u"); err != nil {
			t.Errorf("mode %s: %v", mode, err)
		}
	}
}

func TestUserDataDir(t *testing.T) {
	acct := Chrome{Account: "claude@example.com"}
	purp := Chrome{Account: "claude@example.com", Purpose: "discord"}
	if got := acct.UserDataDir("/home/u", "claude-example-com"); got != "/home/u/.config/chrome-nested-claude-example-com" {
		t.Errorf("account Chrome dir = %q", got)
	}
	if got := purp.UserDataDir("/home/u", "discord"); got != "/home/u/.config/chrome-purpose-discord" {
		t.Errorf("purpose Chrome dir = %q", got)
	}
}

func TestLoadChromesRejects(t *testing.T) {
	chrome := func(body string) string { return `{"chromes": {"x": ` + body + `}}` }
	purpose := func(extra string) string {
		return chrome(`{"purpose": "p", "account": "a@example.com", ` + extra + `}`)
	}
	cases := map[string]struct{ body, want string }{
		"name":             {`{"chromes": {"Bad": {"account": "a@example.com"}}}`, `chromes: invalid Chrome name "Bad": use lower-case letters, digits and dashes`},
		"name dot":         {`{"chromes": {"a.b": {"account": "a@example.com"}}}`, `chromes: invalid Chrome name "a.b"`},
		"blank account":    {chrome(`{"account": "  "}`), "chromes.x: account is required"},
		"account colour":   {chrome(`{"account": "a@example.com", "color": {"light": "#000000", "dark": "#ffffff", "xterm": 20}}`), "chromes.x: color is only for a purpose Chrome"},
		"home off hosts":   {purpose(`"hosts": ["discord.com"], "home": "https://notdiscord.com/"`), `chromes.x: home "https://notdiscord.com/" is not on one of its hosts`},
		"home other host":  {purpose(`"hosts": ["a.com", "b.com"], "home": "https://c.com/"`), `chromes.x: home "https://c.com/" is not on one of its hosts (a.com, b.com)`},
		"home parent host": {purpose(`"hosts": ["www.a.com"], "home": "https://a.com/"`), `is not on one of its hosts`},
		"no account":       {chrome(`{}`), "chromes.x: account is required"},
		"purpose no acct":  {chrome(`{"purpose": "p"}`), "chromes.x: account is required"},
		"hosts no purpose": {chrome(`{"account": "a@example.com", "hosts": ["a.com"]}`), "chromes.x: hosts and home need purpose"},
		"home no purpose":  {chrome(`{"account": "a@example.com", "home": "https://a.com/"}`), "chromes.x: hosts and home need purpose"},
		"purpose name":     {chrome(`{"purpose": "Discord", "account": "a@example.com"}`), `chromes.x: invalid purpose "Discord"`},
		"purpose twice": {`{"chromes": {"b": {"purpose": "d", "account": "a@example.com"}, "a": {"purpose": "d", "account": "a@example.com"}}}`,
			`chromes: purpose "d" of a@example.com is used by both a and b`},
		"purpose twice, case": {`{"chromes": {"b": {"purpose": "d", "account": "A@Example.com"}, "a": {"purpose": "d", "account": "a@example.com"}}}`,
			`an account has one Chrome per purpose`},
		"hosts empty":   {purpose(`"hosts": []`), "chromes.x: hosts is empty"},
		"color":         {purpose(`"color": {"light": "#fff", "dark": "#000000", "xterm": 20}`), "chromes.x.color: light"},
		"color missing": {purpose(`"color": {"light": "#ffffff", "dark": "#000000"}`), "chromes.x.color: xterm"},
		"unknown key":   {chrome(`{"account": "a@example.com", "colour": {}}`), `unknown field "colour"`},
		"profile chrome unknown": {`{"profiles": {"w": {"chromes": ["nope"]}}}`,
			`profiles.w.chromes: no Chrome named "nope" in chromes`},
		"profile chrome twice": {`{"chromes": {"a": {"account": "a@example.com"}}, "profiles": {"w": {"chromes": ["a", "a"]}}}`,
			`profiles.w.chromes: "a" is listed twice`},
		"display mode":     {`{"display": {"mode": "x11"}}`, `display.mode: "x11" is not one of auto, xephyr, vnc`},
		"display limits":   {`{"display": {"limits": {"Nice": "1"}}}`, `display.limits: "Nice" is not one of`},
		"display limit":    {`{"display": {"limits": {"MemoryMax": ""}}}`, `display.limits: invalid value`},
		"vnc low":          {`{"display": {"vnc_display": -1}}`, "display.vnc_display: -1 is not from 0 to 99"},
		"vnc high":         {`{"display": {"vnc_display": 100}}`, "display.vnc_display: 100 is not from 0 to 99"},
		"display unknown":  {`{"display": {"modes": "auto"}}`, `unknown field "modes"`},
		"display not obj":  {`{"display": "auto"}`, "cannot unmarshal"},
		"chromes not list": {`{"profiles": {"w": {"chromes": "a"}}}`, "cannot unmarshal"},
	}
	for _, h := range []string{"https://a.com", "a.com:443", "a.com/x", "*.a.com", "A.com", "", "-a.com", "a..com", "a.com.", "a_b.com", strings.Repeat("a", 64) + ".com",
		// A dotted name with a letter-initial top-level label, as nested_chrome.py
		// required: no single labels, IP literals or localhost.
		"localhost", "com", "127.0.0.1", "10.0.0.1", "a.1com", "a.c", "a.com-"} {
		cases["host "+h] = struct{ body, want string }{purpose(`"hosts": ["ok.example.com", "` + h + `"]`), fmt.Sprintf("chromes.x: hosts: %q is not a bare host name", h)}
	}
	for _, u := range []string{"http://a.com/", "a.com", "https:///x", "https://u@example.com/", "://x"} {
		cases["home "+u] = struct{ body, want string }{purpose(`"home": "` + u + `"`), fmt.Sprintf("chromes.x: home %q is not an https URL", u)}
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := Load(writeConfig(t, tc.body), "/home/u")
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want it to contain %q", err, tc.want)
			}
		})
	}
}

func TestLoadChromesAccepts(t *testing.T) {
	for name, body := range map[string]string{
		"purpose Chrome with colour": `{"chromes": {"p": {"purpose": "p", "account": "a@example.com", "color": {"light": "#000000", "dark": "#ffffff", "xterm": 20}}}}`,
		"Chrome named tmp":           `{"chromes": {"tmp": {"account": "a@example.com"}}}`,
		"home on a host":             `{"chromes": {"p": {"purpose": "p", "account": "a@example.com", "hosts": ["discord.com"], "home": "https://discord.com/channels/@me"}}}`,
		"home on a subdomain":        `{"chromes": {"p": {"purpose": "p", "account": "a@example.com", "hosts": ["a.com", "discord.com"], "home": "https://WWW.Discord.com:443/x"}}}`,
		"home without hosts":         `{"chromes": {"p": {"purpose": "p", "account": "a@example.com", "home": "https://anywhere.example.com/"}}}`,
		"home on a base host":        `{"chromes": {"p": {"purpose": "p", "account": "a@example.com", "hosts": ["discord.com"], "home": "https://claude.ai/new"}}}`,
		"purpose, no limit":          `{"chromes": {"p": {"purpose": "p", "account": "a@example.com"}}}`,
		"host forms":                 `{"chromes": {"p": {"purpose": "p", "account": "a@example.com", "hosts": ["a-b.example.com", "x1.y2.z3", "a.co", "1.example.com"]}}}`,
		"same Chrome, two profiles":  `{"chromes": {"a": {"account": "a@example.com"}}, "profiles": {"v": {"chromes": ["a"]}, "w": {"chromes": ["a"]}}}`,
	} {
		if _, err := Load(writeConfig(t, body), "/home/u"); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestColourFor(t *testing.T) {
	f, err := Load(writeConfig(t, specExample), "/home/u")
	if err != nil {
		t.Fatal(err)
	}
	c, src := f.ColourFor("Claude@Example.com")
	if src != "config" || c != (colour.Colour{Light: "#eb6834", Dark: "#f07a4a", Xterm: 208}) {
		t.Errorf("ColourFor(claude@) = %v, %q", c, src)
	}
	// Every account without a configured colour has the one reserved
	// colour: listed without a colour, or not listed at all.
	for _, email := range []string{"me@example.com", " ME@Example.com ", "nobody@example.net", ""} {
		if c, src := f.ColourFor(email); src != "fallback" || c != colour.Reserved {
			t.Errorf("ColourFor(%q) = %v, %q, want the reserved colour as a fallback", email, c, src)
		}
	}
	// So does a Chrome of such an account; a Chrome of a configured account
	// has that account's colour.
	f, err = Load(writeConfig(t, `{"accounts": [{"email": "a@example.com", "color": {"light": "#eb6834", "dark": "#f07a4a", "xterm": 208}}],
		"chromes": {"a": {"account": "a@example.com"}, "b": {"account": "b@example.com"}}}`), "/home/u")
	if err != nil {
		t.Fatal(err)
	}
	if got := f.ChromeColour("b"); got != colour.Reserved {
		t.Errorf("ChromeColour(b) = %v, want the reserved colour", got)
	}
	if got := f.ChromeColour("a"); got.Xterm != 208 {
		t.Errorf("ChromeColour(a) = %v", got)
	}
}

func TestChromeAccountTrimmed(t *testing.T) {
	f, err := Load(writeConfig(t, `{"chromes": {"a": {"account": " a@example.com\t"}}}`), "/home/u")
	if err != nil {
		t.Fatal(err)
	}
	if got := f.Chromes["a"].Account; got != "a@example.com" {
		t.Errorf("Account = %q", got)
	}
}

func TestChromeCDP(t *testing.T) {
	f, err := Load(writeConfig(t, `{"chromes": {"a": {"account": "a@example.com", "cdp": true},
		"p": {"purpose": "p", "account": "a@example.com", "cdp": true}, "b": {"account": "a@example.com"}}}`), "/home/u")
	if err != nil {
		t.Fatal(err)
	}
	if !f.Chromes["a"].CDP || !f.Chromes["p"].CDP || f.Chromes["b"].CDP {
		t.Errorf("chromes = %+v", f.Chromes)
	}
	if _, err := Load(writeConfig(t, `{"chromes": {"a": {"account": "a@example.com", "cdp": "yes"}}}`), "/home/u"); err == nil {
		t.Error(`"cdp": "yes" accepted`)
	}
}

func TestChromeProfileName(t *testing.T) {
	for _, tc := range []struct {
		c    Chrome
		want string
	}{
		{Chrome{Account: "me@example.com"}, "Generic · me@example.com"},
		{Chrome{Account: "me@example.com", Purpose: "discord"}, "Discord · me@example.com"},
		{Chrome{Account: "me@example.com", Purpose: "google-docs"}, "Google Docs · me@example.com"},
		{Chrome{Account: "claude@example.org", CDP: true}, "CDP · claude@example.org"},
		{Chrome{Account: "me@example.com", Purpose: "discord", CDP: true}, "Discord CDP · me@example.com"},
		{Chrome{Account: "Me@Example.com"}, "Generic · Me@Example.com"},
		{Chrome{Purpose: "discord"}, "Discord"}, // no account (#13): the usage only
		{Chrome{}, "Generic"},
	} {
		if got := tc.c.ProfileName(); got != tc.want {
			t.Errorf("%+v: ProfileName() = %q, want %q", tc.c, got, tc.want)
		}
	}
}

// Two accounts may each have their own Chrome for one purpose.
func TestPurposePerAccount(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.local.json")
	os.WriteFile(path, []byte(`{"chromes": {
		"discord": {"purpose": "discord", "account": "a@example.com", "hosts": ["discord.com"], "home": "https://discord.com/x",
			"color": {"light": "#5865f2", "dark": "#5865f2", "xterm": 63}},
		"work": {"account": "b@example.org"}}}`), 0o644)
	f, err := Load(path, dir)
	if err != nil {
		t.Fatal(err)
	}
	if n, ok := f.PurposeChrome("discord", "A@example.com"); !ok || n != "discord" {
		t.Errorf("a's: %q %v", n, ok)
	}
	if _, ok := f.PurposeChrome("discord", "b@example.org"); ok {
		t.Error("b has none yet")
	}
	if _, ok := f.PurposeChrome("", "b@example.org"); ok {
		t.Error("an account Chrome is no purpose Chrome")
	}
	name := OwnChromeName("discord", " B@Example.org ")
	if name != "discord-b-example-org" {
		t.Fatalf("name %q", name)
	}
	tmpl := f.Chromes["discord"]
	c := Chrome{Purpose: "discord", Account: "b@example.org", Hosts: tmpl.Hosts, Home: tmpl.Home}
	if err := AddChrome(path, dir, name, c); err != nil {
		t.Fatal(err)
	}
	// Again: nothing changes, and no error.
	before, _ := os.ReadFile(path)
	if err := AddChrome(path, dir, name, c); err != nil {
		t.Fatal(err)
	}
	if after, _ := os.ReadFile(path); string(after) != string(before) {
		t.Errorf("a second add changed the file:\n%s", after)
	}
	f, err = Load(path, dir)
	if err != nil {
		t.Fatal(err)
	}
	got := f.Chromes[name]
	if got.Account != "b@example.org" || got.Purpose != "discord" || !slices.Equal(got.Hosts, []string{"discord.com"}) ||
		got.Home != "https://discord.com/x" || got.Color != nil {
		t.Errorf("added %+v", got)
	}
	if n, _ := f.PurposeChrome("discord", "b@example.org"); n != name {
		t.Errorf("b's is %q", n)
	}
	if got := f.PurposeChromes("discord"); !slices.Equal(got, []string{"discord", name}) {
		t.Errorf("all %v", got)
	}
	if got.UserDataDir("/h", name) != "/h/.config/chrome-purpose-discord-b-example-org" {
		t.Errorf("dir %q", got.UserDataDir("/h", name))
	}
	// A name that is taken by another Chrome is refused, and so is an
	// account Chrome.
	if err := AddChrome(path, dir, "work", c); err == nil || !strings.Contains(err.Error(), "already") {
		t.Errorf("taken name: %v", err)
	}
	if err := AddChrome(path, dir, "plain", Chrome{Account: "b@example.org"}); err == nil {
		t.Error("an account Chrome was added")
	}
	if err := AddChrome(path, dir, "Bad Name", c); err == nil {
		t.Error("a bad name was added")
	}
	// A second Chrome of the same purpose and account does not load, so
	// nothing is written.
	before, _ = os.ReadFile(path)
	if err := AddChrome(path, dir, "discord-2", c); err == nil || !strings.Contains(err.Error(), "one Chrome per purpose") {
		t.Errorf("second of the account: %v", err)
	}
	if after, _ := os.ReadFile(path); string(after) != string(before) {
		t.Error("a refused add changed the file")
	}
}

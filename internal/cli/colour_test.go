package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/mithro/go-claude-profile/internal/colour"
	"github.com/mithro/go-claude-profile/internal/config"
)

func (f *fixture) configPath() string {
	return filepath.Join(f.home, ".config", "claude-profile", "config.local.json")
}

// configText is config.json as it is, "" when there is none.
func (f *fixture) configText() string {
	f.t.Helper()
	data, err := os.ReadFile(f.configPath())
	if err != nil && !os.IsNotExist(err) {
		f.t.Fatal(err)
	}
	return string(data)
}

// colourOf is the colour config.json gives the account, and its source.
func (f *fixture) colourOf(email string) (colour.Colour, string) {
	f.t.Helper()
	cfg, err := config.Load(f.configPath(), f.home)
	if err != nil {
		f.t.Fatalf("config.json does not load: %v\n%s", err, f.configText())
	}
	return cfg.ColourFor(email)
}

// colourFixture has two profiles, and accounts in every state: listed
// bare, listed with a colour, in a profile only.
func colourFixture(t *testing.T) *fixture {
	t.Helper()
	f := newFixture(t)
	f.profile("home", "me@example.com")
	f.profile("work", "w@example.com")
	f.config(`{"link_dir": "/x",
  "accounts": ["me@example.com", {"email": "Other@example.com", "color": {"light": "#eb6834", "dark": "#f07a4a", "xterm": 208}}],
  "chromes": {"one": {"account": "me@example.com"}, "disc": {"purpose": "discord", "account": "me@example.com", "color": {"light": "#111111", "dark": "#222222", "xterm": 20}}}}`)
	return f
}

var (
	orange = colour.Colour{Light: "#d75f00", Dark: "#dd7726", Xterm: 166}
	xt93   = colour.Colour{Light: "#8700ff", Dark: "#9926ff", Xterm: 93}
)

func TestColourSetsFromOneValue(t *testing.T) {
	for name, tc := range map[string]struct {
		args []string
		want colour.Colour
	}{
		"hex":                    {[]string{"colour", "me@example.com", "d75f00"}, orange},
		"hex with its #":         {[]string{"colour", "me@example.com", "#D75F00"}, orange},
		"an xterm number":        {[]string{"colour", "me@example.com", "93"}, xt93},
		"the other spelling":     {[]string{"color", "me@example.com", "93"}, xt93},
		"the account's case":     {[]string{"colour", " ME@Example.com ", "93"}, xt93},
		"a hex of digits only":   {[]string{"colour", "me@example.com", "123456"}, colour.Colour{Light: "#123456", Dark: "#36526f", Xterm: 24}},
		"one value replaced":     {[]string{"colour", "me@example.com", "93", "--dark", "AABBCC"}, colour.Colour{Light: "#8700ff", Dark: "#aabbcc", Xterm: 93}},
		"flags first":            {[]string{"colour", "--xterm", "202", "--light=#101010", "me@example.com", "d75f00"}, colour.Colour{Light: "#101010", Dark: "#dd7726", Xterm: 202}},
		"a flag in the middle":   {[]string{"colour", "me@example.com", "--xterm", "202", "d75f00"}, colour.Colour{Light: "#d75f00", Dark: "#dd7726", Xterm: 202}},
		"all three, no VALUE":    {[]string{"colour", "me@example.com", "--light", "101010", "--dark", "202020", "--xterm", "99"}, colour.Colour{Light: "#101010", Dark: "#202020", Xterm: 99}},
		"--light makes the rest": {[]string{"colour", "me@example.com", "--light", "d75f00"}, orange},
		"--xterm makes the rest": {[]string{"colour", "me@example.com", "--xterm", "93"}, xt93},
		// The values of the xterm colours beside the reserved one are
		// far enough from it.
		"the grey above":     {[]string{"colour", "me@example.com", "244"}, colour.Colour{Light: "#808080", Dark: "#939393", Xterm: 244}},
		"the grey below":     {[]string{"colour", "me@example.com", "242", "--dark", "909090"}, colour.Colour{Light: "#6c6c6c", Dark: "#909090", Xterm: 242}},
		"VALUE in spaces":    {[]string{"colour", "me@example.com", " d75f00 "}, orange},
		"a number in spaces": {[]string{"colour", "me@example.com", "93\n"}, xt93},
		"after --":           {[]string{"colour", "--", "me@example.com", "93"}, xt93},
		"flags, then --":     {[]string{"colour", "--dark", "aabbcc", "me@example.com", "--", "93"}, colour.Colour{Light: "#8700ff", Dark: "#aabbcc", Xterm: 93}},
		"a made dark, given": {[]string{"colour", "me@example.com", "5e5e5e", "--dark", "8a8a8a"}, colour.Colour{Light: "#5e5e5e", Dark: "#8a8a8a", Xterm: 59}},
		// A name gives all three values: none is made from another.
		"a name":               {[]string{"colour", "me@example.com", "green"}, colour.Colour{Light: "#23501b", Dark: "#a0d490", Xterm: 70}},
		"a name, its case":     {[]string{"colour", "me@example.com", " Green "}, colour.Colour{Light: "#23501b", Dark: "#a0d490", Xterm: 70}},
		"a name of two words":  {[]string{"colour", "me@example.com", "Steel Blue"}, colour.Colour{Light: "#3b475e", Dark: "#bac7e3", Xterm: 110}},
		"its first word":       {[]string{"colour", "me@example.com", "Steel"}, colour.Colour{Light: "#3b475e", Dark: "#bac7e3", Xterm: 110}},
		"a name with a dash":   {[]string{"colour", "me@example.com", "steel-blue"}, colour.Colour{Light: "#3b475e", Dark: "#bac7e3", Xterm: 110}},
		"gray":                 {[]string{"colour", "me@example.com", "gray"}, colour.Colour{Light: "#474747", Dark: "#a8c7fa", Xterm: 250}},
		"a name, one replaced": {[]string{"colour", "me@example.com", "green", "--xterm", "34"}, colour.Colour{Light: "#23501b", Dark: "#a0d490", Xterm: 34}},
		"a name after --":      {[]string{"colour", "--", "me@example.com", "violet"}, colour.Colour{Light: "#513a7a", Dark: "#d4bbff", Xterm: 141}},
	} {
		t.Run(name, func(t *testing.T) {
			f := colourFixture(t)
			if code := f.run("claude-profile", tc.args...); code != exitOK {
				t.Fatalf("exit %d: %s", code, f.errb)
			}
			if got, src := f.colourOf("me@example.com"); got != tc.want || src != config.ColourFromConfig {
				t.Errorf("config.json has %+v (%s), want %+v", got, src, tc.want)
			}
			wantOut := "me@example.com: colour set\n" + strings.Join(colourLines(tc.want, false, false), "\n") + "\n"
			if f.out.String() != wantOut {
				t.Errorf("stdout %q, want %q", f.out, wantOut)
			}
			for _, want := range []string{"Written to ~/.config/claude-profile/config.local.json.", "The picker and list show it at once, the status line within half a minute (it caches the answer).\n",
				"A Chrome (this account's: one) takes it at its next start", "(claude-chrome stop NAME, then claude-chrome start NAME; other\nsessions may be using it).\n"} {
				if !strings.Contains(f.errb.String(), want) {
					t.Errorf("stderr lacks %q: %s", want, f.errb)
				}
			}
			if strings.Contains(f.errb.String(), "warning") || strings.Contains(f.errb.String(), "added") {
				t.Errorf("stderr: %s", f.errb)
			}
			// The rest of the file is as it was, the other account's
			// colour included, and the note on who writes it is first.
			text := f.configText()
			if got, _ := f.colourOf("other@example.com"); got.Xterm != 208 || !strings.Contains(text, `"link_dir": "/x"`) || !strings.Contains(text, `"email": "Other@example.com"`) || !f.commentFirst() {
				t.Errorf("config.json:\n%s", text)
			}
		})
	}
}

func TestColourNext(t *testing.T) {
	blue := colour.Colour{Light: "#0842a0", Dark: "#a8c7fa", Xterm: 33}
	teal := colour.Colour{Light: "#005049", Dark: "#74d7cb", Xterm: 43}
	t.Run("the first of them", func(t *testing.T) {
		f := colourFixture(t)
		if code := f.run("claude-profile", "colour", "me@example.com", "--next"); code != exitOK {
			t.Fatalf("exit %d: %s", code, f.errb)
		}
		if got, _ := f.colourOf("me@example.com"); got != blue {
			t.Errorf("config.json has %+v, want blue %+v", got, blue)
		}
		if want := "It is blue, the first of the named colours that no other account has.\n"; !strings.Contains(f.errb.String(), want) {
			t.Errorf("stderr lacks %q: %s", want, f.errb)
		}
		// Again: blue is its own, so it is still the first not another's.
		f.out.Reset()
		if code := f.run("claude-profile", "colour", "--next", "me@example.com"); code != exitOK || !strings.Contains(f.out.String(), "it already has this colour; nothing was changed") {
			t.Errorf("exit %d: %s%s", code, f.out, f.errb)
		}
	})
	t.Run("past the ones other accounts have, and the ones that are not default", func(t *testing.T) {
		f := colourFixture(t)
		// Another account has blue's terminal colour, a third has slate:
		// grey, navy and steel-blue, between them, are never given.
		f.config(`{"accounts": ["me@example.com",
  {"email": "a@example.com", "color": {"light": "#111111", "dark": "#222222", "xterm": 33}},
  {"email": "b@example.com", "color": {"light": "#39494c", "dark": "#b8cacd", "xterm": 109}}]}`)
		if code := f.run("claude-profile", "colour", "me@example.com", "--next"); code != exitOK {
			t.Fatalf("exit %d: %s", code, f.errb)
		}
		if got, _ := f.colourOf("me@example.com"); got != teal {
			t.Errorf("config.json has %+v, want teal %+v", got, teal)
		}
		if strings.Contains(f.errb.String(), "warning") {
			t.Errorf("stderr: %s", f.errb)
		}
	})
	t.Run("none left", func(t *testing.T) {
		f := colourFixture(t)
		var accounts []string
		for i, n := range colour.Named {
			if n.Default {
				accounts = append(accounts, fmt.Sprintf(`{"email": "a%d@example.com", "color": {"light": "%s", "dark": "%s", "xterm": %d}}`, i, n.Light, n.Dark, n.Xterm))
			}
		}
		before := `{"accounts": ["me@example.com", ` + strings.Join(accounts, ", ") + `]}`
		f.config(before)
		if code := f.run("claude-profile", "colour", "me@example.com", "--next"); code != exitFail {
			t.Fatalf("exit %d: %s", code, f.errb)
		}
		if want := "other accounts have every colour that --next gives: give one (claude-profile colour me@example.com VALUE)"; !strings.Contains(f.errb.String(), want) {
			t.Errorf("stderr lacks %q: %s", want, f.errb)
		}
		if f.configText() != before {
			t.Errorf("config.json was changed:\n%s", f.configText())
		}
	})
	for name, args := range map[string][]string{
		"with a VALUE": {"me@example.com", "green", "--next"},
		"with --light": {"me@example.com", "--next", "--light", "101010"},
		"with --xterm": {"me@example.com", "--next", "--xterm", "99"},
		"with --show":  {"me@example.com", "--next", "--show"},
		"with --clear": {"other@example.com", "--next", "--clear"},
	} {
		t.Run(name, func(t *testing.T) {
			f := colourFixture(t)
			before := f.configText()
			if code := f.run("claude-profile", append([]string{"colour"}, args...)...); code != exitUsage {
				t.Fatalf("exit %d: %s", code, f.errb)
			}
			if !strings.Contains(f.errb.String(), "--next stands alone") || f.configText() != before {
				t.Errorf("stderr: %s\nconfig.json:\n%s", f.errb, f.configText())
			}
		})
	}
}

func TestColourLines(t *testing.T) {
	c := colour.Colour{Light: "#d75f00", Dark: "#dd7726", Xterm: 166}
	if got := strings.Join(colourLines(c, false, true), "\n"); got != "  xterm  166    \n  light  #d75f00\n  dark   #dd7726" {
		t.Errorf("without swatches: %q", got)
	}
	if got := strings.Join(colourLines(c, true, false), "\n"); got != "  xterm  166      \x1b[48;5;166m      \x1b[0m\n  light  #d75f00\n  dark   #dd7726" {
		t.Errorf("with the terminal's 256 colours: %q", got)
	}
	want := "  xterm  166      \x1b[48;5;166m      \x1b[0m\n  light  #d75f00  \x1b[48;2;215;95;0m      \x1b[0m\n  dark   #dd7726  \x1b[48;2;221;119;38m      \x1b[0m"
	if got := strings.Join(colourLines(c, true, true), "\n"); got != want {
		t.Errorf("with truecolor: %q", got)
	}
}

// Without VALUE the flags change the colour the account has.
func TestColourFlagsChangeTheColourThereIs(t *testing.T) {
	f := colourFixture(t)
	if code := f.run("claude-profile", "colour", "other@example.com", "--dark", "f08a5a"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	if got, _ := f.colourOf("other@example.com"); got != (colour.Colour{Light: "#eb6834", Dark: "#f08a5a", Xterm: 208}) {
		t.Errorf("%+v", got)
	}
	if code := f.run("claude-profile", "colour", "--xterm", "202", "other@example.com"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	if got, _ := f.colourOf("other@example.com"); got != (colour.Colour{Light: "#eb6834", Dark: "#f08a5a", Xterm: 202}) {
		t.Errorf("%+v", got)
	}
	// The entry keeps the email as the file had it.
	if text := f.configText(); !strings.Contains(text, `"email": "Other@example.com"`) || strings.Contains(text, "other@example.com") {
		t.Errorf("config.json:\n%s", text)
	}
	if !strings.HasPrefix(f.out.String(), "Other@example.com: colour set\n") {
		t.Errorf("stdout: %s", f.out)
	}
}

func TestColourShow(t *testing.T) {
	f := colourFixture(t)
	before := f.configText()
	if code := f.run("claude-profile", "colour", "other@example.com", "--show"); code != exitOK ||
		f.out.String() != "Other@example.com: colour from the configuration\n  xterm  208    \n  light  #eb6834\n  dark   #f07a4a\n" || f.errb.Len() != 0 {
		t.Errorf("a configured account: %d %q %q", code, f.out, f.errb)
	}
	if code := f.run("claude-profile", "colour", "--show", "me@example.com"); code != exitOK ||
		f.out.String() != "me@example.com: no colour set; this is the colour reserved for accounts without one\n  xterm  243    \n  light  #767676\n  dark   #767676\n" || f.errb.Len() != 0 {
		t.Errorf("an account without a colour: %d %q %q", code, f.out, f.errb)
	}
	// In a profile, not in accounts: known. In neither: said.
	if code := f.run("claude-profile", "colour", "--show", "w@example.com"); code != exitOK || f.errb.Len() != 0 {
		t.Errorf("an account of a profile: %d %q", code, f.errb)
	}
	if code := f.run("claude-profile", "colour", "--show", "nobody@example.com"); code != exitOK || !strings.Contains(f.out.String(), "xterm  243") ||
		!strings.Contains(f.errb.String(), "warning: nobody@example.com is in no profile and not in accounts") {
		t.Errorf("an unknown account: %d %q %q", code, f.out, f.errb)
	}

	// --json: the entry list --json has for the account.
	for email, want := range map[string]accountOut{
		"other@example.com": {Email: "Other@example.com", Color: colour.Colour{Light: "#eb6834", Dark: "#f07a4a", Xterm: 208}, ColorSource: "config"},
		"me@example.com":    {Email: "me@example.com", Color: colour.Reserved, ColorSource: "fallback"},
	} {
		if code := f.run("claude-profile", "colour", email, "--show", "--json"); code != exitOK {
			t.Fatalf("--json %s: exit %d: %s", email, code, f.errb)
		}
		var got accountOut
		if err := json.Unmarshal(f.out.Bytes(), &got); err != nil || got != want {
			t.Errorf("--json %s: %+v, %v; want %+v\n%s", email, got, err, want, f.out)
		}
		for _, key := range []string{`"email"`, `"color"`, `"color_source"`, `"light"`, `"dark"`, `"xterm"`} {
			if !strings.Contains(f.out.String(), key) {
				t.Errorf("--json %s lacks %s: %s", email, key, f.out)
			}
		}
	}
	if f.run("claude-profile", "list", "--json"); !strings.Contains(f.out.String(), `"color_source": "config"`) {
		t.Errorf("list --json: %s", f.out)
	}
	if after := f.configText(); after != before {
		t.Errorf("--show changed config.json:\n%s", after)
	}
}

func TestColourClear(t *testing.T) {
	f := colourFixture(t)
	if code := f.run("claude-profile", "colour", "OTHER@example.com", "--clear"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	if got, src := f.colourOf("other@example.com"); got != colour.Reserved || src != config.ColourFromFallback {
		t.Errorf("after --clear: %+v (%s)", got, src)
	}
	// The account stays in the list, as its email alone.
	text := f.configText()
	if !strings.Contains(text, `"accounts": ["me@example.com", "Other@example.com"]`) || !f.commentFirst() || !strings.Contains(text, `"xterm": 20`) {
		t.Errorf("config.json:\n%s", text)
	}
	if !strings.HasPrefix(f.out.String(), "Other@example.com: colour removed; it now has the colour reserved for accounts without one\n  xterm  243") ||
		!strings.Contains(f.errb.String(), "Other@example.com stays in accounts.") || !strings.Contains(f.errb.String(), "A Chrome takes it at its next start") {
		t.Errorf("stdout %q\nstderr %q", f.out, f.errb)
	}
	// Nothing to clear: said, and nothing is written.
	for _, email := range []string{"other@example.com", "me@example.com", "w@example.com", "nobody@example.com"} {
		if code := f.run("claude-profile", "colour", "--clear", email); code != exitOK || !strings.Contains(f.errb.String(), "has no colour in the configuration: nothing was changed.") || f.out.Len() != 0 {
			t.Errorf("--clear %s again: %d %q %q", email, code, f.out, f.errb)
		}
		if after := f.configText(); after != text {
			t.Errorf("--clear %s rewrote config.json:\n%s", email, after)
		}
	}
}

// Every refusal is a usage error, says why, and leaves config.json as it
// was to the byte.
func TestColourRefusals(t *testing.T) {
	for name, tc := range map[string]struct {
		args []string
		want string
	}{
		"a name that is none":  {[]string{"me@example.com", "red"}, `VALUE: "red" is not a colour`},
		"the names are listed": {[]string{"me@example.com", "red"}, "or a name (blue, grey, navy, steel-blue, slate, teal, green, sage, citron, orange, brown, rose, mauve, pink, violet)"},
		"a name is no --light": {[]string{"me@example.com", "--light", "green"}, `--light`},
		"three hex digits":     {[]string{"me@example.com", "#fff"}, "is not a colour"},
		"five digits":          {[]string{"me@example.com", "12345"}, "is not a colour"},
		"seven hex digits":     {[]string{"me@example.com", "d75f001"}, "is not a colour"},
		"xterm 256":            {[]string{"me@example.com", "256"}, `"256" is not an xterm-256 colour number, 16 to 255`},
		"xterm 999":            {[]string{"me@example.com", "999"}, "is not an xterm-256 colour number"},
		"xterm 7":              {[]string{"me@example.com", "7"}, "7 is one of the terminal's own 16 colours"},
		"xterm 0":              {[]string{"me@example.com", "0"}, "0 is one of the terminal's own 16 colours"},
		"the reserved xterm":   {[]string{"me@example.com", "243"}, "xterm 243 and light #767676 are reserved for accounts without a configured colour: an account shown in it would look like one that has no colour"},
		"the reserved hex":     {[]string{"me@example.com", "767676"}, "xterm 243 and light #767676 are reserved for accounts without a configured colour"},
		"the reserved hex, #":  {[]string{"me@example.com", "#767676", "--xterm", "244"}, "light #767676 is reserved"},
		"reserved --xterm":     {[]string{"me@example.com", "d75f00", "--xterm", "243"}, "xterm 243 is reserved"},
		"reserved --dark":      {[]string{"me@example.com", "d75f00", "--dark", "#767676"}, "dark #767676 is reserved"},
		"reserved --light":     {[]string{"other@example.com", "--light", "767676"}, "light #767676 is reserved"},
		"nearest is reserved":  {[]string{"me@example.com", "777777"}, "the xterm-256 colour nearest to #777777 is 243, which is reserved"},
		"--light of it too":    {[]string{"me@example.com", "--light", "777777"}, "nearest to #777777 is 243"},
		// A light or dark that is not the reserved value and looks like it.
		"near grey, its own xterm": {[]string{"me@example.com", "777777", "--xterm", "100"},
			"light #777777 looks like #767676, the colour reserved for accounts without one: an account shown in it would look like one that has no colour. Choose another colour\n"},
		"near grey --light": {[]string{"other@example.com", "--light", "777777"}, "light #777777 looks like #767676, the colour reserved for accounts without one"},
		"near grey --dark":  {[]string{"other@example.com", "--dark", "#747474"}, "dark #747474 looks like #767676, the colour reserved for accounts without one: an account shown in it would look like one that has no colour. Choose another colour\n"},
		"near grey, tinted": {[]string{"me@example.com", "d75f00", "--light", "797676"}, "light #797676 looks like #767676"},
		"both near grey":    {[]string{"me@example.com", "93", "--light", "757575", "--dark", "787878"}, "light #757575 and dark #787878 look like #767676, the colour reserved for accounts without one"},
		"at the edge":       {[]string{"me@example.com", "93", "--dark", "7d7d7d"}, "dark #7d7d7d looks like #767676"},
		// The dark value the command makes: said, with the way out.
		"a made dark is reserved": {[]string{"me@example.com", "5e5e5e"},
			"dark #767676 is reserved for accounts without a configured colour: an account shown in it would look like one that has no colour. Choose another colour, or give the value for dark backgrounds with --dark HEX\n"},
		"a made dark is near": {[]string{"me@example.com", "59"},
			"dark #777777 looks like #767676, the colour reserved for accounts without one: an account shown in it would look like one that has no colour. Choose another colour, or give the value for dark backgrounds with --dark HEX\n"},
		"an empty VALUE": {[]string{"me@example.com", ""}, `VALUE: "" is not a colour`},
		"a blank VALUE":  {[]string{"me@example.com", "  "}, `VALUE: "  " is not a colour`},
		// After -- nothing is a flag.
		"--clear after --":           {[]string{"--", "other@example.com", "--clear"}, `VALUE: "--clear" is not a colour`},
		"--show after --":            {[]string{"other@example.com", "--", "--show"}, `VALUE: "--show" is not a colour`},
		"a flag after --":            {[]string{"--", "me@example.com", "93", "--xterm", "94"}, "at most one colour"},
		"-- as a flag's value":       {[]string{"me@example.com", "93", "--light", "--", "--clear"}, "--show and --clear each stand alone"},
		"bad --light":                {[]string{"me@example.com", "93", "--light", "blue"}, `--light: "blue" is not a hex colour`},
		"empty --dark":               {[]string{"me@example.com", "93", "--dark", ""}, `--dark: "" is not a hex colour`},
		"--xterm a hex":              {[]string{"me@example.com", "93", "--xterm", "d75f00"}, `--xterm: "d75f00" is not an xterm-256 colour number`},
		"--xterm 12":                 {[]string{"me@example.com", "d75f00", "--xterm", "12"}, "--xterm: 12 is one of the terminal's own"},
		"--xterm -1":                 {[]string{"me@example.com", "d75f00", "--xterm", "-1"}, "--xterm"},
		"--dark alone, no colour":    {[]string{"me@example.com", "--dark", "112233"}, "--dark alone does not make a colour"},
		"--clear and no account":     {[]string{"--clear"}, "an account (its email) and at most one colour are expected"},
		"--next and no account":      {[]string{"--next"}, "an account (its email) and at most one colour are expected"},
		"--xterm and no account":     {[]string{"--xterm", "93"}, "an account (its email) and at most one colour are expected"},
		"--json and no account":      {[]string{"--json"}, "--json goes with --show"},
		"--show --clear, no account": {[]string{"--show", "--clear"}, "--show and --clear each stand alone"},
		"--show --next, no account":  {[]string{"--show", "--next"}, "--next stands alone"},
		"--show --xterm, no account": {[]string{"--show", "--xterm", "93"}, "--show and --clear each stand alone"},
		"three words":                {[]string{"me@example.com", "93", "94"}, "at most one colour"},
		"--show and --clear":         {[]string{"me@example.com", "--show", "--clear"}, "--show and --clear each stand alone"},
		"--show with a colour":       {[]string{"me@example.com", "--show", "93"}, "--show and --clear each stand alone"},
		"--clear with a colour":      {[]string{"other@example.com", "93", "--clear"}, "--show and --clear each stand alone"},
		"--clear with a flag":        {[]string{"other@example.com", "--clear", "--xterm", "93"}, "--show and --clear each stand alone"},
		"--json alone":               {[]string{"me@example.com", "--json"}, "--json goes with --show"},
		"--json with a colour":       {[]string{"me@example.com", "93", "--json"}, "--json goes with --show"},
		"not an email":               {[]string{"nobody", "93"}, `"nobody" is not an account's email address`},
		"two @":                      {[]string{"a@b@c", "93"}, "is not an account's email address"},
		"a profile":                  {[]string{"home", "93"}, `"home" is a profile, and a colour belongs to an account: claude-profile colour me@example.com`},
		"an empty account":           {[]string{"", "93"}, "is not an account's email address"},
		"an unknown flag":            {[]string{"me@example.com", "--hex", "d75f00"}, "flag provided but not defined: -hex"},
		// No terminal here (go test's stdin is none): the list cannot
		// be shown, so a colour must be given.
		"nothing, and no terminal": {[]string{"me@example.com"}, "give a colour (VALUE, --next, or --light, --dark, --xterm), --show or --clear: the list of colours to choose from needs a terminal, and stdin is not a terminal"},
	} {
		t.Run(name, func(t *testing.T) {
			f := colourFixture(t)
			before := f.configText()
			code := f.run("claude-profile", append([]string{"colour"}, tc.args...)...)
			if code != exitUsage || !strings.Contains(f.errb.String(), tc.want) {
				t.Errorf("exit %d, want %d, with %q: %s", code, exitUsage, tc.want, f.errb)
			}
			if f.out.Len() != 0 {
				t.Errorf("stdout: %q", f.out)
			}
			if after := f.configText(); after != before {
				t.Errorf("config.json was changed:\n%s", after)
			}
		})
	}
}

// The list opens where the picker would, and nowhere else.
func TestColourWithoutAValueNeedsThePickersTerminal(t *testing.T) {
	for name, tc := range map[string]struct {
		set  func(f *fixture)
		want string
	}{
		"TERM unset":  {func(f *fixture) { f.d.StdinTTY = func() bool { return true } }, "TERM is not set"},
		"TERM dumb":   {func(f *fixture) { f.d.StdinTTY = func() bool { return true }; f.d.Env["TERM"] = "dumb" }, "TERM is dumb"},
		"no terminal": {func(f *fixture) { f.d.StdinTTY = func() bool { return true }; f.d.Env["TERM"] = "xterm" }, "there is no terminal"},
	} {
		f := colourFixture(t)
		tc.set(f)
		before := f.configText()
		if code := f.run("claude-profile", "colour", "me@example.com"); code != exitUsage || !strings.Contains(f.errb.String(), "needs a terminal, and "+tc.want) ||
			!strings.Contains(f.errb.String(), "usage: claude-profile colour [ACCOUNT] [VALUE | --next | --show | --clear]") {
			t.Errorf("%s: exit %d: %s", name, code, f.errb)
		}
		if f.configText() != before {
			t.Errorf("%s: config.json was changed", name)
		}
	}
}

func TestColourOfAnAccountThatIsNotListed(t *testing.T) {
	// In a profile, not in accounts.
	f := colourFixture(t)
	if code := f.run("claude-profile", "colour", "W@example.com", "93"); code != exitOK || !strings.Contains(f.errb.String(), "w@example.com was not in accounts: it was added there, to hold the colour.") {
		t.Errorf("exit %d: %s", code, f.errb)
	}
	if got, _ := f.colourOf("w@example.com"); got != xt93 || !strings.Contains(f.configText(), `"email": "w@example.com"`) {
		t.Errorf("%+v\n%s", got, f.configText())
	}
	// In neither: allowed, and said.
	if code := f.run("claude-profile", "colour", "new@example.com", "d75f00"); code != exitOK ||
		!strings.Contains(f.errb.String(), "new@example.com is in no profile and was not in accounts: it was added to accounts, which makes it one the picker and list show.\n"+
			"The picker and list show it at once, the status line within half a minute (it caches the answer).\n") {
		t.Errorf("exit %d: %s", code, f.errb)
	}
	if got, _ := f.colourOf("new@example.com"); got != orange {
		t.Errorf("%+v", got)
	}
	if f.run("claude-profile", "list", "--json"); !strings.Contains(f.out.String(), `"new@example.com"`) {
		t.Errorf("list --json does not show the new account: %s", f.out)
	}
	// No Chrome of the account to name.
	if strings.Contains(f.errb.String(), "this account's") {
		t.Errorf("stderr: %s", f.errb)
	}
}

// With no config.json the command makes one.
func TestColourWithoutAConfigFile(t *testing.T) {
	f := newFixture(t)
	f.profile("home", "me@example.com")
	if code := f.run("claude-profile", "colour", "me@example.com", "166"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	want := "{\n  \"_comment\": " + strconv.Quote(config.ManagedComment) + ",\n  \"accounts\": [\n    {\n      \"email\": \"me@example.com\",\n      \"color\": {\n        \"light\": \"#d75f00\",\n        \"dark\": \"#dd7726\",\n        \"xterm\": 166\n      }\n    }\n  ]\n}\n"
	if got := f.configText(); got != want {
		t.Errorf("config.json:\n%s\nwant:\n%s", got, want)
	}
}

// A colour another account has is allowed, and warned of by name.
func TestColourAnotherAccountHas(t *testing.T) {
	for name, tc := range map[string]struct {
		args []string
		want string
	}{
		"its xterm": {[]string{"me@example.com", "208"}, "warning: Other@example.com has the same xterm colour (208): the two accounts will look alike there"},
		"its light": {[]string{"me@example.com", "EB6834"}, "warning: Other@example.com has the same light colour (#eb6834)"},
		"its dark":  {[]string{"me@example.com", "93", "--dark", "f07a4a"}, "warning: Other@example.com has the same dark colour (#f07a4a)"},
	} {
		f := colourFixture(t)
		if code := f.run("claude-profile", append([]string{"colour"}, tc.args...)...); code != exitOK || !strings.Contains(f.errb.String(), tc.want) {
			t.Errorf("%s: exit %d: %s", name, code, f.errb)
		}
		if _, src := f.colourOf("me@example.com"); src != config.ColourFromConfig {
			t.Errorf("%s: not written", name)
		}
	}
	// A purpose Chrome's own colour is not an account's.
	f := colourFixture(t)
	if code := f.run("claude-profile", "colour", "me@example.com", "20"); code != exitOK || strings.Contains(f.errb.String(), "warning") {
		t.Errorf("exit %d: %s", code, f.errb)
	}
}

func TestColourTheAccountAlreadyHas(t *testing.T) {
	f := colourFixture(t)
	before := f.configText() // not yet in the layout a write gives
	if code := f.run("claude-profile", "colour", "other@example.com", "EB6834", "--dark", "f07a4a", "--xterm", "208"); code != exitOK ||
		!strings.HasPrefix(f.out.String(), "Other@example.com: it already has this colour; nothing was changed\n  xterm  208") || f.errb.Len() != 0 {
		t.Errorf("exit %d: %q %q", code, f.out, f.errb)
	}
	if f.configText() != before {
		t.Errorf("config.json was rewritten for no change:\n%s", f.configText())
	}
}

func TestColourWithAConfigThatDoesNotLoad(t *testing.T) {
	f := newFixture(t)
	f.config(`{"nope": 1}`)
	for _, args := range [][]string{{"me@example.com", "93"}, {"me@example.com", "--show"}, {"me@example.com", "--clear"}} {
		if code := f.run("claude-profile", append([]string{"colour"}, args...)...); code != exitUsage || !strings.Contains(f.errb.String(), "nope") {
			t.Errorf("%v: exit %d: %s", args, code, f.errb)
		}
	}
	if f.configText() != `{"nope": 1}` {
		t.Errorf("config.json was changed: %s", f.configText())
	}
}

func TestColourHelp(t *testing.T) {
	f := colourFixture(t)
	if code := f.run("claude-profile", "help"); code != exitOK || !strings.Contains(f.out.String(), "\n  colour     show, set or clear an account's colour: colour [ACCOUNT] [VALUE | --next | --show | --clear]\n") {
		t.Errorf("help: %d\n%s", code, f.out)
	}
	// The second spelling works and is not listed.
	for _, l := range strings.Split(f.out.String(), "\n") {
		if strings.HasPrefix(strings.TrimSpace(l), "color ") || strings.TrimSpace(l) == "color" {
			t.Errorf("help lists color: %q", l)
		}
	}
	for _, args := range [][]string{{"colour", "--help"}, {"color", "-h"}, {"colour", "me@example.com", "93", "--help"}} {
		before := f.configText()
		if code := f.run("claude-profile", args...); code != exitOK || f.out.String() != colourHelp || f.errb.Len() != 0 {
			t.Errorf("%v: exit %d\n%s%s", args, code, f.out, f.errb)
		}
		if f.configText() != before {
			t.Errorf("%v changed config.json", args)
		}
	}
	for _, want := range []string{"--light HEX", "--dark HEX", "--xterm N", "--show", "--json", "--clear", "xterm 243, #767676", "'#d75f00'", "16 to 255", "exit status 1"} {
		if !strings.Contains(colourHelp, want) {
			t.Errorf("the help lacks %q", want)
		}
	}
	for i, l := range strings.Split(colourHelp, "\n") {
		if len(l) > 79 {
			t.Errorf("help line %d is %d columns: %q", i+1, len(l), l)
		}
	}
}

// With no colour given at a terminal, the list: the colours no other
// account has, and the one chosen is written as its number would be.
func TestColourChosenFromTheList(t *testing.T) {
	f := colourFixture(t)
	// Another account takes the list's first colour.
	if code := f.run("claude-profile", "colour", "other@example.com", "196"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	// Down twice from orange (the first left): tan, olive.
	code, p := f.pickerRun("\x1b[B\x1b[B\r", "claude-profile", "colour", "me@example.com")
	if code != exitOK || !p.pickerShown() {
		t.Fatalf("exit %d, the list shown: %v: %s", code, p.pickerShown(), f.errb)
	}
	want, _ := colour.FromXterm(100)
	if got, src := f.colourOf("me@example.com"); got != want || src != config.ColourFromConfig {
		t.Errorf("config.json has %+v (%s), want %+v", got, src, want)
	}
	if f.out.String() != "me@example.com: colour set\n"+strings.Join(colourLines(want, false, false), "\n")+"\n" || !strings.Contains(f.errb.String(), "Written to") {
		t.Errorf("stdout %q\nstderr %q", f.out, f.errb)
	}
	screen := p.screen()
	for _, want := range []string{"Colour of me@example.com", "orange", "#d75f00", "\x1b[48;5;166m      \x1b[0m", "\x1b[38;5;166mme@example.com", "mauve",
		"1 of the 12 colours is not listed: another account has it."} {
		if !strings.Contains(screen, want) {
			t.Errorf("the screen lacks %q", want)
		}
	}
	for _, not := range []string{"\x1b[48;5;196m", "#ff0000", "\x1b[48;5;243m"} {
		if strings.Contains(screen, not) {
			t.Errorf("the screen has %q: another account's colour, or the reserved one", not)
		}
	}

	// Again: the cursor starts on the colour the account has, so Enter
	// alone changes nothing.
	before := f.configText()
	code, _ = f.pickerRun("\r", "claude-profile", "colour", "me@example.com")
	if code != exitOK || !strings.Contains(f.out.String(), "it already has this colour; nothing was changed") || f.configText() != before {
		t.Errorf("Enter on the current colour: exit %d %q\n%s", code, f.out, f.configText())
	}
}

// Leaving the list changes nothing and prints nothing: the status alone
// says so, as for the picker.
func TestLeavingTheColourListChangesNothing(t *testing.T) {
	for name, keys := range map[string]string{"q": "q", "Esc": "\x1b", "Ctrl-C": "\x03", "q after moving": "\x1b[Bjq"} {
		t.Run(name, func(t *testing.T) {
			f := colourFixture(t)
			before := f.configText()
			code, p := f.pickerRun(keys, "claude-profile", "colour", "me@example.com")
			if code != exitFail || !p.pickerShown() {
				t.Errorf("exit %d, want %d; the list shown: %v", code, exitFail, p.pickerShown())
			}
			if f.out.Len() != 0 || f.errb.Len() != 0 {
				t.Errorf("printed: stdout %q, stderr %q", f.out, f.errb)
			}
			if !p.shown(pickerGone, nil) {
				t.Error("the screen was not given back")
			}
			if f.configText() != before {
				t.Errorf("config.json was changed:\n%s", f.configText())
			}
		})
	}
}

// With NO_COLOR the list still works: it has no swatches, and says so.
func TestTheColourListWithoutColours(t *testing.T) {
	f := colourFixture(t)
	f.d.Env["NO_COLOR"] = "1"
	code, p := f.pickerRun("\r", "claude-profile", "colour", "me@example.com")
	if code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	want, _ := colour.FromXterm(196)
	if got, _ := f.colourOf("me@example.com"); got != want {
		t.Errorf("config.json has %+v, want %+v", got, want)
	}
	screen := p.screen()
	if !strings.Contains(screen, "The swatches are not shown: colours are off (NO_COLOR).") || strings.Contains(screen, "\x1b[48;5;") || strings.Contains(screen, "\x1b[38;5;") {
		t.Errorf("the screen: %q", screen)
	}
}

// Every colour of the list is what its number gives, so the list offers
// nothing the command would refuse.
func TestColourChoices(t *testing.T) {
	f := colourFixture(t)
	w, err := load(f.d)
	if err != nil {
		t.Fatal(err)
	}
	acct, err := w.colourAccount("me@example.com")
	if err != nil {
		t.Fatal(err)
	}
	choices, current, note := w.colourChoices(acct)
	if len(choices) != len(colour.Palette) || current != -1 || note != "" {
		t.Errorf("%d choices, current %d, note %q", len(choices), current, note)
	}
	for _, c := range choices {
		if got, err := buildColour(strconv.Itoa(c.Xterm), "", "", "", nil, nil); err != nil || got.Light != c.Light || got.Dark != c.Dark || got.Xterm != c.Xterm {
			t.Errorf("%s: %+v, and its number gives %+v, %v", c.Name, c, got, err)
		}
	}
	// The other account's own colour is in its list, under the cursor;
	// two taken colours are counted.
	f.config(`{"accounts": [{"email": "a@example.com", "color": {"light": "#ff0000", "dark": "#ff2626", "xterm": 196}},
		{"email": "b@example.com", "color": {"light": "#000001", "dark": "#000002", "xterm": 166}},
		{"email": "c@example.com", "color": {"light": "#878700", "dark": "#999926", "xterm": 100}}]}`)
	if w, err = load(f.d); err != nil {
		t.Fatal(err)
	}
	if acct, err = w.colourAccount("c@example.com"); err != nil {
		t.Fatal(err)
	}
	choices, current, note = w.colourChoices(acct)
	if len(choices) != len(colour.Palette)-2 || current != 1 || choices[current].Xterm != 100 || note != "2 of the 12 colours are not listed: other accounts have them." {
		t.Errorf("%d choices, current %d, note %q", len(choices), current, note)
	}
}

// A colour that is a named one is shown with its name, and no other is.
func TestColourShowNamesTheColour(t *testing.T) {
	f := colourFixture(t)
	if code := f.run("claude-profile", "colour", "me@example.com", "Steel"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	// Setting it prints what it always did.
	if got := f.out.String(); got != "me@example.com: colour set\n  xterm  110    \n  light  #3b475e\n  dark   #bac7e3\n" {
		t.Errorf("set: %q", got)
	}
	if code := f.run("claude-profile", "colour", "me@example.com", "--show"); code != exitOK ||
		f.out.String() != "me@example.com: colour from the configuration\n  name   steel-blue\n  xterm  110    \n  light  #3b475e\n  dark   #bac7e3\n" {
		t.Errorf("--show: %d %q", code, f.out)
	}
	if code := f.run("claude-profile", "colour", "me@example.com", "--show", "--json"); code != exitOK || !strings.Contains(f.out.String(), `"color_name": "steel-blue"`) {
		t.Errorf("--show --json: %d %s", code, f.out)
	}
	if code := f.run("claude-profile", "list", "--json"); code != exitOK || !strings.Contains(f.out.String(), `"color_name": "steel-blue"`) || !strings.Contains(f.out.String(), `"color_name": ""`) {
		t.Errorf("list --json: %d %s", code, f.out)
	}
	// In upper case in config.json it is the named colour still.
	f.config(strings.ReplaceAll(strings.ReplaceAll(f.configText(), "#3b475e", "#3B475E"), "#bac7e3", "#BAC7E3"))
	if code := f.run("claude-profile", "colour", "me@example.com", "--show"); code != exitOK || !strings.Contains(f.out.String(), "  name   steel-blue\n") {
		t.Errorf("--show in upper case: %d %q %s", code, f.out, f.errb)
	}
	// One value changed: it is the named colour no more.
	if code := f.run("claude-profile", "colour", "me@example.com", "--xterm", "111"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	if code := f.run("claude-profile", "colour", "me@example.com", "--show"); code != exitOK || strings.Contains(f.out.String(), "name") {
		t.Errorf("--show of a changed colour: %d %q", code, f.out)
	}
	if code := f.run("claude-profile", "colour", "me@example.com", "--show", "--json"); code != exitOK || !strings.Contains(f.out.String(), `"color_name": ""`) {
		t.Errorf("--show --json of a changed colour: %d %s", code, f.out)
	}
}

// Without ACCOUNT, --show is about every account, in list's order; and so
// is the command with nothing at all.
func TestColourShowEveryAccount(t *testing.T) {
	f := colourFixture(t)
	if code := f.run("claude-profile", "colour", "me@example.com", "green"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	before := f.configText()
	if code := f.run("claude-profile", "list", "--json"); code != exitOK {
		t.Fatalf("list --json: exit %d: %s", code, f.errb)
	}
	var list listOutput
	if err := json.Unmarshal(f.out.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	if len(list.AccountDetails) < 3 {
		t.Fatalf("the fixture has %d accounts", len(list.AccountDetails))
	}
	var want []string
	for _, a := range list.AccountDetails {
		if code := f.run("claude-profile", "colour", a.Email, "--show"); code != exitOK {
			t.Fatalf("--show %s: exit %d: %s", a.Email, code, f.errb)
		}
		want = append(want, f.out.String())
	}
	text := strings.Join(want, "\n")
	if !strings.Contains(text, "me@example.com: colour from the configuration\n  name   green\n") || !strings.Contains(text, "no colour set") {
		t.Fatalf("the accounts one by one: %q", text)
	}
	for _, args := range [][]string{{"--show"}, nil, {"--"}, {"--show", "--"}} {
		if code := f.run("claude-profile", append([]string{"colour"}, args...)...); code != exitOK || f.out.String() != text || f.errb.Len() != 0 {
			t.Errorf("colour %v: %d\n%q\nwant\n%q\n%s", args, code, f.out, text, f.errb)
		}
	}
	for _, args := range [][]string{{"--show", "--json"}, {"--json", "--show"}} {
		if code := f.run("claude-profile", append([]string{"colour"}, args...)...); code != exitOK {
			t.Fatalf("colour %v: exit %d: %s", args, code, f.errb)
		}
		var got []accountOut
		if err := json.Unmarshal(f.out.Bytes(), &got); err != nil || !slices.Equal(got, list.AccountDetails) {
			t.Errorf("colour %v: %+v, %v; list --json has %+v", args, got, err, list.AccountDetails)
		}
	}
	if f.configText() != before {
		t.Errorf("config.json was changed")
	}

	// No accounts at all: said, and an empty list.
	e := newFixture(t)
	if code := e.run("claude-profile", "colour", "--help"); code != exitOK || !strings.Contains(e.out.String()+e.errb.String(), "written to config.local.json, as the \"color\"") {
		t.Errorf("the help does not name the file written: %d %q %q", code, e.out, e.errb)
	}
	if code := e.run("claude-profile", "colour", "--show"); code != exitOK || e.out.Len() != 0 || !strings.Contains(e.errb.String(), "There are no accounts: no profile is logged in, and the configuration has none in accounts.\n") {
		t.Errorf("no accounts: %d %q %q", code, e.out, e.errb)
	}
	if code := e.run("claude-profile", "colour", "--show", "--json"); code != exitOK || strings.TrimSpace(e.out.String()) != "[]" {
		t.Errorf("no accounts, --json: %d %q", code, e.out)
	}
}

// --show --json spells the email as list --json does: as a profile has
// it, and as the accounts entry has it only when no profile is logged
// into the account.
func TestColourShowSpellsTheEmailAsListDoes(t *testing.T) {
	f := newFixture(t)
	f.profile("home", "Me@Example.com")
	f.config(`{"accounts": ["me@example.com", "Only@Example.com"]}`)
	if code := f.run("claude-profile", "list", "--json"); code != exitOK {
		t.Fatalf("list --json: exit %d: %s", code, f.errb)
	}
	var list listOutput
	if err := json.Unmarshal(f.out.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	if len(list.AccountDetails) != 2 || list.AccountDetails[0].Email != "Me@Example.com" || list.AccountDetails[1].Email != "Only@Example.com" {
		t.Fatalf("list --json has %+v", list.AccountDetails)
	}
	for _, want := range list.AccountDetails {
		for _, arg := range []string{want.Email, strings.ToLower(want.Email), strings.ToUpper(want.Email)} {
			if code := f.run("claude-profile", "colour", arg, "--show", "--json"); code != exitOK {
				t.Fatalf("colour %s --show --json: exit %d: %s", arg, code, f.errb)
			}
			var got accountOut
			if err := json.Unmarshal(f.out.Bytes(), &got); err != nil || got != want {
				t.Errorf("colour %s --show --json: %+v, %v; list --json has %+v", arg, got, err, want)
			}
		}
	}
	// Setting it keeps the entry's own spelling in the file, and says
	// the profile's.
	if code := f.run("claude-profile", "colour", "ME@example.com", "93"); code != exitOK || !strings.HasPrefix(f.out.String(), "Me@Example.com: colour set\n") {
		t.Fatalf("exit %d: %q %s", code, f.out, f.errb)
	}
	if text := f.configText(); !strings.Contains(text, `"email": "me@example.com"`) || strings.Contains(text, "Me@Example.com") {
		t.Errorf("config.json:\n%s", text)
	}
	if f.run("claude-profile", "list", "--json"); !strings.Contains(f.out.String(), `"email": "Me@Example.com"`) {
		t.Errorf("list --json after: %s", f.out)
	}
}

// When other accounts have every colour of the list there is nothing to
// choose from: said, with the way to give one, and nothing is changed.
func TestColourListWithEveryColourTaken(t *testing.T) {
	f := colourFixture(t)
	if len(colour.Palette) != 12 {
		t.Fatalf("%d colours in the list", len(colour.Palette))
	}
	accounts := []string{`"me@example.com"`}
	for i, p := range colour.Palette {
		accounts = append(accounts, `{"email": "a`+strconv.Itoa(i)+`@example.com", "color": {"light": "`+p.Light+`", "dark": "`+p.Dark+`", "xterm": `+strconv.Itoa(p.Xterm)+`}}`)
	}
	f.config(`{"accounts": [` + strings.Join(accounts, ",\n  ") + `]}`)
	before := f.configText()
	code, p := f.pickerRun("\r", "claude-profile", "colour", "me@example.com")
	if code != exitFail || f.errb.String() != "claude-profile: other accounts have every colour of the list: give one (claude-profile colour me@example.com VALUE)\n" {
		t.Errorf("exit %d, want %d: %q", code, exitFail, f.errb)
	}
	if p.pickerShown() || f.out.Len() != 0 || f.configText() != before {
		t.Errorf("the list shown: %v; stdout %q; config.json:\n%s", p.pickerShown(), f.out, f.configText())
	}
	// One of them can still be given, with the warning that it is shared.
	if code := f.run("claude-profile", "colour", "me@example.com", "196"); code != exitOK || !strings.Contains(f.errb.String(), "warning: a0@example.com has the same xterm colour (196)") {
		t.Errorf("exit %d: %s", code, f.errb)
	}
}

func TestColourTerminator(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want int
	}{
		{nil, -1},
		{[]string{"a@example.com", "93"}, -1},
		{[]string{"--", "a@example.com"}, 0},
		{[]string{"a@example.com", "--", "--clear"}, 1},
		{[]string{"--light", "--", "a@example.com"}, -1},
		{[]string{"-dark", "--", "--", "a@example.com"}, 2},
		{[]string{"--xterm=93", "--", "a@example.com"}, 1},
		{[]string{"--show", "--", "a@example.com"}, 1},
		{[]string{"light", "--"}, 1},
		{[]string{"--", "--"}, 0},
	} {
		if got := colourTerminator(tc.args); got != tc.want {
			t.Errorf("colourTerminator(%q) = %d, want %d", tc.args, got, tc.want)
		}
	}
}

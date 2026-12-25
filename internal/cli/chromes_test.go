package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/mithro/go-claude-profile/internal/colour"
	"github.com/mithro/go-claude-profile/internal/config"
)

// chromesConfig is the claude-chrome design's example config.
const chromesConfig = `{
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

func (f *fixture) proc(pid, cmdline, environ string) {
	f.t.Helper()
	f.write(filepath.Join(f.root, "proc", pid, "cmdline"), cmdline, 0o644)
	if environ != "" {
		f.write(filepath.Join(f.root, "proc", pid, "environ"), environ, 0o644)
	}
}

func (f *fixture) loadConfig() *config.File {
	f.t.Helper()
	cfg, err := config.Load(filepath.Join(f.home, ".config", "claude-profile", "config.local.json"), f.home)
	if err != nil {
		f.t.Fatal(err)
	}
	return cfg
}

func TestListJSONChromes(t *testing.T) {
	f := newFixture(t)
	f.profile("default", "claude@example.com")
	f.profile("work", "claude@example.com")
	f.profile("solo", "solo@example.com")
	f.config(chromesConfig)
	f.d.UID = os.Getuid() // the fake /proc entries are owned by whoever runs the test
	discordDir := filepath.Join(f.home, ".config", "chrome-purpose-discord")
	f.proc("500", "/opt/google/chrome/chrome\x00--user-data-dir="+discordDir+"\x00", "DISPLAY=:3\x00")
	f.proc("501", "/opt/google/chrome/chrome\x00--type=gpu-process\x00--user-data-dir="+discordDir+"\x00", "DISPLAY=:3\x00")
	if got := f.run("claude-profile", "list", "--json"); got != exitOK {
		t.Fatalf("exit %d: %s", got, f.errb)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(f.out.Bytes(), &raw); err != nil {
		t.Fatal(err)
	}
	var accounts []string
	if err := json.Unmarshal(raw["accounts"], &accounts); err != nil {
		t.Fatalf("accounts is not a list of strings: %v", err)
	}
	if want := []string{"claude@example.com", "claude@example.org", "me@example.com", "solo@example.com"}; !reflect.DeepEqual(accounts, want) {
		t.Errorf("accounts = %q, want %q", accounts, want)
	}

	var out listOutput
	if err := json.Unmarshal(f.out.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	cfg := f.loadConfig()
	var wantDetails []accountOut
	for _, a := range accounts {
		c, src := cfg.ColourFor(a)
		wantDetails = append(wantDetails, accountOut{Email: a, Color: c, ColorSource: src})
	}
	if !reflect.DeepEqual(out.AccountDetails, wantDetails) {
		t.Errorf("account_details = %+v\nwant %+v", out.AccountDetails, wantDetails)
	}
	if d := out.AccountDetails[0]; d.ColorSource != "config" || d.Color != (colour.Colour{Light: "#eb6834", Dark: "#f07a4a", Xterm: 208}) {
		t.Errorf("claude@example.com details = %+v", d)
	}
	// The accounts without a configured colour all have the reserved one.
	for _, i := range []int{2, 3} {
		if d := out.AccountDetails[i]; d.ColorSource != "fallback" || d.Color != colour.Reserved {
			t.Errorf("%s details = %+v, want the reserved colour as a fallback", d.Email, d)
		}
	}
	// As other tools read it: the keys they know, with the reserved
	// values.
	var rawDetails []map[string]any
	if err := json.Unmarshal(raw["account_details"], &rawDetails); err != nil {
		t.Fatal(err)
	}
	if want := (map[string]any{"email": "me@example.com", "color_name": "", "color_source": "fallback",
		"color": map[string]any{"light": "#767676", "dark": "#767676", "xterm": float64(243)}}); !reflect.DeepEqual(rawDetails[2], want) {
		t.Errorf("account_details[2] = %v, want %v", rawDetails[2], want)
	}

	chromesOf := map[string][]string{}
	for _, p := range out.Profiles {
		chromesOf[p.Name] = p.Chromes
	}
	if want := map[string][]string{"default": {"claude-example-com", "discord"}, "solo": {}, "work": {"claude-example-com"}}; !reflect.DeepEqual(chromesOf, want) {
		t.Errorf("profiles' chromes = %q, want %q", chromesOf, want)
	}

	claudeColour := map[string]any{"light": "#eb6834", "dark": "#f07a4a", "xterm": float64(208)}
	var chromes []map[string]any
	if err := json.Unmarshal(raw["chromes"], &chromes); err != nil {
		t.Fatal(err)
	}
	want := []map[string]any{
		{"name": "claude-example-com", "kind": "account", "account": "claude@example.com",
			"dir": filepath.Join(f.home, ".config", "chrome-nested-claude-example-com"), "running": false, "color": claudeColour,
			"profile_name": "Generic · claude@example.com"},
		{"name": "discord", "kind": "purpose", "account": "claude@example.com", "purpose": "discord",
			"hosts": []any{"discord.com", "discordapp.com", "discord.gg"}, "home": "https://discord.com/channels/@me",
			"dir": discordDir, "running": true, "pid": float64(500), "display": ":3", "color": claudeColour,
			"profile_name": "Discord · claude@example.com"},
	}
	if !reflect.DeepEqual(chromes, want) {
		t.Errorf("chromes =\n %v\nwant\n %v", chromes, want)
	}
}

func TestListJSONNoChromes(t *testing.T) {
	f := newFixture(t)
	f.profile("default", "me@example.com")
	if got := f.run("claude-profile", "list", "--json"); got != exitOK {
		t.Fatalf("exit %d: %s", got, f.errb)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(f.out.Bytes(), &raw); err != nil {
		t.Fatal(err)
	}
	if string(raw["chromes"]) != "[]" {
		t.Errorf("chromes = %s, want []", raw["chromes"])
	}
	if f.errb.Len() != 0 {
		t.Errorf("stderr = %q (no Chromes configured: /proc should not be scanned)", f.errb)
	}
}

func TestListWarnsWhenProcUnreadable(t *testing.T) {
	f := newFixture(t)
	f.profile("default", "claude@example.com")
	f.config(chromesConfig) // the fixture has no proc directory
	if got := f.run("claude-profile", "list", "--json"); got != exitOK {
		t.Fatalf("exit %d: %s", got, f.errb)
	}
	if want := "warning: cannot scan running Chromes"; !bytesContains(f.errb.Bytes(), want) {
		t.Errorf("stderr = %q, want it to contain %q", f.errb, want)
	}
}

func bytesContains(b []byte, s string) bool { return strings.Contains(string(b), s) }

func TestWhichChromes(t *testing.T) {
	f := newFixture(t)
	f.profile("default", "claude@example.com")
	work := f.profile("work", "Claude@example.com")
	solo := f.profile("solo", "solo@example.com")
	f.config(chromesConfig)
	f.write(filepath.Join(f.root, "proc", "4242", "environ"), "CLAUDE_CONFIG_DIR="+work+"\x00", 0o644)
	f.write(filepath.Join(f.root, "proc", "4243", "environ"), "CLAUDE_CONFIG_DIR="+solo+"\x00", 0o644)
	soloColour := colour.Reserved
	for pid, want := range map[string]whichRow{
		"4242": {Profile: "work", ConfigDir: work, Account: "Claude@example.com", PID: 4242, Chromes: []string{"claude-example-com"},
			Color: &colour.Colour{Light: "#eb6834", Dark: "#f07a4a", Xterm: 208}},
		"4243": {Profile: "solo", ConfigDir: solo, Account: "solo@example.com", PID: 4243, Chromes: []string{}, Color: &soloColour},
	} {
		if got := f.run("claude-profile", "which", "--json", pid); got != exitOK {
			t.Fatalf("exit %d: %s", got, f.errb)
		}
		var rows []whichRow
		if err := json.Unmarshal(f.out.Bytes(), &rows); err != nil {
			t.Fatal(err)
		}
		if len(rows) != 1 || !reflect.DeepEqual(rows[0], want) {
			t.Errorf("which %s = %+v, want %+v", pid, rows, want)
		}
	}
}

func TestListJSONChromeColour(t *testing.T) {
	f := newFixture(t)
	f.profile("default", "me@example.com")
	f.config(`{"accounts": [{"email": "claude@example.com", "color": {"light": "#eb6834", "dark": "#f07a4a", "xterm": 208}}],
		"chromes": {
			"a": {"account": "claude@example.com"},
			"b": {"account": "me@example.com"},
			"p": {"purpose": "p", "account": "claude@example.com", "color": {"light": "#2a78d6", "dark": "#3987e5", "xterm": 39}}}}`)
	if got := f.run("claude-profile", "list", "--json"); got != exitOK {
		t.Fatalf("exit %d: %s", got, f.errb)
	}
	var out listOutput
	if err := json.Unmarshal(f.out.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	want := map[string]colour.Colour{
		"a": {Light: "#eb6834", Dark: "#f07a4a", Xterm: 208},
		"b": colour.Reserved,
		"p": {Light: "#2a78d6", Dark: "#3987e5", Xterm: 39},
	}
	for _, c := range out.Chromes {
		if c.Color != want[c.Name] {
			t.Errorf("chrome %s colour = %v, want %v", c.Name, c.Color, want[c.Name])
		}
	}
	if len(out.Chromes) != 3 {
		t.Errorf("chromes = %+v", out.Chromes)
	}
}

func TestWhichColourOfExpectedAccount(t *testing.T) {
	f := newFixture(t)
	f.profile("default", "me@example.com")
	out := f.profile("out", "")
	f.config(`{"accounts": [{"email": "claude@example.org", "color": {"light": "#2a78d6", "dark": "#3987e5", "xterm": 39}}],
		"profiles": {"out": {"account": "claude@example.org"}}}`)
	f.write(filepath.Join(f.root, "proc", "4244", "environ"), "CLAUDE_CONFIG_DIR="+out+"\x00", 0o644)
	if got := f.run("claude-profile", "which", "--json", "4244"); got != exitOK {
		t.Fatalf("exit %d: %s", got, f.errb)
	}
	var rows []whichRow
	if err := json.Unmarshal(f.out.Bytes(), &rows); err != nil {
		t.Fatal(err)
	}
	want := whichRow{Profile: "out", ConfigDir: out, PID: 4244, Chromes: []string{},
		Color: &colour.Colour{Light: "#2a78d6", Dark: "#3987e5", Xterm: 39}}
	if len(rows) != 1 || !reflect.DeepEqual(rows[0], want) {
		t.Errorf("which = %+v, want %+v", rows, want)
	}
}

func TestRunExportsChromes(t *testing.T) {
	cases := map[string]struct {
		profile, inherited string
		want               string
		wantSet            bool
	}{
		"default first":        {"both", "", "claude-example-com,discord", true},
		"one":                  {"work", "", "claude-example-com", true},
		"replaces inherited":   {"work", "discord", "claude-example-com", true},
		"none":                 {"solo", "", "", false},
		"none drops inherited": {"solo", "claude-example-com,discord", "", false},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			f.profile("default", "claude@example.com")
			f.profile("both", "claude@example.com")
			f.profile("work", "claude@example.com")
			f.profile("solo", "claude@example.com")
			// Nothing is launched in the default profile (it is reserved for
			// Claude Desktop): profile both has what the example gives it.
			config := strings.Replace(chromesConfig, `"default": {"account"`, `"both": {"account"`, 1)
			if config == chromesConfig {
				t.Fatal("chromesConfig has no default profile to rename")
			}
			f.config(config)
			if tc.inherited != "" {
				f.d.Env["CLAUDE_CHROMES"] = tc.inherited
			}
			f.run("claude-profile", "run", "--profile", tc.profile)
			if len(f.execs) != 1 {
				t.Fatalf("%d execs; stderr %s", len(f.execs), f.errb)
			}
			got, ok := envOf(f.execs[0].env)["CLAUDE_CHROMES"]
			if got != tc.want || ok != tc.wantSet {
				t.Errorf("CLAUDE_CHROMES = %q (set %v), want %q (set %v)", got, ok, tc.want, tc.wantSet)
			}
		})
	}
}

func TestDoctorConfig(t *testing.T) {
	const newer = "a newer claude-profile's key, one an older version had (the README's Upgrading section says what replaced it), or a typo; " +
		"upgrade the package or fix the key"
	discord := `"discord": {"purpose": "discord", "account": "claude@example.org"}`
	org := `"org": {"account": "claude@example.org"}`
	cases := map[string]struct {
		config   string
		code     int
		want     []string
		dontWant []string
	}{
		"unknown key": {`{"chromez": {}}`, exitFail,
			[]string{`FAIL  configuration: `, `unknown field "chromez"`,
				`the configuration uses a key this claude-profile (dev) doesn't know ("chromez"): ` + newer}, nil},
		"unknown key in account": {`{"accounts": [{"email": "a@example.com", "colour": {}}]}`, exitFail,
			[]string{`unknown field "colour"`, `doesn't know ("colour"): ` + newer}, nil},
		"unknown Chrome": {`{"profiles": {"work": {"chromes": ["nope"]}}}`, exitFail,
			[]string{`FAIL  configuration: `, `profiles.work.chromes: no Chrome named "nope" in chromes`}, []string{newer}},
		"malformed colour": {`{"accounts": [{"email": "a@example.com", "color": {"light": "#12", "dark": "#000000", "xterm": 20}}]}`, exitFail,
			[]string{`FAIL  configuration: `, `accounts[0].color: light: "#12" is not a #rrggbb colour`}, []string{newer}},
		"Chrome account differs from configured": {`{"profiles": {"work": {"account": "claude@example.com", "chromes": ["org"]}}, "chromes": {` + org + `}}`, exitFail,
			[]string{"FAIL  chrome org (claude@example.org): its account is claude@example.org, but profile work is claude@example.com"}, nil},
		"Chrome account differs from logged in": {`{"profiles": {"work": {"chromes": ["org"]}}, "chromes": {` + org + `}}`, exitFail,
			[]string{"FAIL  chrome org (claude@example.org): its account is claude@example.org, but profile work is claude@example.com"}, nil},
		"purpose Chrome of another account names the purpose": {`{"profiles": {"work": {"chromes": ["discord"]}}, "chromes": {` + discord + `}}`, exitOK,
			[]string{"ok    chrome discord (claude@example.org)",
				"note  chrome discord is the discord Chrome of claude@example.org, but profile work is claude@example.com: sessions of such a profile " +
					"get their own account's discord Chrome, which claude-chrome start adds when it is missing"}, []string{"FAIL"}},
		"Chrome account matches": {`{"profiles": {"work": {"account": "Claude@Example.COM", "chromes": ["c"]}}, "chromes": {"c": {"account": "claude@example.com"}}}`, exitOK,
			[]string{"ok    chrome c (claude@example.com)"}, []string{"FAIL", "warn"}},
		"Chrome account unknown": {`{"chromes": {"c": {"account": "nobody@example.com"}}}`, exitOK,
			[]string{"ok    chrome c (nobody@example.com)",
				"warn  chrome c: its account nobody@example.com is neither in accounts nor logged in to any profile"}, []string{"FAIL"}},
		"Chrome account listed": {`{"accounts": [" Nobody@example.com"], "chromes": {"c": {"account": "nobody@example.com"}}}`, exitOK,
			[]string{"ok    chrome c (nobody@example.com)"}, []string{"FAIL", "warn"}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			f.profile("default", "me@example.com")
			f.profile("work", "claude@example.com")
			f.claudeIsProfile()
			f.write(filepath.Join(f.root, "cgroup", "user.slice", "user-1000.slice", "user@1000.service", "cgroup.controllers"), "cpu memory pids\n", 0o644)
			f.run("claude-profile", "setup", "install")
			f.config(tc.config)
			f.run("claude-profile", "setup", "install")
			if got := f.run("claude-profile", "doctor"); got != tc.code {
				t.Errorf("doctor: exit %d, want %d:\n%s%s", got, tc.code, f.out, f.errb)
			}
			for _, w := range tc.want {
				if !strings.Contains(f.out.String(), w) {
					t.Errorf("doctor output lacks %q:\n%s", w, f.out)
				}
			}
			for _, w := range tc.dontWant {
				if strings.Contains(f.out.String(), w) {
					t.Errorf("doctor output has %q:\n%s", w, f.out)
				}
			}
		})
	}
}

// Load failures that are not the config file keep their own message and
// exit status.
func TestDoctorHomeUnset(t *testing.T) {
	f := newFixture(t)
	delete(f.d.Env, "HOME")
	if got := f.run("claude-profile", "doctor"); got != exitFail {
		t.Errorf("exit %d, want %d", got, exitFail)
	}
	if !strings.Contains(f.errb.String(), "claude-profile: HOME is not set") || strings.Contains(f.out.String(), "FAIL  config") {
		t.Errorf("stdout %q, stderr %q", f.out, f.errb)
	}
}

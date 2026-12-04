package cli

import (
	"encoding/json"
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
	cfg, err := config.Load(filepath.Join(f.home, ".config", "claude-profile", "config.json"), f.home)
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
	if d := out.AccountDetails[2]; d.ColorSource != "fallback" || d.Color.Xterm == 208 || d.Color.Xterm == 39 {
		t.Errorf("me@example.com details = %+v", d)
	}

	chromesOf := map[string][]string{}
	for _, p := range out.Profiles {
		chromesOf[p.Name] = p.Chromes
	}
	if want := map[string][]string{"default": {"claude-example-com", "discord"}, "solo": {}, "work": {"claude-example-com"}}; !reflect.DeepEqual(chromesOf, want) {
		t.Errorf("profiles' chromes = %q, want %q", chromesOf, want)
	}

	var chromes []map[string]any
	if err := json.Unmarshal(raw["chromes"], &chromes); err != nil {
		t.Fatal(err)
	}
	want := []map[string]any{
		{"name": "claude-example-com", "kind": "account", "account": "claude@example.com",
			"dir": filepath.Join(f.home, ".config", "chrome-nested-claude-example-com"), "running": false},
		{"name": "discord", "kind": "purpose", "account": "claude@example.com", "purpose": "discord",
			"hosts": []any{"discord.com", "discordapp.com", "discord.gg"}, "home": "https://discord.com/channels/@me",
			"dir": discordDir, "running": true, "pid": float64(500), "display": ":3"},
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

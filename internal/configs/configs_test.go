package configs

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/mithro/go-claude-profile/internal/config"
)

// ---- helpers ----

// newHome is an empty home directory, with no symlink in its own path (the
// links a base gives are resolved, and are compared with paths under it).
func newHome(t *testing.T) string {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return home
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func mkdir(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatal(err)
	}
}

func symlink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
}

func remove(t *testing.T, path string) {
	t.Helper()
	if err := os.RemoveAll(path); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// object decodes a JSON object as the package does: numbers as written.
func object(t *testing.T, text string) map[string]any {
	t.Helper()
	dec := json.NewDecoder(strings.NewReader(text))
	dec.UseNumber()
	var v map[string]any
	if err := dec.Decode(&v); err != nil {
		t.Fatalf("%v in:\n%s", err, text)
	}
	return v
}

// loadConfig loads body as the config.json of home.
func loadConfig(t *testing.T, home, body string) *config.File {
	t.Helper()
	path := filepath.Join(home, ".config", "claude-profile", "config.json")
	write(t, path, body)
	cfg, err := config.Load(path, home)
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func noProfiles(string) (Dir, bool) { return Dir{}, false }

func isSymlink(t *testing.T, path string) bool {
	t.Helper()
	fi, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	return fi.Mode()&fs.ModeSymlink != 0
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

func hasNote(e *Expected, part string) bool {
	return slices.ContainsFunc(e.Notes, func(n string) bool { return strings.Contains(n, part) })
}

// ---- the base used by most tests ----

const baseSettings = `{
  "model": "opus",
  "cleanupPeriodDays": 1095,
  "statusLine": {"type": "command", "command": "~/.claude/bin/statusline.py"},
  "permissions": {"allow": ["Bash(ls:*)"], "deny": []}
}`

const baseClaudeMD = "# Global instructions\n\nBe brief.\n"

const baseMCP = `{"srv": {"command": "srv-bin", "args": ["--port", 1], "env": {"TOKEN": "s3cret"}},
	"web": {"type": "http", "url": "https://example.com/mcp"}}`

// makeBase fills home with a default profile as the owner's machine has
// it: settings.json and CLAUDE.md are links into a checkout, some entries
// of the link directories are links too, and there is state that a config
// must not take. It returns the links a config made from it gives.
func makeBase(t *testing.T, home, settings string) map[string]string {
	t.Helper()
	claude := filepath.Join(home, ".claude")
	dot := filepath.Join(home, "dot")
	write(t, filepath.Join(dot, "settings.json"), settings)
	symlink(t, filepath.Join(dot, "settings.json"), filepath.Join(claude, "settings.json"))
	write(t, filepath.Join(dot, "home", "CLAUDE.md"), baseClaudeMD)
	symlink(t, filepath.Join(dot, "home", "CLAUDE.md"), filepath.Join(claude, "CLAUDE.md"))

	write(t, filepath.Join(claude, "skills", "own", "SKILL.md"), "own\n")
	write(t, filepath.Join(dot, "skills", "linked", "SKILL.md"), "linked\n")
	symlink(t, filepath.Join(dot, "skills", "linked"), filepath.Join(claude, "skills", "linked"))
	write(t, filepath.Join(claude, "skills", "synced", "x", "SKILL.md"), "synced\n")
	write(t, filepath.Join(claude, "agents", "a.md"), "agent\n")
	write(t, filepath.Join(dot, "commands", "c.md"), "command\n")
	// A relative link, and a link to a link.
	symlink(t, "../../dot/commands/c.md", filepath.Join(claude, "commands", "c.md"))
	symlink(t, filepath.Join(claude, "commands", "c.md"), filepath.Join(claude, "commands", "again.md"))
	write(t, filepath.Join(claude, "output-styles", "o.md"), "style\n")

	// What is not taken.
	write(t, filepath.Join(claude, ".credentials.json"), `{"token": "x"}`)
	write(t, filepath.Join(claude, "projects", "p", "s.jsonl"), "{}\n")
	write(t, filepath.Join(claude, "plugins", "installed_plugins.json"), `{"version": 2, "plugins": {}}`)
	write(t, filepath.Join(claude, "keybindings.json"), `{}`)
	symlink(t, filepath.Join(dot, "bin"), filepath.Join(claude, "bin"))
	mkdir(t, filepath.Join(dot, "bin"))
	// The default profile's .claude.json is the one in the home directory.
	write(t, filepath.Join(home, ".claude.json"), `{"numStartups": 7, "mcpServers": `+baseMCP+`}`)
	write(t, filepath.Join(claude, ".claude.json"), `{"mcpServers": {"wrong": {"command": "wrong"}}}`)

	return map[string]string{
		"skills/own":         filepath.Join(claude, "skills", "own"),
		"skills/linked":      filepath.Join(dot, "skills", "linked"),
		"agents/a.md":        filepath.Join(claude, "agents", "a.md"),
		"commands/c.md":      filepath.Join(dot, "commands", "c.md"),
		"commands/again.md":  filepath.Join(dot, "commands", "c.md"),
		"output-styles/o.md": filepath.Join(claude, "output-styles", "o.md"),
	}
}

// ---- Resolve ----

func TestResolveDefault(t *testing.T) {
	home := newHome(t)
	links := makeBase(t, home, baseSettings)
	e, err := Resolve(loadConfig(t, home, `{}`), home, noProfiles, "default")
	if err != nil {
		t.Fatal(err)
	}
	if e.Config != "default" {
		t.Errorf("Config = %q", e.Config)
	}
	if want := object(t, baseSettings); !reflect.DeepEqual(e.Settings, want) {
		t.Errorf("Settings = %v, want %v", e.Settings, want)
	}
	if !e.HasClaudeMD || string(e.ClaudeMD) != baseClaudeMD {
		t.Errorf("CLAUDE.md = %v %q, want the content the base's link leads to", e.HasClaudeMD, e.ClaudeMD)
	}
	if !reflect.DeepEqual(e.Links, links) {
		t.Errorf("Links:\n got %v\nwant %v", e.Links, links)
	}
	if _, synced := e.Links["skills/synced"]; synced {
		t.Error("skills/synced is linked: Claude Code keeps it per account")
	}
	if want := object(t, baseMCP); !reflect.DeepEqual(e.MCP, want) {
		t.Errorf("MCP = %v, want %v (from ~/.claude.json, not ~/.claude/.claude.json)", e.MCP, want)
	}
	if len(e.Plugins) != 0 || len(e.Notes) != 0 {
		t.Errorf("Plugins = %v, Notes = %q, want none", e.Plugins, e.Notes)
	}
}

// ~/.claude that is itself a link to a directory (this machine, before
// install.py migrates it) is a base like any other.
func TestResolveDefaultThroughALinkedDirectory(t *testing.T) {
	home := newHome(t)
	checkout := filepath.Join(home, "checkout")
	write(t, filepath.Join(checkout, "settings.json"), `{"model": "opus"}`)
	write(t, filepath.Join(checkout, "CLAUDE.md"), "the checkout's\n")
	write(t, filepath.Join(checkout, "agents", "a.md"), "agent\n")
	symlink(t, checkout, filepath.Join(home, ".claude"))
	e, err := Resolve(loadConfig(t, home, `{}`), home, noProfiles, "default")
	if err != nil {
		t.Fatal(err)
	}
	if got := e.Settings["model"]; got != "opus" {
		t.Errorf("model = %v", got)
	}
	if string(e.ClaudeMD) != "the checkout's\n" {
		t.Errorf("CLAUDE.md = %q", e.ClaudeMD)
	}
	if want := map[string]string{"agents/a.md": filepath.Join(checkout, "agents", "a.md")}; !reflect.DeepEqual(e.Links, want) {
		t.Errorf("Links = %v, want %v (resolved)", e.Links, want)
	}
}

func TestResolveDefaultWithoutADefaultProfile(t *testing.T) {
	home := newHome(t)
	// Nothing of the home directory's own is taken either.
	write(t, filepath.Join(home, ".claude.json"), `{"mcpServers": {"srv": {"command": "x"}}}`)
	e, err := Resolve(loadConfig(t, home, `{}`), home, noProfiles, "default")
	if err != nil {
		t.Fatalf("a machine with no ~/.claude cannot make its first profile: %v", err)
	}
	if len(e.Settings) != 0 || string(e.SettingsJSON()) != "{}\n" {
		t.Errorf("Settings = %v (%q), want {}", e.Settings, e.SettingsJSON())
	}
	if e.HasClaudeMD || len(e.ClaudeMD) != 0 || len(e.Links) != 0 || len(e.MCP) != 0 || len(e.Plugins) != 0 {
		t.Errorf("an empty base gave something: %+v", e)
	}
	if len(e.Notes) != 1 || !strings.Contains(e.Notes[0], filepath.Join(home, ".claude")+" does not exist") {
		t.Errorf("Notes = %q, want one saying ~/.claude does not exist", e.Notes)
	}
}

func TestResolveBaseErrors(t *testing.T) {
	home := newHome(t)
	write(t, filepath.Join(home, "a-file"), "x")
	cfg := loadConfig(t, home, `{"configs": {
		"gone-dir":     {"from": "~/nowhere"},
		"file-dir":     {"from": "~/a-file"},
		"gone-profile": {"from": "gone"},
		"file-profile": {"from": "file"},
		"unknown":      {"from": "nobody"}
	}}`)
	lookup := func(name string) (Dir, bool) {
		switch name {
		case "gone":
			return Dir{Path: filepath.Join(home, ".claude-gone"), GlobalJSON: filepath.Join(home, ".claude-gone", ".claude.json")}, true
		case "file":
			return Dir{Path: filepath.Join(home, "a-file")}, true
		}
		return Dir{}, false
	}
	for name, want := range map[string]string{
		"gone-dir":     "no such file or directory",
		"file-dir":     filepath.Join(home, "a-file") + " is not a directory",
		"gone-profile": "no such file or directory",
		"file-profile": "is not a directory",
		"unknown":      `profile "nobody", which does not exist`,
	} {
		e, err := Resolve(cfg, home, lookup, name)
		if err == nil || !strings.Contains(err.Error(), want) || !strings.Contains(err.Error(), "config "+name) {
			t.Errorf("%s: err = %v, want it to name the config and contain %q", name, err, want)
		}
		if e != nil {
			t.Errorf("%s: an Expected was returned with the error", name)
		}
	}

	// ~/.claude that is a file is not "no default profile".
	write(t, filepath.Join(home, ".claude"), "x")
	if _, err := Resolve(cfg, home, lookup, "default"); err == nil || !strings.Contains(err.Error(), "is not a directory") {
		t.Errorf("~/.claude a file: err = %v", err)
	}
}

func TestResolveUnknownConfig(t *testing.T) {
	home := newHome(t)
	cfg := loadConfig(t, home, `{"configs": {"work": {"from": "clean"}, "alpha": {"from": "clean"}}}`)
	_, err := Resolve(cfg, home, noProfiles, "nope")
	if err == nil || !strings.Contains(err.Error(), `no config named "nope"`) || !strings.Contains(err.Error(), "(configs: default, clean, alpha, work)") {
		t.Errorf("err = %v", err)
	}
}

func TestResolveBrokenBaseFiles(t *testing.T) {
	home := newHome(t)
	write(t, filepath.Join(home, ".claude", "settings.json"), `{"model": `)
	_, err := Resolve(loadConfig(t, home, `{}`), home, noProfiles, "default")
	if err == nil || !strings.Contains(err.Error(), filepath.Join(home, ".claude", "settings.json")) {
		t.Errorf("settings.json that is not JSON: err = %v, want it to name the file", err)
	}
	write(t, filepath.Join(home, ".claude", "settings.json"), `{}`)
	write(t, filepath.Join(home, ".claude.json"), `[]`)
	if _, err = Resolve(loadConfig(t, home, `{}`), home, noProfiles, "default"); err == nil || !strings.Contains(err.Error(), filepath.Join(home, ".claude.json")) {
		t.Errorf(".claude.json that is not an object: err = %v, want it to name the file", err)
	}
}

func TestResolveClean(t *testing.T) {
	home := newHome(t)
	makeBase(t, home, baseSettings)
	// A profile named clean is not the base: clean is always the built-in.
	other := filepath.Join(home, ".claude-clean")
	write(t, filepath.Join(other, "settings.json"), `{"model": "haiku"}`)
	lookup := func(name string) (Dir, bool) {
		return Dir{Path: other, GlobalJSON: filepath.Join(other, ".claude.json")}, true
	}
	e, err := Resolve(loadConfig(t, home, `{}`), home, lookup, "clean")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"statusLine": map[string]any{"type": "command", "command": "~/.claude/bin/statusline.py"}}
	if !reflect.DeepEqual(e.Settings, want) {
		t.Errorf("Settings = %v, want only the status line", e.Settings)
	}
	if e.HasClaudeMD || len(e.ClaudeMD) != 0 {
		t.Errorf("a clean profile has a CLAUDE.md: %q", e.ClaudeMD)
	}
	if len(e.Links) != 0 || len(e.MCP) != 0 || len(e.Plugins) != 0 || len(e.Notes) != 0 {
		t.Errorf("clean gave more than the status line: %+v", e)
	}
}

func TestResolveCleanWithoutAStatusLine(t *testing.T) {
	home := newHome(t)
	cfg := loadConfig(t, home, `{}`)
	empty := func(what string) {
		t.Helper()
		e, err := Resolve(cfg, home, noProfiles, "clean")
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		if e.Settings == nil || len(e.Settings) != 0 || string(e.SettingsJSON()) != "{}\n" {
			t.Errorf("%s: Settings = %v (%q), want {}", what, e.Settings, e.SettingsJSON())
		}
		if e.HasClaudeMD || len(e.Links) != 0 || len(e.MCP) != 0 || len(e.Notes) != 0 {
			t.Errorf("%s: %+v", what, e)
		}
	}
	empty("no default profile")
	mkdir(t, filepath.Join(home, ".claude"))
	empty("a default profile with no settings.json")
	write(t, filepath.Join(home, ".claude", "settings.json"), `{"model": "opus"}`)
	empty("settings.json with no statusLine")
}

func TestResolveFromAProfile(t *testing.T) {
	home := newHome(t)
	makeBase(t, home, baseSettings) // the default profile must not leak in
	work := filepath.Join(home, ".claude-work")
	write(t, filepath.Join(work, "settings.json"), `{"model": "sonnet"}`)
	write(t, filepath.Join(work, "CLAUDE.md"), "work's\n")
	write(t, filepath.Join(work, "skills", "w", "SKILL.md"), "w\n")
	write(t, filepath.Join(work, ".claude.json"), `{"mcpServers": {"wrong": {"command": "wrong"}}}`)
	global := filepath.Join(home, "elsewhere", "claude.json")
	write(t, global, `{"mcpServers": {"right": {"command": "right"}}}`)
	asked := []string{}
	lookup := func(name string) (Dir, bool) {
		asked = append(asked, name)
		if name == "work" {
			return Dir{Path: work, GlobalJSON: global}, true
		}
		return Dir{}, false
	}
	cfg := loadConfig(t, home, `{"configs": {"like-work": {"from": "work"}}}`)
	e, err := Resolve(cfg, home, lookup, "like-work")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(asked, []string{"work"}) {
		t.Errorf("profiles looked up: %q, want work", asked)
	}
	if want := object(t, `{"model": "sonnet"}`); !reflect.DeepEqual(e.Settings, want) {
		t.Errorf("Settings = %v, want %v", e.Settings, want)
	}
	if string(e.ClaudeMD) != "work's\n" {
		t.Errorf("CLAUDE.md = %q", e.ClaudeMD)
	}
	if want := map[string]string{"skills/w": filepath.Join(work, "skills", "w")}; !reflect.DeepEqual(e.Links, want) {
		t.Errorf("Links = %v, want %v", e.Links, want)
	}
	if want := object(t, `{"right": {"command": "right"}}`); !reflect.DeepEqual(e.MCP, want) {
		t.Errorf("MCP = %v, want the servers of the .claude.json the lookup gave", e.MCP)
	}
}

func TestResolveFromADirectory(t *testing.T) {
	home := newHome(t)
	makeBase(t, home, baseSettings)
	base := filepath.Join(home, "bases", "one")
	write(t, filepath.Join(base, "settings.json"), `{"theme": "dark"}`)
	write(t, filepath.Join(base, "commands", "x.md"), "x\n")
	write(t, filepath.Join(base, ".claude.json"), `{"mcpServers": {"dir": {"command": "dir"}}}`)
	cfg := loadConfig(t, home, `{"configs": {"tilde": {"from": "~/bases/one"}, "abs": {"from": "`+base+`"}}}`)
	for _, name := range []string{"tilde", "abs"} {
		// A directory is never looked up as a profile.
		lookup := func(profile string) (Dir, bool) {
			t.Errorf("%s: profile %q was looked up", name, profile)
			return Dir{}, false
		}
		e, err := Resolve(cfg, home, lookup, name)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if want := object(t, `{"theme": "dark"}`); !reflect.DeepEqual(e.Settings, want) {
			t.Errorf("%s: Settings = %v", name, e.Settings)
		}
		if e.HasClaudeMD {
			t.Errorf("%s: a CLAUDE.md the base does not have: %q", name, e.ClaudeMD)
		}
		if want := map[string]string{"commands/x.md": filepath.Join(base, "commands", "x.md")}; !reflect.DeepEqual(e.Links, want) {
			t.Errorf("%s: Links = %v", name, e.Links)
		}
		if want := object(t, `{"dir": {"command": "dir"}}`); !reflect.DeepEqual(e.MCP, want) {
			t.Errorf("%s: MCP = %v, want the directory's own .claude.json's", name, e.MCP)
		}
	}
}

func TestResolveSettingsOverlay(t *testing.T) {
	home := newHome(t)
	makeBase(t, home, `{
		"model": "opus",
		"cleanupPeriodDays": 1095,
		"permissions": {"allow": ["Bash(ls:*)"], "deny": ["Bash(rm:*)"]},
		"env": {"A": "1"},
		"enabledPlugins": {"a@gh": true, "b@gh": true},
		"extraKnownMarketplaces": {
			"gh":     {"source": {"source": "github", "repo": "o/r"}},
			"unused": {"source": {"source": "github", "repo": "u/u"}}
		}
	}`)
	cfg := loadConfig(t, home, `{"configs": {"work": {"from": "default",
		"settings": {
			"model": null,
			"never-there": null,
			"permissions": {"allow": ["Read"]},
			"ratio": 1.50,
			"big": 1e3,
			"theme": "dark",
			"enabledPlugins": {"a@gh": null, "c@gh": false, "p@extra": false},
			"extraKnownMarketplaces": {"unused": null, "extra": {"source": {"source": "github", "repo": "e/e"}}}
		},
		"plugins": ["p@extra"]}}}`)
	e, err := Resolve(cfg, home, noProfiles, "work")
	if err != nil {
		t.Fatal(err)
	}
	want := object(t, `{
		"cleanupPeriodDays": 1095,
		"permissions": {"allow": ["Read"]},
		"env": {"A": "1"},
		"ratio": 1.50,
		"big": 1e3,
		"theme": "dark",
		"enabledPlugins": {"b@gh": true, "c@gh": false, "p@extra": true},
		"extraKnownMarketplaces": {
			"gh":    {"source": {"source": "github", "repo": "o/r"}},
			"extra": {"source": {"source": "github", "repo": "e/e"}}
		}
	}`)
	if !reflect.DeepEqual(e.Settings, want) {
		t.Errorf("Settings:\n got %s\nwant %s", pretty(e.Settings), pretty(want))
	}
	// Numbers are written as they were read: 1.50 is not 1.5, 1095 is not
	// 1095.0 or 1.095e3.
	text := string(e.SettingsJSON())
	for _, part := range []string{`"ratio": 1.50,`, `"cleanupPeriodDays": 1095,`, `"big": 1e3,`} {
		if !strings.Contains(text, part) {
			t.Errorf("SettingsJSON has no %s:\n%s", part, text)
		}
	}
	if !reflect.DeepEqual(object(t, text), want) {
		t.Errorf("SettingsJSON does not decode to Settings:\n%s", text)
	}
	if !strings.HasSuffix(text, "}\n") || !strings.HasPrefix(text, "{\n  \"big\"") {
		t.Errorf("SettingsJSON is not indented with sorted keys and a final newline:\n%s", text)
	}
	wantPlugins := []Plugin{
		{ID: "b@gh", Marketplace: "gh", Source: "o/r"},
		{ID: "p@extra", Marketplace: "extra", Source: "e/e"},
	}
	if !reflect.DeepEqual(e.Plugins, wantPlugins) {
		t.Errorf("Plugins = %+v, want %+v", e.Plugins, wantPlugins)
	}

	// Resolving a config does not change the base's own file.
	if got := object(t, read(t, filepath.Join(home, "dot", "settings.json"))); got["model"] != "opus" {
		t.Errorf("the base's settings.json was changed: %v", got)
	}
}

// A settings overlay that removes enabledPlugins or empties it leaves no
// plugin.
func TestResolveSettingsRemovesAllPlugins(t *testing.T) {
	home := newHome(t)
	makeBase(t, home, `{"enabledPlugins": {"a@gh": true},
		"extraKnownMarketplaces": {"gh": {"source": {"source": "github", "repo": "o/r"}}}}`)
	cfg := loadConfig(t, home, `{"configs": {
		"none":  {"from": "default", "settings": {"enabledPlugins": null}},
		"entry": {"from": "default", "settings": {"enabledPlugins": {"a@gh": null}}}}}`)
	e, err := Resolve(cfg, home, noProfiles, "none")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := e.Settings["enabledPlugins"]; ok || len(e.Plugins) != 0 {
		t.Errorf("none: enabledPlugins = %v, Plugins = %v", e.Settings["enabledPlugins"], e.Plugins)
	}
	if e, err = Resolve(cfg, home, noProfiles, "entry"); err != nil {
		t.Fatal(err)
	}
	if got, _ := e.Settings["enabledPlugins"].(map[string]any); len(got) != 0 || len(e.Plugins) != 0 {
		t.Errorf("entry: enabledPlugins = %v, Plugins = %v", e.Settings["enabledPlugins"], e.Plugins)
	}
}

func TestResolveClaudeMD(t *testing.T) {
	home := newHome(t)
	makeBase(t, home, baseSettings)
	write(t, filepath.Join(home, "notes", "real.md"), "the config's own\n")
	symlink(t, filepath.Join(home, "notes", "real.md"), filepath.Join(home, "notes", "work.md"))
	cfg := loadConfig(t, home, `{"configs": {
		"work":    {"from": "default", "claude_md": "~/notes/work.md"},
		"clean-w": {"from": "clean", "claude_md": "~/notes/work.md"},
		"gone":    {"from": "default", "claude_md": "~/notes/absent.md"}}}`)
	for _, name := range []string{"work", "clean-w"} {
		e, err := Resolve(cfg, home, noProfiles, name)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if !e.HasClaudeMD || string(e.ClaudeMD) != "the config's own\n" {
			t.Errorf("%s: CLAUDE.md = %v %q, want the config's file in place of the base's", name, e.HasClaudeMD, e.ClaudeMD)
		}
	}
	_, err := Resolve(cfg, home, noProfiles, "gone")
	if err == nil || !strings.Contains(err.Error(), "config gone: claude_md") || !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a claude_md that is not there: err = %v", err)
	}
}

func TestResolveLinks(t *testing.T) {
	home := newHome(t)
	links := makeBase(t, home, baseSettings)
	write(t, filepath.Join(home, "mine", "skill", "SKILL.md"), "mine\n")
	write(t, filepath.Join(home, "mine", "keys.json"), "{}\n")
	cfg := loadConfig(t, home, `{"configs": {
		"work": {"from": "default", "links": {
			"skills/own": "~/mine/skill",
			"skills/more": "`+filepath.Join(home, "mine", "skill")+`",
			"keybindings.json": "~/mine/keys.json"}},
		"clean-w": {"from": "clean", "links": {"keybindings.json": "~/mine/keys.json"}},
		"gone":    {"from": "default", "links": {"skills/x": "~/mine/absent"}}}}`)
	e, err := Resolve(cfg, home, noProfiles, "work")
	if err != nil {
		t.Fatal(err)
	}
	want := maps.Clone(links)
	want["skills/own"] = filepath.Join(home, "mine", "skill") // replaces the base's
	want["skills/more"] = filepath.Join(home, "mine", "skill")
	want["keybindings.json"] = filepath.Join(home, "mine", "keys.json")
	if !reflect.DeepEqual(e.Links, want) {
		t.Errorf("Links:\n got %v\nwant %v", e.Links, want)
	}
	if e, err = Resolve(cfg, home, noProfiles, "clean-w"); err != nil {
		t.Fatal(err)
	}
	if want := map[string]string{"keybindings.json": filepath.Join(home, "mine", "keys.json")}; !reflect.DeepEqual(e.Links, want) {
		t.Errorf("clean-w: Links = %v, want %v", e.Links, want)
	}
	_, err = Resolve(cfg, home, noProfiles, "gone")
	if err == nil || !strings.Contains(err.Error(), "the link skills/x would lead nowhere") || !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a link to nothing: err = %v", err)
	}
}

const pluginSettings = `{
  "model": "opus",
  "cleanupPeriodDays": 1095,
  "statusLine": {"type": "command", "command": "~/.claude/bin/statusline.py"},
  "permissions": {"allow": ["Bash(ls:*)"], "deny": []},
  "enabledPlugins": {
    "a@gh": true,
    "b@dirm": true,
    "c@gitm": true,
    "d@known": true,
    "data@synced": true,
    "off@gh": false,
    "off@known2": false
  },
  "extraKnownMarketplaces": {
    "gh":   {"source": {"source": "github", "repo": "o/r"}},
    "dirm": {"source": {"source": "directory", "path": "/srv/market"}},
    "gitm": {"source": {"source": "git", "url": "https://example.com/m.git"}, "autoUpdate": true}
  }
}`

const knownMarketplaces = `{
  "gh":     {"source": {"source": "github", "repo": "not/this"}, "installLocation": "/base/plugins/marketplaces/gh"},
  "known":  {"source": {"source": "github", "repo": "k/k"}, "installLocation": "/base/plugins/marketplaces/known", "lastUpdated": "2026-12-07T00:00:00Z"},
  "known2": {"source": {"source": "github", "repo": "k/2"}, "installLocation": "/base/plugins/marketplaces/known2"}
}`

func TestResolveMarketplaces(t *testing.T) {
	home := newHome(t)
	makeBase(t, home, pluginSettings)
	write(t, filepath.Join(home, ".claude", "plugins", "known_marketplaces.json"), knownMarketplaces)
	e, err := Resolve(loadConfig(t, home, `{}`), home, noProfiles, "default")
	if err != nil {
		t.Fatal(err)
	}
	want := []Plugin{
		{ID: "a@gh", Marketplace: "gh", Source: "o/r"}, // the settings' own entry, not known_marketplaces.json's
		{ID: "b@dirm", Marketplace: "dirm", Source: "/srv/market"},
		{ID: "c@gitm", Marketplace: "gitm", Source: "https://example.com/m.git"},
		{ID: "d@known", Marketplace: "known", Source: "k/k"},
		{ID: "data@synced", Marketplace: "synced", Source: ""},
	}
	if !reflect.DeepEqual(e.Plugins, want) {
		t.Errorf("Plugins:\n got %+v\nwant %+v", e.Plugins, want)
	}
	// What `claude plugin marketplace add` will write is expected: the
	// base's entries as they are, and {"source": S} for the one only
	// known_marketplaces.json has. Nothing for a marketplace only a
	// switched-off plugin names, or one with no source.
	wantMarkets := object(t, `{
		"gh":    {"source": {"source": "github", "repo": "o/r"}},
		"dirm":  {"source": {"source": "directory", "path": "/srv/market"}},
		"gitm":  {"source": {"source": "git", "url": "https://example.com/m.git"}, "autoUpdate": true},
		"known": {"source": {"source": "github", "repo": "k/k"}}
	}`)
	if got := e.Settings["extraKnownMarketplaces"]; !reflect.DeepEqual(got, any(wantMarkets)) {
		t.Errorf("extraKnownMarketplaces:\n got %s\nwant %s", pretty(got), pretty(wantMarkets))
	}
	// enabledPlugins is the base's, the switched-off entries included.
	if got, want := e.Settings["enabledPlugins"], object(t, pluginSettings)["enabledPlugins"]; !reflect.DeepEqual(got, want) {
		t.Errorf("enabledPlugins = %v, want %v", got, want)
	}
	if len(e.Notes) != 1 || !strings.Contains(e.Notes[0], "data@synced") || !strings.Contains(e.Notes[0], "synced") {
		t.Errorf("Notes = %q, want one, about data@synced", e.Notes)
	}
	// The base's own settings.json is not what gained the entry.
	if got := object(t, read(t, filepath.Join(home, "dot", "settings.json"))); !reflect.DeepEqual(got, object(t, pluginSettings)) {
		t.Error("the base's settings.json was changed")
	}
}

// Kinds of source `claude plugin marketplace add` cannot be given leave
// the plugin without one, and say so.
func TestResolveMarketplaceSourceKinds(t *testing.T) {
	home := newHome(t)
	write(t, filepath.Join(home, ".claude", "settings.json"), `{
		"enabledPlugins": {"a@url": true, "b@file": true, "c@npm": true, "d@bare": true},
		"extraKnownMarketplaces": {
			"url":  {"source": {"source": "url", "url": "https://example.com/marketplace.json"}},
			"file": {"source": {"source": "file", "path": "/srv/marketplace.json"}},
			"npm":  {"source": {"source": "npm", "package": "x"}},
			"bare": {}
		}}`)
	e, err := Resolve(loadConfig(t, home, `{}`), home, noProfiles, "default")
	if err != nil {
		t.Fatal(err)
	}
	want := []Plugin{
		{ID: "a@url", Marketplace: "url", Source: "https://example.com/marketplace.json"},
		{ID: "b@file", Marketplace: "file", Source: "/srv/marketplace.json"},
		{ID: "c@npm", Marketplace: "npm", Why: `apply cannot add its marketplace npm, whose source is of the kind "npm"; add npm to the profile with claude plugin marketplace add, then install the plugin`},
		{ID: "d@bare", Marketplace: "bare", Why: "its marketplace bare is under extraKnownMarketplaces with no source apply can use; give it one (a GitHub repository, a git URL, a URL or a path) in " + filepath.Join(home, ".claude", "settings.json")},
	}
	if !reflect.DeepEqual(e.Plugins, want) {
		t.Errorf("Plugins = %+v, want %+v", e.Plugins, want)
	}
	// They are differences, not notes (TestDiffPluginsApplyCannotInstall).
	if len(e.Notes) != 0 {
		t.Errorf("Notes = %q, want none", e.Notes)
	}
}

// A plugin from Claude Code's plugin directory needs no marketplace:
// Claude Code resolves it itself, so apply installs it as it is, and it is
// an ordinary difference until then.
func TestPluginFromThePluginDirectory(t *testing.T) {
	home := newHome(t)
	write(t, filepath.Join(home, ".claude", "settings.json"), `{"enabledPlugins": {"g@anthropic-plugin-directory": true}}`)
	e, err := Resolve(loadConfig(t, home, `{}`), home, noProfiles, "default")
	if err != nil {
		t.Fatal(err)
	}
	if want := []Plugin{{ID: "g@anthropic-plugin-directory", Marketplace: "anthropic-plugin-directory", Directory: true}}; !reflect.DeepEqual(e.Plugins, want) {
		t.Errorf("Plugins = %+v, want %+v", e.Plugins, want)
	}
	if len(e.Notes) != 0 {
		t.Errorf("Notes = %q, want none", e.Notes)
	}
	profile := filepath.Join(home, ".claude-work")
	mkdir(t, profile)
	if _, err := ApplyFiles(e, profile, false); err != nil {
		t.Fatal(err)
	}
	dir := Dir{Path: profile, GlobalJSON: filepath.Join(profile, ".claude.json")}
	write(t, dir.GlobalJSON, `{}`)
	diffs, err := Diff(e, dir)
	if err != nil {
		t.Fatal(err)
	}
	expect(t, diffs, Difference{Kind: KindPlugin, Key: "g@anthropic-plugin-directory", What: "switched on, and not installed"})
}

// What mends a plugin apply cannot install depends on its marketplace's
// entry, and, for a built-in config, which has no settings of its own, is
// done in its base's settings.json.
func TestPluginWhy(t *testing.T) {
	home := newHome(t)
	write(t, filepath.Join(home, ".claude", "settings.json"), `{
		"enabledPlugins": {"a@none": true, "b@str": true, "c@norepo": true, "d@pin": true, "e@sub": true},
		"extraKnownMarketplaces": {
			"str":    {"source": "o/r"},
			"norepo": {"source": {"source": "github"}},
			"pin":    {"source": {"source": "git", "url": "https://example.com/m.git", "ref": "dev"}},
			"sub":    {"source": {"source": "github", "repo": "o/r", "path": "sub"}}
		}}`)
	cfg := loadConfig(t, home, `{"configs": {"mine": {"from": "default"}}}`)
	base := filepath.Join(home, ".claude", "settings.json")
	noSource := func(market, where string) string {
		return "its marketplace " + market + " is under extraKnownMarketplaces with no source apply can use; give it one (a GitHub repository, a git URL, a URL or a path) in " + where
	}
	pinned := func(market string) string {
		return "apply cannot add its marketplace " + market + ", whose source names a branch, a tag or a subdirectory; add " + market + " to the profile with claude plugin marketplace add, then install the plugin"
	}
	for config, where := range map[string]string{"default": base, "mine": "the config's settings"} {
		e, err := Resolve(cfg, home, noProfiles, config)
		if err != nil {
			t.Fatal(err)
		}
		got := map[string]string{}
		for _, p := range e.Plugins {
			got[p.ID] = p.Why
		}
		want := map[string]string{
			"a@none":   "no source is known for its marketplace none, so apply cannot install it; list none under extraKnownMarketplaces in " + where,
			"b@str":    noSource("str", where),
			"c@norepo": noSource("norepo", where),
			"d@pin":    pinned("pin"),
			"e@sub":    pinned("sub"),
		}
		if !maps.Equal(got, want) {
			t.Errorf("%s: Why\n got %q\nwant %q", config, got, want)
		}
	}
}

// A clean config's plugins get their marketplaces' sources from the default
// profile's known_marketplaces.json: clean has no base of its own.
func TestResolveCleanWithPlugins(t *testing.T) {
	home := newHome(t)
	makeBase(t, home, pluginSettings)
	write(t, filepath.Join(home, ".claude", "plugins", "known_marketplaces.json"), knownMarketplaces)
	cfg := loadConfig(t, home, `{"configs": {"bare-review": {"from": "clean",
		"plugins": ["review@known", "data@synced", "x@gh"]}}}`)
	e, err := Resolve(cfg, home, noProfiles, "bare-review")
	if err != nil {
		t.Fatal(err)
	}
	want := object(t, `{
		"statusLine": {"type": "command", "command": "~/.claude/bin/statusline.py"},
		"enabledPlugins": {"review@known": true, "data@synced": true, "x@gh": true},
		"extraKnownMarketplaces": {
			"known": {"source": {"source": "github", "repo": "k/k"}},
			"gh":    {"source": {"source": "github", "repo": "not/this"}}
		}
	}`)
	if !reflect.DeepEqual(e.Settings, want) {
		t.Errorf("Settings:\n got %s\nwant %s", pretty(e.Settings), pretty(want))
	}
	wantPlugins := []Plugin{
		{ID: "data@synced", Marketplace: "synced"},
		{ID: "review@known", Marketplace: "known", Source: "k/k"},
		// The default profile's settings are not a clean config's: its
		// extraKnownMarketplaces entry for gh (o/r) is not used.
		{ID: "x@gh", Marketplace: "gh", Source: "not/this"},
	}
	if !reflect.DeepEqual(e.Plugins, wantPlugins) {
		t.Errorf("Plugins = %+v, want %+v", e.Plugins, wantPlugins)
	}
	if e.HasClaudeMD || len(e.Links) != 0 || len(e.MCP) != 0 {
		t.Errorf("a clean config with plugins took more from the default profile: %+v", e)
	}
	if len(e.Notes) != 1 || !hasNote(e, "data@synced") {
		t.Errorf("Notes = %q", e.Notes)
	}
}

// A config made from a profile looks its marketplaces up in that profile,
// not in the default one.
func TestResolveMarketplacesFromTheBaseProfile(t *testing.T) {
	home := newHome(t)
	write(t, filepath.Join(home, ".claude", "plugins", "known_marketplaces.json"), knownMarketplaces)
	work := filepath.Join(home, ".claude-work")
	write(t, filepath.Join(work, "settings.json"), `{"enabledPlugins": {"p@known": true}}`)
	write(t, filepath.Join(work, "plugins", "known_marketplaces.json"),
		`{"known": {"source": {"source": "directory", "path": "/work/market"}, "installLocation": "/x"}}`)
	lookup := func(string) (Dir, bool) {
		return Dir{Path: work, GlobalJSON: filepath.Join(work, ".claude.json")}, true
	}
	e, err := Resolve(loadConfig(t, home, `{"configs": {"w": {"from": "work"}}}`), home, lookup, "w")
	if err != nil {
		t.Fatal(err)
	}
	if want := []Plugin{{ID: "p@known", Marketplace: "known", Source: "/work/market"}}; !reflect.DeepEqual(e.Plugins, want) {
		t.Errorf("Plugins = %+v, want %+v", e.Plugins, want)
	}
	want := object(t, `{"known": {"source": {"source": "directory", "path": "/work/market"}}}`)
	if got := e.Settings["extraKnownMarketplaces"]; !reflect.DeepEqual(got, any(want)) {
		t.Errorf("extraKnownMarketplaces = %s, want %s", pretty(got), pretty(want))
	}
}

// ---- Installed, Marketplaces, MCPServers ----

func TestInstalled(t *testing.T) {
	dir := t.TempDir()
	got, err := Installed(dir)
	if err != nil || got == nil || len(got) != 0 {
		t.Errorf("no file: %v, %v, want an empty map", got, err)
	}
	write(t, filepath.Join(dir, "plugins", "installed_plugins.json"), `{"version": 2, "plugins": {
		"a@m": [{"scope": "user", "installPath": "/x", "version": "1.0"}],
		"two@m": [{"scope": "user"}, {"scope": "project"}],
		"none@m": []}}`)
	got, err = Installed(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !got["a@m"] || !got["two@m"] || got["none@m"] || got["other@m"] {
		t.Errorf("Installed = %v, want a@m and two@m only", got)
	}
	write(t, filepath.Join(dir, "plugins", "installed_plugins.json"), `{"plugins": [`)
	if _, err := Installed(dir); err == nil || !strings.Contains(err.Error(), "installed_plugins.json") {
		t.Errorf("a broken file: err = %v, want it to name the file", err)
	}
}

func TestMarketplaces(t *testing.T) {
	dir := t.TempDir()
	got, err := Marketplaces(dir)
	if err != nil || got == nil || len(got) != 0 {
		t.Errorf("no file: %v, %v, want an empty map", got, err)
	}
	write(t, filepath.Join(dir, "plugins", "known_marketplaces.json"), knownMarketplaces)
	got, err = Marketplaces(dir)
	if want := map[string]bool{"gh": true, "known": true, "known2": true}; err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("Marketplaces = %v, %v, want %v", got, err, want)
	}
	write(t, filepath.Join(dir, "plugins", "known_marketplaces.json"), `nonsense`)
	if _, err := Marketplaces(dir); err == nil {
		t.Error("a broken file gave no error")
	}
}

func TestMCPServers(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ".claude.json")
	got, err := MCPServers(path)
	if err != nil || len(got) != 0 {
		t.Errorf("no file: %v, %v", got, err)
	}
	write(t, path, `{"numStartups": 3}`)
	if got, err = MCPServers(path); err != nil || len(got) != 0 {
		t.Errorf("no mcpServers: %v, %v", got, err)
	}
	// Only the servers for every project: not a project's own.
	write(t, path, `{"mcpServers": `+baseMCP+`, "projects": {"/p": {"mcpServers": {"proj": {"command": "p"}}}}}`)
	if got, err = MCPServers(path); err != nil || !reflect.DeepEqual(got, object(t, baseMCP)) {
		t.Errorf("MCPServers = %v, %v, want %v", got, err, object(t, baseMCP))
	}
	write(t, path, `{"mcpServers": `)
	if _, err = MCPServers(path); err == nil || !strings.Contains(err.Error(), path) {
		t.Errorf("a broken file: err = %v, want it to name the file", err)
	}
}

// ---- a profile that matches its config ----

// fixture is a profile that matches the default config of its home: files
// and links from ApplyFiles, every installable plugin installed, the same
// MCP servers.
type fixture struct {
	home string
	e    *Expected
	dir  Dir
}

func newFixture(t *testing.T) fixture {
	t.Helper()
	home := newHome(t)
	makeBase(t, home, pluginSettings)
	write(t, filepath.Join(home, ".claude", "plugins", "known_marketplaces.json"), knownMarketplaces)
	e, err := Resolve(loadConfig(t, home, `{}`), home, noProfiles, "default")
	if err != nil {
		t.Fatal(err)
	}
	profile := filepath.Join(home, ".claude-work")
	mkdir(t, profile)
	if _, err := ApplyFiles(e, profile, false); err != nil {
		t.Fatal(err)
	}
	installed := map[string]any{}
	for _, p := range e.Plugins {
		if p.Source != "" {
			installed[p.ID] = []any{map[string]any{"scope": "user", "installPath": "/x/" + p.ID}}
		}
	}
	if len(installed) != 4 {
		t.Fatalf("the fixture has %d installable plugins, want 4: %+v", len(installed), e.Plugins)
	}
	data, _ := json.Marshal(map[string]any{"version": 2, "plugins": installed})
	write(t, filepath.Join(profile, "plugins", "installed_plugins.json"), string(data))
	write(t, filepath.Join(profile, ".claude.json"), `{"oauthAccount": {"emailAddress": "w@example.com"}, "mcpServers": `+baseMCP+`}`)
	return fixture{home: home, e: e, dir: Dir{Path: profile, GlobalJSON: filepath.Join(profile, ".claude.json")}}
}

func (f fixture) path(parts ...string) string {
	return filepath.Join(append([]string{f.dir.Path}, parts...)...)
}

func (f fixture) diff(t *testing.T) []Difference {
	t.Helper()
	diffs, err := Diff(f.e, f.dir)
	if err != nil {
		t.Fatal(err)
	}
	return diffs
}

// editSettings rewrites the profile's settings.json after change.
func (f fixture) editSettings(t *testing.T, change func(s map[string]any)) {
	t.Helper()
	s := object(t, read(t, f.path("settings.json")))
	change(s)
	data, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	write(t, f.path("settings.json"), string(data))
}

// show is the differences as text, for a failure message.
func show(diffs []Difference) string {
	var b strings.Builder
	for _, d := range diffs {
		fmt.Fprintf(&b, "\n  {Kind: %q, Key: %q, Entry: %q, What: %q, Have: %q, Want: %q}", d.Kind, d.Key, d.Entry, d.What, d.Have, d.Want)
	}
	if b.Len() == 0 {
		return " none"
	}
	return b.String()
}

// expect checks the differences are exactly want, in order. A want's Have
// and Want are compared as text, nil being the same as empty.
func expect(t *testing.T, got []Difference, want ...Difference) {
	t.Helper()
	same := len(got) == len(want)
	for i := 0; same && i < len(got); i++ {
		g, w := got[i], want[i]
		same = g.Kind == w.Kind && g.Key == w.Key && g.Entry == w.Entry && g.What == w.What &&
			bytes.Equal(g.Have, w.Have) && bytes.Equal(g.Want, w.Want)
	}
	if !same {
		t.Errorf("differences:\n got:%s\nwant:%s", show(got), show(want))
	}
}

// reversed is a JSON object's text with its keys in the opposite of sorted
// order, on one line, at every level.
func reversed(v any) string {
	m, ok := v.(map[string]any)
	if !ok {
		if list, ok := v.([]any); ok {
			parts := make([]string, len(list))
			for i, e := range list {
				parts[i] = reversed(e)
			}
			return "[" + strings.Join(parts, " , ") + "]"
		}
		data, _ := json.Marshal(v)
		return string(data)
	}
	keys := slices.Sorted(maps.Keys(m))
	slices.Reverse(keys)
	parts := make([]string, len(keys))
	for i, k := range keys {
		name, _ := json.Marshal(k)
		parts[i] = string(name) + " :\t" + reversed(m[k])
	}
	return "{ " + strings.Join(parts, " ,\n") + " }"
}

// A profile straight out of `new` passes doctor: the files ApplyFiles
// writes, the plugins installed and the MCP servers added are all there
// is to it.
func TestDiffNewProfileMatches(t *testing.T) {
	f := newFixture(t)
	if diffs := f.diff(t); len(diffs) != 0 {
		t.Errorf("a new profile differs from its config:%s", show(diffs))
	}
}

// The same for each kind of config, with nothing but what ApplyFiles makes
// where the config has no plugin and no MCP server.
func TestDiffNewProfileMatchesEachConfig(t *testing.T) {
	home := newHome(t)
	makeBase(t, home, baseSettings)
	write(t, filepath.Join(home, ".claude", "plugins", "known_marketplaces.json"), knownMarketplaces)
	write(t, filepath.Join(home, "notes.md"), "notes\n")
	cfg := loadConfig(t, home, `{"configs": {
		"work": {"from": "default", "settings": {"model": null, "ratio": 1.50}, "claude_md": "~/notes.md",
			"links": {"keybindings.json": "~/notes.md"}},
		"bare-review": {"from": "clean", "plugins": ["review@known", "data@synced"]}}}`)
	for _, name := range []string{"default", "clean", "work", "bare-review"} {
		e, err := Resolve(cfg, home, noProfiles, name)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		profile := filepath.Join(home, ".claude-"+name)
		mkdir(t, profile)
		if _, err := ApplyFiles(e, profile, false); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		installed := map[string]any{}
		for _, p := range e.Plugins {
			if p.Source != "" {
				installed[p.ID] = []any{map[string]any{"scope": "user"}}
			}
		}
		data, _ := json.Marshal(map[string]any{"version": 2, "plugins": installed})
		write(t, filepath.Join(profile, "plugins", "installed_plugins.json"), string(data))
		servers, _ := json.Marshal(e.MCP)
		write(t, filepath.Join(profile, ".claude.json"), `{"mcpServers": `+string(servers)+`}`)
		diffs, err := Diff(e, Dir{Path: profile, GlobalJSON: filepath.Join(profile, ".claude.json")})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(diffs) != 0 {
			t.Errorf("%s: a new profile differs from its config:%s", name, show(diffs))
		}
	}
}

// An empty config and a profile directory holding nothing match.
func TestDiffEmptyConfigEmptyProfile(t *testing.T) {
	home := newHome(t)
	e, err := Resolve(loadConfig(t, home, `{}`), home, noProfiles, "clean")
	if err != nil {
		t.Fatal(err)
	}
	profile := filepath.Join(home, ".claude-new")
	mkdir(t, profile)
	diffs, err := Diff(e, Dir{Path: profile, GlobalJSON: filepath.Join(profile, ".claude.json")})
	if err != nil || len(diffs) != 0 {
		t.Errorf("Diff = %s, %v", show(diffs), err)
	}
}

func TestDiffSettings(t *testing.T) {
	t.Run("a key differs", func(t *testing.T) {
		f := newFixture(t)
		f.editSettings(t, func(s map[string]any) { s["model"] = "sonnet" })
		expect(t, f.diff(t), Difference{Kind: KindSettings, Key: "model", What: "differs",
			Have: []byte("\"sonnet\"\n"), Want: []byte("\"opus\"\n")})
	})
	t.Run("a key is missing", func(t *testing.T) {
		f := newFixture(t)
		f.editSettings(t, func(s map[string]any) { delete(s, "permissions") })
		expect(t, f.diff(t), Difference{Kind: KindSettings, Key: "permissions", What: "missing",
			Want: []byte("{\n  \"allow\": [\n    \"Bash(ls:*)\"\n  ],\n  \"deny\": []\n}\n")})
	})
	t.Run("a key is extra", func(t *testing.T) {
		f := newFixture(t)
		f.editSettings(t, func(s map[string]any) { s["extra"] = map[string]any{"B": "2", "A": "<1>"} })
		expect(t, f.diff(t), Difference{Kind: KindSettings, Key: "extra", What: "not in the config",
			Have: []byte("{\n  \"A\": \"<1>\",\n  \"B\": \"2\"\n}\n")})
	})
	t.Run("env differs, and its values are not shown", func(t *testing.T) {
		f := newFixture(t)
		f.editSettings(t, func(s map[string]any) { s["env"] = map[string]any{"TOKEN": "sekrit"} })
		expect(t, f.diff(t), Difference{Kind: KindSettings, Key: "env", What: "not in the config"})
		changes, err := ApplyFiles(f.e, f.dir.Path, true)
		if err != nil || len(changes) != 1 || strings.Contains(string(changes[0].Have)+string(changes[0].Want), "sekrit") ||
			!strings.Contains(string(changes[0].Have), `"TOKEN": "(not shown)"`) {
			t.Errorf("ApplyFiles = %+v, %v", changes, err)
		}
	})
	t.Run("a nested value differs", func(t *testing.T) {
		f := newFixture(t)
		f.editSettings(t, func(s map[string]any) {
			s["permissions"] = map[string]any{"allow": []any{"Bash(ls:*)", "Read"}, "deny": []any{}}
		})
		expect(t, f.diff(t), Difference{Kind: KindSettings, Key: "permissions", What: "differs",
			Have: []byte("{\n  \"allow\": [\n    \"Bash(ls:*)\",\n    \"Read\"\n  ],\n  \"deny\": []\n}\n"),
			Want: []byte("{\n  \"allow\": [\n    \"Bash(ls:*)\"\n  ],\n  \"deny\": []\n}\n")})
	})
	t.Run("several keys, in the keys' order", func(t *testing.T) {
		f := newFixture(t)
		f.editSettings(t, func(s map[string]any) {
			s["theme"] = "dark"
			s["model"] = "sonnet"
			delete(s, "cleanupPeriodDays")
		})
		expect(t, f.diff(t),
			Difference{Kind: KindSettings, Key: "cleanupPeriodDays", What: "missing", Want: []byte("1095\n")},
			Difference{Kind: KindSettings, Key: "model", What: "differs", Have: []byte("\"sonnet\"\n"), Want: []byte("\"opus\"\n")},
			Difference{Kind: KindSettings, Key: "theme", What: "not in the config", Have: []byte("\"dark\"\n")})
	})
	t.Run("enabledPlugins, by entry", func(t *testing.T) {
		f := newFixture(t)
		f.editSettings(t, func(s map[string]any) {
			plugins := s["enabledPlugins"].(map[string]any)
			plugins["a@gh"] = false
			delete(plugins, "off@gh")
			plugins["x@y"] = true
		})
		expect(t, f.diff(t),
			Difference{Kind: KindSettings, Key: "enabledPlugins", Entry: "a@gh", What: "differs", Have: []byte("false\n"), Want: []byte("true\n")},
			Difference{Kind: KindSettings, Key: "enabledPlugins", Entry: "off@gh", What: "missing", Want: []byte("false\n")},
			Difference{Kind: KindSettings, Key: "enabledPlugins", Entry: "x@y", What: "not in the config", Have: []byte("true\n")})
	})
	t.Run("enabledPlugins missing whole, by entry", func(t *testing.T) {
		f := newFixture(t)
		f.editSettings(t, func(s map[string]any) { delete(s, "enabledPlugins") })
		diffs := f.diff(t)
		if len(diffs) != 7 {
			t.Fatalf("want one difference per entry of enabledPlugins, got:%s", show(diffs))
		}
		for _, d := range diffs {
			if d.Kind != KindSettings || d.Key != "enabledPlugins" || d.Entry == "" || d.What != "missing" {
				t.Errorf("unexpected:%s", show([]Difference{d}))
			}
		}
	})
	t.Run("extraKnownMarketplaces, by entry", func(t *testing.T) {
		f := newFixture(t)
		f.editSettings(t, func(s map[string]any) {
			markets := s["extraKnownMarketplaces"].(map[string]any)
			markets["gh"] = map[string]any{"source": map[string]any{"source": "github", "repo": "o/fork"}}
			// The entry the config expects because a plugin needs it, from
			// known_marketplaces.json.
			delete(markets, "known")
			markets["mine"] = map[string]any{"source": map[string]any{"source": "directory", "path": "/m"}}
		})
		expect(t, f.diff(t),
			Difference{Kind: KindSettings, Key: "extraKnownMarketplaces", Entry: "gh", What: "differs",
				Have: []byte("{\n  \"source\": {\n    \"repo\": \"o/fork\",\n    \"source\": \"github\"\n  }\n}\n"),
				Want: []byte("{\n  \"source\": {\n    \"repo\": \"o/r\",\n    \"source\": \"github\"\n  }\n}\n")},
			Difference{Kind: KindSettings, Key: "extraKnownMarketplaces", Entry: "known", What: "missing",
				Want: []byte("{\n  \"source\": {\n    \"repo\": \"k/k\",\n    \"source\": \"github\"\n  }\n}\n")},
			Difference{Kind: KindSettings, Key: "extraKnownMarketplaces", Entry: "mine", What: "not in the config",
				Have: []byte("{\n  \"source\": {\n    \"path\": \"/m\",\n    \"source\": \"directory\"\n  }\n}\n")})
	})
	t.Run("enabledPlugins that is not an object, whole", func(t *testing.T) {
		f := newFixture(t)
		f.editSettings(t, func(s map[string]any) { s["enabledPlugins"] = "all" })
		diffs := f.diff(t)
		if len(diffs) != 1 || diffs[0].Key != "enabledPlugins" || diffs[0].Entry != "" || diffs[0].What != "differs" || string(diffs[0].Have) != "\"all\"\n" {
			t.Errorf("got:%s", show(diffs))
		}
	})
	t.Run("key order and layout do not matter", func(t *testing.T) {
		f := newFixture(t)
		text := reversed(object(t, read(t, f.path("settings.json"))))
		if text == read(t, f.path("settings.json")) || !strings.HasPrefix(text, `{ "statusLine"`) {
			t.Fatalf("the rewritten text is not in another order:\n%s", text)
		}
		write(t, f.path("settings.json"), text)
		expect(t, f.diff(t))
	})
	t.Run("no settings.json", func(t *testing.T) {
		f := newFixture(t)
		remove(t, f.path("settings.json"))
		diffs := f.diff(t)
		var keys []string
		for _, d := range diffs {
			if d.Kind != KindSettings || d.What != "missing" {
				t.Errorf("unexpected:%s", show([]Difference{d}))
			}
			if d.Entry == "" {
				keys = append(keys, d.Key)
			}
		}
		if want := []string{"cleanupPeriodDays", "model", "permissions", "statusLine"}; !reflect.DeepEqual(keys, want) {
			t.Errorf("whole keys reported missing: %q, want %q", keys, want)
		}
	})
	t.Run("settings.json that is not JSON", func(t *testing.T) {
		f := newFixture(t)
		write(t, f.path("settings.json"), `{"model": `)
		// One difference, which apply mends: not an error that stops doctor.
		diffs, err := Diff(f.e, f.dir)
		if err != nil || len(diffs) != 1 || diffs[0].Kind != KindSettings || !strings.Contains(diffs[0].What, "not a JSON object") || len(diffs[0].Have) != 0 {
			t.Fatalf("Diff = %s, %v, want one settings difference", show(diffs), err)
		}
		changes, err := ApplyFiles(f.e, f.dir.Path, false)
		if err != nil || len(changes) != 1 {
			t.Fatalf("ApplyFiles = %+v, %v", changes, err)
		}
		if diffs, err := Diff(f.e, f.dir); err != nil || len(diffs) != 0 {
			t.Errorf("after apply: %s, %v", show(diffs), err)
		}
	})
	t.Run("settings.json that is a link", func(t *testing.T) {
		f := newFixture(t)
		data, err := os.ReadFile(f.path("settings.json"))
		if err != nil {
			t.Fatal(err)
		}
		elsewhere := filepath.Join(t.TempDir(), "settings.json")
		write(t, elsewhere, string(data))
		remove(t, f.path("settings.json"))
		if err := os.Symlink(elsewhere, f.path("settings.json")); err != nil {
			t.Fatal(err)
		}
		diffs, err := Diff(f.e, f.dir)
		if err != nil || len(diffs) != 1 || !strings.Contains(diffs[0].What, "a link to "+elsewhere) {
			t.Errorf("Diff = %s, %v, want the link reported", show(diffs), err)
		}
	})
}

func TestDiffClaudeMD(t *testing.T) {
	t.Run("missing", func(t *testing.T) {
		f := newFixture(t)
		remove(t, f.path("CLAUDE.md"))
		expect(t, f.diff(t), Difference{Kind: KindClaudeMD, What: "missing", Want: []byte(baseClaudeMD)})
	})
	t.Run("differs", func(t *testing.T) {
		f := newFixture(t)
		write(t, f.path("CLAUDE.md"), "# Global instructions\n\nBe long.\n")
		expect(t, f.diff(t), Difference{Kind: KindClaudeMD, What: "differs",
			Have: []byte("# Global instructions\n\nBe long.\n"), Want: []byte(baseClaudeMD)})
	})
	t.Run("differs by one final byte", func(t *testing.T) {
		f := newFixture(t)
		write(t, f.path("CLAUDE.md"), strings.TrimSuffix(baseClaudeMD, "\n"))
		diffs := f.diff(t)
		if len(diffs) != 1 || diffs[0].Kind != KindClaudeMD || diffs[0].What != "differs" {
			t.Errorf("CLAUDE.md is compared byte for byte; got:%s", show(diffs))
		}
	})
	t.Run("a link, to the same content", func(t *testing.T) {
		f := newFixture(t)
		target := filepath.Join(f.home, "dot", "home", "CLAUDE.md")
		remove(t, f.path("CLAUDE.md"))
		symlink(t, target, f.path("CLAUDE.md"))
		expect(t, f.diff(t), Difference{Kind: KindClaudeMD, What: "a link to " + target + ", not a copy",
			Have: []byte(baseClaudeMD), Want: []byte(baseClaudeMD)})
	})
	t.Run("a link to nothing", func(t *testing.T) {
		f := newFixture(t)
		remove(t, f.path("CLAUDE.md"))
		symlink(t, filepath.Join(f.home, "absent.md"), f.path("CLAUDE.md"))
		diffs := f.diff(t)
		if len(diffs) != 1 || diffs[0].Kind != KindClaudeMD || !strings.Contains(diffs[0].What, "a link to "+filepath.Join(f.home, "absent.md")) {
			t.Errorf("got:%s", show(diffs))
		}
	})
	t.Run("extra", func(t *testing.T) {
		f := newFixture(t)
		f.e.ClaudeMD, f.e.HasClaudeMD = nil, false
		expect(t, f.diff(t), Difference{Kind: KindClaudeMD, What: "the config gives none", Have: []byte(baseClaudeMD)})
	})
	t.Run("none, and the config gives none", func(t *testing.T) {
		f := newFixture(t)
		f.e.ClaudeMD, f.e.HasClaudeMD = nil, false
		remove(t, f.path("CLAUDE.md"))
		expect(t, f.diff(t))
	})
}

func TestDiffLinks(t *testing.T) {
	t.Run("missing", func(t *testing.T) {
		f := newFixture(t)
		remove(t, f.path("skills", "own"))
		expect(t, f.diff(t), Difference{Kind: KindLink, Key: "skills/own",
			What: "missing (a link to " + filepath.Join(f.home, ".claude", "skills", "own") + ")"})
	})
	t.Run("a whole link directory missing", func(t *testing.T) {
		f := newFixture(t)
		remove(t, f.path("commands"))
		diffs := f.diff(t)
		if len(diffs) != 2 || diffs[0].Key != "commands/again.md" || diffs[1].Key != "commands/c.md" ||
			!strings.HasPrefix(diffs[0].What, "missing") || !strings.HasPrefix(diffs[1].What, "missing") {
			t.Errorf("got:%s", show(diffs))
		}
	})
	t.Run("leads elsewhere", func(t *testing.T) {
		f := newFixture(t)
		elsewhere := filepath.Join(f.home, "dot", "skills", "linked")
		remove(t, f.path("skills", "own"))
		symlink(t, elsewhere, f.path("skills", "own"))
		expect(t, f.diff(t), Difference{Kind: KindLink, Key: "skills/own",
			What: "leads to " + elsewhere + ", not " + filepath.Join(f.home, ".claude", "skills", "own")})
	})
	t.Run("a regular file in its place", func(t *testing.T) {
		f := newFixture(t)
		remove(t, f.path("agents", "a.md"))
		write(t, f.path("agents", "a.md"), "agent\n") // the same content: still not a link
		expect(t, f.diff(t), Difference{Kind: KindLink, Key: "agents/a.md",
			What: "not a link (it should lead to " + filepath.Join(f.home, ".claude", "agents", "a.md") + ")"})
	})
	t.Run("a directory in its place", func(t *testing.T) {
		f := newFixture(t)
		remove(t, f.path("skills", "own"))
		mkdir(t, f.path("skills", "own"))
		diffs := f.diff(t)
		if len(diffs) != 1 || diffs[0].Kind != KindLink || diffs[0].Key != "skills/own" || !strings.HasPrefix(diffs[0].What, "not a link") {
			t.Errorf("got:%s", show(diffs))
		}
	})
	t.Run("dangling", func(t *testing.T) {
		f := newFixture(t)
		target := filepath.Join(f.home, ".claude", "output-styles", "o.md")
		remove(t, target)
		expect(t, f.diff(t), Difference{Kind: KindLink, Key: "output-styles/o.md",
			What: "leads nowhere: " + target + " is gone"})
	})
	t.Run("a link the config does not give", func(t *testing.T) {
		f := newFixture(t)
		target := filepath.Join(f.home, "dot", "skills", "linked")
		symlink(t, target, f.path("skills", "stale"))
		symlink(t, filepath.Join(f.home, "nowhere"), f.path("output-styles", "gone.md"))
		// The profile's own: a regular directory and a regular file, and
		// what Claude Code keeps in skills/synced, link or not.
		write(t, f.path("skills", "mine", "SKILL.md"), "mine\n")
		write(t, f.path("agents", "mine.md"), "mine\n")
		symlink(t, target, f.path("skills", "synced"))
		// A link outside the link directories is not looked at.
		symlink(t, target, f.path("elsewhere"))
		expect(t, f.diff(t),
			Difference{Kind: KindLink, Key: "skills/stale", What: "a link the config does not give (to " + target + ")"},
			Difference{Kind: KindLink, Key: "output-styles/gone.md", What: "a link the config does not give (to " + filepath.Join(f.home, "nowhere") + ")"})
	})
	t.Run("skills/synced a directory", func(t *testing.T) {
		f := newFixture(t)
		write(t, f.path("skills", "synced", "x", "SKILL.md"), "x\n")
		expect(t, f.diff(t))
	})
}

// A plugin switched on whose marketplace apply cannot add is a difference
// until it is installed, saying why; one synced from the account is not:
// Claude Code syncs it itself.
func TestDiffPluginsApplyCannotInstall(t *testing.T) {
	home := newHome(t)
	makeBase(t, home, pluginSettings)
	write(t, filepath.Join(home, ".claude", "plugins", "known_marketplaces.json"), knownMarketplaces)
	cfg := loadConfig(t, home, `{"configs": {"more": {"from": "default", "plugins": ["lone@nowhere", "pinned@pin"],
		"settings": {"extraKnownMarketplaces": {"pin": {"source": {"source": "github", "repo": "o/p", "ref": "dev"}}}}}}}`)
	e, err := Resolve(cfg, home, noProfiles, "more")
	if err != nil {
		t.Fatal(err)
	}
	nowhere := "no source is known for its marketplace nowhere, so apply cannot install it; list nowhere under extraKnownMarketplaces in the config's settings"
	pin := "apply cannot add its marketplace pin, whose source names a branch, a tag or a subdirectory; add pin to the profile with claude plugin marketplace add, then install the plugin"
	why := map[string]string{}
	for _, p := range e.Plugins {
		why[p.ID] = p.Why
	}
	if want := map[string]string{"a@gh": "", "b@dirm": "", "c@gitm": "", "d@known": "", "data@synced": "", "lone@nowhere": nowhere, "pinned@pin": pin}; !maps.Equal(why, want) {
		t.Errorf("Why:\n got %q\nwant %q", why, want)
	}
	// Only the synced plugin is left to a note: the others are differences.
	if len(e.Notes) != 1 || !strings.Contains(e.Notes[0], "data@synced") {
		t.Errorf("Notes = %q, want one, about data@synced", e.Notes)
	}
	profile := filepath.Join(home, ".claude-more")
	mkdir(t, profile)
	if _, err := ApplyFiles(e, profile, false); err != nil {
		t.Fatal(err)
	}
	dir := Dir{Path: profile, GlobalJSON: filepath.Join(profile, ".claude.json")}
	write(t, dir.GlobalJSON, `{"mcpServers": `+baseMCP+`}`)
	installed := `"a@gh": [{}], "b@dirm": [{}], "c@gitm": [{}], "d@known": [{}]`
	write(t, filepath.Join(profile, "plugins", "installed_plugins.json"), `{"version": 2, "plugins": {`+installed+`}}`)
	diffs, err := Diff(e, dir)
	if err != nil {
		t.Fatal(err)
	}
	expect(t, diffs,
		Difference{Kind: KindPluginUnreachable, Key: "lone@nowhere", What: "switched on, and not installed: " + nowhere},
		Difference{Kind: KindPluginUnreachable, Key: "pinned@pin", What: "switched on, and not installed: " + pin})
	for _, d := range diffs {
		if !d.Mismatch() || d.Name() != "plugin "+d.Key {
			t.Errorf("%s: Mismatch %v, Name %q", d.Key, d.Mismatch(), d.Name())
		}
	}
	// A marketplace the profile knows already is one apply installs from.
	write(t, filepath.Join(profile, "plugins", "known_marketplaces.json"), `{"nowhere": {"source": {"source": "github", "repo": "o/n"}}}`)
	diffs, err = Diff(e, dir)
	if err != nil {
		t.Fatal(err)
	}
	expect(t, diffs,
		Difference{Kind: KindPlugin, Key: "lone@nowhere", What: "switched on, and not installed"},
		Difference{Kind: KindPluginUnreachable, Key: "pinned@pin", What: "switched on, and not installed: " + pin})
	// Installed by hand, they match.
	write(t, filepath.Join(profile, "plugins", "installed_plugins.json"), `{"version": 2, "plugins": {`+installed+`, "lone@nowhere": [{}], "pinned@pin": [{}]}}`)
	diffs, err = Diff(e, dir)
	if err != nil {
		t.Fatal(err)
	}
	expect(t, diffs)
}

func TestDiffPlugins(t *testing.T) {
	t.Run("none installed", func(t *testing.T) {
		f := newFixture(t)
		remove(t, f.path("plugins"))
		// data@synced is switched on too, and has no source: it cannot be
		// installed from here, and is not a difference.
		var want []Difference
		for _, id := range []string{"a@gh", "b@dirm", "c@gitm", "d@known"} {
			want = append(want, Difference{Kind: KindPlugin, Key: id, What: "switched on, and not installed"})
		}
		expect(t, f.diff(t), want...)
	})
	t.Run("an empty list is not installed", func(t *testing.T) {
		f := newFixture(t)
		write(t, f.path("plugins", "installed_plugins.json"), `{"version": 2, "plugins": {
			"a@gh": [], "b@dirm": [{"scope": "user"}], "c@gitm": [{"scope": "user"}], "d@known": [{"scope": "user"}]}}`)
		expect(t, f.diff(t), Difference{Kind: KindPlugin, Key: "a@gh", What: "switched on, and not installed"})
	})
	t.Run("installed and not switched on", func(t *testing.T) {
		f := newFixture(t)
		write(t, f.path("plugins", "installed_plugins.json"), `{"version": 2, "plugins": {
			"a@gh": [{}], "b@dirm": [{}], "c@gitm": [{}], "d@known": [{}], "extra@gh": [{}], "off@gh": [{}]}}`)
		expect(t, f.diff(t))
	})
	t.Run("a broken installed_plugins.json", func(t *testing.T) {
		f := newFixture(t)
		write(t, f.path("plugins", "installed_plugins.json"), `{`)
		if _, err := Diff(f.e, f.dir); err == nil {
			t.Error("no error")
		}
	})
}

func TestDiffMCP(t *testing.T) {
	setServers := func(t *testing.T, f fixture, servers string) {
		t.Helper()
		write(t, f.dir.GlobalJSON, `{"oauthAccount": {"emailAddress": "w@example.com"}, "mcpServers": `+servers+`}`)
	}
	// A definition can hold a token: it is never put where it would be
	// printed.
	noTexts := func(t *testing.T, diffs []Difference) {
		t.Helper()
		for _, d := range diffs {
			if len(d.Have) != 0 || len(d.Want) != 0 || strings.Contains(d.What, "s3cret") || strings.Contains(d.What, "TOKEN") {
				t.Errorf("an MCP difference carries the definition:%s", show([]Difference{d}))
			}
		}
	}
	t.Run("missing", func(t *testing.T) {
		f := newFixture(t)
		setServers(t, f, `{"web": {"type": "http", "url": "https://example.com/mcp"}}`)
		diffs := f.diff(t)
		expect(t, diffs, Difference{Kind: KindMCP, Key: "srv", What: "missing"})
		noTexts(t, diffs)
	})
	t.Run("no .claude.json", func(t *testing.T) {
		f := newFixture(t)
		remove(t, f.dir.GlobalJSON)
		expect(t, f.diff(t),
			Difference{Kind: KindMCP, Key: "srv", What: "missing"},
			Difference{Kind: KindMCP, Key: "web", What: "missing"})
	})
	t.Run("differs", func(t *testing.T) {
		f := newFixture(t)
		setServers(t, f, `{"srv": {"command": "srv-bin", "args": ["--port", 1], "env": {"TOKEN": "an0ther-s3cret"}},
			"web": {"type": "http", "url": "https://example.com/mcp"}}`)
		diffs := f.diff(t)
		expect(t, diffs, Difference{Kind: KindMCP, Key: "srv", What: "differs from the config's"})
		noTexts(t, diffs)
		if !diffs[0].Mismatch() {
			t.Error("a different MCP server is not a mismatch")
		}
	})
	t.Run("extra", func(t *testing.T) {
		f := newFixture(t)
		setServers(t, f, `{"srv": {"command": "srv-bin", "args": ["--port", 1], "env": {"TOKEN": "s3cret"}},
			"mine": {"command": "mine", "env": {"TOKEN": "s3cret"}},
			"web": {"type": "http", "url": "https://example.com/mcp"}}`)
		diffs := f.diff(t)
		expect(t, diffs, Difference{Kind: KindExtraMCP, Key: "mine", What: "not in the config"})
		noTexts(t, diffs)
		if diffs[0].Mismatch() {
			t.Error("an extra MCP server is a mismatch: it is only a note")
		}
	})
	t.Run("key order does not matter", func(t *testing.T) {
		f := newFixture(t)
		setServers(t, f, reversed(object(t, baseMCP)))
		expect(t, f.diff(t))
	})
	t.Run("the profile's own .claude.json, not the home's", func(t *testing.T) {
		f := newFixture(t)
		// The default profile's servers change nothing about this one.
		write(t, filepath.Join(f.home, ".claude.json"), `{"mcpServers": {}}`)
		expect(t, f.diff(t))
	})
}

// Everything at once comes out in a fixed order: settings by key,
// CLAUDE.md, links, plugins, MCP servers.
func TestDiffOrderAndNames(t *testing.T) {
	f := newFixture(t)
	f.editSettings(t, func(s map[string]any) {
		s["model"] = "sonnet"
		s["enabledPlugins"].(map[string]any)["a@gh"] = false
	})
	write(t, f.path("CLAUDE.md"), "other\n")
	remove(t, f.path("skills", "own"))
	symlink(t, f.home, f.path("agents", "stale.md"))
	remove(t, f.path("plugins"))
	write(t, f.dir.GlobalJSON, `{"mcpServers": {"web": {"type": "sse"}, "mine": {}}}`)
	diffs := f.diff(t)
	var names []string
	mismatches := 0
	for _, d := range diffs {
		names = append(names, d.Name())
		if d.Mismatch() {
			mismatches++
		}
	}
	want := []string{
		"settings.json enabledPlugins.a@gh",
		"settings.json model",
		"CLAUDE.md",
		"skills/own",
		"agents/stale.md",
		"plugin a@gh", "plugin b@dirm", "plugin c@gitm", "plugin d@known",
		"MCP server mine", "MCP server srv", "MCP server web",
	}
	if !reflect.DeepEqual(names, want) {
		t.Errorf("names:\n got %q\nwant %q", names, want)
	}
	if mismatches != len(want)-1 {
		t.Errorf("%d mismatches, want all but the extra MCP server (%d)", mismatches, len(want)-1)
	}
}

func TestDifferenceName(t *testing.T) {
	for want, d := range map[string]Difference{
		"settings.json model":                    {Kind: KindSettings, Key: "model"},
		"settings.json enabledPlugins.a@m":       {Kind: KindSettings, Key: "enabledPlugins", Entry: "a@m"},
		"settings.json extraKnownMarketplaces.m": {Kind: KindSettings, Key: "extraKnownMarketplaces", Entry: "m"},
		"CLAUDE.md":                              {Kind: KindClaudeMD},
		"skills/own":                             {Kind: KindLink, Key: "skills/own"},
		"plugin a@m":                             {Kind: KindPlugin, Key: "a@m"},
		"MCP server srv":                         {Kind: KindMCP, Key: "srv"},
		"MCP server mine":                        {Kind: KindExtraMCP, Key: "mine"},
	} {
		if got := d.Name(); got != want {
			t.Errorf("Name(%+v) = %q, want %q", d, got, want)
		}
		if got := d.Mismatch(); got != (d.Kind != KindExtraMCP) {
			t.Errorf("Mismatch(%s) = %v", d.Kind, got)
		}
	}
}

// ---- ApplyFiles ----

// snapshot is everything under root: each path's type and mode, a link's
// target, a file's content, and when it was last written.
func snapshot(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		fi, err := os.Lstat(path)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		desc := fmt.Sprintf("%v %d", fi.Mode(), fi.ModTime().UnixNano())
		switch {
		case fi.Mode()&fs.ModeSymlink != 0:
			target, _ := os.Readlink(path)
			desc += " -> " + target
		case fi.Mode().IsRegular():
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			desc += " " + string(data)
		}
		out[rel] = desc
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func changePaths(changes []Change) []string {
	var out []string
	for _, c := range changes {
		out = append(out, c.Path)
	}
	return out
}

func showChanges(changes []Change) string {
	var b strings.Builder
	for _, c := range changes {
		fmt.Fprintf(&b, "\n  %s: %s", c.Path, c.What)
	}
	if b.Len() == 0 {
		return " none"
	}
	return b.String()
}

// resolved is the default config of a home made by makeBase, and an empty
// profile directory to apply it to.
func resolved(t *testing.T, settings string) (home string, e *Expected, profile string) {
	t.Helper()
	home = newHome(t)
	makeBase(t, home, settings)
	e, err := Resolve(loadConfig(t, home, `{}`), home, noProfiles, "default")
	if err != nil {
		t.Fatal(err)
	}
	profile = filepath.Join(home, ".claude-new")
	mkdir(t, profile)
	return home, e, profile
}

var baseLinkPaths = []string{"agents/a.md", "commands/again.md", "commands/c.md", "output-styles/o.md", "skills/linked", "skills/own"}

func TestApplyFilesFresh(t *testing.T) {
	_, e, profile := resolved(t, baseSettings)
	changes, err := ApplyFiles(e, profile, false)
	if err != nil {
		t.Fatal(err)
	}
	if want := append([]string{"settings.json", "CLAUDE.md"}, baseLinkPaths...); !reflect.DeepEqual(changePaths(changes), want) {
		t.Errorf("changes:%s\nwant one each for %q", showChanges(changes), want)
	}
	if c := changes[0]; c.What != "written" || c.Have != nil || !bytes.Equal(c.Want, e.SettingsJSON()) {
		t.Errorf("settings.json's change: %q, Have %q, Want %q", c.What, c.Have, c.Want)
	}
	if c := changes[1]; c.What != "written" || len(c.Have) != 0 || string(c.Want) != baseClaudeMD {
		t.Errorf("CLAUDE.md's change: %q, Have %q, Want %q", c.What, c.Have, c.Want)
	}
	for _, c := range changes[2:] {
		if c.What != "linked to "+e.Links[c.Path] {
			t.Errorf("%s's change: %q", c.Path, c.What)
		}
	}

	text := read(t, filepath.Join(profile, "settings.json"))
	if text != string(e.SettingsJSON()) {
		t.Errorf("settings.json is not SettingsJSON:\n%s", text)
	}
	if got := object(t, text); !reflect.DeepEqual(got, e.Settings) || !reflect.DeepEqual(got, object(t, baseSettings)) {
		t.Errorf("settings.json = %v, want %v", got, e.Settings)
	}
	if !strings.Contains(text, `"cleanupPeriodDays": 1095,`) {
		t.Errorf("settings.json does not keep 1095 as written:\n%s", text)
	}
	if read(t, filepath.Join(profile, "CLAUDE.md")) != baseClaudeMD {
		t.Errorf("CLAUDE.md = %q", read(t, filepath.Join(profile, "CLAUDE.md")))
	}
	for _, name := range []string{"settings.json", "CLAUDE.md"} {
		fi, err := os.Lstat(filepath.Join(profile, name))
		if err != nil {
			t.Fatal(err)
		}
		if !fi.Mode().IsRegular() || fi.Mode().Perm() != 0o644 {
			t.Errorf("%s has mode %v, want a regular file of mode 0644", name, fi.Mode())
		}
	}
	for link, target := range e.Links {
		got, err := os.Readlink(filepath.Join(profile, link))
		if err != nil || got != target {
			t.Errorf("%s leads to %q (%v), want %q", link, got, err, target)
		}
	}
	if got := read(t, filepath.Join(profile, "skills", "linked", "SKILL.md")); got != "linked\n" {
		t.Errorf("skills/linked does not lead to the skill: %q", got)
	}
	// Nothing more was made: the four link directories, the two files.
	entries, _ := os.ReadDir(profile)
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	if want := []string{"CLAUDE.md", "agents", "commands", "output-styles", "settings.json", "skills"}; !reflect.DeepEqual(names, want) {
		t.Errorf("the profile holds %q, want %q", names, want)
	}
}

// An empty config writes nothing: no settings.json is the same as an
// empty one, for Diff and for ApplyFiles alike.
func TestApplyFilesEmptyConfig(t *testing.T) {
	home := newHome(t)
	e, err := Resolve(loadConfig(t, home, `{}`), home, noProfiles, "clean")
	if err != nil {
		t.Fatal(err)
	}
	profile := filepath.Join(home, ".claude-new")
	mkdir(t, profile)
	changes, err := ApplyFiles(e, profile, false)
	if err != nil || len(changes) != 0 {
		t.Errorf("changes:%s, %v", showChanges(changes), err)
	}
	if entries, _ := os.ReadDir(profile); len(entries) != 0 {
		t.Errorf("the profile holds %v", entries)
	}
	if diffs, err := Diff(e, Dir{Path: profile, GlobalJSON: filepath.Join(profile, ".claude.json")}); err != nil || len(diffs) != 0 {
		t.Errorf("Diff = %s, %v", show(diffs), err)
	}
}

func TestApplyFilesAgainChangesNothing(t *testing.T) {
	_, e, profile := resolved(t, baseSettings)
	if _, err := ApplyFiles(e, profile, false); err != nil {
		t.Fatal(err)
	}
	before := snapshot(t, profile)
	stat := func(name string) os.FileInfo {
		fi, err := os.Stat(filepath.Join(profile, name))
		if err != nil {
			t.Fatal(err)
		}
		return fi
	}
	settings, md := stat("settings.json"), stat("CLAUDE.md")
	for _, dryRun := range []bool{true, false} {
		changes, err := ApplyFiles(e, profile, dryRun)
		if err != nil || len(changes) != 0 {
			t.Errorf("dryRun %v: a second run changes:%s (%v)", dryRun, showChanges(changes), err)
		}
	}
	if after := snapshot(t, profile); !reflect.DeepEqual(before, after) {
		t.Errorf("the second run wrote something:\nbefore %v\nafter  %v", before, after)
	}
	if !os.SameFile(settings, stat("settings.json")) || !os.SameFile(md, stat("CLAUDE.md")) {
		t.Error("a file was replaced by an identical one")
	}
	for _, name := range []string{"settings.json.before-apply", "CLAUDE.md.before-apply"} {
		if exists(filepath.Join(profile, name)) {
			t.Errorf("%s was made with nothing replaced", name)
		}
	}
}

// settings.json that says the same in another order and layout is left as
// it is.
func TestApplyFilesKeepsEquivalentSettings(t *testing.T) {
	_, e, profile := resolved(t, pluginSettings)
	if _, err := ApplyFiles(e, profile, false); err != nil {
		t.Fatal(err)
	}
	text := reversed(e.Settings)
	if text == string(e.SettingsJSON()) || !reflect.DeepEqual(object(t, text), e.Settings) {
		t.Fatalf("the rewritten text is not the same settings in another layout:\n%s", text)
	}
	write(t, filepath.Join(profile, "settings.json"), text)
	before := snapshot(t, profile)
	changes, err := ApplyFiles(e, profile, false)
	if err != nil || len(changes) != 0 {
		t.Errorf("changes:%s (%v)", showChanges(changes), err)
	}
	if after := snapshot(t, profile); !reflect.DeepEqual(before, after) {
		t.Error("settings.json was rewritten")
	}
	if got := read(t, filepath.Join(profile, "settings.json")); got != text {
		t.Errorf("settings.json = %q", got)
	}
}

func TestApplyFilesReplacesSettings(t *testing.T) {
	_, e, profile := resolved(t, baseSettings)
	const old = `{"model": "sonnet", "theme": "dark"}`
	write(t, filepath.Join(profile, "settings.json"), old)
	write(t, filepath.Join(profile, "settings.json.before-apply"), "an older generation\n")
	changes, err := ApplyFiles(e, profile, false)
	if err != nil {
		t.Fatal(err)
	}
	c := changes[0]
	if c.Path != "settings.json" || c.What != "replaced (the old one is settings.json.before-apply)" {
		t.Errorf("change = %s: %q", c.Path, c.What)
	}
	if want := "{\n  \"model\": \"sonnet\",\n  \"theme\": \"dark\"\n}\n"; string(c.Have) != want || !bytes.Equal(c.Want, e.SettingsJSON()) {
		t.Errorf("Have = %q, want %q; Want = %q", c.Have, want, c.Want)
	}
	if got := read(t, filepath.Join(profile, "settings.json")); got != string(e.SettingsJSON()) {
		t.Errorf("settings.json = %q", got)
	}
	// The old file itself, byte for byte; one generation is kept.
	if got := read(t, filepath.Join(profile, "settings.json.before-apply")); got != old {
		t.Errorf("settings.json.before-apply = %q, want %q", got, old)
	}
	if fi, _ := os.Lstat(filepath.Join(profile, "settings.json")); fi.Mode().Perm() != 0o644 || !fi.Mode().IsRegular() {
		t.Errorf("mode = %v", fi.Mode())
	}
	// No temporary file is left beside it.
	entries, _ := os.ReadDir(profile)
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".") {
			t.Errorf("left behind: %s", entry.Name())
		}
	}
}

func TestApplyFilesReplacesALinkedSettings(t *testing.T) {
	home, e, profile := resolved(t, baseSettings)
	// The link leads to the very file the config was read from: the same
	// content, and still not the profile's own copy.
	for name, target := range map[string]string{
		"same content":  filepath.Join(home, "dot", "settings.json"),
		"other content": filepath.Join(home, "other-settings.json"),
		"nothing":       filepath.Join(home, "absent.json"),
	} {
		t.Run(name, func(t *testing.T) {
			write(t, filepath.Join(home, "other-settings.json"), `{"model": "sonnet"}`)
			path := filepath.Join(profile, "settings.json")
			remove(t, path)
			symlink(t, target, path)
			before := ""
			if exists(target) {
				before = read(t, target)
			}
			changes, err := ApplyFiles(e, profile, false)
			if err != nil {
				t.Fatal(err)
			}
			if len(changes) == 0 || changes[0].Path != "settings.json" || changes[0].What != "a copy in place of the link" {
				t.Fatalf("changes:%s", showChanges(changes))
			}
			if isSymlink(t, path) {
				t.Fatal("settings.json is still a link")
			}
			if got := read(t, path); got != string(e.SettingsJSON()) {
				t.Errorf("settings.json = %q", got)
			}
			if exists(target) != (before != "") || (before != "" && read(t, target) != before) {
				t.Errorf("what the link led to was touched")
			}
			if exists(path + ".before-apply") {
				t.Error("settings.json.before-apply was made for a link")
			}
		})
	}
}

func TestApplyFilesClaudeMD(t *testing.T) {
	t.Run("replaced", func(t *testing.T) {
		_, e, profile := resolved(t, baseSettings)
		write(t, filepath.Join(profile, "CLAUDE.md"), "the profile's old one\n")
		changes, err := ApplyFiles(e, profile, false)
		if err != nil {
			t.Fatal(err)
		}
		c := changes[1]
		if c.Path != "CLAUDE.md" || c.What != "replaced (the old one is CLAUDE.md.before-apply)" ||
			string(c.Have) != "the profile's old one\n" || string(c.Want) != baseClaudeMD {
			t.Errorf("change = %s: %q, Have %q, Want %q", c.Path, c.What, c.Have, c.Want)
		}
		if got := read(t, filepath.Join(profile, "CLAUDE.md")); got != baseClaudeMD {
			t.Errorf("CLAUDE.md = %q", got)
		}
		if got := read(t, filepath.Join(profile, "CLAUDE.md.before-apply")); got != "the profile's old one\n" {
			t.Errorf("CLAUDE.md.before-apply = %q", got)
		}
	})
	t.Run("a link replaced by a copy", func(t *testing.T) {
		home, e, profile := resolved(t, baseSettings)
		// As ~/.claude-claude-wafer-space was made by hand: a link to the
		// base's file.
		target := filepath.Join(home, "dot", "home", "CLAUDE.md")
		symlink(t, target, filepath.Join(profile, "CLAUDE.md"))
		changes, err := ApplyFiles(e, profile, false)
		if err != nil {
			t.Fatal(err)
		}
		if c := changes[1]; c.Path != "CLAUDE.md" || c.What != "a copy in place of the link" {
			t.Errorf("change = %s: %q", c.Path, c.What)
		}
		if isSymlink(t, filepath.Join(profile, "CLAUDE.md")) {
			t.Fatal("CLAUDE.md is still a link")
		}
		if got := read(t, filepath.Join(profile, "CLAUDE.md")); got != baseClaudeMD {
			t.Errorf("CLAUDE.md = %q", got)
		}
		if got := read(t, target); got != baseClaudeMD || isSymlink(t, target) {
			t.Errorf("what the link led to was touched: %q", got)
		}
		if exists(filepath.Join(profile, "CLAUDE.md.before-apply")) {
			t.Error("CLAUDE.md.before-apply was made for a link")
		}
		if fi, _ := os.Lstat(filepath.Join(profile, "CLAUDE.md")); fi.Mode().Perm() != 0o644 {
			t.Errorf("mode = %v", fi.Mode())
		}
	})
	t.Run("a link to other content replaced by a copy", func(t *testing.T) {
		home, e, profile := resolved(t, baseSettings)
		target := filepath.Join(home, "other.md")
		write(t, target, "other\n")
		symlink(t, target, filepath.Join(profile, "CLAUDE.md"))
		if _, err := ApplyFiles(e, profile, false); err != nil {
			t.Fatal(err)
		}
		if isSymlink(t, filepath.Join(profile, "CLAUDE.md")) || read(t, filepath.Join(profile, "CLAUDE.md")) != baseClaudeMD {
			t.Error("CLAUDE.md is not a copy of the config's")
		}
		if got := read(t, target); got != "other\n" {
			t.Errorf("what the link led to is now %q", got)
		}
		if exists(filepath.Join(profile, "CLAUDE.md.before-apply")) {
			t.Error("CLAUDE.md.before-apply was made for a link")
		}
	})
	t.Run("removed when the config gives none", func(t *testing.T) {
		_, e, profile := resolved(t, baseSettings)
		e.ClaudeMD, e.HasClaudeMD = nil, false
		write(t, filepath.Join(profile, "CLAUDE.md"), "the profile's\n")
		changes, err := ApplyFiles(e, profile, false)
		if err != nil {
			t.Fatal(err)
		}
		c := changes[1]
		if c.Path != "CLAUDE.md" || c.What != "removed: the config gives none (kept as CLAUDE.md.before-apply)" ||
			string(c.Have) != "the profile's\n" || len(c.Want) != 0 {
			t.Errorf("change = %s: %q, Have %q, Want %q", c.Path, c.What, c.Have, c.Want)
		}
		if exists(filepath.Join(profile, "CLAUDE.md")) {
			t.Error("CLAUDE.md is still there")
		}
		if got := read(t, filepath.Join(profile, "CLAUDE.md.before-apply")); got != "the profile's\n" {
			t.Errorf("CLAUDE.md.before-apply = %q", got)
		}
		// And then there is nothing more to do.
		if changes, err = ApplyFiles(e, profile, false); err != nil || len(changes) != 0 {
			t.Errorf("a second run changes:%s (%v)", showChanges(changes), err)
		}
	})
	t.Run("a link removed when the config gives none", func(t *testing.T) {
		home, e, profile := resolved(t, baseSettings)
		e.ClaudeMD, e.HasClaudeMD = nil, false
		target := filepath.Join(home, "dot", "home", "CLAUDE.md")
		symlink(t, target, filepath.Join(profile, "CLAUDE.md"))
		changes, err := ApplyFiles(e, profile, false)
		if err != nil {
			t.Fatal(err)
		}
		if c := changes[1]; c.Path != "CLAUDE.md" || c.What != "the link removed: the config gives none" {
			t.Errorf("change = %s: %q", c.Path, c.What)
		}
		if exists(filepath.Join(profile, "CLAUDE.md")) || exists(filepath.Join(profile, "CLAUDE.md.before-apply")) {
			t.Error("the link was kept or renamed, not removed")
		}
		if got := read(t, target); got != baseClaudeMD {
			t.Errorf("what the link led to was touched: %q", got)
		}
	})
	t.Run("none, and the config gives none", func(t *testing.T) {
		_, e, profile := resolved(t, baseSettings)
		e.ClaudeMD, e.HasClaudeMD = nil, false
		changes, err := ApplyFiles(e, profile, false)
		if err != nil || slices.Contains(changePaths(changes), "CLAUDE.md") {
			t.Errorf("changes:%s (%v)", showChanges(changes), err)
		}
		if exists(filepath.Join(profile, "CLAUDE.md")) {
			t.Error("a CLAUDE.md was written")
		}
	})
}

func TestApplyFilesLinks(t *testing.T) {
	home, e, profile := resolved(t, baseSettings)
	if _, err := ApplyFiles(e, profile, false); err != nil {
		t.Fatal(err)
	}
	elsewhere := filepath.Join(home, "dot", "skills", "linked")
	remove(t, filepath.Join(profile, "skills", "own"))
	symlink(t, elsewhere, filepath.Join(profile, "skills", "own"))             // leads elsewhere
	remove(t, filepath.Join(profile, "commands", "c.md"))                      // missing
	symlink(t, elsewhere, filepath.Join(profile, "skills", "stale"))           // not the config's
	symlink(t, "/nowhere/at/all", filepath.Join(profile, "agents", "gone.md")) // not the config's, dangling
	write(t, filepath.Join(profile, "skills", "mine", "SKILL.md"), "mine\n")   // the profile's own
	write(t, filepath.Join(profile, "commands", "mine.md"), "mine\n")
	symlink(t, elsewhere, filepath.Join(profile, "skills", "synced")) // Claude Code's
	symlink(t, elsewhere, filepath.Join(profile, "elsewhere"))        // not in a link directory

	changes, err := ApplyFiles(e, profile, false)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, c := range changes {
		got[c.Path] = c.What
	}
	want := map[string]string{
		"skills/own":     "linked to " + e.Links["skills/own"] + " (it led to " + elsewhere + ")",
		"commands/c.md":  "linked to " + e.Links["commands/c.md"],
		"skills/stale":   "the link removed: the config does not give it",
		"agents/gone.md": "the link removed: the config does not give it",
	}
	if !reflect.DeepEqual(got, want) || len(changes) != len(want) {
		t.Errorf("changes:%s\nwant %v", showChanges(changes), want)
	}
	for link, target := range e.Links {
		if got, _ := os.Readlink(filepath.Join(profile, link)); got != target {
			t.Errorf("%s leads to %q, want %q", link, got, target)
		}
	}
	for _, gone := range []string{"skills/stale", "agents/gone.md"} {
		if exists(filepath.Join(profile, gone)) {
			t.Errorf("%s is still there", gone)
		}
	}
	if read(t, filepath.Join(profile, "skills", "mine", "SKILL.md")) != "mine\n" || read(t, filepath.Join(profile, "commands", "mine.md")) != "mine\n" {
		t.Error("the profile's own files were touched")
	}
	for _, kept := range []string{"skills/synced", "elsewhere"} {
		if target, _ := os.Readlink(filepath.Join(profile, kept)); target != elsewhere {
			t.Errorf("%s was touched: it leads to %q", kept, target)
		}
	}
	// What the replaced and removed links led to is still there.
	if read(t, filepath.Join(elsewhere, "SKILL.md")) != "linked\n" {
		t.Error("a link's target was removed with the link")
	}
	if changes, err = ApplyFiles(e, profile, false); err != nil || len(changes) != 0 {
		t.Errorf("a second run changes:%s (%v)", showChanges(changes), err)
	}
}

// A config's own link may be anywhere inside the profile, in a directory
// that is not there yet.
func TestApplyFilesLinkInANewDirectory(t *testing.T) {
	home := newHome(t)
	write(t, filepath.Join(home, "mine", "keys.json"), "{}\n")
	cfg := loadConfig(t, home, `{"configs": {"w": {"from": "clean", "links": {
		"keybindings.json": "~/mine/keys.json", "a/b/c.json": "~/mine/keys.json"}}}}`)
	e, err := Resolve(cfg, home, noProfiles, "w")
	if err != nil {
		t.Fatal(err)
	}
	profile := filepath.Join(home, ".claude-new")
	mkdir(t, profile)
	changes, err := ApplyFiles(e, profile, false)
	if err != nil || !reflect.DeepEqual(changePaths(changes), []string{"a/b/c.json", "keybindings.json"}) {
		t.Fatalf("changes:%s (%v)", showChanges(changes), err)
	}
	for _, link := range []string{"keybindings.json", "a/b/c.json"} {
		if got, _ := os.Readlink(filepath.Join(profile, link)); got != filepath.Join(home, "mine", "keys.json") {
			t.Errorf("%s leads to %q", link, got)
		}
	}
}

func TestApplyFilesInTheWay(t *testing.T) {
	for _, dryRun := range []bool{false, true} {
		t.Run(fmt.Sprintf("dryRun=%v", dryRun), func(t *testing.T) {
			_, e, profile := resolved(t, baseSettings)
			write(t, filepath.Join(profile, "agents", "a.md"), "the profile's own agent\n")
			write(t, filepath.Join(profile, "skills", "own", "SKILL.md"), "the profile's own skill\n")
			before := snapshot(t, profile)
			changes, err := ApplyFiles(e, profile, dryRun)
			if !errors.Is(err, ErrInTheWay) {
				t.Fatalf("err = %v, want ErrInTheWay", err)
			}
			if !strings.Contains(err.Error(), "agents/a.md, skills/own") {
				t.Errorf("err = %v, want it to name agents/a.md and skills/own", err)
			}
			// Everything else is still done, and said.
			want := []string{"settings.json", "CLAUDE.md", "commands/again.md", "commands/c.md", "output-styles/o.md", "skills/linked"}
			if !reflect.DeepEqual(changePaths(changes), want) {
				t.Errorf("changes:%s\nwant %q", showChanges(changes), want)
			}
			if got := read(t, filepath.Join(profile, "agents", "a.md")); got != "the profile's own agent\n" {
				t.Errorf("the file in the way is now %q", got)
			}
			if got := read(t, filepath.Join(profile, "skills", "own", "SKILL.md")); got != "the profile's own skill\n" {
				t.Errorf("the directory in the way now holds %q", got)
			}
			if isSymlink(t, filepath.Join(profile, "agents", "a.md")) || isSymlink(t, filepath.Join(profile, "skills", "own")) {
				t.Error("what was in the way was replaced by a link")
			}
			if dryRun {
				if after := snapshot(t, profile); !reflect.DeepEqual(before, after) {
					t.Errorf("a dry run changed the profile:\nbefore %v\nafter  %v", before, after)
				}
				return
			}
			if read(t, filepath.Join(profile, "settings.json")) != string(e.SettingsJSON()) || read(t, filepath.Join(profile, "CLAUDE.md")) != baseClaudeMD {
				t.Error("the files were not written")
			}
			for _, link := range []string{"commands/again.md", "commands/c.md", "output-styles/o.md", "skills/linked"} {
				if got, _ := os.Readlink(filepath.Join(profile, link)); got != e.Links[link] {
					t.Errorf("%s leads to %q, want %q", link, got, e.Links[link])
				}
			}
			// It stays an error until the owner moves it.
			if changes, err = ApplyFiles(e, profile, false); !errors.Is(err, ErrInTheWay) || len(changes) != 0 {
				t.Errorf("a second run: changes%s, err %v", showChanges(changes), err)
			}
		})
	}
}

// A dry run says exactly what a real run then does, and writes nothing.
func TestApplyFilesDryRun(t *testing.T) {
	scenes := map[string]func(t *testing.T, home string, e *Expected, profile string){
		"empty profile": func(*testing.T, string, *Expected, string) {},
		"everything wrong": func(t *testing.T, home string, e *Expected, profile string) {
			write(t, filepath.Join(profile, "settings.json"), `{"model": "sonnet"}`)
			write(t, filepath.Join(profile, "CLAUDE.md"), "old\n")
			symlink(t, home, filepath.Join(profile, "skills", "own"))
			symlink(t, home, filepath.Join(profile, "skills", "stale"))
			write(t, filepath.Join(profile, "agents", "mine.md"), "mine\n")
		},
		"links for files": func(t *testing.T, home string, e *Expected, profile string) {
			symlink(t, filepath.Join(home, "dot", "settings.json"), filepath.Join(profile, "settings.json"))
			symlink(t, filepath.Join(home, "dot", "home", "CLAUDE.md"), filepath.Join(profile, "CLAUDE.md"))
		},
		"a CLAUDE.md the config does not give": func(t *testing.T, home string, e *Expected, profile string) {
			e.ClaudeMD, e.HasClaudeMD = nil, false
			write(t, filepath.Join(profile, "CLAUDE.md"), "old\n")
		},
	}
	for name, scene := range scenes {
		t.Run(name, func(t *testing.T) {
			home, e, profile := resolved(t, baseSettings)
			scene(t, home, e, profile)
			// The whole home: what links lead to is not written either.
			before := snapshot(t, home)
			dry, err := ApplyFiles(e, profile, true)
			if err != nil {
				t.Fatal(err)
			}
			if after := snapshot(t, home); !reflect.DeepEqual(before, after) {
				for path := range after {
					if before[path] != after[path] {
						t.Errorf("a dry run changed %s: %q -> %q", path, before[path], after[path])
					}
				}
				for path := range before {
					if _, ok := after[path]; !ok {
						t.Errorf("a dry run removed %s", path)
					}
				}
			}
			if len(dry) == 0 {
				t.Fatal("the dry run found nothing to do")
			}
			real, err := ApplyFiles(e, profile, false)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(dry, real) {
				t.Errorf("the dry run said:%s\nthe real run did:%s", showChanges(dry), showChanges(real))
			}
			if again, err := ApplyFiles(e, profile, true); err != nil || len(again) != 0 {
				t.Errorf("after the real run a dry run still finds:%s (%v)", showChanges(again), err)
			}
		})
	}
}

// What ApplyFiles makes of a profile is what Diff then finds nothing
// wrong with, whatever was there before (plugins and MCP servers apart).
func TestApplyFilesRepairsWhatDiffReports(t *testing.T) {
	f := newFixture(t)
	f.editSettings(t, func(s map[string]any) {
		s["model"] = "sonnet"
		delete(s["extraKnownMarketplaces"].(map[string]any), "known")
	})
	remove(t, f.path("CLAUDE.md"))
	symlink(t, filepath.Join(f.home, "dot", "home", "CLAUDE.md"), f.path("CLAUDE.md"))
	remove(t, f.path("skills", "linked"))
	symlink(t, f.home, f.path("commands", "stale.md"))
	if diffs := f.diff(t); len(diffs) != 5 {
		t.Fatalf("the broken profile has %d differences, want 5:%s", len(diffs), show(diffs))
	}
	changes, err := ApplyFiles(f.e, f.dir.Path, false)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"settings.json", "CLAUDE.md", "skills/linked", "commands/stale.md"}; !reflect.DeepEqual(changePaths(changes), want) {
		t.Errorf("changes:%s\nwant %q", showChanges(changes), want)
	}
	if diffs := f.diff(t); len(diffs) != 0 {
		t.Errorf("after ApplyFiles the profile still differs:%s", show(diffs))
	}
}

// Numbers are the same by value, within reason: a very long one, or one
// too large or too small to hold, is the same only as written.
func TestEqualNumbers(t *testing.T) {
	n := func(s string) any { return json.Number(s) }
	long := strings.Repeat("9", 5<<20)
	for _, tc := range []struct {
		a, b string
		want bool
	}{
		{"1", "1.0", true}, {"100", "1e2", true}, {"-0", "0", true}, {"0.0", "0e5", true}, {"1.50", "1.5", true},
		{"1", "2", false}, {"0", "1e-999999999", false},
		{"1e999999999", "2e999999999", false}, {"1e999999999", "1e999999999", true},
		{"1e-999999999", "2e-999999999", false},
		{long, long, true}, {long, long + "0", false},
	} {
		if got := Equal(n(tc.a), n(tc.b)); got != tc.want {
			t.Errorf("Equal(%.20s, %.20s) = %v, want %v", tc.a, tc.b, got, tc.want)
		}
	}
	if Equal(n("1"), "1") || !Equal(map[string]any{"a": []any{n("1.0")}}, map[string]any{"a": []any{n("1")}}) {
		t.Errorf("Equal across kinds, or inside a list")
	}
}

// An env that is not an object is hidden whole.
func TestShownHidesEnv(t *testing.T) {
	got := string(pretty(shown(map[string]any{"env": "TOKEN=sekrit", "model": "opus"})))
	if strings.Contains(got, "sekrit") || !strings.Contains(got, `"env": "(not shown)"`) || !strings.Contains(got, "opus") {
		t.Errorf("shown = %s", got)
	}
}

// A directory named CLAUDE.md is in the way: not moved, not replaced.
func TestApplyFilesClaudeMDIsADirectory(t *testing.T) {
	f := newFixture(t)
	remove(t, f.path("CLAUDE.md"))
	write(t, filepath.Join(f.path("CLAUDE.md"), "inside"), "mine")
	changes, err := ApplyFiles(f.e, f.dir.Path, false)
	if !errors.Is(err, ErrInTheWay) || !strings.Contains(err.Error(), "CLAUDE.md") {
		t.Errorf("ApplyFiles = %s, %v", showChanges(changes), err)
	}
	if got := read(t, filepath.Join(f.path("CLAUDE.md"), "inside")); got != "mine" {
		t.Errorf("the directory was touched")
	}
	if _, err := os.Lstat(f.path("CLAUDE.md.before-apply")); err == nil {
		t.Errorf("the directory was moved away")
	}
	if diffs, err := Diff(f.e, f.dir); err != nil || !strings.Contains(show(diffs), "not a file") {
		t.Errorf("Diff = %s, %v", show(diffs), err)
	}
}

// A marketplace pinned to a branch or kept in a subdirectory cannot be
// said in the one argument `marketplace add` takes.
func TestSourceArg(t *testing.T) {
	for want, source := range map[string]map[string]any{
		"o/r":                       {"source": "github", "repo": "o/r"},
		"/srv/m":                    {"source": "directory", "path": "/srv/m"},
		"":                          {"source": "github", "repo": "o/r", "ref": "dev"},
		" ":                         {"source": "git", "url": "https://example.com/m.git", "path": "sub"},
		"https://example.com/m.git": {"source": "git", "url": "https://example.com/m.git"},
	} {
		if got := sourceArg(source); got != strings.TrimSpace(want) {
			t.Errorf("sourceArg(%v) = %q, want %q", source, got, strings.TrimSpace(want))
		}
	}
}

// Links more than one directory down: nothing is made through a link at
// any depth, in a profile whose own directory may itself be a link.
func TestApplyFilesNothingThroughADeepLink(t *testing.T) {
	home := newHome(t)
	write(t, filepath.Join(home, "mine", "keys.json"), "{}\n")
	elsewhere := filepath.Join(home, "elsewhere")
	mkdir(t, filepath.Join(elsewhere, "b"))
	cfg := loadConfig(t, home, `{"configs": {"w": {"from": "clean", "links": {"a/b/c.json": "~/mine/keys.json"}}}}`)
	e, err := Resolve(cfg, home, noProfiles, "w")
	if err != nil {
		t.Fatal(err)
	}
	for name, make := range map[string]func(profile string){
		"a is a link": func(p string) { os.Symlink(elsewhere, filepath.Join(p, "a")) },
		"a/b is a link": func(p string) {
			mkdir(t, filepath.Join(p, "a"))
			os.Symlink(filepath.Join(elsewhere, "b"), filepath.Join(p, "a", "b"))
		},
		"a is a file": func(p string) { write(t, filepath.Join(p, "a"), "x") },
	} {
		real := filepath.Join(home, "real-"+strings.ReplaceAll(name, " ", "-"))
		real = strings.ReplaceAll(real, "/b-", "-b-")
		mkdir(t, real)
		profile := real + "-link"
		if err := os.Symlink(real, profile); err != nil {
			t.Fatal(err)
		}
		make(profile)
		changes, err := ApplyFiles(e, profile, false)
		if !errors.Is(err, ErrInTheWay) {
			t.Errorf("%s: ApplyFiles = %s, %v", name, showChanges(changes), err)
		}
		if entries, _ := os.ReadDir(filepath.Join(elsewhere, "b")); len(entries) != 0 {
			t.Errorf("%s: something was made elsewhere: %v", name, entries)
		}
		if entries, _ := os.ReadDir(elsewhere); len(entries) != 1 {
			t.Errorf("%s: something was made elsewhere: %v", name, entries)
		}
	}
	// And through the profile's own directory being a link, it works.
	real := filepath.Join(home, "real-ok")
	mkdir(t, real)
	if err := os.Symlink(real, real+"-link"); err != nil {
		t.Fatal(err)
	}
	if _, err := ApplyFiles(e, real+"-link", false); err != nil {
		t.Errorf("a profile directory that is a link: %v", err)
	}
	if got, _ := os.Readlink(filepath.Join(real, "a", "b", "c.json")); got != filepath.Join(home, "mine", "keys.json") {
		t.Errorf("the link was not made: %q", got)
	}
}

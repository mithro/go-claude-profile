package inventory

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/mithro/go-claude-profile/internal/profile"
)

func write(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestRead(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, ".claude-work")
	write(t, filepath.Join(dir, "settings.json"), `{
		"enabledPlugins": {"a@m": true, "b@m": false, "c@other": true},
		"remoteControlAtStartup": true, "model": "opus",
		"extraKnownMarketplaces": {"mine": {"source": {"source": "github", "repo": "x/y"}}}}`)
	write(t, filepath.Join(dir, "plugins", "installed_plugins.json"), `{"version": 2, "plugins": {
		"a@m": [{"version": "1.2.3"}], "d@m": [{"version": "0.1"}]}}`)
	write(t, filepath.Join(dir, "plugins", "known_marketplaces.json"), `{"m": {}, "other": {}}`)
	write(t, filepath.Join(dir, "skills", "one", "SKILL.md"), "x")
	write(t, filepath.Join(dir, "skills", "synced", "two", "SKILL.md"), "x")
	write(t, filepath.Join(dir, "skills", "not-a-skill", "README.md"), "x")
	write(t, filepath.Join(dir, "skills", ".hidden", "SKILL.md"), "x")
	write(t, filepath.Join(dir, ".claude.json"), `{"mcpServers": {"zeta": {"type": "http"}, "alpha": {"command": "x"}}}`)

	inv := Read(profile.Profile{Name: "work", Dir: dir}, home)
	wantPlugins := []Plugin{
		{ID: "a@m", State: Enabled, Installed: true, Version: "1.2.3"},
		{ID: "b@m", State: Disabled},
		{ID: "c@other", State: Enabled},
		{ID: "d@m", State: Installed, Installed: true, Version: "0.1"},
	}
	if !reflect.DeepEqual(inv.Plugins, wantPlugins) {
		t.Errorf("plugins:\n got %+v\nwant %+v", inv.Plugins, wantPlugins)
	}
	if on, off := inv.Counts(); on != 2 || off != 1 {
		t.Errorf("Counts = %d, %d", on, off)
	}
	if inv.RemoteControl != "on" || inv.Model != "opus" || !inv.SettingsExists || inv.SettingsTarget != "" {
		t.Errorf("settings: %+v", inv)
	}
	if want := []string{"one", "synced/two"}; !reflect.DeepEqual(inv.Skills, want) {
		t.Errorf("skills = %v", inv.Skills)
	}
	if want := []MCP{{"alpha", "stdio"}, {"zeta", "http"}}; !reflect.DeepEqual(inv.MCP, want) {
		t.Errorf("mcp = %v", inv.MCP)
	}
	if want := []string{"m", "mine", "other"}; !reflect.DeepEqual(inv.Marketplaces, want) {
		t.Errorf("marketplaces = %v", inv.Marketplaces)
	}
	if len(inv.Notes) != 0 {
		t.Errorf("notes: %v", inv.Notes)
	}
}

func TestReadDefaultProfileAndSharedSettings(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, ".claude")
	shared := filepath.Join(home, "dot-claude", "settings.json")
	write(t, shared, `{"remoteControlAtStartup": false}`)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(shared, filepath.Join(dir, "settings.json")); err != nil {
		t.Fatal(err)
	}
	// The default profile's .claude.json is in the home directory.
	write(t, filepath.Join(home, ".claude.json"), `{"mcpServers": {"m": {}}}`)
	write(t, filepath.Join(dir, ".claude.json"), `{"mcpServers": {"wrong": {}}}`)

	inv := Read(profile.Profile{Name: "default", Dir: dir, Default: true}, home)
	if inv.RemoteControl != "off" || inv.SettingsTarget != shared {
		t.Errorf("shared settings: %+v", inv)
	}
	if len(inv.MCP) != 1 || inv.MCP[0].Name != "m" {
		t.Errorf("mcp = %v", inv.MCP)
	}
}

func TestReadEmptyAndBroken(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, ".claude-x")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	inv := Read(profile.Profile{Name: "x", Dir: dir}, home)
	if inv.SettingsExists || inv.RemoteControl != "unset" || inv.Plugins == nil || inv.Skills == nil || inv.MCP == nil || len(inv.Notes) != 0 {
		t.Errorf("empty profile: %+v", inv)
	}
	write(t, filepath.Join(dir, "settings.json"), `{broken`)
	inv = Read(profile.Profile{Name: "x", Dir: dir}, home)
	if len(inv.Notes) != 1 || !inv.SettingsExists {
		t.Errorf("broken settings: %+v", inv)
	}
}

// A value in enabledPlugins that is neither true nor false nor a list of
// versions says nothing about on or off: the plugin is not passed off as
// switched off. A list of versions is a value Claude Code accepts, and
// leaves the plugin off: it is off, with the list kept to be shown, and is
// not something that could not be read.
func TestReadAPluginSetToSomethingThatIsNotABoolean(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, ".claude-x")
	write(t, filepath.Join(dir, "settings.json"), `{"enabledPlugins": {"a@m": true, "b@m": false,
		"list@m": ["1.0",  "2.0"], "numbers@m": [1, 2], "word@m": "yes", "null@m": null,
		"long@m": {"some": "object that is much longer than anything that fits in a cell of the list"}},
		"model": "opus"}`)
	write(t, filepath.Join(dir, "plugins", "installed_plugins.json"), `{"plugins": {"list@m": [{"version": "3"}]}}`)
	inv := Read(profile.Profile{Name: "x", Dir: dir}, home)
	got := map[string]Plugin{}
	for _, p := range inv.Plugins {
		got[p.ID] = p
	}
	if p := got["a@m"]; p.State != Enabled || p.Setting != "" {
		t.Errorf("true: %+v", p)
	}
	if p := got["b@m"]; p.State != Disabled || p.Setting != "" {
		t.Errorf("false: %+v", p)
	}
	if p := got["list@m"]; p.Setting != "" || p.Versions != `["1.0","2.0"]` || p.State != Disabled {
		t.Errorf("a list of versions: %+v", p)
	}
	for id, want := range map[string]string{"numbers@m": `[1,2]`, "word@m": `"yes"`, "null@m": "null",
		"long@m": `{"some":"object that is much longer tha…`} {
		if p := got[id]; p.Setting != want || p.Versions != "" || p.State != Disabled || len([]rune(p.Setting)) > 40 {
			t.Errorf("%s: %+v, want the setting %s", id, p, want)
		}
	}
	if p := got["list@m"]; !p.Installed || p.Version != "3" {
		t.Errorf("the store's entry is lost: %+v", p)
	}
	// The four are counted neither on nor off; the list is off.
	if on, off := inv.Counts(); on != 1 || off != 2 {
		t.Errorf("Counts = %d, %d; want 1, 2", on, off)
	}
	// The rest of the file is read, and each of the four is named in a
	// note; the list is not.
	if inv.Model != "opus" || len(inv.Notes) != 4 || strings.Contains(strings.Join(inv.Notes, "\n"), "list@m") {
		t.Fatalf("model %q, notes %q", inv.Model, inv.Notes)
	}
	if want := `settings.json: enabledPlugins sets numbers@m to [1,2], which is neither true nor false nor a list of versions`; inv.Notes[2] != want {
		t.Errorf("note:\n got %s\nwant %s", inv.Notes[2], want)
	}
}

// A settings.json that is a link to a file that is not there: the link is
// what there is to say, not "not created yet".
func TestReadSettingsLinkedToNothing(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, ".claude-x")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	gone := filepath.Join(home, "dot-claude", "settings.json")
	if err := os.Symlink(gone, filepath.Join(dir, "settings.json")); err != nil {
		t.Fatal(err)
	}
	inv := Read(profile.Profile{Name: "x", Dir: dir}, home)
	if inv.SettingsTarget != gone || inv.SettingsExists || len(inv.Notes) != 0 {
		t.Errorf("a link to nothing: target %q exists %v notes %q", inv.SettingsTarget, inv.SettingsExists, inv.Notes)
	}
	// A relative link is one from the profile's directory.
	if err := os.Remove(filepath.Join(dir, "settings.json")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../dot-claude/settings.json", filepath.Join(dir, "settings.json")); err != nil {
		t.Fatal(err)
	}
	if inv := Read(profile.Profile{Name: "x", Dir: dir}, home); inv.SettingsTarget != gone || inv.SettingsExists {
		t.Errorf("a relative link to nothing: target %q exists %v", inv.SettingsTarget, inv.SettingsExists)
	}
	// Once the file is there it is a shared settings file as before.
	write(t, gone, `{"model": "opus"}`)
	if inv := Read(profile.Profile{Name: "x", Dir: dir}, home); inv.SettingsTarget != gone || !inv.SettingsExists || inv.Model != "opus" {
		t.Errorf("the link's file exists: %+v", inv)
	}
}

// A relative link is one from the directory the link is in, which is not
// the profile's directory as it is written when that is a link itself;
// and of a chain of links, the one to say is the last, which is not there,
// not the first, which is.
func TestReadSettingsLinkedToNothingThroughOtherLinks(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	link := func(target, path string) {
		t.Helper()
		if err := os.Symlink(target, path); err != nil {
			t.Fatal(err)
		}
	}
	// ~/.claude-x -> ~/real/profiles/x, settings.json -> ../shared/settings.json
	realDir := filepath.Join(home, "real", "profiles", "x")
	if err := os.MkdirAll(realDir, 0o755); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(home, ".claude-x")
	link(realDir, dir)
	link("../shared/settings.json", filepath.Join(realDir, "settings.json"))
	inv := Read(profile.Profile{Name: "x", Dir: dir}, home)
	if want := filepath.Join(home, "real", "profiles", "shared", "settings.json"); inv.SettingsTarget != want || inv.SettingsExists || len(inv.Notes) != 0 {
		t.Errorf("a relative link in a linked profile directory:\n got %q (exists %v, notes %q)\nwant %q", inv.SettingsTarget, inv.SettingsExists, inv.Notes, want)
	}

	// settings.json -> a -> elsewhere/b -> missing (each relative to where
	// its link is).
	dir = filepath.Join(home, ".claude-y")
	if err := os.MkdirAll(filepath.Join(dir, "elsewhere"), 0o755); err != nil {
		t.Fatal(err)
	}
	link("a", filepath.Join(dir, "settings.json"))
	link("elsewhere/b", filepath.Join(dir, "a"))
	link("missing", filepath.Join(dir, "elsewhere", "b"))
	inv = Read(profile.Profile{Name: "y", Dir: dir}, home)
	if want := filepath.Join(dir, "elsewhere", "missing"); inv.SettingsTarget != want || inv.SettingsExists || len(inv.Notes) != 0 {
		t.Errorf("a chain of links:\n got %q (exists %v, notes %q)\nwant %q", inv.SettingsTarget, inv.SettingsExists, inv.Notes, want)
	}

	// Links in a circle lead nowhere, and reading them ends: it is said
	// as something that could not be read.
	dir = filepath.Join(home, ".claude-z")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	link("a", filepath.Join(dir, "settings.json"))
	link("b", filepath.Join(dir, "a"))
	link("a", filepath.Join(dir, "b"))
	done := make(chan Inventory, 1)
	go func() { done <- Read(profile.Profile{Name: "z", Dir: dir}, home) }()
	select {
	case inv = <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("Read does not end on links in a circle")
	}
	if inv.SettingsTarget != "" || len(inv.Notes) != 1 || !strings.Contains(inv.Notes[0], "settings.json: ") {
		t.Errorf("links in a circle: target %q exists %v notes %q", inv.SettingsTarget, inv.SettingsExists, inv.Notes)
	}
}

func TestReadClaudeAI(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, ".claude-work")
	write(t, filepath.Join(dir, "settings.json"), `{"syncClaudeAiPlugins": false,
		"deniedMcpServers": [{"serverName": "claude.ai Gmail"}, {"serverName": "claude.ai Old"}, {"serverName": "web"}, {"serverUrl": "https://x"}]}`)
	write(t, filepath.Join(dir, ".claude.json"), `{"claudeAiMcpEverConnected": ["claude.ai Gmail", "claude.ai Claude Docs", "claude.ai "]}`)
	got := Read(profile.Profile{Name: "work", Dir: dir}, home).ClaudeAI
	want := ClaudeAI{SyncedPlugins: "off", Connectors: []Connector{
		{"Claude Docs", ConnectorOn}, {"Gmail", ConnectorDenied}, {"Old", ConnectorDenied}}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("ClaudeAI:\n got %+v\nwant %+v", got, want)
	}

	// All of them off; synced plugins on.
	write(t, filepath.Join(dir, "settings.json"), `{"syncClaudeAiPlugins": true, "disableClaudeAiConnectors": true}`)
	got = Read(profile.Profile{Name: "work", Dir: dir}, home).ClaudeAI
	want = ClaudeAI{SyncedPlugins: "on", Connectors: []Connector{{"Claude Docs", ConnectorOff}, {"Gmail", ConnectorOff}}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("all off:\n got %+v\nwant %+v", got, want)
	}

	// Values of other types say nothing, and lose nothing else.
	write(t, filepath.Join(dir, "settings.json"), `{"model": "opus", "syncClaudeAiPlugins": "no", "deniedMcpServers": {}, "disableClaudeAiConnectors": 1}`)
	inv := Read(profile.Profile{Name: "work", Dir: dir}, home)
	if inv.Model != "opus" || len(inv.Notes) != 0 || inv.ClaudeAI.SyncedPlugins != "unset" || len(inv.ClaudeAI.Connectors) != 2 || inv.ClaudeAI.Connectors[0].State != ConnectorOn {
		t.Errorf("odd types: %+v", inv)
	}

	// Nothing known: an empty list, not null.
	inv = Read(profile.Profile{Name: "none", Dir: filepath.Join(home, ".claude-none")}, home)
	if inv.ClaudeAI.Connectors == nil || inv.ClaudeAI.SyncedPlugins != "unset" {
		t.Errorf("nothing: %+v", inv.ClaudeAI)
	}
}

// A plugin installed for a project and for every project is read from its
// install for every project: version, path and so skills.
func TestReadPrefersTheUserScopeInstall(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, ".claude-work")
	write(t, filepath.Join(dir, "plugins", "installed_plugins.json"), `{"version": 2, "plugins": {"a@m": [
		{"scope": "project", "projectPath": "/p", "version": "0.9", "installPath": "/store/a/0.9"},
		{"scope": "user", "version": "1.0", "installPath": "/store/a/1.0"}],
		"b@m": [{"scope": "local", "version": "2.0", "installPath": "/store/b/2.0"}]}}`)
	inv := Read(profile.Profile{Name: "work", Dir: dir}, home)
	if len(inv.Plugins) != 2 || inv.Plugins[0].Version != "1.0" || inv.Plugins[0].Path != "/store/a/1.0" ||
		inv.Plugins[1].Version != "2.0" || inv.Plugins[1].Path != "/store/b/2.0" {
		t.Errorf("%+v", inv.Plugins)
	}
}

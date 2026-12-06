package inventory

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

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

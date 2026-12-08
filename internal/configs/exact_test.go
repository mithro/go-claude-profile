package configs

import (
	"path/filepath"
	"slices"
	"testing"
)

// exactFixture is newFixture's profile, with its config made exact.
func exactFixture(t *testing.T) fixture {
	t.Helper()
	f := newFixture(t)
	f.e.Exact = true
	return f
}

func TestResolveExact(t *testing.T) {
	home := newHome(t)
	makeBase(t, home, pluginSettings)
	cfg := loadConfig(t, home, `{"configs": {"strict": {"from": "default", "exact": true}, "loose": {"from": "default"}}}`)
	for name, want := range map[string]bool{"strict": true, "loose": false, "default": false, "clean": false} {
		e, err := Resolve(cfg, home, noProfiles, name)
		if err != nil {
			t.Fatal(err)
		}
		if e.Exact != want {
			t.Errorf("%s: Exact = %v, want %v", name, e.Exact, want)
		}
	}
}

// A profile that matches an exact config has nothing extra.
func TestDiffExactNewProfileMatches(t *testing.T) {
	f := exactFixture(t)
	expect(t, f.diff(t))
	if got, err := ExtraPlugins(f.e, f.dir.Path); err != nil || len(got) != 0 {
		t.Errorf("ExtraPlugins = %q, %v", got, err)
	}
}

// With exact, an MCP server and a plugin the config does not give are
// mismatches; without, a server is a note and a plugin is not mentioned.
func TestDiffExactExtras(t *testing.T) {
	plugins := `{"version": 2, "plugins": {
		"a@gh": [{"scope": "user"}], "b@dirm": [{"scope": "user"}], "c@gitm": [{"scope": "user"}], "d@known": [{"scope": "user"}],
		"extra@gh": [{"scope": "user"}],
		"off@gh": [{"scope": "user"}],
		"both@gh": [{"scope": "project", "projectPath": "/p"}, {"scope": "user"}],
		"project@gh": [{"scope": "project", "projectPath": "/p"}],
		"local@gh": [{"scope": "local", "projectPath": "/p"}],
		"unscoped@gh": [{}],
		"none@gh": [],
		"news@synced": [{"scope": "user"}]}}`
	servers := `{"oauthAccount": {"emailAddress": "w@example.com"}, "mcpServers": {"srv": {"command": "srv-bin", "args": ["--port", 1], "env": {"TOKEN": "s3cret"}},
		"mine": {"command": "mine"}, "web": {"type": "http", "url": "https://example.com/mcp"}}}`

	f := newFixture(t)
	write(t, f.path("plugins", "installed_plugins.json"), plugins)
	write(t, f.dir.GlobalJSON, servers)
	loose := f.diff(t)
	expect(t, loose, Difference{Kind: KindExtraMCP, Key: "mine", What: "not in the config"})
	if loose[0].Mismatch() {
		t.Error("without exact, an extra MCP server is a mismatch")
	}

	f.e.Exact = true
	diffs := f.diff(t)
	expect(t, diffs,
		Difference{Kind: KindExtraPlugin, Key: "both@gh", What: "installed, and not in the config"},
		Difference{Kind: KindExtraPlugin, Key: "extra@gh", What: "installed, and not in the config"},
		Difference{Kind: KindExtraPlugin, Key: "off@gh", What: "installed, and not in the config"},
		Difference{Kind: KindExtraMCP, Key: "mine", What: "not in the config"})
	for _, d := range diffs {
		if !d.Mismatch() {
			t.Errorf("with exact, %s is not a mismatch", d.Name())
		}
	}
	if got := diffs[0].Name(); got != "plugin both@gh" {
		t.Errorf("Name = %q", got)
	}
	got, err := ExtraPlugins(f.e, f.dir.Path)
	if want := []string{"both@gh", "extra@gh", "off@gh"}; err != nil || !slices.Equal(got, want) {
		t.Errorf("ExtraPlugins = %q, %v; want %q", got, err, want)
	}
}

// A plugin switched on that no source is known for is still given by the
// config: it is not extra.
func TestExtraPluginsKeepsWhatTheConfigGives(t *testing.T) {
	f := exactFixture(t)
	write(t, f.path("plugins", "installed_plugins.json"), `{"version": 2, "plugins": {
		"a@gh": [{"scope": "user"}], "data@synced": [{"scope": "user"}]}}`)
	if got, err := ExtraPlugins(f.e, f.dir.Path); err != nil || len(got) != 0 {
		t.Errorf("ExtraPlugins = %q, %v", got, err)
	}
}

func TestExtraPluginsErrors(t *testing.T) {
	f := exactFixture(t)
	remove(t, f.path("plugins"))
	if got, err := ExtraPlugins(f.e, f.dir.Path); err != nil || len(got) != 0 {
		t.Errorf("no plugins directory: %q, %v", got, err)
	}
	write(t, filepath.Join(f.dir.Path, "plugins", "installed_plugins.json"), `{`)
	if _, err := ExtraPlugins(f.e, f.dir.Path); err == nil {
		t.Error("a broken installed_plugins.json: no error")
	}
	if _, err := Diff(f.e, f.dir); err == nil {
		t.Error("Diff of a broken installed_plugins.json: no error")
	}
}

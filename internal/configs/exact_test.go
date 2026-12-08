package configs

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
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
		t.Errorf("ExtraPlugins = %+v, %v", got, err)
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
	got, err := extraIDs(f)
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
		t.Errorf("ExtraPlugins = %+v, %v", got, err)
	}
}

func TestExtraPluginsErrors(t *testing.T) {
	f := exactFixture(t)
	remove(t, f.path("plugins"))
	if got, err := ExtraPlugins(f.e, f.dir.Path); err != nil || len(got) != 0 {
		t.Errorf("no plugins directory: %+v, %v", got, err)
	}
	write(t, filepath.Join(f.dir.Path, "plugins", "installed_plugins.json"), `{`)
	if _, err := ExtraPlugins(f.e, f.dir.Path); err == nil {
		t.Error("a broken installed_plugins.json: no error")
	}
	if _, err := Diff(f.e, f.dir); err == nil {
		t.Error("Diff of a broken installed_plugins.json: no error")
	}
}

func extraIDs(f fixture) ([]string, error) {
	extra, err := ExtraPlugins(f.e, f.dir.Path)
	var ids []string
	for _, p := range extra {
		ids = append(ids, p.ID)
	}
	return ids, err
}

// manifest writes a plugin's installed .claude-plugin/plugin.json under
// the fixture's home, and gives the install's directory.
func manifest(t *testing.T, f fixture, id, body string) string {
	t.Helper()
	path := filepath.Join(f.home, "cache", id)
	write(t, filepath.Join(path, ".claude-plugin", "plugin.json"), body)
	return path
}

// What a given plugin depends on, directly or through another, is given
// too: a bare name in its own marketplace, name@marketplace, an object
// with a name, and its optional dependencies.
func TestExtraPluginsKeepsDependencies(t *testing.T) {
	f := exactFixture(t)
	a := manifest(t, f, "a@gh", `{"name": "a", "dependencies": ["lib", {"name": "tool@known", "version": ">=1"}], "optionalDependencies": ["opt"]}`)
	lib := manifest(t, f, "lib@gh", `{"name": "lib", "dependencies": ["deep@other"]}`)
	unrelated := manifest(t, f, "lone@gh", `{"name": "lone", "dependencies": ["onlyforlone"]}`)
	write(t, f.path("plugins", "installed_plugins.json"), `{"version": 2, "plugins": {
		"a@gh": [{"scope": "user", "installPath": "`+a+`"}], "b@dirm": [{"scope": "user"}], "c@gitm": [{"scope": "user"}], "d@known": [{"scope": "user"}],
		"lib@gh": [{"scope": "user", "installPath": "`+lib+`"}],
		"tool@known": [{"scope": "user"}],
		"opt@gh": [{"scope": "user"}],
		"deep@other": [{"scope": "user"}],
		"lone@gh": [{"scope": "user", "installPath": "`+unrelated+`"}],
		"onlyforlone@gh": [{"scope": "user"}]}}`)
	got, err := extraIDs(f)
	if want := []string{"lone@gh", "onlyforlone@gh"}; err != nil || !slices.Equal(got, want) {
		t.Errorf("ExtraPlugins = %q, %v; want %q", got, err, want)
	}
	// A manifest that cannot be read leaves its dependencies unknown: an
	// error, not a removal.
	write(t, filepath.Join(lib, ".claude-plugin", "plugin.json"), `{"dependencies": `)
	if _, err := ExtraPlugins(f.e, f.dir.Path); err == nil || !strings.Contains(err.Error(), "plugin lib@gh: what it depends on cannot be read") {
		t.Errorf("a broken manifest: %v", err)
	}
	if _, err := Diff(f.e, f.dir); err == nil {
		t.Error("Diff with a broken manifest: no error")
	}
}

// A plugin from the plugin directory is reported, not removed; a
// plugin's marketplace is known or not.
func TestExtraPluginsFromThePluginDirectory(t *testing.T) {
	f := exactFixture(t)
	write(t, f.path("plugins", "installed_plugins.json"), `{"version": 2, "plugins": {
		"a@gh": [{"scope": "user"}], "b@dirm": [{"scope": "user"}], "c@gitm": [{"scope": "user"}], "d@known": [{"scope": "user"}],
		"keyed@anthropic-plugin-directory": [{"scope": "user", "directoryRepositoryKey": "github.com/o/r#"}],
		"bound@anthropic-plugin-directory": [{"scope": "user"}],
		"plain@gh": [{"scope": "user"}]}}`)
	write(t, f.path("plugins", "plugin-directory-bindings.json"), `{"schemaVersion": 1, "bindings": {"bound@anthropic-plugin-directory": {"repositoryKey": "github.com/o/b#"}}}`)
	write(t, f.path("plugins", "known_marketplaces.json"), `{"gh": {"source": {"source": "github", "repo": "o/r"}}}`)
	extra, err := ExtraPlugins(f.e, f.dir.Path)
	if err != nil {
		t.Fatal(err)
	}
	want := []ExtraPlugin{
		{ID: "bound@anthropic-plugin-directory", Marketplace: "anthropic-plugin-directory", Directory: true},
		{ID: "keyed@anthropic-plugin-directory", Marketplace: "anthropic-plugin-directory", Directory: true},
		{ID: "plain@gh", Marketplace: "gh", KnownMarketplace: true},
	}
	if !slices.Equal(extra, want) {
		t.Errorf("ExtraPlugins:\n got %+v\nwant %+v", extra, want)
	}
	diffs := f.diff(t)
	directory := "installed from the plugin directory, and not in the config; apply leaves it alone (/plugin in a session removes it)"
	expect(t, diffs,
		Difference{Kind: KindExtraPlugin, Key: "bound@anthropic-plugin-directory", What: directory},
		Difference{Kind: KindExtraPlugin, Key: "keyed@anthropic-plugin-directory", What: directory},
		Difference{Kind: KindExtraPlugin, Key: "plain@gh", What: "installed, and not in the config"})
	if diffs[0].Mismatch() || diffs[1].Mismatch() || !diffs[2].Mismatch() {
		t.Error("a plugin from the plugin directory is a mismatch, or another is not")
	}
}

// An entry of installed_plugins.json of a shape not known breaks nothing.
func TestInstalledReadsAnyEntry(t *testing.T) {
	f := newFixture(t)
	write(t, f.path("plugins", "installed_plugins.json"), `{"version": 2, "plugins": {
		"a@gh": ["odd"], "b@dirm": [{"scope": 5}], "c@gitm": [{"scope": "user"}], "d@known": [{"scope": "user"}], "x@gh": [7]}}`)
	expect(t, f.diff(t))
	f.e.Exact = true
	expect(t, f.diff(t))
}

// The definitions of removed servers are kept, 0600, added to what an
// earlier apply kept; never through a link.
func TestKeepMCP(t *testing.T) {
	f := newFixture(t)
	path, err := KeepMCP(f.dir.Path, map[string]any{"one": map[string]any{"command": "x", "env": map[string]any{"TOKEN": "s3cret"}}})
	if err != nil || path != f.path(MCPKeptFile) {
		t.Fatalf("KeepMCP: %q, %v", path, err)
	}
	if _, err := KeepMCP(f.dir.Path, map[string]any{"two": map[string]any{"command": "y"}}); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(path)
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("mode: %v %v", fi, err)
	}
	kept := object(t, read(t, path))["mcpServers"].(map[string]any)
	if got := slices.Sorted(maps.Keys(kept)); !slices.Equal(got, []string{"one", "two"}) {
		t.Errorf("kept %q", got)
	}
	remove(t, path)
	other := filepath.Join(f.home, "elsewhere.json")
	write(t, other, `{}`)
	symlink(t, other, path)
	if _, err := KeepMCP(f.dir.Path, map[string]any{"one": map[string]any{}}); err == nil {
		t.Error("written through a link")
	}
	if read(t, other) != `{}` {
		t.Error("the link's target changed")
	}
}

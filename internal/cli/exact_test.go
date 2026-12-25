package cli

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// extras gives the profile in dir an MCP server (with a token) and plugins
// its config does not give: at user scope (from a marketplace the profile
// knows, and from one it does not), at user and project scope, only for a
// project, synced from the claude.ai account, and from the plugin
// directory.
func extras(t *testing.T, f *fixture, dir string) {
	t.Helper()
	global := readJSON(t, filepath.Join(dir, ".claude.json"))
	global["mcpServers"].(map[string]any)["mine-only"] = map[string]any{"command": "x", "env": map[string]any{"TOKEN": "s3cret-token"}}
	f.write(filepath.Join(dir, ".claude.json"), mustJSON(t, global), 0o600)
	store := filepath.Join(dir, "plugins", "installed_plugins.json")
	installed := readJSON(t, store)
	plugins := installed["plugins"].(map[string]any)
	plugins["extra@official"] = []any{map[string]any{"scope": "user"}}
	plugins["proj@official"] = []any{map[string]any{"scope": "project", "projectPath": "/work"}}
	plugins["news@synced"] = []any{map[string]any{"scope": "user"}}
	plugins["both@official"] = []any{map[string]any{"scope": "project", "projectPath": "/work"}, map[string]any{"scope": "user"}}
	plugins["away@gone"] = []any{map[string]any{"scope": "user"}}
	plugins["dir@anthropic-plugin-directory"] = []any{map[string]any{"scope": "user", "directoryRepositoryKey": "github.com/o/r#"}}
	f.write(store, mustJSON(t, installed), 0o644)
}

func installedIDs(t *testing.T, dir string) []string {
	t.Helper()
	return slices.Sorted(maps.Keys(readJSON(t, filepath.Join(dir, "plugins", "installed_plugins.json"))["plugins"].(map[string]any)))
}

// With exact, doctor fails on what the config does not give, apply --dry-run
// lists it, and apply removes it through Claude Code's own commands, saying
// how to put a plugin back. Project-scope and synced plugins stay.
func TestApplyExactRemovesExtras(t *testing.T) {
	f, c, _ := configsFixture(t)
	f.config(`{"configs": {"strict": {` + baseLinks + `, "exact": true}}}`)
	f.baseFiles("strict")
	if code := f.run("claude-profile", "new", "--config", "strict", "fresh"); code != exitOK {
		t.Fatalf("new: exit %d: %s", code, f.errb)
	}
	dir := filepath.Join(f.home, ".claude-fresh")
	if got, want := f.doctorLines(), "ok    profile fresh config (strict)"; got != want {
		t.Errorf("doctor on a new profile: %s", got)
	}
	extras(t, f, dir)

	want := strings.Join([]string{
		"FAIL  profile fresh config (strict): 4 differences; to mend, run claude-profile apply fresh (claude-profile apply --dry-run fresh shows what it would do)",
		"      plugin away@gone: installed, and not in the config",
		"      plugin both@official: installed, and not in the config",
		"      plugin extra@official: installed, and not in the config",
		"      MCP server mine-only: not in the config",
	}, "\n")
	if got := f.doctorLines(); got != want {
		t.Errorf("doctor:\n got:\n%s\nwant:\n%s", got, want)
	}
	directory := "note  profile fresh: plugin dir@anthropic-plugin-directory is installed from the plugin directory, and not in the config; apply leaves it alone (/plugin in a session removes it)"
	if !strings.Contains(f.out.String(), directory) {
		t.Errorf("doctor does not note the plugin from the plugin directory:\n%s", f.out)
	}

	before := f.tree(dir)
	c.calls = nil
	if code := f.run("claude-profile", "apply", "--dry-run", "fresh"); code != exitFail || len(c.calls) != 0 || !maps.Equal(before, f.tree(dir)) {
		t.Fatalf("dry run: exit %d, ran %q, changed %v", code, c.calls, !maps.Equal(before, f.tree(dir)))
	}
	undo := "CLAUDE_CONFIG_DIR=" + dir + " claude plugin install extra@official --scope user"
	for _, want := range []string{
		"MCP server mine-only: removed, the config does not give it; its definition is kept in " + filepath.Join(dir, "mcp-servers.before-apply.json") + " (claude mcp add-json --scope user mine-only puts it back from there) (would run: claude mcp remove --scope user mine-only)",
		"plugin away@gone: uninstalled, the config does not give it; it came from gone, a marketplace the profile does not list, so to put it back add that marketplace first (claude plugin marketplace add SOURCE), then install away@gone again (would run: claude plugin uninstall away@gone --scope user --keep-data)",
		"note: plugin dir@anthropic-plugin-directory: installed from the plugin directory, and not in the config: left alone (/plugin in a session removes it)",
		"plugin extra@official: uninstalled, the config does not give it; it came from the marketplace official, and " + undo + " puts it back (would run: claude plugin uninstall extra@official --scope user --keep-data)",
	} {
		if !strings.Contains(f.errb.String(), want) {
			t.Errorf("the dry run does not say %q:\n%s", want, f.errb)
		}
	}
	if !strings.Contains(f.out.String(), "4 changes (nothing was changed)") {
		t.Errorf("dry run stdout: %s", f.out)
	}

	if code := f.run("claude-profile", "apply", "fresh"); code != exitOK {
		t.Fatalf("apply: exit %d: %s", code, f.errb)
	}
	if want := []string{"mcp remove --scope user mine-only", "plugin uninstall away@gone --scope user --keep-data",
		"plugin uninstall both@official --scope user --keep-data", "plugin uninstall extra@official --scope user --keep-data"}; !slices.Equal(c.calls, want) {
		t.Errorf("apply ran %q, want %q", c.calls, want)
	}
	if !strings.Contains(f.errb.String(), "plugin extra@official: uninstalled, the config does not give it; it came from the marketplace official, and "+undo+" puts it back") {
		t.Errorf("apply does not say how to put the plugin back:\n%s", f.errb)
	}
	if got, want := installedIDs(t, dir), []string{"both@official", "dir@anthropic-plugin-directory", "news@synced", "notes@mine", "proj@official", "review@official"}; !slices.Equal(got, want) {
		t.Errorf("installed after apply: %q, want %q", got, want)
	}
	// Uninstalled from user scope only: its project's install stays.
	both := readJSON(t, filepath.Join(dir, "plugins", "installed_plugins.json"))["plugins"].(map[string]any)["both@official"]
	if got, _ := json.Marshal(both); string(got) != `[{"projectPath":"/work","scope":"project"}]` {
		t.Errorf("both@official after apply: %s", got)
	}
	// The removed server's definition is kept, 0600, and never printed.
	kept := filepath.Join(dir, "mcp-servers.before-apply.json")
	if fi, err := os.Stat(kept); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("the kept definitions: %v %v", fi, err)
	}
	if got, _ := json.Marshal(readJSON(t, kept)); string(got) != `{"mcpServers":{"mine-only":{"command":"x","env":{"TOKEN":"s3cret-token"}}}}` {
		t.Errorf("kept: %s", got)
	}
	if strings.Contains(f.errb.String()+f.out.String(), "s3cret") {
		t.Errorf("a definition was printed:\n%s", f.errb)
	}
	if got, want := f.doctorLines(), "ok    profile fresh config (strict)"; got != want {
		t.Errorf("doctor after apply: %s", got)
	}
}

// Without exact, nothing is removed and an extra server is only a note.
func TestApplyWithoutExactRemovesNothing(t *testing.T) {
	f, c, _ := configsFixture(t)
	if code := f.run("claude-profile", "new", "fresh"); code != exitOK {
		t.Fatalf("new: exit %d: %s", code, f.errb)
	}
	dir := filepath.Join(f.home, ".claude-fresh")
	extras(t, f, dir)
	want := "ok    profile fresh config (base)\nnote  profile fresh: MCP server mine-only is not in the config"
	if got := f.doctorLines(); got != want {
		t.Errorf("doctor:\n%s", got)
	}
	c.calls = nil
	if code := f.run("claude-profile", "apply", "fresh"); code != exitOK || len(c.calls) != 0 || !strings.Contains(f.out.String(), "nothing to do") {
		t.Errorf("apply: exit %d, ran %q, %s", code, c.calls, f.out)
	}
}

// A removal that fails is reported, the rest carry on, and apply exits 1.
func TestApplyExactRemovalFails(t *testing.T) {
	f, c, _ := configsFixture(t)
	f.config(`{"configs": {"strict": {` + baseLinks + `, "exact": true}}}`)
	f.baseFiles("strict")
	if code := f.run("claude-profile", "new", "--config", "strict", "fresh"); code != exitOK {
		t.Fatalf("new: exit %d: %s", code, f.errb)
	}
	dir := filepath.Join(f.home, ".claude-fresh")
	extras(t, f, dir)
	c.fail["mcp remove --scope user mine-only"] = true
	c.calls = nil
	code := f.run("claude-profile", "apply", "fresh")
	if code != exitFail || !strings.Contains(f.errb.String(), "FAILED: MCP server mine-only: removed, the config does not give it;") || !strings.Contains(f.errb.String(), "): exit status 1: run it by hand") {
		t.Errorf("exit %d, stderr %s", code, f.errb)
	}
	if !slices.Contains(c.calls, "plugin uninstall extra@official --scope user --keep-data") {
		t.Errorf("the plugin was not uninstalled after the failure: %q", c.calls)
	}
}

// Nothing is removed through a link: not from a .claude.json or a plugin
// store other profiles use.
func TestApplyExactRemovesNothingThroughALink(t *testing.T) {
	t.Run(".claude.json", func(t *testing.T) {
		f, c, _ := configsFixture(t)
		f.config(`{"configs": {"strict": {"exact": true}}}`)
		shared := f.profile("shared", "")
		os.Remove(filepath.Join(shared, ".claude.json"))
		if err := os.Symlink(filepath.Join(f.home, ".claude.json"), filepath.Join(shared, ".claude.json")); err != nil {
			t.Fatal(err)
		}
		before := f.desktop()
		code := f.run("claude-profile", "apply", "--config", "strict", "shared")
		if code != exitFail || !strings.Contains(f.errb.String(), "MCP server desk-only: not removed, ") || !strings.Contains(f.errb.String(), "is a link to a file other profiles use") {
			t.Errorf("exit %d, stderr %s", code, f.errb)
		}
		for _, call := range c.calls {
			if strings.HasPrefix(call, "mcp remove") {
				t.Errorf("claude was asked to change the shared file: %s", call)
			}
		}
		if !maps.Equal(before, f.desktop()) {
			t.Errorf("the default profile changed")
		}
	})
	t.Run("plugins", func(t *testing.T) {
		f, c, def := configsFixture(t)
		f.config(`{"configs": {"strict": {"exact": true}}}`)
		f.write(filepath.Join(def, "plugins", "installed_plugins.json"), `{"version": 2, "plugins": {"review@official": [{"scope": "user"}]}}`, 0o644)
		work := f.profile("work", "w@example.com")
		if err := os.Symlink(filepath.Join(def, "plugins"), filepath.Join(work, "plugins")); err != nil {
			t.Fatal(err)
		}
		before := f.desktop()
		code := f.run("claude-profile", "apply", "--config", "strict", "work")
		if code != exitFail || !strings.Contains(f.errb.String(), "plugin review@official: not uninstalled, "+filepath.Join(work, "plugins")+" is a link to what other profiles use") {
			t.Errorf("exit %d, stderr %s", code, f.errb)
		}
		for _, call := range c.calls {
			if strings.HasPrefix(call, "plugin ") {
				t.Errorf("claude was asked: %s", call)
			}
		}
		if !maps.Equal(before, f.desktop()) {
			t.Errorf("the default profile changed")
		}
	})
}

// A server whose definition cannot be kept first is not removed.
func TestApplyExactKeepsBeforeItRemoves(t *testing.T) {
	f, c, _ := configsFixture(t)
	f.config(`{"configs": {"strict": {` + baseLinks + `, "exact": true}}}`)
	f.baseFiles("strict")
	if code := f.run("claude-profile", "new", "--config", "strict", "fresh"); code != exitOK {
		t.Fatalf("new: exit %d: %s", code, f.errb)
	}
	dir := filepath.Join(f.home, ".claude-fresh")
	extras(t, f, dir)
	other := filepath.Join(f.home, "elsewhere.json")
	f.write(other, `{}`, 0o644)
	if err := os.Symlink(other, filepath.Join(dir, "mcp-servers.before-apply.json")); err != nil {
		t.Fatal(err)
	}
	c.calls = nil
	code := f.run("claude-profile", "apply", "fresh")
	if code != exitFail || !strings.Contains(f.errb.String(), "FAILED: MCP server mine-only: not removed, its definition could not be kept first: ") {
		t.Errorf("exit %d, stderr %s", code, f.errb)
	}
	if slices.Contains(c.calls, "mcp remove --scope user mine-only") {
		t.Errorf("the server was removed: %q", c.calls)
	}
	if data, _ := os.ReadFile(other); string(data) != `{}` {
		t.Errorf("written through the link: %s", data)
	}
}

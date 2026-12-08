package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// show says what a plugin is set to when that is neither true nor false:
// a list of versions, which Claude Code accepts and which leaves the
// plugin off, without a warning, and anything else as what it is, with
// one. It says where a settings.json that is a link to nothing leads.
func TestShowAPluginThatIsNotABooleanAndSettingsLinkedToNothing(t *testing.T) {
	f := newFixture(t)
	work := f.profile("work", "b@example.com")
	f.d.Env["TMUX_TMPDIR"] = f.root
	f.write(filepath.Join(work, "settings.json"), `{"enabledPlugins": {"p@m": true, "q@m": false, "list@m": ["1.0"], "word@m": "yes"}}`, 0o644)
	if code := f.run("claude-profile", "show", "work"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	for _, want := range []string{"plugins (1 on, 2 off):", "  enabled   p@m", "  disabled  q@m",
		`  disabled  list@m  settings.json says ["1.0"]: a list of versions leaves it off`,
		`  ?         word@m  settings.json says "yes", not true or false`} {
		if !strings.Contains(f.out.String(), want) {
			t.Errorf("no %q in:\n%s", want, f.out)
		}
	}
	if want := `warning: settings.json: enabledPlugins sets word@m to "yes", which is neither true nor false nor a list of versions`; !strings.Contains(f.errb.String(), want) {
		t.Errorf("no %q in: %s", want, f.errb)
	}
	if strings.Contains(f.errb.String(), "list@m") {
		t.Errorf("a list of versions is warned about: %s", f.errb)
	}
	// The JSON's states are the three they were, and the note names the
	// one that could not be understood, only.
	f.out.Reset()
	if code := f.run("claude-profile", "show", "--json", "work"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	var out struct {
		Plugins []map[string]any
		Notes   []string
	}
	if err := json.Unmarshal(f.out.Bytes(), &out); err != nil {
		t.Fatalf("%v\n%s", err, f.out)
	}
	if len(out.Plugins) != 4 || out.Plugins[0]["id"] != "list@m" || out.Plugins[0]["state"] != "disabled" || len(out.Plugins[0]) != 3 ||
		out.Plugins[3]["id"] != "word@m" || out.Plugins[3]["state"] != "disabled" || len(out.Plugins[3]) != 3 ||
		len(out.Notes) != 1 || !strings.Contains(out.Notes[0], "word@m") {
		t.Errorf("json: %+v", out)
	}

	gone := filepath.Join(f.home, "dot-claude", "settings.json")
	if err := os.Remove(filepath.Join(work, "settings.json")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(gone, filepath.Join(work, "settings.json")); err != nil {
		t.Fatal(err)
	}
	f.out.Reset()
	if code := f.run("claude-profile", "show", "work"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	if want := "settings         " + filepath.Join(work, "settings.json") + " -> " + gone + " (missing)\n"; !strings.Contains(f.out.String(), want) {
		t.Errorf("no %q in:\n%s", want, f.out)
	}
	f.out.Reset()
	if code := f.run("claude-profile", "show", "--json", "work"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	var link struct {
		Target string `json:"settings_target"`
		Exists bool   `json:"settings_exists"`
	}
	if err := json.Unmarshal(f.out.Bytes(), &link); err != nil || link.Target != gone || link.Exists {
		t.Errorf("json: %v %+v\n%s", err, link, f.out)
	}
}

// show lists the claude.ai connectors the profile has connected to or
// denies, and whether synced plugins are on; --json under claude_ai.
func TestShowClaudeAI(t *testing.T) {
	f := newFixture(t)
	work := f.profile("work", "b@example.com")
	f.d.Env["TMUX_TMPDIR"] = f.root
	f.write(filepath.Join(work, "settings.json"), `{"syncClaudeAiPlugins": false, "deniedMcpServers": [{"serverName": "claude.ai Gmail"}]}`, 0o644)
	f.write(filepath.Join(work, ".claude.json"), `{"oauthAccount": {"emailAddress": "b@example.com"}, "claudeAiMcpEverConnected": ["claude.ai Gmail", "claude.ai Claude Docs"]}`, 0o644)
	if code := f.run("claude-profile", "show", "work"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	want := "claude.ai synced plugins: off\nclaude.ai connectors connected to in this profile, or denied (2):\n  on        Claude Docs\n  denied    Gmail\n"
	if !strings.Contains(f.out.String(), want) {
		t.Errorf("no %q in:\n%s", want, f.out)
	}
	if code := f.run("claude-profile", "show", "--json", "work"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	var out struct {
		ClaudeAI map[string]any `json:"claude_ai"`
	}
	if err := json.Unmarshal(f.out.Bytes(), &out); err != nil {
		t.Fatalf("%v\n%s", err, f.out)
	}
	if got, want := mustJSON(t, out.ClaudeAI), mustJSON(t, map[string]any{"synced_plugins": "off", "connectors": []any{
		map[string]any{"name": "Claude Docs", "state": "on"}, map[string]any{"name": "Gmail", "state": "denied"}}}); got != want {
		t.Errorf("claude_ai:\n got %s\nwant %s", got, want)
	}

	// Nothing set: synced plugins on, as Claude Code has it; the keys are there.
	f.write(filepath.Join(work, "settings.json"), `{}`, 0o644)
	f.write(filepath.Join(work, ".claude.json"), `{"oauthAccount": {"emailAddress": "b@example.com"}}`, 0o644)
	if code := f.run("claude-profile", "show", "work"); code != exitOK || !strings.Contains(f.out.String(), "claude.ai synced plugins: on (unset: Claude Code's default)\nclaude.ai connectors connected to in this profile, or denied (0):\n") {
		t.Errorf("exit %d:\n%s", code, f.out)
	}
	if code := f.run("claude-profile", "show", "--json", "work"); code != exitOK || !strings.Contains(f.out.String(), `"claude_ai": {
    "synced_plugins": "unset",
    "connectors": []
  }`) {
		t.Errorf("exit %d:\n%s", code, f.out)
	}
}

package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// show says what a plugin is set to when that is neither true nor false,
// and where a settings.json that is a link to nothing leads.
func TestShowAPluginThatIsNotABooleanAndSettingsLinkedToNothing(t *testing.T) {
	f := newFixture(t)
	work := f.profile("work", "b@example.com")
	f.d.Env["TMUX_TMPDIR"] = f.root
	f.write(filepath.Join(work, "settings.json"), `{"enabledPlugins": {"p@m": true, "q@m": false, "list@m": ["1.0"]}}`, 0o644)
	if code := f.run("claude-profile", "show", "work"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	for _, want := range []string{"plugins (1 on, 1 off):", "  enabled   p@m", "  disabled  q@m",
		`  ?         list@m  settings.json says ["1.0"], not true or false`} {
		if !strings.Contains(f.out.String(), want) {
			t.Errorf("no %q in:\n%s", want, f.out)
		}
	}
	if want := `warning: settings.json: enabledPlugins sets list@m to ["1.0"], which is neither true nor false`; !strings.Contains(f.errb.String(), want) {
		t.Errorf("no %q in: %s", want, f.errb)
	}
	// The JSON's states are the three they were, and the note names it.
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
	if len(out.Plugins) != 3 || out.Plugins[0]["id"] != "list@m" || out.Plugins[0]["state"] != "disabled" || len(out.Plugins[0]) != 3 ||
		len(out.Notes) != 1 || !strings.Contains(out.Notes[0], "list@m") {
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

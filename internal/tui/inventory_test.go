package tui

import (
	"strings"
	"testing"

	"github.com/mithro/go-claude-profile/internal/inventory"
)

// A plugin that settings.json sets to something that is neither true nor
// false nor a list of versions is drawn as that, not as switched off; one
// set to a list of versions is off, with the list; a settings.json linked to
// a file that is not there is drawn with where it leads. Every line keeps
// its width.
func TestInventoryShowsWhatIsNotABooleanAndALinkToNothing(t *testing.T) {
	inv := inventory.Inventory{Settings: "/home/u/.claude/settings.json", SettingsTarget: "/home/u/dot-claude/settings.json", RemoteControl: "unset",
		Plugins: []inventory.Plugin{{ID: "a@m", State: inventory.Enabled, Installed: true, Version: "1.0"}, {ID: "b@m", State: inventory.Disabled},
			{ID: "list@m", State: inventory.Disabled, Versions: `["1.0","2.0"]`, Installed: true, Version: "3"},
			{ID: "word@m", State: inventory.Disabled, Setting: `"yes"`}}}
	if on, off := inv.Counts(); on != 1 || off != 2 {
		t.Fatalf("Counts = %d, %d", on, off)
	}
	for _, w := range []int{72, 80, 110, 120, 200} {
		m := testModel("default")
		m.Update(MsgResize{w, 30})
		load(m)
		m.Update(MsgInventory{"default", inv})
		checkSize(t, m, "the profile")
		s := screen(m)
		if strings.Contains(s, "not created yet") || strings.Contains(s, "shared") {
			t.Errorf("%d columns: a link to nothing is drawn as something else:\n%s", w, s)
		}
		if w >= 110 && !strings.Contains(s, "→ missing: ") || w >= 200 && !strings.Contains(s, "~/.claude/settings.json → missing: ~/dot-claude/settings.json") {
			t.Errorf("%d columns: the profile's settings row does not say where the link leads:\n%s", w, s)
		}
		press(m, 'p')
		checkSize(t, m, "the inventory")
		s = screen(m)
		for _, want := range []string{"Plugins (1 on, 2 off, 4 known)", symOn + "  a@m", symOff + " b@m", symOff + " list@m", "?   word@m"} {
			if !strings.Contains(s, want) {
				t.Errorf("%d columns: missing %q in:\n%s", w, want, s)
			}
		}
		if strings.Contains(s, symOff+" word@m") || strings.Contains(s, "?   list@m") || strings.Contains(s, "not created yet") || strings.Contains(s, "(shared)") {
			t.Errorf("%d columns:\n%s", w, s)
		}
		if w >= 120 && (!strings.Contains(s, `list@m  settings.json says ["1.0","2.0"]: a list of versions leaves it off`) ||
			!strings.Contains(s, `word@m  settings.json says "yes", not true or false`) ||
			!strings.Contains(s, "~/.claude/settings.json → missing: ~/dot-claude/settings.json")) {
			t.Errorf("%d columns: the inventory does not say it:\n%s", w, s)
		}
	}
}

// The inventory lists the claude.ai connectors, on or denied, and whether
// synced plugins are on. Every line keeps its width; a narrow one cuts
// what does not fit.
func TestInventoryShowsClaudeAI(t *testing.T) {
	for _, tc := range []struct {
		ai   inventory.ClaudeAI
		want []string
	}{
		{inventory.ClaudeAI{SyncedPlugins: "off", Connectors: []inventory.Connector{{Name: "Claude Docs", State: inventory.ConnectorOn}, {Name: "Gmail", State: inventory.ConnectorDenied}}},
			[]string{"claude.ai connectors (2)", symOn + "  Claude Docs", symOff + " Gmail  denied in settings.json", symOff + " Plugins synced from claude.ai: off"}},
		{inventory.ClaudeAI{SyncedPlugins: "unset", Connectors: []inventory.Connector{{Name: "Gmail", State: inventory.ConnectorOff}}},
			[]string{symOff + " Gmail  settings.json turns every connector off", symOn + "  Plugins synced from claude.ai: on  Claude Code's default"}},
		{inventory.ClaudeAI{SyncedPlugins: "on", Connectors: []inventory.Connector{}},
			[]string{"(0)", "none yet", symOn + "  Plugins synced from claude.ai: on"}},
	} {
		for _, w := range []int{72, 120} {
			m := testModel("default")
			m.Update(MsgResize{w, 40})
			load(m)
			m.Update(MsgInventory{"default", inventory.Inventory{Settings: "/home/u/.claude/settings.json", SettingsExists: true, RemoteControl: "on", ClaudeAI: tc.ai}})
			press(m, 'p')
			checkSize(t, m, "the inventory")
			s := screen(m)
			for _, want := range tc.want {
				if w >= 120 && !strings.Contains(s, want) {
					t.Errorf("%d columns: missing %q in:\n%s", w, want, s)
				}
			}
		}
	}
}

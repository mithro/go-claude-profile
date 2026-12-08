package tui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/mithro/go-claude-profile/internal/inventory"
	"github.com/mithro/go-claude-profile/internal/sessions"
	"github.com/mithro/go-claude-profile/internal/term"
)

// wideModel is a picker in which every text that comes from outside holds
// characters that are not one column each: two-column ones, combining
// marks, emoji joined with zero-width joiners, and Hangul written as its
// parts.
func wideModel() *Model {
	const (
		cjk     = "日本語のタイトル漢字"
		accents = "e\u0301a\u0308o\u0302u\u0300-"
		emoji   = "🚀👨\u200d👩\u200d👧\ufe0f✅"
		jamo    = "\u1112\u1161\u11ab\u1100\u1173\u11af"
	)
	all := cjk + accents + emoji + jamo
	acct := cjk + "@例え.jp"
	rows := []Row{
		{Kind: RowHeading, Text: acct, Account: acct, Xterm: 208},
		{Kind: RowProfile, Profile: cjk, Account: acct, Xterm: 208},
		{Kind: RowProfile, Profile: accents + emoji, Account: acct, Xterm: 208},
		{Kind: RowNew, Account: acct, Xterm: 208},
		{Kind: RowHeading, Text: "not logged in"},
		{Kind: RowNew},
	}
	profiles := map[string]Profile{
		cjk:             {Name: cjk, Dir: "/home/u/.claude-" + all, Account: acct, Xterm: 208, Chromes: []string{emoji + cjk, "x" + cjk}, Config: all},
		accents + emoji: {Name: accents + emoji, Dir: "/home/u/.claude-" + accents, Account: acct, Xterm: 208},
	}
	m := New(rows, profiles, cjk)
	m.Home, m.InTmux, m.TmuxSession, m.Colour = "/home/u", true, cjk, true
	m.Now = func() time.Time { return now }
	m.Chromes = []Chrome{{Name: emoji + cjk, Kind: "account", Account: acct, Xterm: 208},
		{Name: "x" + cjk, Kind: "purpose", Account: all, Xterm: 99}}
	m.Configs = []Config{{Name: all, About: all}, {Name: "x" + cjk, About: "y" + emoji}}
	refused := false
	m.CheckName = func(name string) string {
		if refused {
			return ""
		}
		refused = true
		return name + " は使えません: " + all
	}
	m.Update(MsgResize{120, 30})

	var list []sessions.Session
	for i, text := range []string{cjk, accents, emoji, jamo, all, "x" + all, "xy" + all + all + all} {
		state := []string{sessions.Running, sessions.Suspended, sessions.Past}[i%3]
		s := sess(cjk, fmt.Sprintf("id-%d", i), state, "busy", text, time.Duration(i+1)*time.Hour)
		s.Cwd = "/home/u/" + text + "/" + text
		if s.Tmux != nil {
			s.Tmux.Session, s.Tmux.WindowName = text, "w"+text
		}
		if state == sessions.Running {
			s.Version, s.Remote = "2.1."+text, "session_"+text
		}
		list = append(list, s)
	}
	m.Update(MsgSnapshot{sessions.Snapshot{Live: []sessions.Session{list[0], list[3], list[6]}, Suspended: []sessions.Session{list[1], list[4]}}})
	m.Update(MsgInstalled{"2.1." + cjk})
	m.Update(MsgSessions{cjk, list})
	m.Update(MsgSessions{accents + emoji, nil})
	for _, s := range list {
		m.Update(MsgDescribed{Profile: cjk, ID: s.ID, Label: s.Label, Cwd: s.Cwd})
	}
	inv := inventory.Inventory{Settings: "/home/u/" + all + "/settings.json", SettingsTarget: "/home/u/" + all, SettingsExists: true,
		RemoteControl: "on", Model: all,
		Plugins: []inventory.Plugin{{ID: all + "@" + cjk, State: inventory.Enabled, Installed: true, Version: "1." + emoji},
			{ID: "x" + all + "@" + cjk, State: inventory.Disabled}, {ID: accents, State: inventory.Installed, Installed: true}},
		Skills: []string{all, "x" + all, accents}, MCP: []inventory.MCP{{Name: all, Type: emoji}, {Name: "x" + jamo, Type: cjk}},
		Marketplaces: []string{all, "x" + all}, Notes: []string{all + " " + all, "x" + all},
		ClaudeAI: inventory.ClaudeAI{SyncedPlugins: "off", Connectors: []inventory.Connector{{Name: all, State: inventory.ConnectorOn},
			{Name: "x" + all, State: inventory.ConnectorDenied}, {Name: cjk, State: inventory.ConnectorOff}}}}
	m.Update(MsgInventory{cjk, inv})
	m.Update(MsgInventory{accents + emoji, inv})
	m.Update(MsgChromes{map[string]bool{emoji + cjk: true}})
	return m
}

// Run writes each line of View and nothing to erase the rest of the row,
// so every line must fill the row exactly, whatever the text is made of:
// a two-column character cut in half by the edge of a cell, a combining
// mark or a joiner must not make a line a column short or long. Every
// width is tried, since which character meets an edge depends on it.
func TestEveryLineIsTheTerminalsWidthWithWideAndCombiningCharacters(t *testing.T) {
	steps := []struct {
		what string
		keys []any
	}{
		{"the profiles", nil},
		{"the second profile", []any{term.KeyDown}},
		{"a new profile", []any{term.KeyDown}},
		{"back on the first", []any{term.KeyHome}},
		{"the sessions", []any{term.KeyEnter, term.KeyDown, term.KeyDown, term.KeyDown, term.KeyDown, term.KeyDown, term.KeyDown, term.KeyDown, term.KeyDown}},
		{"the inventory", []any{'p'}},
		{"the inventory, scrolled", []any{term.KeyDown, term.KeyDown, term.KeyDown, term.KeyDown, term.KeyDown, term.KeyDown, term.KeyDown, term.KeyDown, term.KeyDown, term.KeyDown, term.KeyDown, term.KeyDown}},
		{"the Chromes", []any{term.KeyEsc, 'c'}},
		{"the second Chrome", []any{term.KeyDown}},
		{"help", []any{term.KeyEsc, '?'}},
		{"a filter", []any{term.KeyEsc, '/', "日本e\u0301🚀\u1112\u1161\u11ab"}},
		{"a filter that matches nothing", []any{"漢漢漢漢漢漢漢漢漢漢漢漢漢漢漢漢漢漢漢漢漢漢漢漢漢漢漢漢漢漢漢漢漢漢漢漢漢漢漢漢漢漢漢漢漢漢漢漢漢漢漢漢漢漢漢漢漢漢漢漢"}},
		{"naming a profile", []any{term.KeyEsc, term.KeyEsc, '+', "name"}},
		{"a name that is refused", []any{"日本語🚀e\u0301", term.KeyEnter}},
		{"the configs", []any{term.KeyEnter}},
		{"the second config", []any{term.KeyDown}},
	}
	lines := 0
	for w := minW; w <= 190; w++ {
		for _, h := range []int{[]int{minH, 31, 22}[w%3]} {
			m := wideModel()
			m.Update(MsgResize{w, h})
			for _, s := range steps {
				press(m, s.keys...)
				got := strip(m.View())
				if len(got) != h {
					t.Fatalf("%dx%d, %s: %d lines", w, h, s.what, len(got))
				}
				for i, l := range got {
					lines++
					if strings.ContainsAny(l, "\x1b\r\n") {
						t.Fatalf("%dx%d, %s: line %d holds a control character: %q", w, h, s.what, i, l)
					}
					if n := term.Width(l); n != w {
						t.Fatalf("%dx%d, %s: line %d is %d columns: %q", w, h, s.what, i, n, l)
					}
				}
			}
		}
	}
	if lines == 0 {
		t.Fatal("nothing was checked")
	}
}

package tui

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mithro/go-claude-profile/internal/inventory"
	"github.com/mithro/go-claude-profile/internal/sessions"
	"github.com/mithro/go-claude-profile/internal/term"
	"github.com/mithro/go-claude-profile/internal/tmux"
)

var now = time.Date(2026, 12, 6, 15, 0, 0, 0, time.UTC)

func testModel(last string) *Model {
	rows := []Row{
		{Kind: RowHeading, Text: "a@example.com", Account: "a@example.com", Xterm: 208},
		{Kind: RowProfile, Profile: "default", Account: "a@example.com", Xterm: 208},
		{Kind: RowProfile, Profile: "work", Account: "a@example.com", Xterm: 208},
		{Kind: RowNew, Account: "a@example.com", Xterm: 208},
		{Kind: RowHeading, Text: "b@example.com", Account: "b@example.com", Xterm: 141},
		{Kind: RowProfile, Profile: "other", Account: "b@example.com", Xterm: 141},
		{Kind: RowNew, Account: "b@example.com", Xterm: 141},
		{Kind: RowHeading, Text: "not logged in"},
		{Kind: RowNew},
	}
	profiles := map[string]Profile{
		"default": {Name: "default", Dir: "/home/u/.claude", Account: "a@example.com", Xterm: 208, Chromes: []string{"chrome-a", "disc"}},
		"work":    {Name: "work", Dir: "/home/u/.claude-work", Account: "a@example.com", Xterm: 208},
		"other":   {Name: "other", Dir: "/home/u/.claude-other", Account: "b@example.com", Xterm: 141},
	}
	m := New(rows, profiles, last)
	m.Home, m.InTmux, m.TmuxSession, m.Colour = "/home/u", true, "main", true
	m.Now = func() time.Time { return now }
	m.Chromes = []Chrome{{Name: "chrome-a", Kind: "account", Account: "a@example.com", Xterm: 208},
		{Name: "disc", Kind: "purpose", Account: "a@example.com", Xterm: 99}}
	m.Update(MsgResize{120, 30})
	return m
}

func sess(profile, id, state, status, label string, ago time.Duration) sessions.Session {
	s := sessions.Session{Profile: profile, ID: id, State: state, Status: status, Label: label, Cwd: "/home/u/src/" + label,
		Transcript: "/t/" + id + ".jsonl", ModTime: now.Add(-ago)}
	if state == sessions.Running {
		s.PID, s.Version, s.StatusAt = 4242, "2.1.337", now.Add(-ago)
		s.Tmux = &tmux.Pane{Socket: "/sock", Session: "main", WindowID: "@7", WindowIndex: "7", PaneID: "%9"}
	}
	if state == sessions.Suspended {
		s.Tmux = &tmux.Pane{Socket: "/sock", Session: "side", WindowID: "@8", WindowIndex: "3", PaneID: "%10"}
	}
	return s
}

func defaultList() []sessions.Session {
	return []sessions.Session{
		sess("default", "id-busy", sessions.Running, "busy", "building", time.Minute),
		sess("default", "id-idle", sessions.Running, "idle", "idling", 3*time.Hour),
		sess("default", "id-susp", sessions.Suspended, "", "parked", 26*time.Hour),
		sess("default", "id-past1", sessions.Past, "", "yesterday's work", 30*time.Hour),
		sess("default", "id-past2", sessions.Past, "", "older work", 40*24*time.Hour),
	}
}

// load sends everything a real run eventually sends.
func load(m *Model) {
	list := defaultList()
	list[1].Version = "2.1.332"
	list[0].Remote = "session_x"
	snap := sessions.Snapshot{Live: []sessions.Session{list[0], list[1]}, Suspended: []sessions.Session{list[2]}}
	m.Update(MsgSnapshot{snap})
	m.Update(MsgInstalled{"2.1.337"})
	m.Update(MsgSessions{"default", list})
	m.Update(MsgSessions{"work", nil})
	m.Update(MsgSessions{"other", nil})
	for _, s := range list {
		m.Update(MsgDescribed{"default", s.ID, s.Label, s.Cwd, s.LabelKind})
	}
	for _, p := range []string{"default", "work", "other"} {
		m.Update(MsgInventory{p, inventory.Inventory{Settings: "/home/u/.claude/settings.json", SettingsExists: true, RemoteControl: "on",
			Plugins: []inventory.Plugin{{ID: "a@m", State: inventory.Enabled, Installed: true, Version: "1.0"}, {ID: "b@m", State: inventory.Disabled}},
			Skills:  []string{"one"}, MCP: []inventory.MCP{{Name: "srv", Type: "http"}}, Marketplaces: []string{"m"}}})
	}
	m.Update(MsgChromes{map[string]bool{"chrome-a": true}})
}

var ansiRE = regexp.MustCompile(`\x1b\[[0-9;?]*[a-zA-Z]`)

func strip(lines []string) []string {
	out := make([]string, len(lines))
	for i, l := range lines {
		out[i] = ansiRE.ReplaceAllString(l, "")
	}
	return out
}

func screen(m *Model) string { return strings.Join(strip(m.View()), "\n") }

func press(m *Model, keys ...any) Action {
	var act Action
	for _, k := range keys {
		switch t := k.(type) {
		case term.KeyType:
			act = m.Update(term.Key{Type: t})
		case rune:
			act = m.Update(term.Key{Type: term.KeyRune, Rune: t})
		case string:
			for _, r := range t {
				act = m.Update(term.Key{Type: term.KeyRune, Rune: r})
			}
		}
	}
	return act
}

func checkSize(t *testing.T, m *Model, what string) {
	t.Helper()
	lines := strip(m.View())
	if len(lines) != m.H {
		t.Errorf("%s: %d lines, want %d", what, len(lines), m.H)
	}
	for i, l := range lines {
		if w := term.Width(l); w != m.W {
			t.Errorf("%s: line %d is %d columns, want %d: %q", what, i, w, m.W, l)
		}
	}
}

func TestEveryLineIsExactlyTheTerminalsWidth(t *testing.T) {
	for _, size := range [][2]int{{72, 14}, {80, 24}, {110, 30}, {200, 60}} {
		for _, loaded := range []bool{false, true} {
			m := testModel("")
			m.Update(MsgResize{size[0], size[1]})
			if loaded {
				load(m)
			}
			what := fmt.Sprintf("%dx%d loaded=%v", size[0], size[1], loaded)
			checkSize(t, m, what)
			press(m, term.KeyEnter, term.KeyDown, term.KeyDown, term.KeyDown, term.KeyDown, term.KeyDown, term.KeyDown)
			checkSize(t, m, what+" in the sessions")
			press(m, 'p')
			checkSize(t, m, what+" inventory")
			press(m, term.KeyEsc, 'c')
			checkSize(t, m, what+" chrome")
			press(m, term.KeyEsc, '/', "past")
			checkSize(t, m, what+" filter")
			press(m, term.KeyEsc, term.KeyEsc, '+', "name")
			checkSize(t, m, what+" naming a profile")
		}
	}
}

func TestATooSmallTerminalSaysSo(t *testing.T) {
	m := testModel("")
	m.Update(MsgResize{60, 10})
	checkSize(t, m, "small")
	if s := screen(m); !strings.Contains(s, "needs 72×14") || !strings.Contains(s, "run --profile") {
		t.Errorf("small screen:\n%s", s)
	}
	if act := press(m, 'q'); act.Kind != ActQuit {
		t.Error("q does not quit a too-small picker")
	}
}

// position finds text on the screen.
func position(lines []string, text string) (row, col int) {
	for i, l := range lines {
		if j := strings.Index(l, text); j >= 0 {
			return i, term.Width(l[:j])
		}
	}
	return -1, -1
}

func TestNothingMovesAsDataArrives(t *testing.T) {
	m := testModel("")
	anchors := []string{"claude-profile", "a@example.com", "default", "work", "+ new profile", "b@example.com",
		"other", "New session", "Settings", "Chrome", "Plugins, skills, MCPs", "Remote control", "state", "active", "window",
		"version", "directory", "session", "launch in:", "chrome-a"}
	before := strip(m.View())
	where := map[string][2]int{}
	for _, a := range anchors {
		r, c := position(before, a)
		if r < 0 {
			t.Fatalf("%q is not on the first screen:\n%s", a, strings.Join(before, "\n"))
		}
		where[a] = [2]int{r, c}
	}
	check := func(step string) {
		t.Helper()
		lines := strip(m.View())
		if len(lines) != len(before) {
			t.Fatalf("%s: %d lines, were %d", step, len(lines), len(before))
		}
		for _, a := range anchors {
			if r, c := position(lines, a); [2]int{r, c} != where[a] {
				t.Errorf("after %s, %q moved from %v to %v", step, a, where[a], [2]int{r, c})
			}
		}
	}
	list := defaultList()
	bare := make([]sessions.Session, len(list))
	for i, s := range list {
		bare[i] = s
		if s.State == sessions.Past {
			bare[i].Label, bare[i].Cwd = "", ""
		}
	}
	m.Update(MsgSnapshot{sessions.Snapshot{Live: list[:2], Suspended: list[2:3]}})
	check("the snapshot")
	m.Update(MsgInstalled{"2.1.337"})
	check("the installed version")
	m.Update(MsgSessions{"default", bare})
	check("the sessions")
	rowOf := func(text string) int { r, _ := position(strip(m.View()), text); return r }
	// A row whose label is still unknown holds its place with a dot.
	lines := strip(m.View())
	pastRow := rowOf("building") + 3
	if !strings.Contains(lines[pastRow], symLoading) {
		t.Errorf("the undescribed session's row has no placeholder: %q", lines[pastRow])
	}
	m.Update(MsgDescribed{"default", "id-past1", "yesterday's work", "/home/u/src/y", ""})
	check("a description")
	if got := rowOf("yesterday's work"); got != pastRow {
		t.Errorf("the description appeared on row %d, not in its own row %d", got, pastRow)
	}
	m.Update(MsgInventory{"default", inventory.Inventory{Settings: "/home/u/.claude/settings.json", RemoteControl: "on"}})
	check("the inventory")
	m.Update(MsgChromes{map[string]bool{"chrome-a": true}})
	check("the Chromes")
}

func TestAccountColours(t *testing.T) {
	m := testModel("")
	load(m)
	raw := strings.Join(m.View(), "\n")
	// The heading, the profile's name and the account in the right pane use
	// the account's xterm colour; the Chrome uses its own.
	for _, want := range []string{"\x1b[38;5;208;1m a@example.com", "\x1b[38;5;141;1m b@example.com", "\x1b[38;5;208mchrome-a"} {
		if !strings.Contains(raw, want) {
			t.Errorf("missing %q", want)
		}
	}
	if !regexp.MustCompile(`\x1b\[38;5;141m\s*other`).MatchString(raw) {
		t.Error("profile other is not in its account's colour")
	}
	m.Colour = false
	if raw := strings.Join(m.View(), "\n"); strings.Contains(raw, "38;5;") || strings.Contains(raw, "\x1b[3") {
		t.Error("colours drawn with colour off")
	}
}

func TestEnterEnterRepeatsTheLastUse(t *testing.T) {
	// Last time: a new session in work.
	m := testModel("profile:work")
	load(m)
	if m.Selected() != "work" {
		t.Fatalf("starts on %q, not the last used profile", m.Selected())
	}
	if act := press(m, term.KeyEnter); act.Kind != ActNone {
		t.Fatalf("the first Enter did %+v", act)
	}
	act := press(m, term.KeyEnter)
	if act.Kind != ActLaunch || act.Profile != "work" || act.Window != Here || act.Remember != "profile:work" || act.Did != DoNew {
		t.Errorf("the second Enter: %+v", act)
	}

	// Last time: a resume in default. The cursor lands on the newest past
	// session, not on a running one.
	m = testModel("profile:default")
	m.LastDid["profile:default"] = DoResume
	load(m)
	press(m, term.KeyEnter)
	act = press(m, term.KeyEnter)
	if act.Kind != ActResume || act.Session.ID != "id-past1" || act.Profile != "default" || act.Did != DoResume {
		t.Errorf("resume: %+v", act)
	}
}

func TestEnterEnterBeforeTheSessionsLoaded(t *testing.T) {
	m := testModel("profile:default")
	m.LastDid["profile:default"] = DoResume
	if act := press(m, term.KeyEnter, term.KeyEnter); act.Kind != ActNone {
		t.Fatalf("Enter Enter with nothing loaded did %+v: it must wait, not start a new session", act)
	}
	if s := screen(m); !strings.Contains(s, symCursor+" loading sessions…") {
		t.Errorf("the cursor is not shown waiting:\n%s", s)
	}
	act := m.Update(MsgSessions{"default", defaultList()})
	if act.Kind != ActResume || act.Session.ID != "id-past1" {
		t.Errorf("when the sessions arrived: %+v", act)
	}

	// Moving while it waits cancels the queued Enter.
	m = testModel("profile:default")
	m.LastDid["profile:default"] = DoResume
	press(m, term.KeyEnter, term.KeyEnter, term.KeyDown)
	if act := m.Update(MsgSessions{"default", defaultList()}); act.Kind != ActNone {
		t.Errorf("a queued Enter survived moving the cursor: %+v", act)
	}

	// A profile with nothing to resume falls back to New session.
	m = testModel("profile:work")
	m.LastDid["profile:work"] = DoResume
	press(m, term.KeyEnter, term.KeyEnter)
	if act := m.Update(MsgSessions{"work", nil}); act.Kind != ActLaunch || act.Profile != "work" {
		t.Errorf("nothing to resume: %+v", act)
	}
}

func TestShortcuts(t *testing.T) {
	m := testModel("")
	load(m)
	if act := press(m, '3', 'n'); act.Kind != ActLaunch || act.Profile != "other" || act.Window != Here {
		t.Errorf("3 n: %+v", act)
	}
	if act := press(m, '2', 'N'); act.Kind != ActLaunch || act.Profile != "work" || act.Window != NewWindow {
		t.Errorf("2 N: %+v", act)
	}
	if act := press(m, '1', 's'); act.Kind != ActSettings || act.Profile != "default" {
		t.Errorf("1 s: %+v", act)
	}
	press(m, '9')
	if !strings.Contains(screen(m), "There is no profile 9.") {
		t.Error("no note for a profile number that does not exist")
	}
	// r jumps to the first session that can be resumed.
	if act := press(m, '1', 'r', term.KeyEnter); act.Kind != ActResume || act.Session.ID != "id-past1" {
		t.Errorf("1 r Enter: %+v", act)
	}
	// Tab changes where sessions start.
	if act := press(m, term.KeyEsc, term.KeyTab, 'n'); act.Window != NewWindow {
		t.Errorf("after Tab: %+v", act)
	}
	// What a last.json from before names (a launch preset) is no row: the
	// picker starts on the first one.
	m = testModel("config:claude-ac")
	if act := press(m, 'n'); act.Kind != ActLaunch || act.Profile != "default" || act.Remember != "profile:default" {
		t.Errorf("after a remembered preset: %+v", act)
	}
	for _, k := range []any{'q', term.KeyCtrlC, term.KeyEsc} {
		if act := press(testModel(""), k); act.Kind != ActQuit {
			t.Errorf("%v does not quit: %+v", k, act)
		}
	}
}

func TestOutsideTmux(t *testing.T) {
	m := testModel("")
	m.InTmux = false
	load(m)
	if act := press(m, 'N'); act.Kind != ActNone || !strings.Contains(screen(m), "Not inside tmux") {
		t.Errorf("N outside tmux: %+v", act)
	}
	press(m, term.KeyTab)
	if m.Window != Here {
		t.Error("Tab chose a new window outside tmux")
	}
	if !strings.Contains(screen(m), "in this terminal") {
		t.Error("the picker does not say sessions start in this terminal")
	}
}

func TestEnterOnASession(t *testing.T) {
	m := testModel("")
	load(m)
	// Enter the profile, go down past the four actions to the sessions.
	press(m, term.KeyEnter, term.KeyDown, term.KeyDown, term.KeyDown, term.KeyDown)
	if act := press(m, term.KeyEnter, term.KeyEnter); act.Kind != ActGoto || act.Session.ID != "id-busy" {
		t.Errorf("a running session: %+v", act)
	}
	press(m, term.KeyDown, term.KeyDown)
	if act := press(m, term.KeyEnter, term.KeyEnter); act.Kind != ActGoto || act.Session.ID != "id-susp" {
		t.Errorf("a suspended session: %+v", act)
	}
	press(m, term.KeyDown)
	if act := press(m, term.KeyEnter, term.KeyEnter); act.Kind != ActResume || act.Session.ID != "id-past1" {
		t.Errorf("a past session: %+v", act)
	}
	// End goes to the last one, and Down stops there.
	press(m, term.KeyEnd, term.KeyDown, term.KeyDown)
	if act := press(m, term.KeyEnter, term.KeyEnter); act.Session.ID != "id-past2" {
		t.Errorf("End: %+v", act)
	}

	// A running session outside tmux cannot be gone to.
	m = testModel("")
	list := defaultList()
	list[0].Tmux = nil
	m.Update(MsgSessions{"default", list})
	press(m, term.KeyEnter, term.KeyDown, term.KeyDown, term.KeyDown, term.KeyDown)
	if act := press(m, term.KeyEnter, term.KeyEnter); act.Kind != ActNone || !strings.Contains(screen(m), "no tmux pane") {
		t.Errorf("no tmux: %+v\n%s", act, screen(m))
	}
}

func TestSessionRows(t *testing.T) {
	m := testModel("")
	load(m)
	s := screen(m)
	for _, want := range []string{
		symBusy + ` busy\s+1m 7\s+2\.1\.337\s+` + symRemote + ` .*building`, // busy, remote control attached
		symIdle + ` idle\s+3h 7\s+2\.1\.332\s+` + symOutdated + ` .*idling`, // an older Claude Code
		symSuspended + ` susp\s+1d side:3\s+.*parked`,                       // in another tmux session
		symNone + `\s+1d\s+.*yesterday's work`,                              // past
		symNone + `\s+27 Oct\s+.*older work`,                                // day first
		`~/src/building`,
		`session  \(5\)`,
		symRemote + ` 1 of 2 running attached`,
		`1 on · 1 off · 1 skills · 1 MCP`,
		`chrome-a ` + symRunning + ` running  \(\+1 more it may use\)`,
	} {
		if !regexp.MustCompile(want).MatchString(s) {
			t.Errorf("missing %q in:\n%s", want, s)
		}
	}
	// The left pane counts: 2 running, 1 suspended, 1 on another version.
	if !regexp.MustCompile(`1 default\s+` + symBusy + `2\s+` + symSuspended + `1\s+` + symOutdated + `1`).MatchString(s) {
		t.Errorf("left pane counts:\n%s", s)
	}
	if !regexp.MustCompile(`2 work\s+` + symNone).MatchString(s) {
		t.Errorf("a profile with nothing running:\n%s", s)
	}
}

func TestFilter(t *testing.T) {
	m := testModel("")
	load(m)
	press(m, '/', "WORK")
	s := screen(m)
	if !strings.Contains(s, "Filter sessions: WORK") || !strings.Contains(s, "session  (2) /WORK") || strings.Contains(s, "building") {
		t.Errorf("filtering:\n%s", s)
	}
	// Enter keeps the filter, still shown, and puts the cursor on the first
	// match.
	press(m, term.KeyEnter)
	if s := screen(m); !strings.Contains(s, "session  (2) /WORK") {
		t.Errorf("a kept filter is not shown:\n%s", s)
	}
	if act := press(m, term.KeyEnter, term.KeyEnter); act.Kind != ActResume || act.Session.ID != "id-past1" {
		t.Errorf("Enter Enter in a filter: %+v", act)
	}
	press(m, term.KeyEsc)
	if s := screen(m); !strings.Contains(s, "building") {
		t.Errorf("Esc did not clear the filter:\n%s", s)
	}
	press(m, '/', "zzz")
	if !strings.Contains(screen(m), "no session matches /zzz") {
		t.Error("no message for a filter that matches nothing")
	}
	// Letters typed in a filter are text, not shortcuts.
	m = testModel("")
	load(m)
	if act := press(m, '/', "qn"); act.Kind != ActNone {
		t.Errorf("a shortcut fired inside the filter: %+v", act)
	}
}

func TestNewProfile(t *testing.T) {
	m := testModel("")
	load(m)
	press(m, term.KeyDown, term.KeyDown) // default → work → + new profile
	if s := screen(m); !strings.Contains(s, "New profile for a@example.com") {
		t.Fatalf("not on the new-profile row:\n%s", s)
	}
	press(m, term.KeyEnter, "wrk", term.KeyBackspace, "ork2")
	if s := screen(m); !strings.Contains(s, "Name for the new profile (a@example.com): wrork2") {
		t.Errorf("typing:\n%s", s)
	}
	press(m, term.KeyCtrlU, "fresh")
	if act := press(m, term.KeyEnter); act.Kind != ActNewProfile || act.Name != "fresh" || act.Account != "a@example.com" {
		t.Errorf("create: %+v", act)
	}
	// + from a profile's row names one under that profile's account.
	m = testModel("profile:other")
	if act := press(m, '+', "x", term.KeyEnter); act.Kind != ActNewProfile || act.Account != "b@example.com" || act.Name != "x" {
		t.Errorf("+ : %+v", act)
	}
	// Esc, or an empty name, creates nothing.
	m = testModel("")
	if act := press(m, '+', "abc", term.KeyEsc, term.KeyEnter); act.Kind != ActNone {
		t.Errorf("after Esc: %+v", act)
	}
}

func TestChromeChooser(t *testing.T) {
	m := testModel("")
	load(m)
	press(m, 'c')
	s := screen(m)
	if !strings.Contains(s, "default: default Chrome") || !regexp.MustCompile(`chrome\s+state\s+here\s+kind\s+logged in as`).MatchString(s) ||
		!regexp.MustCompile(symCursor+` chrome-a\s+`+symRunning+` running default\s+account\s+a@example.com`).MatchString(s) ||
		!regexp.MustCompile(`disc\s+`+symStopped+` stopped may use\s+purpose\s+a@example.com`).MatchString(s) {
		t.Errorf("chooser:\n%s", s)
	}
	if !regexp.MustCompile(`in config\.local\.json\. To remove one, or to\s.*\n.*set none, edit that file\.`).MatchString(s) {
		t.Errorf("the chooser does not say which file it writes:\n%s", s)
	}
	act := press(m, term.KeyDown, term.KeyEnter)
	if act.Kind != ActSetChrome || act.Profile != "default" || act.Chrome != "disc" || !act.Stays() {
		t.Errorf("choose: %+v", act)
	}
	m.Update(MsgProfileChromes{"default", []string{"disc", "chrome-a"}})
	press(m, term.KeyEsc)
	if s := screen(m); !regexp.MustCompile(`Chrome\s+disc`).MatchString(s) {
		t.Errorf("the new default is not shown:\n%s", s)
	}
	// With no Chromes configured it says how to add one.
	m = testModel("")
	m.Chromes = nil
	press(m, '2', 'c')
	if s := screen(m); !strings.Contains(s, "The configuration has no Chromes") {
		t.Errorf("no Chromes:\n%s", s)
	}
	if act := press(m, term.KeyEnter); act.Kind != ActNone {
		t.Errorf("Enter with no Chromes: %+v", act)
	}
}

func TestInventoryView(t *testing.T) {
	m := testModel("")
	load(m)
	press(m, 'p')
	s := screen(m)
	for _, want := range []string{"default: plugins, skills, MCP servers", "Plugins (1 on, 1 off, 2 known)", symOn + "  a@m  1.0", symOff + " b@m",
		"Remote control at startup: on", symOn + "  one", symOn + "  srv  http", "Plugin marketplaces (1)"} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %q in:\n%s", want, s)
		}
	}
	// Scrolling stops at both ends.
	press(m, term.KeyUp, term.KeyUp)
	if m.scroll != 0 {
		t.Errorf("scrolled above the top: %d", m.scroll)
	}
	press(m, term.KeyEnd)
	m.View()
	if m.scroll != 0 { // it all fits in 30 rows
		t.Errorf("scrolled past the end: %d", m.scroll)
	}
	if act := press(m, 's'); act.Kind != ActSettings || act.Profile != "default" {
		t.Errorf("s in the inventory: %+v", act)
	}
	press(m, term.KeyEsc)
	if !strings.Contains(screen(m), "New session") {
		t.Error("Esc did not return to the profile")
	}
}

func TestLongListsScrollWithTheCursor(t *testing.T) {
	m := testModel("")
	var list []sessions.Session
	for i := range 100 {
		list = append(list, sess("default", fmt.Sprintf("id-%03d", i), sessions.Past, "", fmt.Sprintf("session-%03d", i), time.Duration(i)*time.Hour))
	}
	m.Update(MsgSessions{"default", list})
	press(m, term.KeyEnter, term.KeyEnd)
	s := screen(m)
	if !strings.Contains(s, symCursor+" "+symNone) || !strings.Contains(s, "session-099") || strings.Contains(s, "session-000") {
		t.Errorf("End did not scroll to the last session:\n%s", s)
	}
	checkSize(t, m, "scrolled")
	press(m, term.KeyHome)
	if s := screen(m); !strings.Contains(s, symCursor+" n  New session") {
		t.Errorf("Home did not return to the top:\n%s", s)
	}
	press(m, term.KeyPgDn, term.KeyPgDn)
	if act := press(m, term.KeyEnter, term.KeyEnter); act.Kind != ActResume {
		t.Errorf("PgDn then Enter: %+v", act)
	}
}

func TestHeadingsAreSkipped(t *testing.T) {
	m := testModel("")
	var seen []string
	for range 7 {
		r := m.row()
		seen = append(seen, r.Key())
		if r.Kind == RowHeading {
			t.Fatal("the cursor is on a heading")
		}
		press(m, term.KeyDown)
	}
	want := "profile:default profile:work new:a@example.com profile:other new:b@example.com new: new:"
	if got := strings.Join(seen, " "); got != want {
		t.Errorf("down:\n got %s\nwant %s", got, want)
	}
	press(m, term.KeyHome, term.KeyUp)
	if m.row().Key() != "profile:default" {
		t.Errorf("Up at the top went to %q", m.row().Key())
	}
}

func TestANarrowTerminalStillNamesEverySession(t *testing.T) {
	for _, size := range [][2]int{{80, 24}, {72, 14}, {100, 30}} {
		m := testModel("")
		m.Update(MsgResize{size[0], size[1]})
		load(m)
		s := screen(m)
		// The name of the first session, and which window starts a session.
		if !strings.Contains(s, " building") || !strings.Contains(s, "this window") {
			t.Errorf("%dx%d: the session's name or the window switch is missing:\n%s", size[0], size[1], s)
		}
		for _, mode := range []rune{'c', 'p', '?'} {
			press(m, mode)
			checkSize(t, m, fmt.Sprintf("%dx%d after %c", size[0], size[1], mode))
			press(m, term.KeyEsc)
		}
		// The keys shown are whole: none is cut off.
		lines := strip(m.View())
		if foot := lines[len(lines)-1]; strings.Contains(foot, "…") || !strings.Contains(foot, "? help") {
			t.Errorf("%dx%d: footer %q", size[0], size[1], foot)
		}
	}
	// The outdated mark stays when the version's column does not fit.
	m := testModel("")
	m.Update(MsgResize{80, 24})
	load(m)
	if s := screen(m); strings.Contains(s, "2.1.332") || !regexp.MustCompile(symIdle+`\s+3h 7\s+`+symOutdated).MatchString(s) {
		t.Errorf("80 columns:\n%s", s)
	}
}

func TestHelpExplainsEverySymbol(t *testing.T) {
	m := testModel("")
	m.Update(MsgResize{120, 60})
	load(m)
	press(m, '?')
	s := screen(m)
	for _, sym := range []string{symBusy, symIdle, symNone, symSuspended, symOutdated, symRemote, symLoading, "Ctrl-R", "Tab", "Esc"} {
		if !strings.Contains(s[strings.Index(s, "Keys"):], sym) {
			t.Errorf("help does not mention %q:\n%s", sym, s)
		}
	}
	// It scrolls where it does not fit, and the border says so.
	m.Update(MsgResize{90, 16})
	if s := screen(m); !strings.Contains(s, "↓") || !strings.Contains(s, "more") {
		t.Errorf("no hint that the help goes on:\n%s", s)
	}
	press(m, term.KeyEnd)
	if s := screen(m); !regexp.MustCompile(`↑ \d+ more`).MatchString(s) || strings.Contains(s, "more ──────────┴") || regexp.MustCompile(`↓ \d+ more`).MatchString(s) {
		t.Errorf("at the end of the help:\n%s", s)
	}
	if press(m, term.KeyEsc); m.mode != modeMain {
		t.Error("Esc does not leave the help")
	}
}

func TestScrollHintsAreInTheBorders(t *testing.T) {
	m := testModel("")
	var list []sessions.Session
	for i := range 40 {
		list = append(list, sess("default", fmt.Sprintf("id-%d", i), sessions.Past, "", fmt.Sprintf("s%d", i), time.Duration(i)*time.Hour))
	}
	m.Update(MsgResize{120, 20})
	m.Update(MsgSessions{Profile: "default", List: list})
	lines := strip(m.View())
	if bottom := lines[len(lines)-2]; !strings.Contains(bottom, "↓ 33 more") {
		t.Errorf("bottom border: %q", bottom)
	}
	press(m, term.KeyEnter, term.KeyEnd)
	lines = strip(m.View())
	if top, bottom := lines[1], lines[len(lines)-2]; !strings.Contains(top, "↑ 33 more") || strings.Contains(bottom, "more") {
		t.Errorf("borders at the end: %q / %q", top, bottom)
	}
}

func TestABadProfileNameKeepsThePrompt(t *testing.T) {
	m := testModel("")
	m.CheckName = func(name string) string {
		if strings.Contains(name, " ") {
			return "invalid profile name"
		}
		return ""
	}
	act := press(m, '+', "a b", term.KeyEnter)
	if act.Kind != ActNone || m.mode != modeName || m.input.String() != "a b" {
		t.Fatalf("a refused name left the prompt: %+v mode %d input %q", act, m.mode, m.input.String())
	}
	if s := screen(m); !strings.Contains(s, "a b█") || !strings.Contains(s, "invalid profile name") {
		t.Errorf("the reason is not shown beside the name:\n%s", s)
	}
	if act := press(m, term.KeyBackspace, term.KeyBackspace, "bc", term.KeyEnter); act.Kind != ActNewProfile || act.Name != "abc" {
		t.Errorf("after correcting it: %+v", act)
	}
}

func TestChooserHomeAndEnd(t *testing.T) {
	m := testModel("")
	load(m)
	press(m, 'c', term.KeyEnd)
	if m.csel != len(m.Chromes)-1 {
		t.Errorf("End: %d", m.csel)
	}
	if press(m, term.KeyHome); m.csel != 0 {
		t.Errorf("Home: %d", m.csel)
	}
}

func TestTheMarkShowsWhereEnterWillLand(t *testing.T) {
	m := testModel("profile:default")
	m.LastDid["profile:default"] = DoResume
	load(m)
	// Still in the left pane: the mark is on the session Enter Enter
	// resumes, not on New session.
	s := screen(m)
	if !regexp.MustCompile(symCursor+` `+symNone+`.*yesterday's work`).MatchString(s) || strings.Contains(s, symCursor+" n  New session") {
		t.Errorf("the mark is not on the session to resume:\n%s", s)
	}
}

func TestTabMovesNothingInTheHeader(t *testing.T) {
	m := testModel("")
	load(m)
	_, before := position(strip(m.View()), "launch in:")
	press(m, term.KeyTab)
	if _, after := position(strip(m.View()), "launch in:"); after != before || before < 0 {
		t.Errorf("\"launch in:\" moved from column %d to %d", before, after)
	}
}

func TestATooSmallTerminalTakesNoKeysButQuit(t *testing.T) {
	m := testModel("")
	load(m)
	m.Update(MsgResize{60, 12})
	if act := press(m, '1', term.KeyDown, term.KeyEnter, 'n', term.KeyEnter); act.Kind != ActNone || m.focus != focusLeft {
		t.Errorf("keys acted on a screen that shows nothing: %+v", act)
	}
	if act := press(m, 'q'); act.Kind != ActQuit {
		t.Errorf("q: %+v", act)
	}
}

func TestEnterOnAFilterThatMatchesNothingDoesNothing(t *testing.T) {
	m := testModel("")
	load(m)
	if act := press(m, '/', "zzz", term.KeyEnter, term.KeyEnter); act.Kind != ActNone || m.mode != modeFilter {
		t.Errorf("Enter with no match: %+v, mode %d", act, m.mode)
	}
	if press(m, term.KeyEsc); m.mode != modeMain || m.filter != "" {
		t.Errorf("Esc: mode %d filter %q", m.mode, m.filter)
	}
}

// What a registry file, a transcript or tmux says is drawn, never obeyed:
// the only escape sequences on the screen are the picker's own colours.
func TestNoControlSequenceFromDataReachesTheScreen(t *testing.T) {
	evil := "\x1b]0;owned\x07\x1b[2J"
	m := testModel("default")
	s := sess("default", "id-evil", sessions.Running, "busy"+evil, "label"+evil, time.Minute)
	s.Version, s.Cwd = "2.1"+evil, "/home/u/"+evil
	s.Tmux.Session, s.Tmux.WindowName = "main"+evil, "win"+evil
	m.Update(MsgSessions{Profile: "default", List: []sessions.Session{s}})
	m.Update(MsgInventory{Profile: "default", Inv: inventory.Inventory{
		Plugins: []inventory.Plugin{{ID: "plug" + evil, State: inventory.Enabled, Installed: true}},
		Skills:  []string{"skill" + evil}, Marketplaces: []string{"market" + evil},
		MCP: []inventory.MCP{{Name: "mcp" + evil, Type: "stdio" + evil}}, Notes: []string{"note" + evil}}})
	check := func(what string) {
		t.Helper()
		for _, w := range []int{72, 80, 120, 160} {
			m.Update(MsgResize{w, 30})
			for _, l := range m.View() {
				if strings.ContainsAny(l, "\x07") || strings.Contains(l, "\x1b]") || strings.Contains(l, "\x1b[2J") {
					t.Fatalf("%s at %d columns: a control sequence from the data is on the screen: %q", what, w, l)
				}
			}
		}
	}
	check("sessions")
	m.Update(term.Key{Type: term.KeyRune, Rune: 'p'})
	if m.mode != modeInventory {
		t.Fatal("p did not open the inventory")
	}
	check("inventory")
}

// After a reload, what the load before still sends is older than what is
// shown: it is dropped.
func TestAnEarlierLoadIsNotListenedTo(t *testing.T) {
	m := testModel("default")
	m.Update(MsgLoad{Load: 0, Msg: MsgSessions{Profile: "default", List: defaultList()}})
	if len(m.lists["default"]) != len(defaultList()) {
		t.Fatal("the first load's sessions were not taken")
	}
	m.Load++
	fresh := []sessions.Session{sess("default", "id-new", sessions.Running, "idle", "fresh", time.Minute)}
	m.Update(MsgLoad{Load: 1, Msg: MsgSessions{Profile: "default", List: fresh}})
	m.Update(MsgLoad{Load: 0, Msg: MsgSessions{Profile: "default", List: defaultList()}})
	m.Update(MsgLoad{Load: 0, Msg: MsgDescribed{Profile: "default", ID: "id-new", Label: "stale"}})
	if got := m.lists["default"]; len(got) != 1 || got[0].ID != "id-new" || got[0].Label != "fresh" {
		t.Errorf("an earlier load replaced the later one's sessions: %+v", got)
	}
}

// The loader goes on reading the list it sent while the model writes
// labels into its own.
func TestTheModelKeepsItsOwnCopyOfASessionList(t *testing.T) {
	m := testModel("default")
	sent := []sessions.Session{sess("default", "id-a", sessions.Past, "", "", time.Hour)}
	m.Update(MsgSessions{Profile: "default", List: sent})
	m.Update(MsgDescribed{Profile: "default", ID: "id-a", Label: "described", Cwd: "/somewhere"})
	if m.lists["default"][0].Label != "described" {
		t.Fatal("the description was not taken")
	}
	if sent[0].Label != "" {
		t.Errorf("the model wrote into the list it was sent: %+v", sent[0])
	}
}

// With more Chromes than rows, the chooser moves so that the one Enter
// would take is on the screen, and says how many are out of sight.
func TestChromeChooserScrollsToTheSelectedOne(t *testing.T) {
	m := testModel("default")
	m.Chromes = nil
	for i := 0; i < 30; i++ {
		m.Chromes = append(m.Chromes, Chrome{Name: fmt.Sprintf("chrome-%02d", i), Kind: "account", Account: "a@example.com", Xterm: 208})
	}
	m.Update(MsgResize{100, 16})
	press(m, 'c')
	for i := 0; i < len(m.Chromes); i++ {
		s := screen(m)
		if !regexp.MustCompile(symCursor + ` ` + m.Chromes[i].Name + `\b`).MatchString(s) {
			t.Fatalf("chrome %d is selected and not on the screen:\n%s", i, s)
		}
		above, below := regexp.MustCompile(`↑ \d+ more`).MatchString(s), regexp.MustCompile(`↓ \d+ more`).MatchString(s)
		if (i == 0 && above) || (i == len(m.Chromes)-1 && below) || (i == 0 && !below) || (i == len(m.Chromes)-1 && !above) {
			t.Fatalf("at chrome %d: more above %v, more below %v:\n%s", i, above, below, s)
		}
		for _, l := range strip(m.View()) {
			if term.Width(l) != 100 {
				t.Fatalf("a line is %d columns wide, not 100: %q", term.Width(l), l)
			}
		}
		press(m, term.KeyDown)
	}
}

// A filter belongs to the profile it was typed in: Home and End leave the
// profile as the arrows do.
func TestHomeAndEndInTheLeftPaneDropTheFilter(t *testing.T) {
	for _, key := range []term.KeyType{term.KeyHome, term.KeyEnd} {
		m := testModel("default")
		load(m)
		press(m, term.KeyEnter, '/', "build", term.KeyEnter, term.KeyLeft)
		if m.filter == "" || m.focus != focusLeft {
			t.Fatalf("setup: filter %q, focus %v", m.filter, m.focus)
		}
		press(m, term.KeyDown, term.KeyUp) // away and back, to be on a row Home and End both leave
		m.filter = "build"
		press(m, key)
		if m.filter != "" {
			t.Errorf("after key %v the filter is still %q", key, m.filter)
		}
	}
}

// The cursor is on a session, not on a place in the list: when a label
// arrives that brings another session into a kept filter above it, or a
// reload lists a new session above it, Enter still resumes the one chosen.
func TestTheCursorStaysOnItsSessionWhenTheListChangesUnderIt(t *testing.T) {
	m := testModel("default")
	list := []sessions.Session{
		sess("default", "id-first", sessions.Past, "", "", time.Hour),
		sess("default", "id-chosen", sessions.Past, "", "works", 2*time.Hour),
	}
	list[0].Label, list[0].Cwd = "", "/home/u/src/other"
	m.Update(MsgSessions{Profile: "default", List: list})
	press(m, term.KeyEnter, '/', "work", term.KeyEnter)
	if got := m.cursorSession(); got != "id-chosen" {
		t.Fatalf("setup: the cursor is on %q", got)
	}
	m.Update(MsgDescribed{Profile: "default", ID: "id-first", Label: "yesterday's work"})
	if got := m.cursorSession(); got != "id-chosen" {
		t.Errorf("after a label arrived the cursor is on %q", got)
	}
	if act := press(m, term.KeyEnter, term.KeyEnter); act.Kind != ActResume || act.Session.ID != "id-chosen" {
		t.Errorf("Enter: %+v", act)
	}

	m = testModel("default")
	m.Update(MsgSessions{Profile: "default", List: list})
	press(m, term.KeyEnter, term.KeyEnd)
	if got := m.cursorSession(); got != "id-chosen" {
		t.Fatalf("setup: the cursor is on %q", got)
	}
	reloaded := append([]sessions.Session{sess("default", "id-new", sessions.Past, "", "new", time.Minute)}, list...)
	m.Update(MsgSessions{Profile: "default", List: reloaded})
	if got := m.cursorSession(); got != "id-chosen" {
		t.Errorf("after a reload the cursor is on %q", got)
	}
}

func sessionCursor(t *testing.T, m *Model, downs int) {
	t.Helper()
	press(m, term.KeyEnter)
	for range downs {
		press(m, term.KeyDown)
	}
}

// Enter on a session opens its menu; Enter on the first item is the old
// Enter.
func TestMenuEnterTwiceIsTheOldEnter(t *testing.T) {
	m := testModel("")
	load(m)
	sessionCursor(t, m, 4) // id-busy, running in tmux
	if act := press(m, term.KeyEnter); act.Kind != ActNone || m.menu == nil {
		t.Fatalf("the first Enter: %+v, menu %v", act, m.menu != nil)
	}
	if s := screen(m); !strings.Contains(s, "go to its window") || !strings.Contains(s, "needs claude-suspend") {
		t.Errorf("the menu is not drawn:\n%s", s)
	}
	checkSize(t, m, "menu open")
	if act := press(m, term.KeyEnter); act.Kind != ActGoto || act.Session.ID != "id-busy" || m.menu != nil {
		t.Errorf("Enter Enter on a running session: %+v", act)
	}
	// A past one: resume.
	m = testModel("")
	load(m)
	sessionCursor(t, m, 7)
	if act := press(m, term.KeyEnter, term.KeyEnter); act.Kind != ActResume || act.Session.ID != "id-past1" {
		t.Errorf("Enter Enter on a past session: %+v", act)
	}
	// Its letter, from the closed menu, is the same.
	m = testModel("")
	load(m)
	sessionCursor(t, m, 7)
	if act := press(m, 'r'); act.Kind != ActResume || act.Session.ID != "id-past1" {
		t.Errorf("r on a past session: %+v", act)
	}
	// Enter on the profile with resume remembered, then Enter: the cursor
	// was landed there, and the menu is not asked.
	m = testModel("")
	m.LastDid["profile:default"] = DoResume
	load(m)
	if act := press(m, term.KeyEnter, term.KeyEnter); act.Kind != ActResume || act.Session.ID != "id-past1" {
		t.Errorf("Enter Enter on a profile that is resumed: %+v", act)
	}
}

func TestMenuWhyIsNotChosen(t *testing.T) {
	m := testModel("")
	load(m)
	sessionCursor(t, m, 4)
	// z by its letter, closed menu, and by Enter in the open one.
	if act := press(m, 'z'); act.Kind != ActNone || m.note != "needs claude-suspend" {
		t.Errorf("z: %+v, note %q", act, m.note)
	}
	if act := press(m, term.KeyEnter, term.KeyDown, term.KeyDown, term.KeyDown, term.KeyDown, term.KeyEnter); act.Kind != ActNone || m.menu != nil || m.note != "needs claude-suspend" {
		t.Errorf("m from the menu: %+v, note %q (%+v)", act, m.note, m.menu)
	}
	if !strings.Contains(screen(m), "needs claude-suspend") {
		t.Errorf("the note is not shown:\n%s", screen(m))
	}
	// A suspended session's r, and a letter that is a shortcut elsewhere.
	press(m, term.KeyDown, term.KeyDown)
	if act := press(m, 'r'); act.Kind != ActResume || act.Session.State != sessions.Suspended || m.note != "" {
		t.Errorf("r on a suspended session: %+v, note %q", act, m.note)
	}
	// While the menu is open nothing else reaches the picker, and Esc closes.
	press(m, term.KeyEnter)
	if act := press(m, 'q', 'n', term.KeyLeft, '/'); act.Kind != ActNone || m.menu == nil || m.focus != focusRight || m.mode != modeMain {
		t.Errorf("a key got through: %+v", act)
	}
	press(m, term.KeyEsc)
	if m.menu != nil || m.focus != focusRight {
		t.Error("Esc did not close the menu alone")
	}
	// On an action row r is still the jump to past sessions.
	m = testModel("")
	load(m)
	if act := press(m, term.KeyEnter, 'r'); act.Kind != ActNone || m.cursorSession() != "id-past1" {
		t.Errorf("r on the profile's actions: %+v, cursor on %q", act, m.cursorSession())
	}
}

func TestMenuInThePickerFitsEachSize(t *testing.T) {
	for _, size := range [][2]int{{minW, minH}, {100, 24}, {120, 30}} {
		m := testModel("")
		load(m)
		m.Update(MsgResize{size[0], size[1]})
		sessionCursor(t, m, 4)
		before := screen(m)
		press(m, term.KeyEnter)
		checkSize(t, m, "menu")
		if s := screen(m); !strings.Contains(s, "┌") || before == s {
			t.Errorf("%v: no menu drawn:\n%s", size, s)
		}
		press(m, term.KeyEsc)
		if screen(m) != before {
			t.Errorf("%v: closing the menu did not give the screen back", size)
		}
	}
}

// Enter on a profile whose sessions load afterwards lands on the first past
// session like one loaded before: the Enter after the load resumes.
func TestLandedEnterAfterTheLoad(t *testing.T) {
	m := testModel("")
	m.LastDid["profile:default"] = DoResume
	press(m, term.KeyEnter)
	m.Update(MsgSessions{"default", defaultList()})
	if act := press(m, term.KeyEnter); act.Kind != ActResume || act.Session.ID != "id-past1" || m.menu != nil {
		t.Errorf("Enter after the load: %+v", act)
	}
}

func TestMenuClosesWhenItsSessionChanges(t *testing.T) {
	open := func() *Model {
		m := testModel("")
		load(m)
		sessionCursor(t, m, 7) // id-past1
		press(m, term.KeyEnter)
		if m.menu == nil {
			t.Fatal("no menu")
		}
		return m
	}
	// Gone from the list.
	m := open()
	m.Update(MsgSessions{"default", defaultList()[:3]})
	if m.menu != nil || m.note != "That session has ended." {
		t.Errorf("gone: menu %v note %q", m.menu != nil, m.note)
	}
	if act := press(m, term.KeyEnter); act.Kind == ActResume {
		t.Errorf("resumed what had gone: %+v", act)
	}
	// Running now: not resumed.
	m = open()
	list := defaultList()
	list[3] = sess("default", "id-past1", sessions.Running, "busy", "yesterday's work", time.Minute)
	m.Update(MsgSessions{"default", list})
	if m.menu != nil || !strings.Contains(m.note, "now running") {
		t.Errorf("running: menu %v note %q", m.menu != nil, m.note)
	}
	if act := press(m, 'r'); act.Kind == ActResume {
		t.Errorf("resumed a running session: %+v", act)
	}
}

func TestMenuClosesWhenItsSessionMovesPane(t *testing.T) {
	m := testModel("")
	load(m)
	sessionCursor(t, m, 4)
	press(m, term.KeyEnter)
	if m.menu == nil {
		t.Fatal("no menu")
	}
	moved := slices.Clone(m.lists[m.Selected()])
	moved[0].TmuxRef = "main:@9.%9"
	m.Update(MsgSessions{Profile: m.Selected(), List: moved})
	if m.menu != nil {
		t.Errorf("the menu stays open over a session in another pane")
	}
	if act := press(m, 'w'); act.Kind == ActGoto && act.Session.TmuxRef != "main:@9.%9" {
		t.Errorf("sent to the old window: %+v", act.Session)
	}
}

func TestMenuChoosesTheSessionAsItIsNow(t *testing.T) {
	m := testModel("")
	load(m)
	sessionCursor(t, m, 4)
	press(m, term.KeyEnter)
	m.menuSession.Cwd = "/stale"
	if act := press(m, term.KeyEnter); act.Kind != ActGoto || act.Session.Cwd == "/stale" {
		t.Errorf("acted on the copy taken when the menu opened: %+v", act)
	}
}

func TestPickerCanReachesTheMenu(t *testing.T) {
	m := testModel("")
	m.Can = Abilities{Suspend: true}
	load(m)
	sessionCursor(t, m, 4)
	press(m, 'z')
	if m.note == "needs claude-suspend" {
		t.Errorf("z still needs claude-suspend")
	}
}

// Review focus 5: a second action chosen while one is still running in the
// background is refused, with what runs and on what, and not queued; once
// the first has ended (MsgDone) another may start. In both screens.
func TestOneActionAtATime(t *testing.T) {
	suspend := MenuItem{Key: 'z', Label: "suspend", Kind: ActSuspend}
	restart := MenuItem{Key: 'R', Label: "restart", Kind: ActRestart}
	check := func(t *testing.T, choose func(MenuItem, string) Action, update func(any) Action, note func() string) {
		t.Helper()
		act := choose(suspend, "id-a")
		if act.Kind != ActSuspend || act.Session.ID != "id-a" || !act.Stays() || !act.Background() {
			t.Fatalf("the first action: %+v", act)
		}
		for _, id := range []string{"id-b", "id-a"} {
			if act := choose(restart, id); act.Kind != ActNone || note() != "busy: suspend on first" {
				t.Errorf("a second action on %s: %+v, note %q", id, act, note())
			}
		}
		if act := update(MsgDone{Session: "id-a", Note: "suspended first"}); act.Kind != ActRefresh || !act.Quiet || note() != "suspended first" {
			t.Errorf("MsgDone: %+v, note %q", act, note())
		}
		// Nothing was queued: the refused one is not started now.
		if act := update(MsgNote{Text: "later"}); act.Kind != ActNone {
			t.Errorf("after MsgDone: %+v", act)
		}
		if act := choose(restart, "id-b"); act.Kind != ActRestart || act.Session.ID != "id-b" || !act.Background() {
			t.Errorf("an action after the first ended: %+v", act)
		}
	}
	sessionsAB := []sessions.Session{
		sess("default", "id-a", sessions.Running, "idle", "first", time.Minute),
		sess("default", "id-b", sessions.Running, "idle", "", time.Minute),
	}
	t.Run("picker", func(t *testing.T) {
		m := testModel("")
		load(m)
		m.Update(MsgSessions{"default", sessionsAB})
		sessionCursor(t, m, 0)
		byID := func(id string) sessions.Session {
			for _, s := range sessionsAB {
				if s.ID == id {
					return s
				}
			}
			t.Fatalf("no session %s", id)
			return sessions.Session{}
		}
		check(t, func(it MenuItem, id string) Action { return m.choose(it, byID(id)) }, m.Update, func() string { return m.note })
		// The refusal is drawn on the footer.
		m.choose(restart, byID("id-a"))
		if s := screen(m); !strings.Contains(s, "busy: restart on id-b") {
			t.Errorf("the refusal is not shown:\n%s", s)
		}
	})
	t.Run("monitor", func(t *testing.T) {
		m := NewMonitor()
		m.Update(MsgResize{120, 20})
		snap := monitorSnap(2)
		snap.Sessions[0].ID, snap.Sessions[0].Label = "id-a", "first"
		snap.Sessions[1].ID, snap.Sessions[1].Label = "id-b", ""
		m.Update(MsgMonitor{Snap: snap, Full: true})
		check(t, func(it MenuItem, id string) Action { return m.choose(it, *m.sessionOf(sessions.Session{ID: id})) }, m.Update, func() string { return m.note })
		m.choose(restart, *m.sessionOf(sessions.Session{ID: "id-a"}))
		if got := stripSGR(m.View()[m.H-1]); !strings.Contains(got, "busy: restart on id-b") {
			t.Errorf("the refusal is not shown: %q", got)
		}
	})
}

// A resume of a past session still ends the picker, as it did; it is not
// an action in the background.
func TestPickerResumeOfAPastSessionEndsIt(t *testing.T) {
	m := testModel("")
	load(m)
	sessionCursor(t, m, 7)
	if act := press(m, 'r'); act.Kind != ActResume || act.Stays() || act.Background() {
		t.Errorf("r on a past session: %+v", act)
	}
}

// z on a running session in the picker is the suspend action, in the
// background, and not on a reserved profile's session.
func TestPickerZSuspends(t *testing.T) {
	m := testModel("")
	m.Can = Abilities{Suspend: true}
	load(m)
	sessionCursor(t, m, 4)
	act := press(m, 'z')
	if act.Kind != ActSuspend || !act.Background() || act.Session.ID == "" {
		t.Errorf("z: %+v", act)
	}
}

func TestPickerReservedRefusesSessionActions(t *testing.T) {
	m := onReserved(t)
	m.Can = Abilities{Suspend: true}
	sessionCursor(t, m, 4)
	for _, k := range []rune{'z', 'R'} {
		m.note = ""
		if act := press(m, k); act.Kind != ActNone || !strings.Contains(m.note, ReservedNote) {
			t.Errorf("%c on a reserved profile: %+v, note %q", k, act, m.note)
		}
	}
}

// A pasted key is no key in the picker: a pasted zq neither suspends nor
// quits, menu or not. The filter and a new profile's name take a paste.
func TestPickerTakesNoPastedKey(t *testing.T) {
	m := testModel("")
	m.Can = Abilities{Suspend: true}
	load(m)
	sessionCursor(t, m, 4)
	pasted := func(r rune) term.Key { return term.Key{Type: term.KeyRune, Rune: r, Paste: true} }
	for _, keys := range [][]term.Key{{pasted('z'), pasted('q')}, {{Type: term.KeyEnter}, pasted('z'), pasted('q')}} {
		for _, k := range keys {
			if act := m.Update(k); act.Kind != ActNone {
				t.Errorf("%+v: %+v", k, act)
			}
		}
		m.menu = nil
	}
	if act := press(m, 'z'); act.Kind != ActSuspend {
		t.Errorf("typed z: %+v", act)
	}
	m.running = ""
	press(m, '/')
	if m.mode != modeFilter {
		t.Fatalf("mode %v", m.mode)
	}
	m.Update(pasted('z'))
	m.Update(pasted('q'))
	if m.filter != "zq" {
		t.Errorf("the pasted filter: %q", m.filter)
	}
}

// One session open in two terminals is two entries with one ID. The menu
// opened on the second acts on the second, with its PID and its pane.
func TestPickerMenuActsOnItsOwnProcess(t *testing.T) {
	m := testModel("")
	m.Can = Abilities{Suspend: true}
	load(m)
	list := defaultList()
	twin := list[0]
	twin.PID, twin.Tmux = 4343, &tmux.Pane{Socket: "/sock", Session: "main", WindowID: "@6", WindowIndex: "6", PaneID: "%6"}
	list = append([]sessions.Session{list[0], twin}, list[1:]...)
	m.Update(MsgSessions{"default", list})
	sessionCursor(t, m, 5) // the second id-busy
	press(m, term.KeyEnter)
	if m.menu == nil {
		t.Fatal("no menu")
	}
	act := press(m, 'z')
	if act.Kind != ActSuspend || act.Session.PID != 4343 || act.Session.Tmux == nil || act.Session.Tmux.PaneID != "%6" {
		t.Errorf("z from the menu of the second: %+v", act)
	}
}

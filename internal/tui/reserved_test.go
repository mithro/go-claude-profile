package tui

import (
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/mithro/go-claude-profile/internal/inventory"
	"github.com/mithro/go-claude-profile/internal/sessions"
	"github.com/mithro/go-claude-profile/internal/term"
)

// The profile reserved for Claude Desktop has a row like any other: it can
// be looked at, and nothing is started, resumed or changed from it.

func reservedRows(reserved bool) []Row {
	return []Row{
		{Kind: RowHeading, Text: "a@example.com", Account: "a@example.com", Xterm: 208},
		{Kind: RowProfile, Profile: "default", Account: "a@example.com", Xterm: 208, Reserved: reserved},
		{Kind: RowConfig, Profile: "default", Config: "claude-d", Account: "a@example.com", Xterm: 208, Reserved: reserved},
		{Kind: RowProfile, Profile: "a", Account: "a@example.com", Xterm: 208},
		{Kind: RowNew, Account: "a@example.com", Xterm: 208},
		{Kind: RowHeading, Text: "b@example.com", Account: "b@example.com", Xterm: 141},
		{Kind: RowProfile, Profile: "b", Account: "b@example.com", Xterm: 141},
		{Kind: RowNew, Account: "b@example.com", Xterm: 141},
		{Kind: RowHeading, Text: "not logged in"},
		{Kind: RowNew},
	}
}

// reservedModel is three profiles, default (reserved when reserved is true,
// with a config of it), a and b, with everything loaded: default has
// defaultList's sessions.
func reservedModel(last string, reserved bool) *Model {
	profiles := map[string]Profile{
		"default": {Name: "default", Dir: "/home/u/.claude", Account: "a@example.com", Xterm: 208, Chromes: []string{"chrome-a", "disc"}},
		"a":       {Name: "a", Dir: "/home/u/.claude-a", Account: "a@example.com", Xterm: 208},
		"b":       {Name: "b", Dir: "/home/u/.claude-b", Account: "b@example.com", Xterm: 141},
	}
	m := New(reservedRows(reserved), profiles, last)
	m.Home, m.InTmux, m.TmuxSession, m.Colour = "/home/u", true, "main", true
	m.Now = func() time.Time { return now }
	m.Chromes = []Chrome{{Name: "chrome-a", Kind: "account", Account: "a@example.com", Xterm: 208},
		{Name: "disc", Kind: "purpose", Account: "a@example.com", Xterm: 99}}
	m.Update(MsgResize{120, 30})
	list := defaultList()
	m.Update(MsgSnapshot{sessions.Snapshot{Live: []sessions.Session{list[0], list[1]}, Suspended: []sessions.Session{list[2]}}})
	m.Update(MsgInstalled{"2.1.337"})
	m.Update(MsgSessions{"default", list})
	m.Update(MsgSessions{"a", []sessions.Session{sess("a", "id-a-past", sessions.Past, "", "a's work", 30*time.Hour)}})
	m.Update(MsgSessions{"b", nil})
	for _, p := range []string{"default", "a", "b"} {
		m.Update(MsgInventory{p, inventory.Inventory{Settings: "/home/u/.claude/settings.json", SettingsExists: true, RemoteControl: "on",
			Plugins: []inventory.Plugin{{ID: "a@m", State: inventory.Enabled, Installed: true, Version: "1.0"}}}})
	}
	m.Update(MsgChromes{map[string]bool{"chrome-a": true}})
	return m
}

// onReserved is a loaded model with the cursor on the reserved profile's
// row, which is not where it starts.
func onReserved(t *testing.T) *Model {
	t.Helper()
	m := reservedModel("", true)
	press(m, term.KeyHome)
	if m.Selected() != "default" || !m.row().Reserved || m.row().Kind != RowProfile {
		t.Fatalf("Home did not reach the reserved row: %+v", m.row())
	}
	return m
}

const reservedNoteText = "default is reserved for Claude Desktop: nothing is started or changed in it."

// wantRefused checks a key did nothing but say why.
func wantRefused(t *testing.T, m *Model, what string, act Action) {
	t.Helper()
	if act.Kind != ActNone || act != (Action{}) {
		t.Errorf("%s: did %+v, want nothing", what, act)
	}
	if m.note != reservedNoteText {
		t.Errorf("%s: note %q, want %q", what, m.note, reservedNoteText)
	}
	if s := screen(m); !strings.Contains(s, reservedNoteText) {
		t.Errorf("%s: the note is not on the screen:\n%s", what, s)
	}
	if m.mode != modeMain {
		t.Errorf("%s: left the main view (mode %v)", what, m.mode)
	}
	checkSize(t, m, what)
}

func TestReservedProfileShortcutsDoNothing(t *testing.T) {
	for _, key := range []rune{'n', 'N', 'r', 's', 'c'} {
		// From the left pane, and from inside the profile.
		for _, inside := range []bool{false, true} {
			what := fmt.Sprintf("%c (inside %v)", key, inside)
			m := onReserved(t)
			if inside {
				press(m, term.KeyEnter)
			}
			wantRefused(t, m, what, press(m, key))
			if strings.Contains(screen(m), "default: default Chrome") {
				t.Errorf("%s: the Chrome chooser opened", what)
			}
			// The same key on a profile that is not reserved does its work:
			// the refusal is the reserved row's.
			press(m, term.KeyEsc, '1')
			if m.Selected() != "a" {
				t.Fatalf("%s: 1 selected %q", what, m.Selected())
			}
			act := press(m, key)
			switch key {
			case 'n', 'N':
				if act.Kind != ActLaunch || act.Profile != "a" {
					t.Errorf("%s on a: %+v", what, act)
				}
			case 's':
				if act.Kind != ActSettings || act.Profile != "a" {
					t.Errorf("%s on a: %+v", what, act)
				}
			case 'c':
				if !strings.Contains(screen(m), "a: default Chrome") {
					t.Errorf("%s on a: no Chrome chooser:\n%s", what, screen(m))
				}
			case 'r':
				if act := press(m, term.KeyEnter); act.Kind != ActResume || act.Session.ID != "id-a-past" {
					t.Errorf("%s Enter on a: %+v", what, act)
				}
			}
			if m.note == reservedNoteText {
				t.Errorf("%s on a: the reserved note is shown", what)
			}
		}
	}
	// A config of the reserved profile is reserved with it.
	m := reservedModel("", true)
	press(m, term.KeyHome, term.KeyDown)
	if r := m.row(); r.Kind != RowConfig || r.Config != "claude-d" {
		t.Fatalf("not on the config: %+v", r)
	}
	for _, key := range []rune{'n', 'N'} {
		if act := press(m, key); act != (Action{}) || m.note != reservedNoteText {
			t.Errorf("%c on the reserved profile's config: %+v, note %q", key, act, m.note)
		}
	}
	if act := press(m, term.KeyEnter, term.KeyEnter); act != (Action{}) || m.note != reservedNoteText {
		t.Errorf("Enter Enter on the reserved profile's config: %+v, note %q", act, m.note)
	}
}

func TestReservedProfileEnterDoesNothingButGoto(t *testing.T) {
	// Inside the profile: New session, Settings, Chrome, Plugins, then the
	// sessions: busy, idle, suspended, past, past.
	for i, what := range []string{"New session", "Settings", "Chrome"} {
		m := onReserved(t)
		press(m, term.KeyEnter)
		for range i {
			press(m, term.KeyDown)
		}
		wantRefused(t, m, "Enter on "+what, press(m, term.KeyEnter))
		// The control: the same row of a profile that is not reserved.
		c := reservedModel("", false)
		press(c, term.KeyHome, term.KeyEnter)
		for range i {
			press(c, term.KeyDown)
		}
		act := press(c, term.KeyEnter)
		switch what {
		case "New session":
			if act.Kind != ActLaunch || act.Profile != "default" {
				t.Errorf("not reserved, Enter on %s: %+v", what, act)
			}
		case "Settings":
			if act.Kind != ActSettings || act.Profile != "default" {
				t.Errorf("not reserved, Enter on %s: %+v", what, act)
			}
		case "Chrome":
			if c.mode != modeChrome {
				t.Errorf("not reserved, Enter on %s: no chooser", what)
			}
		}
	}

	m := onReserved(t)
	press(m, term.KeyEnter, term.KeyDown, term.KeyDown, term.KeyDown, term.KeyDown)
	// A running session's window can be gone to, and a suspended one's.
	if act := press(m, term.KeyEnter); act.Kind != ActGoto || act.Session.ID != "id-busy" || act.Session.Tmux == nil || act.Profile != "default" {
		t.Errorf("a running session: %+v", act)
	}
	press(m, term.KeyDown, term.KeyDown)
	if act := press(m, term.KeyEnter); act.Kind != ActGoto || act.Session.ID != "id-susp" {
		t.Errorf("a suspended session: %+v", act)
	}
	// A past session is not resumed.
	press(m, term.KeyDown)
	wantRefused(t, m, "Enter on a past session", press(m, term.KeyEnter))
	press(m, term.KeyEnd)
	wantRefused(t, m, "Enter on the last past session", press(m, term.KeyEnter))

	// Enter Enter, which repeats the last use: a new session, or a resume.
	m = onReserved(t)
	if act := press(m, term.KeyEnter); act != (Action{}) {
		t.Fatalf("the first Enter did %+v", act)
	}
	wantRefused(t, m, "Enter Enter", press(m, term.KeyEnter))
	m = reservedModel("", true)
	m.LastDid["profile:default"] = DoResume
	press(m, term.KeyHome, term.KeyEnter)
	wantRefused(t, m, "Enter Enter after a resume", press(m, term.KeyEnter))
}

func TestReservedProfileCanStillBeLookedAt(t *testing.T) {
	// p opens the inventory, and Enter on its row does.
	for name, keys := range map[string][]any{
		"p":                {'p'},
		"p inside":         {term.KeyEnter, 'p'},
		"Enter on its row": {term.KeyEnter, term.KeyDown, term.KeyDown, term.KeyDown, term.KeyEnter},
	} {
		m := onReserved(t)
		if act := press(m, keys...); act != (Action{}) {
			t.Errorf("%s: %+v", name, act)
		}
		if s := screen(m); m.mode != modeInventory || !strings.Contains(s, "default: plugins, skills, MCP servers") || !strings.Contains(s, "a@m") {
			t.Errorf("%s: no inventory:\n%s", name, s)
		}
		checkSize(t, m, name)
		// Its settings are not opened from there either.
		if act := press(m, 's'); act != (Action{}) || m.note != reservedNoteText {
			t.Errorf("%s, s in the inventory: %+v, note %q", name, act, m.note)
		}
		press(m, term.KeyEsc)
		if m.mode != modeMain || m.Selected() != "default" {
			t.Errorf("%s: Esc did not return to the profile", name)
		}
	}
	// The filter works.
	m := onReserved(t)
	press(m, '/', "WORK")
	if s := screen(m); !strings.Contains(s, "Filter sessions: WORK") || !strings.Contains(s, "session  (2) /WORK") || strings.Contains(s, "building") {
		t.Errorf("filtering:\n%s", s)
	}
	checkSize(t, m, "filter")
	// Moving works, onto it and off it, and R reloads.
	m = onReserved(t)
	press(m, term.KeyDown, term.KeyDown)
	if m.Selected() != "a" {
		t.Errorf("Down Down from default is on %q", m.Selected())
	}
	press(m, term.KeyUp, term.KeyUp)
	if m.Selected() != "default" || m.row().Kind != RowProfile {
		t.Errorf("Up Up is on %+v", m.row())
	}
	if act := press(m, 'q'); act.Kind != ActQuit {
		t.Errorf("q on the reserved row: %+v", act)
	}
}

// The digits count the profiles that can be started in.
func TestDigitsSkipTheReservedProfile(t *testing.T) {
	for digit, want := range map[rune]string{'1': "a", '2': "b"} {
		m := onReserved(t)
		press(m, digit)
		if m.Selected() != want {
			t.Errorf("%c selected %q, want %q", digit, m.Selected(), want)
		}
		if act := press(m, 'n'); act.Kind != ActLaunch || act.Profile != want {
			t.Errorf("%c n: %+v", digit, act)
		}
	}
	m := onReserved(t)
	press(m, '3')
	if m.Selected() != "default" || !strings.Contains(screen(m), "There is no profile 3.") {
		t.Errorf("3 selected %q:\n%s", m.Selected(), screen(m))
	}
	// Not reserved, the same rows count from default.
	for digit, want := range map[rune]string{'1': "default", '2': "a", '3': "b"} {
		m := reservedModel("", false)
		press(m, digit)
		if m.Selected() != want {
			t.Errorf("not reserved: %c selected %q, want %q", digit, m.Selected(), want)
		}
	}
}

// The reserved row is drawn without a digit, in the same columns as any
// other row, and says why nothing starts there.
func TestReservedProfileIsDrawnWithoutADigit(t *testing.T) {
	m := reservedModel("", true)
	lines := strip(m.View())
	s := strings.Join(lines, "\n")
	for _, want := range []string{`(?m)^\s{3}default\s+` + symBusy + `2\s+` + symSuspended + `1`, `(?m)^` + symCursor + `1 a\s`, `(?m)^ 2 b\s`} {
		if !regexp.MustCompile(want).MatchString(s) {
			t.Errorf("missing %q in:\n%s", want, s)
		}
	}
	if regexp.MustCompile(`\d default`).MatchString(s) {
		t.Errorf("a digit beside the reserved profile:\n%s", s)
	}

	// Reserved or not, everything is where it was: only the digits differ.
	plainModel := reservedModel("profile:a", false)
	plain := strip(plainModel.View())
	if len(plain) != len(lines) {
		t.Fatalf("%d lines reserved, %d not", len(lines), len(plain))
	}
	for _, anchor := range []string{"claude-profile", "a@example.com", "default", "claude-d (config)", "+ new profile", "b@example.com",
		"New session", "Settings", "Chrome", "Plugins, skills, MCPs", "Remote control", "state", "session", "launch in:", "a's work"} {
		r1, c1 := position(lines, anchor)
		r2, c2 := position(plain, anchor)
		if r1 < 0 || r1 != r2 || c1 != c2 {
			t.Errorf("%q is at %d,%d reserved and %d,%d not", anchor, r1, c1, r2, c2)
		}
	}
	row, _ := position(lines, "default")
	if got, want := term.Width(lines[row]), term.Width(plain[row]); got != want || got != m.W {
		t.Errorf("the reserved row is %d columns, %d when not reserved, of %d", got, want, m.W)
	}
	if want := strings.Replace(plain[row], "1 default", "  default", 1); lines[row] != want {
		t.Errorf("the reserved row:\n got %q\nwant %q", lines[row], want)
	}

	// On the row, the right pane and the footer say it is reserved.
	press(m, term.KeyHome)
	s = screen(m)
	if !regexp.MustCompile(`New session\s+not here: reserved for Claude Desktop`).MatchString(s) || !strings.Contains(s, " Reserved for Claude Desktop") {
		t.Errorf("on the reserved row:\n%s", s)
	}
	press(plainModel, term.KeyHome)
	if s := screen(plainModel); strings.Contains(s, "eserved for Claude Desktop") {
		t.Errorf("a profile that is not reserved is said to be:\n%s", s)
	}

	// Every line is the terminal's width, at every size and in every view
	// reached from the reserved row.
	for _, size := range [][2]int{{72, 14}, {80, 24}, {110, 30}, {200, 60}} {
		m := reservedModel("", true)
		m.Update(MsgResize{size[0], size[1]})
		what := fmt.Sprintf("%dx%d", size[0], size[1])
		checkSize(t, m, what)
		press(m, term.KeyHome)
		checkSize(t, m, what+" on the reserved row")
		press(m, 'n')
		checkSize(t, m, what+" refused")
		press(m, term.KeyEnter, term.KeyDown, term.KeyDown, term.KeyDown, term.KeyDown, term.KeyDown, term.KeyDown, term.KeyDown, term.KeyEnter)
		checkSize(t, m, what+" a past session refused")
		press(m, 'p')
		checkSize(t, m, what+" inventory")
		press(m, term.KeyEsc, '/', "past")
		checkSize(t, m, what+" filter")
		press(m, term.KeyEsc, term.KeyEsc, '?')
		checkSize(t, m, what+" help")
	}
}

func TestNewDoesNotStartOnTheReservedProfile(t *testing.T) {
	for last, want := range map[string]string{
		"":                  "profile:a", // not the first row, which is reserved
		"profile:gone":      "profile:a",
		"profile:default":   "profile:a", // remembered from before it was reserved
		"config:claude-d":   "profile:a",
		"profile:b":         "profile:b",
		"new:b@example.com": "new:b@example.com",
	} {
		m := New(reservedRows(true), nil, last)
		if got := m.row().Key(); got != want || m.row().Reserved {
			t.Errorf("last %q: starts on %q, want %q", last, got, want)
		}
	}
	// Not reserved, the first row and a remembered default are where it
	// starts.
	for last, want := range map[string]string{"": "profile:default", "profile:default": "profile:default", "config:claude-d": "config:claude-d"} {
		if got := New(reservedRows(false), nil, last).row().Key(); got != want {
			t.Errorf("not reserved, last %q: starts on %q, want %q", last, got, want)
		}
	}
	// The first row to start in may be a config.
	rows := []Row{
		{Kind: RowHeading, Text: "a@example.com"},
		{Kind: RowProfile, Profile: "default", Reserved: true},
		{Kind: RowNew, Account: "a@example.com"},
		{Kind: RowHeading, Text: "b@example.com"},
		{Kind: RowProfile, Profile: "b"},
	}
	if got := New(rows, nil, "").row().Key(); got != "profile:b" {
		t.Errorf("starts on %q, want the first profile that is not reserved", got)
	}

	// With the reserved profile alone there is nowhere else to start: the
	// picker still opens, on it, and starts nothing.
	for _, last := range []string{"", "profile:default"} {
		rows := []Row{
			{Kind: RowHeading, Text: "a@example.com", Account: "a@example.com"},
			{Kind: RowProfile, Profile: "default", Account: "a@example.com", Reserved: true},
			{Kind: RowNew, Account: "a@example.com"},
			{Kind: RowHeading, Text: "not logged in"},
			{Kind: RowNew},
		}
		m := New(rows, map[string]Profile{"default": {Name: "default", Dir: "/home/u/.claude", Account: "a@example.com"}}, last)
		if m == nil || m.row().Kind == RowHeading {
			t.Fatalf("last %q: no row selected: %+v", last, m)
		}
		if got := m.row().Key(); got != "profile:default" {
			t.Errorf("last %q: starts on %q", last, got)
		}
		m.Update(MsgResize{100, 30})
		checkSize(t, m, "only the reserved profile")
		if s := screen(m); regexp.MustCompile(`\d default`).MatchString(s) {
			t.Errorf("a digit beside the reserved profile:\n%s", s)
		}
		for _, keys := range [][]any{{'n'}, {term.KeyEnter, term.KeyEnter}, {'1'}, {'1', 'n'}} {
			if act := press(m, keys...); act != (Action{}) {
				t.Errorf("last %q, %v: %+v", last, keys, act)
			}
			press(m, term.KeyEsc)
			if m.Selected() != "default" {
				// Esc on the left quits; the model is still whole.
				t.Fatalf("last %q, %v: on %+v", last, keys, m.row())
			}
		}
		// The new-profile row below it works.
		press(m, term.KeyDown, term.KeyEnter, "fresh")
		if act := press(m, term.KeyEnter); act.Kind != ActNewProfile || act.Name != "fresh" {
			t.Errorf("last %q: + new profile: %+v", last, act)
		}
	}
}

package tui

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/mithro/go-claude-profile/internal/sessions"
	"github.com/mithro/go-claude-profile/internal/term"
)

// Issue #68: the profile reserved for Claude Desktop in a section of its
// own, first; and each account's own profile (named as the account) first
// in its account, marked, and shown with "+ create" where there is none.

const desktopHeading = "Claude Desktop (~/.claude)"

func ownRows() []Row {
	return []Row{
		{Kind: RowHeading, Text: desktopHeading},
		{Kind: RowProfile, Profile: "default", Account: "me@example.com", Xterm: 208, Reserved: true},
		{Kind: RowInfo, Text: "as me@example.com", Account: "me@example.com", Xterm: 208},
		{Kind: RowHeading, Text: "me@example.com", Account: "me@example.com", Xterm: 208},
		{Kind: RowMake, Profile: "me@example.com", Account: "me@example.com", Xterm: 208},
		{Kind: RowProfile, Profile: "side", Account: "me@example.com", Xterm: 208},
		{Kind: RowNew, Account: "me@example.com", Xterm: 208},
		{Kind: RowHeading, Text: "me@example.org", Account: "me@example.org", Xterm: 141},
		{Kind: RowProfile, Profile: "me@example.org", Account: "me@example.org", Xterm: 141, Own: true},
		{Kind: RowProfile, Profile: "work", Account: "me@example.org", Xterm: 141},
		{Kind: RowNew, Account: "me@example.org", Xterm: 141},
		{Kind: RowHeading, Text: "not logged in"},
		{Kind: RowNew},
	}
}

func ownModel(last string) *Model {
	profiles := map[string]Profile{
		"default":        {Name: "default", Dir: "/home/u/.claude", Account: "me@example.com", Xterm: 208},
		"side":           {Name: "side", Dir: "/home/u/.claude-side", Account: "me@example.com", Xterm: 208},
		"me@example.org": {Name: "me@example.org", Dir: "/home/u/.claude-me@example.org", Account: "me@example.org", Xterm: 141},
		"work":           {Name: "work", Dir: "/home/u/.claude-work", Account: "me@example.org", Xterm: 141},
	}
	m := New(ownRows(), profiles, last)
	m.Home, m.InTmux, m.TmuxSession, m.Colour = "/home/u", true, "main", true
	m.Now = func() time.Time { return now }
	m.Configs = []Config{{Name: "default"}, {Name: "clean"}, {Name: "me@example.com"}}
	m.StartConfig = func(name, account string) string {
		if account == "me@example.com" {
			return "me@example.com"
		}
		return "default"
	}
	m.Update(MsgResize{120, 30})
	return m
}

func ownLoad(m *Model) {
	list := defaultList()
	m.Update(MsgSnapshot{sessions.Snapshot{Live: []sessions.Session{list[0], list[1]}}})
	m.Update(MsgInstalled{"2.1.337"})
	for _, p := range []string{"default", "side", "me@example.org", "work"} {
		m.Update(MsgSessions{p, nil})
	}
	m.Update(MsgSessions{"default", list})
}

// leftOf is the left pane of every line of the screen.
func leftOf(m *Model) []string {
	var out []string
	for _, l := range strip(m.View()) {
		r := []rune(l)
		out = append(out, string(r[:m.leftW()]))
	}
	return out
}

// runeIndex is the column of text in l, for a line of one-column
// characters; -1 when it is not there.
func runeIndex(l, text string) int {
	i := strings.Index(l, text)
	if i < 0 {
		return -1
	}
	return len([]rune(l[:i]))
}

// lineIn is the first line of lines that holds text, or "".
func lineIn(lines []string, text string) string {
	for _, l := range lines {
		if strings.Contains(l, text) {
			return l
		}
	}
	return ""
}

func TestDesktopIsFirstUnderItsOwnHeading(t *testing.T) {
	m := ownModel("")
	left := leftOf(m)
	// Line 0 is the header, line 1 the border.
	want := []string{
		" " + desktopHeading,
		"   default",
		"   as me@example.com",
		" me@example.com",
		"  " + symOwn + "me@example.com",
		" 1 side",
		"   + new profile",
		" me@example.org",
		" 2" + symOwn + "me@example.org",
		" 3 work",
	}
	for i, w := range want {
		// The first column is the cursor's.
		if got := left[2+i]; !strings.HasPrefix(string([]rune(got)[1:]), w[1:]) {
			t.Errorf("left line %d = %q, want it to start %q", i, got, w)
		}
	}
	checkSize(t, m, "own rows")
}

// The row of an account's own profile with no profile yet says "+ create" in the cells
// where a profile has its counts, at the same columns, loaded or not.
func TestTheRowToCreateHasTheCountsWidth(t *testing.T) {
	for _, w := range []int{100, 120} {
		m := ownModel("")
		m.Update(MsgResize{w, 30})
		before := leftOf(m)
		ownLoad(m)
		after := leftOf(m)
		make := lineIn(after, "+ create")
		side := lineIn(after, " side")
		if make == "" || side == "" {
			t.Fatalf("%d: no row to create, or no side:\n%s", w, strings.Join(after, "\n"))
		}
		if got, want := runeIndex(make, "+ create"), runeIndex(side, symNone); got != want {
			t.Errorf("%d: + create at %d, the counts at %d:\n%q\n%q", w, got, want, make, side)
		}
		if term.Width(make) != m.leftW() {
			t.Errorf("%d: the row is %d columns, want %d", w, term.Width(make), m.leftW())
		}
		if lineIn(before, "+ create") != make {
			t.Errorf("%d: the row to create changed when the data arrived:\n%q\n%q", w, lineIn(before, "+ create"), make)
		}
		// The rows keep their places when the data arrives.
		for i := range before {
			if string([]rune(before[i])[:4]) != string([]rune(after[i])[:4]) {
				t.Errorf("%d: line %d moved: %q → %q", w, i, before[i], after[i])
			}
		}
	}
}

// The cursor never starts on Claude Desktop's profile, nor on a row that
// would make a profile: on the first profile that can be started in.
func TestTheCursorStartsOnAProfileThatCanBeStartedIn(t *testing.T) {
	for _, last := range []string{"", "profile:default", "make:me@example.com", "profile:me@example.com", "profile:gone"} {
		m := ownModel(last)
		if r := m.row(); r.Kind != RowProfile || r.Reserved || r.Profile != "side" {
			t.Errorf("last %q: starts on %+v, want side", last, r)
		}
	}
	for _, last := range []string{"profile:work", "profile:me@example.org", "new:me@example.org"} {
		m := ownModel(last)
		if got := m.row().Key(); got != last {
			t.Errorf("last %q: starts on %q", last, got)
		}
	}
	// With nothing but Claude Desktop's and rows to create, it starts
	// on Claude Desktop's, as it did before with it alone: never on a row
	// that would make a profile.
	rows := []Row{ownRows()[0], ownRows()[1], ownRows()[2], ownRows()[3], ownRows()[4], ownRows()[6]}
	for _, last := range []string{"", "make:me@example.com"} {
		if r := New(rows, nil, last).row(); r.Profile != "default" {
			t.Errorf("last %q: starts on %+v, want default", last, r)
		}
	}
	rows = []Row{ownRows()[3], ownRows()[4], ownRows()[6]}
	if r := New(rows, nil, "").row(); r.Kind != RowNew {
		t.Errorf("starts on %+v, want + new profile", r)
	}
}

// ↑↓ go over the line under Claude Desktop's profile; the number keys
// count the profiles that can be started in, and nothing else.
func TestMovingAndNumbersAroundTheNewRows(t *testing.T) {
	m := ownModel("")
	var seen []string
	press(m, term.KeyHome)
	for range 12 {
		seen = append(seen, m.row().Key())
		press(m, term.KeyDown)
	}
	want := "profile:default make:me@example.com profile:side new:me@example.com profile:me@example.org profile:work new:me@example.org new: new: new: new: new:"
	if got := strings.Join(seen, " "); got != want {
		t.Errorf("down from the top:\n got %s\nwant %s", got, want)
	}
	for key, profile := range map[rune]string{'1': "side", '2': "me@example.org", '3': "work"} {
		m := ownModel("")
		press(m, key)
		if m.Selected() != profile || m.focus != focusRight {
			t.Errorf("%c: on %q (focus %d), want %s", key, m.Selected(), m.focus, profile)
		}
	}
	m = ownModel("")
	press(m, '4')
	if !strings.Contains(screen(m), "There is no profile 4.") {
		t.Errorf("4 found a profile:\n%s", screen(m))
	}
}

// Enter on the row with no profile yet creates the profile, named as the account,
// for the account, from the config StartConfig gives, and launches in it.
func TestEnterOnTheRowToCreateCreatesIt(t *testing.T) {
	m := ownModel("")
	press(m, term.KeyUp)
	if m.row().Kind != RowMake {
		t.Fatalf("not on the row to create: %+v", m.row())
	}
	s := screen(m)
	for _, want := range []string{"me@example.com: no profile yet", "config me@example.com", "claude-profile new --account me@example.com me@example.com", "Enter create it"} {
		if !strings.Contains(s, want) {
			t.Errorf("the screen lacks %q:\n%s", want, s)
		}
	}
	checkSize(t, m, "on the row to create")
	act := press(m, term.KeyEnter)
	want := Action{Kind: ActNewProfile, Account: "me@example.com", Name: "me@example.com", Config: "me@example.com", Window: Here, WindowChoice: Here}
	if !reflect.DeepEqual(act, want) {
		t.Errorf("Enter: %+v\nwant %+v", act, want)
	}
	// → and l do nothing there: only Enter creates, as on "+ new profile".
	for _, k := range []any{term.KeyRight, 'l'} {
		m = ownModel("")
		press(m, term.KeyUp)
		if act := press(m, k); act.Kind != ActNone || m.mode != modeMain || m.row().Kind != RowMake {
			t.Errorf("%v on the row to create: %+v, mode %d", k, act, m.mode)
		}
	}
	// Without configs to choose from, the config is left to new.
	m = ownModel("")
	m.Configs = nil
	press(m, term.KeyUp)
	if act := press(m, term.KeyEnter); act.Kind != ActNewProfile || act.Config != "" {
		t.Errorf("without configs: %+v", act)
	}
	// A name that cannot be made is said, and nothing is done.
	m = ownModel("")
	m.CheckName = func(name string) string { return "/home/u/.claude-" + name + " already exists and is not a profile" }
	press(m, term.KeyUp)
	if act := press(m, term.KeyEnter); act.Kind != ActNone {
		t.Errorf("refused name: %+v", act)
	}
	if s := screen(m); !strings.Contains(s, "already exists and is not a profile") {
		t.Errorf("the refusal is not said:\n%s", s)
	}
	// The keys of a profile do nothing there: it has none yet.
	for _, k := range []rune{'n', 'N', 'r', 's', 'c', 'p', '/'} {
		m = ownModel("")
		press(m, term.KeyUp)
		if act := press(m, k); act.Kind != ActNone || m.mode != modeMain {
			t.Errorf("%c on the row to create: %+v, mode %d", k, act, m.mode)
		}
	}
	// + goes to the account's "+ new profile".
	m = ownModel("")
	press(m, term.KeyUp, '+')
	if m.mode != modeName || m.row().Key() != "new:me@example.com" {
		t.Errorf("+: mode %d on %q", m.mode, m.row().Key())
	}
}

func TestTheOwnMarkIsExplained(t *testing.T) {
	m := ownModel("")
	press(m, '?', term.KeyEnd)
	var found bool
	for _, l := range strip(m.View()) {
		if strings.Contains(l, symOwn) && strings.Contains(l, "account's own profile") {
			found = true
		}
	}
	if !found {
		t.Errorf("the help does not say what %s is:\n%s", symOwn, screen(m))
	}
	checkSize(t, m, "help")
	// Not a symbol the picker had already.
	for _, s := range []string{symBusy, symIdle, symNone, symSuspended, symOutdated, symRemote, symCursor, symLoading, symGenerated} {
		if s == symOwn {
			t.Errorf("%s is already %q", symOwn, s)
		}
	}
	if term.Width(symOwn) != 1 {
		t.Errorf("%s is %d columns", symOwn, term.Width(symOwn))
	}
}

// Every size, every row: the lines are the screen's width.
func TestOwnRowsAtEverySize(t *testing.T) {
	for _, size := range [][2]int{{72, 14}, {80, 24}, {110, 30}, {200, 60}} {
		for _, loaded := range []bool{false, true} {
			m := ownModel("")
			m.Update(MsgResize{size[0], size[1]})
			if loaded {
				ownLoad(m)
			}
			press(m, term.KeyHome)
			for i := range 8 {
				checkSize(t, m, fmt.Sprintf("%dx%d loaded=%v row %d", size[0], size[1], loaded, i))
				press(m, term.KeyDown)
			}
		}
	}
}

// With no config the profile starts with, Enter on the account's own
// profile asks for one, starting on the first; Esc there goes back to the
// list, as no name was asked for.
func TestOwnProfileAsksForAConfigWhenThereIsNone(t *testing.T) {
	own := func() *Model {
		m := ownModel("")
		m.Configs = []Config{{Name: "clean"}, {Name: "lean"}}
		m.StartConfig = func(name, account string) string { return "" }
		press(m, term.KeyUp)
		return m
	}
	m := own()
	if s := screen(m); !strings.Contains(s, "choose its config") {
		t.Errorf("the pane does not say a config is asked for:\n%s", s)
	}
	if act := press(m, term.KeyEnter); act.Kind != ActNone || m.mode != modeConfig || m.ssel != 0 {
		t.Fatalf("Enter: %+v, mode %d, on %d", act, m.mode, m.ssel)
	}
	if act := press(m, term.KeyDown, term.KeyEnter); act.Kind != ActNewProfile || act.Name != "me@example.com" || act.Account != "me@example.com" || act.Config != "lean" {
		t.Errorf("Enter in the chooser: %+v", act)
	}
	m = own()
	if press(m, term.KeyEnter, term.KeyEsc); m.mode != modeMain {
		t.Errorf("Esc in the chooser: mode %d", m.mode)
	}
}

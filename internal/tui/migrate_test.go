package tui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/mithro/go-claude-profile/internal/resume"
	"github.com/mithro/go-claude-profile/internal/term"
)

// migrateModel is migrate's picker over three profiles: default
// (reserved, one session), work (three sessions, the second running) and
// other (none). given is what the command line gave.
func migrateModel(from, to string, move, copy, dryRun bool) *Migrate {
	profiles := []MigrateProfile{
		{Name: "default", Account: "a@example.com", Xterm: 208, Reserved: true},
		{Name: "work", Account: "a@example.com", Xterm: 208},
		{Name: "other", Account: "b@example.com", Xterm: 141},
	}
	sessions := map[string][]MigrateSession{
		"default": {{ID: "id-desk", Project: "-home-u-desk", ModTime: now.Add(-time.Hour), Size: "1.0 KiB"}},
		"work": {
			{ID: "id-new", Project: "-home-u-src-new", ModTime: now.Add(-time.Minute), Size: "13.0 MiB"},
			{ID: "id-run", Project: "-home-u-src-run", ModTime: now.Add(-time.Hour), Size: "2.0 KiB", State: "running",
				Blocked: "That session is running (PID 4242); exit it first."},
			{ID: "id-old", Project: "-home-u-src-old", ModTime: now.Add(-48 * time.Hour), Size: "900 B"},
		},
	}
	m := NewMigrate(profiles, sessions, from, to, move, copy, dryRun)
	m.Home, m.Colour = "/home/u", true
	m.Update(MsgResize{100, 30})
	m.Update(MsgDescribed{Profile: "work", ID: "id-new", Label: "newest", Cwd: "/home/u/src/new", Kind: resume.KindSet})
	m.Update(MsgDescribed{Profile: "work", ID: "id-run", Label: "building", Cwd: "/home/u/src/run", Kind: resume.KindGenerated})
	return m
}

func pressM(m *Migrate, keys ...any) Action {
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
		if act.Kind != ActNone {
			return act
		}
	}
	return act
}

func screenM(m *Migrate) string { return strings.Join(strip(m.View()), "\n") }

// lineWith is the first line of the screen that holds text.
func lineWith(m *Migrate, text string) string {
	for _, l := range strip(m.View()) {
		if strings.Contains(l, text) {
			return l
		}
	}
	return ""
}

func wantScreen(t *testing.T, m *Migrate, what string, wants ...string) {
	t.Helper()
	got := screenM(m)
	for _, want := range wants {
		if !strings.Contains(got, want) {
			t.Errorf("%s: the screen lacks %q:\n%s", what, want, got)
		}
	}
}

// With nothing given, everything is asked, one list after another, and
// the last answer is the go-ahead.
func TestMigrateAsksEverythingInOrder(t *testing.T) {
	m := migrateModel("", "", false, false, false)
	wantScreen(t, m, "the sources", "Migrate a session from which profile?", " ▸ default ", "a@example.com (Claude Desktop's)", "   work ", "   other ",
		"Enter choose  q quit: nothing is changed")
	if act := pressM(m, term.KeyDown, term.KeyEnter); act.Kind != ActNone {
		t.Fatalf("choosing the source: %+v", act)
	}
	wantScreen(t, m, "the sessions", "Which session of work? (newest first)", " from work", "session  (3)", " ▸ 20", "newest", "~ building", "running",
		"13.0 MiB", "~/src/new", "/ filter  ← back  q quit")
	pressM(m, term.KeyEnter)
	// Not the source, and not the reserved profile.
	wantScreen(t, m, "the destinations", "Migrate it to which profile?", " from work · session newest", " ▸ other ")
	if got := screenM(m); strings.Contains(got, "default") || strings.Contains(got, "   work ") {
		t.Errorf("the destinations offer the source or the reserved profile:\n%s", got)
	}
	pressM(m, term.KeyEnter)
	wantScreen(t, m, "the mode", "Move it there, or copy it?", " from work · session newest · to other", " ▸ Move   work no longer has it afterwards: other has it, under the same ID",
		"   Copy   work keeps it: other gets a fork of it, under a new ID")
	pressM(m, term.KeyEnter)
	wantScreen(t, m, "the go-ahead", "Move this session?", "from work · session newest · to other · move", "   id-new  newest",
		" ▸ No: change nothing", "   Yes: move it", "y yes  n no  ← back  q quit")
	if act := pressM(m, term.KeyDown, term.KeyEnter); act.Kind != ActMigrate {
		t.Fatalf("yes: %+v", act)
	}
	if from, s, to, move := m.Chosen(); from != "work" || s.ID != "id-new" || to != "other" || !move {
		t.Errorf("chosen: %s %s %s move=%v", from, s.ID, to, move)
	}
}

// What the command line gave is not asked, and is shown as decided.
func TestMigrateAsksOnlyWhatWasNotGiven(t *testing.T) {
	cases := []struct {
		what               string
		from, to           string
		move, copy, dryRun bool
		first              string // the first question
		keys               []any
		wantTo             string
		wantMove           bool
	}{
		{"everything but the session", "work", "other", false, true, false, "Which session of work?", []any{term.KeyEnter, 'y'}, "other", false},
		{"the mode", "", "", true, false, false, "Migrate a session from which profile?", []any{term.KeyDown, term.KeyEnter, term.KeyEnter, term.KeyEnter, 'y'}, "other", true},
		{"the destination", "", "other", false, false, false, "Migrate a session from which profile?", []any{term.KeyDown, term.KeyEnter, term.KeyEnter, term.KeyDown, term.KeyEnter, 'y'}, "other", false},
		{"the source", "work", "", false, false, false, "Which session of work?", []any{term.KeyEnter, term.KeyEnter, term.KeyEnter, 'y'}, "other", true},
		// A dry run changes nothing, so no go-ahead is asked for.
		{"a dry run", "work", "other", true, false, true, "Which session of work?", []any{term.KeyEnter}, "other", true},
		{"a dry run of everything", "", "", false, false, true, "Migrate a session from which profile?", []any{term.KeyDown, term.KeyEnter, term.KeyEnter, term.KeyEnter, term.KeyDown, term.KeyEnter}, "other", false},
	}
	for _, c := range cases {
		t.Run(c.what, func(t *testing.T) {
			m := migrateModel(c.from, c.to, c.move, c.copy, c.dryRun)
			wantScreen(t, m, "at the start", c.first)
			if c.dryRun {
				wantScreen(t, m, "at the start", "dry run: nothing will be changed")
			}
			// Every key but the last leaves the picker up.
			for i, k := range c.keys[:len(c.keys)-1] {
				if act := pressM(m, k); act.Kind != ActNone {
					t.Fatalf("key %d ended the picker: %+v", i, act)
				}
			}
			if act := pressM(m, c.keys[len(c.keys)-1]); act.Kind != ActMigrate {
				t.Fatalf("the last key: %+v\n%s", act, screenM(m))
			}
			if from, s, to, move := m.Chosen(); from != "work" || s.ID != "id-new" || to != c.wantTo || move != c.wantMove {
				t.Errorf("chosen: %s %s %s move=%v", from, s.ID, to, move)
			}
		})
	}
}

// A destination given on the command line is not offered as the source.
func TestMigrateDoesNotOfferTheGivenDestinationAsTheSource(t *testing.T) {
	m := migrateModel("", "work", false, true, false)
	got := screenM(m)
	if strings.Contains(got, "   work ") || !strings.Contains(got, " ▸ default ") || !strings.Contains(got, "   other ") {
		t.Errorf("the sources:\n%s", got)
	}
	wantScreen(t, m, "what is decided", " to work · copy")
}

// Leaving, at any question and by any of the keys, is a quit; so is
// anything but a yes at the go-ahead.
func TestMigrateLeavingAtAnyStepIsAQuit(t *testing.T) {
	to := map[string][]any{
		"the sources":      nil,
		"the sessions":     {term.KeyDown, term.KeyEnter},
		"the destinations": {term.KeyDown, term.KeyEnter, term.KeyEnter},
		"the mode":         {term.KeyDown, term.KeyEnter, term.KeyEnter, term.KeyEnter},
		"the go-ahead":     {term.KeyDown, term.KeyEnter, term.KeyEnter, term.KeyEnter, term.KeyEnter},
	}
	leave := map[string]any{"q": 'q', "Esc": term.KeyEsc, "Ctrl-C": term.KeyCtrlC}
	for where, keys := range to {
		for how, key := range leave {
			t.Run(where+", "+how, func(t *testing.T) {
				m := migrateModel("", "", false, false, false)
				if act := pressM(m, keys...); act.Kind != ActNone {
					t.Fatalf("getting there: %+v", act)
				}
				if act := pressM(m, key); act.Kind != ActQuit {
					t.Errorf("%+v, want a quit", act)
				}
			})
		}
	}
	for how, key := range map[string]any{"Enter on No": term.KeyEnter, "n": 'n', "End, Home, Enter": []any{term.KeyEnd, term.KeyHome, term.KeyEnter}} {
		t.Run("the go-ahead, "+how, func(t *testing.T) {
			m := migrateModel("", "", false, false, false)
			pressM(m, to["the go-ahead"]...)
			keys, ok := key.([]any)
			if !ok {
				keys = []any{key}
			}
			if act := pressM(m, keys...); act.Kind != ActQuit {
				t.Errorf("%+v, want a quit", act)
			}
		})
	}
	// Any other key at the go-ahead is no answer.
	m := migrateModel("", "", false, false, false)
	pressM(m, to["the go-ahead"]...)
	if act := pressM(m, 'x', ' ', term.KeyTab, term.KeyRight); act.Kind != ActNone {
		t.Errorf("a key that is no answer: %+v", act)
	}
}

// ← goes back to the question before, and the go-ahead starts on No
// each time it is reached.
func TestMigrateGoesBackAQuestion(t *testing.T) {
	m := migrateModel("", "", false, false, false)
	pressM(m, term.KeyLeft) // nothing before the first question
	wantScreen(t, m, "the first question", "Migrate a session from which profile?")
	pressM(m, term.KeyDown, term.KeyEnter, term.KeyEnter, term.KeyEnter, term.KeyDown, term.KeyEnter)
	wantScreen(t, m, "the go-ahead", "Copy this session?", "Yes: copy it", "work keeps it: other gets a fork of it, under a new ID.")
	pressM(m, term.KeyDown) // on Yes
	pressM(m, term.KeyLeft)
	wantScreen(t, m, "back at the mode", "Move it there, or copy it?", " ▸ Copy ")
	pressM(m, term.KeyUp, term.KeyEnter)
	wantScreen(t, m, "the go-ahead again", "Move this session?", " ▸ No: change nothing")
	pressM(m, 'h', 'h', 'h', 'h')
	wantScreen(t, m, "back at the sources", "Migrate a session from which profile?", " ▸ work ")
	// With the source given, the sessions are the first question.
	m = migrateModel("work", "", false, false, false)
	pressM(m, term.KeyEnter, term.KeyLeft, term.KeyLeft)
	wantScreen(t, m, "back at the sessions", "Which session of work?")
	if strings.Contains(screenM(m), "← back") {
		t.Errorf("back is offered at the first question:\n%s", screenM(m))
	}
}

// A row that cannot be chosen says why, and the question stays.
func TestMigrateRefusesWhatCannotBeChosen(t *testing.T) {
	m := migrateModel("", "", false, false, false)
	pressM(m, term.KeyEnd, term.KeyEnter)
	wantScreen(t, m, "a profile without sessions", "Migrate a session from which profile?", " other has no sessions.")
	pressM(m, term.KeyUp, term.KeyEnter, term.KeyDown, term.KeyEnter)
	wantScreen(t, m, "a running session", "Which session of work?", " That session is running (PID 4242); exit it first.")
	// The next key takes the note away.
	pressM(m, term.KeyDown)
	if got := screenM(m); strings.Contains(got, "exit it first") || !strings.HasPrefix(lineWith(m, "900 B"), " ▸ ") {
		t.Errorf("after the next key:\n%s", got)
	}

	// Nowhere to put a session of the only profile that is not reserved.
	alone := NewMigrate([]MigrateProfile{{Name: "default", Reserved: true}, {Name: "work"}},
		map[string][]MigrateSession{"work": {{ID: "id"}}, "default": {{ID: "id-desk"}}}, "", "", false, false, false)
	pressM(alone, term.KeyDown, term.KeyEnter)
	wantScreen(t, alone, "no destination", "Migrate a session from which profile?",
		"There is no other profile to migrate a session of work to: make one with claude-profile new NAME.")
	// From the reserved one there is: work.
	pressM(alone, term.KeyUp, term.KeyEnter)
	wantScreen(t, alone, "from the reserved profile", "Which session of default?")
}

func TestMigrateFiltersTheSessions(t *testing.T) {
	m := migrateModel("work", "other", true, false, false)
	pressM(m, '/', "BUILD")
	wantScreen(t, m, "typing", " Filter sessions: BUILD█", "session  (1) /BUILD", "~ building")
	if got := screenM(m); strings.Contains(got, "13.0 MiB") {
		t.Errorf("the filter keeps a session that does not match:\n%s", got)
	}
	// q is a letter of the filter while it is typed.
	if act := pressM(m, 'q'); act.Kind != ActNone {
		t.Fatalf("q in the filter: %+v", act)
	}
	wantScreen(t, m, "nothing matches", "no session matches /BUILDq")
	pressM(m, term.KeyEnter) // nothing to keep: still typing
	wantScreen(t, m, "nothing to keep", " Filter sessions: BUILDq█")
	pressM(m, term.KeyBackspace, term.KeyEnter)
	wantScreen(t, m, "kept", "session  (1) /BUILD", "/ filter")
	// Esc clears a kept filter before it leaves.
	if act := pressM(m, term.KeyEsc); act.Kind != ActNone {
		t.Fatalf("Esc with a filter: %+v", act)
	}
	wantScreen(t, m, "cleared", "session  (3)", "newest")
	if act := pressM(m, term.KeyEsc); act.Kind != ActQuit {
		t.Errorf("Esc without a filter: %+v", act)
	}
	// By ID and by project directory too, and Enter takes what is shown.
	m = migrateModel("work", "other", true, false, true)
	if act := pressM(m, '/', "src-old", term.KeyEnter, term.KeyEnter); act.Kind != ActMigrate {
		t.Fatalf("%+v", act)
	}
	if _, s, _, _ := m.Chosen(); s.ID != "id-old" {
		t.Errorf("chosen %s", s.ID)
	}
	// A session with nothing to call it by is named by its ID, once.
	m = migrateModel("work", "other", true, false, false)
	pressM(m, term.KeyEnd, term.KeyEnter)
	wantScreen(t, m, "the go-ahead for an untitled session", "from work · session id-old · to other · move", "   id-old  (untitled)")
}

// What a transcript says arrives after the list is drawn: its cells show
// a dim "·" until then, nothing moves, and the cursor stays on its session.
func TestMigrateLabelsArriveWithoutMovingAnything(t *testing.T) {
	m := migrateModel("work", "other", true, false, true)
	before := strip(m.View())
	row := lineWith(m, "900 B")
	if !strings.Contains(row, " · ") || strings.Contains(row, "untitled") {
		t.Fatalf("the row not yet described: %q", row)
	}
	pressM(m, '/', "old", term.KeyEnter) // the cursor is on id-old, alone
	m.Update(MsgDescribed{Profile: "work", ID: "id-new", Label: "an old one too", Cwd: "/srv/x"})
	m.Update(MsgDescribed{Profile: "work", ID: "id-old"})
	wantScreen(t, m, "after they arrived", "session  (2) /old", "an old one too", "(untitled)", "-home-u-src-old")
	if act := pressM(m, term.KeyEnter); act.Kind != ActMigrate {
		t.Fatalf("%+v", act)
	}
	if _, s, _, _ := m.Chosen(); s.ID != "id-old" {
		t.Errorf("Enter took %s, not the session the cursor was on", s.ID)
	}
	// Where each column starts does not depend on what is known.
	m = migrateModel("work", "other", true, false, true)
	m.Update(MsgDescribed{Profile: "work", ID: "id-old", Label: "x", Cwd: "/y"})
	after := strip(m.View())
	column := func(l, text string) int {
		head, _, _ := strings.Cut(l, text)
		return term.Width(head)
	}
	for i := range before {
		if column(before[i], "900 B") != column(after[i], "900 B") || column(before[i], "13.0 MiB") != column(after[i], "13.0 MiB") {
			t.Errorf("line %d moved:\n%q\n%q", i, before[i], after[i])
		}
	}
}

func TestMigrateScrollsALongList(t *testing.T) {
	var list []MigrateSession
	for i := range 100 {
		list = append(list, MigrateSession{ID: fmt.Sprintf("id-%03d", i), ModTime: now, Size: "1 B", Label: fmt.Sprintf("label-%03d", i)})
	}
	m := NewMigrate([]MigrateProfile{{Name: "work"}, {Name: "other"}}, map[string][]MigrateSession{"work": list}, "work", "other", true, false, true)
	m.Update(MsgResize{80, 14}) // six rows of sessions
	wantScreen(t, m, "the top", " ▸ ", "label-000", "label-005", "↓ 94 more")
	if strings.Contains(screenM(m), "label-006") {
		t.Errorf("more rows than fit:\n%s", screenM(m))
	}
	pressM(m, term.KeyPgDn, term.KeyPgDn)
	wantScreen(t, m, "two pages down", "label-010", "↑ 5 more", "↓ 89 more")
	pressM(m, term.KeyEnd)
	wantScreen(t, m, "the end", "label-099", "↑ 94 more")
	pressM(m, term.KeyHome, 'j', 'j', 'k')
	if act := pressM(m, term.KeyEnter); act.Kind != ActMigrate {
		t.Fatalf("%+v", act)
	}
	if _, s, _, _ := m.Chosen(); s.ID != "id-001" {
		t.Errorf("chosen %s", s.ID)
	}
}

func TestMigrateInATerminalTooSmallOnlyLeaves(t *testing.T) {
	m := migrateModel("", "", false, false, false)
	m.Update(MsgResize{60, 10})
	wantScreen(t, m, "too small", "The session picker needs 72×14; this terminal is 60×10.", "Enlarge it, or q and: claude-profile migrate --move|--copy")
	if act := pressM(m, term.KeyEnter, term.KeyDown, 'y'); act.Kind != ActNone {
		t.Errorf("a key acted on what is not shown: %+v", act)
	}
	if act := pressM(m, 'q'); act.Kind != ActQuit {
		t.Errorf("q: %+v", act)
	}
}

// Every line of every screen is exactly the terminal's width, whatever
// the names, labels and paths are made of, at every width.
func TestMigrateEveryLineIsTheTerminalsWidth(t *testing.T) {
	const (
		cjk     = "日本語のタイトル漢字"
		accents = "e\u0301a\u0308o\u0302u\u0300-"
		emoji   = "🚀👨\u200d👩\u200d👧\ufe0f✅"
		jamo    = "\u1112\u1161\u11ab\u1100\u1173\u11af"
	)
	all := cjk + accents + emoji + jamo
	build := func() *Migrate {
		profiles := []MigrateProfile{
			{Name: cjk, Account: all + "@例え.jp", Xterm: 208, Reserved: true},
			{Name: accents + emoji, Account: cjk, Xterm: 99},
			{Name: "x" + all + all, Xterm: 3},
		}
		var list []MigrateSession
		for i, text := range []string{cjk, accents, emoji, jamo, all, "x" + all, "xy" + all + all + all, "", "evil\x1b[2J\x07\r\n\u202e"} {
			s := MigrateSession{ID: fmt.Sprintf("id-%d-%s", i, text), Project: "-" + text, ModTime: now, Size: "1023.9 MiB"}
			if i%3 == 1 {
				s.State, s.Blocked = "running", "That "+all+" is running."
			}
			list = append(list, s)
		}
		m := NewMigrate(profiles, map[string][]MigrateSession{cjk: list, accents + emoji: list[:1]}, "", "", false, false, false)
		m.Home, m.Colour = "/home/u", true
		for i, s := range list {
			if i%2 == 0 {
				m.Update(MsgDescribed{Profile: cjk, ID: s.ID, Label: strings.TrimPrefix(s.Project, "-"), Cwd: "/home/u/" + s.Project + "/" + s.Project,
					Kind: []string{resume.KindSet, resume.KindGenerated}[i%4/2]})
			}
		}
		return m
	}
	steps := []struct {
		what string
		keys []any
	}{
		{"the sources", nil},
		{"a profile without sessions", []any{term.KeyEnd, term.KeyEnter}},
		{"the sessions", []any{term.KeyHome, term.KeyEnter}},
		{"a running session", []any{term.KeyDown, term.KeyEnter}},
		{"the last session", []any{term.KeyEnd}},
		{"a filter", []any{'/', "日本e\u0301🚀\u1112\u1161\u11ab"}},
		{"a filter that matches nothing", []any{"漢漢漢漢漢漢漢漢漢漢漢漢漢漢漢漢漢漢漢漢漢漢漢漢漢漢漢漢漢漢漢漢漢漢漢漢漢漢漢漢漢漢漢漢漢漢漢漢漢漢漢漢漢漢漢漢漢漢漢漢"}},
		{"the destinations", []any{term.KeyEsc, term.KeyEnd, term.KeyEnter}},
		{"the mode", []any{term.KeyDown, term.KeyEnter}},
		{"the go-ahead", []any{term.KeyDown, term.KeyEnter}},
		{"on yes", []any{term.KeyDown}},
	}
	lines := 0
	for w := minW - 2; w <= 190; w++ {
		h := []int{minH, 31, 22}[w%3]
		m := build()
		m.Update(MsgResize{w, h})
		for _, s := range steps {
			if act := pressM(m, s.keys...); act.Kind != ActNone && w >= minW {
				t.Fatalf("%dx%d, %s: the picker ended: %+v", w, h, s.what, act)
			}
			got := strip(m.View())
			if len(got) != h {
				t.Fatalf("%dx%d, %s: %d lines", w, h, s.what, len(got))
			}
			for i, l := range got {
				lines++
				if strings.ContainsAny(l, "\x1b\r\n\a\u202e") {
					t.Fatalf("%dx%d, %s: line %d holds a control character: %q", w, h, s.what, i, l)
				}
				if n := term.Width(l); n != w {
					t.Fatalf("%dx%d, %s: line %d is %d columns: %q", w, h, s.what, i, n, l)
				}
			}
		}
		if w >= minW && !strings.Contains(screenM(m), " ▸ Yes: copy it") {
			t.Fatalf("%dx%d: the steps did not reach the go-ahead:\n%s", w, h, screenM(m))
		}
	}
	if lines == 0 {
		t.Fatal("nothing was checked")
	}
}

// The cells of a session's row are where the heading says, at every width.
func TestMigrateSessionColumnsFillTheRow(t *testing.T) {
	for w := minW; w <= 250; w++ {
		c := migrateSessionCols(w)
		total := 3 + 16 + 1 + c.label + 10 + 8
		if c.cwd > 0 {
			total += 1 + c.cwd
		}
		if total != w || c.label < 20 {
			t.Errorf("width %d: %+v fills %d columns", w, c, total)
		}
	}
}

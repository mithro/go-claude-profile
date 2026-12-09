package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/mithro/go-claude-profile/internal/sessions"
	"github.com/mithro/go-claude-profile/internal/term"
	"github.com/mithro/go-claude-profile/internal/tmux"
)

// moveProfiles are migrate's list: the session's own, another logged in,
// Claude Desktop's and one logged out. Only home can take a session of
// work.
var moveProfiles = []MigrateProfile{
	{Name: "default", Account: "d@example.com", Reserved: true},
	{Name: "work", Account: "w@example.com"},
	{Name: "home", Account: "h@example.com"},
	{Name: "out"},
}

func TestMoveBoxOffersOnlyWhereItCanGo(t *testing.T) {
	s := sessions.Session{Profile: "work", ID: "id-1", Label: "one", State: sessions.Past}
	b, note := newMoveBox(s, "work", moveProfiles)
	if b == nil || len(b.dests) != 1 || b.dests[0].Name != "home" || note != "" {
		t.Fatalf("box %+v note %q", b, note)
	}
	if b, note := newMoveBox(s, "work", moveProfiles[:2]); b != nil || note == "" {
		t.Errorf("nowhere to go: box %+v note %q", b, note)
	}
	// The question; the box is as wide as its widest step, and fits.
	b.asking = true
	if q := b.Question(); q != "Move one from work to home?" {
		t.Errorf("question %q", q)
	}
	for _, w := range []int{80, 20, 6} {
		for _, l := range b.Lines(w) {
			if term.Width(l) != b.boxWidth(w) || term.Width(l) > w {
				t.Errorf("width %d: %q", w, l)
			}
		}
	}
}

// moveMonitor is a monitor whose first session runs in a tmux pane, with
// claude-suspend there to suspend it.
func moveMonitor() *Monitor {
	snap := monitorSnap(3)
	snap.Sessions[0].Tmux = &tmux.Pane{Socket: "/s", Session: "main", WindowID: "@1", PaneID: "%1"}
	m := NewMonitor()
	m.Can, m.MoveTo = Abilities{Suspend: true}, moveProfiles
	m.Update(MsgResize{120, 20})
	m.Update(MsgMonitor{Snap: snap, Full: true})
	return m
}

func TestMonitorMove(t *testing.T) {
	m := moveMonitor()
	m.rowOf(t, "session:id-00")
	foot := func() string { return stripSGR(m.View()[m.H-1]) }
	view := func() string { return stripSGR(strings.Join(m.View(), "\n")) }
	// m opens the profiles, a question; o, ?, q, y and the letters that
	// move a cursor elsewhere do nothing there.
	if act := typeKeys(m, kRune('m')); act.Kind != ActAsk || m.move == nil {
		t.Fatalf("m: %+v", act)
	}
	if !strings.Contains(view(), "move session-00 to") || !strings.Contains(view(), "home") || strings.Contains(view(), "out ") {
		t.Errorf("the profiles:\n%s", view())
	}
	if act := typeKeys(m, kRune('o'), kRune('?'), kRune('q'), kRune('y')); act.Kind != ActNone || m.settings || m.help || m.move == nil {
		t.Errorf("a key got through: %+v settings %v help %v", act, m.settings, m.help)
	}
	// Esc moves nothing.
	if act := typeKeys(m, kEsc); act.Kind != ActNone || m.move != nil || !strings.Contains(foot(), "nothing moved") {
		t.Errorf("Esc: %+v %q", act, foot())
	}
	// Enter on the profile asks; at the question only Enter goes ahead.
	typeKeys(m, kEnter, kRune('m'))
	if act := typeKeys(m, kEnter); act.Kind != ActAsk || !strings.Contains(foot(), "Move session-00 from work to home?") {
		t.Fatalf("Enter on home: %+v %q", act, foot())
	}
	if act := typeKeys(m, kRune('y'), kRune('j'), kRune('k'), kDown); act.Kind != ActNone || m.move == nil {
		t.Errorf("not Enter at the question: %+v", act)
	}
	act := typeKeys(m, kEnter)
	if act.Kind != ActMove || act.To != "home" || act.Session.ID != "id-00" || act.Profile != "work" || !act.Background() {
		t.Fatalf("the go-ahead: %+v", act)
	}
	// Ruling 7: while it runs, the screen is not left.
	for _, k := range []term.Key{kRune('q'), kEsc, {Type: term.KeyCtrlC}} {
		if act := m.Update(k); act.Kind != ActNone || !strings.Contains(foot(), "busy: move on session-00") {
			t.Errorf("%+v while moving: %+v %q", k, act, foot())
		}
	}
	// A second move is refused before its box opens.
	if act := typeKeys(m, kRune('m')); act.Kind != ActNone || m.move != nil {
		t.Errorf("m while moving: %+v", act)
	}
	m.Update(MsgDone{Session: "id-00", Note: "moved session-00 to home"})
	if act := m.Update(kRune('q')); act.Kind != ActQuit {
		t.Errorf("q once done: %+v", act)
	}
}

// The box closes when its session ends or changes, as the menu does.
func TestMonitorMoveClosesWhenStale(t *testing.T) {
	m := moveMonitor()
	m.rowOf(t, "session:id-00")
	typeKeys(m, kRune('m'))
	snap := monitorSnap(3)
	snap.Sessions[0].State = sessions.Suspended
	snap.Sessions[0].Tmux = &tmux.Pane{Socket: "/s", Session: "main", WindowID: "@1", PaneID: "%1"}
	m.Update(MsgMonitor{Snap: snap, Full: true})
	if m.move != nil || !strings.Contains(stripSGR(m.View()[m.H-1]), "now suspended") {
		t.Errorf("open %v, note %q", m.move != nil, m.note)
	}
	// Limits read while the box is open do not take its place.
	m.rowOf(t, "session:id-00")
	typeKeys(m, kRune('m'))
	m.Update(MsgLimitsForm{Session: snap.Sessions[0].Session, Profile: "work"})
	if m.limits != nil || m.move == nil {
		t.Errorf("limits %v move %v", m.limits != nil, m.move != nil)
	}
}

// m is offered on a running session with claude-suspend, on a suspended
// one (moving it sends Enter, as r does) and on a past one always.
func TestMoveInTheMenu(t *testing.T) {
	list := defaultList()
	for _, c := range []struct {
		s    sessions.Session
		can  bool
		want string
	}{
		{list[0], false, whyNeedsSuspend},
		{list[0], true, ""},
		{list[2], false, ""},
		{list[2], true, ""},
		{list[3], false, ""},
	} {
		if it := SessionMenu(c.s, true, Abilities{Suspend: c.can}).Item('m'); it == nil || it.Why != c.want || it.Kind != ActMove {
			t.Errorf("%s with claude-suspend %v: %+v", c.s.State, c.can, it)
		}
	}
}

func TestPickerMove(t *testing.T) {
	m := testModel("")
	m.MoveTo = []MigrateProfile{{Name: "default", Account: "a@example.com"}, {Name: "work", Account: "a@example.com"}, {Name: "other", Account: "b@example.com"}}
	load(m)
	sessionCursor(t, m, 7) // id-past1
	if act := press(m, 'm'); act.Kind != ActAsk || m.move == nil {
		t.Fatalf("m: %+v", act)
	}
	if s := screen(m); !strings.Contains(s, "move yesterday's work to") || !strings.Contains(s, "other") {
		t.Errorf("the box:\n%s", s)
	}
	if act := press(m, term.KeyDown, term.KeyEnter); act.Kind != ActAsk || !strings.Contains(screen(m), "Move yesterday's work from default to other?") {
		t.Fatalf("Enter on other: %+v\n%s", act, screen(m))
	}
	act := press(m, term.KeyEnter)
	if act.Kind != ActMove || act.To != "other" || act.Session.ID != "id-past1" || !act.Background() {
		t.Fatalf("the go-ahead: %+v", act)
	}
	// Ruling 7: nothing leaves the picker while it runs: q, Ctrl-C, Esc
	// on the left, a launch, a past session's resume, a window.
	busy := func(what string, keys ...any) {
		t.Helper()
		if act := press(m, keys...); act.Kind != ActNone || m.note != "busy: move on yesterday's work" {
			t.Errorf("%s while moving: %+v, note %q", what, act, m.note)
		}
	}
	busy("Enter, the menu's resume", term.KeyEnter, term.KeyEnter)
	busy("r", 'r')
	press(m, term.KeyUp, term.KeyUp, term.KeyUp)
	busy("w", 'w')
	busy("q", 'q')
	busy("Ctrl-C", term.KeyCtrlC)
	press(m, term.KeyLeft)
	busy("n", 'n')
	busy("Esc on the left", term.KeyEsc)
	m.Update(MsgDone{Session: "id-past1", Note: "moved yesterday's work to other"})
	if act := press(m, 'q'); act.Kind != ActQuit {
		t.Errorf("q once done: %+v", act)
	}
}

// Keys typed before a question do not answer it: m with Enters typed in
// the same breath chooses no profile, and an Enter typed with the one that
// chose it does not go ahead. Only an Enter typed after the question is
// drawn moves the session.
func TestMonitorMoveAsks(t *testing.T) {
	p := openPty(t)
	m := moveMonitor()
	m.rowOf(t, "session:id-00")
	acts := make(chan Action, 8)
	done := make(chan ran, 1)
	msgs := make(chan any)
	go func() {
		act, err := RunScreen(p.tty, m, msgs, func(a Action) {
			if a.Kind != ActAsk {
				acts <- a
			}
		}, "", "")
		done <- ran{act, err}
	}()
	p.shown(enterScreen + term.PasteOn)
	p.typed("m\r\r")
	p.asked("move session-00 to")
	p.typed("\r\r")
	p.asked("Move session-00 from work to home?")
	select {
	case a := <-acts:
		t.Fatalf("acted before the question was answered: %+v", a)
	default:
	}
	p.typed("\x1b[200~\r\x1b[201~") // a pasted line end is no Enter
	p.typed("\r")
	select {
	case a := <-acts:
		if a.Kind != ActMove || a.To != "home" {
			t.Errorf("acted %+v", a)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("no move")
	}
	msgs <- MsgDone{Session: "id-00", Note: "moved"}
	p.typed("q")
	if r := p.ended(done); r.err != nil || r.act.Kind != ActQuit {
		t.Fatalf("RunScreen = %+v, %v", r.act, r.err)
	}
}

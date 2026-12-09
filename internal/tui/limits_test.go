package tui

import (
	"maps"
	"strings"
	"testing"

	"github.com/mithro/go-claude-profile/internal/monitor"
	"github.com/mithro/go-claude-profile/internal/sessions"
	"github.com/mithro/go-claude-profile/internal/term"
	"github.com/mithro/go-claude-profile/internal/tmux"
)

func limitsMsg(s sessions.Session) MsgLimitsForm {
	return MsgLimitsForm{Session: s, Profile: s.Profile,
		Values: map[string]string{"MemoryHigh": "6G", "MemoryMax": "8G", "MemorySwapMax": "2G", "CPUQuota": "infinity", "TasksMax": "4096"},
		Slice:  map[string]string{"MemoryHigh": "infinity", "MemoryMax": "16G", "MemorySwapMax": "infinity", "CPUQuota": "400%", "TasksMax": "infinity"}}
}

// formKeys types into the form: strings rune by rune, key types as keys.
func formKeys(f *LimitsForm, keys ...any) (changed map[string]string, closed bool) {
	for _, k := range keys {
		switch t := k.(type) {
		case term.KeyType:
			changed, closed = f.Key(term.Key{Type: t})
		case string:
			for _, r := range t {
				changed, closed = f.Key(term.Key{Type: term.KeyRune, Rune: r})
			}
		}
	}
	return changed, closed
}

func TestLimitsFormWarnsAboveSlice(t *testing.T) {
	f := NewLimitsForm(limitsMsg(sessions.Session{ID: "id-1", Label: "building", Profile: "work"}))
	lines := strings.Join(f.Lines(120), "\n")
	for _, want := range []string{"limits of building", "MemoryHigh    6G_       (slice infinity)", "MemoryMax     8G        (slice 16G)", "CPUQuota      infinity  (slice 400%)"} {
		if !strings.Contains(lines, want) {
			t.Errorf("no %q in\n%s", want, lines)
		}
	}
	if strings.Contains(lines, "above") {
		t.Errorf("a warning with nothing above:\n%s", lines)
	}
	// MemoryMax, typed over: above the slice's, marked, and still set.
	formKeys(f, term.KeyDown, term.KeyCtrlU, "20g")
	line := f.Lines(120)[2]
	if !strings.Contains(line, "MemoryMax     20g_      (slice 16G)      ! above the profile's limit") {
		t.Errorf("line %q", line)
	}
	if foot := f.Foot(120); !strings.Contains(foot, "above the profile's limit (16G)") {
		t.Errorf("foot %q", foot)
	}
	changed, closed := formKeys(f, term.KeyEnter)
	if !closed || !maps.Equal(changed, map[string]string{"MemoryMax": "20G"}) {
		t.Errorf("Enter: %v %v", changed, closed)
	}
}

func TestLimitsFormRefusesWhatDoesNotParse(t *testing.T) {
	f := NewLimitsForm(limitsMsg(sessions.Session{ID: "id-1", Profile: "work"}))
	// 2 G: refused as typed, the reason on the footer, and Enter waits.
	formKeys(f, term.KeyCtrlU, "2 G", term.KeyDown)
	if foot := f.Foot(120); !strings.Contains(foot, `MemoryHigh: "2 G" is not a size`) || !strings.Contains(foot, "K, M, G or T") {
		t.Errorf("foot %q", foot)
	}
	if !strings.Contains(f.Lines(120)[1], "✗") {
		t.Errorf("line %q", f.Lines(120)[1])
	}
	if changed, closed := formKeys(f, term.KeyEnter); closed || changed != nil || f.Cur != 0 {
		t.Errorf("Enter: %v %v, cursor %d", changed, closed, f.Cur)
	}
	// Mended: max is infinity, 150% a quota; only what changed is set.
	formKeys(f, term.KeyCtrlU, "max", term.KeyDown, term.KeyDown, term.KeyDown, term.KeyCtrlU, "150%")
	if changed, closed := formKeys(f, term.KeyEnter); !closed || !maps.Equal(changed, map[string]string{"MemoryHigh": "infinity", "CPUQuota": "150%"}) {
		t.Errorf("Enter: %v %v", changed, closed)
	}
	// 150 % is refused too.
	f = NewLimitsForm(limitsMsg(sessions.Session{ID: "id-1", Profile: "work"}))
	formKeys(f, term.KeyUp, term.KeyUp, term.KeyCtrlU, "150 %")
	if foot := f.Foot(120); !strings.Contains(foot, "CPUQuota") || !strings.Contains(foot, "whole number with %") {
		t.Errorf("foot %q", foot)
	}
	// Esc leaves with nothing.
	if changed, closed := formKeys(f, term.KeyEsc); !closed || changed != nil {
		t.Errorf("Esc: %v %v", changed, closed)
	}
}

// A bare number is bytes, and MemoryMax=5 would stop Claude at once: a size
// needs its unit, and a value its floor. A value in force that is below it
// (set by something else) is not set again, so it does not stop the rest.
func TestLimitsFormNeedsUnitAndFloor(t *testing.T) {
	msg := limitsMsg(sessions.Session{ID: "id-1", Profile: "work"})
	msg.Values["MemorySwapMax"] = "1000" // in force, bare: left alone
	f := NewLimitsForm(msg)
	formKeys(f, term.KeyDown, term.KeyCtrlU, "5")
	if foot := f.Foot(120); !strings.Contains(foot, `MemoryMax: "5" has no unit`) || !strings.Contains(foot, "at least 64M") {
		t.Errorf("foot %q", foot)
	}
	if changed, closed := formKeys(f, term.KeyEnter); closed || changed != nil || f.Cur != 1 {
		t.Errorf("Enter: %v %v, cursor %d", changed, closed, f.Cur)
	}
	formKeys(f, term.KeyCtrlU, "32M")
	if foot := f.Foot(120); !strings.Contains(foot, "below 64M") {
		t.Errorf("foot %q", foot)
	}
	formKeys(f, term.KeyCtrlU, "1G", term.KeyDown, term.KeyDown, term.KeyDown, term.KeyCtrlU, "8")
	if foot := f.Foot(120); !strings.Contains(foot, "at least 16") {
		t.Errorf("foot %q", foot)
	}
	formKeys(f, term.KeyCtrlU, "64")
	if changed, closed := formKeys(f, term.KeyEnter); !closed || !maps.Equal(changed, map[string]string{"MemoryMax": "1G", "TasksMax": "64"}) {
		t.Errorf("Enter: %v %v", changed, closed)
	}
}

// The form keeps its cells where they are at every width down to the
// monitor's narrowest, and a mark is still seen there.
func TestLimitsFormFitsMinWidth(t *testing.T) {
	f := NewLimitsForm(limitsMsg(sessions.Session{ID: strings.Repeat("a long id ", 9), Profile: "work"}))
	formKeys(f, term.KeyDown, term.KeyCtrlU, "99999999999G")
	for w := 6; w <= 90; w++ {
		for _, colour := range []bool{false, true} {
			lines := f.drawIn(w, 7, colour)
			for _, l := range lines {
				if got := term.Width(stripSGR(l)); got > w || got != term.Width(stripSGR(lines[0])) {
					t.Fatalf("width %d: a line is %d wide: %q", w, got, stripSGR(l))
				}
			}
		}
	}
	narrow := f.Lines(monitor.MinWidth - 1)
	if line := narrow[2]; !strings.HasSuffix(line, "! │") || !strings.Contains(line, "99999G_") {
		t.Errorf("at the narrowest: %q", line)
	}
}

// L in the monitor: the action asks for the form, which the answer opens;
// it is one action until the form is left or its Enter's MsgDone comes.
func TestMonitorLimitsFlow(t *testing.T) {
	m := monitorWithSuspended()
	m.rowOf(t, "session:id-00")
	act := typeKeys(m, kRune('L'))
	if act.Kind != ActLimits || act.Limits != nil || !act.Background() || act.Session.ID != "id-00" {
		t.Fatalf("L: %+v", act)
	}
	if act := typeKeys(m, kRune('L')); act.Kind != ActNone || !strings.Contains(m.note, "busy: limits on") {
		t.Errorf("a second L: %+v %q", act, m.note)
	}
	m.Update(limitsMsg(act.Session))
	m.Update(MsgResize{monitor.MinWidth, minMonitorRows + 3})
	lines := m.View()
	for i, l := range lines {
		if term.Width(stripSGR(l)) != monitor.MinWidth {
			t.Errorf("line %d is %d wide: %q", i, term.Width(stripSGR(l)), stripSGR(l))
		}
	}
	if s := stripSGR(strings.Join(lines, "\n")); !strings.Contains(s, "┌ limits of session-00") || !strings.Contains(s, "MemoryHigh") {
		t.Errorf("no form:\n%s", s)
	}
	// Keys go to the form: q is typed, not quit.
	if act := typeKeys(m, kRune('q')); act.Kind != ActNone || m.limits == nil {
		t.Errorf("q: %+v", act)
	}
	if foot := stripSGR(m.View()[len(lines)-1]); !strings.Contains(foot, "not a size") {
		t.Errorf("foot %q", foot)
	}
	// Esc leaves: nothing is set, and another action may start.
	typeKeys(m, kEsc)
	if m.limits != nil || m.running != "" {
		t.Errorf("Esc: form %v, running %q", m.limits != nil, m.running)
	}
	act = typeKeys(m, kEnter, kRune('L'))
	m.Update(limitsMsg(act.Session))
	act = typeKeys(m, kDown, kDown, kDown, kDown, term.Key{Type: term.KeyCtrlU}, kRune('2'), kRune('0'), kRune('0'), kEnter)
	if act.Kind != ActLimits || !act.Background() || !maps.Equal(act.Limits, map[string]string{"TasksMax": "200"}) || m.limits != nil {
		t.Errorf("Enter: %+v", act)
	}
	if m.running == "" {
		t.Error("the action ended before its MsgDone")
	}
	m.Update(MsgDone{Session: "id-00", Note: "limits of session-00: TasksMax=200"})
	if m.running != "" || !strings.Contains(stripSGR(m.View()[len(lines)-1]), "TasksMax=200") {
		t.Errorf("done: running %q", m.running)
	}
}

// The same in the picker, which has no scope data: the answer may be a
// refusal, which ends the action with its reason.
func TestPickerLimitsFlow(t *testing.T) {
	m := testModel("")
	load(m)
	sessionCursor(t, m, 4)
	act := press(m, 'L')
	if act.Kind != ActLimits || act.Limits != nil || !act.Background() {
		t.Fatalf("L: %+v", act)
	}
	m.Update(MsgDone{Session: act.Session.ID, Note: "limits: building has no scope of its own"})
	if m.running != "" || m.limits != nil || !strings.Contains(screen(m), "has no scope of its own") {
		t.Errorf("refused: running %q\n%s", m.running, screen(m))
	}
	act = press(m, 'L')
	m.Update(limitsMsg(act.Session))
	for _, size := range [][2]int{{minW, minH}, {120, 30}} {
		m.Update(MsgResize{size[0], size[1]})
		checkSize(t, m, "with the form")
		if s := screen(m); !strings.Contains(s, "limits of building") || !strings.Contains(s, "MemorySwapMax") {
			t.Errorf("%v: no form:\n%s", size, s)
		}
	}
	// Enter with nothing changed sets nothing and ends the action.
	if act := press(m, term.KeyEnter); act.Kind != ActNone || m.limits != nil || m.running != "" || m.note != "limits of building: nothing changed" {
		t.Errorf("Enter: %+v, note %q", act, m.note)
	}
}

// The cursor's line shows infinity_ whole.
func TestLimitsFormShowsInfinityWhole(t *testing.T) {
	f := NewLimitsForm(limitsMsg(sessions.Session{ID: "id-1", Profile: "work"}))
	formKeys(f, term.KeyUp, term.KeyUp)
	if line := f.Lines(120)[4]; !strings.Contains(line, "CPUQuota      infinity_ (slice 400%)") {
		t.Errorf("line %q", line)
	}
}

// While the form's values are read, nothing that would hide it opens; and
// when it opens it is drawn, so a key acts only on what is seen.
func TestMonitorLimitsFormIsNeverHidden(t *testing.T) {
	m := monitorWithSuspended()
	m.rowOf(t, "session:id-00")
	act := typeKeys(m, kRune('L'))
	for _, r := range []rune{'?', 'o'} {
		if typeKeys(m, kRune(r)); m.help || m.settings || !strings.Contains(m.note, "busy: limits on session-00") {
			t.Errorf("%c while the values are read: help %v settings %v note %q", r, m.help, m.settings, m.note)
		}
	}
	m.help = true // opened all the same (before this fix it could be)
	m.Update(limitsMsg(act.Session))
	s := stripSGR(strings.Join(m.View(), "\n"))
	if m.help || m.limits == nil || !strings.Contains(s, "┌ limits of session-00") {
		t.Fatalf("the form is not on screen:\n%s", s)
	}
	typeKeys(m, kEsc)
	if m.limits != nil || m.running != "" || m.help {
		t.Errorf("Esc: form %v running %q help %v", m.limits != nil, m.running, m.help)
	}
	// Once the form is gone, ? opens the help again.
	if typeKeys(m, kRune('?')); !m.help {
		t.Error("? after the form")
	}
}

// The form closes, and its action ends, when its session ends or changes
// state or pane, with the menu's notes.
func TestMonitorLimitsFormClosesWhenItsSessionChanges(t *testing.T) {
	for _, c := range []struct {
		what, note string
		change     func(snap *monitor.Snapshot)
	}{
		{"ended", "That session has ended.", func(snap *monitor.Snapshot) { snap.Sessions = snap.Sessions[1:] }},
		{"suspended", "That session is now suspended", func(snap *monitor.Snapshot) { snap.Sessions[0].State = sessions.Suspended }},
		{"another pane", "That session is now running", func(snap *monitor.Snapshot) {
			snap.Sessions[0].Tmux = &tmux.Pane{Socket: "/elsewhere", PaneID: "%77"}
		}},
	} {
		m := monitorWithSuspended()
		m.rowOf(t, "session:id-00")
		act := typeKeys(m, kRune('L'))
		m.Update(limitsMsg(act.Session))
		if m.limits == nil {
			t.Fatalf("%s: no form", c.what)
		}
		snap := monitorSnap(3)
		snap.Sessions[1].State = sessions.Suspended
		c.change(&snap)
		m.Update(MsgMonitor{Snap: snap, Full: true})
		if m.limits != nil || m.running != "" || !strings.Contains(m.note, c.note) {
			t.Errorf("%s: form %v running %q note %q", c.what, m.limits != nil, m.running, m.note)
		}
	}
}

func TestPickerLimitsFormClosesWhenItsSessionChanges(t *testing.T) {
	m := testModel("")
	load(m)
	sessionCursor(t, m, 4)
	act := press(m, 'L')
	m.Update(limitsMsg(act.Session))
	if m.limits == nil {
		t.Fatal("no form")
	}
	// A reading with it suspended now.
	list := defaultList()
	list[0].State = sessions.Suspended
	m.Update(MsgSessions{"default", list})
	if m.limits != nil || m.running != "" || m.note != "That session is now suspended; open its menu again." {
		t.Errorf("suspended: form %v running %q note %q", m.limits != nil, m.running, m.note)
	}
	// And one without it.
	load(m)
	act = press(m, 'L')
	m.Update(limitsMsg(act.Session))
	m.Update(MsgSessions{"default", defaultList()[1:]})
	if m.limits != nil || m.running != "" || m.note != "That session has ended." {
		t.Errorf("ended: form %v running %q note %q", m.limits != nil, m.running, m.note)
	}
}

// Values that arrive after the person has gone on to something else open
// no form: the flow ends with a note.
func TestLimitsFormNotOpenedOnceMovedOn(t *testing.T) {
	m := testModel("")
	load(m)
	sessionCursor(t, m, 4)
	act := press(m, 'L')
	press(m, '/') // typing a filter
	m.Update(limitsMsg(act.Session))
	if m.limits != nil || m.running != "" || m.note != "limits of building: not opened (you moved on)" {
		t.Errorf("filter: form %v running %q note %q", m.limits != nil, m.running, m.note)
	}
	// The monitor, with a menu open on another session.
	mo := monitorWithSuspended()
	mo.rowOf(t, "session:id-00")
	act = typeKeys(mo, kRune('L'))
	mo.rowOf(t, "session:id-02")
	typeKeys(mo, kEnter)
	mo.Update(limitsMsg(act.Session))
	if mo.limits != nil || mo.running != "" || mo.menu == nil || mo.note != "limits of session-00: not opened (you moved on)" {
		t.Errorf("menu: form %v running %q note %q", mo.limits != nil, mo.running, mo.note)
	}
}

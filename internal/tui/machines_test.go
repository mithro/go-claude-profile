package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/mithro/go-claude-profile/internal/colour"
	"github.com/mithro/go-claude-profile/internal/monitor"
	"github.com/mithro/go-claude-profile/internal/term"
)

// machinesMsg is this machine with here sessions, big with three, and one
// that cannot be reached.
func machinesMsg(here int) MsgMachines {
	at := time.Date(2026, 12, 25, 16, 2, 11, 0, time.Local)
	local, big := monitorSnap(here), monitorSnap(3)
	return MsgMachines{At: at, Full: true, Machines: []monitor.Machine{
		{Name: "here", State: monitor.MachineLocal, Snap: &local, Full: true, Received: at},
		{Name: "big", State: monitor.MachineConnected, Since: at, Host: "big", Snap: &big, Full: true, Received: at,
			Colours: map[string]colour.Colour{"w@example.com": {Xterm: 99}}},
		{Name: "gone", State: monitor.MachineLost, Since: at, Error: "ssh: connect to host gone port 22: Connection refused"},
	}}
}

func machinesMonitor(t *testing.T) *Monitor {
	t.Helper()
	m := NewMonitor()
	m.Local = "here"
	m.Update(MsgResize{140, 50})
	m.Update(machinesMsg(2))
	return m
}

// A session of another machine is looked at only: Enter and the letters
// that act on a session say so and do nothing. One of this machine has
// its menu as in the monitor.
func TestMachinesRemoteIsLookOnly(t *testing.T) {
	m := machinesMonitor(t)
	m.rowOf(t, "machine/big/session:id-01")
	const says = "on big: this screen only looks; act on it there"
	for _, k := range []term.Key{{Type: term.KeyEnter}, kRune('z'), kRune('w'), kRune('R'), kRune('r'), kRune('L'), kRune('m')} {
		m.note = ""
		if act := m.Update(k); act.Kind != ActNone || m.menu != nil || m.note != says {
			t.Errorf("%+v on a session of big: action %+v, menu %v, note %q", k, act, m.menu != nil, m.note)
		}
	}
	if s := m.cursorSession(); s != nil {
		t.Errorf("a session of another machine can be acted on: %+v", s.Session)
	}
	if foot := m.View(); !strings.Contains(stripSGR(foot[len(foot)-1]), says) {
		t.Errorf("the footer does not say it: %q", foot[len(foot)-1])
	}
	// The same session's ID here is this machine's own session.
	m.rowOf(t, "machine/here/session:id-01")
	if act := m.Update(term.Key{Type: term.KeyEnter}); act.Kind != ActNone || m.menu == nil || m.menuID != "id-01" {
		t.Errorf("Enter on a session of this machine: action %+v, menu %v", act, m.menu != nil)
	}
	// And a heading is nothing to act on.
	m = machinesMonitor(t)
	m.rowOf(t, "machine:big")
	if act := m.Update(term.Key{Type: term.KeyEnter}); act.Kind != ActNone || m.menu != nil || m.note != "" {
		t.Errorf("Enter on a machine's heading: %+v, note %q", act, m.note)
	}
}

// A reading that adds rows above leaves the cursor on what it was on.
func TestMachinesCursorStays(t *testing.T) {
	m := machinesMonitor(t)
	m.rowOf(t, "machine/big/session:id-02")
	before := m.cur
	m.Update(machinesMsg(7))
	rows := m.rows()
	if rows[m.cur].Key != "machine/big/session:id-02" || m.cur != before+5 {
		t.Errorf("the cursor is on %q (row %d, was %d)", rows[m.cur].Key, m.cur, before)
	}
}

// Every line is the terminal's width, with machines as without.
func TestMachinesFillTheScreen(t *testing.T) {
	for _, size := range [][2]int{{monitor.MinWidth, minMonitorRows}, {80, 24}, {100, 10}, {150, 40}, {250, 60}, {60, 12}} {
		for _, col := range []bool{false, true} {
			m := NewMonitor()
			m.Local, m.Colour = "here", col
			m.Update(MsgResize{size[0], size[1]})
			m.Update(machinesMsg(30))
			for _, k := range []term.Key{{}, {Type: term.KeyEnd}, {Type: term.KeyHome}, {Type: term.KeyRight}} {
				m.Update(k)
				lines := m.View()
				if len(lines) != size[1] {
					t.Errorf("%dx%d: %d lines", size[0], size[1], len(lines))
				}
				for i, l := range lines {
					if got := term.Width(stripSGR(l)); got != size[0] {
						t.Errorf("%dx%d: line %d is %d wide: %q", size[0], size[1], i, got, l)
					}
				}
			}
		}
	}
}

// The title is the machines', on the screen's first line and in the
// terminal's title, and an account of another machine has its colour
// from there.
func TestMachinesTitle(t *testing.T) {
	m := machinesMonitor(t)
	if got, want := m.Title(), "claude global-monitor: 3 machines, 2 answering, 5 running, 2 busy, 0% CPU, 0B"; got != want {
		t.Errorf("the title is %q, want %q", got, want)
	}
	first := stripSGR(m.View()[0])
	for _, want := range []string{"claude-profile global-monitor", " 2/ 3 machines", "  5 running,   2 busy", "16:02:11"} {
		if !strings.Contains(first, want) {
			t.Errorf("the first line has no %q: %q", want, first)
		}
	}
	if m.Xterm["w@example.com"] != 99 {
		t.Errorf("the account's colour is %d", m.Xterm["w@example.com"])
	}
	view := strings.Join(m.View(), "\n")
	for _, want := range []string{"here  (2 running", "big  (3 running", "gone  (no answer since 16:02:11: ssh: connect to host gone port 22: Connection refused; trying again)"} {
		if !strings.Contains(stripSGR(view), want) {
			t.Errorf("the screen has no %q", want)
		}
	}
	// With this machine not shown, nothing is this machine's.
	m = NewMonitor()
	m.Update(MsgResize{140, 50})
	msg := machinesMsg(2)
	msg.Machines = msg.Machines[1:]
	m.Update(msg)
	m.rowOf(t, "machine/big/session:id-00")
	if m.Update(term.Key{Type: term.KeyEnter}); m.menu != nil {
		t.Error("with no local machine, a session has a menu")
	}
}

package tui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/mithro/go-claude-profile/internal/monitor"
	"github.com/mithro/go-claude-profile/internal/sessions"
	"github.com/mithro/go-claude-profile/internal/term"
)

func monitorSnap(n int) monitor.Snapshot {
	snap := monitor.Snapshot{TakenAt: time.Date(2026, 12, 7, 13, 14, 15, 0, time.UTC),
		Profiles: []monitor.Slice{{Profile: "work", Account: "w@example.com", Present: true, Sessions: n}}}
	for i := range n {
		status := "idle"
		if i == 0 {
			status = "busy"
		}
		snap.Sessions = append(snap.Sessions, monitor.Session{
			Session: sessions.Session{Profile: "work", ID: fmt.Sprintf("id-%02d", i), Label: fmt.Sprintf("session-%02d", i), Status: status},
			Model:   "claude-opus-5-5"})
	}
	return snap
}

// stripSGR takes the colour sequences out.
func stripSGR(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\x1b' {
			for i < len(s) && s[i] != 'm' {
				i++
			}
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// Every line is the terminal's width and there are as many as rows, at
// every size, with and without colour and before a reading has come.
func TestMonitorFillsTheScreen(t *testing.T) {
	sizes := [][2]int{{monitor.MinWidth, minMonitorRows}, {80, 24}, {100, 10}, {150, 40}, {250, 60}, {20, 10}, {100, 3}, {1, 1}}
	for w := monitor.MinWidth - 2; w < 100; w += 3 {
		sizes = append(sizes, [2]int{w, 12})
	}
	for _, size := range sizes {
		for _, colour := range []bool{false, true} {
			m := NewMonitor()
			m.Colour = colour
			m.Xterm["w@example.com"] = 208
			m.Update(MsgResize{size[0], size[1]})
			check := func(when string) {
				lines := m.View()
				if len(lines) != size[1] {
					t.Errorf("%dx%d %s: %d lines", size[0], size[1], when, len(lines))
				}
				for i, l := range lines {
					if got := term.Width(stripSGR(l)); got != size[0] {
						t.Errorf("%dx%d %s: line %d is %d wide: %q", size[0], size[1], when, i, got, l)
					}
				}
			}
			check("before a reading")
			m.Update(MsgMonitor{Snap: monitorSnap(30)})
			check("with a quick reading")
			m.Update(MsgMonitor{Snap: monitorSnap(30), Full: true})
			m.Update(term.Key{Type: term.KeyFocusOut})
			m.Update(term.Key{Type: term.KeyEnd})
			check("scrolled, not viewed")
		}
	}
}

func TestMonitorKeys(t *testing.T) {
	m := NewMonitor()
	m.Update(MsgResize{120, 10})
	m.Update(MsgMonitor{Snap: monitorSnap(30), Full: true})
	screen := func() string { return strings.Join(m.View(), "\n") }
	if s := screen(); !strings.Contains(s, "30 running,   1 busy") || !strings.Contains(s, "13:14:15") || !strings.Contains(s, "every 5s (viewed)") ||
		!strings.Contains(s, "session-00") || strings.Contains(s, "session-29") || !strings.Contains(s, "more below") {
		t.Errorf("the screen:\n%s", s)
	}
	// Focus: lost, the wait is the long one and nothing is asked for;
	// regained, a reading is asked for at once.
	if act := m.Update(term.Key{Type: term.KeyFocusOut}); act.Kind != ActNone || m.Viewed.Load() || !strings.Contains(screen(), "every 15m (not viewed)") {
		t.Errorf("focus out: %+v, viewed %v\n%s", act, m.Viewed.Load(), screen())
	}
	if act := m.Update(term.Key{Type: term.KeyFocusIn}); act.Kind != ActRefresh || !m.Viewed.Load() {
		t.Errorf("focus in: %+v, viewed %v", act, m.Viewed.Load())
	}
	if act := m.Update(term.Key{Type: term.KeyRune, Rune: 'r'}); act.Kind != ActRefresh {
		t.Errorf("r: %+v", act)
	}
	for _, k := range []term.Key{{Type: term.KeyRune, Rune: 'q'}, {Type: term.KeyEsc}, {Type: term.KeyCtrlC}} {
		if act := m.Update(k); act.Kind != ActQuit {
			t.Errorf("%+v: %+v", k, act)
		}
	}
	// Scrolling stops at both ends, and the heading stays.
	m.Update(term.Key{Type: term.KeyUp})
	if !strings.Contains(screen(), "w@example.com") {
		t.Errorf("scrolled above the top:\n%s", screen())
	}
	m.Update(term.Key{Type: term.KeyEnd})
	m.Update(term.Key{Type: term.KeyPgDn})
	if s := screen(); !strings.Contains(s, "session-29") || strings.Contains(s, "more below") || !strings.Contains(s, "MEM/MAX") {
		t.Errorf("at the end:\n%s", s)
	}
	last := m.View()[m.H-2]
	if !strings.Contains(last, "session-29") {
		t.Errorf("the last row is not at the bottom: %q", last)
	}
	m.Update(term.Key{Type: term.KeyHome})
	if !strings.Contains(screen(), "session-00") {
		t.Errorf("Home:\n%s", screen())
	}
	// Fewer sessions than the scroll position: it comes back.
	m.Update(term.Key{Type: term.KeyEnd})
	m.Update(MsgMonitor{Snap: monitorSnap(2), Full: true})
	if !strings.Contains(screen(), "session-00") {
		t.Errorf("after the list got shorter:\n%s", screen())
	}
}

// A reading made without the transcripts does not take the place of one
// made with them, and says it is waiting for them when it is all there is.
func TestMonitorQuickReading(t *testing.T) {
	m := NewMonitor()
	m.Update(MsgResize{120, 10})
	quick := monitorSnap(1)
	quick.Sessions[0].Model = ""
	m.Update(MsgMonitor{Snap: quick})
	if s := strings.Join(m.View(), "\n"); !strings.Contains(s, "reading transcripts") || strings.Contains(s, "opus-5-5") {
		t.Errorf("a quick reading:\n%s", s)
	}
	m.Update(MsgMonitor{Snap: monitorSnap(1), Full: true})
	m.Update(MsgMonitor{Snap: quick})
	if s := strings.Join(m.View(), "\n"); strings.Contains(s, "reading transcripts") || !strings.Contains(s, "opus-5-5") {
		t.Errorf("a quick reading after a full one:\n%s", s)
	}
}

// Nothing moves when a reading arrives: the title's parts and the table's
// columns are where they were.
func TestMonitorNothingMoves(t *testing.T) {
	m := NewMonitor()
	m.Update(MsgResize{130, 12})
	quick := monitorSnap(3)
	m.Update(MsgMonitor{Snap: quick})
	before := m.View()
	full := monitorSnap(3)
	pct := 1234.0
	full.Sessions[1].CPUPercent = &pct
	full.Sessions[1].Tokens.Output = 999999999
	m.Update(MsgMonitor{Snap: full, Full: true})
	m.Update(term.Key{Type: term.KeyFocusOut})
	after := m.View()
	col := func(lines []string, text string) int {
		for _, l := range lines {
			if i := strings.Index(l, text); i >= 0 {
				return term.Width(l[:i])
			}
		}
		return -1
	}
	for _, text := range []string{"running,", "13:14:15", "every", "session-02", "MODEL", "opus-5-5", "TASKS/MAX"} {
		if a, b := col(before, text), col(after, text); a < 0 || a != b {
			t.Errorf("%q was at column %d and is at %d", text, a, b)
		}
	}
}

// The picker takes a terminal's focus reports for nothing.
func TestPickerIgnoresFocusReports(t *testing.T) {
	m := testModel("")
	m.Update(MsgResize{120, 30})
	before := strings.Join(m.View(), "\n")
	for _, k := range term.Parse([]byte("\x1b[I\x1b[O")) {
		if act := m.Update(k); act.Kind != ActNone {
			t.Errorf("%+v: %+v", k, act)
		}
	}
	if after := strings.Join(m.View(), "\n"); after != before {
		t.Errorf("the picker changed on a focus report")
	}
}

// One screen through many sizes, as a terminal being resized: at each it
// is exactly that size, scrolled no further than its end, with the columns
// that fit; and a size too small to draw in says so and comes back.
func TestMonitorResizes(t *testing.T) {
	m := NewMonitor()
	m.Update(MsgResize{150, 40})
	m.Update(MsgMonitor{Snap: monitorSnap(30), Full: true})
	for _, size := range [][2]int{{150, 12}, {100, 8}, {60, 6}, {40, 5}, {monitor.MinWidth, minMonitorRows}, {30, 4}, {120, 3}, {170, 14}, {96, 50}, {200, 7}} {
		w, h := size[0], size[1]
		// A change of size keeps the row the screen starts at, where
		// that still leaves it inside the table.
		top := m.top
		m.Update(MsgResize{w, h})
		if want := max(0, min(top, 32-m.room())); m.top != want {
			t.Errorf("%dx%d: the screen starts at row %d, want %d", w, h, m.top, want)
		}
		m.Update(term.Key{Type: term.KeyEnd})
		lines := m.View()
		if len(lines) != h {
			t.Fatalf("%dx%d: %d lines", w, h, len(lines))
		}
		for i, l := range lines {
			if got := term.Width(l); got != w {
				t.Errorf("%dx%d: line %d is %d wide: %q", w, h, i, got, l)
			}
		}
		screen := strings.Join(lines, "\n")
		if w < monitor.MinWidth || h < minMonitorRows {
			if !strings.Contains(screen, "Too small") {
				t.Errorf("%dx%d:\n%s", w, h, screen)
			}
			continue
		}
		// At the end, the last session is on the last row of the table,
		// and nothing is said to be below.
		last := lines[h-2]
		if m.room() > 32 {
			last = screen // the whole table is shown, with room over
		}
		if !strings.Contains(last, "session-29") || strings.Contains(screen, "more below") {
			t.Errorf("%dx%d: not at the end:\n%s", w, h, screen)
		}
		if !strings.Contains(lines[1], "MEM/MAX") || !strings.Contains(lines[h-1], "q quit") || !strings.Contains(lines[0], "monitor") {
			t.Errorf("%dx%d: heading, footer or title:\n%s", w, h, screen)
		}
		if got, want := strings.Contains(lines[1], "MODEL"), w >= 69; got != want {
			t.Errorf("%dx%d: MODEL shown is %v", w, h, got)
		}
		if w >= 34 && !strings.Contains(lines[0], "every 5s") {
			t.Errorf("%dx%d: the title does not say how often it is read: %q", w, h, lines[0])
		}
	}
	// A screen that has grown past the table shows all of it.
	m.Update(MsgResize{120, 60})
	if screen := strings.Join(m.View(), "\n"); !strings.Contains(screen, "session-00") || !strings.Contains(screen, "session-29") {
		t.Errorf("grown past the table:\n%s", screen)
	}
}

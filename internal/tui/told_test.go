package tui

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/mithro/go-claude-profile/internal/monitor"
	"github.com/mithro/go-claude-profile/internal/term"
)

const (
	toldReason  = "moved nothing: profile home is used with an organisation that has limited retention: a session resumed there may not be able to come back. To move it all the same, once it is suspended or has exited:"
	toldCommand = "claude-profile migrate --move --allow-limited-retention --to home 11111111-2222-3333-4444-555555555555"
)

// toldScreens are the picker and the monitor, each w by h with data in it.
func toldScreens(w, h int) map[string]Screen {
	p := testModel("default")
	p.Update(MsgResize{w, h})
	load(p)
	m := moveMonitor()
	m.Update(MsgResize{w, h})
	return map[string]Screen{"picker": p, "monitor": m}
}

// toldIn is the command as the terminal has it: its rows joined where they go
// on, and the row it starts on; "" when it is not all there.
func toldIn(s Screen, lines []string) (command string, row int) {
	joined := s.(interface{ Joined() []int }).Joined()
	for i := range lines {
		if !strings.HasPrefix(lines[i], "claude-profile migrate") {
			continue
		}
		text := lines[i]
		for j := i + 1; slices.Contains(joined, j); j++ {
			text += lines[j]
		}
		return strings.TrimRight(text, " "), i
	}
	return "", -1
}

// A refusal's command is all on the screen, in one piece for a copy, under
// its reason, and goes with the next key.
func TestARefusalsCommandIsShownWhole(t *testing.T) {
	for _, size := range [][2]int{{80, 24}, {72, 14}, {100, 40}, {160, 50}} {
		w, h := size[0], size[1]
		for name, s := range toldScreens(w, h) {
			before := strip(s.View())
			if act := s.Update(MsgDone{Session: "id", Note: toldReason, Command: toldCommand}); act.Kind != ActRefresh {
				t.Errorf("%s: %+v", name, act)
			}
			lines := strip(s.View())
			if len(lines) != h {
				t.Fatalf("%s: %d lines", name, len(lines))
			}
			for i, l := range lines {
				if term.Width(l) != w {
					t.Errorf("%s: line %d is %d wide: %q", name, i, term.Width(l), l)
				}
			}
			command, row := toldIn(s, lines)
			if command != toldCommand {
				t.Errorf("%s, %dx%d: the command is %q in\n%s", name, w, h, command, strings.Join(lines, "\n"))
				continue
			}
			above := strings.Join(strings.Fields(strings.Join(lines[:row], " ")), " ")
			if !strings.HasSuffix(above, toldReason) {
				t.Errorf("%s, %dx%d: the reason is not over it:\n%s", name, w, h, strings.Join(lines, "\n"))
			}
			// What is over it has not moved, and nothing moves as more
			// comes in.
			rows := 0
			for rows < h && lines[rows] == before[rows] {
				rows++
			}
			if rows < h-8 {
				t.Errorf("%s: changed from row %d:\n%s", name, rows, strings.Join(lines, "\n"))
			}
			if m, ok := s.(*Monitor); ok {
				m.Update(MsgMonitor{Snap: *m.snap, Full: true})
			} else {
				load(s.(*Model))
			}
			if now := strip(s.View()); !slices.Equal(now[rows:], lines[rows:]) {
				t.Errorf("%s: data moved it:\n%s", name, strings.Join(now, "\n"))
			}
			s.Update(kRune('j'))
			if c, _ := toldIn(s, strip(s.View())); c != "" {
				t.Errorf("%s: still there after a key", name)
			}
		}
	}
}

// What is open when it comes does not hide it, and a line being typed is
// not hidden by it.
func TestARefusalOverWhatIsOpen(t *testing.T) {
	done := MsgDone{Session: "id", Note: toldReason, Command: toldCommand}
	for _, k := range []rune{'?', 'o', '\r'} {
		for name, s := range toldScreens(80, 24) {
			key := kRune(k)
			if k == '\r' {
				key = term.Key{Type: term.KeyEnter}
			}
			if k == 'o' && name == "picker" {
				continue
			}
			s.Update(key)
			s.Update(done)
			if c, _ := toldIn(s, strip(s.View())); c != toldCommand {
				t.Errorf("%s after %q: %q", name, k, c)
			}
		}
	}
	m := toldScreens(80, 24)["picker"].(*Model)
	press(m, '/', 'a', 'b')
	m.Update(done)
	lines := strip(m.View())
	if c, _ := toldIn(m, lines); c != toldCommand || !strings.Contains(lines[23], "Filter sessions: ab") {
		t.Errorf("%q over\n%s", c, strings.Join(lines, "\n"))
	}
}

// Where there is no room for both, the command comes first.
func TestARefusalOnALowTerminal(t *testing.T) {
	for _, size := range [][2]int{{80, minMonitorRows}, {monitor.MinWidth, minMonitorRows + 1}, {80, 5}, {monitor.MinWidth, 7}} {
		w, h := size[0], size[1]
		m := toldScreens(w, h)["monitor"]
		m.Update(MsgDone{Session: "id", Note: toldReason, Command: toldCommand})
		lines := strip(m.View())
		if len(lines) != h {
			t.Fatalf("%dx%d: %d lines", w, h, len(lines))
		}
		c, row := toldIn(m, lines)
		if c != toldCommand || row > 1 {
			t.Errorf("%dx%d: %q from row %d:\n%s", w, h, c, row, strings.Join(lines, "\n"))
		}
		if last := row + (len(toldCommand)+w-1)/w; last < h && !strings.HasPrefix(lines[last], " moved nothing: ") {
			t.Errorf("%dx%d: no reason after it:\n%s", w, h, strings.Join(lines, "\n"))
		}
	}
}

// Any other note is one line at the foot, as ever.
func TestAShortNoteIsOneLine(t *testing.T) {
	for name, s := range toldScreens(80, 24) {
		before := s.View()
		s.Update(MsgDone{Session: "id", Note: "moved one to home"})
		lines := s.View()
		if !slices.Equal(lines[:23], before[:23]) || strings.TrimRight(stripSGR(lines[23]), " ") != " moved one to home" {
			t.Errorf("%s:\n%s", name, strings.Join(strip(lines), "\n"))
		}
		if j := s.(interface{ Joined() []int }).Joined(); len(j) != 0 {
			t.Errorf("%s: joined %v", name, j)
		}
	}
}

// The terminal has the command as one line that it wrapped itself, which is
// what makes a copy of it one line too; and the next frame undoes that.
func TestTheTerminalHasTheCommandAsOneLine(t *testing.T) {
	for name, s := range toldScreens(80, 24) {
		before := frame(s.View())
		s.Update(MsgDone{Session: "id", Note: toldReason, Command: toldCommand})
		// Drawn twice, as it is when data arrives.
		shown := before + frameOf(s) + frameOf(s)
		has := func(rows []string) bool {
			return slices.ContainsFunc(rows, func(r string) bool { return strings.TrimRight(r, " ") == toldCommand })
		}
		if rows := tmuxJoined(t, 80, 24, enterScreen+shown, has); !has(rows) {
			t.Errorf("%s: the terminal has\n%s", name, strings.Join(rows, "\n"))
		}
		s.Update(kRune('j'))
		after := strip(s.View())
		for i := range after {
			after[i] = strings.TrimRight(after[i], " ")
		}
		same := func(rows []string) bool {
			for i := range rows {
				rows[i] = strings.TrimRight(rows[i], " ")
			}
			return slices.Equal(rows, after)
		}
		if rows := tmuxJoined(t, 80, 24, enterScreen+shown+frameOf(s), same); !same(rows) {
			t.Errorf("%s, after a key: the terminal has\n%s\nwant\n%s", name, strings.Join(rows, "\n"), fmt.Sprint(strings.Join(after, "\n")))
		}
	}
}

// Esc, q and Enter close a refusal and do nothing else; pressed again they
// do what they always do. Ctrl-C quits with one up, and another key acts.
func TestClosingARefusal(t *testing.T) {
	done := MsgDone{Session: "id", Note: toldReason, Command: toldCommand}
	for _, k := range []term.Key{kEsc, kRune('q'), {Type: term.KeyEnter}} {
		for name := range toldScreens(80, 24) {
			s, plain := toldScreens(80, 24)[name], toldScreens(80, 24)[name]
			before := strip(s.View())
			s.Update(done)
			if act := s.Update(k); act.Kind != ActNone {
				t.Errorf("%s: %+v did %+v", name, k, act)
			}
			if now := strip(s.View()); !slices.Equal(now, before) {
				t.Errorf("%s: after %+v:\n%s", name, k, strings.Join(now, "\n"))
			}
			if got, want := s.Update(k), plain.Update(k); got.Kind != want.Kind {
				t.Errorf("%s: a second %+v did %+v, want %+v", name, k, got, want)
			}
			if got, want := strip(s.View()), strip(plain.View()); !slices.Equal(got, want) {
				t.Errorf("%s: after a second %+v:\n%s\nwant\n%s", name, k, strings.Join(got, "\n"), strings.Join(want, "\n"))
			}
		}
	}
	for name, s := range toldScreens(80, 24) {
		s.Update(done)
		if act := s.Update(term.Key{Type: term.KeyCtrlC}); act.Kind != ActQuit {
			t.Errorf("%s: Ctrl-C did %+v", name, act)
		}
	}
	for name, s := range toldScreens(80, 24) {
		plain := toldScreens(80, 24)[name]
		s.Update(done)
		s.Update(kRune('?'))
		plain.Update(kRune('?'))
		if !slices.Equal(strip(s.View()), strip(plain.View())) {
			t.Errorf("%s: ? did not act", name)
		}
	}
	// In a window too small to show it, there is nothing to close.
	for name, s := range toldScreens(80, 24) {
		s.Update(done)
		s.Update(MsgResize{20, 3})
		if act := s.Update(kRune('q')); act.Kind != ActQuit {
			t.Errorf("%s, too small: q did %+v", name, act)
		}
	}
	// A short note goes with a key that acts, as ever.
	for name, s := range toldScreens(80, 24) {
		s.Update(MsgDone{Session: "id", Note: "moved one to home"})
		if act := s.Update(kRune('q')); act.Kind != ActQuit {
			t.Errorf("%s, a short note: q did %+v", name, act)
		}
	}
}

// While a line is typed the keys are the line's: q is a letter of it, Enter
// takes it and Esc leaves it. The refusal goes with them.
func TestARefusalWhileALineIsTyped(t *testing.T) {
	for _, open := range []rune{'/', '+'} {
		for _, k := range []term.Key{kEsc, kRune('q'), {Type: term.KeyEnter}} {
			s, plain := toldScreens(80, 24)["picker"].(*Model), toldScreens(80, 24)["picker"].(*Model)
			press(s, open, 'a')
			press(plain, open, 'a')
			s.Update(MsgDone{Session: "id", Note: toldReason, Command: toldCommand})
			got, want := s.Update(k), plain.Update(k)
			if got.Kind != want.Kind || s.mode != plain.mode || !slices.Equal(strip(s.View()), strip(plain.View())) {
				t.Errorf("%q, %+v: %+v, want %+v\n%s", open, k, got, want, screen(s))
			}
		}
	}
}

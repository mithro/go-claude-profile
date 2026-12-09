package tui

import (
	"strings"
	"testing"

	"github.com/mithro/go-claude-profile/internal/monitor"
	"github.com/mithro/go-claude-profile/internal/sessions"
	"github.com/mithro/go-claude-profile/internal/term"
)

func menuKeysOf(m Menu) string {
	var b strings.Builder
	for _, it := range m.Items {
		b.WriteRune(it.Key)
	}
	return b.String()
}

func TestSessionMenuOrder(t *testing.T) {
	list := defaultList() // busy, idle (running, in tmux), parked (suspended), two past
	cases := []struct {
		what     string
		s        sessions.Session
		inPicker bool
		keys     string
		whys     map[rune]string
	}{
		{"running in tmux", list[0], true, "wzRLm", map[rune]string{'z': whyNeedsSuspend, 'R': whyNeedsSuspend, 'L': "", 'm': whyNeedsSuspend}},
		{"running in tmux, monitor", list[0], false, "wzRLm", nil},
		{"suspended", list[2], false, "wrRm", map[rune]string{'r': "", 'R': ""}}, // R resumes: no claude-suspend needed,
		{"past in the picker", list[3], true, "rwm", map[rune]string{'w': whyNoPane}},
		{"past, not the picker", list[3], false, "wm", nil},
	}
	for _, c := range cases {
		m := SessionMenu(c.s, c.inPicker, Abilities{})
		if got := menuKeysOf(m); got != c.keys {
			t.Errorf("%s: items %q, want %q", c.what, got, c.keys)
		}
		for k, why := range c.whys {
			if it := m.Item(k); it == nil || it.Why != why {
				t.Errorf("%s: item %c = %+v, want Why %q", c.what, k, it, why)
			}
		}
	}
	// No tmux pane: w is there, with its Why.
	s := list[0]
	s.Tmux = nil
	if it := SessionMenu(s, true, Abilities{}).Item('w'); it == nil || it.Why != whyNoPane {
		t.Errorf("w without a pane: %+v", it)
	}
	// R on a suspended session with no pane says so, as r does.
	s = list[2]
	s.Tmux = nil
	if it := SessionMenu(s, false, Abilities{}).Item('R'); it == nil || it.Why != whyNoPane {
		t.Errorf("R on a suspended session without a pane: %+v", it)
	}
	// The first item is chosen by Enter and acts, in the picker.
	if m := SessionMenu(list[3], true, Abilities{}); m.Items[0].Kind != ActResume || m.Items[0].Why != "" {
		t.Errorf("past: first %+v", m.Items[0])
	}
}

func TestMenuKeys(t *testing.T) {
	m := SessionMenu(defaultList()[0], true, Abilities{})
	key := func(k term.Key) (*MenuItem, bool) { return m.Key(k) }
	key(term.Key{Type: term.KeyDown})
	key(term.Key{Type: term.KeyRune, Rune: 'j'})
	if m.Cur != 2 {
		t.Errorf("cursor %d after two downs", m.Cur)
	}
	key(term.Key{Type: term.KeyRune, Rune: 'k'})
	key(term.Key{Type: term.KeyUp})
	key(term.Key{Type: term.KeyUp})
	if m.Cur != 0 {
		t.Errorf("cursor %d at the top", m.Cur)
	}
	if it, closed := key(term.Key{Type: term.KeyRune, Rune: 'q'}); it != nil || closed {
		t.Errorf("an unknown letter: %v %v", it, closed)
	}
	if it, closed := key(term.Key{Type: term.KeyRune, Rune: 'L'}); it == nil || it.Kind != ActLimits || !closed {
		t.Errorf("L: %v %v", it, closed)
	}
	if it, closed := key(term.Key{Type: term.KeyEsc}); it != nil || !closed {
		t.Errorf("Esc: %v %v", it, closed)
	}
}

// Review focus 5: at the narrowest the monitor draws, the menu fits and its
// entries are cut with an ellipsis, not wrapped.
func TestMenuFitsMinWidth(t *testing.T) {
	m := SessionMenu(defaultList()[2], false, Abilities{})
	m.Title = strings.Repeat("a very long session name ", 5)
	for w := 6; w <= monitor.MinWidth+10; w++ {
		for _, colour := range []bool{false, true} {
			for _, l := range m.draw(w, colour) {
				if got := term.Width(stripSGR(l)); got > w {
					t.Fatalf("width %d: a line is %d wide: %q", w, got, l)
				}
			}
		}
	}
	lines := m.Lines(monitor.MinWidth - 1)
	if !strings.Contains(strings.Join(lines, "\n"), "…") {
		t.Errorf("nothing is cut at the narrowest:\n%s", strings.Join(lines, "\n"))
	}
	first := term.Width(lines[0])
	for _, l := range lines {
		if term.Width(l) != first {
			t.Errorf("lines of different widths: %q", l)
		}
	}
}

// With claude-suspend, z and R on a running session in a pane have no Why;
// without a pane they say so.
func TestSuspendItemsWhenAbleToSuspend(t *testing.T) {
	list := defaultList()
	can := Abilities{Suspend: true}
	m := SessionMenu(list[0], true, can)
	for _, k := range "zR" {
		if it := m.Item(k); it == nil || it.Why != "" {
			t.Errorf("%c in a pane: %+v", k, it)
		}
	}
	s := list[0]
	s.Tmux = nil
	m = SessionMenu(s, true, can)
	for _, k := range "zR" {
		if it := m.Item(k); it == nil || it.Why != whyNoPane {
			t.Errorf("%c without a pane: %+v", k, it)
		}
	}
}

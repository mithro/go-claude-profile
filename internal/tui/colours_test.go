package tui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/mithro/go-claude-profile/internal/term"
)

func testColours(n int) *Colours {
	var cs []ColourChoice
	for i := range n {
		cs = append(cs, ColourChoice{Name: fmt.Sprintf("colour %d", i), Light: fmt.Sprintf("#0000%02x", i), Dark: fmt.Sprintf("#2626%02x", i), Xterm: 16 + i})
	}
	m := NewColours("me@example.com", cs, 0)
	m.Colour = true
	m.Update(MsgResize{80, 24})
	return m
}

func pressColours(m *Colours, keys ...any) Action {
	var a Action
	for _, k := range keys {
		switch t := k.(type) {
		case term.KeyType:
			a = m.Update(term.Key{Type: t})
		case rune:
			a = m.Update(term.Key{Type: term.KeyRune, Rune: t})
		}
	}
	return a
}

func chosen(t *testing.T, m *Colours) int {
	t.Helper()
	c, ok := m.Chosen()
	if !ok {
		t.Fatal("no colour under the cursor")
	}
	return c.Xterm - 16
}

func TestColoursMovement(t *testing.T) {
	m := testColours(12)
	steps := []struct {
		keys []any
		want int
	}{
		{nil, 0},
		{[]any{term.KeyUp}, 0}, // no wrapping
		{[]any{term.KeyDown, term.KeyDown}, 2},
		{[]any{'j'}, 3},
		{[]any{'k', term.KeyUp}, 1},
		{[]any{term.KeyEnd}, 11},
		{[]any{term.KeyDown, 'j'}, 11},
		{[]any{term.KeyHome}, 0},
		{[]any{'G'}, 11},
		{[]any{'g'}, 0},
		{[]any{term.KeyPgDn}, 11}, // 18 rows of list at 24 lines
		{[]any{term.KeyPgUp}, 0},
		{[]any{term.KeyUnknown, 'x', term.KeyTab, term.KeyLeft}, 0},
	}
	for _, s := range steps {
		if a := pressColours(m, s.keys...); a.Kind != ActNone {
			t.Errorf("%v: action %v", s.keys, a.Kind)
		}
		if got := chosen(t, m); got != s.want {
			t.Errorf("after %v the cursor is on %d, want %d", s.keys, got, s.want)
		}
	}
	// The cursor starts on the colour the account has.
	if m := NewColours("me@example.com", testColours(5).Choices, 3); chosen(t, m) != 3 {
		t.Errorf("starts on %d, want 3", chosen(t, m))
	}
	if m := NewColours("me@example.com", testColours(5).Choices, 9); chosen(t, m) != 0 {
		t.Errorf("a current colour that is not in the list: starts on %d", chosen(t, m))
	}
}

func TestColoursChoosingAndLeaving(t *testing.T) {
	m := testColours(12)
	a := pressColours(m, term.KeyDown, term.KeyDown, term.KeyEnter)
	if a.Kind != ActColour || a.Account != "me@example.com" || a.Stays() {
		t.Errorf("Enter: %+v, stays %v", a, a.Stays())
	}
	if c, ok := m.Chosen(); !ok || c != m.Choices[2] {
		t.Errorf("chosen %+v, %v", c, ok)
	}
	for name, k := range map[string]any{"q": 'q', "Esc": term.KeyEsc, "Ctrl-C": term.KeyCtrlC} {
		m := testColours(12)
		if a := pressColours(m, term.KeyDown, k); a.Kind != ActQuit || a.Stays() {
			t.Errorf("%s: %+v", name, a)
		}
		// Also where the terminal is too small to draw the list.
		m.Update(MsgResize{20, 3})
		if a := pressColours(m, k); a.Kind != ActQuit {
			t.Errorf("%s on a small terminal: %+v", name, a)
		}
	}
	// ActColour is no action of the profile picker.
	for k := ActNone; k <= ActRefresh; k++ {
		if k == ActColour {
			t.Errorf("ActColour is also action %d of the profile picker", k)
		}
	}
	// Nothing to choose: Enter does nothing, on an empty list and on a
	// terminal too small to show what would be chosen.
	if a := pressColours(testColours(0), term.KeyDown, term.KeyEnter); a.Kind != ActNone {
		t.Errorf("Enter on an empty list: %+v", a)
	}
	m = testColours(3)
	m.Update(MsgResize{coloursMinW - 1, 24})
	if a := pressColours(m, term.KeyEnter); a.Kind != ActNone {
		t.Errorf("Enter on a small terminal: %+v", a)
	}
}

func TestColoursView(t *testing.T) {
	m := testColours(3)
	m.Note = "2 colours are not listed: other accounts have them."
	pressColours(m, term.KeyDown)
	raw := m.View()
	got := strip(raw)
	want := []string{
		" Colour of me@example.com",
		"",
		"          colour        xterm  light    dark     as it looks",
		"          colour 0         16  #000000  #262600  me@example.com",
		" ▸        colour 1         17  #000001  #262601  me@example.com",
		"          colour 2         18  #000002  #262602  me@example.com",
	}
	for i, w := range want {
		if strings.TrimRight(got[i], " ") != w {
			t.Errorf("line %d: %q, want %q", i, got[i], w)
		}
	}
	if got[22] != term.Fit(" 2 colours are not listed: other accounts have them.", 80) {
		t.Errorf("the note: %q", got[22])
	}
	if !strings.HasPrefix(got[23], " ↑↓ move · Enter choose · q leave") || !strings.HasSuffix(got[23], " 2/3 ") {
		t.Errorf("the last line: %q", got[23])
	}
	// The swatch is the colour as a background, the sample the account in
	// it; the row under the cursor keeps both.
	for i, n := range []int{16, 17, 18} {
		l := raw[3+i]
		if !strings.Contains(l, fmt.Sprintf("\x1b[48;5;%dm      \x1b[0m", n)) || !strings.Contains(l, fmt.Sprintf("\x1b[38;5;%dmme@example.com", n)) {
			t.Errorf("row %d: %q", i, l)
		}
		if under := strings.Contains(l, "\x1b[7m"); under != (i == 1) {
			t.Errorf("row %d in reverse video: %v", i, under)
		}
	}

	// Without colours: no colour is sent, the list says why there are no
	// swatches, and everything else is where it was.
	m.Colour = false
	plainRaw := m.View()
	for i, l := range plainRaw {
		if strings.Contains(l, "\x1b[48;") || strings.Contains(l, "\x1b[38;") {
			t.Errorf("line %d sends a colour with colours off: %q", i, l)
		}
	}
	plainGot := strip(plainRaw)
	if strings.TrimRight(plainGot[1], " ") != " The swatches are not shown: colours are off (NO_COLOR)." {
		t.Errorf("line 1 without colours: %q", plainGot[1])
	}
	for i := range got {
		if i != 1 && plainGot[i] != got[i] {
			t.Errorf("line %d differs without colours: %q, with: %q", i, plainGot[i], got[i])
		}
	}
}

// What comes from outside (the account, and a name or value should one
// ever be read from a file) cannot reach the terminal as a control
// sequence.
func TestColoursViewSendsNoControlCharactersFromItsData(t *testing.T) {
	m := NewColours("me\x1b[31m@example.com\x07", []ColourChoice{{Name: "a\x1b]0;x\x07", Light: "#\x1b[2J", Dark: "\r\n", Xterm: 20}}, 0)
	m.Note = "note\x1b[2J"
	m.Update(MsgResize{80, 10})
	for i, l := range strip(m.View()) {
		if strings.ContainsAny(l, "\x1b\r\n\x07") {
			t.Errorf("line %d: %q", i, l)
		}
	}
}

// Every line fills its row exactly at every size, with or without
// colours, wherever the cursor is, and every cell starts at the same
// column in every row.
func TestColoursEveryLineIsTheTerminalsWidth(t *testing.T) {
	const wide = "日本語🚀é👨‍👩‍👧@例え.jp"
	checked := 0
	for w := 1; w <= 160; w++ {
		for _, h := range []int{1, coloursMinH - 1, coloursMinH, 13, 40}[w%2 : w%2+4] {
			for _, account := range []string{"me@example.com", wide} {
				m := testColours(12)
				m.Account, m.Colour = account, w%3 != 0
				m.Choices[4].Name = wide
				m.Note = wide + wide + wide
				m.Update(MsgResize{w, h})
				for step := range 14 {
					got := strip(m.View())
					if len(got) != h {
						t.Fatalf("%dx%d: %d lines", w, h, len(got))
					}
					for i, l := range got {
						checked++
						if strings.ContainsAny(l, "\x1b\r\n") {
							t.Fatalf("%dx%d step %d: line %d holds a control character: %q", w, h, step, i, l)
						}
						if n := term.Width(l); n != w {
							t.Fatalf("%dx%d step %d: line %d is %d columns: %q", w, h, step, i, n, l)
						}
					}
					if w >= coloursMinW && h >= coloursMinH {
						rows := h - coloursTop - coloursBottom
						cur := 0
						for i, l := range got[coloursTop : coloursTop+rows] {
							if strings.TrimSpace(l) == "" {
								continue
							}
							if strings.HasPrefix(l, " "+symCursor) {
								cur++
							}
							// The hex values are ASCII and sit after the
							// name, whose cell is 12 columns whatever it
							// holds: # at columns 31 and 40.
							if !hashAt(l, 31) || !hashAt(l, 40) {
								t.Fatalf("%dx%d step %d: row %d's values are not in their columns: %q", w, h, step, i, l)
							}
						}
						if cur != 1 {
							t.Fatalf("%dx%d step %d: %d rows have the cursor:\n%s", w, h, step, cur, strings.Join(got, "\n"))
						}
					}
					pressColours(m, term.KeyDown)
				}
			}
		}
	}
	if checked == 0 {
		t.Fatal("nothing was checked")
	}
}

// hashAt reports whether the character at column col of l is #.
func hashAt(l string, col int) bool {
	at := 0
	for _, r := range l {
		if at == col {
			return r == '#'
		}
		if at > col {
			return false
		}
		at += term.RuneWidth(r)
	}
	return false
}

// A list longer than the screen scrolls to keep the cursor in sight.
func TestColoursScrolls(t *testing.T) {
	m := testColours(12)
	m.Update(MsgResize{80, coloursMinH}) // two rows of list
	seen := func() []string {
		var names []string
		for _, l := range strip(m.View())[coloursTop : coloursTop+2] {
			names = append(names, strings.Join(strings.Fields(l[colCursor+colSwatch:])[:2], " "))
		}
		return names
	}
	if got := seen(); got[0] != "colour 0" || got[1] != "colour 1" {
		t.Errorf("at first: %q", got)
	}
	pressColours(m, term.KeyDown, term.KeyDown, term.KeyDown)
	if got := seen(); got[0] != "colour 2" || got[1] != "colour 3" || chosen(t, m) != 3 {
		t.Errorf("after three down: %q, cursor %d", got, chosen(t, m))
	}
	pressColours(m, term.KeyUp, term.KeyUp)
	if got := seen(); got[0] != "colour 1" || got[1] != "colour 2" {
		t.Errorf("after two up: %q", got)
	}
	pressColours(m, term.KeyEnd)
	if got := seen(); got[0] != "colour 10" || got[1] != "colour 11" {
		t.Errorf("at the end: %q", got)
	}
	// A taller terminal shows the rows above again rather than blanks.
	m.Update(MsgResize{80, 30})
	if got := strip(m.View()); !strings.Contains(got[coloursTop], "colour 0") {
		t.Errorf("after enlarging: %q", got[coloursTop])
	}
}

func TestColoursTooSmall(t *testing.T) {
	m := testColours(12)
	m.Update(MsgResize{coloursMinW - 1, 20})
	got := strip(m.View())
	if len(got) != 20 || !strings.HasPrefix(got[0], "The list of colours needs 56×8; this terminal is 55×20.") || !strings.Contains(got[1], "q and: claude-profile colour ACCOUNT") {
		t.Errorf("%q", got[:2])
	}
	m.Update(MsgResize{0, 0})
	if got := m.View(); len(got) != 0 {
		t.Errorf("a terminal of no size: %q", got)
	}
}

// View changes nothing: the cursor and the scroll position are set by
// Update, on a key and on a resize alike.
func TestColoursViewChangesNothing(t *testing.T) {
	m := testColours(30)
	pressColours(m, term.KeyEnd)
	for _, size := range []MsgResize{{80, 24}, {80, 10}, {40, 5}, {80, 40}, {80, 9}} {
		m.Update(size)
		before := *m
		first := strings.Join(m.View(), "\n")
		if *m.snapshot() != *before.snapshot() {
			t.Errorf("%dx%d: View changed the list from %+v to %+v", size.W, size.H, before.snapshot(), m.snapshot())
		}
		if again := strings.Join(m.View(), "\n"); again != first {
			t.Errorf("%dx%d: a second View differs", size.W, size.H)
		}
		if m.small() {
			continue
		}
		// The cursor is on the screen without a key being pressed.
		if !strings.Contains(first, "30/30") || !strings.Contains(first, "colour 29") {
			t.Errorf("%dx%d: the cursor's colour is not on the screen:\n%s", size.W, size.H, first)
		}
	}
	// A list made with the cursor far down shows it at once.
	m = NewColours("me@example.com", testColours(40).Choices, 39)
	if view := strings.Join(m.View(), "\n"); !strings.Contains(view, "colour 39") {
		t.Errorf("the first View lacks the cursor's colour:\n%s", view)
	}
}

// snapshot is what of the list View could change.
func (m *Colours) snapshot() *[4]int { return &[4]int{m.W, m.H, m.sel, m.off} }

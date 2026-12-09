package tui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/mithro/go-claude-profile/internal/term"
)

// footer is the screen's last line, with its escape sequences.
func footerOf(lines []string) string { return lines[len(lines)-1] }

// The new profile's name is edited where the cursor is: Left, Right and
// the rest move in it and leave the prompt open, and Enter takes the line
// as it is, wherever the cursor is.
func TestTheNewProfilesNameIsEditedAtTheCursor(t *testing.T) {
	m := testModel("")
	press(m, '+', "wrk", term.KeyLeft, term.KeyLeft)
	if m.mode != modeName || m.focus != focusLeft {
		t.Fatalf("Left in the name left it: mode %d focus %d", m.mode, m.focus)
	}
	press(m, 'o', term.KeyEnd, "-2", term.KeyHome, term.KeyDelete, 'W', term.KeyRight, term.KeyRight)
	if got, cur := m.input.String(), m.input.cur; got != "Work-2" || cur != 3 {
		t.Errorf("line %q cursor %d", got, cur)
	}
	act := press(m, term.KeyEnter)
	if act.Kind != ActNewProfile || act.Name != "Work-2" {
		t.Errorf("Enter with the cursor inside: %+v", act)
	}
}

func TestTheNameTakesEveryEditingKey(t *testing.T) {
	m := testModel("")
	press(m, '+', "my work", term.KeyHome)
	m.Update(term.Key{Type: term.KeyRight, Ctrl: true}) // after "my"
	press(m, term.KeyCtrlK, "-own", term.KeyCtrlA, term.KeyCtrlE, term.KeyAltB, term.KeyAltF)
	if got, cur := m.input.String(), m.input.cur; got != "my-own" || cur != 6 {
		t.Fatalf("line %q cursor %d", got, cur)
	}
	press(m, term.KeyAltBackspace)
	if got := m.input.String(); got != "my-" {
		t.Fatalf("Alt-Backspace: %q", got)
	}
	press(m, term.KeyCtrlW)
	if got := m.input.String(); got != "" {
		t.Fatalf("Ctrl-W: %q", got)
	}
	press(m, "abc", term.KeyLeft, term.KeyCtrlU)
	if got := m.input.String(); got != "c" || m.mode != modeName {
		t.Fatalf("Ctrl-U: %q, mode %d", got, m.mode)
	}
}

// The cursor is drawn where it is: a block at the end, the character
// under it reversed anywhere else, and nothing on the line moves for it.
func TestTheCursorIsDrawnWhereItIs(t *testing.T) {
	m := testModel("")
	m.Update(MsgResize{100, 20})
	press(m, '+', "work")
	end := footerOf(m.View())
	if !strings.Contains(end, "work█") {
		t.Errorf("cursor at the end: %q", end)
	}
	press(m, term.KeyLeft, term.KeyLeft)
	mid := footerOf(m.View())
	if !strings.Contains(mid, "wo\x1b[7mr\x1b[0mk") {
		t.Errorf("cursor on the r: %q", mid)
	}
	a, b := strip([]string{end})[0], strip([]string{mid})[0]
	if term.Width(a) != 100 || strings.Replace(a, "█", " ", 1) != b {
		t.Errorf("the line moved for the cursor:\n%q\n%q", a, b)
	}
	// Nor for a wide character under it.
	press(m, term.KeyEnd, "日本", term.KeyLeft)
	a = strip([]string{footerOf(m.View())})[0]
	press(m, term.KeyHome)
	if b := strip([]string{footerOf(m.View())})[0]; term.Width(a) != 100 || strings.Index(a, "Enter") != strings.Index(b, "Enter") {
		t.Errorf("the line moved for the cursor:\n%q\n%q", a, b)
	}
}

// A cursor on a letter with a combining mark is drawn on the whole
// letter, and the hint does not move for it.
func TestTheCursorOnACombiningMark(t *testing.T) {
	m := testModel("")
	m.Update(MsgResize{100, 20})
	press(m, '+', "caféx")
	end := strip([]string{footerOf(m.View())})[0]
	press(m, term.KeyLeft, term.KeyLeft)
	raw := footerOf(m.View())
	if !strings.Contains(raw, "caf\x1b[7mé\x1b[0mx") {
		t.Errorf("cursor on é: %q", raw)
	}
	if mid := strip([]string{raw})[0]; strings.Replace(end, "█", " ", 1) != mid {
		t.Errorf("the line moved for the cursor:\n%q\n%q", end, mid)
	}
}

// A line longer than its room scrolls to keep the cursor in sight, in
// exactly the terminal's width, and the hint keeps its place.
func TestALongLineScrollsToTheCursor(t *testing.T) {
	for _, w := range []int{72, 100} {
		m := testModel("")
		m.Update(MsgResize{w, 20})
		long := strings.Repeat("abcdefghij", 15) + "END"
		press(m, '+', long)
		checkSize(t, m, fmt.Sprint(w, " long name"))
		s := strip([]string{footerOf(m.View())})[0]
		// The hint is whole where there is room for it beside a useful
		// width of the line, at 100 columns; at 72 it is cut.
		hint := w >= 100
		if !strings.Contains(s, "END█") || strings.Contains(s, "Esc cancel") != hint || !strings.Contains(s, "Enter create") {
			t.Errorf("%d: the end of a long line: %q", w, s)
		}
		press(m, term.KeyHome)
		checkSize(t, m, fmt.Sprint(w, " long name, at its start"))
		raw := footerOf(m.View())
		if !strings.Contains(raw, "(a@example.com): \x1b[0m\x1b[7ma\x1b[0mbcdefghij") || strings.Contains(raw, "Esc cancel") != hint || !strings.Contains(raw, "Enter create") {
			t.Errorf("%d: the start of a long line: %q", w, raw)
		}
	}
	// The filter, in the narrowest terminal, the same.
	m := testModel("")
	load(m)
	m.Update(MsgResize{72, 14})
	press(m, '/', strings.Repeat("x", 100), term.KeyHome)
	checkSize(t, m, "long filter")
	if raw := footerOf(m.View()); !strings.Contains(raw, "\x1b[7mx\x1b[0m") {
		t.Errorf("the cursor of a long filter: %q", raw)
	}
}

// In the filter, Left and Right edit: they neither leave the filter nor
// move between the panes, and a key that only moves in the line leaves
// the session cursor where it is.
func TestLeftAndRightEditTheFilter(t *testing.T) {
	m := testModel("")
	load(m)
	press(m, '/', "WRK", term.KeyLeft, term.KeyLeft)
	if m.mode != modeFilter || m.focus != focusRight {
		t.Fatalf("Left in the filter: mode %d focus %d", m.mode, m.focus)
	}
	press(m, 'O', term.KeyRight, term.KeyRight, term.KeyRight)
	if m.mode != modeFilter || m.filter != "WORK" {
		t.Fatalf("filter %q mode %d", m.filter, m.mode)
	}
	if s := screen(m); !strings.Contains(s, "session  (2) /WORK") {
		t.Errorf("the edited filter is not applied:\n%s", s)
	}
	m.rsel = numActions + 1
	press(m, term.KeyHome, term.KeyEnd, term.KeyLeft)
	if m.rsel != numActions+1 {
		t.Errorf("moving in the line moved the session cursor to %d", m.rsel)
	}
	// Out of the filter, Left is back as before.
	press(m, term.KeyEsc, term.KeyLeft)
	if m.focus != focusLeft {
		t.Errorf("Left after the filter: focus %d", m.focus)
	}
}

// The config chooser has no line being typed: Left there is still back to
// the name, which keeps its text and its cursor.
func TestLeftInTheChooserIsStillBack(t *testing.T) {
	m := testModel("")
	m.Configs = []Config{{Name: "default"}, {Name: "clean"}}
	press(m, '+', "fresh", term.KeyLeft, term.KeyEnter)
	if m.mode != modeConfig {
		t.Fatalf("mode %d", m.mode)
	}
	press(m, term.KeyLeft)
	if m.mode != modeName || m.input.String() != "fresh" || m.input.cur != 4 {
		t.Errorf("Left in the chooser: mode %d, %q cursor %d", m.mode, m.input.String(), m.input.cur)
	}
}

// migrate's filter is the same editor: Left edits it and is not back, and
// what is pasted goes in at the cursor.
func TestMigrateFilterIsEditedAtTheCursor(t *testing.T) {
	m := migrateModel("work", "other", true, false, false)
	pressM(m, '/', "BLD", term.KeyLeft, term.KeyLeft)
	if !m.typing || m.step != stepSession {
		t.Fatalf("Left in the filter: typing %v step %d", m.typing, m.step)
	}
	pressM(m, 'U')
	if act := pasteM(m, "I"); act.Kind != ActNone {
		t.Fatalf("paste: %+v", act)
	}
	wantScreen(t, m, "edited", "session  (1) /BUILD")
	if raw := strings.Join(m.View(), "\n"); !strings.Contains(raw, "BUI\x1b[7mL\x1b[0mD") {
		t.Errorf("the cursor is not on the L:\n%q", raw)
	}
	m.Update(term.Key{Type: term.KeyLeft, Ctrl: true})
	pressM(m, term.KeyCtrlK, term.KeyEnter)
	if m.typing || m.filter != "" {
		t.Errorf("Ctrl-K from the start: typing %v filter %q", m.typing, m.filter)
	}
}

// In a narrow terminal the hint is cut, not dropped: a refused name still
// says so beside it, in red.
func TestARefusedNameSaysSoAt72Columns(t *testing.T) {
	m := testModel("")
	m.Colour = true
	m.Update(MsgResize{72, 14})
	m.CheckName = func(string) string { return "invalid profile name" }
	press(m, '+', "a b", term.KeyEnter)
	checkSize(t, m, "refused at 72")
	raw := footerOf(m.View())
	if !strings.Contains(raw, "\x1b[31m not a name") {
		t.Errorf("the refusal is not shown at 72 columns: %q", raw)
	}
}

// Where the hint is cut, how much of it shows and where depends on the
// width and the label only, never on what is typed; a long address in
// the label leaves the line its columns and the hint what is left.
func TestACutHintDoesNotMoveWithTheText(t *testing.T) {
	label := " Name for the new profile (someone.long@example.org.uk): "
	hint := "   not a name that can be used"
	at := map[int]int{}
	for _, text := range []string{"", "a", "abcdef", strings.Repeat("x", 40)} {
		for _, w := range []int{72, 100} {
			var e lineEditor
			e.set(text)
			got := strip([]string{typedLine(w, label, &e, hint, plain)})[0]
			if term.Width(got) != w {
				t.Errorf("%d columns, %q: %d wide: %q", w, text, term.Width(got), got)
			}
			// The hint is what follows the label and the line: " n…" at
			// 72 columns, whole at 100.
			i := len(label) + strings.Index(got[len(label):], " n")
			if i < len(label) || !strings.HasPrefix(" not a name that can be used", strings.TrimSuffix(got[i:], "…")) {
				t.Errorf("%d columns, %q: no hint: %q", w, text, got)
				continue
			}
			if prev, ok := at[w]; ok && prev != term.Width(got[:i]) {
				t.Errorf("%d columns, %q: the hint at column %d, not %d", w, text, term.Width(got[:i]), prev)
			}
			at[w] = term.Width(got[:i])
		}
	}
}

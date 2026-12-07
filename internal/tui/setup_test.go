package tui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/mithro/go-claude-profile/internal/term"
)

func setupModel() *Model {
	m := testModel("")
	m.Setups = []Setup{
		{Name: "default", About: "your usual: what ~/.claude has"},
		{Name: "clean", About: "nothing but the status line"},
		{Name: "work", About: "from default, with 1 setting"},
	}
	return m
}

// With setups to choose from, the name is followed by the chooser, and
// Enter there makes the profile with the setup under the cursor.
func TestNewProfileAsksForItsSetup(t *testing.T) {
	m := setupModel()
	if act := press(m, '+', "fresh", term.KeyEnter); act.Kind != ActNone || m.mode != modeSetup {
		t.Fatalf("after the name: %+v, mode %d", act, m.mode)
	}
	s := screen(m)
	for _, want := range []string{"new profile fresh: what it starts with", symCursor + " default", "clean", "nothing but the status line", "work", "Esc back"} {
		if !strings.Contains(s, want) {
			t.Errorf("the chooser lacks %q:\n%s", want, s)
		}
	}
	checkSize(t, m, "the setup chooser")
	// The first one is the usual, and is what Enter takes.
	act := press(m, term.KeyEnter)
	if act.Kind != ActNewProfile || act.Name != "fresh" || act.Setup != "default" {
		t.Errorf("Enter on the first setup: %+v", act)
	}
}

func TestSetupChooserKeys(t *testing.T) {
	for _, tc := range []struct {
		keys []any
		want string
	}{
		{[]any{term.KeyDown}, "clean"},
		{[]any{'j', 'j'}, "work"},
		{[]any{term.KeyDown, term.KeyDown, term.KeyDown, term.KeyDown}, "work"},
		{[]any{term.KeyUp}, "default"},
		{[]any{term.KeyEnd}, "work"},
		{[]any{term.KeyEnd, term.KeyHome}, "default"},
		{[]any{term.KeyEnd, 'k'}, "clean"},
	} {
		m := setupModel()
		press(m, '+', "fresh", term.KeyEnter)
		press(m, tc.keys...)
		if act := press(m, term.KeyEnter); act.Kind != ActNewProfile || act.Setup != tc.want || act.Name != "fresh" {
			t.Errorf("%v: %+v, want setup %s", tc.keys, act, tc.want)
		}
	}
}

// Esc goes back to the name, which is still there to change.
func TestSetupChooserEscGoesBackToTheName(t *testing.T) {
	m := setupModel()
	press(m, '+', "fresh", term.KeyEnter, term.KeyDown)
	if act := press(m, term.KeyEsc); act.Kind != ActNone || m.mode != modeName || m.input != "fresh" {
		t.Fatalf("Esc: %+v, mode %d, input %q", act, m.mode, m.input)
	}
	press(m, "er", term.KeyEnter)
	// The chooser starts at the top again.
	if act := press(m, term.KeyEnter); act.Name != "fresher" || act.Setup != "default" {
		t.Errorf("after changing the name: %+v", act)
	}
}

// Without setups the name alone makes the profile, as before.
func TestNewProfileWithoutSetups(t *testing.T) {
	m := testModel("")
	if act := press(m, '+', "fresh", term.KeyEnter); act.Kind != ActNewProfile || act.Setup != "" {
		t.Errorf("%+v", act)
	}
}

// Many setups scroll, the selected one stays on screen, and every line
// keeps the screen's width at any size.
func TestSetupChooserScrollsAndKeepsItsWidth(t *testing.T) {
	m := setupModel()
	for i := range 40 {
		m.Setups = append(m.Setups, Setup{Name: fmt.Sprintf("setup-%02d", i), About: strings.Repeat("long ", 40)})
	}
	press(m, '+', "fresh", term.KeyEnter, term.KeyEnd)
	for _, size := range [][2]int{{100, 30}, {72, 14}, {80, 16}, {140, 50}} {
		m.Update(MsgResize{W: size[0], H: size[1]})
		checkSize(t, m, fmt.Sprintf("%dx%d", size[0], size[1]))
		if s := screen(m); !strings.Contains(s, symCursor+" setup-39") {
			t.Errorf("%dx%d: the selected setup is not on screen:\n%s", size[0], size[1], s)
		}
	}
	lines := strip(m.View())
	if top := lines[1]; !strings.Contains(top, "more") {
		t.Errorf("the top border does not say there is more above: %q", top)
	}
}

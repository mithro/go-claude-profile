package tui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/mithro/go-claude-profile/internal/term"
)

func configModel() *Model {
	m := testModel("")
	m.Configs = []Config{
		{Name: "default", About: "your usual: what ~/.claude has"},
		{Name: "clean", About: "nothing but the status line"},
		{Name: "work", About: "from default, with 1 setting"},
	}
	return m
}

// With configs to choose from, the name is followed by the chooser, and
// Enter there makes the profile with the config under the cursor.
func TestNewProfileAsksForItsConfig(t *testing.T) {
	m := configModel()
	if act := press(m, '+', "fresh", term.KeyEnter); act.Kind != ActNone || m.mode != modeConfig {
		t.Fatalf("after the name: %+v, mode %d", act, m.mode)
	}
	s := screen(m)
	for _, want := range []string{"new profile fresh: what it starts with", symCursor + " default", "clean", "nothing but the status line", "work", "Esc back"} {
		if !strings.Contains(s, want) {
			t.Errorf("the chooser lacks %q:\n%s", want, s)
		}
	}
	checkSize(t, m, "the config chooser")
	// The first one is the usual, and is what Enter takes.
	act := press(m, term.KeyEnter)
	if act.Kind != ActNewProfile || act.Name != "fresh" || act.Config != "default" {
		t.Errorf("Enter on the first config: %+v", act)
	}
}

func TestConfigChooserKeys(t *testing.T) {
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
		m := configModel()
		press(m, '+', "fresh", term.KeyEnter)
		press(m, tc.keys...)
		if act := press(m, term.KeyEnter); act.Kind != ActNewProfile || act.Config != tc.want || act.Name != "fresh" {
			t.Errorf("%v: %+v, want config %s", tc.keys, act, tc.want)
		}
	}
}

// Esc goes back to the name, which is still there to change.
func TestConfigChooserEscGoesBackToTheName(t *testing.T) {
	m := configModel()
	press(m, '+', "fresh", term.KeyEnter, term.KeyDown)
	if act := press(m, term.KeyEsc); act.Kind != ActNone || m.mode != modeName || m.input.String() != "fresh" {
		t.Fatalf("Esc: %+v, mode %d, input %q", act, m.mode, m.input.String())
	}
	press(m, "er", term.KeyEnter)
	// The chooser starts at the top again.
	if act := press(m, term.KeyEnter); act.Name != "fresher" || act.Config != "default" {
		t.Errorf("after changing the name: %+v", act)
	}
}

// The chooser starts on the config named after the profile, when there is
// one: that is the config new gives it without being told.
func TestConfigChooserStartsOnTheProfilesOwn(t *testing.T) {
	m := configModel()
	press(m, '+', "work", term.KeyEnter)
	if s := screen(m); !strings.Contains(s, symCursor+" work") {
		t.Errorf("the cursor is not on work:\n%s", s)
	}
	checkSize(t, m, "the config chooser on the profile's own")
	if act := press(m, term.KeyEnter); act.Kind != ActNewProfile || act.Name != "work" || act.Config != "work" {
		t.Errorf("Enter: %+v", act)
	}
	// Another name starts at the top, as before.
	m = configModel()
	press(m, '+', "worker", term.KeyEnter)
	if act := press(m, term.KeyEnter); act.Config != "default" {
		t.Errorf("Enter for worker: %+v", act)
	}
}

// With StartConfig given, the chooser starts where it says for the name
// and the account the "+" was pressed under: the account's own config
// comes after the profile's (issue #68).
func TestConfigChooserStartsOnTheAccountsConfig(t *testing.T) {
	var asked []string
	start := func(name, account string) string {
		asked = append(asked, name+"|"+account)
		switch {
		case name == "work":
			return "work"
		case account == "b@example.com":
			return "b@example.com"
		}
		return "default"
	}
	for _, tc := range []struct {
		keys        []any
		name, want  string
		wantAccount string
	}{
		{[]any{'+'}, "fresh", "default", "a@example.com"},
		{[]any{term.KeyDown, term.KeyDown, term.KeyDown, '+'}, "fresh", "b@example.com", "b@example.com"},
		{[]any{term.KeyDown, term.KeyDown, term.KeyDown, '+'}, "work", "work", "b@example.com"},
		{[]any{term.KeyEnd}, "fresh", "default", ""},
	} {
		m := configModel()
		m.Configs = append(m.Configs, Config{Name: "b@example.com", About: "from clean"})
		m.StartConfig = start
		asked = nil
		press(m, tc.keys...)
		if m.mode != modeName {
			press(m, term.KeyEnter) // Enter on "+ new profile" asks for the name
		}
		press(m, tc.name, term.KeyEnter)
		if want := tc.name + "|" + tc.wantAccount; len(asked) != 1 || asked[0] != want {
			t.Errorf("%v %s: asked %q, want %q", tc.keys, tc.name, asked, want)
		}
		if s := screen(m); !strings.Contains(s, symCursor+" "+tc.want) {
			t.Errorf("%v %s: the cursor is not on %s:\n%s", tc.keys, tc.name, tc.want, s)
		}
		if act := press(m, term.KeyEnter); act.Kind != ActNewProfile || act.Config != tc.want {
			t.Errorf("%v %s: Enter: %+v, want config %s", tc.keys, tc.name, act, tc.want)
		}
	}
}

// Without configs the name alone makes the profile, as before.
func TestNewProfileWithoutConfigs(t *testing.T) {
	m := testModel("")
	if act := press(m, '+', "fresh", term.KeyEnter); act.Kind != ActNewProfile || act.Config != "" {
		t.Errorf("%+v", act)
	}
}

// Many configs scroll, the selected one stays on screen, and every line
// keeps the screen's width at any size.
func TestConfigChooserScrollsAndKeepsItsWidth(t *testing.T) {
	m := configModel()
	for i := range 40 {
		m.Configs = append(m.Configs, Config{Name: fmt.Sprintf("config-%02d", i), About: strings.Repeat("long ", 40)})
	}
	press(m, '+', "fresh", term.KeyEnter, term.KeyEnd)
	for _, size := range [][2]int{{100, 30}, {72, 14}, {80, 16}, {140, 50}} {
		m.Update(MsgResize{W: size[0], H: size[1]})
		checkSize(t, m, fmt.Sprintf("%dx%d", size[0], size[1]))
		if s := screen(m); !strings.Contains(s, symCursor+" config-39") {
			t.Errorf("%dx%d: the selected config is not on screen:\n%s", size[0], size[1], s)
		}
	}
	lines := strip(m.View())
	if top := lines[1]; !strings.Contains(top, "more") {
		t.Errorf("the top border does not say there is more above: %q", top)
	}
}

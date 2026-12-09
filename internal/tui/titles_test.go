package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/mithro/go-claude-profile/internal/resume"
	"github.com/mithro/go-claude-profile/internal/sessions"
	"github.com/mithro/go-claude-profile/internal/term"
)

// A title Claude Code generated is marked "~ " where it stands in the
// label's cell; a name is drawn as it was. Nothing else on the row moves,
// and the row is as wide as before.
func TestAGeneratedTitleIsMarkedInItsCell(t *testing.T) {
	for _, size := range [][2]int{{72, 24}, {80, 24}, {110, 30}, {200, 60}} {
		m := testModel("")
		m.Update(MsgResize{size[0], size[1]})
		list := []sessions.Session{
			sess("default", "id-named", sessions.Past, "", "a-name", time.Hour),
			sess("default", "id-titled", sessions.Past, "", "", 2*time.Hour),
			sess("default", "id-prompt", sessions.Past, "", "", 3*time.Hour),
		}
		list[0].LabelKind = resume.KindSet
		for i := range list {
			list[i].Cwd = "/srv/x" // outside the home directory: no "~" but the mark's
		}
		m.Update(MsgSnapshot{sessions.Snapshot{}})
		m.Update(MsgSessions{"default", list})
		m.Update(MsgDescribed{Profile: "default", ID: "id-named", Label: "ignored", Kind: resume.KindGenerated})
		m.Update(MsgDescribed{Profile: "default", ID: "id-titled", Label: "Generated title", Kind: resume.KindGenerated, Cwd: "/srv/x"})
		m.Update(MsgDescribed{Profile: "default", ID: "id-prompt", Label: `"a prompt"`, Kind: resume.KindPrompt, Cwd: "/srv/x"})
		checkSize(t, m, "with a generated title")
		lines := strip(m.View())
		nameRow, nameCol := position(lines, "a-name")
		titleRow, titleCol := position(lines, "~ Generated")
		promptRow, promptCol := position(lines, `"a prompt"`)
		if nameRow < 0 || titleRow != nameRow+1 || promptRow != nameRow+2 {
			t.Fatalf("%v: rows %d %d %d:\n%s", size, nameRow, titleRow, promptRow, strings.Join(lines, "\n"))
		}
		if titleCol != nameCol || promptCol != nameCol {
			t.Errorf("%v: the labels start in columns %d, %d and %d", size, nameCol, titleCol, promptCol)
		}
		if strings.Contains(lines[nameRow], "~") || strings.Contains(lines[promptRow], "~") {
			t.Errorf("%v: a name or a prompt is marked:\n%s\n%s", size, lines[nameRow], lines[promptRow])
		}
		// The mark is inside the cell: a title too long for it is cut,
		// and the line is no wider.
		long := sess("default", "id-long", sessions.Past, "", "", time.Hour)
		long.Cwd = "/srv/x"
		m.Update(MsgSessions{"default", []sessions.Session{long}})
		m.Update(MsgDescribed{Profile: "default", ID: "id-long", Label: strings.Repeat("long title ", 40), Kind: resume.KindGenerated, Cwd: "/srv/x"})
		checkSize(t, m, "with a long generated title")
		if r, c := position(strip(m.View()), "~ long"); r < 0 || c != nameCol {
			t.Errorf("%v: the long title is at row %d column %d, want column %d", size, r, c, nameCol)
		}
	}
}

func TestHelpSaysWhatTheMarkMeans(t *testing.T) {
	m := testModel("")
	load(m)
	var all []string
	for _, l := range m.helpLines(60) {
		all = append(all, ansiRE.ReplaceAllString(l, ""))
		if w := term.Width(all[len(all)-1]); w != 60 {
			t.Errorf("a help line is %d columns wide: %q", w, l)
		}
	}
	if s := strings.Join(all, "\n"); !strings.Contains(s, "~ title") || !strings.Contains(s, "generated") {
		t.Errorf("the help does not explain the mark:\n%s", s)
	}
}

// Every key of both help screens is followed by a space before its text.
func TestHelpKeysKeepASpace(t *testing.T) {
	m := testModel("")
	screens := map[string][]string{"picker": m.helpLines(100), "monitor": helpLines(100, monitorKeys)}
	for name, lines := range screens {
		for _, l := range lines {
			l = stripSGR(l)
			for _, bad := range []string{"suspendedsuspended", "Enter Enteropens", "Enter Enterthe"} {
				if strings.Contains(l, bad) {
					t.Errorf("%s help runs a key into its text: %q", name, l)
				}
			}
		}
	}
	// The text of every line of a screen starts in the same column: the
	// suspended symbol's line and Enter's are as far in as the others.
	for name, lines := range screens {
		col := map[int]bool{}
		for _, l := range lines {
			l = stripSGR(l)
			for _, text := range []string{"suspended in a tmux pane", "move; also PgUp"} {
				if i := strings.Index(l, text); i >= 0 {
					col[runeIndex(l, text)] = true
				}
			}
		}
		if len(col) != 1 {
			t.Errorf("%s help: the text starts in columns %v", name, col)
		}
	}
}

package monitor

import (
	"strings"
	"testing"

	"github.com/mithro/go-claude-profile/internal/sessions"
	"github.com/mithro/go-claude-profile/internal/term"
	"github.com/mithro/go-claude-profile/internal/tmux"
)

func inPane(id, tmuxSession, index, window string) Session {
	s := Session{Session: sessions.Session{Profile: "work", ID: id, Label: "s-" + id, Status: "idle"}}
	if tmuxSession != "" {
		s.Tmux = &tmux.Pane{Session: tmuxSession, WindowIndex: index, WindowName: window}
	}
	return s
}

// A profile's sessions are grouped under a row for each tmux session, in
// the order of their names, each one's in the order of its windows'
// indexes (10 after 2), and the ones in no tmux pane last.
func TestSessionsByTmuxSession(t *testing.T) {
	snap := Snapshot{Profiles: []Slice{{Profile: "work", Account: "w@example.com", Present: true, Sessions: 5}},
		Sessions: []Session{inPane("a", "", "", ""), inPane("b", "zeta", "10", "ten"), inPane("c", "alpha", "3", "x"),
			inPane("d", "zeta", "2", "two"), inPane("e", "alpha", "1", "y")}}
	var got []string
	for _, r := range Rows(snap) {
		switch r.Kind {
		case "tmux":
			got = append(got, "["+r.Name+"]")
		case "session":
			got = append(got, r.Where)
		default:
			got = append(got, r.Kind)
		}
	}
	want := "blank account profile [alpha] 1:y 3:x [zeta] 2:two 10:ten [(no tmux)] "
	if s := strings.Join(got, " "); s != want {
		t.Errorf("rows are %q, want %q", s, want)
	}
}

// The window's name is whole when the terminal has room for it, however
// long; cut only when it has not, and then the row is still as wide as
// the terminal.
func TestWhereIsWhole(t *testing.T) {
	long := "a-window-name-of-thirty-chars!"
	snap := Snapshot{Profiles: []Slice{{Profile: "work", Account: "w@example.com", Present: true, Sessions: 2}},
		Sessions: []Session{inPane("a", "proj", "12", long), inPane("b", "proj", "3", "sh")}}
	rows := Rows(snap)
	if w := WhereWidth(rows); w != len("12:"+long) {
		t.Fatalf("where is %d wide", w)
	}
	for _, width := range []int{300, 120, 80} {
		v := View{Width: width, Order: ColumnIDs(), Where: WhereWidth(rows)}
		head := Head(v)
		for _, r := range rows {
			text := r.Text(v)
			if term.Width(text) != width {
				t.Errorf("width %d: %q is %d wide", width, text, term.Width(text))
			}
			if r.Kind == "session" && r.Where == "12:"+long && !strings.Contains(text, " 12:"+long+" ") {
				t.Errorf("width %d: the window's name is cut: %q", width, text)
			}
			if r.Kind == "session" && at(text, r.Name) != at(head, "NAME") {
				t.Errorf("width %d: the name is not under NAME: %q\n%q", width, text, head)
			}
		}
	}
	// FullWidth (--once into a pipe) has room for every column and the
	// whole window name.
	full := View{Order: ColumnIDs(), Where: WhereWidth(rows)}
	full.Width = full.FullWidth()
	if _, cols := full.fits(); len(cols) != len(ColumnIDs()) || full.where() != WhereWidth(rows) {
		t.Errorf("at FullWidth %d: %d columns of %d, where %d", full.Width, len(cols), len(ColumnIDs()), full.where())
	}
	// Too narrow for it: cut, and the row still fits.
	v := View{Width: MinWidth, Order: ColumnIDs(), Where: WhereWidth(rows)}
	for _, r := range rows {
		if text := r.Text(v); term.Width(text) != MinWidth {
			t.Errorf("at the least width: %q is %d wide", text, term.Width(text))
		}
	}
}

// A profile's row runs on over the empty cells after the frozen part
// (it has no STATE), never over one with something in it, and is as wide
// as the terminal either way.
func TestHeadingRunsOverEmptyCells(t *testing.T) {
	long := "a-profile-with-a-long-name-indeed"
	snap := Snapshot{Profiles: []Slice{{Profile: long, Account: "w@example.com", Present: true, Sessions: 1}},
		Sessions: []Session{inPane("a", "", "", "")}}
	rows := Rows(snap)
	var row Row
	for _, r := range rows {
		if r.Kind == "profile" {
			row = r
		}
	}
	for _, tc := range []struct {
		order []string
		whole bool
	}{{[]string{"state", "cpu", "mem"}, true}, {[]string{"cpu", "mem"}, false}} {
		// The same room for the name either way: STATE is 1+9 wide.
		width := 66 + 10*(len(tc.order)-2)
		v := View{Width: width, Order: tc.order, Where: WhereWidth(rows)}
		text := row.Text(v)
		if term.Width(text) != width {
			t.Errorf("%v: %d wide: %q", tc.order, term.Width(text), text)
		}
		if whole := strings.Contains(text, long+"  (slice, 1 running)"); whole != tc.whole {
			t.Errorf("%v: whole %v: %q", tc.order, whole, text)
		}
		if head := Head(v); at(text, "0B/-")+len("0B/-") != at(head, "MEM/MAX")+len("MEM/MAX") {
			t.Errorf("%v: memory is not under its heading:\n%q\n%q", tc.order, text, head)
		}
	}
}

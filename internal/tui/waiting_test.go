package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/mithro/go-claude-profile/internal/sessions"
)

// A session waiting for an answer is a bold red ◐ in its row, and a
// profile's running count is drawn with the mark of its most urgent
// session (waiting, else busy, else idle), in the cell it always had.
func TestPickerWaitingMark(t *testing.T) {
	m := testModel("")
	list := defaultList()
	list[1].Status = "waiting" // idle for 3 hours, and still not faint
	asking := sess("default", "id-ask", sessions.Running, "waiting", "asking", 2*time.Hour)
	list = append(list, asking)
	// Two waiting in work, which is not under the cursor (a row under it
	// is drawn reversed, in no colour of its own).
	w1 := sess("work", "id-w1", sessions.Running, "waiting", "w one", time.Minute)
	w2 := sess("work", "id-w2", sessions.Running, "waiting", "w two", time.Minute)
	b1 := sess("work", "id-b1", sessions.Running, "busy", "b one", time.Minute)
	susp := sess("work", "id-s1", sessions.Suspended, "", "parked two", time.Hour)
	m.Update(MsgSnapshot{sessions.Snapshot{Live: []sessions.Session{list[0], list[1], asking, w1, w2, b1}, Suspended: []sessions.Session{susp}}})
	m.Update(MsgInstalled{"2.1.337"})
	m.Update(MsgSessions{"default", list})
	row := func(want string) string {
		for _, l := range m.View() {
			if strings.Contains(stripSGR(l), want) {
				return l
			}
		}
		t.Fatalf("no line with %q:\n%s", want, screen(m))
		return ""
	}
	// The sessions' rows: bold red, whatever the age.
	for _, label := range []string{"idling", "asking"} {
		if l := row(label); !strings.Contains(l, "\x1b[1;31m"+symWaiting+"\x1b[0m") {
			t.Errorf("%s: the mark is not a bold red %s: %q", label, symWaiting, l)
		}
	}
	// The profile's running count: all 3 (waiting, waiting, busy), drawn
	// with the most urgent mark, a bold red ◐, and the suspended count
	// where it was.
	l := row(" work")
	if p := stripSGR(l); !strings.Contains(p, symWaiting+"3  "+symSuspended+"1") {
		t.Errorf("the counts: %q", p)
	}
	if !strings.Contains(l, "\x1b[1;31m"+symWaiting+"3  \x1b[0m") {
		t.Errorf("the running count is not a bold red mark: %q", l)
	}
	// The name cell is the width it was: the counts start at leftW-12.
	if got, want := runeIndex(stripSGR(l), symWaiting), m.leftW()-12; got != want {
		t.Errorf("the counts start at %d, want %d: %q", got, want, stripSGR(l))
	}
	// A profile with nothing running draws its count cell in the same column
	// as one with sessions, so the cells after it stay where they are.
	other := stripSGR(row(" other"))
	work := stripSGR(l)
	if got, want := runeIndex(other, symNone), runeIndex(work, symWaiting); got != want {
		t.Errorf("the counts start at %d for none, %d for some:\n%s\n%s", got, want, other, work)
	}
}

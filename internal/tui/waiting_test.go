package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/mithro/go-claude-profile/internal/sessions"
)

// A session waiting for an answer is a bold red ◐ in its row, and a
// profile's counts gain a cell for them (◐2 in bold red, after the
// running ones and before the suspended), as wide as the others, so the
// cells before and after it are where they were.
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
	// The profile's counts: ●3, ◐2 in bold red, ‖1.
	l := row(" work")
	if p := stripSGR(l); !strings.Contains(p, symBusy+"3  "+symWaiting+"2  "+symSuspended+"1") {
		t.Errorf("the counts: %q", p)
	}
	if !strings.Contains(l, "\x1b[1;31m"+symWaiting+"2  \x1b[0m") {
		t.Errorf("the waiting count is not bold red: %q", l)
	}
	// A profile with nothing waiting has the cell, empty: the cells after
	// it are in the same columns.
	other := stripSGR(row(" other"))
	work := stripSGR(l)
	if got, want := runeIndex(other, symNone), runeIndex(work, symBusy); got != want {
		t.Errorf("the counts start at %d for none, %d for some:\n%s\n%s", got, want, other, work)
	}
}

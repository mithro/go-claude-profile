package monitor

import (
	"testing"

	"github.com/mithro/go-claude-profile/internal/sessions"
)

// The totals count the running sessions and add up what they use, less a
// helper whose numbers are in its session's already; a suspended session
// is counted apart and uses nothing.
func TestTotals(t *testing.T) {
	pct := func(v float64) *float64 { return &v }
	run := func(status string, cpu float64, mem int64, counted bool) Session {
		return Session{Session: sessions.Session{Profile: "work", ID: status, Status: status, State: sessions.Running},
			Usage: Usage{CPUPercent: pct(cpu), MemoryBytes: mem}, Counted: counted}
	}
	snap := Snapshot{Sessions: []Session{
		run("busy", 30, 512<<20, false),
		run("waiting", 20, 512<<20, false),
		run("idle", 400, 8<<30, true),
		{Session: sessions.Session{Profile: "work", ID: "held", State: sessions.Suspended}},
	}}
	got := snap.Totals()
	want := Totals{Running: 3, Busy: 1, Waiting: 1, Suspended: 1, CPU: 50, Memory: 1 << 30}
	if got != want {
		t.Errorf("totals are %+v, want %+v", got, want)
	}
	if title, want := snap.Title(), "claude monitor: 3 running, 1 busy, 1 waiting, 1 suspended, 50% CPU, 1.0G"; title != want {
		t.Errorf("title is %q, want %q", title, want)
	}
	if title, want := (Snapshot{}).Title(), "claude monitor: 0 running, 0 busy, 0% CPU, 0B"; title != want {
		t.Errorf("an empty reading's title is %q, want %q", title, want)
	}
}

// A painter outside the package reads a row's mark and cells: the text and
// the code Line draws them with.
func TestRowCells(t *testing.T) {
	limit := int64(1 << 30)
	s := inPane("a", "proj", "1", "sh")
	s.Status, s.State = "waiting", sessions.Running
	s.MemoryBytes, s.Limits.MemoryMaxBytes = 990<<20, &limit
	snap := Snapshot{Profiles: []Slice{{Profile: "work", Account: "w@example.com", Present: true, Sessions: 1}}, Sessions: []Session{s}}
	for _, r := range Rows(snap) {
		if r.Kind != "session" {
			continue
		}
		if text, code := r.Cell("mem"); text != "990M/1.0G" || code != "31;1" {
			t.Errorf("mem is %q with %q", text, code)
		}
		if text, code := r.Cell("state"); text != "waiting" || code == "" {
			t.Errorf("state is %q with %q", text, code)
		}
		if text, code := r.MarkCell(); text != r.Mark.text || code != r.Mark.code || text == "" {
			t.Errorf("the mark is %q with %q", text, code)
		}
		if text, code := r.Cell("no-such-column"); text != "" || code != "" {
			t.Errorf("a column there is not gives %q with %q", text, code)
		}
		return
	}
	t.Fatal("no session row")
}

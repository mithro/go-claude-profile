package monitor

import (
	"fmt"

	"github.com/mithro/go-claude-profile/internal/sessions"
)

// Totals are a reading's running sessions counted, and what they use
// together.
type Totals struct {
	Running, Busy, Waiting, Suspended int
	// CPU is the rates added up (100 is one CPU); Memory, bytes.
	CPU    float64
	Memory int64
}

// Totals counts the reading's sessions. A helper whose numbers are in
// those of the session it runs for (Counted) is a running session, and
// adds nothing to what is used.
func (s Snapshot) Totals() Totals {
	var t Totals
	for _, x := range s.Sessions {
		if x.State == sessions.Suspended {
			t.Suspended++
			continue
		}
		t.Running++
		switch x.Status {
		case "busy":
			t.Busy++
		case "waiting":
			t.Waiting++
		}
		if x.Counted {
			continue
		}
		if x.CPUPercent != nil {
			t.CPU += *x.CPUPercent
		}
		t.Memory += x.MemoryBytes
	}
	return t
}

// Title is the reading's figures in a line, for a terminal's title or a
// browser's tab: what is not looked at still says how things are.
func (s Snapshot) Title() string {
	t := s.Totals()
	title := fmt.Sprintf("claude monitor: %d running, %d busy", t.Running, t.Busy)
	if t.Waiting > 0 {
		title += fmt.Sprintf(", %d waiting", t.Waiting)
	}
	if t.Suspended > 0 {
		title += fmt.Sprintf(", %d suspended", t.Suspended)
	}
	return title + fmt.Sprintf(", %.0f%% CPU, %s", t.CPU, Bytes(t.Memory))
}

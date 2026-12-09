package tui

import (
	"maps"
	"strings"
	"testing"

	"github.com/mithro/go-claude-profile/internal/monitor"
	"github.com/mithro/go-claude-profile/internal/sessions"
	"github.com/mithro/go-claude-profile/internal/term"
)

func limitsMsg(s sessions.Session) MsgLimitsForm {
	return MsgLimitsForm{Session: s, Profile: s.Profile,
		Values: map[string]string{"MemoryHigh": "6G", "MemoryMax": "8G", "MemorySwapMax": "2G", "CPUQuota": "infinity", "TasksMax": "4096"},
		Slice:  map[string]string{"MemoryHigh": "infinity", "MemoryMax": "16G", "MemorySwapMax": "infinity", "CPUQuota": "400%", "TasksMax": "infinity"}}
}

// formKeys types into the form: strings rune by rune, key types as keys.
func formKeys(f *LimitsForm, keys ...any) (changed map[string]string, closed bool) {
	for _, k := range keys {
		switch t := k.(type) {
		case term.KeyType:
			changed, closed = f.Key(term.Key{Type: t})
		case string:
			for _, r := range t {
				changed, closed = f.Key(term.Key{Type: term.KeyRune, Rune: r})
			}
		}
	}
	return changed, closed
}

func TestLimitsFormWarnsAboveSlice(t *testing.T) {
	f := NewLimitsForm(limitsMsg(sessions.Session{ID: "id-1", Label: "building", Profile: "work"}))
	lines := strings.Join(f.Lines(120), "\n")
	for _, want := range []string{"limits of building", "MemoryHigh    6G", "(slice infinity)", "MemoryMax     8G       (slice 16G)", "CPUQuota      infinity (slice 400%)"} {
		if !strings.Contains(lines, want) {
			t.Errorf("no %q in\n%s", want, lines)
		}
	}
	if strings.Contains(lines, "above") {
		t.Errorf("a warning with nothing above:\n%s", lines)
	}
	// MemoryMax, typed over: above the slice's, marked, and still set.
	formKeys(f, term.KeyDown, term.KeyCtrlU, "20g")
	line := f.Lines(120)[2]
	if !strings.Contains(line, "MemoryMax     20g_     (slice 16G)      ! above the profile's limit") {
		t.Errorf("line %q", line)
	}
	if foot := f.Foot(120); !strings.Contains(foot, "above the profile's limit (16G)") {
		t.Errorf("foot %q", foot)
	}
	changed, closed := formKeys(f, term.KeyEnter)
	if !closed || !maps.Equal(changed, map[string]string{"MemoryMax": "20G"}) {
		t.Errorf("Enter: %v %v", changed, closed)
	}
}

func TestLimitsFormRefusesWhatDoesNotParse(t *testing.T) {
	f := NewLimitsForm(limitsMsg(sessions.Session{ID: "id-1", Profile: "work"}))
	// 2 G: refused as typed, the reason on the footer, and Enter waits.
	formKeys(f, term.KeyCtrlU, "2 G", term.KeyDown)
	if foot := f.Foot(120); !strings.Contains(foot, `MemoryHigh: "2 G" is not a size`) || !strings.Contains(foot, "K, M, G or T") {
		t.Errorf("foot %q", foot)
	}
	if !strings.Contains(f.Lines(120)[1], "✗") {
		t.Errorf("line %q", f.Lines(120)[1])
	}
	if changed, closed := formKeys(f, term.KeyEnter); closed || changed != nil || f.Cur != 0 {
		t.Errorf("Enter: %v %v, cursor %d", changed, closed, f.Cur)
	}
	// Mended: max is infinity, 150% a quota; only what changed is set.
	formKeys(f, term.KeyCtrlU, "max", term.KeyDown, term.KeyDown, term.KeyDown, term.KeyCtrlU, "150%")
	if changed, closed := formKeys(f, term.KeyEnter); !closed || !maps.Equal(changed, map[string]string{"MemoryHigh": "infinity", "CPUQuota": "150%"}) {
		t.Errorf("Enter: %v %v", changed, closed)
	}
	// 150 % is refused too.
	f = NewLimitsForm(limitsMsg(sessions.Session{ID: "id-1", Profile: "work"}))
	formKeys(f, term.KeyUp, term.KeyUp, term.KeyCtrlU, "150 %")
	if foot := f.Foot(120); !strings.Contains(foot, "CPUQuota") || !strings.Contains(foot, "whole number with %") {
		t.Errorf("foot %q", foot)
	}
	// Esc leaves with nothing.
	if changed, closed := formKeys(f, term.KeyEsc); !closed || changed != nil {
		t.Errorf("Esc: %v %v", changed, closed)
	}
}

// The form keeps its cells where they are at every width down to the
// monitor's narrowest, and a mark is still seen there.
func TestLimitsFormFitsMinWidth(t *testing.T) {
	f := NewLimitsForm(limitsMsg(sessions.Session{ID: strings.Repeat("a long id ", 9), Profile: "work"}))
	formKeys(f, term.KeyDown, term.KeyCtrlU, "99999999999G")
	for w := 6; w <= 90; w++ {
		for _, colour := range []bool{false, true} {
			lines := f.drawIn(w, 7, colour)
			for _, l := range lines {
				if got := term.Width(stripSGR(l)); got > w || got != term.Width(stripSGR(lines[0])) {
					t.Fatalf("width %d: a line is %d wide: %q", w, got, stripSGR(l))
				}
			}
		}
	}
	narrow := f.Lines(monitor.MinWidth - 1)
	if line := narrow[2]; !strings.HasSuffix(line, "! │") || !strings.Contains(line, "99999G_") {
		t.Errorf("at the narrowest: %q", line)
	}
}

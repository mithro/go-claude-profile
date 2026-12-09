package marks

import (
	"testing"
	"time"

	"github.com/mithro/go-claude-profile/internal/sessions"
)

func TestMarks(t *testing.T) {
	cases := []struct {
		s         State
		text, sgr string
	}{
		{Busy, "●", "33"},
		{Idle, "◐", "32"},
		{IdleLong, "◐", "32;2"},
		{Waiting, "◐", "1;31"},
		{Suspended, "‖", "36"},
		{Past, "○", "2"},
	}
	for _, c := range cases {
		if got := For(c.s); got.Text != c.text || got.SGR != c.sgr {
			t.Errorf("For(%d) = %+v, want %q %q", c.s, got, c.text, c.sgr)
		}
	}
	for name, c := range map[string]struct {
		m         Mark
		text, sgr string
	}{
		"Outdated":     {Outdated, "▲", "33"},
		"Remote":       {Remote, "⇄", "35"},
		"RemoteFailed": {RemoteFailed, "✗", "1;31"},
	} {
		if c.m.Text != c.text || c.m.SGR != c.sgr {
			t.Errorf("%s = %+v, want %q %q", name, c.m, c.text, c.sgr)
		}
	}
}

func TestOf(t *testing.T) {
	cases := []struct {
		name      string
		status    string
		suspended bool
		past      bool
		idleFor   time.Duration
		want      State
	}{
		{"busy", "busy", false, false, 0, Busy},
		{"waiting", "waiting", false, false, 0, Waiting},
		{"idle", "idle", false, false, time.Minute, Idle},
		{"idle just under", "idle", false, false, IdleLongAfter - 1, Idle},
		{"idle at threshold", "idle", false, false, IdleLongAfter, IdleLong},
		{"idle 16 min", "idle", false, false, 16 * time.Minute, IdleLong},
		{"unknown time is not long", "idle", false, false, 0, Idle},
		{"busy is never long", "busy", false, false, time.Hour, Busy},
		{"waiting is never long", "waiting", false, false, time.Hour, Waiting},
		{"suspended wins", "busy", true, false, 0, Suspended},
		{"past wins over all", "busy", true, true, time.Hour, Past},
	}
	for _, c := range cases {
		if got := Of(c.status, c.suspended, c.past, c.idleFor); got != c.want {
			t.Errorf("%s: Of = %d, want %d", c.name, got, c.want)
		}
	}
}

func TestLegendCoversEveryState(t *testing.T) {
	want := []State{Busy, Idle, IdleLong, Waiting, Suspended, Past}
	got := Legend()
	if len(got) != len(want) {
		t.Fatalf("Legend has %d lines, want %d", len(got), len(want))
	}
	for i, l := range got {
		if l.Mark != For(want[i]) {
			t.Errorf("line %d: mark %+v, want %+v", i, l.Mark, For(want[i]))
		}
		if l.Word == "" || l.Meaning == "" {
			t.Errorf("line %d: empty word or meaning: %+v", i, l)
		}
	}
}

func TestOfSession(t *testing.T) {
	now := time.Now()
	for name, c := range map[string]struct {
		s    sessions.Session
		want State
	}{
		"busy":      {sessions.Session{State: sessions.Running, Status: "busy", StatusAt: now.Add(-time.Hour)}, Busy},
		"idle":      {sessions.Session{State: sessions.Running, Status: "idle", StatusAt: now.Add(-time.Minute)}, Idle},
		"idle long": {sessions.Session{State: sessions.Running, Status: "idle", StatusAt: now.Add(-time.Hour)}, IdleLong},
		"no time":   {sessions.Session{State: sessions.Running, Status: "idle"}, IdleLong},
		"waiting":   {sessions.Session{State: sessions.Running, Status: "waiting", StatusAt: now.Add(-time.Hour)}, Waiting},
		"suspended": {sessions.Session{State: sessions.Suspended, Status: "idle"}, Suspended},
		"past":      {sessions.Session{State: sessions.Past}, Past},
	} {
		if got := OfSession(c.s, now); got != c.want {
			t.Errorf("%s: %d, want %d", name, got, c.want)
		}
	}
}

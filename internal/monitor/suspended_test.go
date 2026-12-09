package monitor

import (
	"cmp"
	"strings"
	"testing"
	"time"

	"github.com/mithro/go-claude-profile/internal/profile"
	"github.com/mithro/go-claude-profile/internal/sessions"
	"github.com/mithro/go-claude-profile/internal/tmux"
)

// A session a claude-resume placeholder holds is in the reading, after
// the running ones of its profile, with no usage but what its transcript
// says; one whose transcript is in no profile is left out.
func TestSuspendedSessions(t *testing.T) {
	w := newWorld(t)
	w.process(500, 1, 0, 1, 0, "/elsewhere")
	path := w.transcript(sidB)
	w.write(path, assistant("m1", "claude-opus-5-5", 1, 70, 2, 3)+`{"type":"custom-title","customTitle":"held"}`+"\n")
	pane := tmux.Pane{Session: "proj", WindowIndex: "4", WindowName: "docs"}
	held := sessions.Session{Profile: "work", ID: sidB, State: sessions.Suspended, Transcript: path, Tmux: &pane}
	lost := sessions.Session{ID: sidC, State: sessions.Suspended}
	in := func(at time.Time, suspended ...sessions.Session) Input {
		return Input{Profiles: []profile.Profile{w.work}, Live: []sessions.Session{live(sidA, 500)}, Suspended: suspended,
			ProcRoot: w.proc, CgroupRoot: w.cgroup, UID: 1000, Now: at}
	}
	m := New()
	snap := m.Take(in(t0, held, lost))
	if len(snap.Sessions) != 2 || snap.Sessions[0].ID != sidA || snap.Sessions[1].ID != sidB {
		t.Fatalf("sessions: %+v", snap.Sessions)
	}
	s := snap.Sessions[1]
	if s.State != sessions.Suspended || s.UsageFrom != "" || s.Usage.MemoryBytes != 0 || s.RemoteControl != RemoteOff || s.Chrome != nil {
		t.Errorf("the suspended session: %+v", s)
	}
	if s.Model != "claude-opus-5-5" || s.Tokens.Output != 70 || s.Label != "held" || s.Account != w.work.Account {
		t.Errorf("from its transcript: model %q, %+v, label %q, account %q", s.Model, s.Tokens, s.Label, s.Account)
	}
	if p := snap.Profiles[0]; p.Sessions != 1 || p.Suspended != 1 {
		t.Errorf("the profile counts %d running, %d suspended", p.Sessions, p.Suspended)
	}
	// Its transcript is read on from where it was, not again.
	tally := m.tallies[path]
	if m.Take(in(t0.Add(time.Second), held)); m.tallies[path] != tally || tally.offset == 0 {
		t.Errorf("the transcript was read again from the start")
	}
	// Without transcripts: nothing from them.
	noT := in(t0, held)
	noT.NoTranscripts = true
	if s := m.Take(noT).Sessions[1]; s.Transcript != "" || s.Model != "" {
		t.Errorf("without transcripts: %+v", s)
	}
	// Once it is no longer held, what was read for it is forgotten.
	m.Take(in(t0.Add(2 * time.Second)))
	if m.tallies[path] != nil || m.transcripts[sidB] != "" {
		t.Errorf("kept after the placeholder went")
	}
}

const sidHeld = "eeeeeeee-0000-4000-8000-000000000005"

func TestSuspendedRows(t *testing.T) {
	snap := tableSnap()
	snap.Sessions = append(snap.Sessions, Session{Session: sessions.Session{Profile: "work", ID: sidHeld, Label: "held", State: sessions.Suspended,
		Tmux: &tmux.Pane{Session: "proj", WindowIndex: "4", WindowName: "docs"}}, Model: "claude-opus-5-5", Tokens: Tokens{Output: 70}, RemoteControl: RemoteOff})
	snap.Profiles[0].Suspended = 1
	// A profile with nothing running and no slice is listed when a
	// session of it is suspended.
	snap.Profiles[1].Suspended = 1
	snap.Sessions = append(snap.Sessions, Session{Session: sessions.Session{Profile: "idle", ID: "dddddddd-0000-4000-8000-000000000004", State: sessions.Suspended}})
	v := View{Width: 400, Order: ColumnIDs()}
	var held, profileRow, idle Row
	for _, r := range Rows(snap) {
		switch {
		case r.Key == "session:"+sidHeld:
			held = r
		case r.Key == "profile:work":
			profileRow = r
		case r.Key == "profile:idle":
			idle = r
		}
	}
	text := held.Text(v)
	if !held.Dim || held.Busy || held.Mark.text != "‖" || held.Mark.code != "36" || held.Where != "4:docs" {
		t.Errorf("the row: %+v", held)
	}
	for _, want := range []string{"suspended", "held", "opus-5-5", " 70 "} {
		if !strings.Contains(text, want) {
			t.Errorf("no %q in %q", want, text)
		}
	}
	for _, id := range []string{"cpu", "mem", "peak", "tasks", "version", "rc", "chrome"} {
		if got := held.Cells[id].text; got != "·" {
			t.Errorf("%s is %q", id, got)
		}
	}
	if !strings.Contains(profileRow.Name, "2 running, 1 suspended") {
		t.Errorf("the profile row: %q", profileRow.Name)
	}
	if !strings.Contains(idle.Name, "idle  (no slice, 0 running, 1 suspended)") {
		t.Errorf("the profile with only a suspended session: %q", idle.Name)
	}
}

// A session's mark and its STATE word come from the table of marks:
// busy yellow, idle green (faint once long idle), waiting bold red, and a
// suspended one cyan.
func TestMonitorWaitingIsRed(t *testing.T) {
	now := time.Now()
	row := func(s sessions.Session) Row {
		s.Profile, s.ID, s.State = "work", sidA, cmp.Or(s.State, sessions.Running)
		return sessionRow(Session{Session: s}, "a", now)
	}
	for name, c := range map[string]struct {
		s          sessions.Session
		text, code string
		state      string
	}{
		"busy":      {sessions.Session{Status: "busy"}, "●", "33", ""},
		"idle":      {sessions.Session{Status: "idle", StatusAt: now.Add(-time.Minute)}, "◐", "32", ""},
		"idle long": {sessions.Session{Status: "idle", StatusAt: now.Add(-time.Hour)}, "◐", "32;2", ""},
		"waiting":   {sessions.Session{Status: "waiting", StatusAt: now}, "◐", "1;31", "1;31"},
		"suspended": {sessions.Session{State: sessions.Suspended}, "‖", "36", ""},
	} {
		r := row(c.s)
		if r.Mark.text != c.text || r.Mark.code != c.code || r.Cells["state"].code != c.state {
			t.Errorf("%s: mark %+v, state %+v", name, r.Mark, r.Cells["state"])
		}
	}
}

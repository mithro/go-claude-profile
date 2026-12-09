package cli

import (
	"errors"
	"io"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mithro/go-claude-profile/internal/sessions"
	"github.com/mithro/go-claude-profile/internal/tmux"
	"github.com/mithro/go-claude-profile/internal/tui"
)

// moveWorld is suspendWorld with a logged-in profile home to move to.
// claude-suspend, when run, does what the real one does to the running
// session: its Claude (500) exits, and the placeholder (502) is left in its
// pane (%4, whose shell is 490). The pane says its pid when asked. events
// are the programs run that matter, in order, each with whether the
// session's transcript was then in home (moved) or in work.
type moveWorld struct {
	*fixture
	work, home string
	sock       string
	events     []string
	stays      bool // claude-suspend leaves the Claude running
}

func newMoveWorld(t *testing.T) *moveWorld {
	f := suspendWorld(t)
	w := &moveWorld{fixture: f, work: filepath.Join(f.home, ".claude-work"), home: f.profile("home", "c@example.com")}
	w.sock = filepath.Join(tmux.SocketDir(f.d.Env, f.d.UID), "other")
	delete(f.runOut, "tmux -S "+w.sock+" display-message")
	f.runOut["tmux -S "+w.sock+" display-message -p -t %4 #{pane_pid}"] = "490\n"
	f.runOut["/usr/bin/claude-suspend"] = suspendedJSON
	run := f.d.Run
	f.d.Run = func(argv, env []string, stdin io.Reader, stdout, stderr io.Writer) error {
		switch {
		case strings.HasSuffix(argv[0], "claude-suspend"):
			w.events = append(w.events, "claude-suspend "+w.where(sidRun))
			if !w.stays {
				f.processGone(500)
				f.process(502, 490, "3", "/usr/bin/go-tmux-saver claude-resume "+sidRun)
			}
		case argv[0] == "tmux" && len(argv) > 3 && argv[3] == "send-keys":
			w.events = append(w.events, strings.Join(argv[3:], " ")+" "+w.where(sidRun))
		}
		return run(argv, env, stdin, stdout, stderr)
	}
	return w
}

// where says which profile has the transcript of id: work, home, both or
// none.
func (w *moveWorld) where(id string) string {
	in := func(dir string) bool {
		m, _ := filepath.Glob(filepath.Join(dir, "projects", "*", id+".jsonl"))
		return len(m) > 0
	}
	switch a, b := in(w.work), in(w.home); {
	case a && b:
		return "both"
	case a:
		return "work"
	case b:
		return "home"
	}
	return "none"
}

func (w *moveWorld) running() sessions.Session {
	return sessions.Session{Profile: "work", ID: sidRun, State: sessions.Running, Label: "running-one",
		Tmux: &tmux.Pane{Socket: w.sock, PaneID: "%4", PID: 490}}
}

func shortMoveWait(t *testing.T, wait time.Duration) {
	oldWait, oldPoll := moveWait, movePoll
	moveWait, movePoll = wait, 10*time.Millisecond
	t.Cleanup(func() { moveWait, movePoll = oldWait, oldPoll })
}

func TestMoveRunning(t *testing.T) {
	w := newMoveWorld(t)
	shortMoveWait(t, 5*time.Second)
	note, err := moveSession(w.d, w.running(), "home")
	if err != nil || note != "moved running-one to home" {
		t.Fatalf("note %q err %v", note, err)
	}
	// Suspended while still in work, the files moved, then Enter to the
	// placeholder, which finds the session in home.
	want := []string{"claude-suspend work", "send-keys -t %4 Enter home"}
	if strings.Join(w.events, "|") != strings.Join(want, "|") {
		t.Errorf("events %q, want %q", w.events, want)
	}
	if got := suspendRuns(w.fixture); len(got) != 1 || got[0] != "/usr/bin/claude-suspend --socket other --pane %4 --json" {
		t.Errorf("ran %q", got)
	}
}

func TestMoveSuspended(t *testing.T) {
	w := newMoveWorld(t)
	w.runOut["tmux -S /sock display-message -p -t %9 #{pane_pid}"] = "600\n"
	note, err := moveSession(w.d, suspendedSession(w.fixture), "home")
	if err != nil || note != "moved suspended-one to home" {
		t.Fatalf("note %q err %v", note, err)
	}
	if got := w.where(sidSusp); got != "home" {
		t.Errorf("transcript in %s", got)
	}
	if got := suspendRuns(w.fixture); len(got) != 0 {
		t.Errorf("ran claude-suspend: %q", got)
	}
	if got := tmuxVerbRuns(w.fixture, "send-keys"); len(got) != 1 || got[0] != "tmux -S /sock send-keys -t %9 Enter" {
		t.Errorf("sent %q", got)
	}
}

func TestMovePastIsOnlyMoved(t *testing.T) {
	w := newMoveWorld(t)
	s := sessions.Session{Profile: "work", ID: sidPast, State: sessions.Past, Label: "past-one"}
	note, err := moveSession(w.d, s, "home")
	if err != nil || note != "moved past-one to home" {
		t.Fatalf("note %q err %v", note, err)
	}
	if got := w.where(sidPast); got != "home" {
		t.Errorf("transcript in %s", got)
	}
	if len(w.events) != 0 {
		t.Errorf("ran %q", w.events)
	}
}

func TestMoveRefusals(t *testing.T) {
	w := newMoveWorld(t)
	w.profile("out", "")
	// home already has a session with the ID of the past one.
	w.write(filepath.Join(w.home, "projects", "-elsewhere", sidPast+".jsonl"), "{}\n", 0o644)
	noSuspend := func(name string) (string, error) {
		if name == "claude-suspend" {
			return "", errors.New("not found")
		}
		return "/usr/bin/" + name, nil
	}
	running := w.running()
	noPane := running
	noPane.Tmux = nil
	otherServer := running
	otherServer.Tmux = &tmux.Pane{Socket: "/sock", PaneID: "%4"}
	inDefault := running
	inDefault.Profile = "default"
	past := sessions.Session{Profile: "work", ID: sidPast, State: sessions.Past, Label: "past-one"}
	for _, tc := range []struct {
		name   string
		s      sessions.Session
		to     string
		noSusp bool
		want   string
	}{
		{"into default", running, "default", false, "default " + tui.ReservedNote},
		{"into no profile", running, "ghost", false, "no profile"},
		{"into its own", running, "work", false, "running-one is already in profile work"},
		{"into one logged out", running, "out", false, "profile out is not logged in"},
		{"not in tmux", noPane, "home", false, "not in a tmux pane"},
		{"without claude-suspend", running, "home", true, "needs claude-suspend"},
		{"on a server it cannot reach", otherServer, "home", false, "claude-suspend cannot reach"},
		{"out of default", inDefault, "home", false, "default " + tui.ReservedNote},
		{"the ID already there", past, "home", false, "already in the destination"},
	} {
		w.d.LookPath = func(name string) (string, error) { return "/usr/bin/" + name, nil }
		if tc.noSusp {
			w.d.LookPath = noSuspend
		}
		note, err := moveSession(w.d, tc.s, tc.to)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: note %q err %v, want %q", tc.name, note, err, tc.want)
		}
	}
	if len(w.events) != 0 {
		t.Errorf("ran %q", w.events)
	}
	if got := suspendRuns(w.fixture); len(got) != 0 {
		t.Errorf("ran claude-suspend: %q", got)
	}
	if w.where(sidRun) != "work" {
		t.Errorf("the running session's transcript is in %s", w.where(sidRun))
	}
}

package cli

import (
	"errors"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/mithro/go-claude-profile/internal/migrate"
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
	// lingers: claude-suspend leaves the placeholder and takes the Claude out
	// of the registry, but its process is still exiting.
	lingers bool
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
			switch {
			case w.lingers:
				os.Remove(filepath.Join(w.work, "sessions", "500.json"))
				f.process(502, 490, "3", "/usr/bin/go-tmux-saver claude-resume "+sidRun)
			case !w.stays:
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
	return sessions.Session{Profile: "work", ID: sidRun, State: sessions.Running, Label: "running-one", PID: 500,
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

// After a move, the placeholder's Enter runs claude-profile run --
// --resume ID, and that starts the session in its new profile even with
// the old one inherited in CLAUDE_PROFILE: the profile that owns a --resume
// session comes first (selectProfile).
func TestResumeAfterMoveStartsInTheNewProfile(t *testing.T) {
	w := newMoveWorld(t)
	s := sessions.Session{Profile: "work", ID: sidPast, State: sessions.Past, Label: "past-one"}
	if _, err := moveSession(w.d, s, "home"); err != nil {
		t.Fatal(err)
	}
	w.d.Env["CLAUDE_PROFILE"] = "work"
	w.run("claude-profile", "run", "--", "--resume", sidPast)
	if len(w.execs) != 1 {
		t.Fatalf("no exec; stderr %s", w.errb)
	}
	if got := envOf(w.execs[0].env)["CLAUDE_CONFIG_DIR"]; got != w.home {
		t.Errorf("CLAUDE_CONFIG_DIR = %q, want %q", got, w.home)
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

func TestMoveFailsLeavesSuspended(t *testing.T) {
	w := newMoveWorld(t)
	shortMoveWait(t, 5*time.Second)
	real := verifyPlan
	defer func() { verifyPlan = real }()
	verifyPlan = func(p *migrate.Plan) (migrate.Verified, error) {
		return migrate.Verified{}, errors.New("a file differs")
	}
	_, err := moveSession(w.d, w.running(), "home")
	if err == nil || !strings.HasPrefix(err.Error(), "moved nothing: ") ||
		!strings.Contains(err.Error(), "the copy in profile home was removed again: a file differs") ||
		!strings.HasSuffix(err.Error(), "; left suspended in work; Enter in its pane resumes it") {
		t.Fatalf("err %v", err)
	}
	// Suspended, and nothing else: no Enter, and it is all still in work.
	if strings.Join(w.events, "|") != "claude-suspend work" {
		t.Errorf("events %q", w.events)
	}
	if w.where(sidRun) != "work" {
		t.Errorf("transcript in %s", w.where(sidRun))
	}
	if _, err := os.Stat(filepath.Join(w.home, "projects")); err == nil {
		entries, _ := os.ReadDir(filepath.Join(w.home, "projects"))
		for _, e := range entries {
			if sub, _ := os.ReadDir(filepath.Join(w.home, "projects", e.Name())); len(sub) > 0 {
				t.Errorf("home keeps %s: %v", e.Name(), sub)
			}
		}
	}
}

// A session that claude-suspend says it suspended, but whose Claude is
// still running when the wait is over, is not moved.
func TestMoveWhenItNeverStops(t *testing.T) {
	w := newMoveWorld(t)
	w.stays = true
	shortMoveWait(t, 200*time.Millisecond)
	_, err := moveSession(w.d, w.running(), "home")
	if err == nil || err.Error() != "moved nothing: running-one is still running 200ms after it was asked to stop; it may yet stop and wait in its pane" {
		t.Fatalf("err %v", err)
	}
	if strings.Join(w.events, "|") != "claude-suspend work" || w.where(sidRun) != "work" {
		t.Errorf("events %q, transcript in %s", w.events, w.where(sidRun))
	}
}

// A suspend that claude-suspend refuses moves nothing and says why.
func TestMoveSuspendRefused(t *testing.T) {
	w := newMoveWorld(t)
	w.stays = true
	w.runOut["/usr/bin/claude-suspend"] = `[{"pane":"%4","target":"main:@3","session_id":"` + sidRun + `","result":"failed","reason":"input box not empty"}]` + "\n"
	_, err := moveSession(w.d, w.running(), "home")
	if err == nil || err.Error() != "moved nothing: input box not empty" {
		t.Fatalf("err %v", err)
	}
	if w.where(sidRun) != "work" {
		t.Errorf("transcript in %s", w.where(sidRun))
	}
}

// Moved, but the pane has been given back to a shell before the Enter: the
// note says it moved, and how to resume it.
func TestMoveResumeFails(t *testing.T) {
	w := newMoveWorld(t)
	w.runOut["tmux -S /sock display-message -p -t %9 #{pane_pid}"] = "480\n"
	_, err := moveSession(w.d, suspendedSession(w.fixture), "home")
	want := "moved suspended-one to home, not resumed: suspended-one: its pane no longer holds the placeholder; nothing sent; claude-profile resume " + sidSusp + " resumes it there"
	if err == nil || err.Error() != want {
		t.Fatalf("err %v\nwant %s", err, want)
	}
	if w.where(sidSusp) != "home" {
		t.Errorf("transcript in %s", w.where(sidSusp))
	}
}

func TestMoveFromTheScreen(t *testing.T) {
	w := newMoveWorld(t)
	s := sessions.Session{Profile: "work", ID: sidPast, State: sessions.Past, Label: "past-one"}
	if got := runAction(w.d, tui.Action{Kind: tui.ActMove, Session: s, To: "home"}); got != (tui.MsgDone{Session: sidPast, Note: "moved past-one to home"}) {
		t.Errorf("%+v", got)
	}
}

// Out of the registry is not stopped: a Claude whose process is still
// exiting counts as running, and when the wait is over nothing is moved.
func TestMoveWaitsForTheProcessToExit(t *testing.T) {
	w := newMoveWorld(t)
	w.lingers = true
	shortMoveWait(t, 200*time.Millisecond)
	_, err := moveSession(w.d, w.running(), "home")
	if err == nil || !strings.HasPrefix(err.Error(), "moved nothing: running-one is still running 200ms after it was asked to stop") {
		t.Fatalf("err %v", err)
	}
	if w.where(sidRun) != "work" || len(tmuxVerbRuns(w.fixture, "send-keys")) != 0 {
		t.Errorf("transcript in %s, sent %q", w.where(sidRun), tmuxVerbRuns(w.fixture, "send-keys"))
	}
	// A process of another start time under its PID is not it.
	w = newMoveWorld(t)
	w.lingers = true
	run := w.d.Run
	w.d.Run = func(argv, env []string, stdin io.Reader, stdout, stderr io.Writer) error {
		err := run(argv, env, stdin, stdout, stderr)
		if strings.HasSuffix(argv[0], "claude-suspend") {
			w.process(500, 1, "9999", "bash")
		}
		return err
	}
	if note, err := moveSession(w.d, w.running(), "home"); err != nil || note != "moved running-one to home" {
		t.Errorf("a reused PID: note %q err %v", note, err)
	}
}

// The session running somewhere else too, or a running Claude whose
// registry entry cannot be read: refused before the suspend.
func TestMoveRefusesASessionRunningElsewhere(t *testing.T) {
	w := newMoveWorld(t)
	w.process(700, 1, "77", "claude")
	w.write(filepath.Join(w.home, "sessions", "700.json"), `{"pid":700,"sessionId":"`+sidRun+`","procStart":"77"}`, 0o644)
	_, err := moveSession(w.d, w.running(), "home")
	if err == nil || err.Error() != "running-one is also running elsewhere (PID 700, in profile home)" {
		t.Errorf("err %v", err)
	}
	w = newMoveWorld(t)
	w.process(701, 1, "78", "claude")
	if os.Geteuid() == 0 {
		t.Skip("root reads an entry of mode 000")
	}
	w.write(filepath.Join(w.work, "sessions", "701.json"), "{}", 0o000)
	_, err = moveSession(w.d, w.running(), "home")
	if err == nil || !strings.Contains(err.Error(), "a running Claude (PID 701, in profile work) may have running-one open") {
		t.Errorf("unreadable: err %v", err)
	}
	if len(w.events) != 0 || suspendRuns(w.fixture) != nil {
		t.Errorf("ran %q", w.events)
	}
}

// A failure after the suspend says what is true then: here the session was
// started again while its files were being copied, so it is not "left
// suspended".
func TestMoveFailedSaysWhereItIsNow(t *testing.T) {
	w := newMoveWorld(t)
	shortMoveWait(t, 5*time.Second)
	real := verifyPlan
	defer func() { verifyPlan = real }()
	verifyPlan = func(p *migrate.Plan) (migrate.Verified, error) {
		w.processGone(502)
		w.process(503, 490, "5", "claude")
		w.write(filepath.Join(w.work, "sessions", "503.json"), `{"pid":503,"sessionId":"`+sidRun+`","procStart":"5"}`, 0o644)
		return migrate.Verified{}, errors.New("a file differs")
	}
	_, err := moveSession(w.d, w.running(), "home")
	if err == nil || !strings.HasPrefix(err.Error(), "moved nothing: ") || !strings.HasSuffix(err.Error(), "; it was started again (PID 503) in work") {
		t.Fatalf("err %v", err)
	}
}

// Moved, but not all of it could be removed from the old profile: the
// note names what is left and asks for it to be removed, and the session
// is not resumed.
func TestMovePartlyRemoved(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root removes from a read-only directory")
	}
	w := newMoveWorld(t)
	shortMoveWait(t, 5*time.Second)
	m, _ := filepath.Glob(filepath.Join(w.work, "projects", "*", sidRun+".jsonl"))
	if len(m) != 1 {
		t.Fatal(m)
	}
	project := filepath.Dir(m[0])
	real := verifyPlan
	defer func() { verifyPlan = real }()
	verifyPlan = func(p *migrate.Plan) (migrate.Verified, error) {
		v, err := real(p)
		os.Chmod(project, 0o555)
		return v, err
	}
	t.Cleanup(func() { os.Chmod(project, 0o755) })
	_, err := moveSession(w.d, w.running(), "home")
	want := "moved running-one to home, but not all of it could be removed from work ("
	if err == nil || !strings.HasPrefix(err.Error(), want) || !strings.Contains(err.Error(), "left there: "+m[0]) ||
		!strings.HasSuffix(err.Error(), "; remove them before resuming it in home") {
		t.Fatalf("err %v", err)
	}
	if len(tmuxVerbRuns(w.fixture, "send-keys")) != 0 {
		t.Errorf("resumed: %q", tmuxVerbRuns(w.fixture, "send-keys"))
	}
}

// lockedBuffer is a stderr that the program writes while the test reads.
type lockedBuffer struct {
	mu sync.Mutex
	b  strings.Builder
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// A monitor ended by its terminal going away (its tmux window closed) or by
// a signal while an action runs says it is waiting, waits for the action
// however long it takes, and a second signal meanwhile does not end it.
// Then it says what the action did, and ends as the first signal would
// have ended it. Its tmux window has its name back before that.
func TestMonitorWaitsForItsActionWhenItEnds(t *testing.T) {
	for _, how := range []string{"hang-up", "SIGTERM"} {
		f := monitorWorld(t)
		f.d.Env["TMUX"], f.d.Env["TMUX_PANE"] = "/s/default,1,0", "%3"
		f.runOut = map[string]string{}
		f.runOut["tmux -S /s/default display-message -p -t %3 #{automatic-rename} #{window_name}"] = "1 bash\n"
		f.runOut["tmux -S /s/default display-message -p -t %3 #{window_name}"] = monitorWindowName + "\n"
		namedBack := false
		started, release := make(chan struct{}), make(chan struct{})
		oldAction, oldRaise := runAction, raiseSignal
		runAction = func(d Deps, a tui.Action) any {
			close(started)
			<-release
			return tui.MsgDone{Session: a.Session.ID, Note: "moved running-one to home"}
		}
		raised := make(chan os.Signal, 2)
		raiseSignal = func(sig os.Signal) {
			f.runMu.Lock()
			for _, r := range f.runs {
				namedBack = namedBack || strings.Join(r, " ") == "tmux -S /s/default set-option -w -u -t %3 automatic-rename"
			}
			f.runMu.Unlock()
			raised <- sig
		}
		p := openTerminal(t)
		d := f.pickerDeps(p)
		stderr := &lockedBuffer{}
		d.Stderr = stderr
		done := make(chan int, 1)
		go func() { done <- RunMultiCall("claude-profile", []string{"monitor"}, d) }()
		stop := make(chan struct{})
		if !p.shown("running-one", stop) {
			t.Fatalf("%s: no reading was shown:\n%q", how, p.screen())
		}
		if _, err := p.master.WriteString("GL"); err != nil {
			t.Fatal(err)
		}
		select {
		case <-started:
		case <-time.After(10 * time.Second):
			t.Fatalf("%s: the action did not start", how)
		}
		first := syscall.SIGTERM
		if how == "SIGTERM" {
			if err := syscall.Kill(os.Getpid(), syscall.SIGTERM); err != nil {
				t.Fatal(err)
			}
		} else {
			first = syscall.SIGHUP
			p.master.Close()
		}
		const waiting = "claude-profile: waiting for limits of running-one to finish…\n"
		for end := time.Now().Add(10 * time.Second); !strings.Contains(stderr.String(), waiting); time.Sleep(5 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("%s: never said it waits: %q", how, stderr)
			}
		}
		// A second signal, or the first after a hang-up, while it waits.
		if err := syscall.Kill(os.Getpid(), syscall.SIGHUP); err != nil {
			t.Fatal(err)
		}
		select {
		case code := <-done:
			t.Fatalf("%s: the monitor ended (exit %d) with its action running", how, code)
		case <-time.After(300 * time.Millisecond):
		}
		close(release)
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Fatalf("%s: the monitor did not end once its action had", how)
		}
		if got := stderr.String(); !strings.HasSuffix(got, waiting+"claude-profile: moved running-one to home\n") {
			t.Errorf("%s: stderr %q", how, got)
		}
		select {
		case sig := <-raised:
			if sig != first {
				t.Errorf("%s: ended as %v, want %v", how, sig, first)
			}
		default:
			t.Errorf("%s: not ended as the signal would have", how)
		}
		if !namedBack {
			t.Errorf("%s: the window's name was not given back before the signal: %q", how, f.runs)
		}
		close(stop)
		runAction, raiseSignal = oldAction, oldRaise
	}
}

// A Claude that exits, but whose session another Claude has meanwhile
// opened, is not taken for one that is still stopping: the note says so.
func TestMoveTimeoutSaysWhatIsTrue(t *testing.T) {
	w := newMoveWorld(t)
	w.stays = true
	shortMoveWait(t, 200*time.Millisecond)
	run := w.d.Run
	w.d.Run = func(argv, env []string, stdin io.Reader, stdout, stderr io.Writer) error {
		err := run(argv, env, stdin, stdout, stderr)
		if strings.HasSuffix(argv[0], "claude-suspend") {
			w.processGone(500)
			os.Remove(filepath.Join(w.work, "sessions", "500.json"))
			w.process(503, 1, "5", "claude")
			w.write(filepath.Join(w.home, "sessions", "503.json"), `{"pid":503,"sessionId":"`+sidRun+`","procStart":"5"}`, 0o644)
		}
		return err
	}
	_, err := moveSession(w.d, w.running(), "home")
	if err == nil || err.Error() != "moved nothing: running-one did not come to wait in its pane within 200ms; it was started again (PID 503) in home" {
		t.Fatalf("err %v", err)
	}
	if w.where(sidRun) != "work" {
		t.Errorf("transcript in %s", w.where(sidRun))
	}
}

// claude-suspend suspended another session than the one being moved (its
// pane held another between the scan and the suspend): the move stops
// there, before any file is touched, and says which was suspended.
func TestMoveStopsWhenAnotherSessionWasSuspended(t *testing.T) {
	w := newMoveWorld(t)
	w.stays = true
	other := "eeeeeeee-0000-4000-8000-00000000000e"
	w.runOut["/usr/bin/claude-suspend"] = `[{"pane":"%4","target":"main:@3","session_id":"` + other + `","result":"suspended"}]` + "\n"
	_, err := moveSession(w.d, w.running(), "home")
	if err == nil || !strings.HasPrefix(err.Error(), "moved nothing: suspend: the pane held another session: suspended "+other+", not running-one") {
		t.Fatalf("err %v", err)
	}
	if w.where(sidRun) != "work" || len(tmuxVerbRuns(w.fixture, "send-keys")) != 0 {
		t.Errorf("transcript in %s, ran %q", w.where(sidRun), w.runs)
	}
}

// A running session shown before it was restarted is not moved: nothing is
// suspended.
func TestMoveRefusesARestartedSession(t *testing.T) {
	w := newMoveWorld(t)
	s := w.running()
	s.PID = 499
	_, err := moveSession(w.d, s, "home")
	if err == nil || err.Error() != "move: running-one now runs as another process (PID 500) than the one shown (PID 499); nothing done: choose it again" {
		t.Errorf("err %v", err)
	}
	if len(w.events) != 0 || w.where(sidRun) != "work" {
		t.Errorf("events %q, transcript in %s", w.events, w.where(sidRun))
	}
}

// A source path that cannot be looked at after a failed removal is not
// counted as gone: here its directory cannot be entered once the removal
// has failed, so its files are listed as left, not "none of its files are
// left".
func TestMovePartlyRemovedUnreadable(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root removes from a read-only directory")
	}
	w := newMoveWorld(t)
	shortMoveWait(t, 5*time.Second)
	m, _ := filepath.Glob(filepath.Join(w.work, "projects", "*", sidRun+".jsonl"))
	if len(m) != 1 {
		t.Fatal(m)
	}
	project := filepath.Dir(m[0])
	real := removeSource
	t.Cleanup(func() { removeSource = real; os.Chmod(project, 0o755) })
	removeSource = func(p *migrate.Plan) error {
		os.Chmod(project, 0o555) // its files cannot be removed
		err := real(p)
		os.Chmod(project, 0o200) // and then cannot be looked at
		return err
	}
	_, err := moveSession(w.d, w.running(), "home")
	if err == nil || strings.Contains(err.Error(), "none of its files are left") || !strings.Contains(err.Error(), "left there: "+m[0]) {
		t.Fatalf("err %v", err)
	}
	if len(tmuxVerbRuns(w.fixture, "send-keys")) != 0 {
		t.Errorf("resumed: %q", tmuxVerbRuns(w.fixture, "send-keys"))
	}
}

// The removal reports an error, yet nothing of the source is left: it
// moved, and the note says so and how to resume it.
func TestMoveRemovalErrorWithNothingLeft(t *testing.T) {
	w := newMoveWorld(t)
	shortMoveWait(t, 5*time.Second)
	real := removeSource
	t.Cleanup(func() { removeSource = real })
	removeSource = func(p *migrate.Plan) error {
		if err := real(p); err != nil {
			return err
		}
		return errors.New("the disk said no")
	}
	_, err := moveSession(w.d, w.running(), "home")
	want := "moved running-one to home, but removing it from work reported the disk said no, though none of its files are left there; not resumed: claude-profile resume " + sidRun + " resumes it in home"
	if err == nil || err.Error() != want {
		t.Fatalf("err %v\nwant %s", err, want)
	}
	if w.where(sidRun) != "home" || len(tmuxVerbRuns(w.fixture, "send-keys")) != 0 {
		t.Errorf("transcript in %s, resumed %q", w.where(sidRun), tmuxVerbRuns(w.fixture, "send-keys"))
	}
}

// The picker, ended while an action runs, waits for it as the monitor
// does: it says it waits, a signal meanwhile does not end it, and then it
// says what the action did and ends as that signal would have. A Ctrl-C
// sent while $EDITOR had the terminal earlier (settings) was not caught
// for the picker, so it is not the signal it ends as.
func TestPickerWaitsForItsActionWhenItEnds(t *testing.T) {
	f := monitorWorld(t)
	f.d.Env["EDITOR"] = "vi"
	started, release := make(chan struct{}), make(chan struct{})
	oldAction, oldRaise := runAction, raiseSignal
	t.Cleanup(func() { runAction, raiseSignal = oldAction, oldRaise })
	runAction = func(d Deps, a tui.Action) any {
		close(started)
		<-release
		return tui.MsgDone{Session: a.Session.ID, Note: "limits of running-one: MemoryMax=4G"}
	}
	raised := make(chan os.Signal, 2)
	raiseSignal = func(sig os.Signal) { raised <- sig }
	// The test's own catch: a signal the picker has let go must not end
	// the test's process.
	caught := make(chan os.Signal, 4)
	signal.Notify(caught, syscall.SIGINT, syscall.SIGHUP)
	t.Cleanup(func() { signal.Stop(caught) })
	run := f.d.Run
	f.d.Run = func(argv, env []string, stdin io.Reader, stdout, stderr io.Writer) error {
		if argv[0] == "/usr/bin/vi" {
			// A Ctrl-C at the editor, as the terminal sends it.
			syscall.Kill(os.Getpid(), syscall.SIGINT)
			select {
			case <-caught:
			case <-time.After(5 * time.Second):
			}
			return nil
		}
		return run(argv, env, stdin, stdout, stderr)
	}
	p := openTerminal(t)
	d := f.pickerDeps(p)
	stderr := &lockedBuffer{}
	d.Stderr = stderr
	done := make(chan int, 1)
	go func() { done <- RunMultiCall("claude-profile", nil, d) }()
	stop := make(chan struct{})
	defer close(stop)
	typed := func(keys, then string) {
		t.Helper()
		if _, err := p.master.WriteString(keys); err != nil {
			t.Fatal(err)
		}
		if then != "" && !p.shown(then, stop) {
			t.Fatalf("after %q, %q was never shown:\n%q", keys, then, p.screen())
		}
	}
	if !p.shown(pickerUp, stop) {
		t.Fatalf("no picker:\n%q", p.screen())
	}
	typed("2", "running-one")
	typed("s", "Reloaded.")
	typed("\r\x1b[B\x1b[B\x1b[B\x1b[BL", "")
	select {
	case <-started:
	case <-time.After(10 * time.Second):
		t.Fatalf("the action did not start:\n%q", p.screen())
	}
	p.master.Close()
	const waiting = "claude-profile: waiting for limits of running-one to finish…\n"
	for end := time.Now().Add(10 * time.Second); !strings.Contains(stderr.String(), waiting); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("never said it waits: %q", stderr)
		}
	}
	if err := syscall.Kill(os.Getpid(), syscall.SIGHUP); err != nil {
		t.Fatal(err)
	}
	select {
	case code := <-done:
		t.Fatalf("the picker ended (exit %d) with its action running", code)
	case <-time.After(300 * time.Millisecond):
	}
	close(release)
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the picker did not end once its action had")
	}
	if got := stderr.String(); !strings.Contains(got, waiting+"claude-profile: limits of running-one: MemoryMax=4G\n") {
		t.Errorf("stderr %q", got)
	}
	select {
	case sig := <-raised:
		if sig != syscall.SIGHUP {
			t.Errorf("ended as %v, want SIGHUP", sig)
		}
	default:
		t.Error("not ended as the signal would have")
	}
}

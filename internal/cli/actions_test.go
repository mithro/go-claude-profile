package cli

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mithro/go-claude-profile/internal/sessions"
	"github.com/mithro/go-claude-profile/internal/tmux"
	"github.com/mithro/go-claude-profile/internal/tui"
)

func suspendRuns(f *fixture) []string {
	var out []string
	for _, r := range f.runs {
		if strings.HasSuffix(r[0], "claude-suspend") {
			out = append(out, strings.Join(r, " "))
		}
	}
	return out
}

const suspendedJSON = `[{"pane":"%4","target":"main:@3","session_id":"` + sidRun + `","result":"suspended"}]` + "\n"

// suspendWorld is sessionWorld with its tmux server on the socket "other"
// in tmux's own directory, which is where claude-suspend can reach it.
func suspendWorld(t *testing.T) *fixture {
	f, _ := sessionWorld(t)
	sock := filepath.Join(tmux.SocketDir(f.d.Env, f.d.UID), "other")
	f.d.Env["TMUX"] = sock + ",1,0"
	for k, v := range f.runOut {
		if rest, ok := strings.CutPrefix(k, "tmux -S /sock"); ok {
			delete(f.runOut, k)
			f.runOut["tmux -S "+sock+rest] = v
		}
	}
	return f
}

func TestSuspendRunsClaudeSuspend(t *testing.T) {
	f := suspendWorld(t)
	f.runOut["/usr/bin/claude-suspend"] = suspendedJSON
	if code := f.run("claude-profile", "suspend", "running-one"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	if got := suspendRuns(f); len(got) != 1 || got[0] != "/usr/bin/claude-suspend --socket other --pane %4 --json" {
		t.Errorf("ran %q", got)
	}
	if f.out.String() != "suspended running-one\n" {
		t.Errorf("stdout %q", f.out)
	}
}

func TestRestartAddsRestart(t *testing.T) {
	f := suspendWorld(t)
	f.runOut["/usr/bin/claude-suspend"] = suspendedJSON
	if code := f.run("claude-profile", "restart", sidRun); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	if got := suspendRuns(f); len(got) != 1 || got[0] != "/usr/bin/claude-suspend --socket other --pane %4 --json --restart" {
		t.Errorf("ran %q", got)
	}
	if f.out.String() != "restarted running-one\n" {
		t.Errorf("stdout %q", f.out)
	}
}

func TestSuspendReasonIsTheError(t *testing.T) {
	f := suspendWorld(t)
	f.runOut["/usr/bin/claude-suspend"] = `[{"pane":"%4","target":"main:@3","session_id":"` + sidRun + `","result":"failed","reason":"input box not empty"}]` + "\n"
	if code := f.run("claude-profile", "suspend", "running-one"); code != exitFail || !strings.Contains(f.errb.String(), "input box not empty") {
		t.Errorf("exit %d: %s", code, f.errb)
	}
	f.runOut["/usr/bin/claude-suspend"] = `[{"pane":"%4","target":"x","session_id":"","result":"skipped","reason":"busy"}]` + "\n"
	if code := f.run("claude-profile", "suspend", "running-one"); code != exitFail || !strings.Contains(f.errb.String(), "busy") {
		t.Errorf("skipped: exit %d: %s", code, f.errb)
	}
	// No JSON at all.
	delete(f.runOut, "/usr/bin/claude-suspend")
	if code := f.run("claude-profile", "suspend", "running-one"); code != exitFail {
		t.Errorf("no output: exit %d", code)
	}
}

func TestSuspendNeedsClaudeSuspend(t *testing.T) {
	f := suspendWorld(t)
	f.d.LookPath = func(name string) (string, error) {
		if name == "claude-suspend" {
			return "", errors.New("not found")
		}
		return "/usr/bin/" + name, nil
	}
	if code := f.run("claude-profile", "suspend", "running-one"); code != exitFail || !strings.Contains(f.errb.String(), "needs claude-suspend") {
		t.Errorf("exit %d: %s", code, f.errb)
	}
	if got := suspendRuns(f); len(got) != 0 {
		t.Errorf("ran %q", got)
	}
	if abilities(f.d).Suspend {
		t.Error("abilities says it can")
	}
}

func TestAbilitiesFromLookPath(t *testing.T) {
	f := newFixture(t)
	if !abilities(f.d).Suspend {
		t.Error("claude-suspend is on PATH")
	}
}

func TestSuspendNotInTmux(t *testing.T) {
	f, _ := sessionWorld(t)
	s := sessions.Session{Profile: "work", ID: sidRun, State: sessions.Running}
	if _, err := suspendSession(f.d, s, false); err == nil || err.Error() != "not in a tmux pane" {
		t.Errorf("err %v", err)
	}
	if got := suspendRuns(f); len(got) != 0 {
		t.Errorf("ran %q", got)
	}
}

func TestSuspendNamesTheServer(t *testing.T) {
	f := suspendWorld(t)
	f.runOut["/usr/bin/claude-suspend"] = suspendedJSON
	dir := tmux.SocketDir(f.d.Env, f.d.UID)
	for _, name := range []string{"default", "main"} {
		f.runs = nil
		s := sessions.Session{Profile: "work", ID: sidRun, State: sessions.Running, Tmux: &tmux.Pane{PaneID: "%4", Socket: filepath.Join(dir, name)}}
		if _, err := suspendSession(f.d, s, false); err != nil {
			t.Fatal(err)
		}
		if got := suspendRuns(f); len(got) != 1 || got[0] != "/usr/bin/claude-suspend --socket "+name+" --pane %4 --json" {
			t.Errorf("%s: ran %q", name, got)
		}
	}
}

func TestSuspendRefusesAServerOutsideTmuxsDirectory(t *testing.T) {
	f := suspendWorld(t)
	for _, sock := range []string{"/sock", filepath.Join(f.root, "elsewhere", "main")} {
		s := sessions.Session{Profile: "work", ID: sidRun, State: sessions.Running, Tmux: &tmux.Pane{PaneID: "%4", Socket: sock}}
		_, err := suspendSession(f.d, s, false)
		if want := "the pane is on tmux server " + sock + ", which claude-suspend cannot reach (only -L servers)"; err == nil || err.Error() != want {
			t.Errorf("%s: err %v", sock, err)
		}
	}
	if got := suspendRuns(f); len(got) != 0 {
		t.Errorf("ran %q", got)
	}
}

func TestSuspendRefusesAnUnknownProfile(t *testing.T) {
	f := suspendWorld(t)
	s := sessions.Session{Profile: "ghost", ID: "x", State: sessions.Running, Tmux: &tmux.Pane{PaneID: "%4"}}
	if _, err := suspendSession(f.d, s, false); err == nil || err.Error() != "unknown profile ghost" {
		t.Errorf("err %v", err)
	}
}

func TestSuspendRefusesAReservedProfile(t *testing.T) {
	f, _ := sessionWorld(t)
	s := sessions.Session{Profile: "default", ID: "x", State: sessions.Running, Tmux: &tmux.Pane{PaneID: "%4"}}
	_, err := suspendSession(f.d, s, false)
	if err == nil || err.Error() != "default "+tui.ReservedNote {
		t.Errorf("err %v", err)
	}
	if got := suspendRuns(f); len(got) != 0 {
		t.Errorf("ran %q", got)
	}
}

func TestSuspendUsage(t *testing.T) {
	f := newFixture(t)
	for _, c := range []string{"suspend", "restart"} {
		if code := f.run("claude-profile", c); code != exitUsage {
			t.Errorf("%s: exit %d", c, code)
		}
	}
	if code := f.run("claude-profile", "suspend", "nope-nothing"); code != exitFail {
		t.Errorf("no such session: exit %d", code)
	}
}

func TestBackgroundSuspendSaysTheNote(t *testing.T) {
	f := suspendWorld(t)
	f.runOut["/usr/bin/claude-suspend"] = suspendedJSON
	s := sessions.Session{Profile: "work", ID: sidRun, State: sessions.Running, Label: "running-one", Tmux: &tmux.Pane{PaneID: "%4", Socket: filepath.Join(tmux.SocketDir(f.d.Env, f.d.UID), "other")}}
	got := make(chan any, 1)
	new(backgroundActions).start(f.d, tui.Action{Kind: tui.ActSuspend, Keeps: true, Session: s}, func(m any) bool { got <- m; return true })
	select {
	case m := <-got:
		if want := (tui.MsgDone{Session: sidRun, Note: "suspended running-one"}); m != want {
			t.Errorf("%#v", m)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("no MsgDone")
	}
}

// tmuxVerbRuns are the tmux commands run, by their words.
func tmuxVerbRuns(f *fixture, verb string) []string {
	var out []string
	for _, r := range f.runs {
		if r[0] == "tmux" && len(r) > 3 && r[3] == verb {
			out = append(out, strings.Join(r, " "))
		}
	}
	return out
}

// resumeWorld is sessionWorld where pane %9 says its pid is 600, whose
// child is the placeholder for sidSusp.
func resumeWorld(t *testing.T) *fixture {
	f, _ := sessionWorld(t)
	delete(f.runOut, "tmux -S /sock display-message")
	f.runOut["tmux -S /sock display-message -p -t %9 #{pane_pid}"] = "600\n"
	return f
}

func suspendedSession(f *fixture) sessions.Session {
	return sessions.Session{Profile: "work", ID: sidSusp, State: sessions.Suspended, Label: "suspended-one",
		Tmux: &tmux.Pane{Socket: "/sock", PaneID: "%9"}}
}

func TestResumeSendsEnter(t *testing.T) {
	f := resumeWorld(t)
	note, err := resumeSuspended(f.d, suspendedSession(f))
	if err != nil || note != "resumed suspended-one" {
		t.Fatalf("note %q err %v", note, err)
	}
	if got := tmuxVerbRuns(f, "send-keys"); len(got) != 1 || got[0] != "tmux -S /sock send-keys -t %9 Enter" {
		t.Errorf("ran %q", got)
	}
	if got := suspendRuns(f); len(got) != 0 {
		t.Errorf("ran claude-suspend: %q", got)
	}
}

func TestResumeRefusesAShell(t *testing.T) {
	f := resumeWorld(t)
	// The pane has been given back to a shell with nothing below it: the
	// placeholder's process is gone.
	f.processGone(601)
	_, err := resumeSuspended(f.d, suspendedSession(f))
	if err == nil || err.Error() != "suspended-one: its pane no longer holds the placeholder; nothing sent" {
		t.Errorf("err %v", err)
	}
	// A placeholder for another session is no placeholder for this one.
	f.process(601, 600, "2", "/usr/bin/go-tmux-saver claude-resume "+sidPast)
	if _, err := resumeSuspended(f.d, suspendedSession(f)); err == nil {
		t.Error("another session's placeholder passed")
	}
	if got := tmuxVerbRuns(f, "send-keys"); len(got) != 0 {
		t.Errorf("sent %q", got)
	}
}

func TestResumeRefusals(t *testing.T) {
	f := resumeWorld(t)
	s := suspendedSession(f)
	s.Profile = "default"
	if _, err := resumeSuspended(f.d, s); err == nil || !strings.Contains(err.Error(), "reserved") {
		t.Errorf("reserved: %v", err)
	}
	s = suspendedSession(f)
	s.State = sessions.Past
	if _, err := resumeSuspended(f.d, s); err == nil || !strings.Contains(err.Error(), "not suspended") {
		t.Errorf("state: %v", err)
	}
	s = suspendedSession(f)
	s.Tmux = nil
	if _, err := resumeSuspended(f.d, s); err == nil || err.Error() != "not in a tmux pane" {
		t.Errorf("pane: %v", err)
	}
	if len(f.runs) != 0 {
		t.Errorf("ran %q", f.runs)
	}
}

func TestResumeCommandUsesThePane(t *testing.T) {
	f := resumeWorld(t)
	if code := f.run("claude-profile", "resume", sidSusp); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	if f.out.String() != "resumed "+sidSusp+"\n" {
		t.Errorf("stdout %q", f.out)
	}
	if got := tmuxVerbRuns(f, "send-keys"); len(got) != 1 || got[0] != "tmux -S /sock send-keys -t %9 Enter" {
		t.Errorf("ran %q", got)
	}
	if len(f.execs) != 0 {
		t.Errorf("started Claude: %v", f.execs)
	}
	// A shell in the pane: exit 1, the reason on stderr, nothing sent.
	// (The pane is found to hold it by the scan, then says another pid: it
	// was given back to a shell in between.)
	f = resumeWorld(t)
	f.runOut["tmux -S /sock display-message -p -t %9 #{pane_pid}"] = "480\n"
	if code := f.run("claude-profile", "resume", sidSusp); code != exitFail || !strings.Contains(f.errb.String(), "no longer holds the placeholder") {
		t.Errorf("exit %d: %s", code, f.errb)
	}
	if got := tmuxVerbRuns(f, "send-keys"); len(got) != 0 || len(f.execs) != 0 {
		t.Errorf("sent %q, execs %v", got, f.execs)
	}
}

func TestResumeFromTheScreen(t *testing.T) {
	f := resumeWorld(t)
	got := sessionAction(f.d, tui.Action{Kind: tui.ActResume, Session: suspendedSession(f)})
	if got != "resumed suspended-one" {
		t.Errorf("note %q", got)
	}
}

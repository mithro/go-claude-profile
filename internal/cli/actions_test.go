package cli

import (
	"errors"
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

func TestSuspendRunsClaudeSuspend(t *testing.T) {
	f, _ := sessionWorld(t)
	f.runOut["/usr/bin/claude-suspend"] = suspendedJSON
	if code := f.run("claude-profile", "suspend", "running-one"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	if got := suspendRuns(f); len(got) != 1 || got[0] != "/usr/bin/claude-suspend --pane %4 --json" {
		t.Errorf("ran %q", got)
	}
	if f.out.String() != "suspended running-one\n" {
		t.Errorf("stdout %q", f.out)
	}
}

func TestRestartAddsRestart(t *testing.T) {
	f, _ := sessionWorld(t)
	f.runOut["/usr/bin/claude-suspend"] = suspendedJSON
	if code := f.run("claude-profile", "restart", sidRun); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	if got := suspendRuns(f); len(got) != 1 || got[0] != "/usr/bin/claude-suspend --pane %4 --json --restart" {
		t.Errorf("ran %q", got)
	}
	if f.out.String() != "restarted running-one\n" {
		t.Errorf("stdout %q", f.out)
	}
}

func TestSuspendReasonIsTheError(t *testing.T) {
	f, _ := sessionWorld(t)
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
	f, _ := sessionWorld(t)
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
	f, _ := sessionWorld(t)
	f.runOut["/usr/bin/claude-suspend"] = suspendedJSON
	s := sessions.Session{Profile: "work", ID: sidRun, State: sessions.Running, Label: "running-one", Tmux: &tmux.Pane{PaneID: "%4"}}
	got := make(chan any, 1)
	background(f.d, tui.Action{Kind: tui.ActSuspend, Keeps: true, Session: s}, func(m any) { got <- m })
	select {
	case m := <-got:
		if want := (tui.MsgDone{Session: sidRun, Note: "suspended running-one"}); m != want {
			t.Errorf("%#v", m)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("no MsgDone")
	}
}

package cli

import (
	"maps"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mithro/go-claude-profile/internal/monitor"
	"github.com/mithro/go-claude-profile/internal/sessions"
	"github.com/mithro/go-claude-profile/internal/tui"
)

const limitsScope = "/user.slice/user-1000.slice/user@1000.service/claude.slice/claude-work.slice/run-p500-i1.scope"

func systemctlRuns(f *fixture) []string {
	var out []string
	for _, r := range f.runs {
		if r[0] == "systemctl" {
			out = append(out, strings.Join(r, " "))
		}
	}
	return out
}

// limitsWorld is monitorWorld with limits on the profile's slice.
func limitsWorld(t *testing.T) *fixture {
	f := monitorWorld(t)
	for name, body := range map[string]string{"memory.high": "max", "memory.max": "17179869184", "memory.swap.max": "max",
		"pids.max": "max", "cpu.max": "400000 100000"} {
		f.write(filepath.Join(f.d.CgroupRoot, filepath.Dir(limitsScope), name), body+"\n", 0o644)
	}
	return f
}

func TestSetLimitsArgv(t *testing.T) {
	f := newFixture(t)
	s := monitor.Session{Session: sessions.Session{ID: sidRun, Label: "running-one"}, Scope: "run-p500-i1.scope", Limited: true}
	note, err := setLimits(f.d, s, map[string]string{"TasksMax": "100", "MemoryMax": "2g", "CPUQuota": "max"})
	if err != nil {
		t.Fatal(err)
	}
	// Sorted; CPUQuota's infinity is the empty value systemctl takes.
	want := "systemctl --user set-property --runtime run-p500-i1.scope CPUQuota= MemoryMax=2G TasksMax=100"
	if got := systemctlRuns(f); len(got) != 1 || got[0] != want {
		t.Errorf("ran %q, want %q", got, want)
	}
	if note != "limits of running-one: CPUQuota=infinity MemoryMax=2G TasksMax=100" {
		t.Errorf("note %q", note)
	}
	// A value that does not parse runs nothing.
	f.runs = nil
	if _, err := setLimits(f.d, s, map[string]string{"MemoryMax": "2 G"}); err == nil || len(systemctlRuns(f)) != 0 {
		t.Errorf("err %v, ran %q", err, systemctlRuns(f))
	}
}

func TestLimitsCommandSets(t *testing.T) {
	f := limitsWorld(t)
	if code := f.run("claude-profile", "limits", sidRun, "MemoryHigh=3g", "TasksMax=max"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	if got := systemctlRuns(f); len(got) != 1 || got[0] != "systemctl --user set-property --runtime run-p500-i1.scope MemoryHigh=3G TasksMax=infinity" {
		t.Errorf("ran %q", got)
	}
	if !strings.HasPrefix(f.out.String(), "limits of ") || !strings.HasSuffix(f.out.String(), ": MemoryHigh=3G TasksMax=infinity\n") {
		t.Errorf("stdout %q", f.out)
	}
}

func TestLimitsCommandPrints(t *testing.T) {
	f := limitsWorld(t)
	if code := f.run("claude-profile", "limits", sidRun); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	want := "" +
		"               session     profile's slice\n" +
		"MemoryHigh     infinity    infinity\n" +
		"MemoryMax      8G          16G\n" +
		"MemorySwapMax  infinity    infinity\n" +
		"CPUQuota       infinity    400%\n" +
		"TasksMax       4096        infinity\n"
	if f.out.String() != want {
		t.Errorf("stdout:\n%s\nwant:\n%s", f.out, want)
	}
	if got := systemctlRuns(f); len(got) != 0 {
		t.Errorf("ran %q", got)
	}
}

func TestLimitsCommandUsage(t *testing.T) {
	f := limitsWorld(t)
	for _, args := range [][]string{{}, {sidRun, "MemoryMax"}, {sidRun, "CPUWeight=100"}, {sidRun, "MemoryMax=2 G"},
		{sidRun, "CPUQuota=150 %"}, {sidRun, "MemoryMax=5"}, {sidRun, "TasksMax=8"}, {sidRun, "TasksMax=100", "TasksMax=200"}} {
		if code := f.run("claude-profile", append([]string{"limits"}, args...)...); code != exitUsage {
			t.Errorf("%q: exit %d: %s", args, code, f.errb)
		}
	}
	if !strings.Contains(f.errb.String(), "TasksMax is given twice") {
		t.Errorf("stderr %q", f.errb)
	}
	if got := systemctlRuns(f); len(got) != 0 {
		t.Errorf("ran %q", got)
	}
}

func TestLimitsRefusedWithoutOwnScope(t *testing.T) {
	for _, c := range []struct {
		name, want string
		setup      func(f *fixture)
	}{
		{"no scope of its own", "has no scope of its own", func(f *fixture) {
			f.write(filepath.Join(f.d.ProcRoot, "500", "cgroup"), "0::/user.slice/user-1000.slice/session-1.scope\n", 0o644)
		}},
		{"a scope outside claude.slice", "has no scope of its own", func(f *fixture) {
			f.write(filepath.Join(f.d.ProcRoot, "500", "cgroup"), "0::/user.slice/user-1000.slice/user@1000.service/app.slice/run-x.scope\n", 0o644)
		}},
		{"started inside its scope", "its scope is run-p500-i1.scope, which it was started inside (by PID 410 x); limits there would apply to that too", func(f *fixture) {
			// A tmux server started from another Claude: its panes are in
			// that Claude's scope, whatever systemd named it.
			f.process(410, 400, "1", "tmux")
			f.process(500, 410, "4242", "claude")
			f.write(filepath.Join(f.d.CgroupRoot, limitsScope, "cgroup.procs"), "400\n410\n500\n", 0o644)
		}},
		{"shared", "shares its scope with 1 other", func(f *fixture) {
			work := filepath.Join(f.home, ".claude-work")
			f.process(510, 500, "4343", "claude")
			f.write(filepath.Join(f.d.ProcRoot, "510", "cgroup"), "0::"+limitsScope+"\n", 0o644)
			f.write(filepath.Join(work, "sessions", "510.json"), `{"pid":510,"sessionId":"`+sidPast+`","procStart":"4343","status":"idle"}`, 0o644)
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := limitsWorld(t)
			c.setup(f)
			if code := f.run("claude-profile", "limits", sidRun, "MemoryMax=2G"); code != exitFail || !strings.Contains(f.errb.String(), c.want) {
				t.Errorf("exit %d: %s", code, f.errb)
			}
			// The screens get no form, but the reason, and the action ends.
			msg := limitsForm(f.d, tui.Action{Kind: tui.ActLimits, Profile: "work", Session: sessions.Session{ID: sidRun, Profile: "work"}})
			if done, ok := msg.(tui.MsgDone); !ok || !strings.Contains(done.Note, c.want) || done.Session != sidRun {
				t.Errorf("form: %#v", msg)
			}
			if got := systemctlRuns(f); len(got) != 0 {
				t.Errorf("ran %q", got)
			}
		})
	}
}

func TestLimitsFormData(t *testing.T) {
	f := limitsWorld(t)
	s := sessions.Session{ID: sidRun, Profile: "work", Label: "running-one"}
	msg := limitsForm(f.d, tui.Action{Kind: tui.ActLimits, Profile: "work", Session: s})
	form, ok := msg.(tui.MsgLimitsForm)
	if !ok {
		t.Fatalf("%#v", msg)
	}
	if form.Session.ID != sidRun || form.Profile != "work" ||
		!maps.Equal(form.Values, map[string]string{"MemoryHigh": "infinity", "MemoryMax": "8G", "MemorySwapMax": "infinity", "CPUQuota": "infinity", "TasksMax": "4096"}) ||
		!maps.Equal(form.Slice, map[string]string{"MemoryHigh": "infinity", "MemoryMax": "16G", "MemorySwapMax": "infinity", "CPUQuota": "400%", "TasksMax": "infinity"}) {
		t.Errorf("form %+v", form)
	}
	// The form's Enter: the values set, the note for the footer.
	act := tui.Action{Kind: tui.ActLimits, Profile: "work", Session: s, Keeps: true, Limits: map[string]string{"MemoryMax": "4G"}, Scope: form.Scope}
	note := sessionAction(f.d, act)
	if note != "limits of running-one: MemoryMax=4G" {
		t.Errorf("note %q", note)
	}
	if got := systemctlRuns(f); len(got) != 1 || got[0] != "systemctl --user set-property --runtime run-p500-i1.scope MemoryMax=4G" {
		t.Errorf("ran %q", got)
	}
	// A session that has ended since the form opened.
	f.processGone(500)
	f.runs = nil
	note = sessionAction(f.d, act)
	if note != "limits: running-one is not running" || len(systemctlRuns(f)) != 0 {
		t.Errorf("note %q, ran %q", note, systemctlRuns(f))
	}
}

// The form's Enter checks the scope again just before set-property: it is
// still the session's own, and still the one the form was filled from.
func TestApplyLimitsChecksTheScopeAgain(t *testing.T) {
	f := limitsWorld(t)
	s := sessions.Session{ID: sidRun, Profile: "work", Label: "running-one"}
	form, ok := limitsForm(f.d, tui.Action{Kind: tui.ActLimits, Profile: "work", Session: s}).(tui.MsgLimitsForm)
	if !ok || form.Scope != "run-p500-i1.scope" {
		t.Fatalf("form %+v", form)
	}
	act := tui.Action{Kind: tui.ActLimits, Profile: "work", Session: s, Keeps: true, Limits: map[string]string{"MemoryMax": "4G"}, Scope: form.Scope}
	// Its scope is now one it was started inside: the PID it had is a
	// child of a process in it (as it would be after a restart in a pane
	// whose tmux server is in that scope).
	procs := filepath.Join(f.d.CgroupRoot, limitsScope, "cgroup.procs")
	f.process(777, 1, "7", "tmux")
	f.process(500, 777, "4242", "claude")
	f.write(procs, "500\n777\n", 0o644)
	if note := sessionAction(f.d, act); !strings.Contains(note, "which it was started inside (by PID 777 x)") || len(systemctlRuns(f)) != 0 {
		t.Errorf("note %q, ran %q", note, systemctlRuns(f))
	}
	f.process(500, 1, "4242", "claude")
	f.write(procs, "500\n", 0o644)
	// The form was filled from another scope: the session has restarted.
	act.Scope = "run-p499-i1.scope"
	if note := sessionAction(f.d, act); note != "limits: the session restarted; open the form again" || len(systemctlRuns(f)) != 0 {
		t.Errorf("note %q, ran %q", note, systemctlRuns(f))
	}
}

// A process forked in its scope after /proc was walked, and one its tree
// left behind (nohup … &, a daemonising MCP helper) that pid 1 adopted, are
// no ancestors of the session: its scope is still its own, and L opens the
// form, every time.
func TestLimitsForkAndOrphanAreStillItsOwnScope(t *testing.T) {
	f := limitsWorld(t)
	f.process(778, 1, "8", "mcp-helper") // orphaned
	// 779 is in cgroup.procs, not yet in /proc: forked between the two.
	f.write(filepath.Join(f.d.CgroupRoot, limitsScope, "cgroup.procs"), "500\n778\n779\n", 0o644)
	s := sessions.Session{ID: sidRun, Profile: "work", Label: "running-one"}
	for range 2 {
		if form, ok := limitsForm(f.d, tui.Action{Kind: tui.ActLimits, Profile: "work", Session: s}).(tui.MsgLimitsForm); !ok || form.Scope != "run-p500-i1.scope" {
			t.Errorf("no form: %+v", form)
		}
	}
	act := tui.Action{Kind: tui.ActLimits, Profile: "work", Session: s, Keeps: true, Limits: map[string]string{"MemoryMax": "4G"}, Scope: "run-p500-i1.scope"}
	if note := sessionAction(f.d, act); note != "limits of running-one: MemoryMax=4G" {
		t.Errorf("note %q", note)
	}
}

// A plugin's hook runs a claude -p of its own when a session starts, in the
// session's scope and orphaned: the session can still be limited meanwhile,
// and the helper cannot.
func TestLimitsWhileAHelperClaudeRuns(t *testing.T) {
	f := limitsWorld(t)
	work := filepath.Join(f.home, ".claude-work")
	f.process(510, 1, "5151", "claude")
	f.write(filepath.Join(f.d.ProcRoot, "510", "cgroup"), "0::"+limitsScope+"\n", 0o644)
	f.write(filepath.Join(f.d.CgroupRoot, limitsScope, "cgroup.procs"), "500\n510\n", 0o644)
	f.write(filepath.Join(work, "sessions", "510.json"), `{"pid":510,"sessionId":"`+sidPast+`","procStart":"5151","status":"busy","entrypoint":"sdk-cli"}`, 0o644)
	if code := f.run("claude-profile", "limits", sidRun, "MemoryMax=4G"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	if got := systemctlRuns(f); len(got) != 1 || got[0] != "systemctl --user set-property --runtime run-p500-i1.scope MemoryMax=4G" {
		t.Errorf("ran %q", got)
	}
	f.runs = nil
	if code := f.run("claude-profile", "limits", "510", "MemoryMax=4G"); code != exitFail || !strings.Contains(f.errb.String(), "shares its scope with 1 other") || len(systemctlRuns(f)) != 0 {
		t.Errorf("the helper: exit %d: %s", code, f.errb)
	}
	// With another session in the scope too it is refused, and the helper is
	// not one of those it is shared with.
	f.process(520, 1, "5252", "claude")
	f.write(filepath.Join(f.d.ProcRoot, "520", "cgroup"), "0::"+limitsScope+"\n", 0o644)
	f.write(filepath.Join(f.d.CgroupRoot, limitsScope, "cgroup.procs"), "500\n510\n520\n", 0o644)
	f.write(filepath.Join(work, "sessions", "520.json"), `{"pid":520,"sessionId":"520aaaaa-0000-4000-8000-000000000520","procStart":"5252","status":"idle","entrypoint":"cli"}`, 0o644)
	if code := f.run("claude-profile", "limits", "500", "MemoryMax=4G"); code != exitFail || !strings.Contains(f.errb.String(), "shares its scope with 1 other") || len(systemctlRuns(f)) != 0 {
		t.Errorf("beside another session: exit %d: %s", code, f.errb)
	}
}

// One session open in two terminals: each Claude is in its own scope, and
// the limits are those of the process named, never the first with the ID.
func TestLimitsOfTheProcessNamed(t *testing.T) {
	f := limitsWorld(t)
	work := filepath.Join(f.home, ".claude-work")
	second := filepath.Join(filepath.Dir(limitsScope), "run-p510-i1.scope")
	f.process(510, 1, "5151", "claude")
	f.write(filepath.Join(f.d.ProcRoot, "510", "cgroup"), "0::"+second+"\n", 0o644)
	for name, body := range map[string]string{"cgroup.procs": "510", "memory.max": "max", "pids.max": "max"} {
		f.write(filepath.Join(f.d.CgroupRoot, second, name), body+"\n", 0o644)
	}
	f.write(filepath.Join(work, "sessions", "510.json"), `{"pid":510,"sessionId":"`+sidRun+`","procStart":"5151","status":"idle"}`, 0o644)
	if code := f.run("claude-profile", "limits", "510", "MemoryMax=4G"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	if got := systemctlRuns(f); len(got) != 1 || got[0] != "systemctl --user set-property --runtime run-p510-i1.scope MemoryMax=4G" {
		t.Errorf("ran %q", got)
	}
	s := sessions.Session{ID: sidRun, Profile: "work", Label: "running-one", PID: 510}
	if form, ok := limitsForm(f.d, tui.Action{Kind: tui.ActLimits, Profile: "work", Session: s}).(tui.MsgLimitsForm); !ok || form.Scope != "run-p510-i1.scope" {
		t.Errorf("form %+v", form)
	}
	// That process gone, the other with the ID is not taken in its place.
	f.processGone(510)
	f.runs = nil
	act := tui.Action{Kind: tui.ActLimits, Profile: "work", Session: s, Keeps: true, Limits: map[string]string{"MemoryMax": "4G"}, Scope: "run-p510-i1.scope"}
	if note := sessionAction(f.d, act); note != "limits: running-one is not running" || len(systemctlRuns(f)) != 0 {
		t.Errorf("note %q, ran %q", note, systemctlRuns(f))
	}
}

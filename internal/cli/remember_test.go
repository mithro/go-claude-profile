package cli

import (
	"errors"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/mithro/go-claude-profile/internal/menu"
)

// terminalRun runs the program as someone typing the command at a terminal
// does: stdin is a terminal and so is the controlling one. No picker is
// expected, and nothing is typed.
func (f *fixture) terminalRun(argv0 string, args ...string) int {
	f.t.Helper()
	code, p := f.pickerRun("", argv0, args...)
	if p.pickerShown() {
		f.t.Errorf("%s %q: the picker was shown", argv0, args)
	}
	return code
}

func (f *fixture) state() menu.State {
	return menu.LoadState(menu.StatePath(f.d.Env, f.home))
}

// rememberFixture is bareFixture with a past session in work, and no
// inherited CLAUDE_PROFILE.
func rememberFixture(t *testing.T) *fixture {
	t.Helper()
	f := bareFixture(t)
	delete(f.d.Env, "CLAUDE_PROFILE")
	f.transcript(filepath.Join(f.home, ".claude-work"), sidPast, filepath.Join(f.root, "src", "past"), "past-one", 0)
	return f
}

// A launch that names a profile, typed at a terminal, is what Enter, Enter
// in the picker repeats next: the profile, and whether a session was
// resumed. How the profile was named does not matter; the name the
// program was run as does (TestALauncherNamedAfterItsProfileIsNotRemembered).
func TestALaunchFromATerminalIsRemembered(t *testing.T) {
	for name, tc := range map[string]struct {
		argv      []string
		last, did string
	}{
		"run --profile":                        {[]string{"claude-profile", "run", "--profile", "work"}, "profile:work", "new"},
		"run --profile with a prompt":          {[]string{"claude-profile", "run", "--profile", "work", "issues"}, "profile:work", "new"},
		"run --profile, --resume":              {[]string{"claude-profile", "run", "--profile", "work", "--", "--resume", sidPast}, "profile:work", "resume"},
		"resume":                               {[]string{"claude-profile", "resume", sidPast}, "profile:work", "resume"},
		"resume by name":                       {[]string{"claude-profile", "resume", "past-one"}, "profile:work", "resume"},
		"a launcher, the session's profile":    {[]string{"claude", "--resume", sidPast}, "profile:work", "resume"},
		"cc, the session's profile":            {[]string{"/home/u/bin/cc", "--resume", sidPast}, "profile:work", "resume"},
		"run --profile under a release's name": {[]string{"claude-profile-linux-amd64", "run", "--profile", "work"}, "profile:work", "new"},
		// Someone at the terminal typed it: -p is theirs too.
		"run --profile, -p": {[]string{"claude-profile", "run", "--profile", "work", "--", "-p", "hello"}, "profile:work", "new"},
	} {
		t.Run(name, func(t *testing.T) {
			f := rememberFixture(t)
			f.terminalRun(tc.argv[0], tc.argv[1:]...)
			if len(f.execs) != 1 {
				t.Fatalf("execs = %+v; stderr %s", f.execs, f.errb)
			}
			st := f.state()
			if st.Last != tc.last || st.Did[tc.last] != tc.did || st.Window != "" {
				t.Errorf("last.json = %+v, want last %q, did %q and no window", st, tc.last, tc.did)
			}
			if strings.Contains(f.errb.String(), "warning") {
				t.Errorf("stderr = %q", f.errb)
			}
		})
	}
}

// The whole path: a profile started from the command line is where the
// picker's Enter, Enter starts next.
func TestEnterEnterRepeatsALaunchFromTheCommandLine(t *testing.T) {
	f := rememberFixture(t)
	f.terminalRun("claude-profile", "run", "--profile", "work")
	f.pickerRun("\r\r", "claude-profile")
	if len(f.execs) != 2 {
		t.Fatalf("execs = %+v; stderr %s", f.execs, f.errb)
	}
	typed, repeated := f.execs[0], f.execs[1]
	if !slices.Equal(typed.argv, repeated.argv) || !slices.Equal(typed.env, repeated.env) {
		t.Errorf("Enter, Enter started %q %q\nthe command line started %q %q", repeated.argv, repeated.env, typed.argv, typed.env)
	}
}

// What a launch from the command line records is what the picker records:
// the rest of the file, and a file an older version wrote, are kept.
func TestALaunchFromATerminalKeepsTheRestOfTheState(t *testing.T) {
	f := rememberFixture(t)
	path := menu.StatePath(f.d.Env, f.home)
	// What an older version wrote.
	f.write(path, `{"last":"profile:home"}`+"\n", 0o600)
	f.terminalRun("claude-profile", "run", "--profile", "work")
	if st := f.state(); st.Last != "profile:work" || st.Did["profile:work"] != "new" {
		t.Errorf("after an older version's file: %+v", st)
	}
	if err := menu.SaveState(path, menu.State{Last: "profile:home", Window: windowNew,
		Did: map[string]string{"profile:home": "resume", "profile:work": "resume"}}); err != nil {
		t.Fatal(err)
	}
	f.terminalRun("claude-profile", "run", "--profile", "work")
	want := menu.State{Last: "profile:work", Window: windowNew,
		Did: map[string]string{"profile:home": "resume", "profile:work": "new"}}
	if st := f.state(); st.Last != want.Last || st.Window != want.Window || !maps.Equal(st.Did, want.Did) {
		t.Errorf("last.json = %+v, want %+v", st, want)
	}
}

// inNewWindow runs what tmux was last asked to run in a new window, as tmux
// does: in a terminal. It is this program again.
func (f *fixture) inNewWindow() int {
	f.t.Helper()
	if len(f.execs) == 0 || len(f.execs[len(f.execs)-1].argv) < 4 || f.execs[len(f.execs)-1].argv[3] != "new-window" {
		f.t.Fatalf("no new window: %+v\n%s", f.execs, f.errb)
	}
	argv := f.execs[len(f.execs)-1].argv
	cmd := argv[slices.Index(argv, "--")+1:]
	if cmd[0] != f.d.Self {
		f.t.Fatalf("the new window runs %q", cmd)
	}
	f.execs = nil
	return f.terminalRun("claude-profile", cmd[1:]...)
}

// --window new from the command line: the program that asks tmux for the
// window records nothing, because the launch can still be refused in the
// window. The run that tmux starts there has a terminal and records it,
// after its own checks. Where the picker's Tab switch stood is not changed.
func TestALaunchFromATerminalInANewWindowIsRememberedByTheWindow(t *testing.T) {
	f := rememberFixture(t)
	f.terminalRun("claude-profile", "run", "--profile", "work", "--window", "new")
	if len(f.execs) != 0 || f.lastChoice() != "" {
		t.Fatalf("outside tmux: execs %+v, last %q", f.execs, f.lastChoice())
	}
	f.d.Env["TMUX"] = "/sock,1,0"
	f.terminalRun("claude-profile", "run", "--profile", "work", "--window", "new", "--", "--resume", sidPast)
	if len(f.execs) != 1 || f.execs[0].argv[3] != "new-window" {
		t.Fatalf("no new window: %+v\n%s", f.execs, f.errb)
	}
	if st := f.state(); st.Last != "" || len(st.Did) != 0 || st.Window != "" {
		t.Errorf("recorded before the window ran anything: %+v", st)
	}
	f.inNewWindow()
	if len(f.execs) != 1 {
		t.Fatalf("the window started nothing: %+v\n%s", f.execs, f.errb)
	}
	if st := f.state(); st.Last != "profile:work" || st.Did["profile:work"] != "resume" || st.Window != "" {
		t.Errorf("last.json = %+v", st)
	}
}

// A launch that the new window refuses is not remembered: here the temp
// directory cannot be made, which only the run in the window finds.
func TestALaunchTheNewWindowRefusesIsNotRemembered(t *testing.T) {
	f := rememberFixture(t)
	f.terminalRun("claude-profile", "run", "--profile", "home")
	before := f.state()
	if before.Last != "profile:home" {
		t.Fatalf("setup: %+v; stderr %s", before, f.errb)
	}
	if err := os.RemoveAll(filepath.Join(f.home, ".claude-tmp")); err != nil {
		t.Fatal(err)
	}
	f.write(filepath.Join(f.home, ".claude-tmp"), "in the way\n", 0o644)
	f.d.Env["TMUX"] = "/sock,1,0"
	f.execs = nil
	f.terminalRun("claude-profile", "run", "--profile", "work", "--window", "new")
	if st := f.state(); st.Last != before.Last || !maps.Equal(st.Did, before.Did) {
		t.Errorf("last.json = %+v when the window was asked for, was %+v", st, before)
	}
	if code := f.inNewWindow(); code == exitOK || len(f.execs) != 0 {
		t.Errorf("the window: exit %d, execs %+v", code, f.execs)
	}
	if st := f.state(); st.Last != before.Last || !maps.Equal(st.Did, before.Did) {
		t.Errorf("last.json = %+v after the window refused, was %+v; stderr %s", st, before, f.errb)
	}
}

// Only someone at a terminal changes what Enter, Enter repeats: stdin and
// the controlling terminal are both terminals, as for the picker. A script,
// cron or a program running claude -p does not.
func TestALaunchWithoutATerminalIsNotRemembered(t *testing.T) {
	commands := [][]string{
		{"claude-profile", "run", "--profile", "work"},
		{"claude-profile", "run", "--profile", "work", "--", "-p", "hello"},
		{"claude-profile", "resume", sidPast},
		{"claude", "--resume", sidPast},
		{"claude-work"},
	}
	for name, where := range map[string]func(f *fixture, p *terminal){
		"no terminal at all": func(f *fixture, p *terminal) {},
		"stdin is a pipe, the terminal is there": func(f *fixture, p *terminal) {
			f.d.OpenTTY = p.open
		},
		"stdin is a terminal, there is no controlling terminal": func(f *fixture, p *terminal) {
			f.d.StdinTTY = func() bool { return true }
		},
		"stdin is a terminal, what opens is not one": func(f *fixture, p *terminal) {
			f.d.StdinTTY = func() bool { return true }
			f.d.OpenTTY = func() (io.ReadCloser, error) { return os.Open(os.DevNull) }
		},
		"TERM is dumb": func(f *fixture, p *terminal) {
			f.d.StdinTTY = func() bool { return true }
			f.d.OpenTTY = p.open
			f.d.Env["TERM"] = "dumb"
		},
		"TERM is not set": func(f *fixture, p *terminal) {
			f.d.StdinTTY = func() bool { return true }
			f.d.OpenTTY = p.open
			delete(f.d.Env, "TERM")
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := rememberFixture(t)
			f.d.Env["TERM"] = "xterm-256color"
			where(f, openTerminal(t))
			for _, argv := range commands {
				f.execs = nil
				f.run(argv[0], argv[1:]...)
				if len(f.execs) != 1 {
					t.Fatalf("%q: execs = %+v; stderr %s", argv, f.execs, f.errb)
				}
				if st := f.state(); st.Last != "" || len(st.Did) != 0 {
					t.Errorf("%q was remembered: %+v", argv, st)
				}
			}
		})
	}
}

// A launch that takes the profile of the session it is run from
// (CLAUDE_PROFILE) is remembered at a terminal as any other launch is:
// the next claude typed there lands in the same profile. Without a
// terminal it is not.
func TestAnInheritedProfileIsRemembered(t *testing.T) {
	for _, argv := range [][]string{{"claude"}, {"claude-profile", "run"}, {"claude", "-p", "hello"}} {
		f := rememberFixture(t)
		f.d.Env["CLAUDE_PROFILE"] = "work"
		f.terminalRun(argv[0], argv[1:]...)
		if len(f.execs) != 1 {
			t.Fatalf("%q: execs = %+v; stderr %s", argv, f.execs, f.errb)
		}
		if st := f.state(); st.Last != "profile:work" || st.Did["profile:work"] != "new" {
			t.Errorf("%q at a terminal: last.json = %+v", argv, st)
		}
		g := rememberFixture(t)
		g.d.Env["CLAUDE_PROFILE"] = "work"
		g.run(argv[0], argv[1:]...)
		if len(g.execs) != 1 {
			t.Fatalf("%q: execs = %+v; stderr %s", argv, g.execs, g.errb)
		}
		if _, err := os.Stat(menu.StatePath(g.d.Env, g.home)); !os.IsNotExist(err) {
			t.Errorf("%q without a terminal wrote last.json: %v", argv, err)
		}
	}
}

// A launch that is refused, or that fails before anything is started, is
// not remembered: what was remembered before stays.
func TestARefusedLaunchFromATerminalIsNotRemembered(t *testing.T) {
	for name, tc := range map[string]struct {
		argv  []string
		broke func(f *fixture)
	}{
		"no such profile":                {[]string{"claude-profile", "run", "--profile", "nosuch"}, nil},
		"run --config, which is no flag": {[]string{"claude-profile", "run", "--config", "work"}, nil},
		"the reserved profile":           {[]string{"claude-profile", "run", "--profile", "default"}, nil},
		"a session of another profile":   {[]string{"claude-profile", "run", "--profile", "home", "--", "--resume", sidPast}, nil},
		"--window new outside tmux":      {[]string{"claude-profile", "run", "--profile", "work", "--window", "new"}, nil},
		"the temp directory check": {[]string{"claude-profile", "run", "--profile", "work"}, func(f *fixture) {
			f.d.CheckTmp = func(string, int) error { return errors.New("on tmpfs") }
		}},
		"the temp directory cannot be made": {[]string{"claude-profile", "run", "--profile", "work"}, func(f *fixture) {
			if err := os.RemoveAll(filepath.Join(f.home, ".claude-tmp")); err != nil {
				f.t.Fatal(err)
			}
			f.write(filepath.Join(f.home, ".claude-tmp"), "in the way\n", 0o644)
		}},
		"the session's directory is gone": {[]string{"claude-profile", "resume", sidPast}, func(f *fixture) {
			f.d.Chdir = func(dir string) error { return errors.New("no such directory") }
		}},
		"no systemd-run": {[]string{"claude-profile", "run", "--profile", "work"}, func(f *fixture) {
			f.d.LookPath = func(name string) (string, error) { return "", errors.New("not found") }
		}},
		"the slice units cannot be reloaded": {[]string{"claude-profile", "run", "--profile", "work"}, func(f *fixture) {
			// The units the launch before wrote: they are written again.
			if err := os.RemoveAll(filepath.Join(f.home, ".config", "systemd")); err != nil {
				f.t.Fatal(err)
			}
			f.d.Run = func(argv, env []string, stdin io.Reader, stdout, stderr io.Writer) error {
				if slices.Equal(argv, []string{"systemctl", "--user", "daemon-reload"}) {
					return errors.New("no user manager")
				}
				return nil
			}
		}},
	} {
		t.Run(name, func(t *testing.T) {
			f := rememberFixture(t)
			f.profile("default", "me@example.com")
			// The session's directory, for resume to start in.
			if err := os.MkdirAll(filepath.Join(f.root, "src", "past"), 0o755); err != nil {
				t.Fatal(err)
			}
			f.terminalRun("claude-profile", "run", "--profile", "home")
			before := f.state()
			if before.Last != "profile:home" {
				t.Fatalf("setup: %+v; stderr %s", before, f.errb)
			}
			f.execs = nil
			if tc.broke != nil {
				tc.broke(f)
			}
			code := f.terminalRun(tc.argv[0], tc.argv[1:]...)
			if code == exitOK || len(f.execs) != 0 {
				t.Errorf("exit %d, execs %+v", code, f.execs)
			}
			if st := f.state(); st.Last != before.Last || !maps.Equal(st.Did, before.Did) {
				t.Errorf("last.json = %+v after the refused launch, was %+v; stderr %s", st, before, f.errb)
			}
		})
	}
}

// last.json that cannot be written is a warning: the launch goes on.
func TestALaunchGoesOnWhenItCannotBeRemembered(t *testing.T) {
	f := rememberFixture(t)
	f.write(filepath.Join(f.root, "file"), "", 0o644)
	f.d.Env["XDG_STATE_HOME"] = filepath.Join(f.root, "file")
	f.terminalRun("claude-profile", "run", "--profile", "work")
	if len(f.execs) != 1 {
		t.Errorf("execs = %+v", f.execs)
	}
	if want := "claude-profile: warning: could not remember the choice: "; !strings.HasPrefix(f.errb.String(), want) {
		t.Errorf("stderr = %q, want it to start %q", f.errb, want)
	}
}

// Nor is a launch held up by the lock on last.json: when another program
// holds it and does not let go, the launch goes on with the same warning,
// and what was remembered stays.
func TestALaunchGoesOnWhenTheStateIsLocked(t *testing.T) {
	f := rememberFixture(t)
	path := menu.StatePath(f.d.Env, f.home)
	if err := menu.SaveState(path, menu.State{Last: "profile:home"}); err != nil {
		t.Fatal(err)
	}
	held, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	if err := syscall.Flock(int(held.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	f.terminalRun("claude-profile", "run", "--profile", "work")
	if len(f.execs) != 1 {
		t.Errorf("execs = %+v", f.execs)
	}
	if want := "claude-profile: warning: could not remember the choice: "; !strings.HasPrefix(f.errb.String(), want) || !strings.Contains(f.errb.String(), "last.json.lock") {
		t.Errorf("stderr = %q, want it to start %q and name the lock", f.errb, want)
	}
	if st := f.state(); st.Last != "profile:home" {
		t.Errorf("last.json = %+v", st)
	}
}

// A relative XDG_STATE_HOME is ignored: a resume, which changes to the
// session's directory before it records, writes last.json under the home
// directory, where the picker reads it, and nothing in the directory it
// was run from.
func TestARelativeXDGStateHomeIsIgnored(t *testing.T) {
	f := rememberFixture(t)
	from := filepath.Join(f.root, "from")
	if err := os.MkdirAll(filepath.Join(f.root, "src", "past"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(from, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(from)
	f.d.Env["XDG_STATE_HOME"] = "relstate"
	f.terminalRun("claude-profile", "resume", sidPast)
	if len(f.execs) != 1 {
		t.Fatalf("execs = %+v; stderr %s", f.execs, f.errb)
	}
	if st := menu.LoadState(filepath.Join(f.home, ".local", "state", "claude-profile", "last.json")); st.Last != "profile:work" {
		t.Errorf("last.json under the home directory = %+v; stderr %s", st, f.errb)
	}
	if _, err := os.Stat(filepath.Join(from, "relstate")); err == nil {
		t.Errorf("relstate was made in the directory the program was run from")
	}
}

func mustRead(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

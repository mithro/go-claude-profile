package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/mithro/go-claude-profile/internal/menu"
)

// procStat is a /proc/PID/stat line of a process whose parent is ppid, in
// the session sid, that started at start (clock ticks): the fields
// terminalPlace reads.
func procStat(pid, ppid, sid int, start string) string {
	f := make([]string, 50)
	for i := range f {
		f[i] = "0"
	}
	f[0], f[1], f[2], f[3], f[19] = "S", strconv.Itoa(ppid), strconv.Itoa(sid), strconv.Itoa(sid), start
	return fmt.Sprintf("%d (my shell) %s\n", pid, strings.Join(f, " "))
}

// fakeProcess puts the process pid, started at start, a session leader
// whose parent is init, in the fixture's /proc.
func (f *fixture) fakeProcess(pid int, start string) {
	f.t.Helper()
	f.fakeChild(pid, 1, start)
}

// fakeChild is fakeProcess for a child of ppid.
func (f *fixture) fakeChild(pid, ppid int, start string) {
	f.t.Helper()
	f.write(filepath.Join(f.d.ProcRoot, strconv.Itoa(pid), "stat"), procStat(pid, ppid, pid, start), 0o644)
}

// runsIn makes this program's stdin the device dev, in the session whose
// leader is sid.
func (f *fixture) runsIn(dev string, sid int) {
	f.t.Helper()
	self := filepath.Join(f.d.ProcRoot, "self")
	f.write(filepath.Join(self, "stat"), procStat(4242, sid, sid, "9999"), 0o644)
	link := filepath.Join(self, "fd", "0")
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		f.t.Fatal(err)
	}
	os.Remove(link)
	if err := os.Symlink(dev, link); err != nil {
		f.t.Fatal(err)
	}
}

// processGone takes the process pid out of the fixture's /proc.
func (f *fixture) processGone(pid int) {
	f.t.Helper()
	if err := os.RemoveAll(filepath.Join(f.d.ProcRoot, strconv.Itoa(pid))); err != nil {
		f.t.Fatal(err)
	}
}

// inPane makes the program run in the pane of a tmux server whose process
// is server, started at start; the server's socket is /sock. The pane's
// shell, which leads its session, is the server's child, as in tmux: pid
// server+1+N for the pane %N, on /dev/pts/(20+N).
func (f *fixture) inPane(server int, start, pane string) {
	f.t.Helper()
	n, err := strconv.Atoi(strings.TrimPrefix(pane, "%"))
	if err != nil {
		f.t.Fatal(err)
	}
	f.fakeProcess(server, start)
	f.fakeChild(server+1+n, server, "800")
	f.runsIn("/dev/pts/"+strconv.Itoa(20+n), server+1+n)
	f.d.Env["TMUX"] = "/sock," + strconv.Itoa(server) + ",0"
	f.d.Env["TMUX_PANE"] = pane
}

// atTTY makes the program run outside tmux on the terminal device dev, in
// the session whose leader (the terminal's shell) is sid, started at
// start.
func (f *fixture) atTTY(dev string, sid int, start string) {
	f.t.Helper()
	delete(f.d.Env, "TMUX")
	delete(f.d.Env, "TMUX_PANE")
	f.fakeProcess(sid, start)
	f.runsIn(dev, sid)
}

// enterEnter is Enter, Enter in the picker of claude: the profile it
// starts in.
func (f *fixture) enterEnter() string {
	f.t.Helper()
	f.execs = nil
	f.pickerRun("\r\r", "claude")
	if len(f.execs) != 1 {
		f.t.Fatalf("Enter, Enter started %d: stderr %s", len(f.execs), f.errb)
	}
	return envOf(f.execs[0].env)["CLAUDE_PROFILE"]
}

// startedIn is the profile the last exec started in.
func (f *fixture) startedIn() string {
	f.t.Helper()
	if len(f.execs) == 0 {
		f.t.Fatalf("nothing started: stderr %s", f.errb)
	}
	return envOf(f.execs[len(f.execs)-1].env)["CLAUDE_PROFILE"]
}

// Two tmux panes, each with a launch through claude in another profile:
// the picker in each opens on its own choice, and the machine's record
// is the one written last.
func TestEachPaneHasItsOwnLastChoice(t *testing.T) {
	f := rememberFixture(t)
	f.inPane(500, "777", "%1")
	f.pickerRun(keysHome, "claude")
	f.inPane(500, "777", "%2")
	f.pickerRun(keysWork, "claude")
	if f.startedIn() != "work" {
		t.Fatalf("setup: started in %q", f.startedIn())
	}
	f.inPane(500, "777", "%1")
	if got := f.enterEnter(); got != "home" {
		t.Errorf("pane %%1 repeats %q, want home", got)
	}
	f.inPane(500, "777", "%2")
	if got := f.enterEnter(); got != "work" {
		t.Errorf("pane %%2 repeats %q, want work", got)
	}
	st := f.state()
	if st.Last != "profile:work" || len(st.Terminals) != 2 ||
		st.Terminals["tmux:/sock:%1"].Last != "profile:home" || st.Terminals["tmux:/sock:%2"].Last != "profile:work" ||
		st.Terminals["tmux:/sock:%1"].Guard != "500:777" {
		t.Errorf("last.json = %+v; terminals %+v %+v", st, st.Terminals["tmux:/sock:%1"], st.Terminals["tmux:/sock:%2"])
	}
	// A pane with no record of its own opens on the machine's.
	f.inPane(500, "777", "%3")
	if got := f.enterEnter(); got != "work" {
		t.Errorf("a new pane repeats %q, want the machine's last, work", got)
	}
}

// Outside tmux the terminal is the device of stdin, with its shell: a
// launch typed there is what its picker opens on, and another terminal's
// launch does not change that.
func TestATerminalWithoutTmuxHasItsOwnLastChoice(t *testing.T) {
	f := rememberFixture(t)
	f.atTTY("/dev/pts/5", 300, "1000")
	f.terminalRun("claude-profile", "run", "--profile", "home")
	f.atTTY("/dev/pts/6", 301, "1001")
	f.terminalRun("claude", "--resume", sidPast) // work
	if st := f.state(); st.Last != "profile:work" || st.Terminals["tty:/dev/pts/5"].Guard != "300:1000" || st.Terminals["tty:/dev/pts/5"].Last != "profile:home" {
		t.Errorf("last.json = %+v", st)
	}
	f.atTTY("/dev/pts/5", 300, "1000")
	if got := f.enterEnter(); got != "home" {
		t.Errorf("pts/5 repeats %q, want home", got)
	}
}

// A terminal device given to a new terminal (another shell leads its
// session) does not inherit the choice made on the old one: its picker
// opens on the machine's.
func TestAReusedTerminalDeviceIsANewTerminal(t *testing.T) {
	for name, tc := range map[string]struct {
		sid   int
		start string
	}{
		"the same shell":              {300, "1000"},
		"another shell":               {301, "2000"},
		"the same pid, started later": {300, "2000"},
	} {
		t.Run(name, func(t *testing.T) {
			f := rememberFixture(t)
			f.atTTY("/dev/pts/5", 300, "1000")
			f.terminalRun("claude-profile", "run", "--profile", "home")
			f.inPane(500, "777", "%1")
			f.terminalRun("claude-profile", "run", "--profile", "work")
			want := "work"
			if name == "the same shell" {
				want = "home"
			} else {
				f.processGone(300)
			}
			f.atTTY("/dev/pts/5", tc.sid, tc.start)
			if got := f.enterEnter(); got != want {
				t.Errorf("pts/5 repeats %q, want %s", got, want)
			}
		})
	}
}

// The help or version shortcut reads what was used last in the same
// order as the picker (this terminal's, else the machine's), and writes
// nothing: last.json is the same, byte for byte.
func TestHelpAndVersionReadThisTerminalsChoice(t *testing.T) {
	f := rememberFixture(t)
	f.inPane(500, "777", "%1")
	f.terminalRun("claude-profile", "run", "--profile", "home")
	f.inPane(500, "777", "%2")
	f.terminalRun("claude-profile", "run", "--profile", "work")
	path := menu.StatePath(f.d.Env, f.home)
	before := mustRead(t, path)
	for pane, want := range map[string]string{"%1": "home", "%2": "work", "%3": "work"} {
		f.inPane(500, "777", pane)
		for _, args := range [][]string{{"--version"}, {"-h"}} {
			f.execs = nil
			f.terminalRun("claude", args...)
			if got := f.startedIn(); got != want {
				t.Errorf("pane %s, claude %q: started in %q, want %q", pane, args, got, want)
			}
			if after := mustRead(t, path); after != before {
				t.Errorf("pane %s, claude %q changed last.json:\n%s\nwas\n%s", pane, args, after, before)
			}
		}
	}
}

// What is not recorded, at a terminal: last.json stays as it was, byte
// for byte. A launcher named after its profile (decision 5: "The
// claude-XXX items should not update the last profile used any time"), a
// help or version request that names its profile, and the commands that
// start no Claude (my call: only a launch records).
func TestWhatIsNotRemembered(t *testing.T) {
	for name, argv := range map[string][]string{
		"claude-work":                     {"claude-work"},
		"claude-work --resume":            {"claude-work", "--resume", sidPast},
		"claude-work -p":                  {"claude-work", "-p", "hello"},
		"claude-work --version":           {"claude-work", "--version"},
		"run --profile work -- --version": {"claude-profile", "run", "--profile", "work", "--", "--version"},
		"run --profile work -- -h":        {"claude-profile", "run", "--profile", "work", "--", "-h"},
		"claude --resume … --help":        {"claude", "--resume", sidPast, "--help"},
		"CLAUDE_PROFILE, claude -v":       {"claude", "-v"},
		"claude-profile --version":        {"claude-profile", "--version"},
		"claude-profile --help":           {"claude-profile", "--help"},
		"list":                            {"claude-profile", "list"},
		"show work":                       {"claude-profile", "show", "work"},
		"which":                           {"claude-profile", "which"},
		"sessions work":                   {"claude-profile", "sessions", "work"},
	} {
		t.Run(name, func(t *testing.T) {
			f := rememberFixture(t)
			if strings.HasPrefix(name, "CLAUDE_PROFILE") {
				f.d.Env["CLAUDE_PROFILE"] = "work"
			}
			f.inPane(500, "777", "%1")
			f.terminalRun("claude-profile", "run", "--profile", "home")
			path := menu.StatePath(f.d.Env, f.home)
			before := mustRead(t, path)
			f.execs = nil
			f.terminalRun(argv[0], argv[1:]...)
			if after := mustRead(t, path); after != before {
				t.Errorf("%q changed last.json:\n%s\nwas\n%s\nstderr %s", argv, after, before, f.errb)
			}
		})
	}
}

// A launch in a new tmux window is recorded by the run in the window,
// under that window's pane: not under the pane it was asked for from.
func TestANewWindowIsRecordedUnderItsOwnPane(t *testing.T) {
	f := rememberFixture(t)
	f.inPane(500, "777", "%1")
	f.terminalRun("claude-profile", "run", "--profile", "work", "--window", "new")
	f.d.Env["TMUX_PANE"] = "%9" // tmux gives the new window's pane its own
	f.inNewWindow()
	st := f.state()
	if st.Last != "profile:work" || st.Terminals["tmux:/sock:%9"] == nil || st.Terminals["tmux:/sock:%9"].Last != "profile:work" {
		t.Errorf("last.json = %+v", st)
	}
	if st.Terminals["tmux:/sock:%1"] != nil {
		t.Errorf("the pane the window was asked from has a record: %+v", st.Terminals["tmux:/sock:%1"])
	}
}

// The records of terminals that are gone are dropped when the file is
// next written: a terminal whose shell has ended, and a tmux server that
// has.
func TestRecordsOfGoneTerminalsAreDropped(t *testing.T) {
	f := rememberFixture(t)
	f.atTTY("/dev/pts/5", 300, "1000")
	f.terminalRun("claude-profile", "run", "--profile", "home")
	f.inPane(500, "777", "%1")
	f.terminalRun("claude-profile", "run", "--profile", "home")
	f.atTTY("/dev/pts/6", 301, "1001")
	f.terminalRun("claude-profile", "run", "--profile", "home")
	if n := len(f.state().Terminals); n != 3 {
		t.Fatalf("setup: %d records", n)
	}
	f.processGone(300)
	f.processGone(500)
	f.terminalRun("claude-profile", "run", "--profile", "work")
	st := f.state()
	if len(st.Terminals) != 1 || st.Terminals["tty:/dev/pts/6"] == nil {
		t.Errorf("records = %+v", st.Terminals)
	}
}

// Where no terminal can be told apart (no /proc of this process, no
// tmux), only the machine's record is written and read.
func TestNoTerminalToTellApart(t *testing.T) {
	f := rememberFixture(t)
	f.terminalRun("claude-profile", "run", "--profile", "work")
	st := f.state()
	if st.Last != "profile:work" || len(st.Terminals) != 0 {
		t.Errorf("last.json = %+v", st)
	}
	if got := f.enterEnter(); got != "work" {
		t.Errorf("Enter, Enter started in %q", got)
	}
}

// A tmux socket whose path has a comma in it is the pane's key whole.
func TestASocketWithACommaIsTheKeyWhole(t *testing.T) {
	f := rememberFixture(t)
	f.inPane(500, "777", "%1")
	f.d.Env["TMUX"] = "/a,b/sock,500,0"
	f.terminalRun("claude-profile", "run", "--profile", "work")
	if st := f.state(); st.Terminals["tmux:/a,b/sock:%1"] == nil || st.Terminals["tmux:/a,b/sock:%1"].Guard != "500:777" {
		t.Errorf("records = %v", st.Terminals)
	}
}

// Only a terminal device is a terminal's key: a pseudo-terminal
// (/dev/pts/N) or a virtual console (/dev/ttyN). Anything else stdin is
// open on records the machine's record only.
func TestOnlyATerminalDeviceIsAKey(t *testing.T) {
	for dev, key := range map[string]string{
		"/dev/pts/5":       "tty:/dev/pts/5",
		"/dev/tty3":        "tty:/dev/tty3",
		"/dev/null":        "",
		"/dev/tty":         "",
		"/dev/pts/ptmx":    "",
		"/dev/ttyS0":       "",
		"/dev/pts/../null": "",
		"pipe:[1234]":      "",
	} {
		t.Run(dev, func(t *testing.T) {
			f := rememberFixture(t)
			f.atTTY(dev, 300, "1000")
			f.terminalRun("claude-profile", "run", "--profile", "work")
			st := f.state()
			if st.Last != "profile:work" {
				t.Fatalf("last.json = %+v; stderr %s", st, f.errb)
			}
			if key == "" && len(st.Terminals) != 0 || key != "" && (len(st.Terminals) != 1 || st.Terminals[key] == nil) {
				t.Errorf("records = %v, want only %q", st.Terminals, key)
			}
		})
	}
}

// A terminal started from a tmux pane (an xterm, an IDE) inherits TMUX and
// TMUX_PANE, but its shell is not the tmux server's child: it is a
// terminal of its own, by its device, and neither reads nor writes the
// pane's record.
func TestAnInheritedTmuxIsNotThePane(t *testing.T) {
	for name, ppid := range map[string]int{"started from the pane's shell": 501, "a child of init": 1} {
		t.Run(name, func(t *testing.T) {
			f := rememberFixture(t)
			f.inPane(500, "777", "%0")
			f.terminalRun("claude-profile", "run", "--profile", "home")
			f.inPane(500, "777", "%1")
			f.terminalRun("claude-profile", "run", "--profile", "work")
			f.inPane(500, "777", "%0") // the variables of pane %0
			f.fakeChild(900, ppid, "5000")
			f.runsIn("/dev/pts/40", 900)
			if got := f.enterEnter(); got != "work" {
				t.Errorf("the xterm's picker repeats %q, want the machine's last, work", got)
			}
			st := f.state()
			if st.Terminals["tmux:/sock:%0"].Last != "profile:home" {
				t.Errorf("pane %%0's record = %+v", st.Terminals["tmux:/sock:%0"])
			}
			if r := st.Terminals["tty:/dev/pts/40"]; r == nil || r.Guard != "900:5000" || r.Last != "profile:work" {
				t.Errorf("the xterm's record = %+v; records %v", r, st.Terminals)
			}
		})
	}
}

// new, apply and settings, which make, change or open a profile, record
// it at a terminal once they have done it: the coordinating session's
// call on the owner's "What ever makes the most sense". new is what the
// picker's "+ new" records (did new); apply and settings change no
// session, so what was done in the profile last (did) stays.
func TestNewApplyAndSettingsRecordTheirProfile(t *testing.T) {
	for name, tc := range map[string]struct {
		argv      []string
		last, did string
	}{
		"new":      {[]string{"claude-profile", "new", "fresh"}, "profile:fresh", "new"},
		"apply":    {[]string{"claude-profile", "apply", "--config", "clean", "work"}, "profile:work", "resume"},
		"settings": {[]string{"claude-profile", "settings", "work"}, "profile:work", "resume"},
	} {
		t.Run(name, func(t *testing.T) {
			f, _, _ := configsFixture(t)
			f.profile("work", "w@example.com")
			f.d.Env["EDITOR"] = "vi"
			path := menu.StatePath(f.d.Env, f.home)
			f.write(path, `{"last":"profile:other","did":{"profile:work":"resume"}}`, 0o600)
			f.inPane(500, "777", "%1")
			f.terminalRun(tc.argv[0], tc.argv[1:]...)
			st := f.state()
			if st.Last != tc.last || st.Did[tc.last] != tc.did {
				t.Fatalf("last.json = %+v, want last %q did %q; stderr %s", st, tc.last, tc.did, f.errb)
			}
			if r := st.Terminals["tmux:/sock:%1"]; r == nil || r.Last != tc.last || r.Did[tc.last] != map[bool]string{true: "new"}[tc.did == "new"] {
				t.Errorf("the pane's record = %+v", r)
			}
			if got := f.enterEnter(); got != strings.TrimPrefix(tc.last, "profile:") {
				t.Errorf("Enter, Enter then starts in %q", got)
			}
		})
	}
}

// What does not record: the same commands without a terminal, when they
// fail or change nothing (apply --dry-run, settings --path), and the
// commands that only read (the coordinating session's call).
func TestCommandsThatDoNotRecord(t *testing.T) {
	for name, tc := range map[string]struct {
		argv     []string
		terminal bool
	}{
		"new, no terminal":            {[]string{"claude-profile", "new", "fresh"}, false},
		"apply, no terminal":          {[]string{"claude-profile", "apply", "--config", "clean", "work"}, false},
		"settings, no terminal":       {[]string{"claude-profile", "settings", "work"}, false},
		"new of a profile there is":   {[]string{"claude-profile", "new", "work"}, true},
		"apply of no such profile":    {[]string{"claude-profile", "apply", "--config", "clean", "nosuch"}, true},
		"apply of the reserved one":   {[]string{"claude-profile", "apply", "--config", "clean", "default"}, true},
		"apply --dry-run":             {[]string{"claude-profile", "apply", "--dry-run", "--config", "clean", "work"}, true},
		"settings --path":             {[]string{"claude-profile", "settings", "--path", "work"}, true},
		"settings of no such profile": {[]string{"claude-profile", "settings", "nosuch"}, true},
		"show":                        {[]string{"claude-profile", "show", "work"}, true},
		"chrome":                      {[]string{"claude-profile", "chrome", "work"}, true},
		"doctor":                      {[]string{"claude-profile", "doctor"}, true},
	} {
		t.Run(name, func(t *testing.T) {
			f, _, _ := configsFixture(t)
			f.profile("work", "w@example.com")
			f.d.Env["EDITOR"] = "vi"
			path := menu.StatePath(f.d.Env, f.home)
			before := `{"last":"profile:other","did":{"profile:work":"resume"}}`
			f.write(path, before, 0o600)
			f.inPane(500, "777", "%1")
			if tc.terminal {
				f.terminalRun(tc.argv[0], tc.argv[1:]...)
			} else {
				f.run(tc.argv[0], tc.argv[1:]...)
			}
			if after := mustRead(t, path); after != before {
				t.Errorf("%q changed last.json:\n%s\nstderr %s", tc.argv, after, f.errb)
			}
		})
	}
}

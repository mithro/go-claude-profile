package cli

import (
	"encoding/json"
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

func TestVersion(t *testing.T) {
	f := newFixture(t)
	for _, arg := range []string{"version", "--version", "-v"} {
		if got := f.run("/usr/bin/claude-profile", arg); got != exitOK {
			t.Fatalf("%s: exit %d", arg, got)
		}
		if got, want := f.out.String(), "claude-profile dev\n"; got != want {
			t.Errorf("%s: got %q, want %q", arg, got, want)
		}
	}
}

// Bare claude-profile opens the picker, even with CLAUDE_PROFILE inherited
// (as inside a session), and launches the choice as run --profile would.
func TestNoArgumentsOpensThePicker(t *testing.T) {
	f := newFixture(t)
	f.profile("home", "me@example.com")
	work := f.profile("work", "w@example.com")
	f.d.Env["CLAUDE_PROFILE"] = "home"
	// The second profile, then a new session in it.
	code, p := f.pickerRun("2n", "", "claude-profile")
	if code != exitFail {
		t.Fatalf("exit %d, want the recorded exec's %d; stderr %s", code, exitFail, f.errb)
	}
	if !p.pickerShown() {
		t.Errorf("the picker was not shown: %q", p.screen())
	}
	if len(f.execs) != 1 || envOf(f.execs[0].env)["CLAUDE_CONFIG_DIR"] != work {
		t.Fatalf("execs = %+v; stderr %s", f.execs, f.errb)
	}
	bare := f.execs[0]
	f.run("claude-profile", "run", "--profile", "work")
	if len(f.execs) != 2 {
		t.Fatalf("run --profile work: %d execs; stderr %s", len(f.execs), f.errb)
	}
	run := f.execs[1]
	if bare.path != run.path || !slices.Equal(bare.argv, run.argv) || !slices.Equal(bare.env, run.env) {
		t.Errorf("bare: %s %q %q\nrun --profile work: %s %q %q", bare.path, bare.argv, bare.env, run.path, run.argv, run.env)
	}
}

// Bare claude-profile where the picker cannot open does not take the
// inherited CLAUDE_PROFILE instead: it says how to name a profile.
func TestNoArgumentsWithoutTerminal(t *testing.T) {
	f := newFixture(t)
	f.profile("home", "me@example.com")
	f.profile("work", "w@example.com")
	f.d.Env["CLAUDE_PROFILE"] = "work"
	if got := f.run("claude-profile"); got != exitUsage {
		t.Fatalf("exit %d, want %d; stderr %s", got, exitUsage, f.errb)
	}
	if want := "claude-profile: " + mustName("stdin is not a terminal", "home, work", true); f.errb.String() != want {
		t.Errorf("stderr:\n got %q\nwant %q", f.errb.String(), want)
	}
	if len(f.execs) != 0 || len(f.runs) != 0 {
		t.Errorf("launched without a choice: execs %v, runs %v", f.execs, f.runs)
	}
}

// run keeps taking the inherited profile without asking.
func TestRunTakesInheritedProfile(t *testing.T) {
	f := newFixture(t)
	f.profile("default", "me@example.com")
	work := f.profile("work", "w@example.com")
	f.d.Env["CLAUDE_PROFILE"] = "work"
	code, p := f.pickerRun("q", "", "claude-profile", "run")
	if len(f.execs) != 1 || envOf(f.execs[0].env)["CLAUDE_CONFIG_DIR"] != work {
		t.Fatalf("exit %d, execs = %+v; stderr %s", code, f.execs, f.errb)
	}
	if p.pickerShown() {
		t.Errorf("run showed the picker: %q", p.screen())
	}
}

func TestHelpSaysNoCommandOpensThePicker(t *testing.T) {
	f := newFixture(t)
	if got := f.run("claude-profile", "help"); got != exitOK {
		t.Fatalf("exit %d", got)
	}
	if want := "With no command, it shows the profile picker"; !strings.Contains(f.out.String(), want) {
		t.Errorf("help = %q, want it to contain %q", f.out.String(), want)
	}
}

func TestUnknownCommand(t *testing.T) {
	f := newFixture(t)
	if got := f.run("claude-profile", "frob"); got != exitUsage {
		t.Fatalf("exit %d, want %d", got, exitUsage)
	}
	if want := `claude-profile: unknown command "frob"`; !strings.Contains(f.errb.String(), want) {
		t.Errorf("stderr = %q, want it to contain %q", f.errb.String(), want)
	}
	// A typo or a Claude flag is not passed to Claude.
	f.profile("default", "claude@example.com")
	for _, arg := range []string{"frob", "--resume", "-p"} {
		if got := f.run("claude-profile", arg); got != exitUsage {
			t.Errorf("%s: exit %d, want %d", arg, got, exitUsage)
		}
	}
	if len(f.execs) != 0 || len(f.runs) != 0 {
		t.Errorf("unknown commands launched: execs %v, runs %v", f.execs, f.runs)
	}
}

// A config.json written before the colour was reserved may give it to an
// account: every command but version stops, naming the account.
func TestReservedColourInConfigStopsCommands(t *testing.T) {
	f := newFixture(t)
	f.config(`{"accounts": [{"email": "grey@example.com", "color": {"light": "#585858", "dark": "#767676", "xterm": 243}}]}`)
	if got := f.run("claude-profile", "list"); got != exitUsage {
		t.Fatalf("exit %d, want %d", got, exitUsage)
	}
	for _, want := range []string{"accounts[0].color (grey@example.com)", "xterm: 243 is reserved for accounts without a configured colour"} {
		if !strings.Contains(f.errb.String(), want) {
			t.Errorf("stderr = %q, want it to contain %q", f.errb.String(), want)
		}
	}
}

func TestBrokenConfigStopsCommands(t *testing.T) {
	f := newFixture(t)
	f.config(`{"nonsense": 1}`)
	if got := f.run("claude-profile", "list"); got != exitUsage {
		t.Fatalf("exit %d, want %d", got, exitUsage)
	}
	if !strings.Contains(f.errb.String(), `unknown field "nonsense"`) {
		t.Errorf("stderr = %q", f.errb.String())
	}
	if got := f.run("claude-profile", "version"); got != exitOK {
		t.Errorf("version with a broken config: exit %d", got)
	}
}

// A config.json from before name_arg was removed stops every command, and
// says what to do about it.
func TestConfigWithNameArgIsRefused(t *testing.T) {
	f := newFixture(t)
	f.profile("work", "w@example.com")
	f.config(`{"configs": {"claude-ac": {"profile": "work", "name_arg": {"env": "AC_SESSION", "prefix": "ac-"}}}}`)
	msg := filepath.Join(f.home, ".config", "claude-profile", "config.json") +
		": configs.claude-ac.name_arg: this key was removed: a launcher now passes every argument to Claude unchanged." +
		" Delete the key, and name a session as with claude: --name NAME"
	want := "claude-profile: " + msg + "\n"
	for _, argv := range [][]string{{"claude-ac", "issues"}, {"claude-profile", "run", "--config", "claude-ac"}, {"claude-profile", "list"}} {
		if got := f.run(argv[0], argv[1:]...); got != exitUsage || f.errb.String() != want {
			t.Errorf("%q: exit %d, stderr:\n got %q\nwant %q", argv, got, f.errb.String(), want)
		}
		if len(f.execs) != 0 {
			t.Errorf("%q: started %+v", argv, f.execs)
		}
	}
	// doctor reports a config it cannot load as one of its checks.
	if got := f.run("claude-profile", "doctor"); got != exitFail || !strings.Contains(f.out.String(), msg) {
		t.Errorf("doctor: exit %d, stdout %q, want it to contain %q", got, f.out.String(), msg)
	}
}

// bareFixture: me@ has home; w@ has work and its configs. The picker's
// rows: home, new for me@, work, claude-ac (variables and PATH), claude-bl
// (require_env), claude-w, new for w@, new.
func bareFixture(t *testing.T) *fixture {
	t.Helper()
	f := newFixture(t)
	f.profile("home", "me@example.com")
	f.profile("work", "w@example.com")
	// claude-ac's wrapper directory holds another claude, which a launch
	// that chooses its own profile or config must not pick up from PATH.
	f.write(filepath.Join(f.root, "wrap", "claude"), "#!/bin/sh\nexit 0\n", 0o755)
	f.config(`{"configs": {
		"claude-ac": {"profile": "work",
			"env": {"AC_FLAG": "1"}, "path_prepend": ["` + filepath.Join(f.root, "wrap") + `"]},
		"claude-bl": {"profile": "work", "require_env": ["BL_SESSION"]},
		"claude-w": {"profile": "work", "args": ["--model", "opus"]}}}`)
	f.d.Env["CLAUDE_PROFILE"] = "home"
	return f
}

// What is typed in the picker of bareFixture for a new session in each
// row: the second profile (work), back to the list, down to the row, n.
const (
	keysWork     = "2n"
	keysClaudeAC = "2hjn"
	keysClaudeBL = "2hjjn"
	keysClaudeW  = "2hjjjn"
	// "+ new profile" for work's account, named fresh, with the setup the
	// chooser starts on.
	keysNewFresh = "2+fresh\r\r"
)

func (f *fixture) lastChoice() string {
	return menu.LoadState(menu.StatePath(f.d.Env, f.home)).Last
}

// bareMatches runs bare claude-profile, types keys in its picker and answer
// to the question after it, and checks it execs what run with runArgs
// execs.
func (f *fixture) bareMatches(keys, answer string, runArgs ...string) {
	f.t.Helper()
	f.execs = nil
	f.pickerRun(keys, answer, "claude-profile")
	if len(f.execs) != 1 {
		f.t.Fatalf("bare with %q: %d execs; stderr %s", keys, len(f.execs), f.errb)
	}
	f.run("claude-profile", append([]string{"run"}, runArgs...)...)
	if len(f.execs) != 2 {
		f.t.Fatalf("run %q: %d execs; stderr %s", runArgs, len(f.execs), f.errb)
	}
	bare, run := f.execs[0], f.execs[1]
	if bare.path != run.path || !slices.Equal(bare.argv, run.argv) || !slices.Equal(bare.env, run.env) {
		f.t.Errorf("bare: %s %q %q\nrun %q: %s %q %q", bare.path, bare.argv, bare.env, runArgs, run.path, run.argv, run.env)
	}
}

func TestNoArgumentsConfigEntry(t *testing.T) {
	f := bareFixture(t)
	f.bareMatches(keysClaudeW, "", "--config", "claude-w")
	if got := f.lastChoice(); got != "config:claude-w" {
		t.Errorf("last choice = %q", got)
	}
}

// A choice that cannot launch is not remembered, from the picker of bare
// claude-profile or of run.
func TestFailedChoiceNotRemembered(t *testing.T) {
	for name, tc := range map[string]struct {
		args         []string
		keys, answer string
		broke        func(f *fixture)
	}{
		"bare, require_env unset": {nil, keysClaudeBL, "", nil},
		"run, require_env unset":  {[]string{"run"}, keysClaudeBL, "", nil},
		// What can still refuse a launch once it is built.
		"bare, the temp directory cannot be made": {nil, keysWork, "", func(f *fixture) {
			if err := os.RemoveAll(filepath.Join(f.home, ".claude-tmp")); err != nil {
				f.t.Fatal(err)
			}
			f.write(filepath.Join(f.home, ".claude-tmp"), "in the way\n", 0o644)
		}},
		"bare, the slice units cannot be reloaded": {nil, keysWork, "", func(f *fixture) {
			if err := os.RemoveAll(filepath.Join(f.home, ".config", "systemd")); err != nil {
				f.t.Fatal(err)
			}
			run := f.d.Run
			f.d.Run = func(argv, env []string, stdin io.Reader, stdout, stderr io.Writer) error {
				if slices.Equal(argv, []string{"systemctl", "--user", "daemon-reload"}) {
					return errors.New("no user manager")
				}
				return run(argv, env, stdin, stdout, stderr)
			}
		}},
	} {
		t.Run(name, func(t *testing.T) {
			f := bareFixture(t)
			delete(f.d.Env, "CLAUDE_PROFILE")
			f.pickerRun(keysClaudeW, "", "claude-profile")
			if got := f.lastChoice(); got != "config:claude-w" {
				t.Fatalf("setup: last choice = %q; stderr %s", got, f.errb)
			}
			f.execs = nil
			if tc.broke != nil {
				tc.broke(f)
			}
			got, p := f.pickerRun(tc.keys, tc.answer, "claude-profile", tc.args...)
			if got == exitOK || len(f.execs) != 0 || !p.pickerShown() {
				t.Errorf("exit %d, execs %v, the picker shown: %v", got, f.execs, p.pickerShown())
			}
			if got := f.lastChoice(); got != "config:claude-w" {
				t.Errorf("last choice = %q after a failed launch; stderr %s", got, f.errb)
			}
		})
	}
}

// Quitting is not a failure to report: nothing is printed, and the status
// alone says that nothing was started.
func TestQuittingThePickerStartsNothing(t *testing.T) {
	for name, keys := range map[string]string{"q": "q", "Esc": "\x1b", "Ctrl-C": "\x03", "q in a profile": "2q"} {
		t.Run(name, func(t *testing.T) {
			f := bareFixture(t)
			got, p := f.pickerRun(keys, "", "claude-profile")
			if got != exitFail || !p.pickerShown() {
				t.Errorf("exit %d, want %d; the picker shown: %v", got, exitFail, p.pickerShown())
			}
			if f.out.Len() != 0 || f.errb.Len() != 0 {
				t.Errorf("printed: stdout %q, stderr %q", f.out.String(), f.errb.String())
			}
			// The terminal is given back, and nothing is written on it
			// after that. What the program wrote may not have been read
			// from the terminal's other side yet: wait for it.
			gone := p.shown(pickerGone, nil)
			if _, after, _ := strings.Cut(p.screen(), pickerGone); !gone || strings.Contains(after, "cancelled") {
				t.Errorf("the screen given back: %v; after it: %q", gone, after)
			}
			if len(f.execs) != 0 {
				t.Errorf("launched: execs %v", f.execs)
			}
			if got := f.lastChoice(); got != "" {
				t.Errorf("last choice = %q", got)
			}
		})
	}
}

// The picker ending without a key is a quit too: the terminal hanging up
// (its other side closed), and SIGTERM and SIGHUP, which the picker takes
// while it is up. The picker runs in the test's own process, so that is
// where the signals are sent.
func TestThePickerEndingWithoutAKeyStartsNothing(t *testing.T) {
	signalled := func(sig syscall.Signal) func(*terminal) {
		return func(*terminal) {
			if err := syscall.Kill(os.Getpid(), sig); err != nil {
				t.Errorf("sending %v: %v", sig, err)
			}
		}
	}
	for name, end := range map[string]func(*terminal){
		"hang-up": func(p *terminal) {
			if err := p.master.Close(); err != nil {
				t.Errorf("closing the terminal's other side: %v", err)
			}
		},
		"SIGTERM": signalled(syscall.SIGTERM),
		"SIGHUP":  signalled(syscall.SIGHUP),
	} {
		t.Run(name, func(t *testing.T) {
			f := bareFixture(t)
			p := openTerminal(t)
			got := f.pickerRunThen(p, func() { end(p) }, "claude-profile")
			if got != exitFail || !p.pickerShown() {
				t.Errorf("exit %d, want %d; the picker shown: %v", got, exitFail, p.pickerShown())
			}
			if f.out.Len() != 0 || f.errb.Len() != 0 {
				t.Errorf("printed: stdout %q, stderr %q", f.out.String(), f.errb.String())
			}
			// A terminal that is still there is given back, with nothing
			// written on it after that.
			if name != "hang-up" {
				if !p.shown(pickerGone, nil) {
					t.Error("the screen was not given back")
				}
				if _, after, _ := strings.Cut(p.screen(), pickerGone); after != "" {
					t.Errorf("written after the screen was given back: %q", after)
				}
			}
			if len(f.execs) != 0 {
				t.Errorf("launched: execs %v", f.execs)
			}
			if got := f.lastChoice(); got != "" {
				t.Errorf("last choice = %q", got)
			}
		})
	}
}

// A read of the terminal that fails while the picker is up is not the user
// quitting: it is reported. Here the terminal was opened for writing only,
// so the read of the first key fails.
func TestAFailedReadInThePickerIsReported(t *testing.T) {
	f := bareFixture(t)
	p := openTerminal(t)
	writeOnly, err := os.OpenFile(p.tty.Name(), os.O_WRONLY|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { writeOnly.Close() })
	p.tty = writeOnly
	got := f.pickerRunThen(p, func() {
		if _, err := p.master.WriteString("j"); err != nil {
			t.Errorf("typing: %v", err)
		}
	}, "claude-profile")
	if want := "claude-profile: the profile picker: read the terminal: bad file descriptor\n"; got != exitFail || f.errb.String() != want || f.out.Len() != 0 {
		t.Errorf("exit %d, stdout %q, stderr %q; want exit %d and stderr %q", got, f.out.String(), f.errb.String(), exitFail, want)
	}
	if !p.shown(pickerGone, nil) {
		t.Error("the screen was not given back")
	}
	if len(f.execs) != 0 || f.lastChoice() != "" {
		t.Errorf("launched: execs %v; last choice %q", f.execs, f.lastChoice())
	}
}

// fakeLogin makes d.Run log a new profile in as w@example.com, recording
// the login's argv and environment.
func (f *fixture) fakeLogin() (loginArgv, loginEnv *[]string) {
	var la, le []string
	f.d.Run = func(argv, env []string, stdin io.Reader, stdout, stderr io.Writer) error {
		// The picker's loaders run programs from several goroutines.
		f.runMu.Lock()
		defer f.runMu.Unlock()
		f.runs = append(f.runs, argv)
		if len(argv) < 3 || argv[1] != "auth" || argv[2] != "login" {
			return nil // systemctl daemon-reload after the new profile's slice
		}
		la, le = argv, env
		dir := envOf(env)["CLAUDE_CONFIG_DIR"]
		return os.WriteFile(filepath.Join(dir, ".claude.json"), []byte(`{"oauthAccount": {"emailAddress": "w@example.com"}}`), 0o600)
	}
	return &la, &le
}

// checkLogin checks the login ran the claude from the original PATH, with
// none of a parent claude-ac session's variables.
func (f *fixture) checkLogin(argv, env []string) {
	f.t.Helper()
	if want := []string{filepath.Join(f.bin, "claude"), "auth", "login", "--claudeai", "--email", "w@example.com"}; !slices.Equal(argv, want) {
		f.t.Fatalf("login argv = %q, want %q; stderr %s", argv, want, f.errb)
	}
	e := envOf(env)
	for _, k := range []string{"AC_FLAG", "CLAUDE_PROFILE_CONFIG", "CLAUDE_PROFILE_SET"} {
		if v, ok := e[k]; ok {
			f.t.Errorf("login env %s = %q", k, v)
		}
	}
	if e["PATH"] != f.bin || e["CLAUDE_CONFIG_DIR"] != filepath.Join(f.home, ".claude-fresh") {
		f.t.Errorf("login env PATH = %q, CLAUDE_CONFIG_DIR = %q", e["PATH"], e["CLAUDE_CONFIG_DIR"])
	}
}

func TestNoArgumentsNewProfile(t *testing.T) {
	for name, inSession := range map[string]bool{"fresh": false, "inside a claude-ac session": true} {
		t.Run(name, func(t *testing.T) {
			f := bareFixture(t)
			if inSession {
				f.parentSession()
			}
			loginArgv, loginEnv := f.fakeLogin()
			f.pickerRun(keysNewFresh, "", "claude-profile")
			f.checkLogin(*loginArgv, *loginEnv)
			if len(f.execs) != 1 || envOf(f.execs[0].env)["CLAUDE_CONFIG_DIR"] != filepath.Join(f.home, ".claude-fresh") {
				t.Fatalf("execs = %+v; stderr %s", f.execs, f.errb)
			}
			if got := f.lastChoice(); got != "profile:fresh" {
				t.Errorf("last choice = %q", got)
			}
		})
	}
}

// claude-profile new from inside a config's session is a fresh login, not a
// continuation of the session.
func TestNewInsideConfigSession(t *testing.T) {
	f := bareFixture(t)
	f.parentSession()
	loginArgv, loginEnv := f.fakeLogin()
	if code := f.run("claude-profile", "new", "--account", "w@example.com", "fresh"); code != exitOK {
		t.Fatalf("exit %d; stderr %s", code, f.errb)
	}
	f.checkLogin(*loginArgv, *loginEnv)
}

// parentSession launches claude-ac and makes its environment the fixture's,
// as inside that session.
func (f *fixture) parentSession() map[string]string {
	f.t.Helper()
	f.execs = nil
	f.run("claude-ac")
	if len(f.execs) != 1 {
		f.t.Fatalf("parent: stderr %s", f.errb)
	}
	penv := envOf(f.execs[0].env)
	if penv["AC_FLAG"] != "1" || penv["PATH"] != filepath.Join(f.root, "wrap")+":"+f.bin {
		f.t.Fatalf("parent env: AC_FLAG %q, PATH %q", penv["AC_FLAG"], penv["PATH"])
	}
	f.d.Env = maps.Clone(penv)
	f.execs = nil
	return penv
}

// A launch that takes the inherited CLAUDE_PROFILE (a plain claude from a
// hook, or run with nothing chosen) inherits the session's environment
// unchanged, the records included.
func TestInheritedProfileKeepsParentConfig(t *testing.T) {
	for name, argv := range map[string][]string{
		"claude -p": {"claude", "-p", "hi"},
		"run":       {"claude-profile", "run"},
		"run -- -p": {"claude-profile", "run", "--", "-p", "hi"},
	} {
		t.Run(name, func(t *testing.T) {
			f := bareFixture(t)
			penv := f.parentSession()
			f.run(argv[0], argv[1:]...)
			if len(f.execs) != 1 {
				t.Fatalf("%d execs; stderr %s", len(f.execs), f.errb)
			}
			env := envOf(f.execs[0].env)
			for _, k := range []string{"AC_FLAG", "PATH", "CLAUDE_PROFILE_CONFIG", "CLAUDE_PROFILE_SET"} {
				if env[k] != penv[k] {
					t.Errorf("%s = %q, want the parent's %q", k, env[k], penv[k])
				}
			}
			if slices.Contains(f.execs[0].argv, "--name") {
				t.Errorf("argv %q names a session", f.execs[0].argv)
			}
		})
	}
}

// A launch that chooses its own profile or config does not inherit what the
// parent's config set, and finds claude on the PATH the parent started from.
func TestChosenLaunchStripsParentConfig(t *testing.T) {
	cases := map[string]struct {
		keys   string // typed in the picker; "" for a launch that shows none
		argv   []string
		config string // CLAUDE_PROFILE_CONFIG wanted, "" for unset
	}{
		"bare picker, profile":     {keysWork, []string{"claude-profile"}, ""},
		"bare picker, same config": {keysClaudeAC, []string{"claude-profile"}, "claude-ac"},
		"run --profile":            {"", []string{"claude-profile", "run", "--profile", "work"}, ""},
		"run --config":             {"", []string{"claude-profile", "run", "--config", "claude-w"}, "claude-w"},
		"launcher named claude-ac": {"", []string{"claude-ac", "child"}, "claude-ac"},
		"resume lookup":            {"", []string{"claude", "--resume", sid}, ""},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			f := bareFixture(t)
			f.write(filepath.Join(f.home, ".claude-work", "projects", "-src", sid+".jsonl"), "{}\n", 0o644)
			f.parentSession()
			if tc.keys != "" {
				f.pickerRun(tc.keys, "", tc.argv[0], tc.argv[1:]...)
			} else {
				f.run(tc.argv[0], tc.argv[1:]...)
			}
			if len(f.execs) != 1 {
				t.Fatalf("%d execs; stderr %s", len(f.execs), f.errb)
			}
			env := envOf(f.execs[0].env)
			// Only claude-ac's own launches set AC_FLAG, PATH's wrapper
			// directory and a record; claude-w sets nothing to record.
			wrap := filepath.Join(f.root, "wrap")
			wantPath, wantFlag, wantSet := f.bin, "", ""
			if tc.config == "claude-ac" {
				wantPath, wantFlag = wrap+":"+f.bin, "1"
				b, _ := json.Marshal(map[string]any{"env": map[string]string{"AC_FLAG": "1"}, "path": wrap})
				wantSet = string(b)
			}
			for k, want := range map[string]string{"AC_FLAG": wantFlag, "PATH": wantPath,
				"CLAUDE_PROFILE_CONFIG": tc.config, "CLAUDE_PROFILE_SET": wantSet} {
				if got, ok := env[k]; got != want || (want == "" && ok) {
					t.Errorf("%s = %q (set %v), want %q", k, got, ok, want)
				}
			}
			if !slices.Contains(f.execs[0].argv, filepath.Join(f.bin, "claude")) {
				t.Errorf("argv %q does not run %s", f.execs[0].argv, filepath.Join(f.bin, "claude"))
			}
		})
	}
}

package chromecli

import (
	"flag"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/mithro/go-claude-profile/internal/chrome/launcher"
	"github.com/mithro/go-claude-profile/internal/chrome/state"
	"github.com/mithro/go-claude-profile/internal/chrome/sys/systest"
	"github.com/mithro/go-claude-profile/internal/config"
)

func (f *fixture) launchDeps(stdin string) {
	f.d.Env[state.RuntimeEnv] = filepath.Join(f.home, "run")
	f.d.Launch = &LaunchDeps{Stdin: strings.NewReader(stdin), UID: 1000, Self: "/usr/bin/claude-chrome", DisplayBase: 70}
}

func TestHelpHidesInternalCommands(t *testing.T) {
	f := newFixture(t)
	Run([]string{"help"}, f.d)
	out := f.out.String()
	for _, c := range []string{"start", "status", "check", "stop", "close-chrome", "adopt", "guard", "stop-display",
		"screenshot", "click", "type", "key", "release", "windows", "doctor"} {
		if !strings.Contains(out, "  "+c+" ") {
			t.Errorf("%s missing from help:\n%s", c, out)
		}
	}
	for _, c := range []string{"scope-exec", "clipbridge"} {
		if strings.Contains(out, c) {
			t.Errorf("%s in help", c)
		}
	}
}

func TestGuardCommand(t *testing.T) {
	f := newFixture(t)
	f.launchDeps(`{"hook_event_name": "PreToolUse", "session_id": "s-1", "tool_name": "mcp__claude-in-chrome__navigate"}`)
	f.d.Env["CLAUDE_CHROMES"] = "work"
	if code := Run([]string{"guard"}, f.d); code != 0 {
		t.Fatalf("%d %s", code, f.errb.String())
	}
	if !strings.Contains(f.out.String(), `"permissionDecision":"deny"`) || !strings.Contains(f.out.String(), "claude-chrome start") {
		t.Errorf("%s", f.out.String())
	}
}

func TestGuardCommandFailsClosed(t *testing.T) {
	f := newFixture(t)
	f.launchDeps("not json")
	if code := Run([]string{"guard"}, f.d); code != 1 || !strings.Contains(f.errb.String(), "refused") || f.out.Len() != 0 {
		t.Errorf("%d %q %q", code, f.out.String(), f.errb.String())
	}
}

// Usage errors exit 64 (EX_USAGE), whether the flag parser, the argument
// count or the command itself finds them; 2 is kept for NEEDS USER.
func TestLauncherUsage(t *testing.T) {
	for _, args := range [][]string{{"stop"}, {"close-chrome", "x"}, {"adopt", "d"}, {"status", "a", "b"}, {"start", "--nope"},
		{"start", "--fresh", "--profile", "Default"},
		{"start", "chat", "--purpose", "chat"}, {"start", "--hosts", "a.example.com"}, {"start", "--home", "https://a.example.com/"},
		{"start", "--purpose", ""}, {"start", "--purpose", "chat", "--hosts", " "}, {"start", "--purpose", "chat", "--home", ""}, {"close-chrome", "x", "notapid"}, {"x", "a"}, {"x", "a", "--"},
		{"screenshot", "a"}, {"click", "a", "x", "1"}, {"click", "a", "1"}, {"type", "a"}, {"key", "a"}, {"release"}, {"release", "a", "b"}, {"windows"},
		{"doctor", "x"}} {
		f := newFixture(t)
		f.launchDeps("")
		if code := Run(args, f.d); code != 64 || f.errb.Len() == 0 {
			t.Errorf("%v: %d %q", args, code, f.errb.String())
		}
	}
	for _, args := range [][]string{{"clipbridge"}, {"scope-exec"}} {
		f := newFixture(t)
		f.launchDeps("")
		if code := Run(args, f.d); code != 64 {
			t.Errorf("%v: %d", args, code)
		}
	}
}

func TestLauncherRefusalExitsOne(t *testing.T) {
	f := newFixture(t)
	f.launchDeps("")
	if code := Run([]string{"stop", "nope"}, f.d); code != 1 || !strings.Contains(f.errb.String(), `no Chrome named "nope"`) {
		t.Errorf("%d %s", code, f.errb.String())
	}
}

func TestCustomizeAndStatus(t *testing.T) {
	f := newFixture(t)
	f.launchDeps("")
	f.write(filepath.Join(f.home, ".config", "claude-profile", "config.local.json"),
		`{"chromes": {"work": {"account": "a@example.com"}}}`)
	called := false
	f.d.Launch.Customize = func(l *launcher.Launcher) { called = true }
	if code := Run([]string{"status"}, f.d); code != 0 || !called {
		t.Fatalf("%d %s", code, f.errb.String())
	}
	if !strings.Contains(f.out.String(), "work stopped deviceId=- (not made yet)") {
		t.Errorf("%s", f.out.String())
	}
}

// claude-chrome reads the config.json claude-profile writes: the note
// at its top is accepted, and a _comment anywhere else is still an unknown
// key.
func TestConfigWithTheManagedComment(t *testing.T) {
	f := newFixture(t)
	f.launchDeps("")
	path := filepath.Join(f.home, ".config", "claude-profile", "config.local.json")
	f.write(path, `{"_comment": `+strconv.Quote(config.ManagedComment)+`, "chromes": {"work": {"account": "a@example.com"}}}`)
	if code := Run([]string{"status"}, f.d); code != 0 || !strings.Contains(f.out.String(), "work stopped deviceId=- (not made yet)") {
		t.Errorf("%d %s %s", code, f.out.String(), f.errb.String())
	}
	f.out.Reset()
	f.write(path, `{"chromes": {"work": {"account": "a@example.com", "_comment": "x"}}}`)
	if code := Run([]string{"status"}, f.d); code == 0 || !strings.Contains(f.errb.String(), `unknown field "_comment"`) {
		t.Errorf("%d %s %s", code, f.out.String(), f.errb.String())
	}
}

// claude-chrome reads config.json through the same loader: an account with
// the reserved colour stops it too, naming the account.
func TestReservedColourInConfig(t *testing.T) {
	f := newFixture(t)
	f.launchDeps("")
	f.write(filepath.Join(f.home, ".config", "claude-profile", "config.local.json"),
		`{"accounts": [{"email": "grey@example.com", "color": {"light": "#585858", "dark": "#767676", "xterm": 243}}],
		"chromes": {"work": {"account": "grey@example.com"}}}`)
	// A config error is a plain failure here, as every other one is: 2
	// would say NEEDS USER and 64 a mistake on the command line.
	code := Run([]string{"status"}, f.d)
	if code != exitFail {
		t.Fatalf("status exited %d, want %d: %s", code, exitFail, f.out.String())
	}
	for _, want := range []string{"accounts[0].color (grey@example.com)", "xterm: 243 is reserved for accounts without a configured colour"} {
		if !strings.Contains(f.errb.String(), want) {
			t.Errorf("exit %d, stderr = %q, want it to contain %q", code, f.errb.String(), want)
		}
	}
}

func TestInterspersed(t *testing.T) {
	fs := flag.NewFlagSet("x", flag.ContinueOnError)
	fresh := fs.Bool("fresh", false, "")
	pos, _, ok := interspersed(fs, []string{"work", "--fresh", "--", "--not-a-flag"})
	if !ok || !*fresh || !slices.Equal(pos, []string{"work", "--not-a-flag"}) {
		t.Errorf("%v %v %v", pos, *fresh, ok)
	}
}

// The logout guard runs close-chrome --dir, which must work even when
// config.json is gone or broken by then.
func TestCloseChromeDirWithoutConfig(t *testing.T) {
	f := newFixture(t)
	f.launchDeps("")
	f.write(filepath.Join(f.home, ".config", "claude-profile", "config.local.json"), "{broken")
	if code := Run([]string{"close-chrome", "work", "123"}, f.d); code != 1 {
		t.Errorf("without --dir: %d", code)
	}
	f.errb.Reset()
	dir := filepath.Join(f.home, ".config", "chrome-nested-work")
	if code := Run([]string{"close-chrome", "--dir", dir, "work", "123"}, f.d); code != 0 {
		t.Errorf("with --dir: %d %s", code, f.errb.String())
	}
}

// The launcher's InUse judge: a running browser or a live (or unjudgeable)
// SingletonLock holds a directory; a stale lock does not.
func TestInUseJudge(t *testing.T) {
	root := t.TempDir()
	proc := filepath.Join(root, "proc")
	udd := filepath.Join(root, "udd")
	if err := os.MkdirAll(proc, 0o700); err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(udd, 0o700)
	judge := inUse(proc, "thishost", 1000, filepath.Join(root, "home"), filepath.Join(root, "home", ".config"))
	if why := judge(udd); why != "" {
		t.Errorf("no lock: %q", why)
	}
	lock := filepath.Join(udd, "SingletonLock")
	os.Symlink("thishost-999999", lock)
	if why := judge(udd); why != "" {
		t.Errorf("stale lock: %q", why)
	}
	os.Remove(lock)
	os.Symlink("otherhost-5", lock)
	if why := judge(udd); !strings.Contains(why, "other_host") {
		t.Errorf("another host's lock: %q", why)
	}
}

// sqlite3 reads no ~/.sqliterc: -init /dev/null.
func TestSQLiteIgnoresRC(t *testing.T) {
	e := systest.New(t)
	if _, err := sqlite(e, nil)("/p/Web Data", "select 1;"); err != nil {
		t.Fatal(err)
	}
	if len(e.Ran) != 1 || !slices.Equal(e.Ran[0].Argv, []string{"/usr/bin/sqlite3", "-init", "/dev/null", "-bail", "/p/Web Data"}) {
		t.Errorf("%v", e.Ran)
	}
}

// clipbridge takes each display's Xauthority; it ends at once when the
// nested display does not exist.
func TestClipbridgeFlags(t *testing.T) {
	f := newFixture(t)
	f.launchDeps("")
	if code := Run([]string{"clipbridge", "--host-xauthority", "/h/auth", "--nested-xauthority", "/n/auth", ":0", ":9999"}, f.d); code != 0 {
		t.Errorf("%d %s", code, f.errb.String())
	}
	if code := Run([]string{"clipbridge", "--nested-xauthority", "/n/auth", ":0"}, f.d); code != 64 {
		t.Errorf("%d", code)
	}
}

// doctor reports a config.json that does not load, and goes on with the
// rest of the checklist.
func TestDoctorCommand(t *testing.T) {
	f := newFixture(t)
	f.launchDeps("")
	f.d.Env["DBUS_SESSION_BUS_ADDRESS"] = "unix:path=/fake/bus"
	f.write(filepath.Join(f.home, ".config", "claude-profile", "config.local.json"), `{"display": {"mode": "vnc"}, "nope": 1}`)
	e := systest.New(t)
	e.Missing = []string{"Xtigervnc"}
	f.d.Launch.Customize = func(l *launcher.Launcher) { l.Exec, l.Disp.Exec = e, e }
	code := Run([]string{"doctor"}, f.d)
	out := f.out.String()
	if code != 1 || !strings.Contains(out, "config    MISSING") || !strings.Contains(out, "nope") ||
		!strings.Contains(out, "claude-chrome doctor on testhost") || !strings.Contains(out, "xdg-dbus-proxy ok") {
		t.Errorf("%d\n%s\n%s", code, out, f.errb.String())
	}
	for _, c := range e.Commands() {
		if strings.HasPrefix(c, "claude") || strings.Contains(c, "apt") {
			t.Errorf("ran %s", c)
		}
	}
}

// The browser MCP server is started from the claude FindClaude finds,
// here ~/.local/bin/claude with nothing on PATH (as over a
// non-interactive ssh). The stand-in records how it was run and exits.
func TestMCPRunsTheClaudeFound(t *testing.T) {
	f := newFixture(t)
	f.launchDeps("")
	bin := filepath.Join(f.home, ".local", "bin")
	f.mkdir(bin)
	f.mkdir(filepath.Join(f.home, "empty"))
	f.d.Env["PATH"] = filepath.Join(f.home, "empty")
	// The process's own PATH too: a claude not found must fail to start,
	// never reach a real one.
	t.Setenv("PATH", f.d.Env["PATH"])
	ran := filepath.Join(f.home, "ran")
	script := "#!/bin/sh\necho \"$0 $*\" > '" + ran + "'\n"
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	l, err := newLauncher(f.d, &config.File{})
	if err != nil {
		t.Fatal(err)
	}
	if c, err := l.MCP(); err == nil {
		c.Close()
	}
	got, err := os.ReadFile(ran)
	if want := filepath.Join(bin, "claude") + " --claude-in-chrome-mcp\n"; err != nil || string(got) != want {
		t.Fatalf("ran %q (%v), want %q", got, err, want)
	}
}

// CLAUDE_CHROME_RUNTIME_DIR is there to keep a caller away from the real
// sessions' records. A value that is not an absolute path is the caller's
// mistake and is refused: ignoring it would put the caller on the records
// in the real XDG_RUNTIME_DIR, which is what it asked not to touch.
func TestRelativeRuntimeOverrideIsRefused(t *testing.T) {
	for _, rel := range []string{"rel", "./rel", "../rel"} {
		for _, args := range [][]string{{"status"}, {"start", "work"}, {"stop", "work"}, {"stop-display"}, {"windows", "work"},
			{"release", "work"}, {"close-chrome", "work", "123"}, {"close-chrome", "--dir", "/d/chrome-nested-work", "work", "123"},
			{"doctor"}} {
			for _, cfg := range []string{`{"chromes": {"work": {"account": "a@example.com"}}}`, "{broken"} {
				f := newFixture(t)
				f.launchDeps("")
				real := filepath.Join(f.home, "real")
				f.d.Env[state.RuntimeEnv], f.d.Env["XDG_RUNTIME_DIR"] = rel, real
				f.write(filepath.Join(f.home, ".config", "claude-profile", "config.local.json"), cfg)
				f.d.Launch.Customize = func(l *launcher.Launcher) { t.Errorf("%v: a launcher was built", args) }
				code := Run(args, f.d)
				msg := f.errb.String()
				if code != 64 || !strings.Contains(msg, state.RuntimeEnv) || !strings.Contains(msg, strconv.Quote(rel)) ||
					!strings.Contains(msg, "absolute path") || f.out.Len() != 0 {
					t.Errorf("%s=%s, config %s, %v: %d %q %q", state.RuntimeEnv, rel, cfg, args, code, f.out.String(), msg)
				}
				if strings.Count(msg, state.RuntimeEnv) != 1 {
					t.Errorf("%v: said more than once:\n%s", args, msg)
				}
				if _, err := os.Lstat(real); !os.IsNotExist(err) {
					t.Errorf("%v: the real runtime directory was used (%v)", args, err)
				}
			}
		}
	}
}

// The hook fails closed on it: status 1, the reason on stderr and no
// decision on stdout, so Claude Code blocks the call (onFailure: block).
// It must not judge the call by the grants in the real XDG_RUNTIME_DIR.
func TestGuardRefusesARelativeRuntimeOverride(t *testing.T) {
	for _, event := range []string{
		`{"hook_event_name": "PreToolUse", "session_id": "s-1", "tool_name": "mcp__claude-in-chrome__navigate"}`,
		`{"hook_event_name": "PreToolUse", "session_id": "s-1", "tool_name": "Bash", "tool_input": {"command": "true"}}`,
		`{"hook_event_name": "SessionStart", "session_id": "s-1"}`,
	} {
		f := newFixture(t)
		f.launchDeps(event)
		real := filepath.Join(f.home, "real")
		f.d.Env[state.RuntimeEnv], f.d.Env["XDG_RUNTIME_DIR"] = "rel", real
		code := Run([]string{"guard"}, f.d)
		msg := f.errb.String()
		if code != 1 || f.out.Len() != 0 || !strings.Contains(msg, "refused") || !strings.Contains(msg, state.RuntimeEnv) ||
			!strings.Contains(msg, `"rel"`) || !strings.Contains(msg, "absolute path") {
			t.Errorf("%s: %d %q %q", event, code, f.out.String(), msg)
		}
		if _, err := os.Lstat(real); !os.IsNotExist(err) {
			t.Errorf("%s: the real runtime directory was used (%v)", event, err)
		}
	}
}

// An absolute override is used, and an empty one is no override: the
// records are in XDG_RUNTIME_DIR, as when it is unset.
func TestAbsoluteAndEmptyRuntimeOverride(t *testing.T) {
	for _, tc := range []struct{ name, override, records string }{
		{"absolute", "over", "over"},
		{"empty", "", "real"},
	} {
		f := newFixture(t)
		f.launchDeps(`{"hook_event_name": "PreToolUse", "session_id": "s-1", "tool_name": "mcp__claude-in-chrome__navigate"}`)
		f.d.Env["CLAUDE_CHROMES"] = "work"
		f.d.Env["XDG_RUNTIME_DIR"] = filepath.Join(f.home, "real")
		f.d.Env[state.RuntimeEnv] = ""
		if tc.override != "" {
			f.d.Env[state.RuntimeEnv] = filepath.Join(f.home, tc.override)
		}
		l, err := NewLauncher(f.d)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if want := filepath.Join(f.home, tc.records); l.Paths.Runtime != want || l.Disp.Paths.Runtime != want {
			t.Errorf("%s: records in %s and %s, want %s", tc.name, l.Paths.Runtime, l.Disp.Paths.Runtime, want)
		}
		if code := Run([]string{"status"}, f.d); code != 0 || f.errb.Len() != 0 {
			t.Errorf("%s: status: %d %s", tc.name, code, f.errb.String())
		}
		if code := Run([]string{"guard"}, f.d); code != 0 || !strings.Contains(f.out.String(), `"permissionDecision":"deny"`) {
			t.Errorf("%s: guard: %d %q %q", tc.name, code, f.out.String(), f.errb.String())
		}
	}
}

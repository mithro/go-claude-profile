package cli

import (
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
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

// Bare claude-profile opens the menu, even with CLAUDE_PROFILE inherited (as
// inside a session), and launches the choice as run --profile would.
func TestNoArgumentsOpensMenu(t *testing.T) {
	f := newFixture(t)
	f.profile("default", "me@example.com")
	work := f.profile("work", "w@example.com")
	f.d.Env["CLAUDE_PROFILE"] = "default"
	// 1 default, 2 new for me@, 3 work, 4 new for w@, 5 new.
	f.tty = "3\n"
	if got := f.run("claude-profile"); got != exitFail {
		t.Fatalf("exit %d, want the recorded exec's %d; stderr %s", got, exitFail, f.errb)
	}
	if !strings.Contains(f.errb.String(), "Choose 1-") {
		t.Errorf("no menu on stderr: %q", f.errb.String())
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

func TestNoArgumentsWithoutTerminal(t *testing.T) {
	f := newFixture(t)
	f.profile("default", "me@example.com")
	f.profile("work", "w@example.com")
	f.d.Env["CLAUDE_PROFILE"] = "work"
	if got := f.run("claude-profile"); got != exitUsage {
		t.Fatalf("exit %d, want %d; stderr %s", got, exitUsage, f.errb)
	}
	if !strings.Contains(f.errb.String(), "profiles: default, work") || !strings.Contains(f.errb.String(), "claude-profile help") ||
		strings.Contains(f.errb.String(), "no profile selected") {
		t.Errorf("stderr = %q", f.errb.String())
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
	f.tty = "1\n"
	f.run("claude-profile", "run")
	if len(f.execs) != 1 || envOf(f.execs[0].env)["CLAUDE_CONFIG_DIR"] != work {
		t.Fatalf("execs = %+v; stderr %s", f.execs, f.errb)
	}
	if strings.Contains(f.errb.String(), "Choose 1-") {
		t.Errorf("run showed the menu: %q", f.errb.String())
	}
}

func TestHelpSaysNoCommandOpensMenu(t *testing.T) {
	f := newFixture(t)
	if got := f.run("claude-profile", "help"); got != exitOK {
		t.Fatalf("exit %d", got)
	}
	if want := "With no command, it shows the profile menu"; !strings.Contains(f.out.String(), want) {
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

// bareMenuFixture: me@ has default; w@ has work and its configs.
// Menu: 1 default, 2 new for me@, 3 work, 4 claude-ac (name_arg),
// 5 claude-bl (require_env), 6 claude-w, 7 new for w@, 8 new.
func bareMenuFixture(t *testing.T) *fixture {
	t.Helper()
	f := newFixture(t)
	f.profile("default", "me@example.com")
	f.profile("work", "w@example.com")
	f.config(`{"configs": {
		"claude-ac": {"profile": "work", "name_arg": {"env": "AC_SESSION", "prefix": "ac-"}},
		"claude-bl": {"profile": "work", "require_env": ["BL_SESSION"]},
		"claude-w": {"profile": "work", "args": ["--model", "opus"]}}}`)
	f.d.Env["CLAUDE_PROFILE"] = "default"
	return f
}

func (f *fixture) lastChoice() string {
	return menu.LoadLast(menu.StatePath(f.d.Env, f.home))
}

// bareMatches runs bare claude-profile with tty and checks it execs what
// run with runArgs execs.
func (f *fixture) bareMatches(tty string, runArgs ...string) {
	f.t.Helper()
	f.tty = tty
	f.execs = nil
	f.run("claude-profile")
	if len(f.execs) != 1 {
		f.t.Fatalf("bare with %q: %d execs; stderr %s", tty, len(f.execs), f.errb)
	}
	f.tty = ""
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
	f := bareMenuFixture(t)
	f.bareMatches("6\n", "--config", "claude-w")
	if got := f.lastChoice(); got != "config:claude-w" {
		t.Errorf("last choice = %q", got)
	}
}

// A name_arg config chosen from the menu asks for its NAME.
func TestNoArgumentsNameArgConfigAsksName(t *testing.T) {
	f := bareMenuFixture(t)
	f.bareMatches("4\nissues\n", "--config", "claude-ac", "issues")
	if env := envOf(f.execs[0].env); env["AC_SESSION"] != "ac-issues" {
		t.Errorf("AC_SESSION = %q", env["AC_SESSION"])
	}
	f.tty = "4\nissues\n"
	f.run("claude-profile")
	if want := "NAME for claude-ac (AC_SESSION=ac-NAME): "; !strings.Contains(f.errb.String(), want) {
		t.Errorf("stderr = %q, want the prompt %q", f.errb.String(), want)
	}
}

// Inside a claude-ac session, choosing claude-ac again asks for a new NAME
// instead of reusing the parent's.
func TestNoArgumentsInsideNameArgSession(t *testing.T) {
	f := bareMenuFixture(t)
	f.tty = "4\nparent\n"
	f.run("claude-profile")
	if len(f.execs) != 1 {
		t.Fatalf("parent: stderr %s", f.errb)
	}
	f.d.Env = envOf(f.execs[0].env)
	f.execs = nil
	f.tty = "4\nchild\n"
	f.run("claude-profile")
	if len(f.execs) != 1 {
		t.Fatalf("child: stderr %s", f.errb)
	}
	if env := envOf(f.execs[0].env); env["AC_SESSION"] != "ac-child" || !slices.Contains(f.execs[0].argv, "ac-child") {
		t.Errorf("child AC_SESSION = %q, argv %q", env["AC_SESSION"], f.execs[0].argv)
	}
}

// A choice that cannot launch is not remembered, from the menu of bare
// claude-profile or of run.
func TestFailedChoiceNotRemembered(t *testing.T) {
	for name, tc := range map[string]struct {
		args []string
		tty  string
	}{
		"bare, require_env unset": {nil, "5\n"},
		"run, require_env unset":  {[]string{"run"}, "5\n"},
		"bare, empty NAME":        {nil, "4\n\n"},
	} {
		t.Run(name, func(t *testing.T) {
			f := bareMenuFixture(t)
			delete(f.d.Env, "CLAUDE_PROFILE")
			f.tty = "6\n"
			f.run("claude-profile")
			if got := f.lastChoice(); got != "config:claude-w" {
				t.Fatalf("setup: last choice = %q; stderr %s", got, f.errb)
			}
			f.execs = nil
			f.tty = tc.tty
			if got := f.run("claude-profile", tc.args...); got == exitOK || len(f.execs) != 0 {
				t.Errorf("exit %d, execs %v", got, f.execs)
			}
			if got := f.lastChoice(); got != "config:claude-w" {
				t.Errorf("last choice = %q after a failed launch; stderr %s", got, f.errb)
			}
		})
	}
}

func TestNoArgumentsMenuQuit(t *testing.T) {
	for name, tty := range map[string]string{"q": "q\n", "EOF": "", "EOF after junk": "junk"} {
		t.Run(name, func(t *testing.T) {
			f := bareMenuFixture(t)
			f.d.OpenTTY = func() (io.ReadCloser, error) { return io.NopCloser(strings.NewReader(tty)), nil }
			if got := f.run("claude-profile"); got == exitOK {
				t.Errorf("exit %d", got)
			}
			if len(f.execs) != 0 || len(f.runs) != 0 {
				t.Errorf("launched: execs %v, runs %v", f.execs, f.runs)
			}
		})
	}
}

func TestNoArgumentsNewProfile(t *testing.T) {
	f := bareMenuFixture(t)
	f.d.Run = func(argv, env []string, stdin io.Reader, stdout, stderr io.Writer) error {
		f.runs = append(f.runs, argv)
		if len(argv) < 3 || argv[1] != "auth" || argv[2] != "login" {
			return nil // systemctl daemon-reload after the new profile's slice
		}
		dir := envOf(env)["CLAUDE_CONFIG_DIR"]
		return os.WriteFile(filepath.Join(dir, ".claude.json"), []byte(`{"oauthAccount": {"emailAddress": "w@example.com"}}`), 0o600)
	}
	f.tty = "7\nfresh\n"
	f.run("claude-profile")
	if len(f.runs) == 0 || !slices.Equal(f.runs[0][1:], []string{"auth", "login", "--claudeai", "--email", "w@example.com"}) {
		t.Fatalf("login runs = %q; stderr %s", f.runs, f.errb)
	}
	if len(f.execs) != 1 || envOf(f.execs[0].env)["CLAUDE_CONFIG_DIR"] != filepath.Join(f.home, ".claude-fresh") {
		t.Fatalf("execs = %+v; stderr %s", f.execs, f.errb)
	}
	if got := f.lastChoice(); got != "profile:fresh" {
		t.Errorf("last choice = %q", got)
	}
}

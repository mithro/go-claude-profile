package cli

import (
	"slices"
	"strings"
	"testing"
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
	if !strings.Contains(f.errb.String(), "profiles: default, work") {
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

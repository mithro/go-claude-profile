package cli

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// mustName is the whole error of a launch that has to choose a profile
// where the picker cannot open, for the reason why. bare is claude-profile
// with no command, which an inherited CLAUDE_PROFILE does not choose for.
func mustName(why, profiles string, bare bool) string {
	how := "set CLAUDE_PROFILE=NAME"
	if bare {
		how = "CLAUDE_PROFILE=NAME claude-profile run"
	}
	return "a profile must be named: the profile picker cannot open (" + why + "). Use claude-profile run --profile NAME, or " +
		how + " (profiles: " + profiles + ")\n"
}

// mustNameResuming is the same error of a launch that resumes session id:
// an inherited CLAUDE_PROFILE is not read there, so only the form that
// works is given, with the session in its place.
func mustNameResuming(why, profiles, id string) string {
	return "a profile must be named: the profile picker cannot open (" + why + "). Use claude-profile run --profile NAME -- --resume " +
		id + " (profiles: " + profiles + ")\n"
}

// Nothing names a profile, and the picker cannot be shown: nothing is
// asked and nothing is started. It is a usage error that says how to name
// one, whatever the reason the picker cannot open.
func TestAProfileThatMustBeChosenWithoutThePickerIsAUsageError(t *testing.T) {
	launches := map[string][]string{
		"bare":       {"claude-profile"},
		"run":        {"claude-profile", "run"},
		"run -- -p":  {"claude-profile", "run", "--", "-p", "hi"},
		"a launcher": {"claude-launch"},
		"claude -p":  {"claude", "-p", "hi"},
	}
	// Each reason is the only thing in the way: everything else the picker
	// needs is there. Where the machine has no pseudo-terminal to give,
	// the cases are run all the same (none of them gets as far as using
	// one), with no terminal to open.
	reasons := map[string]struct {
		why   string
		setup func(f *fixture, p *terminal)
	}{
		"stdin is not a terminal": {"stdin is not a terminal", func(f *fixture, p *terminal) {
			f.d.StdinTTY = func() bool { return false }
		}},
		"no terminal": {"there is no terminal", func(f *fixture, p *terminal) {
			f.d.OpenTTY = func() (io.ReadCloser, error) { return nil, errors.New("no such device or address") }
		}},
		"the terminal is a file": {"there is no terminal", func(f *fixture, p *terminal) {
			f.d.OpenTTY = func() (io.ReadCloser, error) { return os.Open(os.DevNull) }
		}},
		"the terminal is not a file": {"there is no terminal", func(f *fixture, p *terminal) {
			f.d.OpenTTY = func() (io.ReadCloser, error) { return io.NopCloser(strings.NewReader("2\n")), nil }
		}},
		"TERM not set": {"TERM is not set", func(f *fixture, p *terminal) { delete(f.d.Env, "TERM") }},
		"TERM dumb":    {"TERM is dumb", func(f *fixture, p *terminal) { f.d.Env["TERM"] = "dumb" }},
		// The variable that used to ask for the numbered menu asks for
		// nothing: here stdin is what is in the way.
		"CLAUDE_PROFILE_MENU=plain": {"stdin is not a terminal", func(f *fixture, p *terminal) {
			f.d.Env["CLAUDE_PROFILE_MENU"] = "plain"
			f.d.StdinTTY = func() bool { return false }
		}},
	}
	for lname, argv := range launches {
		for rname, r := range reasons {
			t.Run(lname+", "+rname, func(t *testing.T) {
				f := newFixture(t)
				f.profile("default", "me@example.com")
				f.profile("home", "me@example.com")
				f.profile("work", "w@example.com")
				f.d.Env["TERM"] = "xterm-256color"
				f.d.StdinTTY = func() bool { return true }
				p, err := tryTerminal(t)
				if err != nil {
					t.Logf("without a pseudo-terminal: %v", err)
					f.d.OpenTTY = func() (io.ReadCloser, error) { return nil, err }
				} else {
					f.d.OpenTTY = p.open
				}
				// What used to answer the numbered menu.
				f.d.Stdin = strings.NewReader("2\n")
				r.setup(f, p)
				code := f.run(argv[0], argv[1:]...)
				if code != exitUsage {
					t.Errorf("exit %d, want %d", code, exitUsage)
				}
				// The reserved default is not one of the profiles to name.
				if want := "claude-profile: " + mustName(r.why, "home, work", lname == "bare"); f.errb.String() != want {
					t.Errorf("stderr:\n got %q\nwant %q", f.errb.String(), want)
				}
				if len(f.execs) != 0 || len(f.runs) != 0 {
					t.Errorf("something was started: execs %+v, runs %q", f.execs, f.runs)
				}
				if p != nil {
					if got := p.screen(); got != "" {
						t.Errorf("the terminal was written to: %q", got)
					}
				}
				if _, err := os.Stat(filepath.Join(f.home, ".local", "state", "claude-profile", "last.json")); err == nil {
					t.Error("a choice was remembered")
				}
			})
		}
	}
}

// A launch that names its profile needs no terminal of any kind.
func TestANamedProfileNeedsNoTerminal(t *testing.T) {
	for name, argv := range map[string][]string{
		"run --profile":  {"claude-profile", "run", "--profile", "work"},
		"run --config":   {"claude-profile", "run", "--config", "claude-w"},
		"a launcher":     {"claude-w"},
		"CLAUDE_PROFILE": {"claude", "-p", "hi"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			work := f.profile("work", "w@example.com")
			f.config(`{"configs": {"claude-w": {"profile": "work"}}}`)
			if name == "CLAUDE_PROFILE" {
				f.d.Env["CLAUDE_PROFILE"] = "work"
			}
			opened := 0
			f.d.OpenTTY = func() (io.ReadCloser, error) { opened++; return nil, errors.New("no terminal") }
			f.run(argv[0], argv[1:]...)
			if len(f.execs) != 1 || envOf(f.execs[0].env)["CLAUDE_CONFIG_DIR"] != work {
				t.Fatalf("execs %+v; stderr %s", f.execs, f.errb)
			}
			if opened != 0 {
				t.Errorf("the terminal was opened %d times", opened)
			}
		})
	}
}

// What the launch found on the way is said first: a session no profile
// has, one that several have.
func TestAResumeThatFindsNoOneProfileSaysSoWithoutThePicker(t *testing.T) {
	f := newFixture(t)
	home := f.profile("home", "me@example.com")
	work := f.profile("work", "w@example.com")
	for _, dir := range []string{home, work} {
		f.write(filepath.Join(dir, "projects", "-src", sid+".jsonl"), "{}\n", 0o600)
	}
	// An inherited CLAUDE_PROFILE is not read on a resume, so the error
	// does not say to set it, whether or not it is set.
	for _, inherited := range []string{"", "work"} {
		f.d.Env["CLAUDE_PROFILE"] = inherited
		for id, note := range map[string]string{
			sid2: `No profile has a session "` + sid2 + `".`,
			sid:  `Session "` + sid + `" exists in several profiles: home, work.`,
		} {
			for _, argv := range [][]string{{"claude", "--resume", id}, {"claude", "-r", id, "-p", "hi"}, {"claude-profile", "run", "--", "--resume=" + id}} {
				code := f.run(argv[0], argv[1:]...)
				if want := "claude-profile: " + note + " " + mustNameResuming("stdin is not a terminal", "home, work", id); code != exitUsage || f.errb.String() != want {
					t.Errorf("CLAUDE_PROFILE=%q %q: exit %d, stderr:\n got %q\nwant %q", inherited, argv, code, f.errb.String(), want)
				}
				if len(f.execs) != 0 {
					t.Errorf("%q: started %+v", argv, f.execs)
				}
			}
		}
	}
	// The form the error gives does launch.
	f.run("claude-profile", "run", "--profile", "work", "--", "--resume", sid)
	if len(f.execs) != 1 || envOf(f.execs[0].env)["CLAUDE_CONFIG_DIR"] != work {
		t.Errorf("run --profile work -- --resume: execs %+v; stderr %s", f.execs, f.errb)
	}
}

// A session named by something other than an ID is quoted in the command
// the error gives, and nothing in it reaches the terminal as an escape.
func TestTheResumeCommandInTheErrorQuotesAnOddSessionName(t *testing.T) {
	f := newFixture(t)
	f.profile("home", "me@example.com")
	code := f.run("claude", "--resume", "my \x1b[31mtalk")
	if want := `Use claude-profile run --profile NAME -- --resume "my \x1b[31mtalk" (profiles: home)`; code != exitUsage || !strings.Contains(f.errb.String(), want) {
		t.Errorf("exit %d, stderr %q, want in it %q", code, f.errb.String(), want)
	}
	if strings.Contains(f.errb.String(), "\x1b") {
		t.Errorf("an escape in the error: %q", f.errb.String())
	}
}

// The variable that used to ask for the numbered menu changes nothing:
// with a terminal the picker is shown, and no numbered list.
func TestTheNumberedMenuCannotBeAskedFor(t *testing.T) {
	f := newFixture(t)
	f.profile("home", "me@example.com")
	work := f.profile("work", "w@example.com")
	f.d.Env["CLAUDE_PROFILE_MENU"] = "plain"
	// The second profile, then a new session in it.
	_, p := f.pickerRun("2n", "", "claude-profile")
	if !p.pickerShown() {
		t.Errorf("the picker was not shown; stderr %s", f.errb)
	}
	if strings.Contains(f.errb.String(), "Choose") || strings.Contains(p.screen(), "Choose 1-") {
		t.Errorf("a numbered menu: stderr %q", f.errb.String())
	}
	if len(f.execs) != 1 || envOf(f.execs[0].env)["CLAUDE_CONFIG_DIR"] != work {
		t.Errorf("execs %+v; stderr %s", f.execs, f.errb)
	}
}

// An inherited CLAUDE_PROFILE that names no profile chooses nothing, and
// that is said: before the error where the picker cannot open, and in the
// picker where it can. What the variable held is made safe to print.
func TestAnInheritedProfileThatDoesNotExistIsSaid(t *testing.T) {
	launches := map[string][]string{
		"a launcher": {"claude-launch"},
		"claude -p":  {"claude", "-p", "hi"},
		"run":        {"claude-profile", "run"},
		"run -- -p":  {"claude-profile", "run", "--", "-p", "hi"},
	}
	values := map[string]string{
		"nosuch":             "nosuch",
		"no\x1b[31msuch\x07": "no [31msuch ",
	}
	for name, argv := range launches {
		for value, shown := range values {
			note := "The inherited CLAUDE_PROFILE=" + shown + " is not used: there is no such profile."
			t.Run(name+", "+shown+", no terminal", func(t *testing.T) {
				f := newFixture(t)
				f.profile("home", "me@example.com")
				f.profile("work", "w@example.com")
				f.d.Env["CLAUDE_PROFILE"] = value
				code := f.run(argv[0], argv[1:]...)
				if want := "claude-profile: " + note + " " + mustName("stdin is not a terminal", "home, work", false); code != exitUsage || f.errb.String() != want {
					t.Errorf("exit %d, stderr:\n got %q\nwant %q", code, f.errb.String(), want)
				}
				if len(f.execs) != 0 || len(f.runs) != 0 {
					t.Errorf("something was started: execs %+v, runs %q", f.execs, f.runs)
				}
			})
			t.Run(name+", "+shown+", a terminal", func(t *testing.T) {
				f := newFixture(t)
				f.profile("home", "me@example.com")
				work := f.profile("work", "w@example.com")
				f.d.Env["CLAUDE_PROFILE"] = value
				// The second profile, then a new session in it.
				_, p := f.pickerRun("2n", "", argv[0], argv[1:]...)
				if !strings.Contains(p.screen(), note) {
					t.Errorf("the picker does not say why it asks: %q", p.screen())
				}
				if len(f.execs) != 1 || envOf(f.execs[0].env)["CLAUDE_CONFIG_DIR"] != work || envOf(f.execs[0].env)["CLAUDE_PROFILE"] != "work" {
					t.Errorf("execs %+v; stderr %s", f.execs, f.errb)
				}
			})
		}
	}
}

// Bare claude-profile and a resume do not read CLAUDE_PROFILE, so they say
// nothing about what it holds.
func TestAnInheritedProfileThatIsNotReadIsNotMentioned(t *testing.T) {
	f := newFixture(t)
	f.profile("home", "me@example.com")
	f.d.Env["CLAUDE_PROFILE"] = "nosuch"
	for _, argv := range [][]string{{"claude-profile"}, {"claude", "--resume", sid2}} {
		code := f.run(argv[0], argv[1:]...)
		if code != exitUsage || strings.Contains(f.errb.String(), "nosuch") {
			t.Errorf("%q: exit %d, stderr %q", argv, code, f.errb.String())
		}
	}
}

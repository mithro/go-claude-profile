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

// countedTerminalRun is terminalRun that also counts how often the
// controlling terminal was opened: the picker opens it, and so does the
// check that someone is there before a launch is remembered.
func (f *fixture) countedTerminalRun(argv0 string, args ...string) (code, opens int) {
	f.t.Helper()
	p := openTerminal(f.t)
	d := f.pickerDeps(p)
	d.OpenTTY = func() (io.ReadCloser, error) { opens++; return p.open() }
	f.out.Reset()
	f.errb.Reset()
	code = RunMultiCall(argv0, args, d)
	if p.pickerShown() {
		f.t.Errorf("%s %q: the picker was shown", argv0, args)
	}
	return code, opens
}

// A launch that only prints Claude's help or version, with nothing to say
// which profile, asks nobody: it runs in the profile used last, else in
// the first there is, with the arguments as they are. The picker is not
// opened, at a terminal or without one, and what was used last is not
// changed.
func TestHelpAndVersionDoNotOpenThePicker(t *testing.T) {
	for _, args := range [][]string{{"--version"}, {"-v"}, {"--help"}, {"-h"}, {"-p", "hi", "--version"}, {"mcp", "--help"}} {
		for _, argv := range [][]string{{"claude"}, {"/home/u/bin/cc"}, {"claude-profile", "run", "--"}} {
			for name, tc := range map[string]struct {
				last, want string
			}{
				"nothing used last":          {"", "home"},
				"work used last":             {`{"last":"profile:work","did":{"profile:work":"resume"},"window":"new"}`, "work"},
				"a profile that is gone":     {`{"last":"profile:gone"}`, "home"},
				"the default profile":        {`{"last":"profile:default"}`, "home"},
				"an older version's preset":  {`{"last":"config:claude-ac"}`, "home"},
				"a file that does not parse": {`{"last":`, "home"},
			} {
				t.Run(strings.Join(append(slices.Clone(argv), args...), " ")+"/"+name, func(t *testing.T) {
					f := rememberFixture(t)
					f.profile("default", "d@example.com")
					path := menu.StatePath(f.d.Env, f.home)
					if tc.last != "" {
						f.write(path, tc.last, 0o600)
					}
					all := append(slices.Clone(argv[1:]), args...)
					check := func(where string, opens int) {
						t.Helper()
						if len(f.execs) != 1 {
							t.Fatalf("%s: %d execs; stderr %s", where, len(f.execs), f.errb)
						}
						e := f.execs[0]
						f.execs = nil
						i := slices.Index(e.argv, "--")
						if want := append([]string{filepath.Join(f.bin, "claude")}, args...); i < 0 || !slices.Equal(e.argv[i+1:], want) {
							t.Errorf("%s: argv %q, want … -- %q", where, e.argv, want)
						}
						if got := envOf(e.env)["CLAUDE_PROFILE"]; got != tc.want {
							t.Errorf("%s: started in %q, want %q", where, got, tc.want)
						}
						if opens != 0 {
							t.Errorf("%s: the terminal was opened %d times", where, opens)
						}
						data, err := os.ReadFile(path)
						if tc.last == "" && !os.IsNotExist(err) || tc.last != "" && string(data) != tc.last {
							t.Errorf("%s: last.json is %q, %v; it was %q", where, data, err, tc.last)
						}
					}
					f.run(argv[0], all...)
					check("without a terminal", 0)
					_, opens := f.countedTerminalRun(argv[0], all...)
					check("at a terminal", opens)
				})
			}
		}
	}
}

// What says which profile comes first, for a help or version request as
// for any other launch: the launcher's name, run --profile, and the
// inherited CLAUDE_PROFILE.
func TestHelpAndVersionInTheProfileThatWasNamed(t *testing.T) {
	for name, tc := range map[string]struct {
		argv      []string
		inherited string
	}{
		"claude-home":    {[]string{"claude-home", "--version"}, ""},
		"run --profile":  {[]string{"claude-profile", "run", "--profile", "home", "--", "--version"}, ""},
		"CLAUDE_PROFILE": {[]string{"claude", "--version"}, "home"},
	} {
		t.Run(name, func(t *testing.T) {
			f := rememberFixture(t)
			f.write(menu.StatePath(f.d.Env, f.home), `{"last":"profile:work"}`, 0o600)
			if tc.inherited != "" {
				f.d.Env["CLAUDE_PROFILE"] = tc.inherited
			}
			_, e, stderr := f.lastExec(tc.argv[0], tc.argv[1:]...)
			if got := envOf(e.env)["CLAUDE_PROFILE"]; got != "home" {
				t.Errorf("started in %q, want home; stderr %s", got, stderr)
			}
		})
	}
}

// A known limit: the arguments are scanned for the four flags without
// knowing which of Claude's options take a value, so -v or -h given as
// another option's value counts as a request, and with nothing naming a
// profile the launch runs in the profile used last without the picker. A
// list of Claude's value options would go stale. This pins today's
// behaviour; it is not what is wanted of such a launch.
func TestAHelpFlagAsAnOptionsValueCountsAsARequest(t *testing.T) {
	for _, args := range [][]string{{"--append-system-prompt", "-v", "fix the bug"}, {"--model", "-h"}} {
		f := rememberFixture(t)
		f.write(menu.StatePath(f.d.Env, f.home), `{"last":"profile:work"}`, 0o600)
		_, opens := f.countedTerminalRun("claude", args...)
		if len(f.execs) != 1 || envOf(f.execs[0].env)["CLAUDE_PROFILE"] != "work" || opens != 0 {
			t.Errorf("%q: execs %+v, the terminal opened %d times; stderr %s", args, f.execs, opens, f.errb)
		}
	}
}

// What is not a help or version request still needs a profile named: an
// argument after --, which is a prompt, and -V, which Claude Code does not
// have. So does a request where no profile can be started in.
func TestWhatIsNotAHelpOrVersionRequest(t *testing.T) {
	for name, args := range map[string][]string{
		"after --":      {"--", "--version"},
		"-V":            {"-V"},
		"a longer word": {"--versions"},
		"a value":       {"--model=-v"},
		"no arguments":  {},
	} {
		t.Run(name, func(t *testing.T) {
			f := rememberFixture(t)
			code, e, stderr := f.lastExec("claude", args...)
			if code != exitUsage || e.path != "" || !strings.Contains(stderr, "a profile must be named") {
				t.Errorf("exit %d, exec %+v, stderr %q", code, e, stderr)
			}
		})
	}
	f := newFixture(t)
	f.profile("default", "d@example.com")
	code, e, stderr := f.lastExec("claude", "--version")
	if code != exitUsage || e.path != "" || !strings.Contains(stderr, "a profile must be named") {
		t.Errorf("only the default profile: exit %d, exec %+v, stderr %q", code, e, stderr)
	}
}

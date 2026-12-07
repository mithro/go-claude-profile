package cli

import (
	"path/filepath"
	"slices"
	"testing"
)

// A launcher is claude with the profile chosen: the arguments it is given
// are the arguments Claude gets, with nothing before them. None is taken
// as a session's name, and --name and -n are Claude's. The same holds for
// what follows the -- of claude-profile run. A launcher named claude-XXX
// is in the profile XXX, whatever CLAUDE_PROFILE it inherits.
func TestLauncherPassesItsArgumentsUnchanged(t *testing.T) {
	launchers := map[string]struct {
		argv0   string
		own     []string // claude-profile's own arguments, before the user's
		profile string   // CLAUDE_PROFILE in the launcher's environment
	}{
		// A name that names no profile: the profile is the inherited one.
		"a link's name":    {"cc", nil, "work"},
		"claude":           {"claude", nil, "work"},
		"a profile's name": {"claude-work", nil, "home"},
		// run's own -- ends its flags; every argument after it is Claude's.
		"run --profile": {"claude-profile", []string{"run", "--profile", "work", "--"}, "home"},
		"run":           {"claude-profile", []string{"run", "--"}, "work"},
	}
	given := map[string][]string{
		"a prompt":           {"fix the bug"},
		"--name and prompt":  {"--name", "X", "fix the bug"},
		"-n":                 {"-n", "X"},
		"-p and prompt":      {"-p", "fix the bug"},
		"--resume":           {"--resume", sidPast},
		"-- before a prompt": {"--model", "sonnet", "--", "fix the bug"},
		"-- alone":           {"--"},
		"an empty argument":  {"", "x"},
		"no arguments":       {},
	}
	for lname, l := range launchers {
		for gname, args := range given {
			t.Run(lname+"/"+gname, func(t *testing.T) {
				f := bareFixture(t)
				f.transcript(filepath.Join(f.home, ".claude-work"), sidPast, filepath.Join(f.root, "src", "past"), "past-one", 0)
				f.d.Env["CLAUDE_PROFILE"] = l.profile
				f.run(filepath.Join(f.root, "links", l.argv0), append(slices.Clone(l.own), args...)...)
				if len(f.execs) != 1 {
					t.Fatalf("%d execs; stderr %s", len(f.execs), f.errb)
				}
				argv := f.execs[0].argv
				// The first -- ends systemd-run's own arguments.
				i := slices.Index(argv, "--")
				if i < 0 || argv[0] != "/usr/bin/systemd-run" {
					t.Fatalf("argv %q is not systemd-run … -- claude …", argv)
				}
				want := append([]string{filepath.Join(f.bin, "claude")}, args...)
				if got := argv[i+1:]; !slices.Equal(got, want) {
					t.Errorf("claude's argv:\n got %q\nwant %q", got, want)
				}
				env := envOf(f.execs[0].env)
				if env["CLAUDE_PROFILE"] != "work" {
					t.Errorf("CLAUDE_PROFILE = %q, want work", env["CLAUDE_PROFILE"])
				}
				// What launch presets set, and nothing sets now.
				for _, k := range []string{"AC_SESSION", "CLAUDE_PROFILE_CONFIG", "CLAUDE_PROFILE_SET"} {
					if v, ok := env[k]; ok {
						t.Errorf("%s = %q: nothing sets it", k, v)
					}
				}
			})
		}
	}
}

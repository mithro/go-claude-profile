package cli

import (
	"path/filepath"
	"slices"
	"testing"
)

// A launcher is claude with the profile chosen: the arguments it is given
// are the arguments Claude gets, after the config's own args. None is taken
// as a session's name, and --name and -n are Claude's.
func TestLauncherPassesItsArgumentsUnchanged(t *testing.T) {
	launchers := map[string]struct {
		argv0   string
		profile string   // CLAUDE_PROFILE in the launcher's environment
		args    []string // the config's args, put before the user's
		config  string   // CLAUDE_PROFILE_CONFIG wanted, "" for unset
	}{
		// claude-ac sets variables and PATH; claude-w has args of its own.
		"a config's name":           {"claude-ac", "home", nil, "claude-ac"},
		"a config's name, its args": {"claude-w", "home", []string{"--model", "opus"}, "claude-w"},
		// No config is called claude-work: the profile is the inherited one.
		"a profile's name": {"claude-work", "work", nil, ""},
	}
	given := map[string][]string{
		"a prompt":           {"fix the bug"},
		"--name and prompt":  {"--name", "X", "fix the bug"},
		"-n":                 {"-n", "X"},
		"-p and prompt":      {"-p", "fix the bug"},
		"--resume":           {"--resume", sidPast},
		"-- before a prompt": {"--model", "sonnet", "--", "fix the bug"},
		"-- alone":           {"--"},
		"no arguments":       {},
	}
	for lname, l := range launchers {
		for gname, args := range given {
			t.Run(lname+"/"+gname, func(t *testing.T) {
				f := bareFixture(t)
				f.transcript(filepath.Join(f.home, ".claude-work"), sidPast, filepath.Join(f.root, "src", "past"), "past-one", 0)
				f.d.Env["CLAUDE_PROFILE"] = l.profile
				f.run(filepath.Join(f.root, "links", l.argv0), args...)
				if len(f.execs) != 1 {
					t.Fatalf("%d execs; stderr %s", len(f.execs), f.errb)
				}
				argv := f.execs[0].argv
				// The first -- ends systemd-run's own arguments.
				i := slices.Index(argv, "--")
				if i < 0 || argv[0] != "/usr/bin/systemd-run" {
					t.Fatalf("argv %q is not systemd-run … -- claude …", argv)
				}
				want := append(append([]string{filepath.Join(f.bin, "claude")}, l.args...), args...)
				if got := argv[i+1:]; !slices.Equal(got, want) {
					t.Errorf("claude's argv:\n got %q\nwant %q", got, want)
				}
				env := envOf(f.execs[0].env)
				if env["CLAUDE_PROFILE"] != "work" || env["CLAUDE_PROFILE_CONFIG"] != l.config {
					t.Errorf("CLAUDE_PROFILE = %q, CLAUDE_PROFILE_CONFIG = %q, want work and %q", env["CLAUDE_PROFILE"], env["CLAUDE_PROFILE_CONFIG"], l.config)
				}
				if v, ok := env["AC_SESSION"]; ok {
					t.Errorf("AC_SESSION = %q: nothing sets it", v)
				}
			})
		}
	}
}

package cli

import (
	"strings"
	"testing"
)

// oldFileWarning is what a command says when config.json is the only
// configuration file.
func oldFileWarning(f *fixture) string {
	return "claude-profile: warning: " + f.layerPath("config.json") +
		" is no longer read and there is no config.local.json: running on defaults (see Upgrading in the README)\n"
}

// With only a config.json of before, the limits and everything else it says
// are not in force: each command says so, once, and goes on.
func TestOldFileAloneIsWarnedOf(t *testing.T) {
	for name, tc := range map[string]struct {
		argv0 string
		args  []string
	}{
		"list":            {"claude-profile", []string{"list"}},
		"list --json":     {"claude-profile", []string{"list", "--json"}},
		"run":             {"claude-profile", []string{"run", "--profile", "work"}},
		"claude-work":     {"claude-work", nil},
		"no such session": {"claude-profile", []string{"suspend", "nosuch"}},
		// refresh runs apply and plugins update, which load it again.
		"remote refresh": {"claude-profile", []string{"remote", "refresh", "--unit", "u.service", "work"}},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			f.profile("work", "w@example.com")
			f.layer("config.json", `{"tmp_dir": "~/elsewhere"}`)
			f.layer("profiles/work/settings.base.json", `{"model": "opus"}`)
			f.run(tc.argv0, tc.args...)
			if got := strings.Count(f.errb.String(), oldFileWarning(f)); got != 1 {
				t.Errorf("the warning is there %d times, want once:\n%s", got, f.errb)
			}
			if strings.Contains(f.out.String(), "no longer read") {
				t.Errorf("stdout: %s", f.out)
			}
			// The next run says it again.
			f.run(tc.argv0, tc.args...)
			if got := strings.Count(f.errb.String(), oldFileWarning(f)); got != 1 {
				t.Errorf("the second run gives the warning %d times:\n%s", got, f.errb)
			}
			for _, file := range []string{"config.base.json", "config.host.json", "config.local.json"} {
				f := newFixture(t)
				f.profile("work", "w@example.com")
				f.layer("config.json", `{}`)
				f.layer(file, `{}`)
				f.run(tc.argv0, tc.args...)
				if strings.Contains(f.errb.String(), "no longer read") {
					t.Errorf("with %s: %s", file, f.errb)
				}
			}
		})
	}
}

// What the shell asks for says nothing, and doctor, whose check says it, says
// it once.
func TestOldFileAloneIsNotWarnedOf(t *testing.T) {
	f := newFixture(t)
	f.profile("work", "w@example.com")
	f.layer("config.json", `{}`)
	for want, args := range map[string][]string{
		"work\n":            {"__complete", "--", "claude-profile", "show", ""},
		"":                  {"__complete-launcher", "claude-work", "--", "claude-work", "--resume", ""},
		"complete -":        {"completion", "bash"},
		"claude-profile de": {"version"},
	} {
		if code := f.run("claude-profile", args...); code != exitOK || f.errb.Len() != 0 || !strings.Contains(f.out.String(), want) {
			t.Errorf("%q: exit %d, stderr %q, stdout %q", args, code, f.errb, f.out)
		}
	}
	code := f.run("claude-profile", "doctor")
	if code != exitFail || !strings.Contains(f.out.String(), "FAIL  "+f.layerPath("config.json")+" is no longer read: ") {
		t.Errorf("doctor: exit %d:\n%s", code, f.out)
	}
	if strings.Contains(f.errb.String(), "no longer read") {
		t.Errorf("doctor says it twice: %s", f.errb)
	}
}

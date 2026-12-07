package cli

import (
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/mithro/go-claude-profile/internal/usage"
)

// The owner, 8 December 2026: "After completing a login for a profile, the
// tool should validate it actually logged into the right account." A login
// into another account than the one expected stops everything after it:
// the login is logged out again, nothing is recorded in config.json, the
// config's MCP servers and plugins are not added, nothing is started, and
// the error says what finishes the profile.

// wrongLoginConfig gives the configs a wrong login is tried with: from
// default, so that a finished new would add MCP servers and plugins.
const wrongLoginConfig = `{"configs": {"fresh": {"from": "default"}, "acct": {"from": "default", "account": "else@example.com"}}%s}`

// configJSON is config.json as it is on disk, "" when there is none.
func (f *fixture) configJSON() string {
	f.t.Helper()
	data, err := os.ReadFile(filepath.Join(f.home, ".config", "claude-profile", "config.json"))
	if err != nil && !os.IsNotExist(err) {
		f.t.Fatal(err)
	}
	return string(data)
}

// wrongLoginLeft checks what a login into new@example.com for a profile
// meant for else@example.com leaves: the login and its logout, run in the
// profile's directory, and nothing else; config.json and the default
// profile as they were; the directory there, logged out; and the error.
func wrongLoginLeft(t *testing.T, f *fixture, c *fakeClaude, name, configName, confBefore string, desktopBefore map[string]string, wantErr string) {
	t.Helper()
	dir := filepath.Join(f.home, ".claude-"+name)
	if want := []string{"auth login --claudeai --email else@example.com", "auth logout"}; !slices.Equal(c.calls, want) {
		t.Errorf("claude was run as %q, want %q", c.calls, want)
	}
	for i, e := range c.envs {
		if e["CLAUDE_CONFIG_DIR"] != dir {
			t.Errorf("%q ran with CLAUDE_CONFIG_DIR=%q, want %q", c.calls[i], e["CLAUDE_CONFIG_DIR"], dir)
		}
	}
	if len(f.execs) != 0 {
		t.Errorf("something was started: %+v", f.execs)
	}
	if got := f.configJSON(); got != confBefore {
		t.Errorf("config.json changed:\n was %q\n now %q", confBefore, got)
	}
	if after := f.desktop(); !maps.Equal(desktopBefore, after) {
		t.Errorf("the default profile changed")
	}
	if _, err := os.Stat(filepath.Join(dir, ".claude.json")); err != nil {
		t.Errorf("the profile directory is not left: %v", err)
	}
	finish := dir + " is left as it is: log it in with CLAUDE_CONFIG_DIR=" + dir +
		" claude auth login --claudeai --email else@example.com, then finish its config with claude-profile apply --config " + configName + " " + name
	if !strings.HasSuffix(wantErr, finish) {
		t.Fatalf("the test's own error text does not end with %q", finish)
	}
	if want := "claude-profile: " + wantErr + "\n"; !strings.HasSuffix(f.errb.String(), want) {
		t.Errorf("stderr does not end with\n%q:\n%q", want, f.errb)
	}
}

func wrongLoginError(name, configName, dir string) string {
	return "profile " + name + " logged in as new@example.com, not else@example.com, the account it is for: it is logged out again, " +
		"nothing is recorded in config.json and its config's MCP servers and plugins are not added; " +
		dir + " is left as it is: log it in with CLAUDE_CONFIG_DIR=" + dir +
		" claude auth login --claudeai --email else@example.com, then finish its config with claude-profile apply --config " + configName + " " + name
}

func TestNewRefusesALoginIntoAnotherAccount(t *testing.T) {
	for name, tc := range map[string]struct {
		argv       []string
		profiles   string
		configName string
	}{
		"--account":                {[]string{"new", "--account", "else@example.com", "fresh"}, "", "fresh"},
		"profiles.<name>.account":  {[]string{"new", "fresh"}, `, "profiles": {"fresh": {"account": "else@example.com"}}`, "fresh"},
		"the config's account":     {[]string{"new", "--config", "acct", "fresh"}, "", "acct"},
		"the config of its name's": {[]string{"new", "acct"}, "", "acct"},
	} {
		t.Run(name, func(t *testing.T) {
			f, c, _ := configsFixture(t)
			f.config(strings.Replace(wrongLoginConfig, "%s", tc.profiles, 1))
			conf, desktop := f.configJSON(), f.desktop()
			profileName := tc.argv[len(tc.argv)-1]
			if code := f.run("claude-profile", tc.argv...); code != exitFail {
				t.Errorf("exit %d, want %d", code, exitFail)
			}
			dir := filepath.Join(f.home, ".claude-"+profileName)
			wrongLoginLeft(t, f, c, profileName, tc.configName, conf, desktop, wrongLoginError(profileName, tc.configName, dir))
			if strings.Contains(f.errb.String(), "Giving profile") {
				t.Errorf("the config was given:\n%s", f.errb)
			}
		})
	}
}

// The picker's "+ new profile" under an account's group: createProfile's
// error, which the picker returns as it is (exit 1).
func TestThePickersNewRefusesALoginIntoAnotherAccount(t *testing.T) {
	f, c, _ := configsFixture(t)
	f.config(strings.Replace(wrongLoginConfig, "%s", "", 1))
	conf, desktop := f.configJSON(), f.desktop()
	w, err := load(f.d)
	if err != nil {
		t.Fatal(err)
	}
	err = createProfile(f.d, w, "fresh", "else@example.com", "fresh")
	dir := filepath.Join(f.home, ".claude-fresh")
	if want := wrongLoginError("fresh", "fresh", dir); err == nil || err.Error() != want {
		t.Fatalf("err = %v, want %q", err, want)
	}
	if usage.Is(err) || errors.Is(err, errConfigIncomplete) {
		t.Errorf("err is a usage error or an unfinished config: %v", err)
	}
	// wrongLoginLeft reads stderr: fail writes the error as the picker's
	// caller does.
	if code := fail(f.d, err); code != exitFail {
		t.Errorf("fail: %d", code)
	}
	wrongLoginLeft(t, f, c, "fresh", "fresh", conf, desktop, wrongLoginError("fresh", "fresh", dir))
}

// claude-XXX making its profile at a terminal: the same refusal, nothing is
// started, and the next claude-XXX says what new said.
func TestALauncherRefusesALoginIntoAnotherAccount(t *testing.T) {
	f, c, _ := configsFixture(t)
	f.config(strings.Replace(wrongLoginConfig, "%s", "", 1))
	conf, desktop := f.configJSON(), f.desktop()
	if code := f.terminalRun("claude-acct", "-p", "hi"); code != exitFail {
		t.Errorf("exit %d, want %d", code, exitFail)
	}
	dir := filepath.Join(f.home, ".claude-acct")
	wrongLoginLeft(t, f, c, "acct", "acct", conf, desktop, wrongLoginError("acct", "acct", dir))
	f.execs = nil
	f.run("claude-acct", "-p", "hi")
	want := "claude-profile: warning: profile acct looks unfinished (it is not logged in, and no config is recorded for it): log it in with CLAUDE_CONFIG_DIR=" + dir +
		" claude auth login --claudeai --email else@example.com, then finish its config with claude-profile apply --config acct acct"
	if !strings.HasPrefix(f.errb.String(), want) {
		t.Errorf("the next launch's stderr does not start with %q:\n%s", want, f.errb)
	}
}

// When the logout fails too, the error says so and how to do it by hand.
func TestNewRefusesALoginIntoAnotherAccountThatDoesNotLogOut(t *testing.T) {
	f, c, _ := configsFixture(t)
	f.config(strings.Replace(wrongLoginConfig, "%s", "", 1))
	c.fail["auth logout"] = true
	conf, desktop := f.configJSON(), f.desktop()
	if code := f.run("claude-profile", "new", "acct"); code != exitFail {
		t.Errorf("exit %d, want %d", code, exitFail)
	}
	dir := filepath.Join(f.home, ".claude-acct")
	want := "profile acct logged in as new@example.com, not else@example.com, the account it is for: " +
		"nothing is recorded in config.json and its config's MCP servers and plugins are not added, " +
		"but logging it out failed (exit status 1): log it out yourself with CLAUDE_CONFIG_DIR=" + dir + " claude auth logout; " +
		dir + " is left as it is: log it in with CLAUDE_CONFIG_DIR=" + dir +
		" claude auth login --claudeai --email else@example.com, then finish its config with claude-profile apply --config acct acct"
	wrongLoginLeft(t, f, c, "acct", "acct", conf, desktop, want)
}

// The account is compared without case: the login is the right one, and new
// finishes.
func TestNewAcceptsTheAccountInAnotherCase(t *testing.T) {
	f, c, _ := configsFixture(t)
	f.config(strings.Replace(wrongLoginConfig, "%s", "", 1))
	c.account = "Else@Example.COM"
	if code := f.run("claude-profile", "new", "acct"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	if !strings.Contains(f.errb.String(), "Profile acct is logged in as Else@Example.COM.\n") {
		t.Errorf("stderr:\n%s", f.errb)
	}
	if slices.Contains(c.calls, "auth logout") {
		t.Errorf("logged out: %q", c.calls)
	}
	if got := f.recordedConfig("acct"); got != "acct" {
		t.Errorf("profiles.acct.config = %q", got)
	}
}

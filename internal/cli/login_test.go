package cli

import (
	"errors"
	"io"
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

// wrongLoginConfig gives the configs a wrong login is tried with.
const wrongLoginConfig = `{"configs": {"fresh": {}, "acct": {"account": "else@example.com"}}%s}`

// wrongLoginFixture is configsFixture with the files of wrongLoginConfig's
// configs, so that a finished new would add MCP servers and plugins.
func wrongLoginFixture(t *testing.T) (*fixture, *fakeClaude, string) {
	t.Helper()
	f, c, def := configsFixture(t)
	for _, name := range []string{"fresh", "acct", "rec"} {
		f.baseFiles(name)
	}
	return f, c, def
}

// configJSON is config.json as it is on disk, "" when there is none.
func (f *fixture) configJSON() string {
	f.t.Helper()
	data, err := os.ReadFile(filepath.Join(f.home, ".config", "claude-profile", "config.local.json"))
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
		"nothing is recorded in config.local.json and its config's MCP servers and plugins are not added; " +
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
			f, c, _ := wrongLoginFixture(t)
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
	f, c, _ := wrongLoginFixture(t)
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
	f, c, _ := wrongLoginFixture(t)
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
	f, c, _ := wrongLoginFixture(t)
	f.config(strings.Replace(wrongLoginConfig, "%s", "", 1))
	c.fail["auth logout"] = true
	conf, desktop := f.configJSON(), f.desktop()
	if code := f.run("claude-profile", "new", "acct"); code != exitFail {
		t.Errorf("exit %d, want %d", code, exitFail)
	}
	dir := filepath.Join(f.home, ".claude-acct")
	want := "profile acct logged in as new@example.com, not else@example.com, the account it is for: " +
		"nothing is recorded in config.local.json and its config's MCP servers and plugins are not added, " +
		"but logging it out failed (exit status 1): log it out yourself with CLAUDE_CONFIG_DIR=" + dir + " claude auth logout; " +
		dir + " is left as it is: log it in with CLAUDE_CONFIG_DIR=" + dir +
		" claude auth login --claudeai --email else@example.com, then finish its config with claude-profile apply --config acct acct"
	wrongLoginLeft(t, f, c, "acct", "acct", conf, desktop, want)
}

// The account is compared without case: the login is the right one, and new
// finishes.
func TestNewAcceptsTheAccountInAnotherCase(t *testing.T) {
	f, c, _ := wrongLoginFixture(t)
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

// The login and logout envs: the login has the caller's environment, as
// it always had; the logout, as Claude Code's other commands that new and
// apply run, has the calling session's own variables removed.
func TestTheLogoutRunsOutsideTheCallingSession(t *testing.T) {
	f, c, _ := wrongLoginFixture(t)
	f.config(strings.Replace(wrongLoginConfig, "%s", "", 1))
	f.d.Env["CLAUDECODE"] = "1"
	f.d.Env["CLAUDE_CODE_ENTRYPOINT"] = "cli"
	if code := f.run("claude-profile", "new", "acct"); code != exitFail {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	if len(c.envs) != 2 {
		t.Fatalf("claude was run as %q", c.calls)
	}
	if e := c.envs[0]; e["CLAUDECODE"] != "1" || e["CLAUDE_CODE_ENTRYPOINT"] != "cli" {
		t.Errorf("the login's environment lost the caller's variables: %v", e)
	}
	if e := c.envs[1]; e["CLAUDECODE"] != "" || e["CLAUDE_CODE_ENTRYPOINT"] != "" || e["PATH"] != f.d.Env["PATH"] {
		t.Errorf("the logout's environment: %v", e)
	}
}

// A logout that exits 0 and leaves the login there is a logout that failed.
func TestNewRefusesALoginIntoAnotherAccountThatStaysLoggedIn(t *testing.T) {
	f, c, _ := wrongLoginFixture(t)
	f.config(strings.Replace(wrongLoginConfig, "%s", "", 1))
	c.logoutKeeps = true
	conf, desktop := f.configJSON(), f.desktop()
	if code := f.run("claude-profile", "new", "acct"); code != exitFail {
		t.Errorf("exit %d, want %d", code, exitFail)
	}
	dir := filepath.Join(f.home, ".claude-acct")
	want := "profile acct logged in as new@example.com, not else@example.com, the account it is for: " +
		"nothing is recorded in config.local.json and its config's MCP servers and plugins are not added, " +
		"but logging it out did not take effect (it is still logged in as new@example.com): log it out yourself with CLAUDE_CONFIG_DIR=" + dir + " claude auth logout; " +
		dir + " is left as it is: log it in with CLAUDE_CONFIG_DIR=" + dir +
		" claude auth login --claudeai --email else@example.com, then finish its config with claude-profile apply --config acct acct"
	wrongLoginLeft(t, f, c, "acct", "acct", conf, desktop, want)
}

// relogin is the advice for a profile logged in to the wrong account.
func relogin(dir, configName, name string) string {
	return "log it out with CLAUDE_CONFIG_DIR=" + dir + " claude auth logout, then log it in with CLAUDE_CONFIG_DIR=" + dir +
		" claude auth login --claudeai --email else@example.com, then finish its config with claude-profile apply --config " + configName + " " + name
}

// A logout that did not work leaves a profile logged in to the wrong
// account with no config recorded: the next launch says so, and starts.
func TestALauncherSaysItsProfileIsInTheWrongAccount(t *testing.T) {
	for name, logoutKeeps := range map[string]bool{"the logout fails": false, "the logout does not take effect": true} {
		t.Run(name, func(t *testing.T) {
			f, c, _ := wrongLoginFixture(t)
			f.config(strings.Replace(wrongLoginConfig, "%s", "", 1))
			c.fail["auth logout"] = !logoutKeeps
			c.logoutKeeps = logoutKeeps
			if code := f.run("claude-profile", "new", "acct"); code != exitFail {
				t.Fatalf("exit %d: %s", code, f.errb)
			}
			dir := filepath.Join(f.home, ".claude-acct")
			f.execs = nil
			f.run("claude-acct", "-p", "hi")
			want := "claude-profile: warning: profile acct is logged in as new@example.com, not else@example.com, the account it is for, and no config is recorded for it: " +
				relogin(dir, "acct", "acct") + "\n"
			if !strings.HasPrefix(f.errb.String(), want) {
				t.Errorf("stderr does not start with %q:\n%s", want, f.errb)
			}
			if len(f.execs) != 1 {
				t.Errorf("execs %+v", f.execs)
			}
		})
	}
	// Nothing is said of a profile in the right account (in another case),
	// of one with its config recorded, or of one with no account expected.
	f, _, _ := wrongLoginFixture(t)
	f.profile("acct", "ELSE@example.com")
	f.profile("rec", "new@example.com")
	f.profile("fresh", "new@example.com")
	f.config(`{"configs": {"fresh": {}, "acct": {"account": "else@example.com"}, "rec": {"account": "else@example.com"}}, "profiles": {"rec": {"config": "rec"}}}`)
	for _, launcher := range []string{"claude-acct", "claude-rec", "claude-fresh"} {
		if _, e, stderr := f.lastExec(launcher); e.path == "" || strings.Contains(stderr, "not else@example.com") {
			t.Errorf("%s: exec %+v, stderr %s", launcher, e, stderr)
		}
	}
}

// The route the error gives finishes the profile only in the right
// account: apply --config, on a profile that has no config recorded,
// compares the login with the account new would have asked for, and
// records that account as new would have.
func TestApplyFinishesAProfileOnlyInTheRightAccount(t *testing.T) {
	f, c, _ := wrongLoginFixture(t)
	f.config(strings.Replace(wrongLoginConfig, "%s", "", 1))
	if code := f.run("claude-profile", "new", "acct"); code != exitFail {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	dir := filepath.Join(f.home, ".claude-acct")
	// Before a login, apply's refusal gives the login with the account.
	if code := f.run("claude-profile", "apply", "--config", "acct", "acct"); code != exitUsage ||
		!strings.Contains(f.errb.String(), "log it in first (CLAUDE_CONFIG_DIR="+dir+" claude auth login --claudeai --email else@example.com)") {
		t.Errorf("apply before the login: exit %d, stderr %s", code, f.errb)
	}
	// A second login into the wrong account, by hand.
	f.write(filepath.Join(dir, ".claude.json"), `{"oauthAccount": {"emailAddress": "other@example.com"}}`, 0o600)
	conf, desktop, tree := f.configJSON(), f.desktop(), treeOf(t, dir)
	c.calls = nil
	for _, args := range [][]string{{"apply", "--config", "acct", "acct"}, {"apply", "--dry-run", "--config", "acct", "acct"}} {
		if code := f.run("claude-profile", args...); code != exitFail {
			t.Errorf("%q: exit %d, want %d", args, code, exitFail)
		}
		want := "claude-profile: profile acct is logged in as other@example.com, not else@example.com, the account it is for: nothing is changed or recorded; " +
			relogin(dir, "acct", "acct") + "\n"
		if f.errb.String() != want {
			t.Errorf("%q: stderr\n got %q\nwant %q", args, f.errb, want)
		}
	}
	if len(c.calls) != 0 {
		t.Errorf("claude was run: %q", c.calls)
	}
	if got := f.configJSON(); got != conf {
		t.Errorf("config.json changed:\n was %q\n now %q", conf, got)
	}
	if after := f.desktop(); !maps.Equal(desktop, after) {
		t.Errorf("the default profile changed")
	}
	if after := treeOf(t, dir); !slices.Equal(tree, after) {
		t.Errorf("the profile changed:\n was %q\n now %q", tree, after)
	}
	// The right one, in another case: apply finishes it, and records the
	// config and the config's account.
	f.write(filepath.Join(dir, ".claude.json"), `{"oauthAccount": {"emailAddress": "Else@example.com"}}`, 0o600)
	if code := f.run("claude-profile", "apply", "--config", "acct", "acct"); code != exitOK {
		t.Fatalf("apply: exit %d: %s", code, f.errb)
	}
	if got := f.recordedConfig("acct"); got != "acct" {
		t.Errorf("profiles.acct.config = %q", got)
	}
	if got := f.recordedAccount("acct"); got != "else@example.com" {
		t.Errorf("profiles.acct.account = %q", got)
	}
	// profiles.<name>.account comes before the config's, and is not
	// rewritten.
	g, _, _ := configsFixture(t)
	g.config(`{"configs": {"acct": {"account": "else@example.com"}}, "profiles": {"acct": {"account": "mine@example.com"}}}`)
	g.profile("acct", "else@example.com")
	if code := g.run("claude-profile", "apply", "--config", "acct", "acct"); code != exitFail || !strings.Contains(g.errb.String(), "logged in as else@example.com, not mine@example.com") {
		t.Errorf("apply against profiles.acct.account: exit %d, stderr %s", code, g.errb)
	}
	g.profile("acct", "mine@example.com")
	if code := g.run("claude-profile", "apply", "--config", "acct", "acct"); code != exitOK || g.recordedAccount("acct") != "mine@example.com" {
		t.Errorf("apply: exit %d, account %q, stderr %s", code, g.recordedAccount("acct"), g.errb)
	}
}

// The picker's "+ new profile" under work's account, with a login into
// another: nothing is started or remembered, nothing recorded.
func TestThePickersPlusRefusesALoginIntoAnotherAccount(t *testing.T) {
	f := bareFixture(t)
	conf := f.configJSON()
	var auth [][]string
	f.d.Run = func(argv, env []string, stdin io.Reader, stdout, stderr io.Writer) error {
		f.runMu.Lock()
		defer f.runMu.Unlock()
		if len(argv) < 2 || argv[1] != "auth" {
			return nil
		}
		auth = append(auth, argv)
		dir := envOf(env)["CLAUDE_CONFIG_DIR"]
		if argv[2] == "logout" {
			return os.WriteFile(filepath.Join(dir, ".claude.json"), []byte(`{}`), 0o600)
		}
		return os.WriteFile(filepath.Join(dir, ".claude.json"), []byte(`{"oauthAccount": {"emailAddress": "me@example.com"}}`), 0o600)
	}
	code, _ := f.pickerRun(keysNewFresh, "claude-profile")
	if code != exitFail || len(f.execs) != 0 {
		t.Errorf("exit %d, execs %+v; stderr %s", code, f.execs, f.errb)
	}
	claude := filepath.Join(f.bin, "claude")
	want := [][]string{{claude, "auth", "login", "--claudeai", "--email", "w@example.com"}, {claude, "auth", "logout"}}
	if !slices.EqualFunc(auth, want, slices.Equal) {
		t.Errorf("auth runs %q, want %q", auth, want)
	}
	if got := f.lastChoice(); got != "" {
		t.Errorf("last choice = %q", got)
	}
	if got := f.configJSON(); got != conf {
		t.Errorf("config.json changed:\n was %q\n now %q", conf, got)
	}
	if !strings.Contains(f.errb.String(), "profile fresh logged in as me@example.com, not w@example.com, the account it is for: it is logged out again") {
		t.Errorf("stderr: %s", f.errb)
	}
}

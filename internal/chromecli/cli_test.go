package chromecli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

type fixture struct {
	t    *testing.T
	home string
	d    Deps
	out  *bytes.Buffer
	errb *bytes.Buffer
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	root := t.TempDir()
	if r, err := filepath.EvalSymlinks(root); err == nil {
		root = r
	}
	f := &fixture{t: t, home: filepath.Join(root, "home"), out: &bytes.Buffer{}, errb: &bytes.Buffer{}}
	f.d = Deps{
		Env:      map[string]string{"HOME": f.home},
		Stdout:   f.out,
		Stderr:   f.errb,
		ProcRoot: filepath.Join(root, "proc"),
		Hostname: "testhost",
	}
	f.mkdir(f.d.ProcRoot)
	return f
}

func (f *fixture) mkdir(p string) {
	f.t.Helper()
	if err := os.MkdirAll(p, 0o755); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) write(p, body string) {
	f.t.Helper()
	f.mkdir(filepath.Dir(p))
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) symlink(target, p string) {
	f.t.Helper()
	if err := os.Symlink(target, p); err != nil {
		f.t.Fatal(err)
	}
}

// browser is a fake running Chrome on udd.
func (f *fixture) browser(pid, udd string) {
	p := filepath.Join(f.d.ProcRoot, pid)
	f.mkdir(filepath.Join(p, "fd"))
	f.symlink("/opt/google/chrome/chrome", filepath.Join(p, "exe"))
	f.write(filepath.Join(p, "cmdline"), "/opt/google/chrome/chrome\x00--user-data-dir="+udd+"\x00--remote-debugging-port=9222\x00")
	f.write(filepath.Join(p, "environ"), "")
	f.write(filepath.Join(p, "status"), "Name:\tchrome\n")
	f.write(filepath.Join(p, "stat"), pid+" (chrome) S 1 1 1 0 -1 0 0 0 0 0 0 0 0 0 20 0 1 0 100 0 0")
}

func (f *fixture) run(args ...string) int {
	f.t.Helper()
	f.out.Reset()
	f.errb.Reset()
	return Run(args, f.d)
}

// host is a fake host with three user-data-dirs.
func (f *fixture) host() (user, nested, purpose string) {
	cfg := filepath.Join(f.home, ".config")
	user = filepath.Join(cfg, "google-chrome")
	nested = filepath.Join(cfg, "chrome-nested-alpha")
	purpose = filepath.Join(cfg, "chrome-purpose-discord")
	f.write(filepath.Join(user, "Local State"), `{"profile": {"info_cache": {
		"Default": {"name": "Person\u001b[2J 1", "user_name": "user@example.com"},
		"Profile 1": {"name": "Work"},
		"Profile 7": {"name": "Gone"}}, "last_active_profiles": ["Default"]}}`)
	f.write(filepath.Join(user, "Default", "Preferences"), `{
		"google": {"services": {"consented_to_sync": true}}, "sync": {"has_setup_completed": true},
		"extensions": {"settings": {"fcoeoabgfenejglbffodgkkbkcdhcgfn": {"manifest": {"version": "1.0.33"}, "disable_reasons": []}}}}`)
	f.write(filepath.Join(user, "Profile 1", "Preferences"), `{
		"extensions": {"settings": {"fcoeoabgfenejglbffodgkkbkcdhcgfn": {"manifest": {"version": "1.0.33"}, "disable_reasons": [1]}}}}`)
	f.symlink("testhost-100", filepath.Join(user, "SingletonLock"))
	f.browser("100", user)
	f.write(filepath.Join(nested, "Local State"), `{"profile": {"info_cache": {"Default": {"name": "Claude", "user_name": "claude@example.org"}}}}`)
	f.mkdir(filepath.Join(nested, "Default"))
	f.symlink("testhost-999", filepath.Join(nested, "SingletonLock"))
	f.write(filepath.Join(purpose, "Local State"), `{not json`)
	f.write(filepath.Join(purpose, "Default", "Preferences"), `{}`)
	return user, nested, purpose
}

func TestVersion(t *testing.T) {
	f := newFixture(t)
	for _, arg := range []string{"version", "--version", "-v"} {
		if got := f.run(arg); got != exitOK {
			t.Fatalf("%s: exit %d", arg, got)
		}
		if got, want := f.out.String(), "claude-chrome dev\n"; got != want {
			t.Errorf("%s: got %q, want %q", arg, got, want)
		}
	}
}

func TestUsageErrors(t *testing.T) {
	tests := []struct {
		name   string
		args   []string
		stderr string
	}{
		{"no arguments", nil, "usage: claude-chrome"},
		{"unknown command", []string{"frob"}, `claude-chrome: unknown command "frob"`},
		{"list takes no arguments", []string{"list", "extra"}, "list takes no arguments"},
		{"unknown flag", []string{"list", "--frob"}, "flag provided but not defined"},
		{"cdp needs a command", []string{"cdp", "x"}, "usage: claude-chrome cdp NAME tabs"},
		{"cdp unknown command", []string{"cdp", "x", "frob"}, `unknown cdp command "frob"`},
		{"cdp eval needs EXPR", []string{"cdp", "x", "eval"}, "cdp NAME eval"},
		{"cdp tabs takes no EXPR", []string{"cdp", "x", "tabs", "1"}, "cdp NAME tabs"},
		{"cdp tab and url-match", []string{"cdp", "x", "eval", "--tab", "T", "--url-match", "a", "1"}, "exclude each other"},
		{"cdp-broker needs a socket", []string{"cdp-broker"}, "usage: claude-chrome cdp-broker"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			if got := f.run(tc.args...); got != 64 {
				t.Fatalf("exit %d, want 64 (EX_USAGE)", got)
			}
			if !strings.Contains(f.errb.String(), tc.stderr) {
				t.Errorf("stderr = %q, want %q", f.errb.String(), tc.stderr)
			}
		})
	}
}

// The help of a command names the file it writes, and not one that is no
// longer read.
func TestCommandHelpNamesTheConfiguration(t *testing.T) {
	for _, tc := range []struct{ command, want string }{
		{"start", "added to config.local.json if the account has none"},
		{"close-chrome", "so that the configuration need not name it"},
	} {
		f := newFixture(t)
		f.run(tc.command, "--help")
		if all := f.out.String() + f.errb.String(); !strings.Contains(all, tc.want) || strings.Contains(all, "config.json") {
			t.Errorf("%s --help does not say %q:\n%s", tc.command, tc.want, all)
		}
	}
}

func TestHelp(t *testing.T) {
	f := newFixture(t)
	if got := f.run("help"); got != exitOK {
		t.Fatalf("exit %d", got)
	}
	if !strings.Contains(f.out.String(), "  list ") {
		t.Errorf("help = %q", f.out.String())
	}
}

func TestListNoHome(t *testing.T) {
	f := newFixture(t)
	delete(f.d.Env, "HOME")
	if got := f.run("list"); got != exitFail {
		t.Fatalf("exit %d", got)
	}
}

func keys(m map[string]any) []string {
	var ks []string
	for k := range m {
		ks = append(ks, k)
	}
	slices.Sort(ks)
	return ks
}

func TestListJSON(t *testing.T) {
	f := newFixture(t)
	if got := f.run("list", "--json"); got != exitOK {
		t.Fatalf("exit %d: %s", got, f.errb)
	}
	var empty map[string]any
	if err := json.Unmarshal(f.out.Bytes(), &empty); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"user_data_dirs", "errors", "unmatched_running"} {
		if l, ok := empty[k].([]any); !ok || len(l) != 0 {
			t.Errorf("%s = %v, want []", k, empty[k])
		}
	}

	user, nested, purpose := f.host()
	if got := f.run("list", "--json"); got != exitOK {
		t.Fatalf("exit %d: %s", got, f.errb)
	}
	var out struct {
		UserDataDirs []map[string]any `json:"user_data_dirs"`
		Errors       []map[string]any `json:"errors"`
	}
	if err := json.Unmarshal(f.out.Bytes(), &out); err != nil {
		t.Fatalf("%v in %s", err, f.out)
	}
	var got [][3]any
	for _, d := range out.UserDataDirs {
		got = append(got, [3]any{d["user_data_dir"], d["kind"], d["chrome"]})
	}
	want := [][3]any{{nested, "nested", "alpha"}, {purpose, "purpose", "discord"}, {user, "user", nil}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("dirs = %v, want %v", got, want)
	}
	u := out.UserDataDirs[2]
	if got, want := keys(u), []string{"kind", "profiles", "running", "singleton_lock", "user_data_dir"}; !reflect.DeepEqual(got, want) {
		t.Errorf("keys = %q, want %q", got, want)
	}
	running := u["running"].(map[string]any)
	if running["pid"] != 100.0 || running["cdp_port"] != 9222.0 {
		t.Errorf("running = %v", running)
	}
	if s := u["singleton_lock"].(map[string]any)["state"]; s != "live" {
		t.Errorf("lock = %v", s)
	}
	def := u["profiles"].([]any)[0].(map[string]any)
	if got, want := keys(def), []string{"chrome_signin", "claude_extension", "dir", "exists", "gaia_name", "name", "sync",
		"web_accounts", "windows_open"}; !reflect.DeepEqual(got, want) {
		t.Errorf("profile keys = %q, want %q", got, want)
	}
	if len(out.Errors) != 1 || out.Errors[0]["user_data_dir"] != purpose {
		t.Errorf("errors = %v", out.Errors)
	}
}

func TestListTable(t *testing.T) {
	f := newFixture(t)
	f.host()
	if got := f.run("list"); got != exitOK {
		t.Fatalf("exit %d: %s", got, f.errb)
	}
	out := f.out.String()
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	for _, want := range []string{
		"KIND", "~/.config/google-chrome", "~/.config/chrome-nested-alpha", "~/.config/chrome-purpose-discord",
		"Person [2J 1", "user@example.com", "pid 100 cdp 9222", "STALE LOCK", "1.0.33 disabled",
		"Could not read ~/.config/chrome-purpose-discord: Local State: ",
		"1 profile(s) listed in a Local State but missing on disk were left out",
		"~/.config/chrome-nested-alpha: SingletonLock is stale: it names testhost-999, and pid 999 is not running.",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in\n%s", want, out)
		}
	}
	if strings.Contains(out, "\x1b") || strings.Contains(out, f.home) {
		t.Errorf("control character or unshortened home in\n%s", out)
	}
	// One row per existing profile: header, 1 nested, 1 purpose, 2 user.
	rows := 0
	for _, l := range lines {
		if l == "" {
			break
		}
		rows++
	}
	if rows != 5 {
		t.Errorf("%d table rows in\n%s", rows, out)
	}
	if strings.Contains(out, "Gone") {
		t.Errorf("a profile missing on disk is in the table:\n%s", out)
	}
}

// An expression starting with - is taken for a flag unless it follows --.
func TestCDPExpressionAfterDashes(t *testing.T) {
	f := newFixture(t)
	if got := f.run("cdp", "x", "eval", "-1"); got != exitUsage {
		t.Errorf("-1 without --: exit %d, want %d", got, exitUsage)
	}
	f = newFixture(t)
	got := f.run("cdp", "x", "eval", "--", "-1")
	if got != exitFail || !strings.Contains(f.errb.String(), `no Chrome named "x"`) {
		t.Errorf("-- -1: exit %d, %s", got, f.errb.String())
	}
}

// list with a relative XDG_CONFIG_HOME looks under ~/.config, not below
// the directory it is run from.
func TestListIgnoresARelativeXDGConfigHome(t *testing.T) {
	f := newFixture(t)
	_, nested, _ := f.host()
	from := filepath.Join(filepath.Dir(f.home), "from")
	stray := filepath.Join(from, "relcfg", "chrome-nested-stray")
	f.write(filepath.Join(stray, "Local State"), `{"profile": {"info_cache": {"Default": {"name": "Stray"}}}}`)
	f.mkdir(filepath.Join(stray, "Default"))
	t.Chdir(from)
	f.d.Env["XDG_CONFIG_HOME"] = "relcfg"
	if got := f.run("list", "--json"); got != exitOK {
		t.Fatalf("exit %d: %s", got, f.errb)
	}
	var out struct {
		UserDataDirs []struct {
			Path string `json:"user_data_dir"`
		} `json:"user_data_dirs"`
	}
	if err := json.Unmarshal(f.out.Bytes(), &out); err != nil {
		t.Fatalf("%v in %s", err, f.out)
	}
	var paths []string
	for _, u := range out.UserDataDirs {
		paths = append(paths, u.Path)
	}
	if !slices.Contains(paths, nested) || strings.Contains(strings.Join(paths, "\n"), "chrome-nested-stray") {
		t.Errorf("user-data-dirs %q, want %s and not the one under relcfg", paths, nested)
	}
}

// With only a config.json of before, no Chrome it names is known: the
// commands that read the configuration say so. Completion does not, and nor
// does the guard, which Claude Code runs at each call and which reads it only
// for names.
func TestOldFileAloneIsWarnedOf(t *testing.T) {
	const event = `{"hook_event_name": "PreToolUse", "session_id": "s-1", "tool_name": "mcp__claude-in-chrome__navigate"}`
	for _, tc := range []struct {
		args []string
		want bool
	}{
		{[]string{"status"}, true},
		{[]string{"stop", "work"}, true},
		{[]string{"__complete", "--", "claude-chrome", "stop", ""}, false},
		{[]string{"guard"}, false},
		{[]string{"version"}, false},
	} {
		f := newFixture(t)
		f.launchDeps(event)
		dir := filepath.Join(f.home, ".config", "claude-profile")
		f.write(filepath.Join(dir, "config.json"), `{"chromes": {"work": {"account": "a@example.com"}}}`)
		warning := "claude-chrome: warning: " + filepath.Join(dir, "config.json") +
			" is no longer read and there is no config.local.json: running on defaults (see Upgrading in the README)\n"
		f.run(tc.args...)
		want := 0
		if tc.want {
			want = 1
		}
		if got := strings.Count(f.errb.String(), warning); got != want {
			t.Errorf("%q: the warning is there %d times, want %d:\n%s", tc.args, got, want, f.errb)
		}
		f.write(filepath.Join(dir, "config.local.json"), `{}`)
		if f.run(tc.args...); strings.Contains(f.errb.String(), "no longer read") {
			t.Errorf("%q with config.local.json: %s", tc.args, f.errb)
		}
	}
}

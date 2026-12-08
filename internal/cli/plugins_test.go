package cli

import (
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/mithro/go-claude-profile/internal/profile"
)

// pluginsClaude stands in for Claude Code's plugin commands as plugins
// update uses them. Each marketplace's clone is plugins/marketplaces/M,
// with each plugin at ./plugins/NAME; the copies sessions load are
// plugins/cache/M/NAME/VERSION, recorded in installed_plugins.json as
// Claude Code 2.1.339 records them.
type pluginsClaude struct {
	t *testing.T
	// fail makes a command line (after "claude ") that starts with it fail.
	fail  []string
	calls []string
	envs  []map[string]string
}

func (c *pluginsClaude) run(argv, env []string, stdin io.Reader, stdout, stderr io.Writer) error {
	if filepath.Base(argv[0]) != "claude" {
		return nil
	}
	args := argv[1:]
	line := strings.Join(args, " ")
	e := envOf(env)
	c.calls, c.envs = append(c.calls, filepath.Base(e["CLAUDE_CONFIG_DIR"])+": "+line), append(c.envs, e)
	for _, prefix := range c.fail {
		if strings.HasPrefix(line, prefix) {
			io.WriteString(stderr, "some detail\nthe last line of the error\n")
			return errors.New("exit status 1")
		}
	}
	dir := e["CLAUDE_CONFIG_DIR"]
	switch {
	case line == "plugin marketplace update":
		return nil
	case len(args) == 5 && args[1] == "update" && args[3] == "--scope" && args[4] == "user":
		// Another version in the marketplace's clone is installed;
		// the same one is "already at the latest version", whatever its
		// files.
		id := args[2]
		installed := readJSONFile(filepath.Join(dir, "plugins", "installed_plugins.json"))
		entries, _ := object(installed, "plugins")[id].([]any)
		have := ""
		if len(entries) > 0 {
			have, _ = entries[0].(map[string]any)["version"].(string)
		}
		if v := marketVersion(dir, id); v != "" && v != have {
			return c.install(dir, id, v)
		}
		io.WriteString(stdout, "already at the latest version\n")
		return nil
	case len(args) == 6 && args[1] == "uninstall" && args[3] == "--scope" && args[4] == "user" && args[5] == "--keep-data":
		id := args[2]
		var path string
		c.edit(filepath.Join(dir, "plugins", "installed_plugins.json"), func(v map[string]any) {
			entries := object(v, "plugins")[id].([]any)
			path = entries[0].(map[string]any)["installPath"].(string)
			delete(object(v, "plugins"), id)
		})
		os.RemoveAll(path)
		c.edit(filepath.Join(dir, "settings.json"), func(v map[string]any) { delete(object(v, "enabledPlugins"), id) })
		return nil
	case len(args) == 5 && args[1] == "install" && args[3] == "--scope" && args[4] == "user":
		id := args[2]
		if err := c.install(dir, id, marketVersion(dir, id)); err != nil {
			return err
		}
		c.edit(filepath.Join(dir, "settings.json"), func(v map[string]any) { object(v, "enabledPlugins")[id] = true })
		return nil
	}
	return errors.New("the fake claude does not know: " + line)
}

// marketVersion is the version of id's copy in its marketplace's clone.
func marketVersion(dir, id string) string {
	name, market, _ := strings.Cut(id, "@")
	m, _ := readJSONFile(filepath.Join(dir, "plugins", "marketplaces", market, "plugins", name, ".claude-plugin", "plugin.json"))["version"].(string)
	return m
}

func readJSONFile(path string) map[string]any {
	v := map[string]any{}
	if data, err := os.ReadFile(path); err == nil {
		json.Unmarshal(data, &v)
	}
	return v
}

// edit changes a JSON file as Claude Code does: written again whole, in
// its own layout.
func (c *pluginsClaude) edit(path string, change func(map[string]any)) {
	c.t.Helper()
	v := map[string]any{}
	if data, err := os.ReadFile(path); err == nil {
		if err := json.Unmarshal(data, &v); err != nil {
			c.t.Fatal(err)
		}
	}
	change(v)
	data, _ := json.Marshal(v)
	if err := os.WriteFile(path, data, 0o644); err != nil {
		c.t.Fatal(err)
	}
}

// install copies the marketplace's copy of id into the cache as version,
// and records it.
func (c *pluginsClaude) install(dir, id, version string) error {
	name, market, _ := strings.Cut(id, "@")
	src := filepath.Join(dir, "plugins", "marketplaces", market, "plugins", name)
	dst := filepath.Join(dir, "plugins", "cache", market, name, version)
	os.RemoveAll(dst)
	if err := os.CopyFS(dst, os.DirFS(src)); err != nil {
		return err
	}
	c.edit(filepath.Join(dir, "plugins", "installed_plugins.json"), func(v map[string]any) {
		v["version"] = 2
		object(v, "plugins")[id] = []any{map[string]any{"scope": "user", "installPath": dst, "version": version, "gitCommitSha": "0123"}}
	})
	return nil
}

// marketPlugin puts a plugin into a marketplace's clone, with a skill
// whose text is body.
func marketPlugin(f *fixture, dir, market, name, version, body string) {
	clone := filepath.Join(dir, "plugins", "marketplaces", market)
	f.write(filepath.Join(clone, "plugins", name, ".claude-plugin", "plugin.json"), `{"name": "`+name+`", "version": "`+version+`"}`, 0o644)
	f.write(filepath.Join(clone, "plugins", name, "skills", name, "SKILL.md"), body, 0o644)
	manifest := filepath.Join(clone, ".claude-plugin", "marketplace.json")
	m := map[string]any{"name": market}
	if data, err := os.ReadFile(manifest); err == nil {
		json.Unmarshal(data, &m)
	}
	list, _ := m["plugins"].([]any)
	list = slices.DeleteFunc(list, func(e any) bool { return e.(map[string]any)["name"] == name })
	m["plugins"] = append(list, map[string]any{"name": name, "source": "./plugins/" + name})
	data, _ := json.Marshal(m)
	f.write(manifest, string(data), 0o644)
	known := filepath.Join(dir, "plugins", "known_marketplaces.json")
	k := map[string]any{}
	if data, err := os.ReadFile(known); err == nil {
		json.Unmarshal(data, &k)
	}
	k[market] = map[string]any{"source": map[string]any{"source": "github", "repo": "me/" + market}, "installLocation": clone}
	data, _ = json.Marshal(k)
	f.write(known, string(data), 0o644)
}

// pluginsFixture has the profile work with plugins from the marketplace
// mine, each installed from the clone as it is now:
//   - tidy, on, which nothing changes;
//   - fixer, off, and lint, with no enabledPlugins entry: the clone's
//     files change after install, under the same version;
//   - bump, on, whose marketplace gives a new version after install;
//   - follows, from a repository of its own followed at its branch, and
//     odd, from a marketplace not in known_marketplaces.json (as Claude
//     Code's plugin directory is): neither can be compared;
//   - gone, which its marketplace no longer lists;
//   - a plugin synced from the account and one installed for a project.
func pluginsFixture(t *testing.T) (*fixture, *pluginsClaude, string) {
	t.Helper()
	f := newFixture(t)
	f.profile("default", "me@example.com")
	work := f.profile("work", "w@example.com")
	c := &pluginsClaude{t: t}
	f.d.Run = c.run
	for _, name := range []string{"tidy", "fixer", "lint", "bump"} {
		marketPlugin(f, work, "mine", name, "1.0.0", name+" v1\n")
		if err := c.install(work, name+"@mine", "1.0.0"); err != nil {
			t.Fatal(err)
		}
	}
	c.edit(filepath.Join(work, "plugins", "installed_plugins.json"), func(v map[string]any) {
		object(v, "plugins")["data@synced"] = []any{map[string]any{"scope": "user", "installPath": "/nowhere", "version": "1"}}
		object(v, "plugins")["proj@mine"] = []any{map[string]any{"scope": "project", "projectPath": "/work/repo", "installPath": "/nowhere", "version": "1"}}
		object(v, "plugins")["follows@mine"] = []any{map[string]any{"scope": "user", "installPath": "/nowhere", "version": "2.0.0", "gitCommitSha": "cccc"}}
		object(v, "plugins")["odd@elsewhere"] = []any{map[string]any{"scope": "user", "installPath": "/nowhere", "version": "1"}}
		object(v, "plugins")["gone@mine"] = []any{map[string]any{"scope": "user", "installPath": "/nowhere", "version": "1"}}
	})
	c.edit(filepath.Join(work, "plugins", "marketplaces", "mine", ".claude-plugin", "marketplace.json"), func(v map[string]any) {
		v["plugins"] = append(v["plugins"].([]any), map[string]any{"name": "follows", "source": map[string]any{"source": "url", "url": "https://example.com/follows.git"}})
	})
	f.write(filepath.Join(work, "settings.json"), "{\n  \"model\": \"opus\",\n  \"enabledPlugins\": {\n    \"tidy@mine\": true,\n    \"fixer@mine\": false,\n    \"bump@mine\": true\n  }\n}\n", 0o644)
	marketPlugin(f, work, "mine", "fixer", "1.0.0", "fixer v1, mended\n")
	marketPlugin(f, work, "mine", "lint", "1.0.0", "lint v1, mended\n")
	marketPlugin(f, work, "mine", "bump", "1.1.0", "bump v1.1\n")
	c.calls = nil
	return f, c, work
}

func TestPluginsUpdate(t *testing.T) {
	f, c, work := pluginsFixture(t)
	settings, _ := os.ReadFile(filepath.Join(work, "settings.json"))
	if code := f.run("claude-profile", "plugins", "update"); code != exitOK {
		t.Fatalf("exit %d: %s%s", code, f.out, f.errb)
	}
	want := "work: bump@mine 1.0.0 -> 1.1.0\n" +
		"work: fixer@mine 1.0.0 reinstalled (same version, new content)\n" +
		"work: lint@mine 1.0.0 reinstalled (same version, new content)\n"
	if f.out.String() != want {
		t.Errorf("stdout:\n%s\nwant:\n%s", f.out, want)
	}
	if f.errb.Len() != 0 {
		t.Errorf("stderr: %s", f.errb)
	}
	// The default profile, reserved for Claude Desktop, is not touched; the
	// synced and project plugins are not updated. claude plugin update runs
	// only for a new version (bump) and a copy that cannot be compared
	// (follows, odd); not for one the marketplace no longer lists (gone), nor
	// for one that is the marketplace's (tidy).
	wantCalls := []string{
		".claude-work: plugin marketplace update",
		".claude-work: plugin update bump@mine --scope user",
		".claude-work: plugin uninstall fixer@mine --scope user --keep-data",
		".claude-work: plugin install fixer@mine --scope user",
		".claude-work: plugin update follows@mine --scope user",
		".claude-work: plugin uninstall lint@mine --scope user --keep-data",
		".claude-work: plugin install lint@mine --scope user",
		".claude-work: plugin update odd@elsewhere --scope user",
	}
	if !slices.Equal(c.calls, wantCalls) {
		t.Errorf("calls:\n%s\nwant:\n%s", strings.Join(c.calls, "\n"), strings.Join(wantCalls, "\n"))
	}
	// On and off as they were: fixer off, lint with no entry, and the file
	// as it was, byte for byte.
	if now, _ := os.ReadFile(filepath.Join(work, "settings.json")); string(now) != string(settings) {
		t.Errorf("settings.json is now %s, was %s", now, settings)
	}
	// The copies are the marketplace's now.
	for _, name := range []string{"fixer", "lint"} {
		data, err := os.ReadFile(filepath.Join(work, "plugins", "cache", "mine", name, "1.0.0", "skills", name, "SKILL.md"))
		if err != nil || string(data) != name+" v1, mended\n" {
			t.Errorf("%s's copy: %q, %v", name, data, err)
		}
	}
	// Again: nothing to do.
	c.calls = nil
	if code := f.run("claude-profile", "plugins", "update"); code != exitOK || f.out.Len() != 0 {
		t.Errorf("again: exit %d: %s%s", code, f.out, f.errb)
	}
	if want := []string{".claude-work: plugin marketplace update", ".claude-work: plugin update follows@mine --scope user", ".claude-work: plugin update odd@elsewhere --scope user"}; !slices.Equal(c.calls, want) {
		t.Errorf("again: %q, want %q", c.calls, want)
	}
}

// Each claude runs in the profile, without the calling session's
// variables.
func TestPluginsUpdateEnvironment(t *testing.T) {
	f, c, work := pluginsFixture(t)
	f.d.Env["CLAUDECODE"] = "1"
	f.d.Env["CLAUDE_CODE_ENTRYPOINT"] = "cli"
	f.d.Env["CLAUDE_CONFIG_DIR"] = "/elsewhere"
	f.d.Env["XDG_STATE_HOME"] = filepath.Join(f.root, "state")
	if code := f.run("claude-profile", "plugins", "update", "work"); code != exitOK {
		t.Fatalf("exit %d: %s%s", code, f.out, f.errb)
	}
	// The lock is under HOME whatever XDG_STATE_HOME says: the timer's
	// environment and a shell's may differ in it.
	if _, err := os.Stat(filepath.Join(f.home, ".local", "state", "claude-profile", "plugins-update.lock")); err != nil {
		t.Errorf("lock: %v", err)
	}
	for i, e := range c.envs {
		if e["CLAUDE_CONFIG_DIR"] != work || e["CLAUDECODE"] != "" || e["CLAUDE_CODE_ENTRYPOINT"] != "" || e["HOME"] != f.home {
			t.Errorf("%s: environment %v", c.calls[i], e)
		}
	}
}

func TestPluginsUpdateVerbose(t *testing.T) {
	f, _, _ := pluginsFixture(t)
	if code := f.run("claude-profile", "plugins", "update", "-v"); code != exitOK {
		t.Fatalf("exit %d: %s%s", code, f.out, f.errb)
	}
	for _, want := range []string{
		"work: bump@mine 1.0.0 -> 1.1.0\n",
		"work: tidy@mine 1.0.0 unchanged\n",
		"work: follows@mine 2.0.0: content not compared (its source (url) is outside the marketplace and names no commit)\n",
		"work: odd@elsewhere 1: content not compared (its marketplace elsewhere is not in known_marketplaces.json)\n",
		"work: gone@mine skipped: its marketplace no longer lists it, so claude plugin update cannot update it\n",
		"work: data@synced skipped: synced from the claude.ai account, which Claude Code updates itself\n",
		"work: proj@mine skipped: installed in project scope in /work/repo, which this does not update\n",
		"work: fixer@mine 1.0.0 reinstalled (same version, new content)\n",
	} {
		if !strings.Contains(f.out.String(), want) {
			t.Errorf("stdout lacks %q:\n%s", want, f.out)
		}
	}
}

// --dry-run runs no claude and changes nothing: it compares with the
// marketplaces as they were last fetched.
func TestPluginsUpdateDryRun(t *testing.T) {
	f, c, work := pluginsFixture(t)
	marketPlugin(f, work, "mine", "bump", "1.2.0", "bump v1.2\n")
	before := snapshot(t, work)
	if code := f.run("claude-profile", "plugins", "update", "--dry-run"); code != exitOK {
		t.Fatalf("exit %d: %s%s", code, f.out, f.errb)
	}
	if len(c.calls) != 0 {
		t.Errorf("dry run ran %q", c.calls)
	}
	for _, want := range []string{
		"work: bump@mine 1.0.0 -> 1.2.0 (would be updated)\n",
		"work: fixer@mine would be reinstalled (same version, new content: changed: skills/fixer/SKILL.md)\n",
		"work: lint@mine would be reinstalled",
	} {
		if !strings.Contains(f.out.String(), want) {
			t.Errorf("stdout lacks %q:\n%s", want, f.out)
		}
	}
	if strings.Contains(f.out.String(), "tidy") {
		t.Errorf("an unchanged plugin is listed:\n%s", f.out)
	}
	if after := snapshot(t, work); !slices.Equal(before, after) {
		t.Errorf("dry run changed the profile")
	}
	if _, err := os.Stat(filepath.Join(f.home, ".local", "state", "claude-profile", "plugins-update.lock")); err == nil {
		t.Errorf("dry run made the lock file")
	}

	// It runs no claude, so it needs none; a copy that cannot be compared
	// is one claude plugin update would check, with no version guessed.
	os.Remove(filepath.Join(f.bin, "claude"))
	if code := f.run("claude-profile", "plugins", "update", "--dry-run", "-v"); code != exitOK {
		t.Fatalf("without claude: exit %d: %s%s", code, f.out, f.errb)
	}
	if want := "work: follows@mine 2.0.0 would be checked by claude plugin update (content not compared: its source (url) is outside the marketplace and names no commit)\n"; !strings.Contains(f.out.String(), want) {
		t.Errorf("stdout lacks %q:\n%s", want, f.out)
	}
	// A real run does need it.
	if code := f.run("claude-profile", "plugins", "update"); code == exitOK {
		t.Errorf("without claude: exit %d", code)
	}
}

func snapshot(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	filepath.WalkDir(dir, func(path string, e fs.DirEntry, err error) error {
		if err == nil && !e.IsDir() {
			data, _ := os.ReadFile(path)
			out = append(out, path+"="+string(data))
		}
		return nil
	})
	return out
}

// One profile's failure is said, the rest go on, and the status is 1.
func TestPluginsUpdateFailures(t *testing.T) {
	f, c, _ := pluginsFixture(t)
	other := f.profile("other", "o@example.com")
	marketPlugin(f, other, "mine", "tidy", "1.0.0", "tidy v1\n")
	c.install(other, "tidy@mine", "1.0.0")
	marketPlugin(f, other, "mine", "tidy", "1.0.0", "tidy v1, mended\n")
	c.calls = nil
	c.fail = []string{"plugin marketplace update", "plugin update bump@mine"}
	if code := f.run("claude-profile", "plugins", "update"); code != exitFail {
		t.Fatalf("exit %d, want %d: %s%s", code, exitFail, f.out, f.errb)
	}
	for _, want := range []string{
		"claude-profile: other: marketplaces not all refreshed: claude plugin marketplace update: exit status 1: the last line of the error\n",
		"claude-profile: work: bump@mine: claude plugin update bump@mine --scope user: exit status 1: the last line of the error\n",
	} {
		if !strings.Contains(f.errb.String(), want) {
			t.Errorf("stderr lacks %q:\n%s", want, f.errb)
		}
	}
	for _, want := range []string{"other: tidy@mine 1.0.0 reinstalled", "work: fixer@mine 1.0.0 reinstalled"} {
		if !strings.Contains(f.out.String(), want) {
			t.Errorf("stdout lacks %q:\n%s", want, f.out)
		}
	}
}

// A plugin uninstalled and then not installed again is said loudly, with
// the command that installs it.
func TestPluginsUpdateInstallFails(t *testing.T) {
	f, c, work := pluginsFixture(t)
	c.fail = []string{"plugin install fixer@mine"}
	if code := f.run("claude-profile", "plugins", "update", "work"); code != exitFail {
		t.Fatalf("exit %d: %s%s", code, f.out, f.errb)
	}
	want := "fixer@mine: UNINSTALLED and not installed again: claude plugin install fixer@mine --scope user: exit status 1: the last line of the error; the next run tries again, or install it with: CLAUDE_CONFIG_DIR=" + work + " claude plugin install fixer@mine --scope user"
	if !strings.Contains(f.errb.String(), want) {
		t.Errorf("stderr lacks %q:\n%s", want, f.errb)
	}
}

// The profile reserved for Claude Desktop is refused by name, as apply
// refuses it; a profile whose plugins are another's is left.
func TestPluginsUpdateRefusals(t *testing.T) {
	f, c, work := pluginsFixture(t)
	if code := f.run("claude-profile", "plugins", "update", "default"); code != exitUsage || !strings.Contains(f.errb.String(), "reserved for Claude Desktop") {
		t.Errorf("default: exit %d: %s", code, f.errb)
	}
	if code := f.run("claude-profile", "plugins"); code != exitUsage {
		t.Errorf("no subcommand: exit %d", code)
	}
	if code := f.run("claude-profile", "plugins", "update", "nosuch"); code != exitUsage {
		t.Errorf("no such profile: exit %d", code)
	}
	linked := f.profile("linked", "l@example.com")
	if err := os.Symlink(filepath.Join(work, "plugins"), filepath.Join(linked, "plugins")); err != nil {
		t.Fatal(err)
	}
	c.calls = nil
	if code := f.run("claude-profile", "plugins", "update", "linked"); code != exitOK {
		t.Errorf("linked: exit %d: %s", code, f.errb)
	}
	if len(c.calls) != 0 || !strings.Contains(f.errb.String(), "plugins not updated: "+filepath.Join(linked, "plugins")+" is a link") {
		t.Errorf("linked: calls %q, stderr %s", c.calls, f.errb)
	}
}

// A copy that still differs after the reinstall is a failure, not a
// reinstall every hour without a word.
func TestPluginsUpdateStillDiffers(t *testing.T) {
	f, c, work := pluginsFixture(t)
	f.d.Run = func(argv, env []string, stdin io.Reader, stdout, stderr io.Writer) error {
		err := c.run(argv, env, stdin, stdout, stderr)
		if len(argv) > 2 && argv[2] == "install" {
			f.write(filepath.Join(work, "plugins", "cache", "mine", "lint", "1.0.0", "generated.json"), "{}", 0o644)
		}
		return err
	}
	if code := f.run("claude-profile", "plugins", "update", "work"); code != exitFail {
		t.Fatalf("exit %d: %s%s", code, f.out, f.errb)
	}
	if want := "lint@mine: reinstalled, but its copy still differs from the marketplace's (removed: generated.json); it is not reinstalled again until the marketplace's copy changes"; !strings.Contains(f.errb.String(), want) {
		t.Errorf("stderr lacks %q:\n%s", want, f.errb)
	}

	// The next run (the timer's: no profile named) leaves it, says so,
	// and does not fail.
	c.calls = nil
	if code := f.run("claude-profile", "plugins", "update"); code != exitOK {
		t.Fatalf("again: exit %d: %s%s", code, f.out, f.errb)
	}
	if slices.ContainsFunc(c.calls, func(call string) bool { return strings.Contains(call, "lint@mine") }) {
		t.Errorf("reinstalled again: %q", c.calls)
	}
	if want := "claude-profile: work: lint@mine: not reinstalled: reinstalling it failed at "; !strings.Contains(f.errb.String(), want) ||
		!strings.Contains(f.errb.String(), "(its copy still differed from the marketplace's: removed: generated.json); it is tried again when the marketplace's copy changes\n") {
		t.Errorf("stderr:\n%s", f.errb)
	}
	f.run("claude-profile", "doctor")
	if want := "note  profile work: plugin lint@mine is not reinstalled until its marketplace's copy changes: reinstalling it failed at "; !strings.Contains(f.out.String(), want) {
		t.Errorf("doctor lacks %q:\n%s", want, f.out)
	}

	// A run with the profile named, by hand, tries it again.
	c.calls = nil
	f.run("claude-profile", "plugins", "update", "work")
	if !slices.Contains(c.calls, ".claude-work: plugin uninstall lint@mine --scope user --keep-data") {
		t.Errorf("a named run did not try again: %q", c.calls)
	}

	// The marketplace's copy changes: it is tried again, and once it
	// works, forgotten.
	f.d.Run = c.run
	marketPlugin(f, work, "mine", "lint", "1.0.0", "lint v1, mended again\n")
	os.Remove(filepath.Join(work, "plugins", "cache", "mine", "lint", "1.0.0", "generated.json"))
	c.calls = nil
	if code := f.run("claude-profile", "plugins", "update"); code != exitOK || !strings.Contains(f.out.String(), "work: lint@mine 1.0.0 reinstalled") {
		t.Fatalf("changed: exit %d: %s%s", code, f.out, f.errb)
	}
	f.run("claude-profile", "doctor")
	if strings.Contains(f.out.String(), "lint@mine") {
		t.Errorf("doctor still notes it:\n%s", f.out)
	}
}

func TestRestoreEnabled(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	restore := func(path string, before []byte, existed bool, mode fs.FileMode) (string, error) {
		t.Helper()
		return restoreEnabled(path, "x@m", before, existed, mode)
	}
	read := func() string { data, _ := os.ReadFile(path); return string(data) }
	before := []byte("{\"a\": 1,\n \"enabledPlugins\": {\"x@m\": false}}\n")

	// The entry as install leaves it, all else as it was: the file as it
	// was, byte for byte, in its mode as it was (Claude Code wrote 0644).
	os.WriteFile(path, []byte(`{"a":1,"enabledPlugins":{"x@m":true}}`), 0o644)
	if left, err := restore(path, before, true, 0o600); err != nil || left != "" {
		t.Fatal(left, err)
	}
	if read() != string(before) {
		t.Errorf("not restored: %s", read())
	}
	if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("mode %v, %v", fi.Mode(), err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Errorf("left beside it: %v", entries)
	}

	// Something else changed too: only the entry is set, in the file as it
	// is now, its keys in their order, in its mode now.
	os.WriteFile(path, []byte(`{"b":2,"a":1,"enabledPlugins":{"y@m":true,"x@m":true,"z@m":false}}`), 0o640)
	os.Chmod(path, 0o640)
	if left, err := restore(path, before, true, 0o600); err != nil || left != "" {
		t.Fatal(left, err)
	}
	want := "{\n  \"b\": 2,\n  \"a\": 1,\n  \"enabledPlugins\": {\n    \"y@m\": true,\n    \"x@m\": false,\n    \"z@m\": false\n  }\n}"
	if read() != want {
		t.Errorf("patched:\n%s\nwant:\n%s", read(), want)
	}
	if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o640 {
		t.Errorf("patched mode %v", fi.Mode())
	}
	// Absent before: the entry goes, and an enabledPlugins left empty too.
	os.WriteFile(path, []byte("{\"b\": 2, \"enabledPlugins\": {\"x@m\": true}}\n"), 0o644)
	if left, err := restore(path, []byte(`{"a": 1}`), true, 0o644); err != nil || left != "" {
		t.Fatal(left, err)
	}
	if read() != "{\n  \"b\": 2\n}\n" {
		t.Errorf("entry removed:\n%s", read())
	}

	// A value install does not leave was set since: left, and said.
	for _, now := range []string{`{"enabledPlugins":{"x@m":false}}`, `{"a":1}`} {
		os.WriteFile(path, []byte(now), 0o644)
		left, err := restore(path, []byte(`{"enabledPlugins":{"x@m":true}}`), true, 0o644)
		if err != nil || !strings.Contains(left, "set since the reinstall began, and is left so (it was true)") || read() != now {
			t.Errorf("%s: left %q, %v, file %s", now, left, err, read())
		}
	}

	// A link is never written through.
	target := filepath.Join(dir, "elsewhere.json")
	os.WriteFile(target, []byte(`{"enabledPlugins":{"x@m":true}}`), 0o644)
	link := filepath.Join(dir, "linked.json")
	os.Symlink(target, link)
	if _, err := restore(link, before, true, 0o644); err == nil || !strings.Contains(err.Error(), "is a link") {
		t.Errorf("through a link: %v", err)
	}
	if now, _ := os.ReadFile(target); string(now) != `{"enabledPlugins":{"x@m":true}}` {
		t.Errorf("written through the link: %s", now)
	}
	os.Remove(link)
	os.Remove(target)

	// No file before: none after.
	os.WriteFile(path, []byte(`{"enabledPlugins":{"x@m":true}}`), 0o644)
	if _, err := restore(path, nil, false, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("settings.json made: %v", err)
	}
}

// A profile whose settings.json is a link (the base's, say) gets no
// reinstall, which would write it back: it is said, with no failure, and
// a new version still comes through claude plugin update.
func TestPluginsUpdateLinkedSettings(t *testing.T) {
	f, c, work := pluginsFixture(t)
	base := filepath.Join(f.root, "base-settings.json")
	settings := filepath.Join(work, "settings.json")
	data, _ := os.ReadFile(settings)
	f.write(base, string(data), 0o644)
	os.Remove(settings)
	if err := os.Symlink(base, settings); err != nil {
		t.Fatal(err)
	}
	if code := f.run("claude-profile", "plugins", "update", "work"); code != exitOK {
		t.Fatalf("exit %d: %s%s", code, f.out, f.errb)
	}
	if want := "claude-profile: work: fixer@mine: not reinstalled, though its copy differs from the marketplace's (changed: skills/fixer/SKILL.md): " + settings + " is a link, which this never writes through; reinstall it by hand\n"; !strings.Contains(f.errb.String(), want) {
		t.Errorf("stderr lacks %q:\n%s", want, f.errb)
	}
	if f.out.String() != "work: bump@mine 1.0.0 -> 1.1.0\n" {
		t.Errorf("stdout:\n%s", f.out)
	}
	if slices.ContainsFunc(c.calls, func(call string) bool { return strings.Contains(call, "uninstall") }) {
		t.Errorf("calls: %q", c.calls)
	}
	if now, _ := os.ReadFile(base); string(now) != string(data) {
		t.Errorf("the base's settings changed: %s", now)
	}
}

// A reinstall stopped between the uninstall and the install (the unit's
// timeout, Ctrl-C, or an install that failed) leaves its record, and the
// next run installs the plugin again and puts settings.json back.
func TestPluginsUpdateFinishesACutShortReinstall(t *testing.T) {
	f, c, work := pluginsFixture(t)
	settingsPath := filepath.Join(work, "settings.json")
	settings, _ := os.ReadFile(settingsPath)
	pending := filepath.Join(f.home, ".local", "state", "claude-profile", "plugins-update-pending")
	c.fail = []string{"plugin install fixer@mine"}
	if code := f.run("claude-profile", "plugins", "update", "work"); code != exitFail {
		t.Fatalf("exit %d: %s%s", code, f.out, f.errb)
	}
	records, _ := os.ReadDir(pending)
	if len(records) != 1 {
		t.Fatalf("records: %v", records)
	}
	if fi, _ := os.Stat(filepath.Join(pending, records[0].Name())); fi.Mode().Perm() != 0o600 {
		t.Errorf("record mode %v", fi.Mode())
	}
	if _, ok, _ := (&pluginUpdate{p: profileAt("work", work)}).installed("fixer@mine"); ok {
		t.Fatal("fixer@mine is installed after its install failed")
	}

	// doctor notes it.
	f.run("claude-profile", "doctor")
	if want := "note  profile work: plugin fixer@mine was uninstalled by a reinstall that was cut short; the next claude-profile plugins update installs it again (record " + pending; !strings.Contains(f.out.String(), want) {
		t.Errorf("doctor lacks %q:\n%s", want, f.out)
	}

	// A dry run says it, and changes nothing.
	if code := f.run("claude-profile", "plugins", "update", "--dry-run"); !strings.Contains(f.out.String(), "work: fixer@mine would be installed again: a reinstall was cut short\n") {
		t.Errorf("dry run: exit %d: %s%s", code, f.out, f.errb)
	}

	c.fail, c.calls = nil, nil
	// Any profile's record is finished, whichever profiles are named.
	f.profile("other", "o@example.com")
	if code := f.run("claude-profile", "plugins", "update", "other"); code != exitOK {
		t.Fatalf("again: exit %d: %s%s", code, f.out, f.errb)
	}
	if want := "work: fixer@mine reinstalled (a reinstall cut short is finished)\n"; f.out.String() != want {
		t.Errorf("stdout %q, want %q", f.out, want)
	}
	if want := []string{".claude-work: plugin install fixer@mine --scope user"}; !slices.Equal(c.calls, want) {
		t.Errorf("calls %q, want %q", c.calls, want)
	}
	if now, _ := os.ReadFile(settingsPath); string(now) != string(settings) {
		t.Errorf("settings.json is %s, was %s", now, settings)
	}
	if records, _ := os.ReadDir(pending); len(records) != 0 {
		t.Errorf("records left: %v", records)
	}

	// Stopped after the install: only settings.json is put back.
	// tidy was off before; install left it on.
	off := []byte(strings.Replace(string(settings), `"tidy@mine": true`, `"tidy@mine": false`, 1))
	rec := pendingReinstall{Profile: "work", Dir: work, ID: "tidy@mine", Settings: off, Existed: true, Mode: 0o644}
	w, err := load(f.d)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rec.save(w); err != nil {
		t.Fatal(err)
	}
	c.calls = nil
	if f.run("claude-profile", "plugins", "update", "--dry-run", "other"); !strings.Contains(f.out.String(), "work: tidy@mine: settings.json would be put back: a reinstall was cut short after the install\n") {
		t.Errorf("dry run after the install:\n%s", f.out)
	}
	if code := f.run("claude-profile", "plugins", "update", "other"); code != exitOK || len(c.calls) != 0 {
		t.Fatalf("after the install: exit %d, calls %q: %s%s", code, c.calls, f.out, f.errb)
	}
	if now, _ := os.ReadFile(settingsPath); string(now) != string(off) {
		t.Errorf("settings.json is %s, was %s", now, off)
	}
}

func profileAt(name, dir string) profile.Profile { return profile.Profile{Name: name, Dir: dir} }

// A record that can never be finished (the marketplace no longer lists
// the plugin, or has left known_marketplaces.json) is dropped once, with
// a failure, rather than failing every run.
func TestPluginsUpdateDropsAnUnfinishableRecord(t *testing.T) {
	f, c, work := pluginsFixture(t)
	w, err := load(f.d)
	if err != nil {
		t.Fatal(err)
	}
	pending := filepath.Join(f.home, ".local", "state", "claude-profile", "plugins-update-pending")
	for _, rec := range []pendingReinstall{
		{Profile: "work", Dir: work, ID: "dropped@mine", Known: true},
		{Profile: "work", Dir: work, ID: "left@away", Known: true},
		{Profile: "work", Dir: work, ID: "dir@anthropic-plugin-directory"},
	} {
		if _, err := rec.save(w); err != nil {
			t.Fatal(err)
		}
	}
	c.fail = []string{"plugin install dir@"}
	if code := f.run("claude-profile", "plugins", "update", "--dry-run"); code != exitFail {
		t.Errorf("dry run: exit %d", code)
	}
	if records, _ := os.ReadDir(pending); len(records) != 3 {
		t.Errorf("the dry run removed records: %v", records)
	}
	if code := f.run("claude-profile", "plugins", "update"); code != exitFail {
		t.Fatalf("exit %d: %s%s", code, f.out, f.errb)
	}
	for _, want := range []string{
		"dropped@mine: a reinstall was cut short after the uninstall, and its marketplace no longer lists it: it is not installed again, and its record ",
		"left@away: a reinstall was cut short after the uninstall, and its marketplace away has left known_marketplaces.json: it is not installed again",
		"dir@anthropic-plugin-directory: UNINSTALLED and not installed again",
	} {
		if !strings.Contains(f.errb.String(), want) {
			t.Errorf("stderr lacks %q:\n%s", want, f.errb)
		}
	}
	// The one Claude Code may still install (a marketplace it resolves
	// without known_marketplaces.json) stays, to be tried again.
	if records, _ := os.ReadDir(pending); len(records) != 1 {
		t.Errorf("records: %v", records)
	}
	c.fail = nil
	f.write(filepath.Join(work, "plugins", "marketplaces", "anthropic-plugin-directory", "plugins", "dir", "SKILL.md"), "dir", 0o644)
	if code := f.run("claude-profile", "plugins", "update"); code != exitOK || !strings.Contains(f.out.String(), "work: dir@anthropic-plugin-directory reinstalled (a reinstall cut short is finished)") {
		t.Errorf("again: exit %d: %s%s", code, f.out, f.errb)
	}
	if records, _ := os.ReadDir(pending); len(records) != 0 {
		t.Errorf("records: %v", records)
	}
}

// The memory of failed reinstalls: written as each entry changes, pruned of
// profiles and plugins that are gone, and, when it cannot be read, said
// and ignored.
func TestPluginsUpdateFailedMemory(t *testing.T) {
	f, c, work := pluginsFixture(t)
	path := filepath.Join(f.home, ".local", "state", "claude-profile", "plugins-update-failed.json")
	gone := filepath.Join(f.root, "gone")
	f.write(path, `{"`+gone+`": {"x@mine": {"offered": "files 1"}}, "`+work+`": {"nosuch@mine": {"offered": "files 2"}, "tidy@mine": {"offered": "files 3"}}}`, 0o600)
	if code := f.run("claude-profile", "plugins", "update"); code != exitOK {
		t.Fatalf("exit %d: %s%s", code, f.out, f.errb)
	}
	var mem map[string]map[string]failedReinstall
	data, _ := os.ReadFile(path)
	if err := json.Unmarshal(data, &mem); err != nil {
		t.Fatal(err)
	}
	// tidy is the marketplace's now (forgotten); the others are gone.
	if len(mem) != 0 {
		t.Errorf("memory after the run: %s", data)
	}

	// Written as it changes: fixer's failed install is in the file before
	// the run goes on to the next plugin (follows).
	marketPlugin(f, work, "mine", "fixer", "1.0.0", "fixer v1, mended twice\n")
	c.fail = []string{"plugin install fixer@mine"}
	seen := false
	f.d.Run = func(argv, env []string, stdin io.Reader, stdout, stderr io.Writer) error {
		if strings.Join(argv[1:], " ") == "plugin update follows@mine --scope user" {
			data, _ := os.ReadFile(path)
			seen = strings.Contains(string(data), `"fixer@mine"`)
		}
		return c.run(argv, env, stdin, stdout, stderr)
	}
	f.run("claude-profile", "plugins", "update")
	if data, _ := os.ReadFile(path); !strings.Contains(string(data), `"fixer@mine"`) || !strings.Contains(string(data), "claude plugin install failed") {
		t.Errorf("memory: %s", data)
	}
	if !seen {
		t.Error("the memory was not written before the run went on")
	}

	// Corrupt: said, ignored, and written anew.
	f.d.Run = c.run
	c.fail = nil
	f.write(path, "{not json", 0o600)
	if code := f.run("claude-profile", "plugins", "update"); code != exitOK || !strings.Contains(f.errb.String(), "claude-profile: warning: "+path+": ") {
		t.Errorf("corrupt: exit %d: %s", code, f.errb)
	}
	f.run("claude-profile", "doctor")
	if strings.Contains(f.out.String(), "is ignored") {
		t.Errorf("doctor still finds it corrupt:\n%s", f.out)
	}
}

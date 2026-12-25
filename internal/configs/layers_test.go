package configs

import (
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/mithro/go-claude-profile/internal/config"
	"github.com/mithro/go-claude-profile/internal/layers"
)

// treeDir is the config directory of home.
func treeDir(home string) string { return filepath.Join(home, ".config", "claude-profile") }

// tree makes a config directory in home, which is a t.TempDir(): files maps
// a path under it to its content. It returns the *config.File that Load
// gives.
func tree(t *testing.T, home string, files map[string]string) *config.File {
	t.Helper()
	dir := treeDir(home)
	mkdir(t, dir)
	for path, content := range files {
		write(t, filepath.Join(dir, path), content)
	}
	cfg, err := config.Load(filepath.Join(dir, config.LocalFile), home)
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

// resolve is Resolve, which must work.
func resolve(t *testing.T, cfg *config.File, home, profile, configName string) *Expected {
	t.Helper()
	e, err := Resolve(cfg, home, profile, configName)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

// workFiles is a profile, work, with a config, base, and files of both.
func workFiles() map[string]string {
	return map[string]string{
		"config.local.json":                 `{"profiles": {"work": {"config": "base"}}, "configs": {"base": {"plugins": ["p@m"]}}}`,
		"configs/base/settings.base.json":   `{"model": "opus", "env": {"A": "1"}}`,
		"configs/base/settings.host.json":   `{"env": {"A": "2"}}`,
		"profiles/work/settings.local.json": `{"model": "sonnet"}`,
		"configs/base/claude.base.json": `{"mcpServers": {"playwright": {"type": "http", "url": "http://127.0.0.1:26271/mcp"},
			"gone": null}}`,
	}
}

// workProfile is workFiles resolved, with more files laid over them ("" for
// one that is not there), and work's directory holding settings.json and
// .claude.json ("" for none).
func workProfile(t *testing.T, more map[string]string, settings, global string) (*Expected, Dir) {
	t.Helper()
	home := newHome(t)
	files := workFiles()
	maps.Copy(files, more)
	maps.DeleteFunc(files, func(_, content string) bool { return content == "" })
	e := resolve(t, tree(t, home, files), home, "work", "")
	dir := Dir{Path: filepath.Join(home, ".claude-work"), GlobalJSON: filepath.Join(home, ".claude-work", ".claude.json")}
	mkdir(t, dir.Path)
	if settings != "" {
		write(t, filepath.Join(dir.Path, "settings.json"), settings)
	}
	if global != "" {
		write(t, dir.GlobalJSON, global)
	}
	return e, dir
}

// about is the differences of the kinds.
func about(t *testing.T, e *Expected, dir Dir, kinds ...string) []Difference {
	t.Helper()
	diffs, err := Diff(e, dir)
	if err != nil {
		t.Fatal(err)
	}
	return slices.DeleteFunc(diffs, func(d Difference) bool { return !slices.Contains(kinds, d.Kind) })
}

// noPlugins is workFiles' configuration with no plugin in it.
var noPlugins = map[string]string{"config.local.json": `{"profiles": {"work": {"config": "base"}}, "configs": {"base": {}}}`}

func TestResolveDefaultLists(t *testing.T) {
	home := newHome(t)
	cfg := tree(t, home, workFiles())
	e := resolve(t, cfg, home, "work", "")
	if want := object(t, `{"model": "sonnet", "env": {"A": "2"}, "enabledPlugins": {"p@m": true}}`); !reflect.DeepEqual(e.Settings.Values, want) {
		t.Errorf("Settings = %s, want %s", pretty(e.Settings.Values), pretty(want))
	}
	for source, path := range map[string][]string{
		"profiles/work/settings.local.json": {"model"},
		"configs/base/settings.host.json":   {"env", "A"},
		"config base: plugins":              {"enabledPlugins", "p@m"},
	} {
		if got := e.Settings.Source(path); got != source {
			t.Errorf("Source(%q) = %q, want %q", path, got, source)
		}
	}
	if want := object(t, `{"playwright": {"type": "http", "url": "http://127.0.0.1:26271/mcp"}, "gone": null}`); !reflect.DeepEqual(e.MCP, want) {
		t.Errorf("MCP = %v, want %v", e.MCP, want)
	}
	if got := e.Global.Source([]string{"mcpServers", "gone"}); got != "configs/base/claude.base.json" {
		t.Errorf("the source of a server is %q", got)
	}
	if e.Config != "base" || e.Unmanaged || !reflect.DeepEqual(e.Lists, cfg.ListsFor("work", "")) {
		t.Errorf("Config %q, Unmanaged %v, Lists %+v", e.Config, e.Unmanaged, e.Lists)
	}
}

// A listed file has the last word on what the config itself gives.
func TestResolveAFileOverTheConfigsOwnKeys(t *testing.T) {
	for text, want := range map[string]string{
		`{"enabledPlugins": {"p@m": false}}`:              `{"enabledPlugins": {"p@m": false, "q@m": true}, "syncClaudeAiPlugins": false}`,
		`{"enabledPlugins": {"p@m": null}}`:               `{"enabledPlugins": {"p@m": null, "q@m": true}, "syncClaudeAiPlugins": false}`,
		`{"enabledPlugins": null}`:                        `{"enabledPlugins": null, "syncClaudeAiPlugins": false}`,
		`{"syncClaudeAiPlugins": true, "theme": "light"}`: `{"enabledPlugins": {"p@m": true, "q@m": true}, "syncClaudeAiPlugins": true, "theme": "light"}`,
	} {
		home := newHome(t)
		e := resolve(t, tree(t, home, map[string]string{
			"config.local.json":            `{"configs": {"w": {"plugins": ["p@m", "q@m"], "claude_ai": {"synced_plugins": false}}}}`,
			"configs/w/settings.base.json": text,
		}), home, "work", "w")
		if !reflect.DeepEqual(e.Settings.Values, object(t, want)) {
			t.Errorf("%s: %s", text, pretty(e.Settings.Values))
		}
	}
}

func TestResolveBrokenLink(t *testing.T) {
	for _, file := range []string{"settings.host.json", "claude.host.json", "CLAUDE.md"} {
		home := newHome(t)
		files := workFiles()
		delete(files, "configs/base/"+file)
		cfg := tree(t, home, files)
		symlink(t, filepath.Join(home, "nowhere"), filepath.Join(treeDir(home), "configs", "base", file))
		_, err := Resolve(cfg, home, "work", "")
		if !errors.Is(err, layers.ErrBrokenLink) || !strings.Contains(err.Error(), "profile work: configs/base/"+file) {
			t.Errorf("%s: err = %v", file, err)
		}
	}
}

func TestResolveBadFiles(t *testing.T) {
	for file, text := range map[string]string{
		"configs/base/settings.host.json": `{"model": `,
		"configs/base/claude.host.json":   `{"userID": "x"}`,
	} {
		home := newHome(t)
		files := workFiles()
		files[file] = text
		if _, err := Resolve(tree(t, home, files), home, "work", ""); err == nil || !strings.Contains(err.Error(), "profile work: "+file) {
			t.Errorf("%s: err = %v, want it to name the profile and the file", file, err)
		}
	}
	// A file no list names is not read.
	home := newHome(t)
	files := workFiles()
	files["profiles/work/settings.json"] = `{"model": `
	resolve(t, tree(t, home, files), home, "work", "")
}

func TestResolveUnmanaged(t *testing.T) {
	home := newHome(t)
	write(t, filepath.Join(home, ".claude.json"), `{"hasCompletedOnboarding": true}`)
	e := resolve(t, tree(t, home, nil), home, "lone", "")
	if !e.Unmanaged {
		t.Fatal("a profile with no entry and no files is not Unmanaged")
	}
	// Whatever it holds, nothing is said of it and nothing changed in it.
	dir := profileWith(t, home, `{"mcpServers": {"mine": {"command": "x"}}}`)
	write(t, filepath.Join(dir.Path, "settings.json"), `{"model": `)
	write(t, filepath.Join(dir.Path, "CLAUDE.md"), "mine\n")
	before := snapshot(t, home)
	if diffs, err := Diff(e, dir); err != nil || len(diffs) != 0 {
		t.Errorf("Diff = %s, %v", show(diffs), err)
	}
	if changes, err := ApplyFiles(e, dir.Path, false); err != nil || len(changes) != 0 {
		t.Errorf("ApplyFiles = %s, %v", showChanges(changes), err)
	}
	if changes, err := ApplyGlobal(e, dir, false); err != nil || len(changes) != 0 {
		t.Errorf("ApplyGlobal = %s, %v", showChanges(changes), err)
	}
	if !reflect.DeepEqual(before, snapshot(t, home)) {
		t.Error("something was written")
	}
	// One file, of any kind, or a config, is enough.
	for _, file := range []string{"profiles/lone/settings.host.json", "configs/base/claude.base.json", "configs/base/CLAUDE.md"} {
		home := newHome(t)
		if e := resolve(t, tree(t, home, map[string]string{file: `{}`}), home, "lone", ""); e.Unmanaged {
			t.Errorf("Unmanaged with %s there", file)
		}
	}
	if e := resolve(t, tree(t, home, nil), home, "lone", "clean"); e.Unmanaged {
		t.Error("Unmanaged with the config clean")
	}
}

// A profile that has a config and nothing managed in settings.json may have
// any file there, a link or a broken one.
func TestNothingManagedInSettings(t *testing.T) {
	home := newHome(t)
	e := resolve(t, tree(t, home, nil), home, "work", "clean")
	dir := profileWith(t, home, `{}`)
	path := filepath.Join(dir.Path, "settings.json")
	for name, make := range map[string]func(){
		"broken":            func() { write(t, path, `{"model": `) },
		"a link":            func() { write(t, filepath.Join(home, "s.json"), `{}`); symlink(t, filepath.Join(home, "s.json"), path) },
		"a link to nowhere": func() { symlink(t, filepath.Join(home, "nowhere"), path) },
	} {
		remove(t, path)
		make()
		before := snapshot(t, dir.Path)
		if diffs, err := Diff(e, dir); err != nil || len(diffs) != 0 {
			t.Errorf("%s: Diff = %s, %v", name, show(diffs), err)
		}
		if changes, err := ApplyFiles(e, dir.Path, false); err != nil || len(changes) != 0 {
			t.Errorf("%s: ApplyFiles = %s, %v", name, showChanges(changes), err)
		}
		if !reflect.DeepEqual(before, snapshot(t, dir.Path)) {
			t.Errorf("%s: the profile was changed", name)
		}
	}
}

func TestResolveClaudeMDOnlyWhenThere(t *testing.T) {
	e, dir := workProfile(t, noPlugins, `{"model": "sonnet", "env": {"A": "2"}}`, "")
	if e.ClaudeMDManaged || e.HasClaudeMD {
		t.Errorf("no CLAUDE.md is there: managed %v, has %v", e.ClaudeMDManaged, e.HasClaudeMD)
	}
	path := filepath.Join(dir.Path, "CLAUDE.md")
	write(t, filepath.Join(dir.Path, "elsewhere.md"), "mine\n")
	for name, make := range map[string]func(){
		"a file":      func() { write(t, path, "mine\n") },
		"a link":      func() { symlink(t, "elsewhere.md", path) },
		"a directory": func() { mkdir(t, path) },
		"none":        func() {},
	} {
		remove(t, path)
		make()
		before := snapshot(t, dir.Path)
		if got := about(t, e, dir, KindClaudeMD); len(got) != 0 {
			t.Errorf("%s: %s", name, show(got))
		}
		if changes, err := ApplyFiles(e, dir.Path, false); err != nil || len(changes) != 0 {
			t.Errorf("%s: ApplyFiles = %s, %v", name, showChanges(changes), err)
		}
		if !reflect.DeepEqual(before, snapshot(t, dir.Path)) {
			t.Errorf("%s: the profile was changed", name)
		}
	}
}

func TestDiffNamesTheSource(t *testing.T) {
	e, dir := workProfile(t, map[string]string{
		"config.local.json":      noPlugins["config.local.json"],
		"configs/base/CLAUDE.md": "ours\n",
	}, `{"model": "x", "mine": 1, "env": {"A": "2"}}`, "")
	diffs := about(t, e, dir, KindSettings, KindClaudeMD, KindMCP)
	expect(t, diffs,
		Difference{Kind: KindSettings, Key: "model", What: "differs", Source: "profiles/work/settings.local.json",
			Have: []byte("\"x\"\n"), Want: []byte("\"sonnet\"\n")},
		Difference{Kind: KindClaudeMD, What: "missing", Source: "configs/base/CLAUDE.md", Want: []byte("ours\n")},
		Difference{Kind: KindMCP, Key: "playwright", What: "missing", Source: "configs/base/claude.base.json"})
	if got := diffs[0].Name(); got != "settings.json model" {
		t.Errorf("Name = %q", got)
	}
}

func TestDiffHidesEnv(t *testing.T) {
	e, dir := workProfile(t, noPlugins, `{"model": "sonnet", "env": {"A": "s3cret", "OWN": "s3cret"}}`, "")
	diffs := about(t, e, dir, KindSettings)
	expect(t, diffs, Difference{Kind: KindSettings, Key: "env.A", What: "differs", Source: "configs/base/settings.host.json"})
	if diffs[0].Have != nil || diffs[0].Want != nil {
		t.Errorf("a value of env is shown: %s", show(diffs))
	}
	changes, err := ApplyFiles(e, dir.Path, true)
	if err != nil || len(changes) != 1 {
		t.Fatalf("ApplyFiles = %s, %v", showChanges(changes), err)
	}
	for _, text := range [][]byte{changes[0].Have, changes[0].Want} {
		if strings.Contains(string(text), "s3cret") || !strings.Contains(string(text), `"OWN": "(not shown)"`) {
			t.Errorf("the change shows:\n%s", text)
		}
	}
}

func TestApplyFilesKeepsUnmanagedKeys(t *testing.T) {
	const old = `{"model": "x", "mine": 1.50, "env": {"OWN": "y"}}`
	e, dir := workProfile(t, noPlugins, old, "")
	path := filepath.Join(dir.Path, "settings.json")
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
	if changes, err := ApplyFiles(e, dir.Path, false); err != nil || !slices.Equal(changePaths(changes), []string{"settings.json"}) {
		t.Fatalf("ApplyFiles = %s, %v", showChanges(changes), err)
	}
	if got, want := object(t, read(t, path)), object(t, `{"model": "sonnet", "mine": 1.50, "env": {"A": "2", "OWN": "y"}}`); !reflect.DeepEqual(got, want) {
		t.Errorf("settings.json = %s", pretty(got))
	}
	if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("mode: %v, %v", fi.Mode(), err)
	}
	if got := read(t, path+".before-apply"); got != old {
		t.Errorf("settings.json.before-apply = %s", got)
	}
	if changes, err := ApplyFiles(e, dir.Path, false); err != nil || len(changes) != 0 {
		t.Errorf("a second run changes: %s, %v", showChanges(changes), err)
	}
}

// A second pass in the same run leaves the file the first one kept.
func TestReapplyKeepsTheFirstOldFile(t *testing.T) {
	e, dir := workProfile(t, noPlugins, `{"model": "first"}`, "")
	path := filepath.Join(dir.Path, "settings.json")
	if _, err := ApplyFiles(e, dir.Path, false); err != nil {
		t.Fatal(err)
	}
	write(t, path, `{"model": "second"}`)
	changes, err := Reapply(e, dir.Path)
	if err != nil || len(changes) != 1 || changes[0].What != "replaced" {
		t.Errorf("Reapply = %s, %v", showChanges(changes), err)
	}
	if got := read(t, path+".before-apply"); got != `{"model": "first"}` {
		t.Errorf("settings.json.before-apply = %s", got)
	}
}

// What a link led to is copied, unmanaged keys and mode and all: it can hold
// tokens.
func TestApplyFilesCopiesWhatALinkLeadsTo(t *testing.T) {
	e, dir := workProfile(t, noPlugins, "", "")
	path, target := filepath.Join(dir.Path, "settings.json"), filepath.Join(filepath.Dir(dir.Path), "shared.json")
	write(t, target, `{"mine": 1, "env": {"TOKEN": "x"}}`)
	if err := os.Chmod(target, 0o400); err != nil {
		t.Fatal(err)
	}
	symlink(t, target, path)
	if _, err := ApplyFiles(e, dir.Path, false); err != nil {
		t.Fatal(err)
	}
	if got, want := object(t, read(t, path)), object(t, `{"model": "sonnet", "mine": 1, "env": {"A": "2", "TOKEN": "x"}}`); !reflect.DeepEqual(got, want) {
		t.Errorf("settings.json = %s", pretty(got))
	}
	if fi, err := os.Lstat(path); err != nil || fi.Mode() != 0o600 {
		t.Errorf("mode: %v, %v; want a file of its own, for its owner only", fi.Mode(), err)
	}
}

func TestApplyFilesNull(t *testing.T) {
	e, dir := workProfile(t, map[string]string{
		"config.local.json":                 noPlugins["config.local.json"],
		"configs/base/settings.base.json":   `{"cleanupPeriodDays": null}`,
		"configs/base/settings.host.json":   "",
		"profiles/work/settings.local.json": "",
	}, `{"cleanupPeriodDays": 30, "mine": 1}`, "")
	expect(t, about(t, e, dir, KindSettings), Difference{Kind: KindSettings, Key: "cleanupPeriodDays",
		What: "present, and must be absent", Source: "configs/base/settings.base.json", Have: []byte("30\n")})
	if _, err := ApplyFiles(e, dir.Path, false); err != nil {
		t.Fatal(err)
	}
	if got := object(t, read(t, filepath.Join(dir.Path, "settings.json"))); !reflect.DeepEqual(got, object(t, `{"mine": 1}`)) {
		t.Errorf("settings.json = %s", pretty(got))
	}
	expect(t, about(t, e, dir, KindSettings))
}

// The steps after settings.json are done, and the error is given at the end.
func TestApplyFilesChangedUnder(t *testing.T) {
	defer func() { BeforeSettingsRename = func() {} }()
	for name, old := range map[string]string{"a file": `{"model": "x"}`, "no file": ""} {
		e, dir := workProfile(t, map[string]string{
			"config.local.json":      `{"profiles": {"work": {"config": "base"}}, "configs": {"base": {"links": {"skills": "/", "agents": "/"}}}}`,
			"configs/base/CLAUDE.md": "Be brief.\n",
		}, old, "")
		path := filepath.Join(dir.Path, "settings.json")
		mkdir(t, filepath.Join(dir.Path, "agents")) // in the link's way
		const theirs = `{"model": "x", "theirs": true}`
		BeforeSettingsRename = func() { write(t, path, theirs) }
		changes, err := ApplyFiles(e, dir.Path, false)
		if !errors.Is(err, ErrChangedUnder) || !errors.Is(err, ErrInTheWay) || !slices.Equal(changePaths(changes), []string{"CLAUDE.md", "skills"}) {
			t.Errorf("%s: ApplyFiles = %s, %v", name, showChanges(changes), err)
		}
		if got := read(t, path); got != theirs {
			t.Errorf("%s: settings.json = %s", name, got)
		}
		var names []string
		entries, _ := os.ReadDir(dir.Path)
		for _, entry := range entries {
			names = append(names, entry.Name())
		}
		if want := []string{"CLAUDE.md", "agents", "settings.json", "skills"}; !slices.Equal(names, want) {
			t.Errorf("%s: the profile holds %q, want %q", name, names, want)
		}
		if err := os.Remove(filepath.Join(dir.Path, "agents")); err != nil {
			t.Fatal(err)
		}
		// And then it works, on what is there now.
		BeforeSettingsRename = func() {}
		if _, err := ApplyFiles(e, dir.Path, false); err != nil {
			t.Fatal(err)
		}
		if got := object(t, read(t, path)); got["model"] != "sonnet" || got["theirs"] != true {
			t.Errorf("%s: again: %s", name, pretty(got))
		}
	}
}

func TestDiffMCPMustBeAbsent(t *testing.T) {
	const playwright = `"playwright": {"type": "http", "url": "http://127.0.0.1:26271/mcp"}`
	e, dir := workProfile(t, noPlugins, "", `{"mcpServers": {`+playwright+`, "gone": {"command": "s3cret"}}}`)
	for _, exact := range []bool{false, true} {
		e.Exact = exact
		diffs := about(t, e, dir, KindMCP, KindExtraMCP)
		expect(t, diffs, Difference{Kind: KindMCP, Key: "gone", What: "present, and must be absent", Source: "configs/base/claude.base.json"})
		if !diffs[0].Mismatch() {
			t.Error("not a mismatch")
		}
	}
	write(t, dir.GlobalJSON, `{"mcpServers": {`+playwright+`}}`)
	expect(t, about(t, e, dir, KindMCP, KindExtraMCP))
}

func TestConnectorAllowedButDenied(t *testing.T) {
	e, dir := claudeAIProfile(t, `{"connectors": ["Gmail"]}`, "",
		`{"mine": 1, "deniedMcpServers": [{"serverName": "claude.ai Gmail"}, {"serverName": "web"}]}`, "")
	got, err := e.ForProfile(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	diffs := about(t, got, dir, KindSettings, KindConnector)
	expect(t, diffs, Difference{Kind: KindConnector, Key: "Gmail", What: "denied, and the config allows it"})
	if !diffs[0].Mismatch() {
		t.Error("not a mismatch")
	}
	if _, err := ApplyFiles(got, dir.Path, false); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir.Path, "settings.json")
	if have := object(t, read(t, path)); !reflect.DeepEqual(have, object(t, `{"mine": 1, "deniedMcpServers": [{"serverName": "web"}]}`)) {
		t.Errorf("settings.json = %s", pretty(have))
	}
	expect(t, about(t, got, dir, KindSettings, KindConnector))

	// The only entry: the key goes with it.
	write(t, path, `{"deniedMcpServers": [{"serverName": "claude.ai Gmail"}]}`)
	if _, err := ApplyFiles(got, dir.Path, false); err != nil {
		t.Fatal(err)
	}
	if text := read(t, path); text != "{}\n" {
		t.Errorf("settings.json = %s", text)
	}
}

// A connector that a listed file denies stays denied, whatever the config
// allows: apply does not put it in and take it out in turn.
func TestConnectorAFileDenies(t *testing.T) {
	e, dir := claudeAIProfile(t, `{"connectors": ["Gmail"]}`, `{"deniedMcpServers": [{"serverName": "claude.ai Gmail"}]}`, "", "")
	got, err := e.ForProfile(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ApplyFiles(got, dir.Path, false); err != nil {
		t.Fatal(err)
	}
	expect(t, about(t, got, dir, KindSettings, KindConnector))
	if changes, err := ApplyFiles(got, dir.Path, false); err != nil || len(changes) != 0 {
		t.Errorf("a second run changes: %s, %v", showChanges(changes), err)
	}
}

// Text after the object is not something to drop without a word: the file
// is one that is no JSON object, which doctor says and apply does not touch.
func TestSettingsWithTextAfterTheObject(t *testing.T) {
	for _, after := range []string{`{"theme": "dark"}`, `}`, `junk`} {
		content := `{"model": "sonnet"} ` + after
		e, dir := workProfile(t, noPlugins, content, "")
		path := filepath.Join(dir.Path, "settings.json")
		if _, err := readObject(path); !errors.Is(err, errNotObject) {
			t.Errorf("%s: readObject: %v, want errNotObject", content, err)
		}
		if got := about(t, e, dir, KindSettings); len(got) != 1 || got[0].Key != "(the file)" {
			t.Errorf("%s: Diff: %s", content, show(got))
		}
		changes, err := ApplyFiles(e, dir.Path, false)
		if !errors.Is(err, ErrSettingsUnusable) || len(changes) != 0 {
			t.Errorf("%s: ApplyFiles: %s, %v", content, showChanges(changes), err)
		}
		if got := read(t, path); got != content {
			t.Errorf("%s: the file is now %q", content, got)
		}
		if _, err := os.Lstat(path + ".before-apply"); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s: a copy was kept: %v", content, err)
		}
	}
	// Space after it is nothing.
	e, dir := workProfile(t, noPlugins, "{\"model\": \"sonnet\"} \n\n", "")
	if got := about(t, e, dir, KindSettings); len(got) == 0 || got[0].Key == "(the file)" {
		t.Errorf("space after the object: %s", show(got))
	}
}

// A new settings.json that holds env values is its owner's only: one may be
// a token. Any other new one is as Claude Code writes its own.
func TestNewSettingsMode(t *testing.T) {
	for name, tc := range map[string]struct {
		env  string
		want os.FileMode
	}{
		"env":          {`{"model": "opus", "env": {"A": "1"}}`, 0o600},
		"no env":       {`{"model": "opus"}`, 0o644},
		"no env entry": {`{"model": "opus", "env": {}}`, 0o644},
	} {
		t.Run(name, func(t *testing.T) {
			e, dir := workProfile(t, map[string]string{
				"config.local.json":               noPlugins["config.local.json"],
				"configs/base/settings.base.json": tc.env,
				"configs/base/settings.host.json": "",
			}, "", "")
			if _, err := ApplyFiles(e, dir.Path, false); err != nil {
				t.Fatal(err)
			}
			if fi, err := os.Stat(filepath.Join(dir.Path, "settings.json")); err != nil || fi.Mode().Perm() != tc.want {
				t.Errorf("settings.json: %v, %v; want mode %o", fi.Mode(), err, tc.want)
			}
		})
	}
}

// A difference of a managed key says which key it is, and what its drift is:
// that is what import goes by.
func TestDiffDrifts(t *testing.T) {
	e, dir := workProfile(t, map[string]string{
		"config.local.json":                 noPlugins["config.local.json"],
		"profiles/work/settings.local.json": "",
		"configs/base/settings.host.json":   "",
		"configs/base/settings.base.json":   `{"model": "opus", "env": {"a.b": "1"}, "permissions": {"allow": ["A"]}, "theme": null}`,
		"configs/base/claude.base.json":     `{"editorMode": "vim", "mcpServers": {"d.d": {"command": "x"}, "gone": null, "lost": {"command": "x"}}}`,
	}, `{"model": "sonnet", "theme": "dark"}`,
		`{"editorMode": "s", "mcpServers": {"d.d": {"command": "y"}, "gone": {}, "own": {}}}`)
	diffs, err := Diff(e, dir)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string][]string{}
	for _, d := range diffs {
		if d.Drift != "" {
			got[d.Kind+" "+d.Drift] = append(got[d.Kind+" "+d.Drift], strings.Join(d.Path, "/"))
		}
	}
	want := map[string][]string{
		"settings " + layers.Differs: {"model"},
		"settings " + layers.Missing: {"env/a.b"},
		"settings " + layers.Lacks:   {"permissions/allow"},
		"settings " + layers.Present: {"theme"},
		"global " + layers.Differs:   {"editorMode"},
		"mcp " + layers.Differs:      {"mcpServers/d.d"},
		"mcp " + layers.Present:      {"mcpServers/gone"},
		"mcp " + layers.Missing:      {"mcpServers/lost"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %q\nwant %q", got, want)
	}
}

// A settings.json that holds a managed env value is its owner's only, and so
// is the old one kept beside it, whatever mode it had: either may hold a
// token. Without one the mode is left as it is.
func TestApplySettingsTightensTheMode(t *testing.T) {
	const env, noEnv = `{"model": "opus", "env": {"A": "1"}}`, `{"model": "opus"}`
	for name, tc := range map[string]struct {
		files     string
		had, want os.FileMode
		note      string
	}{
		"group and others":   {env, 0o664, 0o600, "; its mode was 0664 and is now 0600, as what is written there may hold a token"},
		"others":             {env, 0o604, 0o600, "; its mode was 0604 and is now 0600, as what is written there may hold a token"},
		"the group":          {env, 0o640, 0o600, "; its mode was 0640 and is now 0600, as what is written there may hold a token"},
		"its owner's only":   {env, 0o600, 0o600, ""},
		"no env is managed":  {noEnv, 0o664, 0o664, ""},
		"no entry of an env": {`{"model": "opus", "env": {}}`, 0o664, 0o664, ""},
	} {
		t.Run(name, func(t *testing.T) {
			e, dir := workProfile(t, map[string]string{
				"config.local.json":               noPlugins["config.local.json"],
				"configs/base/settings.base.json": tc.files,
				"configs/base/settings.host.json": "",
			}, `{"model": "x", "env": {"OWN": "y"}}`, "")
			path := filepath.Join(dir.Path, "settings.json")
			if err := os.Chmod(path, tc.had); err != nil {
				t.Fatal(err)
			}
			mode := func(path string, want os.FileMode) {
				t.Helper()
				if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != want {
					t.Errorf("%s: %v, %v; want mode %04o", filepath.Base(path), fi, err, want)
				}
			}
			what := "replaced (the old one is settings.json.before-apply)" + tc.note
			// A dry run says it, and leaves the mode.
			if changes, err := ApplyFiles(e, dir.Path, true); err != nil || len(changes) != 1 || changes[0].What != what {
				t.Errorf("dry run: %s, %v; want %q", showChanges(changes), err, what)
			}
			mode(path, tc.had)
			if changes, err := ApplyFiles(e, dir.Path, false); err != nil || len(changes) != 1 || changes[0].What != what {
				t.Errorf("ApplyFiles = %s, %v; want %q", showChanges(changes), err, what)
			}
			mode(path, tc.want)
			mode(path+".before-apply", tc.want)
		})
	}
}

// The copy in place of a link is the profile's own: with a managed env value
// it is its owner's only, and what the link led to keeps its mode.
func TestApplySettingsTightensTheCopyOfALink(t *testing.T) {
	e, dir := workProfile(t, noPlugins, "", "")
	path, target := filepath.Join(dir.Path, "settings.json"), filepath.Join(filepath.Dir(dir.Path), "shared.json")
	write(t, target, `{"mine": 1}`)
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
	if _, err := ApplyFiles(e, dir.Path, false); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]os.FileMode{path: 0o600, target: 0o644} {
		if fi, err := os.Lstat(path); err != nil || fi.Mode().Perm() != want || !fi.Mode().IsRegular() {
			t.Errorf("%s: %v, %v; want mode %04o", path, fi, err, want)
		}
	}
}

// A settings.json that something else wrote meanwhile is left as it is, its
// mode too.
func TestApplySettingsLeavesTheModeOfAFileChangedUnderIt(t *testing.T) {
	e, dir := workProfile(t, noPlugins, `{"model": "x"}`, "")
	path := filepath.Join(dir.Path, "settings.json")
	BeforeSettingsRename = func() { write(t, path, `{"model": "another"}`) }
	defer func() { BeforeSettingsRename = func() {} }()
	if _, err := ApplyFiles(e, dir.Path, false); !errors.Is(err, ErrChangedUnder) {
		t.Fatalf("err = %v", err)
	}
	if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != 0o644 {
		t.Errorf("%v, %v", fi, err)
	}
}

// What apply does not change in settings.json comes back in the text it
// had: an escape that names half a character, a number as it is spelled, a
// key given twice inside a value nobody manages. That holds for the keys
// nobody manages, for the entries nobody manages of an object that is
// merged by entry, and for the members a set already had. Only the spacing
// changes.
func TestApplyKeepsTheTextOfWhatItDoesNotChange(t *testing.T) {
	home := newHome(t)
	e := resolve(t, tree(t, home, map[string]string{"configs/base/settings.base.json": `{"model": "opus", "kept": "same\u00e9",
		"env": {"MANAGED": "v", "SAME": 1.0}, "permissions": {"allow": ["A"]}, "sandbox": {"network": {"x": 1}}}`}), home, "work", "")
	dir := Dir{Path: filepath.Join(home, ".claude-work"), GlobalJSON: filepath.Join(home, ".claude-work", ".claude.json")}
	path := filepath.Join(dir.Path, "settings.json")
	write(t, path, `{"model": "sonnet", "odd": "a\ud800b", "big": 12345678901234567890, "f": 1.0, "e": 1E2, "z": -0.0,
		"esc": "\u00e9\/<\u2028", "kept": "same\u00E9",
		"nested": {"k": ["\udfff", 1.50], "twice": 1, "twice": 2},
		"env": {"MINE": "x\ud800y", "NUM": 2.50, "SAME": 1.00},
		"permissions": {"allow": ["Old\ud800", 3.0], "other": 2.0},
		"sandbox": {"mine": "\ud800", "network": {"x": 2}}}`)
	changes, err := ApplyFiles(e, dir.Path, false)
	if err != nil || len(changes) != 1 {
		t.Fatalf("ApplyFiles = %s, %v", showChanges(changes), err)
	}
	const want = `{
  "big": 12345678901234567890,
  "e": 1E2,
  "env": {
    "MANAGED": "v",
    "MINE": "x\ud800y",
    "NUM": 2.50,
    "SAME": 1.00
  },
  "esc": "\u00e9\/<\u2028",
  "f": 1.0,
  "kept": "same\u00E9",
  "model": "opus",
  "nested": {
    "k": [
      "\udfff",
      1.50
    ],
    "twice": 1,
    "twice": 2
  },
  "odd": "a\ud800b",
  "permissions": {
    "allow": [
      "Old\ud800",
      3.0,
      "A"
    ],
    "other": 2.0
  },
  "sandbox": {
    "mine": "\ud800",
    "network": {
      "x": 1
    }
  },
  "z": -0.0
}
`
	if got := read(t, path); got != want {
		t.Errorf("settings.json:\n got %s\nwant %s", got, want)
	}
	expect(t, about(t, e, dir, KindSettings))
	if changes, err := ApplyFiles(e, dir.Path, false); err != nil || len(changes) != 0 {
		t.Errorf("a second run changes: %s, %v", showChanges(changes), err)
	}
}

// A settings.json with a key twice at its top says two things: it is not
// replaced, like one that does not parse. doctor has the one difference,
// to mend by hand, and apply refuses, both naming the key.
func TestSettingsWithAKeyTwice(t *testing.T) {
	for content, key := range map[string]string{
		`{"model": "sonnet", "theme": "a", "theme": "b"}`: `"theme"`,
		`{"model": "opus", "model": "opus"}`:              `"model"`,
		// Two spellings of one name.
		`{"th\u0065me": 1, "theme": 1}`: `"theme"`,
	} {
		e, dir := workProfile(t, noPlugins, content, "")
		path := filepath.Join(dir.Path, "settings.json")
		got := about(t, e, dir, KindSettings)
		if len(got) != 1 || got[0].Key != "(the file)" || !got[0].ByHand || !strings.Contains(got[0].What, "twice: "+key) || !strings.Contains(got[0].What, "by hand") {
			t.Errorf("%s: Diff: %s", content, show(got))
		}
		for _, dryRun := range []bool{true, false} {
			changes, err := ApplyFiles(e, dir.Path, dryRun)
			if !errors.Is(err, ErrSettingsUnusable) || len(changes) != 0 || !strings.Contains(err.Error(), path) || !strings.Contains(err.Error(), "twice: "+key) {
				t.Errorf("%s, dry run %v: ApplyFiles: %s, %v", content, dryRun, showChanges(changes), err)
			}
		}
		if got := read(t, path); got != content {
			t.Errorf("%s: the file is now %q", content, got)
		}
		if _, err := os.Lstat(path + ".before-apply"); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s: a copy was kept: %v", content, err)
		}
		// The connectors are worked out all the same, for doctor to get
		// that far.
		if _, err := e.ForProfile(dir, nil); err != nil {
			t.Errorf("%s: ForProfile: %v", content, err)
		}
	}
}

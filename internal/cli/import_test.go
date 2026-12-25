package cli

import (
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

const (
	workLocal       = "profiles/work/settings.local.json"
	workGlobalLocal = "profiles/work/claude.local.json"
	baseSettings    = "configs/base/settings.base.json"
)

// importFixture is expectedFixture with what the profile work has itself.
func importFixture(t *testing.T, base, settings, global string) *fixture {
	t.Helper()
	f := expectedFixture(t, base, `{}`)
	f.write(filepath.Join(f.home, ".claude-work", "settings.json"), settings, 0o644)
	f.write(filepath.Join(f.home, ".claude-work", ".claude.json"), global, 0o600)
	return f
}

// imports runs import, which must end with the exit status code, and checks
// that no secret is printed.
func (f *fixture) imports(code int, args ...string) {
	f.t.Helper()
	if got := f.run("claude-profile", append([]string{"import"}, args...)...); got != code {
		f.t.Fatalf("import %q: exit %d, want %d: %s", args, got, code, f.errb)
	}
	if all := f.out.String() + f.errb.String(); strings.Contains(all, "s3cret") {
		f.t.Errorf("import %q prints a secret:\n%s", args, all)
	}
}

// holds checks the content of a file of the config directory.
func (f *fixture) holds(path, want string) {
	f.t.Helper()
	got := readJSON(f.t, f.layerPath(path))
	f.write(filepath.Join(f.root, "want.json"), want, 0o644)
	if w := readJSON(f.t, filepath.Join(f.root, "want.json")); !reflect.DeepEqual(got, w) {
		f.t.Errorf("%s:\n got %v\nwant %v", path, got, w)
	}
}

func (f *fixture) mode(path string, want fs.FileMode) {
	f.t.Helper()
	info, err := os.Stat(f.layerPath(path))
	if err != nil {
		f.t.Fatal(err)
	}
	if info.Mode().Perm() != want {
		f.t.Errorf("%s has the mode %o, want %o", path, info.Mode().Perm(), want)
	}
}

// refusesImport checks that import ends with code, says each of the words on
// stderr, prints nothing on stdout, and changes nothing in the home folder.
func (f *fixture) refusesImport(code int, args []string, words ...string) {
	f.t.Helper()
	before := f.tree(f.home)
	f.imports(code, args...)
	if !maps.Equal(before, f.tree(f.home)) {
		f.t.Errorf("import %q changed something", args)
	}
	if f.out.Len() != 0 {
		f.t.Errorf("import %q prints %q", args, f.out)
	}
	for _, word := range words {
		if !strings.Contains(f.errb.String(), word) {
			f.t.Errorf("import %q does not say %q: %s", args, word, f.errb)
		}
	}
}

func TestImportIntoTheLastFile(t *testing.T) {
	f := importFixture(t, `{"model": "opus", "env": {"TOKEN": "0ld"}}`, `{"model": "sonnet", "env": {"TOKEN": "s3cret"}}`, `{"oauthAccount": {"emailAddress": "w@example.com"}}`)
	if lines := f.doctorLines(); !strings.Contains(lines, "settings.json model") || !strings.Contains(lines, "settings.json env.TOKEN") {
		t.Fatalf("doctor before: %s", lines)
	}
	f.imports(exitOK, "work", "settings:model", "settings:env.TOKEN")
	want := workLocal + ": settings:model\n" + workLocal + ": settings:env.TOKEN\n"
	if got := f.out.String(); got != want {
		t.Errorf("got  %q\nwant %q", got, want)
	}
	f.holds(workLocal, `{"env": {"TOKEN": "s3cret"}, "model": "sonnet"}`)
	f.mode(workLocal, 0o600)
	if lines := f.doctorLines(); lines == "" || strings.Contains(lines, "settings.json") {
		t.Errorf("doctor after: %s", lines)
	}
}

// A new file with nothing secret in it is like any other, and a number stays
// as it is written.
func TestImportNothingSecret(t *testing.T) {
	f := importFixture(t, `{}`, `{"cleanupPeriodDays": 12345678901234567890}`, `{}`)
	f.imports(exitOK, "work", "settings:cleanupPeriodDays")
	f.mode(workLocal, 0o644)
	data, err := os.ReadFile(f.layerPath(workLocal))
	if want := "{\n  \"cleanupPeriodDays\": 12345678901234567890\n}\n"; err != nil || string(data) != want {
		t.Errorf("got %q (%v), want %q", data, err, want)
	}
}

func TestImportFile(t *testing.T) {
	f := importFixture(t, `{"model": "opus", "cleanupPeriodDays": 9}`, `{"model": "sonnet"}`, `{}`)
	if err := os.Chmod(f.layerPath(baseSettings), 0o640); err != nil {
		t.Fatal(err)
	}
	// As the list has it, and as an absolute path that is not clean.
	for _, file := range []string{baseSettings, f.layerPath("configs") + "/../" + baseSettings} {
		f.imports(exitOK, "--file", file, "work", "settings:model")
		if got, want := f.out.String(), baseSettings+": settings:model\n"; got != want {
			t.Errorf("got %q, want %q", got, want)
		}
		f.holds(baseSettings, `{"model": "sonnet", "cleanupPeriodDays": 9}`)
		f.mode(baseSettings, 0o640)
	}
	if _, err := os.Lstat(f.layerPath("profiles")); err == nil {
		t.Error("the profile's own directory was made")
	}
}

func TestImportFileNotListed(t *testing.T) {
	f := importFixture(t, `{}`, `{"model": "sonnet"}`, `{"theme": "dark"}`)
	f.refusesImport(exitUsage, []string{"--file", "elsewhere.json", "work", "settings:model"},
		"elsewhere.json is not one of work's settings files (they are: configs/base/settings.base.json, ", workLocal)
	// It must be in the list of the kind of every key.
	f.refusesImport(exitUsage, []string{"--file", workLocal, "work", "settings:model", "global:theme"}, workGlobalLocal)
}

func TestImportThroughALink(t *testing.T) {
	f := importFixture(t, `{}`, `{"model": "sonnet"}`, `{}`)
	link, target := f.layerPath(baseSettings), filepath.Join(f.root, "checkout", "settings.base.json")
	f.write(target, `{"theme": "dark"}`, 0o644)
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	f.imports(exitOK, "--file", baseSettings, "work", "settings:model")
	if got, err := os.Readlink(link); err != nil || got != target {
		t.Errorf("the link leads to %q (%v), want %q", got, err, target)
	}
	if got, want := readJSON(t, target), map[string]any{"theme": "dark", "model": "sonnet"}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	if got := dirNames(t, filepath.Dir(target)); !slices.Equal(got, []string{"settings.base.json"}) {
		t.Errorf("left in the checkout: %q", got)
	}

	if err := os.Remove(target); err != nil {
		t.Fatal(err)
	}
	f.refusesImport(exitFail, []string{"--file", baseSettings, "work", "settings:model"}, baseSettings, "leads nowhere")
}

func TestImportMakesTheDirectory(t *testing.T) {
	f := importFixture(t, `{}`, `{"model": "sonnet"}`, `{}`)
	if _, err := os.Lstat(f.layerPath("profiles")); err == nil {
		t.Fatal("profiles is there already")
	}
	f.imports(exitOK, "work", "settings:model")
	f.mode("profiles/work", 0o755)
	f.holds(workLocal, `{"model": "sonnet"}`)
}

func TestImportGlobal(t *testing.T) {
	f := importFixture(t, `{}`, `{"model": "sonnet"}`,
		`{"theme": "s3cret-theme", "mcpServers": {"my.server": {"command": "srv", "env": {"TOKEN": "s3cret"}}}}`)
	f.imports(exitOK, "work", `global:mcpServers.my\.server`)
	if got, want := f.out.String(), workGlobalLocal+`: global:mcpServers.my\.server`+"\n"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	f.holds(workGlobalLocal, `{"mcpServers": {"my.server": {"command": "srv", "env": {"TOKEN": "s3cret"}}}}`)
	f.mode(workGlobalLocal, 0o600)

	// Both kinds at once: each goes into its own file.
	if err := os.Remove(f.layerPath(workGlobalLocal)); err != nil {
		t.Fatal(err)
	}
	f.imports(exitOK, "work", "global:theme", "settings:model")
	f.holds(workGlobalLocal, `{"theme": "s3cret-theme"}`)
	f.mode(workGlobalLocal, 0o600)
	f.holds(workLocal, `{"model": "sonnet"}`)
	f.mode(workLocal, 0o644)
}

func TestImportGlobalRefused(t *testing.T) {
	f := importFixture(t, `{}`, `{"model": "sonnet"}`, `{"oauthAccount": {"emailAddress": "s3cret@example.com"}}`)
	f.refusesImport(exitFail, []string{"work", "settings:model", "global:oauthAccount"}, "oauthAccount", workGlobalLocal)
}

// A value of a shape that its key cannot be merged with would make the
// profile's files unusable.
func TestImportWrongShape(t *testing.T) {
	f := importFixture(t, `{}`, `{"permissions": "s3cret"}`, `{}`)
	f.refusesImport(exitFail, []string{"work", "settings:permissions"}, workLocal, "permissions: not an object")
}

func TestImportMissingKey(t *testing.T) {
	f := importFixture(t, `{}`, `{"model": "sonnet", "none": null}`, `{}`)
	f.refusesImport(exitFail, []string{"work", "settings:nope", "settings:model", "global:theme"},
		"work has no settings:nope", "work has no global:theme")
	f.refusesImport(exitFail, []string{"work", "settings:none"}, "settings:none", "null")
}

// A null on the way to a key says that what is there must be absent: the key
// imported overrides that. Anything else on the way is not replaced.
func TestImportUnderANull(t *testing.T) {
	f := importFixture(t, `{}`, `{"env": {"A": "1"}, "statusLine": {"type": "command"}}`, `{}`)
	f.layer(workLocal, `{"env": null, "theme": "dark", "statusLine": "s3cret"}`)
	f.imports(exitOK, "work", "settings:env.A")
	f.holds(workLocal, `{"env": {"A": "1"}, "theme": "dark", "statusLine": "s3cret"}`)
	f.mode(workLocal, 0o644)
	f.refusesImport(exitFail, []string{"work", "settings:statusLine.type"}, workLocal, "statusLine: not an object")
}

func TestImportDrift(t *testing.T) {
	f := importFixture(t, `{"model": "opus", "env": {"A": "1"}, "permissions": {"allow": ["A", "B"]}}`,
		`{"model": "sonnet", "permissions": {"allow": ["Z"]}}`, `{"oauthAccount": {"emailAddress": "w@example.com"}}`)
	f.imports(exitOK, "--drift", "work")
	want := workLocal + ": settings:model\n" +
		"not imported: settings:env.A is missing from the profile; apply puts it back\n" +
		"not imported: settings:permissions.allow is missing from the profile; apply puts it back\n"
	if got := f.out.String(); got != want {
		t.Errorf("got  %q\nwant %q", got, want)
	}
	f.holds(workLocal, `{"model": "sonnet"}`)
	lines := f.doctorLines()
	if !strings.Contains(lines, "settings.json env.A") || !strings.Contains(lines, "settings.json permissions.allow") || strings.Contains(lines, "settings.json model") {
		t.Errorf("doctor after: %s", lines)
	}
}

// What must be absent and is there, what is secret, and the keys and MCP
// servers of .claude.json: the values come from the profile's own files.
func TestImportDriftSecretsAndServers(t *testing.T) {
	f := importFixture(t, `{"env": {"TOKEN": "0ld", "GONE": null}, "model": null}`,
		`{"env": {"TOKEN": "s3cret", "GONE": "s3cret2"}, "model": "sonnet"}`,
		`{"theme": "s3cret-theme", "mcpServers": {"a.b": {"command": "s3cret"}, "gone": {"command": "x"}, "own": {"command": "y"}}}`)
	f.layer("configs/base/claude.base.json",
		`{"theme": "dark", "editorMode": "vim", "mcpServers": {"a.b": {"command": "b"}, "gone": null, "lost": {"command": "l"}}}`)
	f.imports(exitOK, "--drift", "work")
	f.holds(workLocal, `{"env": {"TOKEN": "s3cret", "GONE": "s3cret2"}, "model": "sonnet"}`)
	f.holds(workGlobalLocal, `{"theme": "s3cret-theme", "mcpServers": {"a.b": {"command": "s3cret"}, "gone": {"command": "x"}}}`)
	for _, line := range []string{
		workLocal + ": settings:env.GONE\n",
		workGlobalLocal + ": global:theme\n",
		workGlobalLocal + `: global:mcpServers.a\.b` + "\n",
		workGlobalLocal + ": global:mcpServers.gone\n",
		"not imported: global:editorMode is missing from the profile; apply puts it back\n",
		"not imported: global:mcpServers.lost is missing from the profile; apply puts it back\n",
	} {
		if !strings.Contains(f.out.String(), line) {
			t.Errorf("no line %q in:\n%s", line, f.out)
		}
	}
	// Nothing is left to import.
	before := f.tree(f.home)
	f.imports(exitOK, "--drift", "work")
	if !maps.Equal(before, f.tree(f.home)) || strings.Contains(f.out.String(), "local.json: ") {
		t.Errorf("the second import --drift: %s", f.out)
	}
}

func TestImportDriftNothing(t *testing.T) {
	f := importFixture(t, `{"model": "opus"}`, `{"model": "opus"}`, `{}`)
	before := f.tree(f.home)
	f.imports(exitOK, "--drift", "work")
	if got := f.out.String(); got != "profile work: nothing to import\n" {
		t.Errorf("stdout %q", got)
	}
	if !maps.Equal(before, f.tree(f.home)) {
		t.Error("something changed")
	}
}

// A null cannot be recorded as a value: it would say the opposite.
func TestImportDriftNull(t *testing.T) {
	f := importFixture(t, `{"model": "opus"}`, `{"model": null}`, `{}`)
	before := f.tree(f.home)
	f.imports(exitOK, "--drift", "work")
	if got := f.out.String(); !strings.HasPrefix(got, "not imported: settings:model is null in the profile") {
		t.Errorf("stdout %q", got)
	}
	if !maps.Equal(before, f.tree(f.home)) {
		t.Error("something changed")
	}
}

func TestImportFromDefault(t *testing.T) {
	f := importFixture(t, `{}`, `{"model": "sonnet"}`, `{}`)
	settings := filepath.Join(f.home, ".claude", "settings.json")
	was, err := os.Stat(settings)
	if err != nil {
		t.Fatal(err)
	}
	before := f.desktop()
	f.imports(exitOK, "--for", "work", "--file", workLocal, "default", "settings:model")
	f.holds(workLocal, `{"model": "desktop"}`)
	// The default profile's .claude.json is the one in the home folder.
	f.imports(exitOK, "--for", "work", "default", "global:mcpServers.desk-only")
	f.holds(workGlobalLocal, `{"mcpServers": {"desk-only": {"command": "desk"}}}`)
	now, err := os.Stat(settings)
	if err != nil {
		t.Fatal(err)
	}
	if !maps.Equal(before, f.desktop()) || !now.ModTime().Equal(was.ModTime()) {
		t.Error("the default profile changed")
	}
}

func TestImportDefaultNeedsFor(t *testing.T) {
	f := importFixture(t, `{}`, `{"model": "sonnet"}`, `{}`)
	f.refusesImport(exitUsage, []string{"default", "settings:model"}, "--for")
	f.refusesImport(exitUsage, []string{"--for", "default", "work", "settings:model"}, reservedText)
	f.refusesImport(exitUsage, []string{"--drift", "default"}, reservedText)
}

// A list may lead anywhere, to a file import must not write too: one of a
// profile's own.
func TestImportNotIntoAProfile(t *testing.T) {
	f := importFixture(t, `{}`, `{"model": "sonnet"}`, `{"theme": "dark"}`)
	f.profile("other", "o@example.com")
	link := f.layerPath("linked.json")
	if err := os.Symlink(filepath.Join(f.home, ".claude", "settings.json"), link); err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{"linked.json", "~/.claude/new.json", "~/.claude-other/settings.json", "~/.claude-work/settings.json"} {
		f.config(`{"profiles": {"work": {"settings_files": ["` + file + `"]}}}`)
		f.refusesImport(exitFail, []string{"work", "settings:model"}, file)
	}
	f.write(filepath.Join(f.home, ".claude-other", ".claude.json"), `{"editorMode": "vim"}`, 0o600)
	f.config(`{"profiles": {"work": {"global_files": ["~/.claude-other/.claude.json"]}}}`)
	f.refusesImport(exitFail, []string{"work", "global:theme"}, "~/.claude-other/.claude.json")
}

func TestImportUsage(t *testing.T) {
	f := importFixture(t, `{}`, `{"model": "sonnet"}`, `{}`)
	for _, args := range [][]string{
		{},
		{"work"},
		{"--drift"},
		{"--drift", "work", "settings:model"},
		{"--drift", "--for", "work", "work"},
		{"work", "model"},
		{"work", "settings:"},
		{"nosuch", "settings:model"},
		{"--for", "nosuch", "work", "settings:model"},
	} {
		f.refusesImport(exitUsage, args)
	}
	f.config(`{"profiles": {"work": {"settings_files": []}}}`)
	f.refusesImport(exitUsage, []string{"work", "settings:model"}, "lists no settings files")
}

func TestCompleteImport(t *testing.T) {
	f := importFixture(t, `{}`, `{}`, `{}`)
	if got := f.complete("__complete", "--", "claude-profile", "import", "--"); !slices.Equal(got, []string{"--drift", "--file", "--for"}) {
		t.Errorf("the flags: %q", got)
	}
	for _, words := range [][]string{{"--for", "wo"}, {"--drift", "wo"}, {"wo"}} {
		args := append([]string{"__complete", "--", "claude-profile", "import"}, words...)
		if got := f.complete(args...); !slices.Equal(got, []string{"work"}) {
			t.Errorf("%q: %q", words, got)
		}
	}
}

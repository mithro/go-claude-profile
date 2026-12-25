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
// imported overrides that.
func TestImportUnderANull(t *testing.T) {
	f := importFixture(t, `{}`, `{"env": {"A": "1"}}`, `{}`)
	f.layer(workLocal, `{"env": null, "theme": "dark"}`)
	f.imports(exitOK, "work", "settings:env.A")
	f.holds(workLocal, `{"env": {"A": "1"}, "theme": "dark"}`)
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

// Nor can one that is an entry of an object merged entry by entry: it is left
// out, and told of. Inside a value that is compared as it is written, a null
// is a part of that value like any other.
func TestImportNullsInside(t *testing.T) {
	const line = " is null in the profile: not imported\n"
	f := importFixture(t, `{}`,
		`{"env": {"A": null, "B": "s3cret", "a.b": null}, "modelSettings": {"m": {"window": null}, "n": {"window": {"x": null}, "effort": null}},
		  "permissions": {"allow": null, "deny": [], "ask": ["Z"]}, "statusLine": {"type": "x", "deep": {"y": null}, "list": [null]},
		  "sandbox": {"on": null, "off": null}, "hooks": {"Stop": [{"matcher": null}]}}`,
		`{"mcpServers": {"p": {"command": "s3cret", "env": {"T": null}}, "q": null}}`)
	f.layer(workLocal, `{"env": {"A": "mine"}, "sandbox": {"on": true}}`)
	keys := []string{"settings:env", "settings:modelSettings", "settings:permissions", "settings:statusLine", "settings:hooks", "global:mcpServers"}
	f.imports(exitOK, append([]string{"work", "settings:env"}, keys...)...)
	f.holds(workLocal, `{"env": {"A": "mine", "B": "s3cret"}, "modelSettings": {"n": {"window": {"x": null}}},
		"permissions": {"deny": [], "ask": ["Z"]}, "statusLine": {"type": "x", "deep": {"y": null}, "list": [null]},
		"sandbox": {"on": true}, "hooks": {"Stop": [{"matcher": null}]}}`)
	f.holds(workGlobalLocal, `{"mcpServers": {"p": {"command": "s3cret", "env": {"T": null}}}}`)
	var got string
	for _, l := range strings.SplitAfter(f.errb.String(), "\n") {
		if strings.HasSuffix(l, line) {
			got += l
		}
	}
	if want := "settings:env.A" + line + `settings:env.a\.b` + line +
		"settings:modelSettings.m.window" + line + "settings:modelSettings.n.effort" + line +
		"settings:permissions.allow" + line + "global:mcpServers.q" + line; got != want {
		t.Errorf("stderr\n got %s\nwant %s", got, want)
	}

	// Nothing but nulls is as a null at the key itself.
	own := filepath.Join(f.home, ".claude-work", "settings.json")
	before := f.tree(own)
	f.refusesImport(exitFail, []string{"work", "settings:model", "settings:sandbox"},
		"settings:sandbox.off"+line, "settings:sandbox.on"+line, "settings:sandbox has nothing but nulls in profile work", "work has no settings:model")
	f.layer(baseSettings, `{"sandbox": null, "statusLine": {"type": "old"}}`)
	f.layer(workLocal, `{}`)
	f.imports(exitOK, "--drift", "work")
	if got := f.out.String(); !strings.Contains(got, "not imported: settings:sandbox has nothing but nulls in the profile") {
		t.Errorf("stdout %q", got)
	}
	f.holds(workLocal, `{"statusLine": {"type": "x", "deep": {"y": null}, "list": [null]}}`)
	// What was imported is no longer a difference.
	f.imports(exitOK, "--drift", "work")
	if strings.Contains(f.out.String(), "statusLine") {
		t.Errorf("imported again: %q", f.out)
	}
	if !maps.Equal(before, f.tree(own)) {
		t.Error("the profile changed")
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

// A list may lead anywhere, to a file import must not write too: any in a
// profile's directory, whether or not that is there or claude-profile knows
// the profile, and what a file of a profile's is a link to.
func TestImportNotIntoAProfile(t *testing.T) {
	f := importFixture(t, `{}`, `{"model": "sonnet"}`, `{"theme": "dark"}`)
	f.profile("other", "o@example.com")
	f.write(filepath.Join(f.home, ".claude-other", ".claude.json"), `{"editorMode": "vim"}`, 0o600)
	extra := filepath.Join(f.home, "elsewhere", "extra")
	bare := filepath.Join(f.home, ".claude-bare") // no profile: it has no files
	checkout := filepath.Join(f.home, "checkout.json")
	f.write(checkout, `{}`, 0o644)
	f.write(filepath.Join(f.home, "d", "real.json"), `{}`, 0o644)
	away := filepath.Join(f.home, "away") // the real directory of ~/.claude-linked
	for _, dir := range []string{extra, bare, away, filepath.Join(f.home, "d", "sub"), filepath.Join(f.home, "d", "prof"),
		filepath.Join(f.home, ".claude-shared"), filepath.Join(f.home, ".claude-up")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for link, target := range map[string]string{
		f.layerPath("linked.json"):                                     filepath.Join(f.home, ".claude", "settings.json"),
		f.layerPath("lnk"):                                             bare,
		f.layerPath("homelnk"):                                         f.home,
		f.layerPath("lnkother"):                                        filepath.Join(f.home, ".claude-other"),
		filepath.Join(f.home, ".claude-linked"):                        away,
		filepath.Join(f.home, ".claude-dangling"):                      "gonedir",
		filepath.Join(f.home, ".claude-shared", "settings.json"):       checkout,
		filepath.Join(f.home, ".claude-shared", "settings.local.json"): "../gone.json",
		filepath.Join(f.home, ".claude-shared", ".credentials.json"):   filepath.Join(f.home, "hop.json"),
		filepath.Join(f.home, "hop.json"):                              "homegone/gone2.json",
		// Through a linked directory and up from where that leads.
		filepath.Join(f.home, "ls"):                                "d/sub",
		filepath.Join(f.home, "dl"):                                "missing",
		filepath.Join(f.home, ".claude-ls"):                        "ls/../prof",
		filepath.Join(f.home, ".claude-up", "settings.json"):       "../ls/../real.json",
		filepath.Join(f.home, ".claude-up", "settings.local.json"): "../ls/../unreal.json",
		filepath.Join(f.home, ".claude-up", ".credentials.json"):   "../dl/x.json",
		filepath.Join(f.home, ".claude-up", ".claude.json"):        ".claude.json", // a loop leads nowhere
	} {
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
	}
	for _, file := range []string{
		"linked.json", "~/.claude/new.json", "~/.claude/deep/new.json", "homelnk/.claude/new.json",
		"~/.claude-work/settings.json", "~/.claude-other/settings.json", "~/.claude-other/settings.local.json",
		"~/.claude-other/.claude.json", "~/.claude-other/.credentials.json",
		"lnk/settings.json", "lnk/.claude.json", "~/elsewhere/extra/settings.json", "~/.claude.json", "homelnk/.claude.json",
		"~/.claude-new/settings.json", "homelnk/.claude-new/settings.json", // no such directory
		"~/.claude-other/sub/x.json", "lnkother/no/no/x.json", "lnk/mine.json", "~/elsewhere/extra/sub/x.json",
		"~/away/x.json", "~/gonedir/x.json", "~/.claude-linked/sub/x.json", "~/.claude.json.backup",
		// What a profile's own file is a link to, there or not.
		"~/checkout.json", "~/gone.json", "homelnk/gone.json", "~/homegone/gone2.json",
		"~/d/real.json", "~/d/unreal.json", "~/missing/x.json", "~/dl/x.json", "~/d/prof/x.json", "~/d/prof/sub/x.json",
	} {
		for _, ignored := range []string{``, `"other"`} {
			for kind, key := range map[string]string{"settings_files": "settings:model", "global_files": "global:theme"} {
				if kind == "global_files" && (file == "linked.json" || file == "~/.claude.json" || file == "homelnk/.claude.json") {
					continue // it has what no global file may: that is refused before
				}
				f.config(`{"ignore_profiles": [` + ignored + `], "extra_profiles": {"extra": "~/elsewhere/extra"},
					"profiles": {"work": {"` + kind + `": ["` + file + `"]}}}`)
				why := "import does not write there"
				if file == "~/dl/x.json" {
					// Its directory is a link to nothing: the lists do
					// not load, which comes first.
					why = "a link that leads nowhere"
				}
				f.refusesImport(exitFail, []string{"work", key}, file, why)
			}
		}
	}
	// A directory that is a link to one that is not there is not made.
	if err := os.Symlink(filepath.Join(f.home, "nowhere"), f.layerPath("dangling")); err != nil {
		t.Fatal(err)
	}
	f.config(`{"profiles": {"work": {"settings_files": ["dangling/x.json"]}}}`)
	f.refusesImport(exitFail, []string{"work", "settings:model"}, "dangling/x.json")
	// Names that only look like a profile's are any file's.
	for _, file := range []string{"~/.claudette/x.json", "~/elsewhere/extra2/x.json", "~/sub/.claude-new/x.json",
		"~/.claude-work/../ok/x.json", "~/real.json", "~/prof/x.json"} {
		f.config(`{"extra_profiles": {"extra": "~/elsewhere/extra"}, "profiles": {"work": {"settings_files": ["` + file + `"]}}}`)
		f.imports(exitOK, "work", "settings:model")
		if got := readJSON(t, filepath.Join(f.home, file[2:])); !reflect.DeepEqual(got, map[string]any{"model": "sonnet"}) {
			t.Errorf("%s: got %v", file, got)
		}
	}
}

// The reproduction of the review: two files that are not there, in a profile
// reached through a link.
func TestImportNotIntoAProfileThroughALinkedDirectory(t *testing.T) {
	f := importFixture(t, `{}`, `{"model": "sonnet"}`, `{"theme": "dark"}`)
	other := filepath.Join(f.home, ".claude-other")
	f.write(filepath.Join(other, ".credentials.json"), `{}`, 0o600)
	if err := os.Symlink(other, f.layerPath("lnk")); err != nil {
		t.Fatal(err)
	}
	f.config(`{"profiles": {"work": {"settings_files": ["lnk/settings.json"], "global_files": ["lnk/.claude.json"]}}}`)
	f.refusesImport(exitFail, []string{"work", "settings:model", "global:theme"}, "import does not write there")
}

// One file cannot hold both kinds of key, under whatever names it is listed.
func TestImportFileOfBothKinds(t *testing.T) {
	f := importFixture(t, `{}`, `{"model": "sonnet"}`, `{"theme": "dark"}`)
	if err := os.MkdirAll(f.layerPath("real"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("real", f.layerPath("lnk")); err != nil {
		t.Fatal(err)
	}
	for _, global := range []string{"lnk/x.json", "real/x.json", "real/../lnk/./x.json"} {
		f.config(`{"profiles": {"work": {"settings_files": ["real/x.json"], "global_files": ["` + global + `", "profiles/work/claude.local.json"]}}}`)
		f.refusesImport(exitFail, []string{"work", "settings:model"}, "real/x.json", "both")
		f.refusesImport(exitFail, []string{"--file", global, "work", "global:theme"}, global, "both")
	}
}

// Two names of one new file are one file.
func TestImportTwoNamesOfOneFile(t *testing.T) {
	f := importFixture(t, `{}`, `{"model": "sonnet", "theme": "dark"}`, `{}`)
	if err := os.MkdirAll(f.layerPath("real"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("real", f.layerPath("lnk")); err != nil {
		t.Fatal(err)
	}
	f.config(`{"profiles": {"work": {"settings_files": ["real/x.json", "lnk/x.json"]}}}`)
	f.imports(exitOK, "work", "settings:model")
	f.imports(exitOK, "--file", "real/x.json", "work", "settings:theme")
	f.says("real/x.json: settings:theme\n", "")
	f.holds("real/x.json", `{"model": "sonnet", "theme": "dark"}`)
}

// What is imported is merged into what the file has, as a later layer would
// be: the file's own entries stay, and so do its nulls.
func TestImportMerges(t *testing.T) {
	f := importFixture(t, `{}`,
		`{"env": {"A": "1", "N": "2"}, "permissions": {"allow": ["Z"], "defaultMode": "plan"}, "statusLine": {"type": "new"},
		  "hooks": {"Stop": [{"hooks": [1]}]}, "modelSettings": {"m": {"window": 1}}}`,
		`{"mcpServers": {"p": {"command": "new"}}}`)
	f.layer(workLocal, `{"env": {"A": "0", "C": null, "KEEP": "k", "N": null},
		"permissions": {"allow": ["B", "Z"], "deny": ["D"], "ask": null}, "statusLine": {"type": "old", "padding": 1},
		"hooks": {"Stop": [{"hooks": [0]}], "Start": [{"hooks": [2]}]}, "modelSettings": {"m": {"effort": "x"}, "o": {"window": 3}}}`)
	f.layer(workGlobalLocal, `{"theme": "dark", "mcpServers": {"p": {"command": "old", "args": []}, "q": {"command": "q"}, "gone": null}}`)
	f.imports(exitOK, "work", "settings:env", "settings:permissions", "settings:statusLine", "settings:hooks", "settings:modelSettings", "global:mcpServers")
	f.holds(workLocal, `{"env": {"A": "1", "C": null, "KEEP": "k", "N": "2"},
		"permissions": {"allow": ["B", "Z"], "deny": ["D"], "ask": null, "defaultMode": "plan"}, "statusLine": {"type": "new"},
		"hooks": {"Stop": [{"hooks": [0]}, {"hooks": [1]}], "Start": [{"hooks": [2]}]},
		"modelSettings": {"m": {"effort": "x", "window": 1}, "o": {"window": 3}}}`)
	f.holds(workGlobalLocal, `{"theme": "dark", "mcpServers": {"p": {"command": "new"}, "q": {"command": "q"}, "gone": null}}`)
}

// --file is checked also when there is nothing to import.
func TestImportDriftFileNotListed(t *testing.T) {
	f := importFixture(t, `{"model": "opus"}`, `{"model": "opus"}`, `{}`)
	f.refusesImport(exitUsage, []string{"--drift", "--file", "elsewhere.json", "work"},
		"elsewhere.json is not one of work's settings files", workLocal, workGlobalLocal)
	for _, file := range []string{workLocal, workGlobalLocal} {
		f.imports(exitOK, "--drift", "--file", file, "work")
		f.says("profile work: nothing to import\n", "")
	}
}

// The mode is told of when it changes, whatever becomes of the write.
func TestImportTightensThenFails(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root writes everywhere")
	}
	f := importFixture(t, `{}`, `{"env": {"TOKEN": "s3cret"}}`, `{}`)
	f.layer(workLocal, `{}`)
	dir := filepath.Dir(f.layerPath(workLocal))
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0o755) })
	f.imports(exitFail, "work", "settings:env.TOKEN")
	if got := f.errb.String(); !strings.HasPrefix(got, workLocal+": its mode was 0644 and is now 0600") || f.out.Len() != 0 {
		t.Errorf("stdout %q, stderr %q", f.out, got)
	}
	f.mode(workLocal, 0o600)
	f.holds(workLocal, `{}`)
}

// With both of the profile's files broken, it is always the same that is told.
func TestImportBrokenProfile(t *testing.T) {
	f := importFixture(t, `{}`, `[`, `[`)
	for range 20 {
		f.refusesImport(exitFail, []string{"work", "global:theme", "settings:model"}, ".claude-work/settings.json")
	}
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

// says checks stdout and stderr of the last command, whole.
func (f *fixture) says(stdout, stderr string) {
	f.t.Helper()
	if got := f.out.String(); got != stdout {
		f.t.Errorf("stdout\n got %q\nwant %q", got, stdout)
	}
	if got := f.errb.String(); got != stderr {
		f.t.Errorf("stderr\n got %q\nwant %q", got, stderr)
	}
}

// A key below one that is one value to the merge rules imports all of that:
// a part of it in a later file would take the place of the whole.
func TestImportPartOfAValue(t *testing.T) {
	f := importFixture(t, `{"statusLine": {"type": "command", "command": "old"}}`,
		`{"statusLine": {"type": "command", "command": "new", "padding": 0}, "permissions": {"allow": ["A"]}}`,
		`{"mcpServers": {"p": {"command": "srv", "env": {"TOKEN": "s3cret"}}}}`)
	f.imports(exitOK, "work", "settings:statusLine.command", "settings:statusLine.type", "global:mcpServers.p.command")
	f.says(workLocal+": settings:statusLine\n"+workGlobalLocal+": global:mcpServers.p\n",
		"settings:statusLine.command is part of settings:statusLine, which is one value: all of settings:statusLine was imported\n"+
			"settings:statusLine.type is part of settings:statusLine, which is one value: all of settings:statusLine was imported\n"+
			"global:mcpServers.p.command is part of global:mcpServers.p, which is one value: all of global:mcpServers.p was imported\n")
	f.holds(workLocal, `{"statusLine": {"type": "command", "command": "new", "padding": 0}}`)
	f.holds(workGlobalLocal, `{"mcpServers": {"p": {"command": "srv", "env": {"TOKEN": "s3cret"}}}}`)
	f.mode(workGlobalLocal, 0o600)

	f.refusesImport(exitFail, []string{"work", "settings:statusLine.nope"}, "work has no settings:statusLine.nope")
	f.refusesImport(exitUsage, []string{"work", "settings:model", "settings:permissions.allow.0"},
		"settings:permissions.allow.0", "import settings:permissions.allow")
}

func TestImportTightensAFile(t *testing.T) {
	f := importFixture(t, `{}`, `{"model": "sonnet", "env": {"TOKEN": "s3cret"}}`, `{}`)
	f.layer(workLocal, `{"theme": "dark"}`)
	f.imports(exitOK, "work", "settings:model")
	f.mode(workLocal, 0o644)
	f.says(workLocal+": settings:model\n", "")
	f.imports(exitOK, "work", "settings:env.TOKEN")
	f.mode(workLocal, 0o600)
	f.says(workLocal+": settings:env.TOKEN\n",
		workLocal+": its mode was 0644 and is now 0600, as what is written there may hold a token\n")
	f.holds(workLocal, `{"theme": "dark", "model": "sonnet", "env": {"TOKEN": "s3cret"}}`)
	// Once is enough.
	f.imports(exitOK, "work", "settings:env.TOKEN")
	f.says(workLocal+": settings:env.TOKEN\n", "")
}

func TestImportATokenThroughALink(t *testing.T) {
	f := importFixture(t, `{}`, `{"model": "sonnet", "env": {"TOKEN": "s3cret"}}`, `{}`)
	checkout := filepath.Join(f.root, "checkout")
	f.write(filepath.Join(checkout, "settings.base.json"), `{}`, 0o644)
	if err := os.Remove(f.layerPath(baseSettings)); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(checkout, "settings.base.json"), f.layerPath(baseSettings)); err != nil {
		t.Fatal(err)
	}
	warning := func(file, target string) string {
		return "claude-profile: warning: " + file + " is a link to " + filepath.Join(checkout, target) +
			": what was written may hold a token; check it before it is committed\n"
	}
	f.imports(exitOK, "--file", baseSettings, "work", "settings:model")
	f.says(baseSettings+": settings:model\n", "")
	f.imports(exitOK, "--file", baseSettings, "work", "settings:env.TOKEN")
	f.says(baseSettings+": settings:env.TOKEN\n", warning(baseSettings, "settings.base.json"))
	f.mode(baseSettings, 0o644)

	// A new file in a directory that is a link is in the checkout too.
	if err := os.MkdirAll(f.layerPath("profiles"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(checkout, f.layerPath("profiles/work")); err != nil {
		t.Fatal(err)
	}
	f.imports(exitOK, "work", "settings:env.TOKEN")
	f.says(workLocal+": settings:env.TOKEN\n", warning(workLocal, "settings.local.json"))
	f.mode(workLocal, 0o600)
}

// A home folder that is itself reached through a link makes no file a link.
func TestImportWithALinkedHome(t *testing.T) {
	f := importFixture(t, `{}`, `{"env": {"TOKEN": "s3cret"}}`, `{}`)
	link := filepath.Join(f.root, "linked-home")
	if err := os.Symlink(f.home, link); err != nil {
		t.Fatal(err)
	}
	f.d.Env["HOME"], f.d.Env["XDG_CONFIG_HOME"] = link, filepath.Join(link, ".config")
	f.imports(exitOK, "work", "settings:env.TOKEN")
	f.says(workLocal+": settings:env.TOKEN\n", "")
}

func TestImportOverridden(t *testing.T) {
	f := importFixture(t, `{"permissions": {"allow": ["A"]}}`,
		`{"model": "sonnet", "env": {"A": "s3cret", "B": "2"}, "permissions": {"allow": ["Z"]}, "theme": "dark"}`, `{}`)
	const host = "configs/base/settings.host.json"
	f.layer(host, `{"model": "opus", "env": {"A": "1", "C": "3"}, "permissions": {"allow": ["H"]}}`)
	f.layer(workLocal, `{"theme": null}`)
	warning := func(key, later string) string {
		return "claude-profile: warning: " + key + ": " + later + ", later in the list, gives another value: what was imported has no effect until that is changed\n"
	}
	// The union of a set, and of an env, holds what was imported.
	f.imports(exitOK, "--file", baseSettings, "work", "settings:model", "settings:env.B", "settings:permissions.allow")
	if got, want := f.errb.String(), warning("settings:model", host); !strings.HasSuffix(got, want) || strings.Count(got, "warning") != 1 {
		t.Errorf("stderr %q, want at the end %q", got, want)
	}
	f.imports(exitOK, "--file", baseSettings, "work", "settings:env", "settings:theme")
	f.says(baseSettings+": settings:env\n"+baseSettings+": settings:theme\n",
		warning("settings:env.A", host)+warning("settings:theme", workLocal))

	// A later null takes all there was away.
	f.layer(host, `{"env": null}`)
	f.imports(exitOK, "--file", baseSettings, "work", "settings:env.B")
	f.says(baseSettings+": settings:env.B\n", warning("settings:env", host))
	f.layer(workLocal, `{"env": {"C": "3"}}`)
	f.imports(exitOK, "--file", baseSettings, "work", "settings:env.B")
	f.says(baseSettings+": settings:env.B\n", warning("settings:env.B", workLocal))

	// Into the last file nothing is.
	f.imports(exitOK, "work", "settings:model", "settings:env", "settings:theme")
	if strings.Contains(f.errb.String(), "later in the list") {
		t.Errorf("stderr %q", f.errb)
	}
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

// --file offers the files that are listed, by the profile of --for when that
// is on the line already, else by any that can be written for.
func TestCompleteImportFile(t *testing.T) {
	f := importFixture(t, `{}`, `{}`, `{}`)
	f.profile("other", "o@example.com")
	f.config(`{"profiles": {"work": {"settings_files": ["b.json", "~/a.json"], "global_files": ["g.json"]},
		"other": {"settings_files": ["b.json", "o.json"], "global_files": []}}}`)
	for _, tc := range []struct{ words, want []string }{
		{[]string{"--file", ""}, []string{"b.json", "g.json", "o.json", "~/a.json"}},
		{[]string{"--file", "o"}, []string{"o.json"}},
		{[]string{"--for", "work", "--file", ""}, []string{"b.json", "g.json", "~/a.json"}},
		{[]string{"--for=other", "--file="}, []string{"--file=b.json", "--file=o.json"}},
	} {
		if got := f.complete(append([]string{"__complete", "--", "claude-profile", "import"}, tc.words...)...); !slices.Equal(got, tc.want) {
			t.Errorf("%q: %q, want %q", tc.words, got, tc.want)
		}
	}
}

// An extra_profiles directory written with a link and a .. in it is one
// place: the .. is taken out as text when the configuration is loaded, and
// Claude Code gets the directory so. Nothing is written there; where the
// kernel would go, up from where the link leads, is no profile's.
func TestImportNotIntoAnExtraProfileWrittenWithALink(t *testing.T) {
	f := importFixture(t, `{}`, `{"model": "sonnet"}`, `{}`)
	for _, dir := range []string{"d/sub", "d/prof", "prof"} {
		if err := os.MkdirAll(filepath.Join(f.home, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for link, target := range map[string]string{
		filepath.Join(f.home, "ls"):                          "d/sub",
		filepath.Join(f.home, "prof", "settings.local.json"): "../t1.json",
	} {
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
	}
	listing := func(file string) {
		f.config(`{"extra_profiles": {"extra": "` + f.home + `/ls/../prof"}, "profiles": {"work": {"settings_files": ["` + file + `"]}}}`)
	}
	for _, file := range []string{"~/prof/settings.json", "~/prof/sub/x.json", "~/prof/.claude.json", "~/t1.json"} {
		listing(file)
		f.refusesImport(exitFail, []string{"work", "settings:model"}, file, "import does not write there")
	}
	listing("~/d/prof/shared.json")
	f.imports(exitOK, "work", "settings:model")
	f.run("claude-profile", "run", "--profile", "extra")
	if len(f.execs) != 1 || envOf(f.execs[0].env)["CLAUDE_CONFIG_DIR"] != filepath.Join(f.home, "prof") {
		t.Errorf("Claude Code is started with %+v, want CLAUDE_CONFIG_DIR=%s: %s", f.execs, filepath.Join(f.home, "prof"), f.errb)
	}
}

// A file of the home folder whose name starts with .claude- is no profile's
// directory, and neither is what a link of such a name leads to when that is
// a file: both are written, the second time too.
func TestImportIntoAFileNamedLikeAProfile(t *testing.T) {
	f := importFixture(t, `{}`, `{"model": "sonnet", "theme": "dark"}`, `{}`)
	f.config(`{"profiles": {"work": {"settings_files": ["~/.claude-notes.json"]}}}`)
	f.imports(exitOK, "work", "settings:model")
	f.imports(exitOK, "work", "settings:theme")
	want := map[string]any{"model": "sonnet", "theme": "dark"}
	if got := readJSON(t, filepath.Join(f.home, ".claude-notes.json")); !reflect.DeepEqual(got, want) {
		t.Errorf("~/.claude-notes.json: got %v", got)
	}

	f.layer("shared.json", `{}`)
	if err := os.Symlink(f.layerPath("shared.json"), filepath.Join(f.home, ".claude-shared.json")); err != nil {
		t.Fatal(err)
	}
	f.config(`{"profiles": {"work": {"settings_files": ["shared.json"]}}}`)
	f.imports(exitOK, "work", "settings:model")
	f.imports(exitOK, "work", "settings:theme")
	f.holds("shared.json", `{"model": "sonnet", "theme": "dark"}`)
}

// A HOME written with a link and a .. in it is two places as well: where
// claude-profile finds the profiles, and where Claude Code finds ~/.claude.
// The guard knows both.
func TestImportWithAHomeOfTwoReadings(t *testing.T) {
	f := importFixture(t, `{}`, `{"model": "sonnet", "env": {"TOKEN": "s3cret"}}`, `{}`)
	f.profile("other", "o@example.com")
	kernel := filepath.Join(f.root, "d", "home") // where the kernel takes HOME to be
	for _, dir := range []string{filepath.Join(f.root, "d", "sub"), filepath.Join(kernel, ".claude-there")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("d/sub", filepath.Join(f.root, "ls")); err != nil {
		t.Fatal(err)
	}
	f.d.Env["HOME"] = f.root + "/ls/../home"
	for _, file := range []string{
		"~/.claude-other/settings.json", "~/.claude-other/sub/x.json", "~/.claude-new/x.json", "~/.claude/x.json", "~/.claude.json.backup",
		kernel + "/.claude-there/settings.json", kernel + "/.claude-new/x.json", kernel + "/.claude/x.json", kernel + "/.claude.json.backup",
	} {
		f.config(`{"profiles": {"work": {"settings_files": ["` + file + `"]}}}`)
		before := f.tree(kernel)
		f.refusesImport(exitFail, []string{"work", "settings:model"}, file, "import does not write there")
		if !maps.Equal(before, f.tree(kernel)) {
			t.Errorf("%s: import changed something", file)
		}
	}
	// No file is a link because of how HOME is written.
	f.config(`{"profiles": {"work": {"config": "base"}}}`)
	f.imports(exitOK, "work", "settings:env.TOKEN")
	f.says(workLocal+": settings:env.TOKEN\n", "")
	f.mode(workLocal, 0o600)
}

// A HOME that is not a whole path is read from the working directory, by the
// guard as by everything else. An extra_profiles directory that is not one is
// refused before anything is.
func TestImportWithRelativePaths(t *testing.T) {
	f := importFixture(t, `{}`, `{"model": "sonnet"}`, `{}`)
	other := f.profile("other", "o@example.com")
	if err := os.MkdirAll(filepath.Join(f.home, "prof"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(f.home)
	for _, file := range []string{"~/prof/settings.json", "~/prof/sub/x.json"} {
		f.config(`{"extra_profiles": {"extra": "prof"}, "profiles": {"work": {"settings_files": ["` + file + `"]}}}`)
		f.refusesImport(exitUsage, []string{"work", "settings:model"}, `extra_profiles.extra: "prof" must be absolute`)
	}
	t.Chdir(f.root)
	f.d.Env["HOME"] = "home"
	for _, file := range []string{other + "/settings.json", "~/.claude-other/settings.json", f.home + "/.claude-new/x.json"} {
		f.config(`{"profiles": {"work": {"settings_files": ["` + file + `"]}}}`)
		f.refusesImport(exitFail, []string{"work", "settings:model"}, file, "import does not write there")
	}
	f.config(`{"profiles": {"work": {"config": "base"}}}`)
	f.imports(exitOK, "work", "settings:model")
	f.holds(workLocal, `{"model": "sonnet"}`)
}

// The place of a profile's directory is not written either: a file made
// there would be in the directory's way.
func TestImportNotInThePlaceOfAProfilesDirectory(t *testing.T) {
	f := importFixture(t, `{}`, `{"model": "sonnet"}`, `{}`)
	if err := os.MkdirAll(filepath.Join(f.home, "store"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(f.home, ".claude")); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ link, target, file string }{
		{"", "", "~/.claude"},                     // nothing is there
		{".claude", "store/c", "~/store/c"},       // a link to nothing
		{".claude-l", "store/new", "~/store/new"}, // a link to nothing
		{"", "", "~/prof"},                        // an extra_profiles directory that is not there
	} {
		if c.link != "" {
			if err := os.Symlink(c.target, filepath.Join(f.home, c.link)); err != nil {
				t.Fatal(err)
			}
		}
		f.config(`{"extra_profiles": {"extra": "~/prof"}, "profiles": {"work": {"settings_files": ["` + c.file + `"]}}}`)
		f.refusesImport(exitFail, []string{"work", "settings:model"}, c.file, "import does not write there")
		if c.link != "" {
			if err := os.Remove(filepath.Join(f.home, c.link)); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// An extra_profiles directory that the configuration directory is in stops
// every import, and the refusal says which entry it is.
func TestImportNamesTheExtraProfile(t *testing.T) {
	f := importFixture(t, `{}`, `{"model": "sonnet"}`, `{}`)
	f.config(`{"extra_profiles": {"wide": "~/.config"}, "profiles": {"work": {"config": "base"}}}`)
	f.refusesImport(exitFail, []string{"work", "settings:model"}, workLocal, `extra_profiles has "wide" as ~/.config`, "import does not write there")
}

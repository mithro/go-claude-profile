package plugins

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func write(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// profileWith makes a profile directory with one marketplace, mine, whose
// clone holds the plugin tidy at ./plugins/tidy, and the plugin installed
// from it as Claude Code records it (2.1.339).
func profileWith(t *testing.T) (dir string, in Install) {
	t.Helper()
	dir = t.TempDir()
	market := filepath.Join(dir, "plugins", "marketplaces", "mine")
	write(t, filepath.Join(dir, "plugins", "known_marketplaces.json"),
		`{"mine": {"source": {"source": "github", "repo": "me/plugins"}, "installLocation": "`+market+`"}}`)
	write(t, filepath.Join(market, ".claude-plugin", "marketplace.json"), `{"name": "mine", "plugins": [
		{"name": "tidy", "version": "1.0.0", "source": "./plugins/tidy"},
		{"name": "pinned", "source": {"source": "url", "url": "https://example.com/pinned.git", "sha": "aaaa1111bbbb2222"}},
		{"name": "follows", "source": {"source": "url", "url": "https://example.com/follows.git"}},
		{"name": "escapes", "source": "../../elsewhere"}
	]}`)
	write(t, filepath.Join(market, "plugins", "tidy", ".claude-plugin", "plugin.json"), `{"name": "tidy", "version": "1.0.0"}`)
	write(t, filepath.Join(market, "plugins", "tidy", "skills", "tidy", "SKILL.md"), "tidy v1\n")
	cache := filepath.Join(dir, "plugins", "cache", "mine", "tidy", "1.0.0")
	write(t, filepath.Join(cache, ".claude-plugin", "plugin.json"), `{"name": "tidy", "version": "1.0.0"}`)
	write(t, filepath.Join(cache, "skills", "tidy", "SKILL.md"), "tidy v1\n")
	write(t, StorePath(dir), `{"version": 2, "plugins": {
		"tidy@mine": [{"scope": "user", "installPath": "`+cache+`", "version": "1.0.0", "gitCommitSha": "0123456789abcdef"}],
		"pinned@mine": [{"scope": "user", "installPath": "/nowhere", "version": "2.0.0", "gitCommitSha": "aaaa1111bbbb2222"}],
		"follows@mine": [{"scope": "user", "installPath": "/nowhere", "version": "3.0.0", "gitCommitSha": "cccc"}],
		"local@mine": [{"scope": "project", "projectPath": "/work/repo", "installPath": "/nowhere", "version": "1.0.0"}]
	}}`)
	ins, err := Installed(dir)
	if err != nil {
		t.Fatal(err)
	}
	in, ok := Find(ins, "tidy@mine", "user")
	if !ok {
		t.Fatalf("tidy@mine not found in %+v", ins)
	}
	return dir, in
}

func TestInstalled(t *testing.T) {
	dir, in := profileWith(t)
	if in.Name != "tidy" || in.Marketplace != "mine" || in.Version != "1.0.0" || in.GitCommitSha != "0123456789abcdef" {
		t.Errorf("tidy@mine = %+v", in)
	}
	ins, _ := Installed(dir)
	if len(ins) != 4 {
		t.Fatalf("%d entries, want 4", len(ins))
	}
	local, ok := Find(ins, "local@mine", "project")
	if !ok || local.ProjectPath != "/work/repo" {
		t.Errorf("local@mine = %+v, %v", local, ok)
	}
	none, err := Installed(t.TempDir())
	if err != nil || none != nil {
		t.Errorf("a profile with no plugins: %v, %v", none, err)
	}
	if name, market := SplitID("a@b@c"); name != "a@b" || market != "c" {
		t.Errorf("SplitID = %q, %q", name, market)
	}
}

// The copy is compared with the marketplace's by its files: what Python and
// Claude Code add beside them makes no difference, a changed, new or
// removed file does.
func TestCompareFiles(t *testing.T) {
	dir, in := profileWith(t)
	check := func(what string, want Verdict, why string) {
		t.Helper()
		c, err := Compare(dir, in)
		if err != nil {
			t.Fatal(err)
		}
		if c.Verdict != want || !strings.Contains(c.Why, why) {
			t.Errorf("%s: %+v, want verdict %d with %q", what, c, want, why)
		}
		if c.Version != "1.0.0" {
			t.Errorf("%s: version %q", what, c.Version)
		}
	}
	check("as installed", Same, "")
	offered := func() string {
		t.Helper()
		c, err := Compare(dir, in)
		if err != nil || !strings.HasPrefix(c.Offered, "files ") {
			t.Fatalf("Offered = %q, %v", c.Offered, err)
		}
		return c.Offered
	}
	first := offered()
	// What the installed copy holds does not change what is offered.
	write(t, filepath.Join(in.InstallPath, "extra"), "x")
	if offered() != first {
		t.Error("Offered changed with the installed copy")
	}
	os.Remove(filepath.Join(in.InstallPath, "extra"))
	write(t, filepath.Join(in.InstallPath, "skills", "tidy", "__pycache__", "x.cpython-313.pyc"), "bytecode")
	write(t, filepath.Join(in.InstallPath, ".in_use", "1234"), "")
	write(t, filepath.Join(in.InstallPath, ".orphaned_at"), "1")
	write(t, filepath.Join(dir, "plugins", "marketplaces", "mine", "plugins", "tidy", ".git", "HEAD"), "ref")
	check("with what others add", Same, "")

	market := filepath.Join(dir, "plugins", "marketplaces", "mine", "plugins", "tidy")
	write(t, filepath.Join(market, "skills", "tidy", "SKILL.md"), "tidy v1, mended\n")
	check("a file changed", Differs, "changed: skills/tidy/SKILL.md")
	if offered() == first {
		t.Error("Offered is the same with a file of the marketplace's changed")
	}
	write(t, filepath.Join(market, "skills", "tidy", "SKILL.md"), "tidy v1\n")
	write(t, filepath.Join(market, "LICENSE"), "MIT\n")
	check("a file added", Differs, "new: LICENSE")
	os.Remove(filepath.Join(market, "LICENSE"))
	os.Remove(filepath.Join(market, "skills", "tidy", "SKILL.md"))
	check("a file removed", Differs, "removed: skills/tidy/SKILL.md")
	os.RemoveAll(in.InstallPath)
	check("the copy missing", Differs, "missing")
}

func TestCompareOtherSources(t *testing.T) {
	dir, _ := profileWith(t)
	ins, _ := Installed(dir)
	compare := func(id string) Comparison {
		t.Helper()
		in, ok := Find(ins, id, "user")
		if !ok {
			in = Install{ID: id, Scope: "user"}
			in.Name, in.Marketplace = SplitID(id)
		}
		c, err := Compare(dir, in)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	if c := compare("pinned@mine"); c.Verdict != Same || c.Offered != "commit aaaa1111bbbb2222" {
		t.Errorf("pinned at the copy's commit: %+v", c)
	}
	in, _ := Find(ins, "pinned@mine", "user")
	in.GitCommitSha = "dddd"
	if c, _ := Compare(dir, in); c.Verdict != Differs || !strings.Contains(c.Why, "aaaa1111bbbb") {
		t.Errorf("pinned at another commit: %+v", c)
	}
	if c := compare("follows@mine"); c.Verdict != Unknown || c.Offered != "" || !strings.Contains(c.Why, "names no commit") {
		t.Errorf("a repository followed at its branch: %+v", c)
	}
	if c := compare("escapes@mine"); c.Verdict != Unknown || !strings.Contains(c.Why, "outside the marketplace") {
		t.Errorf("a source outside the clone: %+v", c)
	}
	if c := compare("gone@mine"); c.Verdict != NotOffered || !strings.Contains(c.Why, "no longer lists it") {
		t.Errorf("a plugin the marketplace dropped: %+v", c)
	}
	if c := compare("x@elsewhere"); c.Verdict != NotOffered || !strings.Contains(c.Why, "not in known_marketplaces.json") {
		t.Errorf("an unknown marketplace: %+v", c)
	}
}

// pluginRoot in the marketplace's metadata is put before a relative source.
func TestComparePluginRoot(t *testing.T) {
	dir, in := profileWith(t)
	market := filepath.Join(dir, "plugins", "marketplaces", "mine")
	write(t, filepath.Join(market, ".claude-plugin", "marketplace.json"),
		`{"name": "mine", "metadata": {"pluginRoot": "./plugins"}, "plugins": [{"name": "tidy", "source": "./tidy"}]}`)
	c, err := Compare(dir, in)
	if err != nil || c.Verdict != Same || c.Version != "1.0.0" {
		t.Errorf("Compare = %+v, %v", c, err)
	}
}

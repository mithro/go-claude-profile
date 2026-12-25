package config

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/mithro/go-claude-profile/internal/layers"
)

const editBefore = `{
    "tmp_dir": "/x/tmp",
    "chromes": {
        "work": {"account": "w@example.com"},
        "disc": {"purpose": "discord", "account": "w@example.com", "hosts": ["discord.com"]},
        "home": {"account": "h@example.com"}
    },
    "accounts": ["w@example.com", {"email": "h@example.com", "color": {"light": "#eb6834", "dark": "#f07a4a", "xterm": 208}}],
    "profiles": {
        "zed": {"account": "w@example.com", "chromes": ["work", "disc"]},
        "default": {"slice_limits": {"MemoryMax": "24G"}}
    },
    "display": {"mode": "auto", "vnc_display": 55}
}
`

func editConfig(t *testing.T, body string) (path, home string) {
	t.Helper()
	home = t.TempDir()
	path = filepath.Join(home, ".config", "claude-profile", "config.local.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o640); err != nil {
		t.Fatal(err)
	}
	return path, home
}

func TestSetDefaultChromeKeepsTheFile(t *testing.T) {
	path, home := editConfig(t, editBefore)
	before, err := Load(path, home)
	if err != nil {
		t.Fatal(err)
	}
	// Move an existing Chrome to the front; give a profile its first list.
	if err := SetDefaultChrome(path, home, "zed", "disc"); err != nil {
		t.Fatal(err)
	}
	if err := SetDefaultChrome(path, home, "default", "home"); err != nil {
		t.Fatal(err)
	}
	// A profile config.json does not mention yet.
	if err := SetDefaultChrome(path, home, "new", "work"); err != nil {
		t.Fatal(err)
	}
	after, err := Load(path, home)
	if err != nil {
		t.Fatalf("the edited file does not load: %v", err)
	}
	for prof, want := range map[string][]string{"zed": {"disc", "work"}, "default": {"home"}, "new": {"work"}} {
		if got := after.ProfileChromes(prof); !reflect.DeepEqual(got, want) {
			t.Errorf("%s chromes = %v, want %v", prof, got, want)
		}
	}
	// Nothing else changed.
	after.Profiles, before.Profiles = nil, nil
	if !reflect.DeepEqual(before, after) {
		t.Errorf("the rest of the config changed:\nbefore %+v\nafter  %+v", before, after)
	}
	data, _ := os.ReadFile(path)
	text := string(data)
	// Keys keep the file's order, at every level.
	order := []string{`"tmp_dir"`, `"chromes"`, `"work"`, `"disc"`, `"home"`, `"accounts"`, `"profiles"`, `"zed"`, `"default"`, `"new"`, `"display"`}
	last := -1
	for _, k := range order {
		i := strings.Index(text[last+1:], k)
		if i < 0 {
			t.Fatalf("%s is not after the key before it in:\n%s", k, text)
		}
		last += 1 + i
	}
	for _, want := range []string{`"hosts": ["discord.com"]`, `"xterm": 208`, `"vnc_display": 55`, `"MemoryMax": "24G"`, `"chromes": ["disc", "work"]`} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %s in:\n%s", want, text)
		}
	}
	if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o640 {
		t.Errorf("mode = %v, want 0640", fi.Mode().Perm())
	}
	entries, _ := os.ReadDir(filepath.Dir(path))
	if len(entries) != 1 {
		t.Errorf("temporary files left behind: %v", entries)
	}
}

func TestSetDefaultChromeRefusals(t *testing.T) {
	path, home := editConfig(t, editBefore)
	if err := SetDefaultChrome(path, home, "zed", "nope"); err == nil || !strings.Contains(err.Error(), `no Chrome named "nope"`) {
		t.Errorf("unknown Chrome: %v", err)
	}
	if data, _ := os.ReadFile(path); string(data) != editBefore {
		t.Error("a refused change rewrote the file")
	}

	// A config that does not load is not touched.
	bad, home2 := editConfig(t, `{"chromes": {"a": {"account": "x@example.com"}}, "typo_key": 1}`)
	if err := SetDefaultChrome(bad, home2, "p", "a"); err == nil {
		t.Error("an invalid config was edited")
	}
}

func TestSetDefaultChromeWritesThroughASymlink(t *testing.T) {
	path, home := editConfig(t, editBefore)
	real := filepath.Join(home, "dotfiles", "config.local.json")
	if err := os.MkdirAll(filepath.Dir(real), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path, real); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, path); err != nil {
		t.Fatal(err)
	}
	if err := SetDefaultChrome(path, home, "zed", "disc"); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Lstat(path); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Errorf("config.json is no longer a symlink: %v %v", fi, err)
	}
	f, err := Load(real, home)
	if err != nil || f.ProfileChromes("zed")[0] != "disc" {
		t.Errorf("the symlink's target was not written: %v %v", f, err)
	}
}

func TestOrderedRoundTrip(t *testing.T) {
	in := `{"b": [1, 2.50, "x<y", true, null], "a": {"z": {}, "y": []}, "c": [{"k": 1}, [1, 2]]}`
	v, err := parseOrdered([]byte(in))
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	writeOrdered(&b, v, "")
	want := `{
  "b": [1, 2.50, "x<y", true, null],
  "a": {
    "z": {},
    "y": []
  },
  "c": [
    {
      "k": 1
    },
    [1, 2]
  ]
}`
	if b.String() != want {
		t.Errorf("got:\n%s\nwant:\n%s", b.String(), want)
	}
	for _, bad := range []string{`{"a": 1} x`, `{"a": `, `[1,`} {
		if _, err := parseOrdered([]byte(bad)); err == nil {
			t.Errorf("parseOrdered(%q) succeeded", bad)
		}
	}
}

func TestSetDefaultChromeRefusesAKeyThatIsThereTwice(t *testing.T) {
	body := `{"chromes": {"a": {"account": "w@example.com"}, "b": {"account": "w@example.com"}},
 "profiles": {"zed": {"chromes": ["a"]}},
 "profiles": {"zed": {"chromes": ["a"]}}}
`
	path, home := editConfig(t, body)
	err := SetDefaultChrome(path, home, "zed", "b")
	if err == nil || !strings.Contains(err.Error(), "twice") {
		t.Fatalf("err = %v, want a refusal that names the key there twice", err)
	}
	if got, _ := os.ReadFile(path); string(got) != body {
		t.Errorf("the file was changed:\n%s", got)
	}
}

// Load reads "Profiles" as profiles: the edit changes that key, and adds
// no second one that would hide the profile's other settings.
func TestSetDefaultChromeChangesAFieldSpeltInAnotherCase(t *testing.T) {
	path, home := editConfig(t, `{"Chromes": {"a": {"account": "w@example.com"}, "b": {"account": "w@example.com"}},
 "Profiles": {"zed": {"account": "w@example.com", "Chromes": ["a"]}}}
`)
	if err := SetDefaultChrome(path, home, "zed", "b"); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(path)
	if strings.Contains(string(got), `"profiles"`) || strings.Contains(string(got), `"chromes"`) {
		t.Errorf("a second key was added beside the file's own:\n%s", got)
	}
	f, err := Load(path, home)
	if err != nil {
		t.Fatal(err)
	}
	if got := f.ProfileChromes("zed"); !reflect.DeepEqual(got, []string{"b", "a"}) {
		t.Errorf("chromes = %v", got)
	}
	if f.Profiles["zed"].Account != "w@example.com" {
		t.Errorf("the profile's account was lost: %+v", f.Profiles["zed"])
	}
}

// The file is replaced by a rename, never cut short and rewritten, also
// when a directory above it is a symlink (a ~/.config kept elsewhere).
func TestSetDefaultChromeBehindASymlinkedDirectory(t *testing.T) {
	_, home := editConfig(t, editBefore)
	real := filepath.Join(home, ".config")
	link := filepath.Join(home, "link")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(link, "claude-profile", "config.local.json")
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := SetDefaultChrome(path, home, "zed", "disc"); err != nil {
		t.Fatal(err)
	}
	after, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if os.SameFile(before, after) {
		t.Error("the file was rewritten in place, not replaced by a new one")
	}
	if fi, _ := os.Lstat(link); fi.Mode()&os.ModeSymlink == 0 {
		t.Error("the symlinked directory is no longer a symlink")
	}
	if after.Mode().Perm() != 0o640 {
		t.Errorf("mode %v", after.Mode().Perm())
	}
	left, _ := filepath.Glob(filepath.Join(real, "claude-profile", ".config.local.json.*"))
	if len(left) != 0 {
		t.Errorf("temporary files left: %v", left)
	}
}

func TestSetDefaultChromeThroughASymlinkStaysASymlinkAndIsReplacedWhole(t *testing.T) {
	path, home := editConfig(t, editBefore)
	real := filepath.Join(home, "dotfiles", "config.local.json")
	if err := os.MkdirAll(filepath.Dir(real), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path, real); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, path); err != nil {
		t.Fatal(err)
	}
	before, _ := os.Stat(real)
	if err := SetDefaultChrome(path, home, "zed", "disc"); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Lstat(path); fi.Mode()&os.ModeSymlink == 0 {
		t.Fatal("config.json is no longer a symlink")
	}
	after, _ := os.Stat(real)
	if os.SameFile(before, after) {
		t.Error("the file the symlink leads to was rewritten in place")
	}
	if f, err := Load(path, home); err != nil || f.ProfileChromes("zed")[0] != "disc" {
		t.Errorf("after: %v %v", f, err)
	}
}

func TestSetDefaultChromeThroughASymlinkToAFileNotThereYet(t *testing.T) {
	path, home := editConfig(t, editBefore)
	real := filepath.Join(home, "dotfiles", "config.local.json")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join("..", "..", "dotfiles", "config.local.json"), path); err != nil {
		t.Fatal(err)
	}
	// A link that leads nowhere does not load: the refusal must leave the
	// symlink as it is and make no file.
	if err := SetDefaultChrome(path, home, "zed", "disc"); !errors.Is(err, layers.ErrBrokenLink) {
		t.Fatalf("err = %v, want a broken link", err)
	}
	if fi, err := os.Lstat(path); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Errorf("config.json is no longer a symlink: %v %v", fi, err)
	}
	if _, err := os.Stat(real); err == nil {
		t.Error("a refused change made the file")
	}
}

// A change is judged by what loading the new text gives: one that would
// not have the effect asked for writes nothing.
func TestEditWritesNothingWhenItsCheckRefuses(t *testing.T) {
	path, home := editConfig(t, editBefore)
	changed := false
	err := edit(path, home, func(root *object, f *File) error {
		root.set("tmp_dir", "/elsewhere")
		changed = true
		return nil
	}, func(after *File) error {
		if after.TmpDir != "/elsewhere" {
			t.Errorf("the check was not given the new config: %q", after.TmpDir)
		}
		return errors.New("not what was asked for")
	})
	if !changed || err == nil || !strings.Contains(err.Error(), "not what was asked for") {
		t.Fatalf("err = %v", err)
	}
	if got, _ := os.ReadFile(path); string(got) != editBefore {
		t.Errorf("the file was changed:\n%s", got)
	}
	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(path), ".config.local.json.*")); len(left) != 0 {
		t.Errorf("temporary files left: %v", left)
	}
}

// A config.json already laid out as an edit writes it, the comment first,
// so an edit changes nothing but what it is asked to.
const configBefore = "{\n" + commentLine + `  "tmp_dir": "/x/tmp",
  "configs": {
    "work": {
      "exact": true,
      "claude_ai": {
        "connectors": ["a<b>"],
        "synced_plugins": false
      },
      "plugins": ["code-review@claude-plugins-official", "x@y"],
      "links": {
        "skills/x": "~/s/x"
      }
    },
    "bare": {}
  },
  "accounts": ["w@example.com"],
  "profiles": {
    "zed": {
      "account": "w@example.com",
      "session_limits": {
        "TasksMax": "100"
      }
    },
    "old": {
      "config": "bare",
      "account": "o@example.com"
    }
  },
  "display": {
    "mode": "auto",
    "vnc_display": 55
  }
}
`

func TestSetProfileConfigKeepsTheFile(t *testing.T) {
	path, home := editConfig(t, configBefore)
	// A profile that is there, without a config: the key is added after
	// the profile's others.
	if err := SetProfileConfig(path, home, "zed", "work"); err != nil {
		t.Fatal(err)
	}
	want := strings.Replace(configBefore, `      "session_limits": {
        "TasksMax": "100"
      }
    },`, `      "session_limits": {
        "TasksMax": "100"
      },
      "config": "work"
    },`, 1)
	if want == configBefore {
		t.Fatal("the expected text is the text before")
	}
	data, _ := os.ReadFile(path)
	if string(data) != want {
		t.Fatalf("after zed -> work:\n%s\nwant:\n%s", data, want)
	}

	// A profile config.json does not mention yet: added after the others.
	if err := SetProfileConfig(path, home, "new", "clean"); err != nil {
		t.Fatal(err)
	}
	want = strings.Replace(want, `      "config": "bare",
      "account": "o@example.com"
    }
  },`, `      "config": "bare",
      "account": "o@example.com"
    },
    "new": {
      "config": "clean"
    }
  },`, 1)
	if data, _ = os.ReadFile(path); string(data) != want {
		t.Fatalf("after new -> clean:\n%s\nwant:\n%s", data, want)
	}

	// A config that is there is replaced, where it is.
	if err := SetProfileConfig(path, home, "old", "clean"); err != nil {
		t.Fatal(err)
	}
	replaced := strings.Replace(want, `"config": "bare",`, `"config": "clean",`, 1)
	if replaced == want {
		t.Fatal("the expected text is the text before")
	}
	if data, _ = os.ReadFile(path); string(data) != replaced {
		t.Fatalf("after old -> clean:\n%s\nwant:\n%s", data, replaced)
	}

	// The same value again changes nothing.
	if err := SetProfileConfig(path, home, "old", "clean"); err != nil {
		t.Fatal(err)
	}
	if data, _ = os.ReadFile(path); string(data) != replaced {
		t.Errorf("the same config again changed the file:\n%s", data)
	}

	f, err := Load(path, home)
	if err != nil {
		t.Fatalf("the edited file does not load: %v", err)
	}
	for prof, want := range map[string]string{"zed": "work", "new": "clean", "old": "clean"} {
		if got := f.Profiles[prof].Config; got != want {
			t.Errorf("profiles.%s.config = %q, want %q", prof, got, want)
		}
	}
	if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o640 {
		t.Errorf("mode = %v, want 0640", fi.Mode().Perm())
	}
	if entries, _ := os.ReadDir(filepath.Dir(path)); len(entries) != 1 {
		t.Errorf("temporary files left behind: %v", entries)
	}
}

// What the file's owner wrote in another layout keeps its keys, their
// order and their values; the layout alone is normalised.
func TestSetProfileConfigKeepsEveryKey(t *testing.T) {
	path, home := editConfig(t, editBefore)
	before, err := Load(path, home)
	if err != nil {
		t.Fatal(err)
	}
	if err := SetProfileConfig(path, home, "zed", "clean"); err != nil {
		t.Fatal(err)
	}
	after, err := Load(path, home)
	if err != nil {
		t.Fatal(err)
	}
	if got := after.Profiles["zed"]; got.Config != "clean" || got.Account != "w@example.com" || !reflect.DeepEqual(got.Chromes, []string{"work", "disc"}) {
		t.Errorf("profiles.zed = %+v", got)
	}
	zed := after.Profiles["zed"]
	zed.Config = ""
	after.Profiles["zed"] = zed
	if !reflect.DeepEqual(before, after) {
		t.Errorf("more than the config changed:\nbefore %+v\nafter  %+v", before, after)
	}
	text, _ := os.ReadFile(path)
	last := -1
	for _, k := range []string{`"tmp_dir"`, `"chromes"`, `"accounts"`, `"profiles"`, `"zed"`, `"account"`, `"chromes"`, `"config": "clean"`, `"default"`, `"display"`} {
		i := strings.Index(string(text[last+1:]), k)
		if i < 0 {
			t.Fatalf("%s is not after the key before it in:\n%s", k, text)
		}
		last += 1 + i
	}
}

func TestSetProfileConfigWithoutAFile(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, ".config", "claude-profile", "config.local.json")
	// Neither the file nor its directory is there.
	if err := SetProfileConfig(path, home, "work", "clean"); err != nil {
		t.Fatal(err)
	}
	const want = `{
` + commentLine + `  "profiles": {
    "work": {
      "config": "clean"
    }
  }
}
`
	if data, _ := os.ReadFile(path); string(data) != want {
		t.Errorf("config.json:\n%s\nwant:\n%s", data, want)
	}
	if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != 0o644 {
		t.Errorf("a new config.json: %v, %v, want mode 0644", fi, err)
	}
}

func TestSetProfileConfigWithoutProfiles(t *testing.T) {
	// A file with no profiles key: it is added at the end.
	path, home := editConfig(t, "{\n  \"tmp_dir\": \"/x/tmp\",\n  \"configs\": {\n    \"work\": {}\n  }\n}\n")
	if err := SetProfileConfig(path, home, "p", "work"); err != nil {
		t.Fatal(err)
	}
	want := "{\n" + commentLine + "  \"tmp_dir\": \"/x/tmp\",\n  \"configs\": {\n    \"work\": {}\n  },\n  \"profiles\": {\n    \"p\": {\n      \"config\": \"work\"\n    }\n  }\n}\n"
	if data, _ := os.ReadFile(path); string(data) != want {
		t.Errorf("config.json:\n%s\nwant:\n%s", data, want)
	}

	// An empty file's worth, and an empty profiles.
	for _, body := range []string{`{}`, `{"profiles": {}}`, `{"profiles": {"p": {}}}`} {
		path, home := editConfig(t, body)
		if err := SetProfileConfig(path, home, "p", "clean"); err != nil {
			t.Fatalf("%s: %v", body, err)
		}
		want := "{\n" + commentLine + "  \"profiles\": {\n    \"p\": {\n      \"config\": \"clean\"\n    }\n  }\n}\n"
		if data, _ := os.ReadFile(path); string(data) != want {
			t.Errorf("%s became:\n%s\nwant:\n%s", body, data, want)
		}
	}

	// A key Load reads whatever its case is the one changed: no second
	// profiles, no second config, beside it.
	path, home = editConfig(t, `{"Profiles": {"p": {"Config": "clean"}}, "configs": {"work": {}}}`)
	if err := SetProfileConfig(path, home, "p", "work"); err != nil {
		t.Fatal(err)
	}
	want = "{\n" + commentLine + "  \"Profiles\": {\n    \"p\": {\n      \"Config\": \"work\"\n    }\n  },\n  \"configs\": {\n    \"work\": {}\n  }\n}\n"
	if data, _ := os.ReadFile(path); string(data) != want {
		t.Errorf("config.json:\n%s\nwant:\n%s", data, want)
	}
}

func TestSetProfileConfigRefusals(t *testing.T) {
	path, home := editConfig(t, configBefore)
	unchanged := func(what string) {
		t.Helper()
		if data, _ := os.ReadFile(path); string(data) != configBefore {
			t.Errorf("%s: a refused change rewrote the file:\n%s", what, data)
		}
		if entries, _ := os.ReadDir(filepath.Dir(path)); len(entries) != 1 {
			t.Errorf("%s: temporary files left behind: %v", what, entries)
		}
	}
	err := SetProfileConfig(path, home, "zed", "nope")
	if err == nil || !strings.Contains(err.Error(), `no config named "nope"`) || !strings.Contains(err.Error(), "(configs: clean, bare, work)") {
		t.Errorf("unknown config: %v", err)
	}
	unchanged("unknown config")
	if err := SetProfileConfig(path, home, "zed", ""); err == nil {
		t.Error("an empty config name was accepted")
	}
	unchanged("empty config")

	// The default profile is not managed: it has none.
	if err := SetProfileConfig(path, home, "default", "work"); err == nil || !strings.Contains(err.Error(), "profiles.default: ~/.claude is Claude Desktop's") {
		t.Errorf("the default profile: %v", err)
	}
	unchanged("the default profile")

	// A name no profile can have.
	if err := SetProfileConfig(path, home, "Not A Profile", "work"); err == nil || !strings.Contains(err.Error(), "invalid profile name") {
		t.Errorf("an invalid profile name: %v", err)
	}
	unchanged("an invalid profile name")

	// A config that does not load is not touched.
	const broken = `{"configs": {"work": {}}, "typo_key": 1}`
	bad, home2 := editConfig(t, broken)
	if err := SetProfileConfig(bad, home2, "p", "work"); err == nil {
		t.Error("an invalid config was edited")
	}
	if data, _ := os.ReadFile(bad); string(data) != broken {
		t.Errorf("an invalid config was rewritten:\n%s", data)
	}

	// With no file, an unknown config makes none.
	home3 := t.TempDir()
	absent := filepath.Join(home3, ".config", "claude-profile", "config.local.json")
	if err := SetProfileConfig(absent, home3, "p", "work"); err == nil || !strings.Contains(err.Error(), "(configs: clean)") {
		t.Errorf("unknown config, no file: %v", err)
	}
	if _, err := os.Stat(absent); err == nil {
		t.Error("a refused change made a config.json")
	}
}

func TestSetProfileConfigWritesThroughASymlink(t *testing.T) {
	path, home := editConfig(t, configBefore)
	real := filepath.Join(home, "dotfiles", "config.local.json")
	if err := os.MkdirAll(filepath.Dir(real), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path, real); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, path); err != nil {
		t.Fatal(err)
	}
	if err := SetProfileConfig(path, home, "zed", "bare"); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Lstat(path); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Errorf("config.json is no longer a symlink: %v %v", fi, err)
	}
	f, err := Load(real, home)
	if err != nil || f.Profiles["zed"].Config != "bare" {
		t.Errorf("the symlink's target was not written: %v %v", f, err)
	}
}

// commentLine is the first line inside the braces of every file the
// writer writes.
const commentLine = `  "_comment": "` + ManagedComment + `",` + "\n"

// Every write puts the note first, with the fixed text, whatever the
// file had; every other key keeps its place and its value.
func TestEveryWritePutsTheCommentFirst(t *testing.T) {
	const rest = `  "tmp_dir": "/x/tmp",
  "chromes": {
    "work": {
      "account": "w@example.com"
    }
  },
  "profiles": {
    "zed": {
      "chromes": ["work"],
      "config": "clean"
    }
  }
}
`
	const want = "{\n" + commentLine + rest
	cases := map[string]string{
		"no comment":      `{"tmp_dir": "/x/tmp", "chromes": {"work": {"account": "w@example.com"}}, "profiles": {"zed": {"chromes": ["work"]}}}`,
		"already first":   `{"_comment": "` + ManagedComment + `", "tmp_dir": "/x/tmp", "chromes": {"work": {"account": "w@example.com"}}, "profiles": {"zed": {"chromes": ["work"]}}}`,
		"other text":      `{"_comment": "mine, keep out", "tmp_dir": "/x/tmp", "chromes": {"work": {"account": "w@example.com"}}, "profiles": {"zed": {"chromes": ["work"]}}}`,
		"in the middle":   `{"tmp_dir": "/x/tmp", "_comment": "` + ManagedComment + `", "chromes": {"work": {"account": "w@example.com"}}, "profiles": {"zed": {"chromes": ["work"]}}}`,
		"at the end":      `{"tmp_dir": "/x/tmp", "chromes": {"work": {"account": "w@example.com"}}, "profiles": {"zed": {"chromes": ["work"]}}, "_comment": "old"}`,
		"in another case": `{"tmp_dir": "/x/tmp", "_Comment": "old", "chromes": {"work": {"account": "w@example.com"}}, "profiles": {"zed": {"chromes": ["work"]}}}`,
		"in two cases":    `{"_COMMENT": "a", "tmp_dir": "/x/tmp", "chromes": {"work": {"account": "w@example.com"}}, "_comment": "b", "profiles": {"zed": {"chromes": ["work"]}}}`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			path, home := editConfig(t, body)
			if err := SetProfileConfig(path, home, "zed", "clean"); err != nil {
				t.Fatal(err)
			}
			if data, _ := os.ReadFile(path); string(data) != want {
				t.Errorf("config.json:\n%s\nwant:\n%s", data, want)
			}
			// The other writer, on what is now a file with the comment:
			// nothing moves.
			if err := SetDefaultChrome(path, home, "zed", "work"); err != nil {
				t.Fatal(err)
			}
			if data, _ := os.ReadFile(path); string(data) != want {
				t.Errorf("after SetDefaultChrome:\n%s\nwant:\n%s", data, want)
			}
		})
	}
}

// firstComment is the text the first release of the key wrote (issue #29).
// It said the file should not be modified by hand, which was not true.
const firstComment = "This file is managed by claude-profile and should not be modified by hand. " +
	"To change it, use the commands that claude-profile help lists."

// A file that holds the first release's text gets the present one at the
// next write, by either writer: nobody has to delete the old line.
func TestAWriteReplacesTheFirstReleasesComment(t *testing.T) {
	if ManagedComment == firstComment {
		t.Fatal("ManagedComment is still the text that says the file should not be modified by hand")
	}
	const body = `{
  "_comment": "` + firstComment + `",
  "tmp_dir": "/x/tmp",
  "chromes": {
    "work": {
      "account": "w@example.com"
    }
  },
  "profiles": {
    "zed": {
      "chromes": ["work"],
      "config": "clean"
    }
  }
}
`
	want := strings.Replace(body, firstComment, ManagedComment, 1)
	writers := map[string]func(path, home string) error{
		"SetProfileConfig": func(path, home string) error { return SetProfileConfig(path, home, "zed", "clean") },
		"SetDefaultChrome": func(path, home string) error { return SetDefaultChrome(path, home, "zed", "work") },
	}
	for name, write := range writers {
		t.Run(name, func(t *testing.T) {
			path, home := editConfig(t, body)
			if err := write(path, home); err != nil {
				t.Fatal(err)
			}
			data, _ := os.ReadFile(path)
			if string(data) != want {
				t.Errorf("config.json:\n%s\nwant:\n%s", data, want)
			}
			if strings.Contains(string(data), "should not be modified by hand") {
				t.Errorf("the old text is still in:\n%s", data)
			}
		})
	}
}

func TestSetDefaultChromePutsTheCommentFirst(t *testing.T) {
	path, home := editConfig(t, editBefore)
	if err := SetDefaultChrome(path, home, "zed", "disc"); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	if !strings.HasPrefix(string(data), "{\n"+commentLine+"  \"tmp_dir\": \"/x/tmp\",\n") {
		t.Errorf("the comment is not the first key of:\n%s", data)
	}
	if n := strings.Count(string(data), `"_comment"`); n != 1 {
		t.Errorf("%d _comment keys in:\n%s", n, data)
	}
}

// A _comment that is not a string is a file Load rejects, so it is not
// edited: the writer does not repair what the reader refuses.
func TestEditRefusesACommentLoadRejects(t *testing.T) {
	const body = `{"_comment": 5, "chromes": {"a": {"account": "x@example.com"}}}`
	path, home := editConfig(t, body)
	if err := SetDefaultChrome(path, home, "p", "a"); err == nil || !strings.Contains(err.Error(), "_comment: must be a string") {
		t.Errorf("err = %v", err)
	}
	if data, _ := os.ReadFile(path); string(data) != body {
		t.Errorf("the file was rewritten:\n%s", data)
	}
}

// A _comment there twice in the same spelling is a key there twice, and is
// refused as any other is: the writer replaces a _comment, but does not
// choose between two. Load reads such a file (the last of a repeated key
// wins there, for every key), so it is the writes that say so.
func TestEditRefusesACommentThatIsThereTwice(t *testing.T) {
	const body = `{"_comment": "a", "_comment": "b", "chromes": {"a": {"account": "x@example.com"}, "b": {"account": "x@example.com"}}, "profiles": {"zed": {"chromes": ["a"]}}}`
	const want = `the key "_comment" is there twice in one object`
	writes := map[string]func(path, home string) error{
		"SetDefaultChrome": func(path, home string) error { return SetDefaultChrome(path, home, "zed", "b") },
		"SetProfileConfig": func(path, home string) error { return SetProfileConfig(path, home, "zed", "clean") },
	}
	for name, write := range writes {
		t.Run(name, func(t *testing.T) {
			path, home := editConfig(t, body)
			if _, err := Load(path, home); err != nil {
				t.Fatalf("Load refuses the file: %v", err)
			}
			if err := write(path, home); err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("err = %v, want %q", err, want)
			}
			if data, _ := os.ReadFile(path); string(data) != body {
				t.Errorf("the file was rewritten:\n%s", data)
			}
		})
	}
}

// A refused change adds no comment either: nothing is written.
func TestARefusedEditAddsNoComment(t *testing.T) {
	path, home := editConfig(t, editBefore)
	if err := SetProfileConfig(path, home, "zed", "nope"); err == nil {
		t.Fatal("an unknown config was recorded")
	}
	if data, _ := os.ReadFile(path); string(data) != editBefore {
		t.Errorf("the file was rewritten:\n%s", data)
	}
}

// RecordNewProfile writes the config and the account of a profile in one
// change, and leaves an account the file already gives the profile.
func TestRecordNewProfile(t *testing.T) {
	path, home := editConfig(t, `{"configs": {"work": {"account": "w@example.com"}}, "profiles": {"old": {"account": "o@example.com"}}}`)
	if err := RecordNewProfile(path, home, "work", "work", "w@example.com"); err != nil {
		t.Fatal(err)
	}
	if err := RecordNewProfile(path, home, "old", "work", "w@example.com"); err != nil {
		t.Fatal(err)
	}
	if err := RecordNewProfile(path, home, "bare", "clean", ""); err != nil {
		t.Fatal(err)
	}
	f, err := Load(path, home)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]Profile{
		"work": {Config: "work", Account: "w@example.com"},
		"old":  {Config: "work", Account: "o@example.com"},
		"bare": {Config: "clean"},
	}
	if !reflect.DeepEqual(f.Profiles, want) {
		t.Errorf("profiles = %+v, want %+v", f.Profiles, want)
	}
	data, _ := os.ReadFile(path)
	if strings.Contains(string(data), `"account": ""`) {
		t.Errorf("an empty account was written:\n%s", data)
	}
}

func TestEditWritesOnlyTheLocalFile(t *testing.T) {
	const base = `{"profiles": {"work": {"account": "w@example.com"}}, "configs": {"mine": {}}}`
	path, home := configFiles(t, map[string]string{BaseFile: base})
	if err := SetProfileConfig(path, home, "work", "mine"); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(filepath.Join(filepath.Dir(path), BaseFile)); string(data) != base {
		t.Errorf("the base file was changed:\n%s", data)
	}
	want := "{\n" + commentLine + "  \"profiles\": {\n    \"work\": {\n      \"config\": \"mine\"\n    }\n  }\n}\n"
	if data, _ := os.ReadFile(path); string(data) != want {
		t.Errorf("config.local.json:\n%s\nwant:\n%s", data, want)
	}
	f, err := Load(path, home)
	if err != nil {
		t.Fatal(err)
	}
	if p := f.Profiles["work"]; p.Config != "mine" || p.Account != "w@example.com" {
		t.Errorf("profiles.work = %+v", p)
	}
}

// A colour that only the base file has is cleared by an entry without one
// in the local file, which takes the base's entry's place.
func TestClearAccountColourOfTheBaseFile(t *testing.T) {
	const base = `{"accounts": [{"email": "w@example.com", "color": {"light": "#eb6834", "dark": "#f07a4a", "xterm": 208}}]}`
	path, home := configFiles(t, map[string]string{BaseFile: base})
	if err := ClearAccountColour(path, home, "w@example.com"); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(filepath.Join(filepath.Dir(path), BaseFile)); string(data) != base {
		t.Errorf("the base file was changed:\n%s", data)
	}
	want := "{\n" + commentLine + "  \"accounts\": [\"w@example.com\"]\n}\n"
	if data, _ := os.ReadFile(path); string(data) != want {
		t.Errorf("config.local.json:\n%s\nwant:\n%s", data, want)
	}
	f, err := Load(path, home)
	if err != nil {
		t.Fatal(err)
	}
	if _, src := f.ColourFor("w@example.com"); src != ColourFromFallback {
		t.Errorf("the colour is from %s", src)
	}
}

// The base and host files are the ones beside the local file, also when that
// is a link into another directory: the file it leads to is rewritten.
func TestEditThroughASymlinkReadsTheFilesBesideTheLink(t *testing.T) {
	path, home := configFiles(t, map[string]string{
		BaseFile: `{"chromes": {"a": {"account": "w@example.com"}}}`,
	})
	real := filepath.Join(home, "dotfiles", LocalFile)
	if err := os.MkdirAll(filepath.Dir(real), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{LocalFile: "{}", BaseFile: "not JSON"} {
		if err := os.WriteFile(filepath.Join(filepath.Dir(real), name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(real, path); err != nil {
		t.Fatal(err)
	}
	if err := SetDefaultChrome(path, home, "zed", "a"); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Lstat(path); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Errorf("the local file is no longer a symlink: %v %v", fi, err)
	}
	want := "{\n" + commentLine + "  \"profiles\": {\n    \"zed\": {\n      \"chromes\": [\"a\"]\n    }\n  }\n}\n"
	if data, _ := os.ReadFile(real); string(data) != want {
		t.Errorf("the link's target:\n%s\nwant:\n%s", data, want)
	}
}

// A change that is refused is reported of the local file under its own
// name, not the temporary file the new text was judged in.
func TestRefusedEditNamesTheLocalFile(t *testing.T) {
	for what, base := range map[string]string{"alone": "", "with a base file": `{}`} {
		files := map[string]string{LocalFile: `{}`}
		if base != "" {
			files[BaseFile] = base
		}
		path, home := configFiles(t, files)
		err := SetProfileConfig(path, home, "Not A Profile", "clean")
		want := path + ": profiles: "
		if base != "" {
			want = filepath.Dir(path) + ": config.base.json and config.local.json together: profiles: "
		}
		if err == nil || !strings.Contains(err.Error(), "nothing was written: "+want) {
			t.Errorf("%s: err = %v, want it to have %q", what, err, want)
		}
	}
}

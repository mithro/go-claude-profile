package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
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
	path = filepath.Join(home, ".config", "claude-profile", "config.json")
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
	real := filepath.Join(home, "dotfiles", "config.json")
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

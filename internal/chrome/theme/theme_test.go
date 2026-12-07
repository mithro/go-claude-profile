package theme

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/mithro/go-claude-profile/internal/colour"
)

// Two colours an account may be configured with, for the tests that need
// a theme and another one.
var (
	orange = colour.Colour{Light: "#eb6834", Dark: "#f07a4a", Xterm: 208}
	blue   = colour.Colour{Light: "#2a78d6", Dark: "#3987e5", Xterm: 39}
)

func TestIDForPath(t *testing.T) {
	// printf '%s' PATH | sha256sum | cut -c1-32 | tr 0-9a-f a-p
	if got := IDForPath("/home/someone/.local/share/claude-chrome/themes/claude-example-com"); got != "anfjodibmphngiljbebkaaibdlobhngi" {
		t.Errorf("got %s", got)
	}
}

func TestExtensionIDResolvesLinks(t *testing.T) {
	dir := t.TempDir()
	real := filepath.Join(dir, "real")
	os.Mkdir(real, 0o755)
	link := filepath.Join(dir, "link")
	os.Symlink(real, link)
	a, err := ExtensionID(link)
	if err != nil {
		t.Fatal(err)
	}
	r, _ := filepath.EvalSymlinks(real)
	if a != IDForPath(r) {
		t.Errorf("%s != %s", a, IDForPath(r))
	}
	if path, id, err := Resolve(link); err != nil || path != r || id != a {
		t.Errorf("Resolve: %s %s %v", path, id, err)
	}
	if _, _, err := Resolve(filepath.Join(dir, "none")); err == nil {
		t.Error("a directory that does not exist has an ID")
	}
}

func TestManifest(t *testing.T) {
	cols := []colour.Colour{{Light: "#eb6834", Dark: "#f07a4a", Xterm: 208}, {Light: "#2a78d6", Dark: "#3987e5", Xterm: 39}}
	cols = append(cols, colour.Reserved) // an account without a configured colour
	for _, c := range cols {
		m, err := NewManifest("x", c)
		if err != nil {
			t.Fatal(err)
		}
		cs := m.Theme.Colors
		for _, k := range []string{"frame", "frame_inactive", "toolbar", "tab_text", "ntp_background"} {
			if _, ok := cs[k]; !ok {
				t.Errorf("%s missing", k)
			}
		}
		if light, _ := parse(c.Light); cs["frame"] != light {
			t.Errorf("frame %v is not the exact colour %s", cs["frame"], c.Light)
		}
		// Text on the toolbar and the new tab page reads.
		if r := Contrast(cs["tab_text"], cs["toolbar"]); r < 4.5 {
			t.Errorf("%s: tab text contrast %.1f", c.Light, r)
		}
		if r := Contrast(cs["ntp_text"], cs["ntp_background"]); r < 4.5 {
			t.Errorf("%s: ntp contrast %.1f", c.Light, r)
		}
		if m.ManifestVersion != 3 {
			t.Error("not MV3")
		}
	}
	if _, err := NewManifest("x", colour.Colour{Light: "red", Dark: "#000000"}); err == nil {
		t.Error("bad colour accepted")
	}
}

func TestWriteAndStatus(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "themes", "a")
	m, _ := NewManifest("a", colour.Colour{Light: "#7a52cc", Dark: "#af87ff", Xterm: 141})
	if changed, err := Write(dir, m); err != nil || !changed {
		t.Fatalf("%v %v", changed, err)
	}
	if changed, _ := Write(dir, m); changed {
		t.Error("rewrote an identical manifest")
	}
	var back Manifest
	data, _ := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if err := json.Unmarshal(data, &back); err != nil || back.Theme.Colors["frame"] != m.Theme.Colors["frame"] {
		t.Errorf("%s %v", data, err)
	}
	id, _ := ExtensionID(dir)
	udd := t.TempDir()
	if s, err := Status(udd, id); err != nil || s != Missing {
		t.Errorf("no Preferences: %s %v", s, err)
	}
	os.MkdirAll(filepath.Join(udd, "Default"), 0o755)
	write := func(v any) {
		b, _ := json.Marshal(v)
		os.WriteFile(filepath.Join(udd, "Default", "Preferences"), b, 0o644)
	}
	write(map[string]any{"extensions": map[string]any{"theme": map[string]any{"id": "user_color_theme_id"}}})
	if s, _ := Status(udd, id); s != Seeded {
		t.Errorf("seed theme: %s", s)
	}
	// Named as the theme in use, but not registered: Chrome shows its
	// default colours (issue #30's spike).
	write(map[string]any{"extensions": map[string]any{"theme": map[string]any{"id": id}}})
	if s, _ := Status(udd, id); s != Missing {
		t.Errorf("named but not registered: %s", s)
	}
	reg := map[string]any{id: map[string]any{"location": 4, "path": dir}}
	write(map[string]any{"extensions": map[string]any{"settings": reg}})
	if s, _ := Status(udd, id); s != Missing {
		t.Errorf("registered but another theme in use: %s", s)
	}
	write(map[string]any{"extensions": map[string]any{"theme": map[string]any{"id": id}, "settings": reg}})
	if s, _ := Status(udd, id); s != OK {
		t.Errorf("installed: %s", s)
	}
	os.WriteFile(filepath.Join(udd, "Default", "Preferences"), []byte("{"), 0o644)
	if _, err := Status(udd, id); err == nil {
		t.Error("broken Preferences read")
	}
}

func TestSlug(t *testing.T) {
	if s := Slug("Claude@Example.com"); s != "claude-example-com" {
		t.Error(s)
	}
}

// Chrome keeps the colours it built from the manifest in "Cached Theme.pak"
// in the theme's directory and reuses it, so a changed manifest takes that
// file with it; an unchanged one leaves Chrome's file alone.
func TestWriteDropsChromesCacheOfOldColours(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "themes", "a")
	pak := filepath.Join(dir, CachedPack)
	has := func() bool { _, err := os.Stat(pak); return err == nil }
	chromeBuilds := func(at time.Time) {
		t.Helper()
		if err := os.WriteFile(pak, []byte("pak"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(pak, at, at); err != nil {
			t.Fatal(err)
		}
	}
	a, _ := NewManifest("a", orange)
	b, _ := NewManifest("a", blue)
	if _, err := Write(dir, a); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(filepath.Join(dir, "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	chromeBuilds(fi.ModTime().Add(time.Second))
	if changed, err := Write(dir, a); err != nil || changed || !has() {
		t.Errorf("the same colour: changed %v, cache kept %v, %v", changed, has(), err)
	}
	if changed, err := Write(dir, b); err != nil || !changed || has() {
		t.Errorf("another colour: changed %v, cache kept %v, %v", changed, has(), err)
	}
	// A manifest rewritten by an older claude-chrome, which left the cache:
	// the cache is older than the manifest it should have been built from.
	chromeBuilds(fi.ModTime().Add(-time.Hour))
	if changed, err := Write(dir, b); err != nil || changed || has() {
		t.Errorf("a cache older than its manifest: changed %v, cache kept %v, %v", changed, has(), err)
	}
}

// Made tells a manifest claude-chrome wrote from any other.
func TestMade(t *testing.T) {
	dir := t.TempDir()
	if Made(dir) {
		t.Error("a directory without a manifest")
	}
	m, _ := NewManifest("me@example.invalid", orange)
	if _, err := Write(dir, m); err != nil {
		t.Fatal(err)
	}
	if !Made(dir) {
		t.Error("the manifest Write wrote")
	}
	for name, content := range map[string]string{
		"with a script":   `{"manifest_version": 3, "name": "claude-chrome x", "version": "1", "description": "d", "theme": {"colors": {"frame": [1, 2, 3]}}, "background": {"service_worker": "background.js"}}`,
		"with images":     `{"manifest_version": 3, "name": "claude-chrome x", "version": "1", "description": "d", "theme": {"colors": {"frame": [1, 2, 3]}, "images": {"theme_frame": "x.png"}}}`,
		"of another name": `{"manifest_version": 3, "name": "mine", "version": "1", "description": "d", "theme": {"colors": {"frame": [1, 2, 3]}}}`,
		"not a theme":     `{"manifest_version": 3, "name": "claude-chrome x", "version": "1", "description": "d"}`,
		"not JSON":        `{`,
	} {
		os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(content), 0o644)
		if Made(dir) {
			t.Errorf("a manifest %s", name)
		}
	}
}

// Install registers nothing that someone else could write: see Check.
func TestInstallChecksWhoCanWrite(t *testing.T) {
	uid := os.Getuid()
	m, _ := NewManifest("me@example.invalid", orange)
	setup := func(t *testing.T) (themes, dir string) {
		themes = filepath.Join(t.TempDir(), "claude-chrome", "themes")
		dir = filepath.Join(themes, "me-example-invalid")
		path, id, err := Install(themes, dir, m, uid)
		if err != nil {
			t.Fatal(err)
		}
		if p, i, _ := Resolve(dir); p != path || i != id || !Made(dir) {
			t.Fatalf("%s %s", path, id)
		}
		return themes, dir
	}
	t.Run("what it makes is the user's alone", func(t *testing.T) {
		themes, dir := setup(t)
		for _, p := range []string{themes, dir, filepath.Join(dir, "manifest.json")} {
			if fi, err := os.Stat(p); err != nil || fi.Mode().Perm()&0o022 != 0 {
				t.Errorf("%s: %v %v", p, fi.Mode(), err)
			}
		}
		if err := Check(themes, dir, uid); err != nil {
			t.Error(err)
		}
	})
	unsafe := func(t *testing.T, err error, path, why string) {
		t.Helper()
		var u *Unsafe
		if !errors.As(err, &u) || u.Path != path || u.Why != why {
			t.Errorf("got %v, want %s %s", err, path, why)
		}
	}
	t.Run("another user's", func(t *testing.T) {
		themes, dir := setup(t)
		real, _ := filepath.EvalSymlinks(themes)
		why := fmt.Sprintf("belongs to user %d, not to user %d", uid, uid+1)
		unsafe(t, Check(themes, dir, uid+1), real, why)
		_, _, err := Install(themes, dir, m, uid+1)
		unsafe(t, err, real, why)
	})
	for name, tc := range map[string]struct {
		mode os.FileMode
		why  string
	}{
		"group":    {0o020, "can be written by its group"},
		"everyone": {0o002, "can be written by everyone"},
		"both":     {0o022, "can be written by its group and by everyone"},
	} {
		t.Run("writable by "+name, func(t *testing.T) {
			themes, dir := setup(t)
			real, _ := filepath.EvalSymlinks(dir)
			for _, p := range []string{filepath.Dir(real), real, filepath.Join(real, "manifest.json")} {
				fi, _ := os.Stat(p)
				os.Chmod(p, fi.Mode().Perm()|tc.mode)
				unsafe(t, Check(themes, dir, uid), p, tc.why)
				_, _, err := Install(themes, dir, m, uid)
				unsafe(t, err, p, tc.why)
				os.Chmod(p, fi.Mode().Perm())
				if err := Check(themes, dir, uid); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
	t.Run("a manifest that is a link, and a theme that is a file", func(t *testing.T) {
		themes, dir := setup(t)
		real, _ := filepath.EvalSymlinks(dir)
		manifest := filepath.Join(real, "manifest.json")
		os.Rename(manifest, filepath.Join(themes, "elsewhere.json"))
		os.Symlink(filepath.Join(themes, "elsewhere.json"), manifest)
		unsafe(t, Check(themes, dir, uid), manifest, "is not a regular file")
		_, _, err := Install(themes, dir, m, uid)
		unsafe(t, err, manifest, "is not a regular file")
		os.RemoveAll(dir)
		os.WriteFile(dir, nil, 0o644)
		unsafe(t, Check(themes, dir, uid), real, "is not a directory")
	})
	t.Run("the directories are checked where their links lead", func(t *testing.T) {
		root := t.TempDir()
		realThemes, realDir := filepath.Join(root, "real-themes"), filepath.Join(root, "real-theme")
		os.Mkdir(realThemes, 0o755)
		os.Mkdir(realDir, 0o755)
		themes := filepath.Join(root, "themes")
		os.Symlink(realThemes, themes)
		dir := filepath.Join(themes, "x")
		os.Symlink(realDir, dir)
		path, _, err := Install(themes, dir, m, uid)
		if r, _ := filepath.EvalSymlinks(realDir); err != nil || path != r {
			t.Fatalf("%s %v", path, err)
		}
		r, _ := filepath.EvalSymlinks(realDir)
		os.Chmod(realDir, 0o775)
		unsafe(t, Check(themes, dir, uid), r, "can be written by its group")
		os.Chmod(realDir, 0o755)
		rt, _ := filepath.EvalSymlinks(realThemes)
		os.Chmod(realThemes, 0o777)
		unsafe(t, Check(themes, dir, uid), rt, "can be written by its group and by everyone")
	})
	t.Run("nothing is written into a directory that fails", func(t *testing.T) {
		themes := filepath.Join(t.TempDir(), "themes")
		dir := filepath.Join(themes, "x")
		os.MkdirAll(dir, 0o755)
		os.Chmod(dir, 0o777)
		if _, _, err := Install(themes, dir, m, uid); err == nil {
			t.Fatal("no error")
		}
		if names, _ := os.ReadDir(dir); len(names) != 0 {
			t.Errorf("%v", names)
		}
	})
}

// The manifest holds a theme and nothing else: no key through which Chrome
// would run a file of the directory (background, content_scripts, ...).
func TestManifestKeys(t *testing.T) {
	m, _ := NewManifest("x", orange)
	data, _ := json.Marshal(m)
	var top map[string]json.RawMessage
	json.Unmarshal(data, &top)
	keys := slices.Sorted(maps.Keys(top))
	if !slices.Equal(keys, []string{"description", "manifest_version", "name", "theme", "version"}) {
		t.Errorf("manifest keys %v", keys)
	}
	var th map[string]json.RawMessage
	json.Unmarshal(top["theme"], &th)
	if len(th) != 1 || th["colors"] == nil {
		t.Errorf("theme keys %v", th)
	}
}

// Chrome's cache that cannot be removed is told apart from a manifest that
// could not be written, which it is not.
func TestStalePack(t *testing.T) {
	themes := filepath.Join(t.TempDir(), "themes")
	dir := filepath.Join(themes, "x")
	pack := filepath.Join(dir, CachedPack)
	os.MkdirAll(filepath.Join(pack, "in the way"), 0o755)
	m, _ := NewManifest("x", orange)
	changed, err := Write(dir, m)
	var stale *StalePack
	if !changed || !errors.As(err, &stale) || stale.Path != pack || !Made(dir) {
		t.Fatalf("%v %v", changed, err)
	}
	m2, _ := NewManifest("x", blue)
	path, id, err := Install(themes, dir, m2, os.Getuid())
	stale = nil
	if p, i, _ := Resolve(dir); !errors.As(err, &stale) || stale.Path != pack || path != p || id != i || id == "" {
		t.Errorf("%s %s %v", path, id, err)
	}
	// A manifest that cannot be written is another error.
	os.RemoveAll(pack)
	os.Mkdir(filepath.Join(dir, "manifest.json.new"), 0o755)
	if _, _, err := Install(themes, dir, m, os.Getuid()); err == nil || errors.As(err, &stale) {
		t.Errorf("%v", err)
	}
}

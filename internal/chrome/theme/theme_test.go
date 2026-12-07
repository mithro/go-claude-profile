package theme

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/mithro/go-claude-profile/internal/colour"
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
	if s, _ := Status(udd, id); s != Missing {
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
	a, _ := NewManifest("a", colour.Palette[0])
	b, _ := NewManifest("a", colour.Palette[1])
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
	m, _ := NewManifest("me@example.invalid", colour.Palette[0])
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

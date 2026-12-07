package prep

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

const (
	themeID    = "pilcngnhggklpnlbogannffhcnjoplch"
	themesPath = "/data/claude-chrome/themes"
	themePath  = themesPath + "/me-example-invalid"
)

func TestEnsureTheme(t *testing.T) {
	prefsPath := func(build string) string { return filepath.Join(build, "Default", "Preferences") }
	ensure := func(t *testing.T, build string) Obj {
		t.Helper()
		if err := EnsureTheme(build, themesPath, themePath, themeID); err != nil {
			t.Fatal(err)
		}
		return readJSONT(t, prefsPath(build))
	}
	fresh := Obj{"location": jsonNumber("4"), "path": themePath}

	t.Run("a profile Chrome never started", func(t *testing.T) {
		build := t.TempDir()
		p := ensure(t, build)
		if e := get(p, "extensions", "settings", themeID); !reflect.DeepEqual(e, fresh) {
			t.Errorf("entry %v", e)
		}
		if th := get(p, "extensions", "theme"); !reflect.DeepEqual(th, Obj{"id": themeID}) {
			t.Errorf("theme %v", th)
		}
		if fi, err := os.Stat(prefsPath(build)); err != nil || fi.Mode().Perm() != 0o600 {
			t.Errorf("%v %v", fi, err)
		}
	})

	t.Run("what Chrome made of the entry is left as it is, with its hash", func(t *testing.T) {
		build := t.TempDir()
		chromes := Obj{"location": 4, "path": themePath, "active_permissions": Obj{"api": []any{}}}
		writeJSONT(t, prefsPath(build), Obj{
			"extensions": Obj{"settings": Obj{themeID: chromes, "other": Obj{"path": "x"}},
				"theme": Obj{"id": themeID, "pack": themePath, "system_theme": 0}},
			"protection": Obj{"macs": Obj{"extensions": Obj{"settings": Obj{themeID: "m", "other": "o"}}}}})
		p := ensure(t, build)
		first, _ := os.ReadFile(prefsPath(build))
		if e := get(p, "extensions", "settings", themeID); len(e) != 3 || get(e, "active_permissions") == nil {
			t.Errorf("entry %v", e)
		}
		if th := get(p, "extensions", "theme"); str(th, "pack") != themePath || str(th, "id") != themeID {
			t.Errorf("theme %v", th)
		}
		if m := get(p, "protection", "macs", "extensions", "settings"); !reflect.DeepEqual(m, Obj{themeID: "m", "other": "o"}) {
			t.Errorf("macs %v", m)
		}
		ensure(t, build)
		if second, _ := os.ReadFile(prefsPath(build)); string(first) != string(second) {
			t.Errorf("a second time changed the file:\n%s\n%s", first, second)
		}
	})

	t.Run("a copy that names a theme it no longer has", func(t *testing.T) {
		build := t.TempDir()
		writeJSONT(t, prefsPath(build), Obj{"extensions": Obj{"theme": Obj{"id": "cngkcldnnppckgbmndaccoffaikjbemc",
			"pack": "/home/me/.config/google-chrome/Default/Extensions/cngkcldnnppckgbmndaccoffaikjbemc/3_0", "system_theme": 0}}})
		p := ensure(t, build)
		if th := get(p, "extensions", "theme"); !reflect.DeepEqual(th, Obj{"id": themeID, "system_theme": jsonNumber("0")}) {
			t.Errorf("theme %v", th)
		}
		if e := get(p, "extensions", "settings", themeID); !reflect.DeepEqual(e, fresh) {
			t.Errorf("entry %v", e)
		}
	})

	for name, old := range map[string]Obj{
		"of another directory":  {"location": 4, "path": "/elsewhere/themes/me"},
		"not loaded unpacked":   {"location": 1, "path": themePath},
		"turned off":            {"location": 4, "path": themePath, "disable_reasons": []any{1}},
		"turned off, old style": {"location": 4, "path": themePath, "disable_reasons": 1},
	} {
		t.Run("an entry "+name+" is replaced, and its hashes dropped", func(t *testing.T) {
			build := t.TempDir()
			writeJSONT(t, prefsPath(build), Obj{
				"extensions": Obj{"settings": Obj{themeID: old, "other": Obj{"path": "x"}}, "theme": Obj{"id": themeID}},
				"protection": Obj{"macs": Obj{"extensions": Obj{"settings": Obj{themeID: "m", "other": "o"},
					"settings_encrypted_hash": Obj{themeID: "e", "other": "o"}}}}})
			p := ensure(t, build)
			if e := get(p, "extensions", "settings", themeID); !reflect.DeepEqual(e, fresh) {
				t.Errorf("entry %v", e)
			}
			if e := get(p, "extensions", "settings", "other"); !reflect.DeepEqual(e, Obj{"path": "x"}) {
				t.Errorf("another extension's entry %v", e)
			}
			macs := get(p, "protection", "macs", "extensions")
			for _, k := range []string{"settings", "settings_encrypted_hash"} {
				if !reflect.DeepEqual(get(macs, k), Obj{"other": "o"}) {
					t.Errorf("%s %v", k, get(macs, k))
				}
			}
		})
	}

	t.Run("empty disable reasons are not turned off", func(t *testing.T) {
		build := t.TempDir()
		writeJSONT(t, prefsPath(build), Obj{"extensions": Obj{"settings": Obj{themeID: Obj{"location": 4, "path": themePath,
			"disable_reasons": []any{}, "manifest": Obj{"name": "x"}}}}})
		if e := get(ensure(t, build), "extensions", "settings", themeID); get(e, "manifest") == nil {
			t.Errorf("entry %v", e)
		}
	})

	t.Run("Preferences that do not parse are an error and stay", func(t *testing.T) {
		build := t.TempDir()
		os.MkdirAll(filepath.Join(build, "Default"), 0o700)
		os.WriteFile(prefsPath(build), []byte("{"), 0o600)
		if err := EnsureTheme(build, themesPath, themePath, themeID); err == nil {
			t.Error("no error")
		}
		if data, _ := os.ReadFile(prefsPath(build)); string(data) != "{" {
			t.Errorf("%s", data)
		}
	})
}

func TestRemoveTheme(t *testing.T) {
	build := t.TempDir()
	path := filepath.Join(build, "Default", "Preferences")
	if err := RemoveTheme(build, themesPath, themeID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err == nil {
		t.Error("made Preferences for a profile that has none")
	}
	writeJSONT(t, path, Obj{
		"extensions": Obj{"settings": Obj{themeID: Obj{"location": 4, "path": themePath}, "other": Obj{"path": "x"}},
			"theme": Obj{"id": "user_color_theme_id"}},
		"protection": Obj{"macs": Obj{"extensions": Obj{"settings": Obj{themeID: "m", "other": "o"}}}}})
	if err := RemoveTheme(build, themesPath, themeID); err != nil {
		t.Fatal(err)
	}
	p := readJSONT(t, path)
	if s := get(p, "extensions", "settings"); !reflect.DeepEqual(s, Obj{"other": Obj{"path": "x"}}) {
		t.Errorf("settings %v", s)
	}
	if m := get(p, "protection", "macs", "extensions", "settings"); !reflect.DeepEqual(m, Obj{"other": "o"}) {
		t.Errorf("macs %v", m)
	}
	if th := get(p, "extensions", "theme"); str(th, "id") != "user_color_theme_id" {
		t.Errorf("another theme in use was touched: %v", th)
	}
	// Still named as the theme in use, it is not left named without a
	// registration.
	writeJSONT(t, path, Obj{"extensions": Obj{"theme": Obj{"id": themeID, "pack": themePath, "system_theme": 0}}})
	if err := RemoveTheme(build, themesPath, themeID); err != nil {
		t.Fatal(err)
	}
	if th := get(readJSONT(t, path), "extensions", "theme"); !reflect.DeepEqual(th, Obj{"system_theme": jsonNumber("0")}) {
		t.Errorf("theme %v", th)
	}
}

// Which registrations EnsureTheme and RemoveTheme take out besides the
// Chrome's own: claude-chrome's other themes, and nothing else.
func TestOtherThemesAreRemoved(t *testing.T) {
	root := t.TempDir()
	manifest := func(dir, content string) string {
		os.MkdirAll(dir, 0o755)
		os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(content), 0o644)
		return dir
	}
	const ours = `{"manifest_version": 3, "name": "claude-chrome me@example.invalid", "version": "1", "description": "d", ` +
		`"theme": {"colors": {"frame": [1, 2, 3]}}}`
	// The themes directory, reached through a link: Chrome registered the
	// resolved path.
	realData := filepath.Join(root, "disk", "share")
	themesReal := filepath.Join(realData, "claude-chrome", "themes")
	os.MkdirAll(themesReal, 0o755)
	os.Symlink(realData, filepath.Join(root, "share"))
	themes := filepath.Join(root, "share", "claude-chrome", "themes")
	current := manifest(filepath.Join(themesReal, "me-example-invalid"), ours)
	// A data directory of before, which is not the themes directory now.
	oldData := filepath.Join(root, "old", "claude-chrome", "themes")
	// A link in the themes directory to a directory elsewhere.
	elsewhere := manifest(filepath.Join(root, "elsewhere"), ours)
	os.Symlink(elsewhere, filepath.Join(themesReal, "linked"))

	// And one to an extension that is not claude-chrome's.
	usersLinked := manifest(filepath.Join(root, "src", "linked"), `{"manifest_version": 3, "name": "mine", "version": "1"}`)
	os.Symlink(usersLinked, filepath.Join(themesReal, "users"))

	entry := func(path string) Obj { return Obj{"location": 4, "path": path, "active_permissions": Obj{}} }
	gone := map[string]Obj{
		"account":        entry(manifest(filepath.Join(themesReal, "other-example-invalid"), ours)),
		"purpose":        entry(filepath.Join(themesReal, "purpose-chat")), // its directory is gone
		"throughthelink": entry(filepath.Join(themes, "purpose-chat")),     // as written before the link was resolved
		"turnedoff":      {"location": 4, "path": filepath.Join(themesReal, "x"), "disable_reasons": []any{1}},
		"linktarget":     entry(elsewhere), // what themes/linked resolves to
		"olddata":        entry(manifest(filepath.Join(oldData, "me-example-invalid"), ours)),
	}
	kept := map[string]Obj{
		"users":         entry(manifest(filepath.Join(root, "src", "my-extension"), `{"manifest_version": 3, "name": "mine", "version": "1"}`)),
		"userstheme":    entry(manifest(filepath.Join(root, "src", "my-theme"), ours)), // ours by content, but not in a themes directory
		"linkedusers":   entry(usersLinked),
		"deeper":        entry(filepath.Join(themesReal, "me-example-invalid", "sub")),
		"thethemesdir":  entry(themesReal),
		"sibling":       entry(themesReal + "-mine/x"),
		"olddatagone":   entry(filepath.Join(oldData, "removed")),
		"olddatascript": entry(manifest(filepath.Join(oldData, "scripted"), `{"manifest_version": 3, "name": "claude-chrome x", "version": "1", "description": "d", "theme": {"colors": {"frame": [1, 2, 3]}}, "background": {"service_worker": "background.js"}}`)),
		"olddatanamed":  entry(manifest(filepath.Join(oldData, "named"), `{"manifest_version": 3, "name": "mine", "version": "1", "description": "d", "theme": {"colors": {"frame": [1, 2, 3]}}}`)),
		"webstore":      {"location": 1, "path": "cngkcldnnppckgbmndaccoffaikjbemc/3_0"},
		"notunpacked":   {"location": 1, "path": filepath.Join(themesReal, "other-example-invalid")},
		"component":     {"location": 5, "path": filepath.Join(themesReal, "purpose-chat")},
		"relative":      {"location": 4, "path": "claude-chrome/themes/x"},
		"withoutapath":  {"location": 4},
		"notanobject":   nil,
		"externalcrx":   {"location": 3, "path": filepath.Join(oldData, "me-example-invalid")},
		"commandline":   {"location": 8, "path": filepath.Join(themesReal, "purpose-chat")},
		"policy":        {"location": 7, "path": "x"},
		"emptysettings": {},
	}
	id := "currenttheme"
	profile := func(t *testing.T, themeID string) (string, []string) {
		build := t.TempDir()
		settings, macs, enc := Obj{id: entry(current)}, Obj{id: "m"}, Obj{id: "e"}
		var all []string
		for _, m := range []map[string]Obj{gone, kept} {
			for k, v := range m {
				settings[k], macs[k], enc[k] = v, "m-"+k, "e-"+k
				if v == nil {
					settings[k] = "text"
				}
				all = append(all, k)
			}
		}
		writeJSONT(t, filepath.Join(build, "Default", "Preferences"), Obj{
			"extensions": Obj{"settings": settings, "theme": Obj{"id": themeID, "pack": "/p"}},
			"protection": Obj{"macs": Obj{"extensions": Obj{"settings": macs, "settings_encrypted_hash": enc}}}})
		return build, all
	}
	check := func(t *testing.T, build string, all []string, wantCurrent bool) Obj {
		t.Helper()
		p := readJSONT(t, filepath.Join(build, "Default", "Preferences"))
		has := func(k string) [3]bool {
			_, s := get(p, "extensions", "settings")[k]
			_, m := get(p, "protection", "macs", "extensions", "settings")[k]
			_, e := get(p, "protection", "macs", "extensions", "settings_encrypted_hash")[k]
			return [3]bool{s, m, e}
		}
		for _, k := range all {
			_, want := kept[k]
			if got := has(k); got != [3]bool{want, want, want} {
				t.Errorf("%s: registration, hash, encrypted hash left: %v, want %v", k, got, want)
			}
		}
		if got := has(id); got != [3]bool{wantCurrent, wantCurrent, wantCurrent} {
			t.Errorf("the Chrome's own theme: %v, want %v", got, wantCurrent)
		}
		for k, v := range kept {
			if v != nil && !reflect.DeepEqual(get(p, "extensions", "settings", k), readBack(t, v)) {
				t.Errorf("%s was changed: %v", k, get(p, "extensions", "settings", k))
			}
		}
		return p
	}

	t.Run("EnsureTheme keeps the Chrome's own, as Chrome made it", func(t *testing.T) {
		build, all := profile(t, id)
		if err := EnsureTheme(build, themes, current, id); err != nil {
			t.Fatal(err)
		}
		p := check(t, build, all, true)
		if th := get(p, "extensions", "theme"); str(th, "id") != id || str(th, "pack") != "/p" {
			t.Errorf("theme %v", th)
		}
		if e := get(p, "extensions", "settings", id); get(e, "active_permissions") == nil {
			t.Errorf("entry %v", e)
		}
	})
	t.Run("RemoveTheme takes the Chrome's own too", func(t *testing.T) {
		build, all := profile(t, "user_color_theme_id")
		if err := RemoveTheme(build, themes, id); err != nil {
			t.Fatal(err)
		}
		p := check(t, build, all, false)
		if th := get(p, "extensions", "theme"); str(th, "id") != "user_color_theme_id" {
			t.Errorf("theme %v", th)
		}
	})
	t.Run("RemoveTheme without an ID, and another of the themes in use", func(t *testing.T) {
		build, all := profile(t, "purpose")
		if err := RemoveTheme(build, themes, ""); err != nil {
			t.Fatal(err)
		}
		// The Chrome's own is in the themes directory, so it goes as well.
		p := check(t, build, all, false)
		if th := get(p, "extensions", "theme"); len(th) != 0 {
			t.Errorf("a removed theme is still the one in use: %v", th)
		}
	})
	t.Run("a themes directory that does not exist", func(t *testing.T) {
		build := t.TempDir()
		none := filepath.Join(root, "none", "claude-chrome", "themes")
		writeJSONT(t, filepath.Join(build, "Default", "Preferences"), Obj{"extensions": Obj{"settings": Obj{
			"old":   entry(filepath.Join(none, "purpose-chat")),
			"users": entry(filepath.Join(root, "src", "my-extension"))}}})
		if err := EnsureTheme(build, none, filepath.Join(none, "me"), id); err != nil {
			t.Fatal(err)
		}
		s := get(readJSONT(t, filepath.Join(build, "Default", "Preferences")), "extensions", "settings")
		if s["old"] != nil || s["users"] == nil || s[id] == nil || len(s) != 2 {
			t.Errorf("settings %v", s)
		}
	})
}

// readBack is v as it is read from a file.
func readBack(t *testing.T, v Obj) Obj {
	t.Helper()
	file := filepath.Join(t.TempDir(), "v")
	writeJSONT(t, file, v)
	return readJSONT(t, file)
}

package prep

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

const (
	themeID   = "pilcngnhggklpnlbogannffhcnjoplch"
	themePath = "/data/claude-chrome/themes/me-example-invalid"
)

func TestEnsureTheme(t *testing.T) {
	prefsPath := func(build string) string { return filepath.Join(build, "Default", "Preferences") }
	ensure := func(t *testing.T, build string) Obj {
		t.Helper()
		if err := EnsureTheme(build, themePath, themeID); err != nil {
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
		if err := EnsureTheme(build, themePath, themeID); err == nil {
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
	if err := RemoveTheme(build, themeID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err == nil {
		t.Error("made Preferences for a profile that has none")
	}
	writeJSONT(t, path, Obj{
		"extensions": Obj{"settings": Obj{themeID: Obj{"location": 4, "path": themePath}, "other": Obj{"path": "x"}},
			"theme": Obj{"id": "user_color_theme_id"}},
		"protection": Obj{"macs": Obj{"extensions": Obj{"settings": Obj{themeID: "m", "other": "o"}}}}})
	if err := RemoveTheme(build, themeID); err != nil {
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
	if err := RemoveTheme(build, themeID); err != nil {
		t.Fatal(err)
	}
	if th := get(readJSONT(t, path), "extensions", "theme"); !reflect.DeepEqual(th, Obj{"system_theme": jsonNumber("0")}) {
		t.Errorf("theme %v", th)
	}
}

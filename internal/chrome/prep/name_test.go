package prep

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSetProfileName(t *testing.T) {
	t.Run("a fresh profile gets both records", func(t *testing.T) {
		dir := t.TempDir()
		os.MkdirAll(filepath.Join(dir, "Default"), 0o700)
		if err := SetProfileName(dir, "Generic · me@example.com"); err != nil {
			t.Fatal(err)
		}
		p := readJSONT(t, filepath.Join(dir, "Default", "Preferences"))
		if got := str(get(p, "profile"), "name"); got != "Generic · me@example.com" || get(p, "profile")["using_default_name"] != false {
			t.Errorf("Preferences profile = %v", get(p, "profile"))
		}
		ls := readJSONT(t, filepath.Join(dir, "Local State"))
		e := get(ls, "profile", "info_cache", "Default")
		if str(e, "name") != "Generic · me@example.com" || e["is_using_default_name"] != false {
			t.Errorf("info_cache.Default = %v", e)
		}
		if st, err := os.Stat(filepath.Join(dir, "Local State")); err != nil || st.Mode().Perm() != 0o600 {
			t.Errorf("Local State mode %v %v", st, err)
		}
	})
	t.Run("an existing profile is renamed and keeps the rest", func(t *testing.T) {
		dir := t.TempDir()
		d := filepath.Join(dir, "Default")
		os.MkdirAll(d, 0o700)
		writeJSONT(t, filepath.Join(d, "Preferences"), Obj{"profile": Obj{"name": "Person 1", "exit_type": "Normal"},
			"extensions": Obj{"settings": Obj{ClaudeExt: Obj{"state": 1}}}})
		writeJSONT(t, filepath.Join(dir, "Local State"), Obj{
			"browser": Obj{"enabled_labs_experiments": []any{"x"}},
			"profile": Obj{"last_used": "Default", "info_cache": Obj{
				"Default":   Obj{"name": "me@example.com", "is_using_default_name": true, "avatar_icon": "chrome://theme/IDR_PROFILE_AVATAR_26"},
				"Profile 1": Obj{"name": "Other"},
			}}})
		if err := SetProfileName(dir, "Discord · me@example.com"); err != nil {
			t.Fatal(err)
		}
		p := readJSONT(t, filepath.Join(d, "Preferences"))
		if str(get(p, "profile"), "name") != "Discord · me@example.com" || get(p, "profile")["using_default_name"] != false ||
			str(get(p, "profile"), "exit_type") != "Normal" ||
			get(p, "extensions", "settings", ClaudeExt) == nil {
			t.Errorf("Preferences = %v", p)
		}
		ls := readJSONT(t, filepath.Join(dir, "Local State"))
		e := get(ls, "profile", "info_cache", "Default")
		if str(e, "name") != "Discord · me@example.com" || e["is_using_default_name"] != false ||
			str(e, "avatar_icon") != "chrome://theme/IDR_PROFILE_AVATAR_26" {
			t.Errorf("info_cache.Default = %v", e)
		}
		if str(get(ls, "profile", "info_cache", "Profile 1"), "name") != "Other" || str(get(ls, "profile"), "last_used") != "Default" ||
			get(ls, "browser") == nil {
			t.Errorf("Local State = %v", ls)
		}
	})
	t.Run("a missing Default directory is made", func(t *testing.T) {
		dir := t.TempDir()
		if err := SetProfileName(dir, "Generic · me@example.com"); err != nil {
			t.Fatal(err)
		}
		p := readJSONT(t, filepath.Join(dir, "Default", "Preferences"))
		e := get(readJSONT(t, filepath.Join(dir, "Local State")), "profile", "info_cache", "Default")
		if str(get(p, "profile"), "name") != "Generic · me@example.com" || str(e, "name") != "Generic · me@example.com" {
			t.Errorf("Preferences %v, info_cache.Default %v", p, e)
		}
	})
	// Chrome ignores a value of the wrong type there; it is replaced, and
	// the rest of the file is kept.
	for _, tc := range []struct{ what, prefs, local string }{
		{"profile is not an object", `{"profile": "x", "keep": 1}`, `{"profile": ["x"], "keep": 1}`},
		{"info_cache is not an object", `{"profile": {"name": 7}, "keep": 1}`,
			`{"profile": {"info_cache": "x", "last_used": "Default"}, "keep": 1}`},
		{"the Default entry is not an object", `{"profile": null, "keep": 1}`,
			`{"profile": {"info_cache": {"Default": 3, "Profile 1": {"name": "Other"}}}, "keep": 1}`},
	} {
		t.Run(tc.what, func(t *testing.T) {
			dir := t.TempDir()
			os.MkdirAll(filepath.Join(dir, "Default"), 0o700)
			os.WriteFile(filepath.Join(dir, "Default", "Preferences"), []byte(tc.prefs), 0o600)
			os.WriteFile(filepath.Join(dir, "Local State"), []byte(tc.local), 0o600)
			if err := SetProfileName(dir, "Generic · me@example.com"); err != nil {
				t.Fatal(err)
			}
			p := readJSONT(t, filepath.Join(dir, "Default", "Preferences"))
			ls := readJSONT(t, filepath.Join(dir, "Local State"))
			e := get(ls, "profile", "info_cache", "Default")
			if str(get(p, "profile"), "name") != "Generic · me@example.com" || num(p["keep"]) != "1" {
				t.Errorf("Preferences %v", p)
			}
			if str(e, "name") != "Generic · me@example.com" || e["is_using_default_name"] != false || num(ls["keep"]) != "1" {
				t.Errorf("Local State %v", ls)
			}
			if o := get(ls, "profile", "info_cache", "Profile 1"); tc.what == "the Default entry is not an object" && str(o, "name") != "Other" {
				t.Errorf("Profile 1 lost: %v", ls)
			}
			if l := get(ls, "profile"); tc.what == "info_cache is not an object" && str(l, "last_used") != "Default" {
				t.Errorf("last_used lost: %v", ls)
			}
		})
	}
	t.Run("an empty Local State, as a crash leaves, is filled in", func(t *testing.T) {
		dir := t.TempDir()
		os.MkdirAll(filepath.Join(dir, "Default"), 0o700)
		os.WriteFile(filepath.Join(dir, "Local State"), nil, 0o600)
		if err := SetProfileName(dir, "Generic · me@example.com"); err != nil {
			t.Fatal(err)
		}
		if e := get(readJSONT(t, filepath.Join(dir, "Local State")), "profile", "info_cache", "Default"); str(e, "name") != "Generic · me@example.com" {
			t.Errorf("%v", e)
		}
	})
	t.Run("an unreadable Local State is an error, not overwritten", func(t *testing.T) {
		dir := t.TempDir()
		os.MkdirAll(filepath.Join(dir, "Default"), 0o700)
		os.WriteFile(filepath.Join(dir, "Local State"), []byte("{not json"), 0o600)
		if err := SetProfileName(dir, "Generic · me@example.com"); err == nil {
			t.Error("no error")
		}
		if b, _ := os.ReadFile(filepath.Join(dir, "Local State")); string(b) != "{not json" {
			t.Errorf("Local State = %q", b)
		}
	})
}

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
		if got := str(get(p, "profile"), "name"); got != "Generic · me@example.com" {
			t.Errorf("Preferences profile.name = %q", got)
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
		if str(get(p, "profile"), "name") != "Discord · me@example.com" || str(get(p, "profile"), "exit_type") != "Normal" ||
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

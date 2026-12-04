package discovery

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func str(s string) *string { return &s }
func boolp(b bool) *bool   { return &b }

// find returns the report's entry for udd.
func find(t *testing.T, rep Report, udd string) UserDataDir {
	t.Helper()
	for _, d := range rep.UserDataDirs {
		if d.Path == udd {
			return d
		}
	}
	t.Fatalf("no %s in %+v", udd, rep.UserDataDirs)
	return UserDataDir{}
}

func profileByDir(t *testing.T, d UserDataDir, dir string) Profile {
	t.Helper()
	for _, p := range d.Profiles {
		if p.Dir == dir {
			return p
		}
	}
	t.Fatalf("no profile %s in %+v", dir, d.Profiles)
	return Profile{}
}

func synced(consented, setup bool) map[string]any {
	return map[string]any{
		"google": map[string]any{"services": map[string]any{"consented_to_sync": consented}},
		"sync":   map[string]any{"has_setup_completed": setup},
	}
}

func TestDiscoverySearch(t *testing.T) {
	w := newWorld(t)
	h := w.r.Home
	one := map[string]profileSpec{"Default": {prefs: map[string]any{}}}
	want := []string{
		w.userDataDir(filepath.Join(w.r.ConfigHome, "google-chrome"), one),
		w.userDataDir(filepath.Join(w.r.ConfigHome, "chrome-nested-alpha"), one),
		w.userDataDir(filepath.Join(w.r.ConfigHome, "chrome-purpose-discord"), one),
		w.userDataDir(filepath.Join(h, "chrome", "work"), one),
		w.userDataDir(filepath.Join(h, ".local", "share", "a", "b", "c"), one),
		w.userDataDir(filepath.Join(h, "snap", "chromium", "common", "chromium"), one),
		w.userDataDir(filepath.Join(h, ".var", "app", "org.chromium.Chromium", "config", "chromium"), one),
	}
	// Too deep, pruned, or outside every search root: not found.
	w.userDataDir(filepath.Join(w.r.ConfigHome, "deeper", "nested"), one)
	w.userDataDir(filepath.Join(h, ".local", "share", "node_modules", "x"), one)
	w.userDataDir(filepath.Join(h, ".cache", "ms-playwright", "p"), one)
	// ... unless a browser is running on it.
	elsewhere := w.userDataDir(filepath.Join(h, "src", "repo", "tmp", "profile"), one)
	w.browser(400, elsewhere)
	want = append(want, elsewhere)
	// A symlink in a search root is looked at, not entered.
	real := w.userDataDir(filepath.Join(h, "elsewhere", "linked"), one)
	w.symlink(filepath.Join(h, "elsewhere"), filepath.Join(w.r.ConfigHome, "elsewhere"))
	w.symlink(real, filepath.Join(w.r.ConfigHome, "linked"))
	want = append(want, real)
	// An Electron app: a Local State, but no profiles.
	w.write(filepath.Join(w.r.ConfigHome, "Electron App", "Local State"), `{"os_crypt": {}}`)
	w.writeJSON(filepath.Join(w.r.ConfigHome, "Electron App", "Preferences"), map[string]any{})
	// A headless browser's directory: no info_cache, a Default with Preferences.
	headless := filepath.Join(w.r.ConfigHome, "headless")
	w.write(filepath.Join(headless, "Local State"), `{}`)
	w.writeJSON(filepath.Join(headless, "Default", "Preferences"), map[string]any{})
	want = append(want, headless)

	rep := Collect(w.r)
	var got []string
	for _, d := range rep.UserDataDirs {
		got = append(got, d.Path)
	}
	slices.Sort(want)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("dirs:\n got %q\nwant %q", got, want)
	}
	kinds := map[string][2]string{}
	for _, d := range rep.UserDataDirs {
		kinds[filepath.Base(d.Path)] = [2]string{d.Kind, d.Chrome}
	}
	for base, k := range map[string][2]string{
		"google-chrome": {"user", ""}, "chrome-nested-alpha": {"nested", "alpha"},
		"chrome-purpose-discord": {"purpose", "discord"},
	} {
		if kinds[base] != k {
			t.Errorf("%s: kind %q, want %q", base, kinds[base], k)
		}
	}
	if len(rep.Errors) != 0 || len(rep.UnmatchedRunning) != 0 {
		t.Errorf("errors %+v, unmatched %+v", rep.Errors, rep.UnmatchedRunning)
	}
}

func TestDiscoveryProfiles(t *testing.T) {
	w := newWorld(t)
	ext := func(entry map[string]any) map[string]any {
		return map[string]any{"extensions": map[string]any{"settings": map[string]any{ExtensionID: entry}}}
	}
	merge := func(ms ...map[string]any) map[string]any {
		out := map[string]any{}
		for _, m := range ms {
			for k, v := range m {
				out[k] = v
			}
		}
		return out
	}
	udd := w.userDataDir(filepath.Join(w.r.ConfigHome, "google-chrome"), map[string]profileSpec{
		"Default": {
			info: map[string]any{"name": "Person 1", "user_name": "user@example.com", "gaia_name": "A User"},
			prefs: merge(synced(true, true),
				map[string]any{"account_info": []any{
					map[string]any{"email": "user@example.com"}, map[string]any{"email": ""}, "junk"}},
				ext(map[string]any{"manifest": map[string]any{"version": "1.0.33"}, "disable_reasons": []any{}})),
		},
		"Profile 1": {
			info:  map[string]any{"name": "Work", "user_name": "work@example.org"},
			prefs: merge(synced(true, false), ext(map[string]any{"path": ExtensionID + "/1.0.30_0", "disable_reasons": []any{1.0, 8192.0}})),
		},
		"Profile 2": {
			info:  map[string]any{"name": "Legacy"},
			prefs: ext(map[string]any{"state": 0.0}),
		},
		"Profile 3": {
			// Signed in, no Preferences: Local State's copy of the consent bit.
			info: map[string]any{"name": "NoPrefs", "user_name": "np@example.com", "is_consented_primary_account": true},
		},
		"Profile 4": {
			info:  map[string]any{"name": "Secure"},
			prefs: synced(true, true), // not signed in: sync is null
		},
	}, "Default")
	w.writeJSON(filepath.Join(udd, "Profile 4", "Secure Preferences"), ext(map[string]any{"manifest": map[string]any{"version": "2.0"}}))
	// A profile listed in Local State whose directory is gone.
	var ls map[string]any
	data, _ := os.ReadFile(filepath.Join(udd, "Local State"))
	if err := json.Unmarshal(data, &ls); err != nil {
		t.Fatal(err)
	}
	ls["profile"].(map[string]any)["info_cache"].(map[string]any)["Profile 9"] = map[string]any{"name": "Gone"}
	w.writeJSON(filepath.Join(udd, "Local State"), ls)
	// Extension storage and site data: never opened. Unreadable files there
	// would be reported if anything tried.
	for _, f := range []string{
		filepath.Join("Local Extension Settings", ExtensionID, "000003.log"),
		filepath.Join("IndexedDB", "https_claude.ai_0.indexeddb.leveldb", "000003.log"),
		"Cookies", "Login Data", "Web Data",
	} {
		p := filepath.Join(udd, "Default", f)
		w.write(p, "secret-canary")
		if err := os.Chmod(p, 0); err != nil {
			t.Fatal(err)
		}
	}
	w.browser(100, udd)

	rep := Collect(w.r)
	d := find(t, rep, udd)
	if d.Running == nil || d.Running.PID != 100 {
		t.Errorf("running = %+v", d.Running)
	}
	tests := []struct {
		dir  string
		want Profile
	}{
		{"Default", Profile{Dir: "Default", Name: str("Person 1"), Exists: true, ChromeSignin: str("user@example.com"),
			GaiaName: str("A User"), Sync: boolp(true), WebAccounts: []string{"user@example.com"}, WindowsOpen: true,
			ClaudeExtension: Extension{Installed: true, Version: str("1.0.33"), Enabled: boolp(true), DisableReasons: []any{}}}},
		{"Profile 1", Profile{Dir: "Profile 1", Name: str("Work"), Exists: true, ChromeSignin: str("work@example.org"),
			Sync: boolp(false), WebAccounts: []string{},
			ClaudeExtension: Extension{Installed: true, Version: str("1.0.30"), Enabled: boolp(false), DisableReasons: []any{1.0, 8192.0}}}},
		{"Profile 2", Profile{Dir: "Profile 2", Name: str("Legacy"), Exists: true, WebAccounts: []string{},
			ClaudeExtension: Extension{Installed: true, Enabled: boolp(false), DisableReasons: []any{}}}},
		{"Profile 3", Profile{Dir: "Profile 3", Name: str("NoPrefs"), Exists: true, ChromeSignin: str("np@example.com"),
			Sync: boolp(true), WebAccounts: []string{}}},
		{"Profile 4", Profile{Dir: "Profile 4", Name: str("Secure"), Exists: true, WebAccounts: []string{},
			ClaudeExtension: Extension{Installed: true, Version: str("2.0"), Enabled: boolp(true), DisableReasons: []any{}}}},
		{"Profile 9", Profile{Dir: "Profile 9", Name: str("Gone"), WebAccounts: []string{}}},
	}
	for _, tc := range tests {
		got := profileByDir(t, d, tc.dir)
		if !reflect.DeepEqual(got, tc.want) {
			gj, _ := json.Marshal(got)
			wj, _ := json.Marshal(tc.want)
			t.Errorf("%s:\n got %s\nwant %s", tc.dir, gj, wj)
		}
	}
	if len(rep.Errors) != 0 {
		t.Errorf("errors: %+v", rep.Errors)
	}
	out, _ := json.Marshal(rep)
	if strings.Contains(string(out), "secret-canary") {
		t.Error("extension storage or credentials leaked into the report")
	}
}

func TestDiscoveryNoBrowserNoWindows(t *testing.T) {
	w := newWorld(t)
	udd := w.userDataDir(filepath.Join(w.r.ConfigHome, "chromium"),
		map[string]profileSpec{"Default": {prefs: map[string]any{}}}, "Default")
	p := profileByDir(t, find(t, Collect(w.r), udd), "Default")
	if p.WindowsOpen {
		t.Error("windows open with no browser")
	}
}

func TestDiscoveryErrors(t *testing.T) {
	w := newWorld(t)
	// Broken Local State JSON, but a Default with Preferences: kept, with an error.
	broken := filepath.Join(w.r.ConfigHome, "broken")
	w.write(filepath.Join(broken, "Local State"), "{not json")
	w.writeJSON(filepath.Join(broken, "Default", "Preferences"), map[string]any{})
	// Bad info_cache entries, wrong types and a broken Preferences: one error
	// each, the rest of the directory still reported.
	typed := filepath.Join(w.r.ConfigHome, "typed")
	w.writeJSON(filepath.Join(typed, "Local State"), map[string]any{"profile": map[string]any{
		"info_cache": map[string]any{
			"../escape": map[string]any{}, "..": map[string]any{}, "Odd": "not an object",
			"Default":   map[string]any{"name": 7.0, "user_name": []any{"x"}},
			"Profile 1": map[string]any{"name": "Fine"},
			"Profile 2": map[string]any{"name": "PrefsDir"},
		},
		"last_active_profiles": "Default"}})
	w.write(filepath.Join(typed, "Default", "Preferences"), "[1, 2]")
	w.writeJSON(filepath.Join(typed, "Profile 1", "Preferences"), map[string]any{
		"extensions": map[string]any{"settings": map[string]any{ExtensionID: map[string]any{
			"manifest": map[string]any{"version": 3.0}, "disable_reasons": map[string]any{"a": 1.0}}}},
		"account_info": "nope"})
	// A Preferences that is a directory.
	w.mkdir(filepath.Join(typed, "Profile 2", "Preferences"))
	// A running browser on a directory with no readable profile list.
	unreadable := filepath.Join(w.r.ConfigHome, "unreadable")
	w.userDataDir(unreadable, map[string]profileSpec{"Default": {prefs: map[string]any{}}})
	if err := os.Chmod(unreadable, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(unreadable, 0o755) })
	w.browser(500, unreadable)

	rep := Collect(w.r)
	b := find(t, rep, broken)
	if len(b.Profiles) != 1 || b.Profiles[0].Dir != "Default" {
		t.Errorf("broken: %+v", b.Profiles)
	}
	ty := find(t, rep, typed)
	var dirs []string
	for _, p := range ty.Profiles {
		dirs = append(dirs, p.Dir)
	}
	if want := []string{"Default", "Profile 1", "Profile 2"}; !reflect.DeepEqual(dirs, want) {
		t.Errorf("typed profiles = %q, want %q", dirs, want)
	}
	def := profileByDir(t, ty, "Default")
	if def.Name != nil || def.ChromeSignin != nil || def.Sync != nil {
		t.Errorf("wrong-typed values kept: %+v", def)
	}
	p1 := profileByDir(t, ty, "Profile 1")
	if e := p1.ClaudeExtension; !e.Installed || e.Version != nil || e.DisableReasons != "?" || e.Enabled == nil || *e.Enabled {
		t.Errorf("Profile 1 extension: %+v", e)
	}
	var msgs []string
	for _, e := range rep.Errors {
		msgs = append(msgs, *e.UserDataDir+": "+e.Error)
	}
	joined := strings.Join(msgs, "\n")
	if os.Getuid() == 0 {
		t.Skip("root reads unreadable directories")
	}
	for _, want := range []string{
		broken + ": Local State: ",
		typed + `: "../escape": not a profile directory name`,
		typed + `: "..": not a profile directory name`,
		typed + ": Odd: its info_cache entry is not an object",
		typed + ": Default/Preferences: not a JSON object",
		typed + ": Profile 2/Preferences: not a regular file",
		unreadable + ": Local State: permission denied",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("no error %q in\n%s", want, joined)
		}
	}
	if len(rep.UnmatchedRunning) != 1 || rep.UnmatchedRunning[0].UserDataDir != unreadable || rep.UnmatchedRunning[0].PID != 500 {
		t.Errorf("unmatched = %+v", rep.UnmatchedRunning)
	}
}

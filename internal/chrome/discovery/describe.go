package discovery

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Profile is one Chrome profile of a user-data-dir.
type Profile struct {
	// Dir is the profile's directory name: Default, Profile 1, ...
	Dir string `json:"dir"`
	// Name is the name Chrome shows for it.
	Name *string `json:"name"`
	// Exists is false for a profile listed in Local State whose directory
	// is gone.
	Exists bool `json:"exists"`
	// ChromeSignin is the Google account Chrome itself is signed in to,
	// and GaiaName that account's name.
	ChromeSignin *string `json:"chrome_signin"`
	GaiaName     *string `json:"gaia_name"`
	// Sync is whether sync is on; nil when not signed in. A profile Chrome
	// has migrated to "signed in without full sync" shows as off though
	// some data still syncs.
	Sync *bool `json:"sync"`
	// WebAccounts are the Google accounts signed in on the web in this
	// profile (not the same as the Chrome sign-in).
	WebAccounts []string `json:"web_accounts"`
	// WindowsOpen is whether the browser on the directory has windows for
	// this profile, as Local State's last_active_profiles records (lazily).
	WindowsOpen     bool      `json:"windows_open"`
	ClaudeExtension Extension `json:"claude_extension"`
}

// Extension is what Chrome's preferences record about Claude in Chrome in
// one profile. Nothing is read from the extension's own storage.
type Extension struct {
	Installed bool    `json:"installed"`
	Version   *string `json:"version,omitempty"`
	Enabled   *bool   `json:"enabled,omitempty"`
	// DisableReasons is Chrome's value as found: a list now, a bitmask in
	// older Chrome; empty when enabled.
	DisableReasons any `json:"disable_reasons,omitempty"`
}

// maxJSONFile bounds Local State and Preferences, which are read whole; a
// busy profile's run to a few MiB.
const maxJSONFile = 64 << 20

// errText is err without the path an *fs.PathError repeats.
func errText(err error) string {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return pe.Err.Error()
	}
	return err.Error()
}

// loadJSON is the JSON object in the file at path. A missing file is nil
// and no problem; one that is there but cannot be read as a JSON object is
// a problem, so that it is reported rather than taken for "nothing
// recorded".
func loadJSON(path string) (map[string]any, string) {
	name := filepath.Base(path)
	st, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		if _, lerr := os.Lstat(path); lerr != nil {
			return nil, ""
		}
		return nil, name + ": not a regular file" // a dangling link
	}
	if err != nil {
		return nil, name + ": " + errText(err)
	}
	if !st.Mode().IsRegular() { // also keeps a FIFO from blocking the read
		return nil, name + ": not a regular file"
	}
	if st.Size() > maxJSONFile {
		return nil, name + ": too large to be one of Chrome's files; not read"
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, name + ": " + errText(err)
	}
	var v any
	if err := json.Unmarshal(data, &v); err != nil {
		return nil, name + ": " + err.Error()
	}
	m, ok := v.(map[string]any)
	if !ok {
		return nil, name + ": not a JSON object"
	}
	return m, ""
}

// dig is obj[k1][k2]..., or nil as soon as a level is missing or is not an
// object.
func dig(obj any, keys ...string) any {
	for _, k := range keys {
		m, ok := obj.(map[string]any)
		if !ok {
			return nil
		}
		obj = m[k]
	}
	return obj
}

// text is v if it is a non-empty string, else nil: Chrome's files are read
// as found.
func text(v any) *string {
	if s, ok := v.(string); ok && s != "" {
		return &s
	}
	return nil
}

func truthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case float64:
		return x != 0
	case string:
		return x != ""
	case []any:
		return len(x) > 0
	case map[string]any:
		return len(x) > 0
	}
	return true
}

// plain is v as a report can hold it whatever a file had there: a number,
// boolean or null stays; a string is cut to 200 characters; a list keeps its
// first 16 entries, each made plain, with a list or object in it replaced by
// "?"; an object is "?".
func plain(v any) any {
	switch x := v.(type) {
	case nil, bool, float64:
		return x
	case string:
		if r := []rune(x); len(r) > 200 {
			return string(r[:200])
		}
		return x
	case []any:
		out := []any{}
		for i, e := range x {
			if i == 16 {
				break
			}
			switch e.(type) {
			case []any, map[string]any:
				out = append(out, "?")
			default:
				out = append(out, plain(e))
			}
		}
		return out
	}
	return "?"
}

// describe is one user-data-dir's profiles, or ok false when it is not a
// browser's (an Electron app keeps a Local State but no profiles). What
// could not be read goes to problem, one call per file or profile, and the
// rest of the directory is still reported.
func describe(udd string, browser *Browser, problem func(string)) (profiles []Profile, ok bool) {
	state, p := loadJSON(filepath.Join(udd, "Local State"))
	if p != "" {
		problem(p)
	}
	cache, _ := dig(state, "profile", "info_cache").(map[string]any)
	if len(cache) == 0 {
		// A headless browser writes no info_cache but still has profile
		// directories.
		cache = map[string]any{}
		for _, pattern := range []string{"Default", "Profile *"} {
			matches, _ := filepath.Glob(filepath.Join(escapeGlob(udd), pattern, "Preferences"))
			for _, m := range matches {
				cache[filepath.Base(filepath.Dir(m))] = map[string]any{}
			}
		}
	}
	if len(cache) == 0 {
		return nil, false
	}
	open := map[string]bool{}
	if list, ok := dig(state, "profile", "last_active_profiles").([]any); ok {
		for _, e := range list {
			if s, ok := e.(string); ok {
				open[s] = true
			}
		}
	}
	dirs := make([]string, 0, len(cache))
	for d := range cache {
		dirs = append(dirs, d)
	}
	sort.Strings(dirs)
	profiles = []Profile{}
	for _, dir := range dirs {
		// The name is joined to the path: one that leads elsewhere would
		// report another directory's profile as this one's.
		if strings.Contains(dir, "/") || dir == "" || dir == "." || dir == ".." {
			problem(fmt.Sprintf("%q: not a profile directory name", dir))
			continue
		}
		info, ok := cache[dir].(map[string]any)
		if !ok {
			problem(dir + ": its info_cache entry is not an object")
			continue
		}
		prof := describeProfile(udd, dir, info, func(s string) { problem(dir + "/" + s) })
		prof.WindowsOpen = browser != nil && open[dir]
		profiles = append(profiles, prof)
	}
	return profiles, true
}

func escapeGlob(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `*`, `\*`, `?`, `\?`, `[`, `\[`)
	return r.Replace(s)
}

func describeProfile(udd, dir string, info map[string]any, problem func(string)) Profile {
	path := filepath.Join(udd, dir)
	prefs, p := loadJSON(filepath.Join(path, "Preferences"))
	if p != "" {
		problem(p)
	}
	out := Profile{Dir: dir, Name: text(info["name"]), ChromeSignin: text(info["user_name"]),
		GaiaName: text(info["gaia_name"]), WebAccounts: []string{}}
	if out.ChromeSignin != nil {
		var on bool
		if prefs == nil { // Local State's copy of the consent bit
			on = truthy(info["is_consented_primary_account"])
		} else {
			on = truthy(dig(prefs, "google", "services", "consented_to_sync")) &&
				truthy(dig(prefs, "sync", "has_setup_completed"))
		}
		out.Sync = &on
	}
	if accounts, ok := dig(prefs, "account_info").([]any); ok {
		for _, a := range accounts {
			if e := text(dig(a, "email")); e != nil {
				out.WebAccounts = append(out.WebAccounts, *e)
			}
		}
	}
	if st, err := os.Stat(path); err == nil && st.IsDir() {
		out.Exists = true
		out.ClaudeExtension = extensionState(path, prefs, problem)
	}
	return out
}

// extensionState reads Claude in Chrome's entry in the profile's
// Preferences (prefs, already loaded) or else Secure Preferences.
func extensionState(profilePath string, prefs map[string]any, problem func(string)) Extension {
	entry := dig(prefs, "extensions", "settings", ExtensionID)
	if !truthy(entry) {
		secure, p := loadJSON(filepath.Join(profilePath, "Secure Preferences"))
		if p != "" {
			problem(p)
		}
		entry = dig(secure, "extensions", "settings", ExtensionID)
	}
	e, ok := entry.(map[string]any)
	if !ok {
		return Extension{}
	}
	out := Extension{Installed: true}
	out.Version = text(dig(e, "manifest", "version"))
	if out.Version == nil {
		// The install path ends <version>_<n>.
		if p := text(e["path"]); p != nil {
			last := (*p)[strings.LastIndex(*p, "/")+1:]
			out.Version = text(strings.Split(last, "_")[0])
		}
	}
	reasons := e["disable_reasons"]
	if !truthy(reasons) {
		reasons = []any{}
	}
	state, hasState := e["state"]
	enabled := !truthy(reasons) && (!hasState || state == 1.0)
	out.Enabled = &enabled
	out.DisableReasons = plain(reasons)
	return out
}

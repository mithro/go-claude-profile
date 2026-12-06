package prep

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
)

// keepExtensions are the extensions a copy keeps; all others go, with their
// stored data.
var keepExtensions = map[string]bool{
	ClaudeExt:                          true,
	"dhdgffkkebhmkfjojejmpbldmpobfkfo": true, // Tampermonkey
	"ddkjiahejlhfcafbddmgiahcphecmpfh": true, // uBlock Origin Lite
}

// componentLocations are parts of Chrome itself, e.g. the PDF viewer.
var componentLocations = map[string]bool{"5": true, "10": true}

// disabledByUser is Chrome's disable reason for the switch in
// chrome://extensions.
const disabledByUser = "1"

// extRegistration is what registers an installed extension; the rest is
// runtime state.
var extRegistration = []string{"active_permissions", "creation_flags", "cws-info", "first_install_time",
	"from_webstore", "granted_permissions", "last_update_time", "location", "manifest", "path",
	"was_installed_by_default", "was_installed_by_oem", "withholding_permissions", "disable_reasons"}

var extDirRE = regexp.MustCompile(`^(?:chrome-extension_)?([a-z]{32})(?:_.*)?$`)

func num(v any) string { return fmt.Sprint(v) }

// PruneExtensions removes every extension of the copy in build/Default that
// is neither kept nor part of Chrome, and the Claude extension's stored
// data, which holds its login and its device ID and must differ between
// two Chromes.
func PruneExtensions(build string) error {
	d := filepath.Join(build, "Default")
	path := filepath.Join(d, "Preferences")
	prefs, _, err := readJSON(path)
	if err != nil {
		return err
	}
	if prefs == nil {
		prefs = Obj{}
	}
	settings := get(prefs, "extensions", "settings")
	keep := map[string]bool{}
	for id, e := range settings {
		eo, _ := e.(Obj)
		if keepExtensions[id] || (eo != nil && eo["location"] != nil && componentLocations[num(eo["location"])]) {
			keep[id] = true
		}
	}
	macs := get(prefs, "protection", "macs", "extensions")
	for _, node := range []Obj{settings, get(macs, "settings"), get(macs, "settings_encrypted_hash")} {
		for id := range node {
			if !keep[id] {
				delete(node, id)
			}
		}
	}
	for _, sub := range []string{"Extensions", "Local Extension Settings", "Managed Extension Settings", "IndexedDB"} {
		entries, err := os.ReadDir(filepath.Join(d, sub))
		if err != nil {
			continue
		}
		for _, e := range entries {
			m := extDirRE.FindStringSubmatch(e.Name())
			if m == nil {
				continue
			}
			if !keep[m[1]] || (m[1] == ClaudeExt && sub != "Extensions") {
				if err := os.RemoveAll(filepath.Join(d, sub, e.Name())); err != nil {
					return err
				}
			}
		}
	}
	return writeJSON(path, prefs)
}

func reasons(e Obj) []string {
	var out []string
	r, _ := e["disable_reasons"].([]any)
	for _, x := range r {
		out = append(out, num(x))
	}
	return out
}

var extPathRE = regexp.MustCompile(`^` + ClaudeExt + `/[0-9._]+$`)

// extDonor is the Claude extension's directory and registration in one of
// the user's own profiles (userChromeDir); ok is false when none has a
// usable one. A copy disabled by the user serves; one Chrome disabled does
// not.
func extDonor(userChromeDir string) (src string, entry Obj, ok bool) {
	profiles, err := UserProfiles(userChromeDir)
	if err != nil {
		return "", nil, false
	}
	for _, p := range profiles {
		path := filepath.Join(userChromeDir, p.Dir)
		prefs, _, _ := readJSON(filepath.Join(path, "Preferences"))
		e := get(prefs, "extensions", "settings", ClaudeExt)
		rel := str(e, "path")
		dir := filepath.Join(path, "Extensions", rel)
		if !extPathRE.MatchString(rel) {
			continue
		}
		if _, err := os.Stat(filepath.Join(dir, "manifest.json")); err != nil {
			continue
		}
		other := slices.DeleteFunc(reasons(e), func(r string) bool { return r == disabledByUser })
		if len(other) == 0 {
			return dir, e, true
		}
	}
	return "", nil, false
}

// EnsureClaudeExt installs (from one of the user's own profiles) and
// enables the Claude extension in build/Default. It takes the code and
// registration only: the extension's stored data, which holds its Claude
// login, is never taken from a donor. It returns warnings for the user.
func EnsureClaudeExt(build, userChromeDir string) ([]string, error) {
	d := filepath.Join(build, "Default")
	path := filepath.Join(d, "Preferences")
	prefs, _, err := readJSON(path)
	if err != nil {
		return nil, err
	}
	if prefs == nil {
		prefs = Obj{}
	}
	settings := obj(obj(prefs, "extensions"), "settings")
	_, has := settings[ClaudeExt].(Obj)
	if st, err := os.Stat(filepath.Join(d, "Extensions", ClaudeExt)); !has || err != nil || !st.IsDir() {
		src, entry, ok := extDonor(userChromeDir)
		if !ok {
			return []string{"no local profile to install the Claude in Chrome extension from; " +
				"install it from the Web Store in the nested window"}, nil
		}
		if err := copyTreeInto(src, filepath.Join(d, "Extensions", str(entry, "path"))); err != nil {
			return nil, err
		}
		reg := Obj{}
		for _, k := range extRegistration {
			if v, ok := entry[k]; ok {
				reg[k] = v
			}
		}
		settings[ClaudeExt] = reg
	}
	entry := settings[ClaudeExt].(Obj)
	var keep []any
	for _, r := range reasons(entry) {
		if r != disabledByUser {
			keep = append(keep, jsonNumber(r))
		}
	}
	if keep == nil {
		keep = []any{}
	}
	entry["disable_reasons"] = keep
	var warnings []string
	if len(keep) > 0 {
		warnings = append(warnings, fmt.Sprintf("Chrome itself disabled the Claude extension (reasons %v); "+
			"left as is, see chrome://extensions in the nested window", keep))
	}
	macs := get(prefs, "protection", "macs", "extensions")
	for _, k := range []string{"settings", "settings_encrypted_hash"} {
		delete(get(macs, k), ClaudeExt) // the hash of the entry before the change
	}
	return warnings, writeJSON(path, prefs)
}

// copyTreeInto copies a directory over dest, making it if needed.
func copyTreeInto(src, dest string) error {
	if err := os.MkdirAll(filepath.Dir(dest), 0o700); err != nil {
		return err
	}
	if _, err := os.Stat(dest); err == nil {
		if err := os.RemoveAll(dest); err != nil {
			return err
		}
	}
	if _, err := os.Stat(src); err != nil {
		return err // tree takes a directory gone mid-copy in stride; the extension's own is an error
	}
	// Links out of the extension are left out, as in a profile copy. Its
	// files are looked at first, as a profile's are, so that many with
	// future mtimes cost one wait in all.
	c := &copier{root: filepath.Clean(src), seen: sightings{}}
	c.survey(false)
	return c.tree(c.root, dest, false)
}

// NativeHost is the Claude Code native-messaging manifest's file name.
const NativeHost = "com.anthropic.claude_code_browser_extension.json"

// InstallNativeHost copies the user's native-messaging manifest into dir:
// Chrome reads them from <user-data-dir>/NativeMessagingHosts, so the
// Claude extension there needs its own copy to reach Claude Code.
func InstallNativeHost(dir, userChromeDir string) error {
	src := filepath.Join(userChromeDir, "NativeMessagingHosts", NativeHost)
	if _, err := os.Stat(src); err != nil {
		return nil
	}
	dest := filepath.Join(dir, "NativeMessagingHosts")
	if err := os.MkdirAll(dest, 0o700); err != nil {
		return err
	}
	tmp := filepath.Join(dest, NativeHost+".new")
	os.Remove(tmp)
	if err := copyFile(src, tmp); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(dest, NativeHost))
}

// DropSession forgets the tabs of the previous run, so that none reopen even
// if Chrome crashed. HardenPrefs clears the crash flag and pinned tabs.
func DropSession(dir string) error {
	for _, s := range []string{"Sessions", "Sessions_Encrypted"} {
		if err := os.RemoveAll(filepath.Join(dir, "Default", s)); err != nil {
			return err
		}
	}
	return nil
}

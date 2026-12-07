package prep

import (
	"os"
	"path/filepath"
)

// unpacked is Chrome's location for an extension loaded from a directory
// ("Load unpacked"; mojom::ManifestLocation::kUnpacked).
const unpacked = "4"

// EnsureTheme makes the profile in build/Default use the theme extension
// in the directory path, whose ID is id (theme.Resolve gives both: Chrome
// derives the ID from the path with symbolic links resolved). It writes
// what "Load unpacked" in chrome://extensions leaves in Preferences that
// Chrome needs to load it: the registration extensions.settings.<id>
// (location and path; Chrome fills in the rest at its next start), and
// extensions.theme.id, which Chrome would set itself at that start.
//
// As with the Claude extension (EnsureClaudeExt), a registration it writes
// has its integrity hashes removed rather than computed: on Linux Chrome
// takes the entry without one and signs it (issue #30's spike, Chrome 158).
//
// A registration Chrome has already taken (the same location and path, not
// turned off) is left exactly as it is, so a second call changes nothing.
// One turned off is written anew: picking another theme in Chrome turns
// this one off, and the account's colour is what tells the Chromes apart.
func EnsureTheme(build, path, id string) error {
	file := filepath.Join(build, "Default", "Preferences")
	prefs, _, err := readJSON(file)
	if err != nil {
		return err
	}
	if prefs == nil {
		prefs = Obj{}
	}
	ext := obj(prefs, "extensions")
	settings := obj(ext, "settings")
	entry, _ := settings[id].(Obj)
	if entry == nil || num(entry["location"]) != unpacked || str(entry, "path") != path || turnedOff(entry) {
		settings[id] = Obj{"location": jsonNumber(unpacked), "path": path}
		macs := get(prefs, "protection", "macs", "extensions")
		for _, k := range []string{"settings", "settings_encrypted_hash"} {
			delete(get(macs, k), id) // the hash of the entry before the change
		}
	}
	// The theme in use. Its "pack" is where Chrome found that theme's
	// colours, so another theme's does not stay with this ID.
	theme := obj(ext, "theme")
	if str(theme, "id") != id {
		theme["id"] = id
		delete(theme, "pack")
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return err
	}
	return writeJSON(file, prefs)
}

// RemoveTheme takes the theme extension id out of the profile in
// build/Default: its registration with its hashes, and its being the theme
// in use. Another theme in use, Chrome's seed colour among them, stays.
func RemoveTheme(build, id string) error {
	file := filepath.Join(build, "Default", "Preferences")
	prefs, ok, err := readJSON(file)
	if err != nil || !ok {
		return err
	}
	delete(get(prefs, "extensions", "settings"), id)
	macs := get(prefs, "protection", "macs", "extensions")
	for _, k := range []string{"settings", "settings_encrypted_hash"} {
		delete(get(macs, k), id)
	}
	if theme := get(prefs, "extensions", "theme"); str(theme, "id") == id {
		delete(theme, "id")
		delete(theme, "pack")
	}
	return writeJSON(file, prefs)
}

// turnedOff is whether an extension's registration has a disable reason:
// a list of them, or the bit mask older Chromes wrote.
func turnedOff(entry Obj) bool {
	switch r := entry["disable_reasons"].(type) {
	case nil:
		return false
	case []any:
		return len(r) > 0
	default:
		return num(r) != "0"
	}
}

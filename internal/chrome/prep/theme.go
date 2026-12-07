package prep

import (
	"os"
	"path/filepath"
	"slices"

	"github.com/mithro/go-claude-profile/internal/chrome/theme"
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
//
// A profile has one of claude-chrome's themes, so the registration of every
// other one goes (see ourTheme; themes is the directory they are made in):
// the Chrome had another colour's directory before, or the themes directory
// moved.
func EnsureTheme(build, themes, path, id string) error {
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
		dropHashes(prefs, id) // of the entry before the change
	}
	dropOtherThemes(prefs, themes, id)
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

// RemoveTheme takes claude-chrome's themes out of the profile in
// build/Default: the registration of the extension id (the Chrome's own
// theme; "" when its directory could not be resolved) and of every other
// one of them (see ourTheme), each with its hashes, and their being the
// theme in use. Another theme in use, Chrome's seed colour among them,
// stays, and so does every other extension.
func RemoveTheme(build, themes, id string) error {
	file := filepath.Join(build, "Default", "Preferences")
	prefs, ok, err := readJSON(file)
	if err != nil || !ok {
		return err
	}
	gone := dropOtherThemes(prefs, themes, "")
	if id != "" {
		delete(get(prefs, "extensions", "settings"), id)
		dropHashes(prefs, id)
		gone = append(gone, id)
	}
	if theme := get(prefs, "extensions", "theme"); slices.Contains(gone, str(theme, "id")) {
		delete(theme, "id")
		delete(theme, "pack")
	}
	return writeJSON(file, prefs)
}

// dropHashes removes the integrity hashes of the extension id's
// registration.
func dropHashes(prefs Obj, id string) {
	macs := get(prefs, "protection", "macs", "extensions")
	for _, k := range []string{"settings", "settings_encrypted_hash"} {
		delete(get(macs, k), id)
	}
}

// dropOtherThemes removes, with its hashes, every registration that is one
// of claude-chrome's themes (ourTheme) except keep's, and returns their IDs.
func dropOtherThemes(prefs Obj, themes, keep string) []string {
	settings := get(prefs, "extensions", "settings")
	var gone []string
	for id, v := range settings {
		if entry, _ := v.(Obj); id != keep && ourTheme(entry, themes) {
			gone = append(gone, id)
		}
	}
	for _, id := range gone {
		delete(settings, id)
		dropHashes(prefs, id)
	}
	return gone
}

// ourTheme is whether an extension's registration is of one of
// claude-chrome's themes. The registration must be of an unpacked extension
// (which Chrome loads from the directory in "path", an absolute path with
// the symbolic links of the day it was registered resolved), and either:
//
//   - the directory is directly in themes, the directory claude-chrome
//     makes its themes in, and nothing else. The path is compared as it is
//     written and with its symbolic links resolved, against themes as it is
//     given and resolved, so a directory that is gone still counts, and so
//     does one registered before a link on the way changed; or
//   - the directory is a .../claude-chrome/themes/<name> somewhere else (the
//     data directory was another one then, XDG_DATA_HOME or a link having
//     changed), or is what a symbolic link directly in themes leads to, and
//     still holds a manifest claude-chrome wrote (theme.Made). One that is
//     gone, or holds anything else, is not touched: its path alone does not
//     say whose it is.
//
// Any other unpacked extension is the user's own (one being developed is
// registered the same way) and is never one of these.
func ourTheme(entry Obj, themes string) bool {
	path := str(entry, "path")
	if entry == nil || num(entry["location"]) != unpacked || !filepath.IsAbs(path) {
		return false
	}
	path = filepath.Clean(path)
	roots := []string{filepath.Clean(themes)}
	if real, err := filepath.EvalSymlinks(themes); err == nil {
		roots = append(roots, real)
	}
	dirs := []string{path}
	if real, err := filepath.EvalSymlinks(path); err == nil {
		dirs = append(dirs, real)
	}
	for _, d := range dirs {
		if themes != "" && slices.Contains(roots, filepath.Dir(d)) {
			return true
		}
	}
	parent := filepath.Dir(path)
	if filepath.Base(parent) == "themes" && filepath.Base(filepath.Dir(parent)) == "claude-chrome" {
		return theme.Made(path)
	}
	// What a link in the themes directory leads to.
	names, _ := os.ReadDir(themes)
	for _, n := range names {
		if n.Type()&os.ModeSymlink == 0 {
			continue
		}
		if real, err := filepath.EvalSymlinks(filepath.Join(themes, n.Name())); err == nil && slices.Contains(dirs, real) {
			return theme.Made(path)
		}
	}
	return false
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

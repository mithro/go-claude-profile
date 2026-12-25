package config

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
)

// DefaultConfigName is the config whose files a profile with no config
// recorded gets.
const DefaultConfigName = "base"

// remoteName is the Remote Control profile's name, and the config whose
// files it gets when it has no config recorded, in place of
// DefaultConfigName: it is managed apart from the others (the owner), so it
// has nothing of theirs unless its entry or a link says so. It is told by its
// name only until profiles have kinds (the later design of managed services).
const remoteName = "rc"

// Lists is what a profile's managed files are read from.
type Lists struct {
	Config   string   // the config whose own keys apply: "" for none
	Settings []string // as written; relative ones are to File.Dir
	Global   []string
	ClaudeMD string // "" for none
}

// ListsFor is the lists of profile, were its config configName ("" for
// the one recorded). The profile's own lists if its entry has them, else
// the six built-in ones. The config "clean" has no built-in ones. Both
// spellings of an address's profile give the same built-in ones
// (profileDirName), but for one with both directories and no entry: that
// CheckedListsFor refuses, and whoever reads the files asks it.
func (f *File) ListsFor(profile, configName string) Lists {
	l, _ := f.lists(profile, configName)
	return l
}

// CheckedListsFor is ListsFor for reading the files of the lists. It is an
// error when a built-in list names the profile's directory under profiles/
// and that is there under both spellings of the profile's name: nothing can
// tell which is meant, and the files of the other would be skipped without
// a word. The same is refused of a profile's own directory (profile.Twin).
func (f *File) CheckedListsFor(profile, configName string) (Lists, error) {
	l, twins := f.lists(profile, configName)
	if twins != nil {
		return Lists{}, fmt.Errorf("profiles/%s and profiles/%s are the same profile's files under the two spellings of its name: remove or merge one", twins[0], twins[1])
	}
	return l, nil
}

// lists is ListsFor, and the two directories under profiles/ that are the
// two spellings of the profile's name when a built-in list is of them; nil
// when there are not two, or no list names them.
func (f *File) lists(profile, configName string) (l Lists, twins []string) {
	p := f.ProfileConf(profile)
	if configName == "" {
		configName = p.Config
	}
	if configName == "" {
		configName = DefaultConfigName
		if profile == remoteName {
			configName = remoteName
		}
	}
	// As the file spells it: the config's directory has one name.
	configName = f.ConfigKey(configName)

	if _, ok := f.ConfigNamed(configName); ok {
		l.Config = configName
	}
	if configName != ConfigClean {
		dir := f.profileDirName(profile)
		if p.SettingsFiles == nil || p.GlobalFiles == nil {
			twins = twinNames(f.profileDirs(profile))
		}
		l.Settings = builtInList(configName, dir, "settings")
		l.Global = builtInList(configName, dir, "claude")
		l.ClaudeMD = configDir(configName) + "/CLAUDE.md"
	}
	// A list that is there replaces the built-in one whole, an empty one
	// too.
	if p.SettingsFiles != nil {
		l.Settings = slices.Clone(p.SettingsFiles)
	}
	if p.GlobalFiles != nil {
		l.Global = slices.Clone(p.GlobalFiles)
	}
	if p.ClaudeMD != nil {
		l.ClaudeMD = *p.ClaudeMD
	}
	return l, twins
}

// twinNames is the first two of names that are the two spellings of one
// name, or nil.
func twinNames(names []string) []string {
	for i, a := range names {
		for _, b := range names[i+1:] {
			if SameName(a, b) {
				return []string{a, b}
			}
		}
	}
	return nil
}

// profileDirName is what the directory of profile is called under
// profiles/ in the built-in paths. A listed file that is not there is
// skipped without a word, so it must not depend on which spelling of an
// address was asked for, nor hide what is on disk: it is the spelling
// there is a directory of, when that is one, else the key of the profile's
// entry, else profile.
func (f *File) profileDirName(profile string) string {
	if dirs := f.profileDirs(profile); len(dirs) == 1 {
		return dirs[0]
	}
	return f.ProfileKey(profile)
}

// profileDirs are the directories under profiles/ that are profile's, in
// either spelling.
func (f *File) profileDirs(profile string) []string {
	// A File that was not loaded has no directory to look in.
	if f.Dir == "" {
		return nil
	}
	root := filepath.Join(f.Dir, "profiles")
	// Not there, or not to be read: there is nothing to go by.
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	var dirs []string
	for _, e := range entries {
		if !SameName(e.Name(), profile) {
			continue
		}
		// A link to a directory is one.
		if info, err := os.Stat(filepath.Join(root, e.Name())); err == nil && info.IsDir() {
			dirs = append(dirs, e.Name())
		}
	}
	return dirs
}

// configDir is the directory of a config's files in the built-in paths.
func configDir(config string) string { return "configs/" + config }

// builtInList is the list of a profile that writes none: the config's
// files, then the profile's own, each as base, host and local. stem is
// what the files' names start with.
func builtInList(config, profile, stem string) []string {
	var out []string
	for _, dir := range []string{configDir(config), "profiles/" + profile} {
		for _, part := range []string{"base", "host", "local"} {
			out = append(out, dir+"/"+stem+"."+part+".json")
		}
	}
	return out
}

// validateLists checks the lists a profile's entry writes.
func validateLists(where string, p Profile) error {
	for _, list := range []struct {
		key   string
		paths []string
	}{
		{"settings_files", p.SettingsFiles},
		{"global_files", p.GlobalFiles},
	} {
		for _, path := range list.paths {
			if path == "" || strings.ContainsFunc(path, unicode.IsControl) {
				return fmt.Errorf("%s.%s: %q is not a path", where, list.key, path)
			}
		}
	}
	return nil
}

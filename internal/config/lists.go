package config

import (
	"fmt"
	"slices"
	"strings"
	"unicode"
)

// DefaultConfigName is the config whose files a profile with no config
// recorded gets.
const DefaultConfigName = "base"

// Lists is what a profile's managed files are read from.
type Lists struct {
	Config   string   // the config whose own keys apply: "" for none
	Settings []string // as written; relative ones are to File.Dir
	Global   []string
	ClaudeMD string // "" for none
}

// ListsFor is the lists of profile, were its config configName ("" for
// the one recorded). The profile's own lists if its entry has them, else
// the six built-in ones. The config "clean" has no built-in ones.
func (f *File) ListsFor(profile, configName string) Lists {
	p := f.ProfileConf(profile)
	if configName == "" {
		configName = p.Config
	}
	if configName == "" {
		configName = DefaultConfigName
	}
	// As the file spells it: the config's directory has one name.
	configName = f.ConfigKey(configName)

	var l Lists
	if _, ok := f.ConfigNamed(configName); ok {
		l.Config = configName
	}
	if configName != ConfigClean {
		l.Settings = builtInList(configName, profile, "settings")
		l.Global = builtInList(configName, profile, "claude")
		l.ClaudeMD = "configs/" + configName + "/CLAUDE.md"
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
	return l
}

// builtInList is the list of a profile that writes none: the config's
// files, then the profile's own, each as base, host and local. stem is
// what the files' names start with. This is the only place a name is
// filled into a path.
func builtInList(config, profile, stem string) []string {
	var out []string
	for _, dir := range []string{"configs/" + config, "profiles/" + profile} {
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

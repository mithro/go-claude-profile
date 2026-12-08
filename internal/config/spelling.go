package config

import (
	"fmt"
	"maps"
	"slices"
	"strings"
)

// Two spellings of one name. The owner, 8 December 2026: "Make
// me@example.org and me-example-org be the same profile and config" (the
// owner gave their own address as the example, here as in issue #68). A
// name that is an address has one other spelling, its dashed form
// (Dashed), and the two are one name (SameName): one profile, one config,
// whichever spelling is on disk or in config.json ("Whichever exists").

// Dashed is the other spelling of a name that is an address: @ and every
// . turned into -, as me@example.org is me-example-org. "" for a name that
// is not an address, that is not a valid profile name, or whose dashed
// form is not one (too long for a slice's name: a dash costs more there
// than a dot).
func Dashed(name string) string {
	if !strings.Contains(name, "@") || ValidProfileName(name) != nil {
		return ""
	}
	d := strings.NewReplacer("@", "-", ".", "-").Replace(name)
	if ValidProfileName(d) != nil {
		return ""
	}
	return d
}

// SameName reports whether a and b name the same profile or config: they
// are equal, or one is the dashed spelling of the other. Nothing else
// counts: me-example.org is not me@example.org, and two addresses whose
// dashed spellings are the same (me@example.org, me.example@org) are two
// names.
func SameName(a, b string) bool {
	if a == b {
		return true
	}
	if d := Dashed(a); d != "" && d == b {
		return true
	}
	d := Dashed(b)
	return d != "" && d == a
}

// Lookup is the one of names that name is: name itself when it is among
// them, else the one that is the same name in its other spelling. found is
// false when there is none, and when a dashed name stands for more than
// one address among them (matches then lists them).
func Lookup(names []string, name string) (key string, found bool, matches []string) {
	if slices.Contains(names, name) {
		return name, true, []string{name}
	}
	for _, n := range names {
		if SameName(n, name) {
			matches = append(matches, n)
		}
	}
	slices.Sort(matches)
	if len(matches) == 1 {
		return matches[0], true, matches
	}
	return "", false, matches
}

// ProfileConf is what config.json says of the profile name (profiles.<name>),
// found under either spelling; the zero value when nothing.
func (f *File) ProfileConf(name string) Profile {
	if key, ok, _ := Lookup(slices.Collect(maps.Keys(f.Profiles)), name); ok {
		return f.Profiles[key]
	}
	return Profile{}
}

// ProfileKey is the key profiles.<…> has for the profile name in
// config.json, in whichever spelling it is written there; name itself
// when there is none.
func (f *File) ProfileKey(name string) string {
	if key, ok, _ := Lookup(slices.Collect(maps.Keys(f.Profiles)), name); ok {
		return key
	}
	return name
}

// ConfigKey is the name of config.json's config that name is, in either
// spelling; name itself when it is a built-in one or none.
func (f *File) ConfigKey(name string) string {
	if name == ConfigDefault || name == ConfigClean {
		return name
	}
	if key, ok, _ := Lookup(slices.Collect(maps.Keys(f.Configs)), name); ok {
		return key
	}
	return name
}

// Ambiguous lists the configs a dashed name could be, when it could be
// more than one; nil otherwise.
func (f *File) Ambiguous(name string) []string {
	if _, ok, matches := Lookup(slices.Collect(maps.Keys(f.Configs)), name); !ok && len(matches) > 1 {
		return matches
	}
	return nil
}

// Ignores reports whether ignore_profiles names the profile, in either
// spelling.
func (f *File) Ignores(name string) bool {
	return slices.ContainsFunc(f.IgnoreProfiles, func(n string) bool { return SameName(n, name) })
}

// twoSpellings is an error when two keys of one map of config.json are
// one name in two spellings.
func twoSpellings(where string, keys []string) error {
	slices.Sort(keys)
	for i, a := range keys {
		for _, b := range keys[i+1:] {
			if SameName(a, b) {
				return fmt.Errorf("%s: %q and %q are one name in two spellings (an address and its dashed form): keep one", where, a, b)
			}
		}
	}
	return nil
}

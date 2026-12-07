// Package config loads claude-profile's own configuration file,
// ~/.config/claude-profile/config.json. A missing file means all defaults.
package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/mithro/go-claude-profile/internal/xdg"
)

// Limits are systemd resource-control properties, by name.
type Limits map[string]string

var allowedLimits = []string{"CPUQuota", "CPUWeight", "MemoryHigh", "MemoryMax", "MemorySwapMax", "TasksMax"}

const (
	DefaultTmpDir  = "~/.claude-tmp"
	DefaultLinkDir = "~/bin"
)

// DefaultSessionLimits are the per-session limits when config.json sets none.
func DefaultSessionLimits() Limits {
	return Limits{"MemoryHigh": "6G", "MemoryMax": "8G", "MemorySwapMax": "2G", "TasksMax": "4096"}
}

// Profile is per-profile configuration.
type Profile struct {
	Account       string `json:"account"`
	SliceLimits   Limits `json:"slice_limits"`
	SessionLimits Limits `json:"session_limits"`
	// Chromes are the Chromes the profile may use; the first is its default.
	Chromes []string `json:"chromes"`
	// Setup is the setup the profile was made from and is checked against:
	// "default", "clean" or one of setups. "" for none.
	Setup string `json:"setup"`
}

// The two setups every config has.
const (
	SetupDefault = "default" // what the default profile (~/.claude) has
	SetupClean   = "clean"   // nothing but the status line
)

// Setup says what a new profile starts with: a base, and changes to it.
type Setup struct {
	// From is the base: "clean", a profile's name ("default" is ~/.claude),
	// or a directory (absolute, or starting with ~/).
	From string `json:"from"`
	// Settings are top-level settings.json keys laid over the base's. A
	// value replaces the base's whole, except enabledPlugins and
	// extraKnownMarketplaces, which are merged entry by entry; null
	// removes the key.
	Settings map[string]json.RawMessage `json:"settings"`
	// Plugins are name@marketplace entries switched on after Settings.
	Plugins []string `json:"plugins"`
	// ClaudeMD is a file whose content becomes the profile's CLAUDE.md,
	// instead of the base's.
	ClaudeMD string `json:"claude_md"`
	// Links maps a path inside the profile to the path it links to.
	Links map[string]string `json:"links"`
}

// FromDir reports whether From names a directory rather than a profile.
func (s Setup) FromDir() bool {
	return strings.HasPrefix(s.From, "/") || s.From == "~" || strings.HasPrefix(s.From, "~/")
}

// Config is a named set of launch arguments.
type Config struct {
	Profile       string            `json:"profile"`
	Args          []string          `json:"args"`
	Env           map[string]string `json:"env"`
	EnvDefault    map[string]string `json:"env_default"`
	PathPrepend   []string          `json:"path_prepend"`
	RequireEnv    []string          `json:"require_env"`
	SessionLimits Limits            `json:"session_limits"`
}

// managedComment is the "_comment" key, which only the top level has: the
// note the writer puts first in the file (ManagedComment). Its text is
// not kept, so a config is the same with it and without it.
type managedComment struct{}

func (*managedComment) UnmarshalJSON(data []byte) error {
	var s string
	if string(data) == "null" || json.Unmarshal(data, &s) != nil {
		return errors.New("_comment: must be a string")
	}
	return nil
}

// File is the whole configuration file.
type File struct {
	Comment        managedComment     `json:"_comment"`
	Accounts       Accounts           `json:"accounts"`
	ClaudePath     string             `json:"claude_path"`
	TmpDir         string             `json:"tmp_dir"`
	LinkDir        string             `json:"link_dir"`
	IgnoreProfiles []string           `json:"ignore_profiles"`
	ExtraProfiles  map[string]string  `json:"extra_profiles"`
	SessionLimits  Limits             `json:"session_limits"`
	Profiles       map[string]Profile `json:"profiles"`
	Configs        map[string]Config  `json:"configs"`
	Setups         map[string]Setup   `json:"setups"`
	Chromes        map[string]Chrome  `json:"chromes"`
	Display        Display            `json:"display"`

	// sessionLimitsSet records that config.json set session_limits itself,
	// before the defaults were merged in.
	sessionLimitsSet bool
}

// ConfiguredLimits names, as config keys and sorted, the non-empty limits
// config.json sets itself. The default session limits alone are not
// listed.
func (f *File) ConfiguredLimits() []string {
	var out []string
	if f.sessionLimitsSet {
		out = append(out, "session_limits")
	}
	for name, p := range f.Profiles {
		if len(p.SliceLimits) > 0 {
			out = append(out, "profiles."+name+".slice_limits")
		}
		if len(p.SessionLimits) > 0 {
			out = append(out, "profiles."+name+".session_limits")
		}
	}
	for name, c := range f.Configs {
		if len(c.SessionLimits) > 0 {
			out = append(out, "configs."+name+".session_limits")
		}
	}
	slices.Sort(out)
	return out
}

var (
	// plainNameRE is the name of a Chrome, a purpose and a setup, and what
	// a profile's name was before it could be an account's address.
	plainNameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)
	// profileNameRE adds @ and . to plainNameRE, each between two other
	// characters: the first character is still a letter or a digit, and
	// neither is last or beside another.
	profileNameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*(?:[.@][a-z0-9-]+)*$`)
	configNameRE  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._@-]*$`)
)

// maxEscapedProfileName is the longest a profile's name may be once
// escaped for its slice: systemd takes a unit name of at most 255 bytes,
// and the slice is "claude-" + the escaped name + ".slice". The directory
// (~/.claude-<name>, at most 255 bytes) is then short enough too.
const maxEscapedProfileName = 255 - len("claude-") - len(".slice")

// ValidProfileName reports whether name may name a profile. Discovery
// takes a directory ~/.claude-<name> as a profile under the same rule, so
// what cannot be made is not found, and what is found is not refused
// later. The rule:
//
//   - Lower-case letters, digits and dashes, starting with a letter or a
//     digit. That keeps a name from being a hidden file, "." or "..", an
//     option (-x) or a path, and from differing only in case from another.
//   - An account's address too (me@example.com): one @ at most, and dots
//     only in a name with an @. Without the @, ~/.claude-work.bak and
//     ~/.claude-old.2025, which are copies of a profile's directory, would
//     be profiles.
//   - Neither @ nor . first, last or beside another: no address has them
//     so, and a trailing dot is lost where a name is read out of a
//     sentence or copied to a filesystem that drops it.
//   - The slice's unit name must fit (maxEscapedProfileName); a dash and
//     an @ are four bytes each there (slice.Escape).
//   - "default" names ~/.claude; "tmp" is reserved because ~/.claude-tmp is
//     the temp directory.
func ValidProfileName(name string) error {
	if !profileNameRE.MatchString(name) {
		return fmt.Errorf("invalid profile name %q: use lower-case letters, digits and dashes, starting with a letter or digit, or an email address (me@example.com)", name)
	}
	at := strings.Count(name, "@")
	if at > 1 {
		return fmt.Errorf("invalid profile name %q: more than one @", name)
	}
	if at == 0 && strings.Contains(name, ".") {
		return fmt.Errorf("invalid profile name %q: a dot is only allowed in an email address (me@example.com)", name)
	}
	if name == "tmp" {
		return fmt.Errorf("profile name %q is reserved", name)
	}
	if escaped := len(name) + 3*(strings.Count(name, "-")+at); escaped > maxEscapedProfileName {
		return fmt.Errorf("invalid profile name %q: too long (its systemd slice's name would be %d bytes too long)", name, escaped-maxEscapedProfileName)
	}
	return nil
}

// Path is where the configuration file lives. A relative XDG_CONFIG_HOME
// is ignored (xdg.Dir).
func Path(env map[string]string, home string) string {
	return filepath.Join(xdg.Dir(env, "XDG_CONFIG_HOME", filepath.Join(home, ".config")), "claude-profile", "config.json")
}

// Load reads and validates the configuration file at path. A missing file
// gives the defaults.
func Load(path, home string) (*File, error) {
	var f File
	data, err := os.ReadFile(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return nil, err
	default:
		if err := removedNameArg(data); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		dec := json.NewDecoder(bytes.NewReader(data))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&f); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		if err := f.validate(); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
	}
	f.finish(home)
	return &f, nil
}

// removedNameArg is the error for a config that still has name_arg, the
// one key that was removed: which config, and what to do about both things
// the key did (it took an argument as the session's name, and set its env
// variable from it). Without it the key is an unknown field like any
// other, and that error does not say where the key is. Anything else wrong
// with data is left to Load.
func removedNameArg(data []byte) error {
	var f struct {
		Configs map[string]map[string]json.RawMessage `json:"configs"`
	}
	if json.Unmarshal(data, &f) != nil {
		return nil
	}
	for _, name := range slices.Sorted(maps.Keys(f.Configs)) {
		if _, ok := f.Configs[name]["name_arg"]; ok {
			return fmt.Errorf("configs.%s.name_arg: this key was removed: a launcher now passes every argument to Claude unchanged,"+
				" and no longer sets the key's env variable."+
				" Delete the key, set that variable yourself if the session needs it,"+
				" and name a session as with claude: --name NAME", name)
		}
	}
	return nil
}

func (f *File) validate() error {
	if err := f.validateAccounts(); err != nil {
		return err
	}
	if err := f.validateChromes(); err != nil {
		return err
	}
	if err := f.Display.validate(); err != nil {
		return err
	}
	if err := checkLimits("session_limits", f.SessionLimits); err != nil {
		return err
	}
	for name, p := range f.Profiles {
		if err := ValidProfileName(name); err != nil {
			return fmt.Errorf("profiles: %w", err)
		}
		if err := checkLimits("profiles."+name+".slice_limits", p.SliceLimits); err != nil {
			return err
		}
		if err := f.validateProfileChromes(name, p.Chromes); err != nil {
			return err
		}
		if err := checkLimits("profiles."+name+".session_limits", p.SessionLimits); err != nil {
			return err
		}
		if p.Setup != "" {
			if name == "default" {
				return fmt.Errorf("profiles.default.setup: the default profile is what setups are made from; it cannot have one")
			}
			if _, ok := f.SetupNamed(p.Setup); !ok {
				return fmt.Errorf("profiles.%s.setup: no setup named %q (setups: %s)", name, p.Setup, strings.Join(f.SetupNames(), ", "))
			}
		}
	}
	for name, s := range f.Setups {
		if err := validateSetup(name, s); err != nil {
			return err
		}
	}
	for name := range f.ExtraProfiles {
		if name == "default" {
			return fmt.Errorf("extra_profiles: %q is ~/.claude and cannot be redefined", name)
		}
		if err := ValidProfileName(name); err != nil {
			return fmt.Errorf("extra_profiles: %w", err)
		}
	}
	for name, c := range f.Configs {
		if !configNameRE.MatchString(name) || name == "claude-profile" {
			return fmt.Errorf("configs: invalid config name %q", name)
		}
		if name == "claude" {
			return fmt.Errorf("configs: %q is not allowed: setup never creates a `claude` symlink, so a `claude` launcher has to be linked by hand", name)
		}
		if c.Profile == "" {
			return fmt.Errorf("configs.%s: profile is required", name)
		}
		if err := ValidProfileName(c.Profile); err != nil {
			return fmt.Errorf("configs.%s: %w", name, err)
		}
		for _, m := range []map[string]string{c.Env, c.EnvDefault} {
			for k := range m {
				if k == "" || strings.Contains(k, "=") {
					return fmt.Errorf("configs.%s: invalid environment variable name %q", name, k)
				}
				// These two say which profile a session is in: only the
				// config's profile sets them.
				if k == "CLAUDE_CONFIG_DIR" || k == "CLAUDE_PROFILE" {
					return fmt.Errorf("configs.%s: %s cannot be set by a config: it follows from the config's profile", name, k)
				}
			}
		}
		if err := checkLimits("configs."+name+".session_limits", c.SessionLimits); err != nil {
			return err
		}
	}
	return nil
}

// notPlain is a character that cannot be in a plugin's ID.
func notPlain(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }

func validateSetup(name string, s Setup) error {
	where := "setups." + name
	if !plainNameRE.MatchString(name) {
		return fmt.Errorf("setups: invalid setup name %q: use lower-case letters, digits and dashes, starting with a letter or digit", name)
	}
	if name == SetupDefault || name == SetupClean {
		return fmt.Errorf("setups: %q is built in and cannot be redefined", name)
	}
	switch {
	case s.From == "":
		return fmt.Errorf("%s: from is required (clean, a profile's name, or a directory)", where)
	case s.FromDir(), s.From == SetupClean, s.From == "default":
	default:
		if err := ValidProfileName(s.From); err != nil {
			return fmt.Errorf("%s.from: %q is not clean, a profile's name, or a directory (absolute, or starting with ~/)", where, s.From)
		}
	}
	for key, raw := range s.Settings {
		if key == "" {
			return fmt.Errorf("%s.settings: an empty key", where)
		}
		if key == "enabledPlugins" || key == "extraKnownMarketplaces" {
			var entries map[string]json.RawMessage
			if json.Unmarshal(raw, &entries) != nil {
				return fmt.Errorf("%s.settings.%s: must be an object", where, key)
			}
		}
	}
	for _, id := range s.Plugins {
		if n, m, ok := strings.Cut(id, "@"); !ok || n == "" || m == "" || strings.HasPrefix(id, "-") || strings.ContainsFunc(id, notPlain) {
			return fmt.Errorf("%s.plugins: %q is not NAME@MARKETPLACE", where, id)
		}
	}
	if s.ClaudeMD != "" && !filepath.IsAbs(s.ClaudeMD) && !strings.HasPrefix(s.ClaudeMD, "~/") {
		return fmt.Errorf("%s.claude_md: %q must be absolute, or start with ~/", where, s.ClaudeMD)
	}
	for link, target := range s.Links {
		if link == "" || link == "." || strings.HasPrefix(link, "~") || filepath.IsAbs(link) || !filepath.IsLocal(link) || filepath.Clean(link) != link || strings.ContainsFunc(link, unicode.IsControl) {
			return fmt.Errorf("%s.links: %q is not a path inside the profile", where, link)
		}
		switch strings.Split(link, "/")[0] {
		case "settings.json", "settings.local.json", "CLAUDE.md", ".claude.json", ".credentials.json", "history.jsonl",
			"plugins", "projects", "sessions", "todos", "tasks", "file-history", "session-env", "uploads", "backups":
			return fmt.Errorf("%s.links: %q cannot be a link: Claude Code or the setup keeps it", where, link)
		}
		if link == "skills/synced" || strings.HasPrefix(link, ".claude.json") {
			return fmt.Errorf("%s.links: %q cannot be a link: Claude Code or the setup keeps it", where, link)
		}
		// A link inside a link would be made in what the outer one leads to.
		for other := range s.Links {
			if strings.HasPrefix(link, other+"/") {
				return fmt.Errorf("%s.links: %q is inside the link %q", where, link, other)
			}
		}
		if !filepath.IsAbs(target) && !strings.HasPrefix(target, "~/") {
			return fmt.Errorf("%s.links.%s: %q must be absolute, or start with ~/", where, link, target)
		}
	}
	return nil
}

// SetupNamed is the setup with that name: one of the two built in, or one
// of the file's.
func (f *File) SetupNamed(name string) (Setup, bool) {
	switch name {
	case SetupDefault:
		return Setup{From: "default"}, true
	case SetupClean:
		return Setup{From: SetupClean}, true
	}
	s, ok := f.Setups[name]
	return s, ok
}

// SetupNames lists the setups: default, clean, then the file's by name.
func (f *File) SetupNames() []string {
	return append([]string{SetupDefault, SetupClean}, slices.Sorted(maps.Keys(f.Setups))...)
}

func checkLimits(where string, l Limits) error {
	for k, v := range l {
		if !slices.Contains(allowedLimits, k) {
			return fmt.Errorf("%s: %q is not one of %s", where, k, strings.Join(allowedLimits, ", "))
		}
		if v == "" || strings.ContainsAny(v, " \t\n") {
			return fmt.Errorf("%s: invalid value %q for %s", where, v, k)
		}
	}
	return nil
}

// finish fills in defaults and expands ~ in paths.
func (f *File) finish(home string) {
	if f.TmpDir == "" {
		f.TmpDir = DefaultTmpDir
	}
	if f.Display.Mode == "" {
		f.Display.Mode = DisplayAuto
	}
	if f.LinkDir == "" {
		f.LinkDir = DefaultLinkDir
	}
	f.TmpDir = Expand(home, f.TmpDir)
	f.LinkDir = Expand(home, f.LinkDir)
	f.ClaudePath = Expand(home, f.ClaudePath)
	f.sessionLimitsSet = len(f.SessionLimits) > 0
	merged := DefaultSessionLimits()
	maps.Copy(merged, f.SessionLimits)
	f.SessionLimits = merged
	for k, v := range f.ExtraProfiles {
		f.ExtraProfiles[k] = Expand(home, v)
	}
	for name, s := range f.Setups {
		if s.FromDir() {
			s.From = Expand(home, s.From)
		}
		s.ClaudeMD = Expand(home, s.ClaudeMD)
		s.Links = maps.Clone(s.Links)
		for k, v := range s.Links {
			s.Links[k] = Expand(home, v)
		}
		f.Setups[name] = s
	}
	for name, c := range f.Configs {
		c.PathPrepend = slices.Clone(c.PathPrepend)
		for i, p := range c.PathPrepend {
			c.PathPrepend[i] = Expand(home, p)
		}
		f.Configs[name] = c
	}
}

// Expand replaces a leading ~ or ~/ with home.
func Expand(home, p string) string {
	if p == "~" {
		return home
	}
	if rest, ok := strings.CutPrefix(p, "~/"); ok {
		return filepath.Join(home, rest)
	}
	return p
}

// SessionLimitsFor merges the session limits: top level, then the profile's,
// then the config's.
func (f *File) SessionLimitsFor(profileName, configName string) Limits {
	out := Limits{}
	maps.Copy(out, f.SessionLimits)
	maps.Copy(out, f.Profiles[profileName].SessionLimits)
	if configName != "" {
		maps.Copy(out, f.Configs[configName].SessionLimits)
	}
	return out
}

// ConfigNames lists the configs, sorted.
func (f *File) ConfigNames() []string { return slices.Sorted(maps.Keys(f.Configs)) }

// Package config loads claude-profile's own configuration: the files
// config.base.json, config.host.json and config.local.json in
// ~/.config/claude-profile, merged. A missing file means all defaults.
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"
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
	// Config names the config the profile was made from and is checked
	// against: "clean" or one of the file's configs. "" for none.
	Config string `json:"config"`
	// SettingsFiles and GlobalFiles are the files merged into what is
	// managed of settings.json and of .claude.json, in order. A relative
	// path is to the configuration's directory. nil for the built-in list
	// (ListsFor).
	SettingsFiles []string `json:"settings_files"`
	GlobalFiles   []string `json:"global_files"`
	// ClaudeMD is the file whose content becomes the profile's CLAUDE.md:
	// "" for none, nil for the built-in one.
	ClaudeMD *string `json:"claude_md"`
}

// ConfigClean is the config that is built in: every configuration has it.
// It has no files.
const ConfigClean = "clean"

// Template is one config: what a config gives its profiles beside the
// files they list. It is an entry of "configs" in the configuration, or the one
// built in. The type is not called Config so that it is not taken for the
// configuration file, which is File.
type Template struct {
	// Plugins are name@marketplace entries switched on.
	Plugins []string `json:"plugins"`
	// Links maps a path inside the profile to the path it links to.
	Links map[string]string `json:"links"`
	// Account is the address new logs a profile in with when it is given
	// none, and records as profiles.<name>.account. It is not part of
	// what a profile is compared with.
	Account string `json:"account"`
	// ClaudeAI is what the profile's claude.ai account brings into it; nil
	// for all of it, as Claude Code has it.
	ClaudeAI *ClaudeAI `json:"claude_ai"`
	// Exact makes the config all its profiles have at user scope: apply
	// removes the MCP servers and plugins it does not give, and doctor
	// fails on them. False: they are left alone, as before.
	Exact bool `json:"exact"`
	// TrustedFolders are the folders the profiles trust without being
	// asked: Claude Code uses the hooks, settings and MCP servers of one,
	// and of the folders below it that are in no git repository of their
	// own. Absolute, or starting with ~/; never a
	// folder that is or holds the home folder (validateTrusted).
	TrustedFolders []string `json:"trusted_folders"`
}

// ClaudeAI is what of a claude.ai account a config's profiles get. Each key
// left out (nil) means what Claude Code does by itself.
type ClaudeAI struct {
	// Connectors are the account's connectors the profiles get, by name
	// as Claude Code shows them without "claude.ai " (Gmail, Google
	// Drive): every other one is denied. Empty: none.
	Connectors *[]string `json:"connectors"`
	// SyncedPlugins is settings.json's syncClaudeAiPlugins.
	SyncedPlugins *bool `json:"synced_plugins"`
}

// ConnectorPrefix is what Claude Code puts before a claude.ai connector's
// name to make its MCP server's name.
const ConnectorPrefix = "claude.ai "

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

// File is the whole configuration, as the three files merged give it.
type File struct {
	Comment        managedComment      `json:"_comment"`
	Accounts       Accounts            `json:"accounts"`
	ClaudePath     string              `json:"claude_path"`
	TmpDir         string              `json:"tmp_dir"`
	LinkDir        string              `json:"link_dir"`
	IgnoreProfiles []string            `json:"ignore_profiles"`
	ExtraProfiles  map[string]string   `json:"extra_profiles"` // once loaded, clean absolute paths
	SessionLimits  Limits              `json:"session_limits"`
	Profiles       map[string]Profile  `json:"profiles"`
	Configs        map[string]Template `json:"configs"`
	Chromes        map[string]Chrome   `json:"chromes"`
	Display        Display             `json:"display"`
	// DefaultConfig is the config a new profile starts with when none has
	// its name or its account's address (StartingConfig). "" for none.
	DefaultConfig string `json:"default_config"`

	// sessionLimitsSet records that config.json set session_limits itself,
	// before the defaults were merged in.
	sessionLimitsSet bool

	// Dir is the directory the files are in.
	Dir string `json:"-"`
	// OldFile is the path of a config.json found there, "" for none.
	OldFile string `json:"-"`
	// anyFile records that one of the three files is there.
	anyFile bool
}

// OldFileWarning says that the one configuration file there is, is the old
// one, which nothing reads: all it sets is as if it were not set. "" when
// there is no such file, or one of the three that are read is there too.
func (f *File) OldFileWarning() string {
	if f.OldFile == "" || f.anyFile {
		return ""
	}
	return f.OldFile + " is no longer read and there is no " + LocalFile + ": running on defaults (see Upgrading in the README)"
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
	slices.Sort(out)
	return out
}

var (
	// plainNameRE is the name of a Chrome and a purpose, and what a
	// profile's name was before it could be an account's address.
	plainNameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)
	// profileNameRE adds . and @ to plainNameRE, each between two other
	// characters: the first character is still a letter or a digit, and
	// neither is last or beside another. (One @ at most is checked apart.)
	profileNameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*(?:[.@][a-z0-9-]+)*$`)
)

// maxEscapedProfileName is the longest a profile's name may be once
// escaped for its slice: systemd takes a unit name of at most 255 bytes,
// and the slice is "claude-" + the escaped name + ".slice". The directory
// (~/.claude-<name>, at most 255 bytes) is then short enough too.
const maxEscapedProfileName = 255 - len("claude-") - len(".slice")

// reservedNames are the names no profile and no config may have, each with
// the reason: claude-<name> and ~/.claude-<name> are something else's. A
// directory ~/.claude-<name> of one is therefore not a profile, whatever it
// holds. With prefix, every name that starts with the word is reserved.
// The next reserved word is one line here.
var reservedNames = []struct {
	word   string
	prefix bool
	why    string
}{
	{"tmp", false, "~/.claude-tmp is the temp directory"},
	// The program is the tool under every name that starts claude-profile
	// (launch.IsToolName), so claude-profileXXX can be no profile's
	// launcher.
	{"profile", true, `names that start with "profile" belong to the claude-profile program`},
}

// ReservedError is the refusal of a reserved name, as a profile's or a
// config's (What).
type ReservedError struct {
	What, Name, Why string
	// Prefix: the name is reserved as one that starts with a reserved
	// word, a rule newer than the exact words (Upgrading in the README).
	Prefix bool
}

func (e *ReservedError) Error() string {
	return fmt.Sprintf("%s %q is reserved: %s", e.What, e.Name, e.Why)
}

// reservedName says whether name is reserved: the refusal, as what's name,
// or nil.
func reservedName(what, name string) *ReservedError {
	for _, r := range reservedNames {
		if name == r.word || r.prefix && strings.HasPrefix(name, r.word) {
			return &ReservedError{What: what, Name: name, Why: r.why, Prefix: r.prefix}
		}
	}
	return nil
}

// nameRule is a profile's or a config's name as an error says it.
const nameRule = "use lower-case letters, digits, dashes, dots and one @, starting with a letter or digit, with a dot or the @ never last or beside another (work, platform.example.com, me@example.com)"

// ValidProfileName reports whether name may name a profile. Discovery
// takes a directory ~/.claude-<name> as a profile under the same rule, so
// what cannot be made is not found, and what is found is not refused
// later. The rule:
//
//   - Lower-case letters, digits and dashes, starting with a letter or a
//     digit. That keeps a name from being a hidden file, "." or "..", an
//     option (-x) or a path, and from differing only in case from another.
//   - Dots too (platform.wafer.space), and an account's address
//     (me@example.com): one @ at most. A dot needs no @ (issue #90, the
//     owner: "`.` should be allowed anywhere apart from the first or last
//     character"), so a copy of a profile's directory, ~/.claude-work.bak,
//     is the profile work.bak; the README says to move such a copy away.
//   - Neither @ nor . first, last or beside another: no address has them
//     so, and a trailing dot is lost where a name is read out of a
//     sentence or copied to a filesystem that drops it.
//   - The slice's unit name must fit (maxEscapedProfileName); a dash and
//     an @ are four bytes each there (slice.Escape).
//   - "default" names ~/.claude, and the names in reservedNames are
//     nobody's.
func ValidProfileName(name string) error {
	if !profileNameRE.MatchString(name) {
		return fmt.Errorf("invalid profile name %q: %s", name, nameRule)
	}
	at := strings.Count(name, "@")
	if at > 1 {
		return fmt.Errorf("invalid profile name %q: more than one @", name)
	}
	if r := reservedName("profile name", name); r != nil {
		return r
	}
	if escaped := len(name) + 3*(strings.Count(name, "-")+at); escaped > maxEscapedProfileName {
		return fmt.Errorf("invalid profile name %q: too long (its systemd slice's name would be %d bytes too long)", name, escaped-maxEscapedProfileName)
	}
	return nil
}

func (f *File) validate(home string) error {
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
	// Maps are gone through by name, so that of two mistakes the same one
	// is reported every time.
	for _, name := range slices.Sorted(maps.Keys(f.Profiles)) {
		p := f.Profiles[name]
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
		if name == "default" && (p.Config != "" || p.SettingsFiles != nil || p.GlobalFiles != nil || p.ClaudeMD != nil) {
			return errors.New("profiles.default: ~/.claude is Claude Desktop's and is not managed")
		}
		if err := validateLists("profiles."+name, p); err != nil {
			return err
		}
		if p.Config != "" {
			if _, ok := f.ConfigNamed(p.Config); !ok {
				return fmt.Errorf("profiles.%s.config: no config named %q (configs: %s)", name, p.Config, strings.Join(f.ConfigNames(), ", "))
			}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(f.Configs)) {
		s := f.Configs[name]
		if err := validateTemplate(name, home, s); err != nil {
			return err
		}
	}
	if f.DefaultConfig != "" {
		if _, ok := f.ConfigNamed(f.DefaultConfig); !ok {
			return fmt.Errorf("default_config: no config named %q (configs: %s)", f.DefaultConfig, strings.Join(f.ConfigNames(), ", "))
		}
	}
	for _, m := range []struct {
		where string
		keys  []string
	}{
		{"profiles", slices.Collect(maps.Keys(f.Profiles))},
		{"configs", slices.Collect(maps.Keys(f.Configs))},
		{"extra_profiles", slices.Collect(maps.Keys(f.ExtraProfiles))},
	} {
		if err := twoSpellings(m.where, m.keys); err != nil {
			return err
		}
	}
	for _, name := range slices.Sorted(maps.Keys(f.ExtraProfiles)) {
		if name == "default" {
			return fmt.Errorf("extra_profiles: %q is ~/.claude and cannot be redefined", name)
		}
		if err := ValidProfileName(name); err != nil {
			return fmt.Errorf("extra_profiles: %w", err)
		}
		if err := validateExtraDir("extra_profiles."+name, home, f.ExtraProfiles[name]); err != nil {
			return err
		}
	}
	return nil
}

// validateExtraDir checks the directory of an extra_profiles entry. One that
// is not a whole path would be another directory in each place a command is
// run from, and from the home folder it could be the home folder itself,
// whose .claude.json is Claude Desktop's.
func validateExtraDir(where, home, dir string) error {
	switch {
	case dir == "": // null too: decoding makes no difference
		return fmt.Errorf("%s: no directory is given (to take the entry away, leave it out of every file)", where)
	case strings.ContainsFunc(dir, unicode.IsControl):
		return fmt.Errorf("%s: %q has a control character", where, dir)
	case !filepath.IsAbs(Expand(home, dir)):
		return fmt.Errorf("%s: %q must be absolute, or start with ~/", where, dir)
	}
	return nil
}

// notPlain is a character that cannot be in a plugin's ID.
func notPlain(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }

// ValidAddress reports whether account can be the address a login is asked
// for (a config's account, new's --account): it is given to claude as an
// argument, so it is one word that does not start with a dash, with one @
// between two parts.
func ValidAddress(account string) bool {
	local, domain, _ := strings.Cut(account, "@")
	blank := strings.ContainsFunc(account, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) })
	return local != "" && domain != "" && !strings.Contains(domain, "@") && !blank && !strings.HasPrefix(account, "-")
}

func validateTemplate(name, home string, s Template) error {
	where := "configs." + name
	// "default" is refused so that an old command line, which meant what
	// ~/.claude has, fails and does not find a new config.
	if name == "default" {
		return fmt.Errorf("configs: %q names ~/.claude and cannot be a config", name)
	}
	if name == ConfigClean {
		return fmt.Errorf("configs: %q is built in and cannot be redefined", name)
	}
	// A config has a name a profile can have: the config named after a
	// profile is the one new gives it.
	if r := reservedName("config name", name); r != nil {
		return fmt.Errorf("configs: %w", r)
	}
	if ValidProfileName(name) != nil {
		return fmt.Errorf("configs: invalid config name %q: %s", name, nameRule)
	}
	if s.Account != "" && !ValidAddress(s.Account) {
		return fmt.Errorf("%s.account: %q is not an email address", where, s.Account)
	}
	for _, id := range s.Plugins {
		if n, m, ok := strings.Cut(id, "@"); !ok || n == "" || m == "" || strings.HasPrefix(id, "-") || strings.ContainsFunc(id, notPlain) {
			return fmt.Errorf("%s.plugins: %q is not NAME@MARKETPLACE", where, id)
		}
	}
	if err := validateClaudeAI(where, s); err != nil {
		return err
	}
	if err := validateTrusted(where, home, s.TrustedFolders); err != nil {
		return err
	}
	links := slices.Sorted(maps.Keys(s.Links))
	for _, link := range links {
		target := s.Links[link]
		if link == "" || link == "." || strings.HasPrefix(link, "~") || filepath.IsAbs(link) || !filepath.IsLocal(link) || filepath.Clean(link) != link || strings.ContainsFunc(link, unicode.IsControl) {
			return fmt.Errorf("%s.links: %q is not a path inside the profile", where, link)
		}
		switch strings.Split(link, "/")[0] {
		case "settings.json", "settings.local.json", "CLAUDE.md", ".claude.json", ".credentials.json", "history.jsonl",
			"plugins", "projects", "sessions", "todos", "tasks", "file-history", "session-env", "uploads", "backups":
			return fmt.Errorf("%s.links: %q cannot be a link: Claude Code or the config keeps it", where, link)
		}
		if link == "skills/synced" || strings.HasPrefix(link, ".claude.json") {
			return fmt.Errorf("%s.links: %q cannot be a link: Claude Code or the config keeps it", where, link)
		}
		// A link inside a link would be made in what the outer one leads to.
		for _, other := range links {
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

// validateClaudeAI checks a config's claude_ai. A connector may be named
// with its "claude.ai " (finish takes it off), but only once.
func validateClaudeAI(where string, s Template) error {
	if s.ClaudeAI == nil || s.ClaudeAI.Connectors == nil {
		return nil
	}
	seen := map[string]bool{}
	for _, name := range *s.ClaudeAI.Connectors {
		bare := strings.TrimPrefix(name, ConnectorPrefix)
		if bare == "" || bare != strings.TrimSpace(bare) || strings.ContainsFunc(bare, unicode.IsControl) {
			return fmt.Errorf("%s.claude_ai.connectors: %q is not a connector's name (as Claude Code shows it, Gmail or Google Drive)", where, name)
		}
		if seen[bare] {
			return fmt.Errorf("%s.claude_ai.connectors: %q is named twice", where, bare)
		}
		seen[bare] = true
	}
	return nil
}

// validateTrusted checks a config's trusted_folders. Trust is what stands
// between a folder's own hooks, settings and MCP servers and this account,
// and it covers the folders below, so the list takes only paths that say
// plainly what they are, and none that holds the whole home folder.
func validateTrusted(where, home string, folders []string) error {
	where += ".trusted_folders"
	for _, folder := range folders {
		switch {
		case folder != "~" && !strings.HasPrefix(folder, "~/") && !filepath.IsAbs(folder):
			return fmt.Errorf("%s: %q must be absolute, or start with ~/", where, folder)
		case strings.ContainsFunc(folder, unicode.IsControl):
			return fmt.Errorf("%s: %q has a control character", where, folder)
		case slices.Contains(strings.Split(folder, "/"), ".."):
			return fmt.Errorf("%s: %q must not have .. in it", where, folder)
		case Holds(filepath.Clean(Expand(home, folder)), home):
			return fmt.Errorf("%s: %q is or holds the home folder: trusting it would trust nearly everything in it", where, folder)
		}
	}
	return nil
}

// Holds reports whether path is the folder dir or one dir is in, going by
// the two clean absolute paths alone.
func Holds(dir, path string) bool {
	path = filepath.Clean(path)
	return dir == path || dir == "/" || strings.HasPrefix(path, dir+"/")
}

// ConfigNamed is the config with that name: the one built in, or one of
// the file's.
func (f *File) ConfigNamed(name string) (Template, bool) {
	if name == ConfigClean {
		return Template{}, true
	}
	// Either spelling of an address (spelling.go).
	key, ok, _ := Lookup(slices.Collect(maps.Keys(f.Configs)), name)
	if !ok {
		return Template{}, false
	}
	return f.Configs[key], true
}

// StartingConfig is the config a new profile called name starts with when
// none is chosen: the config with the profile's name (the built-in one
// too), else the config with its account's address (account, "" for none:
// the one it is to log in as), else default_config. "" when there is none
// of them: no config can be chosen. Every place that picks a config for a
// new profile on its own asks this: new without --config, the picker's
// chooser, which starts on it, and the picker's row for an account's own
// profile with no profile yet ("+ create").
func (f *File) StartingConfig(name, account string) string {
	for _, n := range []string{name, account, f.DefaultConfig} {
		if _, ok := f.ConfigNamed(n); ok && n != "" {
			return f.ConfigKey(n) // as config.json spells it
		}
	}
	return ""
}

// ConfigNames lists the configs: clean, then the file's by name.
func (f *File) ConfigNames() []string {
	return append([]string{ConfigClean}, slices.Sorted(maps.Keys(f.Configs))...)
}

func checkLimits(where string, l Limits) error {
	for _, k := range slices.Sorted(maps.Keys(l)) {
		v := l[k]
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
		// In one form, so that everything that reads it, Claude Code too,
		// means the same directory: a .. after a link is taken out as text.
		f.ExtraProfiles[k] = filepath.Clean(Expand(home, v))
	}
	// The lists stay as written: what reads them expands them.
	for name, p := range f.Profiles {
		if p.ClaudeMD != nil {
			path := Expand(home, *p.ClaudeMD)
			p.ClaudeMD = &path
			f.Profiles[name] = p
		}
	}
	for name, s := range f.Configs {
		s.Links = maps.Clone(s.Links)
		for k, v := range s.Links {
			s.Links[k] = Expand(home, v)
		}
		s.TrustedFolders = slices.Clone(s.TrustedFolders)
		for i, folder := range s.TrustedFolders {
			s.TrustedFolders[i] = filepath.Clean(Expand(home, folder))
		}
		if s.ClaudeAI != nil && s.ClaudeAI.Connectors != nil {
			bare := make([]string, 0, len(*s.ClaudeAI.Connectors))
			for _, name := range *s.ClaudeAI.Connectors {
				bare = append(bare, strings.TrimPrefix(name, ConnectorPrefix))
			}
			c := *s.ClaudeAI
			c.Connectors = &bare
			s.ClaudeAI = &c
		}
		f.Configs[name] = s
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

// SessionLimitsFor merges the session limits: top level, then the profile's.
func (f *File) SessionLimitsFor(profileName string) Limits {
	out := Limits{}
	maps.Copy(out, f.SessionLimits)
	maps.Copy(out, f.ProfileConf(profileName).SessionLimits)
	return out
}

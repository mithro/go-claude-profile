// Package profile finds the Claude Code config directories ("profiles") and
// the account each one is logged into.
package profile

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/mithro/go-claude-profile/internal/config"
	"github.com/mithro/go-claude-profile/internal/usage"
)

// Profile is one Claude Code config directory.
type Profile struct {
	Name     string
	Dir      string
	Default  bool   // ~/.claude, launched with CLAUDE_CONFIG_DIR unset
	Account  string // the logged-in email; "" when not logged in
	Note     string // why the account could not be read, if it could not
	Expected string // the account config.json expects; "" for none
	// Desktop: the directory is Claude Desktop's under another name: it
	// resolves to ~/.claude or to somewhere inside it, or to the home
	// directory itself (whose .claude.json is Claude Desktop's). An
	// extra_profiles entry or a ~/.claude-<name> link can be any of these.
	Desktop bool
	// Twin is the directory of the same profile under its other spelling
	// (config.SameName: an address and its dashed form), when both are on
	// disk; "" otherwise. Both are listed and neither is used: nothing
	// can tell which is meant until one is removed.
	Twin string
}

// ReservedNote says why the default profile is never launched in.
const ReservedNote = "reserved for Claude Desktop"

// Reserved reports whether the profile belongs to Claude Desktop: ~/.claude,
// which Claude Desktop starts its own sessions in. claude-profile reports on
// it (its account, its sessions) and starts and changes nothing in it; the
// one exception is migrate, which may move a session out of it. Another name
// for the same directory is reserved too: what is protected is the
// directory, not the name.
func (p Profile) Reserved() bool { return p.Default || p.Desktop }

// InDesktop reports whether path, with symlinks resolved, is Claude
// Desktop's config directory (~/.claude), inside it, or the home directory
// itself: a Claude started with any of these as its config directory
// writes Claude Desktop's files.
func InDesktop(home, path string) bool {
	return realPath(path) == realPath(home) || InsideDesktop(home, path)
}

// InsideDesktop reports whether path, with symlinks resolved, is ~/.claude
// or inside it: where nothing may be written.
func InsideDesktop(home, path string) bool {
	return within(realPath(filepath.Join(home, ".claude")), realPath(path))
}

// within reports whether path is dir or inside it.
func within(dir, path string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// GlobalJSON is the .claude.json Claude Code reads for this profile. With
// CLAUDE_CONFIG_DIR unset (the default profile) that is ~/.claude.json;
// with it set, <dir>/.claude.json.
func (p Profile) GlobalJSON(home string) string {
	if p.Default {
		return filepath.Join(home, ".claude.json")
	}
	return filepath.Join(p.Dir, ".claude.json")
}

// Mismatch reports whether the profile is logged into a different account
// from the one config.json expects.
func (p Profile) Mismatch() bool {
	return p.Expected != "" && p.Account != "" && !strings.EqualFold(p.Expected, p.Account)
}

// Discover lists the profiles: ~/.claude as "default", every ~/.claude-<name>
// holding .claude.json or .credentials.json, and config.json's
// extra_profiles, minus its ignore_profiles. Default comes first, then the
// rest by name.
func Discover(home string, cfg *config.File) ([]Profile, error) {
	// ignore_profiles takes either spelling of a name (config.SameName).
	ignored := cfg.Ignores
	found := map[string]Profile{}
	if def := filepath.Join(home, ".claude"); isDir(def) && !ignored("default") {
		found["default"] = Profile{Name: "default", Dir: def, Default: true}
	}
	matches, err := filepath.Glob(filepath.Join(home, ".claude-*"))
	if err != nil {
		return nil, err
	}
	for _, dir := range matches {
		name := strings.TrimPrefix(filepath.Base(dir), ".claude-")
		if name == "default" || config.ValidProfileName(name) != nil || ignored(name) || !isDir(dir) {
			continue
		}
		if !exists(filepath.Join(dir, ".claude.json")) && !exists(filepath.Join(dir, ".credentials.json")) {
			continue
		}
		found[name] = Profile{Name: name, Dir: dir}
	}
	for name, dir := range cfg.ExtraProfiles {
		if !ignored(name) {
			found[name] = Profile{Name: name, Dir: dir}
		}
	}
	out := make([]Profile, 0, len(found))
	for _, p := range found {
		p.Desktop = !p.Default && InDesktop(home, p.Dir)
		p.Account, p.Note = ReadAccount(p.GlobalJSON(home))
		p.Expected = cfg.ProfileConf(p.Name).Account
		// The same name under its other spelling, in another directory:
		// "If both directories exist, that is an error" (the owner).
		for _, q := range found {
			if q.Name != p.Name && config.SameName(q.Name, p.Name) && realPath(q.Dir) != realPath(p.Dir) {
				p.Twin = q.Dir
			}
		}
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Default != out[j].Default {
			return out[i].Default
		}
		return out[i].Name < out[j].Name
	})
	return out, nil
}

// Former is a directory ~/.claude-<name> that holds .claude.json or
// .credentials.json under a name reserved by a prefix (profile…): a
// profile before that rule, and not one under that name now.
type Former struct {
	Dir    string
	Reason *config.ReservedError
}

// Formers lists the Formers in home, by name. One that a profile of ps has
// as its directory (extra_profiles names it under another name) is a
// profile, and one that ignore_profiles names is meant to be passed over:
// neither is listed.
func Formers(home string, cfg *config.File, ps []Profile) ([]Former, error) {
	matches, err := filepath.Glob(filepath.Join(home, ".claude-*"))
	if err != nil {
		return nil, err
	}
	var out []Former
	for _, dir := range matches {
		name := strings.TrimPrefix(filepath.Base(dir), ".claude-")
		var r *config.ReservedError
		if !errors.As(config.ValidProfileName(name), &r) || !r.Prefix || cfg.Ignores(name) || !isDir(dir) {
			continue
		}
		if !exists(filepath.Join(dir, ".claude.json")) && !exists(filepath.Join(dir, ".credentials.json")) {
			continue
		}
		if slices.ContainsFunc(ps, func(p Profile) bool { return realPath(p.Dir) == realPath(dir) }) {
			continue
		}
		out = append(out, Former{Dir: dir, Reason: r})
	}
	return out, nil
}

// ReadAccount returns oauthAccount.emailAddress from a .claude.json. A
// missing file or field means not logged in; note explains anything else.
func ReadAccount(path string) (account, note string) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return "", ""
	}
	if err != nil {
		return "", err.Error()
	}
	var g struct {
		OauthAccount *struct {
			EmailAddress string `json:"emailAddress"`
		} `json:"oauthAccount"`
	}
	if err := json.Unmarshal(data, &g); err != nil {
		return "", fmt.Sprintf("%s: %v", path, err)
	}
	if g.OauthAccount == nil {
		return "", ""
	}
	return g.OauthAccount.EmailAddress, ""
}

// ReadAccountIDs returns oauthAccount's accountUuid, organizationUuid and
// organizationType (claude_pro, claude_max, claude_team, claude_enterprise)
// from a .claude.json; "" for what it does not name, or when it cannot be read
// (ReadAccount says why).
func ReadAccountIDs(path string) (account, organization, kind string) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", "", ""
	}
	var g struct {
		OauthAccount struct {
			AccountUUID      string `json:"accountUuid"`
			OrganizationUUID string `json:"organizationUuid"`
			OrganizationType string `json:"organizationType"`
		} `json:"oauthAccount"`
	}
	if json.Unmarshal(data, &g) != nil {
		return "", "", ""
	}
	return g.OauthAccount.AccountUUID, g.OauthAccount.OrganizationUUID, g.OauthAccount.OrganizationType
}

// LoginLapsed reports whether the login in dir has been emptied out: a
// .credentials.json whose claudeAiOauth entry holds no access token, no
// refresh token, or a zero expiry. Claude Code leaves oauthAccount in
// .claude.json when that happens, so the account name alone is not proof of a
// working login. A missing or unreadable file is not a lapsed login: this only
// speaks when the file says so.
func LoginLapsed(dir string) bool {
	data, err := os.ReadFile(filepath.Join(dir, ".credentials.json"))
	if err != nil {
		return false
	}
	var g struct {
		Oauth *struct {
			AccessToken  string `json:"accessToken"`
			RefreshToken string `json:"refreshToken"`
			ExpiresAt    int64  `json:"expiresAt"`
		} `json:"claudeAiOauth"`
	}
	if err := json.Unmarshal(data, &g); err != nil || g.Oauth == nil {
		return false
	}
	return g.Oauth.AccessToken == "" || g.Oauth.RefreshToken == "" || g.Oauth.ExpiresAt == 0
}

// Find returns the profile with the given name, in either spelling of an
// address (config.SameName): the one with that name, else the one whose
// name is its other spelling. A dashed name that is the other spelling of
// two profiles' names finds neither (Matches lists them).
func Find(ps []Profile, name string) (Profile, bool) {
	for _, p := range ps {
		if p.Name == name {
			return p, true
		}
	}
	if m := Matches(ps, name); len(m) == 1 {
		return m[0], true
	}
	return Profile{}, false
}

// Matches is the profiles whose name is name's other spelling.
func Matches(ps []Profile, name string) []Profile {
	var out []Profile
	for _, p := range ps {
		if p.Name != name && config.SameName(p.Name, name) {
			out = append(out, p)
		}
	}
	return out
}

// ByDir returns the profile whose directory is dir, after resolving symlinks.
func ByDir(ps []Profile, dir string) (Profile, bool) {
	want := realPath(dir)
	for _, p := range ps {
		if realPath(p.Dir) == want {
			return p, true
		}
	}
	return Profile{}, false
}

// Create makes the directory for a new profile, ~/.claude-<name>, mode 0700.
func Create(home, name string) (string, error) {
	if err := config.ValidProfileName(name); err != nil {
		return "", usage.Errorf("%v", err)
	}
	if name == "default" {
		return "", usage.Errorf("profile name %q is reserved", name)
	}
	dir := filepath.Join(home, ".claude-"+name)
	if other := otherSpellingDir(home, name); other != "" {
		return "", usage.Errorf("%s already exists, the same profile under its other spelling: profile %s is there", other, strings.TrimPrefix(filepath.Base(other), ".claude-"))
	}
	if err := os.Mkdir(dir, 0o700); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return "", usage.Errorf("%s already exists", dir)
		}
		return "", err
	}
	return dir, nil
}

// otherSpellingDir is ~/.claude-<the other spelling of name> when it is
// there (as a directory or anything else); "" when not. Only an address
// has a dashed spelling that can be worked out from the name; a dashed
// name is the other spelling of any address whose directory is there.
func otherSpellingDir(home, name string) string {
	if d := config.Dashed(name); d != "" {
		if _, err := os.Lstat(filepath.Join(home, ".claude-"+d)); err == nil {
			return filepath.Join(home, ".claude-"+d)
		}
		return ""
	}
	matches, _ := filepath.Glob(filepath.Join(home, ".claude-*@*"))
	for _, m := range matches {
		if config.Dashed(strings.TrimPrefix(filepath.Base(m), ".claude-")) == name {
			return m
		}
	}
	return ""
}

// OtherSpellingDir is otherSpellingDir, for the commands that make a
// profile: they refuse a name whose other spelling is on disk.
func OtherSpellingDir(home, name string) string { return otherSpellingDir(home, name) }

// realPath is p with symlinks resolved as far as it exists: the part that
// does not exist yet is kept as it is written. A relative path starts at the
// working directory, so that it is compared as the place it is.
func realPath(p string) string {
	if abs, err := filepath.Abs(p); err == nil {
		p = abs
	}
	p = filepath.Clean(p)
	rest := ""
	for at := p; ; {
		if r, err := filepath.EvalSymlinks(at); err == nil {
			return filepath.Join(r, rest)
		}
		parent := filepath.Dir(at)
		if parent == at {
			return p
		}
		rest, at = filepath.Join(filepath.Base(at), rest), parent
	}
}

func isDir(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.IsDir()
}

func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// DesktopHeading is the heading of Claude Desktop's section, in the picker
// and in the monitor: the profile reserved for it is always ~/.claude.
const DesktopHeading = "Claude Desktop (~/.claude)"

// IsOwn reports whether p is its account's own profile (issue #68), the
// one rule the picker and the monitor share: named as the account it is
// logged in to, in either spelling of the address (config.SameName); not
// Claude Desktop's; not on disk under both spellings (Twin); and the
// account a name a profile may have, not "default", and not one ignored
// says is ignored (ignore_profiles: config.File.Ignores; nil ignores none).
func (p Profile) IsOwn(ignored func(string) bool) bool {
	a := p.Account
	if a == "" || p.Reserved() || p.Twin != "" || a == "default" || config.ValidProfileName(a) != nil {
		return false
	}
	if ignored != nil && ignored(a) {
		return false
	}
	return config.SameName(p.Name, a)
}

// Package configs works out what a profile made from a config should hold
// (Resolve), how a profile's directory differs from that (Diff), and makes
// the files and links right (ApplyFiles). It runs no program: adding
// marketplaces, plugins and MCP servers is Claude Code's own job, and the
// caller's to ask for.
package configs

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"math/big"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/mithro/go-claude-profile/internal/config"
)

// LinkDirs are the directories of a profile whose entries are links to the
// base's entries.
var LinkDirs = []string{"skills", "agents", "commands", "output-styles"}

// syncedSkills is the one entry of skills/ that Claude Code keeps itself,
// per account.
const syncedSkills = "skills/synced"

// The keys of settings.json that are compared and merged entry by entry.
const (
	keyPlugins      = "enabledPlugins"
	keyMarketplaces = "extraKnownMarketplaces"
)

// Dir is a profile's directory and the .claude.json Claude Code reads for
// it (for the default profile that file is in the home directory).
type Dir struct {
	Path       string
	GlobalJSON string
}

// Lookup finds a profile's directory by its name.
type Lookup func(profile string) (Dir, bool)

// Plugin is a plugin the config switches on.
type Plugin struct {
	ID          string // name@marketplace
	Marketplace string
	// Source is what `claude plugin marketplace add` takes for the
	// plugin's marketplace; "" when no source is known, and the plugin
	// can then not be installed from here (a plugin synced from the
	// account, for one).
	Source string
	// Why says why apply cannot install a plugin with no Source, and what
	// mends it; "" for one synced from the account, which Claude Code
	// syncs itself, and for one from the plugin directory.
	Why string
	// Directory is set for a plugin from Claude Code's plugin directory
	// (PluginDirectoryMarketplace) with no source listed: it needs none,
	// since Claude Code resolves that marketplace itself.
	Directory bool
}

// PluginDirectoryMarketplace is the marketplace of Claude Code's plugin
// directory: `claude plugin install NAME@anthropic-plugin-directory` works
// with no marketplace added (checked with Claude Code 2.1.346 on 15
// December 2026, in an empty config directory).
const PluginDirectoryMarketplace = "anthropic-plugin-directory"

// Expected is what a profile made from a config holds.
type Expected struct {
	Config string
	// Settings is settings.json, decoded with json.Number for numbers.
	Settings map[string]any
	// ClaudeMD is CLAUDE.md's content; HasClaudeMD is false when the
	// profile has none.
	ClaudeMD    []byte
	HasClaudeMD bool
	// Links maps a path inside the profile to the absolute path it links
	// to.
	Links map[string]string
	// MCP is the MCP servers for every project, by name, each as decoded
	// JSON.
	MCP map[string]any
	// Plugins are the plugins switched on, by ID.
	Plugins []Plugin
	// Notes say what was left out, and why.
	Notes []string
	// Base is the directory the config is made from; "" for a clean one.
	Base string
	// LimitsConnectors is set when the config names the claude.ai
	// connectors its profiles get: ConnectorsAllowed, by name without
	// "claude.ai ", sorted. Every other one is denied in settings.json,
	// once ForProfile has worked out which the profile's account has.
	LimitsConnectors  bool
	ConnectorsAllowed []string
	// AccountConnectors are the connectors ForProfile found the profile's
	// account has (reported by Claude Code, or connected to before);
	// ReportedConnectors is set when Claude Code reported them.
	AccountConnectors  []string
	ReportedConnectors bool
	// Exact is set when the config is all its profiles have at user
	// scope: an MCP server or a plugin it does not give is a mismatch
	// (ExtraPlugins), which apply removes.
	Exact bool
	// FirstRunDone is set when the default profile has been through Claude
	// Code's first-run screens (the theme, the security note): the profile
	// is then marked as having been too, and does not show them again.
	FirstRunDone bool
	// Trusted are the folders the profile trusts without Claude Code
	// asking, as Claude Code records them (links followed), sorted, there
	// or not.
	Trusted []string
}

// Resolve works out what the config named name gives a profile now: bases
// are read as they are at this moment. home is the home directory; lookup
// finds the profiles a config may be made from.
func Resolve(cfg *config.File, home string, lookup Lookup, name string) (*Expected, error) {
	s, ok := cfg.ConfigNamed(name)
	if !ok {
		return nil, fmt.Errorf("no config named %q (configs: %s)", name, strings.Join(cfg.ConfigNames(), ", "))
	}
	e := &Expected{Config: name, Settings: map[string]any{}, Links: map[string]string{}, MCP: map[string]any{}}
	def := Dir{Path: filepath.Join(home, ".claude"), GlobalJSON: filepath.Join(home, ".claude.json")}
	// Where the marketplaces' sources are looked up: the base, or for a
	// clean config the default profile.
	known := def.Path
	e.firstRun(def.GlobalJSON)
	if err := e.trusted(s.TrustedFolders, home); err != nil {
		return nil, err
	}
	switch {
	case s.From == config.ConfigClean:
		settings, err := readObject(filepath.Join(def.Path, "settings.json"))
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
		if line, ok := settings["statusLine"]; ok {
			e.Settings["statusLine"] = line
		}
	default:
		base := def
		switch {
		case s.FromDir():
			base = Dir{Path: s.From, GlobalJSON: filepath.Join(s.From, ".claude.json")}
		case s.From != "default":
			if base, ok = lookup(s.From); !ok {
				return nil, fmt.Errorf("config %s is made from profile %q, which does not exist", name, s.From)
			}
		}
		fi, err := os.Stat(base.Path)
		switch {
		case errors.Is(err, fs.ErrNotExist) && s.From == "default":
			// A machine with no ~/.claude: the first profile can still
			// be made, from nothing.
			e.Notes = append(e.Notes, base.Path+" does not exist: the config is empty")
			return e, e.finish(s, known)
		case err != nil:
			return nil, fmt.Errorf("config %s: %w", name, err)
		case !fi.IsDir():
			return nil, fmt.Errorf("config %s: %s is not a directory", name, base.Path)
		}
		known, e.Base = base.Path, base.Path
		if err := e.fromBase(base); err != nil {
			return nil, fmt.Errorf("config %s: %w", name, err)
		}
	}
	return e, e.finish(s, known)
}

// fromBase takes what a base gives: its settings, its CLAUDE.md, the
// entries of its link directories and its MCP servers.
func (e *Expected) fromBase(base Dir) error {
	settings, err := readObject(filepath.Join(base.Path, "settings.json"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if settings != nil {
		e.Settings = settings
	}
	switch data, err := os.ReadFile(filepath.Join(base.Path, "CLAUDE.md")); {
	case err == nil:
		e.ClaudeMD, e.HasClaudeMD = data, true
	case !errors.Is(err, fs.ErrNotExist):
		return err
	}
	for _, dir := range LinkDirs {
		entries, err := os.ReadDir(filepath.Join(base.Path, dir))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		for _, entry := range entries {
			link := dir + "/" + entry.Name()
			if link == syncedSkills {
				continue
			}
			target := filepath.Join(base.Path, dir, entry.Name())
			// A link in the base is followed, so that the profile's link
			// does not depend on the base's staying as it is. One that
			// leads nowhere is the base's own stale link: it is left
			// out, and does not stop every profile being made.
			real, err := filepath.EvalSymlinks(target)
			if err != nil {
				e.Notes = append(e.Notes, fmt.Sprintf("%s leads nowhere in the base: it is left out", target))
				continue
			}
			e.Links[link] = real
		}
	}
	global, err := readObject(base.GlobalJSON)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if servers, ok := global["mcpServers"].(map[string]any); ok {
		e.MCP = servers
	}
	return nil
}

// finish lays the config's own changes over what the base gave, and works
// out the plugins and their marketplaces. known is the directory whose
// plugins/known_marketplaces.json gives the sources of marketplaces the
// settings do not list.
func (e *Expected) finish(s config.Template, known string) error {
	for _, key := range slices.Sorted(maps.Keys(s.Settings)) {
		var val any
		dec := json.NewDecoder(bytes.NewReader(s.Settings[key]))
		dec.UseNumber()
		if err := dec.Decode(&val); err != nil {
			return fmt.Errorf("config %s: settings.%s: %w", e.Config, key, err)
		}
		switch {
		case val == nil:
			delete(e.Settings, key)
		case key == keyPlugins || key == keyMarketplaces:
			over, _ := val.(map[string]any)
			merged, _ := e.Settings[key].(map[string]any)
			merged = maps.Clone(merged)
			if merged == nil {
				merged = map[string]any{}
			}
			for k, v := range over {
				if v == nil {
					delete(merged, k)
				} else {
					merged[k] = v
				}
			}
			e.Settings[key] = merged
		default:
			e.Settings[key] = val
		}
	}
	if len(s.Plugins) > 0 {
		enabled, _ := e.Settings[keyPlugins].(map[string]any)
		enabled = maps.Clone(enabled)
		if enabled == nil {
			enabled = map[string]any{}
		}
		for _, id := range s.Plugins {
			enabled[id] = true
		}
		e.Settings[keyPlugins] = enabled
	}
	if s.ClaudeMD != "" {
		data, err := os.ReadFile(s.ClaudeMD)
		if err != nil {
			return fmt.Errorf("config %s: claude_md: %w", e.Config, err)
		}
		e.ClaudeMD, e.HasClaudeMD = data, true
	}
	e.claudeAI(s.ClaudeAI)
	e.Exact = s.Exact
	for link, target := range s.Links {
		e.Links[link] = target
	}
	links := slices.Sorted(maps.Keys(e.Links))
	for _, link := range links {
		if _, err := os.Stat(e.Links[link]); err != nil {
			return fmt.Errorf("config %s: the link %s would lead nowhere: %w", e.Config, link, err)
		}
		// A link inside a link would be made in what the outer one leads
		// to: in the base, for a link to one of the base's directories.
		for _, other := range links {
			if strings.HasPrefix(link, other+"/") {
				return fmt.Errorf("config %s: the link %s is inside the link %s (the base gives one, the config's links the other)", e.Config, link, other)
			}
		}
	}
	return e.plugins(known)
}

// plugins lists the plugins the settings switch on, each with the source
// of its marketplace. A marketplace the settings do not list themselves is
// added to them from the base's own list of known marketplaces: that is
// what `claude plugin marketplace add` writes, and a profile made from the
// config must not differ from it for that.
func (e *Expected) plugins(known string) error {
	enabled, _ := e.Settings[keyPlugins].(map[string]any)
	if len(enabled) == 0 {
		return nil
	}
	listed, _ := e.Settings[keyMarketplaces].(map[string]any)
	base, err := readObject(filepath.Join(known, "plugins", "known_marketplaces.json"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	added := maps.Clone(listed)
	// Where a marketplace's source is listed: a built-in config has no
	// settings of its own, only its base's.
	where := "the config's settings"
	if e.Config == config.ConfigDefault || e.Config == config.ConfigClean {
		where = filepath.Join(known, "settings.json")
	}
	for _, id := range slices.Sorted(maps.Keys(enabled)) {
		if on, _ := enabled[id].(bool); !on {
			continue
		}
		_, market, ok := strings.Cut(id, "@")
		if !ok || market == "" {
			e.Notes = append(e.Notes, fmt.Sprintf("plugin %s names no marketplace: it is not installed", id))
			continue
		}
		p := Plugin{ID: id, Marketplace: market}
		var source any
		if entry, ok := listed[market].(map[string]any); ok {
			source = entry["source"]
		} else if entry, ok := base[market].(map[string]any); ok && entry["source"] != nil {
			source = entry["source"]
			if added == nil {
				added = map[string]any{}
			}
			added[market] = map[string]any{"source": source}
		}
		switch p.Source = sourceArg(source); {
		case p.Source != "":
		case market == PluginDirectoryMarketplace && source == nil:
			p.Directory = true
		case market == SyncedMarketplace:
			e.Notes = append(e.Notes, fmt.Sprintf("plugin %s: no source is known for the marketplace %s, so it cannot be installed from here", id, market))
		default:
			_, isListed := listed[market]
			p.Why = whyNoSource(market, source, isListed, where)
		}
		e.Plugins = append(e.Plugins, p)
	}
	if len(added) > 0 {
		e.Settings[keyMarketplaces] = added
	}
	return nil
}

// whyNoSource says why apply cannot add the marketplace market, whose
// source sourceArg gives "" for, and what mends it. listed is set when
// the settings' extraKnownMarketplaces has an entry for it; where is
// where an entry goes.
func whyNoSource(market string, source any, listed bool, where string) string {
	s, isObject := source.(map[string]any)
	kind, _ := s["source"].(string)
	byHand := fmt.Sprintf("; add %s to the profile with claude plugin marketplace add, then install the plugin", market)
	switch {
	case isObject && (s["ref"] != nil || s["path"] != nil && kind != "directory" && kind != "file"):
		return fmt.Sprintf("apply cannot add its marketplace %s, whose source names a branch, a tag or a subdirectory", market) + byHand
	case isObject && kind != "" && !slices.Contains([]string{"github", "git", "url", "directory", "file"}, kind):
		return fmt.Sprintf("apply cannot add its marketplace %s, whose source is of the kind %q", market, kind) + byHand
	case listed:
		return fmt.Sprintf("its marketplace %s is under extraKnownMarketplaces with no source apply can use; give it one (a GitHub repository, a git URL, a URL or a path) in %s", market, where)
	}
	return fmt.Sprintf("no source is known for its marketplace %s, so apply cannot install it; list %s under extraKnownMarketplaces in %s", market, market, where)
}

// sourceArg is a marketplace's source as `claude plugin marketplace add`
// takes it: OWNER/REPO, a URL, or a path. "" for a source of a kind that
// cannot be given that way.
func sourceArg(source any) string {
	s, _ := source.(map[string]any)
	str := func(key string) string { v, _ := s[key].(string); return v }
	// A branch, tag or subdirectory cannot be said in that one argument:
	// adding the marketplace without it would add another one.
	if s["ref"] != nil || (s["path"] != nil && str("source") != "directory" && str("source") != "file") {
		return ""
	}
	switch str("source") {
	case "github":
		return str("repo")
	case "git", "url":
		return str("url")
	case "directory", "file":
		return str("path")
	}
	return ""
}

// readObject reads a JSON object, with numbers kept as they are written.
func readObject(path string) (map[string]any, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var v map[string]any
	if err := dec.Decode(&v); err != nil {
		return nil, fmt.Errorf("%s: %w: %v", path, errNotObject, err)
	}
	return v, nil
}

// errNotObject is what readObject gives for a file that holds something
// other than one JSON object.
var errNotObject = errors.New("not a JSON object")

// Equal compares two decoded JSON values. Numbers are compared by value:
// Claude Code rewrites 1.0 as 1, and that is no difference.
func Equal(a, b any) bool {
	switch a := a.(type) {
	case map[string]any:
		b, ok := b.(map[string]any)
		if !ok || len(a) != len(b) {
			return false
		}
		for k, v := range a {
			if w, ok := b[k]; !ok || !Equal(v, w) {
				return false
			}
		}
		return true
	case []any:
		b, ok := b.([]any)
		if !ok || len(a) != len(b) {
			return false
		}
		for i := range a {
			if !Equal(a[i], b[i]) {
				return false
			}
		}
		return true
	case json.Number:
		b, ok := b.(json.Number)
		if !ok {
			return false
		}
		if a == b {
			return true
		}
		// Only numbers of an ordinary size are worked out: a very long
		// one is slow to read, and a very large or small one is no
		// longer told from another. Those are the same only as written.
		if len(a) > 64 || len(b) > 64 {
			return false
		}
		x, ok1 := new(big.Float).SetPrec(512).SetString(a.String())
		y, ok2 := new(big.Float).SetPrec(512).SetString(b.String())
		if !ok1 || !ok2 || x.IsInf() || y.IsInf() {
			return false
		}
		if x.Sign() == 0 || y.Sign() == 0 {
			// Zero, or too small to hold: equal only if both are written
			// as zero.
			return isZero(a.String()) && isZero(b.String())
		}
		return x.Cmp(y) == 0
	}
	return reflect.DeepEqual(a, b)
}

// isZero reports whether a JSON number is written as zero: no digit of
// its mantissa is other than 0.
func isZero(n string) bool {
	mantissa, _, _ := strings.Cut(strings.ToLower(n), "e")
	return !strings.ContainsAny(mantissa, "123456789")
}

// sameSettings reports whether two settings.json objects hold the same,
// as Diff compares them: entry by entry for the plugins and marketplaces,
// where an empty object is the same as none.
func sameSettings(have, want map[string]any) bool {
	strip := func(m map[string]any) map[string]any {
		m = maps.Clone(orEmpty(m))
		for _, key := range []string{keyPlugins, keyMarketplaces} {
			if entries, ok := m[key].(map[string]any); ok && len(entries) == 0 {
				delete(m, key)
			}
		}
		return m
	}
	return Equal(strip(have), strip(want))
}

// secretKeys are the keys of settings.json whose values are not shown in a
// diff: they can hold tokens.
var secretKeys = []string{"env"}

// shown is settings as they are put in a diff: without the values that
// can hold tokens.
func shown(settings map[string]any) map[string]any {
	out := maps.Clone(settings)
	for _, key := range secretKeys {
		switch vars := out[key].(type) {
		case nil:
		case map[string]any:
			hidden := map[string]any{}
			for name := range vars {
				hidden[name] = "(not shown)"
			}
			out[key] = hidden
		default:
			out[key] = "(not shown)"
		}
	}
	return out
}

// plainParents reports whether every directory between the profile's and
// link is a real directory, or is not there yet. Through one that is a
// link, a link made "in the profile" would be made somewhere else: in the
// base, if the profile shares a directory with it.
func plainParents(dir, link string) (through string, ok bool) {
	at := dir
	parts := strings.Split(filepath.Dir(link), "/")
	for _, part := range parts {
		if part == "." {
			break
		}
		at = filepath.Join(at, part)
		fi, err := os.Lstat(at)
		if err != nil {
			return "", true // not there yet: made as a real directory
		}
		if !fi.IsDir() {
			rel, _ := filepath.Rel(dir, at)
			return rel, false
		}
	}
	return "", true
}

// SettingsJSON is the expected settings.json as it is written: indented,
// keys sorted.
func (e *Expected) SettingsJSON() []byte { return pretty(e.Settings) }

// pretty is v as indented JSON with a final newline; "" for a nil v.
func pretty(v any) []byte {
	if v == nil {
		return nil
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
	return b.Bytes()
}

// Kinds of difference.
const (
	KindSettings = "settings" // a key of settings.json (Key), or one entry of it (Key and Entry)
	KindClaudeMD = "CLAUDE.md"
	KindLink     = "link"
	KindPlugin   = "plugin" // switched on, and not installed
	// KindPluginUnreachable is a plugin switched on and not installed
	// that apply cannot install (Plugin.Why): a mismatch all the same.
	KindPluginUnreachable = "plugin-unreachable"
	KindMCP               = "mcp"
	// KindExtraMCP is an MCP server the profile has and the config does
	// not: reported, and a mismatch only when the config is exact.
	KindExtraMCP = "extra-mcp"
	// KindExtraPlugin is a plugin installed at user scope that the config
	// does not give (ExtraPlugins): reported only when the config is
	// exact, and then a mismatch, unless it is from the plugin directory.
	KindExtraPlugin = "extra-plugin"
	// KindConnector is a claude.ai connector of the profile's account
	// that the config does not allow and settings.json does not deny.
	KindConnector = "connector"
	// KindUnknownConnector is a connector the config allows that Claude
	// Code does not report for the account: reported, and not a mismatch.
	KindUnknownConnector = "unknown-connector"
	// KindFirstRun is a .claude.json that does not say the first-run
	// screens have been seen, where the default profile's does.
	KindFirstRun = "first-run"
	// KindTrust is a folder the config has trusted and .claude.json does
	// not.
	KindTrust = "trust"
)

// Difference is one way a profile differs from its config.
type Difference struct {
	Kind string
	// Key is the settings key, the link's path, the plugin's ID, the
	// folder or the MCP server's name; Entry is the entry of a settings key compared
	// entry by entry.
	Key, Entry string
	// What says what is wrong, in a few words.
	What string
	// Have and Want are the two texts to show a diff of; both empty when
	// there is nothing to show.
	Have, Want []byte
	// Exact is set on an extra MCP server or plugin that the config, being
	// exact, has apply remove: it is then a mismatch.
	Exact bool
}

// Mismatch reports whether the difference means the profile does not match
// its config. Something extra is one only when the config is exact.
func (d Difference) Mismatch() bool {
	switch d.Kind {
	case KindExtraMCP, KindExtraPlugin:
		return d.Exact
	case KindUnknownConnector:
		return false
	}
	return true
}

// Name is what the difference is about, for a line of output.
func (d Difference) Name() string {
	switch d.Kind {
	case KindSettings:
		if d.Entry != "" {
			return "settings.json " + d.Key + "." + d.Entry
		}
		return "settings.json " + d.Key
	case KindClaudeMD:
		return "CLAUDE.md"
	case KindLink:
		return d.Key
	case KindPlugin, KindPluginUnreachable, KindExtraPlugin:
		return "plugin " + d.Key
	case KindConnector, KindUnknownConnector:
		return "claude.ai connector " + d.Key
	case KindFirstRun:
		return ".claude.json " + d.Key
	case KindTrust:
		return "trusted folder " + d.Key
	}
	return "MCP server " + d.Key
}

// Diff compares the profile in dir with what its config expects.
func Diff(e *Expected, dir Dir) ([]Difference, error) {
	var out []Difference
	settingsPath := filepath.Join(dir.Path, "settings.json")
	have, err := readObject(settingsPath)
	switch {
	case errors.Is(err, errNotObject):
		// Not something to compare key by key: apply replaces it.
		// Its text is not shown: there is no telling what is in it.
		return append(out, Difference{Kind: KindSettings, Key: "(the file)", What: err.Error()}), nil
	case err != nil && !errors.Is(err, fs.ErrNotExist):
		return nil, err
	}
	if fi, err := os.Lstat(settingsPath); err == nil && fi.Mode()&fs.ModeSymlink != 0 {
		target, _ := os.Readlink(settingsPath)
		out = append(out, Difference{Kind: KindSettings, Key: "(the file)", What: "a link to " + target + ", not a copy"})
	}
	keys := map[string]bool{}
	for k := range have {
		keys[k] = true
	}
	for k := range e.Settings {
		keys[k] = true
	}
	for _, key := range slices.Sorted(maps.Keys(keys)) {
		h, hok := have[key]
		w, wok := e.Settings[key]
		hm, hIsMap := h.(map[string]any)
		wm, wIsMap := w.(map[string]any)
		if (key == keyPlugins || key == keyMarketplaces) && (hIsMap || !hok) && (wIsMap || !wok) {
			entries := map[string]bool{}
			for k := range hm {
				entries[k] = true
			}
			for k := range wm {
				entries[k] = true
			}
			for _, entry := range slices.Sorted(maps.Keys(entries)) {
				hv, hok := hm[entry]
				wv, wok := wm[entry]
				if d, differs := valueDiff(hv, hok, wv, wok); differs {
					d.Kind, d.Key, d.Entry = KindSettings, key, entry
					out = append(out, d)
				}
			}
			continue
		}
		if d, differs := valueDiff(h, hok, w, wok); differs {
			d.Kind, d.Key = KindSettings, key
			if slices.Contains(secretKeys, key) {
				// Not shown: its values can be tokens.
				d.Have, d.Want = nil, nil
			}
			out = append(out, d)
		}
	}
	out = append(out, connectorDiffs(e, have)...)

	path := filepath.Join(dir.Path, "CLAUDE.md")
	fi, lerr := os.Lstat(path)
	data, rerr := os.ReadFile(path)
	switch {
	case lerr != nil && !errors.Is(lerr, fs.ErrNotExist):
		return nil, lerr
	case lerr != nil && e.HasClaudeMD:
		out = append(out, Difference{Kind: KindClaudeMD, What: "missing", Want: e.ClaudeMD})
	case lerr != nil:
	case !e.HasClaudeMD:
		out = append(out, Difference{Kind: KindClaudeMD, What: "the config gives none", Have: data})
	case fi.Mode()&fs.ModeSymlink != 0:
		target, _ := os.Readlink(path)
		out = append(out, Difference{Kind: KindClaudeMD, What: "a link to " + target + ", not a copy", Have: data, Want: e.ClaudeMD})
	case !fi.Mode().IsRegular():
		out = append(out, Difference{Kind: KindClaudeMD, What: "not a file"})
	case rerr != nil:
		return nil, rerr
	case !bytes.Equal(data, e.ClaudeMD):
		out = append(out, Difference{Kind: KindClaudeMD, What: "differs", Have: data, Want: e.ClaudeMD})
	}

	for _, link := range slices.Sorted(maps.Keys(e.Links)) {
		want := e.Links[link]
		path := filepath.Join(dir.Path, link)
		if through, ok := plainParents(dir.Path, link); !ok {
			out = append(out, Difference{Kind: KindLink, Key: link, What: through + " is not a directory of the profile's own, so no link can be put in it"})
			continue
		}
		fi, err := os.Lstat(path)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			out = append(out, Difference{Kind: KindLink, Key: link, What: "missing (a link to " + want + ")"})
		case err != nil:
			return nil, err
		case fi.Mode()&fs.ModeSymlink == 0:
			out = append(out, Difference{Kind: KindLink, Key: link, What: "not a link (it should lead to " + want + ")"})
		default:
			if got, _ := os.Readlink(path); got != want {
				out = append(out, Difference{Kind: KindLink, Key: link, What: "leads to " + got + ", not " + want})
			} else if _, err := os.Stat(path); err != nil {
				out = append(out, Difference{Kind: KindLink, Key: link, What: "leads nowhere: " + want + " is gone"})
			}
		}
	}
	stale, err := staleLinks(e, dir.Path)
	if err != nil {
		return nil, err
	}
	for _, link := range stale {
		target, _ := os.Readlink(filepath.Join(dir.Path, link))
		out = append(out, Difference{Kind: KindLink, Key: link, What: "a link the config does not give (to " + target + ")"})
	}

	installed, err := Installed(dir.Path)
	if err != nil {
		return nil, err
	}
	// A marketplace the profile already knows needs no source: apply
	// installs from it.
	knows, err := Marketplaces(dir.Path)
	if err != nil {
		return nil, err
	}
	for _, p := range e.Plugins {
		switch {
		case installed[p.ID]:
		case p.Source != "" || p.Directory || p.Why != "" && knows[p.Marketplace]:
			out = append(out, Difference{Kind: KindPlugin, Key: p.ID, What: "switched on, and not installed"})
		case p.Why != "":
			out = append(out, Difference{Kind: KindPluginUnreachable, Key: p.ID, What: "switched on, and not installed: " + p.Why})
		}
	}
	if e.Exact {
		extra, err := ExtraPlugins(e, dir.Path)
		if err != nil {
			return nil, err
		}
		for _, p := range extra {
			if p.Directory {
				out = append(out, Difference{Kind: KindExtraPlugin, Key: p.ID, What: "installed from the plugin directory, and not in the config; apply leaves it alone (/plugin in a session removes it)"})
				continue
			}
			out = append(out, Difference{Kind: KindExtraPlugin, Key: p.ID, What: "installed, and not in the config", Exact: true})
		}
	}

	global, err := readObject(dir.GlobalJSON)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	out = append(out, globalDiffs(e, global)...)
	servers, _ := global["mcpServers"].(map[string]any)
	names := map[string]bool{}
	for k := range servers {
		names[k] = true
	}
	for k := range e.MCP {
		names[k] = true
	}
	for _, name := range slices.Sorted(maps.Keys(names)) {
		h, hok := servers[name]
		w, wok := e.MCP[name]
		switch {
		case !wok:
			out = append(out, Difference{Kind: KindExtraMCP, Key: name, What: "not in the config", Exact: e.Exact})
		case !hok:
			out = append(out, Difference{Kind: KindMCP, Key: name, What: "missing"})
		case !Equal(h, w):
			// The definitions are not shown: one may hold a token.
			out = append(out, Difference{Kind: KindMCP, Key: name, What: "differs from the config's"})
		}
	}
	return out, nil
}

// valueDiff compares one value of settings.json with the expected one.
func valueDiff(h any, hok bool, w any, wok bool) (Difference, bool) {
	switch {
	case hok && wok && Equal(h, w):
		return Difference{}, false
	case !hok && !wok:
		return Difference{}, false
	case !hok:
		return Difference{What: "missing", Want: pretty(w)}, true
	case !wok:
		return Difference{What: "not in the config", Have: pretty(h)}, true
	}
	return Difference{What: "differs", Have: pretty(h), Want: pretty(w)}, true
}

// staleLinks are the symlinks in the profile's link directories that the
// config does not give. Regular files and directories there are the
// profile's own, and are not listed.
func staleLinks(e *Expected, dir string) ([]string, error) {
	var out []string
	for _, sub := range LinkDirs {
		// A directory that is itself a link is somewhere else (the base's,
		// if the profile shares it): what is in it is not the profile's.
		if fi, err := os.Lstat(filepath.Join(dir, sub)); err != nil || !fi.IsDir() {
			continue
		}
		entries, err := os.ReadDir(filepath.Join(dir, sub))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		for _, entry := range entries {
			link := sub + "/" + entry.Name()
			if _, want := e.Links[link]; want || link == syncedSkills || entry.Type()&fs.ModeSymlink == 0 {
				continue
			}
			out = append(out, link)
		}
	}
	return out, nil
}

// Installed is the IDs of the plugins installed in the profile in dir.
func Installed(dir string) (map[string]bool, error) {
	store, err := installs(dir)
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for id, entries := range store {
		out[id] = len(entries) > 0
	}
	return out, nil
}

// installs reads the profile's plugins/installed_plugins.json: each
// plugin's installs, by ID, one for each scope (and project) it is
// installed in. Each install is kept as it is written: only an exact
// config reads into them (install), so that an entry of a shape this does
// not know changes nothing for any other. No file is none.
func installs(dir string) (map[string][]json.RawMessage, error) {
	var store struct {
		Plugins map[string][]json.RawMessage `json:"plugins"`
	}
	path := filepath.Join(dir, "plugins", "installed_plugins.json")
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return map[string][]json.RawMessage{}, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, &store); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return store.Plugins, nil
}

// Marketplaces is the names of the marketplaces the profile in dir has
// added.
func Marketplaces(dir string) (map[string]bool, error) {
	known, err := readObject(filepath.Join(dir, "plugins", "known_marketplaces.json"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	out := map[string]bool{}
	for name := range known {
		out[name] = true
	}
	return out, nil
}

// MCPServers is the MCP servers for every project in a .claude.json, by
// name.
func MCPServers(globalJSON string) (map[string]any, error) {
	global, err := readObject(globalJSON)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	servers, _ := global["mcpServers"].(map[string]any)
	return servers, nil
}

// Change is one thing ApplyFiles did, or would do.
type Change struct {
	Path string // inside the profile
	What string
	// Have and Want are the texts before and after, for a diff.
	Have, Want []byte
}

// ErrInTheWay is returned, with the changes that were made, when a
// regular file or a directory stands where a link belongs: it is never
// replaced.
var ErrInTheWay = errors.New("a file or directory is where a link belongs")

// ApplyFiles makes the profile's settings.json, CLAUDE.md and links what
// the config expects, and returns what it changed. With dryRun it changes
// nothing and returns what it would change. A file that is replaced or
// removed is kept beside itself as <name>.before-apply. Nothing is made,
// changed or removed through a directory of the profile that is a link.
func ApplyFiles(e *Expected, dir string, dryRun bool) ([]Change, error) {
	return applyFiles(e, dir, dryRun, true)
}

// Reapply is ApplyFiles for a second pass in one run: what it replaces is
// not kept, so that the file kept by the first pass stays the user's own.
func Reapply(e *Expected, dir string) ([]Change, error) {
	return applyFiles(e, dir, false, false)
}

func applyFiles(e *Expected, dir string, dryRun, keep bool) ([]Change, error) {
	var out []Change
	var inTheWay []string

	path := filepath.Join(dir, "settings.json")
	have, err := readObject(path)
	// A file that is not a JSON object is replaced like one that differs.
	broken := errors.Is(err, errNotObject)
	if err != nil && !broken && !errors.Is(err, fs.ErrNotExist) {
		return out, err
	}
	fi, lerr := os.Lstat(path)
	isLink := lerr == nil && fi.Mode()&fs.ModeSymlink != 0
	// No file is the same as an empty one, as Diff has it.
	if isLink || broken || !sameSettings(have, e.Settings) {
		what := "written"
		switch {
		case isLink:
			what = "a copy in place of the link"
		case lerr == nil && keep:
			what = "replaced (the old one is settings.json.before-apply)"
		case lerr == nil:
			what = "replaced"
		}
		c := Change{Path: "settings.json", What: what, Want: pretty(shown(e.Settings))}
		switch {
		case broken:
			c.Have = []byte("(not a JSON object)\n")
		case lerr == nil:
			c.Have = pretty(shown(have))
		}
		out = append(out, c)
		if !dryRun {
			if err := replace(path, e.SettingsJSON(), keep && lerr == nil && !isLink); err != nil {
				return out, err
			}
		}
	}

	path = filepath.Join(dir, "CLAUDE.md")
	fi, lerr = os.Lstat(path)
	isLink = lerr == nil && fi.Mode()&fs.ModeSymlink != 0
	old, _ := os.ReadFile(path)
	switch {
	case lerr != nil && !errors.Is(lerr, fs.ErrNotExist):
		return out, lerr
	case lerr == nil && !isLink && !fi.Mode().IsRegular():
		// A directory, say: not something to replace or move away.
		inTheWay = append(inTheWay, "CLAUDE.md")
	case e.HasClaudeMD && (lerr != nil || isLink || !bytes.Equal(old, e.ClaudeMD)):
		what := "written"
		switch {
		case isLink:
			what = "a copy in place of the link"
		case lerr == nil:
			what = "replaced (the old one is CLAUDE.md.before-apply)"
		}
		out = append(out, Change{Path: "CLAUDE.md", What: what, Have: old, Want: e.ClaudeMD})
		if !dryRun {
			if err := replace(path, e.ClaudeMD, keep && lerr == nil && !isLink); err != nil {
				return out, err
			}
		}
	case !e.HasClaudeMD && lerr == nil:
		what := "removed: the config gives none (kept as CLAUDE.md.before-apply)"
		if isLink {
			what = "the link removed: the config gives none"
		}
		out = append(out, Change{Path: "CLAUDE.md", What: what, Have: old})
		if !dryRun {
			if isLink {
				err = os.Remove(path)
			} else {
				err = os.Rename(path, path+".before-apply")
			}
			if err != nil {
				return out, err
			}
		}
	}

	for _, link := range slices.Sorted(maps.Keys(e.Links)) {
		want := e.Links[link]
		path := filepath.Join(dir, link)
		if _, ok := plainParents(dir, link); !ok {
			inTheWay = append(inTheWay, link)
			continue
		}
		fi, err := os.Lstat(path)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			out = append(out, Change{Path: link, What: "linked to " + want})
		case err != nil:
			return out, err
		case fi.Mode()&fs.ModeSymlink == 0:
			inTheWay = append(inTheWay, link)
			continue
		default:
			got, _ := os.Readlink(path)
			if got == want {
				continue
			}
			out = append(out, Change{Path: link, What: "linked to " + want + " (it led to " + got + ")"})
			if !dryRun {
				if err := os.Remove(path); err != nil {
					return out, err
				}
			}
		}
		if !dryRun {
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				return out, err
			}
			if err := os.Symlink(want, path); err != nil {
				return out, err
			}
		}
	}
	stale, err := staleLinks(e, dir)
	if err != nil {
		return out, err
	}
	for _, link := range stale {
		out = append(out, Change{Path: link, What: "the link removed: the config does not give it"})
		if !dryRun {
			if err := os.Remove(filepath.Join(dir, link)); err != nil {
				return out, err
			}
		}
	}
	if len(inTheWay) > 0 {
		return out, fmt.Errorf("%w: %s", ErrInTheWay, strings.Join(inTheWay, ", "))
	}
	return out, nil
}

func orEmpty(m map[string]any) map[string]any {
	if m == nil {
		return map[string]any{}
	}
	return m
}

// replace writes data to path through a temporary file beside it. With
// keep, what was at path stays as <path>.before-apply.
func replace(path string, data []byte, keep bool) error {
	return replaceIf(path, data, keep, func() error { return nil })
}

// replaceIf is replace, unless check, asked just before path changes,
// gives an error.
func replaceIf(path string, data []byte, keep bool, check func() error) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	// A regular file keeps its mode (0600, where it holds tokens); a new
	// one is 0644, as Claude Code writes its own.
	mode := fs.FileMode(0o644)
	if fi, err := os.Lstat(path); err == nil && fi.Mode().IsRegular() {
		mode = fi.Mode().Perm()
	}
	if err := tmp.Chmod(mode); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := check(); err != nil {
		return err
	}
	if keep {
		// A second name for the old file, so that path is never missing.
		os.Remove(path + ".before-apply")
		if err := os.Link(path, path+".before-apply"); err != nil {
			return err
		}
	}
	// The rename replaces a link itself; what it led to is not touched.
	return os.Rename(tmp.Name(), path)
}

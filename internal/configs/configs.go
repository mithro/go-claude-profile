// Package configs works out what a profile should hold, from the files it
// lists and its config (Resolve), how a profile's directory differs from
// that (Diff), and makes the files and links right (ApplyFiles). It runs no program: adding
// marketplaces, plugins and MCP servers is Claude Code's own job, and the
// caller's to ask for.
package configs

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/mithro/go-claude-profile/internal/config"
	"github.com/mithro/go-claude-profile/internal/layers"
)

// The keys of settings.json the plugins are worked out from.
const (
	keyPlugins      = "enabledPlugins"
	keyMarketplaces = "extraKnownMarketplaces"
)

// keyEnv is the key of settings.json whose values can hold tokens.
const keyEnv = "env"

// keyServers is the key of .claude.json that holds the MCP servers for
// every project.
const keyServers = "mcpServers"

// Dir is a profile's directory and the .claude.json Claude Code reads for
// it (for the default profile that file is in the home directory).
type Dir struct {
	Path       string
	GlobalJSON string
}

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

// Expected is what a profile should hold: the keys its listed files name,
// and what its config gives beside them. Nothing else in the profile is
// compared or changed.
type Expected struct {
	// Config is the config whose own keys apply; "" for none.
	Config string
	// Lists are the files the profile is made from, there or not.
	Lists config.Lists
	// Unmanaged is set when none of the listed files exists and the profile
	// has no config: nothing is compared.
	Unmanaged bool
	// Settings is the managed keys of settings.json, and Global those of
	// .claude.json, mcpServers among them.
	Settings, Global *layers.Managed
	// ClaudeMD is CLAUDE.md's content; HasClaudeMD is false when the listed
	// file does not exist. ClaudeMDManaged is false when the profile's
	// CLAUDE.md is its own: it is then not looked at.
	ClaudeMD        []byte
	HasClaudeMD     bool
	ClaudeMDManaged bool
	// Links maps a path inside the profile to the absolute path it links
	// to.
	Links map[string]string
	// MCP is Global's MCP servers for every project, by name, each as
	// decoded JSON, or nil for one that must be absent. One that is not in
	// it is not managed.
	MCP map[string]any
	// Plugins are the plugins switched on, by ID.
	Plugins []Plugin
	// Notes say what was left out, and why.
	Notes []string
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

// Resolve works out what profile should hold now, were its config
// configName ("" for the one recorded): the files its lists name are read as
// they are at this moment. home is the home directory.
func Resolve(cfg *config.File, home, profile, configName string) (*Expected, error) {
	lists, err := cfg.CheckedListsFor(profile, configName)
	if err != nil {
		return nil, fmt.Errorf("profile %s: %w", profile, err)
	}
	// A recorded config is there, or the configuration would not load.
	if configName != "" && lists.Config == "" {
		return nil, fmt.Errorf("no config named %q (configs: %s)", configName, strings.Join(cfg.ConfigNames(), ", "))
	}
	e := &Expected{Config: lists.Config, Lists: lists, Links: map[string]string{}, MCP: map[string]any{}}
	c, _ := cfg.ConfigNamed(e.Config)
	files, err := e.read(cfg.Dir, home, c)
	if err != nil {
		return nil, fmt.Errorf("profile %s: %w", profile, err)
	}
	if files == 0 && e.Config == "" {
		e.Unmanaged = true
		return e, nil
	}
	e.firstRun(filepath.Join(home, ".claude.json"))
	if err := e.trusted(c.TrustedFolders, home); err != nil {
		return nil, err
	}
	e.limitConnectors(c.ClaudeAI)
	e.Exact = c.Exact
	for _, link := range slices.Sorted(maps.Keys(c.Links)) {
		target := c.Links[link]
		if _, err := os.Stat(target); err != nil {
			return nil, fmt.Errorf("config %s: the link %s would lead nowhere: %w", e.Config, link, err)
		}
		e.Links[link] = target
	}
	e.plugins()
	return e, nil
}

// read merges the files the lists name, those of settings.json over what
// the config c has in it itself, and reads the CLAUDE.md. It returns how
// many of the files there are. A relative path is to dir.
func (e *Expected) read(dir, home string, c config.Template) (int, error) {
	settings, err := layers.Load(dir, home, e.Lists.Settings)
	if err != nil {
		return 0, err
	}
	global, err := layers.Load(dir, home, e.Lists.Global)
	if err != nil {
		return 0, err
	}
	files := len(settings) + len(global)
	// A listed file that names one of the config's entries has the last
	// word on it.
	if e.Settings, err = layers.Merge(layers.Settings, append(configLayers(e.Config, c), settings...)); err != nil {
		return 0, err
	}
	if e.Global, err = layers.Merge(layers.Global, global); err != nil {
		return 0, err
	}
	if servers, ok := e.Global.Values[keyServers].(map[string]any); ok {
		e.MCP = servers
	}
	if e.Lists.ClaudeMD == "" {
		return files, nil
	}
	path := config.Expand(home, e.Lists.ClaudeMD)
	if !filepath.IsAbs(path) {
		path = filepath.Join(dir, path)
	}
	switch data, err := os.ReadFile(path); {
	case err == nil:
		e.ClaudeMD, e.HasClaudeMD, e.ClaudeMDManaged = data, true, true
		files++
	case !errors.Is(err, fs.ErrNotExist):
		return 0, fmt.Errorf("%s: %w", e.Lists.ClaudeMD, err)
	default:
		// Nothing there is fine; a link that leads there is not.
		if _, lerr := os.Lstat(path); lerr == nil {
			return 0, fmt.Errorf("%s: %w: %w", e.Lists.ClaudeMD, layers.ErrBrokenLink, err)
		}
	}
	return files, nil
}

// configLayers are the keys of settings.json that the config c, called
// name, has in it itself: its plugins, and what its claude_ai sets.
func configLayers(name string, c config.Template) []layers.Layer {
	var out []layers.Layer
	if len(c.Plugins) > 0 {
		enabled := map[string]any{}
		for _, id := range c.Plugins {
			enabled[id] = true
		}
		out = append(out, layers.Layer{Name: "config " + name + ": plugins", Values: map[string]any{keyPlugins: enabled}})
	}
	if c.ClaudeAI != nil && c.ClaudeAI.SyncedPlugins != nil {
		out = append(out, layers.Layer{Name: claudeAILayer(name), Values: map[string]any{keySyncedPlugins: *c.ClaudeAI.SyncedPlugins}})
	}
	return out
}

// plugins lists the plugins the settings switch on, each with the source
// of its marketplace, which the settings give too.
func (e *Expected) plugins() {
	enabled, _ := e.Settings.Values[keyPlugins].(map[string]any)
	listed, _ := e.Settings.Values[keyMarketplaces].(map[string]any)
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
		entry, _ := listed[market].(map[string]any)
		source := entry["source"]
		switch p.Source = sourceArg(source); {
		case p.Source != "":
		case market == PluginDirectoryMarketplace && source == nil:
			p.Directory = true
		case market == SyncedMarketplace:
			e.Notes = append(e.Notes, fmt.Sprintf("plugin %s: no source is known for the marketplace %s, so it cannot be installed from here", id, market))
		default:
			// One given as null must be absent: it is not listed.
			p.Why = whyNoSource(market, source, listed[market] != nil)
		}
		e.Plugins = append(e.Plugins, p)
	}
}

// whyNoSource says why apply cannot add the marketplace market, whose
// source sourceArg gives "" for, and what mends it. listed is set when
// the settings' extraKnownMarketplaces has an entry for it.
func whyNoSource(market string, source any, listed bool) string {
	const where = "one of the profile's settings files"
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

// readObject reads a file that holds one JSON object and nothing after it,
// with numbers kept as they are written.
func readObject(path string) (map[string]any, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return parseObject(path, data)
}

// parseObject is readObject of the file at path, which holds data.
func parseObject(path string, data []byte) (map[string]any, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var v map[string]any
	if err := dec.Decode(&v); err != nil {
		return nil, fmt.Errorf("%s: %w: %v", path, errNotObject, err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%s: %w: something follows the object", path, errNotObject)
	}
	return v, nil
}

// errNotObject is what readObject gives for a file that holds something
// other than one JSON object.
var errNotObject = errors.New("not a JSON object")

// errTwice is what readSettings gives for a settings.json with one key
// twice at its top: it says two things, and reading it takes the last.
var errTwice = errors.New("a key is there twice")

// unreadable reports whether err is of a settings.json that is there and
// cannot be gone by: not one JSON object, or one with a key twice.
func unreadable(err error) bool {
	return errors.Is(err, errNotObject) || errors.Is(err, errTwice)
}

// readSettings is readObject for a profile's settings.json, with the text
// of each of its keys' values as the file has it (nil for a file that holds
// null). A key that is there twice is errTwice, which names it.
func readSettings(path string) (map[string]any, map[string]json.RawMessage, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, err
	}
	values, err := parseObject(path, data)
	if err != nil {
		return nil, nil, err
	}
	texts, err := memberTexts(data)
	if err != nil {
		return nil, nil, fmt.Errorf("%s: %w", path, err)
	}
	return values, texts, nil
}

// memberTexts is the text of the value of each key of the JSON object that
// data holds, by the key's name as it is read; nil for null, which is no
// object. A name that two keys have is errTwice: two that are spelled
// differently and read the same are one name.
func memberTexts(data []byte) (map[string]json.RawMessage, error) {
	if bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
		return nil, nil
	}
	_, all, err := members(data)
	if err != nil {
		return nil, err
	}
	out := map[string]json.RawMessage{}
	for _, m := range all {
		if _, twice := out[m.key]; twice {
			return nil, fmt.Errorf("%w: %q", errTwice, m.key)
		}
		out[m.key] = data[m.start:m.end]
	}
	return out, nil
}

// asWritten is out, a value that is to be written where have was, with all
// of it that is the same as it was in the text it had there (text): the
// whole of it, or else those of its entries, or of the members it had from
// the start of its list, that are. What is written of it is then as it was
// but for the spacing: an escape, a number's spelling and a key given twice
// are not something json.Marshal gives back. A nil text is of nothing.
func asWritten(out, have any, text json.RawMessage) any {
	if text == nil {
		return out
	}
	if Equal(out, have) {
		return text
	}
	switch out := out.(type) {
	case map[string]any:
		was, ok := have.(map[string]any)
		var texts map[string]json.RawMessage
		if !ok || json.Unmarshal(text, &texts) != nil {
			return out
		}
		return entriesAsWritten(out, was, texts)
	case []any:
		was, ok := have.([]any)
		var texts []json.RawMessage
		if !ok || json.Unmarshal(text, &texts) != nil || len(texts) != len(was) {
			return out
		}
		kept := slices.Clone(out)
		for i := range min(len(out), len(was)) {
			kept[i] = asWritten(out[i], was[i], texts[i])
		}
		return kept
	}
	return out
}

// entriesAsWritten is asWritten for each entry of the object out that have
// has too, the text of which is in texts.
func entriesAsWritten(out, have map[string]any, texts map[string]json.RawMessage) map[string]any {
	kept := make(map[string]any, len(out))
	for name, v := range out {
		kept[name] = v
		if was, ok := have[name]; ok {
			kept[name] = asWritten(v, was, texts[name])
		}
	}
	return kept
}

// Equal compares two decoded JSON values, as layers.Equal does.
func Equal(a, b any) bool { return layers.Equal(a, b) }

// notShown stands in a diff for a value that may be a token.
const notShown = "(not shown)"

// shownObject is settings as they are put in a diff: without the values that
// can hold tokens, which layers.Secret tells.
func shownObject(settings map[string]any) map[string]any {
	return shownAt(nil, settings)
}

// shownAt is shownObject for the object at path, which is not secret. Of a
// secret object the names are shown, and nothing of what they have.
func shownAt(path []string, object map[string]any) map[string]any {
	out := map[string]any{}
	for name, v := range object {
		at := append(slices.Clip(path), name)
		entries, isObject := v.(map[string]any)
		switch secret := layers.Secret(layers.Settings, at); {
		case v == nil || !secret && !isObject:
			out[name] = v
		case !secret:
			out[name] = shownAt(at, entries)
		case isObject:
			hidden := map[string]any{}
			for entry := range entries {
				hidden[entry] = notShown
			}
			out[name] = hidden
		default:
			out[name] = notShown
		}
	}
	return out
}

// plainParents reports whether every directory between the profile's and
// link is a real directory, or is not there yet. Through one that is a
// link, a link made "in the profile" would be made somewhere else: in
// another profile, if the two share a directory.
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

// pretty is v as indented JSON with a final newline; "" for a nil v. A
// json.RawMessage in v is written as it is, but for its spacing.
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
	KindSettings = "settings" // a managed key of settings.json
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
	// KindGlobal is a top-level key of .claude.json other than mcpServers
	// that is not as managed.
	KindGlobal = "global"
)

// Difference is one way a profile differs from its config.
type Difference struct {
	Kind string
	// Key is the settings or .claude.json key as layers.Key writes it, the
	// link's path, the plugin's ID, the folder or the MCP server's name.
	Key string
	// What says what is wrong, in a few words.
	What string
	// Source is the listed file the expected value comes from, or for one
	// of the config's own keys which that is; "" when it is not from
	// either.
	Source string
	// Drift is what the drift of a managed key is (layers.Missing and the
	// others), and Path that key, for a difference of the settings, of a
	// .claude.json key or of an MCP server; both are empty for any other.
	Drift string
	Path  []string
	// Have and Want are the two texts to show a diff of; both empty when
	// there is nothing to show.
	Have, Want []byte
	// Exact is set on an extra MCP server or plugin that the config, being
	// exact, has apply remove: it is then a mismatch.
	Exact bool
	// ByHand is set on a difference apply does not mend, and refuses the
	// profile for: What says what to do.
	ByHand bool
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
		return "settings.json " + d.Key
	case KindClaudeMD:
		return "CLAUDE.md"
	case KindLink:
		return d.Key
	case KindPlugin, KindPluginUnreachable, KindExtraPlugin:
		return "plugin " + d.Key
	case KindConnector, KindUnknownConnector:
		return "claude.ai connector " + d.Key
	case KindFirstRun, KindGlobal:
		return ".claude.json " + d.Key
	case KindTrust:
		return "trusted folder " + d.Key
	}
	return "MCP server " + d.Key
}

// Diff compares the profile in dir with what is expected of it. A key that
// is not managed is not mentioned.
func Diff(e *Expected, dir Dir) ([]Difference, error) {
	if e.Unmanaged {
		return nil, nil
	}
	out, whole, err := settingsDiffs(e, filepath.Join(dir.Path, "settings.json"))
	if err != nil || !whole {
		return out, err
	}

	if e.ClaudeMDManaged {
		d, err := claudeMDDiff(e, filepath.Join(dir.Path, "CLAUDE.md"))
		if err != nil {
			return nil, err
		}
		if d != nil {
			d.Kind, d.Source = KindClaudeMD, e.Lists.ClaudeMD
			out = append(out, *d)
		}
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
	servers, _ := global[keyServers].(map[string]any)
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
		source := e.Global.Source([]string{keyServers, name})
		switch {
		case !wok:
			out = append(out, Difference{Kind: KindExtraMCP, Key: name, What: "not in the config", Exact: e.Exact})
		case w == nil:
			if hok {
				out = append(out, Difference{Kind: KindMCP, Key: name, What: layers.Present, Source: source, Drift: layers.Present, Path: []string{keyServers, name}})
			}
		case !hok:
			out = append(out, Difference{Kind: KindMCP, Key: name, What: "missing", Source: source, Drift: layers.Missing, Path: []string{keyServers, name}})
		case !Equal(h, w):
			// The definitions are not shown: one may hold a token.
			out = append(out, Difference{Kind: KindMCP, Key: name, What: "differs from the config's", Source: source, Drift: layers.Differs, Path: []string{keyServers, name}})
		}
	}
	return out, nil
}

// settingsDiffs compares the settings.json at path with the managed keys.
// whole is false for a file that is not a JSON object, which there is no
// comparing. A profile with no managed key may have any file there.
func settingsDiffs(e *Expected, path string) (out []Difference, whole bool, err error) {
	managed := !e.Settings.Empty()
	have, _, err := readSettings(path)
	switch {
	case unreadable(err):
		if managed {
			// apply refuses it. Its text is not shown: there is no
			// telling what is in it.
			return []Difference{{Kind: KindSettings, Key: "(the file)", What: unusable(err).Error(), ByHand: true}}, false, nil
		}
	case err != nil && !errors.Is(err, fs.ErrNotExist):
		return nil, false, err
	}
	if fi, err := os.Lstat(path); managed && err == nil && fi.Mode()&fs.ModeSymlink != 0 {
		target, _ := os.Readlink(path)
		out = append(out, Difference{Kind: KindSettings, Key: "(the file)", What: "a link to " + target + ", not a copy"})
	}
	connectors := connectorDiffs(e, have)
	for _, d := range layers.Diff(e.Settings, have) {
		// The entry that would deny a connector the profile gets and
		// should not is that connector's difference, said once.
		if i := deniesOneOf(connectors, d); i >= 0 {
			connectors[i].Source = d.Source
			continue
		}
		diff := Difference{Kind: KindSettings, Key: layers.Key(d.Path), What: d.What, Source: d.Source, Drift: d.What, Path: d.Path}
		if !d.Secret {
			diff.Have, diff.Want = pretty(d.Have), pretty(d.Want)
		}
		out = append(out, diff)
	}
	return append(out, connectors...), true, nil
}

// deniesOneOf is the index in connectors, the differences of connectorDiffs,
// of the connector that is not denied and that d is the missing denial of:
// the drift of a deniedMcpServers without the member that is that
// connector's name and nothing more. -1 when d is anything else: another
// key, another kind of member, or one for a connector with no difference
// of its own.
func deniesOneOf(connectors []Difference, d layers.Drift) int {
	entry, _ := d.Want.(map[string]any)
	server, _ := entry["serverName"].(string)
	name, ok := strings.CutPrefix(server, config.ConnectorPrefix)
	if d.What != layers.Lacks || !slices.Equal(d.Path, []string{keyDenied}) || len(entry) != 1 || !ok {
		return -1
	}
	return slices.IndexFunc(connectors, func(c Difference) bool {
		return c.Kind == KindConnector && c.What == notDenied && c.Key == name
	})
}

// claudeMDDiff is how the CLAUDE.md at path differs from the expected one;
// nil when it does not.
func claudeMDDiff(e *Expected, path string) (*Difference, error) {
	fi, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return &Difference{What: "missing", Want: e.ClaudeMD}, nil
	}
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	switch {
	case fi.Mode()&fs.ModeSymlink != 0:
		target, _ := os.Readlink(path)
		return &Difference{What: "a link to " + target + ", not a copy", Have: data, Want: e.ClaudeMD}, nil
	case !fi.Mode().IsRegular():
		return &Difference{What: "not a file"}, nil
	case err != nil:
		return nil, err
	case !bytes.Equal(data, e.ClaudeMD):
		return &Difference{What: "differs", Have: data, Want: e.ClaudeMD}, nil
	}
	return nil, nil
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
	servers, _ := global[keyServers].(map[string]any)
	return servers, nil
}

// Change is one thing ApplyFiles did, or would do.
type Change struct {
	Path string // inside the profile
	What string
	// Have and Want are the texts before and after, for a diff.
	Have, Want []byte
	// Hidden: there is a change that is not shown, because its value may be
	// a token. Have and Want do not tell it.
	Hidden bool
}

// ErrInTheWay is returned, with the changes that were made, when a
// regular file or a directory stands where a link belongs: it is never
// replaced.
var ErrInTheWay = errors.New("a file or directory is where a link belongs")

// ErrSettingsUnusable is in the error of ApplyFiles for a profile with a
// managed key whose settings.json is not one JSON object, or has a key
// twice at its top: there is no
// telling what was meant by it, so it is not replaced, no copy of it is
// kept, and nothing else of the profile is changed either.
var ErrSettingsUnusable = errors.New("apply does not replace it: mend it, or remove it, by hand")

// unusable is the refusal of a settings.json that readSettings gave err for.
// It is one error, not two joined: a caller that takes joined errors apart
// would say half of it.
func unusable(err error) error {
	return fmt.Errorf("%v; %w", err, ErrSettingsUnusable)
}

// ErrChangedUnder is returned when settings.json was written by something
// else, Claude Code most likely, between the reading and the replacing of
// it: it is then left as it is. The changes that were made to the rest are
// returned with it.
var ErrChangedUnder = errors.New("settings.json was changed while it was being applied: run apply again")

// ApplyFiles sets the managed keys of the profile's settings.json, makes its
// CLAUDE.md and links what is expected, and returns what it changed. With
// dryRun it changes nothing and returns what it would change. Every other
// key of settings.json keeps its value, in the text it had (asWritten). A
// file that is replaced is kept beside itself as <name>.before-apply. A
// settings.json that is not one JSON object, or has a key twice at its top,
// is not replaced: with a key managed it is ErrSettingsUnusable, with
// dryRun too, and nothing is changed. Nothing is made or changed through a
// directory of the profile that is a link, and a link that is not expected
// is left where it is. ErrChangedUnder and ErrInTheWay stop none of the
// other steps: they are given at the end, joined (errors.Join).
func ApplyFiles(e *Expected, dir string, dryRun bool) ([]Change, error) {
	return applyFiles(e, dir, dryRun, true)
}

// Reapply is ApplyFiles for a second pass in one run: what it replaces is
// not kept, so that the file kept by the first pass stays the user's own.
func Reapply(e *Expected, dir string) ([]Change, error) {
	return applyFiles(e, dir, false, false)
}

func applyFiles(e *Expected, dir string, dryRun, keep bool) ([]Change, error) {
	if e.Unmanaged {
		return nil, nil
	}
	var out []Change
	var inTheWay []string
	var failed []error // what does not stop the steps after it

	c, err := applySettings(e, filepath.Join(dir, "settings.json"), dryRun, keep)
	switch {
	case errors.Is(err, ErrChangedUnder):
		failed = append(failed, err)
	case err != nil:
		return out, err
	}
	if c != nil {
		out = append(out, *c)
	}

	path := filepath.Join(dir, "CLAUDE.md")
	fi, lerr := os.Lstat(path)
	isLink := lerr == nil && fi.Mode()&fs.ModeSymlink != 0
	old, _ := os.ReadFile(path)
	switch {
	case !e.ClaudeMDManaged:
	case lerr != nil && !errors.Is(lerr, fs.ErrNotExist):
		return out, lerr
	case lerr == nil && !isLink && !fi.Mode().IsRegular():
		// A directory, say: not something to replace or move away.
		inTheWay = append(inTheWay, "CLAUDE.md")
	case lerr != nil || isLink || !bytes.Equal(old, e.ClaudeMD):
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
	if len(inTheWay) > 0 {
		failed = append(failed, fmt.Errorf("%w: %s", ErrInTheWay, strings.Join(inTheWay, ", ")))
	}
	return out, errors.Join(failed...)
}

// BeforeSettingsRename is for tests only, this package's and others': it is
// called just before a new settings.json is checked for and put in place. A
// test that sets it puts it back.
var BeforeSettingsRename = func() {}

// applySettings sets the managed keys of the settings.json at path, and says
// what it changed; nil for nothing. A file that is a link is replaced by
// one of the profile's own when a key is managed, and one that is not a
// JSON object, or has a key twice at its top, is refused then
// (ErrSettingsUnusable), with dryRun too: it is neither written nor kept a
// copy of. What is not changed is written in the text it had (asWritten).
func applySettings(e *Expected, path string, dryRun, keep bool) (*Change, error) {
	// Looked at before it is read, so that a write after this is seen.
	was, serr := os.Stat(path)
	have, texts, err := readSettings(path)
	broken := unreadable(err)
	if err != nil && !broken && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	if broken {
		// With nothing managed, any file may be there.
		if e.Settings.Empty() {
			return nil, nil
		}
		return nil, unusable(err)
	}
	fi, lerr := os.Lstat(path)
	isLink := lerr == nil && fi.Mode()&fs.ModeSymlink != 0

	out, mended := layers.Apply(e.Settings, have)
	allowed := e.allowDenied(out)
	if len(mended) == 0 && !allowed && (e.Settings.Empty() || !isLink) {
		return nil, nil
	}
	what := "written"
	switch {
	case isLink:
		what = "a copy in place of the link"
	case lerr == nil && keep:
		what = "replaced (the old one is settings.json.before-apply)"
	case lerr == nil:
		what = "replaced"
	}
	// A value under env may be a token: a file with a managed one is its
	// owner's only, and so is the old one kept beside it.
	env, _ := e.Settings.Values[keyEnv].(map[string]any)
	private := len(env) > 0
	tighten := private && lerr == nil && fi.Mode().IsRegular() && fi.Mode().Perm()&othersRead != 0
	if tighten {
		what += fmt.Sprintf("; its mode was %04o and is now 0600, as what is written there may hold a token", fi.Mode().Perm())
	}
	c := &Change{Path: "settings.json", What: what, Want: pretty(shownObject(out)),
		Hidden: slices.ContainsFunc(mended, func(d layers.Drift) bool { return d.Secret })}
	if lerr == nil {
		c.Have = pretty(shownObject(have))
	}
	if dryRun {
		return c, nil
	}
	mode := fs.FileMode(newMode)
	if private {
		mode = 0o600
	}
	err = replaceIf(path, pretty(entriesAsWritten(out, have, texts)), mode, private, keep && lerr == nil && !isLink, func() error {
		BeforeSettingsRename()
		now, err := os.Stat(path)
		switch {
		case errors.Is(err, fs.ErrNotExist) && errors.Is(serr, fs.ErrNotExist):
			return nil
		case err != nil && !errors.Is(err, fs.ErrNotExist):
			return err
		case err != nil || serr != nil || !os.SameFile(was, now) || !now.ModTime().Equal(was.ModTime()) || now.Size() != was.Size():
			return ErrChangedUnder
		}
		if tighten {
			// The old file itself, which <path>.before-apply is a second
			// name for.
			return os.Chmod(path, 0o600)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return c, nil
}

// WriteSettings writes values as indented JSON to the settings file at path,
// through a temporary file beside it. A file that is there keeps its mode,
// and a new one gets the mode fresh. A link at path would be replaced by the
// file: give the path the link leads to.
func WriteSettings(path string, values map[string]any, fresh fs.FileMode) error {
	return replaceIf(path, pretty(values), fresh, false, false, func() error { return nil })
}

// replace writes data to path through a temporary file beside it. With
// keep, what was at path stays as <path>.before-apply.
func replace(path string, data []byte, keep bool) error {
	return replaceIf(path, data, newMode, false, keep, func() error { return nil })
}

// newMode is the mode of a file made where there was none, as Claude Code
// writes its own.
const newMode = 0o644

// othersRead are the bits of a mode that let anyone but the owner read.
const othersRead = 0o044

// replaceIf is replace, unless check, asked just before path changes,
// gives an error. fresh is the mode of the file when there was none. With
// private, a file that others could read becomes its owner's only (0600).
func replaceIf(path string, data []byte, fresh fs.FileMode, private, keep bool, check func() error) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	// A regular file keeps its mode (0600, where it holds tokens), and a
	// copy in place of a link has that of what the link leads to, made
	// writable.
	mode := fresh
	if fi, err := os.Lstat(path); err == nil && fi.Mode().IsRegular() {
		mode = fi.Mode().Perm()
	} else if fi, err := os.Stat(path); err == nil && fi.Mode().IsRegular() {
		mode = fi.Mode().Perm() | 0o200
	}
	if private && mode&othersRead != 0 {
		mode = 0o600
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

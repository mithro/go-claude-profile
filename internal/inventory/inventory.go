// Package inventory reads what a profile has switched on: its plugins,
// skills, MCP servers and remote control, from the files Claude Code keeps
// in the profile's directory. It reads and never writes.
package inventory

import (
	"bytes"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/mithro/go-claude-profile/internal/profile"
)

// Plugin is one plugin the profile's settings or plugin store names.
type Plugin struct {
	ID string `json:"id"` // name@marketplace
	// State is "enabled", "disabled" (set to false in settings.json) or
	// "installed" (in the store, but settings.json does not mention it).
	State     string `json:"state"`
	Installed bool   `json:"installed"`
	Version   string `json:"version,omitempty"`
	// Setting is what settings.json sets the plugin to when that is
	// neither true nor false nor a list of versions, as JSON cut to fit a
	// line: it then says nothing about on or off. State is Disabled for
	// it, as it always was in the JSON output, whose states are an
	// interface; a note names it.
	Setting string `json:"-"`
	// Versions is what settings.json sets the plugin to when that is a
	// list of strings, as JSON cut to fit a line. Claude Code accepts one
	// (its settings schema: "Only true turns on a marketplace plugin: a
	// list of versions is accepted but leaves it off"), so State is
	// Disabled and nothing is noted.
	Versions string `json:"-"`
	// Path is where the plugin is installed (installed_plugins.json's
	// installPath of its user-scope install, else of its first); "" when
	// it is not installed. Version is that install's.
	Path string `json:"-"`
}

// Plugin states.
const (
	Enabled   = "enabled"
	Disabled  = "disabled"
	Installed = "installed"
)

// MCP is one MCP server configured for the whole profile (user scope).
type MCP struct {
	Name string `json:"name"`
	Type string `json:"type,omitempty"` // stdio, http, sse
}

// Inventory is one profile's settings, as far as the picker shows them.
type Inventory struct {
	// Settings is the profile's settings.json; SettingsTarget is where it
	// leads when it is a symlink (settings shared with another profile).
	Settings       string `json:"settings"`
	SettingsTarget string `json:"settings_target,omitempty"`
	SettingsExists bool   `json:"settings_exists"`
	// RemoteControl is settings.json's remoteControlAtStartup: "on", "off",
	// or "unset" (Claude Code's default applies).
	RemoteControl string   `json:"remote_control_at_startup"`
	Model         string   `json:"model,omitempty"`
	Plugins       []Plugin `json:"plugins"`
	Skills        []string `json:"skills"`
	MCP           []MCP    `json:"mcp_servers"`
	Marketplaces  []string `json:"marketplaces"`
	ClaudeAI      ClaudeAI `json:"claude_ai"`
	// Notes say what could not be read.
	Notes []string `json:"notes,omitempty"`
}

// ClaudeAI is what the profile's claude.ai account brings into it, as far
// as the profile's files say.
type ClaudeAI struct {
	// SyncedPlugins is settings.json's syncClaudeAiPlugins: "on", "off",
	// or "unset" (Claude Code syncs them).
	SyncedPlugins string `json:"synced_plugins"`
	// Connectors are the account's connectors Claude Code has connected
	// to in the profile (.claude.json's claudeAiMcpEverConnected) and
	// those settings.json denies, by name without "claude.ai ". It is a
	// record: one taken off on claude.ai stays, one never connected to
	// yet is not there.
	Connectors []Connector `json:"connectors"`
}

// Connector is one claude.ai connector.
type Connector struct {
	Name string `json:"name"`
	// State is "on", "denied" (settings.json's deniedMcpServers names
	// it) or "off" (settings.json's disableClaudeAiConnectors).
	State string `json:"state"`
}

// Connector states.
const (
	ConnectorOn     = "on"
	ConnectorDenied = "denied"
	ConnectorOff    = "off"
)

// connectorPrefix is what Claude Code puts before a connector's name to
// make its MCP server's name.
const connectorPrefix = "claude.ai "

// Counts is the numbers the picker puts on one line.
func (inv Inventory) Counts() (enabled, disabled int) {
	for _, p := range inv.Plugins {
		switch {
		case p.Setting != "":
		case p.State == Enabled:
			enabled++
		case p.State == Disabled:
			disabled++
		}
	}
	return enabled, disabled
}

// missingTarget is where link leads when that is nowhere: the path that
// does not exist, which is the target of the last link of a chain and not
// of the first one. A relative target is one from the directory its link
// is really in, which is not the one in the link's path when a directory
// in that path is a link itself. It is "" when link is not a link.
func missingTarget(link string) string {
	target := ""
	// More links than a path may have when the kernel follows it: links
	// in a circle end here, though the caller has no such path to ask
	// about (following one fails with another error than "not there").
	for range 255 {
		next, err := os.Readlink(link)
		if err != nil {
			break
		}
		if !filepath.IsAbs(next) {
			dir := filepath.Dir(link)
			if real, err := filepath.EvalSymlinks(dir); err == nil {
				dir = real
			}
			next = filepath.Join(dir, next)
		}
		target, link = next, next
	}
	return target
}

// Read reads p's inventory. home is the user's home directory (the default
// profile's .claude.json is there, not in the profile's directory).
func Read(p profile.Profile, home string) Inventory {
	inv := Inventory{Settings: filepath.Join(p.Dir, "settings.json"), RemoteControl: "unset",
		Plugins: []Plugin{}, Skills: []string{}, MCP: []MCP{}, Marketplaces: []string{},
		ClaudeAI: ClaudeAI{SyncedPlugins: "unset", Connectors: []Connector{}}}
	if target, err := filepath.EvalSymlinks(inv.Settings); err == nil && target != inv.Settings {
		if fi, err := os.Lstat(inv.Settings); err == nil && fi.Mode()&os.ModeSymlink != 0 {
			inv.SettingsTarget = target
		}
	} else if os.IsNotExist(err) {
		// A link to a file that is not there: where it leads is still
		// what there is to say, with SettingsExists false.
		inv.SettingsTarget = missingTarget(inv.Settings)
	}
	var settings struct {
		EnabledPlugins        map[string]json.RawMessage `json:"enabledPlugins"`
		RemoteControl         *bool                      `json:"remoteControlAtStartup"`
		Model                 string                     `json:"model"`
		ExtraKnownMarketplace map[string]json.RawMessage `json:"extraKnownMarketplaces"`
		// Read on their own, so that one of an odd type loses no more.
		Denied        json.RawMessage `json:"deniedMcpServers"`
		SyncedPlugins json.RawMessage `json:"syncClaudeAiPlugins"`
		NoConnectors  json.RawMessage `json:"disableClaudeAiConnectors"`
	}
	switch err := readJSON(inv.Settings, &settings); {
	case err == nil:
		inv.SettingsExists = true
	case !os.IsNotExist(err):
		inv.SettingsExists = true
		inv.Notes = append(inv.Notes, "settings.json: "+err.Error())
	}
	if settings.RemoteControl != nil {
		inv.RemoteControl = map[bool]string{true: "on", false: "off"}[*settings.RemoteControl]
	}
	inv.Model = settings.Model

	var store struct {
		Plugins map[string][]struct {
			Scope   string `json:"scope"`
			Version string `json:"version"`
			Path    string `json:"installPath"`
		} `json:"plugins"`
	}
	if err := readJSON(filepath.Join(p.Dir, "plugins", "installed_plugins.json"), &store); err != nil && !os.IsNotExist(err) {
		inv.Notes = append(inv.Notes, "installed_plugins.json: "+err.Error())
	}
	ids := map[string]bool{}
	for id := range settings.EnabledPlugins {
		ids[id] = true
	}
	for id := range store.Plugins {
		ids[id] = true
	}
	for _, id := range sortedKeys(ids) {
		pl := Plugin{ID: id, State: Installed}
		if raw, ok := settings.EnabledPlugins[id]; ok {
			var on bool
			var versions []string
			switch {
			case string(raw) != "null" && json.Unmarshal(raw, &on) == nil:
			case string(raw) != "null" && json.Unmarshal(raw, &versions) == nil:
				// A value Claude Code accepts, and which leaves the
				// plugin off: nothing that could not be read.
				pl.Versions = oneLine(raw, 40)
			default:
				pl.Setting = oneLine(raw, 40)
				inv.Notes = append(inv.Notes, "settings.json: enabledPlugins sets "+id+" to "+pl.Setting+", which is neither true nor false nor a list of versions")
			}
			pl.State = map[bool]string{true: Enabled, false: Disabled}[on]
		}
		if entries, ok := store.Plugins[id]; ok {
			pl.Installed = true
			// The install for every project (scope user) when there is
			// one, else the first: a project's own install may be of
			// another version.
			for i, in := range entries {
				if i == 0 || in.Scope == "user" {
					pl.Version, pl.Path = in.Version, in.Path
				}
				if in.Scope == "user" {
					break
				}
			}
		}
		inv.Plugins = append(inv.Plugins, pl)
	}

	var known map[string]json.RawMessage
	_ = readJSON(filepath.Join(p.Dir, "plugins", "known_marketplaces.json"), &known)
	markets := map[string]bool{}
	for name := range known {
		markets[name] = true
	}
	for name := range settings.ExtraKnownMarketplace {
		markets[name] = true
	}
	inv.Marketplaces = append(inv.Marketplaces, sortedKeys(markets)...)

	inv.Skills = append(inv.Skills, skills(filepath.Join(p.Dir, "skills"))...)

	var global struct {
		MCPServers map[string]struct {
			Type string `json:"type"`
		} `json:"mcpServers"`
		Seen json.RawMessage `json:"claudeAiMcpEverConnected"`
	}
	if err := readJSON(p.GlobalJSON(home), &global); err != nil && !os.IsNotExist(err) {
		inv.Notes = append(inv.Notes, filepath.Base(p.GlobalJSON(home))+": "+err.Error())
	}
	for _, name := range slices.Sorted(maps.Keys(global.MCPServers)) {
		t := global.MCPServers[name].Type
		if t == "" {
			t = "stdio"
		}
		inv.MCP = append(inv.MCP, MCP{Name: name, Type: t})
	}
	inv.ClaudeAI = claudeAI(settings.Denied, settings.SyncedPlugins, settings.NoConnectors, global.Seen)
	return inv
}

// claudeAI works out the profile's claude.ai connectors and synced plugins
// from settings.json's deniedMcpServers, syncClaudeAiPlugins and
// disableClaudeAiConnectors, and .claude.json's claudeAiMcpEverConnected.
// A value of another type than Claude Code's says nothing.
func claudeAI(denied, synced, noConnectors, seen json.RawMessage) ClaudeAI {
	out := ClaudeAI{SyncedPlugins: "unset", Connectors: []Connector{}}
	var on bool
	if json.Unmarshal(synced, &on) == nil && string(synced) != "null" {
		out.SyncedPlugins = map[bool]string{true: "on", false: "off"}[on]
	}
	var off bool
	_ = json.Unmarshal(noConnectors, &off)
	var entries []struct {
		ServerName string `json:"serverName"`
	}
	_ = json.Unmarshal(denied, &entries)
	var names []string
	_ = json.Unmarshal(seen, &names)
	states := map[string]string{}
	for _, n := range names {
		if name, ok := strings.CutPrefix(n, connectorPrefix); ok && name != "" {
			states[name] = ConnectorOn
		}
	}
	for _, e := range entries {
		if name, ok := strings.CutPrefix(e.ServerName, connectorPrefix); ok && name != "" {
			states[name] = ConnectorDenied
		}
	}
	for _, name := range slices.Sorted(maps.Keys(states)) {
		state := states[name]
		if off {
			state = ConnectorOff
		}
		out.Connectors = append(out.Connectors, Connector{Name: name, State: state})
	}
	return out
}

func readJSON(path string, v any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, v)
}

// oneLine is a JSON value without its white space, cut to n characters.
func oneLine(raw json.RawMessage, n int) string {
	var b bytes.Buffer
	if json.Compact(&b, raw) != nil {
		b.Reset()
		b.Write(raw)
	}
	if r := []rune(b.String()); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return b.String()
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// Skills lists the skills under dir, as Read lists a profile's skills/: a
// plugin's skills/, or what a link in skills/ leads to.
func Skills(dir string) []string { return skills(dir) }

// skills lists the skills under dir: every directory holding a SKILL.md, at
// most three levels down (skills/<name> and skills/<group>/<name>), named
// by its path below dir. Symlinked directories are followed one level.
func skills(dir string) []string {
	var out []string
	var walk func(rel string, depth int)
	walk = func(rel string, depth int) {
		entries, err := os.ReadDir(filepath.Join(dir, rel))
		if err != nil {
			return
		}
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), ".") {
				continue
			}
			sub := filepath.Join(rel, e.Name())
			fi, err := os.Stat(filepath.Join(dir, sub))
			if err != nil || !fi.IsDir() {
				continue
			}
			if _, err := os.Stat(filepath.Join(dir, sub, "SKILL.md")); err == nil {
				out = append(out, sub)
				continue
			}
			if depth < 3 {
				walk(sub, depth+1)
			}
		}
	}
	walk("", 1)
	sort.Strings(out)
	return out
}

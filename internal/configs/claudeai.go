package configs

import (
	"errors"
	"io/fs"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/mithro/go-claude-profile/internal/config"
)

// The keys of settings.json a config's claude_ai sets.
const (
	keyDenied        = "deniedMcpServers"
	keySyncedPlugins = "syncClaudeAiPlugins"
	// keySeen is the key of .claude.json where Claude Code records every
	// claude.ai connector it has connected to in the profile.
	keySeen = "claudeAiMcpEverConnected"
)

// ParseMCPList is the claude.ai connectors in what `claude mcp list`
// prints, by name without "claude.ai ", sorted: its lines
// "claude.ai NAME: URL - STATUS". A connector the settings deny is not
// among them.
func ParseMCPList(out string) []string {
	var names []string
	for _, line := range strings.Split(out, "\n") {
		rest, ok := strings.CutPrefix(strings.TrimRight(line, "\r"), config.ConnectorPrefix)
		if !ok {
			continue
		}
		name, _, ok := strings.Cut(rest, ": ")
		if ok && name != "" {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return slices.Compact(names)
}

// SeenConnectors is the claude.ai connectors Claude Code has connected to
// in a profile, from its .claude.json, by name without "claude.ai ". It
// is a record, not the account's list: a connector taken off on
// claude.ai stays in it, and one never connected to yet is not in it.
func SeenConnectors(globalJSON string) ([]string, error) {
	global, err := readObject(globalJSON)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	list, _ := global[keySeen].([]any)
	var names []string
	for _, v := range list {
		if s, ok := v.(string); ok {
			if name, ok := strings.CutPrefix(s, config.ConnectorPrefix); ok && name != "" {
				names = append(names, name)
			}
		}
	}
	slices.Sort(names)
	return slices.Compact(names), nil
}

// DeniedConnectors is the claude.ai connectors a settings.json object
// denies (deniedMcpServers entries {"serverName": "claude.ai NAME"}), by
// name without "claude.ai ".
func DeniedConnectors(settings map[string]any) []string {
	list, _ := settings[keyDenied].([]any)
	var names []string
	for _, v := range list {
		entry, _ := v.(map[string]any)
		s, _ := entry["serverName"].(string)
		if name, ok := strings.CutPrefix(s, config.ConnectorPrefix); ok && name != "" {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return slices.Compact(names)
}

// ForProfile is e for the profile in dir, whose account Claude Code
// reports the connectors reported for (by name without "claude.ai "; nil
// when that could not be found out). When e's config names the connectors
// its profiles get, every other connector the profile is known to have is
// added to settings.json's deniedMcpServers: those reported, those Claude
// Code has connected to there (SeenConnectors), and those its settings.json
// or the config's settings already deny. A connector denied once is
// therefore still denied when Claude Code no longer reports it, which it
// does not do for a denied one. The entries the config's settings give
// stay, first and as they are. A config that names no connectors gives e
// itself.
func (e *Expected) ForProfile(dir Dir, reported []string) (*Expected, error) {
	if !e.LimitsConnectors {
		return e, nil
	}
	have, err := readObject(filepath.Join(dir.Path, "settings.json"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, errNotObject) {
		return nil, err
	}
	seen, err := SeenConnectors(dir.GlobalJSON)
	if err != nil {
		return nil, err
	}
	account := slices.Concat(reported, seen)
	slices.Sort(account)
	account = slices.Compact(account)
	known := slices.Concat(account, DeniedConnectors(have), DeniedConnectors(e.Settings))
	slices.Sort(known)
	known = slices.Compact(known)

	out := *e
	out.Settings = maps.Clone(e.Settings)
	out.AccountConnectors = account
	out.ReportedConnectors = reported != nil
	list, _ := e.Settings[keyDenied].([]any)
	list = slices.Clone(list)
	given := DeniedConnectors(e.Settings)
	for _, name := range known {
		if slices.Contains(e.ConnectorsAllowed, name) || slices.Contains(given, name) {
			continue
		}
		list = append(list, map[string]any{"serverName": config.ConnectorPrefix + name})
	}
	if len(list) > 0 {
		out.Settings[keyDenied] = list
	}
	return &out, nil
}

// claudeAI lays a config's claude_ai over the settings.
func (e *Expected) claudeAI(c *config.ClaudeAI) {
	if c == nil {
		return
	}
	if c.SyncedPlugins != nil {
		e.Settings[keySyncedPlugins] = *c.SyncedPlugins
	}
	if c.Connectors != nil {
		e.LimitsConnectors = true
		e.ConnectorsAllowed = slices.Sorted(slices.Values(*c.Connectors))
	}
}

// connectorDiffs are the connectors of the profile's account that its
// config does not allow and its settings (have) do not deny yet: a
// session there gets them. Each is one added on claude.ai since the last
// apply, or one apply could not learn of. With what Claude Code reports,
// a connector the config allows and the account does not have is noted.
func connectorDiffs(e *Expected, have map[string]any) []Difference {
	if !e.LimitsConnectors {
		return nil
	}
	var out []Difference
	denied := DeniedConnectors(have)
	for _, name := range e.AccountConnectors {
		if !slices.Contains(e.ConnectorsAllowed, name) && !slices.Contains(denied, name) {
			out = append(out, Difference{Kind: KindConnector, Key: name,
				What: "not allowed by the config, and not denied: a session gets it (new on claude.ai since the last apply?)"})
		}
	}
	if e.ReportedConnectors {
		for _, name := range e.ConnectorsAllowed {
			if !slices.Contains(e.AccountConnectors, name) && !slices.Contains(denied, name) {
				out = append(out, Difference{Kind: KindUnknownConnector, Key: name,
					What: "allowed by the config, and the account has no connector by that name"})
			}
		}
	}
	return out
}

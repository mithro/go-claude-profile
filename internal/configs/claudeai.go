package configs

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"path/filepath"
	"regexp"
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

var (
	// escapes are the terminal's colour and title sequences.
	escapes = regexp.MustCompile("\x1b\\[[0-9;?]*[ -/]*[@-~]|\x1b\\][^\x07\x1b]*(?:\x07|\x1b\\\\)|\x1b[@-_]")
	// serverLine is a line of `claude mcp list` about one server:
	// "NAME: TARGET - STATUS".
	serverLine = regexp.MustCompile(`^\S.*?: .+ - .*$`)
	// connectorLine is one about a claude.ai connector, whose target is
	// a URL: the name is everything before the ": " in front of it, so a
	// name may hold ": " and " - " itself.
	connectorLine = regexp.MustCompile(`^claude\.ai (.+?): [A-Za-z][A-Za-z0-9+.-]*://\S*(?: \([A-Za-z]+\))? - .*$`)
)

// ParseMCPList is the claude.ai connectors in what `claude mcp list`
// prints, by name without "claude.ai ", sorted, and not nil: its lines
// "claude.ai NAME: URL - STATUS". A connector the settings deny is not
// among them. An answer that cannot be read is an error, never "none":
// nothing printed, no line about any server and no "No MCP servers
// configured", a "claude.ai" line of another shape, or Claude Code saying
// that claude.ai connectors are disabled (another auth source is set).
func ParseMCPList(out string) ([]string, error) {
	names := []string{}
	servers, none := 0, false
	for _, line := range strings.Split(escapes.ReplaceAllString(out, ""), "\n") {
		line = strings.TrimSpace(line)
		lower := strings.ToLower(line)
		switch {
		case strings.Contains(lower, "claude.ai connectors are disabled"):
			return nil, fmt.Errorf("Claude Code says: %s", line)
		case strings.HasPrefix(lower, "no mcp servers configured"):
			none = true
		case strings.HasPrefix(line, config.ConnectorPrefix):
			m := connectorLine.FindStringSubmatch(line)
			if m == nil {
				return nil, fmt.Errorf("a line of claude mcp list that is not \"claude.ai NAME: URL - STATUS\": %q", line)
			}
			names = append(names, m[1])
			servers++
		case serverLine.MatchString(line):
			servers++
		}
	}
	if servers == 0 && !none {
		return nil, errors.New("claude mcp list listed no server, and did not say there is none")
	}
	slices.Sort(names)
	return slices.Compact(names), nil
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
// when Claude Code could not be asked, and not nil, empty, when it
// reports none). When e's config names the connectors its profiles get,
// settings.json's deniedMcpServers is, in this order:
//
//   - the entries the base and the config's settings give, as they are;
//   - the profile's own entries that are not a claude.ai connector's
//     (another server's, a URL's, anything else), which are not lost;
//   - one entry for every other connector the profile is known to have
//     that the config does not allow (compared without case): those
//     reported, those Claude Code has connected to there
//     (SeenConnectors), and those its settings.json already denies. A
//     connector denied once is therefore still denied when Claude Code no
//     longer reports it, which it does not do for a denied one. Each is
//     named as Claude Code names it.
//
// A config that names no connectors gives e itself.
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
	known := slices.Concat(account, DeniedConnectors(have))
	slices.Sort(known)
	known = slices.Compact(known)

	out := *e
	out.Settings = maps.Clone(e.Settings)
	out.AccountConnectors = account
	out.ReportedConnectors = reported != nil
	list, _ := e.Settings[keyDenied].([]any)
	list = slices.Clone(list)
	given := DeniedConnectors(e.Settings)
	own, _ := have[keyDenied].([]any)
	for _, entry := range own {
		if connectorEntry(entry) || slices.ContainsFunc(list, func(v any) bool { return Equal(v, entry) }) {
			continue
		}
		list = append(list, entry)
	}
	for _, name := range known {
		if containsFold(e.ConnectorsAllowed, name) || slices.Contains(given, name) {
			continue
		}
		list = append(list, map[string]any{"serverName": config.ConnectorPrefix + name})
	}
	if len(list) > 0 {
		out.Settings[keyDenied] = list
	}
	return &out, nil
}

// connectorEntry reports whether an entry of deniedMcpServers is a
// claude.ai connector's, one DeniedConnectors counts: ForProfile works
// those out again.
func connectorEntry(v any) bool {
	entry, _ := v.(map[string]any)
	name, _ := entry["serverName"].(string)
	return strings.HasPrefix(name, config.ConnectorPrefix) && name != config.ConnectorPrefix
}

// containsFold reports whether list holds name, compared without case.
func containsFold(list []string, name string) bool {
	return slices.ContainsFunc(list, func(s string) bool { return strings.EqualFold(s, name) })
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
		if !containsFold(e.ConnectorsAllowed, name) && !slices.Contains(denied, name) {
			out = append(out, Difference{Kind: KindConnector, Key: name,
				What: "not allowed by the config, and not denied: a session gets it (new on claude.ai since the last apply?)"})
		}
	}
	if e.ReportedConnectors {
		for _, name := range e.ConnectorsAllowed {
			if !containsFold(e.AccountConnectors, name) && !containsFold(denied, name) {
				out = append(out, Difference{Kind: KindUnknownConnector, Key: name,
					What: "allowed by the config, and the account has no connector by that name"})
			}
		}
	}
	return out
}

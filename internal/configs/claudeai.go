package configs

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/mithro/go-claude-profile/internal/config"
	"github.com/mithro/go-claude-profile/internal/layers"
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
// settings.json's deniedMcpServers has, beside what the listed files give
// for it, one entry for every other connector the profile is known to have
// that the config does not allow (compared without case): those reported,
// those Claude Code has connected to there (SeenConnectors), and those its
// settings.json already denies. A connector denied once is therefore still
// denied when Claude Code no longer reports it, which it does not do for a
// denied one. Each is named as Claude Code names it.
//
// A config that names no connectors gives e itself. A listed file that says
// there must be no deniedMcpServers contradicts one that does, and is an
// error.
func (e *Expected) ForProfile(dir Dir, reported []string) (*Expected, error) {
	if !e.LimitsConnectors {
		return e, nil
	}
	if v, ok := e.Settings.Values[keyDenied]; ok && v == nil {
		return nil, fmt.Errorf("%s gives %s as null (it must be absent), but the claude_ai of config %s names connectors, which needs that key: take one of the two out",
			e.Settings.Source([]string{keyDenied}), keyDenied, e.Config)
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
	out.AccountConnectors = account
	out.ReportedConnectors = reported != nil
	given := DeniedConnectors(e.Settings.Values)
	var list []any
	for _, name := range known {
		if containsFold(e.ConnectorsAllowed, name) || slices.Contains(given, name) {
			continue
		}
		list = append(list, map[string]any{"serverName": config.ConnectorPrefix + name})
	}
	if len(list) > 0 {
		out.Settings, err = e.Settings.With(layers.Layer{Name: claudeAILayer(e.Config), Values: map[string]any{keyDenied: list}})
		if err != nil {
			return nil, err
		}
	}
	return &out, nil
}

// claudeAILayer is what a value that a config's claude_ai gives is said to
// come from.
func claudeAILayer(name string) string { return "config " + name + ": claude_ai" }

// deniedButAllowed is the connectors that settings (a settings.json object)
// denies and the config allows, by name. One that a listed file denies is
// not among them: the file has the last word. These entries are the one part
// of a set that a profile may not have more of than it should.
func (e *Expected) deniedButAllowed(settings map[string]any) []string {
	if !e.LimitsConnectors {
		return nil
	}
	given := DeniedConnectors(e.Settings.Values)
	return slices.DeleteFunc(DeniedConnectors(settings), func(name string) bool {
		return !containsFold(e.ConnectorsAllowed, name) || slices.Contains(given, name)
	})
}

// allowDenied takes the entries of deniedButAllowed out of settings, and
// reports whether there were any. The list there was is not changed.
func (e *Expected) allowDenied(settings map[string]any) bool {
	names := e.deniedButAllowed(settings)
	if len(names) == 0 {
		return false
	}
	var list []any
	for _, v := range settings[keyDenied].([]any) {
		entry, _ := v.(map[string]any)
		s, _ := entry["serverName"].(string)
		if name, ok := strings.CutPrefix(s, config.ConnectorPrefix); !ok || !slices.Contains(names, name) {
			list = append(list, v)
		}
	}
	if len(list) > 0 {
		settings[keyDenied] = list
	} else {
		delete(settings, keyDenied)
	}
	return true
}

// containsFold reports whether list holds name, compared without case.
func containsFold(list []string, name string) bool {
	return slices.ContainsFunc(list, func(s string) bool { return strings.EqualFold(s, name) })
}

// limitConnectors takes the connectors a config's claude_ai names.
func (e *Expected) limitConnectors(c *config.ClaudeAI) {
	if c != nil && c.Connectors != nil {
		e.LimitsConnectors = true
		e.ConnectorsAllowed = slices.Sorted(slices.Values(*c.Connectors))
	}
}

// notDenied is what is wrong with a connector the profile gets and should
// not.
const notDenied = "not allowed by the config, and not denied: a session gets it (new on claude.ai since the last apply?)"

// connectorDiffs are the connectors of the profile's account that its
// config does not allow and its settings (have) do not deny yet: a
// session there gets them. Each is one added on claude.ai since the last
// apply, or one apply could not learn of. Then those the config allows and
// they deny all the same. With what Claude Code reports, a connector the
// config allows and the account does not have is noted.
func connectorDiffs(e *Expected, have map[string]any) []Difference {
	if !e.LimitsConnectors {
		return nil
	}
	var out []Difference
	denied := DeniedConnectors(have)
	for _, name := range e.AccountConnectors {
		if !containsFold(e.ConnectorsAllowed, name) && !slices.Contains(denied, name) {
			out = append(out, Difference{Kind: KindConnector, Key: name, What: notDenied})
		}
	}
	for _, name := range e.deniedButAllowed(have) {
		out = append(out, Difference{Kind: KindConnector, Key: name, What: "denied, and the config allows it"})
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

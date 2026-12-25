package layers

import (
	"encoding/json"
	"errors"
	"maps"
	"slices"
)

// stateKeys are keys of .claude.json that no file may name, whatever their
// value: what Claude Code records for itself, and the first-run marks,
// which are derived and not declared.
var stateKeys = []string{
	"projects",
	"oauthAccount",
	"userID",
	"hasCompletedOnboarding",
	"lastOnboardingVersion",
}

// CheckGlobal says whether a .claude.json layer may hold what it does:
// mcpServers (an object of objects or nulls), and any other top-level key
// whose value is a string, a number, a boolean or null. The error names the
// first key refused, and why.
func CheckGlobal(values map[string]any) error {
	for _, name := range slices.Sorted(maps.Keys(values)) {
		path := []string{name}
		if slices.Contains(stateKeys, name) {
			return refused(path, "is Claude Code's own state, and is never managed")
		}
		if name == "mcpServers" {
			if err := checkServers(values[name]); err != nil {
				return err
			}
			continue
		}
		switch values[name].(type) {
		case nil, string, json.Number, bool:
		default:
			return refused(path, "of the objects and lists only mcpServers is managed")
		}
	}
	return nil
}

// checkServers checks the value of mcpServers.
func checkServers(value any) error {
	servers, ok := value.(map[string]any)
	if !ok {
		return refused([]string{"mcpServers"}, "not an object")
	}
	for _, name := range slices.Sorted(maps.Keys(servers)) {
		switch servers[name].(type) {
		case nil, map[string]any:
		default:
			return refused([]string{"mcpServers", name}, "not an object or null")
		}
	}
	return nil
}

func refused(path []string, why string) error {
	return errors.New(Key(path) + ": " + why)
}

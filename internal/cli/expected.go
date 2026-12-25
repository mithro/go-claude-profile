package cli

import (
	"encoding/json"
	"slices"

	"github.com/mithro/go-claude-profile/internal/layers"
)

// notShown stands for a value that may be a token.
const notShown = "(not shown)"

// showExpected prints what the profile called name is managed to have in the
// file of the kind, as one JSON object, without any value that may be a
// token.
func showExpected(d Deps, w *world, name string, kind layers.Kind) int {
	e, err := w.resolveFor(name, "")
	if err != nil {
		return fail(d, err)
	}
	m := e.Settings
	if kind == layers.Global {
		m = e.Global
	}
	enc := json.NewEncoder(d.Stdout)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(redactObject(kind, nil, m.Values)); err != nil {
		return fail(d, err)
	}
	return exitOK
}

// redactObject is a copy of the managed object at path with no value that
// layers.Secret tells of.
func redactObject(kind layers.Kind, path []string, object map[string]any) map[string]any {
	out := map[string]any{}
	for name, v := range object {
		out[name] = redact(kind, append(slices.Clip(path), name), v)
	}
	return out
}

// redact is the managed value at path as it may be shown. null, which means
// that the key must be absent, says nothing and stays. Of a secret env or
// mcpServers the names of the entries are shown; any other secret value is
// not shown at all, as the names in it may be secret too.
func redact(kind layers.Kind, path []string, v any) any {
	if v == nil {
		return nil
	}
	object, isObject := v.(map[string]any)
	if !layers.Secret(kind, path) {
		if isObject {
			return redactObject(kind, path, object)
		}
		return v
	}
	if isObject && len(path) == 1 && (path[0] == "env" || path[0] == "mcpServers") {
		return redactObject(kind, path, object)
	}
	return notShown
}

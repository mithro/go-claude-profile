package configs

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// SyncedMarketplace is the marketplace of the plugins Claude Code syncs
// from the claude.ai account (NAME@synced): the config's claude_ai
// governs them, never exact.
const SyncedMarketplace = "synced"

// ExtraPlugin is a plugin installed at user scope that an exact config
// does not give.
type ExtraPlugin struct {
	ID, Marketplace string
	// Directory is set for a plugin installed from Claude Code's plugin
	// directory: an install of it has a directoryRepositoryKey, or
	// plugins/plugin-directory-bindings.json binds its name. Claude Code
	// keeps records of its own for those, so apply leaves them alone.
	Directory bool
	// KnownMarketplace is set when its marketplace is in the profile's
	// plugins/known_marketplaces.json: then `claude plugin install ID`
	// puts it back.
	KnownMarketplace bool
}

// ExtraPlugins is the plugins, by ID, installed at user scope in the
// profile in dir that the config does not give. The config gives the
// plugins it switches on and every plugin those depend on, directly or
// through another (the dependencies and optionalDependencies of each
// one's installed .claude-plugin/plugin.json). A plugin installed only for
// a project (scope project or local) is not counted, nor one synced from
// the claude.ai account.
func ExtraPlugins(e *Expected, dir string) ([]ExtraPlugin, error) {
	store, err := installs(dir)
	if err != nil {
		return nil, err
	}
	given := map[string]bool{}
	for _, p := range e.Plugins {
		given[p.ID] = true
	}
	if err := withDependencies(given, store); err != nil {
		return nil, err
	}
	bindings, err := directoryBindings(dir)
	if err != nil {
		return nil, err
	}
	known, err := Marketplaces(dir)
	if err != nil {
		return nil, err
	}
	var out []ExtraPlugin
	for _, id := range slices.Sorted(maps.Keys(store)) {
		_, market, _ := strings.Cut(id, "@")
		if market == SyncedMarketplace || given[id] {
			continue
		}
		user, directory := false, bindings[id]
		for _, raw := range store[id] {
			in := readInstall(raw)
			if in.scope == "user" {
				user = true
				directory = directory || in.directory
			}
		}
		if user {
			out = append(out, ExtraPlugin{ID: id, Marketplace: market, Directory: directory, KnownMarketplace: known[market]})
		}
	}
	return out, nil
}

// install is what an exact config reads of one entry of
// installed_plugins.json. An entry of another shape reads as none of it.
type install struct {
	scope, path string
	directory   bool
}

func readInstall(raw json.RawMessage) install {
	var fields map[string]any
	if json.Unmarshal(raw, &fields) != nil {
		return install{}
	}
	str := func(key string) string { v, _ := fields[key].(string); return v }
	return install{scope: str("scope"), path: str("installPath"), directory: str("directoryRepositoryKey") != ""}
}

// withDependencies adds to given every installed plugin a given one
// depends on, directly or through another. A bare name is resolved
// against the declaring plugin's own marketplace, as Claude Code does. A
// plugin with no plugin.json declares none; one that cannot be read is an
// error, for its dependencies cannot be told apart from extras.
func withDependencies(given map[string]bool, store map[string][]json.RawMessage) error {
	queue := slices.Sorted(maps.Keys(given))
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		_, market, _ := strings.Cut(id, "@")
		for _, raw := range store[id] {
			in := readInstall(raw)
			if in.path == "" || !filepath.IsAbs(in.path) {
				continue
			}
			deps, err := manifestDependencies(filepath.Join(in.path, ".claude-plugin", "plugin.json"))
			if err != nil {
				return fmt.Errorf("plugin %s: what it depends on cannot be read: %w", id, err)
			}
			for _, dep := range deps {
				if !strings.Contains(dep, "@") {
					dep += "@" + market
				}
				if !given[dep] {
					given[dep] = true
					queue = append(queue, dep)
				}
			}
		}
	}
	return nil
}

// manifestDependencies is the plugins a plugin.json says the plugin needs:
// its dependencies and optionalDependencies, each "name",
// "name@marketplace" or an object with a name. No file is none.
func manifestDependencies(path string) ([]string, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var manifest struct {
		Dependencies         []json.RawMessage `json:"dependencies"`
		OptionalDependencies []json.RawMessage `json:"optionalDependencies"`
	}
	if err := json.Unmarshal(data, &manifest); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	var out []string
	for _, raw := range append(manifest.Dependencies, manifest.OptionalDependencies...) {
		var name string
		if json.Unmarshal(raw, &name) != nil {
			var obj struct {
				Name string `json:"name"`
			}
			if json.Unmarshal(raw, &obj) != nil {
				continue
			}
			name = obj.Name
		}
		if name != "" {
			out = append(out, name)
		}
	}
	return out, nil
}

// directoryBindings is the plugins plugins/plugin-directory-bindings.json
// binds to the plugin directory. No file is none; one that cannot be read
// is an error.
func directoryBindings(dir string) (map[string]bool, error) {
	v, err := readObject(filepath.Join(dir, "plugins", "plugin-directory-bindings.json"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	out := map[string]bool{}
	bindings, _ := v["bindings"].(map[string]any)
	for id := range bindings {
		out[id] = true
	}
	return out, nil
}

// MCPKeptFile is the file of the profile apply keeps the definitions of
// the MCP servers it removes in, so that one can be put back.
const MCPKeptFile = "mcp-servers.before-apply.json"

// KeepMCP adds the definitions of servers to the profile's MCPKeptFile
// ({"mcpServers": {NAME: definition}}), written 0600 through a temporary
// file: a definition can hold a token. A server already kept there under
// the same name is replaced. A file of that name that is a link, or not
// a JSON object, is not written to. It gives the file's path.
func KeepMCP(dir string, servers map[string]any) (string, error) {
	path := filepath.Join(dir, MCPKeptFile)
	if fi, err := os.Lstat(path); err == nil && !fi.Mode().IsRegular() {
		return path, fmt.Errorf("%s is not a file of the profile's own: nothing is kept in it", path)
	}
	kept, err := readObject(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return path, err
	}
	if kept == nil {
		kept = map[string]any{}
	}
	all, ok := kept["mcpServers"].(map[string]any)
	if !ok {
		all = map[string]any{}
	}
	maps.Copy(all, servers)
	kept["mcpServers"] = all
	tmp, err := os.CreateTemp(dir, MCPKeptFile+".*")
	if err != nil {
		return path, err
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return path, err
	}
	if _, err := tmp.Write(pretty(kept)); err != nil {
		tmp.Close()
		return path, err
	}
	if err := tmp.Close(); err != nil {
		return path, err
	}
	return path, os.Rename(tmp.Name(), path)
}

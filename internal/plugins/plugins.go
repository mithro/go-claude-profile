// Package plugins reads what Claude Code records about a profile's plugins
// (plugins/installed_plugins.json, plugins/known_marketplaces.json and each
// marketplace's .claude-plugin/marketplace.json) and compares an installed
// plugin's copy with its marketplace's. It runs no program and changes
// nothing: claude-profile's plugins update does the updating, through
// Claude Code's own commands.
package plugins

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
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
)

// Synced is the marketplace name Claude Code gives the plugins it syncs
// from the claude.ai account (NAME@synced). It updates them itself.
const Synced = "synced"

// Install is one entry of installed_plugins.json: a plugin installed in
// one scope.
type Install struct {
	// ID is NAME@MARKETPLACE.
	ID, Name, Marketplace string
	// Scope is user, project, local or managed. ProjectPath is the
	// project's directory for project and local.
	Scope       string `json:"scope"`
	ProjectPath string `json:"projectPath"`
	// InstallPath is the copy sessions load: plugins/cache/MARKETPLACE/
	// NAME/VERSION.
	InstallPath string `json:"installPath"`
	Version     string `json:"version"`
	// GitCommitSha is the commit the copy was made from: the marketplace's
	// for a plugin inside it, the plugin's own repository's for one with a
	// source of its own.
	GitCommitSha string `json:"gitCommitSha"`
}

// StorePath is installed_plugins.json in the profile directory dir.
func StorePath(dir string) string {
	return filepath.Join(dir, "plugins", "installed_plugins.json")
}

// Installed is every entry of the profile's installed_plugins.json, by ID
// and then scope. A profile with no such file has none.
func Installed(dir string) ([]Install, error) {
	path := StorePath(dir)
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var store struct {
		Plugins map[string][]Install `json:"plugins"`
	}
	if err := json.Unmarshal(data, &store); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	var out []Install
	for _, id := range slices.Sorted(maps.Keys(store.Plugins)) {
		name, market := SplitID(id)
		for _, in := range store.Plugins[id] {
			in.ID, in.Name, in.Marketplace = id, name, market
			out = append(out, in)
		}
	}
	return out, nil
}

// SplitID splits NAME@MARKETPLACE at its last @.
func SplitID(id string) (name, marketplace string) {
	if i := strings.LastIndexByte(id, '@'); i >= 0 {
		return id[:i], id[i+1:]
	}
	return id, ""
}

// Find is the entry of id in scope among ins.
func Find(ins []Install, id, scope string) (Install, bool) {
	for _, in := range ins {
		if in.ID == id && in.Scope == scope {
			return in, true
		}
	}
	return Install{}, false
}

// Verdict is how an installed copy compares with its marketplace's.
type Verdict int

const (
	// Unknown: there is nothing on disk to compare it with (Why says why).
	Unknown Verdict = iota
	// Same: the copy is the marketplace's.
	Same
	// Differs: the marketplace's copy has changed since this one was made.
	Differs
	// NotOffered: its marketplace's clone is there and no longer lists it,
	// so claude plugin update cannot update it either. (A marketplace not
	// in known_marketplaces.json is Unknown: Claude Code resolves some,
	// such as anthropic-plugin-directory, without it.)
	NotOffered
)

// Comparison is what Compare found.
type Comparison struct {
	Verdict Verdict
	// Why says why the copy could not be compared, or how it differs.
	Why string
	// Version is the version the marketplace gives the plugin, "" if it
	// gives none.
	Version string
	// Offered names what the marketplace offers for the plugin: a digest
	// of its files, or the commit it pins. It is "" when Verdict is
	// Unknown, and changes whenever what the marketplace offers does.
	Offered string
}

// ignored are the names, at any depth, left out of a comparison: what a
// git checkout, Python and Claude Code itself (.in_use, .orphaned_at) add
// beside a plugin's files.
var ignored = map[string]bool{".git": true, "__pycache__": true, ".in_use": true, ".orphaned_at": true}

// Compare compares the copy in installs with the marketplace's, in the
// profile directory dir, as the marketplace was last fetched:
//   - a plugin whose source is a directory of the marketplace: its files,
//     by name and content (ignored left out);
//   - one whose source is a repository of its own pinned to a commit (sha):
//     that commit with the one the copy was made from;
//   - any other (a repository followed at its branch, a package): Unknown,
//     since what it would get is not on disk.
func Compare(dir string, in Install) (Comparison, error) {
	loc, entry, root, why, offered := marketEntry(dir, in)
	if !offered {
		return Comparison{Verdict: NotOffered, Why: why}, nil
	}
	if why != "" {
		return Comparison{Why: why}, nil
	}
	c := Comparison{Version: entry.Version}
	switch src := entry.Source.(type) {
	case string:
		pluginDir := filepath.Join(loc, root, src)
		if rel, err := filepath.Rel(loc, pluginDir); err != nil || rel == ".." || strings.HasPrefix(rel, "../") {
			c.Why = fmt.Sprintf("its source %q is outside the marketplace", src)
			return c, nil
		}
		if v := manifestVersion(pluginDir); v != "" {
			c.Version = v
		}
		if in.InstallPath == "" {
			c.Why = "installed_plugins.json gives no installPath"
			return c, nil
		}
		want, err := tree(pluginDir)
		if errors.Is(err, fs.ErrNotExist) {
			c.Why = fmt.Sprintf("its source %q is missing from the marketplace's clone", src)
			return c, nil
		}
		if err != nil {
			return c, err
		}
		c.Offered = digest(want)
		have, err := tree(in.InstallPath)
		if errors.Is(err, fs.ErrNotExist) {
			c.Verdict, c.Why = Differs, in.InstallPath+" is missing"
			return c, nil
		}
		if err != nil {
			return c, err
		}
		c.Verdict, c.Why = compareTrees(have, want)
		return c, nil
	case map[string]any:
		kind, _ := src["source"].(string)
		sha, _ := src["sha"].(string)
		switch {
		case sha == "":
			c.Why = fmt.Sprintf("its source (%s) is outside the marketplace and names no commit", kindOr(kind))
		case in.GitCommitSha == "":
			c.Why = "installed_plugins.json gives no gitCommitSha to compare"
		case strings.EqualFold(sha, in.GitCommitSha):
			c.Verdict, c.Offered = Same, "commit "+strings.ToLower(sha)
		default:
			c.Verdict, c.Offered = Differs, "commit "+strings.ToLower(sha)
			c.Why = fmt.Sprintf("the marketplace pins commit %s, the copy is of %s", short(sha), short(in.GitCommitSha))
		}
		return c, nil
	}
	c.Why = "the marketplace gives it no source this can read"
	return c, nil
}

// digest is one SHA-256 over a tree: each path with its content's sum.
func digest(t map[string]string) string {
	h := sha256.New()
	for _, p := range slices.Sorted(maps.Keys(t)) {
		fmt.Fprintf(h, "%s\x00%s\n", p, t[p])
	}
	return "files " + hex.EncodeToString(h.Sum(nil))
}

func kindOr(kind string) string {
	if kind == "" {
		return "of no known kind"
	}
	return kind
}

func short(sha string) string {
	if len(sha) > 12 {
		return sha[:12]
	}
	return sha
}

type marketplaceEntry struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	Source  any    `json:"source"`
}

// marketEntry finds in's entry in its marketplace's clone: the clone's
// directory, the entry, and the marketplace's pluginRoot, or why not.
// offered is false when the marketplace is not known or does not list the
// plugin: what neither this nor Claude Code can update from.
func marketEntry(dir string, in Install) (loc string, entry marketplaceEntry, root, why string, offered bool) {
	data, err := os.ReadFile(filepath.Join(dir, "plugins", "known_marketplaces.json"))
	if err != nil {
		return "", entry, "", "known_marketplaces.json cannot be read", true
	}
	var known map[string]struct {
		InstallLocation string `json:"installLocation"`
	}
	if json.Unmarshal(data, &known) != nil {
		return "", entry, "", "known_marketplaces.json does not parse", true
	}
	m, ok := known[in.Marketplace]
	if !ok {
		return "", entry, "", "its marketplace " + in.Marketplace + " is not in known_marketplaces.json", true
	}
	loc = m.InstallLocation
	if loc == "" {
		loc = filepath.Join(dir, "plugins", "marketplaces", in.Marketplace)
	}
	data, err = os.ReadFile(filepath.Join(loc, ".claude-plugin", "marketplace.json"))
	if err != nil {
		return "", entry, "", "its marketplace has no .claude-plugin/marketplace.json on disk", true
	}
	var manifest struct {
		Metadata struct {
			PluginRoot string `json:"pluginRoot"`
		} `json:"metadata"`
		Plugins []marketplaceEntry `json:"plugins"`
	}
	if json.Unmarshal(data, &manifest) != nil {
		return "", entry, "", "its marketplace's marketplace.json does not parse", true
	}
	for _, e := range manifest.Plugins {
		if e.Name == in.Name {
			return loc, e, manifest.Metadata.PluginRoot, "", true
		}
	}
	return "", entry, "", "its marketplace no longer lists it", false
}

// manifestVersion is the version in a plugin's own .claude-plugin/
// plugin.json, "" if none.
func manifestVersion(pluginDir string) string {
	data, err := os.ReadFile(filepath.Join(pluginDir, ".claude-plugin", "plugin.json"))
	if err != nil {
		return ""
	}
	var m struct {
		Version string `json:"version"`
	}
	json.Unmarshal(data, &m)
	return m.Version
}

// tree is every file and link under root, by path relative to it: a
// file's SHA-256, a link's target.
func tree(root string) (map[string]string, error) {
	// A root that is a link is walked as the directory it leads to.
	root, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil, err
	}
	if fi, err := os.Stat(root); err != nil {
		return nil, err
	} else if !fi.IsDir() {
		return nil, fmt.Errorf("%s is not a directory", root)
	}
	out := map[string]string{}
	err = filepath.WalkDir(root, func(path string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if path == root {
			return nil
		}
		if ignored[e.Name()] {
			if e.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		rel, _ := filepath.Rel(root, path)
		switch {
		case e.Type()&fs.ModeSymlink != 0:
			target, err := os.Readlink(path)
			if err != nil {
				return err
			}
			out[rel] = "link " + target
		case e.Type().IsRegular():
			sum, err := hashFile(path)
			if err != nil {
				return err
			}
			out[rel] = sum
		}
		return nil
	})
	return out, err
}

func hashFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// compareTrees says whether have is want, and if not, how (a few paths).
func compareTrees(have, want map[string]string) (Verdict, string) {
	var changed, added, gone []string
	for p, sum := range want {
		h, ok := have[p]
		switch {
		case !ok:
			added = append(added, p)
		case h != sum:
			changed = append(changed, p)
		}
	}
	for p := range have {
		if _, ok := want[p]; !ok {
			gone = append(gone, p)
		}
	}
	if len(changed)+len(added)+len(gone) == 0 {
		return Same, ""
	}
	var b bytes.Buffer
	for _, part := range []struct {
		what  string
		paths []string
	}{{"changed", changed}, {"new", added}, {"removed", gone}} {
		if len(part.paths) == 0 {
			continue
		}
		slices.Sort(part.paths)
		if b.Len() > 0 {
			b.WriteString("; ")
		}
		b.WriteString(part.what + ": " + strings.Join(part.paths[:min(3, len(part.paths))], ", "))
		if n := len(part.paths) - 3; n > 0 {
			fmt.Fprintf(&b, " and %d more", n)
		}
	}
	return Differs, b.String()
}

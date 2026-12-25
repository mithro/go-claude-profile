package config

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

// A null in config.local.json is as if the key were in no file, for every
// key of the configuration but the ones listed here, as the README says.
// (chromes.c is an error both ways here: a profile lists that Chrome.)
func TestNullTakesAKeyAway(t *testing.T) {
	const base = `{
	  "accounts": ["z@example.com"], "claude_path": "/bin/true", "tmp_dir": "~/t", "link_dir": "~/l",
	  "ignore_profiles": ["zz"], "extra_profiles": {"ex": "~/ex"}, "session_limits": {"MemoryMax": "9G"},
	  "default_config": "b",
	  "profiles": {"work": {"account": "work@example.com", "config": "b", "settings_files": ["x"], "global_files": ["y"],
	    "claude_md": "z", "slice_limits": {"MemoryMax": "9G"}, "session_limits": {"MemoryMax": "7G"}, "chromes": ["c"]}},
	  "configs": {"b": {"plugins": ["a@m"], "links": {"skills/q": "~/q"}, "account": "work@example.com", "exact": true,
	    "trusted_folders": ["~/tf"], "claude_ai": {"connectors": ["Gmail"]}}},
	  "chromes": {"c": {"account": "work@example.com", "purpose": "pp", "hosts": ["x.example.com"], "home": "https://x.example.com/",
	    "color": {"light": "#112233", "dark": "#aabbcc", "xterm": 100}, "cdp": true}},
	  "display": {"mode": "xephyr", "limits": {"MemoryMax": "3G"}, "vnc_display": 77}}`
	// An entry whose name the user chose stays, with nothing in it, which is
	// an error for most; and _comment must be a string.
	not := []string{"_comment", "session_limits.MemoryMax", "profiles.work.slice_limits.MemoryMax",
		"profiles.work.session_limits.MemoryMax", "display.limits.MemoryMax", "configs.b.links.skills/q",
		"extra_profiles.ex", "configs.b", "profiles.work"}

	parse := func(s string) map[string]any {
		var v map[string]any
		if err := json.Unmarshal([]byte(s), &v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	text := func(v any) string {
		data, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	// What the files load as, without the home folder's name (each load has
	// its own), or "an error".
	result := func(files map[string]string) string {
		path, home := configFiles(t, files)
		f, err := Load(path, home)
		if err != nil {
			return "an error"
		}
		f.Dir = ""
		if len(f.Accounts) == 0 {
			f.Accounts = nil
		}
		return strings.ReplaceAll(text(f), home, "~")
	}
	var paths [][]string
	var walk func(v map[string]any, at []string)
	walk = func(v map[string]any, at []string) {
		for k, x := range v {
			p := append(slices.Clone(at), k)
			paths = append(paths, p)
			if obj, ok := x.(map[string]any); ok {
				walk(obj, p)
			}
		}
	}
	walk(parse(base), nil)
	paths = append(paths, []string{"_comment"})
	for _, p := range paths {
		var null any
		for _, k := range slices.Backward(p) {
			null = map[string]any{k: null}
		}
		without := parse(base)
		at := without
		for _, k := range p[:len(p)-1] {
			at = at[k].(map[string]any)
		}
		delete(at, p[len(p)-1])
		got := result(map[string]string{BaseFile: base, LocalFile: text(null)})
		want := result(map[string]string{BaseFile: text(without)})
		name := strings.Join(p, ".")
		if same := got == want; same == slices.Contains(not, name) {
			t.Errorf("%s: null is as no key: %v\nnull:   %s\nno key: %s", name, same, got, want)
		}
	}
}

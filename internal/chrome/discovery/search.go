package discovery

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
)

// searchRoots are directories below the home directory, with how many
// levels below each a user-data-dir may sit. The config home is searched one
// level deep besides: Chrome, Chromium, and anything started with
// --user-data-dir=~/.config/<name>, which includes claude-chrome's own
// chrome-nested-<name> and chrome-purpose-<name>.
var searchRoots = []struct {
	rel   string
	depth int
}{
	{"chrome", 1},
	{".local/share", 4},
	{".local/state", 2},
	{"snap", 4},
	{".var/app", 4},
}

var prune = map[string]bool{"node_modules": true, ".git": true, "Trash": true, "Steam": true}

func isUserDataDir(path string) bool {
	st, err := os.Stat(filepath.Join(path, "Local State"))
	return err == nil && st.Mode().IsRegular()
}

func device(path string) (uint64, bool) {
	fi, err := os.Stat(path)
	if err != nil {
		return 0, false
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, false
	}
	return uint64(st.Dev), true
}

// walk lists the directories holding a Local State at most depth levels
// below root (root itself counts). A symlink to a directory, or a directory
// on another filesystem, is looked at but not entered: that finds a
// relocated user-data-dir without following loops or wandering onto other
// disks. Unreadable directories are passed over: nothing of ours is in them.
func walk(root string, depth int) []string {
	dev, ok := device(root)
	if !ok {
		return nil
	}
	type item struct {
		path  string
		level int
	}
	var found []string
	stack := []item{{root, 0}}
	for len(stack) > 0 {
		it := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if isUserDataDir(it.path) {
			found = append(found, it.path)
			continue // a user-data-dir holds no further user-data-dirs
		}
		if it.level >= depth {
			continue
		}
		entries, err := os.ReadDir(it.path)
		if err != nil {
			continue
		}
		for _, e := range entries {
			p := filepath.Join(it.path, e.Name())
			if prune[e.Name()] {
				continue
			}
			if e.Type()&os.ModeSymlink != 0 {
				if st, err := os.Stat(p); err == nil && st.IsDir() && isUserDataDir(p) {
					found = append(found, p)
				}
				continue
			}
			if !e.IsDir() {
				continue
			}
			if d, ok := device(p); !ok || d != dev {
				if ok && isUserDataDir(p) {
					found = append(found, p)
				}
				continue
			}
			stack = append(stack, item{p, it.level + 1})
		}
	}
	return found
}

// userDataDirs is every directory that looks like a Chrome user-data-dir,
// plus every one a browser is running on, by real path and sorted.
func userDataDirs(r Roots, running map[string]Browser) []string {
	set := map[string]bool{}
	for _, d := range walk(r.ConfigHome, 1) {
		set[realpath(d)] = true
	}
	for _, sr := range searchRoots {
		for _, d := range walk(filepath.Join(r.Home, sr.rel), sr.depth) {
			set[realpath(d)] = true
		}
	}
	for d := range running {
		if !strings.HasPrefix(d, "?") {
			set[d] = true
		}
	}
	out := make([]string, 0, len(set))
	for d := range set {
		out = append(out, d)
	}
	sort.Strings(out)
	return out
}

// Kind is what a user-data-dir is to claude-chrome, from its name:
// "nested" (chrome-nested-<name>, an account Chrome), "purpose"
// (chrome-purpose-<name>), or "user" (anything else), with that <name>.
func Kind(udd string) (kind, name string) {
	base := filepath.Base(udd)
	if n, ok := strings.CutPrefix(base, "chrome-nested-"); ok && n != "" {
		return "nested", n
	}
	if n, ok := strings.CutPrefix(base, "chrome-purpose-"); ok && n != "" {
		return "purpose", n
	}
	return "user", ""
}

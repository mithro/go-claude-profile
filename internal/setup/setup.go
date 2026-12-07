// Package setup installs claude-profile's per-user files other than the
// slice units: the tmpfiles.d rule that ages out the temp directory, and the
// launcher symlinks in the link directory.
package setup

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/mithro/go-claude-profile/internal/managed"
	"github.com/mithro/go-claude-profile/internal/xdg"
)

// TmpfilesName is the tmpfiles.d rule's file name.
const TmpfilesName = "claude-profile.conf"

// TmpfilesDir is the user's tmpfiles.d directory. A relative
// XDG_CONFIG_HOME is ignored (xdg.Dir).
func TmpfilesDir(env map[string]string, home string) string {
	return filepath.Join(xdg.Dir(env, "XDG_CONFIG_HOME", filepath.Join(home, ".config")), "user-tmpfiles.d")
}

// TmpfilesContent creates the temp directory and removes entries in it
// untouched for 14 days.
func TmpfilesContent(tmpDir string) string {
	return managed.Marker + "\nd " + tmpDir + " 0700 - - 14d\n"
}

// LinkResult reports what SyncLinks did, or would do, to each path.
type LinkResult struct {
	Created, Unchanged, Foreign, Removed []string
}

// linkPrefix starts the name of every link SyncLinks makes. A link under
// another name (claude itself, which shadows the real program, or cc) is
// made by hand and is never its own; nor is one named like the tool.
const (
	linkPrefix = "claude-"
	toolName   = "claude-profile"
)

// SyncLinks makes dir/<name> a symlink to self for each name, and removes
// the links of its own that are not among names: those it made for
// something config.json no longer has. A path that exists and is not a
// symlink to self is reported as Foreign and left alone. Nothing is made
// when there is nothing to link.
func SyncLinks(dir, self string, names []string, dryRun bool) (LinkResult, error) {
	var r LinkResult
	for _, n := range names {
		path := filepath.Join(dir, n)
		fi, err := os.Lstat(path)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			if !dryRun {
				if err := os.MkdirAll(dir, 0o755); err != nil {
					return r, err
				}
				if err := os.Symlink(self, path); err != nil {
					return r, err
				}
			}
			r.Created = append(r.Created, path)
		case err != nil:
			return r, err
		case fi.Mode()&fs.ModeSymlink != 0 && pointsAt(path, self):
			r.Unchanged = append(r.Unchanged, path)
		default:
			r.Foreign = append(r.Foreign, path)
		}
	}
	own, err := ownLinks(dir, self)
	if err != nil {
		return r, err
	}
	for _, n := range own {
		if slices.Contains(names, n) {
			continue
		}
		path := filepath.Join(dir, n)
		if !dryRun {
			if err := os.Remove(path); err != nil {
				return r, err
			}
		}
		r.Removed = append(r.Removed, path)
	}
	return r, nil
}

// RemoveLinks removes every link of its own in dir (ownLinks).
func RemoveLinks(dir, self string) ([]string, error) {
	own, err := ownLinks(dir, self)
	if err != nil {
		return nil, err
	}
	var removed []string
	for _, n := range own {
		path := filepath.Join(dir, n)
		if err := os.Remove(path); err != nil {
			return removed, err
		}
		removed = append(removed, path)
	}
	return removed, nil
}

// ownLinks names, sorted, the links in dir that are SyncLinks' own: a
// symlink that leads to self and is named claude-<something>, other than
// the tool's own name. No record is kept of the links made, so this is the
// whole rule: a file, a link to another program, and a link under any
// other name are someone else's. A dir that does not exist has none.
func ownLinks(dir, self string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var own []string
	for _, e := range entries { // ReadDir sorts by name
		n := e.Name()
		if e.Type()&fs.ModeSymlink == 0 || !strings.HasPrefix(n, linkPrefix) || n == toolName {
			continue
		}
		if pointsAt(filepath.Join(dir, n), self) {
			own = append(own, n)
		}
	}
	return own, nil
}

func pointsAt(path, self string) bool {
	r, err := filepath.EvalSymlinks(path)
	return err == nil && r == self
}

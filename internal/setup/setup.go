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

	"github.com/mithro/go-claude-profile/internal/launch"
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

// LinkResult reports what SyncLinks or RemoveLinks did, or would do, to
// each path. Kept are the links of its own that are named after something
// that exists, and are neither made nor removed.
type LinkResult struct {
	Created, Unchanged, Foreign, Kept, Removed []string
}

// linkPrefix starts the name of every link SyncLinks makes. A link under
// another name (claude itself, which shadows the real program, or cc) is
// made by hand and is never its own; nor is one named like the tool
// (launch.IsToolName), under which the program is the tool.
const linkPrefix = "claude-"

// LinkName is the name of the launcher link for a profile or a config
// called name, and whether there is one. There is none where the link
// would have a program's name, under which this program is no launcher
// (every name that starts with claude-profile, which is the tool;
// claude-chrome and claude-chrome-…, which only fail), or the temp
// directory's (claude-tmp, which is no profile's): a profile called chrome
// is started with run --profile.
func LinkName(name string) (string, bool) {
	link := linkPrefix + name
	return link, !launch.IsToolName(link) && !IsChromeName(link) && link != "claude-tmp"
}

// IsChromeName says whether a file called name has claude-chrome's name,
// or a release's name for it (claude-chrome-linux-amd64).
func IsChromeName(name string) bool {
	return name == "claude-chrome" || strings.HasPrefix(name, "claude-chrome-")
}

// SyncLinks makes dir/<name> a symlink to self for each name, making dir
// first when there is a link to make and no dir, and removes
// the links of its own (ownLinks) that are neither among names nor among
// keep: those named after nothing that exists any more. A link of its own
// that is among keep stays as it is and is reported as Kept; a name of
// keep with no such link is not made. A path of names that exists and is
// not a symlink to self is reported as Foreign and left alone. Nothing is
// made when there is nothing to link. With dryRun nothing is changed. An
// error from reading dir comes before anything is made or removed.
func SyncLinks(dir, self string, names, keep []string, dryRun bool) (LinkResult, error) {
	var r LinkResult
	own, err := ownLinks(dir, self)
	if err != nil {
		return r, err
	}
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
	for _, n := range own {
		path := filepath.Join(dir, n)
		switch {
		case slices.Contains(names, n):
		case slices.Contains(keep, n):
			r.Kept = append(r.Kept, path)
		default:
			if !dryRun {
				if err := os.Remove(path); err != nil {
					return r, err
				}
			}
			r.Removed = append(r.Removed, path)
		}
	}
	return r, nil
}

// RemoveLinks removes the links of its own in dir (ownLinks) that are not
// among keep, which stay and are reported as Kept: it is SyncLinks with
// nothing to link.
func RemoveLinks(dir, self string, keep []string, dryRun bool) (LinkResult, error) {
	return SyncLinks(dir, self, nil, keep, dryRun)
}

// ownLinks names, sorted, the links in dir that are SyncLinks' own: a
// symlink that leads to self and is named claude-<something>, other than
// the tool's own names (every name that starts with claude-profile: such
// a link is a working spelling of the tool, and someone's). No record is kept of the links made, so this is the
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
		if e.Type()&fs.ModeSymlink == 0 || !strings.HasPrefix(n, linkPrefix) || launch.IsToolName(n) {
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

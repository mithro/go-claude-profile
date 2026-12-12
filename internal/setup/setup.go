// Package setup installs claude-profile's per-user files other than the
// slice units: the tmpfiles.d rule that ages out the temp directory, and the
// launcher symlinks in the link directory.
package setup

import (
	"errors"
	"fmt"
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

// The systemd user units that run claude-profile plugins update: a timer,
// hourly, and the service it starts. Their names start with
// claude-profile, which no profile's slice can have (every name that
// starts with profile is reserved).
const (
	PluginsUpdateTimer   = "claude-profile-plugins-update.timer"
	PluginsUpdateService = "claude-profile-plugins-update.service"
	// PluginsUpdateGlob matches both.
	PluginsUpdateGlob = "claude-profile-plugins-update.*"
)

// PluginsUpdateUnits are the timer and service, by file name, for the
// program at self. The update runs outside every session, at low priority,
// at most a quarter of an hour; a run missed while the machine was off
// happens when it is next on.
//
// A path that cannot be one word of ExecStart (it holds a newline) is an
// error.
func PluginsUpdateUnits(self string) (map[string]string, error) {
	arg, err := execArg(self)
	if err != nil {
		return nil, err
	}
	return map[string]string{
		PluginsUpdateService: managed.Marker + "\n[Unit]\nDescription=Update the plugins of Claude Code's profiles (claude-profile)\n\n" +
			"[Service]\nType=oneshot\nExecStart=" + arg + " plugins update\nNice=10\nTimeoutStartSec=15min\n",
		PluginsUpdateTimer: managed.Marker + "\n[Unit]\nDescription=Update the plugins of Claude Code's profiles hourly (claude-profile)\n\n" +
			"[Timer]\nOnCalendar=hourly\nPersistent=true\nRandomizedDelaySec=15min\n\n[Install]\nWantedBy=timers.target\n",
	}, nil
}

// execArg writes a path as one word of a unit's ExecStart: % and $
// doubled (systemd would expand a specifier or a variable), and quoted
// when it holds a space, a quote or a backslash. A newline would end the
// line in the unit file: such a path is refused.
func execArg(path string) (string, error) {
	if strings.ContainsAny(path, "\n\r") {
		return "", fmt.Errorf("%q holds a line break, which a unit's ExecStart cannot", path)
	}
	path = strings.NewReplacer("%", "%%", "$", "$$").Replace(path)
	if !strings.ContainsAny(path, " \t\"'\\") {
		return path, nil
	}
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(path) + `"`, nil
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

// CompletionDir is where bash-completion looks for a user's own completion
// files, which it loads by the command's name on its first Tab:
// $BASH_COMPLETION_USER_DIR/completions (the first directory, when it
// lists several), else $XDG_DATA_HOME/bash-completion/completions, else
// ~/.local/share/bash-completion/completions. A relative directory is
// ignored, as bash-completion's own XDG ones are here (xdg.Dir).
func CompletionDir(env map[string]string, home string) string {
	if first, _, _ := strings.Cut(env["BASH_COMPLETION_USER_DIR"], ":"); filepath.IsAbs(first) {
		return filepath.Join(first, "completions")
	}
	return filepath.Join(xdg.Dir(env, "XDG_DATA_HOME", filepath.Join(home, ".local", "share")), "bash-completion", "completions")
}

// CompletionFiles are the completion files for the launcher links, by file
// name (the link's): each loads the script program prints and completes
// the link's name as a launcher.
func CompletionFiles(program string, links []string) map[string]string {
	files := map[string]string{}
	q := shellQuote(program)
	for _, l := range links {
		files[l] = managed.Marker + "\n" +
			"# Tab completion for the launcher " + l + " (claude-profile setup install).\n" +
			"# The claude-profile below answers for it while it is there, else the one on PATH.\n" +
			"[[ -x " + q + " ]] && _claude_launcher_bin=" + q + "\n" +
			"declare -F _claude_launcher_complete >/dev/null ||\n" +
			"    eval \"$(\"${_claude_launcher_bin:-claude-profile}\" completion bash)\"\n" +
			"declare -F _claude_launcher_complete >/dev/null &&\n" +
			"    complete -F _claude_launcher_complete " + shellQuote(l) + "\n"
	}
	return files
}

// shellQuote is s as one word of a shell command.
func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// CompletionGlob matches every completion file of setup's: they are named
// like the links.
const CompletionGlob = linkPrefix + "*"

// SyncCompletions makes dir hold files (managed.Sync), and removes the
// files of its own (they start with managed.Marker) whose names start with
// claude- and are not among them: a launcher's that is gone. With dryRun
// nothing is changed; removed is what would be.
func SyncCompletions(dir string, files map[string]string, dryRun bool) (r managed.Result, removed []string, err error) {
	if r, err = managed.Sync(dir, files, dryRun); err != nil {
		return r, nil, err
	}
	matches, err := filepath.Glob(filepath.Join(dir, CompletionGlob))
	if err != nil {
		return r, nil, err
	}
	for _, m := range matches {
		if _, wanted := files[filepath.Base(m)]; wanted {
			continue
		}
		data, err := os.ReadFile(m)
		if err != nil || !managed.Owned(data) {
			continue
		}
		if !dryRun {
			if err := os.Remove(m); err != nil {
				return r, removed, err
			}
		}
		removed = append(removed, m)
	}
	return r, removed, nil
}

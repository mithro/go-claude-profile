// Package state holds claude-chrome's records: where they live, the state
// file of each Chrome and of the nested display, each Chrome's metadata,
// the grants that let a session drive a Chrome, and the start lock.
//
// The files, their directories and their formats are the Python
// nested_chrome.py's, so Chromes, displays and grants it made carry over.
package state

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"

	"github.com/mithro/go-claude-profile/internal/usage"
	"github.com/mithro/go-claude-profile/internal/xdg"
)

// RuntimeEnv overrides $XDG_RUNTIME_DIR for claude-chrome's own records
// only; systemd still uses the real one. Tests use it, and anything else
// that must stay away from the real sessions' records. It is not read as
// the XDG variables are: a value that is not an absolute path is an error
// (NewPaths), because ignoring it would put the caller on the very records
// it asked not to touch.
const RuntimeEnv = "CLAUDE_CHROME_RUNTIME_DIR"

// Paths are the directories claude-chrome uses.
type Paths struct {
	Home       string // $HOME
	ConfigHome string // $XDG_CONFIG_HOME or ~/.config
	CacheHome  string // $XDG_CACHE_HOME or ~/.cache
	DataHome   string // $XDG_DATA_HOME or ~/.local/share
	Runtime    string // RuntimeEnv, else $XDG_RUNTIME_DIR, else ~/.cache
}

// NewPaths derives the directories from an environment. An XDG variable
// that holds a relative path is ignored (xdg.Dir): the records are the same
// ones from whatever directory claude-chrome, its hook and the unit that
// closes a Chrome are run in. A RuntimeEnv that is set and not an absolute
// path is a usage error, and there are no Paths. NewPaths is the only
// reader of RuntimeEnv and the only maker of Paths outside the tests, so
// no command works on records without this check.
func NewPaths(env map[string]string) (Paths, error) {
	home := env["HOME"]
	p := Paths{
		Home:       home,
		ConfigHome: xdg.Dir(env, "XDG_CONFIG_HOME", filepath.Join(home, ".config")),
		CacheHome:  xdg.Dir(env, "XDG_CACHE_HOME", filepath.Join(home, ".cache")),
		DataHome:   xdg.Dir(env, "XDG_DATA_HOME", filepath.Join(home, ".local", "share")),
	}
	p.Runtime = xdg.Dir(env, "XDG_RUNTIME_DIR", filepath.Join(home, ".cache"))
	if over := env[RuntimeEnv]; over != "" {
		if !filepath.IsAbs(over) {
			return Paths{}, usage.Errorf("%s=%q is not an absolute path: it must be one, or not set "+
				"(it keeps the records out of XDG_RUNTIME_DIR, so it is not ignored as a relative XDG variable is)", RuntimeEnv, over)
		}
		p.Runtime = over
	}
	return p, nil
}

// DisplayDir holds the nested display's state, logs and the start lock.
func (p Paths) DisplayDir() string { return filepath.Join(p.Runtime, "nested-chrome") }

// GrantsDir holds one grant per session.
func (p Paths) GrantsDir() string { return filepath.Join(p.Runtime, "nested-chrome-sessions") }

// BusDir holds each Chrome's filtered session-bus socket.
func (p Paths) BusDir() string { return filepath.Join(p.Runtime, "claude-chrome") }

// ThemesDir holds the generated theme extensions.
func (p Paths) ThemesDir() string { return filepath.Join(p.DataHome, "claude-chrome", "themes") }

// UserChromeDir is the user's own Chrome.
func (p Paths) UserChromeDir() string { return filepath.Join(p.ConfigHome, "google-chrome") }

// CacheDir is where Chrome keeps the disk cache of a user-data-dir under
// the config home: the same relative path under the cache home
// (--disk-cache-dir does not stop that); "" for a directory elsewhere.
func (p Paths) CacheDir(udd string) string {
	rel, err := filepath.Rel(p.ConfigHome, udd)
	if err != nil || rel == ".." || filepath.IsAbs(rel) || len(rel) >= 3 && rel[:3] == "../" {
		return ""
	}
	return filepath.Join(p.CacheHome, rel)
}

// MkPrivateDir makes dir (and its parents) with mode 0700 for the last
// part.
func MkPrivateDir(dir string) error {
	if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
		return err
	}
	if err := os.Mkdir(dir, 0o700); err != nil && !os.IsExist(err) {
		return err
	}
	// One made before (by an older version, or someone else) is tightened.
	fi, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !fi.IsDir() {
		return fmt.Errorf("%s is not a directory", dir)
	}
	if fi.Mode().Perm() != 0o700 {
		return os.Chmod(dir, 0o700)
	}
	return nil
}

// Lock is the start lock: one start, stop or adopt at a time, so that two
// sessions starting together share one display and one Chrome.
type Lock struct{ f *os.File }

// TakeLock waits for the start lock.
func (p Paths) TakeLock() (*Lock, error) {
	if err := MkPrivateDir(p.DisplayDir()); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(p.DisplayDir(), "lock"), os.O_CREATE|os.O_WRONLY|syscall.O_CLOEXEC, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		f.Close()
		return nil, err
	}
	return &Lock{f}, nil
}

// TryLock takes the start lock if nobody holds it; nil, nil when someone does.
func (p Paths) TryLock() (*Lock, error) {
	if err := MkPrivateDir(p.DisplayDir()); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(p.DisplayDir(), "lock"), os.O_CREATE|os.O_WRONLY|syscall.O_CLOEXEC, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, nil
		}
		return nil, err
	}
	return &Lock{f}, nil
}

// Release lets the next one in.
func (l *Lock) Release() { l.f.Close() }

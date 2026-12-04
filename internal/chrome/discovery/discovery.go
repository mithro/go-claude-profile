// Package discovery reports every Chrome user-data-dir on this host: its
// profiles, their Google sign-in and sync state, whether the Claude in Chrome
// extension is installed, the browser running on it and its SingletonLock.
//
// It is read only and offline. It reads Chrome's Local State and Preferences
// files and /proc; it never starts, signals or attaches to a browser, never
// changes a lock, and never reads extension storage (LevelDB, IndexedDB),
// cookies, saved passwords or tokens.
//
// It is a port of the discovery in rcfiles' chrome-profiles.py, without the
// parts that read those stores.
package discovery

import (
	"os"
	"syscall"
)

// ExtensionID is Claude in Chrome's id in the Chrome Web Store.
const ExtensionID = "fcoeoabgfenejglbffodgkkbkcdhcgfn"

// Roots is everything discovery reads outside its arguments.
type Roots struct {
	// Home and ConfigHome are this user's home and $XDG_CONFIG_HOME (or
	// ~/.config).
	Home       string
	ConfigHome string
	// ProcRoot is /proc.
	ProcRoot string
	// Hostname is this host's name, as a SingletonLock records it.
	Hostname string
	// Owner returns the uid owning path itself (not what a link points to).
	// Nil means lstat.
	Owner func(path string) (uid int, ok bool)
}

func (r Roots) owner(path string) (int, bool) {
	if r.Owner != nil {
		return r.Owner(path)
	}
	return lstatOwner(path)
}

func lstatOwner(path string) (int, bool) {
	fi, err := os.Lstat(path)
	if err != nil {
		return 0, false
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, false
	}
	return int(st.Uid), true
}

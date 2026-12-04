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
	"sort"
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
	// Open opens a file for reading; every file discovery reads is opened
	// through it. Nil means OpenForRead.
	Open func(path string) (*os.File, error)
	// UID is the user whose browser processes are looked at; nil means
	// this process's own.
	UID *int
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
	return statOwner(fi)
}

// statOwner is the uid that owns what fi describes.
func statOwner(fi os.FileInfo) (int, bool) {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, false
	}
	return int(st.Uid), true
}

// Report is what Collect found.
type Report struct {
	UserDataDirs []UserDataDir `json:"user_data_dirs"`
	// Errors lists what could not be read; the rest is still reported.
	Errors []Problem `json:"errors"`
	// UnmatchedRunning are browsers whose directory is not in UserDataDirs:
	// it could not be read, or its location is unknown.
	UnmatchedRunning []RunningOnly `json:"unmatched_running"`
}

// UserDataDir is one Chrome user-data-dir.
type UserDataDir struct {
	Path string `json:"user_data_dir"`
	// Kind is "nested", "purpose" or "user"; Chrome is the claude-chrome
	// Chrome's name for the first two (see Kind).
	Kind     string    `json:"kind"`
	Chrome   string    `json:"chrome,omitempty"`
	Running  *Browser  `json:"running"`
	Lock     Lock      `json:"singleton_lock"`
	Profiles []Profile `json:"profiles"`
}

// Problem is one thing that could not be read.
type Problem struct {
	UserDataDir *string `json:"user_data_dir"`
	Error       string  `json:"error"`
}

// RunningOnly is a running browser with no entry in UserDataDirs.
type RunningOnly struct {
	UserDataDir string `json:"user_data_dir"`
	Browser
}

// Collect reports every user-data-dir on the host. It never fails: what
// cannot be read is listed in Errors.
func Collect(r Roots) Report {
	running := RunningBrowsers(r)
	rep := Report{UserDataDirs: []UserDataDir{}, Errors: []Problem{}, UnmatchedRunning: []RunningOnly{}}
	known := map[string]bool{}
	for _, udd := range userDataDirs(r, running) {
		problem := func(msg string) {
			u := udd
			rep.Errors = append(rep.Errors, Problem{UserDataDir: &u, Error: msg})
		}
		var browser *Browser
		if b, ok := running[udd]; ok {
			browser = &b
		}
		profiles, ok := describe(r, udd, browser, problem)
		if !ok {
			continue
		}
		kind, name := Kind(udd)
		rep.UserDataDirs = append(rep.UserDataDirs, UserDataDir{Path: udd, Kind: kind, Chrome: name,
			Running: browser, Lock: SingletonLock(udd, browser, r), Profiles: profiles})
		known[udd] = true
	}
	for udd, b := range running {
		if !known[udd] {
			rep.UnmatchedRunning = append(rep.UnmatchedRunning, RunningOnly{UserDataDir: udd, Browser: b})
		}
	}
	sort.Slice(rep.UnmatchedRunning, func(i, j int) bool {
		return rep.UnmatchedRunning[i].UserDataDir < rep.UnmatchedRunning[j].UserDataDir
	})
	return rep
}

// Package chromeproc finds running Chrome browser processes by reading
// /proc: which user-data-dir each one uses, its remote-debugging port and
// the X display it is on.
package chromeproc

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
)

// Process is one Chrome browser process (not a renderer, GPU or other child).
type Process struct {
	PID int
	// UserDataDir is as given on the command line, made absolute against the
	// process's working directory when that is readable; "" when not given.
	UserDataDir string
	DebugPort   int    // 0 when not given
	Display     string // DISPLAY from its environment; "" when unset or unreadable
}

// browserNames are the base names of Chrome and Chromium executables.
var browserNames = []string{
	"chrome", "google-chrome", "google-chrome-stable", "google-chrome-beta", "google-chrome-unstable",
	"chromium", "chromium-browser",
}

// Scan lists the Chrome browser processes under procRoot (normally /proc)
// owned by uid, by PID. Processes that vanish or cannot be read are skipped;
// only an unreadable procRoot is an error.
func Scan(procRoot string, uid int) ([]Process, error) {
	entries, err := os.ReadDir(procRoot)
	if err != nil {
		return nil, err
	}
	var out []Process
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid <= 0 {
			continue
		}
		dir := filepath.Join(procRoot, e.Name())
		if !ownedBy(dir, uid) {
			continue
		}
		cmdline, err := os.ReadFile(filepath.Join(dir, "cmdline"))
		if err != nil || len(cmdline) == 0 {
			continue
		}
		p, ok := parse(pid, strings.Split(strings.TrimRight(string(cmdline), "\x00"), "\x00"))
		if !ok {
			continue
		}
		if p.UserDataDir != "" && !filepath.IsAbs(p.UserDataDir) {
			if cwd, err := os.Readlink(filepath.Join(dir, "cwd")); err == nil && filepath.IsAbs(cwd) {
				p.UserDataDir = filepath.Join(cwd, p.UserDataDir)
			}
		}
		p.Display = envVar(filepath.Join(dir, "environ"), "DISPLAY")
		out = append(out, p)
	}
	slices.SortFunc(out, func(a, b Process) int { return a.PID - b.PID })
	return out, nil
}

func ownedBy(dir string, uid int) bool {
	fi, err := os.Stat(dir)
	if err != nil {
		return false
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	return ok && int(st.Uid) == uid
}

// switchValue reads a Chrome switch, which may start with - or --.
func switchValue(arg, name string) (string, bool) {
	if v, ok := strings.CutPrefix(arg, "--"+name+"="); ok {
		return v, true
	}
	return strings.CutPrefix(arg, "-"+name+"=")
}

// parse reads a browser process's arguments. Chrome only accepts the
// switch=value form for these switches, and treats everything after a bare
// -- as URLs.
func parse(pid int, args []string) (Process, bool) {
	if !slices.Contains(browserNames, filepath.Base(args[0])) {
		return Process{}, false
	}
	p := Process{PID: pid}
	for _, a := range args[1:] {
		if a == "--" {
			break
		}
		if _, ok := switchValue(a, "type"); ok {
			return Process{}, false
		}
		if v, ok := switchValue(a, "user-data-dir"); ok {
			p.UserDataDir = v
		}
		if v, ok := switchValue(a, "remote-debugging-port"); ok {
			if n, err := strconv.Atoi(v); err == nil {
				p.DebugPort = n
			}
		}
	}
	return p, true
}

func envVar(path, name string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	prefix := []byte(name + "=")
	for _, kv := range bytes.Split(data, []byte{0}) {
		if v, ok := bytes.CutPrefix(kv, prefix); ok {
			return string(v)
		}
	}
	return ""
}

// canonical resolves symlinks in an absolute path where it can, and cleans it
// where it cannot.
func canonical(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return filepath.Clean(p)
}

// ByUserDataDir finds the browser process using dir (absolute), comparing
// both sides with symlinks resolved. A process whose user-data-dir is still
// relative (its working directory was unreadable) never matches.
func ByUserDataDir(ps []Process, dir string) (Process, bool) {
	if !filepath.IsAbs(dir) {
		return Process{}, false
	}
	want := canonical(dir)
	for _, p := range ps {
		if filepath.IsAbs(p.UserDataDir) && canonical(p.UserDataDir) == want {
			return p, true
		}
	}
	return Process{}, false
}

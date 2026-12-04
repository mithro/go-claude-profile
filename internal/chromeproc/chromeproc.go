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
)

// Process is one Chrome browser process (not a renderer, GPU or other child).
type Process struct {
	PID         int
	UserDataDir string // "" when not given on the command line
	DebugPort   int    // 0 when not given
	Display     string // DISPLAY from its environment; "" when unset or unreadable
}

// browserNames are the base names of Chrome and Chromium executables.
var browserNames = []string{
	"chrome", "google-chrome", "google-chrome-stable", "google-chrome-beta", "google-chrome-unstable",
	"chromium", "chromium-browser",
}

// Scan lists the Chrome browser processes under procRoot (normally /proc),
// by PID. Processes that vanish or cannot be read are skipped; only an
// unreadable procRoot is an error.
func Scan(procRoot string) ([]Process, error) {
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
		cmdline, err := os.ReadFile(filepath.Join(dir, "cmdline"))
		if err != nil || len(cmdline) == 0 {
			continue
		}
		p, ok := parse(pid, strings.Split(strings.TrimRight(string(cmdline), "\x00"), "\x00"))
		if !ok {
			continue
		}
		p.Display = envVar(filepath.Join(dir, "environ"), "DISPLAY")
		out = append(out, p)
	}
	slices.SortFunc(out, func(a, b Process) int { return a.PID - b.PID })
	return out, nil
}

// parse reads a browser process's arguments. Chrome only accepts the
// --flag=value form for these switches.
func parse(pid int, args []string) (Process, bool) {
	if !slices.Contains(browserNames, filepath.Base(args[0])) {
		return Process{}, false
	}
	p := Process{PID: pid}
	for _, a := range args[1:] {
		if strings.HasPrefix(a, "--type=") {
			return Process{}, false
		}
		if v, ok := strings.CutPrefix(a, "--user-data-dir="); ok {
			p.UserDataDir = v
		}
		if v, ok := strings.CutPrefix(a, "--remote-debugging-port="); ok {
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

// ByUserDataDir finds the browser process using dir.
func ByUserDataDir(ps []Process, dir string) (Process, bool) {
	if dir == "" {
		return Process{}, false
	}
	want := filepath.Clean(dir)
	for _, p := range ps {
		if p.UserDataDir != "" && filepath.Clean(p.UserDataDir) == want {
			return p, true
		}
	}
	return Process{}, false
}

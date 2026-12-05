// Package chromeproc finds running Chrome browser processes by reading
// /proc: which user-data-dir each one uses, its remote-debugging port and
// the display it is on. It is the one scanner behind `claude-profile list`,
// `claude-chrome list` and the claude-chrome launcher.
//
// It only reads, and only regular files (opened with O_NONBLOCK), and only
// processes of one user.
package chromeproc

import (
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// Roots is everything the scanner reads outside its arguments.
type Roots struct {
	// ProcRoot is /proc.
	ProcRoot string
	// UID is the user whose processes are listed; others are skipped.
	UID int
	// Home and ConfigHome are this user's home and $XDG_CONFIG_HOME (or
	// ~/.config), for browsers started without --user-data-dir.
	Home, ConfigHome string
	// Open opens a file for reading. Nil means OpenForRead.
	Open func(path string) (*os.File, error)
}

// Process is one Chrome browser process (not a renderer, GPU or other child).
type Process struct {
	PID int
	// Exe is what /proc/<pid>/exe points to, without " (deleted)"; when it
	// cannot be read, the command line's first word.
	Exe string
	// Start is the start time in clock ticks since boot; the largest value
	// when unknown.
	Start uint64
	// Cmdline is the parsed command line.
	Cmdline Cmdline
	// UserDataDir is --user-data-dir as given, made absolute against the
	// process's working directory when that is readable, and repaired when
	// the command line was rewritten with spaces; "" when not given.
	UserDataDir string
	// Dir is the real path of the directory the browser runs on: the
	// given one, else $CHROME_USER_DATA_DIR, else the browser's default.
	// "?relative:<dir>:<pid>" when it stayed relative,
	// "?unknown-default-for:<exe>:<pid>" when the default is not known.
	Dir string
	// DebugPort is --remote-debugging-port as given (0 when absent or not
	// a number).
	DebugPort int
	// CDPPort is the port it really listens on: DevToolsActivePort's when
	// that can be read, else DebugPort.
	CDPPort int
	// Env is its environment; empty when unreadable (Chrome's rewritten
	// command line often overruns it).
	Env map[string]string
}

// Display is DISPLAY from its environment.
func (p Process) Display() string { return p.Env["DISPLAY"] }

// DisplayText is "DISPLAY=… WAYLAND_DISPLAY=…", as far as they are set.
func (p Process) DisplayText() string {
	var out []string
	for _, k := range []string{"DISPLAY", "WAYLAND_DISPLAY"} {
		if v := p.Env[k]; v != "" {
			out = append(out, k+"="+v)
		}
	}
	return strings.Join(out, " ")
}

// IsHeadlessShell reports whether it is the old headless mode's own binary,
// which takes no SingletonLock.
func (p Process) IsHeadlessShell() bool { return headlessShells[filepath.Base(p.Exe)] }

var headlessShells = map[string]bool{"chrome-headless-shell": true, "headless_shell": true}

// browserNames are the base names of Chrome and Chromium executables and
// launchers.
var browserNames = map[string]bool{
	"chrome": true, "google-chrome": true, "google-chrome-stable": true, "google-chrome-beta": true,
	"google-chrome-unstable": true, "chromium": true, "chromium-browser": true,
	"chrome-headless-shell": true, "headless_shell": true,
}

// Scan lists the browser processes of r.UID under r.ProcRoot, by PID.
// Processes that vanish or cannot be read are skipped; only an unreadable
// ProcRoot is an error.
func Scan(r Roots) ([]Process, error) {
	if _, err := os.ReadDir(r.ProcRoot); err != nil {
		return nil, err
	}
	var out []Process
	for _, pid := range PIDs(r.ProcRoot) {
		if p, ok := Read(r, pid); ok {
			out = append(out, p)
		}
	}
	return out, nil
}

// Read is the browser process pid; ok is false when it is not one of
// r.UID's browser processes (or has gone).
func Read(r Roots, pid int) (Process, bool) {
	dir := filepath.Join(r.ProcRoot, strconv.Itoa(pid))
	if !OwnedBy(dir, r.UID) {
		return Process{}, false
	}
	raw, err := ReadRegular(r.Open, filepath.Join(dir, "cmdline"), MaxProcFile, true)
	if err != nil || len(raw) == 0 {
		return Process{}, false
	}
	c := ParseCmdline(string(raw))
	exe, err := os.Readlink(filepath.Join(dir, "exe"))
	if err == nil {
		exe = strings.TrimSuffix(exe, " (deleted)") // replaced by an update while running
	} else {
		exe = ""
	}
	if !c.Browser || !(browserNames[filepath.Base(exe)] || browserNames[filepath.Base(c.Argv0)]) {
		return Process{}, false
	}
	if exe == "" {
		exe = c.Argv0
	}
	p := Process{PID: pid, Exe: exe, Cmdline: c, Start: StartTime(r.Open, dir), Env: map[string]string{}}
	if envRaw, err := ReadRegular(r.Open, filepath.Join(dir, "environ"), MaxProcFile, true); err == nil {
		p.Env = Environ(envRaw)
	}
	cwd, _ := os.Readlink(filepath.Join(dir, "cwd")) // only needed for a relative dir
	p.UserDataDir = ResolveUserDataDir(c, cwd)
	if n, err := strconv.Atoi(c.Opts["--remote-debugging-port"]); err == nil {
		p.DebugPort = n
	}
	udd := p.UserDataDir
	if udd == "" {
		udd = p.Env["CHROME_USER_DATA_DIR"]
	}
	if udd == "" {
		udd = DefaultUserDataDir(exe, p.Env, r.Home, r.ConfigHome)
	}
	switch {
	case udd == "":
		p.Dir = "?unknown-default-for:" + exe + ":" + strconv.Itoa(pid)
	case !filepath.IsAbs(udd):
		p.Dir = "?relative:" + udd + ":" + strconv.Itoa(pid)
	default:
		p.Dir = Realpath(udd)
	}
	if _, ok := c.Opts["--remote-debugging-port"]; ok {
		p.CDPPort = p.DebugPort
		if !strings.HasPrefix(p.Dir, "?") {
			// With port 0 Chrome writes the port it really chose here.
			if d := readDevToolsPort(r, filepath.Join(p.Dir, "DevToolsActivePort")); d != "" {
				if n, err := strconv.Atoi(d); err == nil {
					p.CDPPort = n
				}
			}
		}
	}
	return p, true
}

// readDevToolsPort is the leading digits of the file's first line, or "".
// Only a regular file is read: nothing that would block.
func readDevToolsPort(r Roots, path string) string {
	data, err := ReadRegular(r.Open, path, 64, true)
	if err != nil {
		return ""
	}
	return LeadingDigits(string(data))
}

// Oldest sorts ps oldest first; pids are only the tie-break, since they
// wrap.
func Oldest(ps []Process) {
	sort.SliceStable(ps, func(i, j int) bool {
		if ps[i].Start != ps[j].Start {
			return ps[i].Start < ps[j].Start
		}
		return ps[i].PID < ps[j].PID
	})
}

// Browsers is every browser process of r, by Dir. Of several browsers on one
// directory, the one that started first is kept: a later `chrome URL` only
// hands its URL to the running one.
func Browsers(r Roots) map[string]Process {
	ps, _ := Scan(r)
	Oldest(ps)
	found := map[string]Process{}
	for _, p := range ps {
		if _, ok := found[p.Dir]; !ok {
			found[p.Dir] = p
		}
	}
	return found
}

// ByUserDataDir finds the browser process using dir (absolute), comparing
// real paths; of several, the oldest. A process whose user-data-dir is still
// relative (its working directory was unreadable) never matches.
func ByUserDataDir(ps []Process, dir string) (Process, bool) {
	if !filepath.IsAbs(dir) {
		return Process{}, false
	}
	want := Realpath(dir)
	cands := slices.Clone(ps)
	Oldest(cands)
	for _, p := range cands {
		if filepath.IsAbs(p.UserDataDir) && Realpath(p.UserDataDir) == want {
			return p, true
		}
	}
	return Process{}, false
}

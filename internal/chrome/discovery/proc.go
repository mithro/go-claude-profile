package discovery

import (
	"os"
	"path/filepath"
	"strconv"

	"github.com/mithro/go-claude-profile/internal/chromeproc"
)

// Browser is a browser process: a chrome or chromium executable with no
// --type= argument. It is the root of the directory's process tree.
type Browser struct {
	PID int    `json:"pid"`
	Exe string `json:"exe"`
	// Display is "DISPLAY=… WAYLAND_DISPLAY=…" from its environment; nil
	// for most real browsers, whose rewritten command line overruns it.
	Display *string `json:"display"`
	// CDPPort is the remote debugging port: DevToolsActivePort's when it
	// started with --remote-debugging-port (0 lets Chrome choose).
	CDPPort *int `json:"cdp_port"`
}

// The aliases keep discovery's own names for what moved to chromeproc.
type Cmdline = chromeproc.Cmdline

// ParseCmdline parses /proc/<pid>/cmdline (chromeproc.ParseCmdline).
func ParseCmdline(raw string) Cmdline { return chromeproc.ParseCmdline(raw) }

// ResolveUserDataDir is chromeproc.ResolveUserDataDir.
func ResolveUserDataDir(c Cmdline, cwd string) string { return chromeproc.ResolveUserDataDir(c, cwd) }

// DefaultUserDataDir is chromeproc.DefaultUserDataDir with r's home.
func DefaultUserDataDir(exe string, env map[string]string, r Roots) string {
	return chromeproc.DefaultUserDataDir(exe, env, r.Home, r.ConfigHome)
}

// OpenForRead is chromeproc.OpenForRead.
func OpenForRead(path string) (*os.File, error) { return chromeproc.OpenForRead(path) }

func (r Roots) uid() int {
	if r.UID != nil {
		return *r.UID
	}
	return os.Getuid()
}

func (r Roots) procRoots() chromeproc.Roots {
	return chromeproc.Roots{ProcRoot: r.ProcRoot, UID: r.uid(), Home: r.Home, ConfigHome: r.ConfigHome, Open: r.Open}
}

// RunningBrowsers is every browser process under r.ProcRoot, by the real
// path of the user-data-dir it runs on (chromeproc.Browsers).
func RunningBrowsers(r Roots) map[string]Browser {
	found := map[string]Browser{}
	for dir, p := range chromeproc.Browsers(r.procRoots()) {
		b := Browser{PID: p.PID, Exe: p.Exe}
		if p.CDPPort > 0 {
			n := p.CDPPort
			b.CDPPort = &n
		}
		if s := p.DisplayText(); s != "" {
			b.Display = &s
		}
		found[dir] = b
	}
	return found
}

const maxProcFile = chromeproc.MaxProcFile

func (r Roots) readFile(path string, max int64, cut bool) ([]byte, error) {
	return chromeproc.ReadRegular(r.Open, path, max, cut)
}

func realpath(path string) string { return chromeproc.Realpath(path) }

func startTime(r Roots, p string) uint64 { return chromeproc.StartTime(r.Open, p) }

func exited(r Roots, p string) bool { return chromeproc.Exited(r.Open, p) }

func openFiles(p string) ([]string, bool) { return chromeproc.OpenFiles(p) }

func anyUnder(files []string, dir string) bool { return chromeproc.AnyUnder(files, dir) }

func nsPids(r Roots, p string) []int { return chromeproc.NSPids(r.Open, p) }

func isHeadlessShell(exe string) bool { return chromeproc.Process{Exe: exe}.IsHeadlessShell() }

// namespacedHolder is the pid here of a process that is pid inside a pid
// namespace of its own and has files open under udd, or 0. A browser in a
// sandbox (flatpak) writes its inner pid in the lock.
func namespacedHolder(r Roots, pid int, udd string) int {
	for _, outer := range chromeproc.PIDs(r.ProcRoot) {
		p := filepath.Join(r.ProcRoot, strconv.Itoa(outer))
		ns := nsPids(r, p)
		if len(ns) < 2 {
			continue
		}
		inner := false
		for _, n := range ns[1:] {
			if n == pid {
				inner = true
			}
		}
		if !inner {
			continue
		}
		if files, _ := openFiles(p); anyUnder(files, udd) {
			return outer
		}
	}
	return 0
}

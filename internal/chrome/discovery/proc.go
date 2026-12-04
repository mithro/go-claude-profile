package discovery

import (
	"bytes"
	"errors"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// The old headless mode as its own binary. It takes no SingletonLock.
var headlessShellExes = map[string]bool{"chrome-headless-shell": true, "headless_shell": true}

var browserExes = map[string]bool{"chrome": true, "chromium": true, "chromium-browser": true,
	"chrome-headless-shell": true, "headless_shell": true}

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

// RunningBrowsers is every browser process under r.ProcRoot, by the real
// path of the user-data-dir it runs on. Of several browsers on one
// directory, the one that started first is kept: a later `chrome URL` only
// hands its URL to the running one. A browser whose directory is unknown is
// keyed "?unknown-default-for:<exe>:<pid>"; one with a relative directory
// whose working directory could not be read, "?relative:<dir>:<pid>".
func RunningBrowsers(r Roots) map[string]Browser {
	type candidate struct {
		start uint64
		pid   int
		exe   string
		opts  map[string]string
		env   map[string]string
	}
	var cands []candidate
	for _, pid := range pids(r.ProcRoot) {
		p := filepath.Join(r.ProcRoot, strconv.Itoa(pid))
		exe, err := os.Readlink(filepath.Join(p, "exe"))
		if err != nil {
			continue // exited, or not ours to read
		}
		exe = strings.TrimSuffix(exe, " (deleted)") // replaced by an update while running
		if !browserExes[filepath.Base(exe)] {
			continue
		}
		cwd, _ := os.Readlink(filepath.Join(p, "cwd")) // only needed for a relative dir
		raw, err := os.ReadFile(filepath.Join(p, "cmdline"))
		if err != nil {
			continue
		}
		c := ParseCmdline(string(raw))
		if !c.Browser {
			continue // renderer, GPU, utility, zygote, crashpad
		}
		opts := c.Opts
		if udd := ResolveUserDataDir(c, cwd); udd != "" {
			opts["--user-data-dir"] = udd
		}
		envRaw, err := os.ReadFile(filepath.Join(p, "environ"))
		if err != nil {
			continue
		}
		cands = append(cands, candidate{startTime(p), pid, exe, opts, environ(envRaw)})
	}
	// Oldest first; pids are only the tie-break, since they wrap.
	sort.Slice(cands, func(i, j int) bool {
		if cands[i].start != cands[j].start {
			return cands[i].start < cands[j].start
		}
		return cands[i].pid < cands[j].pid
	})
	found := map[string]Browser{}
	for _, c := range cands {
		udd := c.opts["--user-data-dir"]
		if udd == "" {
			udd = c.env["CHROME_USER_DATA_DIR"]
		}
		if udd == "" {
			udd = DefaultUserDataDir(c.exe, c.env, r)
		}
		switch {
		case udd == "":
			udd = "?unknown-default-for:" + c.exe + ":" + strconv.Itoa(c.pid)
		case !filepath.IsAbs(udd):
			udd = "?relative:" + udd + ":" + strconv.Itoa(c.pid)
		default:
			udd = realpath(udd)
		}
		if _, ok := found[udd]; ok {
			continue
		}
		b := Browser{PID: c.pid, Exe: c.exe}
		if port, ok := c.opts["--remote-debugging-port"]; ok {
			if !strings.HasPrefix(udd, "?") {
				// With port 0 Chrome writes the port it really chose here.
				if d := readDevToolsPort(filepath.Join(udd, "DevToolsActivePort")); d != "" {
					port = d
				}
			}
			if n, err := strconv.Atoi(port); err == nil && n > 0 {
				b.CDPPort = &n
			}
		}
		var disp []string
		for _, k := range []string{"DISPLAY", "WAYLAND_DISPLAY"} {
			if v := c.env[k]; v != "" {
				disp = append(disp, k+"="+v)
			}
		}
		if len(disp) > 0 {
			s := strings.Join(disp, " ")
			b.Display = &s
		}
		found[udd] = b
	}
	return found
}

// pids lists the numeric entries of procRoot.
func pids(procRoot string) []int {
	entries, err := os.ReadDir(procRoot)
	if err != nil {
		return nil
	}
	var out []int
	for _, e := range entries {
		if n, err := strconv.Atoi(e.Name()); err == nil && n > 0 {
			out = append(out, n)
		}
	}
	return out
}

func environ(raw []byte) map[string]string {
	env := map[string]string{}
	for _, kv := range strings.Split(string(raw), "\x00") {
		if k, v, ok := strings.Cut(kv, "="); ok {
			env[k] = v
		}
	}
	return env
}

// readDevToolsPort is the leading digits of the file's first line, or "".
// Only a regular file is read: nothing that would block.
func readDevToolsPort(path string) string {
	st, err := os.Stat(path)
	if err != nil || !st.Mode().IsRegular() {
		return ""
	}
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	buf := make([]byte, 64)
	n, _ := f.Read(buf)
	return leadingDigits(string(buf[:n]))
}

// realpath is path with every symlink resolved, as far as it exists.
func realpath(path string) string {
	path = filepath.Clean(path)
	if r, err := filepath.EvalSymlinks(path); err == nil {
		return r
	}
	dir, base := filepath.Split(path)
	if dir == "" || dir == "/" || filepath.Clean(dir) == path {
		return path
	}
	return filepath.Join(realpath(filepath.Clean(dir)), base)
}

// statFields is /proc/<pid>/stat from field 3 (state) on. The name in field
// 2 may hold spaces and brackets, so the fields are counted from the last ")".
func statFields(p string) ([]string, error) {
	raw, err := os.ReadFile(filepath.Join(p, "stat"))
	if err != nil {
		return nil, err
	}
	i := bytes.LastIndexByte(raw, ')')
	if i < 0 {
		return nil, errors.New("no ) in stat")
	}
	return strings.Fields(string(raw[i+1:])), nil
}

// startTime is when the process started, in clock ticks since boot; the
// largest value when it cannot be read, so that a process that is just
// exiting is never taken for the oldest.
func startTime(p string) uint64 {
	f, err := statFields(p)
	if err != nil || len(f) < 20 {
		return math.MaxUint64
	}
	n, err := strconv.ParseUint(f[19], 10, 64)
	if err != nil {
		return math.MaxUint64
	}
	return n
}

// exited reports whether the process at p is gone or is a zombie. A process
// whose first thread has exited while others run looks like a zombie in
// stat, and is alive: it still lists its other threads.
func exited(p string) bool {
	f, err := statFields(p)
	if errors.Is(err, fs.ErrNotExist) {
		return true
	}
	if err != nil || len(f) == 0 || f[0] != "Z" {
		return false // there, and not ours to read; or not a zombie
	}
	tasks, err := os.ReadDir(filepath.Join(p, "task"))
	if err != nil {
		return true
	}
	return len(tasks) <= 1
}

// openFiles is what each file descriptor of the process at p is open on;
// ok is false when they cannot be listed (another user's process): that
// means "cannot tell", not "nothing open".
func openFiles(p string) (files []string, ok bool) {
	entries, err := os.ReadDir(filepath.Join(p, "fd"))
	if err != nil {
		return nil, false
	}
	for _, e := range entries {
		if t, err := os.Readlink(filepath.Join(p, "fd", e.Name())); err == nil {
			files = append(files, t)
		}
	}
	return files, true
}

func anyUnder(files []string, dir string) bool {
	for _, f := range files {
		if strings.HasPrefix(f, dir+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

// nsPids is the NSpid line of /proc/<pid>/status: the process's pid in
// every pid namespace, outermost first.
func nsPids(p string) []int {
	raw, err := os.ReadFile(filepath.Join(p, "status"))
	if err != nil {
		return nil
	}
	for _, line := range strings.Split(string(raw), "\n") {
		if rest, ok := strings.CutPrefix(line, "NSpid:"); ok {
			var out []int
			for _, f := range strings.Fields(rest) {
				if n, err := strconv.Atoi(f); err == nil {
					out = append(out, n)
				}
			}
			return out
		}
	}
	return nil
}

// namespacedHolder is the pid here of a process that is pid inside a pid
// namespace of its own and has files open under udd, or 0. A browser in a
// sandbox (flatpak) writes its inner pid in the lock.
func namespacedHolder(pid int, udd string, procRoot string) int {
	for _, outer := range pids(procRoot) {
		p := filepath.Join(procRoot, strconv.Itoa(outer))
		ns := nsPids(p)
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

package chromeproc

import (
	"bytes"
	"errors"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// PIDs lists the numeric entries of procRoot.
func PIDs(procRoot string) []int {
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

// Environ parses a NUL separated environment.
func Environ(raw []byte) map[string]string {
	env := map[string]string{}
	for _, kv := range strings.Split(string(raw), "\x00") {
		if k, v, ok := strings.Cut(kv, "="); ok {
			env[k] = v
		}
	}
	return env
}

// Realpath is path with every symlink resolved, as far as it exists.
func Realpath(path string) string {
	path = filepath.Clean(path)
	if r, err := filepath.EvalSymlinks(path); err == nil {
		return r
	}
	dir, base := filepath.Split(path)
	if dir == "" || dir == "/" || filepath.Clean(dir) == path {
		return path
	}
	return filepath.Join(Realpath(filepath.Clean(dir)), base)
}

// StatFields is /proc/<pid>/stat (p is the process's directory) from field
// 3 (state) on. The name in field 2 may hold spaces and brackets, so the
// fields are counted from the last ")".
func StatFields(open func(string) (*os.File, error), p string) ([]string, error) {
	raw, err := ReadRegular(open, filepath.Join(p, "stat"), MaxProcFile, true)
	if err != nil {
		return nil, err
	}
	i := bytes.LastIndexByte(raw, ')')
	if i < 0 {
		return nil, errors.New("no ) in stat")
	}
	return strings.Fields(string(raw[i+1:])), nil
}

// StartTime is when the process started, in clock ticks since boot; the
// largest value when it cannot be read, so that a process that is just
// exiting is never taken for the oldest.
func StartTime(open func(string) (*os.File, error), p string) uint64 {
	f, err := StatFields(open, p)
	if err != nil || len(f) < 20 {
		return math.MaxUint64
	}
	n, err := strconv.ParseUint(f[19], 10, 64)
	if err != nil {
		return math.MaxUint64
	}
	return n
}

// State is the process's state letter (R, S, T, Z, ...), "" when unreadable.
func State(open func(string) (*os.File, error), p string) string {
	f, err := StatFields(open, p)
	if err != nil || len(f) == 0 {
		return ""
	}
	return f[0]
}

// Exited reports whether the process at p is gone or is a zombie. A process
// whose first thread has exited while others run looks like a zombie in
// stat, and is alive: it still lists its other threads.
func Exited(open func(string) (*os.File, error), p string) bool {
	f, err := StatFields(open, p)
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

// OpenFiles is what each file descriptor of the process at p is open on;
// ok is false when they cannot be listed (another user's process): that
// means "cannot tell", not "nothing open".
func OpenFiles(p string) (files []string, ok bool) {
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

// AnyUnder reports whether one of files is inside dir.
func AnyUnder(files []string, dir string) bool {
	for _, f := range files {
		if strings.HasPrefix(f, dir+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

// NSPids is the NSpid line of /proc/<pid>/status: the process's pid in
// every pid namespace, outermost first.
func NSPids(open func(string) (*os.File, error), p string) []int {
	raw, err := ReadRegular(open, filepath.Join(p, "status"), MaxProcFile, true)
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

// OwnedBy reports whether the process directory p belongs to uid.
func OwnedBy(p string, uid int) bool {
	fi, err := os.Stat(p)
	if err != nil {
		return false
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	return ok && int(st.Uid) == uid
}

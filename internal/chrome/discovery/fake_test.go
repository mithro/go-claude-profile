package discovery

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

const lockHost = "testhost"

// world is a fake host: a home directory and a /proc, under one temp dir.
type world struct {
	t    *testing.T
	root string
	r    Roots
}

func newWorld(t *testing.T) *world {
	t.Helper()
	root := t.TempDir()
	// Resolve the temp dir's own symlinks, as discovery does for every path.
	if real, err := filepath.EvalSymlinks(root); err == nil {
		root = real
	}
	home := filepath.Join(root, "home")
	w := &world{t: t, root: root, r: Roots{
		Home: home, ConfigHome: filepath.Join(home, ".config"),
		ProcRoot: filepath.Join(root, "proc"), Hostname: lockHost,
	}}
	w.mkdir(home)
	w.mkdir(w.r.ProcRoot)
	return w
}

func (w *world) mkdir(path string) {
	w.t.Helper()
	if err := os.MkdirAll(path, 0o755); err != nil {
		w.t.Fatal(err)
	}
}

func (w *world) write(path, body string) {
	w.t.Helper()
	w.mkdir(filepath.Dir(path))
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		w.t.Fatal(err)
	}
}

func (w *world) writeJSON(path string, v any) {
	w.t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		w.t.Fatal(err)
	}
	w.write(path, string(data))
}

func (w *world) symlink(target, path string) {
	w.t.Helper()
	w.mkdir(filepath.Dir(path))
	if err := os.Symlink(target, path); err != nil {
		w.t.Fatal(err)
	}
}

// proc is one fake process.
type proc struct {
	exe, cmdline string
	environ      string
	status       string // extra lines of /proc/<pid>/status
	state        string // "" is S
	start        int    // start time in clock ticks
	noFD         bool   // fd/ cannot be listed (another user's)
	noCwd        bool   // cwd cannot be read
	noStat       bool   // stat cannot be read (it is exiting)
	fds          []string
}

func (w *world) process(pid int, p proc) {
	w.t.Helper()
	dir := filepath.Join(w.r.ProcRoot, fmt.Sprint(pid))
	w.mkdir(dir)
	if !p.noFD {
		w.mkdir(filepath.Join(dir, "fd"))
		for i, f := range p.fds {
			w.symlink(f, filepath.Join(dir, "fd", fmt.Sprint(i+3)))
		}
	}
	w.symlink(p.exe, filepath.Join(dir, "exe"))
	if !p.noCwd {
		w.symlink(w.r.Home, filepath.Join(dir, "cwd"))
	}
	w.write(filepath.Join(dir, "cmdline"), p.cmdline)
	w.write(filepath.Join(dir, "environ"), p.environ)
	w.write(filepath.Join(dir, "status"), "Name:\tx\n"+p.status)
	state := p.state
	if state == "" {
		state = "S"
	}
	// The name may hold anything, brackets and spaces included.
	if p.noStat {
		return
	}
	w.write(filepath.Join(dir, "stat"),
		fmt.Sprintf("%d (a) b) %s 1 1 1 0 -1 0 0 0 0 0 0 0 0 0 20 0 1 0 %d 0 0", pid, state, p.start))
}

// browser is a fake Chrome browser process on udd.
func (w *world) browser(pid int, udd string, extra ...string) {
	w.t.Helper()
	exe := "/opt/google/chrome/chrome"
	cmd := exe + "\x00--user-data-dir=" + udd + "\x00"
	for _, e := range extra {
		cmd += e + "\x00"
	}
	w.process(pid, proc{exe: exe, cmdline: cmd, start: pid})
}

// profileSpec is one profile of a fake user-data-dir.
type profileSpec struct {
	info  map[string]any // its Local State info_cache entry
	prefs map[string]any // its Preferences; nil: no file
}

// userDataDir writes udd/Local State with these profiles, and their
// directories with Preferences.
func (w *world) userDataDir(udd string, profiles map[string]profileSpec, active ...string) string {
	w.t.Helper()
	cache := map[string]any{}
	for dir, p := range profiles {
		info := p.info
		if info == nil {
			info = map[string]any{}
		}
		cache[dir] = info
		w.mkdir(filepath.Join(udd, dir))
		if p.prefs != nil {
			w.writeJSON(filepath.Join(udd, dir, "Preferences"), p.prefs)
		}
	}
	if active == nil {
		active = []string{}
	}
	w.writeJSON(filepath.Join(udd, "Local State"), map[string]any{
		"profile": map[string]any{"info_cache": cache, "last_active_profiles": active}})
	return udd
}

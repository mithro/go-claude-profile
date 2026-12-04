package discovery

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSingletonLock(t *testing.T) {
	w := newWorld(t)
	chrome := filepath.Join(w.r.Home, "chrome")
	dir := func(name string, target ...string) string {
		udd := w.userDataDir(filepath.Join(chrome, name), map[string]profileSpec{"Default": {prefs: map[string]any{}}})
		if len(target) > 0 {
			w.symlink(target[0], filepath.Join(udd, "SingletonLock"))
		}
		return udd
	}
	at := func(udd string) string { return filepath.Join(udd, "Default", "LOCK") }
	h := lockHost + "-"

	dir("none")
	w.browser(100, dir("live", h+"100"))
	dir("dead", h+"999")
	dir("reused", h+"400")
	w.process(400, proc{exe: "/usr/bin/python3", cmdline: "python3\x00"})
	dir("otherhost", "other-host-100") // pid 100 is a browser here; says nothing
	w.browser(300, dir("nolock"))
	w.browser(200, dir("mismatch", h+"201"))
	// A browser in its own pid namespace names its inner pid in the lock.
	sandboxed := dir("sandboxed", h+"2")
	w.process(500, proc{exe: "/opt/google/chrome/chrome", cmdline: "/opt/google/chrome/chrome\x00--user-data-dir=" + sandboxed + "\x00",
		status: "NSpid:\t500\t2\n", start: 500})
	dir("garbage", "garbage")
	w.write(filepath.Join(dir("file"), "SingletonLock"), h+"100")
	// The headless shell takes no lock: for it, none is normal.
	shell := dir("shell")
	w.process(350, proc{exe: "/opt/cft/chrome-headless-shell", cmdline: "/opt/cft/chrome-headless-shell\x00--user-data-dir=" + shell + "\x00", start: 350})
	shell2 := dir("shell2")
	w.process(360, proc{exe: "/opt/chromium/headless_shell", cmdline: "/opt/chromium/headless_shell\x00--user-data-dir=" + shell2 + "\x00", start: 360})
	// A browser not known by name: the kernel says it has the directory open.
	held := dir("held", h+"700")
	w.process(700, proc{exe: "/opt/other/browser", cmdline: "/opt/other/browser\x00", fds: []string{"/dev/null", at(held)}})
	// The pid went to a child of the very browser on the directory.
	child := dir("child", h+"801")
	w.browser(800, child)
	w.process(801, proc{exe: "/opt/google/chrome/chrome", cmdline: "/opt/google/chrome/chrome --type=renderer", fds: []string{at(child)}})
	// Another user's process: it exists, and nothing about it can be read.
	dir("hidden", h+"410")
	w.process(410, proc{exe: "/usr/bin/python3", cmdline: "python3\x00", noFD: true})
	// Exited, not yet collected.
	dir("zombie", h+"420")
	w.process(420, proc{exe: "/usr/bin/python3", state: "Z"})
	// In a pid namespace, not connected with its directory: inner pid 7.
	nsheld := dir("nsheld", h+"7")
	w.process(900, proc{exe: "/app/extra/browser", cmdline: "/app/extra/browser\x00", status: "NSpid:\t900\t7\n", fds: []string{at(nsheld)}})
	// Pid 7 in some other sandbox, with nothing open here: not the holder.
	w.process(899, proc{exe: "/app/other/thing", cmdline: "/app/other/thing\x00", status: "NSpid:\t899\t7\n"})
	dir("seven", h+"7")
	// A process whose first thread exited is a zombie by its state only.
	dir("threads", h+"430")
	w.process(430, proc{exe: "/usr/bin/python3", cmdline: "python3\x00", noFD: true, state: "Z"})
	w.mkdir(filepath.Join(w.r.ProcRoot, "430", "task", "430"))
	w.mkdir(filepath.Join(w.r.ProcRoot, "430", "task", "431"))
	// A known browser on the directory, and the lock names another program
	// with a file open there: a mismatch, not a second holder.
	both := dir("heldbrowser", h+"610")
	w.browser(600, both)
	w.process(610, proc{exe: "/usr/bin/sqlite3", cmdline: "sqlite3\x00", fds: []string{at(both)}})
	for n, target := range []string{"garbage", "-100", h, h + "abc", h + "0"} {
		dir("garbage"+string(rune('0'+n)), target)
	}

	running := RunningBrowsers(w.r)
	lock := func(name string, r Roots) Lock {
		udd := filepath.Join(chrome, name)
		var b *Browser
		if x, ok := running[udd]; ok {
			b = &x
		}
		return SingletonLock(udd, b, r)
	}
	other := w.r
	other.Hostname = "other-host"
	foreign := w.r
	foreign.Owner = func(p string) (int, bool) {
		if strings.HasSuffix(p, "/410") {
			return 0, true
		}
		return lstatOwner(p)
	}
	unknownOwner := w.r
	unknownOwner.Owner = func(p string) (int, bool) { return 0, false }
	dir("overflow", h+"99999999999999999999")
	ip := func(n int) *int { return &n }
	tests := []struct {
		name, dir string
		r         Roots
		state     string
		host      string
		pid       *int
		alive     *bool
		detail    string
	}{
		{"none", "none", w.r, "none", "", nil, nil, ""},
		{"live", "live", w.r, "live", lockHost, ip(100), boolp(true), ""},
		{"stale, pid dead", "dead", w.r, "stale", lockHost, ip(999), boolp(false), "pid 999 is not running"},
		{"stale, pid reused", "reused", w.r, "stale", lockHost, ip(400), boolp(true), "/usr/bin/python3"},
		{"another host's pid is not judged", "otherhost", w.r, "other_host", "other-host", ip(100), nil, "another host"},
		{"hostname with hyphens splits at the last one", "otherhost", other, "stale", "other-host", ip(100), boolp(true), ""},
		{"browser running with no lock", "nolock", w.r, "missing", "", nil, nil, "pid 300"},
		{"lock names another pid", "mismatch", w.r, "mismatch", lockHost, ip(201), boolp(false), "pid 200"},
		{"live through the pid namespace", "sandboxed", w.r, "live", lockHost, ip(2), boolp(true), ""},
		{"headless shell takes none", "shell", w.r, "none", "", nil, nil, ""},
		{"headless_shell takes none", "shell2", w.r, "none", "", nil, nil, ""},
		{"held by a process with files open", "held", w.r, "held", lockHost, ip(700), boolp(true), "/opt/other/browser"},
		{"pid reused by the browser's child", "child", w.r, "mismatch", lockHost, ip(801), boolp(true), ""},
		{"uninspectable is not stale", "hidden", w.r, "held", lockHost, ip(410), boolp(true), "could not be inspected"},
		{"another user's pid is stale", "hidden", foreign, "stale", lockHost, ip(410), boolp(true), "another user's"},
		{"a zombie holds nothing", "zombie", w.r, "stale", lockHost, ip(420), boolp(false), "is not running"},
		{"namespaced holder", "nsheld", w.r, "held", lockHost, ip(7), boolp(true), "pid 900"},
		{"another sandbox's inner pid", "seven", w.r, "stale", lockHost, ip(7), boolp(false), ""},
		{"first thread exited", "threads", w.r, "held", lockHost, ip(430), boolp(true), ""},
		{"known browser plus another holder", "heldbrowser", w.r, "mismatch", lockHost, ip(610), boolp(true), "pid 600"},
		{"regular file", "file", w.r, "malformed", "", nil, nil, "not a symbolic link"},
		{"an owner that cannot be told is not another user", "hidden", unknownOwner, "held", lockHost, ip(410), boolp(true), "could not be inspected"},
		{"a pid too large for any process is stale", "overflow", w.r, "stale", lockHost, nil, boolp(false), "pid 99999999999999999999 is not running"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := lock(tc.dir, tc.r)
			if got.State != tc.state || deref(got.Hostname) != tc.host || !eqInt(got.PID, tc.pid) || !eqBool(got.PIDAlive, tc.alive) {
				t.Errorf("got %s %q %v %v, want %s %q %v %v", got.State, deref(got.Hostname), derefInt(got.PID), got.PIDAlive,
					tc.state, tc.host, derefInt(tc.pid), tc.alive)
			}
			if !strings.Contains(deref(got.Detail), tc.detail) {
				t.Errorf("detail %q does not contain %q", deref(got.Detail), tc.detail)
			}
			if (got.State == "none" || got.State == "live") != (got.Detail == nil) {
				t.Errorf("state %s with detail %v", got.State, got.Detail)
			}
		})
	}
	if got := lock("live", w.r).Target; got == nil || *got != h+"100" {
		t.Errorf("live target = %v", got)
	}
	for n, target := range []string{"garbage", "-100", h, h + "abc", h + "0"} {
		got := lock("garbage"+string(rune('0'+n)), w.r)
		if got.State != "malformed" || deref(got.Target) != target || got.PID != nil {
			t.Errorf("%q: %+v", target, got)
		}
	}
	if n := namespacedHolder(w.r, 7, filepath.Join(chrome, "seven")); n != 0 {
		t.Errorf("namespacedHolder = %d", n)
	}

	bytesDir := dir("bytes", "\xff\xfe-12")
	got := SingletonLock(bytesDir, nil, w.r)
	if got.State != "other_host" || !strings.Contains(deref(got.Target), "�") {
		t.Errorf("undecodable target: %+v", got)
	}

	if os.Getuid() != 0 {
		locked := dir("locked", h+"100")
		if err := os.Chmod(locked, 0o600); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })
		if got := SingletonLock(locked, nil, w.r); got.State != "unreadable" || !strings.Contains(deref(got.Detail), "permission denied") {
			t.Errorf("unreadable: %+v", got)
		}
	}
}

func TestCollectHasLocks(t *testing.T) {
	w := newWorld(t)
	udd := w.userDataDir(filepath.Join(w.r.ConfigHome, "chrome-nested-a"), map[string]profileSpec{"Default": {prefs: map[string]any{}}})
	w.symlink(lockHost+"-999", filepath.Join(udd, "SingletonLock"))
	if got := find(t, Collect(w.r), udd).Lock.State; got != "stale" {
		t.Errorf("lock state = %q", got)
	}
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func derefInt(p *int) any {
	if p == nil {
		return nil
	}
	return *p
}

func eqInt(a, b *int) bool   { return (a == nil) == (b == nil) && (a == nil || *a == *b) }
func eqBool(a, b *bool) bool { return (a == nil) == (b == nil) && (a == nil || *a == *b) }

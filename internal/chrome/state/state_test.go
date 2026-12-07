package state

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mithro/go-claude-profile/internal/usage"
)

// mustPaths is NewPaths for an environment it accepts.
func mustPaths(t *testing.T, env map[string]string) Paths {
	t.Helper()
	p, err := NewPaths(env)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func testPaths(t *testing.T) Paths {
	root := t.TempDir()
	return mustPaths(t, map[string]string{"HOME": filepath.Join(root, "home"), RuntimeEnv: filepath.Join(root, "run"),
		"XDG_RUNTIME_DIR": "/must/not/be/used"})
}

// Tests never see the grants of real sessions: the override wins.
func TestRuntimeOverride(t *testing.T) {
	p := testPaths(t)
	if filepath.Dir(p.GrantsDir()) == "/must/not/be/used" {
		t.Fatal("XDG_RUNTIME_DIR used despite the override")
	}
	q := mustPaths(t, map[string]string{"HOME": "/h", "XDG_RUNTIME_DIR": "/run/user/1"})
	if q.GrantsDir() != "/run/user/1/nested-chrome-sessions" || q.DisplayDir() != "/run/user/1/nested-chrome" {
		t.Errorf("paths %+v", q)
	}
	if q.CacheDir("/h/.config/chrome-nested-a") != "/h/.cache/chrome-nested-a" || q.CacheDir("/elsewhere/x") != "" {
		t.Errorf("CacheDir")
	}
	if q.ThemesDir() != "/h/.local/share/claude-chrome/themes" {
		t.Errorf("ThemesDir %s", q.ThemesDir())
	}
}

func TestGrants(t *testing.T) {
	p := testPaths(t)
	for _, sid := range []string{"", "../../x", "a/b", "a\n"} {
		if p.GrantFile(sid) != "" {
			t.Errorf("GrantFile(%q) names a file", sid)
		}
		if g, err := p.LoadGrant(sid); g != nil || err != nil {
			t.Errorf("LoadGrant(%q) = %v, %v", sid, g, err)
		}
	}
	// A grant as the Python wrote it.
	if err := MkPrivateDir(p.GrantsDir()); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(p.GrantFile("py"), []byte(`{"dest": "/d/c", "device": "A", "selected": true}`), 0o600)
	g, err := p.LoadGrant("py")
	if err != nil || g.Selection() != "A" || !reflect.DeepEqual(g.Devices(), []string{"A"}) {
		t.Fatalf("python grant: %+v %v", g, err)
	}

	if err := p.GrantChrome("s", "a", "/d/a", "A"); err != nil {
		t.Fatal(err)
	}
	if err := p.GrantChrome("s", "b", "/d/b", "B"); err != nil {
		t.Fatal(err)
	}
	g, _ = p.LoadGrant("s")
	if g.Device != "B" || g.Selected || !reflect.DeepEqual(g.Devices(), []string{"B", "A"}) {
		t.Errorf("two Chromes: %+v", g)
	}
	// Granting a Chrome again replaces its entry.
	p.GrantChrome("s", "a", "/d/a", "A2")
	g, _ = p.LoadGrant("s")
	if !reflect.DeepEqual(g.Devices(), []string{"A2", "B"}) {
		t.Errorf("regranted: %+v", g)
	}
	g.Selected, g.SelectedDevice = true, "B"
	p.SaveGrant("s", g)
	p.GrantChrome("t", "a", "/d/a", "A2")

	// Revoking one Chrome keeps the session's other one, and its selection.
	if err := p.Revoke("/d/a"); err != nil {
		t.Fatal(err)
	}
	g, _ = p.LoadGrant("s")
	if g == nil || !reflect.DeepEqual(g.Devices(), []string{"B"}) || g.Selection() != "B" {
		t.Errorf("after revoke: %+v", g)
	}
	if g, _ := p.LoadGrant("t"); g != nil {
		t.Errorf("t kept %+v", g)
	}
	if g, _ := p.LoadGrant("py"); g == nil {
		t.Error("py's grant of another Chrome went")
	}
	if err := p.Revoke(""); err != nil {
		t.Fatal(err)
	}
	for _, sid := range []string{"s", "py"} {
		if g, _ := p.LoadGrant(sid); g != nil {
			t.Errorf("%s left after revoking all", sid)
		}
	}
	// An unreadable grant is an error, not "no grant".
	os.WriteFile(p.GrantFile("bad"), []byte("{"), 0o600)
	if _, err := p.LoadGrant("bad"); err == nil {
		t.Error("broken grant read as none")
	}
}

func TestAlive(t *testing.T) {
	p := testPaths(t)
	proc := Proc{Root: "/proc"}
	// A real process whose command line carries the mark.
	cmd := exec.Command("sh", "-c", "sleep 60", "google-chrome")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { cmd.Process.Kill(); cmd.Wait() }()
	dir := p.DisplayDir()
	MkPrivateDir(dir)
	s := &State{Display: 77}
	if err := proc.Record(dir, s, KeyChrome, cmd.Process.Pid); err != nil {
		t.Fatal(err)
	}
	got, err := Load(dir)
	if err != nil || !proc.Alive(got, KeyChrome) {
		t.Fatalf("not alive: %+v %v", got, err)
	}
	if proc.Alive(got, KeyXephyr) {
		t.Error("xephyr alive")
	}
	// Another boot, or another start time: a reused pid.
	other := *got
	other.BootID = "other-boot"
	if proc.Alive(&other, KeyChrome) {
		t.Error("alive across a reboot")
	}
	other = *got
	other.Starts = map[string]uint64{KeyChrome: got.Starts[KeyChrome] + 1}
	if proc.Alive(&other, KeyChrome) {
		t.Error("alive with another start time")
	}
	// A state written by a version that recorded pids only.
	if !proc.Alive(&State{Chrome: cmd.Process.Pid}, KeyChrome) {
		t.Error("pid-only state")
	}
	cmd.Process.Kill()
	cmd.Wait()
	if proc.Alive(got, KeyChrome) {
		t.Error("alive after exit")
	}
}

func TestMeta(t *testing.T) {
	dir := t.TempDir()
	if m, err := LoadMeta(dir); err != nil || len(m) != 0 {
		t.Fatalf("%v %v", m, err)
	}
	SetMeta(dir, Meta{"profile": nil, "purpose": "discord", "hosts": []any{"discord.com"}})
	SetMeta(dir, Meta{"device": "D"})
	m, _ := LoadMeta(dir)
	if src, known := m.Source(); !known || src != "" || m.Purpose() != "discord" || m.Device() != "D" || m["hosts"] == nil {
		t.Errorf("meta %v", m)
	}
}

func TestLockSerialises(t *testing.T) {
	p := testPaths(t)
	l, err := p.TakeLock()
	if err != nil {
		t.Fatal(err)
	}
	got := make(chan bool)
	go func() {
		l2, err := p.TakeLock()
		if err == nil {
			l2.Release()
		}
		got <- true
	}()
	select {
	case <-got:
		t.Fatal("second lock taken while the first is held")
	case <-time.After(300 * time.Millisecond):
	}
	l.Release()
	select {
	case <-got:
	case <-time.After(5 * time.Second):
		t.Fatal("second lock never taken")
	}
}

// Every read-modify-write of a grant holds the grants lock and reads the
// grant again under it, so a Revoke that comes in the middle of an update
// waits for it and then removes the Chrome: it is never written back.
func TestUpdateGrantIsLocked(t *testing.T) {
	p := mustPaths(t, map[string]string{"HOME": t.TempDir(), RuntimeEnv: t.TempDir()})
	if err := p.GrantChrome("s", "a", "/d/a", "A"); err != nil {
		t.Fatal(err)
	}
	revoked := make(chan error)
	err := p.UpdateGrant("s", func(g *Grant) *Grant {
		go func() { revoked <- p.Revoke("/d/a") }()
		select {
		case err := <-revoked:
			t.Errorf("Revoke did not wait for the update: %v", err)
		case <-time.After(100 * time.Millisecond):
		}
		g.Selected, g.SelectedDevice = true, "A"
		return g
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := <-revoked; err != nil {
		t.Fatal(err)
	}
	if g, _ := p.LoadGrant("s"); g != nil {
		t.Errorf("the revoked Chrome is still granted: %+v", g)
	}
	// The update sees the grant as it is under the lock: none.
	called := false
	if err := p.UpdateGrant("s", func(g *Grant) *Grant { called = g == nil; return g }); err != nil || !called {
		t.Errorf("%v %v", err, called)
	}
	if _, err := os.Stat(p.GrantFile("s")); !os.IsNotExist(err) {
		t.Errorf("a nil update wrote a grant: %v", err)
	}
}

func TestDeselect(t *testing.T) {
	p := mustPaths(t, map[string]string{"HOME": t.TempDir(), RuntimeEnv: t.TempDir()})
	p.GrantChrome("s", "a", "/d/a", "A")
	p.GrantChrome("s", "b", "/d/b", "B")
	p.GrantChrome("t", "b", "/d/b", "B")
	for sid, dev := range map[string]string{"s": "A", "t": "B"} {
		p.UpdateGrant(sid, func(g *Grant) *Grant { g.Selected, g.SelectedDevice = true, dev; return g })
	}
	if err := p.Deselect("/d/a"); err != nil {
		t.Fatal(err)
	}
	s, _ := p.LoadGrant("s")
	u, _ := p.LoadGrant("t")
	if s.Selection() != "" || len(s.All()) != 2 || u.Selection() != "B" {
		t.Errorf("%+v %+v", s, u)
	}
}

// MkPrivateDir makes the directory 0700, tightening one that exists, and
// refuses a symbolic link in its place.
func TestMkPrivateDir(t *testing.T) {
	root := t.TempDir()
	open := filepath.Join(root, "open")
	os.Mkdir(open, 0o755)
	if err := MkPrivateDir(open); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(open); fi.Mode().Perm() != 0o700 {
		t.Errorf("mode %v", fi.Mode())
	}
	link := filepath.Join(root, "link")
	os.Symlink(open, link)
	if err := MkPrivateDir(link); err == nil {
		t.Error("a symbolic link was taken")
	}
}

// The override is not an XDG variable and is not read as one: it is there
// to keep the caller off the real sessions' records, so a value that is
// not an absolute path is a usage error and there are no paths, whatever
// XDG_RUNTIME_DIR holds. An empty one is no override.
func TestRelativeRuntimeOverrideIsAnError(t *testing.T) {
	for _, rel := range []string{"rel", "./rel", "../rel", "~/run", " /run/x"} {
		for _, xdg := range []string{"", "/run/user/1", "rel"} {
			got, err := NewPaths(map[string]string{"HOME": "/h", RuntimeEnv: rel, "XDG_RUNTIME_DIR": xdg})
			if err == nil || !usage.Is(err) || got != (Paths{}) {
				t.Errorf("%s=%q, XDG_RUNTIME_DIR=%q: %+v, %v; want a usage error and no paths", RuntimeEnv, rel, xdg, got, err)
				continue
			}
			for _, part := range []string{RuntimeEnv, strconv.Quote(rel), "absolute path"} {
				if !strings.Contains(err.Error(), part) {
					t.Errorf("%s=%q: %q does not say %s", RuntimeEnv, rel, err, part)
				}
			}
		}
	}
	for _, tc := range []struct{ over, xdg, want string }{
		{"/o", "/run/user/1", "/o"},
		{"/o", "", "/o"},
		{"", "/run/user/1", "/run/user/1"},
		{"", "", "/h/.cache"},
	} {
		got, err := NewPaths(map[string]string{"HOME": "/h", RuntimeEnv: tc.over, "XDG_RUNTIME_DIR": tc.xdg})
		if err != nil || got.Runtime != tc.want {
			t.Errorf("%s=%q, XDG_RUNTIME_DIR=%q: Runtime = %q, %v; want %q", RuntimeEnv, tc.over, tc.xdg, got.Runtime, err, tc.want)
		}
	}
}

// A relative path in an XDG variable is ignored, as the specification
// says: the directory is the one used when the variable is unset. The
// records must be the same ones from whatever directory claude-chrome and
// its hook are run in.
func TestRelativeXDGPathsAreIgnored(t *testing.T) {
	want := mustPaths(t, map[string]string{"HOME": "/h"})
	if want.ConfigHome != "/h/.config" || want.CacheHome != "/h/.cache" || want.DataHome != "/h/.local/share" || want.Runtime != "/h/.cache" {
		t.Fatalf("the defaults: %+v", want)
	}
	for _, rel := range []string{"rel", "./rel", "../rel"} {
		got := mustPaths(t, map[string]string{"HOME": "/h", "XDG_CONFIG_HOME": rel, "XDG_CACHE_HOME": rel,
			"XDG_DATA_HOME": rel, "XDG_RUNTIME_DIR": rel})
		if got != want {
			t.Errorf("every XDG variable %q: %+v, want %+v", rel, got, want)
		}
		if got := mustPaths(t, map[string]string{"HOME": "/h", RuntimeEnv: "/o", "XDG_RUNTIME_DIR": rel}); got.Runtime != "/o" {
			t.Errorf("%s=/o with XDG_RUNTIME_DIR=%q: Runtime = %q", RuntimeEnv, rel, got.Runtime)
		}
	}
	abs := mustPaths(t, map[string]string{"HOME": "/h", "XDG_CONFIG_HOME": "/c", "XDG_CACHE_HOME": "/k",
		"XDG_DATA_HOME": "/d", "XDG_RUNTIME_DIR": "/r"})
	if abs != (Paths{Home: "/h", ConfigHome: "/c", CacheHome: "/k", DataHome: "/d", Runtime: "/r"}) {
		t.Errorf("absolute ones: %+v", abs)
	}
}

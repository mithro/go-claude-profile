package display

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mithro/go-claude-profile/internal/chrome/state"
	"github.com/mithro/go-claude-profile/internal/chrome/sys"
	"github.com/mithro/go-claude-profile/internal/chrome/sys/systest"
	"github.com/mithro/go-claude-profile/internal/config"
	"github.com/mithro/go-claude-profile/internal/x11"
)

type world struct {
	h       *Host
	exec    *systest.Exec
	files   map[string]bool // paths Exists reports
	owners  map[int]int     // display -> uid of its server
	answers map[string]bool // displays that answer
	logins  string          // loginctl list-sessions output
	shows   map[string]string
	systemd bool
}

func newWorld(t *testing.T) *world {
	root := t.TempDir()
	w := &world{exec: systest.New(t), files: map[string]bool{}, owners: map[int]int{}, answers: map[string]bool{},
		shows: map[string]string{}, systemd: true}
	paths := state.NewPaths(map[string]string{"HOME": filepath.Join(root, "home"), state.RuntimeEnv: filepath.Join(root, "run")})
	var mu sync.Mutex
	w.exec.Answer = func(c sys.Cmd) sys.Result {
		mu.Lock()
		defer mu.Unlock()
		a := strings.Join(c.Argv, " ")
		switch {
		case a == "systemctl --user show-environment":
			if w.systemd {
				return sys.Result{}
			}
			return sys.Result{Code: 1}
		case a == "loginctl list-sessions --no-legend":
			return sys.Result{Stdout: w.logins}
		case strings.HasPrefix(a, "loginctl show-session "):
			return sys.Result{Stdout: w.shows[c.Argv[2]]}
		}
		return sys.Result{}
	}
	w.h = &Host{Exec: w.exec, Proc: state.Proc{Root: "/proc"}, Paths: paths, Env: map[string]string{"HOME": paths.Home},
		Hostname: "testhost", UID: 1000, Self: "/usr/bin/claude-chrome", DisplayBase: 40,
		Exists: func(p string) bool { mu.Lock(); defer mu.Unlock(); return w.files[p] },
		PeerUIDs: func(n int) map[string]int {
			if uid, ok := w.owners[n]; ok {
				return map[string]int{fmt.Sprintf("@/tmp/.X11-unix/X%d", n): uid}
			}
			return nil
		},
		Answers: func(d, xa string) error {
			if w.answers[d] {
				return nil
			}
			return errors.New("refused")
		},
		Sleep: func(time.Duration) {},
		Warn:  func(string, ...any) {},
	}
	// Xephyr makes its socket as soon as it is spawned.
	w.exec.OnSpawn = func(c sys.Cmd) error {
		for i, a := range c.Argv {
			if a == "Xephyr" {
				mu.Lock()
				w.files[x11.SocketDir+"/X"+strings.TrimPrefix(c.Argv[i+1], ":")] = true
				mu.Unlock()
			}
		}
		return nil
	}
	return w
}

func (w *world) desktop(n int) {
	w.owners[n] = 1000
	w.answers[fmt.Sprintf(":%d", n)] = true
}

func TestChoose(t *testing.T) {
	t.Run("the caller's DISPLAY", func(t *testing.T) {
		w := newWorld(t)
		w.desktop(0)
		w.h.Env["DISPLAY"] = ":0"
		w.h.Env["XAUTHORITY"] = "/x/auth"
		d, xa, err := w.h.Choose(config.DisplayAuto, -1)
		if d != ":0" || xa != "/x/auth" || err != nil {
			t.Errorf("%s %s %v", d, xa, err)
		}
	})
	t.Run("another user's display is not used; an x11 session is", func(t *testing.T) {
		w := newWorld(t)
		w.desktop(1)
		w.owners[0] = 0
		w.answers[":0"] = true
		w.h.Env["DISPLAY"] = ":0"
		w.logins = "3 1000 someone seat0 tty2\n4 1001 other seat0 tty3\n"
		w.shows["3"] = "Type=x11\nDisplay=:1\nActive=yes\n"
		w.shows["4"] = "Type=x11\nDisplay=:9\nActive=yes\n"
		d, _, err := w.h.Choose(config.DisplayAuto, -1)
		if d != ":1" || err != nil {
			t.Errorf("%s %v", d, err)
		}
	})
	t.Run("claude-chrome's own display is not a desktop", func(t *testing.T) {
		w := newWorld(t)
		w.desktop(41)
		w.h.Env["DISPLAY"] = ":41"
		if _, _, err := w.h.Choose(config.DisplayAuto, 41); err == nil || !strings.Contains(err.Error(), "own nested display") {
			t.Errorf("%v", err)
		}
	})
	t.Run("a display that does not answer", func(t *testing.T) {
		w := newWorld(t)
		w.owners[0] = 1000
		w.h.Env["DISPLAY"] = ":0"
		if _, _, err := w.h.Choose(config.DisplayAuto, -1); err == nil || !strings.Contains(err.Error(), "does not answer") {
			t.Errorf("%v", err)
		}
	})
	t.Run("wayland sessions are not nested in", func(t *testing.T) {
		w := newWorld(t)
		w.logins = "3 1000 someone seat0 tty2\n"
		w.shows["3"] = "Type=wayland\nDisplay=\nActive=yes\n"
		_, _, err := w.h.Choose(config.DisplayAuto, -1)
		if err == nil || !strings.Contains(err.Error(), NotYet) {
			t.Errorf("%v", err)
		}
	})
	t.Run("xephyr mode without a desktop", func(t *testing.T) {
		w := newWorld(t)
		_, _, err := w.h.Choose(config.DisplayXephyr, -1)
		if err == nil || !strings.Contains(err.Error(), "display.mode is xephyr") {
			t.Errorf("%v", err)
		}
	})
	t.Run("vnc mode is not yet supported", func(t *testing.T) {
		w := newWorld(t)
		w.desktop(0)
		w.h.Env["DISPLAY"] = ":0"
		_, _, err := w.h.Choose(config.DisplayVNC, -1)
		if err == nil || !strings.Contains(err.Error(), NotYet) {
			t.Errorf("%v", err)
		}
	})
}

func (w *world) spawned() []string {
	var out []string
	for _, s := range w.exec.Spawned {
		for _, a := range s.Cmd.Argv {
			if a == "Xephyr" || a == "clipbridge" {
				out = append(out, a)
			}
		}
	}
	return out
}

func TestEnsure(t *testing.T) {
	t.Run("started once and reused", func(t *testing.T) {
		w := newWorld(t)
		w.desktop(0)
		w.h.Env["DISPLAY"] = ":0"
		a, err := w.h.Ensure(config.DisplayAuto, 10, 10)
		if err != nil {
			t.Fatal(err)
		}
		b, err := w.h.Ensure(config.DisplayAuto, 10, 10)
		if err != nil {
			t.Fatal(err)
		}
		if a.Display != 40 || a.Display != b.Display || a.Xephyr != b.Xephyr || a.Host != ":0" {
			t.Errorf("%+v %+v", a, b)
		}
		if got := w.spawned(); !slices.Equal(got, []string{"Xephyr", "clipbridge"}) {
			t.Errorf("spawned %v", got)
		}
		x := w.exec.Spawned[0].Cmd
		if x.Argv[0] != "systemd-run" || !slices.Contains(x.Env, "DISPLAY=:0") || !slices.Contains(x.Argv, "-noreset") {
			t.Errorf("Xephyr %v", x)
		}
		cb := w.exec.Spawned[1].Cmd.Argv
		if !slices.Equal(cb[len(cb)-4:], []string{"/usr/bin/claude-chrome", "clipbridge", ":0", ":40"}) {
			t.Errorf("bridge %v", cb)
		}
	})
	t.Run("a dead bridge is restarted without a new window", func(t *testing.T) {
		w := newWorld(t)
		w.desktop(0)
		w.h.Env["DISPLAY"] = ":0"
		st, _ := w.h.Ensure(config.DisplayAuto, 10, 10)
		w.exec.Signal(st.Clipbridge, 9)
		for w.h.Proc.Alive(st, state.KeyClipbridge) {
			time.Sleep(10 * time.Millisecond)
		}
		w.h.Ensure(config.DisplayAuto, 10, 10)
		if got := w.spawned(); !slices.Equal(got, []string{"Xephyr", "clipbridge", "clipbridge"}) {
			t.Errorf("spawned %v", got)
		}
	})
	t.Run("free display numbers are skipped", func(t *testing.T) {
		w := newWorld(t)
		w.desktop(0)
		w.h.Env["DISPLAY"] = ":0"
		w.files[x11.SocketDir+"/X40"] = true
		w.files["/tmp/.X41-lock"] = true
		st, err := w.h.Ensure(config.DisplayAuto, 10, 10)
		if err != nil || st.Display != 42 {
			t.Errorf("%+v %v", st, err)
		}
	})
	t.Run("Xephyr that does not come up is stopped", func(t *testing.T) {
		w := newWorld(t)
		w.desktop(0)
		w.h.Env["DISPLAY"] = ":0"
		w.exec.OnSpawn = nil
		if _, err := w.h.Ensure(config.DisplayAuto, 10, 10); err == nil || !strings.Contains(err.Error(), "did not start") {
			t.Errorf("%v", err)
		}
		if st, _ := state.Load(w.h.Paths.DisplayDir()); st != nil {
			t.Errorf("state left: %+v", st)
		}
	})
	t.Run("missing Xephyr names the package", func(t *testing.T) {
		w := newWorld(t)
		w.desktop(0)
		w.h.Env["DISPLAY"] = ":0"
		w.exec.Missing = []string{"Xephyr"}
		if _, err := w.h.Ensure(config.DisplayAuto, 10, 10); err == nil || !strings.Contains(err.Error(), "apt install xserver-xephyr") {
			t.Errorf("%v", err)
		}
	})
	t.Run("without systemd, no scope", func(t *testing.T) {
		w := newWorld(t)
		w.systemd = false
		if got := w.h.Scoped([]string{"prog", "--flag"}, nil, ""); !slices.Equal(got, []string{"prog", "--flag"}) {
			t.Errorf("%v", got)
		}
		w.systemd = true
		got := w.h.Scoped([]string{"prog", "--flag"}, config.Limits{"MemoryMax": "2G", "CPUQuota": "25%"}, "")
		want := []string{"systemd-run", "--user", "--scope", "--quiet", "--collect", "-p", "CPUQuota=25%", "-p", "MemoryMax=2G", "--", "prog", "--flag"}
		if !slices.Equal(got, want) {
			t.Errorf("%v", got)
		}
	})
	t.Run("stopping a browser leaves the server", func(t *testing.T) {
		w := newWorld(t)
		w.desktop(0)
		w.h.Env["DISPLAY"] = ":0"
		st, _ := w.h.Ensure(config.DisplayAuto, 10, 10)
		dir := t.TempDir()
		// As an old version recorded it: server pids in the browser's state.
		old := &state.State{Xephyr: st.Xephyr, Clipbridge: st.Clipbridge, Starts: st.Starts, BootID: st.BootID}
		w.h.StopRecorded(dir, old, []string{state.KeyChrome})
		if !w.h.Proc.Alive(st, state.KeyXephyr) || !w.h.Proc.Alive(st, state.KeyClipbridge) {
			t.Error("server stopped")
		}
	})
}

func TestParseSession(t *testing.T) {
	s := ParseSession("7", "Type=x11\nDisplay=:3\nActive=no\n")
	if s != (Session{ID: "7", Type: "x11", Display: ":3"}) {
		t.Errorf("%+v", s)
	}
}

func TestBridge(t *testing.T) {
	e := systest.New(t)
	clip := map[string]string{":0": "", ":40": ""}
	var puts []string
	e.Answer = func(c sys.Cmd) sys.Result {
		var d string
		for _, kv := range c.Env {
			if v, ok := strings.CutPrefix(kv, "DISPLAY="); ok {
				d = v
			}
		}
		if c.Argv[1] == "-o" {
			return sys.Result{Stdout: clip[d]}
		}
		data, _ := readAll(c)
		puts = append(puts, d+" "+c.Argv[3]+" "+data)
		clip[d] = data
		return sys.Result{}
	}
	b := &Bridge{Exec: e, Env: []string{"DISPLAY=:9", "HOME=/h"}, Host: ":0", Nested: ":40"}
	var last [2]string
	clip[":0"] = "dummy-one"
	b.Step(&last)
	if !slices.Equal(puts, []string{":40 clipboard dummy-one", ":40 primary dummy-one"}) {
		t.Errorf("%v", puts)
	}
	puts = nil
	b.Step(&last)
	if len(puts) != 0 {
		t.Errorf("copied again: %v", puts)
	}
	clip[":40"] = "dummy-two"
	b.Step(&last)
	if !slices.Equal(puts, []string{":0 clipboard dummy-two"}) {
		t.Errorf("%v", puts)
	}
}

func readAll(c sys.Cmd) (string, error) {
	if c.Stdin == nil {
		return "", nil
	}
	var sb strings.Builder
	buf := make([]byte, 256)
	for {
		n, err := c.Stdin.Read(buf)
		sb.Write(buf[:n])
		if err != nil {
			return sb.String(), nil
		}
	}
}

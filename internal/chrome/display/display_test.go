package display

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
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
	// sock is what the VNC socket's SO_PEERCRED and mode report; its pid
	// 0 means the recorded Xtigervnc's.
	sock sockInfo
	// xephyrUID is the uid a started Xephyr's sockets report.
	xephyrUID int
}

func newWorld(t *testing.T) *world {
	root := t.TempDir()
	w := &world{exec: systest.New(t), files: map[string]bool{}, owners: map[int]int{}, answers: map[string]bool{},
		shows: map[string]string{}, systemd: true}
	paths, err := state.NewPaths(map[string]string{"HOME": filepath.Join(root, "home"), state.RuntimeEnv: filepath.Join(root, "run")})
	if err != nil {
		t.Fatal(err)
	}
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
			mu.Lock()
			defer mu.Unlock()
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
	// Xephyr makes its sockets as soon as it is spawned, as xephyrUID.
	w.xephyrUID = 1000
	w.exec.OnSpawn = func(c sys.Cmd) error {
		for i, a := range c.Argv {
			if a == "Xephyr" {
				mu.Lock()
				n, _ := strconv.Atoi(strings.TrimPrefix(c.Argv[i+1], ":"))
				w.files[fmt.Sprintf("%s/X%d", x11.SocketDir, n)] = true
				w.owners[n] = w.xephyrUID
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
	t.Run("every cookie file's refusal is reported, not only the last", func(t *testing.T) {
		w := newWorld(t)
		w.h.Env["DISPLAY"] = ":0"
		w.h.Env["XAUTHORITY"] = "/x/auth"
		w.owners[0] = 1000
		w.h.Answers = func(d, xa string) error { return errors.New("refused with " + xa) }
		_, _, err := w.h.Choose(config.DisplayXephyr, -1)
		if err == nil || !strings.Contains(err.Error(), "refused with /x/auth") ||
			!strings.Contains(err.Error(), "refused with "+filepath.Join(w.h.Paths.Home, ".Xauthority")) {
			t.Errorf("%v", err)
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
		var nd *NoDesktop
		if !errors.As(err, &nd) || !strings.Contains(err.Error(), "set display.mode to auto or vnc in config.local.json") {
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
	t.Run("vnc mode nests in no desktop", func(t *testing.T) {
		w := newWorld(t)
		w.desktop(0)
		w.h.Env["DISPLAY"] = ":0"
		_, _, err := w.h.Choose(config.DisplayVNC, -1)
		if err == nil || !strings.Contains(err.Error(), "display.mode is vnc") {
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
		w.h.Env["XAUTHORITY"] = "/x/auth"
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
		auth := filepath.Join(w.h.Paths.DisplayDir(), "Xauthority")
		if !slices.Equal(cb[len(cb)-8:], []string{"/usr/bin/claude-chrome", "clipbridge", "--host-xauthority", "/x/auth",
			"--nested-xauthority", auth, ":0", ":40"}) {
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

// The nested display takes clients with its own cookie only: Xephyr runs
// with -auth and a fresh cookie in a 0600 file, which nothing puts on a
// command line.
func TestNestedDisplayCookie(t *testing.T) {
	w := newWorld(t)
	w.desktop(0)
	w.h.Env["DISPLAY"] = ":0"
	st, err := w.h.Ensure(config.DisplayAuto, 10, 10)
	if err != nil {
		t.Fatal(err)
	}
	auth := w.h.NestedXAuthority()
	if auth != filepath.Join(w.h.Paths.DisplayDir(), "Xauthority") {
		t.Fatalf("%q", auth)
	}
	fi, err := os.Stat(auth)
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("%v %v", fi, err)
	}
	data, _ := os.ReadFile(auth)
	c := x11.FindCookie(data, st.Display, "testhost")
	wild := x11.FindCookie(data, st.Display, "elsewhere")
	if c == nil || len(c.Data) != 16 || wild == nil || string(wild.Data) != string(c.Data) {
		t.Fatalf("%+v %+v", c, wild)
	}
	x := w.exec.Spawned[0].Cmd
	i := slices.Index(x.Argv, "-auth")
	if i < 0 || x.Argv[i+1] != auth {
		t.Errorf("Xephyr %v", x.Argv)
	}
	hex := fmt.Sprintf("%x", c.Data)
	for _, s := range w.exec.Spawned {
		if strings.Contains(strings.Join(append(s.Cmd.Argv, s.Cmd.Env...), " "), hex) {
			t.Errorf("the cookie is on a command line or in an environment: %v", s.Cmd.Argv)
		}
	}
	// A new display gets a new cookie.
	w.h.StopRecorded(w.h.Paths.DisplayDir(), st, []string{state.KeyClipbridge, state.KeyXephyr})
	if _, err := os.Stat(auth); !os.IsNotExist(err) {
		t.Errorf("cookie left after the display: %v", err)
	}
}

// Every socket of the nested display must be this user's: a display number
// another server answers on (even only on the abstract socket) is skipped,
// and a display whose sockets turn out to be someone else's is refused, when
// started and when reused.
func TestNestedDisplayOwnership(t *testing.T) {
	t.Run("a number answering on its abstract socket is skipped", func(t *testing.T) {
		w := newWorld(t)
		w.desktop(0)
		w.h.Env["DISPLAY"] = ":0"
		w.owners[40] = 1000 // no socket file or lock, but it answers
		st, err := w.h.Ensure(config.DisplayAuto, 10, 10)
		if err != nil || st.Display != 41 {
			t.Errorf("%+v %v", st, err)
		}
	})
	t.Run("another user's server on the new display is refused", func(t *testing.T) {
		w := newWorld(t)
		w.desktop(0)
		w.h.Env["DISPLAY"] = ":0"
		w.xephyrUID = 0
		_, err := w.h.Ensure(config.DisplayAuto, 10, 10)
		if err == nil || !strings.Contains(err.Error(), "uid 0") {
			t.Fatalf("%v", err)
		}
		if st, _ := state.Load(w.h.Paths.DisplayDir()); st != nil {
			t.Errorf("state left: %+v", st)
		}
		if slices.Contains(w.spawned(), "clipbridge") {
			t.Error("bridge started")
		}
	})
	t.Run("a reused display is checked again", func(t *testing.T) {
		w := newWorld(t)
		w.desktop(0)
		w.h.Env["DISPLAY"] = ":0"
		st, err := w.h.Ensure(config.DisplayAuto, 10, 10)
		if err != nil {
			t.Fatal(err)
		}
		w.owners[st.Display] = 0
		if _, err := w.h.Ensure(config.DisplayAuto, 10, 10); err == nil || !strings.Contains(err.Error(), "uid 0") {
			t.Errorf("%v", err)
		}
	})
}

// The clipboard bridge is started only towards a checked desktop: the one
// Choose picked, with its Xauthority; never an unchecked $DISPLAY.
func TestBridgeHostIsChecked(t *testing.T) {
	w := newWorld(t)
	w.desktop(0)
	w.h.Env["DISPLAY"] = ":0"
	st, err := w.h.Ensure(config.DisplayAuto, 10, 10)
	if err != nil {
		t.Fatal(err)
	}
	// As the Python recorded a display: no host. And the bridge died.
	st.Host, st.HostXAuth = "", ""
	state.Save(w.h.Paths.DisplayDir(), st)
	w.exec.Signal(st.Clipbridge, 9)
	for w.h.Proc.Alive(st, state.KeyClipbridge) {
		time.Sleep(10 * time.Millisecond)
	}
	w.owners[0] = 0 // DISPLAY is someone else's now
	w.logins = "3 1000 someone seat0 tty2\n"
	w.shows["3"] = "Type=x11\nDisplay=:1\nActive=yes\n"
	w.desktop(1)
	if _, err := w.h.Ensure(config.DisplayAuto, 10, 10); err != nil {
		t.Fatal(err)
	}
	cb := w.exec.Spawned[len(w.exec.Spawned)-1].Cmd.Argv
	if cb[len(cb)-2] != ":1" {
		t.Errorf("bridge to an unchecked display: %v", cb)
	}
	// With no usable desktop at all, the bridge is refused.
	st, _ = state.Load(w.h.Paths.DisplayDir())
	st.Host = ""
	state.Save(w.h.Paths.DisplayDir(), st)
	w.exec.Signal(st.Clipbridge, 9)
	for w.h.Proc.Alive(st, state.KeyClipbridge) {
		time.Sleep(10 * time.Millisecond)
	}
	w.logins = ""
	n := len(w.exec.Spawned)
	if _, err := w.h.Ensure(config.DisplayAuto, 10, 10); err == nil || !strings.Contains(err.Error(), "clipboard") {
		t.Errorf("%v", err)
	}
	if len(w.exec.Spawned) != n {
		t.Error("bridge started")
	}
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
	b := &Bridge{Exec: e, Env: []string{"DISPLAY=:9", "XAUTHORITY=/caller", "HOME=/h"}, Host: ":0", Nested: ":40",
		HostXAuth: "/host/auth", NestedXAuth: "/nested/auth"}
	var last [2]string
	clip[":0"] = "dummy-one"
	b.Step(&last)
	// Each side's xclip has that display's Xauthority, never the caller's.
	for _, c := range e.Ran {
		d, xa := "", ""
		for _, kv := range c.Env {
			if v, ok := strings.CutPrefix(kv, "DISPLAY="); ok {
				d = v
			}
			if v, ok := strings.CutPrefix(kv, "XAUTHORITY="); ok {
				xa = v
			}
		}
		if (d == ":0") != (xa == "/host/auth") || (d == ":40") != (xa == "/nested/auth") {
			t.Errorf("%s with %s: %v", d, xa, c.Env)
		}
	}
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

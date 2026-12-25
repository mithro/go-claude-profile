//go:build chromelive

package chromecli

// The live test runs claude-chrome against real programs on private
// displays: an Xvfb (from :70 up) stands in for the desktop, a private
// dbus-daemon with xdg-desktop-portal stands in for the session bus, and
// the launcher starts a real Xephyr, clipboard bridge, xdg-dbus-proxy and
// Chrome on a fresh profile under ./_tmp, in real systemd user scopes with a
// real logout guard unit. Only Claude Code is faked: `claude auth status`
// and its browser MCP server.
//
// Sockets go in a short directory of their own under $XDG_RUNTIME_DIR,
// as Unix socket paths are limited to 107 bytes and ./_tmp is too deep.
//
// CHROMELIVE_SHOTS=DIR keeps screenshots of the nested display there.

import (
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/mithro/go-claude-profile/internal/chrome/launcher"
	"github.com/mithro/go-claude-profile/internal/chrome/mcp"
	"github.com/mithro/go-claude-profile/internal/chrome/state"
	"github.com/mithro/go-claude-profile/internal/chrome/sys"
	"github.com/mithro/go-claude-profile/internal/chrome/theme"
	"github.com/mithro/go-claude-profile/internal/colour"
	"github.com/mithro/go-claude-profile/internal/x11"
)

const liveAccount = "live@example.com"

// liveExec runs real programs, but never Claude Code.
type liveExec struct{ sys.OS }

func (e liveExec) Run(c sys.Cmd) (sys.Result, error) {
	if filepath.Base(c.Argv[0]) == "claude" {
		if slices.Equal(c.Argv[1:], []string{"auth", "status"}) {
			return sys.Result{Stdout: fmt.Sprintf(`{"loggedIn": true, "email": %q}`, liveAccount)}, nil
		}
		return sys.Result{}, fmt.Errorf("the live test never runs claude %v", c.Argv[1:])
	}
	return e.OS.Run(c)
}

func (e liveExec) Pipe(c sys.Cmd) (*sys.Pipe, error) {
	return nil, fmt.Errorf("the live test never pipes %v", c.Argv)
}

// liveMCP lists the Chrome's device while it runs, and records a probe's
// tab in its session files, as the real extension would.
type liveMCP struct {
	l    *launcher.Launcher
	mu   *sync.Mutex
	tabs *[]int
}

func (m liveMCP) Close() {}

func (m liveMCP) Call(name string, a map[string]any) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	dest := m.l.Cfg.Chromes["live"].UserDataDir(m.l.Paths.Home, "live")
	switch name {
	case "list_connected_browsers":
		st, _ := state.Load(dest)
		if st == nil || !m.l.Proc.Alive(st, state.KeyChrome) {
			return "[]", nil
		}
		return `[{"deviceId": "live-dev", "connectedAt": 1}]`, nil
	case "select_browser":
		return "Selected browser", nil
	case "tabs_create_mcp":
		m.open(dest)
	case "tabs_context_mcp":
		if a["createIfEmpty"] == true && len(*m.tabs) == 0 {
			m.open(dest)
		}
	case "tabs_close_mcp":
		*m.tabs = nil
	}
	var avail []map[string]int
	for _, t := range *m.tabs {
		avail = append(avail, map[string]int{"tabId": t})
	}
	b, _ := json.Marshal(map[string]any{"availableTabs": avail})
	return string(b), nil
}

func (m liveMCP) open(dest string) {
	t := 4242 + len(*m.tabs)
	*m.tabs = append(*m.tabs, t)
	d := filepath.Join(dest, "Default", "Sessions")
	os.MkdirAll(d, 0o700)
	os.WriteFile(filepath.Join(d, "Session_live_test"), binary.LittleEndian.AppendUint32([]byte("t"), uint32(t)), 0o600)
}

type live struct {
	t        *testing.T
	root, rt string // ./_tmp dir, short socket dir
	bin      string // the built claude-chrome
	host     int    // the Xvfb display
	vnc      int    // the VNC display, in VNC mode
	cookie   string // its Xauthority file
	env      map[string]string
	prefix   string // the logout guard units' name prefix
	procs    []*exec.Cmd
	shots    string
	shotN    int
}

func randHex(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func need(t *testing.T, progs ...string) {
	for _, p := range progs {
		if _, err := exec.LookPath(p); err != nil {
			t.Skipf("%s is not installed", p)
		}
	}
}

func freeDisplay(from int) int {
	for n := from; ; n++ {
		_, e1 := os.Lstat(fmt.Sprintf("/tmp/.X11-unix/X%d", n))
		_, e2 := os.Lstat(fmt.Sprintf("/tmp/.X%d-lock", n))
		if e1 != nil && e2 != nil {
			return n
		}
	}
}

func (w *live) run(name string, args ...string) string {
	w.t.Helper()
	cmd := exec.Command(name, args...)
	cmd.Env = w.envList(nil)
	out, err := cmd.CombinedOutput()
	if err != nil {
		w.t.Fatalf("%s %v: %v\n%s", name, args, err, out)
	}
	return string(out)
}

func (w *live) envList(set map[string]string) []string {
	m := map[string]string{}
	for k, v := range w.env {
		m[k] = v
	}
	for k, v := range set {
		m[k] = v
	}
	var out []string
	for k, v := range m {
		out = append(out, k+"="+v)
	}
	return out
}

// background starts a helper the test stops at the end.
func (w *live) background(env []string, name string, args ...string) *exec.Cmd {
	w.t.Helper()
	cmd := exec.Command(name, args...)
	cmd.Env = env
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	log, err := os.Create(filepath.Join(w.root, filepath.Base(name)+".log"))
	if err != nil {
		w.t.Fatal(err)
	}
	cmd.Stdout, cmd.Stderr = log, log
	if err := cmd.Start(); err != nil {
		w.t.Fatal(err)
	}
	w.procs = append(w.procs, cmd)
	return cmd
}

func waitFor(t *testing.T, what string, d time.Duration, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(d); !ok(); time.Sleep(100 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}

func newLive(t *testing.T) *live { return newLiveWith(t, false) }

// newLiveWith sets up a live test: with vnc, for claude-chrome's own VNC
// display (pinned to a free display from :70 up), without a desktop.
func newLiveWith(t *testing.T, vnc bool) *live {
	if vnc {
		need(t, "Xtigervnc", "xdg-dbus-proxy", "google-chrome", "dbus-daemon", "/usr/libexec/xdg-desktop-portal",
			"systemd-run", "systemctl")
	} else {
		need(t, "Xvfb", "Xephyr", "xauth", "xclip", "xdotool", "xdg-dbus-proxy", "google-chrome", "dbus-daemon",
			"/usr/libexec/xdg-desktop-portal", "/usr/libexec/xdg-desktop-portal-gtk", "systemd-run", "systemctl")
	}
	if out, err := exec.Command("systemctl", "--user", "is-system-running").CombinedOutput(); err != nil &&
		!strings.Contains(string(out), "degraded") {
		t.Skipf("no systemd user manager: %s", out)
	}
	runtime := os.Getenv("XDG_RUNTIME_DIR")
	if runtime == "" {
		t.Skip("XDG_RUNTIME_DIR is not set")
	}
	cwd, _ := os.Getwd()
	root := t.TempDir() // under ./_tmp: the Makefile sets TMPDIR
	if !strings.HasPrefix(root, filepath.Dir(filepath.Dir(cwd))) {
		t.Fatalf("TMPDIR must be the worktree's ./_tmp, not %s", root)
	}
	tag := randHex(4)
	w := &live{t: t, root: root, rt: filepath.Join(runtime, "ccl-"+tag), prefix: "claude-chrome-livetest-" + tag + "-close-",
		shots: os.Getenv("CHROMELIVE_SHOTS")}
	if err := os.Mkdir(w.rt, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(w.cleanup)
	if err := os.Mkdir(filepath.Join(w.rt, "t"), 0o700); err != nil {
		t.Fatal(err)
	}

	w.bin = filepath.Join(root, "claude-chrome")
	build := exec.Command("go", "build", "-o", w.bin, "../../cmd/claude-chrome")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}

	home := filepath.Join(root, "home")
	w.env = map[string]string{"HOME": home, "XDG_CONFIG_HOME": filepath.Join(home, ".config"),
		"XDG_DATA_HOME": filepath.Join(home, ".local", "share"), "XDG_CACHE_HOME": filepath.Join(home, ".cache"),
		"XDG_RUNTIME_DIR": runtime, state.RuntimeEnv: filepath.Join(w.rt, "r"), "TMPDIR": filepath.Join(w.rt, "t"),
		"PATH": os.Getenv("PATH"), "LANG": "C.UTF-8", "CLAUDE_CODE_SESSION_ID": "live-" + tag, "CLAUDE_CHROMES": "live"}
	os.MkdirAll(filepath.Join(home, ".config", "claude-profile"), 0o700)
	disp := `{"mode": "xephyr"}`
	if vnc {
		w.vnc = freeVNC(70)
		disp = fmt.Sprintf(`{"mode": "vnc", "vnc_display": %d}`, w.vnc)
	}
	os.WriteFile(filepath.Join(home, ".config", "claude-profile", "config.local.json"),
		[]byte(`{"chromes": {"live": {"account": "`+liveAccount+`"}}, "display": `+disp+`}`), 0o600)
	if !vnc {
		w.desktop()
	}
	w.bus()
	return w
}

// desktop starts the "desktop": a private Xvfb with a cookie.
func (w *live) desktop() {
	t := w.t
	root := w.root

	w.host = freeDisplay(70)
	w.cookie = filepath.Join(root, "Xauthority")
	os.WriteFile(w.cookie, nil, 0o600)
	w.run("xauth", "-f", w.cookie, "add", fmt.Sprintf(":%d", w.host), ".", randHex(16))
	// -noreset: a desktop always has clients, but a bare Xvfb resets when
	// its last one leaves, and drops connections made meanwhile; the checks
	// below and claude-chrome's own each connect and leave.
	w.background(w.envList(nil), "Xvfb", fmt.Sprintf(":%d", w.host), "-auth", w.cookie, "-screen", "0", "1920x1080x24",
		"-nolisten", "tcp", "-noreset")
	// Ready when it takes our cookie, not merely when its socket exists.
	hostname, _ := os.Hostname()
	waitFor(t, "Xvfb", 10*time.Second, func() bool {
		c, err := x11.Dial(fmt.Sprintf(":%d", w.host), w.cookie, hostname, time.Second)
		if err == nil {
			c.Close()
		}
		return err == nil
	})
	w.env["DISPLAY"] = fmt.Sprintf(":%d", w.host)
	w.env["XAUTHORITY"] = w.cookie
}

// bus starts the "session bus".
func (w *live) bus() {
	t, root, home := w.t, w.root, w.env["HOME"]
	// The "session bus": a private dbus-daemon that activates
	// xdg-desktop-portal with the GTK backend on the Xvfb (none with VNC:
	// no file chooser is opened there).
	services := filepath.Join(root, "services")
	os.MkdirAll(services, 0o700)
	os.WriteFile(filepath.Join(services, "org.freedesktop.portal.Desktop.service"),
		[]byte("[D-BUS Service]\nName=org.freedesktop.portal.Desktop\nExec=/usr/libexec/xdg-desktop-portal\n"), 0o600)
	os.WriteFile(filepath.Join(services, "org.freedesktop.impl.portal.desktop.gtk.service"),
		[]byte("[D-BUS Service]\nName=org.freedesktop.impl.portal.desktop.gtk\nExec=/usr/libexec/xdg-desktop-portal-gtk\n"), 0o600)
	os.MkdirAll(filepath.Join(home, ".config", "xdg-desktop-portal"), 0o700)
	os.WriteFile(filepath.Join(home, ".config", "xdg-desktop-portal", "portals.conf"), []byte("[preferred]\ndefault=gtk\n"), 0o600)
	bus := filepath.Join(w.rt, "bus")
	conf := filepath.Join(root, "bus.conf")
	os.WriteFile(conf, []byte(`<!DOCTYPE busconfig PUBLIC "-//freedesktop//DTD D-Bus Bus Configuration 1.0//EN"
 "http://www.freedesktop.org/standards/dbus/1.0/busconfig.dtd">
<busconfig>
  <type>session</type>
  <listen>unix:path=`+bus+`</listen>
  <auth>EXTERNAL</auth>
  <servicedir>`+services+`</servicedir>
  <policy context="default">
    <allow send_destination="*" eavesdrop="true"/>
    <allow eavesdrop="true"/>
    <allow own="*"/>
  </policy>
</busconfig>
`), 0o600)
	w.background(w.envList(map[string]string{"XDG_CURRENT_DESKTOP": "GNOME", "GTK_USE_PORTAL": "0"}), "dbus-daemon",
		"--config-file="+conf, "--nofork", "--nopidfile")
	waitFor(t, "dbus-daemon", 10*time.Second, func() bool { _, err := os.Lstat(bus); return err == nil })
	w.env["DBUS_SESSION_BUS_ADDRESS"] = "unix:path=" + bus
}

func (w *live) deps() (Deps, *bytes.Buffer, *bytes.Buffer) {
	var out, errb bytes.Buffer
	var mu sync.Mutex
	var tabs []int
	host, _ := os.Hostname()
	d := Deps{Env: map[string]string{}, Stdout: &out, Stderr: &errb, ProcRoot: "/proc", Hostname: host,
		Launch: &LaunchDeps{Stdin: strings.NewReader(""), UID: os.Getuid(), Self: w.bin, DisplayBase: max(w.host+1, 70), VNCBase: 70,
			Customize: func(l *launcher.Launcher) {
				l.Exec = liveExec{}
				l.Disp.Exec = liveExec{}
				l.MCP = func() (mcp.Client, error) { return liveMCP{l: l, mu: &mu, tabs: &tabs}, nil }
				l.Timeout, l.IdentifyWait, l.IdentifyPoll = 20*time.Second, 30*time.Second, 200*time.Millisecond
				l.FindPoll, l.TabTimeout = 200*time.Millisecond, 10*time.Second
				l.GuardPrefix = w.prefix
				l.Width, l.Height = 1280, 900
				// The private Xvfb stands in for a desktop, which an Xvfb is
				// otherwise not taken for (x11 TestLiveXvfb checks ServerPID).
				l.Disp.ServerPID = func(n int) (int, error) {
					if n == w.host {
						return 0, nil
					}
					return x11.ServerPID(n)
				}
			}}}
	for k, v := range w.env {
		d.Env[k] = v
	}
	return d, &out, &errb
}

// claudeChrome runs a claude-chrome command in-process.
func (w *live) claudeChrome(want int, args ...string) string {
	w.t.Helper()
	d, out, errb := w.deps()
	if code := Run(args, d); code != want {
		w.shot("failed-" + args[0])
		w.t.Fatalf("claude-chrome %v: exit %d, want %d\n%s\n%s", args, code, want, out, errb)
	}
	w.t.Logf("claude-chrome %v:\n%s%s", args, out, errb)
	return out.String() + errb.String()
}

func (w *live) launcher() *launcher.Launcher {
	d, _, _ := w.deps()
	l, err := NewLauncher(d)
	if err != nil {
		w.t.Fatal(err)
	}
	return l
}

// guardUnit is the logout guard unit of the live Chrome running as st.
func (w *live) guardUnit(st *state.State) string {
	l := w.launcher()
	return launcher.GuardUnit(w.prefix, l.Cfg.Chromes["live"].UserDataDir(l.Paths.Home, "live"), st.Chrome)
}

func (w *live) chromeState() *state.State {
	l := w.launcher()
	st, _ := state.Load(l.Cfg.Chromes["live"].UserDataDir(l.Paths.Home, "live"))
	if st == nil || !l.Proc.Alive(st, state.KeyChrome) {
		return nil
	}
	return st
}

func (w *live) displayState() *state.State {
	l := w.launcher()
	st, _ := state.Load(l.Paths.DisplayDir())
	return st
}

func (w *live) nested() int { return w.displayState().Display }

// xenv is the environment of a program run on display n.
func (w *live) xenv(n int) []string {
	set := map[string]string{"DISPLAY": fmt.Sprintf(":%d", n)}
	if n != w.host {
		set["XAUTHORITY"] = w.nestedAuth()
	}
	return w.envList(set)
}

// nestedAuth is the nested display's Xauthority, which claude-chrome wrote.
func (w *live) nestedAuth() string {
	return filepath.Join(w.launcher().Paths.DisplayDir(), "Xauthority")
}

func (w *live) x(n int, name string, args ...string) (string, error) {
	cmd := exec.Command(name, args...)
	cmd.Env = w.xenv(n)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func (w *live) shot(name string) {
	if w.shots == "" || w.displayState() == nil {
		return
	}
	w.shotN++
	os.MkdirAll(w.shots, 0o755)
	w.x(w.nested(), "import", "-window", "root", filepath.Join(w.shots, fmt.Sprintf("%02d-%s.png", w.shotN, name)))
}

func (w *live) titled(n int, text string) []uint32 {
	var host string
	auth := w.nestedAuth()
	if n == w.host {
		auth = w.cookie
	}
	host, _ = os.Hostname()
	c, err := x11.Dial(fmt.Sprintf(":%d", n), auth, host, 5*time.Second)
	if err != nil {
		w.t.Fatalf("dial :%d: %v", n, err)
	}
	defer c.Close()
	return c.TitledWindows(text)
}

func (w *live) unitActive(unit string) bool {
	return exec.Command("systemctl", "--user", "-q", "is-active", unit).Run() == nil
}

func (w *live) cleanup() {
	// Whatever a failed test left: Chromes, the nested display, units.
	if w.env != nil && w.bin != "" {
		d, _, _ := w.deps()
		if l, err := NewLauncher(d); err == nil {
			if st := w.chromeState(); st != nil {
				l.Stop("live")
			}
			if ds, _ := state.Load(l.Paths.DisplayDir()); ds != nil {
				l.StopDisplay()
			}
		}
	}
	if w.prefix != "" {
		out, _ := exec.Command("systemctl", "--user", "list-units", "--all", "--plain", "--no-legend", w.prefix+"*").Output()
		for _, line := range strings.Split(string(out), "\n") {
			if f := strings.Fields(line); len(f) > 0 && strings.HasPrefix(f[0], w.prefix) {
				exec.Command("systemctl", "--user", "stop", f[0]).Run()
			}
		}
	}
	for i := len(w.procs) - 1; i >= 0; i-- {
		p := w.procs[i]
		syscall.Kill(-p.Process.Pid, syscall.SIGTERM)
		done := make(chan struct{})
		go func() { p.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			syscall.Kill(-p.Process.Pid, syscall.SIGKILL)
			<-done
		}
	}
	// Chrome's own temporary directories, in this test's TMPDIR.
	if entries, err := os.ReadDir(filepath.Join(w.rt, "t")); err == nil {
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), "com.google.Chrome.") || strings.HasPrefix(e.Name(), ".com.google.Chrome.") {
				os.RemoveAll(filepath.Join(w.rt, "t", e.Name()))
			}
		}
	}
	// The socket directory: only what this test made in it, by name.
	for _, p := range []string{"bus", filepath.Join("r", "claude-chrome", "bus-live"), filepath.Join("r", "claude-chrome", "cdp-live")} {
		os.Remove(filepath.Join(w.rt, p))
	}
	for _, d := range []string{"r/claude-chrome", "r/nested-chrome/lock", "r/nested-chrome/xephyr.log",
		"r/nested-chrome/clipbridge.log", "r/nested-chrome/vnc.log", "r/nested-chrome/wm.log",
		"r/nested-chrome/vncpasswd", "r/nested-chrome/Xauthority", "r/nested-chrome", "r/nested-chrome-sessions/.lock",
		"r/nested-chrome-sessions", "r", "t"} {
		os.Remove(filepath.Join(w.rt, d))
	}
	if entries, _ := os.ReadDir(filepath.Join(w.rt, "t")); len(entries) > 0 {
		w.t.Errorf("left in %s: %v", filepath.Join(w.rt, "t"), entries)
	}
	if err := os.Remove(w.rt); err != nil {
		w.t.Errorf("cannot remove the socket directory: %v", err)
	}
}

func children(pid int) []int {
	data, _ := os.ReadFile(fmt.Sprintf("/proc/%d/task/%d/children", pid, pid))
	var out []int
	for _, f := range strings.Fields(string(data)) {
		n, _ := strconv.Atoi(f)
		out = append(out, n)
	}
	return out
}

func cmdline(pid int) string {
	data, _ := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
	return strings.ReplaceAll(string(data), "\x00", " ")
}

func TestLive(t *testing.T) {
	w := newLive(t)

	// A new account Chrome: made fresh, identified by one restart (a real
	// graceful close and relaunch), validated and granted.
	out := w.claudeChrome(0, "start", "live", "--fresh")
	if !strings.Contains(out, "deviceId=live-dev") || !strings.Contains(out, "theme: "+theme.OK) ||
		strings.Contains(out, "colour theme") {
		t.Fatalf("%s", out)
	}
	st := w.chromeState()
	if st == nil {
		t.Fatal("Chrome is not running")
	}
	n := w.nested()
	if n <= w.host {
		t.Errorf("nested display :%d", n)
	}
	w.shot("started")

	// The theme start registered in the new profile: Chrome draws its frame
	// in the account's colour, with nothing done in chrome://extensions.
	t.Run("Chrome shows the account's colour", func(t *testing.T) { w.framed(t) })

	t.Run("Chrome runs on the filtered bus in a scope, without a debugging port", func(t *testing.T) {
		cl := cmdline(st.Chrome)
		if strings.Contains(cl, "remote-debugging") || !strings.Contains(cl, "--user-data-dir=") {
			t.Errorf("%s", cl)
		}
		// Chrome overwrites its /proc environ with its process title, so
		// the proxy, which scope-exec left as its child, is the evidence.
		sock := filepath.Join(w.rt, "r", "claude-chrome", "bus-live")
		proxied := false
		for _, c := range children(st.Chrome) {
			if strings.HasPrefix(cmdline(c), "xdg-dbus-proxy ") && strings.Contains(cmdline(c), "--filter") &&
				strings.Contains(cmdline(c), " "+sock+" ") {
				proxied = true
			}
		}
		if !proxied {
			t.Error("no filtering xdg-dbus-proxy below Chrome")
		}
		l := w.launcher()
		if u := l.Proc.Unit(st.Chrome); !strings.HasSuffix(u, ".scope") {
			t.Errorf("unit %q", u)
		}
	})

	t.Run("the nested display takes only clients with its cookie, and is ours", func(t *testing.T) {
		fi, err := os.Stat(w.nestedAuth())
		if err != nil || fi.Mode().Perm() != 0o600 {
			t.Fatalf("%v %v", fi, err)
		}
		host, _ := os.Hostname()
		if c, err := x11.Dial(fmt.Sprintf(":%d", n), "", host, 5*time.Second); err == nil {
			c.Close()
			t.Error("a client without the cookie got in")
		}
		c, err := x11.Dial(fmt.Sprintf(":%d", n), w.nestedAuth(), host, 5*time.Second)
		if err != nil {
			t.Fatalf("with the cookie: %v", err)
		}
		c.Close()
		uids := x11.PeerUIDs(n)
		if len(uids) == 0 {
			t.Error("no socket answers")
		}
		for a, uid := range uids {
			if uid != os.Getuid() {
				t.Errorf("%s belongs to uid %d", a, uid)
			}
		}
	})

	guardUnit := w.guardUnit(st)
	t.Run("the logout guard unit runs", func(t *testing.T) {
		if !w.unitActive(guardUnit) {
			t.Errorf("%s is not active", guardUnit)
		}
	})

	t.Run("the grant names the Chrome", func(t *testing.T) {
		g, err := w.launcher().Paths.LoadGrant(w.env["CLAUDE_CODE_SESSION_ID"])
		if err != nil || g == nil || g.Name != "live" || g.Device != "live-dev" {
			t.Errorf("%+v %v", g, err)
		}
	})

	t.Run("the clipboard bridge copies both ways", func(t *testing.T) {
		in := exec.Command("xclip", "-i", "-selection", "clipboard")
		in.Env, in.Stdin = w.xenv(w.host), strings.NewReader("dummy-host-"+randHex(4))
		if b, err := runQuiet(in); err != nil {
			t.Fatalf("%v %s", err, b)
		}
		waitFor(t, "the host's text on the nested display", 10*time.Second, func() bool {
			got, _ := w.x(n, "xclip", "-o", "-selection", "clipboard")
			return strings.HasPrefix(got, "dummy-host-")
		})
		back := "dummy-nested-" + randHex(4)
		in = exec.Command("xclip", "-i", "-selection", "clipboard")
		in.Env, in.Stdin = w.xenv(n), strings.NewReader(back)
		if b, err := runQuiet(in); err != nil {
			t.Fatalf("%v %s", err, b)
		}
		waitFor(t, "the nested text on the host", 10*time.Second, func() bool {
			got, _ := w.x(w.host, "xclip", "-o", "-selection", "clipboard")
			return got == back
		})
	})

	// Stopped, a Chrome closes gracefully; the guard unit goes with it.
	w.claudeChrome(0, "stop", "live")
	if w.chromeState() != nil {
		t.Fatal("still running")
	}
	waitFor(t, "the guard unit to go", 15*time.Second, func() bool { return !w.unitActive(guardUnit) })
	if !strings.Contains(w.claudeChrome(0, "status"), "live stopped") {
		t.Error("status")
	}

	l := w.launcher()
	dest := l.Cfg.Chromes["live"].UserDataDir(l.Paths.Home, "live")
	prefsPath := filepath.Join(dest, "Default", "Preferences")

	t.Run("Chrome took the theme as its own", func(t *testing.T) {
		dir, _, _ := themeDir(l)
		path, id, err := theme.Resolve(dir)
		if err != nil {
			t.Fatal(err)
		}
		var p struct {
			Extensions struct {
				Settings map[string]map[string]any `json:"settings"`
				Theme    map[string]any            `json:"theme"`
			} `json:"extensions"`
		}
		data, _ := os.ReadFile(prefsPath)
		if err := json.Unmarshal(data, &p); err != nil {
			t.Fatal(err)
		}
		e := p.Extensions.Settings[id]
		t.Logf("extensions.theme %v, extensions.settings.%s %v", p.Extensions.Theme, id, e)
		if p.Extensions.Theme["id"] != id || e["path"] != path || e["location"] != float64(4) {
			t.Error("Chrome did not keep the theme")
		}
		// What Chrome writes when it has loaded the extension: it was not
		// merely left as start wrote it.
		if e["active_permissions"] == nil || p.Extensions.Theme["pack"] == nil {
			t.Error("Chrome did not load the theme extension")
		}
		if _, err := os.Stat(filepath.Join(dir, theme.CachedPack)); err != nil {
			t.Errorf("Chrome's cache of the colours: %v", err)
		}
		if out := w.claudeChrome(0, "status", "live"); !strings.Contains(out, "theme: "+theme.OK) {
			t.Errorf("%s", out)
		}
	})

	// The account's colour changes while its Chrome is stopped.
	before := w.manifest()
	cfgPath := filepath.Join(w.env["HOME"], ".config", "claude-profile", "config.local.json")
	if err := os.WriteFile(cfgPath, []byte(`{"accounts": [{"email": "`+liveAccount+`", "color": {"light": "#14a03c", "dark": "#0a6e28", "xterm": 34}}], `+
		`"chromes": {"live": {"account": "`+liveAccount+`"}}, "display": {"mode": "xephyr"}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	// Developer mode on, for Load unpacked (while Chrome is stopped).
	var prefs map[string]any
	data, _ := os.ReadFile(prefsPath)
	if err := json.Unmarshal(data, &prefs); err != nil {
		t.Fatal(err)
	}
	ext, _ := prefs["extensions"].(map[string]any)
	if ext == nil {
		ext = map[string]any{}
		prefs["extensions"] = ext
	}
	ext["ui"] = map[string]any{"developer_mode": true}
	// And a theme of claude-chrome's from another directory, in another
	// colour, still registered: what a purpose Chrome that lost its own
	// colour, or a moved themes directory, leaves behind.
	oldDir := filepath.Join(l.Paths.ThemesDir(), "purpose-old")
	oldManifest, err := theme.NewManifest("old", colour.Colour{Light: "#c81e1e", Dark: "#961414", Xterm: 160})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := theme.Write(oldDir, oldManifest); err != nil {
		t.Fatal(err)
	}
	oldPath, oldID, err := theme.Resolve(oldDir)
	if err != nil {
		t.Fatal(err)
	}
	settings, _ := ext["settings"].(map[string]any)
	if settings == nil {
		t.Fatalf("no extensions.settings in %s", prefsPath)
	}
	settings[oldID] = map[string]any{"location": 4, "path": oldPath}
	data, _ = json.Marshal(prefs)
	os.WriteFile(prefsPath, data, 0o600)

	// Started again: its ID is known now, so no restart.
	out = w.claudeChrome(0, "start", "live")
	if strings.Contains(out, "restarting") || !strings.Contains(out, "deviceId=live-dev") {
		t.Errorf("%s", out)
	}
	st = w.chromeState()

	t.Run("a changed colour shows at the next start", func(t *testing.T) {
		after := w.manifest()
		if after.Theme.Colors["frame"] != (theme.RGB{0x14, 0xa0, 0x3c}) || after.Theme.Colors["frame"] == before.Theme.Colors["frame"] {
			t.Fatalf("the manifest was not rewritten: %v", after.Theme.Colors["frame"])
		}
		w.framed(t)
		if !strings.Contains(out, "theme: "+theme.OK) {
			t.Errorf("%s", out)
		}
	})

	t.Run("a theme of another directory is no longer registered", func(t *testing.T) {
		_, id, err := theme.Resolve(filepath.Join(l.Paths.ThemesDir(), theme.Slug(liveAccount)))
		if err != nil {
			t.Fatal(err)
		}
		var p struct {
			Extensions struct {
				Settings map[string]struct {
					Location int    `json:"location"`
					Path     string `json:"path"`
				} `json:"settings"`
				Theme map[string]any `json:"theme"`
			} `json:"extensions"`
		}
		data, _ := os.ReadFile(prefsPath)
		if err := json.Unmarshal(data, &p); err != nil {
			t.Fatal(err)
		}
		var unpacked []string
		for k, e := range p.Extensions.Settings {
			if e.Location == 4 {
				unpacked = append(unpacked, k)
			}
		}
		t.Logf("unpacked extensions registered: %v; the theme in use: %v", unpacked, p.Extensions.Theme["id"])
		if _, old := p.Extensions.Settings[oldID]; old || !slices.Equal(unpacked, []string{id}) || p.Extensions.Theme["id"] != id {
			t.Errorf("want only the account's theme %s registered (the old one was %s)", id, oldID)
		}
		// The frame is the account's green, not the old theme's red.
		if w.manifest().Theme.Colors["frame"] == oldManifest.Theme.Colors["frame"] {
			t.Fatal("the test's two themes have one colour")
		}
		w.framed(t)
	})

	t.Run("the extension directory chooser opens inside the nested display", func(t *testing.T) {
		w.loadUnpacked(t, n, st.Chrome)
		const title = "Select the extension directory"
		waitFor(t, "the chooser", 15*time.Second, func() bool { return len(w.titled(n, title)) > 0 })
		w.shot("chooser")
		if ws := w.titled(w.host, title); len(ws) > 0 {
			t.Errorf("a chooser opened on the desktop: %v", ws)
		}
		dir, _, _ := themeDir(l)
		// There is no window manager: give the chooser the focus.
		chooser := strconv.Itoa(int(w.titled(n, title)[0]))
		w.x(n, "xdotool", "windowfocus", "--sync", chooser)
		// Out of its Recent view first (the sidebar's Home): there, GTK
		// 4.22.4+ds-0ubuntu0.2 ignores a typed folder.
		w.x(n, "xdotool", "mousemove", "--window", chooser, "57", "60", "click", "1")
		time.Sleep(time.Second)
		w.x(n, "xdotool", "key", "--clearmodifiers", "ctrl+l")
		time.Sleep(500 * time.Millisecond)
		w.x(n, "xdotool", "type", "--delay", "20", dir+"/")
		time.Sleep(500 * time.Millisecond)
		w.shot("typed")
		// Return chooses the typed folder; Open below is the fallback.
		w.x(n, "xdotool", "key", "--clearmodifiers", "Return")
		time.Sleep(time.Second)
		w.shot("entered")
		for i := 0; i < 2 && len(w.titled(n, title)) > 0; i++ {
			w.clickOpen(n, chooser)
			time.Sleep(time.Second)
			w.shot(fmt.Sprintf("open-%d", i))
		}
		waitFor(t, "the chooser to close", 15*time.Second, func() bool { return len(w.titled(n, title)) == 0 })
		time.Sleep(2 * time.Second)
		w.shot("loaded")
	})

	t.Run("a graceful close keeps the theme, which status then sees", func(t *testing.T) {
		w.claudeChrome(0, "stop", "live")
		if out := w.claudeChrome(0, "status", "live"); !strings.Contains(out, "theme: "+theme.OK) {
			t.Errorf("%s", out)
			log, _ := os.ReadFile(filepath.Join(dest, "chrome.log"))
			for _, f := range []string{"Preferences", "Secure Preferences"} {
				data, _ := os.ReadFile(filepath.Join(dest, "Default", f))
				t.Logf("%s mentions the theme: %v; theme section at %d", f, bytes.Contains(data, []byte("live-example-com")), bytes.Index(data, []byte(`"theme"`)))
				if i := bytes.Index(data, []byte(`"theme"`)); i >= 0 {
					t.Logf("%s", data[i:min(len(data), i+200)])
				}
			}
			t.Logf("chrome.log:\n%s", log)
		}
	})

	// Logout: stopping the guard unit closes Chrome through close-chrome.
	w.claudeChrome(0, "start", "live")
	st = w.chromeState()
	guardUnit = w.guardUnit(st)
	t.Run("logging out closes Chrome through the guard unit", func(t *testing.T) {
		if out, err := exec.Command("systemctl", "--user", "stop", guardUnit).CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, out)
		}
		waitFor(t, "Chrome to close", 20*time.Second, func() bool { return w.chromeState() == nil })
	})

	w.claudeChrome(0, "stop-display")
	if ds := w.displayState(); ds != nil {
		t.Errorf("display state left: %+v", ds)
	}
	waitFor(t, "Xephyr to go", 10*time.Second, func() bool {
		_, err := os.Lstat(fmt.Sprintf("/tmp/.X11-unix/X%d", n))
		return err != nil
	})
}

func themeDir(l *launcher.Launcher) (string, string, error) {
	return filepath.Join(l.Paths.ThemesDir(), theme.Slug(liveAccount)), "", nil
}

// manifest is the live account's theme manifest, as start wrote it.
func (w *live) manifest() theme.Manifest {
	w.t.Helper()
	dir, _, _ := themeDir(w.launcher())
	var m theme.Manifest
	data, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if err != nil {
		w.t.Fatal(err)
	}
	if err := json.Unmarshal(data, &m); err != nil {
		w.t.Fatal(err)
	}
	return m
}

// framed checks that the running Chrome draws its window frame in the
// colour of the theme manifest: a pixel of the tab strip, right of the
// tabs, in a screenshot of the nested display (the window is at 0,0 and
// 1280 wide). Without a window manager the window may count as inactive.
func (w *live) framed(t *testing.T) {
	t.Helper()
	m := w.manifest()
	file := filepath.Join(w.root, "frame.png")
	want := []theme.RGB{m.Theme.Colors["frame"], m.Theme.Colors["frame_inactive"]}
	var got theme.RGB
	for end := time.Now().Add(15 * time.Second); ; time.Sleep(500 * time.Millisecond) {
		w.claudeChrome(0, "screenshot", "live", "-o", file)
		f, err := os.Open(file)
		if err != nil {
			t.Fatal(err)
		}
		img, err := png.Decode(f)
		f.Close()
		if err != nil {
			t.Fatal(err)
		}
		r, g, b, _ := img.At(900, 8).RGBA()
		got = theme.RGB{int(r >> 8), int(g >> 8), int(b >> 8)}
		if slices.Contains(want, got) {
			t.Logf("the frame is %v (the theme's frame and inactive frame: %v)", got, want)
			return
		}
		if time.Now().After(end) {
			break
		}
	}
	w.shot("frame")
	t.Errorf("the frame is %v, not the theme's %v", got, want)
}

func runQuiet(c *exec.Cmd) ([]byte, error) {
	c.Stdout, c.Stderr = nil, nil
	return nil, c.Run()
}

// loadUnpacked clicks Load unpacked in chrome://extensions (developer mode
// is on).
func (w *live) loadUnpacked(t *testing.T, n, pid int) {
	w.key(n, pid, "ctrl+l")
	w.x(n, "xdotool", "type", "--delay", "20", "chrome://extensions/")
	w.x(n, "xdotool", "key", "Return")
	time.Sleep(3 * time.Second)
	w.shot("extensions")
	// Where Load unpacked is in Chrome 156 at 1280x900, its window at 0,0.
	w.x(n, "xdotool", "mousemove", "85", "170", "click", "1")
}

// key focuses Chrome pid's window on display n and presses keys.
func (w *live) key(n, pid int, keys ...string) {
	out, _ := w.x(n, "xdotool", "search", "--onlyvisible", "--pid", strconv.Itoa(pid), "--class", "google-chrome")
	if f := strings.Fields(out); len(f) > 0 {
		w.x(n, "xdotool", "windowfocus", "--sync", f[0])
	}
	w.x(n, "xdotool", append([]string{"key", "--clearmodifiers"}, keys...)...)
}

// clickOpen clicks the GTK chooser's Open button, at its bottom right.
func (w *live) clickOpen(n int, chooser string) {
	out, _ := w.x(n, "xdotool", "getwindowgeometry", "--shell", chooser)
	var width, height int
	for _, line := range strings.Split(out, "\n") {
		if v, ok := strings.CutPrefix(line, "WIDTH="); ok {
			width, _ = strconv.Atoi(v)
		}
		if v, ok := strings.CutPrefix(line, "HEIGHT="); ok {
			height, _ = strconv.Atoi(v)
		}
	}
	w.x(n, "xdotool", "mousemove", "--window", chooser, strconv.Itoa(width-49), strconv.Itoa(height-24), "click", "1")
}

// freeVNC is the lowest display from from up with no socket file, no lock
// file and nothing answering on either socket.
func freeVNC(from int) int {
	for n := from; n < 99; n++ {
		_, e1 := os.Lstat(fmt.Sprintf("/tmp/.X11-unix/X%d", n))
		_, e2 := os.Lstat(fmt.Sprintf("/tmp/.X%d-lock", n))
		if e1 != nil && e2 != nil && len(x11.PeerUIDs(n)) == 0 {
			return n
		}
	}
	return -1
}

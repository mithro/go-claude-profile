package launcher

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/mithro/go-claude-profile/internal/chrome/display"
	"github.com/mithro/go-claude-profile/internal/chrome/mcp"
	"github.com/mithro/go-claude-profile/internal/chrome/state"
	"github.com/mithro/go-claude-profile/internal/chrome/sys"
	"github.com/mithro/go-claude-profile/internal/chrome/sys/systest"
	"github.com/mithro/go-claude-profile/internal/chrome/theme"
	"github.com/mithro/go-claude-profile/internal/colour"
	"github.com/mithro/go-claude-profile/internal/config"
	"github.com/mithro/go-claude-profile/internal/x11"
)

// world is a host with fakes for everything outside the process: Chrome,
// Xephyr and the bridge are stand-in processes, Claude Code's browser MCP
// server lists a Chrome's device while its stand-in runs and its extension
// is logged in, and systemd and claude are answered.
type world struct {
	t        *testing.T
	l        *Launcher
	exec     *systest.Exec
	root     string
	out, err bytes.Buffer

	mu         sync.Mutex
	account    string
	files      map[string]bool
	loggedIn   map[string]bool // Chrome name -> its extension is logged in
	broken     map[string]bool // its device drives another Chrome
	strays     []mcp.Device    // other browsers connected to Claude Code
	hung       bool
	noWindow   bool
	onAsk      func(args []string) // runs with mu held
	mcpErr     error
	asked      []string
	active     []string          // active user units
	execStop   map[string]string // unit: its ExecStop, as systemctl show prints it
	inUse      map[string]string // user-data-dir: why a browser or live lock holds it
	raised     []int             // pids whose windows were raised
	tabs       map[string][]int
	next       int
	brokerGone bool // the CDP Chrome's broker does not answer
}

func dest(home, name string, c config.Chrome) string { return c.UserDataDir(home, name) }

func newWorld(t *testing.T) *world {
	root := t.TempDir()
	w := &world{t: t, exec: systest.New(t), root: root, account: "a@example.com", files: map[string]bool{},
		loggedIn: map[string]bool{}, broken: map[string]bool{}, tabs: map[string][]int{}, next: 100,
		inUse: map[string]string{}}
	env := map[string]string{"HOME": filepath.Join(root, "home"), state.RuntimeEnv: filepath.Join(root, "run"),
		"XDG_RUNTIME_DIR": filepath.Join(root, "run"), "DISPLAY": ":0", "DBUS_SESSION_BUS_ADDRESS": "unix:path=/fake/bus",
		SessionEnv: "sess-1", "TMPDIR": filepath.Join(root, "tmp"), "PATH": "/usr/bin"}
	paths, err := state.NewPaths(env)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &config.File{Chromes: map[string]config.Chrome{
		"work":  {Account: "a@example.com"},
		"chat":  {Account: "a@example.com", Purpose: "chat", Hosts: []string{"chat.example.org"}},
		"other": {Account: "b@example.org"},
	}}
	w.exec.Answer = w.answer
	w.exec.OnSpawn = func(c sys.Cmd) error {
		for i, a := range c.Argv {
			if a == "Xephyr" || a == "Xtigervnc" {
				w.mu.Lock()
				w.files[x11.SocketDir+"/X"+strings.TrimPrefix(c.Argv[i+1], ":")] = true
				if j := slices.Index(c.Argv, "-rfbunixpath"); j > 0 {
					w.files[c.Argv[j+1]] = true
				}
				w.mu.Unlock()
			}
		}
		return nil
	}
	// /proc, but with each stand-in's cgroup faked: Chrome and Xephyr run in
	// scopes of their own, as systemd-run --scope puts them.
	proc := state.Proc{Root: "/proc", Cgroups: filepath.Join(root, "cgroups")}
	w.exec.AfterSpawn = func(c sys.Cmd, pid int) {
		unit := ""
		switch {
		case slices.Contains(c.Argv, "Xephyr"):
			unit = "xephyr-test.scope"
		case slices.Contains(c.Argv, "Xtigervnc"):
			unit = "vnc-test.scope"
		case slices.Contains(c.Argv, "scope-exec"):
			unit = fmt.Sprintf("chrome-test-%d.scope", pid)
		default:
			return
		}
		dir := filepath.Join(root, "cgroups", strconv.Itoa(pid))
		os.MkdirAll(dir, 0o700)
		os.WriteFile(filepath.Join(dir, "cgroup"), []byte("0::/user.slice/app.slice/"+unit+"\n"), 0o600)
	}
	quick := func(d time.Duration) { time.Sleep(min(d, 2*time.Millisecond)) }
	disp := &display.Host{Exec: w.exec, Proc: proc, Paths: paths, Env: env, UID: 1000, Self: "/usr/bin/claude-chrome",
		Hostname: "testhost", VNCBase: 50, SocketPathMax: 4096,
		DisplayBase: 70,
		Exists:      func(p string) bool { w.mu.Lock(); defer w.mu.Unlock(); return w.files[p] },
		Dial:        func(string, string) (*x11.Conn, error) { return nil, errors.New("no X in unit tests") },
		Answers: func(d, _ string) error {
			if d == ":0" {
				return nil
			}
			return errors.New("refused")
		},
		SocketInfo: func(p string) (int, int, os.FileMode, error) {
			w.mu.Lock()
			ok := w.files[p]
			w.mu.Unlock()
			if !ok {
				return 0, 0, 0, os.ErrNotExist
			}
			st, _ := state.Load(paths.DisplayDir())
			if st == nil {
				return 0, 0, 0, os.ErrNotExist
			}
			return 1000, st.VNC, os.ModeSocket | 0o600, nil
		},
		// The desktop :0 and every display Xephyr made are this user's.
		PeerUIDs: func(n int) map[string]int {
			w.mu.Lock()
			defer w.mu.Unlock()
			if n == 0 || w.files[fmt.Sprintf("%s/X%d", x11.SocketDir, n)] {
				return map[string]int{"@": 1000}
			}
			return nil
		},
		WindowsOf: func(n, pid int) []uint32 {
			w.mu.Lock()
			defer w.mu.Unlock()
			if w.noWindow {
				return nil
			}
			return []uint32{1}
		},
		RaiseWindows: func(n, pid int) {
			w.mu.Lock()
			defer w.mu.Unlock()
			w.raised = append(w.raised, pid)
		},
		Sleep: quick,
		Warn:  func(string, ...any) {},
	}
	w.l = &Launcher{Cfg: cfg, Paths: paths, Proc: proc, Disp: disp, Exec: w.exec, Env: env, Out: &w.out, Err: &w.err,
		Self: "/usr/bin/claude-chrome", Claude: "claude",
		// Programs are in /usr/bin, as the fake LookPath says, unless missing.
		IsExec: func(p string) bool {
			return filepath.Dir(p) == "/usr/bin" && !slices.Contains(w.exec.Missing, filepath.Base(p))
		},
		MCP: func() (mcp.Client, error) {
			if w.mcpErr != nil {
				return nil, w.mcpErr
			}
			return &fakeMCP{w}, nil
		},
		Ask: func(dest string, _ time.Duration, args ...string) bool {
			w.mu.Lock()
			defer w.mu.Unlock()
			w.asked = append(w.asked, args...)
			if w.onAsk != nil {
				w.onAsk(args)
			}
			return !w.hung
		},
		Clock:   mcp.Clock{Now: time.Now, Sleep: quick},
		Timeout: 300 * time.Millisecond, IdentifyWait: 300 * time.Millisecond, IdentifyPoll: 5 * time.Millisecond,
		FindPoll: 5 * time.Millisecond, TabTimeout: 150 * time.Millisecond, HungAfter: time.Millisecond,
		GuardPrefix: "claude-chrome-test-close-", IdentifiedTimeout: 300 * time.Millisecond,
		InUse: func(udd string) string {
			w.mu.Lock()
			defer w.mu.Unlock()
			return w.inUse[udd]
		},
	}
	w.l.Defaults()
	return w
}

func (w *world) answer(c sys.Cmd) sys.Result {
	w.mu.Lock()
	defer w.mu.Unlock()
	a := strings.Join(c.Argv, " ")
	switch {
	case filepath.Base(c.Argv[0]) == "claude" && strings.Join(c.Argv[1:], " ") == "auth status":
		if w.account == "" {
			return sys.Result{Stdout: `{"loggedIn": false}`, Code: 1}
		}
		return sys.Result{Stdout: fmt.Sprintf(`{"loggedIn": true, "email": %q}`, w.account)}
	case strings.HasPrefix(a, "systemctl --user show -p ExecStop --value "):
		return sys.Result{Stdout: w.execStop[c.Argv[len(c.Argv)-1]] + "\n"}
	case strings.HasPrefix(a, "systemctl --user -q is-active "):
		if slices.Contains(w.active, c.Argv[len(c.Argv)-1]) {
			return sys.Result{}
		}
		return sys.Result{Code: 3}
	}
	return sys.Result{}
}

func (w *world) chrome(name string) Chrome {
	c, err := w.l.chrome(name)
	if err != nil {
		w.t.Fatal(err)
	}
	return c
}

// devices are what the fake MCP server lists now.
func (w *world) devices() []mcp.Device {
	w.mu.Lock()
	out := slices.Clone(w.strays)
	w.mu.Unlock()
	for _, n := range w.l.Cfg.ChromeNames() {
		w.mu.Lock()
		in := w.loggedIn[n]
		w.mu.Unlock()
		if in && w.l.running(w.chrome(n)) != nil {
			out = append(out, mcp.Device{ID: "dev-" + n, ConnectedAt: 1})
		}
	}
	return out
}

type fakeMCP struct{ w *world }

func (f *fakeMCP) Close() {}

func (f *fakeMCP) Call(name string, a map[string]any) (string, error) {
	w := f.w
	switch name {
	case "list_connected_browsers":
		b, _ := json.Marshal(w.devices())
		return string(b), nil
	case "select_browser":
		return "ok", nil
	}
	dev, _ := a["deviceId"].(string)
	_ = dev
	w.mu.Lock()
	defer w.mu.Unlock()
	switch name {
	case "tabs_context_mcp":
		if a["createIfEmpty"] == true {
			w.open()
		}
	case "tabs_create_mcp":
		w.open()
	case "tabs_close_mcp":
		w.tabs["x"] = nil
	}
	var avail []map[string]int
	for _, t := range w.tabs["x"] {
		avail = append(avail, map[string]int{"tabId": t})
	}
	b, _ := json.Marshal(map[string]any{"availableTabs": avail})
	return string(b), nil
}

// open opens a tab in the Chrome of the selected device: the one that was
// probed last is the only one the tests select, so every running Chrome
// that is not broken records it.
func (w *world) open() {
	w.next++
	w.tabs["x"] = append(w.tabs["x"], w.next)
	for _, n := range w.l.Cfg.ChromeNames() {
		if w.broken[n] {
			continue
		}
		d := filepath.Join(dest(w.l.Paths.Home, n, w.l.Cfg.Chromes[n]), "Default", "Sessions")
		if !exists(filepath.Dir(d)) || os.MkdirAll(d, 0o700) != nil {
			continue
		}
		os.WriteFile(filepath.Join(d, "Session_1"), binary.LittleEndian.AppendUint32([]byte("s"), uint32(w.next)), 0o600)
	}
}

func (w *world) chromeSpawns() []systest.Spawned {
	var out []systest.Spawned
	for _, s := range w.exec.Spawned {
		if slices.Contains(s.Cmd.Argv, "scope-exec") {
			out = append(out, s)
		}
	}
	return out
}

func (w *world) start(name string, o CreateOptions) error {
	w.out.Reset()
	w.err.Reset()
	return w.l.Start(name, o)
}

func (w *world) grant() *state.Grant {
	g, err := w.l.Paths.LoadGrant("sess-1")
	if err != nil {
		w.t.Fatal(err)
	}
	return g
}

func TestStartNewChromeNeedsUser(t *testing.T) {
	w := newWorld(t)
	err := w.start("work", CreateOptions{})
	if ExitCode(err) != 2 || !strings.Contains(err.Error(), "NEEDS USER: work") {
		t.Fatalf("%v", err)
	}
	if !slices.Equal(w.asked, []string{LoginPage, OptionsPage}) {
		t.Errorf("pages %v", w.asked)
	}
	c := w.chrome("work")
	st := w.l.running(c)
	if st == nil || !st.SetupPages {
		t.Fatalf("not left running for the user: %+v", st)
	}
	if w.grant() != nil {
		t.Error("granted before it works")
	}
	// Asked again, the pages are not opened a second time.
	w.asked = nil
	if err := w.start("work", CreateOptions{}); ExitCode(err) != 2 || len(w.asked) != 1 || w.asked[0] != "--no-startup-window" {
		t.Errorf("%v %v", err, w.asked)
	}
}

// A Chrome whose account has no configured colour gets the reserved colour:
// its theme extension, and the seed colour when asked for, are that grey.
func TestThemeOfAnAccountWithoutAColour(t *testing.T) {
	// The theme is written by a plain start, the seed colour by one with
	// --seed-colour, which writes no theme: one world for each.
	w := newWorld(t)
	w.loggedIn["work"] = true
	if err := w.start("work", CreateOptions{}); err != nil {
		t.Fatalf("%v\n%s\n%s", err, w.out.String(), w.err.String())
	}
	c := w.chrome("work")
	dir, _, col := w.l.themeDir(c)
	if col != colour.Reserved {
		t.Errorf("theme colour = %v, want the reserved colour %v", col, colour.Reserved)
	}
	var m theme.Manifest
	data, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatal(err)
	}
	grey := theme.RGB{0x76, 0x76, 0x76}
	if m.Theme.Colors["frame"] != grey || m.Theme.Colors["frame_inactive"] != grey {
		t.Errorf("theme frame = %v, inactive %v, want %v", m.Theme.Colors["frame"], m.Theme.Colors["frame_inactive"], grey)
	}
	w = newWorld(t)
	w.loggedIn["work"] = true
	w.l.SeedColour = true
	if err := w.start("work", CreateOptions{}); err != nil {
		t.Fatalf("%v\n%s\n%s", err, w.out.String(), w.err.String())
	}
	c = w.chrome("work")
	var prefs struct {
		Browser struct {
			Theme struct {
				UserColor int32 `json:"user_color2"`
			} `json:"theme"`
		} `json:"browser"`
	}
	data, err = os.ReadFile(filepath.Join(c.Dest, "Default", "Preferences"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &prefs); err != nil {
		t.Fatal(err)
	}
	if want, _ := colour.ChromeUserColor("#767676"); prefs.Browser.Theme.UserColor != want {
		t.Errorf("seed colour = %d, want %d", prefs.Browser.Theme.UserColor, want)
	}
}

func TestStartIdentifiesValidatesAndGrants(t *testing.T) {
	w := newWorld(t)
	w.loggedIn["work"] = true
	w.strays = []mcp.Device{{ID: "users-own", ConnectedAt: 1}}
	if err := w.start("work", CreateOptions{}); err != nil {
		t.Fatalf("%v\n%s\n%s", err, w.out.String(), w.err.String())
	}
	if !strings.Contains(w.out.String(), "deviceId=dev-work") || !strings.Contains(w.out.String(), "theme: ok") {
		t.Errorf("%s", w.out.String())
	}
	if strings.Contains(w.err.String(), "theme") {
		t.Errorf("a theme hint, with the theme installed: %s", w.err.String())
	}
	c := w.chrome("work")
	if m, _ := state.LoadMeta(c.Dest); m.Device() != "dev-work" {
		t.Errorf("meta %v", m)
	}
	g := w.grant()
	if g == nil || g.Name != "work" || g.Device != "dev-work" || g.Dest != c.Dest {
		t.Errorf("grant %+v", g)
	}
	// Learning its ID restarts it once.
	if n := len(w.chromeSpawns()); n != 2 {
		t.Errorf("%d launches", n)
	}
	// Running and working: reused.
	if err := w.start("work", CreateOptions{}); err != nil || len(w.chromeSpawns()) != 2 {
		t.Errorf("%v %d", err, len(w.chromeSpawns()))
	}
}

func TestStartCommandLine(t *testing.T) {
	w := newWorld(t)
	w.loggedIn["chat"] = true
	if err := w.start("chat", CreateOptions{}); err != nil {
		t.Fatalf("%v %s", err, w.err.String())
	}
	argv := w.chromeSpawns()[0].Cmd.Argv
	joined := strings.Join(argv, " ")
	for _, want := range []string{"systemd-run --user --scope", "/usr/bin/claude-chrome scope-exec --bus " +
		filepath.Join(w.l.Paths.BusDir(), "bus-chat") + " --upstream unix:path=/fake/bus -- google-chrome",
		"--user-data-dir=" + w.chrome("chat").Dest, "chat.example.org"} {
		if !strings.Contains(joined, want) {
			t.Errorf("missing %q in %s", want, joined)
		}
	}
	if strings.Contains(joined, "remote-debugging") {
		t.Error("debugging port")
	}
	env := w.chromeSpawns()[0].Cmd.Env
	if !slices.Contains(env, "DISPLAY=:70") || slices.ContainsFunc(env, func(s string) bool { return strings.HasPrefix(s, "WAYLAND_DISPLAY=") }) {
		t.Errorf("env %v", env)
	}
	// The nested display's own cookie, not the desktop's.
	if !slices.Contains(env, "XAUTHORITY="+filepath.Join(w.l.Paths.DisplayDir(), "Xauthority")) {
		t.Errorf("env %v", env)
	}
	if m, _ := state.LoadMeta(w.chrome("chat").Dest); m.Purpose() != "chat" {
		t.Errorf("meta %v", m)
	}
}

func (w *world) guardRuns() [][]string {
	var out [][]string
	for _, c := range w.exec.Ran {
		if c.Argv[0] == "systemd-run" && slices.Contains(c.Argv, "Type=oneshot") {
			out = append(out, c.Argv)
		}
	}
	return out
}

// The logout guard: a unit bound to the Chrome's scope, after it and the
// display's (so it stops first at logout), whose stop closes the Chrome. The
// scopes come from the faked /proc/PID/cgroup that newWorld writes.
func TestLogoutGuard(t *testing.T) {
	w := newWorld(t)
	w.loggedIn["work"] = true
	if err := w.start("work", CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	c := w.chrome("work")
	st := w.l.running(c)
	ds, _ := state.Load(w.l.Paths.DisplayDir())
	own, xephyr := w.l.Proc.Unit(st.Chrome), w.l.Proc.Unit(ds.Xephyr)
	if own == "" || xephyr == "" || own == xephyr {
		t.Fatalf("the faked cgroups give no scopes: %q %q", own, xephyr)
	}
	// One per pid it ran as: identifying it restarts it.
	runs := w.guardRuns()
	if len(runs) == 0 {
		t.Fatal("no guard")
	}
	runs = runs[len(runs)-1:]
	unit := GuardUnit(w.l.GuardPrefix, c.Dest, st.Chrome)
	if !strings.HasPrefix(unit, fmt.Sprintf("claude-chrome-test-close-%d-", st.Chrome)) {
		t.Errorf("unit %s", unit)
	}
	for _, want := range []string{"--unit=" + unit, "After=" + own + " " + xephyr + " graphical-session.target",
		"BindsTo=" + own, "PartOf=graphical-session.target",
		// close-chrome finds the Chrome by its directory, so it works
		// even when config.json no longer names it.
		fmt.Sprintf("ExecStop=/usr/bin/claude-chrome close-chrome --dir %s work %d", c.Dest, st.Chrome),
		"HOME=" + w.l.Env["HOME"], state.RuntimeEnv + "=" + w.l.Env[state.RuntimeEnv]} {
		if !slices.Contains(runs[0], want) {
			t.Errorf("missing %q in %q", want, runs[0])
		}
	}

	// Ours already running is never restarted: that would close Chrome.
	w.exec.Ran = nil
	w.active = []string{unit}
	w.l.ensureLogoutGuard(c, st)
	if len(w.guardRuns()) != 0 {
		t.Error("guard installed twice")
	}
	// Nor is the Python's, when its ExecStop closes this Chrome.
	py := fmt.Sprintf("nested-chrome-close-%d", st.Chrome)
	w.active = []string{py}
	w.execStop = map[string]string{py: fmt.Sprintf("{ path=/usr/bin/python3 ; argv[]=/usr/bin/python3 -I x/nested_chrome.py "+
		"--account a@example.com close-chrome chrome-nested-work %d ; ignore_errors=no }", st.Chrome)}
	w.l.ensureLogoutGuard(c, st)
	if len(w.guardRuns()) != 0 {
		t.Error("guard installed beside the Python's")
	}
	// An unrelated unit that has the same pid in its name does not count.
	w.execStop = map[string]string{py: fmt.Sprintf("{ argv[]=/usr/bin/python3 -I x/nested_chrome.py close-chrome chrome-purpose-chat %d ; ignore_errors=no }", st.Chrome)}
	w.l.ensureLogoutGuard(c, st)
	if len(w.guardRuns()) != 1 {
		t.Error("an unrelated unit was taken for the guard")
	}
}

// close-chrome, as the guard runs it, works without config.json naming the
// Chrome: --dir gives its directory.
func TestCloseChromeByDir(t *testing.T) {
	w := newWorld(t)
	w.loggedIn["work"] = true
	if err := w.start("work", CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	c := w.chrome("work")
	st := w.l.running(c)
	delete(w.l.Cfg.Chromes, "work")
	if err := w.l.CloseChromeDir("work", c.Dest, st.Chrome+1); err != nil || w.l.running(c) == nil {
		t.Fatalf("closed another pid's Chrome: %v", err)
	}
	if err := w.l.CloseChromeDir("work", c.Dest, st.Chrome); err != nil {
		t.Fatal(err)
	}
	if w.l.running(c) != nil || w.grant() != nil {
		t.Error("still running or granted")
	}
}

func TestStartRefusals(t *testing.T) {
	t.Run("not one of the session's Chromes", func(t *testing.T) {
		w := newWorld(t)
		w.l.Env[ChromesEnv] = "chat"
		err := w.start("work", CreateOptions{})
		if ExitCode(err) != 1 || !strings.Contains(err.Error(), "CLAUDE_CHROMES=chat") {
			t.Errorf("%v", err)
		}
	})
	t.Run("the default is the first of CLAUDE_CHROMES", func(t *testing.T) {
		w := newWorld(t)
		w.l.Env[ChromesEnv] = "chat,work"
		w.loggedIn["chat"] = true
		if err := w.start("", CreateOptions{}); err != nil || !strings.Contains(w.out.String(), "deviceId=dev-chat") {
			t.Errorf("%v %s", err, w.out.String())
		}
	})
	t.Run("another account's Chrome", func(t *testing.T) {
		w := newWorld(t)
		err := w.start("other", CreateOptions{})
		if ExitCode(err) != 1 || !strings.Contains(err.Error(), "b@example.org") || !strings.Contains(err.Error(), "a@example.com") {
			t.Errorf("%v", err)
		}
		if len(w.exec.Spawned) != 0 {
			t.Error("spawned")
		}
	})
	t.Run("not logged in", func(t *testing.T) {
		w := newWorld(t)
		w.account = ""
		if err := w.start("work", CreateOptions{}); ExitCode(err) != 1 || !strings.Contains(err.Error(), "not logged in") {
			t.Errorf("%v", err)
		}
	})
	t.Run("unknown name", func(t *testing.T) {
		w := newWorld(t)
		if err := w.start("nope", CreateOptions{}); ExitCode(err) != 1 || !strings.Contains(err.Error(), "chat, other, work") {
			t.Errorf("%v", err)
		}
	})
	t.Run("no xdg-dbus-proxy", func(t *testing.T) {
		w := newWorld(t)
		w.exec.Missing = []string{"xdg-dbus-proxy"}
		if err := w.start("work", CreateOptions{}); ExitCode(err) != 1 || !strings.Contains(err.Error(), "sudo apt install xdg-dbus-proxy") {
			t.Errorf("%v", err)
		}
	})
	t.Run("a purpose Chrome is never a copy", func(t *testing.T) {
		w := newWorld(t)
		if err := w.start("chat", CreateOptions{Profile: "Default"}); ExitCode(err) != 1 {
			t.Errorf("%v", err)
		}
	})
	t.Run("a copy is taken while the user's Chrome runs", func(t *testing.T) {
		w := newWorld(t)
		chrome := w.l.Paths.UserChromeDir()
		os.MkdirAll(filepath.Join(chrome, "Default"), 0o700)
		os.WriteFile(filepath.Join(chrome, "Local State"), []byte(`{"profile":{"info_cache":{"Default":{"name":"P","user_name":"a@example.com"}}}}`), 0o600)
		os.WriteFile(filepath.Join(chrome, "Default", "Preferences"), []byte(`{"account_info":[{"account_id":"1","email":"a@example.com"}],"google":{"services":{"account_id":"1"}}}`), 0o600)
		os.Symlink("host-1", filepath.Join(chrome, "SingletonLock"))
		w.inUse[chrome] = "browser pid 5 runs on it"
		if err := w.start("work", CreateOptions{}); ExitCode(err) != 2 {
			t.Errorf("%v", err)
		}
		if m, _ := state.LoadMeta(w.chrome("work").Dest); m["profile"] != "Default" {
			t.Errorf("meta %v", m)
		}
		if out := w.out.String(); !strings.Contains(out, "while it runs") {
			t.Errorf("not said: %s", out)
		}
	})
}

func TestWrongSetupIsLeftAlone(t *testing.T) {
	w := newWorld(t)
	c := w.chrome("work")
	ds, err := w.l.Disp.Ensure(config.DisplayAuto, 10, 10)
	if err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(c.Dest, 0o700)
	pid, _ := w.exec.StandIn("google-chrome", "--user-data-dir="+c.Dest, "--remote-debugging-port=9222")
	st := &state.State{Account: c.C.Account, Display: ds.Display}
	if err := w.l.Proc.Record(c.Dest, st, state.KeyChrome, pid); err != nil {
		t.Fatal(err)
	}
	err = w.start("work", CreateOptions{})
	if ExitCode(err) != 1 || !strings.Contains(err.Error(), "wrong setup") {
		t.Errorf("%v", err)
	}
	if w.l.running(c) == nil {
		t.Error("stopped")
	}
}

func TestHungChromeIsRestarted(t *testing.T) {
	w := newWorld(t)
	w.loggedIn["work"] = true
	if err := w.start("work", CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	before := w.l.running(w.chrome("work")).Chrome
	w.broken["work"] = true
	w.hung = true
	err := w.start("work", CreateOptions{})
	if ExitCode(err) != 2 {
		t.Fatalf("%v", err)
	}
	after := w.l.running(w.chrome("work"))
	if after == nil || after.Chrome == before {
		t.Errorf("not restarted: %d %+v", before, after)
	}
	if !strings.Contains(w.out.String(), "hung") {
		t.Errorf("%s", w.out.String())
	}
}

func TestStopAndCloseChrome(t *testing.T) {
	w := newWorld(t)
	w.loggedIn["work"] = true
	if err := w.start("work", CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	c := w.chrome("work")
	st := w.l.running(c)
	if err := w.l.CloseChrome("work", st.Chrome+1); err != nil || w.l.running(c) == nil {
		t.Errorf("closed another pid's Chrome: %v", err)
	}
	if err := w.l.Stop("work"); err != nil {
		t.Fatal(err)
	}
	if w.l.running(c) != nil || w.grant() != nil {
		t.Error("still running or granted")
	}
	if _, ok := w.l.Disp.ServerDisplay(); !ok {
		t.Error("display stopped")
	}
	if err := w.l.Stop("work"); ExitCode(err) != 1 {
		t.Errorf("%v", err)
	}
	if err := w.l.StopDisplay(); err != nil {
		t.Fatal(err)
	}
	if _, ok := w.l.Disp.ServerDisplay(); ok {
		t.Error("display left")
	}
}

func TestStatus(t *testing.T) {
	w := newWorld(t)
	w.loggedIn["chat"] = true
	if err := w.start("chat", CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	w.out.Reset()
	w.l.Status("")
	out := w.out.String()
	for _, want := range []string{"display :70 running, clipboard bridge running", "deviceId=dev-chat theme: ok only chat.example.org granted",
		"other stopped deviceId=- (not made yet)"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}
}

func TestCheck(t *testing.T) {
	w := newWorld(t)
	if err := w.l.Check("work"); ExitCode(err) != 1 || !strings.Contains(err.Error(), "not running") {
		t.Errorf("%v", err)
	}
	w.loggedIn["work"] = true
	w.start("work", CreateOptions{})
	w.out.Reset()
	if err := w.l.Check("work"); err != nil || !strings.Contains(w.out.String(), "deviceId=dev-work") {
		t.Errorf("%v %s", err, w.out.String())
	}
	w.broken["work"] = true
	if err := w.l.Check("work"); ExitCode(err) != 1 || w.grant() != nil {
		t.Errorf("%v %+v", err, w.grant())
	}
}

func TestAdopt(t *testing.T) {
	w := newWorld(t)
	udd := func(name string) string {
		d := filepath.Join(w.root, name)
		os.MkdirAll(filepath.Join(d, "Default"), 0o700)
		os.WriteFile(filepath.Join(d, "Default", "Preferences"), []byte("{}"), 0o600)
		return d
	}
	if err := w.l.Adopt(udd("a"), "work", ""); ExitCode(err) != 1 || !strings.Contains(err.Error(), "account Chrome") {
		t.Errorf("%v", err)
	}
	os.MkdirAll(filepath.Join(w.l.Paths.UserChromeDir(), "Default"), 0o700)
	if err := w.l.Adopt(w.l.Paths.UserChromeDir(), "chat", ""); ExitCode(err) != 1 || !strings.Contains(err.Error(), "your own Chrome") {
		t.Errorf("%v", err)
	}
	if err := w.l.Adopt(filepath.Join(w.root, "home"), "chat", ""); ExitCode(err) != 1 {
		t.Errorf("a parent of the user's Chrome: %v", err)
	}
	os.MkdirAll(filepath.Join(w.root, "empty"), 0o700)
	if err := w.l.Adopt(filepath.Join(w.root, "empty"), "chat", ""); ExitCode(err) != 1 || !strings.Contains(err.Error(), "not a Chrome") {
		t.Errorf("%v", err)
	}
	busy := udd("busy")
	w.inUse[busy] = "browser pid 5 runs on it"
	if err := w.l.Adopt(busy, "chat", ""); ExitCode(err) != 1 || !strings.Contains(err.Error(), "in use") {
		t.Errorf("%v", err)
	}
	src := udd("mine")
	if err := w.l.Adopt(src, "chat", "dev-x"); err != nil {
		t.Fatal(err)
	}
	c := w.chrome("chat")
	if exists(src) || !exists(filepath.Join(c.Dest, "Default", "Preferences")) {
		t.Error("not moved")
	}
	if m, _ := state.LoadMeta(c.Dest); m.Device() != "dev-x" || m.Purpose() != "chat" {
		t.Errorf("%v", m)
	}
	if err := w.l.Adopt(udd("again"), "chat", ""); ExitCode(err) != 1 || !strings.Contains(err.Error(), "exists already") {
		t.Errorf("%v", err)
	}
}

func TestExitCode(t *testing.T) {
	if ExitCode(nil) != 0 || ExitCode(refuse("x")) != 1 || ExitCode(&NeedsUser{}) != 2 || ExitCode(&Exit{7}) != 7 ||
		ExitCode(errors.New("x")) != 1 {
		t.Error("wrong")
	}
}

func TestParseAuthStatus(t *testing.T) {
	if parseAuthStatus(`{"loggedIn":true,"email":"a@example.com"}`) != "a@example.com" || parseAuthStatus("Logged in") != "" {
		t.Error("wrong")
	}
}

// working starts name until it works, then returns its pid.
func (w *world) working(name string) int {
	w.t.Helper()
	w.loggedIn[name] = true
	if err := w.start(name, CreateOptions{}); err != nil {
		w.t.Fatalf("%v %s", err, w.err.String())
	}
	return w.l.running(w.chrome(name)).Chrome
}

// Ported from test_nested_chrome.py's repair and NEEDS USER tests.
func TestRepair(t *testing.T) {
	t.Run("an answering Chrome is never restarted", func(t *testing.T) {
		w := newWorld(t)
		pid := w.working("work")
		w.broken["work"] = true
		w.asked = nil
		err := w.start("work", CreateOptions{})
		if ExitCode(err) != 2 || w.l.running(w.chrome("work")).Chrome != pid {
			t.Errorf("%v", err)
		}
		if !slices.Equal(w.asked, []string{"--no-startup-window", OptionsPage}) {
			t.Errorf("asked %v", w.asked)
		}
	})
	t.Run("it recovers by itself on the second look", func(t *testing.T) {
		w := newWorld(t)
		pid := w.working("work")
		w.broken["work"] = true
		w.onAsk = func([]string) { w.broken["work"] = false }
		if err := w.start("work", CreateOptions{}); err != nil || w.l.running(w.chrome("work")).Chrome != pid {
			t.Errorf("%v", err)
		}
	})
	t.Run("a suspended process is resumed", func(t *testing.T) {
		w := newWorld(t)
		pid := w.working("work")
		w.broken["work"] = true
		w.exec.Signal(pid, syscall.SIGSTOP)
		for !w.l.Proc.Stopped(pid) {
			time.Sleep(5 * time.Millisecond)
		}
		w.onAsk = func([]string) { w.broken["work"] = false }
		if err := w.start("work", CreateOptions{}); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(w.out.String(), "suspended; resuming") || !slices.Contains(w.exec.Signals, fmt.Sprintf("%d:continued", pid)) {
			t.Errorf("%s %v", w.out.String(), w.exec.Signals)
		}
	})
	t.Run("a lost window is reopened", func(t *testing.T) {
		w := newWorld(t)
		w.working("work")
		w.broken["work"] = true
		w.noWindow = true
		w.start("work", CreateOptions{})
		if !slices.Contains(w.asked, "--new-window") {
			t.Errorf("%v", w.asked)
		}
	})
	t.Run("a logged-out Chrome is raised with its settings page, once", func(t *testing.T) {
		w := newWorld(t)
		w.working("work")
		w.broken["work"] = true
		w.start("work", CreateOptions{})
		w.asked = nil
		if err := w.start("work", CreateOptions{}); ExitCode(err) != 2 || slices.Contains(w.asked, OptionsPage) {
			t.Errorf("%v %v", err, w.asked)
		}
	})
	t.Run("setup opens the pages again", func(t *testing.T) {
		w := newWorld(t)
		w.working("work")
		w.asked = nil
		if err := w.l.Setup("work", false); ExitCode(err) != 2 || !slices.Equal(w.asked, []string{LoginPage, OptionsPage}) {
			t.Errorf("%v %v", err, w.asked)
		}
	})
}

// Ported from test_nested_chrome.py's grant tests.
func TestGrantRecords(t *testing.T) {
	t.Run("a failed start revokes only that Chrome's grant", func(t *testing.T) {
		w := newWorld(t)
		w.working("work")
		w.working("chat")
		w.broken["work"] = true
		if err := w.start("work", CreateOptions{}); ExitCode(err) != 2 {
			t.Fatal(err)
		}
		g := w.grant()
		if g == nil || g.Name != "chat" || len(g.Others) != 0 {
			t.Errorf("%+v", g)
		}
	})
	t.Run("stop deletes the records of that Chrome only", func(t *testing.T) {
		w := newWorld(t)
		w.working("work")
		w.working("chat")
		w.l.Stop("work")
		if g := w.grant(); g == nil || g.Name != "chat" || len(g.Others) != 0 {
			t.Errorf("%+v", g)
		}
	})
	t.Run("stop-display closes every Chrome and deletes all records", func(t *testing.T) {
		w := newWorld(t)
		w.working("work")
		w.working("chat")
		if err := w.l.StopDisplay(); err != nil {
			t.Fatal(err)
		}
		if w.grant() != nil || w.l.running(w.chrome("work")) != nil || w.l.running(w.chrome("chat")) != nil {
			t.Error("left")
		}
	})
	t.Run("forget refuses while connected, then deletes the records", func(t *testing.T) {
		w := newWorld(t)
		w.working("work")
		if err := w.l.Setup("work", true); ExitCode(err) != 1 || !strings.Contains(err.Error(), "connected") {
			t.Errorf("%v", err)
		}
		w.loggedIn["work"] = false
		if err := w.l.Setup("work", true); ExitCode(err) != 2 {
			t.Errorf("%v", err)
		}
		if m, _ := state.LoadMeta(w.chrome("work").Dest); m.Device() != "" || w.grant() != nil {
			t.Errorf("%v %+v", m, w.grant())
		}
	})
	t.Run("restarting a hung Chrome keeps other sessions' records", func(t *testing.T) {
		w := newWorld(t)
		w.working("work")
		other := &state.Grant{Dest: w.chrome("work").Dest, Device: "dev-work", Name: "work"}
		w.l.Paths.SaveGrant("sess-2", other)
		w.broken["work"] = true
		w.hung = true
		w.onAsk = nil
		w.start("work", CreateOptions{})
		if g, _ := w.l.Paths.LoadGrant("sess-2"); g == nil {
			t.Error("another session's grant was deleted")
		}
	})
}

func TestIdentity(t *testing.T) {
	t.Run("an ID that turns out not to be ours is not kept", func(t *testing.T) {
		w := newWorld(t)
		w.loggedIn["work"] = true
		w.broken["work"] = true
		if err := w.start("work", CreateOptions{}); ExitCode(err) != 2 {
			t.Fatal(err)
		}
		if m, _ := state.LoadMeta(w.chrome("work").Dest); m.Device() != "" {
			t.Errorf("kept %v", m)
		}
	})
	t.Run("the browser MCP server failing starts no Chrome", func(t *testing.T) {
		w := newWorld(t)
		w.mcpErr = &mcp.Error{Msg: "it broke"}
		err := w.start("work", CreateOptions{})
		if ExitCode(err) != 1 || !strings.Contains(err.Error(), "cannot check the browsers") || len(w.chromeSpawns()) != 0 {
			t.Errorf("%v %d", err, len(w.chromeSpawns()))
		}
	})
	t.Run("the home page is opened on launch only if set", func(t *testing.T) {
		w := newWorld(t)
		c := w.l.Cfg.Chromes["chat"]
		c.Home = "https://chat.example.org/app"
		w.l.Cfg.Chromes["chat"] = c
		w.working("chat")
		w.working("work")
		for _, s := range w.chromeSpawns() {
			last := s.Cmd.Argv[len(s.Cmd.Argv)-1]
			isChat := slices.Contains(s.Cmd.Argv, "--user-data-dir="+w.chrome("chat").Dest)
			if isChat != (last == "https://chat.example.org/app") {
				t.Errorf("%v", s.Cmd.Argv)
			}
		}
	})
}

// x gives its command the terminal (stdin, stdout and stderr), for programs
// that ask questions, and exits with its status.
func TestXInheritsTerminal(t *testing.T) {
	w := newWorld(t)
	w.loggedIn["work"] = true
	if err := w.start("work", CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	in := strings.NewReader("typed")
	w.l.In = in
	w.exec.Answer = func(c sys.Cmd) sys.Result {
		if c.Argv[0] == "xdotool" {
			return sys.Result{Code: 3}
		}
		return w.answer(c)
	}
	err := w.l.X("work", []string{"xdotool", "getactivewindow"})
	if ExitCode(err) != 3 {
		t.Errorf("exit %d (%v), want the command's 3", ExitCode(err), err)
	}
	var ran *sys.Cmd
	for i := range w.exec.Ran {
		if w.exec.Ran[i].Argv[0] == "xdotool" {
			ran = &w.exec.Ran[i]
		}
	}
	if ran == nil {
		t.Fatal("xdotool not run")
	}
	if ran.Stdin != io.Reader(in) || ran.Stdout != w.l.Out || ran.Stderr != w.l.Err {
		t.Errorf("x does not pass the terminal: %+v", ran)
	}
	if !slices.Contains(ran.Env, "XAUTHORITY="+filepath.Join(w.l.Paths.DisplayDir(), "Xauthority")) {
		t.Errorf("x without the nested display's cookie: %v", ran.Env)
	}
}

// stop-display looks for Chromes it does not know before closing anything:
// it refuses with every configured Chrome still running, and names the fix.
func TestStopDisplayWithUnknownChromes(t *testing.T) {
	w := newWorld(t)
	w.loggedIn["work"] = true
	if err := w.start("work", CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	var unknown []string
	w.l.OnDisplay = func(n int) []string { return unknown }
	unknown = []string{"pid 9 on /somewhere/else"}
	err := w.l.StopDisplay()
	if ExitCode(err) != 1 || !strings.Contains(err.Error(), "pid 9 on /somewhere/else") ||
		!strings.Contains(err.Error(), "then run claude-chrome stop-display again") {
		t.Fatalf("%v", err)
	}
	if w.l.running(w.chrome("work")) == nil || w.grant() == nil {
		t.Error("a configured Chrome was closed before the refusal")
	}
	if _, ok := w.l.Disp.ServerDisplay(); !ok {
		t.Error("display stopped")
	}
	unknown = nil
	if err := w.l.StopDisplay(); err != nil {
		t.Fatal(err)
	}
	if w.l.running(w.chrome("work")) != nil {
		t.Error("still running")
	}
}

// A home changed in config.json while the Chrome runs is reported by start
// and status; the Chrome is kept, as only a new start opens the home.
func TestHomeChangedWhileRunning(t *testing.T) {
	w := newWorld(t)
	w.loggedIn["chat"] = true
	if err := w.start("chat", CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	pid := w.l.running(w.chrome("chat")).Chrome
	c := w.l.Cfg.Chromes["chat"]
	c.Home = "https://chat.example.org/app"
	w.l.Cfg.Chromes["chat"] = c
	w.err.Reset()
	if err := w.start("chat", CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	if st := w.l.running(w.chrome("chat")); st == nil || st.Chrome != pid {
		t.Error("restarted")
	}
	if !strings.Contains(w.err.String(), "and the configuration now says") || !strings.Contains(w.err.String(), "https://chat.example.org/app") {
		t.Errorf("not reported: %q", w.err.String())
	}
	w.out.Reset()
	w.l.Status("chat")
	if !strings.Contains(w.out.String(), "home changed") {
		t.Errorf("%s", w.out.String())
	}
}

// A Chrome that is restarted, or found crashed, loses its grants in every
// session: a session that selected it must start and select it again,
// rather than drive whatever now answers to the old deviceId.
func TestRestartRevokesGrants(t *testing.T) {
	grantOther := func(w *world) {
		c := w.chrome("work")
		if err := w.l.Paths.GrantChrome("sess-2", "work", c.Dest, "dev-work"); err != nil {
			t.Fatal(err)
		}
	}
	otherHas := func(w *world) bool {
		g, _ := w.l.Paths.LoadGrant("sess-2")
		return g != nil && slices.ContainsFunc(g.All(), func(x state.Granted) bool { return x.Dest == w.chrome("work").Dest })
	}
	t.Run("a hung Chrome restarted is selected nowhere", func(t *testing.T) {
		w := newWorld(t)
		w.working("work")
		grantOther(w)
		w.l.Paths.UpdateGrant("sess-2", func(g *state.Grant) *state.Grant {
			g.Selected, g.SelectedDevice = true, "dev-work"
			return g
		})
		w.broken["work"], w.hung = true, true
		if err := w.start("work", CreateOptions{}); ExitCode(err) != 2 {
			t.Fatalf("%v", err)
		}
		// Its record is kept (as the Python kept it), but the session
		// has to select it again.
		g, _ := w.l.Paths.LoadGrant("sess-2")
		if !otherHas(w) || g.Selection() != "" {
			t.Errorf("%+v", g)
		}
	})
	t.Run("a crashed Chrome, at status", func(t *testing.T) {
		w := newWorld(t)
		pid := w.working("work")
		grantOther(w)
		w.exec.Signal(pid, syscall.SIGKILL)
		for w.l.running(w.chrome("work")) != nil {
			time.Sleep(5 * time.Millisecond)
		}
		// While a start holds the lock, status leaves grants alone: that
		// start may be launching it again right now.
		lock, err := w.l.Paths.TakeLock()
		if err != nil {
			t.Fatal(err)
		}
		w.l.Status("")
		if !otherHas(w) {
			t.Error("status revoked without the start lock")
		}
		lock.Release()
		w.l.Status("")
		if otherHas(w) || w.grant() != nil {
			t.Error("a crashed Chrome is still granted")
		}
	})
	t.Run("a crashed Chrome, at start", func(t *testing.T) {
		w := newWorld(t)
		pid := w.working("work")
		grantOther(w)
		w.exec.Signal(pid, syscall.SIGKILL)
		for w.l.running(w.chrome("work")) != nil {
			time.Sleep(5 * time.Millisecond)
		}
		w.start("work", CreateOptions{})
		if otherHas(w) {
			t.Error("another session keeps its grant of the crashed Chrome")
		}
	})
}

// A user-data-dir is judged in use by a browser running on it or a live
// SingletonLock (InUse, which the CLI makes from discovery's judgement), so
// a stale lock left by a crash blocks nothing.
func TestInUse(t *testing.T) {
	userChrome := func(w *world) string {
		chrome := w.l.Paths.UserChromeDir()
		os.MkdirAll(filepath.Join(chrome, "Default"), 0o700)
		os.WriteFile(filepath.Join(chrome, "Local State"), []byte(`{"profile":{"info_cache":{"Default":{"name":"P","user_name":"a@example.com"}}}}`), 0o600)
		os.WriteFile(filepath.Join(chrome, "Default", "Preferences"), []byte(`{"account_info":[{"account_id":"1","email":"a@example.com"}],"google":{"services":{"account_id":"1"}}}`), 0o600)
		os.Symlink("host-1", filepath.Join(chrome, "SingletonLock"))
		return chrome
	}
	t.Run("a stale lock on the profile to copy does not block the copy", func(t *testing.T) {
		w := newWorld(t)
		userChrome(w)
		w.start("work", CreateOptions{})
		if !exists(filepath.Join(w.chrome("work").Dest, "Default", "Preferences")) {
			t.Errorf("not copied: %s", w.err.String())
		}
	})
	t.Run("a Chrome dir in use is not prepared or launched", func(t *testing.T) {
		w := newWorld(t)
		c := w.chrome("work")
		os.MkdirAll(filepath.Join(c.Dest, "Default"), 0o700)
		w.inUse[c.Dest] = "browser pid 5 runs on it"
		err := w.start("work", CreateOptions{})
		if ExitCode(err) != 1 || !strings.Contains(err.Error(), "browser pid 5 runs on it") {
			t.Errorf("%v", err)
		}
		if len(w.chromeSpawns()) != 0 {
			t.Error("launched")
		}
		if exists(filepath.Join(c.Dest, "Default", "Preferences")) {
			t.Error("prepared")
		}
	})
}

// A Chrome that survives SIGTERM keeps its state file, so that the next
// stop or start still knows it, and start refuses to launch beside it.
func TestStubbornChromeKeepsItsRecord(t *testing.T) {
	w := newWorld(t)
	pid := w.working("work")
	c := w.chrome("work")
	w.l.Exec = stubborn{w.exec}
	w.l.Disp.Exec = stubborn{w.exec}
	if err := w.l.Stop("work"); err == nil {
		t.Error("stop reported success")
	}
	if st, _ := state.Load(c.Dest); st == nil || st.Chrome != pid {
		t.Errorf("record lost: %+v", st)
	}
	if w.l.running(c) == nil {
		t.Fatal("it should still run")
	}
}

// stubborn ignores SIGTERM, as a hung Chrome may.
type stubborn struct{ *systest.Exec }

func (s stubborn) Signal(pid int, sig syscall.Signal) error {
	if sig == syscall.SIGTERM {
		return nil
	}
	return s.Exec.Signal(pid, sig)
}

// Checklist entries that had no test of their own.
func TestStartChecklist(t *testing.T) {
	t.Run("without CLAUDE_CHROMES the default is the account Chrome, never a purpose one", func(t *testing.T) {
		w := newWorld(t)
		w.loggedIn["work"], w.loggedIn["chat"] = true, true
		// chat (a purpose Chrome of the same account) sorts first.
		if err := w.start("", CreateOptions{}); err != nil {
			t.Fatal(err)
		}
		if w.l.running(w.chrome("work")) == nil || w.l.running(w.chrome("chat")) != nil {
			t.Error("not the account Chrome")
		}
	})
	t.Run("a working Chrome gets no pages and is not raised", func(t *testing.T) {
		w := newWorld(t)
		w.working("work")
		w.asked, w.raised = nil, nil
		if err := w.start("work", CreateOptions{}); err != nil {
			t.Fatal(err)
		}
		if slices.Contains(w.asked, OptionsPage) || slices.Contains(w.asked, LoginPage) || len(w.raised) != 0 {
			t.Errorf("asked %v, raised %v", w.asked, w.raised)
		}
	})
	t.Run("a logged-out Chrome is raised with its pages", func(t *testing.T) {
		w := newWorld(t)
		err := w.start("work", CreateOptions{})
		if ExitCode(err) != 2 {
			t.Fatalf("%v", err)
		}
		st := w.l.running(w.chrome("work"))
		if st == nil || !slices.Contains(w.raised, st.Chrome) || !slices.Contains(w.asked, LoginPage) {
			t.Errorf("asked %v, raised %v", w.asked, w.raised)
		}
	})
	t.Run("a scrub failure leaves no copy and launches nothing", func(t *testing.T) {
		w := newWorld(t)
		chrome := w.l.Paths.UserChromeDir()
		os.MkdirAll(filepath.Join(chrome, "Default"), 0o700)
		os.WriteFile(filepath.Join(chrome, "Local State"), []byte(`{"profile":{"info_cache":{"Default":{"name":"P","user_name":"a@example.com"}}}}`), 0o600)
		os.WriteFile(filepath.Join(chrome, "Default", "Preferences"), []byte(`{"account_info":[{"account_id":"1","email":"a@example.com"}],"google":{"services":{"account_id":"1"}}}`), 0o600)
		os.WriteFile(filepath.Join(chrome, "Default", "Web Data"), []byte("SQLite format 3\x00 not a database"), 0o600)
		w.l.SQL = func(db, script string) (string, error) {
			if script == "select 1;" || script == "pragma quick_check;" { // the copy checks out; the scrub fails
				return "ok\n", nil
			}
			return "", errors.New("file is not a database")
		}
		if err := w.start("work", CreateOptions{}); err == nil || !strings.Contains(err.Error(), "not a database") {
			t.Fatalf("%v", err)
		}
		c := w.chrome("work")
		if exists(c.Dest) || exists(c.Dest+".partial") {
			t.Error("a copy is left")
		}
		if len(w.chromeSpawns()) != 0 {
			t.Error("launched")
		}
	})
	t.Run("a stopped Chrome is started again, not made anew", func(t *testing.T) {
		w := newWorld(t)
		w.working("work")
		c := w.chrome("work")
		mark := filepath.Join(c.Dest, "Default", "marker")
		os.WriteFile(mark, []byte("kept"), 0o600)
		if err := w.l.Stop("work"); err != nil {
			t.Fatal(err)
		}
		w.asked = nil
		n := len(w.chromeSpawns())
		if err := w.start("work", CreateOptions{}); err != nil {
			t.Fatal(err)
		}
		if !exists(mark) || len(w.chromeSpawns()) != n+1 || slices.Contains(w.asked, LoginPage) {
			t.Errorf("asked %v, spawns %d -> %d", w.asked, n, len(w.chromeSpawns()))
		}
	})
}

// ExecStop arguments are quoted as systemd parses them: spaces, quotes,
// backslashes and $ (variables, expanded at exec time) are escaped; % is
// left alone, as systemd-run passes it through unexpanded.
func TestSystemdQuote(t *testing.T) {
	for in, want := range map[string]string{
		"/usr/bin/claude-chrome": "/usr/bin/claude-chrome",
		"/home/a b/x":            `"/home/a b/x"`,
		`/a"b\c`:                 `"/a\"b\\c"`,
		"/a%b$c":                 "/a%b$$c",
		"/a b;c%":                `"/a b;c%"`,
		"":                       `""`,
	} {
		if got := systemdQuote(in); got != want {
			t.Errorf("%q: %s, want %s", in, got, want)
		}
	}
}

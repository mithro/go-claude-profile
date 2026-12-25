// Package display finds or starts the nested X display every Chrome
// appears on, and its clipboard bridge, and works with the Chrome windows on
// it: finding, raising and closing them.
//
// The nested display is a Xephyr nested in a desktop session that already
// exists (the caller's, an x11 login session or Chrome Remote Desktop's),
// or, with no desktop, claude-chrome's own VNC server.
package display

import (
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/mithro/go-claude-profile/internal/chrome/state"
	"github.com/mithro/go-claude-profile/internal/chrome/sys"
	"github.com/mithro/go-claude-profile/internal/config"
	"github.com/mithro/go-claude-profile/internal/x11"
	"github.com/mithro/go-claude-profile/internal/xdg"
)

// Session is a graphical login session of this user, as loginctl lists it.
type Session struct {
	ID      string
	Type    string // x11, wayland, tty, ...
	Display string // ":0"; "" when none
	Active  bool
}

// Host is everything the display code touches.
type Host struct {
	Exec sys.Exec
	Proc state.Proc
	// ScanRoot is the /proc searched for Chrome Remote Desktop sessions; "" is
	// Proc.Root.
	ScanRoot string
	Paths    state.Paths
	// Env is the caller's environment.
	Env      map[string]string
	Hostname string
	UID      int
	// Self is claude-chrome's own path, for the clipboard bridge.
	Self string
	// DisplayBase is the lowest display number a new Xephyr may take.
	DisplayBase int
	// VNCBase is the lowest display number a new VNC display may take
	// (0: DefaultVNCBase), and VNCDisplay the one config.json pins.
	VNCBase    int
	VNCDisplay *int
	// SocketInfo reports a Unix socket's owner, listening pid and mode;
	// nil: SocketInfo.
	SocketInfo func(path string) (uid, pid int, mode os.FileMode, err error)
	// SocketPathMax is the longest Unix socket path; 0: the kernel's.
	SocketPathMax int
	// Exists reports whether a path exists (for free display numbers).
	Exists func(path string) bool
	// Dial connects to a local display with an Xauthority file ("" none).
	Dial func(display, xauthority string) (*x11.Conn, error)
	// Answers reports whether a display accepts a connection; nil means
	// one made with Dial.
	Answers func(display, xauthority string) error
	// PeerUIDs is x11.PeerUIDs.
	PeerUIDs func(n int) map[string]int
	// ServerPID is the pid listening on display n's sockets, 0 when not
	// known, an error when they disagree; nil: not checked.
	ServerPID func(n int) (int, error)
	// WindowsOf, if set, replaces looking Chrome's windows up over X.
	WindowsOf func(n, pid int) []uint32
	// RaiseWindows, if set, replaces raising Chrome's windows over X.
	RaiseWindows func(n, pid int)
	// Screen, if set, replaces connecting to nested display n for driving it.
	Screen func(n int) (Screen, error)
	// Sleep waits; tests make it instant.
	Sleep func(time.Duration)
	// Warn reports something the user should know.
	Warn func(format string, args ...any)
}

// NoDesktop is Choose's refusal when no desktop is usable: in auto mode,
// claude-chrome then starts its own VNC display.
type NoDesktop struct{ Msg string }

func (e *NoDesktop) Error() string { return e.Msg }

// usable reports whether display (":N") is a desktop to nest in: it is
// not one of claude-chrome's own displays, every socket of it belongs to
// this user (SO_PEERCRED), and it answers with one of xauths.
func (h *Host) usable(display string, own int, xauths []string) (xauth string, why string) {
	n, err := x11.Number(display)
	if err != nil {
		return "", err.Error()
	}
	if n == own {
		return "", fmt.Sprintf("%s is claude-chrome's own nested display", display)
	}
	uids := h.PeerUIDs(n)
	if len(uids) == 0 {
		return "", fmt.Sprintf("nothing listens on %s", display)
	}
	for addr, uid := range uids {
		if uid != h.UID {
			return "", fmt.Sprintf("%s (%s) belongs to uid %d, not to this user", display, addr, uid)
		}
	}
	if why := h.serverProblem(n); why != "" {
		return "", why
	}
	var whys []string
	for _, xa := range xauths {
		err := h.answers(display, xa)
		if err == nil {
			return xa, ""
		}
		whys = append(whys, fmt.Sprintf("with %s: %v", xa, err))
	}
	return "", fmt.Sprintf("%s does not answer (%s)", display, strings.Join(whys, "; "))
}

func (h *Host) xauthorities() []string {
	var out []string
	add := func(p string) {
		if p != "" && !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	add(h.Env["XAUTHORITY"])
	add(filepath.Join(h.Paths.Home, ".Xauthority"))
	if rt := xdg.Dir(h.Env, "XDG_RUNTIME_DIR", ""); rt != "" {
		add(filepath.Join(rt, "gdm", "Xauthority"))
	}
	return out
}

// Choose picks the desktop a Xephyr nested display is shown on, for mode:
// the calling environment's DISPLAY when it is usable, else an x11 login
// session's display, else Chrome Remote Desktop's session display. own is
// claude-chrome's own nested display (-1: none). With none usable the error is a *NoDesktop.
func (h *Host) Choose(mode string, own int) (display, xauth string, err error) {
	switch mode {
	case "", config.DisplayAuto, config.DisplayXephyr:
	case config.DisplayVNC:
		return "", "", errors.New("display.mode is vnc: claude-chrome's own VNC display is used, not a desktop")
	default:
		return "", "", fmt.Errorf("display.mode %q is not known", mode)
	}
	var whys []string
	if d := h.Env["DISPLAY"]; d != "" {
		xa, why := h.usable(d, own, h.xauthorities())
		if why == "" {
			return d, xa, nil
		}
		whys = append(whys, "DISPLAY="+d+": "+why)
	} else {
		whys = append(whys, "DISPLAY is not set")
	}
	sessions, err := h.sessions()
	if err != nil {
		whys = append(whys, "loginctl: "+err.Error())
	}
	slices.SortStableFunc(sessions, func(a, b Session) int {
		if a.Active == b.Active {
			return 0
		}
		if a.Active {
			return -1
		}
		return 1
	})
	for _, s := range sessions {
		if s.Type != "x11" || s.Display == "" {
			continue
		}
		xa, why := h.usable(s.Display, own, h.xauthorities())
		if why == "" {
			return s.Display, xa, nil
		}
		whys = append(whys, "session "+s.ID+": "+why)
	}
	// Chrome Remote Desktop's virtual session is not a login session.
	crd, why := h.crdSessions()
	if why != "" {
		whys = append(whys, "Chrome Remote Desktop: "+why)
	}
	for _, s := range crd {
		xa, why := h.usable(s.Display, own, append(slices.Clone(s.XAuths), h.xauthorities()...))
		if why == "" {
			return s.Display, xa, nil
		}
		whys = append(whys, "Chrome Remote Desktop "+s.Display+": "+why)
	}
	what := "no desktop session to nest the Chromes' display in"
	if mode == config.DisplayXephyr {
		what = "display.mode is xephyr, and there is " + what
	}
	fix := "set display.mode to auto or vnc in config.local.json for claude-chrome's own VNC display, or run it from a " +
		"desktop session (local or Chrome Remote Desktop) with DISPLAY set"
	return "", "", &NoDesktop{fmt.Sprintf("%s (%s); %s", what, strings.Join(whys, "; "), fix)}
}

// sessions lists this user's login sessions through loginctl.
func (h *Host) sessions() ([]Session, error) {
	r, err := h.Exec.Run(sys.Cmd{Argv: []string{"loginctl", "list-sessions", "--no-legend"}, Env: h.envList(nil)})
	if err != nil {
		return nil, err
	}
	if r.Code != 0 {
		return nil, errors.New(strings.TrimSpace(r.Stderr))
	}
	var out []Session
	for _, line := range strings.Split(r.Stdout, "\n") {
		f := strings.Fields(line)
		if len(f) < 2 || f[1] != strconv.Itoa(h.UID) {
			continue
		}
		s, err := h.Exec.Run(sys.Cmd{Argv: []string{"loginctl", "show-session", f[0], "-p", "Type", "-p", "Display",
			"-p", "Active"}, Env: h.envList(nil)})
		if err != nil || s.Code != 0 {
			continue
		}
		out = append(out, ParseSession(f[0], s.Stdout))
	}
	return out, nil
}

// ParseSession reads `loginctl show-session -p Type -p Display -p Active`.
func ParseSession(id, text string) Session {
	s := Session{ID: id}
	for _, line := range strings.Split(text, "\n") {
		k, v, _ := strings.Cut(strings.TrimSpace(line), "=")
		switch k {
		case "Type":
			s.Type = v
		case "Display":
			s.Display = v
		case "Active":
			s.Active = v == "yes"
		}
	}
	return s
}

// envList is the caller's environment with changes (a "" value removes).
func (h *Host) envList(set map[string]string) []string {
	m := map[string]string{}
	for k, v := range h.Env {
		m[k] = v
	}
	for k, v := range set {
		if v == "" {
			delete(m, k)
		} else {
			m[k] = v
		}
	}
	out := make([]string, 0, len(m))
	for k, v := range m {
		out = append(out, k+"="+v)
	}
	slices.Sort(out)
	return out
}

// EnvList is the caller's environment with changes (a "" value removes).
func (h *Host) EnvList(set map[string]string) []string { return h.envList(set) }

// Scoped is cmd run in a systemd user scope of its own, so that it outlives
// the terminal (systemd-run execs cmd, so the pid is cmd's), with these
// properties; cmd itself when there is no systemd user manager.
func (h *Host) Scoped(cmd []string, props config.Limits, desc string) []string {
	r, err := h.Exec.Run(sys.Cmd{Argv: []string{"systemctl", "--user", "show-environment"}, Env: h.envList(nil)})
	if err != nil || r.Code != 0 {
		return cmd
	}
	out := []string{"systemd-run", "--user", "--scope", "--quiet", "--collect"}
	if desc != "" {
		out = append(out, "--description="+desc)
	}
	keys := make([]string, 0, len(props))
	for k := range props {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		out = append(out, "-p", k+"="+props[k])
	}
	return append(append(out, "--"), cmd...)
}

// freeDisplay is the lowest display number from DisplayBase up with no
// socket file, no lock file and nothing answering on either socket (a
// server may listen on the abstract one only).
func (h *Host) freeDisplay() int {
	n := h.DisplayBase
	for h.Exists(fmt.Sprintf("%s/X%d", x11.SocketDir, n)) || h.Exists(fmt.Sprintf("/tmp/.X%d-lock", n)) ||
		len(h.PeerUIDs(n)) > 0 {
		n++
	}
	return n
}

// NestedXAuthority is the nested display's Xauthority file, "" when it has
// none (a display the Python version started takes clients without one).
func (h *Host) NestedXAuthority() string {
	p := filepath.Join(h.Paths.DisplayDir(), "Xauthority")
	if _, err := os.Stat(p); err != nil {
		return ""
	}
	return p
}

// writeCookie gives nested display n a fresh MIT-MAGIC-COOKIE-1 in a 0600
// Xauthority file, written here rather than with xauth so that the cookie
// is on no command line. It has an entry for this host and a wildcard one.
func (h *Host) writeCookie(n int) (string, error) {
	cookie := make([]byte, 16)
	if _, err := rand.Read(cookie); err != nil {
		return "", err
	}
	data := x11.AppendWildCookie(x11.AppendCookie(nil, h.Hostname, n, cookie), n, cookie)
	path := filepath.Join(h.Paths.DisplayDir(), "Xauthority")
	tmp := path + ".new"
	os.Remove(tmp)
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return "", err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return "", err
	}
	if err := f.Close(); err != nil {
		return "", err
	}
	return path, os.Rename(tmp, path)
}

// ours says why display n is not this user's own server, "" when every
// socket that answers for it (abstract and file) is this user's
// (SO_PEERCRED): a server of someone else's on our number would see every
// window and keystroke of the Chromes.
func (h *Host) ours(n int) string {
	uids := h.PeerUIDs(n)
	if len(uids) == 0 {
		return fmt.Sprintf("nothing answers on the nested display :%d", n)
	}
	addrs := make([]string, 0, len(uids))
	for a := range uids {
		addrs = append(addrs, a)
	}
	slices.Sort(addrs)
	for _, a := range addrs {
		if uids[a] != h.UID {
			return fmt.Sprintf("the nested display :%d's socket %s belongs to uid %d, not to this user", n, a, uids[a])
		}
	}
	return ""
}

// Ours says why display n is not this user's own server, "" when it is.
func (h *Host) Ours(n int) string { return h.ours(n) }

// ServerKeys are every process of the nested display, in the order they
// are stopped.
var ServerKeys = []string{state.KeyClipbridge, state.KeyWM, state.KeyVNC, state.KeyXephyr}

// Server is the running nested display's state; nil when none runs.
func (h *Host) Server() *state.State {
	st, err := state.Load(h.Paths.DisplayDir())
	if err != nil || st == nil || !h.Proc.Alive(st, st.ServerKey()) {
		return nil
	}
	return st
}

// ServerDisplay is the running nested display's number; ok is false when
// none runs.
func (h *Host) ServerDisplay() (int, bool) {
	st := h.Server()
	if st == nil {
		return 0, false
	}
	return st.Display, true
}

// Ensure returns the nested display's state, starting it if it does not
// run: a Xephyr shown on the desktop Choose picks, with the clipboard
// bridge; or, in vnc mode or in auto mode without a desktop, claude-chrome's
// own VNC server. The display is started once and shared by every Chrome;
// it stays open until StopDisplay.
func (h *Host) Ensure(mode string, width, height int) (*state.State, error) {
	dir := h.Paths.DisplayDir()
	if err := state.MkPrivateDir(dir); err != nil {
		return nil, err
	}
	st, err := state.Load(dir)
	if err != nil {
		return nil, err
	}
	if st == nil || !h.Proc.Alive(st, st.ServerKey()) {
		if st != nil {
			h.StopRecorded(dir, st, ServerKeys)
		}
		if st, err = h.start(mode, width, height); err != nil {
			return nil, err
		}
	} else if why := h.ours(st.Display); why != "" {
		return nil, fmt.Errorf("%s, so no Chrome is shown on it; run claude-chrome stop-display, or end that server", why)
	} else if st.Mode == state.ModeVNC {
		if why := authFileProblem(filepath.Join(dir, "Xauthority")); why != "" {
			return nil, fmt.Errorf("the VNC display :%d cannot be trusted: %s, and then it takes every local client; "+
				"run claude-chrome stop-display, then start again", st.Display, why)
		}
		if why := h.vncProblem(st); why != "" {
			return nil, fmt.Errorf("the VNC display :%d cannot be trusted: %s; run claude-chrome stop-display, "+
				"then start again", st.Display, why)
		}
	}
	if st.Mode == state.ModeVNC {
		return st, nil // no desktop to bridge a clipboard to
	}
	if !h.Proc.Alive(st, state.KeyClipbridge) {
		// Only towards a checked desktop: the recorded one if it is still
		// usable, else whichever Choose picks now.
		host, hxa := st.Host, st.HostXAuth
		why := "no desktop is recorded"
		if host != "" {
			_, why = h.usable(host, st.Display, []string{hxa})
		}
		if why != "" {
			var err error
			if host, hxa, err = h.Choose(mode, st.Display); err != nil {
				return nil, fmt.Errorf("no checked desktop for the clipboard bridge: %w", err)
			}
			st.Host, st.HostXAuth = host, hxa
			if err := state.Save(dir, st); err != nil {
				return nil, err
			}
		}
		args := []string{h.Self, "clipbridge"}
		if hxa != "" {
			args = append(args, "--host-xauthority", hxa)
		}
		if nxa := h.NestedXAuthority(); nxa != "" {
			args = append(args, "--nested-xauthority", nxa)
		}
		cmd := h.Scoped(append(args, host, fmt.Sprintf(":%d", st.Display)), nil, "")
		pid, err := h.Exec.Spawn(sys.Cmd{Argv: cmd, Env: h.envList(nil)}, filepath.Join(dir, "clipbridge.log"))
		if err != nil {
			return nil, err
		}
		if err := h.Proc.Record(dir, st, state.KeyClipbridge, pid); err != nil {
			return nil, err
		}
	}
	return st, nil
}

// start starts the nested display for mode.
func (h *Host) start(mode string, width, height int) (*state.State, error) {
	if mode == config.DisplayVNC {
		return h.startVNC(width, height)
	}
	host, xauth, err := h.Choose(mode, -1)
	var nd *NoDesktop
	if errors.As(err, &nd) && mode != config.DisplayXephyr {
		st, verr := h.startVNC(width, height)
		if verr != nil {
			return nil, fmt.Errorf("%v; and there is no desktop to nest it in (%s)", verr, nd.Msg)
		}
		h.Warn("no desktop to nest the Chromes' display in, so they are on claude-chrome's own VNC display :%d (%s)",
			st.Display, nd.Msg)
		return st, nil
	}
	if err != nil {
		return nil, err
	}
	return h.startXephyr(host, xauth, width, height)
}

// startXephyr starts a Xephyr shown on desktop host.
func (h *Host) startXephyr(host, xauth string, width, height int) (*state.State, error) {
	dir := h.Paths.DisplayDir()
	if _, err := h.Exec.LookPath("Xephyr"); err != nil {
		return nil, errors.New("Xephyr is not installed: sudo apt install xserver-xephyr")
	}
	n := h.freeDisplay()
	auth, err := h.writeCookie(n)
	if err != nil {
		return nil, err
	}
	st := &state.State{Display: n, Host: host, HostXAuth: xauth, BootID: h.Proc.Boot(), Starts: map[string]uint64{}}
	// -noreset: the server must survive its last client closing.
	// -auth: only clients with the cookie get in.
	cmd := h.Scoped([]string{"Xephyr", fmt.Sprintf(":%d", n), "-auth", auth, "-screen", fmt.Sprintf("%dx%d", width, height),
		"-title", fmt.Sprintf("Nested Chrome :%d", n), "-resizeable", "-no-host-grab", "-noreset"}, nil, "")
	pid, err := h.Exec.Spawn(sys.Cmd{Argv: cmd, Env: h.envList(map[string]string{"DISPLAY": host, "XAUTHORITY": xauth})},
		filepath.Join(dir, "xephyr.log"))
	if err != nil {
		return nil, err
	}
	if err := h.Proc.Record(dir, st, state.KeyXephyr, pid); err != nil {
		return nil, err
	}
	if !h.waitSocket(n) {
		h.StopRecorded(dir, st, []string{state.KeyXephyr})
		return nil, fmt.Errorf("Xephyr :%d did not start; see %s", n, filepath.Join(dir, "xephyr.log"))
	}
	if why := h.ours(n); why != "" {
		h.StopRecorded(dir, st, []string{state.KeyXephyr})
		return nil, fmt.Errorf("%s; it was not used", why)
	}
	return st, nil
}

// StopRecorded stops what st recorded under keys (SIGTERM to each process
// group, waiting up to 5 s) and removes dir's state file, whatever happens.
func (h *Host) StopRecorded(dir string, st *state.State, keys []string) (stopped bool) {
	stopped = true
	// A process that survived keeps the record, so that it is still known.
	defer func() {
		if stopped {
			state.Remove(dir)
			if slices.Contains(keys, state.KeyXephyr) || slices.Contains(keys, state.KeyVNC) {
				os.Remove(filepath.Join(dir, "Xauthority")) // its cookie
			}
			if slices.Contains(keys, state.KeyVNC) {
				os.Remove(filepath.Join(dir, "vncpasswd"))
				os.Remove(filepath.Join(dir, "vnc.sock"))
			}
		}
	}()
	for _, k := range keys {
		if !h.Proc.Alive(st, k) {
			continue
		}
		if err := h.Exec.Signal(st.PID(k), syscall.SIGTERM); err != nil {
			continue
		}
		gone := false
		for range 50 {
			if !h.Proc.Alive(st, k) {
				gone = true
				break
			}
			h.Sleep(100 * time.Millisecond)
		}
		if !gone {
			h.Warn("%s (pid %d) did not exit after SIGTERM", k, st.PID(k))
			stopped = false
		}
	}
	return stopped
}

func (h *Host) nested(n int) (*x11.Conn, error) {
	return h.Dial(fmt.Sprintf(":%d", n), h.NestedXAuthority())
}

// ChromeClass is the WM_CLASS of Google Chrome's windows.
const ChromeClass = "google-chrome"

// Windows lists the viewable windows of Chrome pid on nested display n.
func (h *Host) Windows(n, pid int) []uint32 {
	if h.WindowsOf != nil {
		return h.WindowsOf(n, pid)
	}
	c, err := h.nested(n)
	if err != nil {
		return nil
	}
	defer c.Close()
	ws, _ := c.FindWindows(pid, ChromeClass, true)
	return ws
}

// Raise puts Chrome pid's windows on top of nested display n.
func (h *Host) Raise(n, pid int) {
	if h.RaiseWindows != nil {
		h.RaiseWindows(n, pid)
		return
	}
	c, err := h.nested(n)
	if err != nil {
		return
	}
	defer c.Close()
	ws, _ := c.FindWindows(pid, ChromeClass, true)
	for _, w := range ws {
		c.Raise(w)
	}
}

// Size is nested display n's current size (the user can resize it), or
// the default.
func (h *Host) Size(n, width, height int) (int, int) {
	c, err := h.nested(n)
	if err != nil {
		return width, height
	}
	defer c.Close()
	return c.Size()
}

// CloseWindows closes Chrome pid as the X button of its windows does, so
// that pages run their unload handlers: SIGTERM skips them, and sites that
// save their login there (Discord) come back logged out. It waits up to
// timeout for the windows to go, then a second for Chrome to write what
// the pages saved.
func (h *Host) CloseWindows(n, pid int, alive func() bool, timeout time.Duration) {
	c, err := h.nested(n)
	if err != nil {
		return
	}
	ws, _ := c.FindWindows(pid, ChromeClass, true)
	for _, w := range ws {
		c.CloseWindow(w)
	}
	c.Close()
	if len(ws) == 0 {
		return
	}
	for end := time.Now().Add(timeout); time.Now().Before(end) && alive() && len(h.Windows(n, pid)) > 0; {
		h.Sleep(200 * time.Millisecond)
	}
	h.Sleep(time.Second)
}

// SocketExists reports whether nested display n's filesystem socket exists.
func (h *Host) SocketExists(n int) bool { return h.Exists(fmt.Sprintf("%s/X%d", x11.SocketDir, n)) }

// StatExists is the real Exists.
func StatExists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

func (h *Host) answers(display, xauth string) error {
	if h.Answers != nil {
		return h.Answers(display, xauth)
	}
	c, err := h.Dial(display, xauth)
	if err != nil {
		return err
	}
	return c.Close()
}

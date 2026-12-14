package launcher

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/mithro/go-claude-profile/internal/chrome/display"
	"github.com/mithro/go-claude-profile/internal/chrome/mcp"
	"github.com/mithro/go-claude-profile/internal/chrome/prep"
	"github.com/mithro/go-claude-profile/internal/chrome/state"
	"github.com/mithro/go-claude-profile/internal/chrome/sys"
)

// Exit is a command's own exit status, passed on (claude-chrome x).
type Exit struct{ Code int }

func (e *Exit) Error() string { return fmt.Sprintf("exit status %d", e.Code) }

// running is c's state when its Chrome runs; nil otherwise.
func (l *Launcher) running(c Chrome) *state.State {
	st, err := state.Load(c.Dest)
	if err != nil || st == nil || !l.Proc.Alive(st, state.KeyChrome) {
		return nil
	}
	return st
}

// names are the Chromes status shows: name, or every configured one.
func (l *Launcher) names(name string) ([]Chrome, error) {
	if name != "" {
		c, err := l.chrome(name)
		return []Chrome{c}, err
	}
	var out []Chrome
	for _, n := range l.Cfg.ChromeNames() {
		c, _ := l.chrome(n)
		out = append(out, c)
	}
	return out, nil
}

// Status prints the nested display and each Chrome: process, scope,
// deviceId, theme, host limit and this session's grant.
func (l *Launcher) Status(name string) error {
	cs, err := l.names(name)
	if err != nil {
		return err
	}
	ds, _ := state.Load(l.Paths.DisplayDir())
	run := func(k string) string {
		if l.Proc.Alive(ds, k) {
			return "running"
		}
		return "stopped"
	}
	disp := "-"
	if ds != nil {
		disp = fmt.Sprint(ds.Display)
	}
	if ds != nil && ds.Mode == state.ModeVNC {
		l.say("display :%s VNC %s (socket %s), window manager %s", disp, run(state.KeyVNC), ds.RFBSocket,
			run(state.KeyWM))
	} else {
		l.say("display :%s %s, clipboard bridge %s", disp, run(state.KeyXephyr), run(state.KeyClipbridge))
	}
	// A Chrome that crashed or was killed loses its grants, but only under
	// the start lock: a start running now may be launching it again. status
	// does not wait for one; that start revokes them itself.
	if lock, err := l.Paths.TryLock(); err == nil && lock != nil {
		for _, c := range cs {
			if l.running(c) == nil {
				if err := l.Paths.Revoke(c.Dest); err != nil {
					l.warn("%v", err)
				}
			}
		}
		lock.Release()
	}
	var g *state.Grant
	if sid := l.sid(); sid != "" {
		g, _ = l.Paths.LoadGrant(sid)
	}
	for _, c := range cs {
		st := l.running(c)
		line := c.Name + " stopped"
		dev := "-"
		if st != nil {
			line = fmt.Sprintf("%s running pid %d", c.Name, st.Chrome)
			if u := l.Proc.Unit(st.Chrome); u != "" {
				line += " scope " + u
			}
			if st.Device != nil {
				dev = *st.Device
			}
			if _, changed := prep.HomeChanged(l.Proc.Args(st.Chrome), c.C.Home); changed {
				line += " (home changed: restart to open it)"
			}
		}
		line += " deviceId=" + dev
		if exists(c.Dest) {
			line += " theme: " + l.themeStatus(c)
		} else {
			line += " (not made yet)"
		}
		if len(c.C.Hosts) > 0 {
			line += " only " + strings.Join(c.C.Hosts, ",")
		}
		if c.C.CDP {
			line += " cdp"
			if st != nil {
				line += " " + l.cdpState(c)
			}
		}
		if g != nil && slices.ContainsFunc(g.All(), func(x state.Granted) bool { return x.Dest == c.Dest }) {
			line += " granted"
		}
		line += fmt.Sprintf(" profile=%q", c.C.ProfileName())
		l.say("%s", line)
	}
	return nil
}

// Check validates a running Chrome again and grants it to the session.
func (l *Launcher) Check(name string) error {
	account, err := l.SessionAccount()
	if err != nil {
		return err
	}
	c, add, err := l.own(name, account, CreateOptions{})
	if err != nil {
		return err
	}
	if add {
		return refuse("%s has no %s Chrome yet; run `claude-chrome start --purpose %s`", account, c.C.Purpose, c.C.Purpose)
	}
	if err := checkAccount(c, account); err != nil {
		return err
	}
	lock, err := l.Paths.TakeLock()
	if err != nil {
		return err
	}
	defer lock.Release()
	st := l.running(c)
	if st == nil {
		return refuse("%s is not running; run `claude-chrome start %s`", c.Name, c.Name)
	}
	m, err := state.LoadMeta(c.Dest)
	if err != nil {
		return err
	}
	if m.Device() == "" {
		return refuse("%s's deviceId is not known yet; run `claude-chrome start %s`", c.Name, c.Name)
	}
	dev, err := l.validate(c, m.Device(), min(l.Timeout, 20*time.Second))
	var me *mcp.Error
	switch {
	case errors.As(err, &me):
		return refuse("cannot check the browsers connected to Claude Code: %v", me)
	case err != nil:
		if sid := l.sid(); sid != "" {
			l.Paths.RevokeSession(sid, c.Dest)
		}
		return refuse("%s does not work: %v; run `claude-chrome start %s` to repair it", c.Name, err, c.Name)
	}
	return l.report(c, st, dev)
}

// Stop closes the Chrome name gracefully; the nested display stays.
func (l *Launcher) Stop(name string) error {
	c, err := l.chrome(name)
	if err != nil {
		return err
	}
	lock, err := l.Paths.TakeLock()
	if err != nil {
		return err
	}
	defer lock.Release()
	st := l.running(c)
	if st == nil {
		if pid, disp := l.Holder(c.Dest); pid > 0 {
			return l.stopRelaunched(c, pid, disp)
		}
		return refuse("%s is not running", c.Name)
	}
	if err := l.Paths.Revoke(c.Dest); err != nil {
		return err
	}
	if !l.closeChrome(c.Dest, st) {
		return survived(c.Name, st.Chrome)
	}
	l.removeStaleSocket(c)
	l.say("stopped %s; the nested display stays open", c.Name)
	return nil
}

// CloseChrome is what the logout guard runs: close the Chrome, unless it is
// gone or is by now another one.
func (l *Launcher) CloseChrome(name string, pid int) error {
	c, err := l.chrome(name)
	if err != nil {
		return err
	}
	return l.CloseChromeDir(c.Name, c.Dest, pid)
}

// CloseChromeDir is CloseChrome for the Chrome in dest, whether or not
// config.json still names it: what the logout guard runs.
func (l *Launcher) CloseChromeDir(name, dest string, pid int) error {
	c := Chrome{Name: name, Dest: dest}
	st := l.running(c)
	if st == nil || st.Chrome != pid {
		return nil
	}
	if err := l.Paths.Revoke(c.Dest); err != nil {
		l.warn("%v", err)
	}
	l.closeChrome(c.Dest, st)
	return nil
}

// StopDisplay closes every Chrome on the nested display, then the display.
func (l *Launcher) StopDisplay() error {
	dir := l.Paths.DisplayDir()
	lock, err := l.Paths.TakeLock()
	if err != nil {
		return err
	}
	defer lock.Release()
	ds, err := state.Load(dir)
	if err != nil {
		return err
	}
	if ds == nil || !l.Proc.Alive(ds, ds.ServerKey()) {
		return refuse("no nested display is running")
	}
	// Chromes the Python version (or anyone) started on the same display,
	// looked for first so that a refusal leaves everything running.
	if other := l.otherChromes(ds.Display); len(other) > 0 {
		return refuse("the nested display :%d also shows Chromes claude-chrome does not know (%s): closing the display "+
			"would kill them; close their windows (or stop them with the tool that started them), then run "+
			"claude-chrome stop-display again", ds.Display, strings.Join(other, ", "))
	}
	for _, n := range l.Cfg.ChromeNames() {
		c, _ := l.chrome(n)
		if st := l.running(c); st != nil && st.Display == ds.Display {
			l.Paths.Revoke(c.Dest)
			l.closeChrome(c.Dest, st)
		}
	}
	l.Disp.StopRecorded(dir, ds, display.ServerKeys)
	l.say("closed the nested display :%d", ds.Display)
	return nil
}

// otherChromes are running browsers on display n that no configured Chrome
// is: closing the display would kill them without a graceful close.
func (l *Launcher) otherChromes(n int) []string {
	if l.OnDisplay == nil {
		return nil
	}
	return l.OnDisplay(n)
}

// Adopt moves an existing dedicated user-data-dir in as the purpose Chrome
// name. It is moved, not copied: a login used by two copies breaks.
func (l *Launcher) Adopt(dir, name, device string) error {
	c, err := l.chrome(name)
	if err != nil {
		return err
	}
	if c.C.Purpose == "" {
		return refuse("%s is an account Chrome; adopt makes purpose Chromes", c.Name)
	}
	src, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	real, err := filepath.EvalSymlinks(src)
	if err != nil {
		return refuse("%s is not a Chrome user-data-dir", src)
	}
	own := l.Paths.UserChromeDir()
	if r, err := filepath.EvalSymlinks(own); err == nil {
		own = r
	}
	if within(real, own) || within(own, real) {
		return refuse("that is your own Chrome, which claude-chrome never moves")
	}
	if fi, err := os.Lstat(src); err != nil || fi.Mode()&os.ModeSymlink != 0 || !exists(filepath.Join(src, "Default", "Preferences")) {
		return refuse("%s is not a Chrome user-data-dir", src)
	}
	if why := l.InUse(src); why != "" {
		return refuse("%s is in use (%s); close its Chrome the way its own launcher does, then try again", src, why)
	}
	lock, err := l.Paths.TakeLock()
	if err != nil {
		return err
	}
	defer lock.Release()
	if exists(c.Dest) {
		return refuse("%s exists already", c.Dest)
	}
	if err := os.Rename(src, c.Dest); err != nil {
		return refuse("cannot move %s to %s (%v); it must be on the same filesystem", src, c.Dest, err)
	}
	meta := state.Meta{"profile": nil, "purpose": c.C.Purpose}
	if device != "" {
		meta["device"] = device
	}
	if err := state.SetMeta(c.Dest, meta); err != nil {
		return err
	}
	l.say("%s -> %s; now run `claude-chrome start %s`", src, c.Dest, c.Name)
	return nil
}

func within(path, dir string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, "../")
}

// Setup shows a running Chrome's setup pages again. forget: its extension
// was reinstalled, so its ID changed and has to be learned again.
func (l *Launcher) Setup(name string, forget bool) error {
	c, err := l.chrome(name)
	if err != nil {
		return err
	}
	lock, err := l.Paths.TakeLock()
	if err != nil {
		return err
	}
	defer lock.Release()
	st := l.running(c)
	if st == nil {
		return refuse("%s is not running; run `claude-chrome start %s`", c.Name, c.Name)
	}
	if forget {
		cl, err := l.MCP()
		if err != nil {
			return refuse("cannot check the browsers connected to Claude Code: %v", err)
		}
		ds, err := mcp.ListDevices(cl)
		cl.Close()
		if err != nil {
			return refuse("cannot check the browsers connected to Claude Code: %v", err)
		}
		m, _ := state.LoadMeta(c.Dest)
		if m.Device() != "" && slices.ContainsFunc(ds, func(d mcp.Device) bool { return d.ID == m.Device() }) {
			return refuse("%s's extension is connected, so sessions may be using it; not forgetting its ID", c.Name)
		}
		if err := state.SetMeta(c.Dest, state.Meta{"device": nil}); err != nil {
			return err
		}
		l.Paths.Revoke(c.Dest)
	}
	return l.setUpWithUser(c, st, []string{LoginPage, OptionsPage}, true)
}

// X runs a command on the nested display with the Chrome in front, so that
// input cannot reach the user's desktop or another nested Chrome.
func (l *Launcher) X(name string, argv []string) error {
	c, st, err := l.driven(name)
	if err != nil {
		return err
	}
	if len(argv) == 0 {
		return refuse("no command given: claude-chrome x %s -- COMMAND...", c.Name)
	}
	l.Disp.Raise(st.Display, st.Chrome)
	// The terminal is passed on, so the command can ask questions.
	r, err := l.Exec.Run(sys.Cmd{Argv: argv, Env: l.Disp.EnvList(map[string]string{"WAYLAND_DISPLAY": "",
		"DISPLAY": fmt.Sprintf(":%d", st.Display), "XAUTHORITY": l.Disp.NestedXAuthority()}), Stdin: l.In, Stdout: l.Out, Stderr: l.Err})
	if err != nil {
		return refuse("%v", err)
	}
	if r.Code != 0 {
		return &Exit{r.Code}
	}
	return nil
}

// stopRelaunched closes the browser pid that holds Chrome c's directory
// after the Chrome relaunched itself: its windows' close buttons when it
// is on this user's nested display, then SIGTERM. Holder has checked that
// it is this user's and runs with --user-data-dir c.Dest; it is checked
// again before the signal, so that a pid reused meanwhile is not hit.
func (l *Launcher) stopRelaunched(c Chrome, pid int, disp string) error {
	if err := l.Paths.Revoke(c.Dest); err != nil {
		return err
	}
	alive := func() bool { p, _ := l.Holder(c.Dest); return p == pid }
	if n, ok := l.Disp.ServerDisplay(); ok && disp == fmt.Sprintf(":%d", n) && l.Disp.Ours(n) == "" {
		l.Disp.CloseWindows(n, pid, alive, l.CloseTimeout)
	}
	if alive() {
		if err := l.Kill(pid, syscall.SIGTERM); err != nil && alive() {
			return refuse("%s: the browser it relaunched as (pid %d) could not be stopped: %v", c.Name, pid, err)
		}
		for end := time.Now().Add(l.CloseTimeout); alive() && time.Now().Before(end); {
			time.Sleep(50 * time.Millisecond)
		}
	}
	if alive() {
		return refuse("%s: the browser it relaunched as (pid %d) did not exit; end it (kill -KILL %d)", c.Name, pid, pid)
	}
	l.say("stopped %s (the browser it relaunched as, pid %d, outside claude-chrome's scope)", c.Name, pid)
	return nil
}

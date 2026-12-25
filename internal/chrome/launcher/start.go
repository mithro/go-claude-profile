package launcher

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/mithro/go-claude-profile/internal/chrome/mcp"
	"github.com/mithro/go-claude-profile/internal/chrome/prep"
	"github.com/mithro/go-claude-profile/internal/chrome/state"
	"github.com/mithro/go-claude-profile/internal/chrome/sys"
	"github.com/mithro/go-claude-profile/internal/chrome/theme"
)

var mcpList = mcp.ListDevices

// Start makes the Chrome name (default: the session's first) run and work,
// then grants it to the calling session and prints its deviceId.
func (l *Launcher) Start(name string, o CreateOptions) error {
	l.prepared = map[string]bool{}
	account, err := l.SessionAccount()
	if err != nil {
		return err
	}
	// resolve is the Chrome to start, checked, and no longer this session's
	// to drive until it is validated again.
	resolve := func() (c Chrome, add bool, err error) {
		if c, add, err = l.own(name, account, o); err != nil {
			return c, false, err
		}
		if err := checkAccount(c, account); err != nil {
			return c, false, err
		}
		if c.C.Purpose != "" && (o.Fresh || o.Profile != "") {
			return c, false, refuse("%s is a purpose Chrome, which is always made empty; --fresh and --profile are for account Chromes", c.Name)
		}
		if sid := l.sid(); sid != "" {
			if err := l.Paths.RevokeSession(sid, c.Dest); err != nil {
				return c, false, err
			}
		}
		return c, add, nil
	}
	c, add, err := resolve()
	if err != nil {
		return err
	}
	if err := l.needProxy(); err != nil {
		return err
	}
	lock, err := l.Paths.TakeLock()
	if err != nil {
		return err
	}
	defer lock.Release()
	if add {
		// Another session may have added it, or taken its name, since the
		// config was read: decide again, with every check, on the file as
		// it is under the lock.
		if err := l.reloadConfig(); err != nil {
			return err
		}
		if c, add, err = resolve(); err != nil {
			return err
		}
		if add {
			if c, err = l.addOwn(c); err != nil {
				return err
			}
		}
	}
	err = l.start(c, account, o)
	var me *mcp.Error
	if errors.As(err, &me) {
		return refuse("cannot check the browsers connected to Claude Code: %v", me)
	}
	return err
}

// others are the deviceIds of the other configured Chromes, never this
// one's.
func (l *Launcher) others(c Chrome) []string {
	var out []string
	for _, n := range l.Cfg.ChromeNames() {
		if n == c.Name {
			continue
		}
		o, _ := l.chrome(n)
		if m, err := state.LoadMeta(o.Dest); err == nil && m.Device() != "" {
			out = append(out, m.Device())
		}
	}
	return out
}

// sourceMatches is whether c's profile is the copy asked for with
// --profile or --fresh.
func sourceMatches(dest string, o CreateOptions) bool {
	if !o.Fresh && o.Profile == "" {
		return true
	}
	m, err := state.LoadMeta(dest)
	if err != nil {
		return false
	}
	p, known := m.Source()
	if !known {
		return false
	}
	if o.Fresh {
		return p == ""
	}
	return p == o.Profile
}

// wrongSetup says why the running Chrome cannot be reused, or "".
func (l *Launcher) wrongSetup(c Chrome, st *state.State) string {
	if why := l.onNestedDisplay(st); why != "" {
		return why
	}
	if why := prep.WrongSetup(l.Proc.Args(st.Chrome), c.Dest, c.C.Hosts, c.C.CDP); why != "" {
		return why
	}
	if c.C.CDP && l.cdpState(c) != CDPUp {
		return "its CDP broker is gone"
	}
	return ""
}

func (l *Launcher) start(c Chrome, account string, o CreateOptions) error {
	st, err := state.Load(c.Dest)
	if err != nil {
		return err
	}
	if st != nil && !l.Proc.Alive(st, state.KeyChrome) {
		// It crashed or was killed (stop revokes; this did not): no session
		// keeps a grant of it.
		if err := l.Paths.Revoke(c.Dest); err != nil {
			return err
		}
	}
	if st != nil && l.Proc.Alive(st, state.KeyChrome) {
		why := "it is a copy of another profile than the one asked for"
		if sourceMatches(c.Dest, o) {
			why = l.wrongSetup(c, st)
		}
		if why != "" {
			return refuse("%s runs with the wrong setup: %s. Its logins exist only there, and other sessions may "+
				"be using it; ask the user before you `claude-chrome stop %s` and start it again", c.Name, why, c.Name)
		}
		ns, dev, err := l.check(c, st, o, min(l.Timeout, 20*time.Second))
		if err == nil {
			return l.report(c, ns, dev)
		}
		if !isNotConnected(err) {
			return err
		}
		l.say("%s: not responding: %v", c.Name, err)
		st = l.reload(c, ns)
		was := st.Chrome
		if st, err = l.repair(c, st, o); err != nil {
			return err
		}
		// A restarted Chrome takes longer to connect.
		t := min(l.Timeout, 30*time.Second)
		if st.Chrome != was {
			t = l.Timeout
		}
		ns, dev, err = l.check(c, st, o, t)
		if err == nil {
			return l.report(c, ns, dev)
		}
		if !isNotConnected(err) {
			return err
		}
		return l.setUpWithUser(c, l.reload(c, ns), []string{OptionsPage}, false)
	}
	if exists(c.Dest) && !sourceMatches(c.Dest, o) {
		return refuse("%s exists already, and is not the copy asked for (--fresh or --profile apply only when it is "+
			"made). Ask the user before deleting %s", c.Name, c.Dest)
	}
	isNew := !exists(c.Dest)
	if st, err = l.launch(c, o); err != nil {
		return err
	}
	// A new profile cannot connect before the user logged its extension in.
	t := l.Timeout
	if isNew {
		t = min(l.Timeout, 5*time.Second)
	}
	ns, dev, err := l.check(c, st, o, t)
	if err == nil {
		return l.report(c, ns, dev)
	}
	if !isNotConnected(err) {
		return err
	}
	l.say("%s: %v", c.Name, err)
	pages := []string{OptionsPage}
	if isNew {
		pages = []string{LoginPage, OptionsPage}
	}
	return l.setUpWithUser(c, l.reload(c, ns), pages, false)
}

func orNone(s string) string {
	if s == "" {
		return "(none)"
	}
	return s
}

func isNotConnected(err error) bool {
	var nc *mcp.NotConnected
	return errors.As(err, &nc)
}

// reload is c's state as saved, else st.
func (l *Launcher) reload(c Chrome, st *state.State) *state.State {
	if s, err := state.Load(c.Dest); err == nil && s != nil {
		return s
	}
	return st
}

// check returns c's state and deviceId once it is proven to work; a Chrome
// whose ID is not known yet is restarted once to learn it.
func (l *Launcher) check(c Chrome, st *state.State, o CreateOptions, timeout time.Duration) (*state.State, string, error) {
	m, err := state.LoadMeta(c.Dest)
	if err != nil {
		return st, "", err
	}
	if m.Device() != "" {
		dev, err := l.validate(c, m.Device(), timeout)
		return st, dev, err
	}
	known := l.others(c)
	for _, s := range st.DevicesBefore {
		known = append(known, s.ID)
	}
	cl, err := l.MCP()
	if err != nil {
		return st, "", err
	}
	var lerr error
	r := mcp.Restart{
		Close: func() { l.closeChrome(c.Dest, st) },
		Launch: func() error {
			ns, err := l.launch(c, CreateOptions{})
			if err == nil {
				st = ns
			}
			lerr = err
			return err
		},
	}
	dev, err := mcp.Identify(cl, known, r, timeout, l.IdentifyWait, l.IdentifyPoll, l.Clock,
		func(s string) { l.say("%s: %s", c.Name, s) })
	cl.Close()
	if lerr != nil {
		return st, "", lerr
	}
	if err != nil {
		return st, "", err
	}
	if err := state.SetMeta(c.Dest, state.Meta{"device": dev}); err != nil {
		return st, "", err
	}
	dev, err = l.validate(c, dev, max(timeout, l.IdentifiedTimeout))
	if isNotConnected(err) {
		state.SetMeta(c.Dest, state.Meta{"device": nil})
	}
	return st, dev, err
}

// validate returns device once it is proven to drive c.
func (l *Launcher) validate(c Chrome, device string, timeout time.Duration) (string, error) {
	cl, err := l.MCP()
	if err != nil {
		return "", err
	}
	defer cl.Close()
	return mcp.Find(cl, device, c.Dest, timeout, l.FindPoll, l.TabTimeout, l.Clock)
}

// report records c as working, grants it to the session and prints it.
func (l *Launcher) report(c Chrome, st *state.State, dev string) error {
	l.ensureLogoutGuard(c, st)
	st.Device, st.SetupPages = &dev, false
	if err := state.Save(c.Dest, st); err != nil {
		return err
	}
	if err := state.SetMeta(c.Dest, state.Meta{"device": dev}); err != nil {
		return err
	}
	if sid := l.sid(); sid != "" {
		if err := l.Paths.GrantChrome(sid, c.Name, c.Dest, dev); err != nil {
			return err
		}
	}
	if old, changed := prep.HomeChanged(l.Proc.Args(st.Chrome), c.C.Home); changed {
		l.warn("%s was started with home %s, and the configuration now says %s; it opens the new one when it is next "+
			"started (claude-chrome stop %s, then start)", c.Name, orNone(old), orNone(c.C.Home), c.Name)
	}
	th := l.themeStatus(c)
	l.say("%s: DISPLAY=:%d theme: %s", c.Name, st.Display, th)
	if th == theme.Missing && !l.SeedColour && !l.prepared[c.Dest] {
		// start installs the theme only while the Chrome is stopped: this
		// one was running already, started before that (by an older
		// claude-chrome), without its theme's files, or with another theme
		// picked in it since. A Chrome this run started itself is not told
		// to restart: installTheme has said why it has no theme, and
		// another start would end the same way. Nor is one that has
		// Chrome's seed colour (theme.Seeded, not theme.Missing): it was
		// started with --seed-colour, to be without the theme.
		if _, _, err := l.writeTheme(c); err != nil {
			l.warn("%s does not have its colour theme, and it cannot be installed: %v", c.Name, err)
		} else {
			l.warn("%s does not have its colour theme; `claude-chrome start` installs it when it starts the Chrome, so "+
				"`claude-chrome stop %s` and start it again (ask the user first: other sessions may be using it)",
				c.Name, c.Name)
		}
	}
	l.say("deviceId=%s", dev)
	return nil
}

// themeStatus is whether c's profile uses its theme extension, and the
// extension's files are there for Chrome to load: without them Chrome
// starts in its default colours, with the profile still naming the theme.
// A profile that has Chrome's seed colour instead is theme.Seeded.
func (l *Launcher) themeStatus(c Chrome) string {
	dir, _, _ := l.themeDir(c)
	// No extension has the ID "": without the theme's files the answer is
	// Missing or Seeded.
	id := ""
	if exists(filepath.Join(dir, "manifest.json")) {
		id, _ = theme.ExtensionID(dir)
	}
	s, err := theme.Status(c.Dest, id)
	if err != nil {
		return theme.Missing
	}
	return s
}

// setUpWithUser shows what has to be done in the nested display: NEEDS USER.
func (l *Launcher) setUpWithUser(c Chrome, st *state.State, pages []string, again bool) error {
	if again || !st.SetupPages {
		for _, p := range pages {
			l.Ask(c.Dest, 10*time.Second, p)
		}
		st.SetupPages, st.Device = true, nil
		if err := state.Save(c.Dest, st); err != nil {
			return err
		}
		l.Clock.Sleep(time.Second)
	}
	l.Disp.Raise(st.Display, st.Chrome)
	msg := fmt.Sprintf("NEEDS USER: %s on DISPLAY=:%d, in front on the nested display.\n"+
		"Its Claude extension is not connected; its settings page is open. Take a screenshot and click through "+
		"it yourself; ask the user only for passwords, 2FA, CAPTCHAs and a yes for account access. Then run "+
		"`claude-chrome start %s` again.", c.Name, st.Display, c.Name)
	if a := l.Disp.Access(l.Disp.Server()); a != "" {
		msg += "\n" + a
	}
	return &NeedsUser{msg}
}

// repair fixes what can be fixed without the user in a Chrome that stopped
// responding. It restarts only a Chrome proven hung, so one nobody can be
// using.
func (l *Launcher) repair(c Chrome, st *state.State, o CreateOptions) (*state.State, error) {
	if l.Proc.Stopped(st.Chrome) {
		l.say("%s: its process was suspended; resuming it", c.Name)
		l.Exec.Signal(st.Chrome, syscall.SIGCONT)
	}
	if !l.Ask(c.Dest, l.HungAfter, "--no-startup-window") {
		l.say("%s: hung (no answer for %s); restarting it on the same profile", c.Name, l.HungAfter)
		// Sessions that selected it select it again once it is back.
		if err := l.Paths.Deselect(c.Dest); err != nil {
			return st, err
		}
		l.stopChrome(c.Dest, st)
		if l.Proc.Alive(st, state.KeyChrome) {
			l.Exec.Signal(st.Chrome, syscall.SIGKILL)
			for range 50 {
				if !l.Proc.Alive(st, state.KeyChrome) {
					break
				}
				l.Clock.Sleep(100 * time.Millisecond)
			}
		}
		return l.launch(c, o)
	}
	if len(l.Disp.Windows(st.Display, st.Chrome)) == 0 {
		l.say("%s: it had no window; opening one", c.Name)
		l.Ask(c.Dest, 10*time.Second, "--new-window")
	}
	if err := prep.InstallNativeHost(c.Dest, l.Paths.UserChromeDir()); err != nil {
		return st, err
	}
	if r := extDisabled(c.Dest); r != "" {
		l.say("%s: the Claude extension is turned off in it (reasons %s)", c.Name, r)
	}
	return st, nil
}

// extDisabled is the Claude extension's disable_reasons, "" if none.
func extDisabled(dest string) string {
	data, err := os.ReadFile(filepath.Join(dest, "Default", "Preferences"))
	if err != nil {
		return ""
	}
	var p struct {
		Extensions struct {
			Settings map[string]struct {
				DisableReasons json.RawMessage `json:"disable_reasons"`
			} `json:"settings"`
		} `json:"extensions"`
	}
	if json.Unmarshal(data, &p) != nil {
		return ""
	}
	r := strings.TrimSpace(string(p.Extensions.Settings[prep.ClaudeExt].DisableReasons))
	if r == "" || r == "null" || r == "[]" || r == "0" {
		return ""
	}
	return r
}

var singletonRE = regexp.MustCompile(`^com\.google\.Chrome\.[A-Za-z0-9]{6}$`)

// singletonDir is the com.google.Chrome.XXXXXX dir holding the Chrome's
// SingletonSocket, which Chrome leaves behind when stopped with SIGTERM.
func (l *Launcher) singletonDir(dest string) string {
	target, err := os.Readlink(filepath.Join(dest, "SingletonSocket"))
	if err != nil {
		return ""
	}
	d := filepath.Dir(target)
	tmp := l.Env["TMPDIR"]
	if tmp == "" {
		tmp = "/tmp"
	}
	if rt, err := filepath.EvalSymlinks(tmp); err == nil {
		tmp = rt
	}
	if !singletonRE.MatchString(filepath.Base(d)) || filepath.Dir(d) != tmp {
		return ""
	}
	return d
}

// stopChrome stops the Chrome recorded in dest's state and removes the
// state file, whatever happens.
func (l *Launcher) stopChrome(dest string, st *state.State) bool {
	sdir := l.singletonDir(dest) // read before Chrome exits
	stopped := l.Disp.StopRecorded(dest, st, []string{state.KeyChrome})
	if sdir != "" && !l.Proc.Alive(st, state.KeyChrome) {
		os.RemoveAll(sdir)
	}
	return stopped
}

// closeChrome closes the Chrome gracefully (as its X button does), then
// stops what is left.
func (l *Launcher) closeChrome(dest string, st *state.State) bool {
	if l.Proc.Alive(st, state.KeyChrome) && !l.Proc.Stopped(st.Chrome) {
		l.Disp.CloseWindows(st.Display, st.Chrome, func() bool { return l.Proc.Alive(st, state.KeyChrome) },
			l.CloseTimeout)
	}
	return l.stopChrome(dest, st)
}

// survived is the refusal for a Chrome that did not exit when stopped.
func survived(name string, pid int) error {
	return refuse("%s (pid %d) did not exit when stopped, so its record is kept; end it (kill -KILL %d) and try again",
		name, pid, pid)
}

// systemdQuote is s as one argument of a transient unit's Exec line, as
// systemd-run -p reads it: $ is doubled, as variables are expanded when it
// runs (% specifiers are not expanded there; checked with systemd 259), and
// s is double-quoted, with \ and " escaped, when it has anything else
// systemd would split or read.
func systemdQuote(s string) string {
	s = strings.ReplaceAll(s, "$", "$$")
	if s != "" && !strings.ContainsAny(s, " \t\n\"'\\;") {
		return s
	}
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

// GuardUnit is the logout guard unit of the Chrome in dest running as pid.
// The directory's hash keeps it apart from any other unit of that pid.
func GuardUnit(prefix, dest string, pid int) string {
	sum := sha256.Sum256([]byte(dest))
	return fmt.Sprintf("%s%d-%x", prefix, pid, sum[:4])
}

func (l *Launcher) unitActive(unit string) bool {
	r, err := l.Exec.Run(sys.Cmd{Argv: []string{"systemctl", "--user", "-q", "is-active", unit}, Env: l.Disp.EnvList(nil)})
	return err == nil && r.Code == 0
}

// ensureLogoutGuard installs a user unit that does nothing until logout or
// shutdown, when it closes this Chrome properly before it and the desktop
// are killed. It is ordered after the unit Chrome is in.
func (l *Launcher) ensureLogoutGuard(c Chrome, st *state.State) {
	pid := st.Chrome
	unit := GuardUnit(l.GuardPrefix, c.Dest, pid)
	if l.unitActive(unit) {
		return // restarting it would close Chrome
	}
	// The Python version's, if it closes this Chrome: its name has only the
	// pid, so it is checked to be for this Chrome, not another of that pid:
	// its ExecStop names the directory's base name (chrome-nested-<name>).
	py := fmt.Sprintf("nested-chrome-close-%d", pid)
	if l.unitActive(py) {
		r, err := l.Exec.Run(sys.Cmd{Argv: []string{"systemctl", "--user", "show", "-p", "ExecStop", "--value", py},
			Env: l.Disp.EnvList(nil)})
		if err == nil && r.Code == 0 && strings.Contains(r.Stdout, fmt.Sprintf(" close-chrome %s %d ", filepath.Base(c.Dest), pid)) {
			return
		}
	}
	own := l.Proc.Unit(pid)
	after := []string{}
	if own != "" {
		after = append(after, own)
	}
	if ds, err := state.Load(l.Paths.DisplayDir()); err == nil && ds != nil {
		if u := l.Proc.Unit(ds.PID(ds.ServerKey())); u != "" {
			after = append(after, u)
		}
	}
	after = append(after, "graphical-session.target")
	argv := []string{"systemd-run", "--user", "--quiet", "--collect", "--unit=" + unit,
		"-p", "Type=oneshot", "-p", "RemainAfterExit=yes", "-p", "TimeoutStopSec=60",
		"-p", "After=" + strings.Join(after, " "), "-p", "BindsTo=" + own, "-p", "PartOf=graphical-session.target",
		"-p", fmt.Sprintf("ExecStop=%s close-chrome --dir %s %s %d", systemdQuote(l.Self), systemdQuote(c.Dest),
			systemdQuote(c.Name), pid)}
	for _, k := range []string{"HOME", "XDG_RUNTIME_DIR", "XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_CACHE_HOME", state.RuntimeEnv} {
		if v := l.Env[k]; v != "" {
			argv = append(argv, "-E", k+"="+v)
		}
	}
	argv = append(argv, "/bin/true")
	if own != "" {
		if r, err := l.Exec.Run(sys.Cmd{Argv: argv, Env: l.Disp.EnvList(nil)}); err == nil && r.Code == 0 {
			return
		}
	}
	l.warn("could not install the logout guard; run `claude-chrome stop %s` before you log out, or logins that "+
		"sites save when closed are lost", c.Name)
}

// Package launcher runs the Chromes that Claude Code drives: it starts,
// validates, grants, reports, stops and adopts them. It is a port of the
// dot-claude nested-chrome plugin's nested_chrome.py, with Chromes named in
// claude-profile's config.json.
//
// Other sessions may be using any Chrome that runs: a running Chrome is
// never closed except by stop, close-chrome, stop-display or the restart of
// one proven hung, and its settings change only while it is stopped.
package launcher

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/mithro/go-claude-profile/internal/chrome/cdp"
	"github.com/mithro/go-claude-profile/internal/chrome/display"
	"github.com/mithro/go-claude-profile/internal/chrome/mcp"
	"github.com/mithro/go-claude-profile/internal/chrome/prep"
	"github.com/mithro/go-claude-profile/internal/chrome/state"
	"github.com/mithro/go-claude-profile/internal/chrome/sys"
	"github.com/mithro/go-claude-profile/internal/config"
	"github.com/mithro/go-claude-profile/internal/launch"
)

// ChromesEnv names the Chromes the session may use, default first; set by
// claude-profile run.
const ChromesEnv = "CLAUDE_CHROMES"

// SessionEnv is the Claude Code session's id.
const SessionEnv = "CLAUDE_CODE_SESSION_ID"

// OptionsPage is the Claude extension's settings page, where it logs in.
const OptionsPage = "chrome-extension://" + prep.ClaudeExt + "/options.html"

// LoginPage is where a new Chrome logs in to Claude.
const LoginPage = "https://claude.ai/login"

// Refused is an error whose message names the fix: exit status 1.
type Refused struct{ Msg string }

func (e *Refused) Error() string { return e.Msg }

func refuse(format string, args ...any) error { return &Refused{fmt.Sprintf(format, args...)} }

// NeedsUser is a Chrome left running for the user (or the agent) to finish
// setting up: exit status 2.
type NeedsUser struct{ Msg string }

func (e *NeedsUser) Error() string { return e.Msg }

// ExitCode maps an error from the launcher to claude-chrome's exit status:
// 0 ready, 1 refused, 2 NEEDS USER.
func ExitCode(err error) int {
	var nu *NeedsUser
	var ex *Exit
	switch {
	case err == nil:
		return 0
	case errors.As(err, &nu):
		return 2
	case errors.As(err, &ex):
		return ex.Code
	}
	return 1
}

// Launcher holds everything the commands touch.
type Launcher struct {
	Cfg   *config.File
	Paths state.Paths
	Proc  state.Proc
	Disp  *display.Host
	Exec  sys.Exec
	// Env is the caller's environment.
	Env      map[string]string
	In       io.Reader // x's command's stdin
	Out, Err io.Writer
	// Self is claude-chrome's own path, run by scopes and the logout guard.
	Self string
	// Claude is the claude program: a name looked for as FindClaude does,
	// or a path.
	Claude string
	// IsExec says whether a path is a program (FindClaude asks it).
	IsExec func(path string) bool
	// Chrome is the Chrome program.
	Chrome string
	// MCP starts a client of Claude Code's browser MCP server.
	MCP func() (mcp.Client, error)
	// SQL runs SQLite scripts for the identity scrub.
	SQL prep.SQL
	// Ask hands a command line to the running Chrome over its own socket;
	// false if it does not answer within timeout.
	Ask   func(dest string, timeout time.Duration, args ...string) bool
	Clock mcp.Clock
	// OnDisplay lists running browsers on nested display n that are not
	// configured Chromes (by user-data-dir).
	OnDisplay func(n int) []string
	// InUse says why a browser holds user-data-dir udd (one runs on it, or
	// its SingletonLock is live), "" when none does: a stale lock left by a
	// crash is not in use.
	InUse func(udd string) string
	// Holder is the browser running on user-data-dir udd that a Chrome
	// relaunched itself as (this user's, its --user-data-dir udd), with its
	// DISPLAY; 0 when none.
	Holder func(udd string) (pid int, display string)
	// Kill signals one process (nil: syscall.Kill).
	Kill func(pid int, sig syscall.Signal) error
	// CDPDial connects to a CDP Chrome's broker socket (nil: cdp.Dial, for
	// this uid).
	CDPDial func(sock string, deadline time.Time) (*cdp.Client, error)

	// Timeout is how long to wait for the extension to connect.
	Timeout time.Duration
	// HungAfter is how long a Chrome may not answer on its own socket
	// before it counts as hung.
	HungAfter time.Duration
	// IdentifyWait and IdentifyPoll pace learning a new Chrome's deviceId.
	IdentifyWait, IdentifyPoll time.Duration
	// IdentifiedTimeout is the least time a newly identified Chrome gets
	// to prove its ID.
	IdentifiedTimeout time.Duration
	// FindPoll and TabTimeout pace validation.
	FindPoll, TabTimeout time.Duration
	// CloseTimeout is how long a graceful close may take.
	CloseTimeout time.Duration
	// GuardPrefix names the logout guard units (with the Chrome's pid).
	GuardPrefix string
	// Width and Height are a new nested display's size.
	Width, Height int
	// SeedColour writes Chrome's seed-colour theme and takes the theme
	// extension out of the profile, for profiles that cannot take it.
	SeedColour bool
	// UID is the user whose theme directories may be registered in a
	// profile; Defaults makes it the calling user.
	UID int

	// prepared holds the user-data-dirs this Start prepared for a launch
	// (prepare), and so did to each all that a stop and start would.
	prepared map[string]bool
}

// Defaults fills unset timings and sizes with the Python's.
func (l *Launcher) Defaults() {
	if l.Holder == nil {
		l.Holder = func(string) (int, string) { return 0, "" }
	}
	if l.Kill == nil {
		l.Kill = syscall.Kill
	}
	if l.UID == 0 {
		l.UID = os.Getuid()
	}
	if l.CDPDial == nil {
		uid := os.Getuid()
		l.CDPDial = func(sock string, deadline time.Time) (*cdp.Client, error) { return cdp.Dial(sock, uid, deadline) }
	}
	if l.InUse == nil {
		// Without a judge, any lock counts.
		l.InUse = func(udd string) string {
			if _, err := os.Lstat(filepath.Join(udd, "SingletonLock")); err == nil {
				return "it has a SingletonLock"
			}
			return ""
		}
	}
	set := func(d *time.Duration, v time.Duration) {
		if *d == 0 {
			*d = v
		}
	}
	set(&l.Timeout, 90*time.Second)
	set(&l.HungAfter, 30*time.Second)
	set(&l.IdentifyWait, 60*time.Second)
	set(&l.IdentifyPoll, time.Second)
	set(&l.IdentifiedTimeout, 20*time.Second)
	set(&l.FindPoll, 2*time.Second)
	set(&l.TabTimeout, 20*time.Second)
	set(&l.CloseTimeout, 10*time.Second)
	if l.GuardPrefix == "" {
		l.GuardPrefix = "claude-chrome-close-"
	}
	if l.Width == 0 {
		l.Width, l.Height = 1500, 950
	}
	if l.Chrome == "" {
		l.Chrome = "google-chrome"
	}
	if l.Claude == "" {
		l.Claude = "claude"
	}
	if l.IsExec == nil {
		l.IsExec = launch.IsExecutable
	}
	if l.Clock.Now == nil {
		l.Clock = mcp.RealClock
	}
}

func (l *Launcher) say(format string, args ...any) { fmt.Fprintf(l.Out, format+"\n", args...) }

func (l *Launcher) warn(format string, args ...any) {
	fmt.Fprintf(l.Err, "warning: "+format+"\n", args...)
}

// Chrome is one configured Chrome.
type Chrome struct {
	Name string
	C    config.Chrome
	Dest string // its user-data-dir
}

func (c Chrome) purpose() prep.Purpose {
	if c.C.Purpose == "" {
		return prep.Purpose{}
	}
	return prep.Purpose{Name: c.C.Purpose}
}

// chrome is the configured Chrome name.
func (l *Launcher) chrome(name string) (Chrome, error) {
	c, ok := l.Cfg.Chromes[name]
	if !ok {
		known := strings.Join(l.Cfg.ChromeNames(), ", ")
		if known == "" {
			known = "none"
		}
		return Chrome{}, refuse("there is no Chrome named %q in %s (chromes: %s); add it there first",
			name, config.Path(l.Env, l.Paths.Home), known)
	}
	return Chrome{Name: name, C: c, Dest: c.UserDataDir(l.Paths.Home, name)}, nil
}

// allowed is CLAUDE_CHROMES, default first; nil when unset.
func (l *Launcher) allowed() []string {
	v, ok := l.Env[ChromesEnv]
	if !ok {
		return nil
	}
	var out []string
	for _, n := range strings.Split(v, ",") {
		if n = strings.TrimSpace(n); n != "" {
			out = append(out, n)
		}
	}
	return out
}

// SessionAccount is the Claude account of the calling session, from
// `claude auth status` run with the caller's environment (so it follows
// CLAUDE_CONFIG_DIR).
func (l *Launcher) SessionAccount() (string, error) {
	claude := l.ClaudeProgram()
	r, err := l.Exec.Run(sys.Cmd{Argv: []string{claude, "auth", "status"}, Env: l.Disp.EnvList(nil),
		Timeout: 30 * time.Second})
	if err != nil {
		return "", refuse("cannot run %s auth status: %v", claude, err)
	}
	email := parseAuthStatus(r.Stdout)
	if r.Code != 0 || email == "" {
		return "", refuse("this session is not logged in to Claude (claude auth status: %s); log in, then run it again",
			strings.TrimSpace(r.Stdout+r.Stderr))
	}
	return email, nil
}

// pick is the Chrome start, check and status work on: name if given,
// else the session's default.
func (l *Launcher) pick(name, account string) (Chrome, error) {
	allowed := l.allowed()
	if name == "" {
		if len(allowed) > 0 {
			name = allowed[0]
		} else {
			var mine []string
			for _, n := range l.Cfg.ChromeNames() {
				if c := l.Cfg.Chromes[n]; strings.EqualFold(c.Account, account) && c.Purpose == "" && !c.CDP {
					mine = append(mine, n)
				}
			}
			if len(mine) == 0 {
				return Chrome{}, refuse("no Chrome of %s is configured (a CDP Chrome is never the default); add one under chromes in %s, or name one", account,
					config.Path(l.Env, l.Paths.Home))
			}
			name = mine[0]
		}
	}
	c, err := l.chrome(name)
	if err != nil {
		return Chrome{}, err
	}
	if allowed != nil && !slices.Contains(allowed, name) {
		return Chrome{}, refuse("%s is not one of this session's Chromes (%s=%s); start one of those, or start "+
			"Claude through a claude-profile profile that lists %s", name, ChromesEnv, strings.Join(allowed, ","), name)
	}
	return c, nil
}

// allows is whether CLAUDE_CHROMES lets the session use the Chrome name of
// purpose: it lists the name, or, for a purpose Chrome, any account's
// Chrome for that purpose (a list names a purpose by any of its Chromes).
// Unset, everything is allowed.
func (l *Launcher) allows(name, purpose string) bool {
	allowed := l.allowed()
	if allowed == nil || slices.Contains(allowed, name) {
		return true
	}
	return purpose != "" && slices.ContainsFunc(allowed, func(n string) bool {
		c, ok := l.Cfg.Chromes[n]
		return ok && c.Purpose == purpose
	})
}

// own is the Chrome start and check work on, as pick, except that a purpose
// Chrome is always the session account's own one: a name that is another
// account's purpose Chrome, or a purpose, or o.Purpose, stands for the
// Chrome that account has for the purpose, whatever the other account's
// is doing. add is true when config.json does not have that Chrome yet:
// Start adds it (addOwn), with the hosts and home of another account's
// Chrome for the purpose unless o gives them.
func (l *Launcher) own(name, account string, o CreateOptions) (c Chrome, add bool, err error) {
	purpose, like := o.Purpose, ""
	switch {
	case purpose != "":
		if name != "" {
			return Chrome{}, false, refuse("--purpose %s names the Chrome already; leave %s out", purpose, name)
		}
		if err := config.ValidChromeName(purpose); err != nil {
			return Chrome{}, false, refuse("invalid purpose %q: use lower-case letters, digits and dashes, starting with a letter or digit", purpose)
		}
	default:
		if allowed := l.allowed(); name == "" && len(allowed) > 0 {
			name = allowed[0] // the session's default, which may name a purpose
		}
		have, ok := l.Cfg.Chromes[name]
		switch {
		case name == "", ok && have.Purpose == "":
			c, err = l.pick(name, account)
			return c, false, err
		case ok && strings.EqualFold(have.Account, account):
			// The account's own purpose Chrome by its name: allowed as it
			// is by its purpose, below.
			purpose = have.Purpose
		case ok:
			purpose, like = have.Purpose, name
		case len(l.Cfg.PurposeChromes(name)) > 0:
			purpose = name
		default:
			c, err = l.pick(name, account) // refuses the unknown name
			return c, false, err
		}
	}
	asked := name
	if asked == "" {
		asked = "--purpose " + purpose
	}
	notAllowed := func(n string) error {
		return refuse("%s (%s) is not one of this session's Chromes (%s=%s); start one of those, or start Claude through "+
			"a claude-profile profile that lists a %s Chrome", n, asked, ChromesEnv, strings.Join(l.allowed(), ","), purpose)
	}
	if n, ok := l.Cfg.PurposeChrome(purpose, account); ok {
		if o.Hosts != nil || o.Home != "" {
			return Chrome{}, false, refuse("%s, the %s Chrome of %s, exists already: --hosts and --home apply only when it is added; "+
				"change them in %s", n, purpose, account, config.Path(l.Env, l.Paths.Home))
		}
		if !l.allows(n, purpose) {
			return Chrome{}, false, notAllowed(n)
		}
		if n != name {
			l.say("%s: the %s Chrome of %s is %s", asked, purpose, account, n)
		}
		c, err = l.chrome(n)
		return c, false, err
	}
	// A session with a list gets the Chrome its list names, for its own
	// account: the same limits, not ones it picks.
	if l.allowed() != nil && (o.Hosts != nil || o.Home != "") {
		return Chrome{}, false, refuse("this session has a list of Chromes (%s=%s), so the %s Chrome added for %s has the hosts and home "+
			"of the one listed; leave --hosts and --home out, or add the Chrome to chromes in %s", ChromesEnv,
			strings.Join(l.allowed(), ","), purpose, account, config.Path(l.Env, l.Paths.Home))
	}
	nc := config.Chrome{Purpose: purpose, Account: account}
	others := l.Cfg.PurposeChromes(purpose)
	if like == "" && len(others) > 0 {
		like = others[0]
	}
	if like != "" {
		t := l.Cfg.Chromes[like]
		nc.Hosts, nc.Home, nc.CDP = slices.Clone(t.Hosts), t.Home, t.CDP
	}
	if o.Hosts != nil {
		nc.Hosts = o.Hosts
	}
	if o.Home != "" {
		nc.Home = o.Home
	}
	// The first Chrome of a purpose is named after it, as the ones written
	// by hand are; another account's has the account in its name.
	n := purpose
	if _, taken := l.Cfg.Chromes[n]; taken {
		n = config.OwnChromeName(purpose, account)
	}
	if _, taken := l.Cfg.Chromes[n]; taken {
		return Chrome{}, false, refuse("%s has no %s Chrome, and the name a new one would get, %s, is another Chrome's; add one "+
			"under another name to chromes in %s", account, purpose, n, config.Path(l.Env, l.Paths.Home))
	}
	if !l.allows(n, purpose) {
		return Chrome{}, false, notAllowed(n)
	}
	return Chrome{Name: n, C: nc, Dest: nc.UserDataDir(l.Paths.Home, n)}, true, nil
}

// reloadConfig reads config.json again: under the start lock, what another
// session's start added a moment ago is in it.
func (l *Launcher) reloadConfig() error {
	path := config.Path(l.Env, l.Paths.Home)
	cfg, err := config.Load(path, l.Paths.Home)
	if err != nil {
		return refuse("%v", err)
	}
	l.Cfg = cfg
	return nil
}

// addOwn writes c, which own found missing, to config.json and reads the
// file again. Called under the start lock, on a config read under it, so
// two sessions that start the same new Chrome add it once. A directory
// that is there already is not taken over: it may hold another Chrome's
// logins.
func (l *Launcher) addOwn(c Chrome) (Chrome, error) {
	path := config.Path(l.Env, l.Paths.Home)
	if _, err := os.Lstat(c.Dest); err == nil {
		return Chrome{}, refuse("cannot add the %s Chrome of %s as %s: its directory %s exists already, and a new purpose Chrome "+
			"starts empty; move the directory away, or, if it is this Chrome's, add %s to chromes in %s by hand",
			c.C.Purpose, c.C.Account, c.Name, c.Dest, c.Name, path)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return Chrome{}, refuse("cannot add the %s Chrome of %s: %v", c.C.Purpose, c.C.Account, err)
	}
	if err := config.AddChrome(path, l.Paths.Home, c.Name, c.C); err != nil {
		return Chrome{}, refuse("cannot add the %s Chrome of %s: %v", c.C.Purpose, c.C.Account, err)
	}
	if err := l.reloadConfig(); err != nil {
		return Chrome{}, err
	}
	l.say("added %s to chromes in %s: the %s Chrome of %s, in %s", c.Name, path, c.C.Purpose, c.C.Account, c.Dest)
	return l.chrome(c.Name)
}

// checkAccount refuses a Chrome of another account than the session's:
// validation would run against the wrong browser list and time out.
func checkAccount(c Chrome, account string) error {
	if !strings.EqualFold(c.C.Account, account) {
		return refuse("%s belongs to %s, but this session is logged in to Claude as %s; start a Chrome of %s, or run "+
			"this from a session of %s", c.Name, c.C.Account, account, account, c.C.Account)
	}
	return nil
}

func (l *Launcher) sid() string { return l.Env[SessionEnv] }

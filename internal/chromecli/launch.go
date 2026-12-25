package chromecli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/mithro/go-claude-profile/internal/chrome/busproxy"
	"github.com/mithro/go-claude-profile/internal/chrome/cdp"
	"github.com/mithro/go-claude-profile/internal/chrome/discovery"
	"github.com/mithro/go-claude-profile/internal/chrome/display"
	"github.com/mithro/go-claude-profile/internal/chrome/guard"
	"github.com/mithro/go-claude-profile/internal/chrome/launcher"
	"github.com/mithro/go-claude-profile/internal/chrome/mcp"
	"github.com/mithro/go-claude-profile/internal/chrome/prep"
	"github.com/mithro/go-claude-profile/internal/chrome/state"
	"github.com/mithro/go-claude-profile/internal/chrome/sys"
	"github.com/mithro/go-claude-profile/internal/chromeproc"
	"github.com/mithro/go-claude-profile/internal/config"
	"github.com/mithro/go-claude-profile/internal/usage"
	"github.com/mithro/go-claude-profile/internal/x11"
)

// DefaultDisplayBase is the lowest display number a nested display takes,
// as in the Python version.
const DefaultDisplayBase = 40

// LaunchDeps is what the launcher commands need beyond Deps.
type LaunchDeps struct {
	Stdin io.Reader
	UID   int
	// Self is claude-chrome's own path.
	Self string
	// DisplayBase is the lowest display number a new nested display takes.
	DisplayBase int
	// VNCBase is the lowest display number a new VNC display takes (0:
	// display.DefaultVNCBase).
	VNCBase int
	// Customize, if set, changes the launcher before a command runs (the
	// integration tests replace Claude Code with fakes there).
	Customize func(*launcher.Launcher)
}

// osLaunchDeps are the real process's.
func osLaunchDeps() *LaunchDeps {
	self, err := os.Executable()
	if err == nil {
		if r, err := filepath.EvalSymlinks(self); err == nil {
			self = r
		}
	} else {
		self = toolName
	}
	return &LaunchDeps{Stdin: os.Stdin, UID: os.Getuid(), Self: self, DisplayBase: DefaultDisplayBase}
}

func (d Deps) launch() *LaunchDeps {
	if d.Launch != nil {
		return d.Launch
	}
	return osLaunchDeps()
}

func (d Deps) envList() []string {
	out := make([]string, 0, len(d.Env))
	for k, v := range d.Env {
		out = append(out, k+"="+v)
	}
	slices.Sort(out)
	return out
}

// sqlite runs scripts with the sqlite3 program (claude-chrome is a static
// binary without SQLite of its own).
func sqlite(e sys.Exec, env []string) prep.SQL {
	return func(db, script string) (string, error) {
		path, err := e.LookPath("sqlite3")
		if err != nil {
			return "", fmt.Errorf("sqlite3 is not installed, and copying a profile needs it: sudo apt install sqlite3")
		}
		r, err := e.Run(sys.Cmd{Argv: []string{path, "-init", "/dev/null", "-bail", db}, Env: env, Stdin: strings.NewReader(script),
			Timeout: 5 * time.Minute})
		if err != nil {
			return "", err
		}
		if r.Code != 0 {
			return "", fmt.Errorf("%s", strings.TrimSpace(r.Stderr))
		}
		return r.Stdout, nil
	}
}

// NewLauncher builds the launcher for d.
func NewLauncher(d Deps) (*launcher.Launcher, error) {
	// Before the config: an environment that state.NewPaths refuses is
	// reported as that, whatever config.json says.
	paths, err := state.NewPaths(d.Env)
	if err != nil {
		return nil, err
	}
	cfg, err := config.Load(config.Path(d.Env, paths.Home), paths.Home)
	if err != nil {
		return nil, err
	}
	if warning := cfg.OldFileWarning(); warning != "" {
		fmt.Fprintf(d.Stderr, "%s: warning: %s\n", toolName, warning)
	}
	return newLauncher(d, cfg)
}

// newLauncher builds the launcher for d with cfg. The only error is
// state.NewPaths's: there is no launcher without checked paths.
func newLauncher(d Deps, cfg *config.File) (*launcher.Launcher, error) {
	ld := d.launch()
	paths, err := state.NewPaths(d.Env)
	if err != nil {
		return nil, err
	}
	e := sys.OS{}
	proc := state.Proc{Root: d.ProcRoot}
	warn := func(format string, args ...any) { fmt.Fprintf(d.Stderr, "warning: "+format+"\n", args...) }
	disp := &display.Host{Exec: e, Proc: proc, Paths: paths, Env: d.Env, Hostname: d.Hostname, UID: ld.UID,
		Self: ld.Self, DisplayBase: ld.DisplayBase, VNCBase: ld.VNCBase, VNCDisplay: cfg.Display.VNCDisplay,
		ServerPID: x11.ServerPID, Exists: display.StatExists,
		Dial: func(dsp, xauth string) (*x11.Conn, error) {
			return x11.Dial(dsp, xauth, d.Hostname, 5*time.Second)
		},
		PeerUIDs: x11.PeerUIDs, Sleep: time.Sleep, Warn: warn}
	l := &launcher.Launcher{Cfg: cfg, Paths: paths, Proc: proc, Disp: disp, Exec: e, Env: d.Env,
		In: ld.Stdin, Out: d.Stdout, Err: d.Stderr, Self: ld.Self,
		SQL: sqlite(e, d.envList()),
		Ask: launcher.SingletonAsk(paths.Home),
	}
	l.MCP = func() (mcp.Client, error) { return mcp.Start(e, l.ClaudeProgram(), disp.EnvList(nil)) }
	l.OnDisplay = func(n int) []string {
		ps, _ := chromeproc.Scan(chromeproc.Roots{ProcRoot: d.ProcRoot, UID: ld.UID, Home: paths.Home,
			ConfigHome: paths.ConfigHome})
		var out []string
		for _, p := range ps {
			if p.Display() != fmt.Sprintf(":%d", n) {
				continue
			}
			known := false
			// l.Cfg, not cfg: start may have added a Chrome since.
			for _, name := range l.Cfg.ChromeNames() {
				if chromeproc.Realpath(l.Cfg.Chromes[name].UserDataDir(paths.Home, name)) == chromeproc.Realpath(p.UserDataDir) {
					known = true
				}
			}
			if !known {
				out = append(out, fmt.Sprintf("pid %d on %s", p.PID, p.UserDataDir))
			}
		}
		return out
	}
	l.InUse = inUse(d.ProcRoot, d.Hostname, ld.UID, paths.Home, paths.ConfigHome)
	l.Holder = holder(d.ProcRoot, ld.UID, paths.Home, paths.ConfigHome)
	l.Defaults()
	if ld.Customize != nil {
		ld.Customize(l)
	}
	return l, nil
}

// interspersed parses flags that may come before or after the
// positional arguments; a bare "--" ends them.
func interspersed(fs *flag.FlagSet, args []string) (pos []string, code int, ok bool) {
	for {
		if code, ok := parseFlags(fs, args); !ok {
			return nil, code, false
		}
		args = fs.Args()
		if len(args) == 0 {
			return pos, 0, true
		}
		if args[0] == "--" {
			return append(pos, args[1:]...), 0, true
		}
		pos, args = append(pos, args[0]), args[1:]
	}
}

func launcherCommand(name, summary, use string, npos [2]int, setup func(fs *flag.FlagSet) func(l *launcher.Launcher, pos []string) error) {
	register(command{name: name, summary: summary, run: func(args []string, d Deps) int {
		fs := flag.NewFlagSet(name, flag.ContinueOnError)
		fs.SetOutput(d.Stderr)
		fs.Usage = func() { fmt.Fprintf(d.Stderr, "usage: %s %s %s\n", toolName, name, use); fs.PrintDefaults() }
		do := setup(fs)
		pos, code, ok := interspersed(fs, args)
		if !ok {
			return code
		}
		if len(pos) < npos[0] || (npos[1] >= 0 && len(pos) > npos[1]) {
			fs.Usage()
			return exitUsage
		}
		l, err := NewLauncher(d)
		if err != nil {
			// A command given the Chrome's directory needs no config.json:
			// the logout guard's close-chrome must work whatever it says.
			dir := fs.Lookup("dir")
			if dir == nil || dir.Value.String() == "" {
				return fail(d, err)
			}
			var perr error
			if l, perr = newLauncher(d, &config.File{}); perr != nil {
				return fail(d, perr) // not config.json's fault: nothing to go on with
			}
			fmt.Fprintf(d.Stderr, "warning: %v\n", err)
		}
		err = do(l, pos)
		if err == nil {
			return exitOK
		}
		var ex *launcher.Exit
		if asExit(err, &ex) {
			return ex.Code // x: its command's status, printed by the command
		}
		if usage.Is(err) {
			return fail(d, err)
		}
		fmt.Fprintf(d.Stderr, "%s: %v\n", toolName, err)
		return launcher.ExitCode(err)
	}})
}

func asExit(err error, ex **launcher.Exit) bool {
	e, ok := err.(*launcher.Exit)
	if ok {
		*ex = e
	}
	return ok
}

func first(pos []string) string {
	if len(pos) == 0 {
		return ""
	}
	return pos[0]
}

func init() {
	launcherCommand("start", "start a Chrome (default: the session's first), validate it and grant it to this session",
		"[NAME | --purpose PURPOSE [--hosts HOST,...] [--home URL]] [--fresh | --profile DIR] [--seed-colour] [--timeout SECONDS]", [2]int{0, 1},
		func(fs *flag.FlagSet) func(*launcher.Launcher, []string) error {
			fresh := fs.Bool("fresh", false, "make a missing account Chrome empty instead of copying your Chrome's profile")
			profile := fs.String("profile", "", "the profile of your Chrome to copy (a directory name, e.g. \"Profile 2\")")
			seed := fs.Bool("seed-colour", false, "use Chrome's own (muted) colour theme instead of the theme extension, for a profile that cannot take it")
			timeout := fs.Int("timeout", 90, "seconds to wait for the Claude extension to connect")
			purpose := fs.String("purpose", "", "this session's account's Chrome for PURPOSE (e.g. discord), added to config.local.json if the account has none")
			hosts := fs.String("hosts", "", "with --purpose, for a Chrome that is added: the only hosts it may reach, comma-separated")
			home := fs.String("home", "", "with --purpose, for a Chrome that is added: its https:// start page")
			return func(l *launcher.Launcher, pos []string) error {
				if *fresh && *profile != "" {
					return usage.Errorf("--fresh and --profile exclude each other")
				}
				o := launcher.CreateOptions{Fresh: *fresh, Profile: *profile, Purpose: *purpose, Home: *home}
				empty := ""
				fs.Visit(func(f *flag.Flag) {
					if slices.Contains([]string{"purpose", "hosts", "home"}, f.Name) && strings.TrimSpace(f.Value.String()) == "" {
						empty = f.Name
					}
				})
				switch {
				case empty != "":
					return usage.Errorf("--%s needs a value", empty)
				case *purpose != "" && len(pos) > 0:
					return usage.Errorf("--purpose %s names the Chrome already: leave %s out", *purpose, pos[0])
				case *purpose == "" && (*hosts != "" || *home != ""):
					return usage.Errorf("--hosts and --home need --purpose")
				}
				for _, h := range strings.Split(*hosts, ",") {
					if h = strings.TrimSpace(h); h != "" {
						o.Hosts = append(o.Hosts, h)
					}
				}
				l.SeedColour = *seed
				l.Timeout = time.Duration(*timeout) * time.Second
				return l.Start(first(pos), o)
			}
		})
	launcherCommand("status", "the nested display and each Chrome: process, scope, deviceId, theme, grant", "[NAME]",
		[2]int{0, 1}, func(fs *flag.FlagSet) func(*launcher.Launcher, []string) error {
			return func(l *launcher.Launcher, pos []string) error { return l.Status(first(pos)) }
		})
	launcherCommand("check", "validate a running Chrome again and grant it to this session", "[NAME]", [2]int{0, 1},
		func(fs *flag.FlagSet) func(*launcher.Launcher, []string) error {
			return func(l *launcher.Launcher, pos []string) error { return l.Check(first(pos)) }
		})
	launcherCommand("stop", "close a Chrome as its X button does; the nested display stays", "NAME", [2]int{1, 1},
		func(fs *flag.FlagSet) func(*launcher.Launcher, []string) error {
			return func(l *launcher.Launcher, pos []string) error { return l.Stop(pos[0]) }
		})
	launcherCommand("close-chrome", "what the logout guard runs: close Chrome NAME if it is still PID", "[--dir DIR] NAME PID",
		[2]int{2, 2}, func(fs *flag.FlagSet) func(*launcher.Launcher, []string) error {
			dir := fs.String("dir", "", "the Chrome's user-data-dir, so that the configuration need not name it")
			return func(l *launcher.Launcher, pos []string) error {
				pid, err := strconv.Atoi(pos[1])
				if err != nil {
					return usage.Errorf("PID %q is not a number", pos[1])
				}
				if *dir != "" {
					return l.CloseChromeDir(pos[0], *dir, pid)
				}
				return l.CloseChrome(pos[0], pid)
			}
		})
	launcherCommand("adopt", "move an existing user-data-dir in as the purpose Chrome NAME", "DIR NAME [--device ID]",
		[2]int{2, 2}, func(fs *flag.FlagSet) func(*launcher.Launcher, []string) error {
			device := fs.String("device", "", "the deviceId of its Claude extension, if known")
			return func(l *launcher.Launcher, pos []string) error { return l.Adopt(pos[0], pos[1], *device) }
		})
	launcherCommand("setup", "show a running Chrome's setup pages again", "NAME [--forget]", [2]int{1, 1},
		func(fs *flag.FlagSet) func(*launcher.Launcher, []string) error {
			forget := fs.Bool("forget", false, "its extension was reinstalled: learn its deviceId again")
			return func(l *launcher.Launcher, pos []string) error { return l.Setup(pos[0], *forget) }
		})
	launcherCommand("x", "run a command on the nested display with Chrome NAME in front", "NAME -- COMMAND...",
		[2]int{2, -1}, func(fs *flag.FlagSet) func(*launcher.Launcher, []string) error {
			return func(l *launcher.Launcher, pos []string) error { return l.X(pos[0], pos[1:]) }
		})
	launcherCommand("screenshot", "write a PNG of Chrome NAME's nested display (or of its window)",
		"NAME [--window] -o FILE.png", [2]int{1, 1}, func(fs *flag.FlagSet) func(*launcher.Launcher, []string) error {
			window := fs.Bool("window", false, "only the Chrome's topmost window")
			out := fs.String("o", "", "the PNG file to write")
			return func(l *launcher.Launcher, pos []string) error {
				if *out == "" {
					return usage.Errorf("-o FILE.png is required")
				}
				return l.Screenshot(pos[0], *window, *out)
			}
		})
	launcherCommand("click", "click at X Y on Chrome NAME's nested display (only on that Chrome's windows)",
		"NAME X Y [--button N] [--window]", [2]int{3, 3}, func(fs *flag.FlagSet) func(*launcher.Launcher, []string) error {
			button := fs.Int("button", 1, "1 left, 2 middle, 3 right, 4/5 wheel")
			window := fs.Bool("window", false, "X and Y are relative to the Chrome's topmost window")
			return func(l *launcher.Launcher, pos []string) error {
				x, err1 := strconv.Atoi(pos[1])
				y, err2 := strconv.Atoi(pos[2])
				if err1 != nil || err2 != nil {
					return usage.Errorf("X and Y must be numbers, not %q %q", pos[1], pos[2])
				}
				return l.Click(pos[0], x, y, *button, *window)
			}
		})
	launcherCommand("type", "type TEXT (- reads it from stdin) into Chrome NAME", "NAME TEXT|-", [2]int{2, 2},
		func(fs *flag.FlagSet) func(*launcher.Launcher, []string) error {
			return func(l *launcher.Launcher, pos []string) error { return l.Type(pos[0], pos[1]) }
		})
	launcherCommand("key", "press key combinations (ctrl+l, Return, shift+Tab, ctrl+plus) in Chrome NAME", "NAME COMBO...",
		[2]int{2, -1}, func(fs *flag.FlagSet) func(*launcher.Launcher, []string) error {
			return func(l *launcher.Launcher, pos []string) error { return l.Key(pos[0], pos[1:]) }
		})
	launcherCommand("release", "let go of every key and button held on Chrome NAME's nested display, and turn Caps Lock off",
		"NAME", [2]int{1, 1}, func(fs *flag.FlagSet) func(*launcher.Launcher, []string) error {
			return func(l *launcher.Launcher, pos []string) error { return l.Release(pos[0]) }
		})
	launcherCommand("windows", "list Chrome NAME's windows on its nested display, with titles and geometry",
		"NAME [--all]", [2]int{1, 1}, func(fs *flag.FlagSet) func(*launcher.Launcher, []string) error {
			all := fs.Bool("all", false, "list every client's windows on the display, not only this Chrome's")
			return func(l *launcher.Launcher, pos []string) error { return l.Windows(pos[0], *all) }
		})
	launcherCommand("stop-display", "close every Chrome on the nested display, then the display", "", [2]int{0, 0},
		func(fs *flag.FlagSet) func(*launcher.Launcher, []string) error {
			return func(l *launcher.Launcher, _ []string) error { return l.StopDisplay() }
		})
	register(command{name: "doctor", summary: "what this host's display mode needs, and what is missing (with the apt line)",
		run: func(args []string, d Deps) int {
			if len(args) > 0 {
				return fail(d, usage.Errorf("usage: %s doctor", toolName))
			}
			l, cfgErr := NewLauncher(d)
			if cfgErr != nil {
				var err error
				if l, err = newLauncher(d, &config.File{}); err != nil {
					return fail(d, err) // not config.json's fault: doctor has no records to look at
				}
			}
			err := l.Doctor(cfgErr)
			var ex *launcher.Exit
			if asExit(err, &ex) {
				return ex.Code
			}
			if err != nil {
				return fail(d, err)
			}
			return exitOK
		}})

	register(command{name: "guard", summary: "the Claude Code hook: reads a hook event on stdin, writes the decision",
		run: func(args []string, d Deps) int {
			ld := d.launch()
			paths, err := state.NewPaths(d.Env)
			if err != nil {
				// Fail closed, before the event is read: no decision is
				// made from records the caller did not mean.
				fmt.Fprintf(d.Stderr, "%s guard failed, so the call is refused: %v\n", toolName, err)
				return exitFail
			}
			g := &guard.Guard{Paths: paths, Env: d.Env,
				Playwright: guard.RealPlaywright(d.ProcRoot, os.Getppid(), d.Env),
				Alive:      guard.ChromeAlive(state.Proc{Root: d.ProcRoot})}
			if cfg, err := config.Load(config.Path(d.Env, paths.Home), paths.Home); err == nil {
				g.Config = cfg // only for naming Chromes in refusals
			}
			if err := g.Run(ld.Stdin, d.Stdout); err != nil {
				// Fail closed: Claude Code blocks the call (onFailure: block).
				fmt.Fprintf(d.Stderr, "%s guard failed, so the call is refused: %v\n", toolName, err)
				return exitFail
			}
			return exitOK
		}})
	register(command{name: "clipbridge", run: func(args []string, d Deps) int {
		fs := flag.NewFlagSet("clipbridge", flag.ContinueOnError)
		fs.SetOutput(d.Stderr)
		hostAuth := fs.String("host-xauthority", "", "the desktop's Xauthority")
		nestedAuth := fs.String("nested-xauthority", "", "the nested display's Xauthority")
		if code, ok := parseFlags(fs, args); !ok {
			return code
		}
		if fs.NArg() != 2 {
			return fail(d, usage.Errorf("usage: %s clipbridge [--host-xauthority FILE] [--nested-xauthority FILE] "+
				"HOST-DISPLAY NESTED-DISPLAY", toolName))
		}
		b := &display.Bridge{Exec: sys.OS{}, Env: d.envList(), Host: fs.Arg(0), Nested: fs.Arg(1),
			HostXAuth: *hostAuth, NestedXAuth: *nestedAuth, Exists: display.StatExists, Sleep: time.Sleep}
		if err := b.Run(); err != nil {
			return fail(d, err)
		}
		return exitOK
	}})
	register(command{name: "scope-exec", run: func(args []string, d Deps) int {
		fs := flag.NewFlagSet("scope-exec", flag.ContinueOnError)
		fs.SetOutput(d.Stderr)
		bus := fs.String("bus", "", "the filtered bus socket to make")
		upstream := fs.String("upstream", "", "the session bus to filter")
		cdpSock := fs.String("cdp", "", "serve the DevTools pipe of the command (Chrome with --remote-debugging-pipe) on this socket")
		if code, ok := parseFlags(fs, args); !ok {
			return code
		}
		if *bus == "" || *upstream == "" || fs.NArg() == 0 {
			return fail(d, usage.Errorf("usage: %s scope-exec --bus SOCKET [--cdp SOCKET] --upstream ADDRESS -- COMMAND...", toolName))
		}
		var wrap func([]string) ([]string, error)
		if *cdpSock != "" {
			self := d.launch().Self
			wrap = func(argv []string) ([]string, error) {
				out, _, err := cdp.Wrap(self, *cdpSock, argv, d.envList(), 10*time.Second)
				return out, err
			}
		}
		return fail(d, busproxy.Exec(*upstream, *bus, fs.Args(), d.envList(), wrap))
	}})
}

// inUse judges whether a browser holds user-data-dir udd, as discovery
// does for claude-chrome list: one of this user's browsers runs on it, or
// its SingletonLock is live, held, from another host or unreadable. A
// stale lock (its pid gone, or not using the directory) holds nothing.
func inUse(procRoot, hostname string, uid int, home, configHome string) func(udd string) string {
	return func(udd string) string {
		real := chromeproc.Realpath(udd)
		ps, err := chromeproc.Scan(chromeproc.Roots{ProcRoot: procRoot, UID: uid, Home: home, ConfigHome: configHome})
		if err != nil {
			return fmt.Sprintf("its browsers could not be listed: %v", err)
		}
		for _, p := range ps {
			if p.Dir == real {
				return fmt.Sprintf("browser pid %d runs on it", p.PID)
			}
		}
		lk := discovery.SingletonLock(udd, nil, discovery.Roots{Home: home, ConfigHome: configHome, ProcRoot: procRoot,
			Hostname: hostname, UID: &uid})
		if lk.State == "none" || lk.State == "stale" {
			return ""
		}
		why := "its SingletonLock is " + lk.State
		if lk.Detail != nil {
			why += ": " + *lk.Detail
		}
		return why
	}
}

// holder finds the browser of uid running with --user-data-dir udd (given
// on its command line, not a default), as a Chrome that relaunched itself
// is.
func holder(procRoot string, uid int, home, configHome string) func(udd string) (int, string) {
	return func(udd string) (int, string) {
		real := chromeproc.Realpath(udd)
		ps, err := chromeproc.Scan(chromeproc.Roots{ProcRoot: procRoot, UID: uid, Home: home, ConfigHome: configHome})
		if err != nil {
			return 0, ""
		}
		for _, p := range ps {
			if p.UserDataDir != "" && p.Dir == real && chromeproc.Realpath(p.UserDataDir) == real {
				return p.PID, p.Display()
			}
		}
		return 0, ""
	}
}

func init() {
	register(command{name: "cdp-broker", run: func(args []string, d Deps) int {
		if err := cdp.BrokerMain(args, d.Stderr); err != nil {
			switch {
			case errors.Is(err, flag.ErrHelp):
				return exitOK
			case errors.Is(err, cdp.ErrUsage):
				return fail(d, usage.Errorf("%v", err))
			}
			return fail(d, err)
		}
		return exitOK
	}})
	launcherCommand("cdp", "list a CDP Chrome's tabs, or evaluate JavaScript in one (needs this session's grant)",
		"NAME tabs [--json] | NAME eval [--tab ID | --url-match REGEX] [--await] EXPR|-  [--timeout SECONDS]",
		[2]int{2, 3}, func(fs *flag.FlagSet) func(*launcher.Launcher, []string) error {
			asJSON := fs.Bool("json", false, "tabs: print JSON")
			tab := fs.String("tab", "", "eval: the tab's id (from tabs)")
			urlMatch := fs.String("url-match", "", "eval: the first tab whose URL matches this regular expression")
			await := fs.Bool("await", false, "eval: wait for the promise the expression returns")
			timeout := fs.Int("timeout", 30, "seconds the whole command may take")
			return func(l *launcher.Launcher, pos []string) error {
				t := time.Duration(*timeout) * time.Second
				if *timeout <= 0 {
					return usage.Errorf("--timeout must be positive")
				}
				switch pos[1] {
				case "tabs":
					if len(pos) != 2 || *tab != "" || *urlMatch != "" || *await {
						return usage.Errorf("usage: %s cdp NAME tabs [--json] [--timeout SECONDS]", toolName)
					}
					return l.CDPTabs(pos[0], *asJSON, t)
				case "eval":
					if len(pos) != 3 || *asJSON {
						return usage.Errorf("usage: %s cdp NAME eval [--tab ID | --url-match REGEX] [--await] [--timeout SECONDS] EXPR|-", toolName)
					}
					return l.CDPEval(pos[0], launcher.EvalOptions{Tab: *tab, URLMatch: *urlMatch, Await: *await,
						Expr: pos[2], Timeout: t})
				}
				return usage.Errorf("unknown cdp command %q: tabs or eval", pos[1])
			}
		})
}

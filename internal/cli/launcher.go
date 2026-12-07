package cli

import (
	"cmp"
	"errors"
	"flag"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/mithro/go-claude-profile/internal/config"
	"github.com/mithro/go-claude-profile/internal/launch"
	"github.com/mithro/go-claude-profile/internal/managed"
	"github.com/mithro/go-claude-profile/internal/menu"
	"github.com/mithro/go-claude-profile/internal/profile"
	"github.com/mithro/go-claude-profile/internal/resume"
	"github.com/mithro/go-claude-profile/internal/setups"
	"github.com/mithro/go-claude-profile/internal/slice"
	"github.com/mithro/go-claude-profile/internal/term"
	"github.com/mithro/go-claude-profile/internal/tmpdir"
	"github.com/mithro/go-claude-profile/internal/tui"
	"github.com/mithro/go-claude-profile/internal/usage"
)

func init() {
	register(command{"run", "launch Claude: run [--profile P | --config C] [--] [claude args]", cmdRun})
	register(command{"new", "create a profile and log it in: new [--account EMAIL] NAME", cmdNew})
}

type launchOpts struct {
	invoked string // the name the program was invoked as
	profile string // run --profile
	config  string // run --config
	bare    bool   // claude-profile with no command: always ask, ignoring CLAUDE_PROFILE
	window  string // run --window: "", here or new
	dir     string // the directory to start in; "" for the current one
	args    []string
}

func runLauncher(name string, args []string, d Deps) int {
	return launchClaude(d, launchOpts{invoked: name, args: args})
}

func cmdRun(args []string, d Deps) int {
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	fs.SetOutput(d.Stderr)
	prof := fs.String("profile", "", "profile to launch in")
	cfgName := fs.String("config", "", "config to launch with")
	window := fs.String("window", "", "where to start: here (the default) or new, a new tmux window")
	if code, ok := parseFlags(fs, args); !ok {
		return code
	}
	if *prof != "" && *cfgName != "" {
		return fail(d, usage.Errorf("give --profile or --config, not both"))
	}
	if err := validWindow(*window); err != nil {
		return fail(d, err)
	}
	return launchClaude(d, launchOpts{invoked: toolName, profile: *prof, config: *cfgName, window: *window, args: fs.Args()})
}

func launchClaude(d Deps, o launchOpts) int {
	w, err := load(d)
	if err != nil {
		return fail(d, err)
	}
	// From inside a config's session, a launch that chooses its own
	// profile or config starts from the environment the parent started
	// from; one that takes the inherited CLAUDE_PROFILE keeps it all.
	stripped, stripWarning := launch.StripInherited(d.Env)
	sel, err := selectProfile(d, w, o, stripped)
	if errors.Is(err, errPickerQuit) {
		return exitFail // said by the status alone: quitting is no error to print
	}
	if err != nil {
		return fail(d, err)
	}
	if sel.instead != nil {
		return sel.instead()
	}
	env := d.Env
	if !sel.inherited {
		env = stripped
		if stripWarning != "" {
			warn(d, "%s", stripWarning)
		}
	}
	profName, cfgName := sel.profile, sel.config
	p, ok := profile.Find(w.profiles, profName)
	if !ok {
		return fail(d, usage.Errorf("no profile named %q (see %s list)", profName, toolName))
	}
	// Every launch comes through here: whatever chose the profile, nothing
	// is started in Claude Desktop's.
	if p.Reserved() {
		return fail(d, w.reserved(p, "starts nothing"))
	}
	var c *config.Config
	if cfgName != "" {
		cc := w.cfg.Configs[cfgName]
		c = &cc
	}
	claude, err := launch.ResolveClaude(w.cfg.ClaudePath, env["PATH"], w.home, d.Self)
	if err != nil {
		return fail(d, err)
	}
	if err := d.CheckTmp(w.cfg.TmpDir, d.UID); err != nil {
		return fail(d, usage.Errorf("%v", err))
	}
	cgroup, _ := os.ReadFile(filepath.Join(d.ProcRoot, "self", "cgroup"))
	wantScope := launch.WantScope(env, string(cgroup), p.Name)
	systemdRun := ""
	if wantScope {
		if systemdRun, err = d.LookPath("systemd-run"); err != nil {
			return fail(d, fmt.Errorf("systemd-run: %w (set %s=1 to run without limits)", err, launch.NoCgroupEnv))
		}
	}
	// Build first: usage errors (an unset required variable)
	// are reported before any side effect.
	plan, err := launch.Build(launch.Request{
		Env: env, Profile: p, ConfigName: cfgName, Config: c, Args: sel.args,
		Claude: claude, SystemdRun: systemdRun, TmpDir: w.cfg.TmpDir,
		Limits:  w.cfg.SessionLimitsFor(p.Name, cfgName),
		Chromes: w.cfg.ProfileChromes(p.Name),
	})
	if err != nil {
		return fail(d, err)
	}
	// What Enter, Enter in the picker repeats is remembered only once
	// nothing is left that can refuse the launch: a config that cannot
	// start must not be where the picker next starts. The path does not
	// depend on the directory, which is changed before it is written: a
	// relative XDG_STATE_HOME is ignored (menu.StatePath).
	window, dir := cmp.Or(sel.window, o.window), cmp.Or(sel.dir, o.dir)
	statePath := menu.StatePath(d.Env, w.home)
	// Launchers started together (a script opening tmux windows) each
	// add to what the others wrote: UpdateState.
	record := func(change func(st *menu.State)) {
		if err := menu.UpdateState(statePath, change); err != nil {
			warn(d, "could not remember the choice: %v", err)
		}
	}
	remember := func() {
		if sel.remember == "" || (sel.typed && !atTerminal(d)) {
			return
		}
		record(func(st *menu.State) {
			st.Last = sel.remember
			if sel.did != "" {
				st.Did[sel.remember] = sel.did
			}
			if sel.windowChoice != "" {
				st.Window = sel.windowChoice
			}
		})
	}
	if window == windowNew {
		// The launch above was built only to check it: the new window
		// builds its own, from tmux's environment, and can still refuse
		// it (the directory, the temp directory, the slice units). So
		// the launch is not remembered here: the run in the window is at
		// a terminal and remembers it after its own checks. Where the
		// picker's Tab switch stood is not that run's to know: it is
		// recorded here.
		var before func()
		if sel.windowChoice != "" {
			before = func() { record(func(st *menu.State) { st.Window = sel.windowChoice }) }
		}
		return launchInWindow(d, p.Name, cfgName, dir, sel.args, before)
	}
	if dir != "" {
		if err := d.Chdir(dir); err != nil {
			return fail(d, fmt.Errorf("cannot start in %s: %w", dir, err))
		}
	}
	if err := tmpdir.Ensure(w.cfg.TmpDir); err != nil {
		return fail(d, err)
	}
	if wantScope {
		if err := syncSlices(d, w); err != nil {
			return fail(d, err)
		}
	}
	for _, msg := range plan.Warnings {
		warn(d, "%s", msg)
	}
	// Here the launch replaces this process: there is no after.
	remember()
	err = d.Exec(plan.Argv[0], plan.Argv, plan.Env)
	return fail(d, fmt.Errorf("exec %s: %w", plan.Argv[0], err))
}

// atTerminal reports whether the program was started by someone at a
// terminal: standard input is a terminal, and so is the controlling
// terminal. It is the picker's own rule (pickerTerminal, with what it says
// of TERM): a launch from the command line is remembered exactly where the
// picker could have been shown to make the same choice. A script, cron, or
// a program that runs claude -p has no such terminal, and changes nothing
// of what Enter, Enter repeats for the person.
func atTerminal(d Deps) bool {
	tty, _ := pickerTerminal(d)
	if tty == nil {
		return false
	}
	tty.Close()
	return true
}

// selection is what a launch runs: the profile, the config ("" for none),
// the arguments for Claude, the key of the picker's row to remember once
// nothing can refuse the launch ("" for a launch that named no profile: an
// inherited CLAUDE_PROFILE), and whether the profile is the inherited
// CLAUDE_PROFILE (the environment is then passed on as it is).
type selection struct {
	profile, config string
	args            []string
	remember        string
	inherited       bool
	// typed: the profile was named on the command line (run --profile or
	// --config, a launcher named like a config, a session to resume), not
	// chosen in the picker. It is remembered only at a terminal: atTerminal.
	typed bool
	// From the picker: what was done there (a new session or a resume),
	// where to start it, where its Tab switch stood, and the directory to
	// start it in.
	did, window, windowChoice, dir string
	// instead, if set, is run in place of a launch (going to a session's
	// tmux window, opening a profile's settings).
	instead func() int
}

// selectProfile applies the spec's order: run --profile/--config, a config
// named like the invoked name, the profile owning a --resume session, an
// inherited CLAUDE_PROFILE, then the picker. Bare claude-profile goes
// straight to the picker. stripped is the environment without the parent
// session's config (launch.StripInherited), for the programs the picker
// runs: its loaders, and Claude's login in a profile it creates.
func selectProfile(d Deps, w *world, o launchOpts, stripped map[string]string) (selection, error) {
	if o.bare {
		return chooseInteractively(d, w, o, stripped, "")
	}
	sel, note, err := selectNonInteractive(d, w, o)
	if err != nil || sel.profile != "" {
		return sel, err
	}
	return chooseInteractively(d, w, o, stripped, note)
}

// selectNonInteractive is selectProfile without the picker: a selection, or
// one with no profile and a note to show in the picker when the picker must
// choose.
func selectNonInteractive(d Deps, w *world, o launchOpts) (_ selection, note string, err error) {
	profName, cfgName := o.profile, o.config
	// What the picker would remember of the same choice: the row, and
	// whether a session was resumed in it.
	chosen := func(p, c string) (selection, string, error) {
		item, did := menu.Item{Kind: menu.KindProfile, Profile: p}, tui.DoNew
		if c != "" {
			item = menu.Item{Kind: menu.KindConfig, Profile: p, Config: c}
		}
		if _, resuming := resume.Value(o.args); resuming {
			did = tui.DoResume
		}
		return selection{profile: p, config: c, args: o.args, remember: item.Key(), did: did, typed: true}, "", nil
	}
	if cfgName == "" && o.invoked != toolName {
		if _, ok := w.cfg.Configs[o.invoked]; ok {
			cfgName = o.invoked
		}
	}
	if cfgName != "" {
		c, ok := w.cfg.Configs[cfgName]
		if !ok {
			return selection{}, "", usage.Errorf("no config named %q", cfgName)
		}
		profName = c.Profile
	}
	if profName != "" {
		p, ok := profile.Find(w.profiles, profName)
		if !ok {
			return selection{}, "", usage.Errorf("no profile named %q (see %s list)", profName, toolName)
		}
		if p.Reserved() {
			if cfgName != "" {
				return selection{}, "", usage.Errorf("config %s names profile %s: %v", cfgName, p.Name, w.reserved(p, "starts nothing"))
			}
			return selection{}, "", w.reserved(p, "starts nothing")
		}
	}
	v, resuming := resume.Value(o.args)
	if !resuming {
		if profName != "" {
			return chosen(profName, cfgName)
		}
		if inherited := d.Env["CLAUDE_PROFILE"]; inherited != "" {
			// An inherited default (a session Claude Desktop or a bare
			// claude started) chooses nothing: the picker asks.
			switch p, ok := profile.Find(w.profiles, inherited); {
			case ok && !p.Reserved():
				return selection{profile: inherited, args: o.args, inherited: true}, "", nil
			case ok:
				return selection{}, fmt.Sprintf("The inherited CLAUDE_PROFILE=%s is not used: that profile is %s.", inherited, profile.ReservedNote), nil
			default:
				// The value is whatever the environment held.
				return selection{}, fmt.Sprintf("The inherited CLAUDE_PROFILE=%s is not used: there is no such profile.", term.Printable(inherited)), nil
			}
		}
		return selection{}, "", nil
	}
	hits, err := resume.Lookup(w.profiles, v)
	if err != nil {
		return selection{}, "", err
	}
	owners := hitOwners(hits)
	// A session only the reserved profile holds cannot be resumed; one that
	// another profile holds too is resumed there.
	usable := slices.DeleteFunc(slices.Clone(owners), func(n string) bool {
		p, _ := profile.Find(w.profiles, n)
		return p.Reserved()
	})
	if profName == "" && len(owners) > 0 && len(usable) == 0 {
		p, _ := profile.Find(w.profiles, owners[0])
		return selection{}, "", w.reservedSession(p, v)
	}
	if profName == "" {
		owners = usable
	}
	switch {
	case profName != "":
		if len(owners) > 0 && !slices.Contains(owners, profName) {
			return selection{}, "", usage.Errorf("session %s belongs to profile %s, not %s", v, strings.Join(owners, ", "), profName)
		}
		return chosen(profName, cfgName)
	case len(owners) == 1:
		return chosen(owners[0], "")
	case len(owners) == 0:
		return selection{}, fmt.Sprintf("No profile has a session %q.", v), nil
	default:
		return selection{}, fmt.Sprintf("Session %q exists in several profiles: %s.", v, strings.Join(owners, ", ")), nil
	}
}

func hitOwners(hits []resume.Hit) []string {
	var owners []string
	for _, h := range hits {
		if !slices.Contains(owners, h.Profile) {
			owners = append(owners, h.Profile)
		}
	}
	slices.Sort(owners)
	return owners
}

// chooseInteractively shows the picker, when it can be shown: stdin is a
// terminal and so is the picker's own. Otherwise nothing is asked: the
// profile has to be named, and that is the caller's mistake.
func chooseInteractively(d Deps, w *world, o launchOpts, stripped map[string]string, note string) (selection, error) {
	tty, why := pickerTerminal(d)
	if tty == nil {
		names := strings.Join(profileNames(usableProfiles(w.profiles)), ", ")
		if names == "" {
			names = "none yet: make one with " + toolName + " new NAME"
		}
		// Bare claude-profile is not helped by CLAUDE_PROFILE: run is.
		how := "set CLAUDE_PROFILE=NAME"
		if o.bare {
			how = "CLAUDE_PROFILE=NAME " + toolName + " run"
		}
		msg := fmt.Sprintf("a profile must be named: the profile picker cannot open (%s). Use %s run --profile NAME, or %s (profiles: %s)",
			why, toolName, how, names)
		// A resume does not read CLAUDE_PROFILE: only naming the profile
		// works, with the session after it.
		if v, resuming := resume.Value(o.args); resuming {
			if strings.ContainsFunc(v, func(r rune) bool {
				return !strings.ContainsRune("-._", r) && !unicode.IsLetter(r) && !unicode.IsDigit(r)
			}) {
				v = strconv.Quote(v)
			}
			msg = fmt.Sprintf("a profile must be named: the profile picker cannot open (%s). Use %s run --profile NAME -- --resume %s (profiles: %s)",
				why, toolName, v, names)
		}
		if note != "" {
			msg = note + " " + msg
		}
		return selection{}, usage.Errorf("%s", msg)
	}
	defer tty.Close()
	return pick(d, w, o, stripped, note, tty)
}

// syncSlices brings the slice units up to date and reloads systemd if any
// changed.
func syncSlices(d Deps, w *world) error {
	res, err := managed.Sync(slice.UnitDir(d.Env, w.home), slice.Desired(w.profiles, w.cfg), false)
	if err != nil {
		return err
	}
	for _, f := range res.Foreign {
		warn(d, "%s is not managed by %s; leaving it alone", f, toolName)
	}
	if res.Changed() {
		return reloadUnits(d, res.Written)
	}
	return nil
}

// reloadUnits runs systemctl --user daemon-reload after unit files were
// written. If the reload fails it removes the files just written, so the next
// run sees them as changed and retries instead of leaving systemd stale.
func reloadUnits(d Deps, written []string) error {
	err := d.Run([]string{"systemctl", "--user", "daemon-reload"}, launch.EnvList(d.Env), nil, d.Stderr, d.Stderr)
	if err == nil {
		return nil
	}
	msg := fmt.Sprintf("systemctl --user daemon-reload: %v; removed the unit files just written so the next run retries (or run systemctl --user daemon-reload yourself)", err)
	var failed []string
	for _, p := range written {
		if rerr := os.Remove(p); rerr != nil && !os.IsNotExist(rerr) {
			failed = append(failed, rerr.Error())
		}
	}
	if len(failed) > 0 {
		msg = fmt.Sprintf("systemctl --user daemon-reload: %v; could not remove the unit files just written (%s); remove them or run systemctl --user daemon-reload yourself", err, strings.Join(failed, "; "))
	}
	return errors.New(msg)
}

func cmdNew(args []string, d Deps) int {
	fs := flag.NewFlagSet("new", flag.ContinueOnError)
	fs.SetOutput(d.Stderr)
	account := fs.String("account", "", "the account (email) to log in as")
	setup := fs.String("setup", config.SetupDefault, "what the profile starts with: default, clean, or a setup in config.json")
	if code, ok := parseFlags(fs, args); !ok {
		return code
	}
	rest := fs.Args()
	if len(rest) < 1 {
		return fail(d, usage.Errorf("usage: %s new [--account EMAIL] [--setup NAME] NAME", toolName))
	}
	name := rest[0]
	if code, ok := parseFlags(fs, rest[1:]); !ok {
		return code
	}
	if fs.NArg() != 0 {
		return fail(d, usage.Errorf("usage: %s new [--account EMAIL] [--setup NAME] NAME", toolName))
	}
	w, err := load(d)
	if err != nil {
		return fail(d, err)
	}
	// A fresh login is not a continuation of the session it is run from.
	env, warning := launch.StripInherited(d.Env)
	if warning != "" {
		warn(d, "%s", warning)
	}
	if err := checkAccount(*account); err != nil {
		return fail(d, err)
	}
	if err := createProfile(d, w, env, name, *account, *setup); err != nil {
		return fail(d, err)
	}
	return exitOK
}

// checkNewProfile says why name cannot be a new profile's, before anything
// is made.
func checkNewProfile(w *world, name string) error {
	if err := config.ValidProfileName(name); err != nil {
		return usage.Errorf("%v", err)
	}
	if name == "default" {
		return usage.Errorf("profile name %q is reserved", name)
	}
	if _, ok := profile.Find(w.profiles, name); ok {
		return usage.Errorf("profile %q already exists", name)
	}
	if slices.Contains(w.cfg.IgnoreProfiles, name) {
		return usage.Errorf("profile %q is in ignore_profiles in config.json", name)
	}
	if _, err := os.Lstat(filepath.Join(w.home, ".claude-"+name)); err == nil {
		return usage.Errorf("%s already exists", filepath.Join(w.home, ".claude-"+name))
	}
	return nil
}

// checkAccount says whether account can be new's --account: the email to
// log the new profile in as. It is handed to claude as an argument. "" is
// no account asked for. The picker's "+ new profile" is not checked: its
// account is one config.json names, in whatever form it has there.
func checkAccount(account string) error {
	if account == "" {
		return nil
	}
	local, domain, _ := strings.Cut(account, "@")
	blank := strings.ContainsFunc(account, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) })
	if local == "" || domain == "" || strings.Contains(domain, "@") || blank || strings.HasPrefix(account, "-") {
		return usage.Errorf("%q is not an email address (--account EMAIL)", account)
	}
	return nil
}

// createProfile makes ~/.claude-<name> and runs Claude's own login in it,
// with env (without a parent session's config: launch.StripInherited). No
// credentials are copied from anywhere.
// It gives the profile the setup named setup: the files and links before
// the login, so that a failure leaves the least behind, and the MCP servers
// and plugins after it. errSetupIncomplete in the error means the profile
// was made and logged in, and part of its setup failed: `apply` retries it.
func createProfile(d Deps, w *world, env map[string]string, name, account, setup string) error {
	if err := checkNewProfile(w, name); err != nil {
		return err
	}
	// The whole setup is worked out before anything is made.
	e, err := w.resolveSetup(setup)
	if err != nil {
		return err
	}
	claude, err := launch.ResolveClaude(w.cfg.ClaudePath, env["PATH"], w.home, d.Self)
	if err != nil {
		return err
	}
	dir, err := profile.Create(w.home, name)
	if err != nil {
		return err
	}
	finish := fmt.Sprintf("log it in with CLAUDE_CONFIG_DIR=%s claude auth login, then finish its setup with %s apply --setup %s %s", dir, toolName, setup, name)
	// takeBack removes what was made, and says what is left. When Claude
	// has put files of its own there, everything stays, the setup's files
	// too: the profile is then one login and one apply from finished.
	takeBack := func() string {
		if onlyApplied(dir, e) {
			removeApplied(dir, e)
			if os.Remove(dir) == nil {
				return "removed " + dir
			}
		}
		return dir + " is left as it is: " + finish
	}
	if _, err := setups.ApplyFiles(e, dir, false); err != nil {
		return fmt.Errorf("setup %s for profile %s: %w (%s)", setup, name, err, takeBack())
	}
	argv := []string{claude, "auth", "login", "--claudeai"}
	if account != "" {
		argv = append(argv, "--email", account)
	}
	env = maps.Clone(env)
	env["CLAUDE_CONFIG_DIR"] = dir
	fmt.Fprintf(d.Stderr, "Logging in profile %s (%s)...\n", name, dir)
	if err := d.Run(argv, launch.EnvList(env), d.Stdin, d.Stdout, d.Stderr); err != nil {
		return fmt.Errorf("login for profile %s failed: %w (%s)", name, err, takeBack())
	}
	got, note := profile.ReadAccount(filepath.Join(dir, ".claude.json"))
	switch {
	case got == "":
		if note != "" {
			note = " (" + note + ")"
		}
		return fmt.Errorf("profile %s is still not logged in after the login%s; %s is left as it is: %s", name, note, dir, finish)
	case account != "" && !strings.EqualFold(got, account):
		warn(d, "profile %s logged in as %s, not %s", name, got, account)
	default:
		fmt.Fprintf(d.Stderr, "Profile %s is logged in as %s.\n", name, got)
	}
	// Recorded before the rest, so that doctor reports whatever of it
	// fails.
	path := config.Path(d.Env, w.home)
	if err := config.SetProfileSetup(path, w.home, name, setup); err != nil {
		return fmt.Errorf("%w: profile %s is made and logged in, but its setup %s could not be recorded (%v), and its MCP servers and plugins were not added; when the cause is mended, run: %s apply --setup %s %s",
			errSetupIncomplete, name, setup, err, toolName, setup, name)
	}
	fmt.Fprintf(d.Stderr, "Giving profile %s the setup %s:\n", name, setup)
	res, err := applySetup(d, w, setups.Dir{Path: dir, GlobalJSON: filepath.Join(dir, ".claude.json")}, e, false)
	if err != nil {
		return fmt.Errorf("%w: profile %s is made and logged in, but its setup %s is not finished: %v; when the cause is mended, run: %s apply %s",
			errSetupIncomplete, name, setup, err, toolName, name)
	}
	if w.cfg, err = config.Load(path, w.home); err != nil {
		return err
	}
	if w.profiles, err = profile.Discover(w.home, w.cfg); err != nil {
		return err
	}
	if len(res.failures) > 0 {
		for _, f := range res.failures {
			fmt.Fprintf(d.Stderr, "  FAILED: %s\n", term.Printable(f))
		}
		return fmt.Errorf("%w: profile %s is made and logged in, but %s of its setup %s failed; when the cause is mended, run: %s apply %s",
			errSetupIncomplete, name, countOf(len(res.failures), "step"), setup, toolName, name)
	}
	return nil
}

// errSetupIncomplete marks a profile that was made, with part of its setup
// failed.
var errSetupIncomplete = errors.New("setup not finished")

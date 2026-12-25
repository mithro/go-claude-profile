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
	"time"
	"unicode"

	"github.com/mithro/go-claude-profile/internal/config"
	"github.com/mithro/go-claude-profile/internal/configs"
	"github.com/mithro/go-claude-profile/internal/launch"
	"github.com/mithro/go-claude-profile/internal/managed"
	"github.com/mithro/go-claude-profile/internal/menu"
	"github.com/mithro/go-claude-profile/internal/profile"
	"github.com/mithro/go-claude-profile/internal/resume"
	"github.com/mithro/go-claude-profile/internal/setup"
	"github.com/mithro/go-claude-profile/internal/slice"
	"github.com/mithro/go-claude-profile/internal/term"
	"github.com/mithro/go-claude-profile/internal/tmpdir"
	"github.com/mithro/go-claude-profile/internal/tui"
	"github.com/mithro/go-claude-profile/internal/usage"
)

func init() {
	register(command{"run", "launch Claude: run [--profile P] [--] [claude args]", cmdRun})
	register(command{"new", "create a profile and log it in: new [--account EMAIL] [--config NAME] NAME", cmdNew})
}

type launchOpts struct {
	profile string // run --profile, or the XXX of a launcher named claude-XXX
	// named: the profile is the launcher's own name (claude-XXX). The
	// arguments are then Claude's alone: a session they resume is not
	// looked for in the profiles. Nor is the launch remembered
	// (remembers).
	named  bool
	bare   bool   // claude-profile with no command: always ask, ignoring CLAUDE_PROFILE
	window string // run --window: "", here or new
	dir    string // the directory to start in; "" for the current one
	args   []string
}

// launcherPrefix starts the name of a launcher that names its profile:
// claude-XXX is the profile XXX.
const launcherPrefix = "claude-"

// runLauncher is the program under any name but its own. Every argument is
// Claude's. Under claude-XXX the profile is XXX, made first from the config
// XXX when there is no such profile (makeNamedProfile); under any other
// name (claude, cc) it is worked out: selectProfile.
func runLauncher(name string, args []string, d Deps) int {
	xxx, named := strings.CutPrefix(name, launcherPrefix)
	if !named {
		return launchClaude(d, launchOpts{args: args})
	}
	// claude-chrome is the other program of this package, and a release's
	// file of it is claude-chrome-linux-amd64: this one under such a name
	// (a link or a copy made by hand) is not it, and a profile called
	// chrome or chrome-… is not what whoever typed it meant.
	if setup.IsChromeName(name) {
		msg := fmt.Sprintf("this is %s run as %s: claude-chrome is another program, and a name of its is not a launcher's", toolName, term.Printable(name))
		// run --profile is suggested only for a name a profile can have
		// (not chrome-Old).
		if config.ValidProfileName(xxx) == nil {
			msg += fmt.Sprintf(". For a profile called %s use %s run --profile %s", xxx, toolName, xxx)
		}
		return fail(d, usage.Errorf("%s", msg))
	}
	if err := config.ValidProfileName(xxx); err != nil {
		return fail(d, usage.Errorf("run as %s, which names no profile: %v (a launcher is named claude-PROFILE; under a name that does not start with %s the profile is worked out)", term.Printable(name), err, launcherPrefix))
	}
	w, err := load(d)
	if err != nil {
		return fail(d, err)
	}
	// XXX in either spelling of an address (config.SameName).
	p, ok := profile.Find(w.profiles, xxx)
	switch {
	case !ok && len(profile.Matches(w.profiles, xxx)) > 1:
		_, err := w.lookup(xxx)
		return fail(d, err)
	case !ok:
		if err := makeNamedProfile(d, w, name, xxx, args); err != nil {
			return fail(d, err)
		}
		p, _ = profile.Find(w.profiles, xxx)
	case p.Twin != "":
		return fail(d, w.twinError(p))
	}
	if tmpl, isConfig := w.cfg.ConfigNamed(xxx); ok && isConfig && !p.Reserved() && p.Note == "" && w.cfg.ProfileConf(xxx).Config == "" {
		// The account is the one new asked the login for, unless new was
		// given one (--account, the picker's group), which is not recorded:
		// profiles.<name>.account under either spelling of the name.
		account := cmp.Or(w.cfg.ProfileConf(xxx).Account, tmpl.Account)
		configName := w.cfg.ConfigKey(xxx) // as the configuration spells it
		if p.Account == "" {
			// What making it leaves when the login fails after Claude
			// wrote its own files: a profile nobody is logged in to, with
			// the config's files and no config recorded. It is started all
			// the same, and whoever started it is told what new told them.
			// A .claude.json that cannot be read (Note) says nothing of a
			// login either way: doctor says why. Only oauthAccount is
			// read, so a profile that authenticates another way (an API
			// key) looks the same: recording its config stops the warning.
			warn(d, "profile %s looks unfinished (it is not logged in, and no config is recorded for it): %s (which records profiles.%s.config in config.local.json; recording it there by hand also stops this warning)",
				p.Name, howToFinish(p.Dir, configName, p.Name, account), p.Name)
		} else if wrong := wrongLogin(p, account); wrong != "" {
			// What new leaves when the logout after a login into the
			// wrong account did not work.
			warn(d, "%s, and no config is recorded for it: %s", wrong, howToRelogin(p.Dir, configName, p.Name, account))
		}
	}
	return launchIn(d, w, launchOpts{profile: cmp.Or(p.Name, xxx), named: true, args: args})
}

// makeNamedProfile makes the profile a launcher named claude-XXX is for,
// when there is none: from the config XXX, as claude-profile new XXX does
// (createProfile, which logs it in), and only for someone at a terminal,
// who is told first. Anywhere else, and when there is no config XXX
// either, it is a usage error and nothing is made; so it is for a launch
// that only prints Claude's help or version (args), which is no reason to
// log anyone in. After it w holds the new profile.
func makeNamedProfile(d Deps, w *world, launcher, name string, args []string) error {
	if w.cfg.Ignores(name) {
		return usage.Errorf("run as %s: profile %q is in ignore_profiles", launcher, name)
	}
	if _, ok := w.cfg.ConfigNamed(name); !ok {
		names := strings.Join(profileNames(usableProfiles(w.profiles)), ", ")
		if names == "" {
			names = "none yet"
		}
		return usage.Errorf("run as %s: no profile %s and no config %s (profiles: %s; configs: %s). Make the profile with %s new %s",
			launcher, name, name, names, strings.Join(w.cfg.ConfigNames(), ", "), toolName, name)
	}
	// What new would refuse is refused before anyone is told that a
	// profile is being made: default, which names ~/.claude, and a
	// directory that is in the way.
	if err := checkNewProfile(w, name); err != nil {
		return usage.Errorf("run as %s: no profile %s, and none can be made from the config %s: %v", launcher, name, name, err)
	}
	if asksHelpOrVersion(args) {
		return usage.Errorf("run as %s: no profile %s, and a help or version request makes none: make it with %s new %s",
			launcher, name, toolName, name)
	}
	// The picker's rule for someone being there to ask: the login that
	// follows is theirs to do. And it is done on this program's own
	// output: where that is a pipe or a file ($(claude-XXX -p …)), the
	// login's address would go into what was meant to hold Claude's
	// answer.
	tty, why := pickerTerminal(d)
	if tty != nil {
		tty.Close()
		switch {
		case !d.StdoutTTY():
			why = "stdout is not a terminal"
		case !d.StderrTTY():
			why = "stderr is not a terminal"
		}
	}
	if why != "" {
		return usage.Errorf("run as %s: no profile %s. It is made from the config %s only at a terminal (%s): make it with %s new %s",
			launcher, name, name, why, toolName, name)
	}
	fmt.Fprintf(d.Stderr, "%s: no profile %s: making it from the config %s, as %s new %s does\n", toolName, name, w.cfg.ConfigKey(name), toolName, name)
	return createProfile(d, w, name, "", "")
}

func cmdRun(args []string, d Deps) int {
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	fs.SetOutput(d.Stderr)
	prof := fs.String("profile", "", "profile to launch in")
	window := fs.String("window", "", "where to start: here (the default) or new, a new tmux window")
	if code, ok := parseFlags(fs, args); !ok {
		return code
	}
	if err := validWindow(*window); err != nil {
		return fail(d, err)
	}
	return launchClaude(d, launchOpts{profile: *prof, window: *window, args: fs.Args()})
}

func launchClaude(d Deps, o launchOpts) int {
	w, err := load(d)
	if err != nil {
		return fail(d, err)
	}
	return launchIn(d, w, o)
}

// launchIn is the launch itself, in the world w: every launch comes
// through here.
func launchIn(d Deps, w *world, o launchOpts) int {
	sel, err := selectProfile(d, w, o)
	if errors.Is(err, errPickerQuit) {
		return exitFail // said by the status alone: quitting is no error to print
	}
	if err != nil {
		return fail(d, err)
	}
	if sel.instead != nil {
		return sel.instead()
	}
	// The environment is passed on as it is: launch.Build sets what says
	// which profile the session is in, and nothing else.
	env := d.Env
	p, err := w.lookup(sel.profile)
	if err != nil {
		return fail(d, err)
	}
	// Every launch comes through here: whatever chose the profile, nothing
	// is started in Claude Desktop's.
	if p.Reserved() {
		return fail(d, w.reserved(p, "starts nothing"))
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
	plan, err := launch.Build(launch.Request{
		Env: env, Profile: p, Args: sel.args,
		Claude: claude, SystemdRun: systemdRun, TmpDir: w.cfg.TmpDir,
		Limits:  w.cfg.SessionLimitsFor(p.Name),
		Chromes: w.cfg.ProfileChromes(p.Name),
	})
	if err != nil {
		return fail(d, err)
	}
	// What Enter, Enter in the picker repeats is remembered only once
	// nothing is left that can refuse the launch: a profile that cannot
	// start must not be where the picker next starts. The path does not
	// depend on the directory, which is changed before it is written: a
	// relative XDG_STATE_HOME is ignored (menu.StatePath).
	window, dir := cmp.Or(sel.window, o.window), cmp.Or(sel.dir, o.dir)
	// Launchers started together (a script opening tmux windows) each
	// add to what the others wrote: recordChoice.
	remember := func() {
		if remembers(d, o, sel) {
			recordChoice(d, w, sel.remember, sel.did, sel.windowChoice)
		}
	}
	if window == windowNew {
		// The launch above was built only to check it: the new window
		// builds its own, from tmux's environment, and can still refuse
		// it (the directory, the temp directory, the slice units). So
		// the launch is not remembered here: the run in the window is at
		// a terminal (the window's own pane) and remembers it there after
		// its own checks. Where the
		// picker's Tab switch stood is not that run's to know: it is
		// recorded here.
		var before func()
		if sel.windowChoice != "" {
			before = func() { recordChoice(d, w, "", "", sel.windowChoice) }
		}
		return launchInWindow(d, p.Name, dir, sel.args, before)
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

// remembers reports whether the launch is one that what was used last
// records (the names design, section 3): it was run as claude-profile or
// as a name that works the profile out (claude), never as claude-XXX
// (o.named); it reads the profile, which a help or version request does
// not; it was typed at a terminal (atTerminal); and it chose a profile
// (the picker's actions that start nothing have no key). How the profile
// was chosen does not matter.
func remembers(d Deps, o launchOpts, sel selection) bool {
	return !o.named && sel.remember != "" && !asksHelpOrVersion(o.args) && atTerminal(d)
}

// recordChoice records a choice (menu.State.Remember: last, did, window,
// "" for what is not changed) for the machine and for this terminal
// (terminalPlace), and drops the records of terminals that are gone.
// The lock on the file (menu.UpdateState) lets launchers started together
// each add to what the others wrote. A failure is a warning: the launch
// goes on.
func recordChoice(d Deps, w *world, last, did, window string) {
	place := terminalPlace(d)
	err := menu.UpdateState(menu.StatePath(d.Env, w.home), func(st *menu.State) {
		st.Remember(place, time.Now(), last, did, window)
		st.Prune(placeGone(d.ProcRoot), menu.MaxTerminals)
	})
	if err != nil {
		warn(d, "could not remember the choice: %v", err)
	}
}

// recordProfile records the profile name as used last, for the machine and
// for this terminal, after a command that made it (new: did is new, as for
// the picker's "+ new"), changed it (apply) or opened its settings
// (settings): did "" leaves what was last done in it as it was. Only at a
// terminal (atTerminal), as for a launch. The coordinating session's call
// on the owner's "What ever makes the most sense" (names design, section
// 3): these commands change or create the profile named, so the next
// claude there starts on it.
func recordProfile(d Deps, w *world, name, did string) {
	if p, ok := profile.Find(w.profiles, name); ok {
		name = p.Name // as it is on disk, in either spelling
	}
	if atTerminal(d) {
		recordChoice(d, w, menu.Item{Kind: menu.KindProfile, Profile: name}.Key(), did, "")
	}
}

// lastSeen is what was used last, as this terminal sees it: its own
// record, else the machine's (menu.State.At).
//
// A profile's key names it as it is on disk now: one remembered under the
// other spelling of an address (config.SameName) is the same profile.
func lastSeen(d Deps, w *world) menu.Seen {
	st := menu.LoadState(menu.StatePath(d.Env, w.home)).At(terminalPlace(d))
	onDisk := func(key string) string {
		if name, ok := strings.CutPrefix(key, "profile:"); ok {
			if p, found := profile.Find(w.profiles, name); found {
				return "profile:" + p.Name
			}
		}
		return key
	}
	st.Last = onDisk(st.Last)
	if st.Did != nil {
		did := make(map[string]string, len(st.Did))
		for k, v := range st.Did {
			if k2 := onDisk(k); k2 == k || st.Did[k2] == "" {
				did[k2] = v
			}
		}
		st.Did = did
	}
	return st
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

// selection is what a launch runs: the profile, the arguments for Claude,
// and the key of the picker's row to remember once nothing can refuse the
// launch ("" for a launch that chose no profile: a help or version
// request with nothing naming one). Whether it is remembered is
// remembers's to say.
type selection struct {
	profile  string
	args     []string
	remember string
	// From the picker: what was done there (a new session or a resume),
	// where to start it, where its Tab switch stood, and the directory to
	// start it in.
	did, window, windowChoice, dir string
	// instead, if set, is run in place of a launch (going to a session's
	// tmux window, opening a profile's settings).
	instead func() int
}

// selectProfile applies the spec's order: run --profile or the profile a
// launcher is named after (claude-XXX), the profile owning a --resume
// session, an inherited CLAUDE_PROFILE, then the picker. Bare
// claude-profile goes straight to the picker. A launch that only prints
// Claude's help or version asks nothing: profileForHelp.
func selectProfile(d Deps, w *world, o launchOpts) (selection, error) {
	if o.bare {
		return chooseInteractively(d, w, o, "")
	}
	sel, note, err := selectNonInteractive(d, w, o)
	if err != nil || sel.profile != "" {
		return sel, err
	}
	if asksHelpOrVersion(o.args) {
		if p, ok := profileForHelp(d, w); ok {
			// Nothing to remember: no profile was chosen, and the
			// request does not read one (remembers).
			return selection{profile: p, args: o.args}, nil
		}
	}
	return chooseInteractively(d, w, o, note)
}

// asksHelpOrVersion reports whether the arguments make Claude print its
// help or its version and stop: --help, -h, --version or -v (Claude Code's
// own spellings) before any --. Such a launch does not read the profile.
// One of them given as another option's value is taken for a request too.
func asksHelpOrVersion(args []string) bool {
	for _, a := range args {
		switch a {
		case "--":
			return false
		case "--help", "-h", "--version", "-v":
			return true
		}
	}
	return false
}

// profileForHelp is the profile a help or version request runs in when
// nothing says which: the answer is the same in every profile, so nobody
// is asked. It is the profile used last, when there is one that can still
// be started in, else the first that can: the default profile is Claude
// Desktop's, and nothing is started there. What was used last is this
// terminal's, else the machine's, as the picker reads it (lastSeen); it
// is read and not changed.
func profileForHelp(d Deps, w *world) (string, bool) {
	usable := usableProfiles(w.profiles)
	if len(usable) == 0 {
		return "", false
	}
	last := lastSeen(d, w).Last
	for _, p := range usable {
		if (menu.Item{Kind: menu.KindProfile, Profile: p.Name}).Key() == last {
			return p.Name, true
		}
	}
	return usable[0].Name, true
}

// selectNonInteractive is selectProfile without the picker: a selection, or
// one with no profile and a note to show in the picker when the picker must
// choose.
func selectNonInteractive(d Deps, w *world, o launchOpts) (_ selection, note string, err error) {
	profName := o.profile
	// What the picker would remember of the same choice: the row, and
	// whether a session was resumed in it.
	chosen := func(p string) (selection, string, error) {
		item, did := menu.Item{Kind: menu.KindProfile, Profile: p}, tui.DoNew
		if _, resuming := resume.Value(o.args); resuming {
			did = tui.DoResume
		}
		return selection{profile: p, args: o.args, remember: item.Key(), did: did}, "", nil
	}
	if profName != "" {
		p, err := w.lookup(profName)
		if err != nil {
			return selection{}, "", err
		}
		if p.Reserved() {
			return selection{}, "", w.reserved(p, "starts nothing")
		}
		profName = p.Name // either spelling: the name on disk is the one recorded
	}
	v, resuming := resume.Value(o.args)
	if o.named {
		// claude-XXX is the profile XXX whatever the arguments say: a
		// session that another profile holds is Claude's to report.
		return chosen(profName)
	}
	if !resuming {
		if profName != "" {
			return chosen(profName)
		}
		if inherited := d.Env["CLAUDE_PROFILE"]; inherited != "" {
			// The profile of the session this is run from. Launched in
			// at a terminal, it is remembered as any other launch is
			// (remembers): the next claude there lands in it too.
			switch p, ok := profile.Find(w.profiles, inherited); {
			case ok && !p.Reserved():
				return chosen(p.Name)
			case ok:
				return selection{}, fmt.Sprintf("The inherited CLAUDE_PROFILE=%s is not used: that profile is %s.", inherited, profile.ReservedNote), nil
			default:
				// The value is whatever the environment held. A reserved
				// name says why, as noProfile does: it may be a profile's
				// from before the name was reserved. Any other invalid
				// value is only said to be none: the picker shows this
				// note on one line.
				why := ""
				var r *config.ReservedError
				if errors.As(config.ValidProfileName(inherited), &r) {
					why = " (" + r.Error() + ")"
				}
				return selection{}, fmt.Sprintf("The inherited CLAUDE_PROFILE=%s is not used: there is no such profile%s.", term.Printable(inherited), why), nil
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
		return chosen(profName)
	case len(owners) == 1:
		return chosen(owners[0])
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
func chooseInteractively(d Deps, w *world, o launchOpts, note string) (selection, error) {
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
	return pick(d, w, o, note, tty)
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
	configName := fs.String("config", "", "the config the profile is given: clean, or one of the configuration's (without it: the config named NAME, clean included, else the one named after its account, else default_config)")
	if code, ok := parseFlags(fs, args); !ok {
		return code
	}
	rest := fs.Args()
	if len(rest) < 1 {
		return fail(d, usage.Errorf("usage: %s new [--account EMAIL] [--config NAME] NAME", toolName))
	}
	name := rest[0]
	if code, ok := parseFlags(fs, rest[1:]); !ok {
		return code
	}
	if fs.NArg() != 0 {
		return fail(d, usage.Errorf("usage: %s new [--account EMAIL] [--config NAME] NAME", toolName))
	}
	w, err := load(d)
	if err != nil {
		return fail(d, err)
	}
	// The picker's "+ new profile" is not checked: its account is one
	// the configuration names, in whatever form it has there.
	if *account != "" && !config.ValidAddress(*account) {
		return fail(d, usage.Errorf("%q is not an email address (--account EMAIL)", *account))
	}
	if err := createProfile(d, w, name, *account, *configName); err != nil {
		return fail(d, err)
	}
	recordProfile(d, w, name, tui.DoNew)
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
	if p, ok := profile.Find(w.profiles, name); ok {
		if p.Name != name {
			return usage.Errorf("profile %q already exists as %s (%s), the other spelling of the same name", name, p.Name, w.tilde(p.Dir))
		}
		return usage.Errorf("profile %q already exists", name)
	}
	if other := profile.OtherSpellingDir(w.home, name); other != "" {
		return usage.Errorf("profile %q already exists as %s, the other spelling of the same name: remove it if nothing in it is to be kept, then run %s new %s",
			name, w.tilde(other), toolName, name)
	}
	if w.cfg.Ignores(name) {
		return usage.Errorf("profile %q is in ignore_profiles", name)
	}
	dir := filepath.Join(w.home, ".claude-"+name)
	if _, err := os.Lstat(dir); err == nil {
		// Not a profile, or it would have been found: it has neither
		// .claude.json nor .credentials.json. A new that was interrupted
		// during the login (Ctrl-C) leaves one, holding only the config's
		// files. Nothing takes it over.
		return usage.Errorf("%s already exists and is not a profile (a %s new that was interrupted during the login leaves such a directory): remove it if nothing in it is to be kept, then run %s new %s",
			dir, toolName, toolName, name)
	}
	return nil
}

// createProfile makes ~/.claude-<name> and runs Claude's own login in it.
// No credentials are copied from anywhere.
// It gives the profile the config named configName: the files and links
// before the login, so that a failure leaves the least behind, and the MCP
// servers and plugins after it. With no configName it is the config that
// has the profile's name (clean too), else the one that has its account's
// address, else default_config (config.StartingConfig); with none of them
// it is a usage error. With no account the login is asked for the one the
// configuration already gives the profile (profiles.<name>.account), else
// for the config's, which is then recorded as the profile's. A login into
// another account than the one asked for is an error: wrongAccount.
// errConfigIncomplete in the error means the profile was
// made and logged in, and part of its config failed: `apply` retries it.
func createProfile(d Deps, w *world, name, account, configName string) error {
	if err := checkNewProfile(w, name); err != nil {
		return err
	}
	if configName == "" {
		// The built-in config counts, as in the picker's chooser: clean
		// is the config of a profile called clean. The account is the one
		// the login is to be for, as it is known before the config is
		// read: --account, else profiles.<name>.account.
		configName = w.cfg.StartingConfig(name, cmp.Or(account, w.cfg.ProfileConf(name).Account))
	}
	if configName == "" {
		return usage.Errorf("no config for profile %s: name one with --config (configs: %s), or set default_config", name, strings.Join(w.cfg.ConfigNames(), ", "))
	}
	// Either spelling of a config's name: recorded as the configuration has
	// it.
	configName = w.cfg.ConfigKey(configName)
	// The whole config is worked out before anything is made.
	e, err := w.resolveFor(name, configName)
	if err != nil {
		return err
	}
	// So is what only applying it to a profile would find wrong.
	dir := filepath.Join(w.home, ".claude-"+name)
	if _, err := e.ForProfile(configs.Dir{Path: dir, GlobalJSON: filepath.Join(dir, ".claude.json")}, nil); err != nil {
		return fmt.Errorf("profile %s: %w", name, err)
	}
	// record is the account to write down as the profile's: the config's,
	// and not one the caller asked for. The one the configuration gives
	// the profile comes before the config's (it is what doctor compares
	// the login with) and is written down already.
	record := ""
	if account == "" {
		account = w.cfg.ProfileConf(name).Account
	}
	if account == "" {
		tmpl, _ := w.cfg.ConfigNamed(configName)
		account, record = tmpl.Account, tmpl.Account
	}
	claude, err := launch.ResolveClaude(w.cfg.ClaudePath, d.Env["PATH"], w.home, d.Self)
	if err != nil {
		return err
	}
	if dir, err = profile.Create(w.home, name); err != nil {
		return err
	}
	finish := howToFinish(dir, configName, name, account)
	// takeBack removes what was made, and says what is left. When Claude
	// has put files of its own there, everything stays, the config's files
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
	if _, err := configs.ApplyFiles(e, dir, false); err != nil {
		return fmt.Errorf("config %s for profile %s: %w (%s)", configName, name, err, takeBack())
	}
	argv := []string{claude, "auth", "login", "--claudeai"}
	if account != "" {
		argv = append(argv, "--email", account)
	}
	env := maps.Clone(d.Env)
	env["CLAUDE_CONFIG_DIR"] = dir
	fmt.Fprint(d.Stderr, loginLine(name, dir, account))
	if err := runLogin(d, argv, launch.EnvList(env)); err != nil {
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
		return wrongAccount(d, claude, env, name, dir, got, account, finish)
	default:
		fmt.Fprintf(d.Stderr, "Profile %s is logged in as %s.\n", name, got)
	}
	// Recorded before the rest, so that doctor reports whatever of it
	// fails.
	path := config.Path(d.Env, w.home)
	if err := config.RecordNewProfile(path, w.home, name, configName, record); err != nil {
		return fmt.Errorf("%w: profile %s is made and logged in, but its config %s could not be recorded (%v), and its MCP servers and plugins were not added; when the cause is mended, run: %s apply --config %s %s",
			errConfigIncomplete, name, configName, err, toolName, configName, name)
	}
	fmt.Fprintf(d.Stderr, "Giving profile %s the config %s:\n", name, configName)
	res, err := applyConfig(d, w, configs.Dir{Path: dir, GlobalJSON: filepath.Join(dir, ".claude.json")}, e, false)
	if err != nil {
		return fmt.Errorf("%w: profile %s is made and logged in, but its config %s is not finished: %v; when the cause is mended, run: %s apply %s",
			errConfigIncomplete, name, configName, err, toolName, name)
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
		return fmt.Errorf("%w: profile %s is made and logged in, but %s of its config %s failed; when the cause is mended, run: %s apply %s",
			errConfigIncomplete, name, countOf(len(res.failures), "step"), configName, toolName, name)
	}
	return nil
}

// wrongAccount is the end of a new whose login went to another account than
// the one expected (the owner, 8 December 2026: "After completing a login
// for a profile, the tool should validate it actually logged into the right
// account."). Nothing after the login is done: no config.local.json record, no
// MCP servers or plugins, no session. The login is undone with Claude's own
// logout, in the same directory; the directory stays, as after any login
// that wrote Claude's files, and the error says what finishes it.
func wrongAccount(d Deps, claude string, env map[string]string, name, dir, got, account, finish string) error {
	what := fmt.Sprintf("profile %s logged in as %s, not %s, the account it is for", name, term.Printable(got), account)
	kept := "nothing is recorded in config.local.json and its config's MCP servers and plugins are not added"
	failed := func(why string) error {
		return fmt.Errorf("%s: %s, but logging it out %s: log it out yourself with CLAUDE_CONFIG_DIR=%s claude auth logout; %s is left as it is: %s",
			what, kept, why, dir, dir, finish)
	}
	// It runs outside the calling session, as Claude Code's other commands
	// that new runs (toolEnv); the login is the one that keeps the caller's
	// environment. Its output is no answer of the command's: it goes with
	// the login's messages, to stderr.
	if err := d.Run([]string{claude, "auth", "logout"}, toolEnv(env, dir), nil, d.Stderr, d.Stderr); err != nil {
		return failed(fmt.Sprintf("failed (%v)", err))
	}
	// A logout is taken at its word only when the login is gone.
	if still, _ := profile.ReadAccount(filepath.Join(dir, ".claude.json")); still != "" {
		return failed(fmt.Sprintf("did not take effect (it is still logged in as %s)", term.Printable(still)))
	}
	return fmt.Errorf("%s: it is logged out again, %s; %s is left as it is: %s", what, kept, dir, finish)
}

// howToRelogin says what puts right a profile made in dir, with no config
// recorded, that is logged in to another account than the one it is for.
func howToRelogin(dir, configName, name, account string) string {
	return fmt.Sprintf("log it out with CLAUDE_CONFIG_DIR=%s claude auth logout, then %s", dir, howToFinish(dir, configName, name, account))
}

// wrongLogin is the mismatch of a profile's login with the account it is
// for, "" when there is none (or nothing to compare).
func wrongLogin(p profile.Profile, account string) string {
	if p.Account == "" || account == "" || strings.EqualFold(p.Account, account) {
		return ""
	}
	return fmt.Sprintf("profile %s is logged in as %s, not %s, the account it is for", p.Name, term.Printable(p.Account), account)
}

// howToFinish says what finishes a profile that was made in dir and not
// logged in: new says it of the profile it leaves, and a launcher named
// after that profile says it again. account is the one the login is for,
// "" for none; configName is "" for a profile that is brought to its
// settings files with no config recorded.
func howToFinish(dir, configName, name, account string) string {
	apply := toolName + " apply "
	if configName != "" {
		apply += "--config " + configName + " "
	}
	login := "claude auth login"
	if account != "" {
		login += " --claudeai --email " + account
	}
	return fmt.Sprintf("log it in with CLAUDE_CONFIG_DIR=%s %s, then finish its config with %s%s", dir, login, apply, name)
}

// errConfigIncomplete marks a profile that was made, with part of its config
// failed.
var errConfigIncomplete = errors.New("config not finished")

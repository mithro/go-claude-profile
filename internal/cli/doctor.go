package cli

import (
	"cmp"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/mithro/go-claude-profile/internal/config"
	"github.com/mithro/go-claude-profile/internal/launch"
	"github.com/mithro/go-claude-profile/internal/managed"
	"github.com/mithro/go-claude-profile/internal/plugins"
	"github.com/mithro/go-claude-profile/internal/profile"
	"github.com/mithro/go-claude-profile/internal/sessions"
	"github.com/mithro/go-claude-profile/internal/setup"
	"github.com/mithro/go-claude-profile/internal/slice"
	"github.com/mithro/go-claude-profile/internal/term"
	"github.com/mithro/go-claude-profile/internal/usage"
)

func init() {
	register(command{"doctor", "check that launching will work", cmdDoctor})
}

func cmdDoctor(args []string, d Deps) int {
	fs := flag.NewFlagSet("doctor", flag.ContinueOnError)
	fs.SetOutput(d.Stderr)
	configsMode := fs.String("configs", "fail", "a profile that differs from its config: fail, warn or skip")
	if code, ok := parseFlags(fs, args); !ok {
		return code
	}
	if fs.NArg() != 0 {
		return fail(d, usage.Errorf("usage: %s doctor [--configs=fail|warn|skip]", toolName))
	}
	if !slices.Contains([]string{"fail", "warn", "skip"}, *configsMode) {
		return fail(d, usage.Errorf("--configs is fail, warn or skip, not %q", *configsMode))
	}
	d.oldFile = nil // a check of its own, below, says it
	w, err := load(d)
	var cerr configError
	switch {
	case errors.As(err, &cerr):
		// A configuration this binary cannot read is a failed check. An
		// unknown key means the file was written for a newer claude-profile,
		// or for an older one that had a key this one has not (the launch
		// presets and "setups": Upgrading in the README), or is a typo.
		fmt.Fprintf(d.Stdout, "FAIL  configuration: %v\n", err)
		if key, ok := config.UnknownField(err); ok {
			fmt.Fprintf(d.Stdout, "      the configuration uses a key this %s (%s) doesn't know (%q): "+
				"a newer %s's key, one an older version had (the README's Upgrading section says what replaced it), or a typo; "+
				"upgrade the package or fix the key\n", toolName, Version, key, toolName)
		}
		// A name reserved by a prefix was a valid key before the rule.
		if r := (*config.ReservedError)(nil); errors.As(cerr.cause, &r) && r.Prefix {
			fmt.Fprintf(d.Stdout, "      %q was allowed before every name that starts with %q was reserved: "+
				"the README's Upgrading section says how to rename it, or keep its directory under another name\n", r.Name, "profile")
		}
		return exitFail
	case err != nil:
		return fail(d, err)
	}
	failed := false
	check := func(name string, err error) {
		if err != nil {
			failed = true
			fmt.Fprintf(d.Stdout, "FAIL  %s: %v\n", name, err)
			return
		}
		fmt.Fprintf(d.Stdout, "ok    %s\n", name)
	}

	claude, err := launch.ResolveClaude(w.cfg.ClaudePath, d.Env["PATH"], w.home, d.Self)
	check("claude binary "+claude, err)
	limits := w.cfg.ConfiguredLimits()
	if line, bad := claudeCommand(d, w, limits); bad {
		check("claude command", errors.New(line))
	} else if line != "" {
		fmt.Fprintln(d.Stdout, line)
	}
	if path, err := d.LookPath("systemd-run"); err != nil {
		check("systemd-run --user", err)
	} else {
		check("systemd-run --user", d.Run([]string{path, "--user", "--scope", "--collect", "--quiet", "true"},
			launch.EnvList(d.Env), nil, d.Stdout, d.Stdout))
	}
	check("cgroup controllers delegated", checkControllers(d))
	check("temp directory "+w.cfg.TmpDir, d.CheckTmp(w.cfg.TmpDir, d.UID))
	check("slice units", checkSlices(d, w, limits))
	check("tmpfiles rule", checkTmpfilesRule(d, w))
	check("tmpfiles cleanup timer", checkTimer(d))
	doctorPluginsTimer(d, w)
	doctorFailedReinstalls(d, w)
	doctorPending(d, w)
	for _, p := range w.profiles {
		switch {
		case p.Twin != "":
			// "If both directories exist, that is an error doctor reports"
			// (the owner): nothing is launched in either until one goes.
			check("profile "+p.Name, fmt.Errorf("%s and %s are the same profile under the two spellings of its name: remove or merge one", w.tilde(p.Dir), w.tilde(p.Twin)))
		case p.Reserved():
			// Its login is Claude Desktop's business; it is only reported.
			fmt.Fprintf(d.Stdout, "note  profile %s (%s) is %s: nothing is started or changed in it\n", p.Name, cmp.Or(p.Account, "not logged in"), profile.ReservedNote)
		case p.Mismatch():
			check("profile "+p.Name, fmt.Errorf("logged in as %s, expected %s", p.Account, p.Expected))
		case p.Account == "":
			fmt.Fprintf(d.Stdout, "note  profile %s is not logged in %s\n", p.Name, p.Note)
		case profile.LoginLapsed(p.Dir):
			// The account outlives the login: .claude.json still names it
			// while .credentials.json holds empty tokens, and Claude Code
			// then starts with "Not logged in · run /login".
			check("profile "+p.Name+" ("+p.Account+")", fmt.Errorf("login expired: log in again with CLAUDE_CONFIG_DIR=%s claude auth login", w.tilde(p.Dir)))
		default:
			check("profile "+p.Name+" ("+p.Account+")", nil)
		}
	}
	// What was a profile before its name was reserved is not one now: said,
	// so that it is not silently missing, and not a failure.
	formers, err := profile.Formers(w.home, w.cfg, w.profiles)
	if err != nil {
		return fail(d, err)
	}
	for _, f := range formers {
		fmt.Fprintf(d.Stdout, "note  %s is not a profile: %v (the README's Upgrading section says how to rename it or keep it under another name)\n",
			w.tilde(f.Dir), f.Reason)
	}
	noteOldVersions(d, w)
	if old := w.cfg.OldFile; old != "" {
		check(old+" is no longer read", errors.New("move what it holds into config.local.json and settings files (see Configs in the README), then remove it"))
	}
	if doctorConfigs(d, w, *configsMode) {
		failed = true
	}
	for _, name := range w.cfg.ChromeNames() {
		c := w.cfg.Chromes[name]
		others := chromeOtherAccounts(w, name, c)
		var err error
		if len(others) > 0 && c.Purpose == "" {
			err = fmt.Errorf("its account is %s, but %s", c.Account, strings.Join(others, "; "))
		}
		check("chrome "+name+" ("+c.Account+")", err)
		if len(others) > 0 && c.Purpose != "" {
			// A purpose Chrome in a list names the purpose.
			fmt.Fprintf(d.Stdout, "note  chrome %s is the %s Chrome of %s, but %s: sessions of such a profile get their own account's %s Chrome, "+
				"which claude-chrome start adds when it is missing\n", name, c.Purpose, c.Account, strings.Join(others, "; "), c.Purpose)
		}
		if !knownAccount(w, c.Account) {
			fmt.Fprintf(d.Stdout, "warn  chrome %s: its account %s is neither in accounts nor logged in to any profile\n", name, c.Account)
		}
	}
	if failed {
		return exitFail
	}
	return exitOK
}

// chromeOtherAccounts are the profiles that list a Chrome and are of another
// account than it: the profile's configured account, else the one it is
// logged in to. A session can only use a browser signed in to its own
// account, so for an account Chrome this is a mistake; a purpose Chrome of
// another account stands for the profile's account's Chrome of that purpose.
func chromeOtherAccounts(w *world, name string, c config.Chrome) []string {
	var bad []string
	for _, pn := range slices.Sorted(maps.Keys(w.cfg.Profiles)) {
		pc := w.cfg.ProfileConf(pn)
		if !slices.Contains(pc.Chromes, name) {
			continue
		}
		acct := pc.Account
		if acct == "" {
			if p, ok := profile.Find(w.profiles, pn); ok {
				acct = p.Account
			}
		}
		if acct != "" && !strings.EqualFold(acct, c.Account) {
			bad = append(bad, fmt.Sprintf("profile %s is %s", pn, acct))
		}
	}
	return bad
}

func hasProfile(ps []profile.Profile, name string) bool {
	_, ok := profile.Find(ps, name)
	return ok
}

func checkControllers(d Deps) error {
	path := filepath.Join(d.CgroupRoot, "user.slice", fmt.Sprintf("user-%d.slice", d.UID),
		fmt.Sprintf("user@%d.service", d.UID), "cgroup.controllers")
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	have := strings.Fields(string(data))
	var missing []string
	for _, c := range []string{"cpu", "memory", "pids"} {
		if !slices.Contains(have, c) {
			missing = append(missing, c)
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("not delegated to the user manager: %s", strings.Join(missing, ", "))
	}
	return nil
}

// checkSlices compares the slice unit files with config.json. Profiles'
// slice_limits live only in those files, so while they are missing or
// stale the limits do not take effect, and the failure says so.
func checkSlices(d Deps, w *world, limits []string) error {
	res, err := managed.Sync(slice.UnitDir(d.Env, w.home), slice.Desired(w.profiles, w.cfg), true)
	if err != nil {
		return err
	}
	err = setupState(res)
	if err == nil || len(res.Foreign) > 0 {
		return err
	}
	if sl := affectedSliceLimits(res, sliceLimits(limits)); len(sl) > 0 {
		return fmt.Errorf("%w; until then %s do not take effect", err, strings.Join(sl, ", "))
	}
	return err
}

// sliceLimits maps each profile with slice_limits among ConfiguredLimits
// to its config key.
func sliceLimits(limits []string) map[string]string {
	out := map[string]string{}
	for _, l := range limits {
		if rest, ok := strings.CutSuffix(l, ".slice_limits"); ok {
			out[strings.TrimPrefix(rest, "profiles.")] = l
		}
	}
	return out
}

// affectedSliceLimits are the slice_limits (by config key, sorted) that a
// slice unit Sync would write shows not to be in effect: the profile's
// own claude-<p>.slice, or claude.slice above every profile's.
func affectedSliceLimits(res managed.Result, byProfile map[string]string) []string {
	written := map[string]bool{}
	for _, p := range res.Written {
		written[filepath.Base(p)] = true
	}
	var out []string
	for p, key := range byProfile {
		if written[slice.Top] || written[slice.UnitName(p)] {
			out = append(out, key)
		}
	}
	slices.Sort(out)
	return out
}

func checkTmpfilesRule(d Deps, w *world) error {
	res, err := managed.Sync(setup.TmpfilesDir(d.Env, w.home), tmpfilesRule(w), true)
	if err != nil {
		return err
	}
	return setupState(res)
}

// setupState turns a dry-run Sync of files setup install writes into a
// check: files that belong to the user, none of the files there (setup
// install never ran), or some missing or different (it ran for an older
// config or version).
func setupState(res managed.Result) error {
	const fix = "run " + toolName + " setup install"
	switch {
	case len(res.Foreign) > 0:
		return fmt.Errorf("not managed by %s: %s", toolName, strings.Join(res.Foreign, ", "))
	case !res.Changed():
		return nil
	case len(res.Unchanged) == 0 && len(res.Missing) == len(res.Written):
		return errors.New("not set up; " + fix)
	}
	var what []string
	for _, p := range res.Stale() {
		what = append(what, filepath.Base(p)+" differs")
	}
	for _, p := range res.Missing {
		what = append(what, filepath.Base(p)+" is missing")
	}
	return fmt.Errorf("out of date (%s); %s", strings.Join(what, ", "), fix)
}

// checkTimer checks that the timer applying the tmpfiles rule runs, and
// tells a timer setup install never enabled from one that is stopped.
func checkTimer(d Deps) error {
	env := launch.EnvList(d.Env)
	err := d.Run([]string{"systemctl", "--user", "is-active", "--quiet", tmpfilesTimer}, env, nil, d.Stdout, d.Stdout)
	if err == nil {
		return nil
	}
	enable := strings.Join(tmpfilesTimerEnable, " ")
	// is-active and is-enabled fail alike when there is no user manager to
	// ask (no login session, no XDG_RUNTIME_DIR): ask it something that
	// only fails then.
	probe := []string{"systemctl", "--user", "show-environment"}
	if perr := d.Run(probe, env, nil, io.Discard, d.Stdout); perr != nil {
		return fmt.Errorf("cannot reach the systemd user manager (%s: %v); check from a login session, "+
			"with XDG_RUNTIME_DIR set", strings.Join(probe, " "), perr)
	}
	if d.Run([]string{"systemctl", "--user", "is-enabled", "--quiet", tmpfilesTimer}, env, nil, d.Stdout, d.Stdout) != nil {
		return fmt.Errorf("not enabled; run %s setup install (or run: %s)", toolName, enable)
	}
	return fmt.Errorf("enabled but not active: %w (run: %s)", err, enable)
}

// doctorPluginsTimer checks the timer that runs plugins update: ok when it
// is installed as setup install writes it and active, else a note when a
// profile has plugins it would update (nothing else updates them while
// Claude Code's auto-updater is off). A note, not a failure: a launch
// works without it.
func doctorPluginsTimer(d Deps, w *world) {
	var err error
	if units, refused := pluginsUnits(d); refused != "" {
		err = errors.New(refused)
	} else {
		var res managed.Result
		res, err = managed.Sync(slice.UnitDir(d.Env, w.home), units, true)
		if err == nil {
			err = setupState(res)
		}
	}
	if err == nil {
		active := []string{"systemctl", "--user", "is-active", "--quiet", setup.PluginsUpdateTimer}
		if rerr := d.Run(active, launch.EnvList(d.Env), nil, io.Discard, io.Discard); rerr != nil {
			err = fmt.Errorf("%s is not active (%s: %v); if that is not your choice, run: systemctl --user enable --now %s",
				setup.PluginsUpdateTimer, strings.Join(active, " "), rerr, setup.PluginsUpdateTimer)
		}
	}
	if err == nil {
		fmt.Fprintf(d.Stdout, "ok    plugins update timer\n")
		return
	}
	var with []string
	for _, p := range usableProfiles(w.profiles) {
		if ins, _ := plugins.Installed(p.Dir); slices.ContainsFunc(ins, updatable) {
			with = append(with, p.Name)
		}
	}
	if len(with) == 0 {
		return
	}
	word := "profile"
	if len(with) > 1 {
		word = "profiles"
	}
	fmt.Fprintf(d.Stdout, "note  the plugins of %s %s are not updated by the timer: %v\n", word, strings.Join(with, ", "), err)
}

// doctorFailedReinstalls notes each plugin plugins update does not
// reinstall again because its reinstall failed, until the marketplace's
// copy changes: a note, since a launch works, and the plugin is as it was.
func doctorFailedReinstalls(d Deps, w *world) {
	mem, err := loadFailedReinstalls(w, true)
	if err != nil {
		fmt.Fprintf(d.Stdout, "note  plugins update: %v (it is ignored, and written anew by the next run)\n", err)
	}
	for _, dir := range slices.Sorted(maps.Keys(mem.byDir)) {
		name := dir
		for _, p := range w.profiles {
			if p.Dir == dir {
				name = p.Name
			}
		}
		for _, id := range slices.Sorted(maps.Keys(mem.byDir[dir])) {
			f := mem.byDir[dir][id]
			fmt.Fprintf(d.Stdout, "note  profile %s: plugin %s is not reinstalled until its marketplace's copy changes: reinstalling it failed at %s (%s)\n",
				name, id, f.At, term.Printable(f.Why))
		}
	}
}

// claudeCommand reports what running `claude` starts: the first claude
// on PATH, else where Claude Code installs itself (launch.FindClaude, as
// for the real claude, but without passing over claude-profile). A
// session started through anything but claude-profile gets no scope,
// limits or temp dir. That is a warning, or a failure (bad) when
// config.json sets limits, which then do not take effect. With no claude
// anywhere there is nothing to say.
func claudeCommand(d Deps, w *world, limits []string) (line string, bad bool) {
	cmd, isProfile := userClaude(d, w)
	switch {
	case cmd == "":
		return "", false
	case isProfile:
		return fmt.Sprintf("ok    claude command %s is %s", cmd, toolName), false
	}
	msg := fmt.Sprintf("%s is not %s, so sessions started as claude get no scope, limits or temp dir", cmd, toolName)
	if len(limits) > 0 {
		msg += fmt.Sprintf(", and %s do not take effect for them", strings.Join(limits, ", "))
	}
	if onPath(d.Env["PATH"], filepath.Dir(cmd)) {
		msg += fmt.Sprintf("; to fix, put a symlink named claude to %s in a directory ahead of %s on PATH",
			d.Self, filepath.Dir(cmd))
	} else {
		msg += fmt.Sprintf("; it is not on this PATH, but where Claude Code installs itself; to fix, "+
			"put a symlink named claude to %s in a directory on PATH, ahead of %s where a login shell's PATH has it",
			d.Self, filepath.Dir(cmd))
	}
	msg += fmt.Sprintf(", or start sessions with %[1]s (the profile picker), %[1]s run", toolName)
	if len(limits) > 0 {
		return msg, true
	}
	return "warn  claude command: " + msg, false
}

// userClaude is what running `claude` starts, "" if nothing, and whether
// that is claude-profile (launch.IsSelf: by path, hard link or name; a
// copy under another name is not recognised). Relative PATH entries are
// passed over, as FindClaude and exec.LookPath do: a shell would search
// them against its working directory, which doctor cannot know.
func userClaude(d Deps, w *world) (cmd string, isProfile bool) {
	cmd, err := launch.FindClaude(d.Env["PATH"], w.home, launch.IsExecutable, nil)
	if err != nil {
		return "", false
	}
	r, err := filepath.EvalSymlinks(cmd)
	return cmd, err == nil && launch.IsSelf(d.Self)(r)
}

// onPath says whether dir is one of pathEnv's entries.
func onPath(pathEnv, dir string) bool {
	return slices.ContainsFunc(filepath.SplitList(pathEnv), func(e string) bool {
		return filepath.Clean(e) == filepath.Clean(dir)
	})
}

// warnLimitsWithoutEffect warns, for list, about limits config.json sets
// that cannot take effect: slice_limits while the slice units are not
// installed as config.json wants, and every limit when claude is not
// claude-profile. It reads files only; doctor runs the full checks.
func warnLimitsWithoutEffect(d Deps, w *world) {
	limits := w.cfg.ConfiguredLimits()
	if len(limits) == 0 {
		return
	}
	if byProfile := sliceLimits(limits); len(byProfile) > 0 {
		res, err := managed.Sync(slice.UnitDir(d.Env, w.home), slice.Desired(w.profiles, w.cfg), true)
		switch {
		case err != nil:
			warn(d, "cannot check the slice units: %v", err)
		case len(res.Foreign) == 0:
			if sl := affectedSliceLimits(res, byProfile); len(sl) > 0 {
				warn(d, "%s do not take effect: the slice units are %v", strings.Join(sl, ", "), setupState(res))
			}
		}
	}
	if cmd, isProfile := userClaude(d, w); cmd != "" && !isProfile {
		warn(d, "%s do not take effect for sessions started as claude: %s is not %s (see %s doctor)",
			strings.Join(limits, ", "), cmd, toolName, toolName)
	}
}

// knownAccount reports whether email is in accounts or logged in to a profile.
func knownAccount(w *world, email string) bool {
	match := func(a string) bool { return strings.EqualFold(strings.TrimSpace(a), email) }
	return slices.ContainsFunc(w.cfg.AccountEmails(), match) ||
		slices.ContainsFunc(w.profiles, func(p profile.Profile) bool { return match(p.Account) })
}

// noteOldVersions lists the running sessions on another Claude Code than
// the installed one, or on one whose file has been deleted: each keeps a
// lock on its version, which Claude Code's updater checks one by one. They
// are only reported (the owner: "Show them only"): /restart typed in a
// session starts it again on the installed version and keeps it.
func noteOldVersions(d Deps, w *world) {
	live := sessions.Live(w.profiles, d.ProcRoot, nil)
	if len(live) == 0 {
		return // and claude is not asked for its version
	}
	installed := installedVersion(d, w, d.Env)
	for _, s := range live {
		if !s.OnOldVersion(installed) {
			continue
		}
		runs := "Claude Code " + cmp.Or(s.Version, "of an unknown version")
		switch {
		case s.BinaryDeleted && s.Version == installed:
			runs += ", whose file has since been replaced by another install of it"
		case s.BinaryDeleted:
			runs += ", whose file has been deleted"
		}
		if installed != "" && s.Version != installed {
			runs += " (installed: " + installed + ")"
		}
		fmt.Fprintf(d.Stdout, "note  session %s (profile %s, pid %d) runs %s: type /restart in it to start it again on the installed one\n",
			s.ID, s.Profile, s.PID, runs)
	}
}

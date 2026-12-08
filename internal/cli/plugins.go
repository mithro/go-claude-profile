package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"syscall"

	"github.com/mithro/go-claude-profile/internal/launch"
	"github.com/mithro/go-claude-profile/internal/plugins"
	"github.com/mithro/go-claude-profile/internal/profile"
	"github.com/mithro/go-claude-profile/internal/term"
	"github.com/mithro/go-claude-profile/internal/usage"
	"github.com/mithro/go-claude-profile/internal/xdg"
)

func init() {
	register(command{"plugins", "update profiles' plugins: plugins update [--dry-run] [-v] [PROFILE...]", cmdPlugins})
}

const pluginsUsage = "plugins update [--dry-run] [-v] [PROFILE...]"

// cmdPlugins updates the plugins of the profiles named, or of every
// profile that can be started in: Claude Code's own plugin auto-update is
// off wherever its auto-updater is (DISABLE_AUTOUPDATER), and when it runs
// it does so inside a session, after its first message. This runs outside
// any session (setup install's timer), so a session never sees its plugins
// change; one that is running picks them up when it is restarted.
func cmdPlugins(args []string, d Deps) int {
	if len(args) == 0 || args[0] != "update" {
		return fail(d, usage.Errorf("usage: %s %s", toolName, pluginsUsage))
	}
	fs := flag.NewFlagSet("plugins update", flag.ContinueOnError)
	fs.SetOutput(d.Stderr)
	dryRun := fs.Bool("dry-run", false, "compare with the marketplaces as last fetched, and fetch and change nothing")
	verbose := fs.Bool("v", false, "also list the plugins left as they are, and why")
	if code, ok := parseFlags(fs, args[1:]); !ok {
		return code
	}
	w, err := load(d)
	if err != nil {
		return fail(d, err)
	}
	var ps []profile.Profile
	if fs.NArg() == 0 {
		ps = usableProfiles(w.profiles)
	}
	for _, name := range fs.Args() {
		p, err := w.lookup(name)
		if err != nil {
			return fail(d, err)
		}
		if p.Reserved() {
			return fail(d, w.reserved(p, "changes nothing"))
		}
		if !slices.ContainsFunc(ps, func(q profile.Profile) bool { return q.Dir == p.Dir }) {
			ps = append(ps, p)
		}
	}
	claude, err := launch.ResolveClaude(w.cfg.ClaudePath, d.Env["PATH"], w.home, d.Self)
	if err != nil {
		return fail(d, err)
	}
	if *dryRun {
		fmt.Fprintf(d.Stderr, "Compared with each marketplace as last fetched; nothing is fetched or changed.\n")
	} else {
		unlock, err := lockPluginsUpdate(d, w)
		if err != nil {
			return fail(d, err)
		}
		defer unlock()
	}
	failed := false
	for _, p := range ps {
		u := pluginUpdate{d: d, w: w, claude: claude, p: p, dryRun: *dryRun, verbose: *verbose}
		if !u.run() {
			failed = true
		}
	}
	if failed {
		return exitFail
	}
	return exitOK
}

// lockPluginsUpdate makes runs one at a time (the timer's and one typed by
// hand): two would run Claude Code's plugin commands on the same files.
func lockPluginsUpdate(d Deps, w *world) (unlock func(), err error) {
	dir := filepath.Join(xdg.Dir(d.Env, "XDG_STATE_HOME", filepath.Join(w.home, ".local", "state")), "claude-profile")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(dir, "plugins-update.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		fmt.Fprintf(d.Stderr, "%s: waiting for another plugins update to finish\n", toolName)
		if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
			f.Close()
			return nil, fmt.Errorf("%s: %w", f.Name(), err)
		}
	}
	return func() { f.Close() }, nil
}

// updatable reports whether plugins update updates in: installed in user
// scope, and not synced from the claude.ai account.
func updatable(in plugins.Install) bool {
	return in.Scope == "user" && in.Marketplace != plugins.Synced
}

// pluginUpdate is one profile's update.
type pluginUpdate struct {
	d       Deps
	w       *world
	claude  string
	p       profile.Profile
	dryRun  bool
	verbose bool
	ok      bool
}

// changed prints what was changed in a plugin.
func (u *pluginUpdate) changed(format string, a ...any) {
	fmt.Fprintf(u.d.Stdout, "%s: %s\n", u.p.Name, term.Printable(fmt.Sprintf(format, a...)))
}

// note prints, with -v, what was left as it is.
func (u *pluginUpdate) note(format string, a ...any) {
	if u.verbose {
		u.changed(format, a...)
	}
}

// failed prints what did not work, and makes the run's status 1.
func (u *pluginUpdate) failed(format string, a ...any) {
	u.ok = false
	fmt.Fprintf(u.d.Stderr, "%s: %s: %s\n", toolName, u.p.Name, term.Printable(fmt.Sprintf(format, a...)))
}

// claudeRun runs claude with args in the profile, without the calling
// session's variables, and gives what it said when it fails.
func (u *pluginUpdate) claudeRun(args ...string) error {
	var out bytes.Buffer
	err := u.d.Run(append([]string{u.claude}, args...), toolEnv(u.d.Env, u.p.Dir), nil, &out, &out)
	if err == nil {
		return nil
	}
	msg := strings.TrimSpace(out.String())
	if i := strings.LastIndexByte(msg, '\n'); i >= 0 {
		msg = msg[i+1:]
	}
	if msg == "" {
		return fmt.Errorf("claude %s: %w", strings.Join(args, " "), err)
	}
	return fmt.Errorf("claude %s: %w: %s", strings.Join(args, " "), err, msg)
}

// run updates the profile's plugins, and reports whether all went well.
func (u *pluginUpdate) run() bool {
	u.ok = true
	installs, err := plugins.Installed(u.p.Dir)
	if err != nil {
		u.failed("%v", err)
		return u.ok
	}
	var mine []plugins.Install
	for _, in := range installs {
		switch {
		case in.Marketplace == plugins.Synced:
			u.note("%s skipped: synced from the claude.ai account, which Claude Code updates itself", in.ID)
		case in.Scope != "user":
			where := ""
			if in.ProjectPath != "" {
				where = " in " + in.ProjectPath
			}
			u.note("%s skipped: installed in %s scope%s, which this does not update", in.ID, in.Scope, where)
		case in.ID == "" || strings.HasPrefix(in.ID, "-"):
			u.failed("plugin %q cannot be given to claude as an argument", in.ID)
		default:
			mine = append(mine, in)
		}
	}
	if len(mine) == 0 {
		return u.ok
	}
	if link := sharedPluginStore(dirOf(u.w, u.p)); link != "" {
		// Said every time, and no failure: nothing is wrong to mend here.
		fmt.Fprintf(u.d.Stderr, "%s: %s: plugins not updated: %s is a link to what other profiles use (update the profile it belongs to)\n",
			toolName, u.p.Name, link)
		return u.ok
	}
	if u.dryRun {
		for _, in := range mine {
			u.compareOnly(in)
		}
		return u.ok
	}
	// Every marketplace's listing, then each plugin from it. One that
	// cannot be fetched fails the run, and the rest still go on.
	if err := u.claudeRun("plugin", "marketplace", "update"); err != nil {
		u.failed("marketplaces not all refreshed: %v", err)
	}
	for _, in := range mine {
		u.update(in)
	}
	return u.ok
}

// compareOnly says, for --dry-run, what an update would do to in, as far
// as the marketplace's clone on disk tells.
func (u *pluginUpdate) compareOnly(in plugins.Install) {
	c, err := plugins.Compare(u.p.Dir, in)
	switch {
	case err != nil:
		u.failed("%s: %v", in.ID, err)
	case c.Version != "" && c.Version != in.Version:
		u.changed("%s %s -> %s (would be updated)", in.ID, in.Version, c.Version)
	case c.Verdict == plugins.Differs:
		u.changed("%s would be reinstalled (same version, new content: %s)", in.ID, c.Why)
	case c.Verdict == plugins.Unknown:
		u.note("%s %s: content not compared (%s)", in.ID, in.Version, c.Why)
	default:
		u.note("%s %s unchanged", in.ID, in.Version)
	}
}

// update updates one plugin: claude plugin update, which goes by the
// version alone, and then, where the version is the same and the copy
// differs from the marketplace's, a reinstall that fetches the change.
func (u *pluginUpdate) update(in plugins.Install) {
	if err := u.claudeRun("plugin", "update", in.ID, "--scope", "user"); err != nil {
		u.failed("%s: %v", in.ID, err)
		return
	}
	now, ok, err := u.installed(in.ID)
	switch {
	case err != nil:
		u.failed("%s: %v", in.ID, err)
		return
	case !ok:
		u.failed("%s: not installed after claude plugin update", in.ID)
		return
	case now.Version != in.Version:
		u.changed("%s %s -> %s", in.ID, in.Version, now.Version)
		return
	}
	c, err := plugins.Compare(u.p.Dir, now)
	switch {
	case err != nil:
		u.failed("%s: %v", in.ID, err)
	case c.Verdict == plugins.Differs:
		u.reinstall(now, c.Why)
	case c.Verdict == plugins.Unknown:
		u.note("%s %s: content not compared (%s)", in.ID, in.Version, c.Why)
	default:
		u.note("%s %s unchanged", in.ID, in.Version)
	}
}

// installed is the user-scope entry of id in the profile now.
func (u *pluginUpdate) installed(id string) (plugins.Install, bool, error) {
	all, err := plugins.Installed(u.p.Dir)
	if err != nil {
		return plugins.Install{}, false, err
	}
	in, ok := plugins.Find(all, id, "user")
	return in, ok, nil
}

// reinstall uninstalls the plugin, keeping its data, and installs it
// again, and puts its entry in settings.json's enabledPlugins back as it
// was (on, off or absent): uninstall removes it and install switches the
// plugin on.
func (u *pluginUpdate) reinstall(in plugins.Install, why string) {
	settings := filepath.Join(u.p.Dir, "settings.json")
	before, err := os.ReadFile(settings)
	existed := err == nil
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		u.failed("%s: not reinstalled: %v", in.ID, err)
		return
	}
	if err := u.claudeRun("plugin", "uninstall", in.ID, "--scope", "user", "--keep-data"); err != nil {
		u.failed("%s: not reinstalled (its copy differs from the marketplace's: %s): %v", in.ID, why, err)
		return
	}
	if err := u.claudeRun("plugin", "install", in.ID, "--scope", "user"); err != nil {
		u.failed("%s: UNINSTALLED and not installed again: %v; install it with: CLAUDE_CONFIG_DIR=%s claude plugin install %s --scope user",
			in.ID, err, u.p.Dir, in.ID)
		return
	}
	if err := restoreEnabled(settings, in.ID, before, existed); err != nil {
		u.failed("%s: reinstalled, but %v", in.ID, err)
	}
	now, ok, err := u.installed(in.ID)
	switch {
	case err != nil:
		u.failed("%s: %v", in.ID, err)
		return
	case !ok:
		u.failed("%s: not installed after claude plugin install", in.ID)
		return
	}
	if c, err := plugins.Compare(u.p.Dir, now); err != nil {
		u.failed("%s: %v", in.ID, err)
		return
	} else if c.Verdict == plugins.Differs {
		u.failed("%s: reinstalled, but its copy still differs from the marketplace's (%s)", in.ID, c.Why)
		return
	}
	if now.Version != in.Version {
		u.changed("%s %s -> %s", in.ID, in.Version, now.Version)
		return
	}
	u.changed("%s %s reinstalled (same version, new content)", in.ID, in.Version)
}

// restoreEnabled puts settings.json back as it was before a reinstall
// when the plugin's enabledPlugins entry is all that differs (uninstall
// and install leave the rest as it was). When something else changed
// meanwhile too, the file is left, and the entry named to set by hand.
func restoreEnabled(path, id string, before []byte, existed bool) error {
	after, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if bytes.Equal(before, after) && existed == (err == nil) {
		return nil
	}
	was, wasSet, rest1, err1 := enabledEntry(before, id)
	is, isSet, rest2, err2 := enabledEntry(after, id)
	if err1 != nil || err2 != nil {
		return fmt.Errorf("%s does not parse: set enabledPlugins %s back by hand", path, id)
	}
	if wasSet == isSet && reflect.DeepEqual(was, is) {
		return nil
	}
	if !reflect.DeepEqual(rest1, rest2) {
		return fmt.Errorf("%s was changed meanwhile: enabledPlugins %s was %s and is %s; set it back by hand",
			path, id, entryText(was, wasSet), entryText(is, isSet))
	}
	if !existed {
		return os.Remove(path)
	}
	return os.WriteFile(path, before, 0o644)
}

// enabledEntry is the value of enabledPlugins[id] in a settings.json, and
// the rest of the file without it.
func enabledEntry(data []byte, id string) (v any, set bool, rest map[string]any, err error) {
	rest = map[string]any{}
	if len(bytes.TrimSpace(data)) > 0 {
		if err := json.Unmarshal(data, &rest); err != nil {
			return nil, false, nil, err
		}
	}
	if m, ok := rest["enabledPlugins"].(map[string]any); ok {
		v, set = m[id]
		delete(m, id)
		if len(m) == 0 {
			delete(rest, "enabledPlugins")
		}
	}
	return v, set, rest, nil
}

func entryText(v any, set bool) string {
	if !set {
		return "absent"
	}
	return fmt.Sprint(v)
}

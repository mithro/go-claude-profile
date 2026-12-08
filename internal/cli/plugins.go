package cli

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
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
	"time"

	"github.com/mithro/go-claude-profile/internal/configs"
	"github.com/mithro/go-claude-profile/internal/launch"
	"github.com/mithro/go-claude-profile/internal/plugins"
	"github.com/mithro/go-claude-profile/internal/profile"
	"github.com/mithro/go-claude-profile/internal/term"
	"github.com/mithro/go-claude-profile/internal/usage"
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
	// A dry run runs no claude, so needs none.
	claude := ""
	if *dryRun {
		fmt.Fprintf(d.Stderr, "Compared with each marketplace as last fetched; nothing is fetched or changed.\n")
	} else {
		if claude, err = launch.ResolveClaude(w.cfg.ClaudePath, d.Env["PATH"], w.home, d.Self); err != nil {
			return fail(d, err)
		}
		unlock, err := lockPluginsUpdate(d, w)
		if err != nil {
			return fail(d, err)
		}
		defer unlock()
	}
	failed := !finishPending(d, w, claude, *dryRun, *verbose)
	mem, err := loadFailedReinstalls(w, *dryRun)
	if err != nil {
		// Said, and no failure: it is read as empty, and written anew.
		warn(d, "%v; it is ignored, so every failed reinstall is tried again", err)
		if err := mem.save(); err != nil {
			warn(d, "%v", err)
		}
	}
	for _, p := range ps {
		// Profiles named by hand: their failed reinstalls are tried again.
		u := pluginUpdate{d: d, w: w, claude: claude, p: p, dryRun: *dryRun, verbose: *verbose, mem: mem, retry: fs.NArg() > 0}
		if !u.run() {
			failed = true
		}
	}
	if !*dryRun {
		records, _ := readPending(w)
		waiting := map[[2]string]bool{}
		for _, r := range records {
			waiting[[2]string{r.rec.Dir, r.rec.ID}] = true
		}
		if err := mem.prune(waiting); err != nil {
			warn(d, "%v", err)
		}
	}
	if failed {
		return exitFail
	}
	return exitOK
}

// pluginsStateDir is where plugins update keeps its lock and its records:
// ~/.local/state/claude-profile, from HOME alone. The timer runs in the
// systemd user manager's environment, and a run typed by hand in a
// shell's, and XDG_STATE_HOME may be set in one and not the other: both
// must find the same files.
func pluginsStateDir(w *world) string {
	return filepath.Join(w.home, ".local", "state", "claude-profile")
}

// lockPluginsUpdate makes runs one at a time (the timer's and one typed by
// hand, which waits for the timer's to end): two would run Claude Code's
// plugin commands on the same files.
func lockPluginsUpdate(d Deps, w *world) (unlock func(), err error) {
	dir := pluginsStateDir(w)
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
	// mem is the reinstalls that failed, shared by every profile's update.
	mem *failedReinstalls
	// retry is set when the profile was named: a reinstall that failed is
	// tried again whatever mem says.
	retry bool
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

// said prints on stderr what was left undone for a reason that is no
// failure: nothing is wrong to mend.
func (u *pluginUpdate) said(format string, a ...any) {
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
	// Every marketplace's listing, then each plugin from it. One that
	// cannot be fetched fails the run, and the rest still go on.
	if !u.dryRun {
		if err := u.claudeRun("plugin", "marketplace", "update"); err != nil {
			u.failed("marketplaces not all refreshed: %v", err)
		}
	}
	for _, in := range mine {
		u.update(in)
	}
	return u.ok
}

// update brings one plugin up to date. It compares the installed copy with
// the marketplace's first, so that claude runs only where there is
// something to do:
//   - claude plugin update where the copy cannot be compared, or where the
//     marketplace gives another version (it goes by the version alone);
//   - a reinstall, which fetches the change, where the version is the
//     same and the copy differs;
//   - nothing where the copy is the marketplace's, and nothing for a
//     plugin the marketplace does not offer (claude plugin update would
//     only fail on it, every hour).
//
// With --dry-run it says which of these it would do.
func (u *pluginUpdate) update(in plugins.Install) {
	c, err := plugins.Compare(u.p.Dir, in)
	if err != nil {
		u.failed("%s: %v", in.ID, err)
		return
	}
	if c.Verdict == plugins.NotOffered {
		u.note("%s skipped: %s, so claude plugin update cannot update it", in.ID, c.Why)
		return
	}
	if c.Verdict == plugins.Unknown || c.Version != "" && c.Version != in.Version {
		if u.dryRun {
			if c.Verdict == plugins.Unknown {
				u.note("%s %s would be checked by claude plugin update (content not compared: %s)", in.ID, in.Version, c.Why)
			} else {
				u.changed("%s %s -> %s (would be updated)", in.ID, in.Version, c.Version)
			}
			return
		}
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
			u.forget(in.ID)
			u.changed("%s %s -> %s", in.ID, in.Version, now.Version)
			return
		case c.Verdict == plugins.Unknown:
			u.note("%s %s: content not compared (%s)", in.ID, in.Version, c.Why)
			return
		}
		// The marketplace gives another version and the update changed
		// nothing: the copy is compared again, as for the same version.
		in = now
		if c, err = plugins.Compare(u.p.Dir, in); err != nil {
			u.failed("%s: %v", in.ID, err)
			return
		}
	}
	switch c.Verdict {
	case plugins.Differs:
		// A reinstall writes settings.json back. One that is a link is
		// another profile's too (the base's, which is only ever read):
		// the plugin is left, and said so every run, with no failure.
		if settings := filepath.Join(u.p.Dir, "settings.json"); isLink(settings) {
			u.said("%s: not reinstalled, though its copy differs from the marketplace's (%s): %s is a link, which this never writes through; reinstall it by hand",
				in.ID, c.Why, settings)
			return
		}
		// One that failed is not tried again, uninstalling the plugin
		// under running sessions every hour, until the marketplace
		// offers something else.
		if f, ok := u.mem.get(u.p.Dir, in.ID); ok && f.Offered == c.Offered && !u.retry {
			u.said("%s: not reinstalled: reinstalling it failed at %s (%s); it is tried again when the marketplace's copy changes",
				in.ID, f.At, f.Why)
			return
		}
		if u.dryRun {
			u.changed("%s would be reinstalled (same version, new content: %s)", in.ID, c.Why)
			return
		}
		u.reinstall(in, c)
	case plugins.Same:
		u.forget(in.ID)
		u.note("%s %s unchanged", in.ID, in.Version)
	default:
		u.note("%s %s: content not compared (%s)", in.ID, in.Version, c.Why)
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
//
// A failure is remembered with what the marketplace offered (c.Offered),
// so that the plugin is not reinstalled again until that changes.
func (u *pluginUpdate) reinstall(in plugins.Install, c plugins.Comparison) {
	why := c.Why
	settings := filepath.Join(u.p.Dir, "settings.json")
	before, err := os.ReadFile(settings)
	existed := err == nil
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		u.failed("%s: not reinstalled: %v", in.ID, err)
		return
	}
	mode := fs.FileMode(0o644)
	if fi, err := os.Stat(settings); err == nil {
		mode = fi.Mode()
	}
	// Recorded before the uninstall, removed once the plugin is back: a
	// run stopped in between (the unit's timeout, Ctrl-C) leaves it, and
	// the next run finishes the reinstall (finishPending).
	known, _ := configs.Marketplaces(u.p.Dir)
	rec := pendingReinstall{Profile: u.p.Name, Dir: u.p.Dir, ID: in.ID, Settings: before, Existed: existed, Mode: uint32(mode.Perm()), Known: known[in.Marketplace]}
	record, err := rec.save(u.w)
	if err != nil {
		u.failed("%s: not reinstalled: %v", in.ID, err)
		return
	}
	if err := u.claudeRun("plugin", "uninstall", in.ID, "--scope", "user", "--keep-data"); err != nil {
		os.Remove(record)
		u.remember(in.ID, c.Offered, err.Error())
		u.failed("%s: not reinstalled (its copy differs from the marketplace's: %s): %v", in.ID, why, err)
		return
	}
	if !u.finish(rec, record) {
		u.remember(in.ID, c.Offered, "claude plugin install failed")
		return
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
	if again, err := plugins.Compare(u.p.Dir, now); err != nil {
		u.failed("%s: %v", in.ID, err)
		return
	} else if again.Verdict == plugins.Differs {
		u.remember(in.ID, c.Offered, "its copy still differed from the marketplace's: "+again.Why)
		u.failed("%s: reinstalled, but its copy still differs from the marketplace's (%s); it is not reinstalled again until the marketplace's copy changes", in.ID, again.Why)
		return
	}
	u.forget(in.ID)
	if now.Version != in.Version {
		u.changed("%s %s -> %s", in.ID, in.Version, now.Version)
		return
	}
	u.changed("%s %s reinstalled (same version, new content)", in.ID, in.Version)
}

// finish installs the plugin rec names again and puts settings.json back,
// and removes the record when the plugin is installed. It reports whether
// the plugin is installed.
func (u *pluginUpdate) finish(rec pendingReinstall, record string) bool {
	if err := u.claudeRun("plugin", "install", rec.ID, "--scope", "user"); err != nil {
		u.failed("%s: UNINSTALLED and not installed again: %v; the next run tries again, or install it with: CLAUDE_CONFIG_DIR=%s claude plugin install %s --scope user",
			rec.ID, err, u.p.Dir, rec.ID)
		return false
	}
	if left, err := restoreEnabled(filepath.Join(u.p.Dir, "settings.json"), rec.ID, rec.Settings, rec.Existed, fs.FileMode(rec.Mode)); err != nil {
		u.failed("%s: reinstalled, but %v", rec.ID, err)
	} else if left != "" {
		u.said("%s: %s", rec.ID, left)
	}
	if err := os.Remove(record); err != nil {
		u.failed("%s: reinstalled, but its record %s could not be removed: %v", rec.ID, record, err)
	}
	return true
}

// failedReinstalls are the reinstalls that failed, by profile directory and
// plugin ID, kept in plugins-update-failed.json beside the lock. The file
// is written as each entry changes (never in a dry run), so a run stopped
// half way keeps what it learnt.
type failedReinstalls struct {
	byDir  map[string]map[string]failedReinstall
	path   string
	dryRun bool
}

// failedReinstall is one: what the marketplace offered then
// (plugins.Comparison.Offered), why it failed, and when.
type failedReinstall struct {
	Offered string `json:"offered"`
	Why     string `json:"why"`
	At      string `json:"at"`
}

func failedReinstallsPath(w *world) string {
	return filepath.Join(pluginsStateDir(w), "plugins-update-failed.json")
}

// loadFailedReinstalls reads the file: none if there is none. One that
// cannot be read is an error, with the memory empty: the caller says so
// and goes on.
func loadFailedReinstalls(w *world, dryRun bool) (*failedReinstalls, error) {
	m := &failedReinstalls{byDir: map[string]map[string]failedReinstall{}, path: failedReinstallsPath(w), dryRun: dryRun}
	data, err := os.ReadFile(m.path)
	if errors.Is(err, fs.ErrNotExist) {
		return m, nil
	}
	if err == nil {
		err = json.Unmarshal(data, &m.byDir)
	}
	if err != nil {
		m.byDir = map[string]map[string]failedReinstall{}
		return m, fmt.Errorf("%s: %w", m.path, err)
	}
	return m, nil
}

func (m *failedReinstalls) get(dir, id string) (failedReinstall, bool) {
	f, ok := m.byDir[dir][id]
	return f, ok
}

func (m *failedReinstalls) remember(dir, id, offered, why string) error {
	if m.byDir[dir] == nil {
		m.byDir[dir] = map[string]failedReinstall{}
	}
	m.byDir[dir][id] = failedReinstall{Offered: offered, Why: why, At: time.Now().UTC().Format(time.RFC3339)}
	return m.save()
}

func (m *failedReinstalls) forget(dir, id string) error {
	if _, ok := m.byDir[dir][id]; !ok {
		return nil
	}
	delete(m.byDir[dir], id)
	if len(m.byDir[dir]) == 0 {
		delete(m.byDir, dir)
	}
	return m.save()
}

// prune forgets the entries whose profile directory is gone, or whose
// plugin is no longer installed in user scope there and is not waiting
// in a reinstall's record (pending, by directory and ID) to be installed
// again.
func (m *failedReinstalls) prune(pending map[[2]string]bool) error {
	changed := false
	for dir, ids := range m.byDir {
		installs, _ := plugins.Installed(dir)
		for id := range ids {
			_, ok := plugins.Find(installs, id, "user")
			if !isDir(dir) || !ok && !pending[[2]string{dir, id}] {
				delete(ids, id)
				changed = true
			}
		}
		if len(ids) == 0 {
			delete(m.byDir, dir)
		}
	}
	if !changed {
		return nil
	}
	return m.save()
}

func (m *failedReinstalls) save() error {
	if m.dryRun {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(m.path), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(m.byDir, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(m.path, append(data, '\n'), 0o600)
}

// remember and forget change the memory of failed reinstalls for the
// profile; one that cannot be written is a failure of the run.
func (u *pluginUpdate) remember(id, offered, why string) {
	if err := u.mem.remember(u.p.Dir, id, offered, why); err != nil {
		u.failed("%s: %v", id, err)
	}
}

func (u *pluginUpdate) forget(id string) {
	if err := u.mem.forget(u.p.Dir, id); err != nil {
		u.failed("%s: %v", id, err)
	}
}

// pendingReinstall records a reinstall begun: the plugin, its profile, and
// settings.json as it was, to put back.
type pendingReinstall struct {
	Profile  string `json:"profile"`
	Dir      string `json:"dir"`
	ID       string `json:"id"`
	Settings []byte `json:"settings"`
	Existed  bool   `json:"settings_existed"`
	Mode     uint32 `json:"settings_mode"`
	// Known is whether the plugin's marketplace was in
	// known_marketplaces.json when the reinstall began: one that has left
	// it since cannot give the plugin back.
	Known bool `json:"marketplace_known"`
}

// pendingRecord is a record found, at path; err when it cannot be read.
type pendingRecord struct {
	path string
	rec  pendingReinstall
	err  error
}

// readPending reads the records of reinstalls begun and not finished.
func readPending(w *world) ([]pendingRecord, error) {
	entries, err := os.ReadDir(pendingDir(w))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []pendingRecord
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		r := pendingRecord{path: filepath.Join(pendingDir(w), e.Name())}
		data, err := os.ReadFile(r.path)
		if err == nil {
			err = json.Unmarshal(data, &r.rec)
		}
		if err == nil && (r.rec.Dir == "" || r.rec.ID == "") {
			err = errors.New("it names no profile directory or plugin")
		}
		r.err = err
		out = append(out, r)
	}
	return out, nil
}

// pendingDir holds the records of reinstalls begun, one file each.
func pendingDir(w *world) string {
	return filepath.Join(pluginsStateDir(w), "plugins-update-pending")
}

// save writes the record (mode 0600: it holds settings.json), and gives
// its path.
func (r pendingReinstall) save(w *world) (string, error) {
	data, err := json.Marshal(r)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(pendingDir(w), 0o700); err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(r.Dir + "\x00" + r.ID))
	path := filepath.Join(pendingDir(w), hex.EncodeToString(sum[:16])+".json")
	return path, writeFileAtomic(path, data, 0o600)
}

// finishPending finishes each reinstall a run before this one began and
// did not end (stopped between the uninstall and the install): the plugin
// is installed again and settings.json put back. With dryRun it says what
// it would do. It reports whether all went well.
func finishPending(d Deps, w *world, claude string, dryRun, verbose bool) bool {
	records, err := readPending(w)
	if err != nil {
		fmt.Fprintf(d.Stderr, "%s: %v\n", toolName, err)
		return false
	}
	ok := true
	for _, r := range records {
		record, rec := r.path, r.rec
		if r.err != nil {
			fmt.Fprintf(d.Stderr, "%s: %s: not a reinstall's record (%v): look at it and remove it\n", toolName, record, r.err)
			ok = false
			continue
		}
		u := pluginUpdate{d: d, w: w, claude: claude, p: profile.Profile{Name: rec.Profile, Dir: rec.Dir}, dryRun: dryRun, verbose: verbose, ok: true}
		// drop removes a record that can never be finished, once, with
		// a failure that says why.
		drop := func(why string) {
			u.failed("%s: a reinstall was cut short after the uninstall, and %s: it is not installed again, and its record %s is removed", rec.ID, why, record)
			if !dryRun {
				os.Remove(record)
			}
		}
		_, have, err := u.installed(rec.ID)
		in := plugins.Install{ID: rec.ID, Scope: "user"}
		in.Name, in.Marketplace = plugins.SplitID(rec.ID)
		var c plugins.Comparison
		var known map[string]bool
		if err == nil && !have {
			if c, err = plugins.Compare(rec.Dir, in); err == nil {
				known, err = configs.Marketplaces(rec.Dir)
			}
		}
		switch {
		case !isDir(rec.Dir):
			drop("the profile " + rec.Dir + " is gone")
		case err != nil:
			u.failed("%s: %v", rec.ID, err)
		case !have && c.Verdict == plugins.NotOffered:
			drop(c.Why)
		case !have && rec.Known && !known[in.Marketplace]:
			drop("its marketplace " + in.Marketplace + " has left known_marketplaces.json")
		case dryRun && have:
			u.changed("%s: settings.json would be put back: a reinstall was cut short after the install", rec.ID)
		case dryRun:
			u.changed("%s would be installed again: a reinstall was cut short", rec.ID)
		case have:
			// Cut short after the install: only settings.json is left.
			if left, err := restoreEnabled(filepath.Join(rec.Dir, "settings.json"), rec.ID, rec.Settings, rec.Existed, fs.FileMode(rec.Mode)); err != nil {
				u.failed("%s: %v", rec.ID, err)
			} else if left != "" {
				u.said("%s: %s", rec.ID, left)
			}
			os.Remove(record)
			u.changed("%s reinstalled (a reinstall cut short is finished)", rec.ID)
		case u.finish(rec, record):
			u.changed("%s reinstalled (a reinstall cut short is finished)", rec.ID)
		}
		ok = ok && u.ok
	}
	return ok
}

// doctorPending notes each reinstall begun and not finished: the next
// plugins update finishes it.
func doctorPending(d Deps, w *world) {
	records, err := readPending(w)
	if err != nil {
		fmt.Fprintf(d.Stdout, "note  plugins update: %v\n", err)
		return
	}
	for _, r := range records {
		if r.err != nil {
			fmt.Fprintf(d.Stdout, "note  plugins update: %s is not a reinstall's record (%v): look at it and remove it\n", r.path, r.err)
			continue
		}
		fmt.Fprintf(d.Stdout, "note  profile %s: plugin %s was uninstalled by a reinstall that was cut short; the next %s plugins update installs it again (record %s)\n",
			term.Printable(r.rec.Profile), term.Printable(r.rec.ID), toolName, r.path)
	}
}

func isDir(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && fi.IsDir()
}

// restoreEnabled puts the plugin's enabledPlugins entry in settings.json
// back as it was before a reinstall (before, existed, mode: the file then).
// Uninstall removes the entry and install sets it true, so it is put back
// only when it is true now and was something else; any other value now
// was set since (by hand, by a session) and is left, with left saying so.
// When the entry is all that changed, the file is put back byte for byte;
// when something else in it changed meanwhile, only the entry is set, in
// the file as it is now. Either way by a rename, in the file's mode, and
// never through a link.
func restoreEnabled(path, id string, before []byte, existed bool, mode fs.FileMode) (left string, err error) {
	if isLink(path) {
		return "", fmt.Errorf("%s is a link now, which this never writes through: set enabledPlugins %s back by hand", path, id)
	}
	after, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	if bytes.Equal(before, after) && existed == (err == nil) {
		return "", nil
	}
	was, wasSet, rest1, err1 := enabledEntry(before, id)
	is, isSet, rest2, err2 := enabledEntry(after, id)
	if err1 != nil || err2 != nil {
		return "", fmt.Errorf("%s does not parse: set enabledPlugins %s back by hand (it was %s)", path, id, entryText(was, wasSet))
	}
	if wasSet == isSet && reflect.DeepEqual(was, is) {
		return "", nil
	}
	if !isSet || is != true {
		return fmt.Sprintf("enabledPlugins %s in %s is %s, set since the reinstall began, and is left so (it was %s)",
			id, path, entryText(is, isSet), entryText(was, wasSet)), nil
	}
	if reflect.DeepEqual(rest1, rest2) {
		if !existed {
			return "", os.Remove(path)
		}
		return "", writeFileAtomic(path, before, mode)
	}
	patched, err := setEnabledEntry(after, id, was, wasSet)
	if err != nil {
		return "", fmt.Errorf("%s: %w: set enabledPlugins %s back by hand (it was %s)", path, err, id, entryText(was, wasSet))
	}
	now := mode
	if fi, err := os.Stat(path); err == nil {
		now = fi.Mode()
	}
	return "", writeFileAtomic(path, patched, now)
}

// setEnabledEntry sets enabledPlugins[id] in the settings.json data to v,
// or removes it when !set, keeping every other key in its order. It is
// written out as Claude Code writes the file: two spaces a level.
func setEnabledEntry(data []byte, id string, v any, set bool) ([]byte, error) {
	top, err := orderedObject(data)
	if err != nil {
		return nil, err
	}
	var plugins []orderedField
	i := slices.IndexFunc(top, func(f orderedField) bool { return f.key == "enabledPlugins" })
	if i >= 0 {
		if plugins, err = orderedObject(top[i].value); err != nil {
			return nil, fmt.Errorf("enabledPlugins: %w", err)
		}
	}
	j := slices.IndexFunc(plugins, func(f orderedField) bool { return f.key == id })
	switch {
	case !set && j >= 0:
		plugins = slices.Delete(plugins, j, j+1)
	case set:
		raw, err := json.Marshal(v)
		if err != nil {
			return nil, err
		}
		if j >= 0 {
			plugins[j].value = raw
		} else {
			plugins = append(plugins, orderedField{id, raw})
		}
	}
	switch {
	case i >= 0 && len(plugins) == 0 && !set:
		top = slices.Delete(top, i, i+1)
	case i >= 0:
		top[i].value = writeOrdered(plugins)
	case set:
		top = append(top, orderedField{"enabledPlugins", writeOrdered(plugins)})
	}
	var out bytes.Buffer
	if err := json.Indent(&out, writeOrdered(top), "", "  "); err != nil {
		return nil, err
	}
	if bytes.HasSuffix(data, []byte("\n")) {
		out.WriteByte('\n')
	}
	return out.Bytes(), nil
}

// orderedField is one key of a JSON object, with its value as it was.
type orderedField struct {
	key   string
	value json.RawMessage
}

// orderedObject reads a JSON object's fields in their order.
func orderedObject(data []byte) ([]orderedField, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return nil, errors.New("not a JSON object")
	}
	var out []orderedField
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		key, _ := tok.(string)
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return nil, err
		}
		out = append(out, orderedField{key, raw})
	}
	return out, nil
}

func writeOrdered(fields []orderedField) []byte {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, f := range fields {
		if i > 0 {
			b.WriteByte(',')
		}
		k, _ := json.Marshal(f.key)
		b.Write(k)
		b.WriteByte(':')
		b.Write(f.value)
	}
	b.WriteByte('}')
	return b.Bytes()
}

// writeFileAtomic replaces path with data, in mode: a temporary file beside
// it, renamed over it, so that a reader (a session starting) sees the one
// before or the one after.
func writeFileAtomic(path string, data []byte, mode fs.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".claude-profile-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	_, err = tmp.Write(data)
	if err == nil {
		err = tmp.Chmod(mode.Perm())
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(name, path)
	}
	if err != nil {
		os.Remove(name)
	}
	return err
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

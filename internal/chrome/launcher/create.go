package launcher

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/mithro/go-claude-profile/internal/chrome/prep"
	"github.com/mithro/go-claude-profile/internal/chrome/state"
	"github.com/mithro/go-claude-profile/internal/chrome/sys"
	"github.com/mithro/go-claude-profile/internal/chrome/theme"
	"github.com/mithro/go-claude-profile/internal/colour"
	"github.com/mithro/go-claude-profile/internal/xdg"
)

// CreateOptions choose how a missing Chrome is made.
type CreateOptions struct {
	Fresh   bool   // an account Chrome: empty, even if a user profile of the account exists
	Profile string // an account Chrome: the user profile to copy, e.g. "Profile 2"
	// Purpose asks for the session account's Chrome for this purpose, which
	// is added to config.json when the account has none (start --purpose).
	Purpose string
	// Hosts and Home are a Chrome's that start --purpose adds; nil and ""
	// take those of another account's Chrome for the purpose, if there is
	// one.
	Hosts []string
	Home  string
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

// source picks the user profile an account Chrome is copied from; "" for
// fresh.
func (l *Launcher) source(c Chrome, o CreateOptions) (prep.UserProfile, bool, error) {
	if c.C.Purpose != "" || o.Fresh {
		return prep.UserProfile{}, false, nil
	}
	chromeDir := l.Paths.UserChromeDir()
	profiles, err := prep.UserProfiles(chromeDir)
	if err != nil {
		return prep.UserProfile{}, false, refuse("cannot read your Chrome's profiles (%v); pass --fresh for an empty profile", err)
	}
	var p prep.UserProfile
	var ok bool
	if o.Profile != "" {
		for _, q := range profiles {
			if q.Dir == o.Profile {
				p, ok = q, true
			}
		}
		if !ok {
			return p, false, refuse("your Chrome has no profile %q; `claude-chrome list` shows them", o.Profile)
		}
	} else {
		p, ok, err = prep.Pick(c.C.Account, profiles)
		if err != nil {
			return p, false, refuse("%v; pass --profile DIR to choose one, or --fresh for an empty profile", err)
		}
		if !ok {
			return p, false, nil
		}
	}
	// The user's Chrome is never disturbed: prep.CopyProfile copies its
	// profile while it runs, and makes the copy whole.
	if why := l.InUse(chromeDir); why != "" {
		l.say("your Chrome is running on %s (%s); the copy is taken while it runs, and checked", chromeDir, why)
	}
	return p, true, nil
}

// create makes c's user-data-dir: a copy of a user profile, scrubbed of its
// Chrome sign-in identity, or an empty one. It is built beside the final
// name and renamed, so a failed copy never leaves a half profile that the
// next start would reuse, nor one that holds sign-in tokens.
func (l *Launcher) create(c Chrome, o CreateOptions) (err error) {
	src, copying, err := l.source(c, o)
	if err != nil {
		return err
	}
	tmp := c.Dest + ".partial"
	if err := os.RemoveAll(tmp); err != nil {
		return err
	}
	defer func() {
		if err != nil {
			os.RemoveAll(tmp) // it may still hold sign-in tokens
		}
	}()
	if err := os.MkdirAll(filepath.Dir(tmp), 0o755); err != nil {
		return err
	}
	if err := os.Mkdir(tmp, 0o700); err != nil {
		return err
	}
	meta := state.Meta{"profile": nil}
	if copying {
		l.say("copying profile %q (%s) -> %s", src.Dir, src.Name, c.Dest)
		r, err := prep.CopyProfile(filepath.Join(l.Paths.UserChromeDir(), src.Dir), tmp, l.SQL)
		for _, s := range r.Skipped {
			l.warn("not copied: %s is a symbolic link out of the profile", s)
		}
		if err != nil {
			return refuse("could not copy your Chrome's profile %q: %v. Nothing was launched; run this again, "+
				"or pass --fresh for an empty profile", src.Dir, err)
		}
		for _, s := range r.Unsettled {
			l.warn("%s kept changing while it was copied; copied as last read", s)
		}
		for _, s := range r.Dropped {
			l.warn("not copied: %s failed SQLite's check in every copy; Chrome makes it anew", s)
		}
		for _, s := range r.DroppedStores {
			l.warn("not copied: %s kept changing while it was copied; that site storage starts empty in the copy "+
				"(sites that keep a login there need it again)", s)
		}
		if err := prep.ScrubIdentity(tmp, l.SQL); err != nil {
			return refuse("%v", err)
		}
		if err := prep.PruneExtensions(tmp); err != nil {
			return err
		}
		meta["profile"] = src.Dir
	} else if err := os.Mkdir(filepath.Join(tmp, "Default"), 0o700); err != nil {
		return err
	}
	if err := prep.HardenPrefs(tmp, c.Dest, c.purpose(), nil); err != nil {
		return err
	}
	if err := prep.InstallNativeHost(tmp, l.Paths.UserChromeDir()); err != nil {
		return err
	}
	if c.C.Purpose != "" {
		meta["purpose"] = c.C.Purpose
	}
	if err := state.SetMeta(tmp, meta); err != nil {
		return err
	}
	return os.Rename(tmp, c.Dest)
}

// themeDir is where c's theme extension is: its account's, or its own when
// a purpose Chrome has its own colour.
func (l *Launcher) themeDir(c Chrome) (string, string, colour.Colour) {
	if c.C.Color != nil {
		return filepath.Join(l.Paths.ThemesDir(), "purpose-"+c.Name), c.Name, *c.C.Color
	}
	col, _ := l.Cfg.ColourFor(c.C.Account)
	return filepath.Join(l.Paths.ThemesDir(), theme.Slug(c.C.Account)), c.C.Account, col
}

// writeTheme writes c's theme extension and returns the path Chrome knows
// its directory by, and its ID. The error is a *theme.Unsafe when the
// directories or the manifest are not the user's alone. Chrome's cached
// colours of another manifest that cannot be removed are a warning of their
// own: the theme is written.
func (l *Launcher) writeTheme(c Chrome) (path, id string, err error) {
	dir, label, col := l.themeDir(c)
	m, err := theme.NewManifest(label, col)
	if err != nil {
		return "", "", err
	}
	path, id, err = theme.Install(l.Paths.ThemesDir(), dir, m, l.UID)
	var stale *theme.StalePack
	if errors.As(err, &stale) {
		l.warn("could not remove Chrome's cached colours %s, so %s may show its theme's old colours until that is "+
			"removed: %v", stale.Path, c.Name, stale.Err)
		err = nil
	}
	return path, id, err
}

// installTheme writes c's theme extension and registers it in c's profile,
// so that Chrome loads it at its next start with nothing done by hand.
// Theme files that cannot be written are a warning: the Chrome works, in
// Chrome's own colours.
//
// With SeedColour the extension is taken out of the profile instead: Chrome
// would use it, and drop the seed colour. Nothing is written then, so this
// does not depend on whether the theme's files can be.
//
// So are theme files that someone else could write (theme.Check): Chrome
// loads an unpacked extension from its directory at every start, whatever
// is in it by then. Such a theme is not registered, and a registration of
// before is removed.
func (l *Launcher) installTheme(c Chrome) error {
	themes := l.Paths.ThemesDir()
	dir, _, _ := l.themeDir(c)
	if l.SeedColour {
		id, _ := theme.ExtensionID(dir) // "" for a directory that is not there
		return prep.RemoveTheme(c.Dest, themes, id)
	}
	path, id, err := l.writeTheme(c)
	var unsafe *theme.Unsafe
	if errors.As(err, &unsafe) {
		l.warn("the colour theme is not installed, so %s keeps Chrome's own colours: %v. Chrome loads the theme "+
			"from there as an extension at every start, so only you may be able to write to it (if the files are "+
			"yours and as you left them: `chmod go-w %s`)", c.Name, unsafe, unsafe.Path)
		id, _ := theme.ExtensionID(dir)
		return prep.RemoveTheme(c.Dest, themes, id)
	}
	if err != nil {
		l.warn("could not write the theme extension, so %s keeps Chrome's own colours: %v", c.Name, err)
		return nil
	}
	return prep.EnsureTheme(c.Dest, themes, path, id)
}

// prepare writes, while c's Chrome is stopped, everything a start needs.
func (l *Launcher) prepare(c Chrome) error {
	if l.prepared == nil {
		l.prepared = map[string]bool{}
	}
	l.prepared[c.Dest] = true
	if err := prep.DropSession(c.Dest); err != nil {
		return err
	}
	var seed *prep.SeedColour
	if l.SeedColour {
		_, _, col := l.themeDir(c)
		seed = &prep.SeedColour{Hex: col.Light}
	}
	if err := prep.HardenPrefs(c.Dest, c.Dest, c.purpose(), seed); err != nil {
		return err
	}
	if err := prep.SetProfileName(c.Dest, c.C.ProfileName()); err != nil {
		return err
	}
	if err := prep.InstallNativeHost(c.Dest, l.Paths.UserChromeDir()); err != nil {
		return err
	}
	warnings, err := prep.EnsureClaudeExt(c.Dest, l.Paths.UserChromeDir())
	if err != nil {
		return err
	}
	for _, w := range warnings {
		l.warn("%s", w)
	}
	return l.installTheme(c)
}

// sessionBus is the session bus the filtered proxy connects to.
func (l *Launcher) sessionBus() (string, error) {
	if a := l.Env["DBUS_SESSION_BUS_ADDRESS"]; a != "" {
		return a, nil
	}
	if rt := xdg.Dir(l.Env, "XDG_RUNTIME_DIR", ""); rt != "" && exists(filepath.Join(rt, "bus")) {
		return "unix:path=" + filepath.Join(rt, "bus"), nil
	}
	return "", refuse("there is no session bus (DBUS_SESSION_BUS_ADDRESS is unset): run claude-chrome from a desktop session")
}

// needProxy refuses when xdg-dbus-proxy is missing: without it a Chrome's
// file dialogs open on the user's own desktop.
func (l *Launcher) needProxy() error {
	if _, err := l.Exec.LookPath("xdg-dbus-proxy"); err != nil {
		return refuse("xdg-dbus-proxy is not installed, and without it a Chrome's file dialogs open on your own " +
			"desktop instead of the nested display: sudo apt install xdg-dbus-proxy")
	}
	return nil
}

// busSocket is c's filtered session-bus socket.
func (l *Launcher) busSocket(c Chrome) string { return filepath.Join(l.Paths.BusDir(), "bus-"+c.Name) }

// launch starts Chrome on c's user-data-dir, making it if it does not
// exist, and returns its state once its window is up.
func (l *Launcher) launch(c Chrome, o CreateOptions) (*state.State, error) {
	old, err := state.Load(c.Dest)
	if err != nil {
		return nil, err
	}
	if old != nil && !l.stopChrome(c.Dest, old) { // it had exited; clear what it left
		return nil, survived(c.Name, old.Chrome)
	}
	// Never prepare or start a directory another browser runs on.
	if why := l.InUse(c.Dest); why != "" {
		return nil, refuse("%s is in use (%s); close that browser, then try again", c.Dest, why)
	}
	if _, err := os.Stat(c.Dest); errors.Is(err, fs.ErrNotExist) {
		if err := l.create(c, o); err != nil {
			return nil, err
		}
	}
	if err := l.prepare(c); err != nil {
		return nil, err
	}
	upstream, err := l.sessionBus()
	if err != nil {
		return nil, err
	}
	disp, err := l.Disp.Ensure(l.Cfg.Display.Mode, l.Width, l.Height)
	if err != nil {
		return nil, err
	}
	st := &state.State{Account: c.C.Account, Display: disp.Display, BootID: l.Proc.Boot(), Starts: map[string]uint64{}}
	before, err := l.devices()
	if err != nil {
		return nil, err
	}
	st.DevicesBefore = before
	if err := state.MkPrivateDir(l.Paths.BusDir()); err != nil {
		return nil, err
	}
	w, h := l.Disp.Size(disp.Display, l.Width, l.Height)
	chrome := append([]string{l.Chrome}, prep.ChromeArgs(c.Dest, w, h, c.C.Hosts, c.C.CDP)...)
	if c.C.Home != "" {
		chrome = append(chrome, c.C.Home)
	}
	inner := []string{l.Self, "scope-exec", "--bus", l.busSocket(c)}
	if c.C.CDP {
		inner = append(inner, "--cdp", l.CDPSocket(c))
	}
	inner = append(append(inner, "--upstream", upstream, "--"), chrome...)
	cmd := l.Disp.Scoped(inner, l.Cfg.Display.Limits, "Chrome "+c.Name)
	// Without WAYLAND_DISPLAY (and with --ozone-platform=x11) Chrome
	// cannot open its window on a Wayland desktop instead of the nested one.
	env := l.Disp.EnvList(map[string]string{"WAYLAND_DISPLAY": "", "DISPLAY": fmt.Sprintf(":%d", disp.Display),
		"XAUTHORITY": l.Disp.NestedXAuthority()})
	pid, err := l.Exec.Spawn(sys.Cmd{Argv: cmd, Env: env}, filepath.Join(c.Dest, "chrome.log"))
	if err != nil {
		return nil, err
	}
	if err := l.Proc.Record(c.Dest, st, state.KeyChrome, pid); err != nil {
		return nil, err
	}
	for i := 0; ; i++ {
		if i == 60 {
			return nil, refuse("Chrome did not open its window; see %s, then run `claude-chrome stop %s`",
				filepath.Join(c.Dest, "chrome.log"), c.Name)
		}
		l.Clock.Sleep(500 * time.Millisecond)
		if !l.Proc.Alive(st, state.KeyChrome) {
			l.stopChrome(c.Dest, st)
			return nil, refuse("Chrome exited; see %s", filepath.Join(c.Dest, "chrome.log"))
		}
		if len(l.Disp.Windows(disp.Display, pid)) > 0 {
			break
		}
	}
	l.ensureLogoutGuard(c, st)
	return st, nil
}

// devices lists the connected browsers, for telling a new one apart.
func (l *Launcher) devices() ([]state.Seen, error) {
	cl, err := l.MCP()
	if err != nil {
		return nil, err
	}
	defer cl.Close()
	ds, err := mcpList(cl)
	if err != nil {
		return nil, err
	}
	var out []state.Seen
	for _, d := range ds {
		out = append(out, state.Seen{ID: d.ID, At: d.ConnectedAt})
	}
	return out, nil
}

// onNestedDisplay says why a running Chrome is not where it should be, or "".
func (l *Launcher) onNestedDisplay(st *state.State) string {
	n, ok := l.Disp.ServerDisplay()
	if !ok || st.Display != n {
		return "it is not on the nested display"
	}
	return ""
}

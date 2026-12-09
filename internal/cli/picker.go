package cli

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"

	"github.com/mithro/go-claude-profile/internal/chromeproc"
	"github.com/mithro/go-claude-profile/internal/config"
	"github.com/mithro/go-claude-profile/internal/inventory"
	"github.com/mithro/go-claude-profile/internal/launch"
	"github.com/mithro/go-claude-profile/internal/menu"
	"github.com/mithro/go-claude-profile/internal/profile"
	"github.com/mithro/go-claude-profile/internal/sessions"
	"github.com/mithro/go-claude-profile/internal/term"
	"github.com/mithro/go-claude-profile/internal/tmux"
	"github.com/mithro/go-claude-profile/internal/tui"
	"github.com/mithro/go-claude-profile/internal/usage"
)

const (
	windowHere = tui.Here
	windowNew  = tui.NewWindow
)

func validWindow(w string) error {
	if w != "" && w != windowHere && w != windowNew {
		return usage.Errorf("--window is %q: it must be here or new", w)
	}
	return nil
}

// pickerTerminal is the terminal the full-screen picker is shown on, for
// the caller to close; or nil, and why the picker cannot be shown. A
// picker is for someone at a terminal: it is not put on the controlling
// terminal of a program whose stdin is a pipe or a file.
func pickerTerminal(d Deps) (tty *os.File, why string) {
	switch {
	case !d.StdinTTY():
		return nil, "stdin is not a terminal"
	case d.Env["TERM"] == "":
		return nil, "TERM is not set"
	case d.Env["TERM"] == "dumb":
		return nil, "TERM is dumb"
	}
	opened, err := d.OpenTTY()
	if err != nil {
		return nil, "there is no terminal"
	}
	if f, ok := opened.(*os.File); ok && term.IsTerminal(int(f.Fd())) {
		return f, ""
	}
	opened.Close()
	return nil, "there is no terminal"
}

// colourOn reports whether to colour what is written to w: only a
// terminal, and not when NO_COLOR is set.
func colourOn(d Deps, w io.Writer) bool {
	if d.Env["NO_COLOR"] != "" || d.Env["TERM"] == "dumb" {
		return false
	}
	f, ok := w.(*os.File)
	return ok && term.IsTerminal(int(f.Fd()))
}

// xterm is an account's xterm-256 colour: the one `list --json` reports,
// so the picker, the status line and the Chrome themes agree. 0 for no
// account.
func (w *world) xterm(account string) int {
	if account == "" {
		return 0
	}
	c, _ := w.cfg.ColourFor(account)
	return c.Xterm
}

// output runs a program and returns what it prints.
func (d Deps) output(env map[string]string, argv ...string) ([]byte, error) {
	var b bytes.Buffer
	err := d.Run(argv, launch.EnvList(env), nil, &b, io.Discard)
	return b.Bytes(), err
}

func (d Deps) tmuxRunner() tmux.Runner {
	return func(argv []string) ([]byte, error) { return d.output(d.Env, argv...) }
}

// panes lists the panes of every tmux server of this user.
func (d Deps) panes() []tmux.Pane {
	return tmux.AllPanes(d.tmuxRunner(), tmux.Sockets(d.Env, d.UID))
}

// installedVersion is the version of the claude a launch would run
// (claude_path, else PATH, else the native installer's ~/.local/bin):
// when that is, links followed, one of the native installer's
// versions/<version> files, its name, read without running anything;
// otherwise the first word of `claude --version`. "" when it cannot be
// had.
func installedVersion(d Deps, w *world, env map[string]string) string {
	claude, err := launch.ResolveClaude(w.cfg.ClaudePath, env["PATH"], w.home, d.Self)
	if err != nil {
		return ""
	}
	if real, err := filepath.EvalSymlinks(claude); err == nil {
		if v := sessions.VersionOf(real); v != "" {
			return v
		}
	}
	out, err := d.output(env, claude, "--version")
	if err != nil {
		return ""
	}
	fields := strings.Fields(string(out))
	if len(fields) == 0 {
		return ""
	}
	return fields[0]
}

// runningChromes says which of config.json's Chromes have a browser
// running.
func runningChromes(d Deps, w *world) map[string]bool {
	out := map[string]bool{}
	if len(w.cfg.Chromes) == 0 {
		return out
	}
	procs, err := chromeproc.Scan(chromeproc.Roots{ProcRoot: d.ProcRoot, UID: d.UID, Home: w.home, ConfigHome: filepath.Join(w.home, ".config")})
	if err != nil {
		return out
	}
	for _, n := range w.cfg.ChromeNames() {
		if _, ok := chromeproc.ByUserDataDir(procs, w.cfg.Chromes[n].UserDataDir(w.home, n)); ok {
			out[n] = true
		}
	}
	return out
}

// pickerRows turns the groups into the picker's left pane.
func pickerRows(w *world) []tui.Row {
	warnings := map[string]string{}
	for _, p := range w.profiles {
		switch {
		case p.Twin != "":
			warnings[p.Name] = "also on disk as " + w.tilde(p.Twin) + ": remove or merge one"
		case p.Mismatch():
			warnings[p.Name] = "expected " + p.Expected
		case p.Note != "":
			warnings[p.Name] = p.Note
		}
	}
	// Claude Desktop's profiles (default, and another name for its
	// directory) are a section of their own, first, each with the account
	// it is logged in to on the line below it (issue #68).
	var desktop, rows []tui.Row
	for _, g := range menu.Build(w.profiles, w.cfg) {
		x := w.xterm(g.Account)
		// The account alone: a pinned account with no profile yet shows
		// only its "+ new profile" row, which says as much.
		rows = append(rows, tui.Row{Kind: tui.RowHeading, Text: cmp.Or(g.Account, g.Heading), Account: g.Account, Xterm: x})
		// The account's own profile, named as the account, first: made,
		// or a row that makes it.
		own, ownRow := ownProfile(w, g.Account), -1
		if own != "" {
			if _, made := profile.Find(w.profiles, own); !made {
				rows = append(rows, tui.Row{Kind: tui.RowMake, Profile: own, Account: g.Account, Xterm: x, Own: true})
			} else {
				ownRow = len(rows)
			}
		}
		for _, e := range g.Entries {
			switch {
			case e.Item.Kind == menu.KindProfile && e.Reserved:
				account := cmp.Or(g.Account, "not logged in")
				if g.Account != "" {
					account = "as " + account
				}
				desktop = append(desktop,
					tui.Row{Kind: tui.RowProfile, Profile: e.Item.Profile, Account: g.Account, Xterm: x, Warn: warnings[e.Item.Profile], Reserved: true},
					tui.Row{Kind: tui.RowInfo, Text: account, Account: g.Account, Xterm: x})
			case e.Item.Kind == menu.KindProfile:
				r := tui.Row{Kind: tui.RowProfile, Profile: e.Item.Profile, Account: g.Account, Xterm: x, Warn: warnings[e.Item.Profile]}
				if ownRow >= 0 && e.Item.Profile == own {
					r.Own = true
					rows = slices.Insert(rows, ownRow, r)
				} else {
					rows = append(rows, r)
				}
			case e.Item.Kind == menu.KindNew:
				rows = append(rows, tui.Row{Kind: tui.RowNew, Account: e.Item.Account, Xterm: x})
			}
		}
	}
	if len(desktop) == 0 {
		return rows
	}
	heading := tui.Row{Kind: tui.RowHeading, Text: profile.DesktopHeading}
	return append(append([]tui.Row{heading}, desktop...), rows...)
}

// ownProfile is the name of the account's own profile, named as the
// account, when the account can have one: "" for no account, an address
// that is not a valid profile name (upper case in it, a reserved word),
// and a name in ignore_profiles, which is never made. A profile of that
// name logged in to another account, or to none, is that account's, or
// not logged in's, and not this one's: "" too, since it cannot be made.
// The name is the account's address or its dashed spelling, whichever is
// on disk (config.SameName); the address when neither is. One on disk
// under both spellings is no one's own until one is removed: "".
func ownProfile(w *world, account string) string {
	if account == "" || config.ValidProfileName(account) != nil || account == "default" || w.cfg.Ignores(account) {
		return ""
	}
	if p, ok := profile.Find(w.profiles, account); ok {
		// The monitor's rule too (profile.Profile.IsOwn).
		if p.Account != account || !p.IsOwn(w.cfg.Ignores) {
			return ""
		}
		return p.Name
	}
	return account
}

func pickerProfiles(w *world) map[string]tui.Profile {
	out := map[string]tui.Profile{}
	for _, p := range w.profiles {
		out[p.Name] = tui.Profile{Name: p.Name, Dir: p.Dir, Account: p.Account, Xterm: w.xterm(p.Account), Chromes: w.cfg.ProfileChromes(p.Name), Config: w.cfg.ProfileConf(p.Name).Config}
	}
	return out
}

func pickerChromes(w *world) []tui.Chrome {
	var out []tui.Chrome
	for _, n := range w.cfg.ChromeNames() {
		c := w.cfg.Chromes[n]
		out = append(out, tui.Chrome{Name: n, Kind: c.Kind(), Account: c.Account, Xterm: w.cfg.ChromeColour(n).Xterm})
	}
	return out
}

// describeLimit is how many of a profile's sessions have their transcript
// read for a label, newest first; the rest show their place and time only.
const describeLimit = 400

// loadPicker reads everything the picker shows and sends it on msgs as it
// becomes known, the profile named first before the others. Each message
// carries load, the number of this load, so that the picker can tell it
// from an earlier one's. It stops when done or cancel is closed, and closes
// finished when it has sent everything or stopped. Nothing here is needed
// for the first screen.
func loadPicker(d Deps, w *world, env map[string]string, first string, load int, msgs chan<- any, done, cancel <-chan struct{}) (finished <-chan struct{}) {
	var wg sync.WaitGroup
	fin := make(chan struct{})
	defer func() {
		go func() { wg.Wait(); close(fin) }()
	}()
	send := func(m any) bool {
		select {
		case msgs <- tui.MsgLoad{Load: load, Msg: m}:
			return true
		case <-done:
			return false
		case <-cancel:
			return false
		}
	}
	order := slices.Clone(w.profiles)
	slices.SortStableFunc(order, func(a, b profile.Profile) int {
		switch {
		case a.Name == first && b.Name != first:
			return -1
		case b.Name == first && a.Name != first:
			return 1
		}
		return 0
	})
	start := func(f func()) {
		wg.Add(1)
		go func() { defer wg.Done(); f() }()
	}
	start(func() { send(tui.MsgInstalled{Version: installedVersion(d, w, env)}) })
	start(func() { send(tui.MsgChromes{Running: runningChromes(d, w)}) })
	start(func() {
		for _, p := range order {
			if !send(tui.MsgInventory{Profile: p.Name, Inv: inventory.Read(p, w.home)}) {
				return
			}
		}
	})
	start(func() {
		if socket, pane, ok := tmux.Current(d.Env); ok {
			if !send(tui.MsgTmux{Session: tmux.SessionOf(d.tmuxRunner(), socket, pane)}) {
				return
			}
		}
		snap := sessions.Scan(w.profiles, d.ProcRoot, d.panes())
		if !send(tui.MsgSnapshot{Snap: snap}) {
			return
		}
		lists := map[string][]sessions.Session{}
		for _, p := range order {
			list, err := sessions.List(w.profiles, p.Name, snap)
			if err != nil {
				send(tui.MsgNote{Text: fmt.Sprintf("Cannot list the sessions of %s: %v", p.Name, err)})
			}
			lists[p.Name] = list
			if !send(tui.MsgSessions{Profile: p.Name, List: list}) {
				return
			}
		}
		for _, p := range order {
			for i, s := range lists[p.Name] {
				if i >= describeLimit {
					break
				}
				if s.Transcript == "" {
					continue
				}
				sessions.Describe(&s)
				if !send(tui.MsgDescribed{Profile: p.Name, ID: s.ID, Label: s.Label, Cwd: s.Cwd, Kind: s.LabelKind}) {
					return
				}
			}
		}
	})
	return fin
}

// errPickerQuit is what pick returns when the picker was left with q, Esc
// or Ctrl-C, or ended because the terminal hung up or on SIGTERM or
// SIGHUP. It is not printed: the exit status alone says that nothing
// was started.
var errPickerQuit = errors.New("the profile picker was quit")

// pick shows the full-screen picker on tty and turns what the user asked
// for into a selection.
func pick(d Deps, w *world, o launchOpts, note string, tty *os.File) (selection, error) {
	// This terminal's last choice, else the machine's: lastSeen.
	st := lastSeen(d, w)
	m := tui.New(pickerRows(w), pickerProfiles(w), st.Last)
	m.Can = abilities(d)
	m.MoveTo = migrateProfiles(w)
	m.Chromes, m.Home, m.Title = pickerChromes(w), w.home, note
	m.Configs = pickerConfigs(w)
	m.StartConfig = w.cfg.StartingConfig
	m.Colour = d.Env["NO_COLOR"] == ""
	m.LastDid = st.Did
	m.CheckName = func(name string) string {
		if err := checkNewProfile(w, name); err != nil {
			return err.Error()
		}
		return ""
	}
	_, _, m.InTmux = tmux.Current(d.Env)
	if win := startWindow(m.InTmux, st.Window, o.window); win != "" {
		m.Window = win
	}

	msgs := make(chan any, 64)
	done := make(chan struct{})
	var stopOnce sync.Once
	stop := func() { stopOnce.Do(func() { close(done) }) }
	defer stop()
	// From before the picker is up until what it started has finished.
	var bg backgroundActions
	bg.hold()
	// The loaders read a copy: choosing a Chrome replaces w.cfg below.
	loaded := *w
	cancel := make(chan struct{})
	loadPicker(d, &loaded, d.Env, m.Selected(), m.Load, msgs, done, cancel)
	var newCfg *config.File
	send := func(msg any) {
		go func() {
			select {
			case msgs <- msg:
			case <-done:
			}
		}()
	}
	stay := func(a tui.Action) {
		if a.Background() {
			bg.start(d, a, func(msg any) bool {
				select {
				case <-done:
					return false
				default:
				}
				select {
				case msgs <- msg:
					return true
				case <-done:
					return false
				}
			})
			return
		}
		switch a.Kind {
		case tui.ActRefresh:
			again := *w
			if newCfg != nil {
				again.cfg = newCfg
			}
			// The load before stops, and what it has already sent is
			// not listened to: it must not replace what this one finds.
			close(cancel)
			cancel = make(chan struct{})
			m.Load++
			loadPicker(d, &again, d.Env, m.Selected(), m.Load, msgs, done, cancel)
			if !a.Quiet {
				send(tui.MsgNote{Text: "Reloaded."})
			}
		case tui.ActSetChrome:
			if p, _ := profile.Find(w.profiles, a.Profile); p.Reserved() {
				send(tui.MsgNote{Text: "Not changed: " + w.reserved(p, "sets no Chrome").Error()})
				return
			}
			current := w.cfg
			if newCfg != nil {
				current = newCfg
			}
			if has := current.ProfileChromes(a.Profile); len(has) > 0 && has[0] == a.Chrome {
				send(tui.MsgNote{Text: fmt.Sprintf("%s is already the default Chrome of %s.", a.Chrome, a.Profile)})
				return
			}
			if err := config.SetDefaultChrome(config.Path(d.Env, w.home), w.home, a.Profile, a.Chrome); err != nil {
				send(tui.MsgNote{Text: "Not changed: " + err.Error()})
				return
			}
			cfg, err := config.Load(config.Path(d.Env, w.home), w.home)
			if err != nil {
				send(tui.MsgNote{Text: err.Error()})
				return
			}
			newCfg = cfg
			send(tui.MsgProfileChromes{Profile: a.Profile, Chromes: cfg.ProfileChromes(a.Profile)})
			note := fmt.Sprintf("%s is now the default Chrome of %s (new sessions; running ones keep theirs).", a.Chrome, a.Profile)
			if p, ok := profile.Find(w.profiles, a.Profile); ok {
				if ca := cfg.Chromes[a.Chrome].Account; ca != "" && p.Account != "" && !strings.EqualFold(ca, p.Account) {
					note = fmt.Sprintf("%s is now the default Chrome of %s. Note: it is logged in as %s, the profile as %s.", a.Chrome, a.Profile, ca, p.Account)
				}
			}
			send(tui.MsgNote{Text: note})
		}
	}
	var act tui.Action
	var err error
	for {
		act, err = tui.Run(tty, m, msgs, stay)
		if err != nil || act.Kind != tui.ActSettings {
			break
		}
		// The editor has the terminal, then the picker again, with what
		// was changed. Nothing runs in the background (the picker gives
		// no settings while an action does), so the ending signals are let
		// go meanwhile: one sent then is not swallowed. One that came
		// before ends the picker as it would have.
		if sig := bg.release(); sig != nil {
			act = tui.Action{Kind: tui.ActQuit}
			if sig == syscall.SIGINT || sig == syscall.SIGQUIT {
				act.Signal = sig
			}
			break
		}
		err := editSettings(d, w, act.Profile, tty)
		bg.hold()
		if err != nil {
			send(tui.MsgNote{Text: err.Error()})
			continue
		}
		stay(tui.Action{Kind: tui.ActRefresh})
	}
	// An action still running (the picker was ended by a signal or by its
	// terminal going away) is waited for, and says on stderr what it did,
	// as does one whose end the picker did not take: once they have all
	// ended, what is left unread in msgs is all they will put there.
	stop()
	sig := bg.end(d, func() {
		for {
			select {
			case msg := <-msgs:
				if dm, ok := msg.(tui.MsgDone); ok {
					bg.addLate(dm.Note)
				}
			default:
				return
			}
		}
	}, act.Signal)
	if sig != nil {
		raiseSignal(sig)
	}
	if newCfg != nil {
		w.cfg = newCfg // the launch below passes the profile's new Chromes on
	}
	if err != nil {
		return selection{}, fmt.Errorf("the profile picker: %w", err)
	}
	switch act.Kind {
	case tui.ActLaunch, tui.ActResume:
		sel := selection{profile: act.Profile, args: o.args, remember: act.Remember, did: act.Did,
			window: act.Window, windowChoice: act.WindowChoice}
		if act.Kind == tui.ActResume {
			// What the picker shows was read when it loaded: the session
			// may have been resumed somewhere else since.
			if err := notRunning(d, w, act.Session.ID); err != nil {
				return selection{}, err
			}
			// The picker may be shown because a --resume named no
			// session: the one chosen here takes its place.
			sel.args = append([]string{"--resume", act.Session.ID}, withoutResume(o.args)...)
			if sel.dir = sessions.LaunchDir(act.Session); sel.dir == "" {
				warn(d, "the directory session %s was started in is gone; Claude may not find it from here", act.Session.ID)
			}
		}
		return sel, nil
	case tui.ActNewProfile:
		if err := createProfile(d, w, act.Name, act.Account, act.Config); err != nil {
			return selection{}, err
		}
		return selection{profile: act.Name, args: o.args, remember: menu.Item{Kind: menu.KindProfile, Profile: act.Name}.Key(),
			did: tui.DoNew, window: act.Window, windowChoice: act.WindowChoice}, nil
	case tui.ActGoto:
		s := act.Session
		return selection{instead: func() int { return gotoSession(d, s) }}, nil
	case tui.ActQuit:
		return selection{}, errPickerQuit
	}
	// An action that ends the picker and is not named above: said, so
	// that one added to the picker and forgotten here is not a silent
	// exit.
	return selection{}, fmt.Errorf("the profile picker: unknown picker action %d", act.Kind)
}

// launchInWindow opens a new tmux window that runs this program again for
// the same profile and arguments. The window starts from tmux's
// own environment, so the new session inherits nothing from the session
// the request came from.
// before, unless nil, runs once nothing is left here that can refuse the
// window, just before tmux replaces this process: there is no after to do
// it in. The launch itself can still be refused in the window, and is
// remembered there (launchClaude).
func launchInWindow(d Deps, profileName, dir string, args []string, before func()) int {
	socket, _, ok := tmux.Current(d.Env)
	if !ok {
		return fail(d, usage.Errorf("--window new needs tmux: this is not inside a tmux session"))
	}
	tmuxPath, err := d.LookPath("tmux")
	if err != nil {
		return fail(d, fmt.Errorf("tmux: %w", err))
	}
	cmd := append([]string{d.Self, "run", "--profile", profileName, "--"}, args...)
	if dir == "" {
		dir = d.Env["PWD"]
	}
	argv := tmux.NewWindow(socket, profileName, dir, cmd)
	if before != nil {
		before()
	}
	err = d.Exec(tmuxPath, argv, launch.EnvList(d.Env))
	return fail(d, fmt.Errorf("exec %s: %w", tmuxPath, err))
}

// gotoSession brings the user to the tmux window a session runs or waits
// in.
func gotoSession(d Deps, s sessions.Session) int {
	attach, env, err := gotoWindow(d, s)
	if err != nil {
		return fail(d, err)
	}
	if attach == nil {
		return exitOK
	}
	tmuxPath, err := d.LookPath("tmux")
	if err != nil {
		return fail(d, fmt.Errorf("tmux: %w", err))
	}
	err = d.Exec(tmuxPath, attach, env)
	return fail(d, fmt.Errorf("exec %s: %w", tmuxPath, err))
}

// gotoWindow does what brings tmux to the session's window, up to giving
// the terminal away: when that is needed (this is not inside tmux), attach
// is the tmux command to exec, with the environment to exec it in; nil
// when it is already done. It prints nothing, so the monitor can call it.
func gotoWindow(d Deps, s sessions.Session) (attach []string, env []string, err error) {
	if s.Tmux == nil {
		return nil, nil, fmt.Errorf("session %s is not in a tmux window", s.ID)
	}
	run := d.tmuxRunner()
	mine, same := "", false
	if socket, pane, ok := tmux.Current(d.Env); ok && socket == s.Tmux.Socket {
		mine = tmux.SessionOf(run, socket, pane)
		for _, p := range d.panes() {
			if p.Socket == socket && p.Session == mine && p.WindowID == s.Tmux.WindowID {
				same = true
			}
		}
	}
	cmds, exec := tmux.Goto(*s.Tmux, d.Env, mine, same)
	last := len(cmds)
	if exec {
		last--
	}
	for _, c := range cmds[:last] {
		// The commands' own complaints go in the error, not to stderr:
		// under the monitor that is the screen.
		var msg strings.Builder
		if err := d.Run(c, launch.EnvList(d.Env), nil, io.Discard, &msg); err != nil {
			if text := strings.TrimSpace(msg.String()); text != "" {
				err = fmt.Errorf("%w: %s", err, text)
			}
			return nil, nil, fmt.Errorf("%s: %w", strings.Join(c, " "), err)
		}
	}
	if !exec {
		return nil, nil, nil
	}
	// Attaching from inside another server's session is refused while
	// TMUX names that server.
	clean := map[string]string{}
	for k, v := range d.Env {
		if k != "TMUX" && k != "TMUX_PANE" {
			clean[k] = v
		}
	}
	return cmds[last], launch.EnvList(clean), nil
}

// settingsPath is the settings.json Claude Code reads for every session of
// the profile.
func settingsPath(p profile.Profile) string { return filepath.Join(p.Dir, "settings.json") }

// openSettings opens the profile's settings.json in the user's editor
// (VISUAL, else EDITOR, else sensible-editor, editor, vi).
func openSettings(d Deps, w *world, name string) int {
	bin, argv, err := editorFor(d, w, name)
	if err != nil {
		return fail(d, err)
	}
	// Here the editor replaces this process: there is no after.
	recordProfile(d, w, name, "")
	err = d.Exec(bin, argv, launch.EnvList(d.Env))
	return fail(d, fmt.Errorf("exec %s: %w", bin, err))
}

// editSettings runs the editor on the profile's settings.json and comes
// back when it ends: the picker goes on after it.
func editSettings(d Deps, w *world, name string, tty *os.File) error {
	bin, argv, err := editorFor(d, w, name)
	if err != nil {
		return err
	}
	if err := d.Run(append([]string{bin}, argv[1:]...), launch.EnvList(d.Env), tty, tty, tty); err != nil {
		return fmt.Errorf("%s: %w", argv[0], err)
	}
	return nil
}

// editorFor is the editor's program and its arguments for the profile's
// settings.json.
func editorFor(d Deps, w *world, name string) (bin string, argv []string, err error) {
	p, err := w.lookup(name)
	if err != nil {
		return "", nil, err
	}
	if p.Reserved() {
		return "", nil, w.reserved(p, "edits no settings")
	}
	path := settingsPath(p)
	var editor []string
	for _, v := range []string{"VISUAL", "EDITOR"} {
		f, err := splitCommand(d.Env[v])
		if err != nil {
			return "", nil, fmt.Errorf("%s (%s): %w", v, d.Env[v], err)
		}
		if len(f) > 0 {
			editor = f
			break
		}
	}
	if editor == nil {
		for _, c := range []string{"sensible-editor", "editor", "vi"} {
			if _, err := d.LookPath(c); err == nil {
				editor = []string{c}
				break
			}
		}
	}
	if editor == nil {
		return "", nil, fmt.Errorf("no editor: set EDITOR (the file is %s)", path)
	}
	bin, err = d.LookPath(editor[0])
	if err != nil {
		return "", nil, fmt.Errorf("%s: %w (the file is %s)", editor[0], err, path)
	}
	return bin, append(slices.Clone(editor), path), nil
}

// splitCommand splits the value of EDITOR or VISUAL into a program and its
// arguments as a shell would split it into words: white space separates,
// single quotes keep everything, double quotes keep all but a backslash
// before a quote, a backslash, $ or `, and a backslash outside quotes keeps the
// next character. Nothing is expanded and no shell is run.
func splitCommand(s string) ([]string, error) {
	var words []string
	var cur strings.Builder
	in, quote := false, rune(0)
	r := []rune(s)
	for i := 0; i < len(r); i++ {
		c := r[i]
		switch {
		case quote == '\'':
			if c == '\'' {
				quote = 0
			} else {
				cur.WriteRune(c)
			}
		case quote == '"':
			switch {
			case c == '"':
				quote = 0
			case c == '\\' && i+1 < len(r) && strings.ContainsRune("\"\\$`", r[i+1]):
				i++
				cur.WriteRune(r[i])
			default:
				cur.WriteRune(c)
			}
		case c == '\'' || c == '"':
			quote, in = c, true
		case c == '\\':
			if i+1 >= len(r) {
				return nil, errors.New("a backslash at the end")
			}
			i++
			cur.WriteRune(r[i])
			in = true
		case c == ' ' || c == '\t' || c == '\n':
			if in {
				words = append(words, cur.String())
				cur.Reset()
				in = false
			}
		default:
			cur.WriteRune(c)
			in = true
		}
	}
	if quote != 0 {
		return nil, errors.New("a quote that is not closed")
	}
	if in {
		words = append(words, cur.String())
	}
	return words, nil
}

// notRunning is an error when the session with that ID is running now.
func notRunning(d Deps, w *world, id string) error {
	for _, s := range sessions.Scan(w.profiles, d.ProcRoot, d.panes()).Live {
		if s.ID == id {
			return fmt.Errorf("session %s is already running (PID %d): %s goto %s", s.ID, s.PID, toolName, s.ID)
		}
	}
	return nil
}

// withoutResume is args without Claude's --resume (or -r) and its value,
// read as resume.Value reads them; what follows "--" is left alone.
func withoutResume(args []string) []string {
	out := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--":
			return append(out, args[i:]...)
		case strings.HasPrefix(a, "--resume="):
		case a == "--resume" || a == "-r":
			if i+1 < len(args) && args[i+1] != "" && !strings.HasPrefix(args[i+1], "-") {
				i++
			}
		default:
			out = append(out, a)
		}
	}
	return out
}

// startWindow is where the picker starts sessions until Tab says
// otherwise: what --window asked for now, else what was remembered; ""
// for the picker's own default. A new window needs tmux.
func startWindow(inTmux bool, remembered, asked string) string {
	switch {
	case asked == windowHere:
		return windowHere
	case asked == windowNew && inTmux:
		return windowNew
	case asked == "" && remembered == windowNew && inTmux:
		return windowNew
	}
	return ""
}

// abilities is what the screens' menus may offer beyond what claude-profile
// does itself: suspend and restart when claude-suspend (go-tmux-saver) is on
// PATH.
func abilities(d Deps) tui.Abilities {
	_, err := d.LookPath("claude-suspend")
	return tui.Abilities{Suspend: err == nil}
}

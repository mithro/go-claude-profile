package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/mithro/go-claude-profile/internal/chrome/state"
	"github.com/mithro/go-claude-profile/internal/chromeproc"
	"github.com/mithro/go-claude-profile/internal/monitor"
	"github.com/mithro/go-claude-profile/internal/tmux"
	"github.com/mithro/go-claude-profile/internal/xdg"
)

// monitorColumns is what the monitor remembers: its columns in their order,
// and which of them it hides.
type monitorColumns struct {
	Columns []string `json:"columns"`
	Hidden  []string `json:"hidden"`
}

// monitorStatePath is where the monitor's columns are remembered, beside
// the picker's last choice.
func monitorStatePath(env map[string]string, home string) string {
	base := xdg.Dir(env, "XDG_STATE_HOME", filepath.Join(home, ".local", "state"))
	return filepath.Join(base, "claude-profile", "monitor.json")
}

// loadMonitorColumns reads what was remembered; nothing, if nothing was or
// the file does not parse (saveMonitorColumns never leaves half a file).
func loadMonitorColumns(path string) monitorColumns {
	var c monitorColumns
	if data, err := os.ReadFile(path); err == nil {
		if json.Unmarshal(data, &c) != nil {
			c = monitorColumns{}
		}
	}
	return c
}

// saveMonitorColumns remembers c: a temporary file beside the file, renamed
// over it, so that a reader sees the one before or the one after.
func saveMonitorColumns(path string, c monitorColumns) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".monitor-*.json")
	if err != nil {
		return err
	}
	if _, err := tmp.Write(append(data, '\n')); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	return nil
}

// shownColumns are the columns in their remembered order, less the hidden.
func shownColumns(c monitorColumns) []string {
	order := monitor.CleanOrder(c.Columns)
	for _, id := range monitor.ColumnIDs() {
		if !containsString(order, id) {
			order = append(order, id)
		}
	}
	var shown []string
	for _, id := range order {
		if !containsString(c.Hidden, id) {
			shown = append(shown, id)
		}
	}
	return shown
}

func containsString(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// monitorInputs are what a reading needs beyond the sessions: where the
// Chromes' grants are, the Chromes config.json names and where to find
// them running, and the installed Claude Code, asked for again at most once
// a minute (it updates itself while sessions run).
type monitorInputs struct {
	grants      *state.Paths
	chromes     []monitor.KnownChrome
	chromeRoots *chromeproc.Roots
	installed   func() string
}

func newMonitorInputs(d Deps, w *world) monitorInputs {
	in := monitorInputs{}
	if p, err := state.NewPaths(d.Env); err == nil {
		in.grants = &p
		in.chromeRoots = &chromeproc.Roots{ProcRoot: d.ProcRoot, UID: d.UID, Home: w.home, ConfigHome: p.ConfigHome}
	}
	for _, name := range w.cfg.ChromeNames() {
		c := w.cfg.Chromes[name]
		in.chromes = append(in.chromes, monitor.KnownChrome{Name: name, Account: c.Account, Dir: c.UserDataDir(w.home, name)})
	}
	var version string
	var asked time.Time
	in.installed = func() string {
		if asked.IsZero() || time.Since(asked) >= time.Minute {
			version, asked = installedVersion(d, w, d.Env), time.Now()
		}
		return version
	}
	return in
}

// monitorWindowName is the tmux window's name while the monitor is shown
// in it.
const monitorWindowName = "claude monitor"

// nameTmuxWindow names the tmux window the monitor runs in "claude
// monitor", and returns what puts the window back as it was: its name
// (or tmux naming it itself, when automatic-rename was on) and its own
// automatic-rename. Outside tmux it does nothing.
func nameTmuxWindow(d Deps) (restore func()) {
	restore = func() {}
	socket, pane, ok := tmux.Current(d.Env)
	if !ok || pane == "" {
		return restore
	}
	run := func(args ...string) (string, error) {
		out, err := d.output(d.Env, append([]string{"tmux", "-S", socket}, args...)...)
		return strings.TrimSpace(string(out)), err
	}
	// The window's name and whether tmux names it itself, to give back on
	// leaving.
	was, err := run("display-message", "-p", "-t", pane, "#{automatic-rename} #{window_name}")
	if err != nil {
		return restore
	}
	auto, old, _ := strings.Cut(was, " ")
	// Whether the window has the option itself, or takes the global one:
	// it is given back the same way, so that a later global setting
	// still reaches it (rename-window sets it off on the window).
	own, err := run("show-options", "-w", "-q", "-v", "-t", pane, "automatic-rename")
	if err != nil {
		return restore
	}
	if old == monitorWindowName {
		return restore
	}
	if _, err := run("rename-window", "-t", pane, monitorWindowName); err != nil {
		return restore
	}
	return func() {
		// Back as it was, unless someone has named the window since.
		name, err := run("display-message", "-p", "-t", pane, "#{window_name}")
		if err != nil || name != monitorWindowName {
			return
		}
		if auto != "1" {
			// tmux will not name it again: the old name is given back.
			_, _ = run("rename-window", "-t", pane, old)
		}
		if own == "" {
			_, _ = run("set-option", "-w", "-u", "-t", pane, "automatic-rename")
		} else {
			_, _ = run("set-option", "-w", "-t", pane, "automatic-rename", own)
		}
	}
}

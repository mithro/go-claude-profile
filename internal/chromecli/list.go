package chromecli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"github.com/mithro/go-claude-profile/internal/chrome/discovery"
	"github.com/mithro/go-claude-profile/internal/usage"
	"github.com/mithro/go-claude-profile/internal/xdg"
)

func init() {
	register(command{"list", "every Chrome user-data-dir on this host [--json]", cmdList})
}

func cmdList(args []string, d Deps) int {
	fs := flag.NewFlagSet("list", flag.ContinueOnError)
	fs.SetOutput(d.Stderr)
	asJSON := fs.Bool("json", false, "print JSON")
	if code, ok := parseFlags(fs, args); !ok {
		return code
	}
	if fs.NArg() != 0 {
		return fail(d, usage.Errorf("list takes no arguments"))
	}
	home := d.Env["HOME"]
	if home == "" {
		return fail(d, errors.New("HOME is not set"))
	}
	cfg := xdg.Dir(d.Env, "XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	rep := discovery.Collect(discovery.Roots{Home: home, ConfigHome: cfg, ProcRoot: d.ProcRoot, Hostname: d.Hostname})
	if *asJSON {
		return writeJSON(d, rep)
	}
	printTable(d.Stdout, rep, home)
	return exitOK
}

// lockFlags is what the running column says about a lock; nothing for none
// and live.
var lockFlags = map[string]string{
	"held":       "lock held",
	"stale":      "STALE LOCK",
	"other_host": "lock: other host",
	"missing":    "NO LOCK",
	"mismatch":   "LOCK MISMATCH",
	"malformed":  "lock malformed",
	"unreadable": "lock unreadable",
}

var lockNotes = map[string]string{
	"held":       "SingletonLock is held: %s.",
	"stale":      "SingletonLock is stale: %s.",
	"other_host": "SingletonLock is from another host: %s.",
	"missing":    "no SingletonLock: %s.",
	"mismatch":   "SingletonLock does not match the running browser: %s.",
	"malformed":  "SingletonLock is malformed: %s.",
	"unreadable": "SingletonLock could not be read: %s.",
}

func or(s *string, dflt string) string {
	if s == nil {
		return dflt
	}
	return *s
}

func printTable(w io.Writer, rep discovery.Report, home string) {
	tilde := newTilde(home)
	rows := [][]string{{"KIND", "USER-DATA-DIR", "PROFILE", "NAME", "CHROME ACCOUNT", "SYNC", "RUNNING", "WINDOWS", "CLAUDE EXT"}}
	missing := 0
	for _, d := range rep.UserDataDirs {
		run := "no"
		if b := d.Running; b != nil {
			run = fmt.Sprintf("pid %d", b.PID)
			if b.CDPPort != nil {
				run += fmt.Sprintf(" cdp %d", *b.CDPPort)
			}
			if b.Display != nil {
				run += " " + *b.Display
			}
		}
		if f := lockFlags[d.Lock.State]; f != "" {
			run += ", " + f
		}
		kind := d.Kind
		if d.Chrome != "" {
			kind += " " + d.Chrome
		}
		first := true
		for _, p := range d.Profiles {
			if !p.Exists {
				missing++
				continue
			}
			k, dir, r := kind, tilde(d.Path), run
			if !first {
				k, dir, r = "", "", ""
			}
			first = false
			rows = append(rows, []string{k, dir, p.Dir, or(p.Name, ""), or(p.ChromeSignin, "-"), syncCell(p.Sync), r,
				windowsCell(d.Running != nil, p.WindowsOpen), extensionCell(p.ClaudeExtension)})
		}
	}
	writeRows(w, rows)

	var notes []string
	if missing > 0 {
		notes = append(notes, fmt.Sprintf("%d profile(s) listed in a Local State but missing on disk were left out (see --json).", missing))
	}
	notes = append(notes, lockNoteLines(rep, tilde)...)
	for _, e := range rep.Errors {
		where := ""
		if e.UserDataDir != nil {
			where = tilde(*e.UserDataDir) + ": "
		}
		notes = append(notes, "Could not read "+where+e.Error)
	}
	for _, u := range rep.UnmatchedRunning {
		notes = append(notes, fmt.Sprintf("Running Chrome with no readable profile list: pid %d %s", u.PID, tilde(u.UserDataDir)))
	}
	for _, d := range rep.UserDataDirs {
		if d.Running != nil && !anyExists(d) {
			notes = append(notes, fmt.Sprintf("Running Chrome with no readable profile: pid %d %s", d.Running.PID, tilde(d.Path)))
		}
	}
	if len(notes) > 0 {
		fmt.Fprintln(w)
		for _, n := range notes {
			fmt.Fprintln(w, clean(n))
		}
	}
}

func syncCell(on *bool) string {
	switch {
	case on == nil:
		return "-"
	case *on:
		return "on"
	}
	return "off"
}

func windowsCell(running, open bool) string {
	switch {
	case !running:
		return ""
	case open:
		return "open"
	}
	return "-"
}

func extensionCell(e discovery.Extension) string {
	if !e.Installed {
		return "-"
	}
	cell := or(e.Version, "?")
	if e.Enabled != nil && !*e.Enabled {
		cell += " disabled"
	}
	return cell
}

// writeRows writes cleaned cells in columns two spaces apart, padded by
// display width, with no trailing spaces.
func writeRows(w io.Writer, rows [][]string) {
	var widths []int
	for _, row := range rows {
		for i := range row {
			row[i] = clean(row[i])
			if i >= len(widths) {
				widths = append(widths, 0)
			}
			widths[i] = max(widths[i], width(row[i]))
		}
	}
	for _, row := range rows {
		var b strings.Builder
		for i, c := range row {
			b.WriteString(c)
			if i < len(row)-1 {
				b.WriteString(strings.Repeat(" ", widths[i]-width(c)+2))
			}
		}
		fmt.Fprintln(w, strings.TrimRight(b.String(), " "))
	}
}

func anyExists(d discovery.UserDataDir) bool {
	for _, p := range d.Profiles {
		if p.Exists {
			return true
		}
	}
	return false
}

// lockNoteLines is a line for each directory whose lock is not normal,
// except that stale locks, which every browser that did not exit cleanly
// leaves behind, share one line once there is more than one: the running
// column already says which directories they are. A directory with no row
// in the table keeps its own line.
func lockNoteLines(rep discovery.Report, tilde func(string) string) []string {
	type note struct {
		countable bool
		line      string
	}
	var notes []note
	counted := 0
	for _, d := range rep.UserDataDirs {
		format, ok := lockNotes[d.Lock.State]
		if !ok {
			continue
		}
		countable := d.Lock.State == "stale" && anyExists(d)
		if countable {
			counted++
		}
		notes = append(notes, note{countable, tilde(d.Path) + ": " + fmt.Sprintf(format, or(d.Lock.Detail, ""))})
	}
	var out []string
	for _, n := range notes {
		if counted < 2 || !n.countable {
			out = append(out, n.line)
		}
	}
	if counted >= 2 {
		out = append(out, fmt.Sprintf("%d user-data-dirs have a stale SingletonLock (STALE LOCK above): each names "+
			"a process on this host that is gone or is not using that directory (see --json).", counted))
	}
	return out
}

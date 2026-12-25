package cli

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/mithro/go-claude-profile/internal/monitor"
	"github.com/mithro/go-claude-profile/internal/sessions"
	"github.com/mithro/go-claude-profile/internal/term"
	"github.com/mithro/go-claude-profile/internal/tmux"
	"github.com/mithro/go-claude-profile/internal/tui"
	"github.com/mithro/go-claude-profile/internal/usage"
)

func init() {
	register(command{"monitor", "what every running session uses, against its limits, read again every 5 s while looked at: monitor [--once | --json | --html [--output FILE] | --serve [--listen ADDR]] [--no-open] [--sample DURATION]", cmdMonitor})
}

// How often the screen is read again: while its terminal has the focus,
// and while it has not. Tests make them short.
var (
	monitorFast = 5 * time.Second
	monitorSlow = 15 * time.Minute
)

// monitorSleep waits between the two readings a CPU rate needs; tests
// replace it.
var monitorSleep = time.Sleep

// monitorOutput is `monitor --json`. Every key is always present.
type monitorOutput struct {
	monitor.Snapshot
	// SampleMS is how long the CPU rates were measured over; 0 when
	// there was one reading only and every cpu_percent is null.
	SampleMS int64 `json:"sample_ms"`
}

func cmdMonitor(args []string, d Deps) int {
	fs := flag.NewFlagSet("monitor", flag.ContinueOnError)
	fs.SetOutput(d.Stderr)
	asJSON := fs.Bool("json", false, "print one reading as JSON")
	once := fs.Bool("once", false, "print one reading as a table")
	asHTML := fs.Bool("html", false, "write one reading as an HTML page and open it in the browser")
	serve := fs.Bool("serve", false, "serve the page on this machine, read again every 5 s while it is looked at")
	output := fs.String("output", "", "with --html: the `file` to write (- for standard output); monitor.html in the state directory when not given")
	listen := fs.String("listen", "127.0.0.1:0", "with --serve: the loopback `address` to listen on (port 0 for a free one)")
	noOpen := fs.Bool("no-open", false, "with --html or --serve: do not open the page in the browser")
	sample := fs.Duration("sample", time.Second, "how long to measure CPU rates over for --once, --json and --html (0 for one reading and no rates)")
	if code, ok := parseFlags(fs, args); !ok {
		return code
	}
	given := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { given[f.Name] = true })
	modes := 0
	for _, on := range []bool{*asJSON, *once, *asHTML, *serve} {
		if on {
			modes++
		}
	}
	switch {
	case fs.NArg() != 0:
		return fail(d, usage.Errorf("monitor takes no arguments"))
	case modes > 1:
		return fail(d, usage.Errorf("--once, --json, --html and --serve are four ways to show readings: give one"))
	case given["output"] && !*asHTML:
		return fail(d, usage.Errorf("--output goes with --html"))
	case given["listen"] && !*serve:
		return fail(d, usage.Errorf("--listen goes with --serve"))
	case *noOpen && !*asHTML && !*serve:
		return fail(d, usage.Errorf("--no-open goes with --html or --serve"))
	case given["sample"] && *serve:
		return fail(d, usage.Errorf("--sample does not go with --serve: its rates are over the time between two readings"))
	case *sample < 0:
		return fail(d, usage.Errorf("--sample must not be negative"))
	}
	w, err := load(d)
	if err != nil {
		return fail(d, err)
	}
	read := monitorReader(d, w)
	statePath := monitorStatePath(d.Env, w.home)
	if *serve {
		return monitorServe(d, w, read, statePath, *listen, *noOpen)
	}
	if !*asJSON && !*once && !*asHTML {
		return monitorScreen(d, w, read, statePath)
	}
	// The first of two readings is only for the rates, and is made
	// without the transcripts: reading those takes seconds, which would
	// make the time the rates are measured over something else than
	// --sample.
	var snap monitor.Snapshot
	if *sample > 0 {
		read(true)
		monitorSleep(*sample)
	}
	snap = read(false)
	if *asHTML {
		return monitorHTML(d, w, snap, shownColumns(loadMonitorColumns(statePath)), *output, *noOpen)
	}
	if *asJSON {
		data, err := json.MarshalIndent(monitorOutput{Snapshot: snap, SampleMS: sample.Milliseconds()}, "", "  ")
		if err != nil {
			return fail(d, err)
		}
		fmt.Fprintln(d.Stdout, string(data))
		return exitOK
	}
	printTable(d, monitor.Rows(snap), statePath)
	if note := snap.RestartNote(); note != "" {
		fmt.Fprintln(d.Stdout, "\n"+note+".")
	}
	return exitOK
}

// printTable prints rows as a table: the heading, then a line each. The
// columns are the ones the screen was left with: as many as fit a
// terminal, and all of them when not on one (a pipe, a file).
func printTable(d Deps, rows []monitor.Row, statePath string) {
	v := monitor.View{Order: shownColumns(loadMonitorColumns(statePath)), Where: monitor.WhereWidth(rows)}
	v.Width = v.FullWidth()
	if f, ok := d.Stdout.(interface{ Fd() uintptr }); ok {
		if cols, _, err := term.Size(int(f.Fd())); err == nil && cols > 0 {
			v.Width = cols
		}
	}
	fmt.Fprintln(d.Stdout, strings.TrimRight(monitor.Head(v), " "))
	for _, row := range rows {
		fmt.Fprintln(d.Stdout, strings.TrimRight(row.Text(v), " "))
	}
}

// monitorReader is what makes this machine's readings, each one's rates
// worked out from the one before. It is not to be called twice at once.
func monitorReader(d Deps, w *world) func(noTranscripts bool) monitor.Snapshot {
	m := monitor.New()
	extra := newMonitorInputs(d, w)
	return func(noTranscripts bool) monitor.Snapshot {
		scan := sessions.Scan(w.profiles, d.ProcRoot, d.panes())
		return m.Take(monitor.Input{Profiles: w.profiles, Ignores: w.cfg.Ignores, Live: scan.Live, Suspended: scan.Suspended,
			ProcRoot: d.ProcRoot, CgroupRoot: d.CgroupRoot, UID: d.UID, Now: time.Now(), NoTranscripts: noTranscripts,
			Home: w.home, Installed: extra.installed(), Grants: extra.grants, Chromes: extra.chromes, ChromeRoots: extra.chromeRoots})
	}
}

// monitorScreen shows the readings on the terminal until q. A reading is
// made every monitorFast while the terminal has the focus and every
// monitorSlow while it has not, and at once when it gets the focus back
// or r is pressed.
func monitorScreen(d Deps, w *world, read func(noTranscripts bool) monitor.Snapshot, statePath string) int {
	return runMonitorScreen(d, w, statePath, screenFeed{command: "monitor",
		reading: func(noTranscripts bool) any { return tui.MsgMonitor{Snap: read(noTranscripts), Full: !noTranscripts} }})
}

// screenFeed is what the monitor's screen shows: monitor's readings of
// this machine, or global-monitor's of several.
type screenFeed struct {
	// command is the command whose screen it is, for what is said where
	// the screen cannot open.
	command string
	// reading makes a reading and returns the message that shows it. It
	// is never called twice at once.
	reading func(noTranscripts bool) any
	// setup is called with the screen before it is shown, and returns
	// what is to be done when it has gone; nil for nothing.
	setup func(m *tui.Monitor) (after func())
	// also, when not nil, runs beside the readings until done is closed,
	// and sends what else there is to show.
	also func(send func(msg any) bool, done <-chan struct{})
}

// runMonitorScreen is the screen and its timer, for whatever feeds it.
func runMonitorScreen(d Deps, w *world, statePath string, feed screenFeed) int {
	tty, why := pickerTerminal(d)
	if tty == nil {
		return fail(d, usage.Errorf("the monitor's screen cannot open (%s): use %s %s --once for one reading as a table, or --json", why, toolName, feed.command))
	}
	defer tty.Close()
	m := tui.NewMonitor()
	if feed.setup != nil {
		if after := feed.setup(m); after != nil {
			defer after()
		}
	}
	m.Can = abilities(d)
	m.MoveTo = migrateProfiles(w)
	saved := loadMonitorColumns(statePath)
	m.SetColumns(saved.Columns, saved.Hidden)
	fast, slow := monitorFast, monitorSlow
	m.Colour, m.Fast, m.Slow = colourOn(d, tty), fast, slow
	for _, p := range w.profiles {
		m.Xterm[p.Account] = w.xterm(p.Account)
	}
	msgs := make(chan any)
	wake := make(chan struct{}, 1)
	done := make(chan struct{})
	send := func(msg any) bool {
		select {
		case msgs <- msg:
			return true
		case <-done:
			return false
		}
	}
	go func() {
		// Something to look at straight away: the first reading of many
		// long transcripts takes seconds.
		if !send(feed.reading(true)) {
			return
		}
		for {
			if !send(feed.reading(false)) {
				return
			}
			// The wait is looked at again every second: losing the focus
			// makes it longer, and getting it back ends it (wake).
			for start := time.Now(); ; {
				every := slow
				if m.Viewed.Load() {
					every = fast
				}
				left := every - time.Since(start)
				if left <= 0 {
					break
				}
				woken := false
				select {
				case <-wake:
					woken = true
				case <-done:
					return
				case <-time.After(min(left, time.Second)):
				}
				if woken {
					break
				}
			}
		}
	}()
	if feed.also != nil {
		go feed.also(send, done)
	}
	var bg backgroundActions
	var saveErr error
	stay := func(a tui.Action) {
		if a.Kind == tui.ActColumns {
			// Kept for the next time; one that cannot be is said on
			// leaving, not in the middle of the screen.
			order, hidden := m.Columns()
			saveErr = saveMonitorColumns(statePath, monitorColumns{Columns: order, Hidden: hidden})
		}
		if a.Kind == tui.ActGoto {
			// The monitor goes on: tmux is told to show the session's
			// window, and a failure is said on the monitor's footer. Not
			// by stderr, which is the screen, and not by a send from
			// here, which is the loop that reads msgs.
			attach, _, err := gotoWindow(d, a.Session)
			if err == nil && attach != nil {
				err = gotoElsewhere(d.Env, a.Session)
			}
			if err != nil {
				go send(tui.MsgNote{Text: err.Error()})
			}
		}
		if a.Background() {
			bg.start(d, a, send)
		}
		if a.Kind == tui.ActRefresh {
			select {
			case wake <- struct{}{}:
			default: // one is already asked for
			}
		}
	}
	// Deferred: a panic in the screen ends it too, and the window gets
	// its name back. Given back once, and before a signal ends the
	// process.
	rename := sync.OnceFunc(nameTmuxWindow(d))
	defer rename()
	// From before the screen is up until what it started has finished.
	bg.hold()
	act, err := tui.RunScreen(tty, m, msgs, stay, tui.MonitorEnter, tui.MonitorLeave)
	// The reader is not waited for: a reading in hand may take seconds,
	// and it only reads.
	close(done)
	// An action still running (the monitor was ended by a signal or by its
	// terminal going away: closing its tmux window) is waited for, and
	// says on stderr what it did.
	// What is put back and said on leaving is done before a signal that
	// ended it ends the process.
	sig := bg.end(d, nil, act.Signal)
	rename()
	if saveErr != nil {
		fmt.Fprintf(d.Stderr, "%s: the columns' order could not be kept: %v\n", toolName, saveErr)
	}
	if sig != nil {
		raiseSignal(sig)
	}
	if err != nil {
		return fail(d, err)
	}
	return exitOK
}

// gotoElsewhere is the monitor's note when the session's window was selected
// but cannot be shown here: the monitor is outside tmux, or in another tmux
// server than the session's.
func gotoElsewhere(env map[string]string, s sessions.Session) error {
	if _, _, inside := tmux.Current(env); inside && s.Tmux != nil {
		return fmt.Errorf("in another tmux server (%s): the window is selected; attach to it to see it", s.Tmux.Socket)
	}
	return errors.New("not inside tmux: the window is selected; attach to tmux to see it")
}

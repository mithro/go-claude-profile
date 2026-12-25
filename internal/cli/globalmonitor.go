package cli

import (
	"bufio"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/mithro/go-claude-profile/internal/colour"
	"github.com/mithro/go-claude-profile/internal/machines"
	"github.com/mithro/go-claude-profile/internal/monitor"
	"github.com/mithro/go-claude-profile/internal/monitor/page"
	"github.com/mithro/go-claude-profile/internal/tui"
	"github.com/mithro/go-claude-profile/internal/usage"
)

func init() {
	register(command{"global-monitor", "the monitor of several machines in one table, each read over ssh: global-monitor [--no-local] " +
		"[--once | --json | --html [--output FILE] | --serve [--listen ADDR]] [--no-open] [--sample DURATION] [--timeout DURATION] [MACHINE…]; " +
		"global-monitor --report is what it runs on each machine", cmdGlobalMonitor})
}

// globalFlags are global-monitor's flags, as given.
type globalFlags struct {
	report, noLocal             bool
	once, asJSON, asHTML, serve bool
	output, listen              string
	noOpen                      bool
	sample, timeout             time.Duration
	given                       map[string]bool
	machines                    []string
}

func cmdGlobalMonitor(args []string, d Deps) int {
	fs := flag.NewFlagSet("global-monitor", flag.ContinueOnError)
	fs.SetOutput(d.Stderr)
	var g globalFlags
	fs.BoolVar(&g.report, "report", false, "write this machine's readings as lines of JSON, one for each line that says read: what global-monitor runs on a machine")
	fs.BoolVar(&g.noLocal, "no-local", false, "leave this machine out")
	fs.BoolVar(&g.asJSON, "json", false, "print one reading of every machine as JSON")
	fs.BoolVar(&g.once, "once", false, "print one reading of every machine as a table")
	fs.BoolVar(&g.asHTML, "html", false, "write one reading of every machine as an HTML page and open it in the browser")
	fs.BoolVar(&g.serve, "serve", false, "serve the page on this machine, read again every 5 s while it is looked at")
	fs.StringVar(&g.output, "output", "", "with --html: the `file` to write (- for standard output)")
	fs.StringVar(&g.listen, "listen", "127.0.0.1:0", "with --serve: the loopback `address` to listen on")
	fs.BoolVar(&g.noOpen, "no-open", false, "with --html or --serve: do not open the page in the browser")
	fs.DurationVar(&g.sample, "sample", time.Second, "with --once, --json or --html: how long to measure CPU rates over (0 for none)")
	fs.DurationVar(&g.timeout, "timeout", 10*time.Second, "with --once, --json or --html: how long to wait for the machines' readings")
	if code, ok := parseFlags(fs, args); !ok {
		return code
	}
	g.given = map[string]bool{}
	fs.Visit(func(f *flag.Flag) { g.given[f.Name] = true })
	g.machines = fs.Args()
	if g.report {
		if len(g.given) != 1 || fs.NArg() != 0 {
			return fail(d, usage.Errorf("--report takes no other flag and no argument: it is what global-monitor runs on a machine"))
		}
		w, err := load(d)
		if err != nil {
			return fail(d, err)
		}
		return report(d, monitorReader(d, w), w.accountColours)
	}
	return globalMonitor(d, g)
}

// accountColours are the colours of the accounts of a reading's profiles,
// as this machine's config has them.
func (w *world) accountColours(snap monitor.Snapshot) map[string]colour.Colour {
	out := map[string]colour.Colour{}
	for _, p := range snap.Profiles {
		if p.Account == "" {
			continue
		}
		if _, ok := out[p.Account]; !ok {
			out[p.Account], _ = w.cfg.ColourFor(p.Account)
		}
	}
	return out
}

// report is global-monitor --report: a hello, then a reading for each
// line of standard input that says read, each as a line of JSON on
// standard output, until the input ends (the viewer has gone: 0) or the
// output cannot be written (1).
//
// The viewer sets the pace: there is no timer here, so a viewer that is
// not looking costs this machine nothing. The first read is answered
// twice, at once with a reading made without the transcripts and then
// with the full one. Reads that arrive while a reading is made are one
// more reading, not as many.
func report(d Deps, read func(noTranscripts bool) monitor.Snapshot, colours func(monitor.Snapshot) map[string]colour.Colour) int {
	host := ""
	if d.Hostname != nil {
		host = d.Hostname()
	}
	write := func(v any) error {
		data, err := json.Marshal(v)
		if err != nil {
			return err
		}
		_, err = d.Stdout.Write(append(data, '\n'))
		return err
	}
	if err := write(monitor.Hello{Protocol: monitor.ReportProtocol, Version: Version, Host: host}); err != nil {
		return fail(d, err)
	}
	want := make(chan struct{}, 1)
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		in := bufio.NewReader(d.Stdin)
		for {
			line, err := in.ReadString('\n')
			// Only read is known; anything else is passed over, for a
			// later version to say more.
			if strings.TrimSpace(line) == "read" {
				select {
				case want <- struct{}{}:
				default: // one is already asked for
				}
			}
			if err != nil {
				return
			}
		}
	}()
	first := true
	answer := func() error {
		if first {
			first = false
			snap := read(true)
			if err := write(monitor.Reading{Reading: &monitor.Report{Snapshot: snap}, Full: false, Colours: colours(snap)}); err != nil {
				return err
			}
		}
		snap := read(false)
		return write(monitor.Reading{Reading: &monitor.Report{Snapshot: snap}, Full: true, Colours: colours(snap)})
	}
	for {
		select {
		case <-want:
			if err := answer(); err != nil {
				return fail(d, err)
			}
		case <-ended:
			// One asked for just before the end is still answered: the
			// input of a one-shot viewer ends right after its read.
			select {
			case <-want:
				if err := answer(); err != nil {
					return fail(d, err)
				}
			default:
			}
			return exitOK
		}
	}
}

// pipeProgram starts a program with pipes, in a process group of its
// own with this process's environment: Deps.Pipe's real one. Kill closes
// its input and sends its group SIGTERM, then SIGKILL two seconds later
// to what is left.
func pipeProgram(argv []string) (*machines.Proc, error) {
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	pgid := cmd.Process.Pid
	exited := make(chan struct{})
	var waitErr error
	var waitOnce, killOnce sync.Once
	wait := func() error {
		waitOnce.Do(func() {
			waitErr = cmd.Wait()
			close(exited)
		})
		<-exited
		return waitErr
	}
	kill := func() {
		killOnce.Do(func() {
			stdin.Close()
			syscall.Kill(-pgid, syscall.SIGTERM)
			go func() {
				select {
				case <-exited:
				case <-time.After(2 * time.Second):
					syscall.Kill(-pgid, syscall.SIGKILL)
				}
			}()
		})
	}
	return &machines.Proc{Stdin: stdin, Stdout: stdout, Stderr: stderr, Wait: wait, Kill: kill}, nil
}

// fleet is the machines of one global-monitor: this machine, when it is
// shown, and a link to each of the others.
type fleet struct {
	host    string
	local   bool
	entries []machines.Entry
	links   []*machines.Link
	// selves are the entries that are this machine, which get no link.
	selves []machines.Entry
	// changed has something in it when a link has changed since it was
	// last emptied.
	changed chan struct{}
}

// newFleet starts a link to each of entries, less the ones that are this
// machine while this machine is shown. onChange is called, from a link's
// goroutine, when a link's state or reading changes; nil for nobody.
func newFleet(d Deps, entries []machines.Entry, local bool, onChange func()) *fleet {
	f := &fleet{local: local, changed: make(chan struct{}, 1)}
	if d.Hostname != nil {
		f.host = d.Hostname()
	}
	start := d.Pipe
	if start == nil {
		start = func([]string) (*machines.Proc, error) { return nil, errors.New("this claude-profile cannot start ssh") }
	}
	notify := func() {
		select {
		case f.changed <- struct{}{}:
		default:
		}
		if onChange != nil {
			onChange()
		}
	}
	for _, e := range entries {
		if local && machines.IsThisMachine(e, f.host) {
			f.selves = append(f.selves, e) // shown already, read here
			continue
		}
		o := machines.Options{Start: start, Changed: notify, Version: Version}
		if local {
			o.LocalHost = f.host
		}
		f.entries = append(f.entries, e)
		f.links = append(f.links, machines.NewLink(e, o))
	}
	return f
}

// name is what this machine is shown as.
func (f *fleet) name() string {
	if f.host == "" {
		return "this machine"
	}
	return f.host
}

// localMachine is this machine with a reading of it.
func (f *fleet) localMachine(w *world, snap monitor.Snapshot, full bool) *monitor.Machine {
	return &monitor.Machine{Name: f.name(), State: monitor.MachineLocal, Host: f.host, Snap: &snap, Full: full, Received: time.Now(), Colours: w.accountColours(snap)}
}

// list is every machine as it is now: local first, when there is one,
// then the others', one that is this machine as a row that says so. ssh
// goes with it: what ssh is given for each, "" for this machine.
func (f *fleet) list(local *monitor.Machine) (ms []monitor.Machine, ssh []string) {
	if local != nil {
		ms, ssh = append(ms, *local), append(ssh, "")
	}
	// One that is this machine is a row that says so, and nothing more:
	// it is not read twice, and not left out without a word.
	for _, e := range f.selves {
		// One named as this machine is named is this machine's own row,
		// above: a second of the same name would say nothing more.
		if f.local && e.Name == f.name() {
			continue
		}
		ms, ssh = append(ms, monitor.Machine{Name: e.Name, State: monitor.MachineSelf}), append(ssh, e.SSH)
	}
	for i, l := range f.links {
		ms, ssh = append(ms, l.Machine()), append(ssh, f.entries[i].SSH)
	}
	return ms, ssh
}

// read asks every machine for a reading.
func (f *fleet) read() {
	for _, l := range f.links {
		l.Read()
	}
}

// close ends every link, all at once, and returns when they have ended.
func (f *fleet) close() {
	var wg sync.WaitGroup
	for _, l := range f.links {
		wg.Add(1)
		go func() {
			defer wg.Done()
			l.Close()
		}()
	}
	wg.Wait()
}

// await waits, until deadline at most, for each machine's reading: its
// full one, and when sample is more than nothing, the one asked for that
// long after it, whose rates are over that time. A machine whose link is
// lost is not waited for: it says why. It returns the names of those
// that had not answered by the deadline.
func (f *fleet) await(deadline time.Time, sample time.Duration) map[string]bool {
	type progress struct {
		phase int // 0: its full reading is awaited; 1: the time to measure over; 2: its second reading
		at    time.Time
		n     int
		done  bool
	}
	ps := make([]progress, len(f.links))
	for {
		now, waiting := time.Now(), false
		for i, l := range f.links {
			p := &ps[i]
			if p.done {
				continue
			}
			m := l.Machine()
			switch {
			case l.Self(), m.State == monitor.MachineLost:
				p.done = true
			case p.phase == 0 && m.Snap != nil && m.Full:
				if sample <= 0 {
					p.done = true
				} else {
					p.phase, p.at = 1, now.Add(sample)
				}
			case p.phase == 1 && !now.Before(p.at):
				p.phase, p.n = 2, l.Readings()
				l.Read()
			case p.phase == 2 && l.Readings() > p.n:
				p.done = true
			}
			waiting = waiting || !p.done
		}
		if !waiting {
			return nil
		}
		if !now.Before(deadline) {
			late := map[string]bool{}
			for i, p := range ps {
				// One with its first reading is shown with that.
				if !p.done && p.phase == 0 {
					late[f.entries[i].Name] = true
				}
			}
			return late
		}
		select {
		case <-f.changed:
		case <-time.After(10 * time.Millisecond):
		}
	}
}

// machinesPage is several machines as the page draws them.
func machinesPage(ms []monitor.Machine, order []string, now time.Time) page.Page {
	totals, n, answering := monitor.MachineTotals(ms)
	p := page.Page{Rows: monitor.MachineRows(ms), Order: order, Title: monitor.MachinesTitle(ms), Heading: toolName + " global-monitor",
		Machines: fmt.Sprintf("%d machines, %d answering", n, answering), Totals: totals, TakenAt: now, Colours: map[string]page.Colour{}, Full: true}
	for _, m := range ms {
		if !m.Current() {
			continue
		}
		outdated, _ := m.Snap.OldVersions()
		p.Outdated += outdated
		p.Full = p.Full && m.Full
		// An account's colour is its machine's config's; where two
		// machines differ, the first shown has it.
		for account, c := range m.Colours {
			if _, ok := p.Colours[account]; !ok {
				p.Colours[account] = page.Colour{Light: c.Light, Dark: c.Dark}
			}
		}
	}
	return p
}

// globalMachine is one machine of global-monitor --json. Every key is
// always present.
type globalMachine struct {
	Name       string          `json:"name"`
	SSH        string          `json:"ssh"`
	Local      bool            `json:"local"`
	State      string          `json:"state"`
	Since      *time.Time      `json:"since"`
	Error      string          `json:"error"`
	Host       string          `json:"host"`
	Version    string          `json:"version"`
	Full       bool            `json:"full"`
	Old        bool            `json:"old"`
	ReceivedAt *time.Time      `json:"received_at"`
	Reading    *monitor.Report `json:"reading"`
}

type globalOutput struct {
	TakenAt  time.Time       `json:"taken_at"`
	Machines []globalMachine `json:"machines"`
}

func globalJSON(ms []monitor.Machine, ssh []string, now time.Time) globalOutput {
	out := globalOutput{TakenAt: now, Machines: []globalMachine{}}
	for i, m := range ms {
		g := globalMachine{Name: m.Name, SSH: ssh[i], Local: m.Local(), State: m.State, Error: m.Error, Host: m.Host, Version: m.Version, Full: m.Full, Old: m.Old}
		if g.Local {
			g.Version = Version
		} else if g.Version == "" && m.State == monitor.MachineConnected {
			g.Version = Version // the same as this one's, which a link does not repeat
		}
		if !m.Since.IsZero() {
			g.Since = &m.Since
		}
		if m.Snap != nil {
			g.ReceivedAt, g.Reading = &m.Received, &monitor.Report{Snapshot: *m.Snap}
		}
		out.Machines = append(out.Machines, g)
	}
	return out
}

// globalMonitor is every form of global-monitor but --report.
func globalMonitor(d Deps, g globalFlags) int {
	modes := 0
	for _, on := range []bool{g.asJSON, g.once, g.asHTML, g.serve} {
		if on {
			modes++
		}
	}
	oneShot := g.asJSON || g.once || g.asHTML
	switch {
	case modes > 1:
		return fail(d, usage.Errorf("--once, --json, --html and --serve are four ways to show readings: give one"))
	case g.given["output"] && !g.asHTML:
		return fail(d, usage.Errorf("--output goes with --html"))
	case g.given["listen"] && !g.serve:
		return fail(d, usage.Errorf("--listen goes with --serve"))
	case g.noOpen && !g.asHTML && !g.serve:
		return fail(d, usage.Errorf("--no-open goes with --html or --serve"))
	case g.given["timeout"] && !oneShot:
		return fail(d, usage.Errorf("--timeout goes with --once, --json or --html: the screen and --serve wait for no machine"))
	case g.given["sample"] && !oneShot:
		return fail(d, usage.Errorf("--sample goes with --once, --json or --html: the screen's and --serve's rates are over the time between two readings"))
	case g.timeout < 0:
		return fail(d, usage.Errorf("--timeout must not be negative"))
	case g.sample < 0:
		return fail(d, usage.Errorf("--sample must not be negative"))
	}
	w, err := load(d)
	if err != nil {
		return fail(d, err)
	}
	path := machines.Path(d.Env, w.home)
	file, err := machines.Load(path)
	if err != nil {
		return fail(d, err)
	}
	for _, arg := range g.machines {
		// Go's flags end at the first argument that is none: what looks
		// like a flag after that would be taken for a machine.
		if strings.HasPrefix(arg, "-") {
			return fail(d, usage.Errorf("%q comes after a machine: flags go before the machines, and a machine's name cannot start with -", arg))
		}
	}
	entries, err := machines.Pick(file, g.machines)
	if err != nil {
		return fail(d, usage.Errorf("%v", err))
	}
	if !g.noLocal {
		// A name is in the table once. An entry named as this machine's
		// row is that row when ssh would reach this machine by it; one
		// reached as another machine would be a second row of one name.
		host := ""
		if d.Hostname != nil {
			host = d.Hostname()
		}
		for _, e := range entries {
			if host != "" && e.Name == host && !machines.IsThisMachine(e, host) {
				return fail(d, usage.Errorf("the machine %q (ssh %s) has this machine's name, under which this machine is shown: give it another name, or leave this machine out with --no-local", e.Name, e.SSH))
			}
		}
	}
	if g.noLocal && len(entries) == 0 {
		return fail(d, usage.Errorf("--no-local leaves no machine to show: name one, or list them in %s", path))
	}
	statePath := monitorStatePath(d.Env, w.home)
	switch {
	case g.serve:
		return globalServe(d, w, g, entries, statePath)
	case !oneShot:
		return globalScreen(d, w, g, entries, statePath)
	}
	start := time.Now()
	fl := newFleet(d, entries, !g.noLocal, nil)
	defer fl.close()
	// This machine as monitor reads it, while the links connect.
	var local *monitor.Machine
	if !g.noLocal {
		read := monitorReader(d, w)
		if g.sample > 0 {
			read(true)
			monitorSleep(g.sample)
		}
		local = fl.localMachine(w, read(false), true)
	}
	late := fl.await(start.Add(g.timeout), g.sample)
	ms, ssh := fl.list(local)
	for i := range ms {
		if late[ms[i].Name] && ms[i].Snap == nil && ms[i].Error == "" {
			ms[i].Error = "no answer within " + g.timeout.String()
		}
	}
	now := time.Now()
	switch {
	case g.asJSON:
		data, err := json.MarshalIndent(globalJSON(ms, ssh, now), "", "  ")
		if err != nil {
			return fail(d, err)
		}
		fmt.Fprintln(d.Stdout, string(data))
	case g.asHTML:
		return writePage(d, machinesPage(ms, shownColumns(loadMonitorColumns(statePath)), now), filepath.Join(filepath.Dir(statePath), "global-monitor.html"), g.output, g.noOpen)
	default:
		printTable(d, monitor.MachineRows(ms), statePath)
	}
	return exitOK
}

// globalScreen is global-monitor's terminal screen: monitor's, fed with
// the machines. This machine is read by the screen's timer, and each
// reading of it asks the other machines for theirs; what a link has to
// say (it connected, its reading came, it is lost) is shown when it says
// it.
func globalScreen(d Deps, w *world, g globalFlags, entries []machines.Entry, statePath string) int {
	local := !g.noLocal
	var fl *fleet
	var mu sync.Mutex
	var here *monitor.Machine // this machine's last reading
	message := func() tui.MsgMachines {
		mu.Lock()
		l := here
		mu.Unlock()
		ms, _ := fl.list(l)
		msg := tui.MsgMachines{Machines: ms, At: time.Now(), Full: true}
		for _, m := range ms {
			msg.Full = msg.Full && (!m.Current() || m.Full)
		}
		return msg
	}
	read := monitorReader(d, w)
	return runMonitorScreen(d, w, statePath, screenFeed{command: "global-monitor",
		setup: func(m *tui.Monitor) func() {
			// Only now: the screen can open, so the links are worth making.
			fl = newFleet(d, entries, local, nil)
			if local {
				m.Local = fl.name()
			}
			return fl.close
		},
		reading: func(noTranscripts bool) any {
			if local {
				snap := read(noTranscripts)
				mu.Lock()
				// One without the transcripts does not take a full one's place.
				if !noTranscripts || here == nil || !here.Full {
					here = fl.localMachine(w, snap, !noTranscripts)
				}
				mu.Unlock()
			}
			fl.read()
			return message()
		},
		also: func(send func(any) bool, done <-chan struct{}) {
			for {
				select {
				case <-fl.changed:
					if !send(message()) {
						return
					}
				case <-done:
					return
				}
			}
		}})
}

// globalServe is global-monitor --serve: monitor's server, its page the
// machines'. A fetch that makes a reading of this machine asks the others
// for theirs; the page is answered with what there is, so a machine's
// reading shows one fetch later.
func globalServe(d Deps, w *world, g globalFlags, entries []machines.Entry, statePath string) int {
	local := !g.noLocal
	fl := newFleet(d, entries, local, nil)
	defer fl.close()
	localRead := monitorReader(d, w)
	read := func(noTranscripts bool) monitor.Snapshot {
		fl.read()
		if !local {
			return monitor.Snapshot{TakenAt: time.Now()}
		}
		return localRead(noTranscripts)
	}
	return servePage(d, statePath, g.listen, g.noOpen, read, func(snap monitor.Snapshot, full bool) page.Page {
		var here *monitor.Machine
		if local {
			here = fl.localMachine(w, snap, full)
		}
		ms, _ := fl.list(here)
		return machinesPage(ms, shownColumns(loadMonitorColumns(statePath)), time.Now())
	})
}

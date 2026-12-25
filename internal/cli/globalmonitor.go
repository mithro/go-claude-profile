package cli

import (
	"bufio"
	"encoding/json"
	"errors"
	"flag"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/mithro/go-claude-profile/internal/colour"
	"github.com/mithro/go-claude-profile/internal/machines"
	"github.com/mithro/go-claude-profile/internal/monitor"
	"github.com/mithro/go-claude-profile/internal/usage"
)

func init() {
	register(command{"global-monitor", "the monitor of several machines in one table, each read over ssh: global-monitor [MACHINE…] [--no-local] " +
		"[--once | --json | --html [--output FILE] | --serve [--listen ADDR]] [--no-open] [--sample DURATION] [--timeout DURATION]; " +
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

// globalMonitor is every form of global-monitor but --report.
func globalMonitor(d Deps, g globalFlags) int {
	return fail(d, errors.New("global-monitor is not built yet"))
}

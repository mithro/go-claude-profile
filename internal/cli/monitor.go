package cli

import (
	"encoding/json"
	"flag"
	"fmt"
	"time"

	"github.com/mithro/go-claude-profile/internal/monitor"
	"github.com/mithro/go-claude-profile/internal/sessions"
	"github.com/mithro/go-claude-profile/internal/term"
	"github.com/mithro/go-claude-profile/internal/usage"
)

func init() {
	register(command{"monitor", "what every running session uses, against its limits: monitor [--once | --json] [--sample DURATION]", cmdMonitor})
}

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
	sample := fs.Duration("sample", time.Second, "how long to measure CPU rates over for --once and --json (0 for one reading and no rates)")
	if code, ok := parseFlags(fs, args); !ok {
		return code
	}
	switch {
	case fs.NArg() != 0:
		return fail(d, usage.Errorf("monitor takes no arguments"))
	case *asJSON && *once:
		return fail(d, usage.Errorf("--json and --once are two ways to print one reading: give one"))
	case *sample < 0:
		return fail(d, usage.Errorf("--sample must not be negative"))
	}
	w, err := load(d)
	if err != nil {
		return fail(d, err)
	}
	m := monitor.New()
	take := func() monitor.Snapshot {
		return m.Take(monitor.Input{Profiles: w.profiles, Live: sessions.Live(w.profiles, d.ProcRoot, d.panes()),
			ProcRoot: d.ProcRoot, CgroupRoot: d.CgroupRoot, UID: d.UID, Now: time.Now()})
	}
	snap := take()
	if *sample > 0 {
		monitorSleep(*sample)
		snap = take()
	}
	if *asJSON {
		data, err := json.MarshalIndent(monitorOutput{Snapshot: snap, SampleMS: sample.Milliseconds()}, "", "  ")
		if err != nil {
			return fail(d, err)
		}
		fmt.Fprintln(d.Stdout, string(data))
		return exitOK
	}
	// Not on a terminal (a pipe, a file), the table is 120 wide.
	width := 120
	if f, ok := d.Stdout.(interface{ Fd() uintptr }); ok {
		if cols, _, err := term.Size(int(f.Fd())); err == nil && cols > width {
			width = cols
		}
	}
	for _, row := range monitor.Rows(snap, width) {
		fmt.Fprintln(d.Stdout, row.Text)
	}
	return exitOK
}

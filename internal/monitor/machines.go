package monitor

import (
	"fmt"
	"time"

	"github.com/mithro/go-claude-profile/internal/colour"
)

// How a machine is, in global-monitor.
const (
	MachineLocal      = "local"      // this machine: read here
	MachineConnecting = "connecting" // its link is being made
	MachineConnected  = "connected"  // its reporter has said hello
	MachineLost       = "lost"       // its link has ended, and will be made again
	MachineSelf       = "self"       // it is this machine, and is not read twice
)

// Machine is one machine of global-monitor: how its link is, and its last
// reading.
type Machine struct {
	Name  string // as it is shown
	State string
	// Since is when State began; Error, why it is lost, or what there is
	// to say of one that is connected ("" for nothing).
	Since time.Time
	Error string
	// Host is its own name for itself, and Version its claude-profile's,
	// both from its hello; Version is "" for this machine's own version.
	Host    string
	Version string
	// Snap is its last reading, nil when there is none yet; Received,
	// when it arrived here, by this machine's clock; Full, whether it has
	// what the transcripts say. Old: it is not current (the link is lost,
	// or does not answer), and is shown dim and counted in nothing.
	Snap     *Snapshot
	Received time.Time
	Full     bool
	Old      bool
	// Colours are the colours of the accounts there.
	Colours map[string]colour.Colour
}

// Local reports whether m is this machine.
func (m Machine) Local() bool { return m.State == MachineLocal }

// Current reports whether m has a reading that says how it is now.
func (m Machine) Current() bool { return m.Snap != nil && !m.Old && m.State != MachineSelf }

// heading is the machine's row: its name, and in brackets its figures or
// why it has none.
func (m Machine) heading() string {
	clock := func(t time.Time) string { return t.Format("15:04:05") }
	lost := "no answer since " + clock(m.Since)
	if m.Error != "" {
		lost += ": " + m.Error
	}
	lost += "; trying again"
	if m.State == MachineSelf {
		// Said, and not left out without a word: a machine taken for
		// this one by mistake (two of one name) can then be seen.
		if m.Host != "" {
			return m.Name + "  (this machine, which says it is " + m.Host + ": not read twice)"
		}
		return m.Name + "  (this machine: not read twice)"
	}
	if m.Snap == nil {
		switch m.State {
		case MachineLost:
			return m.Name + "  (" + lost + ")"
		case MachineConnected:
			if m.Error != "" {
				return m.Name + "  (connected, no reading yet; " + m.Error + ")"
			}
			return m.Name + "  (connected, no reading yet)"
		case MachineLocal:
			return m.Name + "  (reading…)"
		}
		if m.Error != "" {
			// One that did not answer in the time it was given.
			return m.Name + "  (" + m.Error + ")"
		}
		return m.Name + "  (connecting…)"
	}
	t := m.Snap.Totals()
	text := fmt.Sprintf("%d running, %d busy", t.Running, t.Busy)
	if t.Waiting > 0 {
		text += fmt.Sprintf(", %d waiting", t.Waiting)
	}
	if t.Suspended > 0 {
		text += fmt.Sprintf(", %d suspended", t.Suspended)
	}
	text += fmt.Sprintf(", %.0f%% CPU, %s", t.CPU, Bytes(t.Memory))
	if m.Snap.Installed != "" {
		text += ", claude " + m.Snap.Installed
	}
	if m.Version != "" {
		text += ", claude-profile " + m.Version
	}
	switch {
	case m.State == MachineLost:
		text += "; " + lost
	case m.Old:
		text += "; no reading since " + clock(m.Received)
	case m.Error != "":
		text += "; " + m.Error
	}
	return m.Name + "  (" + text + ")"
}

// MachineRows lays several machines out as one table: for each a blank
// row, its heading, and Rows of its reading. Every row knows its machine,
// and its key carries it: two machines have profiles and sessions of the
// same names. The rows of a reading that is not current are dim.
func MachineRows(ms []Machine) []Row {
	var rows []Row
	for _, m := range ms {
		rows = append(rows, Row{Kind: "blank", Key: "blank:machine:" + m.Name, Machine: m.Name},
			Row{Kind: "machine", Key: "machine:" + m.Name, Machine: m.Name, Name: m.heading(), Dim: m.Snap != nil && m.Old, Cells: map[string]cell{}})
		if m.Snap == nil || m.State == MachineSelf {
			continue
		}
		for _, r := range Rows(*m.Snap) {
			r.Key, r.Machine = "machine/"+m.Name+"/"+r.Key, m.Name
			if m.Old {
				r.Dim, r.Busy, r.Alert = true, false, false
			}
			rows = append(rows, r)
		}
	}
	return rows
}

// MachineTotals are the figures of the machines whose reading is current,
// how many machines there are, and how many of them those are.
func MachineTotals(ms []Machine) (t Totals, machines, answering int) {
	for _, m := range ms {
		if m.State == MachineSelf {
			continue // this machine, counted where it is read
		}
		machines++
		if !m.Current() {
			continue
		}
		answering++
		mt := m.Snap.Totals()
		t.Running += mt.Running
		t.Busy += mt.Busy
		t.Waiting += mt.Waiting
		t.Suspended += mt.Suspended
		t.CPU += mt.CPU
		t.Memory += mt.Memory
	}
	return t, machines, answering
}

// MachinesTitle is the machines' figures in a line, as Snapshot.Title is
// one reading's.
func MachinesTitle(ms []Machine) string {
	t, machines, answering := MachineTotals(ms)
	title := fmt.Sprintf("claude global-monitor: %d machines, %d answering, %d running, %d busy", machines, answering, t.Running, t.Busy)
	if t.Waiting > 0 {
		title += fmt.Sprintf(", %d waiting", t.Waiting)
	}
	if t.Suspended > 0 {
		title += fmt.Sprintf(", %d suspended", t.Suspended)
	}
	return title + fmt.Sprintf(", %.0f%% CPU, %s", t.CPU, Bytes(t.Memory))
}

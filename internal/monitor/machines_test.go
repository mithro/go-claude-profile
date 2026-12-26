package monitor

import (
	"strings"
	"testing"
	"time"

	"github.com/mithro/go-claude-profile/internal/sessions"
	"github.com/mithro/go-claude-profile/internal/term"
)

func machineSnap(n int) *Snapshot {
	pct := 19.0
	s := Snapshot{TakenAt: time.Date(2026, 12, 25, 6, 0, 0, 0, time.UTC), Installed: "2.1.358",
		Profiles: []Slice{{Profile: "work", Account: "w@example.com", Present: true, Sessions: n}}, Sessions: []Session{}}
	for i := range n {
		status := "idle"
		if i == 0 {
			status = "busy"
		}
		s.Sessions = append(s.Sessions, Session{Session: sessions.Session{Profile: "work", ID: "same-id", PID: 100 + i, Label: "same name", Status: status, State: sessions.Running},
			Usage: Usage{CPUPercent: &pct, MemoryBytes: 512 << 20}})
	}
	return &s
}

func machinesFixture() []Machine {
	at := time.Date(2026, 12, 25, 16, 2, 11, 0, time.Local)
	return []Machine{
		{Name: "here", State: MachineLocal, Snap: machineSnap(2), Full: true},
		{Name: "x1c", State: MachineConnected, Since: at, Host: "x1c", Version: "1.0.post9", Snap: machineSnap(1), Received: at, Full: true},
		{Name: "big", State: MachineConnecting, Since: at},
		{Name: "gone", State: MachineLost, Since: at, Error: "ssh: connect to host gone port 22: Connection refused"},
		{Name: "was", State: MachineLost, Since: at, Error: "Connection closed", Snap: machineSnap(3), Received: at, Old: true},
		{Name: "slow", State: MachineConnected, Since: at, Snap: machineSnap(1), Received: at, Old: true},
		{Name: "new", State: MachineConnected, Since: at},
	}
}

// Each machine's rows are monitor's own rows of its reading, under a
// heading that says how the machine is.
func TestMachineRows(t *testing.T) {
	rows := MachineRows(machinesFixture())
	heads := map[string]string{}
	keys := map[string]bool{}
	var order []string
	for i, r := range rows {
		if r.Kind != "blank" && keys[r.Key] {
			t.Errorf("the key %q is there twice", r.Key)
		}
		keys[r.Key] = true
		if r.Machine == "" {
			t.Errorf("row %d (%s %q) has no machine", i, r.Kind, r.Name)
		}
		if r.Kind == "machine" {
			heads[r.Machine] = r.Name
			order = append(order, r.Machine)
			if i == 0 || rows[i-1].Kind != "blank" {
				t.Errorf("no blank row before the heading of %s", r.Machine)
			}
			if r.Key != "machine:"+r.Machine {
				t.Errorf("the heading's key is %q", r.Key)
			}
		}
		if r.Kind == "session" {
			old := r.Machine == "was" || r.Machine == "slow"
			if r.Dim != old || (old && (r.Busy || r.Alert)) {
				t.Errorf("a session of %s: dim %v busy %v", r.Machine, r.Dim, r.Busy)
			}
			if !strings.HasPrefix(r.Key, "machine/"+r.Machine+"/session:same-id/") {
				t.Errorf("a session's key is %q", r.Key)
			}
			if r.Session == nil {
				t.Error("a session row has no session")
			}
		}
	}
	if got := strings.Join(order, " "); got != "here x1c big gone was slow new" {
		t.Errorf("the machines come as %q", got)
	}
	for name, want := range map[string]string{
		"here": "here  (2 running, 1 busy, 38% CPU, 1.0G, claude 2.1.358)",
		"x1c":  "x1c  (1 running, 1 busy, 19% CPU, 512M, claude 2.1.358, claude-profile 1.0.post9)",
		"big":  "big  (connecting…)",
		"gone": "gone  (no answer since 16:02:11: ssh: connect to host gone port 22: Connection refused; trying again)",
		"was":  "was  (3 running, 1 busy, 57% CPU, 1.5G, claude 2.1.358; no answer since 16:02:11: Connection closed; trying again)",
		"slow": "slow  (1 running, 1 busy, 19% CPU, 512M, claude 2.1.358; no reading since 16:02:11)",
		"new":  "new  (connected, no reading yet)",
	} {
		if heads[name] != want {
			t.Errorf("the heading of %s is\n%q, want\n%q", name, heads[name], want)
		}
	}
	// A machine with no reading is its heading and nothing more.
	n := 0
	for _, r := range rows {
		if r.Machine == "big" && r.Kind != "blank" {
			n++
		}
	}
	if n != 1 {
		t.Errorf("big, which has no reading, has %d rows", n)
	}
	if rows := MachineRows(nil); len(rows) != 0 {
		t.Errorf("no machines make %d rows", len(rows))
	}
}

// The figures are of the machines whose reading is current.
func TestMachineTotals(t *testing.T) {
	ms := machinesFixture()
	totals, machines, answering := MachineTotals(ms)
	if machines != 7 || answering != 2 {
		t.Errorf("%d machines, %d answering", machines, answering)
	}
	if totals.Running != 3 || totals.Busy != 2 || totals.CPU != 57 || totals.Memory != 3*512<<20 {
		t.Errorf("totals %+v", totals)
	}
	if got, want := MachinesTitle(ms), "claude global-monitor: 7 machines, 2 answering, 3 running, 2 busy, 57% CPU, 1.5G"; got != want {
		t.Errorf("the title is %q, want %q", got, want)
	}
	if ms[0].Current() != true || ms[4].Current() || ms[2].Current() || !ms[0].Local() || ms[1].Local() {
		t.Error("Current and Local")
	}
}

// A machine's heading is a line of the table like any other: as wide as
// the terminal, cut when it is longer.
func TestMachineRowWidth(t *testing.T) {
	rows := MachineRows(machinesFixture())
	for _, width := range []int{80, 200} {
		v := View{Width: width, Order: ColumnIDs(), Where: WhereWidth(rows)}
		for _, r := range rows {
			if got := term.Width(r.Text(v)); got != width {
				t.Errorf("at %d, a %s row is %d wide: %q", width, r.Kind, got, r.Text(v))
			}
		}
	}
}

// A machine that is this machine is said, not read twice, and is no
// machine more in the figures: what was left out can be seen.
func TestMachineThatIsThisMachine(t *testing.T) {
	ms := []Machine{{Name: "here", State: MachineLocal, Snap: machineSnap(1), Full: true},
		{Name: "alias", State: MachineSelf, Host: "here.example.net"}, {Name: "localhost", State: MachineSelf}}
	var heads []string
	for _, r := range MachineRows(ms) {
		if r.Kind == "machine" {
			heads = append(heads, r.Name)
		} else if r.Machine != "here" && r.Kind != "blank" {
			t.Errorf("a row of %s: %s %q", r.Machine, r.Kind, r.Name)
		}
	}
	want := []string{"here  (1 running, 1 busy, 19% CPU, 512M, claude 2.1.358)", "alias  (this machine, which says it is here.example.net: not read twice)", "localhost  (this machine: not read twice)"}
	if strings.Join(heads, "|") != strings.Join(want, "|") {
		t.Errorf("the headings are\n%q, want\n%q", heads, want)
	}
	if _, machines, answering := MachineTotals(ms); machines != 1 || answering != 1 {
		t.Errorf("%d machines, %d answering", machines, answering)
	}
}

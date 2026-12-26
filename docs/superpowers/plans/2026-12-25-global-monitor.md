# global-monitor Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** `claude-profile global-monitor` shows the monitor of several machines in one table, each remote one read over an ssh link that runs `claude-profile global-monitor --report` and is started again when it ends; as a terminal screen, `--once`, `--json`, `--html` and `--serve`.

**Architecture:** The remote side streams readings (`monitor.Snapshot` with the fields its JSON leaves out) as lines of JSON, one for each `read` line it is sent. This side keeps a link per machine (`internal/machines`), lays every machine's reading out with `monitor.Rows` under a machine heading (`monitor.MachineRows`), and paints the rows with the three painters the monitor has.

**Tech Stack:** Go standard library; the system's `ssh`.

**Spec:** `docs/superpowers/specs/2026-12-25-global-monitor-design.md`

## Global Constraints

- No dependency outside the standard library.
- `monitor --json`'s output does not change by a byte; the configuration files get no key.
- No shell on this side: ssh is run with an argument vector, the machine's name after `--`.
- `ssh -T -o BatchMode=yes -o ConnectTimeout=10 -o ServerAliveInterval=15 -o ServerAliveCountMax=3 -- <ssh> <command>`.
- Backoff 1, 2, 4 … 60 s; back to 1 s after a reading. A `read` unanswered for 15 s makes the reading old; for 60 s ends the link.
- A remote session is looked at only.
- Usage errors exit 2. Tests under `TMPDIR=$PWD/_tmp GOTMPDIR=$PWD/_tmp`; nothing in `/tmp`; no test runs a real ssh.
- Every line the screen draws is as wide as the terminal.

## Review Focus

- A remote side that writes a line longer than a scanner's default buffer (a reading of hundreds of sessions is megabytes): read whole, not cut (Task 4).
- A remote side that writes rubbish before or after the hello (a login banner from a shell rc file on standard output): said in the machine's row, not a crash and not a hang (Task 4).
- A machine name with a space, a quote or a leading `-`, in the file and on the command line: refused or passed as one argument, never split (Tasks 3, 4).
- Leaving the screen while a link is connecting or backing off: every ssh is ended, nothing is left running (Tasks 4, 7).
- A reading from an older or newer claude-profile: unknown keys ignored, missing ones zero, a column this side has and that side lacks shows as empty, not as a crash (Tasks 1, 2).

---

### Task 1: the report's JSON

**Files:** create `internal/monitor/report.go`, `report_test.go`.

**Produces:**
```go
const ReportProtocol = 1
// Hello is the first line a reporter writes.
type Hello struct { Protocol int `json:"claude_profile_report"`; Version string `json:"version"`; Host string `json:"host"` }
// Reading is each later line.
type Reading struct {
    Reading *Report `json:"reading"`
    Full    bool    `json:"full"`
    Colours map[string]colour.Colour `json:"colours"`
}
// Report is a Snapshot whose JSON also has what Snapshot's leaves out.
type Report struct{ Snapshot }
func (r Report) MarshalJSON() ([]byte, error)
func (r *Report) UnmarshalJSON(data []byte) error
```
Keys added: session `own_scope`, `counted`, `sharers`, `inside`, `inside_comm`; profile `reserved`, `own`.

- [ ] Tests: `TestReportRoundTrip` (a Snapshot with every left-out field set, a tmux pane, a Chrome, limits, a nil and a set CPUPercent: `reflect.DeepEqual` after Marshal and Unmarshal, times compared with `Equal`); `TestReportHasWhatMonitorJSONHas` (every key of `json.Marshal(snap)` is in `json.Marshal(Report{snap})` with the same value, plus the seven keys); `TestSnapshotJSONUnchanged` (`json.Marshal(snap)` has none of the seven keys); `TestReportReadsOtherVersions` (unknown keys ignored; `{"sessions":[{"session_id":"a"}]}` read, the rest zero; `null` profiles become empty).
- [ ] Fail, implement, pass. Commit `monitor: a report is a reading's JSON with what the rows need`.

### Task 2: the rows of several machines

**Files:** create `internal/monitor/machines.go`, `machines_test.go`; modify `internal/monitor/view.go` (`Row.Machine`, kind `machine` in `Line`), `internal/monitor/page/page.go`, `page.tmpl`, `page_test.go`.

**Produces:**
```go
// The states of a machine.
const ( MachineLocal = "local"; MachineConnecting = "connecting"; MachineConnected = "connected"; MachineLost = "lost" )
type Machine struct {
    Name    string        // shown
    State   string
    Since   time.Time     // when State began
    Error   string        // why it is lost, "" for none
    Host    string        // its own name for itself, from its hello
    Version string        // its claude-profile's; "" for this machine's own
    Old     bool          // its reading is not current
    Full    bool
    Snap    *Snapshot     // nil: no reading yet
    Colours map[string]colour.Colour
}
func (m Machine) Local() bool    // State == MachineLocal
func (m Machine) Current() bool  // Snap != nil && !Old
func MachineRows(ms []Machine) []Row
func MachineTotals(ms []Machine) (t Totals, machines, answering int) // of the Current ones
func MachinesTitle(ms []Machine) string // "claude global-monitor: 3 machines, 2 answering, 12 running, 2 busy, …"
```
- `Row.Machine` is the machine's name on every row of `MachineRows` ("" on `Rows`' own); `Row.Key` is `machine/<name>/<key>`; the heading's key is `machine:<name>`. An old machine's rows are `Dim`.
- The `machine` row is drawn like an account's (the whole width); the page gives it the class `machine`.
- The heading's text, from the spec: `x1c  (12 running, 2 busy, 38% CPU, 8.1G, claude 2.1.358)`; `big  (connecting…)`; `big  (no answer since 16:02:11: <error>; trying again)`; with a reading and lost or old: the figures, then `; no answer since 16:02:11…` / `; no reading since 16:02:11`; `, claude-profile <version>` when Version is not "".

- [ ] Tests: `TestMachineRows` (order: blank, machine, then that machine's rows; each state's heading text; keys of two machines with the same profile and session differ; `Row.Machine` set; an old machine's session rows are Dim; a machine with no reading has its heading only); `TestMachineTotals` (the old and the unread are counted in machines and not in answering or the figures); `TestMachineRowWidth` (`Row.Text(v)` of a machine row is `v.Width` wide at 80 and 200, a long error cut); page: `TestPageMachineRows` (class `machine`, spans the table).
- [ ] Fail, implement, pass. Commit `monitor: the rows of several machines, each under its heading`.

### Task 3: machines.json

**Files:** create `internal/machines/config.go`, `config_test.go`.

**Produces:**
```go
type Entry struct { Name, SSH, Command string }   // SSH and Command filled in
const DefaultCommand = "claude-profile global-monitor --report"
func Path(env map[string]string, home string) string // ~/.config/claude-profile/machines.json (XDG_CONFIG_HOME)
func Load(path string) ([]Entry, error)              // a missing file: none
func Pick(file []Entry, args []string) ([]Entry, error) // args take the file's place; one the file has by name gets its ssh and command
func IsThisMachine(e Entry, hostname string) bool    // name or ssh is hostname, its first label, or localhost
func SSHArgv(e Entry) []string                       // ssh -T -o … -- <ssh> <command>
```
Refusals (errors that name the file or the argument): not JSON, an unknown key, an entry that is neither a string nor an object, no `name`, an empty name, a name twice, a name or `ssh` that starts with `-` or holds a space or a control character.

- [ ] Tests for each refusal and each form; `TestSSHArgv` (the exact vector); `TestIsThisMachine`.
- [ ] Fail, implement, pass. Commit `machines: machines.json and the ssh command of a machine`.

### Task 4: the link

**Files:** create `internal/machines/link.go`, `link_test.go`.

**Produces:**
```go
// Proc is a program started with pipes.
type Proc struct { Stdin io.WriteCloser; Stdout, Stderr io.Reader; Wait func() error; Kill func() }
type Start func(argv []string) (*Proc, error)
type Options struct {
    Start    Start
    Now      func() time.Time                       // nil: time.Now
    After    func(d time.Duration) <-chan time.Time // nil: time.After
    Changed  func()                                 // called, from the link's goroutine, when its state or reading changes
    LocalHost string                                // a hello from it closes the link for good ("" never)
}
type Link struct{ … }
func NewLink(e Entry, o Options) *Link   // starts connecting at once
func (l *Link) Read()                    // ask for a reading, if connected; marks when
func (l *Link) Machine() monitor.Machine // its state now, Old worked out from the times
func (l *Link) Self() bool               // it turned out to be this machine
func (l *Link) Readings() int            // how many readings have arrived
func (l *Link) Close()                   // end the program and wait for the goroutine
const ( OldAfter = 15 * time.Second; DeadAfter = 60 * time.Second; MaxBackoff = 60 * time.Second )
```
- Lines are read with a `bufio.Reader` (`ReadBytes('\n')`), no length limit short of 256 MiB.
- First line not a hello: lost, `its claude-profile cannot report: <the line, cut to 200>`. Protocol greater than `monitor.ReportProtocol`: connected, with the note `a newer claude-profile than this one` in Error.
- Lost's Error: the last non-empty line of standard error (cut to 200 characters, control characters removed), else how `Wait` ended.
- A reading arriving sets Snap, Full, Colours and when; a full one is never replaced by one that is not.

- [ ] Tests, with a fake remote side written in the test (pipes; scripted) and a fake clock: the states in order; a reading delivered and `Changed` called; ended → lost with stderr's last line; restarts after 1, 2, 4, 8, 16, 32, 60, 60 s and after 1 s once a reading came; no hello; rubbish then a hello; a newer protocol; a 5 MiB line; `Read` unanswered 15 s → `Old`, 60 s → killed and lost; hello from `LocalHost` → `Self`, killed, not started again; `Close` while connecting, connected and backing off kills and returns; two links, one whose `Start` blocks, the other still delivers.
- [ ] Fail, implement, pass under `-race -count=5`. Commit `machines: a link to a machine's reporter, started again when it ends`.

### Task 5: global-monitor --report

**Files:** create `internal/cli/globalmonitor.go`, `globalreport_test.go`; modify `internal/cli/cli.go` (`Deps.Hostname func() string`, `Deps.Pipe machines.Start`), `helpers_test.go`.

**Produces:** `func cmdGlobalMonitor(args []string, d Deps) int` registered as `global-monitor`; `func report(d Deps, read func(noTranscripts bool) monitor.Snapshot, colours func(monitor.Snapshot) map[string]colour.Colour) int` (hello, then a reading per `read` line of `d.Stdin`, written to `d.Stdout`; the first answered twice; one more at most while one is made; ends 0 at end of input, 1 when it cannot write).

- [ ] Tests over pipes with the `monitorWorld` fixture: the hello's keys and values; one `read` → two lines, `full` false then true, the session's name in the second; a second `read` → one line with a `cpu_percent`; three `read` lines at once while a reading blocks → one more reading; `nonsense` ignored; end of input → exit 0; `--report --once` and `--report x` are usage errors.
- [ ] Fail, implement, pass. Commit `global-monitor --report: a reading for each read, as lines of JSON`.

### Task 6: the one-shot modes

**Files:** modify `internal/cli/globalmonitor.go`, `monitor.go`, `monitorhtml.go` (what both commands share takes rows and a title); create `internal/cli/globalmonitor_test.go`.

**Produces:**
```go
// fleet is this machine and the links.
type fleet struct{ … }
func newFleet(d Deps, w *world, entries []machines.Entry, local bool, read func(bool) monitor.Snapshot, changed func()) *fleet
func (f *fleet) machines(localSnap *monitor.Snapshot, full bool) []monitor.Machine // this machine first; Self links left out
func (f *fleet) read()   // Read on every link
func (f *fleet) close()
func pageOfRows(rows []monitor.Row, order []string, title string, totals monitor.Totals, …) page.Page
```
Flags and refusals as the spec's "The commands"; `--timeout` and `--sample` as there. `--json`'s shape as the spec's "--json".

- [ ] Tests, with `Deps.Pipe` replaced by one that runs `report` over a second fixture in the test process (a fake remote machine), and one that fails: `--once` shows both machines' sessions under their headings; a machine that fails is a heading that says why and exit 0; one that never answers is shown after `--timeout`; `--json` has every key, `reading` null for the one that did not answer; `--html --output -` has both machines' rows and the class `machine`; machines from `machines.json`, and arguments in its place; this machine listed is not read twice; `--no-local` with no machine, a name with `-`, a name twice, `--timeout` with `--serve`: usage errors; no machine at all: this machine alone, exit 0.
- [ ] Fail, implement, pass. Commit `global-monitor: --once, --json and --html of several machines`.

### Task 7: the screen and --serve

**Files:** modify `internal/tui/monitor.go` (`MsgMachines{Machines []monitor.Machine; Full bool}`; in machines mode `rows()` is `MachineRows`, the totals and title are `MachineTotals`/`MachinesTitle`, `m.snap` is this machine's reading; on a row whose `Machine` is not this machine's, Enter and the menu letters set the note `on <machine>: this screen only looks; act on it there`), `internal/tui/monitor_test.go` (new tests only), `internal/cli/monitor.go` (the timer shared: `monitorScreen` takes what makes a message and what a refresh also does), `internal/cli/monitorserve.go` (the handler's `page` given by the caller already), `internal/cli/globalmonitor.go`.

- [ ] Tests: tui: a remote session's Enter and `z` only say so and return no action; a local one's Enter opens its menu; a `MsgMachines` that adds rows above keeps the cursor on its session; every line of `View` is `W` wide with machine rows; the title says `global-monitor`. cli: the screen on a pty shows a remote session's name and leaves on q with every fake remote ended; `--serve` answers a page with both machines and asks the links on a fetch.
- [ ] Fail, implement, pass. Commit `global-monitor: the screen and --serve`.

### Task 8: completion and documentation

**Files:** `internal/cli/complete.go`, `README.md` (command table; a section "Several machines: global-monitor"; "For other tools": `global-monitor --json`), `CLAUDE.md` (architecture paragraph; the specs list).

- [ ] `make check` passes. Try by hand: `global-monitor --once localhost --no-local` if this machine's sshd accepts its own key, else note that no real ssh was run. Commit `README, completion: global-monitor`.

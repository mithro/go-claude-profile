package cli

import (
	"encoding/json"
	"flag"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/mithro/go-claude-profile/internal/launch"
	"github.com/mithro/go-claude-profile/internal/profile"
	"github.com/mithro/go-claude-profile/internal/remote"
	"github.com/mithro/go-claude-profile/internal/sessions"
	"github.com/mithro/go-claude-profile/internal/usage"
)

func init() {
	register(command{"remote", "a profile's Remote Control server, run by a systemd user unit: remote status|watchdog|refresh --unit UNIT PROFILE", cmdRemote})
}

const remoteUsage = "remote status [--json] --unit UNIT PROFILE\n" +
	"       %[1]s remote watchdog --unit UNIT [--strikes N] [--probe HOST:PORT] PROFILE\n" +
	"       %[1]s remote refresh --unit UNIT [--force-after DURATION] PROFILE"

const (
	// remoteProbe is what the watchdog connects to, to learn whether the
	// machine can reach the service the server talks to.
	remoteProbe = "api.anthropic.com:443"
	// remoteProbeWait is how long that connection may take.
	remoteProbeWait = 10 * time.Second
	// remoteStrikes is how many runs of the watchdog in a row must find
	// the server without a connection before it is restarted: one run can
	// fall between two of the server's own requests, or just after its
	// start.
	remoteStrikes = 2
	// remoteForceAfter is how long a server on an old Claude Code waits
	// for its sessions to be idle before it is restarted anyway.
	remoteForceAfter = 24 * time.Hour
)

// cmdRemote looks after a Remote Control server (`claude remote-control`)
// that a systemd user unit runs in a profile. claude-profile neither writes
// nor enables that unit, nor the timers that run watchdog and refresh:
// whoever sets the machine up does, and names the unit with --unit.
func cmdRemote(args []string, d Deps) int {
	if len(args) == 0 {
		return fail(d, usage.Errorf("usage: %s "+remoteUsage, toolName))
	}
	sub := args[0]
	if sub != "status" && sub != "watchdog" && sub != "refresh" {
		return fail(d, usage.Errorf("usage: %s "+remoteUsage, toolName))
	}
	fs := flag.NewFlagSet("remote "+sub, flag.ContinueOnError)
	fs.SetOutput(d.Stderr)
	unit := fs.String("unit", "", "the systemd user unit that runs the server")
	var (
		asJSON     *bool
		strikes    *int
		probe      *string
		forceAfter *time.Duration
	)
	switch sub {
	case "status":
		asJSON = fs.Bool("json", false, "print JSON")
	case "watchdog":
		strikes = fs.Int("strikes", remoteStrikes, "runs in a row without a connection before the unit is restarted")
		probe = fs.String("probe", remoteProbe, "HOST:PORT a TCP connection to which says the network is up")
	case "refresh":
		forceAfter = fs.Duration("force-after", remoteForceAfter, "how long a server on an old Claude Code waits for idle sessions before it is restarted anyway")
	}
	if code, ok := parseFlags(fs, args[1:]); !ok {
		return code
	}
	if fs.NArg() != 1 || *unit == "" {
		return fail(d, usage.Errorf("usage: %s "+remoteUsage, toolName))
	}
	if strikes != nil && *strikes < 1 {
		return fail(d, usage.Errorf("--strikes is at least 1, not %d", *strikes))
	}
	if forceAfter != nil && *forceAfter < 0 {
		return fail(d, usage.Errorf("--force-after is not negative (%s)", *forceAfter))
	}
	w, err := load(d)
	if err != nil {
		return fail(d, err)
	}
	p, err := w.lookup(fs.Arg(0))
	if err != nil {
		return fail(d, err)
	}
	if p.Reserved() {
		return fail(d, w.reserved(p, "runs no server"))
	}
	r := remoteServer{d: d, w: w, p: p, unit: *unit}
	switch sub {
	case "status":
		return r.status(*asJSON)
	case "watchdog":
		return r.watchdog(*strikes, *probe)
	default:
		return r.refresh(*forceAfter)
	}
}

// remoteServer is one profile's Remote Control server and the unit that
// runs it.
type remoteServer struct {
	d    Deps
	w    *world
	p    profile.Profile
	unit string
}

// remoteReading is what status prints: the unit, its server process, and
// the sessions that server started. Every key is always present.
type remoteReading struct {
	Profile string `json:"profile"`
	Unit    string `json:"unit"`
	// LoggedIn: the profile has an account. A server cannot connect
	// without one, and watchdog and refresh leave such a profile alone.
	LoggedIn bool `json:"logged_in"`
	// ActiveState is systemd's word for the unit: active, activating,
	// inactive, failed, …; "" when systemd could not be asked.
	ActiveState string `json:"active_state"`
	// Enabled: the unit is started with the user manager.
	Enabled bool `json:"enabled"`
	// PID is the unit's main process, the server; 0 when it has none.
	PID int `json:"pid"`
	// Version is the Claude Code the server runs, and Installed the one
	// installed; "" when unknown.
	Version   string `json:"version"`
	Installed string `json:"installed_version"`
	// Outdated: the server runs another Claude Code than the installed
	// one, or one whose file an update has deleted.
	Outdated      bool `json:"outdated"`
	BinaryDeleted bool `json:"binary_deleted"`
	// Connections is how many connections out of the machine the server
	// holds (remote.Connections); Connected is that there is one.
	Connections int  `json:"connections"`
	Connected   bool `json:"connected"`
	// Sessions is how many sessions the server started are running, and
	// Active how many of them are not idle.
	Sessions int `json:"sessions"`
	Active   int `json:"active_sessions"`
}

// idle reports whether a restart would interrupt nothing: every session
// the server started says it is idle.
func (r remoteReading) idle() bool { return r.Active == 0 }

func (r *remoteServer) env() []string { return launch.EnvList(r.d.Env) }

// read asks systemd for the unit and /proc for its server.
func (r *remoteServer) read() remoteReading {
	out := remoteReading{Profile: r.p.Name, Unit: r.unit, LoggedIn: r.p.Account != ""}
	shown, _ := r.d.output(r.d.Env, "systemctl", "--user", "show", "--property=ActiveState,MainPID,UnitFileState", r.unit)
	for _, line := range strings.Split(string(shown), "\n") {
		switch k, v, _ := strings.Cut(strings.TrimSpace(line), "="); k {
		case "ActiveState":
			out.ActiveState = v
		case "MainPID":
			out.PID, _ = strconv.Atoi(v)
		case "UnitFileState":
			out.Enabled = v == "enabled" || v == "enabled-runtime"
		}
	}
	out.Installed = installedVersion(r.d, r.w, r.d.Env)
	if out.PID <= 0 {
		return out
	}
	if target, err := os.Readlink(filepath.Join(r.d.ProcRoot, strconv.Itoa(out.PID), "exe")); err == nil {
		out.Version = sessions.VersionOf(target)
		out.BinaryDeleted = out.Version != "" && strings.HasSuffix(target, " (deleted)")
	}
	out.Outdated = out.BinaryDeleted || (out.Installed != "" && out.Version != "" && out.Version != out.Installed)
	out.Connections, _ = remote.Connections(r.d.ProcRoot, out.PID)
	out.Connected = out.Connections > 0
	for _, s := range sessions.Live([]profile.Profile{r.p}, r.d.ProcRoot, nil) {
		// A session started by hand in the same profile is not the
		// server's: a restart of the unit does not end it.
		if !remote.Below(r.d.ProcRoot, s.PID, out.PID) {
			continue
		}
		out.Sessions++
		if s.Status != "idle" {
			out.Active++
		}
	}
	return out
}

func (r *remoteServer) status(asJSON bool) int {
	st := r.read()
	if asJSON {
		return writeJSON(r.d, st)
	}
	say := func(format string, a ...any) { fmt.Fprintf(printableWriter{r.d.Stdout}, format+"\n", a...) }
	account := r.p.Account
	if account == "" {
		account = "not logged in"
	}
	say("profile      %s (%s)", st.Profile, account)
	enabled := "not enabled"
	if st.Enabled {
		enabled = "enabled"
	}
	state := st.ActiveState
	if state == "" {
		state = "unknown"
	}
	say("unit         %s: %s, %s", st.Unit, state, enabled)
	if st.PID <= 0 {
		say("server       not running")
		return exitOK
	}
	version := st.Version
	if version == "" {
		version = "unknown version"
	}
	switch {
	case st.BinaryDeleted:
		version += " (deleted; installed: " + st.Installed + ")"
	case st.Outdated:
		version += " (installed: " + st.Installed + ")"
	}
	say("server       PID %d, Claude Code %s", st.PID, version)
	if st.Connected {
		say("connection   connected (%s)", countOf(st.Connections, "connection"))
	} else {
		say("connection   not connected")
	}
	say("sessions     %d running, %d not idle", st.Sessions, st.Active)
	return exitOK
}

// remoteRecord is what watchdog and refresh remember between runs about
// one server process: both are counted for the process, so a server
// started again starts clean.
type remoteRecord struct {
	PID int `json:"pid"`
	// ProcStart is the process's start time as /proc says it: the same
	// PID with another start time is another process.
	ProcStart string `json:"proc_start"`
	// Strikes is how many runs of the watchdog in a row found it without
	// a connection while the network was up.
	Strikes int `json:"strikes,omitempty"`
	// OutdatedSince is when refresh first found it on an old Claude Code.
	OutdatedSince time.Time `json:"outdated_since,omitzero"`
}

func (r *remoteServer) recordPath() string {
	return filepath.Join(pluginsStateDir(r.w), "remote-"+r.p.Name+".json")
}

// record is the record kept for the process pid; an empty one when none is
// kept, it cannot be read, or it is another process's.
func (r *remoteServer) record(pid int) remoteRecord {
	start, _ := sessions.StartTime(r.d.ProcRoot, pid)
	fresh := remoteRecord{PID: pid, ProcStart: start}
	data, err := os.ReadFile(r.recordPath())
	if err != nil {
		return fresh
	}
	var rec remoteRecord
	if json.Unmarshal(data, &rec) != nil || rec.PID != pid || rec.ProcStart != start {
		return fresh
	}
	return rec
}

func (r *remoteServer) save(rec remoteRecord) error {
	data, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return err
	}
	path := r.recordPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	// Beside the file, then renamed over it: a reader never sees half.
	tmp := path + ".new"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// lock makes watchdog and refresh of one profile run one at a time: both
// read and write the record, and both restart the unit.
func (r *remoteServer) lock() (unlock func(), err error) {
	dir := pluginsStateDir(r.w)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(dir, "remote-"+r.p.Name+".lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		f.Close()
		return nil, err
	}
	return func() { f.Close() }, nil
}

// systemctl runs one systemctl --user verb on the unit, and says what it
// did on standard output.
func (r *remoteServer) systemctl(verb, why string) error {
	fmt.Fprintf(printableWriter{r.d.Stdout}, "%s: %s %s: %s\n", toolName, verb, r.unit, why)
	if err := r.d.Run([]string{"systemctl", "--user", verb, r.unit}, r.env(), nil, r.d.Stderr, r.d.Stderr); err != nil {
		return fmt.Errorf("systemctl --user %s %s: %w", verb, r.unit, err)
	}
	return nil
}

func (r *remoteServer) note(format string, a ...any) {
	fmt.Fprintf(printableWriter{r.d.Stdout}, "%s: %s\n", toolName, fmt.Sprintf(format, a...))
}

// online reports whether a TCP connection to probe can be made: the name
// resolves and the other end answers.
func (r *remoteServer) online(probe string) bool {
	dial := r.d.Dial
	if dial == nil {
		dial = dialTCP
	}
	return dial(probe, remoteProbeWait) == nil
}

func dialTCP(addr string, timeout time.Duration) error {
	c, err := net.DialTimeout("tcp", addr, timeout)
	if err != nil {
		return err
	}
	return c.Close()
}

func (d Deps) now() time.Time {
	if d.Now != nil {
		return d.Now()
	}
	return time.Now()
}

// watchdog makes sure the server is connected while the network is up. It
// starts a unit that is enabled and has stopped, and restarts one whose
// server has held no connection for `strikes` runs in a row. It leaves
// alone a profile that is not logged in, a unit that is not enabled (it
// was not asked for on this machine, or was switched off by hand), and
// everything while the network is down: a restart would not help, and the
// server finds its way back by itself.
func (r *remoteServer) watchdog(strikes int, probe string) int {
	if !r.loggedIn() {
		return exitOK
	}
	unlock, err := r.lock()
	if err != nil {
		return fail(r.d, err)
	}
	defer unlock()
	st := r.read()
	switch {
	case st.ActiveState == "":
		return fail(r.d, fmt.Errorf("systemd did not say what state %s is in", r.unit))
	case !st.Enabled:
		r.note("%s is not enabled: nothing is watched", r.unit)
		return exitOK
	case st.ActiveState == "inactive" || st.ActiveState == "failed":
		if !r.online(probe) {
			r.note("%s is %s and %s cannot be reached: nothing is started", r.unit, st.ActiveState, probe)
			return exitOK
		}
		if err := r.systemctl("start", "it is "+st.ActiveState); err != nil {
			return fail(r.d, err)
		}
		return exitOK
	case st.ActiveState != "active" || st.PID <= 0:
		r.note("%s is %s: nothing to do", r.unit, st.ActiveState)
		return exitOK
	}
	rec := r.record(st.PID)
	if st.Connected {
		if rec.Strikes != 0 {
			rec.Strikes = 0
			if err := r.save(rec); err != nil {
				return fail(r.d, err)
			}
		}
		r.note("%s is connected (%s)", r.unit, countOf(st.Connections, "connection"))
		return exitOK
	}
	if !r.online(probe) {
		r.note("%s is not connected and %s cannot be reached: the network is down, nothing is restarted", r.unit, probe)
		return exitOK
	}
	rec.Strikes++
	if rec.Strikes < strikes {
		r.note("%s is not connected while %s can be reached (%d of %d before a restart)", r.unit, probe, rec.Strikes, strikes)
		if err := r.save(rec); err != nil {
			return fail(r.d, err)
		}
		return exitOK
	}
	why := fmt.Sprintf("its server held no connection in %s while %s could be reached", countOf(rec.Strikes, "check"), probe)
	if st.Active > 0 {
		why += fmt.Sprintf("; %s not idle ends with it", countOf(st.Active, "session"))
	}
	if err := r.systemctl("restart", why); err != nil {
		return fail(r.d, err)
	}
	return exitOK
}

// refresh brings the profile to its config, updates its plugins, and
// starts the server again when it runs an old Claude Code: at once when
// every session it started is idle, and once it has been out of date for
// forceAfter whatever they are doing.
func (r *remoteServer) refresh(forceAfter time.Duration) int {
	if !r.loggedIn() {
		return exitOK
	}
	failed := false
	// A profile with no config recorded has nothing to be brought to.
	if r.w.cfg.ProfileConf(r.p.Name).Config != "" {
		if cmdApply([]string{r.p.Name}, r.d) != exitOK {
			failed = true
		}
	}
	if cmdPlugins([]string{"update", r.p.Name}, r.d) != exitOK {
		failed = true
	}
	unlock, err := r.lock()
	if err != nil {
		return fail(r.d, err)
	}
	defer unlock()
	if err := r.restartIfOutdated(forceAfter); err != nil {
		return fail(r.d, err)
	}
	if failed {
		return exitFail
	}
	return exitOK
}

func (r *remoteServer) restartIfOutdated(forceAfter time.Duration) error {
	st := r.read()
	if st.ActiveState != "active" || st.PID <= 0 {
		// Its next start is on the installed Claude Code anyway.
		r.note("%s is not running: nothing to restart", r.unit)
		return nil
	}
	rec := r.record(st.PID)
	if !st.Outdated {
		r.note("%s runs the installed Claude Code (%s)", r.unit, st.Version)
		if !rec.OutdatedSince.IsZero() {
			rec.OutdatedSince = time.Time{}
			return r.save(rec)
		}
		return nil
	}
	now := r.d.now()
	if rec.OutdatedSince.IsZero() {
		rec.OutdatedSince = now.UTC().Truncate(time.Second)
		if err := r.save(rec); err != nil {
			return err
		}
	}
	change := fmt.Sprintf("it runs Claude Code %s and %s is installed", st.Version, st.Installed)
	if st.BinaryDeleted {
		change = fmt.Sprintf("it runs Claude Code %s, whose file an update deleted", st.Version)
	}
	waited := now.Sub(rec.OutdatedSince)
	switch {
	case st.idle():
		return r.systemctl("restart", change+", and no session is in use")
	case waited >= forceAfter:
		return r.systemctl("restart", fmt.Sprintf("%s, for %s now; %s not idle ends with it",
			change, waited.Round(time.Minute), countOf(st.Active, "session")))
	}
	r.note("%s is out of date (%s) but %s not idle: it is restarted when idle, or in %s whatever runs",
		r.unit, change, countOf(st.Active, "session"), (forceAfter - waited).Round(time.Minute))
	return nil
}

// loggedIn reports whether the profile has an account, and says so when it
// has none: its unit has nothing to connect as, and that is no failure of
// a timer's run (the machine is waiting for its one login by hand).
func (r *remoteServer) loggedIn() bool {
	if r.p.Account == "" {
		r.note("profile %s is not logged in: nothing to do", r.p.Name)
		return false
	}
	return true
}

package cli

import (
	"encoding/json"
	"errors"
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
	// the server without a connection, or without the session it recorded,
	// before it is restarted: one run can fall between two of the server's
	// own requests, or just after its start.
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
		strikes = fs.Int("strikes", remoteStrikes, "runs in a row without a connection, or without its session, before the unit is restarted")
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
	// inactive, failed, …; "" when systemd could not be asked, or has no
	// such unit (it then says inactive of it, which would read as a unit
	// that is merely stopped).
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
	// ConnectionsError is why the connections could not be read ("" when
	// they were): Connections is then 0 and Connected false, and neither
	// says anything.
	ConnectionsError string `json:"connections_error"`
	// Sessions is how many sessions the server started are running, and
	// Active how many of them are not idle.
	Sessions int `json:"sessions"`
	Active   int `json:"active_sessions"`
	// Session is the session this server process recorded that it holds
	// (serverSession); "" when it recorded none. SessionLost: it recorded
	// one and runs no session, so nothing answers for the one it names.
	Session     string `json:"session"`
	SessionLost bool   `json:"session_lost"`
}

// idle reports whether a restart would interrupt nothing: every session
// the server started says it is idle.
func (r remoteReading) idle() bool { return r.Active == 0 }

func (r *remoteServer) env() []string { return launch.EnvList(r.d.Env) }

// read asks systemd for the unit and /proc for its server.
func (r *remoteServer) read() remoteReading {
	out := remoteReading{Profile: r.p.Name, Unit: r.unit, LoggedIn: r.p.Account != ""}
	missing := false
	shown, _ := r.d.output(r.d.Env, "systemctl", "--user", "show", "--property=LoadState,ActiveState,MainPID,UnitFileState", r.unit)
	for _, line := range strings.Split(string(shown), "\n") {
		switch k, v, _ := strings.Cut(strings.TrimSpace(line), "="); k {
		case "ActiveState":
			out.ActiveState = v
		case "MainPID":
			out.PID, _ = strconv.Atoi(v)
		case "UnitFileState":
			out.Enabled = v == "enabled" || v == "enabled-runtime"
		case "LoadState":
			missing = v == "not-found"
		}
	}
	if missing {
		out.ActiveState, out.PID, out.Enabled = "", 0, false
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
	if n, err := remote.Connections(r.d.ProcRoot, out.PID); err != nil {
		out.ConnectionsError = err.Error()
	} else {
		out.Connections = n
	}
	out.Connected = out.Connections > 0
	registered := map[int]bool{}
	// Every profile's records: a session the server starts for a project
	// can keep its record in another profile's directory than the server's.
	for _, s := range sessions.Live(r.w.profiles, r.d.ProcRoot, nil) {
		// A session started by hand in the same profile is not the
		// server's: a restart of the unit does not end it.
		if !remote.Below(r.d.ProcRoot, s.PID, out.PID) {
			continue
		}
		registered[s.PID] = true
		out.Sessions++
		if s.Status != "idle" {
			out.Active++
		}
	}
	// A Claude Code the server started that has not written its record
	// yet is a session just starting: in use, whatever it goes on to say.
	for _, pid := range remote.Children(r.d.ProcRoot, out.PID) {
		if registered[pid] {
			continue
		}
		if target, err := os.Readlink(filepath.Join(r.d.ProcRoot, strconv.Itoa(pid), "exe")); err == nil && sessions.VersionOf(target) != "" {
			out.Sessions++
			out.Active++
		}
	}
	out.Session = r.serverSession(out.PID)
	out.SessionLost = out.Session != "" && out.Sessions == 0
	return out
}

// serverSession is the session that the server process pid recorded that
// it holds: the sessionId of bridge-pointer.json in the profile's project
// directory for the directory the server runs in, when the pid and start
// time in it are this process's. Claude Code writes that record when the
// server takes a session up, and was seen (2.1.358) to keep and renew it
// after the session's process ended. "" when there is no such record, it
// cannot be read, or another process wrote it (a server before this one):
// such a record says nothing of this server.
func (r *remoteServer) serverSession(pid int) string {
	start, _ := sessions.StartTime(r.d.ProcRoot, pid)
	cwd, err := os.Readlink(filepath.Join(r.d.ProcRoot, strconv.Itoa(pid), "cwd"))
	if err != nil || start == "" {
		return ""
	}
	// A directory whose name Claude Code cuts and hashes (sessions.Munge)
	// is not found here, and reads as no record.
	data, err := os.ReadFile(filepath.Join(r.p.Dir, "projects", sessions.Munge(cwd), "bridge-pointer.json"))
	if err != nil {
		return ""
	}
	var rec struct {
		SessionID string `json:"sessionId"`
		PID       int    `json:"pid"`
		// A string as 2.1.358 writes it; a number is read too.
		ProcStart json.RawMessage `json:"procStart"`
	}
	if json.Unmarshal(data, &rec) != nil || rec.PID != pid || strings.Trim(string(rec.ProcStart), `"`) != start {
		return ""
	}
	return rec.SessionID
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
	case st.BinaryDeleted && st.Installed == "":
		version += " (deleted)"
	case st.BinaryDeleted:
		version += " (deleted; installed: " + st.Installed + ")"
	case st.Outdated:
		version += " (installed: " + st.Installed + ")"
	}
	say("server       PID %d, Claude Code %s", st.PID, version)
	if st.ConnectionsError != "" {
		say("connection   unknown (cannot be read: %s)", st.ConnectionsError)
	} else if st.Connected {
		say("connection   connected (%s)", countOf(st.Connections, "connection"))
	} else {
		say("connection   not connected")
	}
	lost := ""
	if st.SessionLost {
		lost = fmt.Sprintf(" (%s is lost: the server's record names it, and the server runs no session)", st.Session)
	}
	say("sessions     %d running, %d not idle%s", st.Sessions, st.Active, lost)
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
	// a connection while the network was up, and SessionStrikes how many
	// in a row found it connected without the session it recorded. A run
	// that adds to one clears the other.
	Strikes        int `json:"strikes,omitempty"`
	SessionStrikes int `json:"session_strikes,omitempty"`
	// OutdatedSince is when refresh first found it on an old Claude Code.
	OutdatedSince time.Time `json:"outdated_since,omitzero"`

	// The rest is about the unit, not one process, and is kept when the
	// server is another process: it is what stops a restart that did not
	// help from being made again and again.

	// Restarts is how many times in a row the watchdog restarted the unit
	// without a run in between that found it connected and with the
	// session it recorded, and LastRestart when it last did.
	Restarts    int       `json:"watchdog_restarts,omitempty"`
	LastRestart time.Time `json:"last_watchdog_restart,omitzero"`
	// RefreshedFor is the installed Claude Code that refresh last
	// restarted the unit to get onto.
	RefreshedFor string `json:"refreshed_for,omitempty"`
}

// remoteBackoff is how long after its last restart of the unit the
// watchdog leaves it alone, when that was its restarts-th in a row that
// did not get the server working: 20 minutes after the first, twice as
// long after each one more, and never more than 6 hours.
func remoteBackoff(restarts int) time.Duration {
	wait := 10 * time.Minute
	for range restarts {
		if wait *= 2; wait >= 6*time.Hour {
			return 6 * time.Hour
		}
	}
	return wait
}

func (r *remoteServer) recordPath() string {
	return filepath.Join(pluginsStateDir(r.w), "remote-"+r.p.Name+".json")
}

// record is the record kept, for the process pid: what is kept about
// another process (or about one whose start time cannot be read, which may
// be another) is left out, and what is kept about the unit is not.
func (r *remoteServer) record(pid int) remoteRecord {
	start, _ := sessions.StartTime(r.d.ProcRoot, pid)
	fresh := remoteRecord{PID: pid, ProcStart: start}
	data, err := os.ReadFile(r.recordPath())
	if err != nil {
		return fresh
	}
	var rec remoteRecord
	if json.Unmarshal(data, &rec) != nil {
		return fresh
	}
	if rec.PID != pid || rec.ProcStart != start || start == "" {
		fresh.Restarts, fresh.LastRestart, fresh.RefreshedFor = rec.Restarts, rec.LastRestart, rec.RefreshedFor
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

// errRemoteBusy is lock's when it was told not to wait and another run
// holds the lock.
var errRemoteBusy = errors.New("another run holds the lock")

// lock makes watchdog and refresh of one profile run one at a time: both
// read and write the record, and both restart the unit. With wait unset
// it gives errRemoteBusy instead of waiting for the other run: the
// watchdog's next run is minutes away, and runs that wait pile up.
func (r *remoteServer) lock(wait bool) (unlock func(), err error) {
	dir := pluginsStateDir(r.w)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(dir, "remote-"+r.p.Name+".lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	how := syscall.LOCK_EX
	if !wait {
		how |= syscall.LOCK_NB
	}
	if err := syscall.Flock(int(f.Fd()), how); err != nil {
		f.Close()
		if !wait && errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, errRemoteBusy
		}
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

// watchdog makes sure the server is connected while the network is up, and
// still has the session it took up. It starts a unit that is enabled and
// has stopped, and restarts one whose server has held no connection for
// `strikes` runs in a row, or has for as many been connected without the
// session its own record names (remoteReading.SessionLost: the session's
// process ended, which the server does not put right by itself, and a
// restart takes the session up again; it also ends whatever that session
// left running in the unit). It leaves alone a profile that is
// not logged in, a unit that is not enabled (it was not asked for on this
// machine, or was switched off by hand), and everything while the network
// is down: a restart would not help, and the server finds its way back by
// itself.
func (r *remoteServer) watchdog(strikes int, probe string) int {
	if !r.loggedIn() {
		return exitOK
	}
	unlock, err := r.lock(false)
	if errors.Is(err, errRemoteBusy) {
		r.note("another watchdog or refresh of profile %s is running: nothing is checked this time", r.p.Name)
		return exitOK
	}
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
	if st.Connected && !st.SessionLost {
		if rec.Strikes != 0 || rec.SessionStrikes != 0 || rec.Restarts != 0 {
			rec.Strikes, rec.SessionStrikes, rec.Restarts, rec.LastRestart = 0, 0, 0, time.Time{}
			if err := r.save(rec); err != nil {
				return fail(r.d, err)
			}
		}
		r.note("%s is connected (%s)", r.unit, countOf(st.Connections, "connection"))
		return exitOK
	}
	if !st.Connected && st.ConnectionsError != "" {
		// Not known is not "none": no strike, and a failure to be seen.
		return fail(r.d, fmt.Errorf("the connections of %s (PID %d) cannot be read: %s", r.unit, st.PID, st.ConnectionsError))
	}
	// A server that reads as connected is asked about too: a connection
	// whose other end went away without a word still counts for a while,
	// and a restart made while the network is down gets nothing back.
	if !r.online(probe) {
		if st.Connected {
			r.note("%s runs no session, though its server's record names %s, and %s cannot be reached: the network is down, nothing is restarted", r.unit, st.Session, probe)
		} else {
			r.note("%s is not connected and %s cannot be reached: the network is down, nothing is restarted", r.unit, probe)
		}
		// Strikes are runs in a row: one before the network went down
		// does not count with one after it came back.
		if rec.Strikes != 0 || rec.SessionStrikes != 0 {
			rec.Strikes, rec.SessionStrikes = 0, 0
			if err := r.save(rec); err != nil {
				return fail(r.d, err)
			}
		}
		return exitOK
	}
	// What is wrong, for the line of a strike; why, for the line of a
	// restart; and for the failure of a restart held back, what is still
	// wrong, while what, and what to look at.
	var count int
	var wrong, why, still, while, hint string
	if st.Connected {
		rec.Strikes = 0
		rec.SessionStrikes++
		count = rec.SessionStrikes
		wrong = fmt.Sprintf("%s is connected but runs no session, though its server's record names %s", r.unit, st.Session)
		why = fmt.Sprintf("its server ran no session in %s, though its record names %s", countOf(count, "check"), st.Session)
		still, hint = "still runs no session", "try: journalctl --user -u "+r.unit
	} else {
		rec.SessionStrikes = 0
		rec.Strikes++
		count = rec.Strikes
		wrong = fmt.Sprintf("%s is not connected while %s can be reached", r.unit, probe)
		why = fmt.Sprintf("its server held no connection in %s while %s could be reached", countOf(count, "check"), probe)
		still, while = "is still not connected", ", while "+probe+" can be reached"
		hint = fmt.Sprintf("is profile %s's login still good? try: journalctl --user -u %s", r.p.Name, r.unit)
	}
	if count < strikes {
		r.note("%s (%d of %d before a restart)", wrong, count, strikes)
		if err := r.save(rec); err != nil {
			return fail(r.d, err)
		}
		return exitOK
	}
	// A restart that did not get it working is not made again at once:
	// a login that has lapsed, a proxy on this machine (whose connections
	// do not count), or a session that ends each time it is taken up, is
	// not put right by another one, and each one ends the sessions. It is
	// a failure, so that it is seen.
	now := r.d.now()
	// A last restart in the future (the clock was set back) was just now,
	// and is kept as that: the wait is then no longer than it should be.
	if rec.LastRestart.After(now) {
		rec.LastRestart = now.UTC().Truncate(time.Second)
	}
	if wait := remoteBackoff(rec.Restarts) - now.Sub(rec.LastRestart); rec.Restarts > 0 && wait > 0 {
		if err := r.save(rec); err != nil {
			return fail(r.d, err)
		}
		return fail(r.d, fmt.Errorf("%s %s after %s by the watchdog%s: it is not restarted again for %s (%s)",
			r.unit, still, countOf(rec.Restarts, "restart"), while, wait.Round(time.Minute), hint))
	}
	if st.Active > 0 {
		why += fmt.Sprintf("; %s not idle ends with it", countOf(st.Active, "session"))
	}
	// Written before the restart: afterwards the server is another
	// process, and a run that follows at once must find the count.
	before := rec
	rec.Strikes, rec.SessionStrikes, rec.Restarts, rec.LastRestart = 0, 0, rec.Restarts+1, now.UTC().Truncate(time.Second)
	if err := r.save(rec); err != nil {
		return fail(r.d, err)
	}
	if err := r.systemctl("restart", why); err != nil {
		// No restart was made: none is counted, and the next run tries.
		if saveErr := r.save(before); saveErr != nil {
			warn(r.d, "%v", saveErr)
		}
		return fail(r.d, err)
	}
	return exitOK
}

// refresh brings the profile to its settings files, updates its plugins, and
// starts the server again when it runs an old Claude Code: at once when
// every session it started is idle, and once it has been out of date for
// forceAfter whatever they are doing.
func (r *remoteServer) refresh(forceAfter time.Duration) int {
	if !r.loggedIn() {
		return exitOK
	}
	failed := false
	// What doctor checks is applied, with a config recorded or without. With
	// nothing managed there is nothing to bring the profile to; when what it
	// should hold cannot be worked out, apply says why, and changes nothing.
	if e, err := r.w.resolveFor(r.p.Name, ""); err != nil || !e.Unmanaged {
		if cmdApply([]string{r.p.Name}, r.d) != exitOK {
			failed = true
		}
	}
	if cmdPlugins([]string{"update", r.p.Name}, r.d) != exitOK {
		failed = true
	}
	unlock, err := r.lock(true)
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
	if st.ActiveState == "" {
		return fmt.Errorf("systemd did not say what state %s is in", r.unit)
	}
	if st.ActiveState != "active" || st.PID <= 0 {
		// Its next start is on the installed Claude Code anyway.
		r.note("%s is not running: nothing to restart", r.unit)
		return nil
	}
	rec := r.record(st.PID)
	if !st.Outdated {
		r.note("%s runs the installed Claude Code (%s)", r.unit, st.Version)
		if !rec.OutdatedSince.IsZero() || rec.RefreshedFor != "" {
			rec.OutdatedSince, rec.RefreshedFor = time.Time{}, ""
			return r.save(rec)
		}
		return nil
	}
	// Restarted for this very version already, and still not on it: the
	// unit starts another Claude Code than the one that is installed here
	// (a path of its own), and one more restart changes nothing.
	if st.Installed != "" && rec.RefreshedFor == st.Installed {
		return fmt.Errorf("%s was restarted to get onto Claude Code %s and still runs %s: it is not restarted again (does the unit start the installed claude?)",
			r.unit, st.Installed, st.Version)
	}
	now := r.d.now()
	// Since a time in the future (the clock was set back) is since now.
	if rec.OutdatedSince.IsZero() || rec.OutdatedSince.After(now) {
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
	why := ""
	switch {
	case st.idle():
		why = change + ", and no session is in use"
	case waited >= forceAfter:
		why = fmt.Sprintf("%s, for %s now; %s not idle ends with it", change, waited.Round(time.Minute), countOf(st.Active, "session"))
	}
	if why != "" {
		before := rec
		rec.RefreshedFor = st.Installed
		if err := r.save(rec); err != nil {
			return err
		}
		if err := r.systemctl("restart", why); err != nil {
			// No restart was made: the next run tries again.
			if saveErr := r.save(before); saveErr != nil {
				warn(r.d, "%v", saveErr)
			}
			return err
		}
		return nil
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

package cli

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

const remoteUnit = "claude-remote-control@host.service"

// remoteWorld is the profile rc, logged in, with a server (PID 900) run by
// remoteUnit on Claude Code `running` while `installed` is installed, and
// one session it started (PID 901) in the given status. The network is up
// and the server holds one connection out of the machine.
type remoteWorld struct {
	*fixture
	dir   string
	now   time.Time
	up    bool
	dials []string
}

func newRemoteWorld(t *testing.T, installed, running, status string) *remoteWorld {
	t.Helper()
	f := newFixture(t)
	w := &remoteWorld{fixture: f, dir: f.profile("rc", "me@example.org"), up: true,
		now: time.Date(2026, 12, 13, 9, 0, 0, 0, time.UTC)}
	versions := f.nativeClaude(installed)
	f.process(900, 1, "9000", "claude remote-control --name host")
	if err := os.Symlink(filepath.Join(versions, running), filepath.Join(f.d.ProcRoot, "900", "exe")); err != nil {
		t.Fatal(err)
	}
	f.process(901, 900, "9010", running+" --print --sdk-url https://example.org/session")
	f.write(filepath.Join(w.dir, "sessions", "901.json"),
		`{"pid":901,"sessionId":"8704bb56-d08c-51f0-bfe3-047380097b14","procStart":"9010","status":"`+status+`"}`, 0o644)
	w.unit("active", 900, "enabled")
	w.connected(true)
	f.d.Dial = func(addr string, _ time.Duration) error {
		w.dials = append(w.dials, addr)
		if !w.up {
			return errors.New("network is unreachable")
		}
		return nil
	}
	f.d.Now = func() time.Time { return w.now }
	return w
}

// unit sets what systemd says of the unit.
func (w *remoteWorld) unit(state string, pid int, fileState string) {
	w.runOut = map[string]string{"systemctl --user show": "ActiveState=" + state + "\nMainPID=" +
		itoa(pid) + "\nUnitFileState=" + fileState + "\n"}
}

func itoa(n int) string { b, _ := json.Marshal(n); return string(b) }

// connected gives the server one established connection to another
// machine, or only one to this machine.
func (w *remoteWorld) connected(yes bool) {
	w.t.Helper()
	dir := filepath.Join(w.d.ProcRoot, "900")
	if err := os.RemoveAll(filepath.Join(dir, "fd")); err != nil {
		w.t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "fd"), 0o755); err != nil {
		w.t.Fatal(err)
	}
	if err := os.Symlink("socket:[77]", filepath.Join(dir, "fd", "9")); err != nil {
		w.t.Fatal(err)
	}
	// 00000000 is no loopback address on any machine; 7F7F7F7F is one on
	// every machine, whichever way it writes its numbers.
	peer := "7F7F7F7F:01BB"
	if yes {
		peer = "C6336409:01BB"
	}
	w.write(filepath.Join(dir, "net", "tcp"), "header\n   0: C0000207:9C40 "+peer+
		" 01 00000000:00000000 00:00000000 00000000  1000        0 77 1 0 20 4 30 10 -1\n", 0o644)
}

// systemctls are the systemctl verbs run on the unit, other than show.
func (w *remoteWorld) systemctls() []string {
	var out []string
	for _, argv := range w.runs {
		if len(argv) == 4 && argv[0] == "systemctl" && argv[2] != "show" {
			out = append(out, argv[2]+" "+argv[3])
		}
	}
	return out
}

func (w *remoteWorld) remote(args ...string) int {
	w.t.Helper()
	w.runs = nil
	return w.run("claude-profile", append([]string{"remote"}, args...)...)
}

func TestRemoteStatus(t *testing.T) {
	w := newRemoteWorld(t, "2.1.346", "2.1.339", "busy")
	// A session started by hand in the same profile is not the server's.
	w.process(950, 1, "9500", "claude")
	w.write(filepath.Join(w.dir, "sessions", "950.json"),
		`{"pid":950,"sessionId":"11111111-d08c-51f0-bfe3-047380097b14","procStart":"9500","status":"busy"}`, 0o644)
	if code := w.remote("status", "--json", "--unit", remoteUnit, "rc"); code != exitOK {
		t.Fatalf("exit %d: %s", code, w.errb)
	}
	var got remoteReading
	if err := json.Unmarshal(w.out.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	want := remoteReading{Profile: "rc", Unit: remoteUnit, LoggedIn: true, ActiveState: "active", Enabled: true, PID: 900,
		Version: "2.1.339", Installed: "2.1.346", Outdated: true, Connections: 1, Connected: true, Sessions: 1, Active: 1}
	if got != want {
		t.Errorf("status:\n got %+v\nwant %+v", got, want)
	}
	// Every key is there, whatever its value.
	var keys map[string]any
	json.Unmarshal(w.out.Bytes(), &keys)
	for _, k := range []string{"profile", "unit", "logged_in", "active_state", "enabled", "pid", "version", "installed_version",
		"outdated", "binary_deleted", "connections", "connected", "sessions", "active_sessions"} {
		if _, ok := keys[k]; !ok {
			t.Errorf("no key %q in %s", k, w.out)
		}
	}
	if code := w.remote("status", "--unit", remoteUnit, "rc"); code != exitOK {
		t.Fatalf("exit %d: %s", code, w.errb)
	}
	for _, line := range []string{"profile      rc (me@example.org)", "unit         " + remoteUnit + ": active, enabled",
		"server       PID 900, Claude Code 2.1.339 (installed: 2.1.346)", "connection   connected (1 connection)",
		"sessions     1 running, 1 not idle"} {
		if !strings.Contains(w.out.String(), line+"\n") {
			t.Errorf("no line %q in:\n%s", line, w.out)
		}
	}
	if got := w.systemctls(); got != nil {
		t.Errorf("status ran %q", got)
	}
}

func TestRemoteStatusNotRunning(t *testing.T) {
	w := newRemoteWorld(t, "2.1.346", "2.1.346", "idle")
	w.unit("inactive", 0, "disabled")
	if code := w.remote("status", "--unit", remoteUnit, "rc"); code != exitOK {
		t.Fatalf("exit %d: %s", code, w.errb)
	}
	if out := w.out.String(); !strings.Contains(out, ": inactive, not enabled\n") || !strings.Contains(out, "server       not running\n") {
		t.Errorf("status:\n%s", out)
	}
}

func TestRemoteUsage(t *testing.T) {
	w := newRemoteWorld(t, "2.1.346", "2.1.346", "idle")
	w.profile("default", "me@example.org")
	for _, args := range [][]string{
		nil, {"bogus"}, {"status", "rc"}, {"status", "--unit", remoteUnit}, {"status", "--unit", remoteUnit, "rc", "extra"},
		{"status", "--unit", remoteUnit, "nosuch"}, {"status", "--unit", remoteUnit, "default"},
		{"watchdog", "--unit", remoteUnit, "--strikes", "0", "rc"}, {"watchdog", "--json", "--unit", remoteUnit, "rc"},
		{"refresh", "--unit", remoteUnit, "--force-after", "-1h", "rc"}, {"refresh", "--strikes", "2", "--unit", remoteUnit, "rc"},
	} {
		if code := w.remote(args...); code != exitUsage {
			t.Errorf("remote %q: exit %d, want %d (%s)", args, code, exitUsage, w.errb)
		}
		if got := w.systemctls(); got != nil {
			t.Errorf("remote %q ran %q", args, got)
		}
	}
}

func TestRemoteWatchdogConnected(t *testing.T) {
	w := newRemoteWorld(t, "2.1.346", "2.1.346", "idle")
	if code := w.remote("watchdog", "--unit", remoteUnit, "rc"); code != exitOK {
		t.Fatalf("exit %d: %s", code, w.errb)
	}
	if got := w.systemctls(); got != nil {
		t.Errorf("a connected server: ran %q", got)
	}
	// The network is not asked about while the server is connected.
	if w.dials != nil {
		t.Errorf("dialled %q", w.dials)
	}
	if !strings.Contains(w.out.String(), "is connected (1 connection)") {
		t.Errorf("output: %s", w.out)
	}
}

func TestRemoteWatchdogRestartsAfterStrikes(t *testing.T) {
	w := newRemoteWorld(t, "2.1.346", "2.1.346", "busy")
	w.connected(false)
	if code := w.remote("watchdog", "--unit", remoteUnit, "rc"); code != exitOK {
		t.Fatalf("exit %d: %s", code, w.errb)
	}
	if got := w.systemctls(); got != nil {
		t.Fatalf("first run without a connection: ran %q", got)
	}
	if !strings.Contains(w.out.String(), "(1 of 2 before a restart)") {
		t.Errorf("output: %s", w.out)
	}
	if !slices.Equal(w.dials, []string{remoteProbe}) {
		t.Errorf("dialled %q", w.dials)
	}
	if code := w.remote("watchdog", "--unit", remoteUnit, "rc"); code != exitOK {
		t.Fatalf("exit %d: %s", code, w.errb)
	}
	if got := w.systemctls(); !slices.Equal(got, []string{"restart " + remoteUnit}) {
		t.Fatalf("second run without a connection: ran %q", got)
	}
	// It says what ends with the restart.
	if !strings.Contains(w.out.String(), "1 session not idle ends with it") {
		t.Errorf("output: %s", w.out)
	}
}

func TestRemoteWatchdogStrikesAreInARow(t *testing.T) {
	w := newRemoteWorld(t, "2.1.346", "2.1.346", "idle")
	w.connected(false)
	w.remote("watchdog", "--unit", remoteUnit, "rc")
	w.connected(true)
	w.remote("watchdog", "--unit", remoteUnit, "rc")
	w.connected(false)
	if code := w.remote("watchdog", "--unit", remoteUnit, "rc"); code != exitOK {
		t.Fatalf("exit %d: %s", code, w.errb)
	}
	if got := w.systemctls(); got != nil {
		t.Errorf("one run without a connection after a connected one: ran %q", got)
	}
}

func TestRemoteWatchdogStrikesAreOneProcesss(t *testing.T) {
	w := newRemoteWorld(t, "2.1.346", "2.1.346", "idle")
	w.connected(false)
	w.remote("watchdog", "--unit", remoteUnit, "rc")
	// The same PID, started at another time: another server.
	w.process(900, 1, "9999", "claude remote-control --name host")
	if code := w.remote("watchdog", "--unit", remoteUnit, "rc"); code != exitOK {
		t.Fatalf("exit %d: %s", code, w.errb)
	}
	if got := w.systemctls(); got != nil {
		t.Errorf("a new server's first run without a connection: ran %q", got)
	}
}

func TestRemoteWatchdogOffline(t *testing.T) {
	w := newRemoteWorld(t, "2.1.346", "2.1.346", "idle")
	w.connected(false)
	w.up = false
	for range 3 {
		if code := w.remote("watchdog", "--unit", remoteUnit, "--probe", "probe.example.org:443", "rc"); code != exitOK {
			t.Fatalf("exit %d: %s", code, w.errb)
		}
		if got := w.systemctls(); got != nil {
			t.Fatalf("offline: ran %q", got)
		}
	}
	if w.dials[0] != "probe.example.org:443" {
		t.Errorf("dialled %q", w.dials)
	}
	// Back up: the runs while it was down were no strikes.
	w.up = true
	w.remote("watchdog", "--unit", remoteUnit, "rc")
	if got := w.systemctls(); got != nil {
		t.Errorf("first run after the network came back: ran %q", got)
	}
}

func TestRemoteWatchdogStartsAStoppedUnit(t *testing.T) {
	for _, state := range []string{"inactive", "failed"} {
		w := newRemoteWorld(t, "2.1.346", "2.1.346", "idle")
		w.unit(state, 0, "enabled")
		if code := w.remote("watchdog", "--unit", remoteUnit, "rc"); code != exitOK {
			t.Fatalf("%s: exit %d: %s", state, code, w.errb)
		}
		if got := w.systemctls(); !slices.Equal(got, []string{"start " + remoteUnit}) {
			t.Errorf("%s: ran %q", state, got)
		}
		w.up = false
		w.remote("watchdog", "--unit", remoteUnit, "rc")
		if got := w.systemctls(); got != nil {
			t.Errorf("%s, offline: ran %q", state, got)
		}
	}
}

func TestRemoteWatchdogLeavesAlone(t *testing.T) {
	// Not enabled: switched off by hand, or never asked for here.
	w := newRemoteWorld(t, "2.1.346", "2.1.346", "idle")
	w.connected(false)
	w.unit("inactive", 0, "disabled")
	// In between two states.
	v := newRemoteWorld(t, "2.1.346", "2.1.346", "idle")
	v.connected(false)
	v.unit("activating", 900, "enabled")
	// Not logged in.
	x := newRemoteWorld(t, "2.1.346", "2.1.346", "idle")
	x.connected(false)
	x.profile("rc", "")
	for name, w := range map[string]*remoteWorld{"not enabled": w, "activating": v, "not logged in": x} {
		for range 3 {
			if code := w.remote("watchdog", "--unit", remoteUnit, "rc"); code != exitOK {
				t.Fatalf("%s: exit %d: %s", name, code, w.errb)
			}
			if got := w.systemctls(); got != nil {
				t.Fatalf("%s: ran %q", name, got)
			}
		}
	}
}

func TestRemoteRefreshUpToDate(t *testing.T) {
	w := newRemoteWorld(t, "2.1.346", "2.1.346", "idle")
	if code := w.remote("refresh", "--unit", remoteUnit, "rc"); code != exitOK {
		t.Fatalf("exit %d: %s", code, w.errb)
	}
	if got := w.systemctls(); got != nil {
		t.Errorf("up to date: ran %q", got)
	}
}

func TestRemoteRefreshRestartsWhenIdle(t *testing.T) {
	w := newRemoteWorld(t, "2.1.346", "2.1.339", "idle")
	if code := w.remote("refresh", "--unit", remoteUnit, "rc"); code != exitOK {
		t.Fatalf("exit %d: %s", code, w.errb)
	}
	if got := w.systemctls(); !slices.Equal(got, []string{"restart " + remoteUnit}) {
		t.Errorf("out of date and idle: ran %q", got)
	}
	if !strings.Contains(w.out.String(), "it runs Claude Code 2.1.339 and 2.1.346 is installed, and no session is in use") {
		t.Errorf("output: %s", w.out)
	}
}

func TestRemoteRefreshWaitsThenForces(t *testing.T) {
	w := newRemoteWorld(t, "2.1.346", "2.1.339", "busy")
	start := w.now
	for _, after := range []time.Duration{0, time.Hour, 23*time.Hour + 59*time.Minute} {
		w.now = start.Add(after)
		if code := w.remote("refresh", "--unit", remoteUnit, "rc"); code != exitOK {
			t.Fatalf("after %s: exit %d: %s", after, code, w.errb)
		}
		if got := w.systemctls(); got != nil {
			t.Fatalf("after %s, a session busy: ran %q", after, got)
		}
	}
	if !strings.Contains(w.out.String(), "or in 1m0s whatever runs") {
		t.Errorf("output: %s", w.out)
	}
	w.now = start.Add(24 * time.Hour)
	if code := w.remote("refresh", "--unit", remoteUnit, "rc"); code != exitOK {
		t.Fatalf("exit %d: %s", code, w.errb)
	}
	if got := w.systemctls(); !slices.Equal(got, []string{"restart " + remoteUnit}) {
		t.Errorf("out of date for 24h: ran %q", got)
	}
	if !strings.Contains(w.out.String(), "1 session not idle ends with it") {
		t.Errorf("output: %s", w.out)
	}
}

func TestRemoteRefreshForceAfter(t *testing.T) {
	w := newRemoteWorld(t, "2.1.346", "2.1.339", "busy")
	w.remote("refresh", "--unit", remoteUnit, "--force-after", "2h", "rc")
	w.now = w.now.Add(2 * time.Hour)
	w.remote("refresh", "--unit", remoteUnit, "--force-after", "2h", "rc")
	if got := w.systemctls(); !slices.Equal(got, []string{"restart " + remoteUnit}) {
		t.Errorf("--force-after 2h, 2h on: ran %q", got)
	}
}

// The wait is the server process's: one started since has waited for
// nothing, whatever the one before it did.
func TestRemoteRefreshWaitIsOneProcesss(t *testing.T) {
	w := newRemoteWorld(t, "2.1.346", "2.1.339", "busy")
	w.remote("refresh", "--unit", remoteUnit, "rc")
	w.now = w.now.Add(48 * time.Hour)
	w.process(900, 1, "9999", "claude remote-control --name host")
	if code := w.remote("refresh", "--unit", remoteUnit, "rc"); code != exitOK {
		t.Fatalf("exit %d: %s", code, w.errb)
	}
	if got := w.systemctls(); got != nil {
		t.Errorf("a new server, a session busy: ran %q", got)
	}
}

func TestRemoteRefreshDeletedBinary(t *testing.T) {
	w := newRemoteWorld(t, "2.1.346", "2.1.346", "idle")
	exe := filepath.Join(w.d.ProcRoot, "900", "exe")
	target, _ := os.Readlink(exe)
	os.Remove(exe)
	if err := os.Symlink(target+" (deleted)", exe); err != nil {
		t.Fatal(err)
	}
	w.remote("refresh", "--unit", remoteUnit, "rc")
	if got := w.systemctls(); !slices.Equal(got, []string{"restart " + remoteUnit}) {
		t.Errorf("a deleted binary: ran %q", got)
	}
}

func TestRemoteRefreshNotRunning(t *testing.T) {
	w := newRemoteWorld(t, "2.1.346", "2.1.339", "idle")
	w.unit("inactive", 0, "enabled")
	if code := w.remote("refresh", "--unit", remoteUnit, "rc"); code != exitOK {
		t.Fatalf("exit %d: %s", code, w.errb)
	}
	// refresh starts nothing: that is the watchdog's.
	if got := w.systemctls(); got != nil {
		t.Errorf("not running: ran %q", got)
	}
}

func TestRemoteRefreshNotLoggedIn(t *testing.T) {
	w := newRemoteWorld(t, "2.1.346", "2.1.339", "idle")
	w.profile("rc", "")
	if code := w.remote("refresh", "--unit", remoteUnit, "rc"); code != exitOK {
		t.Fatalf("exit %d: %s", code, w.errb)
	}
	if len(w.runs) != 0 {
		t.Errorf("not logged in: ran %q", w.runs)
	}
}

// refresh brings the profile to its config before it looks at the server.
func TestRemoteRefreshAppliesTheConfig(t *testing.T) {
	w := newRemoteWorld(t, "2.1.346", "2.1.346", "idle")
	w.config(`{"configs": {"minimal": {"from": "clean", "settings": {"model": "opus"}}}, "profiles": {"rc": {"config": "minimal"}}}`)
	if code := w.remote("refresh", "--unit", remoteUnit, "rc"); code != exitOK {
		t.Fatalf("exit %d: %s", code, w.errb)
	}
	data, err := os.ReadFile(filepath.Join(w.dir, "settings.json"))
	if err != nil || !strings.Contains(string(data), `"opus"`) {
		t.Errorf("settings.json after refresh: %q, %v", data, err)
	}
}

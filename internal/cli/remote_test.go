package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/mithro/go-claude-profile/internal/sessions"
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
	w.runOut = map[string]string{"systemctl --user show": "LoadState=loaded\nActiveState=" + state + "\nMainPID=" +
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
		"outdated", "binary_deleted", "connections", "connected", "connections_error", "sessions", "active_sessions", "session", "session_lost"} {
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
	w.config(`{"configs": {"minimal": {}}, "profiles": {"rc": {"config": "minimal"}}}`)
	w.layer("configs/minimal/settings.base.json", `{"model": "opus"}`)
	if code := w.remote("refresh", "--unit", remoteUnit, "rc"); code != exitOK {
		t.Fatalf("exit %d: %s", code, w.errb)
	}
	data, err := os.ReadFile(filepath.Join(w.dir, "settings.json"))
	if err != nil || !strings.Contains(string(data), `"opus"`) {
		t.Errorf("settings.json after refresh: %q, %v", data, err)
	}
}

// A profile with no config recorded is brought to the files it lists, as
// doctor checks it; one with nothing managed is left as it is, and a file
// that cannot be used fails the run.
func TestRemoteRefreshWithNoConfigRecorded(t *testing.T) {
	w := newRemoteWorld(t, "2.1.346", "2.1.346", "idle")
	path := filepath.Join(w.dir, "settings.json")
	if code := w.remote("refresh", "--unit", remoteUnit, "rc"); code != exitOK || strings.Contains(w.errb.String(), "config") {
		t.Errorf("nothing managed: exit %d: %s", code, w.errb)
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Errorf("nothing managed: settings.json: %v", err)
	}
	w.layer("configs/rc/settings.base.json", `{"model": "opus"}`)
	if code := w.remote("refresh", "--unit", remoteUnit, "rc"); code != exitOK {
		t.Fatalf("exit %d: %s", code, w.errb)
	}
	if got := readJSON(t, path)["model"]; got != "opus" {
		t.Errorf("model = %v", got)
	}
	w.layer("configs/rc/settings.base.json", `{"model": `)
	if code := w.remote("refresh", "--unit", remoteUnit, "rc"); code != exitFail || !strings.Contains(w.errb.String(), "configs/rc/settings.base.json") {
		t.Errorf("a broken file: exit %d: %s", code, w.errb)
	}
}

// The files of configs/base are not the Remote Control profile's: with only
// those there, doctor has nothing to check it against and refresh nothing to
// apply, whatever the other profiles get.
func TestRemoteRefreshAppliesNothingOfBase(t *testing.T) {
	w := newRemoteWorld(t, "2.1.346", "2.1.346", "idle")
	w.profile("work", "w@example.com")
	w.layer("configs/base/settings.base.json", `{"model": "opus"}`)
	w.layer("configs/base/claude.base.json", `{"theme": "dark"}`)
	w.layer("configs/base/CLAUDE.md", "Be brief.\n")
	w.run("claude-profile", "doctor")
	if want := "note  profile rc: none of its settings files exists, so nothing is checked\n"; !strings.Contains(w.out.String(), want) {
		t.Errorf("doctor does not say %q:\n%s", want, w.out)
	}
	if want := "FAIL  profile work settings files"; !strings.Contains(w.out.String(), want) {
		t.Errorf("doctor does not say %q:\n%s", want, w.out)
	}
	before := w.tree(w.dir)
	if code := w.remote("refresh", "--unit", remoteUnit, "rc"); code != exitOK || strings.Contains(w.errb.String(), "settings files") {
		t.Errorf("refresh: exit %d: %s", code, w.errb)
	}
	if after := w.tree(w.dir); !maps.Equal(before, after) {
		t.Errorf("refresh changed the profile:\nbefore %q\n after %q", before, after)
	}
}

// A restart that did not get the server connected is not made again at
// once: the next ones are 20 minutes, 40 minutes, … apart, and the runs
// in between fail, so that they are seen.
func TestRemoteWatchdogBacksOff(t *testing.T) {
	w := newRemoteWorld(t, "2.1.346", "2.1.346", "idle")
	w.connected(false)
	start := w.now
	generation := 0
	// restarted makes the server another process, as a restart does.
	restarted := func() {
		generation++
		w.process(900, 1, fmt.Sprint(10000+generation), "claude remote-control --name host")
	}
	at := func(minutes int) (code int, ran []string) {
		w.now = start.Add(time.Duration(minutes) * time.Minute)
		code = w.remote("watchdog", "--unit", remoteUnit, "rc")
		return code, w.systemctls()
	}
	restart := []string{"restart " + remoteUnit}
	if code, ran := at(0); code != exitOK || ran != nil {
		t.Fatalf("first strike: exit %d, ran %q", code, ran)
	}
	if code, ran := at(5); code != exitOK || !slices.Equal(ran, restart) {
		t.Fatalf("second strike: exit %d, ran %q (%s)", code, ran, w.errb)
	}
	restarted()
	if code, ran := at(10); code != exitOK || ran != nil {
		t.Fatalf("the new server's first strike: exit %d, ran %q", code, ran)
	}
	// Its second strike, 10 minutes after the restart: too soon.
	code, ran := at(15)
	if code != exitFail || ran != nil {
		t.Fatalf("10 minutes after a restart that did not help: exit %d, ran %q", code, ran)
	}
	if !strings.Contains(w.errb.String(), "still not connected after 1 restart by the watchdog") ||
		!strings.Contains(w.errb.String(), "not restarted again for 10m0s") {
		t.Errorf("stderr: %s", w.errb)
	}
	if code, ran := at(20); code != exitFail || ran != nil {
		t.Fatalf("15 minutes after: exit %d, ran %q", code, ran)
	}
	// 20 minutes after the first restart: the second.
	if code, ran := at(25); code != exitOK || !slices.Equal(ran, restart) {
		t.Fatalf("20 minutes after: exit %d, ran %q (%s)", code, ran, w.errb)
	}
	restarted()
	// The third is 40 minutes after the second: the new server's first
	// strike is no failure, the runs held back after it are.
	for _, c := range []struct{ minute, want int }{{30, exitOK}, {35, exitFail}, {45, exitFail}, {60, exitFail}} {
		if code, ran := at(c.minute); ran != nil || code != c.want {
			t.Fatalf("minute %d: exit %d, ran %q", c.minute, code, ran)
		}
	}
	if code, ran := at(65); code != exitOK || !slices.Equal(ran, restart) {
		t.Fatalf("40 minutes after the second: exit %d, ran %q (%s)", code, ran, w.errb)
	}
	restarted()
	// Connected at last: the count starts again, and the next loss of
	// the connection is restarted for after two strikes.
	w.connected(true)
	if code, ran := at(70); code != exitOK || ran != nil {
		t.Fatalf("connected: exit %d, ran %q", code, ran)
	}
	w.connected(false)
	at(75)
	if code, ran := at(80); code != exitOK || !slices.Equal(ran, restart) {
		t.Fatalf("lost again after a connected run: exit %d, ran %q (%s)", code, ran, w.errb)
	}
}

func TestRemoteBackoff(t *testing.T) {
	for restarts, want := range map[int]time.Duration{0: 10 * time.Minute, 1: 20 * time.Minute, 2: 40 * time.Minute,
		5: 320 * time.Minute, 6: 6 * time.Hour, 60: 6 * time.Hour, 1000: 6 * time.Hour} {
		if got := remoteBackoff(restarts); got != want {
			t.Errorf("remoteBackoff(%d) = %s, want %s", restarts, got, want)
		}
	}
}

// A strike before the network went down does not count with one after it
// came back.
func TestRemoteWatchdogOfflineClearsStrikes(t *testing.T) {
	w := newRemoteWorld(t, "2.1.346", "2.1.346", "idle")
	w.connected(false)
	w.remote("watchdog", "--unit", remoteUnit, "rc")
	w.up = false
	w.remote("watchdog", "--unit", remoteUnit, "rc")
	w.up = true
	if code := w.remote("watchdog", "--unit", remoteUnit, "rc"); code != exitOK {
		t.Fatalf("exit %d: %s", code, w.errb)
	}
	if got := w.systemctls(); got != nil {
		t.Errorf("one strike each side of an offline run: ran %q", got)
	}
}

// The watchdog does not wait for another run of the same profile.
func TestRemoteWatchdogDoesNotWaitForTheLock(t *testing.T) {
	w := newRemoteWorld(t, "2.1.346", "2.1.346", "idle")
	w.connected(false)
	dir := filepath.Join(w.home, ".local", "state", "claude-profile")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	held, err := os.OpenFile(filepath.Join(dir, "remote-rc.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	if err := syscall.Flock(int(held.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	if code := w.remote("watchdog", "--unit", remoteUnit, "rc"); code != exitOK {
		t.Fatalf("exit %d: %s", code, w.errb)
	}
	if len(w.runs) != 0 || !strings.Contains(w.out.String(), "nothing is checked this time") {
		t.Errorf("ran %q, said %q", w.runs, w.out)
	}
}

// A Claude Code the server started that has no record yet is a session
// starting: the server is not idle.
func TestRemoteRefreshCountsASessionStarting(t *testing.T) {
	w := newRemoteWorld(t, "2.1.346", "2.1.339", "idle")
	versions := filepath.Join(w.home, ".local", "share", "claude", "versions")
	w.process(902, 900, "9020", "2.1.339 --print --sdk-url https://example.org/other")
	if err := os.Symlink(filepath.Join(versions, "2.1.339"), filepath.Join(w.d.ProcRoot, "902", "exe")); err != nil {
		t.Fatal(err)
	}
	// And a child that is no Claude Code: it counts for nothing.
	w.process(903, 900, "9030", "git status")
	if err := os.Symlink("/usr/bin/git", filepath.Join(w.d.ProcRoot, "903", "exe")); err != nil {
		t.Fatal(err)
	}
	if code := w.remote("refresh", "--unit", remoteUnit, "rc"); code != exitOK {
		t.Fatalf("exit %d: %s", code, w.errb)
	}
	if got := w.systemctls(); got != nil {
		t.Errorf("a session starting: ran %q", got)
	}
	if !strings.Contains(w.out.String(), "1 session not idle") {
		t.Errorf("output: %s", w.out)
	}
	w.remote("status", "--json", "--unit", remoteUnit, "rc")
	var got remoteReading
	json.Unmarshal(w.out.Bytes(), &got)
	if got.Sessions != 2 || got.Active != 1 {
		t.Errorf("status: %d sessions, %d not idle; want 2 and 1", got.Sessions, got.Active)
	}
}

// A restart for a version that left the server on another one is not
// made again for that version.
func TestRemoteRefreshDoesNotRestartTwiceForOneVersion(t *testing.T) {
	w := newRemoteWorld(t, "2.1.346", "2.1.339", "idle")
	w.remote("refresh", "--unit", remoteUnit, "rc")
	if got := w.systemctls(); !slices.Equal(got, []string{"restart " + remoteUnit}) {
		t.Fatalf("first refresh: ran %q", got)
	}
	// The unit starts 2.1.339 again: a new process on the old version.
	w.process(900, 1, "9999", "claude remote-control --name host")
	w.now = w.now.Add(time.Hour)
	if code := w.remote("refresh", "--unit", remoteUnit, "rc"); code != exitFail {
		t.Fatalf("exit %d: %s", code, w.errb)
	}
	if got := w.systemctls(); got != nil {
		t.Errorf("second refresh for the same version: ran %q", got)
	}
	if !strings.Contains(w.errb.String(), "was restarted to get onto Claude Code 2.1.346 and still runs 2.1.339") {
		t.Errorf("stderr: %s", w.errb)
	}
	// A newer version installed: that is another reason.
	w.nativeClaudeVersion("2.1.350")
	if code := w.remote("refresh", "--unit", remoteUnit, "rc"); code != exitOK {
		t.Fatalf("exit %d: %s", code, w.errb)
	}
	if got := w.systemctls(); !slices.Equal(got, []string{"restart " + remoteUnit}) {
		t.Errorf("refresh for a newer version: ran %q", got)
	}
}

// nativeClaudeVersion repoints PATH's claude at versions/<installed>, as
// an update does.
func (w *remoteWorld) nativeClaudeVersion(installed string) {
	w.t.Helper()
	versions := filepath.Join(w.home, ".local", "share", "claude", "versions")
	w.write(filepath.Join(versions, installed), "#!/bin/sh\nexit 0\n", 0o755)
	link := filepath.Join(w.bin, "claude")
	if err := os.Remove(link); err != nil {
		w.t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(versions, installed), link); err != nil {
		w.t.Fatal(err)
	}
}

func TestRemoteRefreshFailsWhenSystemdIsSilent(t *testing.T) {
	w := newRemoteWorld(t, "2.1.346", "2.1.339", "idle")
	w.runOut = nil
	if code := w.remote("refresh", "--unit", remoteUnit, "rc"); code != exitFail {
		t.Fatalf("exit %d: %s", code, w.errb)
	}
	if got := w.systemctls(); got != nil {
		t.Errorf("ran %q", got)
	}
}

// failing makes every systemctl verb but show fail.
func (w *remoteWorld) failing() {
	run := w.d.Run
	w.d.Run = func(argv, env []string, stdin io.Reader, stdout, stderr io.Writer) error {
		err := run(argv, env, stdin, stdout, stderr)
		if len(argv) == 4 && argv[0] == "systemctl" && argv[2] != "show" {
			return errors.New("exit status 1")
		}
		return err
	}
}

// A restart that failed was not made: it is not counted, and is tried
// again on the next run.
func TestRemoteWatchdogRestartFails(t *testing.T) {
	w := newRemoteWorld(t, "2.1.346", "2.1.346", "idle")
	w.connected(false)
	working := w.d.Run
	w.remote("watchdog", "--unit", remoteUnit, "rc")
	w.failing()
	if code := w.remote("watchdog", "--unit", remoteUnit, "rc"); code != exitFail {
		t.Fatalf("exit %d: %s", code, w.errb)
	}
	w.d.Run = working
	w.now = w.now.Add(5 * time.Minute)
	if code := w.remote("watchdog", "--unit", remoteUnit, "rc"); code != exitOK {
		t.Fatalf("the run after a failed restart: exit %d: %s", code, w.errb)
	}
	if got := w.systemctls(); !slices.Equal(got, []string{"restart " + remoteUnit}) {
		t.Errorf("the run after a failed restart: ran %q", got)
	}
}

func TestRemoteRefreshRestartFails(t *testing.T) {
	w := newRemoteWorld(t, "2.1.346", "2.1.339", "idle")
	working := w.d.Run
	w.failing()
	if code := w.remote("refresh", "--unit", remoteUnit, "rc"); code != exitFail {
		t.Fatalf("exit %d: %s", code, w.errb)
	}
	w.d.Run = working
	if code := w.remote("refresh", "--unit", remoteUnit, "rc"); code != exitOK {
		t.Fatalf("the run after a failed restart: exit %d: %s", code, w.errb)
	}
	if got := w.systemctls(); !slices.Equal(got, []string{"restart " + remoteUnit}) {
		t.Errorf("the run after a failed restart: ran %q", got)
	}
}

func TestRemoteWatchdogFailsWhenSystemdIsSilent(t *testing.T) {
	w := newRemoteWorld(t, "2.1.346", "2.1.346", "idle")
	w.connected(false)
	w.runOut = nil
	for range 3 {
		if code := w.remote("watchdog", "--unit", remoteUnit, "rc"); code != exitFail {
			t.Fatalf("exit %d: %s", code, w.errb)
		}
		if got := w.systemctls(); got != nil {
			t.Fatalf("ran %q", got)
		}
	}
}

// Connections that cannot be read are not "no connection": no strike.
func TestRemoteWatchdogCannotReadConnections(t *testing.T) {
	w := newRemoteWorld(t, "2.1.346", "2.1.346", "idle")
	if err := os.RemoveAll(filepath.Join(w.d.ProcRoot, "900", "net")); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		if code := w.remote("watchdog", "--unit", remoteUnit, "rc"); code != exitFail {
			t.Fatalf("exit %d: %s", code, w.errb)
		}
		if got := w.systemctls(); got != nil {
			t.Fatalf("ran %q", got)
		}
	}
	if !strings.Contains(w.errb.String(), "cannot be read") {
		t.Errorf("stderr: %s", w.errb)
	}
	// status says it does not know, and does not say "not connected".
	if code := w.remote("status", "--unit", remoteUnit, "rc"); code != exitOK {
		t.Fatalf("status: exit %d: %s", code, w.errb)
	}
	if out := w.out.String(); !strings.Contains(out, "connection   unknown (cannot be read: ") || strings.Contains(out, "not connected") {
		t.Errorf("status:\n%s", out)
	}
}

// An offline run during a back-off does not end it.
func TestRemoteWatchdogOfflineKeepsTheBackoff(t *testing.T) {
	w := newRemoteWorld(t, "2.1.346", "2.1.346", "idle")
	w.connected(false)
	w.remote("watchdog", "--unit", remoteUnit, "rc")
	w.remote("watchdog", "--unit", remoteUnit, "rc") // the restart
	w.process(900, 1, "9999", "claude remote-control --name host")
	w.up = false
	w.remote("watchdog", "--unit", remoteUnit, "rc")
	w.up = true
	w.now = w.now.Add(5 * time.Minute)
	w.remote("watchdog", "--unit", remoteUnit, "rc")
	w.now = w.now.Add(5 * time.Minute)
	if code := w.remote("watchdog", "--unit", remoteUnit, "rc"); code != exitFail {
		t.Fatalf("10 minutes after a restart, an offline run in between: exit %d: %s", code, w.errb)
	}
	if got := w.systemctls(); got != nil {
		t.Errorf("ran %q", got)
	}
}

// A clock set back does not make the back-off longer than it is.
func TestRemoteWatchdogClockSetBack(t *testing.T) {
	w := newRemoteWorld(t, "2.1.346", "2.1.346", "idle")
	w.connected(false)
	w.remote("watchdog", "--unit", remoteUnit, "rc")
	w.remote("watchdog", "--unit", remoteUnit, "rc") // the restart
	w.process(900, 1, "9999", "claude remote-control --name host")
	w.now = w.now.Add(-30 * 24 * time.Hour)
	w.remote("watchdog", "--unit", remoteUnit, "rc")
	w.remote("watchdog", "--unit", remoteUnit, "rc")
	if !strings.Contains(w.errb.String(), "not restarted again for 20m0s") {
		t.Errorf("stderr: %s", w.errb)
	}
	// And it is restarted 20 minutes on, not 30 days and 20 minutes on.
	w.now = w.now.Add(20 * time.Minute)
	if code := w.remote("watchdog", "--unit", remoteUnit, "rc"); code != exitOK {
		t.Fatalf("20 minutes after the clock was set back: exit %d: %s", code, w.errb)
	}
	if got := w.systemctls(); !slices.Equal(got, []string{"restart " + remoteUnit}) {
		t.Errorf("20 minutes after the clock was set back: ran %q", got)
	}
}

// Once the server is on the installed version, the version it was
// restarted for is forgotten: the same version can be restarted for again.
func TestRemoteRefreshForgetsTheVersionOnceUpToDate(t *testing.T) {
	w := newRemoteWorld(t, "2.1.346", "2.1.339", "idle")
	w.remote("refresh", "--unit", remoteUnit, "rc")
	versions := filepath.Join(w.home, ".local", "share", "claude", "versions")
	exe := filepath.Join(w.d.ProcRoot, "900", "exe")
	point := func(version, start string) {
		w.process(900, 1, start, "claude remote-control --name host")
		os.Remove(exe)
		if err := os.Symlink(filepath.Join(versions, version), exe); err != nil {
			t.Fatal(err)
		}
	}
	point("2.1.346", "9100")
	if code := w.remote("refresh", "--unit", remoteUnit, "rc"); code != exitOK || w.systemctls() != nil {
		t.Fatalf("up to date: exit %d, ran %q", code, w.systemctls())
	}
	point("2.1.339", "9200")
	if code := w.remote("refresh", "--unit", remoteUnit, "rc"); code != exitOK {
		t.Fatalf("exit %d: %s", code, w.errb)
	}
	if got := w.systemctls(); !slices.Equal(got, []string{"restart " + remoteUnit}) {
		t.Errorf("out of date again: ran %q", got)
	}
}

// A step that failed fails the run, and the steps after it are still done.
func TestRemoteRefreshGoesOnAfterAFailedStep(t *testing.T) {
	w := newRemoteWorld(t, "2.1.346", "2.1.339", "idle")
	// settings.json cannot be written (it is a directory): apply fails.
	w.config(`{"configs": {"minimal": {}}, "profiles": {"rc": {"config": "minimal"}}}`)
	w.layer("configs/minimal/settings.base.json", `{"model": "opus"}`)
	if err := os.MkdirAll(filepath.Join(w.dir, "settings.json", "in-the-way"), 0o755); err != nil {
		t.Fatal(err)
	}
	if code := w.remote("refresh", "--unit", remoteUnit, "rc"); code != exitFail {
		t.Fatalf("exit %d: %s", code, w.errb)
	}
	if got := w.systemctls(); !slices.Equal(got, []string{"restart " + remoteUnit}) {
		t.Errorf("after a failed apply: ran %q", got)
	}
}

// A unit systemd does not have is not a unit that is stopped: a mistyped
// --unit fails, and starts nothing.
func TestRemoteNoSuchUnit(t *testing.T) {
	for _, cmd := range []string{"watchdog", "refresh"} {
		w := newRemoteWorld(t, "2.1.346", "2.1.339", "idle")
		w.runOut = map[string]string{"systemctl --user show": "LoadState=not-found\nActiveState=inactive\nMainPID=0\nUnitFileState=\n"}
		if code := w.remote(cmd, "--unit", "nosuch.service", "rc"); code != exitFail {
			t.Errorf("%s: exit %d: %s", cmd, code, w.errb)
		}
		if got := w.systemctls(); got != nil {
			t.Errorf("%s: ran %q", cmd, got)
		}
	}
}

// A session the server started whose record is in another profile's
// directory is the server's all the same, with the status its record says.
func TestRemoteSessionRecordedInAnotherProfile(t *testing.T) {
	w := newRemoteWorld(t, "2.1.346", "2.1.339", "idle")
	other := w.profile("work", "me@example.org")
	versions := filepath.Join(w.home, ".local", "share", "claude", "versions")
	w.process(902, 900, "9020", "2.1.339 --print --sdk-url https://example.org/other")
	if err := os.Symlink(filepath.Join(versions, "2.1.339"), filepath.Join(w.d.ProcRoot, "902", "exe")); err != nil {
		t.Fatal(err)
	}
	w.write(filepath.Join(other, "sessions", "902.json"),
		`{"pid":902,"sessionId":"22222222-d08c-51f0-bfe3-047380097b14","procStart":"9020","status":"idle"}`, 0o644)
	w.remote("status", "--json", "--unit", remoteUnit, "rc")
	var got remoteReading
	json.Unmarshal(w.out.Bytes(), &got)
	if got.Sessions != 2 || got.Active != 0 {
		t.Errorf("status: %d sessions, %d not idle; want 2 and 0", got.Sessions, got.Active)
	}
}

// holdsSession writes the server's own record of the session it holds
// (bridge-pointer.json, in the profile's project directory for the
// directory the server runs in), as the server process pid started at start
// writes it.
func (w *remoteWorld) holdsSession(pid int, start string) {
	w.t.Helper()
	cwd := filepath.Join(w.home, "claude-rc")
	link := filepath.Join(w.d.ProcRoot, "900", "cwd")
	os.Remove(link)
	if err := os.Symlink(cwd, link); err != nil {
		w.t.Fatal(err)
	}
	w.write(filepath.Join(w.dir, "projects", sessions.Munge(cwd), "bridge-pointer.json"),
		`{"sessionId":"session_01abc","environmentId":"env_01def","source":"standalone","pid":`+itoa(pid)+
			`,"procStart":"`+start+`","dir":"`+cwd+`"}`, 0o644)
}

// sessionRuns starts or ends the one session the server started (PID 901).
func (w *remoteWorld) sessionRuns(yes bool) {
	w.t.Helper()
	record := filepath.Join(w.dir, "sessions", "901.json")
	if !yes {
		w.processGone(901)
		if err := os.Remove(record); err != nil {
			w.t.Fatal(err)
		}
		return
	}
	w.process(901, 900, "9010", "2.1.346 --print --sdk-url https://example.org/session")
	w.write(record, `{"pid":901,"sessionId":"8704bb56-d08c-51f0-bfe3-047380097b14","procStart":"9010","status":"idle"}`, 0o644)
}

// A server that is connected and runs no session, while its own record
// names one, has lost it (the session's process ended, and the server
// starts no other): it is restarted after the strikes, as one without a
// connection is.
func TestRemoteWatchdogRestartsForALostSession(t *testing.T) {
	w := newRemoteWorld(t, "2.1.346", "2.1.346", "idle")
	w.holdsSession(900, "9000")
	w.sessionRuns(false)
	if code := w.remote("watchdog", "--unit", remoteUnit, "rc"); code != exitOK {
		t.Fatalf("exit %d: %s", code, w.errb)
	}
	if got := w.systemctls(); got != nil {
		t.Fatalf("first run without a session: ran %q", got)
	}
	if out := w.out.String(); !strings.Contains(out, "is connected but runs no session, though its server's record names session_01abc (1 of 2 before a restart)") {
		t.Errorf("output: %s", out)
	}
	if code := w.remote("watchdog", "--unit", remoteUnit, "rc"); code != exitOK {
		t.Fatalf("exit %d: %s", code, w.errb)
	}
	if got := w.systemctls(); !slices.Equal(got, []string{"restart " + remoteUnit}) {
		t.Fatalf("second run without a session: ran %q", got)
	}
	if out := w.out.String(); !strings.Contains(out, "its server ran no session in 2 checks, though its record names session_01abc") {
		t.Errorf("output: %s", out)
	}
	// The network is asked about, connected as the server reads.
	if !slices.Equal(w.dials, []string{remoteProbe, remoteProbe}) {
		t.Errorf("dialled %q", w.dials)
	}
}

// A connection whose other end went away without a word still counts for
// a while: a server that reads as connected, without its session, is not
// restarted while the network is down, and those runs are no strikes.
func TestRemoteWatchdogLostSessionOffline(t *testing.T) {
	w := newRemoteWorld(t, "2.1.346", "2.1.346", "idle")
	w.holdsSession(900, "9000")
	w.sessionRuns(false)
	w.remote("watchdog", "--unit", remoteUnit, "rc") // a strike
	w.up = false
	for range 3 {
		if code := w.remote("watchdog", "--unit", remoteUnit, "rc"); code != exitOK {
			t.Fatalf("exit %d: %s", code, w.errb)
		}
		if got := w.systemctls(); got != nil {
			t.Fatalf("offline: ran %q", got)
		}
	}
	if !strings.Contains(w.out.String(), "runs no session, though its server's record names session_01abc, and "+remoteProbe+" cannot be reached: the network is down, nothing is restarted") {
		t.Errorf("output: %s", w.out)
	}
	w.up = true
	w.remote("watchdog", "--unit", remoteUnit, "rc")
	if got := w.systemctls(); got != nil {
		t.Errorf("first run after the network came back: ran %q", got)
	}
	if !strings.Contains(w.out.String(), "(1 of 2 before a restart)") {
		t.Errorf("output: %s", w.out)
	}
}

// A strike for a lost session clears those for no connection, as one for
// no connection clears those for a lost session.
func TestRemoteWatchdogLostSessionClearsConnectionStrikes(t *testing.T) {
	w := newRemoteWorld(t, "2.1.346", "2.1.346", "idle")
	w.holdsSession(900, "9000")
	w.connected(false)
	w.remote("watchdog", "--unit", remoteUnit, "rc")
	w.connected(true)
	w.sessionRuns(false)
	w.remote("watchdog", "--unit", remoteUnit, "rc")
	w.sessionRuns(true)
	w.connected(false)
	if code := w.remote("watchdog", "--unit", remoteUnit, "rc"); code != exitOK {
		t.Fatalf("exit %d: %s", code, w.errb)
	}
	if got := w.systemctls(); got != nil {
		t.Errorf("no connection, a lost session, no connection: ran %q", got)
	}
	if !strings.Contains(w.out.String(), "is not connected while "+remoteProbe+" can be reached (1 of 2 before a restart)") {
		t.Errorf("output: %s", w.out)
	}
}

// The start time in the record is read as a number too.
func TestRemoteStatusSessionRecordWithANumber(t *testing.T) {
	w := newRemoteWorld(t, "2.1.346", "2.1.346", "idle")
	w.holdsSession(900, "9000")
	path := filepath.Join(w.dir, "projects", sessions.Munge(filepath.Join(w.home, "claude-rc")), "bridge-pointer.json")
	w.write(path, `{"sessionId":"session_01abc","pid":900,"procStart":9000}`, 0o644)
	w.sessionRuns(false)
	w.remote("status", "--json", "--unit", remoteUnit, "rc")
	var got remoteReading
	if err := json.Unmarshal(w.out.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Session != "session_01abc" || !got.SessionLost {
		t.Errorf("session %q, lost %v", got.Session, got.SessionLost)
	}
}

// Only a record that this very server process wrote says it holds a
// session: with a session running, with no record, with one that another
// process wrote, or with one that cannot be read, nothing is lost.
func TestRemoteWatchdogSessionNotLost(t *testing.T) {
	running := newRemoteWorld(t, "2.1.346", "2.1.346", "idle")
	running.holdsSession(900, "9000")
	noRecord := newRemoteWorld(t, "2.1.346", "2.1.346", "idle")
	noRecord.sessionRuns(false)
	olderServer := newRemoteWorld(t, "2.1.346", "2.1.346", "idle")
	olderServer.holdsSession(900, "8000")
	olderServer.sessionRuns(false)
	otherPID := newRemoteWorld(t, "2.1.346", "2.1.346", "idle")
	otherPID.holdsSession(800, "9000")
	otherPID.sessionRuns(false)
	broken := newRemoteWorld(t, "2.1.346", "2.1.346", "idle")
	broken.holdsSession(900, "9000")
	broken.sessionRuns(false)
	broken.write(filepath.Join(broken.dir, "projects", sessions.Munge(filepath.Join(broken.home, "claude-rc")), "bridge-pointer.json"), `{"sessionId":`, 0o644)
	for name, w := range map[string]*remoteWorld{"a session running": running, "no record": noRecord,
		"an older server's record": olderServer, "another process's record": otherPID, "a broken record": broken} {
		for range 3 {
			if code := w.remote("watchdog", "--unit", remoteUnit, "rc"); code != exitOK {
				t.Fatalf("%s: exit %d: %s", name, code, w.errb)
			}
			if got := w.systemctls(); got != nil {
				t.Fatalf("%s: ran %q", name, got)
			}
			if !strings.Contains(w.out.String(), "is connected (1 connection)") {
				t.Errorf("%s: output: %s", name, w.out)
			}
		}
	}
}

// A Claude Code the server started that has written no record yet is a
// session starting: nothing is lost.
func TestRemoteWatchdogSessionStartingIsNotLost(t *testing.T) {
	w := newRemoteWorld(t, "2.1.346", "2.1.346", "idle")
	w.holdsSession(900, "9000")
	w.sessionRuns(false)
	versions := filepath.Join(w.home, ".local", "share", "claude", "versions")
	w.process(902, 900, "9020", "2.1.346 --print --sdk-url https://example.org/session")
	if err := os.Symlink(filepath.Join(versions, "2.1.346"), filepath.Join(w.d.ProcRoot, "902", "exe")); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		if code := w.remote("watchdog", "--unit", remoteUnit, "rc"); code != exitOK {
			t.Fatalf("exit %d: %s", code, w.errb)
		}
		if got := w.systemctls(); got != nil {
			t.Fatalf("a session starting: ran %q", got)
		}
		if !strings.Contains(w.out.String(), "is connected (1 connection)") {
			t.Errorf("output: %s", w.out)
		}
	}
}

// The strikes for a lost session are runs in a row, and are not added to
// the strikes for no connection.
func TestRemoteWatchdogSessionStrikesAreInARow(t *testing.T) {
	w := newRemoteWorld(t, "2.1.346", "2.1.346", "idle")
	w.holdsSession(900, "9000")
	w.sessionRuns(false)
	w.remote("watchdog", "--unit", remoteUnit, "rc")
	w.sessionRuns(true)
	w.remote("watchdog", "--unit", remoteUnit, "rc")
	w.sessionRuns(false)
	w.remote("watchdog", "--unit", remoteUnit, "rc")
	if got := w.systemctls(); got != nil {
		t.Errorf("one run without a session after one with: ran %q", got)
	}
	// Then one run without a connection: one strike of each kind.
	w.connected(false)
	if code := w.remote("watchdog", "--unit", remoteUnit, "rc"); code != exitOK {
		t.Fatalf("exit %d: %s", code, w.errb)
	}
	if got := w.systemctls(); got != nil {
		t.Errorf("one strike of each kind: ran %q", got)
	}
	// And back: the strike for no connection cleared the other.
	w.connected(true)
	w.remote("watchdog", "--unit", remoteUnit, "rc")
	if got := w.systemctls(); got != nil {
		t.Errorf("one strike of each kind, and one more of the first: ran %q", got)
	}
	if !strings.Contains(w.out.String(), "(1 of 2 before a restart)") {
		t.Errorf("output: %s", w.out)
	}
}

// A restart that did not bring the session back is not made again at once,
// and the count ends with a run that finds the server with its session.
func TestRemoteWatchdogLostSessionBacksOff(t *testing.T) {
	w := newRemoteWorld(t, "2.1.346", "2.1.346", "idle")
	w.holdsSession(900, "9000")
	w.sessionRuns(false)
	start := w.now
	at := func(minutes int) (code int, ran []string) {
		w.now = start.Add(time.Duration(minutes) * time.Minute)
		code = w.remote("watchdog", "--unit", remoteUnit, "rc")
		return code, w.systemctls()
	}
	restart := []string{"restart " + remoteUnit}
	at(0)
	if code, ran := at(5); code != exitOK || !slices.Equal(ran, restart) {
		t.Fatalf("second strike: exit %d, ran %q (%s)", code, ran, w.errb)
	}
	// The new server takes the session up and loses it again.
	w.process(900, 1, "10001", "claude remote-control --name host")
	w.holdsSession(900, "10001")
	if code, ran := at(10); code != exitOK || ran != nil {
		t.Fatalf("the new server's first strike: exit %d, ran %q", code, ran)
	}
	code, ran := at(15)
	if code != exitFail || ran != nil {
		t.Fatalf("10 minutes after a restart that did not help: exit %d, ran %q", code, ran)
	}
	if !strings.Contains(w.errb.String(), "still runs no session after 1 restart by the watchdog") ||
		!strings.Contains(w.errb.String(), "not restarted again for 10m0s") {
		t.Errorf("stderr: %s", w.errb)
	}
	if code, ran := at(25); code != exitOK || !slices.Equal(ran, restart) {
		t.Fatalf("20 minutes after: exit %d, ran %q (%s)", code, ran, w.errb)
	}
	w.process(900, 1, "10002", "claude remote-control --name host")
	w.holdsSession(900, "10002")
	w.sessionRuns(true)
	if code, ran := at(30); code != exitOK || ran != nil {
		t.Fatalf("with its session: exit %d, ran %q", code, ran)
	}
	// Lost again after a run that found it: two strikes, no wait.
	w.sessionRuns(false)
	at(35)
	if code, ran := at(40); code != exitOK || !slices.Equal(ran, restart) {
		t.Fatalf("lost again: exit %d, ran %q (%s)", code, ran, w.errb)
	}
}

// A server that is connected without its session is not yet one that a
// restart by the watchdog got working: the count of restarts is kept.
func TestRemoteWatchdogLostSessionKeepsTheBackoff(t *testing.T) {
	w := newRemoteWorld(t, "2.1.346", "2.1.346", "idle")
	w.connected(false)
	w.remote("watchdog", "--unit", remoteUnit, "rc")
	w.remote("watchdog", "--unit", remoteUnit, "rc") // the restart
	w.process(900, 1, "10001", "claude remote-control --name host")
	w.holdsSession(900, "10001")
	w.sessionRuns(false)
	w.connected(true)
	w.now = w.now.Add(5 * time.Minute)
	w.remote("watchdog", "--unit", remoteUnit, "rc")
	w.now = w.now.Add(5 * time.Minute)
	if code := w.remote("watchdog", "--unit", remoteUnit, "rc"); code != exitFail {
		t.Fatalf("10 minutes after a restart: exit %d: %s", code, w.errb)
	}
	if got := w.systemctls(); got != nil {
		t.Errorf("ran %q", got)
	}
}

func TestRemoteStatusLostSession(t *testing.T) {
	w := newRemoteWorld(t, "2.1.346", "2.1.346", "idle")
	w.holdsSession(900, "9000")
	read := func() remoteReading {
		t.Helper()
		if code := w.remote("status", "--json", "--unit", remoteUnit, "rc"); code != exitOK {
			t.Fatalf("exit %d: %s", code, w.errb)
		}
		var got remoteReading
		if err := json.Unmarshal(w.out.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		return got
	}
	if got := read(); got.Session != "session_01abc" || got.SessionLost {
		t.Errorf("with its session: session %q, lost %v", got.Session, got.SessionLost)
	}
	w.remote("status", "--unit", remoteUnit, "rc")
	if out := w.out.String(); !strings.Contains(out, "sessions     1 running, 0 not idle\n") || strings.Contains(out, "lost") {
		t.Errorf("with its session:\n%s", out)
	}
	w.sessionRuns(false)
	if got := read(); got.Session != "session_01abc" || !got.SessionLost {
		t.Errorf("without: session %q, lost %v", got.Session, got.SessionLost)
	}
	w.remote("status", "--unit", remoteUnit, "rc")
	if out := w.out.String(); !strings.Contains(out, "sessions     0 running, 0 not idle (session_01abc is lost: the server's record names it, and the server runs no session)\n") {
		t.Errorf("without:\n%s", out)
	}
}

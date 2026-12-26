package cli

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mithro/go-claude-profile/internal/machines"
)

// otherMachine is another machine: monitorWorld again, its session under
// another name, and its own name for itself.
func otherMachine(t *testing.T, host, label string) *fixture {
	t.Helper()
	f := monitorWorld(t)
	f.d.Hostname = func() string { return host }
	paths, _ := filepath.Glob(filepath.Join(f.home, ".claude-work", "projects", "*", sidRun+".jsonl"))
	if len(paths) != 1 {
		t.Fatalf("the remote world's transcript: %v", paths)
	}
	data, _ := os.ReadFile(paths[0])
	f.write(paths[0], strings.ReplaceAll(string(data), "running-one", label), 0o644)
	return f
}

// fakeSSH is what Deps.Pipe gives in these tests, and no ssh: for each
// machine by the name ssh would be given, another world whose reporter
// runs in this process, "refused" (ssh fails) or "silent" (it connects
// and never says a word). It counts what it started.
type fakeSSH struct {
	t       *testing.T
	mu      sync.Mutex
	remotes map[string]any
	started map[string]int
	running sync.WaitGroup
}

func (s *fakeSSH) start(argv []string) (*machines.Proc, error) {
	if len(argv) < 3 || argv[0] != "ssh" || argv[len(argv)-3] != "--" {
		s.t.Errorf("not an ssh command: %q", argv)
	}
	name := argv[len(argv)-2]
	s.mu.Lock()
	s.started[name]++
	remote := s.remotes[name]
	s.mu.Unlock()
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	errR, errW := io.Pipe()
	done := make(chan error, 1)
	var once sync.Once
	kill := func() {
		once.Do(func() {
			inR.CloseWithError(io.EOF)
			inW.Close()
		})
	}
	s.running.Add(1)
	go func() {
		defer s.running.Done()
		var err error
		switch r := remote.(type) {
		case *fixture:
			d := r.d
			d.Stdin, d.Stdout, d.Stderr = inR, outW, errW
			if code := RunMultiCall("claude-profile", []string{"global-monitor", "--report"}, d); code != 0 {
				err = errors.New("exit status 1")
			}
		case string:
			if r == "refused" {
				io.WriteString(errW, "ssh: connect to host "+name+" port 22: Connection refused\n")
				err = errors.New("exit status 255")
			} else {
				io.Copy(io.Discard, inR) // until it is killed
			}
		default:
			io.WriteString(errW, "ssh: Could not resolve hostname "+name+"\n")
			err = errors.New("exit status 255")
		}
		errW.Close()
		outW.Close()
		done <- err
	}()
	return &machines.Proc{Stdin: inW, Stdout: outR, Stderr: errR, Wait: func() error { return <-done }, Kill: kill}, nil
}

func withSSH(t *testing.T, f *fixture, remotes map[string]any) *fakeSSH {
	s := &fakeSSH{t: t, remotes: remotes, started: map[string]int{}}
	f.d.Pipe = s.start
	t.Cleanup(func() {
		done := make(chan struct{})
		go func() { s.running.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Error("a machine's ssh was left running when global-monitor had ended")
		}
	})
	return s
}

// One table: this machine first, then each machine under its heading, and
// one that cannot be reached says why and stops nothing.
func TestGlobalMonitorOnce(t *testing.T) {
	f := monitorWorld(t)
	withSSH(t, f, map[string]any{"big": otherMachine(t, "big", "remote-one"), "gone": "refused"})
	if code := f.run("claude-profile", "global-monitor", "--once", "--sample", "0", "big", "gone"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	out := f.out.String()
	lines := strings.Split(out, "\n")
	if !strings.Contains(lines[0], "WHERE") || !strings.Contains(lines[0], "NAME") || lines[1] != "" {
		t.Errorf("the table starts:\n%s", out)
	}
	at := func(s string) int {
		i := strings.Index(out, s)
		if i < 0 {
			t.Errorf("the table has no %q:\n%s", s, out)
		}
		return i
	}
	order := []int{at(" testhost  (1 running, 1 busy"), at("running-one"), at(" big  (1 running, 1 busy"), at("remote-one"), at(" gone  (no answer since "), at("Connection refused; trying again)")}
	for i := 1; i < len(order); i++ {
		if order[i] < order[i-1] {
			t.Errorf("out of order (%v):\n%s", order, out)
		}
	}
	// Both have the profile work and the account b@example.com: twice.
	if strings.Count(out, "work  (slice, 1 running)") != 2 || strings.Count(out, " b@example.com") != 2 {
		t.Errorf("each machine's own rows:\n%s", out)
	}
	if f.errb.Len() != 0 {
		t.Errorf("stderr: %q", f.errb)
	}
}

// A machine that does not answer in time is shown as that, and the
// others are not kept waiting longer.
func TestGlobalMonitorTimeout(t *testing.T) {
	f := monitorWorld(t)
	withSSH(t, f, map[string]any{"slow": "silent", "big": otherMachine(t, "big", "remote-one")})
	start := time.Now()
	// Long enough for the machine that does answer to answer on a busy
	// machine: at 300 ms it did not, in most of a hundred runs at once.
	if code := f.run("claude-profile", "global-monitor", "--once", "--sample", "0", "--timeout", "3s", "slow", "big"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	if took := time.Since(start); took < 3*time.Second || took > 20*time.Second {
		t.Errorf("it took %v, with one machine that never answers and three seconds to wait", took)
	}
	out := f.out.String()
	for _, want := range []string{" slow  (no answer within 3s)", "remote-one", "running-one"} {
		if !strings.Contains(out, want) {
			t.Errorf("the table has no %q:\n%s", want, out)
		}
	}
}

// With a time to measure rates over, a machine is asked twice, and its
// second reading has rates.
func TestGlobalMonitorSample(t *testing.T) {
	f := monitorWorld(t)
	withSSH(t, f, map[string]any{"big": otherMachine(t, "big", "remote-one")})
	if code := f.run("claude-profile", "global-monitor", "--json", "--sample", "30ms", "big"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	var out struct {
		Machines []struct {
			Name    string
			Reading struct {
				Sessions []struct {
					CPU *float64 `json:"cpu_percent"`
				}
			}
		}
	}
	if err := json.Unmarshal(f.out.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	for _, m := range out.Machines {
		if len(m.Reading.Sessions) != 1 || m.Reading.Sessions[0].CPU == nil {
			t.Errorf("%s has no CPU rate: %+v", m.Name, m.Reading.Sessions)
		}
	}
}

func TestGlobalMonitorJSON(t *testing.T) {
	f := monitorWorld(t)
	withSSH(t, f, map[string]any{"big.example.net": otherMachine(t, "big", "remote-one"), "gone": "refused"})
	f.write(filepath.Join(f.home, ".config", "claude-profile", "machines.json"), `{"machines": [{"name": "big", "ssh": "big.example.net"}, "gone"]}`, 0o644)
	if code := f.run("claude-profile", "global-monitor", "--json", "--sample", "0"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	var out struct {
		TakenAt  string           `json:"taken_at"`
		Machines []map[string]any `json:"machines"`
	}
	if err := json.Unmarshal(f.out.Bytes(), &out); err != nil {
		t.Fatalf("%v\n%s", err, f.out)
	}
	if out.TakenAt == "" || len(out.Machines) != 3 {
		t.Fatalf("output: %s", f.out)
	}
	for _, m := range out.Machines {
		for _, key := range []string{"name", "ssh", "local", "state", "since", "error", "host", "version", "full", "old", "received_at", "reading"} {
			if _, ok := m[key]; !ok {
				t.Errorf("%v has no %q", m["name"], key)
			}
		}
	}
	local, big, gone := out.Machines[0], out.Machines[1], out.Machines[2]
	if local["name"] != "testhost" || local["local"] != true || local["state"] != "local" || local["ssh"] != "" || local["reading"] == nil || local["full"] != true {
		t.Errorf("this machine: %v", local)
	}
	if big["name"] != "big" || big["ssh"] != "big.example.net" || big["local"] != false || big["state"] != "connected" || big["host"] != "big" || big["old"] != false || big["received_at"] == nil {
		t.Errorf("big: %v", big)
	}
	s := big["reading"].(map[string]any)["sessions"].([]any)[0].(map[string]any)
	if s["label"] != "remote-one" || s["own_scope"] != true {
		t.Errorf("big's session: %v", s)
	}
	if gone["state"] != "lost" || gone["reading"] != nil || gone["received_at"] != nil || !strings.Contains(gone["error"].(string), "Connection refused") {
		t.Errorf("gone: %v", gone)
	}
}

func TestGlobalMonitorHTML(t *testing.T) {
	f := monitorWorld(t)
	withSSH(t, f, map[string]any{"big": otherMachine(t, "big", "remote-one")})
	if code := f.run("claude-profile", "global-monitor", "--html", "--output", "-", "--sample", "0", "big"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	out := f.out.String()
	for _, want := range []string{"<!DOCTYPE html>", `class="machine`, "testhost  (1 running", "big  (1 running", "running-one", "remote-one",
		"<title>claude global-monitor: 2 machines, 2 answering, 2 running, 2 busy", "claude-profile global-monitor", "2 machines, 2 answering"} {
		if !strings.Contains(out, want) {
			t.Errorf("the page has no %q", want)
		}
	}
	// Written to its own file, and opened, like the monitor's.
	if code := f.run("claude-profile", "global-monitor", "--html", "--sample", "0", "big"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	path := filepath.Join(f.home, ".local", "state", "claude-profile", "global-monitor.html")
	if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != 0o600 || f.out.String() != path+"\n" {
		t.Errorf("the page's file: %v, stdout %q", err, f.out)
	}
	if got := opened(f); len(got) != 1 || got[0] != path {
		t.Errorf("xdg-open was run on %q", got)
	}
}

// The machines are machines.json's, unless some are named; this machine
// is never there twice; and with none at all it is this machine alone.
func TestGlobalMonitorMachines(t *testing.T) {
	f := monitorWorld(t)
	ssh := withSSH(t, f, map[string]any{"big": otherMachine(t, "big", "remote-one"), "other": otherMachine(t, "other", "other-one"),
		"alias": otherMachine(t, "testhost.example.net", "myself-again")})
	run := func(args ...string) string {
		t.Helper()
		if code := f.run("claude-profile", append([]string{"global-monitor", "--once", "--sample", "0"}, args...)...); code != exitOK {
			t.Fatalf("%v: exit %d: %s", args, code, f.errb)
		}
		return f.out.String()
	}
	// None: this machine alone.
	if out := run(); !strings.Contains(out, " testhost  (1 running") || strings.Count(out, "running-one") != 1 {
		t.Errorf("with no machines:\n%s", out)
	}
	f.write(filepath.Join(f.home, ".config", "claude-profile", "machines.json"), `{"machines": ["testhost", "big", "localhost", "alias"]}`, 0o644)
	out := run()
	// What is this machine is said, so that one taken for it by mistake
	// can be seen; it is read once.
	for _, want := range []string{"remote-one", " localhost  (this machine: not read twice)",
		" alias  (this machine, which says it is testhost.example.net: not read twice)", "2 machines"} {
		if !strings.Contains(out+f.errb.String()+machinesTitleOf(t, f), want) {
			t.Errorf("from machines.json, no %q:\n%s", want, out)
		}
	}
	if strings.Count(out, " testhost  (1 running") != 1 || strings.Contains(out, "myself-again") || strings.Count(out, "running-one") != 1 {
		t.Errorf("this machine is read twice:\n%s", out)
	}
	// The entry that is this machine by this machine's own name is this
	// machine's row, and no second one of the same name.
	if strings.Count(out, " testhost  (") != 1 {
		t.Errorf("two rows named as this machine:\n%s", out)
	}
	if code := f.run("claude-profile", "global-monitor", "--json", "--sample", "0"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	var listed struct {
		Machines []struct {
			Name, State string
		}
	}
	if err := json.Unmarshal(f.out.Bytes(), &listed); err != nil {
		t.Fatal(err)
	}
	names := map[string]int{}
	for _, m := range listed.Machines {
		names[m.Name]++
	}
	if len(listed.Machines) != 4 || names["testhost"] != 1 || names["localhost"] != 1 || names["alias"] != 1 || names["big"] != 1 {
		t.Errorf("the machines of --json: %+v", listed.Machines)
	}
	ssh.mu.Lock()
	if ssh.started["testhost"] != 0 || ssh.started["localhost"] != 0 || ssh.started["big"] == 0 {
		t.Errorf("ssh was started for %v", ssh.started)
	}
	ssh.mu.Unlock()
	// Named: in the file's place.
	if out := run("other"); !strings.Contains(out, "other-one") || strings.Contains(out, "remote-one") {
		t.Errorf("with a machine named:\n%s", out)
	}
	// Without this machine, nothing is left out for being it.
	if out := run("--no-local", "alias"); !strings.Contains(out, "myself-again") || strings.Contains(out, " testhost  (") {
		t.Errorf("--no-local:\n%s", out)
	}
}

// machinesTitleOf is the title of global-monitor --html's page with the
// machines of machines.json: how many machines it counts.
func machinesTitleOf(t *testing.T, f *fixture) string {
	t.Helper()
	out := f.out.String()
	defer func() { f.out.Reset(); f.out.WriteString(out) }()
	if code := f.run("claude-profile", "global-monitor", "--html", "--output", "-", "--sample", "0"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	_, title, _ := strings.Cut(f.out.String(), "<title>")
	title, _, _ = strings.Cut(title, "</title>")
	return title
}

func TestGlobalMonitorUsage(t *testing.T) {
	f := monitorWorld(t)
	withSSH(t, f, map[string]any{})
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"global-monitor", "--once", "--no-local"}, "--no-local leaves no machine"},
		{[]string{"global-monitor", "--once", "a", "a"}, `"a" is given twice`},
		{[]string{"global-monitor", "--once", "a b"}, "a space"},
		{[]string{"global-monitor", "--once", "--", "-oProxyCommand=x"}, "flags go before the machines"},
		{[]string{"global-monitor", "--once", "a", "--timeout", "2s"}, `"--timeout" comes after a machine: flags go before the machines`},
		{[]string{"global-monitor", "a", "--once"}, "flags go before the machines"},
		{[]string{"global-monitor", "--once", "--json"}, "give one"},
		{[]string{"global-monitor", "--once", "--output", "x"}, "--output goes with --html"},
		{[]string{"global-monitor", "--once", "--listen", "127.0.0.1:0"}, "--listen goes with --serve"},
		{[]string{"global-monitor", "--once", "--no-open"}, "--no-open goes with --html or --serve"},
		{[]string{"global-monitor", "--timeout", "1s"}, "--timeout goes with --once, --json or --html"},
		{[]string{"global-monitor", "--serve", "--timeout", "1s"}, "--timeout goes with --once, --json or --html"},
		{[]string{"global-monitor", "--serve", "--sample", "1s"}, "--sample goes with --once, --json or --html"},
		{[]string{"global-monitor", "--once", "--timeout", "-1s"}, "must not be negative"},
		{[]string{"global-monitor", "--once", "--sample", "-1s"}, "must not be negative"},
		// Stdin is not a terminal, as under go test.
		{[]string{"global-monitor"}, "use claude-profile global-monitor --once"},
	} {
		if code := f.run("claude-profile", tc.args...); code != exitUsage || !strings.Contains(f.errb.String(), tc.want) {
			t.Errorf("%v: exit %d, stderr %q", tc.args, code, f.errb)
		}
	}
	// A machines.json that cannot be read is an error that names it.
	path := filepath.Join(f.home, ".config", "claude-profile", "machines.json")
	f.write(path, `{"machines": [{"name": "a", "port": 22}]}`, 0o644)
	if code := f.run("claude-profile", "global-monitor", "--once"); code != exitFail || !strings.Contains(f.errb.String(), path) || !strings.Contains(f.errb.String(), "port") {
		t.Errorf("a bad machines.json: exit %d, stderr %q", code, f.errb)
	}
}

// The screen shows every machine's sessions, a machine's reading coming
// when it comes, and on q ends every link.
func TestGlobalMonitorScreen(t *testing.T) {
	f := monitorWorld(t)
	ssh := withSSH(t, f, map[string]any{"big": otherMachine(t, "big", "remote-one"), "gone": "refused"})
	p := openTerminal(t)
	d := f.pickerDeps(p)
	done := make(chan int, 1)
	go func() { done <- RunMultiCall("claude-profile", []string{"global-monitor", "big", "gone"}, d) }()
	stop := make(chan struct{})
	defer close(stop)
	for _, want := range []string{"running-one", "remote-one", "big  (1 running", "Connection refused"} {
		if !p.shown(want, stop) {
			t.Fatalf("the screen never showed %q:\n%q", want, p.screen())
		}
	}
	if _, err := p.master.WriteString("q"); err != nil {
		t.Fatal(err)
	}
	select {
	case code := <-done:
		if code != exitOK {
			t.Fatalf("exit %d: %s", code, f.errb)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("q did not end global-monitor")
	}
	if !p.shown(pickerGone, stop) {
		t.Fatalf("the screen was not given back")
	}
	screen := p.screen()
	for _, want := range []string{"claude-profile global-monitor", "testhost  (1 running", "\x1b]2;claude global-monitor: 3 machines"} {
		if !strings.Contains(screen, want) {
			t.Errorf("the screen never showed %q", want)
		}
	}
	// Every ssh it started has ended (withSSH's cleanup waits for that).
	ssh.mu.Lock()
	if ssh.started["big"] == 0 || ssh.started["gone"] == 0 {
		t.Errorf("ssh was started for %v", ssh.started)
	}
	ssh.mu.Unlock()
}

// The served page has every machine, a machine's rows as soon as its
// reading has come.
func TestGlobalMonitorServe(t *testing.T) {
	f := monitorWorld(t)
	withSSH(t, f, map[string]any{"big": otherMachine(t, "big", "remote-one"), "gone": "refused"})
	var body, table string
	code := servingCommand(t, f, "global-monitor", func(u string) {
		get := func(u string) string {
			resp, err := http.Get(u)
			if err != nil {
				t.Errorf("GET: %v", err)
				return ""
			}
			defer resp.Body.Close()
			data, _ := io.ReadAll(resp.Body)
			return string(data)
		}
		for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
			table = get(u + "table")
			if strings.Contains(table, "remote-one") && strings.Contains(table, "running-one") && strings.Contains(table, "Connection refused") {
				break
			}
		}
		body = get(u)
	}, "--no-open", "big", "gone")
	if code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	for _, want := range []string{"remote-one", "running-one", `class="machine`, "big  (1 running", "testhost  (1 running", "gone  (no answer since", "claude-profile global-monitor", "3 machines, 2 answering"} {
		if !strings.Contains(table, want) {
			t.Errorf("the table has no %q", want)
		}
	}
	if !strings.Contains(body, `fetch("table"`) || !strings.Contains(body, "<title>claude global-monitor: 3 machines") {
		t.Errorf("the page is not a served page of the machines")
	}
}

// An entry named as this machine's own row is. Reached by another name
// (an address, an alias) it is still this machine when it answers as it:
// then it is this machine's row and no second one, and a machines.json
// shared between machines works on the machine it names. When it answers
// as another machine, two machines have one name here: it is shown, under
// its name with what ssh is given, so that no name is there twice.
func TestGlobalMonitorNameOfThisMachine(t *testing.T) {
	names := func(f *fixture) []string {
		t.Helper()
		if code := f.run("claude-profile", "global-monitor", "--json", "--sample", "0"); code != exitOK {
			t.Fatalf("exit %d: %s", code, f.errb)
		}
		var out struct {
			Machines []struct {
				Name, State string
			}
		}
		if err := json.Unmarshal(f.out.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, m := range out.Machines {
			got = append(got, m.Name+"="+m.State)
		}
		return got
	}
	// This machine by an address.
	f := monitorWorld(t)
	withSSH(t, f, map[string]any{"10.0.0.7": otherMachine(t, "testhost", "myself-again"), "big": otherMachine(t, "big", "remote-one")})
	f.write(filepath.Join(f.home, ".config", "claude-profile", "machines.json"), `{"machines": [{"name": "testhost", "ssh": "10.0.0.7"}, "big"]}`, 0o644)
	if got := strings.Join(names(f), " "); got != "testhost=local big=connected" {
		t.Errorf("this machine by an address: %s", got)
	}
	if code := f.run("claude-profile", "global-monitor", "--once", "--sample", "0"); code != exitOK || strings.Contains(f.out.String(), "myself-again") ||
		strings.Count(f.out.String(), " testhost") != 1 || !strings.Contains(f.out.String(), "remote-one") {
		t.Errorf("exit %d, stderr %q\n%s", code, f.errb, f.out)
	}
	// Another machine under this machine's name.
	f = monitorWorld(t)
	withSSH(t, f, map[string]any{"elsewhere.example.net": otherMachine(t, "elsewhere", "remote-one")})
	f.write(filepath.Join(f.home, ".config", "claude-profile", "machines.json"), `{"machines": [{"name": "testhost", "ssh": "elsewhere.example.net"}]}`, 0o644)
	if got := strings.Join(names(f), " "); got != "testhost=local testhost (ssh elsewhere.example.net)=connected" {
		t.Errorf("another machine of this machine's name: %s", got)
	}
	if code := f.run("claude-profile", "global-monitor", "--once", "--sample", "0"); code != exitOK || !strings.Contains(f.out.String(), " testhost  (1 running") ||
		!strings.Contains(f.out.String(), " testhost (ssh elsewhere.example.net)  (1 running") || !strings.Contains(f.out.String(), "remote-one") {
		t.Errorf("exit %d, stderr %q\n%s", code, f.errb, f.out)
	}
	// Without this machine's row there is no clash, and nothing is added.
	if code := f.run("claude-profile", "global-monitor", "--once", "--sample", "0", "--no-local"); code != exitOK || !strings.Contains(f.out.String(), " testhost  (1 running") || strings.Contains(f.out.String(), "(ssh ") {
		t.Errorf("--no-local: exit %d, stderr %q\n%s", code, f.errb, f.out)
	}
}

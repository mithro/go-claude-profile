package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mithro/go-claude-profile/internal/sessions"
	"github.com/mithro/go-claude-profile/internal/tmux"
)

// monitorWorld is one profile with a session running in a scope of its
// own, and no tmux server.
func monitorWorld(t *testing.T) *fixture {
	f := newFixture(t)
	f.profile("default", "a@example.com")
	work := f.profile("work", "b@example.com")
	f.d.Env["TMUX_TMPDIR"] = f.root
	src := filepath.Join(f.root, "src")
	path := f.transcript(work, sidRun, src, "running-one", time.Minute)
	f.write(path, `{"type":"user","cwd":"`+src+`"}`+"\n"+
		`{"type":"assistant","message":{"id":"m1","model":"claude-opus-5-5","usage":{"input_tokens":3,"output_tokens":1500,"cache_read_input_tokens":90000,"cache_creation_input_tokens":0}}}`+"\n"+
		`{"type":"custom-title","customTitle":"running-one"}`+"\n", 0o644)
	f.process(500, 1, "4242", "claude")
	scope := "/user.slice/user-1000.slice/user@1000.service/claude.slice/claude-work.slice/run-p500-i1.scope"
	f.write(filepath.Join(f.d.ProcRoot, "500", "cgroup"), "0::"+scope+"\n", 0o644)
	for name, body := range map[string]string{"cpu.stat": "usage_usec 1000000", "memory.current": "1073741824", "memory.peak": "2147483648",
		"memory.max": "8589934592", "memory.high": "max", "pids.current": "12", "pids.max": "4096", "cgroup.procs": "500"} {
		f.write(filepath.Join(f.d.CgroupRoot, scope, name), body+"\n", 0o644)
	}
	f.write(filepath.Join(f.d.CgroupRoot, filepath.Dir(scope), "memory.current"), "3221225472\n", 0o644)
	f.write(filepath.Join(work, "sessions", "500.json"), `{"pid":500,"sessionId":"`+sidRun+`","cwd":"`+src+`","procStart":"4242","version":"2.1.300","status":"busy"}`, 0o644)
	slept := time.Duration(0)
	old := monitorSleep
	monitorSleep = func(d time.Duration) { slept += d }
	t.Cleanup(func() { monitorSleep = old })
	return f
}

// A session held by claude-resume in a tmux pane is listed, under the
// profile whose directory has its transcript, as suspended.
func TestMonitorSuspended(t *testing.T) {
	f := monitorWorld(t)
	const held = "dddddddd-0000-4000-8000-00000000000d"
	work := filepath.Join(f.home, ".claude-work")
	f.transcript(work, held, filepath.Join(f.root, "docs"), "write-the-docs", time.Hour)
	f.d.Env["TMUX"] = "/sock,1,0"
	f.process(800, 1, "1", "bash")
	f.process(801, 800, "2", "claude-resume "+held)
	f.runOut = map[string]string{"tmux -S /sock list-panes": "%12:@11:5:800:main:docs\n"}
	if code := f.run("claude-profile", "monitor", "--once"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	lines := strings.Split(strings.TrimRight(f.out.String(), "\n"), "\n")
	// Its tmux session first, then the sessions in no tmux pane.
	if len(lines) != 8 || !strings.Contains(lines[3], "work  (slice, 1 running, 1 suspended)") || lines[4] != "     main" || lines[6] != "     (no tmux)" {
		t.Fatalf("the table:\n%s", f.out)
	}
	for _, want := range []string{"‖", " 5:docs ", "write-the-docs", "suspended"} {
		if !strings.Contains(lines[5], want) {
			t.Errorf("the suspended session's line has no %q: %q", want, lines[5])
		}
	}
	if code := f.run("claude-profile", "monitor", "--json", "--sample", "0"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	var out struct {
		Profiles []struct {
			Profile   string `json:"profile"`
			Sessions  int    `json:"sessions"`
			Suspended int    `json:"suspended"`
		} `json:"profiles"`
		Sessions []struct {
			ID        string `json:"session_id"`
			State     string `json:"state"`
			UsageFrom string `json:"usage_from"`
		} `json:"sessions"`
	}
	if err := json.Unmarshal(f.out.Bytes(), &out); err != nil {
		t.Fatalf("%v\n%s", err, f.out)
	}
	if len(out.Sessions) != 2 || out.Sessions[1].ID != held || out.Sessions[1].State != "suspended" || out.Sessions[1].UsageFrom != "" {
		t.Errorf("sessions: %+v", out.Sessions)
	}
	for _, p := range out.Profiles {
		if p.Profile == "work" && (p.Sessions != 1 || p.Suspended != 1) {
			t.Errorf("work: %+v", p)
		}
	}
}

func TestMonitorJSON(t *testing.T) {
	f := monitorWorld(t)
	if code := f.run("claude-profile", "monitor", "--json"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	var out struct {
		TakenAt  string           `json:"taken_at"`
		SampleMS int64            `json:"sample_ms"`
		Profiles []map[string]any `json:"profiles"`
		Sessions []map[string]any `json:"sessions"`
	}
	if err := json.Unmarshal(f.out.Bytes(), &out); err != nil {
		t.Fatalf("%v\n%s", err, f.out)
	}
	if out.TakenAt == "" || out.SampleMS != 1000 || len(out.Profiles) != 2 || len(out.Sessions) != 1 {
		t.Fatalf("output: %s", f.out)
	}
	var top map[string]any
	if err := json.Unmarshal(f.out.Bytes(), &top); err != nil {
		t.Fatal(err)
	}
	if _, ok := top["installed_version"]; !ok || top["chromes"] == nil {
		t.Errorf("installed_version %v, chromes %v", top["installed_version"], top["chromes"])
	}
	s := out.Sessions[0]
	// Every key is there whatever the session: a reader need not ask.
	for _, key := range []string{"profile", "session_id", "state", "label", "cwd", "account", "scope", "limited", "scope_shared_with", "usage_from",
		"cpu_usec", "cpu_percent", "memory_bytes", "memory_peak_bytes", "swap_bytes", "tasks", "procs", "oom_kills", "limits", "model", "tokens", "subagents",
		"outdated", "remote_control", "chrome"} {
		if _, ok := s[key]; !ok {
			t.Errorf("a session has no %q:\n%s", key, f.out)
		}
	}
	for key, want := range map[string]any{"profile": "work", "account": "b@example.com", "label": "running-one", "scope": "run-p500-i1.scope",
		"limited": true, "usage_from": "scope", "memory_bytes": float64(1 << 30), "tasks": float64(12), "model": "claude-opus-5-5", "cpu_percent": float64(0),
		"remote_control": "off", "chrome": nil} {
		if s[key] != want {
			t.Errorf("%s = %v, want %v", key, s[key], want)
		}
	}
	limits := s["limits"].(map[string]any)
	if limits["memory_max_bytes"] != float64(8<<30) || limits["memory_high_bytes"] != nil || limits["tasks_max"] != float64(4096) {
		t.Errorf("limits: %v", limits)
	}
	if tokens := s["tokens"].(map[string]any); tokens["output"] != float64(1500) || tokens["context"] != float64(90003) {
		t.Errorf("tokens: %v", tokens)
	}
	for _, p := range out.Profiles {
		for _, key := range []string{"profile", "account", "unit", "present", "sessions", "cpu_usec", "cpu_percent", "memory_bytes", "tasks", "limits"} {
			if _, ok := p[key]; !ok {
				t.Errorf("a profile has no %q", key)
			}
		}
		if p["profile"] == "work" && (p["present"] != true || p["sessions"] != float64(1) || p["memory_bytes"] != float64(3<<30)) {
			t.Errorf("work: %v", p)
		}
		if p["profile"] == "default" && p["present"] != false {
			t.Errorf("default: %v", p)
		}
	}
	// One reading: no rate.
	if code := f.run("claude-profile", "monitor", "--json", "--sample", "0"); code != exitOK || !strings.Contains(f.out.String(), `"cpu_percent": null`) ||
		!strings.Contains(f.out.String(), `"sample_ms": 0`) {
		t.Errorf("--sample 0: exit %d\n%s", code, f.out)
	}
}

func TestMonitorOnce(t *testing.T) {
	f := monitorWorld(t)
	if code := f.run("claude-profile", "monitor", "--once"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	lines := strings.Split(strings.TrimRight(f.out.String(), "\n"), "\n")
	if len(lines) != 6 || lines[1] != "" {
		t.Fatalf("the table:\n%s", f.out)
	}
	for i, want := range [][]string{{"WHERE", "NAME", "STATE", "CPU", "MEM/MAX", "TASKS", "MODEL"}, {}, {" b@example.com"}, {"   work  (slice, 1 running)", "3.0G/-"},
		{"     (no tmux)"}, {"       ●", "busy", "running-one", "0%", "1.0G/8.0G", "2.0G", " 12 ", "opus-5-5", "1.5k", "90k"}} {
		for _, w := range want {
			if !strings.Contains(lines[i], w) {
				t.Errorf("line %d has no %q: %q", i, w, lines[i])
			}
		}
	}
	// default has nothing running and no slice: it is not listed.
	if strings.Contains(f.out.String(), "a@example.com") {
		t.Errorf("an account with nothing running is listed:\n%s", f.out)
	}
	if strings.Contains(lines[0], "TASKS/MAX") || strings.Contains(lines[3], "4096") {
		t.Errorf("the task limit is shown:\n%s", f.out)
	}
	// The columns the screen was left with: here MODEL first, STATE and
	// CPU hidden.
	path := monitorStatePath(f.d.Env, f.home)
	if err := saveMonitorColumns(path, monitorColumns{Columns: []string{"model", "state"}, Hidden: []string{"state", "cpu"}}); err != nil {
		t.Fatal(err)
	}
	if code := f.run("claude-profile", "monitor", "--once"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	head := strings.Split(f.out.String(), "\n")[0]
	// Not on a terminal, every column shown is there, however wide.
	if !strings.Contains(head, "CHROME") || !strings.Contains(head, "RC") {
		t.Errorf("not every column: %q", head)
	}
	if strings.Contains(head, "STATE") || strings.Contains(head, "CPU") || !strings.Contains(head, "MODEL") || strings.Index(head, "MODEL") > strings.Index(head, "MEM/MAX") {
		t.Errorf("the remembered columns: %q", head)
	}
}

func TestMonitorUsage(t *testing.T) {
	f := monitorWorld(t)
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"monitor", "work"}, "monitor takes no arguments"},
		{[]string{"monitor", "--json", "--once"}, "give one"},
		{[]string{"monitor", "--once", "--sample", "-1s"}, "--sample must not be negative"},
		// Stdin is not a terminal, as under go test.
		{[]string{"monitor"}, "the monitor's screen cannot open (stdin is not a terminal): use claude-profile monitor --once"},
	} {
		if code := f.run("claude-profile", tc.args...); code != exitUsage || !strings.Contains(f.errb.String(), tc.want) {
			t.Errorf("%v: exit %d, stderr %q", tc.args, code, f.errb)
		}
	}
}

// The screen comes up on a terminal, asks it to report its focus, shows a
// reading, and on q takes the request back and leaves the terminal as it
// was.
func TestMonitorScreen(t *testing.T) {
	f := monitorWorld(t)
	p := openTerminal(t)
	d := f.pickerDeps(p)
	done := make(chan int, 1)
	go func() { done <- RunMultiCall("claude-profile", []string{"monitor"}, d) }()
	stop := make(chan struct{})
	defer close(stop)
	// The reading with the transcript read: its title is the label.
	if !p.shown("running-one", stop) {
		t.Fatalf("no full reading was shown:\n%q", p.screen())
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
		t.Fatal("q did not end the monitor")
	}
	// What the program wrote last is read by the test's terminal a moment
	// after the program has ended.
	if !p.shown(pickerGone, stop) {
		t.Fatalf("the screen was not given back")
	}
	screen := p.screen()
	on, off := strings.Index(screen, "\x1b[?1004h"), strings.LastIndex(screen, "\x1b[?1004l")
	if on < 0 || off < on || off > strings.LastIndex(screen, pickerGone) {
		t.Errorf("focus reports are asked for at %d and given up at %d", on, off)
	}
	// The terminal's title is kept, set to the figures, and put back.
	push, set, pop := strings.Index(screen, "\x1b[22;0t"), strings.Index(screen, "\x1b]2;claude monitor: 1 running, 1 busy"), strings.LastIndex(screen, "\x1b[23;0t")
	if push < 0 || set < push || pop < set {
		t.Errorf("the title is kept at %d, set at %d and put back at %d", push, set, pop)
	}
	for _, want := range []string{"claude-profile monitor", "STATE", "running-one", "busy"} {
		if !strings.Contains(screen, want) {
			t.Errorf("the screen never showed %q", want)
		}
	}
}

// A terminal that gets the focus back is read again at once, not when the
// long wait is over.
func TestMonitorReadsAgainOnFocus(t *testing.T) {
	f := monitorWorld(t)
	oldFast, oldSlow := monitorFast, monitorSlow
	monitorFast, monitorSlow = time.Hour, time.Hour
	t.Cleanup(func() { monitorFast, monitorSlow = oldFast, oldSlow })
	p := openTerminal(t)
	d := f.pickerDeps(p)
	done := make(chan int, 1)
	go func() { done <- RunMultiCall("claude-profile", []string{"monitor"}, d) }()
	stop := make(chan struct{})
	defer close(stop)
	if !p.shown("running-one", stop) {
		t.Fatalf("the first reading never came:\n%q", p.screen())
	}
	// The session's status changes; nothing reads it for an hour.
	work := filepath.Join(f.home, ".claude-work")
	f.write(filepath.Join(work, "sessions", "500.json"), `{"pid":500,"sessionId":"`+sidRun+`","procStart":"4242","status":"waiting"}`, 0o644)
	if _, err := p.master.WriteString("\x1b[O"); err != nil {
		t.Fatal(err)
	}
	if !p.shown("not viewed", stop) {
		t.Fatalf("losing the focus was not shown")
	}
	if strings.Contains(p.screen(), "waiting") {
		t.Fatalf("a reading was made on losing the focus")
	}
	if _, err := p.master.WriteString("\x1b[I"); err != nil {
		t.Fatal(err)
	}
	if !p.shown("waiting", stop) {
		t.Errorf("getting the focus back made no reading")
	}
	if _, err := p.master.WriteString("q"); err != nil {
		t.Fatal(err)
	}
	select {
	case code := <-done:
		if code != exitOK {
			t.Errorf("exit %d: %s", code, f.errb)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("q did not end the monitor")
	}
}

// While the terminal has the focus the screen is read again by itself;
// while it has not, it is not, until it is asked to (r).
func TestMonitorWaitsLongerWhenNotViewed(t *testing.T) {
	f := monitorWorld(t)
	oldFast, oldSlow := monitorFast, monitorSlow
	monitorFast, monitorSlow = 20*time.Millisecond, time.Hour
	t.Cleanup(func() { monitorFast, monitorSlow = oldFast, oldSlow })
	p := openTerminal(t)
	d := f.pickerDeps(p)
	done := make(chan int, 1)
	go func() { done <- RunMultiCall("claude-profile", []string{"monitor"}, d) }()
	stop := make(chan struct{})
	defer close(stop)
	status := func(word string) {
		f.write(filepath.Join(f.home, ".claude-work", "sessions", "500.json"),
			`{"pid":500,"sessionId":"`+sidRun+`","procStart":"4242","status":"`+word+`"}`, 0o644)
	}
	if !p.shown("running-one", stop) {
		t.Fatalf("the first reading never came:\n%q", p.screen())
	}
	status("waiting")
	if !p.shown("waiting", stop) {
		t.Fatalf("the screen was not read again while viewed")
	}
	if _, err := p.master.WriteString("\x1b[O"); err != nil {
		t.Fatal(err)
	}
	if !p.shown("not viewed", stop) {
		t.Fatalf("losing the focus was not shown")
	}
	// A reading that was in hand when the focus went may still land.
	time.Sleep(200 * time.Millisecond)
	status("napping")
	time.Sleep(500 * time.Millisecond) // 25 of the short waits
	if strings.Contains(p.screen(), "napping") {
		t.Errorf("the screen was read again while not viewed")
	}
	if _, err := p.master.WriteString("\x12"); err != nil {
		t.Fatal(err)
	}
	if !p.shown("napping", stop) {
		t.Errorf("Ctrl-R made no reading")
	}
	if _, err := p.master.WriteString("q"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		t.Fatal("q did not end the monitor")
	}
}

// In tmux, the window is named "claude monitor" while the monitor shows,
// only when tmux names it itself (automatic-rename on), and given back to
// tmux on leaving unless someone named it meanwhile. Outside tmux nothing
// is run.
func TestMonitorNamesTheTmuxWindow(t *testing.T) {
	in := map[string]string{"TMUX": "/s/default,1,0", "TMUX_PANE": "%3"}
	unset := "tmux -S /s/default set-option -w -u -t %3 automatic-rename"
	setOn := "tmux -S /s/default set-option -w -t %3 automatic-rename on"
	setOff := "tmux -S /s/default set-option -w -t %3 automatic-rename off"
	nameBack := "tmux -S /s/default rename-window -t %3 bash"
	for _, tc := range []struct {
		name                   string
		env                    map[string]string
		auto, own, nameAtLeave string
		old                    string // the window's name before
		wantRename             bool
		wantBack               string // the set-option that gives it back, "" for none
		wantName               bool   // the old name is given back
	}{
		// The window takes the global option: it is unset on the window
		// again, so that a later global setting reaches it.
		{"tmux names it", in, "1", "", monitorWindowName, "bash", true, unset, false},
		{"tmux names it, set on the window", in, "1", "on", monitorWindowName, "bash", true, setOn, false},
		// automatic-rename off (globally, as many have it): the window is
		// renamed all the same, and its name given back.
		{"tmux does not name it", in, "0", "", monitorWindowName, "bash", true, unset, true},
		{"named by the person", in, "0", "off", monitorWindowName, "bash", true, setOff, true},
		{"named since", in, "0", "", "mine", "bash", true, "", false},
		{"already so named", in, "0", "", "", monitorWindowName, false, "", false},
		{"not in tmux", map[string]string{}, "1", "", "", "bash", false, "", false},
	} {
		var ran []string
		d := Deps{Env: tc.env, Run: func(argv, env []string, stdin io.Reader, stdout, stderr io.Writer) error {
			ran = append(ran, strings.Join(argv, " "))
			switch {
			case slices.Contains(argv, "#{automatic-rename} #{window_name}"):
				fmt.Fprintln(stdout, tc.auto+" "+tc.old)
			case slices.Contains(argv, "show-options"):
				fmt.Fprintln(stdout, tc.own)
			case slices.Contains(argv, "#{window_name}"):
				fmt.Fprintln(stdout, tc.nameAtLeave)
			}
			return nil
		}}
		restore := nameTmuxWindow(d)
		renamed := slices.Contains(ran, "tmux -S /s/default rename-window -t %3 claude monitor")
		restore()
		back := ""
		for _, r := range ran {
			if strings.Contains(r, "set-option") {
				back = r
			}
		}
		if named := slices.Contains(ran, nameBack); named != tc.wantName {
			t.Errorf("%s: the old name given back: %v: %q", tc.name, named, ran)
		}
		if renamed != tc.wantRename || back != tc.wantBack {
			t.Errorf("%s: renamed %v, given back with %q: %q", tc.name, renamed, back, ran)
		}
		if tc.env["TMUX"] == "" && len(ran) != 0 {
			t.Errorf("%s: ran %q", tc.name, ran)
		}
	}
}

// Columns put in order or hidden on the screen are kept, and the next
// screen starts with them.
func TestMonitorKeepsItsColumns(t *testing.T) {
	f := monitorWorld(t)
	p := openTerminal(t)
	d := f.pickerDeps(p)
	done := make(chan int, 1)
	go func() { done <- RunMultiCall("claude-profile", []string{"monitor"}, d) }()
	stop := make(chan struct{})
	defer close(stop)
	if !p.shown("running-one", stop) {
		t.Fatalf("no reading was shown:\n%q", p.screen())
	}
	// The settings; STATE hidden; closed; quit.
	for _, keys := range []string{"o", " ", "\r", "q"} {
		if _, err := p.master.WriteString(keys); err != nil {
			t.Fatal(err)
		}
		if keys == "o" && !p.shown("[x] STATE", stop) {
			t.Fatalf("the settings did not open")
		}
	}
	select {
	case code := <-done:
		if code != exitOK {
			t.Fatalf("exit %d: %s", code, f.errb)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("q did not end the monitor")
	}
	got := loadMonitorColumns(monitorStatePath(f.d.Env, f.home))
	if len(got.Columns) == 0 || got.Columns[0] != "state" || strings.Join(got.Hidden, " ") != "state" {
		t.Errorf("kept: %+v", got)
	}
}

// A columns file that does not parse is no columns; one that cannot be
// written is said on leaving, and leaves no temporary file behind.
func TestMonitorColumnsFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "claude-profile", "monitor.json")
	if err := saveMonitorColumns(path, monitorColumns{Columns: []string{"rc"}, Hidden: []string{}}); err != nil {
		t.Fatal(err)
	}
	if got := loadMonitorColumns(path); strings.Join(got.Columns, " ") != "rc" {
		t.Errorf("read back: %+v", got)
	}
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := loadMonitorColumns(path); got.Columns != nil || got.Hidden != nil {
		t.Errorf("a file that does not parse: %+v", got)
	}
	if got := shownColumns(monitorColumns{Columns: []string{"gone", "rc"}, Hidden: []string{"cpu"}}); got[0] != "rc" || slices.Contains(got, "cpu") || slices.Contains(got, "gone") {
		t.Errorf("shown: %v", got)
	}
	// The file's place is a directory: the rename fails.
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(path, "x"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := saveMonitorColumns(path, monitorColumns{}); err == nil {
		t.Errorf("saved over a directory")
	}
	if left, _ := filepath.Glob(filepath.Join(dir, "claude-profile", ".monitor-*")); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
}

// Claude Desktop's profile, with a session running, is first in the
// table, under a heading of its own, with its account on its row; the
// account it is logged in to has no heading for it (issue #68).
func TestMonitorOnceDesktopFirst(t *testing.T) {
	f := monitorWorld(t)
	def := filepath.Join(f.home, ".claude")
	f.process(600, 1, "4343", "claude")
	f.write(filepath.Join(f.d.ProcRoot, "600", "cgroup"), "0::/user.slice/user-1000.slice/session-1.scope\n", 0o644)
	f.write(filepath.Join(def, "sessions", "600.json"), `{"pid":600,"sessionId":"`+sidPast+`","cwd":"/","procStart":"4343","version":"2.1.300","status":"idle"}`, 0o644)
	if code := f.run("claude-profile", "monitor", "--once"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	lines := strings.Split(strings.TrimRight(f.out.String(), "\n"), "\n")
	if len(lines) != 11 {
		t.Fatalf("the table:\n%s", f.out)
	}
	for i, want := range []string{"", "", " Claude Desktop (~/.claude)", "   default  (a@example.com, no slice, 1 running)", "     (no tmux)", "       ◐ ",
		"", " b@example.com", "   work  (slice, 1 running)", "     (no tmux)", "       ● "} {
		if !strings.HasPrefix(lines[i], want) {
			t.Errorf("line %d is %q, want it to start %q", i, lines[i], want)
		}
	}
	if strings.Contains(f.out.String(), " a@example.com\n") {
		t.Errorf("default's account has a heading:\n%s", f.out)
	}
}

// inTmuxWorld puts the monitor's running session in tmux pane %4 of the
// session main, and the monitor itself in another pane of it.
func inTmuxWorld(f *fixture) {
	f.d.Env["TMUX"] = "/sock,1,0"
	f.d.Env["TMUX_PANE"] = "%1"
	f.process(490, 1, "1", "bash")
	f.process(500, 490, "4242", "claude")
	f.write(filepath.Join(f.home, ".claude-work", "sessions", "500.json"), `{"pid":500,"sessionId":"`+sidRun+`","procStart":"4242","version":"2.1.300","status":"busy","tmux":"main:@3.%4"}`, 0o644)
	f.runOut = map[string]string{
		"tmux -S /sock list-panes":      "%4:@3:7:490:main:build\n%1:@1:0:480:main:sh\n",
		"tmux -S /sock display-message": "main\n",
	}
}

func tmuxRuns(f *fixture) []string {
	f.runMu.Lock()
	defer f.runMu.Unlock()
	var out []string
	for _, r := range f.runs {
		if r[0] == "tmux" && (slices.Contains(r, "select-window") || slices.Contains(r, "select-pane") || slices.Contains(r, "switch-client")) {
			out = append(out, strings.Join(r[3:], " "))
		}
	}
	return out
}

// Enter, Enter on a session in a tmux window switches tmux to it and the
// monitor goes on; a window that cannot be switched to is said on the
// footer, not on stderr.
func TestMonitorGotoStays(t *testing.T) {
	for _, fail := range []bool{false, true} {
		f := monitorWorld(t)
		inTmuxWorld(f)
		p := openTerminal(t)
		d := f.pickerDeps(p)
		if fail {
			run := d.Run
			d.Run = func(argv []string, env []string, stdin io.Reader, stdout, stderr io.Writer) error {
				if slices.Contains(argv, "select-window") {
					io.WriteString(stderr, "no such window")
					return fmt.Errorf("exit status 1")
				}
				return run(argv, env, stdin, stdout, stderr)
			}
		}
		done := make(chan int, 1)
		go func() { done <- RunMultiCall("claude-profile", []string{"monitor"}, d) }()
		stop := make(chan struct{})
		if !p.shown("running-one", stop) {
			t.Fatalf("no reading was shown:\n%q", p.screen())
		}
		// The session's row is the last; Enter opens its menu, Enter again
		// is the old Enter.
		if _, err := p.master.WriteString("G\r"); err != nil {
			t.Fatal(err)
		}
		if !p.shown("go to its window", stop) {
			t.Fatalf("no menu was shown:\n%q", p.screen())
		}
		if _, err := p.master.WriteString("\r"); err != nil {
			t.Fatal(err)
		}
		if fail {
			if !p.shown("no such window", stop) {
				t.Fatalf("the failure was not shown:\n%q", p.screen())
			}
			if strings.Contains(f.errb.String(), "no such window") {
				t.Errorf("the failure went to stderr: %s", f.errb)
			}
		} else {
			var got []string
			for end := time.Now().Add(5 * time.Second); time.Now().Before(end) && len(got) < 2; time.Sleep(10 * time.Millisecond) {
				got = tmuxRuns(f)
			}
			if !slices.Equal(got, []string{"select-window -t main:@3", "select-pane -t %4"}) {
				t.Errorf("ran %v", got)
			}
		}
		select {
		case code := <-done:
			t.Fatalf("the monitor ended (%d) on going to a window: %s", code, f.errb)
		case <-time.After(300 * time.Millisecond):
		}
		if _, err := p.master.WriteString("q"); err != nil {
			t.Fatal(err)
		}
		select {
		case code := <-done:
			if code != exitOK {
				t.Errorf("exit %d: %s", code, f.errb)
			}
		case <-time.After(20 * time.Second):
			t.Fatal("q did not end the monitor")
		}
		close(stop)
	}
}

func TestGotoElsewhereSaysWhichServer(t *testing.T) {
	s := sessions.Session{Tmux: &tmux.Pane{Socket: "/run/other", PaneID: "%1"}}
	inside := map[string]string{"TMUX": "/run/mine,1,0", "TMUX_PANE": "%2"}
	if got := gotoElsewhere(inside, s).Error(); !strings.Contains(got, "another tmux server (/run/other)") {
		t.Errorf("inside another server: %q", got)
	}
	if got := gotoElsewhere(map[string]string{}, s).Error(); !strings.Contains(got, "not inside tmux") {
		t.Errorf("outside tmux: %q", got)
	}
}

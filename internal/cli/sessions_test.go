package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mithro/go-claude-profile/internal/colour"
	"github.com/mithro/go-claude-profile/internal/menu"
	"github.com/mithro/go-claude-profile/internal/sessions"
	"github.com/mithro/go-claude-profile/internal/tui"
)

const (
	sidRun  = "aaaaaaaa-0000-4000-8000-000000000001"
	sidPast = "bbbbbbbb-0000-4000-8000-000000000002"
	sidSusp = "cccccccc-0000-4000-8000-000000000003"
	sidOld  = "dddddddd-0000-4000-8000-000000000004"
)

// proc makes a process in the fixture's /proc.
func (f *fixture) process(pid, ppid int, start, cmdline string) {
	f.t.Helper()
	stat := fmt.Sprintf("%d (x) S %d", pid, ppid)
	for i := 5; i <= 21; i++ {
		stat += " 0"
	}
	dir := filepath.Join(f.d.ProcRoot, fmt.Sprint(pid))
	f.write(filepath.Join(dir, "stat"), stat+" "+start+" 0\n", 0o644)
	f.write(filepath.Join(dir, "cmdline"), strings.ReplaceAll(cmdline, " ", "\x00")+"\x00", 0o644)
}

// transcript writes a session in dir (a profile's directory), started in
// cwd, which is created.
func (f *fixture) transcript(dir, id, cwd, title string, age time.Duration) string {
	f.t.Helper()
	if err := os.MkdirAll(cwd, 0o755); err != nil {
		f.t.Fatal(err)
	}
	path := filepath.Join(dir, "projects", sessions.Munge(cwd), id+".jsonl")
	f.write(path, fmt.Sprintf(`{"type":"user","cwd":%q}`+"\n"+`{"type":"custom-title","customTitle":%q}`+"\n", cwd, title), 0o644)
	when := time.Now().Add(-age)
	if err := os.Chtimes(path, when, when); err != nil {
		f.t.Fatal(err)
	}
	return path
}

// sessionWorld is two profiles: work has a running session in a tmux
// window, a suspended one and two past ones; default has nothing.
func sessionWorld(t *testing.T) (*fixture, string) {
	f := newFixture(t)
	f.profile("default", "a@example.com")
	work := f.profile("work", "b@example.com")
	// No tmux server of the machine the tests run on.
	f.d.Env["TMUX_TMPDIR"] = f.root
	f.d.Env["TMUX"] = "/sock,1,0"
	f.d.Env["TMUX_PANE"] = "%1"
	src := filepath.Join(f.root, "src")
	f.transcript(work, sidRun, filepath.Join(src, "run"), "running-one", time.Minute)
	f.transcript(work, sidPast, filepath.Join(src, "past"), "past-one", time.Hour)
	f.transcript(work, sidOld, filepath.Join(src, "old"), "old-one", 48*time.Hour)
	f.transcript(work, sidSusp, filepath.Join(src, "susp"), "suspended-one", 2*time.Hour)
	f.process(490, 1, "1", "bash") // pane %4, which the running session is in
	f.process(500, 490, "4242", "claude")
	f.write(filepath.Join(work, "sessions", "500.json"), `{"pid":500,"sessionId":"`+sidRun+`","cwd":"`+filepath.Join(src, "run")+`",
		"procStart":"4242","version":"2.1.300","status":"busy","name":"running-one","tmux":"main:@3.%4","bridgeSessionId":"session_r",
		"statusUpdatedAt":`+fmt.Sprint(time.Now().Add(-time.Minute).UnixMilli())+`}`, 0o644)
	// A registry entry whose process is gone.
	f.write(filepath.Join(work, "sessions", "501.json"), `{"pid":501,"sessionId":"`+sidOld+`","procStart":"1","status":"idle"}`, 0o644)
	// Pane %9 holds a placeholder for the suspended session.
	f.process(600, 1, "1", "bash")
	f.process(601, 600, "2", "/usr/bin/go-tmux-saver claude-resume "+sidSusp)
	f.runOut = map[string]string{
		"tmux -S /sock list-panes":      "%4:@3:7:490:main:build\n%9:@8:2:600:main:parked\n%1:@1:0:480:main:sh\n",
		"tmux -S /sock display-message": "main\n",
		filepath.Join(f.bin, "claude"):  "2.1.337 (Claude Code)\n",
	}
	return f, work
}

func TestSessionsJSON(t *testing.T) {
	f, _ := sessionWorld(t)
	if code := f.run("claude-profile", "sessions", "--state", "all", "--json"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	var out struct {
		InstalledVersion string `json:"installed_version"`
		Sessions         []struct {
			Profile, State, Status, Label, Cwd, Version string
			ID                                          string `json:"session_id"`
			PID                                         int
			Remote                                      string `json:"remote_session"`
			Fresh, Outdated                             bool
			Tmux                                        *struct {
				Session     string
				WindowIndex string `json:"window_index"`
				WindowName  string `json:"window_name"`
			}
		}
	}
	if err := json.Unmarshal(f.out.Bytes(), &out); err != nil {
		t.Fatalf("%v\n%s", err, f.out)
	}
	if out.InstalledVersion != "2.1.337" {
		t.Errorf("installed version %q", out.InstalledVersion)
	}
	var got []string
	for _, s := range out.Sessions {
		got = append(got, s.ID+" "+s.State)
	}
	// Running, then suspended, then past by age; the dead registry entry's
	// session is past, not running.
	want := []string{sidRun + " running", sidSusp + " suspended", sidPast + " past", sidOld + " past"}
	if !slices.Equal(got, want) {
		t.Fatalf("sessions:\n got %v\nwant %v", got, want)
	}
	r := out.Sessions[0]
	if r.Profile != "work" || r.Status != "busy" || r.Label != "running-one" || r.Version != "2.1.300" || r.PID != 500 ||
		r.Remote != "session_r" || !r.Fresh || !r.Outdated || r.Tmux == nil || r.Tmux.WindowIndex != "7" || r.Tmux.WindowName != "build" {
		t.Errorf("running: %+v %+v", r, r.Tmux)
	}
	s := out.Sessions[1]
	if s.Label != "suspended-one" || s.Tmux == nil || s.Tmux.WindowIndex != "2" || s.Fresh || s.Outdated || s.PID != 0 {
		t.Errorf("suspended: %+v %+v", s, s.Tmux)
	}
	if p := out.Sessions[2]; p.Label != "past-one" || !strings.HasSuffix(p.Cwd, "/src/past") || p.Tmux != nil {
		t.Errorf("past: %+v", p)
	}
}

func TestSessionsFiltersAndText(t *testing.T) {
	f, _ := sessionWorld(t)
	if code := f.run("claude-profile", "sessions"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	text := f.out.String()
	lines := strings.Split(strings.TrimSpace(text), "\n")
	if len(lines) != 3 || !strings.HasPrefix(lines[0], "PROFILE") {
		t.Fatalf("the default lists the running and suspended sessions only:\n%s", text)
	}
	for _, want := range []string{"work", "busy", "7", "2.1.300 (installed 2.1.337)", "attached", sidRun, "running-one"} {
		if !strings.Contains(lines[1], want) {
			t.Errorf("missing %q in %q", want, lines[1])
		}
	}
	if !strings.Contains(lines[2], "suspended") || !strings.Contains(lines[2], sidSusp) {
		t.Errorf("suspended line: %q", lines[2])
	}
	if strings.Contains(text, "\x1b") {
		t.Error("escape sequences written to something that is not a terminal")
	}

	count := func(args ...string) int {
		t.Helper()
		if code := f.run("claude-profile", append([]string{"sessions"}, args...)...); code != exitOK {
			t.Fatalf("%v: exit %d: %s", args, code, f.errb)
		}
		if strings.TrimSpace(f.out.String()) == "no sessions" {
			return 0
		}
		return strings.Count(strings.TrimSpace(f.out.String()), "\n")
	}
	if n := count("--state", "past"); n != 2 {
		t.Errorf("past: %d", n)
	}
	if n := count("--state", "past", "--limit", "1"); n != 1 {
		t.Errorf("past, limit 1: %d", n)
	}
	if n := count("--state", "running"); n != 1 {
		t.Errorf("running: %d", n)
	}
	if n := count("--profile", "default", "--state", "all"); n != 0 {
		t.Errorf("default has no sessions, got %d", n)
	}
	for _, bad := range [][]string{{"--state", "bogus"}, {"--profile", "nope"}, {"--limit", "-1"}, {"extra"}} {
		if code := f.run("claude-profile", append([]string{"sessions"}, bad...)...); code != exitUsage {
			t.Errorf("%v: exit %d, want %d", bad, code, exitUsage)
		}
	}
}

func TestShow(t *testing.T) {
	f, work := sessionWorld(t)
	f.config(`{"chromes": {"one": {"account": "b@example.com"}, "two": {"account": "b@example.com"}},
		"profiles": {"work": {"chromes": ["two", "one"]}}}`)
	f.write(filepath.Join(work, "settings.json"), `{"enabledPlugins": {"p@m": true, "q@m": false}, "remoteControlAtStartup": true}`, 0o644)
	f.write(filepath.Join(work, "skills", "s1", "SKILL.md"), "x", 0o644)
	f.write(filepath.Join(work, ".claude.json"), `{"oauthAccount": {"emailAddress": "b@example.com"}, "mcpServers": {"srv": {"type": "http"}}}`, 0o644)
	if code := f.run("claude-profile", "show", "--json", "work"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	var out struct {
		Profile, Account string
		Color            *struct{ Xterm int }
		Chromes          []struct {
			Name             string
			Default, Running bool
		}
		Running, Busy, Suspended, Outdated int
		RemoteAttached                     int    `json:"remote_attached"`
		RemoteControl                      string `json:"remote_control_at_startup"`
		Plugins                            []struct{ ID, State string }
		Skills                             []string
		MCP                                []struct{ Name, Type string } `json:"mcp_servers"`
	}
	if err := json.Unmarshal(f.out.Bytes(), &out); err != nil {
		t.Fatalf("%v\n%s", err, f.out)
	}
	if out.Profile != "work" || out.Account != "b@example.com" || out.Color == nil || out.Color.Xterm == 0 {
		t.Errorf("identity: %+v", out)
	}
	if out.Running != 1 || out.Busy != 1 || out.Suspended != 1 || out.Outdated != 1 || out.RemoteAttached != 1 || out.RemoteControl != "on" {
		t.Errorf("state: %+v", out)
	}
	if len(out.Chromes) != 2 || out.Chromes[0].Name != "two" || !out.Chromes[0].Default || out.Chromes[1].Default {
		t.Errorf("chromes: %+v", out.Chromes)
	}
	if len(out.Plugins) != 2 || out.Plugins[0].State != "enabled" || out.Plugins[1].State != "disabled" ||
		!slices.Equal(out.Skills, []string{"s1"}) || len(out.MCP) != 1 || out.MCP[0].Name != "srv" {
		t.Errorf("inventory: %+v", out)
	}

	if code := f.run("claude-profile", "show", "work"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	for _, want := range []string{"1 running (1 busy), 1 suspended, 1 not on the installed Claude Code 2.1.337",
		"remote control   on at startup; 1 of 1 running sessions attached", "chrome           two (stopped)", "may also use     one (stopped)",
		"plugins (1 on, 1 off):", "enabled   p@m", "disabled  q@m", "  s1\n", "  srv  http"} {
		if !strings.Contains(f.out.String(), want) {
			t.Errorf("missing %q in:\n%s", want, f.out)
		}
	}
	for _, bad := range [][]string{{}, {"nope"}, {"a", "b"}} {
		if code := f.run("claude-profile", append([]string{"show"}, bad...)...); code != exitUsage {
			t.Errorf("show %v: exit %d", bad, code)
		}
	}
}

func TestChromeCommand(t *testing.T) {
	f := newFixture(t)
	f.profile("work", "b@example.com")
	f.config(`{"chromes": {"one": {"account": "b@example.com"}, "two": {"account": "b@example.com"}}, "link_dir": "/x"}`)
	if code := f.run("claude-profile", "chrome", "work"); code != exitOK || !strings.Contains(f.out.String(), "work has no Chrome set (chromes in the configuration: one, two)") {
		t.Errorf("no Chrome yet: %d %q", code, f.out)
	}
	if code := f.run("claude-profile", "chrome", "work", "nope"); code != exitUsage || !strings.Contains(f.errb.String(), `no Chrome named "nope" in the configuration (chromes: one, two)`) {
		t.Errorf("no such Chrome: %d %q", code, f.errb)
	}
	if code := f.run("claude-profile", "chrome", "work", "two"); code != exitOK {
		t.Fatalf("set: %d %s", code, f.errb)
	}
	if code := f.run("claude-profile", "chrome", "work", "one"); code != exitOK {
		t.Fatalf("set again: %d %s", code, f.errb)
	}
	if code := f.run("claude-profile", "chrome", "work"); code != exitOK || f.out.String() != "one\tdefault\tstopped\tb@example.com\ntwo\tmay use\tstopped\tb@example.com\n" {
		t.Errorf("after setting: %d %q", code, f.out)
	}
	// Choosing the default again changes nothing, the file included.
	path := filepath.Join(f.home, ".config", "claude-profile", "config.local.json")
	before, _ := os.ReadFile(path)
	if err := os.WriteFile(path, append(before, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
	if code := f.run("claude-profile", "chrome", "work", "one"); code != exitOK || !strings.Contains(f.errb.String(), "already the default") {
		t.Errorf("the default again: %d %s", code, f.errb)
	}
	if after, _ := os.ReadFile(path); string(after) != string(before)+"\n" {
		t.Error("config.json was rewritten for no change")
	}
	// A launch now passes the new order on.
	if f.run("claude-profile", "run", "--profile", "work"); len(f.execs) != 1 || !slices.Contains(f.execs[0].env, "CLAUDE_CHROMES=one,two") {
		t.Errorf("the launch does not carry the new Chromes: %+v", f.execs)
	}
	for _, bad := range [][]string{{"work", "nope"}, {"nope"}, {}, {"a", "b", "c"}} {
		if code := f.run("claude-profile", append([]string{"chrome"}, bad...)...); code != exitUsage {
			t.Errorf("chrome %v: exit %d (%s)", bad, code, f.errb)
		}
	}
	data, _ := os.ReadFile(filepath.Join(f.home, ".config", "claude-profile", "config.local.json"))
	if !strings.Contains(string(data), `"link_dir": "/x"`) {
		t.Errorf("the rest of config.json was lost:\n%s", data)
	}
}

func TestSettingsCommand(t *testing.T) {
	f := newFixture(t)
	work := f.profile("work", "b@example.com")
	want := filepath.Join(work, "settings.json")
	if code := f.run("claude-profile", "settings", "--path", "work"); code != exitOK || strings.TrimSpace(f.out.String()) != want {
		t.Errorf("--path: %d %q", code, f.out)
	}
	f.d.Env["EDITOR"] = "myedit -w"
	f.run("claude-profile", "settings", "work")
	if len(f.execs) != 1 || f.execs[0].path != "/usr/bin/myedit" || !slices.Equal(f.execs[0].argv, []string{"myedit", "-w", want}) {
		t.Errorf("EDITOR: %+v", f.execs)
	}
	// A path or an argument with a space is quoted, as for a shell.
	f.execs = nil
	f.d.Env["EDITOR"] = `"my edit" -c 'set ft=json'`
	f.run("claude-profile", "settings", "work")
	if len(f.execs) != 1 || !slices.Equal(f.execs[0].argv, []string{"my edit", "-c", "set ft=json", want}) {
		t.Errorf("a quoted EDITOR: %+v", f.execs)
	}
	f.execs = nil
	f.d.Env["EDITOR"] = `vi "unclosed`
	if code := f.run("claude-profile", "settings", "work"); code == exitOK || len(f.execs) != 0 || !strings.Contains(f.errb.String(), "EDITOR") {
		t.Errorf("an EDITOR with an open quote: exit %d, %+v, %s", code, f.execs, f.errb)
	}
	// VISUAL wins over EDITOR; with neither, the first editor found.
	f.execs = nil
	f.d.Env["VISUAL"] = "vis"
	f.run("claude-profile", "settings", "work")
	if len(f.execs) != 1 || f.execs[0].argv[0] != "vis" {
		t.Errorf("VISUAL: %+v", f.execs)
	}
	f.execs = nil
	delete(f.d.Env, "VISUAL")
	delete(f.d.Env, "EDITOR")
	f.run("claude-profile", "settings", "work")
	if len(f.execs) != 1 || f.execs[0].argv[0] != "sensible-editor" {
		t.Errorf("no EDITOR: %+v", f.execs)
	}
	if code := f.run("claude-profile", "settings", "nope"); code != exitUsage {
		t.Errorf("unknown profile: exit %d", code)
	}
}

func TestResumeCommand(t *testing.T) {
	f, work := sessionWorld(t)
	f.run("claude-profile", "resume", sidPast)
	if len(f.execs) != 1 {
		t.Fatalf("no launch: %s", f.errb)
	}
	e := f.execs[0]
	if got := strings.Join(e.argv, " "); !strings.HasSuffix(got, " -- "+filepath.Join(f.bin, "claude")+" --resume "+sidPast) {
		t.Errorf("argv: %s", got)
	}
	if !slices.Contains(e.env, "CLAUDE_CONFIG_DIR="+work) || !slices.Contains(e.env, "CLAUDE_PROFILE=work") {
		t.Errorf("not launched in the profile that owns the session: %v", e.env)
	}
	if want := filepath.Join(f.root, "src", "past"); !slices.Equal(f.chdirs, []string{want}) {
		t.Errorf("started in %v, want the session's own directory %s", f.chdirs, want)
	}

	// By name.
	f.execs, f.chdirs = nil, nil
	f.run("claude-profile", "resume", "old-one")
	if len(f.execs) != 1 || !slices.Contains(f.execs[0].argv, sidOld) {
		t.Errorf("by name: %+v %s", f.execs, f.errb)
	}

	// In a new tmux window: tmux is given this program again, and the
	// session's directory.
	f.execs, f.chdirs = nil, nil
	f.run("claude-profile", "resume", "--window", "new", sidPast)
	if len(f.execs) != 1 {
		t.Fatalf("no launch: %s", f.errb)
	}
	wantArgv := []string{"tmux", "-S", "/sock", "new-window", "-n", "work", "-c", filepath.Join(f.root, "src", "past"), "--",
		f.d.Self, "run", "--profile", "work", "--", "--resume", sidPast}
	if !slices.Equal(f.execs[0].argv, wantArgv) || len(f.chdirs) != 0 {
		t.Errorf("new window:\n got %v\nwant %v (chdirs %v)", f.execs[0].argv, wantArgv, f.chdirs)
	}

	// Refusals.
	f.execs = nil
	if code := f.run("claude-profile", "resume", sidRun); code != exitFail || !strings.Contains(f.errb.String(), "already running (tmux window main:7)") {
		t.Errorf("a running session: %d %s", code, f.errb)
	}
	if code := f.run("claude-profile", "resume", "ffffffff-0000-4000-8000-00000000000f"); code != exitFail || !strings.Contains(f.errb.String(), "no session") {
		t.Errorf("unknown: %d %s", code, f.errb)
	}
	// A registry entry that names a session with no transcript is nothing
	// to resume.
	f.write(filepath.Join(work, "sessions", "777.json"), `{"pid":777,"sessionId":"eeeeeeee-0000-4000-8000-00000000000e","procStart":"1","name":"ghost"}`, 0o644)
	if code := f.run("claude-profile", "resume", "ghost"); code != exitFail || !strings.Contains(f.errb.String(), "no session") {
		t.Errorf("a name with no transcript: %d %s", code, f.errb)
	}
	for _, bad := range [][]string{{}, {""}, {"--window", "bogus", sidPast}, {"a", "b"}} {
		if code := f.run("claude-profile", append([]string{"resume"}, bad...)...); code != exitUsage {
			t.Errorf("resume %v: exit %d", bad, code)
		}
	}
	if len(f.execs) != 0 {
		t.Errorf("a refused resume launched something: %+v", f.execs)
	}
}

func TestRunWindow(t *testing.T) {
	f, _ := sessionWorld(t)
	f.d.Env["PWD"] = "/somewhere"
	f.run("claude-profile", "run", "--profile", "work", "--window", "new", "--", "--model", "opus")
	want := []string{"tmux", "-S", "/sock", "new-window", "-n", "work", "-c", "/somewhere", "--",
		f.d.Self, "run", "--profile", "work", "--", "--model", "opus"}
	if len(f.execs) != 1 || f.execs[0].path != "/usr/bin/tmux" || !slices.Equal(f.execs[0].argv, want) {
		t.Errorf("new window:\n got %+v\nwant %v", f.execs, want)
	}
	// --window here is a plain launch.
	f.execs = nil
	f.run("claude-profile", "run", "--profile", "work", "--window", "here")
	if len(f.execs) != 1 || f.execs[0].path != "/usr/bin/systemd-run" {
		t.Errorf("here: %+v", f.execs)
	}
	// Outside tmux there is no window to open.
	f.execs = nil
	delete(f.d.Env, "TMUX")
	if code := f.run("claude-profile", "run", "--profile", "work", "--window", "new"); code != exitUsage || len(f.execs) != 0 ||
		!strings.Contains(f.errb.String(), "not inside a tmux session") {
		t.Errorf("outside tmux: %d %s %+v", code, f.errb, f.execs)
	}
	if code := f.run("claude-profile", "run", "--profile", "work", "--window", "bogus"); code != exitUsage {
		t.Errorf("--window bogus: exit %d", code)
	}
}

func TestGotoCommand(t *testing.T) {
	f, _ := sessionWorld(t)
	tmuxRuns := func() []string {
		var out []string
		for _, r := range f.runs {
			if r[0] == "tmux" && (slices.Contains(r, "select-window") || slices.Contains(r, "select-pane") || slices.Contains(r, "switch-client")) {
				out = append(out, strings.Join(r[3:], " "))
			}
		}
		return out
	}
	// The running session's window is in the session this runs in.
	for _, arg := range []string{sidRun, "running-one", "500"} {
		f.runs = nil
		if code := f.run("claude-profile", "goto", arg); code != exitOK {
			t.Fatalf("goto %s: exit %d: %s", arg, code, f.errb)
		}
		if got := tmuxRuns(); !slices.Equal(got, []string{"select-window -t main:@3", "select-pane -t %4"}) {
			t.Errorf("goto %s ran %v", arg, got)
		}
	}
	// A suspended session is gone to as well.
	f.runs = nil
	if code := f.run("claude-profile", "goto", sidSusp); code != exitOK || !slices.Equal(tmuxRuns(), []string{"select-window -t main:@8", "select-pane -t %9"}) {
		t.Errorf("suspended: %d %v %s", code, tmuxRuns(), f.errb)
	}
	// From outside tmux it attaches, and is given the terminal.
	delete(f.d.Env, "TMUX")
	f.d.Env["TMUX_TMPDIR"] = filepath.Join(f.root, "nothing")
	f.runs, f.execs = nil, nil
	if code := f.run("claude-profile", "goto", sidRun); code != exitFail || !strings.Contains(f.errb.String(), "not in a tmux window") {
		t.Errorf("with no tmux server found: %d %s", code, f.errb)
	}
	if code := f.run("claude-profile", "goto", sidPast); code != exitFail || !strings.Contains(f.errb.String(), "no running or suspended session") {
		t.Errorf("a past session: %d %s", code, f.errb)
	}
	if code := f.run("claude-profile", "goto"); code != exitUsage {
		t.Errorf("no argument: exit %d", code)
	}
}

func TestPickerRowsAndColours(t *testing.T) {
	f := newFixture(t)
	f.profile("default", "a@example.com")
	f.profile("work", "b@example.com")
	f.profile("out", "")
	f.config(`{"accounts": [{"email": "a@example.com", "color": {"light": "#eb6834", "dark": "#f07a4a", "xterm": 208}}, "pinned@example.com"],
		"profiles": {"work": {"account": "other@example.com"}}}`)
	w, err := load(f.d)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, r := range pickerRows(w) {
		got = append(got, fmt.Sprintf("%d|%s|%s|%s|%d|%s|%v|%v", r.Kind, r.Text, r.Account, r.Profile, r.Xterm, r.Warn, r.Reserved, r.Own))
	}
	// The colours are the ones list --json reports for each account.
	// Claude Desktop's profile is first, in a section of its own, and each
	// account's own profile, named as the account, is first in it: here
	// none is made yet (issue #68).
	xb, xp := w.xterm("b@example.com"), w.xterm("pinned@example.com")
	want := []string{
		fmt.Sprintf("%d|Claude Desktop (~/.claude)|||0||false|false", tui.RowHeading),
		fmt.Sprintf("%d||a@example.com|default|208||true|false", tui.RowProfile),
		fmt.Sprintf("%d|as a@example.com|a@example.com||208||false|false", tui.RowInfo),
		fmt.Sprintf("%d|a@example.com|a@example.com||208||false|false", tui.RowHeading),
		fmt.Sprintf("%d||a@example.com|a@example.com|208||false|true", tui.RowMake),
		fmt.Sprintf("%d||a@example.com||208||false|false", tui.RowNew),
		fmt.Sprintf("%d|b@example.com|b@example.com||%d||false|false", tui.RowHeading, xb),
		fmt.Sprintf("%d||b@example.com|b@example.com|%d||false|true", tui.RowMake, xb),
		fmt.Sprintf("%d||b@example.com|work|%d|expected other@example.com|false|false", tui.RowProfile, xb),
		fmt.Sprintf("%d||b@example.com||%d||false|false", tui.RowNew, xb),
		fmt.Sprintf("%d|pinned@example.com|pinned@example.com||%d||false|false", tui.RowHeading, xp),
		fmt.Sprintf("%d||pinned@example.com|pinned@example.com|%d||false|true", tui.RowMake, xp),
		fmt.Sprintf("%d||pinned@example.com||%d||false|false", tui.RowNew, xp),
		fmt.Sprintf("%d|not logged in|||0||false|false", tui.RowHeading),
		fmt.Sprintf("%d|||out|0||false|false", tui.RowProfile),
		fmt.Sprintf("%d||||0||false|false", tui.RowNew),
	}
	if !slices.Equal(got, want) {
		t.Errorf("rows:\n got %q\nwant %q", got, want)
	}
	// An account without a configured colour has the reserved one, logged
	// in to or only listed.
	if xb != colour.ReservedXterm || xp != colour.ReservedXterm {
		t.Errorf("colours of accounts without one: %d %d, want %d", xb, xp, colour.ReservedXterm)
	}
	if code := f.run("claude-profile", "list", "--json"); code != exitOK {
		t.Fatal(f.errb)
	}
	var list struct {
		AccountDetails []struct {
			Email string
			Color struct{ Xterm int }
		} `json:"account_details"`
	}
	if err := json.Unmarshal(f.out.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	for _, a := range list.AccountDetails {
		if w.xterm(a.Email) != a.Color.Xterm {
			t.Errorf("%s: the picker uses %d, list --json says %d", a.Email, w.xterm(a.Email), a.Color.Xterm)
		}
	}
}

func TestStateKeepsWhatWasDone(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state", "last.json")
	st := menu.LoadState(path)
	st.Last, st.Window = "profile:a", "new"
	st.Did["profile:a"] = "resume"
	if err := menu.SaveState(path, st); err != nil {
		t.Fatal(err)
	}
	got := menu.LoadState(path)
	if got.Last != "profile:a" || got.Did["profile:a"] != "resume" || got.Window != "new" {
		t.Errorf("state: %+v", got)
	}
	// What an older version wrote still loads.
	if err := os.WriteFile(path, []byte(`{"last":"profile:c"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := menu.LoadState(path); got.Last != "profile:c" || got.Did == nil {
		t.Errorf("old state: %+v", got)
	}
}

func TestSessionsAndShowTextCarryNoControlSequenceFromData(t *testing.T) {
	f, work := sessionWorld(t)
	evil := "\x1b]0;owned\x07\x1b[2J"
	cwd := filepath.Join(f.root, "src", "evil")
	if err := os.MkdirAll(cwd, 0o755); err != nil {
		t.Fatal(err)
	}
	line := func(v map[string]string) string {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return string(b) + "\n"
	}
	id := "eeeeeeee-0000-4000-8000-00000000000e"
	f.write(filepath.Join(work, "projects", sessions.Munge(cwd), id+".jsonl"),
		line(map[string]string{"type": "user", "cwd": cwd})+line(map[string]string{"type": "custom-title", "customTitle": "title" + evil}), 0o644)
	f.write(filepath.Join(work, "skills", "skill"+evil, "SKILL.md"), "x", 0o644)
	if code := f.run("claude-profile", "sessions", "--state", "all"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	if !strings.Contains(f.out.String(), id) || !strings.Contains(f.out.String(), "title") {
		t.Fatalf("the session is not listed:\n%s", f.out)
	}
	if strings.ContainsAny(f.out.String(), "\x1b\x07") {
		t.Errorf("sessions wrote a control character from a title: %q", f.out)
	}
	if code := f.run("claude-profile", "show", "work"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	if !strings.Contains(f.out.String(), "skill") || strings.ContainsAny(f.out.String(), "\x1b\x07") {
		t.Errorf("show wrote a control character from a skill's name, or no skill: %q", f.out)
	}
}

// Reloading starts a second load while the first may still be sending.
// Run under the race detector: the model reads and writes what both send.
func TestPickerLoadsTwiceWithoutARaceAndKeepsTheLaterOne(t *testing.T) {
	f, _ := sessionWorld(t)
	w, err := load(f.d)
	if err != nil {
		t.Fatal(err)
	}
	m := tui.New(pickerRows(w), pickerProfiles(w), "profile:work")
	m.Update(tui.MsgResize{W: 120, H: 30})
	msgs := make(chan any, 4)
	done := make(chan struct{})
	defer close(done)
	first, second := *w, *w
	cancel := make(chan struct{})
	fin1 := loadPicker(f.d, &first, f.d.Env, "work", 0, msgs, done, cancel)
	// Take a few of the first load's messages, then reload as Ctrl-R does.
	for i := 0; i < 3; i++ {
		m.Update(<-msgs)
		m.View()
	}
	close(cancel)
	m.Load++
	fin2 := loadPicker(f.d, &second, f.d.Env, "work", 1, msgs, done, make(chan struct{}))
	for fin1 != nil || fin2 != nil {
		select {
		case msg := <-msgs:
			m.Update(msg)
			m.View()
		case <-fin1:
			fin1 = nil
		case <-fin2:
			fin2 = nil
		case <-time.After(20 * time.Second):
			t.Fatal("the loads did not finish")
		}
	}
	for len(msgs) > 0 {
		m.Update(<-msgs)
	}
	screen := strings.Join(m.View(), "\n")
	if !strings.Contains(screen, "running-one") {
		t.Errorf("the later load's sessions are not shown:\n%s", screen)
	}
}

func TestSplitCommand(t *testing.T) {
	for in, want := range map[string][]string{
		"":                           nil,
		"  vi  ":                     {"vi"},
		"code --wait":                {"code", "--wait"},
		`"/opt/My Editor/bin/ed" -w`: {"/opt/My Editor/bin/ed", "-w"},
		`emacsclient -a '' -t`:       {"emacsclient", "-a", "", "-t"},
		`vim -c 'set ft=json' "+1"`:  {"vim", "-c", "set ft=json", "+1"},
		`/opt/my\ editor/ed`:         {"/opt/my editor/ed"},
		`ed "a \"b\" \\ c\d"`:        {"ed", `a "b" \ c\d`},
		`ed $HOME;rm`:                {"ed", "$HOME;rm"}, // nothing is expanded or run
		"ed \"a\\$b\\`c\"":           {"ed", "a$b`c"},
	} {
		got, err := splitCommand(in)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("splitCommand(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{`vi "unclosed`, `vi 'unclosed`, `vi \`} {
		if got, err := splitCommand(in); err == nil {
			t.Errorf("splitCommand(%q) = %q, want an error", in, got)
		}
	}
}

// What is recorded for a new tmux window (the picker's Tab switch) is
// recorded just before tmux takes over, and not when the window cannot be
// opened.
func TestNewWindowLaunchRemembersOnlyWhenTmuxIsStarted(t *testing.T) {
	f := newFixture(t)
	f.profile("work", "a@example.com")
	remembered := 0
	before := func() { remembered++ }
	// Not in tmux: refused, nothing remembered, nothing run.
	if code := launchInWindow(f.d, "work", "", nil, before); code != exitUsage || remembered != 0 || len(f.execs) != 0 {
		t.Fatalf("outside tmux: exit %d, remembered %d, execs %+v", code, remembered, f.execs)
	}
	f.d.Env["TMUX"] = "/sock,1,0"
	// tmux cannot be found.
	look := f.d.LookPath
	f.d.LookPath = func(name string) (string, error) { return "", errors.New("not found") }
	if code := launchInWindow(f.d, "work", "", nil, before); code == exitOK || remembered != 0 || len(f.execs) != 0 {
		t.Fatalf("no tmux program: exit %d, remembered %d, execs %+v", code, remembered, f.execs)
	}
	f.d.LookPath = look
	launchInWindow(f.d, "work", "", []string{"--resume", "x"}, before)
	if remembered != 1 || len(f.execs) != 1 || f.execs[0].argv[3] != "new-window" {
		t.Fatalf("in tmux: remembered %d, execs %+v", remembered, f.execs)
	}
}

func TestPickerRefusesToResumeASessionThatIsRunningNow(t *testing.T) {
	f, _ := sessionWorld(t)
	w, err := load(f.d)
	if err != nil {
		t.Fatal(err)
	}
	if err := notRunning(f.d, w, sidRun); err == nil || !strings.Contains(err.Error(), "already running") || !strings.Contains(err.Error(), "goto "+sidRun) {
		t.Errorf("a running session: %v", err)
	}
	for _, id := range []string{sidPast, sidSusp} {
		if err := notRunning(f.d, w, id); err != nil {
			t.Errorf("session %s is not running: %v", id, err)
		}
	}
}

// A load that is stopped ends, also while nobody takes what it sends.
func TestPickerLoadEndsWhenStopped(t *testing.T) {
	f, _ := sessionWorld(t)
	w, err := load(f.d)
	if err != nil {
		t.Fatal(err)
	}
	cancel := make(chan struct{})
	fin := loadPicker(f.d, w, f.d.Env, "work", 0, make(chan any), make(chan struct{}), cancel)
	select {
	case <-fin:
		t.Fatal("the load ended with nobody taking its messages: the test checks nothing")
	case <-time.After(200 * time.Millisecond):
	}
	close(cancel)
	select {
	case <-fin:
	case <-time.After(10 * time.Second):
		t.Fatal("the load did not end when stopped")
	}
}

// A tab or a newline in a directory's or a skill's name is not a column
// or a line of the output.
func TestSessionsAndShowKeepEachValueOnItsLine(t *testing.T) {
	f, work := sessionWorld(t)
	cwd := filepath.Join(f.root, "src", "odd")
	if err := os.MkdirAll(cwd, 0o755); err != nil {
		t.Fatal(err)
	}
	id := "eeeeeeee-0000-4000-8000-00000000000f"
	told, _ := json.Marshal(map[string]string{"type": "user", "cwd": cwd + "\nfake\trow"})
	f.write(filepath.Join(work, "projects", sessions.Munge(cwd), id+".jsonl"), string(told)+"\n", 0o644)
	f.write(filepath.Join(work, "skills", "one\ntwo", "SKILL.md"), "x", 0o644)
	if code := f.run("claude-profile", "sessions", "--state", "all"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	rows := 0
	for _, l := range strings.Split(f.out.String(), "\n") {
		if strings.Contains(l, "fake") {
			rows++
			if !strings.Contains(l, id) || !strings.Contains(l, "fake row") {
				t.Errorf("the directory's name broke its row: %q", l)
			}
		}
	}
	if rows != 1 {
		t.Errorf("the session is on %d lines:\n%s", rows, f.out)
	}
	if code := f.run("claude-profile", "show", "work"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	if !strings.Contains(f.out.String(), "  one two\n") {
		t.Errorf("show: the skill's name is not one line:\n%s", f.out)
	}
}

func TestGotoFindsASuspendedSessionByItsName(t *testing.T) {
	f, _ := sessionWorld(t)
	if code := f.run("claude-profile", "goto", "suspended-one"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	var ran []string
	for _, r := range f.runs {
		if r[0] == "tmux" && slices.Contains(r, "select-window") {
			ran = append(ran, strings.Join(r[3:], " "))
		}
	}
	if !slices.Equal(ran, []string{"select-window -t main:@8"}) {
		t.Errorf("ran %v", ran)
	}
	// A past session of that kind of name is neither running nor suspended.
	if code := f.run("claude-profile", "goto", "past-one"); code != exitFail || !strings.Contains(f.errb.String(), "no running or suspended session") {
		t.Errorf("a past session's name: exit %d: %s", code, f.errb)
	}
}

// A session that is running and has written no transcript yet is known
// only from its registry entry: resume says it is running, not that there
// is no such session.
func TestResumeSaysARunningSessionWithoutATranscriptIsRunning(t *testing.T) {
	f, work := sessionWorld(t)
	id := "dddddddd-0000-4000-8000-00000000000d"
	f.process(700, 1, "7", "claude")
	f.write(filepath.Join(work, "sessions", "700.json"), `{"pid":700,"sessionId":"`+id+`","procStart":"7","name":"fresh-one","status":"idle"}`, 0o644)
	for _, arg := range []string{"fresh-one", id} {
		if code := f.run("claude-profile", "resume", arg); code != exitFail || !strings.Contains(f.errb.String(), "already running (PID 700)") {
			t.Errorf("resume %s: exit %d: %s", arg, code, f.errb)
		}
	}
	if len(f.execs) != 0 {
		t.Errorf("something was launched: %+v", f.execs)
	}
}

func TestWithoutResume(t *testing.T) {
	for _, c := range []struct{ in, want []string }{
		{nil, []string{}},
		{[]string{"--model", "opus"}, []string{"--model", "opus"}},
		{[]string{"--resume", "x", "--model", "opus"}, []string{"--model", "opus"}},
		{[]string{"-r", "x"}, []string{}},
		{[]string{"--resume=x", "-c"}, []string{"-c"}},
		{[]string{"--resume", "--model", "opus"}, []string{"--model", "opus"}}, // --resume with no value
		{[]string{"--", "--resume", "x"}, []string{"--", "--resume", "x"}},     // a prompt, not a flag
	} {
		if got := withoutResume(c.in); !slices.Equal(got, c.want) {
			t.Errorf("withoutResume(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestStartWindow(t *testing.T) {
	for _, c := range []struct {
		inTmux            bool
		remembered, asked string
		want              string
	}{
		{true, "", "", ""},
		{true, windowNew, "", windowNew},
		{false, windowNew, "", ""}, // no tmux: nothing to open a window in
		{true, "", windowNew, windowNew},
		{true, windowNew, windowHere, windowHere}, // asked for now wins over remembered
		{false, "", windowNew, ""},
	} {
		if got := startWindow(c.inTmux, c.remembered, c.asked); got != c.want {
			t.Errorf("startWindow(%v, %q, %q) = %q, want %q", c.inTmux, c.remembered, c.asked, got, c.want)
		}
	}
}

// A choice in the picker that starts in a new tmux window: the picker's
// program records where its Tab switch stood, and only that, before tmux
// takes over. The choice itself is recorded by the run in the new window,
// once nothing there can refuse it: the whole path, from the choice to
// the file.
func TestAPickersChoiceInANewWindowIsRemembered(t *testing.T) {
	f, _ := sessionWorld(t)
	// default is reserved for Claude Desktop: work is the first profile
	// to choose. A new session in it.
	f.pickerRun("1n", "claude-profile", "run", "--window", "new")
	if len(f.execs) != 1 || f.execs[0].argv[3] != "new-window" {
		t.Fatalf("no new window: %+v\n%s", f.execs, f.errb)
	}
	st := menu.LoadState(menu.StatePath(f.d.Env, f.home))
	if st.Window != windowNew || st.Last != "" || len(st.Did) != 0 {
		t.Errorf("before the window ran anything: %+v, want only the window", st)
	}
	f.inNewWindow()
	if len(f.execs) != 1 {
		t.Fatalf("the window started nothing: %+v\n%s", f.execs, f.errb)
	}
	st = menu.LoadState(menu.StatePath(f.d.Env, f.home))
	if st.Last != "profile:work" || st.Did["profile:work"] != "new" || st.Window != windowNew {
		t.Errorf("the choice was not remembered: %+v", st)
	}
}

// A choice in the picker that the new window refuses is not where the
// picker starts next; the Tab switch is still remembered.
func TestAPickersChoiceTheNewWindowRefusesIsNotRemembered(t *testing.T) {
	f, _ := sessionWorld(t)
	if err := os.RemoveAll(filepath.Join(f.home, ".claude-tmp")); err != nil {
		t.Fatal(err)
	}
	f.write(filepath.Join(f.home, ".claude-tmp"), "in the way\n", 0o644)
	f.pickerRun("1n", "claude-profile", "run", "--window", "new")
	if code := f.inNewWindow(); code == exitOK || len(f.execs) != 0 {
		t.Errorf("the window: exit %d, execs %+v", code, f.execs)
	}
	st := menu.LoadState(menu.StatePath(f.d.Env, f.home))
	if st.Last != "" || len(st.Did) != 0 || st.Window != windowNew {
		t.Errorf("last.json = %+v, want only the window", st)
	}
}

// "+ new profile" under an account config.json names in a form that is no
// email address still works: only new's own --account is checked.
func TestCreateProfileUnderAnAccountThatIsNoEmail(t *testing.T) {
	f := newFixture(t)
	f.profile("default", "a@example.com")
	w, err := load(f.d)
	if err != nil {
		t.Fatal(err)
	}
	f.d.Run = func(argv, env []string, stdin io.Reader, stdout, stderr io.Writer) error {
		return errors.New("login stopped here")
	}
	err = createProfile(f.d, w, "fresh", "work", "clean")
	if err == nil || strings.Contains(err.Error(), "not an email address") || !strings.Contains(err.Error(), "login") {
		t.Errorf("err = %v, want the login's own failure", err)
	}
}

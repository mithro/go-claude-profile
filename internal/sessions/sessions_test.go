package sessions

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mithro/go-claude-profile/internal/profile"
	"github.com/mithro/go-claude-profile/internal/tmux"
)

const (
	idA = "aaaaaaaa-0000-4000-8000-000000000001"
	idB = "bbbbbbbb-0000-4000-8000-000000000002"
	idC = "cccccccc-0000-4000-8000-000000000003"
	idD = "dddddddd-0000-4000-8000-000000000004"
)

type world struct {
	t        *testing.T
	root     string
	proc     string
	profiles []profile.Profile
}

func newWorld(t *testing.T, names ...string) *world {
	t.Helper()
	root := t.TempDir()
	w := &world{t: t, root: root, proc: filepath.Join(root, "proc")}
	for _, n := range names {
		dir := filepath.Join(root, "home", ".claude-"+n)
		if err := os.MkdirAll(filepath.Join(dir, "sessions"), 0o755); err != nil {
			t.Fatal(err)
		}
		w.profiles = append(w.profiles, profile.Profile{Name: n, Dir: dir})
	}
	return w
}

func (w *world) write(path, body string) {
	w.t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		w.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		w.t.Fatal(err)
	}
}

// process makes /proc/<pid> with a parent, a start time and a command line.
func (w *world) process(pid, ppid int, start, cmdline string) {
	dir := filepath.Join(w.proc, fmt.Sprint(pid))
	// Field 2 holds spaces and a ")" to check the fields are counted from
	// the last one.
	stat := fmt.Sprintf("%d (a b) c) S %d", pid, ppid)
	for i := 5; i <= 21; i++ {
		stat += " 0"
	}
	w.write(filepath.Join(dir, "stat"), stat+" "+start+" 0 0\n")
	w.write(filepath.Join(dir, "cmdline"), strings.ReplaceAll(cmdline, " ", "\x00")+"\x00")
}

func (w *world) dir(name string) string {
	for _, p := range w.profiles {
		if p.Name == name {
			return p.Dir
		}
	}
	w.t.Fatalf("no profile %s", name)
	return ""
}

func (w *world) registry(profileName string, pid int, body string) {
	w.write(filepath.Join(w.dir(profileName), "sessions", fmt.Sprintf("%d.json", pid)), body)
}

// transcript writes a session's transcript in the project directory for cwd.
func (w *world) transcript(profileName, id, cwd, title string, mod time.Time) string {
	path := filepath.Join(w.dir(profileName), "projects", Munge(cwd), id+".jsonl")
	w.write(path, fmt.Sprintf(`{"type":"user","cwd":"%s"}`+"\n"+`{"type":"custom-title","customTitle":"%s"}`+"\n", cwd, title))
	if err := os.Chtimes(path, mod, mod); err != nil {
		w.t.Fatal(err)
	}
	return path
}

func TestLiveChecksTheProcessStartTime(t *testing.T) {
	w := newWorld(t, "one", "two")
	w.process(50, 1, "1", "bash") // the pane the first session runs in
	w.process(100, 50, "555", "claude")
	w.process(101, 1, "777", "claude")
	w.process(102, 1, "888", "claude")
	w.registry("one", 100, `{"pid":100,"sessionId":"`+idA+`","cwd":"/src/a","procStart":"555","version":"2.1.337",
		"status":"busy","name":"alpha","tmux":"main:@3.%4","statusUpdatedAt":1700000000000,"startedAt":1690000000000,
		"bridgeSessionId":"session_x","entrypoint":"cli"}`)
	// The PID was reused by a process that started later: not this session.
	w.registry("one", 101, `{"pid":101,"sessionId":"`+idB+`","procStart":"556","status":"idle"}`)
	// procStart written as a number, as older versions did.
	w.registry("two", 102, `{"pid":102,"sessionId":"`+idC+`","procStart":888,"status":"idle"}`)
	// No such process.
	w.registry("two", 103, `{"pid":103,"sessionId":"`+idD+`","procStart":"1","status":"idle"}`)
	// Not a registry entry at all.
	w.registry("two", 104, `not json`)
	w.write(filepath.Join(w.dir("two"), "sessions", "102.abc.key"), "secret")

	panes := []tmux.Pane{{Socket: "/s", Session: "main", WindowID: "@3", WindowIndex: "7", WindowName: "work", PaneID: "%4", PID: 50}}
	got := Live(w.profiles, w.proc, panes)
	if len(got) != 2 {
		t.Fatalf("got %d live sessions, want 2: %+v", len(got), got)
	}
	a := got[0]
	if a.Profile != "one" || a.ID != idA || a.State != Running || a.Status != "busy" || a.Label != "alpha" ||
		a.Version != "2.1.337" || a.PID != 100 || a.Remote != "session_x" || a.Cwd != "/src/a" {
		t.Errorf("first: %+v", a)
	}
	if a.Tmux == nil || a.Tmux.WindowIndex != "7" || a.TmuxRef != "main:@3.%4" {
		t.Errorf("tmux: %+v %q", a.Tmux, a.TmuxRef)
	}
	if !a.StatusAt.Equal(time.UnixMilli(1700000000000)) || !a.StartedAt.Equal(time.UnixMilli(1690000000000)) {
		t.Errorf("times: %v %v", a.StatusAt, a.StartedAt)
	}
	if got[1].Profile != "two" || got[1].ID != idC || got[1].Tmux != nil {
		t.Errorf("second: %+v", got[1])
	}
}

func TestPlaceholderSession(t *testing.T) {
	yes := []string{
		"/home/u/bin/claude-resume " + idA,
		"claude-resume " + idA + " --saved-output /x/y.txt",
		"/usr/bin/go-tmux-saver claude-resume " + idA + " --no-saved",
		"python3 /home/u/rcfiles/bin/claude-resume " + idA,
		"claude-teleport placeholder --resume " + idA + " --now",
		"claude-teleport placeholder --from host --resume " + idA,
	}
	for _, c := range yes {
		if id, ok := PlaceholderSession(c); !ok || id != idA {
			t.Errorf("%q: got %q, %v", c, id, ok)
		}
	}
	no := []string{
		"claude --resume " + idA, // that is Claude itself, running
		"claude-resume",
		"claude-resume not-a-uuid",
		"myclaude-resume " + idA,
		"claude-resume " + idA + "x",
		"vim claude-resume.txt",
	}
	for _, c := range no {
		if id, ok := PlaceholderSession(c); ok {
			t.Errorf("%q: matched %q", c, id)
		}
	}
}

func TestScanFindsSuspendedSessionsAndTheirProfile(t *testing.T) {
	w := newWorld(t, "one", "two")
	now := time.Now()
	w.transcript("two", idB, "/src/b", "beta", now.Add(-time.Hour))
	// A pane: shell 200 → placeholder 201 for idB.
	w.process(200, 1, "1", "bash")
	w.process(201, 200, "2", "/usr/bin/go-tmux-saver claude-resume "+idB)
	// A pane whose placeholder's session is running elsewhere: not suspended.
	w.process(210, 1, "1", "bash")
	w.process(211, 210, "2", "claude-resume "+idA)
	w.process(300, 1, "9", "claude")
	w.registry("one", 300, `{"pid":300,"sessionId":"`+idA+`","procStart":"9","status":"idle"}`)
	// A placeholder for a session no profile has.
	w.process(220, 1, "1", "bash")
	w.process(221, 220, "2", "claude-resume "+idD)
	// A placeholder that is not under any pane is not found.
	w.process(400, 1, "1", "claude-resume "+idC)

	panes := []tmux.Pane{
		{Socket: "/s", Session: "main", WindowID: "@1", WindowIndex: "1", PaneID: "%1", PID: 200},
		{Socket: "/s", Session: "main", WindowID: "@2", WindowIndex: "2", PaneID: "%2", PID: 210},
		{Socket: "/s", Session: "main", WindowID: "@3", WindowIndex: "3", PaneID: "%3", PID: 220},
		// The same pane listed again for a grouped session.
		{Socket: "/s", Session: "other", WindowID: "@1", WindowIndex: "1", PaneID: "%1", PID: 200},
	}
	snap := Scan(w.profiles, w.proc, panes)
	if len(snap.Live) != 1 || len(snap.Suspended) != 2 {
		t.Fatalf("live %d, suspended %d: %+v", len(snap.Live), len(snap.Suspended), snap)
	}
	b := snap.Suspended[0]
	if b.ID != idB || b.Profile != "two" || b.State != Suspended || b.Tmux == nil || b.Tmux.WindowIndex != "1" || b.Tmux.Session != "main" {
		t.Errorf("suspended: %+v", b)
	}
	if b.Transcript == "" {
		t.Error("the suspended session's transcript was not found")
	}
	if d := snap.Suspended[1]; d.ID != idD || d.Profile != "" {
		t.Errorf("orphan: %+v", d)
	}
	if c := snap.Count("two", ""); c.Suspended != 1 || c.Running != 0 {
		t.Errorf("counts for two: %+v", c)
	}
	if c := snap.Count("one", "9.9.9"); c.Running != 1 || c.Outdated != 0 {
		t.Errorf("counts for one (version unknown is not outdated): %+v", c)
	}
	waiting := Snapshot{Live: []Session{{Profile: "one", Status: "waiting"}, {Profile: "one", Status: "busy"}, {Profile: "two", Status: "waiting"}}}
	if c := waiting.Count("one", ""); c.Running != 2 || c.Waiting != 1 || c.Busy != 1 {
		t.Errorf("counts of waiting: %+v", c)
	}
}

func TestListOrder(t *testing.T) {
	w := newWorld(t, "one")
	now := time.Now()
	w.transcript("one", idA, "/src/a", "idle one", now.Add(-10*time.Minute))
	w.transcript("one", idB, "/src/b", "busy one", now.Add(-20*time.Minute))
	w.transcript("one", idC, "/src/c", "suspended one", now.Add(-30*time.Minute))
	w.transcript("one", idD, "/src/d", "past one", now.Add(-time.Minute))
	snap := Snapshot{
		Live: []Session{
			{Profile: "one", ID: idA, State: Running, Status: "idle", StatusAt: now},
			{Profile: "one", ID: idB, State: Running, Status: "busy", StatusAt: now.Add(-time.Hour)},
		},
		Suspended: []Session{{Profile: "one", ID: idC, State: Suspended}},
	}
	got, err := List(w.profiles, "one", snap)
	if err != nil {
		t.Fatal(err)
	}
	var order []string
	for _, s := range got {
		order = append(order, s.ID+" "+s.State)
	}
	want := []string{idB + " running", idA + " running", idC + " suspended", idD + " past"}
	if strings.Join(order, ",") != strings.Join(want, ",") {
		t.Errorf("order:\n got %v\nwant %v", order, want)
	}
	for _, s := range got {
		if s.Transcript == "" || s.ModTime.IsZero() {
			t.Errorf("%s has no transcript attached", s.ID)
		}
	}
	Describe(&got[3])
	if got[3].Label != "past one" || got[3].Cwd != "/src/d" {
		t.Errorf("Describe: %+v", got[3])
	}
}

func TestFresh(t *testing.T) {
	now := time.Now()
	cases := []struct {
		s    Session
		want bool
	}{
		{Session{State: Running, Status: "busy", StatusAt: now.Add(-time.Hour)}, true},
		{Session{State: Running, Status: "idle", StatusAt: now.Add(-time.Minute)}, true},
		{Session{State: Running, Status: "idle", StatusAt: now.Add(-time.Hour)}, false},
		{Session{State: Running, Status: "idle"}, false},
		{Session{State: Past, ModTime: now}, false},
	}
	for i, c := range cases {
		if got := c.s.Fresh(now); got != c.want {
			t.Errorf("case %d: Fresh = %v", i, got)
		}
	}
}

func TestLaunchDir(t *testing.T) {
	w := newWorld(t, "one")
	real := filepath.Join(w.root, "work.dir")
	if err := os.MkdirAll(real, 0o755); err != nil {
		t.Fatal(err)
	}
	path := w.transcript("one", idA, real, "x", time.Now())
	// The registry's cwd is a subdirectory the session moved to: the
	// transcript's own directory is the one that fits the project.
	if got := LaunchDir(Session{Transcript: path, Cwd: filepath.Join(real, "sub")}); got != real {
		t.Errorf("LaunchDir = %q, want %q", got, real)
	}
	gone := w.transcript("one", idB, filepath.Join(w.root, "deleted"), "x", time.Now())
	if got := LaunchDir(Session{Transcript: gone}); got != "" {
		t.Errorf("LaunchDir for a directory that no longer exists = %q", got)
	}
	if got := Munge("/home/u/a.b/c"); got != "-home-u-a-b-c" {
		t.Errorf("Munge = %q", got)
	}
}

// The expected names here are written out, not made with Munge, so the
// test does not agree with the code by construction. They follow Claude
// Code's own rule: every character but an ASCII letter or digit is "-".
func TestMungeIsClaudeCodesProjectName(t *testing.T) {
	for dir, want := range map[string]string{
		"/home/u/a.b/c":        "-home-u-a-b-c",
		"/home/u/my_project":   "-home-u-my-project",
		"/home/u/two words":    "-home-u-two-words",
		"/home/u/a+b@c~d":      "-home-u-a-b-c-d",
		"/home/u/.worktrees/x": "-home-u--worktrees-x",
		"/home/u/café":         "-home-u-caf-",
		"/home/u/😀":            "-home-u---", // two UTF-16 units
	} {
		if got := Munge(dir); got != want {
			t.Errorf("Munge(%q) = %q, want %q", dir, got, want)
		}
	}
}

func TestLaunchDirOfADirectoryWithAnUnderscore(t *testing.T) {
	w := newWorld(t, "one")
	real := filepath.Join(w.root, "my_project v2")
	if err := os.MkdirAll(real, 0o755); err != nil {
		t.Fatal(err)
	}
	project := strings.NewReplacer("/", "-", "_", "-", " ", "-", ".", "-").Replace(real)
	path := filepath.Join(w.dir("one"), "projects", project, idA+".jsonl")
	w.write(path, fmt.Sprintf(`{"type":"user","cwd":"%s"}`+"\n", real))
	if got := LaunchDir(Session{Transcript: path}); got != real {
		t.Errorf("LaunchDir = %q, want %q", got, real)
	}
}

// A long path's project name is cut at 200 characters and given a hash
// this program cannot make: the part before the hash decides.
func TestProjectIsForALongPath(t *testing.T) {
	dir := "/home/u/" + strings.Repeat("a", 250)
	cut := "-home-u-" + strings.Repeat("a", 192)
	if !projectIs(cut+"-1x2y3z", dir) {
		t.Error("a long path does not fit its cut and hashed project name")
	}
	if projectIs(cut, dir) || projectIs("-home-u-"+strings.Repeat("b", 192)+"-1x2y3z", dir) {
		t.Error("a long path fits a project name that is not its own")
	}
	if projectIs("-home-u-ab-extra", "/home/u/ab") {
		t.Error("a short path fits a longer project name")
	}
}

// Two tmux servers both have a window @3 with a pane %5. The session's
// tmux session was renamed after Claude started, so only the processes
// say which server's pane it is in.
func TestLiveFindsTheRenamedSessionsPaneOnTheRightServer(t *testing.T) {
	w := newWorld(t, "one")
	w.process(10, 1, "1", "bash") // server A's pane
	w.process(20, 1, "1", "bash") // server B's pane
	w.process(100, 10, "555", "claude")
	w.registry("one", 100, `{"pid":100,"sessionId":"`+idA+`","procStart":"555","tmux":"main:@3.%5"}`)
	panes := []tmux.Pane{
		{Socket: "/B", Session: "other", WindowID: "@3", WindowIndex: "1", PaneID: "%5", PID: 20},
		{Socket: "/A", Session: "renamed", WindowID: "@3", WindowIndex: "2", PaneID: "%5", PID: 10},
	}
	got := Live(w.profiles, w.proc, panes)
	if len(got) != 1 || got[0].Tmux == nil || got[0].Tmux.Socket != "/A" {
		t.Fatalf("got %+v, want the pane on /A", got)
	}
	// Without the pane on A, B's pane of the same IDs is not the session's.
	got = Live(w.profiles, w.proc, panes[:1])
	if len(got) != 1 || got[0].Tmux != nil {
		t.Fatalf("an unrelated server's pane was taken: %+v", got[0].Tmux)
	}
}

// Describe says what kind of label it found: a name that was set, the
// title Claude Code generated, the last prompt, or nothing.
func TestDescribeSaysTheKindOfLabel(t *testing.T) {
	w := newWorld(t, "one")
	now := time.Now()
	record := func(id, line string) string {
		path := filepath.Join(w.dir("one"), "projects", "-src", id+".jsonl")
		w.write(path, line+"\n")
		return path
	}
	cases := []struct {
		s           Session
		label, kind string
	}{
		{Session{ID: idA, Transcript: w.transcript("one", idA, "/src/a", "named", now)}, "named", "set"},
		{Session{ID: idB, Transcript: record(idB, `{"type":"ai-title","aiTitle":"Fix the login bug"}`)}, "Fix the login bug", "generated"},
		{Session{ID: idC, Transcript: record(idC, `{"type":"last-prompt","lastPrompt":"do it"}`)}, `"do it"`, "prompt"},
		{Session{ID: idD, Transcript: record(idD, `{"type":"user"}`)}, "(untitled)", "none"},
		// A session with no transcript: nothing to call it by.
		{Session{ID: idD}, "", "none"},
		// The registry's name is a name that was set, whatever the transcript says.
		{Session{ID: idB, Label: "runner", LabelKind: "set", Transcript: record(idB, `{"type":"ai-title","aiTitle":"Fix the login bug"}`)}, "runner", "set"},
	}
	for _, c := range cases {
		Describe(&c.s)
		if c.s.Label != c.label || c.s.LabelKind != c.kind {
			t.Errorf("%s: label %q kind %q, want %q %q", c.s.ID, c.s.Label, c.s.LabelKind, c.label, c.kind)
		}
	}
	// Live: a registry entry with a name has a name that was set.
	w.process(100, 1, "555", "claude")
	w.registry("one", 100, `{"pid":100,"sessionId":"`+idA+`","procStart":"555","name":"alpha"}`)
	w.process(101, 1, "556", "claude")
	w.registry("one", 101, `{"pid":101,"sessionId":"`+idB+`","procStart":"556"}`)
	for _, s := range Live(w.profiles, w.proc, nil) {
		if want := map[string]string{idA: "set", idB: ""}[s.ID]; s.LabelKind != want {
			t.Errorf("live %s: kind %q, want %q", s.ID, s.LabelKind, want)
		}
	}
}

// The session's own tmux server is not among those listed. Another server
// has a tmux session of the same name with a window @3 and a pane %5: it
// is not where the session is, and going there would be going to someone
// else's pane.
func TestLiveTakesNoPaneOfTheSameNameOnAnotherServer(t *testing.T) {
	w := newWorld(t, "one")
	w.process(20, 1, "1", "bash") // the other server's pane
	w.process(100, 1, "555", "claude")
	w.registry("one", 100, `{"pid":100,"sessionId":"`+idA+`","procStart":"555","tmux":"main:@3.%5"}`)
	panes := []tmux.Pane{{Socket: "/B", Session: "main", WindowID: "@3", WindowIndex: "1", PaneID: "%5", PID: 20}}
	got := Live(w.profiles, w.proc, panes)
	if len(got) != 1 || got[0].Tmux != nil || got[0].TmuxRef != "main:@3.%5" {
		t.Fatalf("got %+v (tmux %+v), want the session with no pane and its own record of one", got, got[0].Tmux)
	}
}

package monitor

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mithro/go-claude-profile/internal/chrome/state"
	"github.com/mithro/go-claude-profile/internal/chromeproc"
	"github.com/mithro/go-claude-profile/internal/profile"
	"github.com/mithro/go-claude-profile/internal/sessions"
	"github.com/mithro/go-claude-profile/internal/term"
	"github.com/mithro/go-claude-profile/internal/tmux"
)

const (
	sidA = "aaaaaaaa-0000-4000-8000-000000000001"
	sidB = "bbbbbbbb-0000-4000-8000-000000000002"
	sidC = "cccccccc-0000-4000-8000-000000000003"
)

// world is a fake /proc, cgroup tree and home.
type world struct {
	t                  *testing.T
	root, proc, cgroup string
	work               profile.Profile
	base               string // the cgroup path of the user's claude.slice
	m                  *Monitor
}

func newWorld(t *testing.T) *world {
	root := t.TempDir()
	w := &world{t: t, root: root, proc: filepath.Join(root, "proc"), cgroup: filepath.Join(root, "cgroup"),
		base: "/user.slice/user-1000.slice/user@1000.service/claude.slice"}
	w.work = profile.Profile{Name: "work", Dir: filepath.Join(root, "home", ".claude-work"), Account: "w@example.com"}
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

// process makes a process: its parent, CPU ticks, threads and resident
// pages, and the cgroup it is in.
func (w *world) process(pid, ppid int, ticks, threads, rss int, cgroup string) {
	// The ticks are given as user and system time, half each.
	stat := fmt.Sprintf("%d (cl aude) x) S %d 0 0 0 0 0 0 0 0 0 %d %d 0 0 0 0 %d 0 77 0 %d 0\n", pid, ppid, ticks-ticks/2, ticks/2, threads, rss)
	w.write(filepath.Join(w.proc, fmt.Sprint(pid), "stat"), stat)
	w.write(filepath.Join(w.proc, fmt.Sprint(pid), "cgroup"), "0::"+cgroup+"\n")
}

// cg writes a cgroup directory's files.
func (w *world) cg(path string, files map[string]string) {
	for name, body := range files {
		w.write(filepath.Join(w.cgroup, path, name), body+"\n")
	}
}

func (w *world) scope(name string) string { return w.base + "/claude-work.slice/" + name }

func (w *world) transcript(id string) string {
	return filepath.Join(w.work.Dir, "projects", "-src", id+".jsonl")
}

func (w *world) take(m *Monitor, at time.Time, live ...sessions.Session) Snapshot {
	return m.Take(Input{Profiles: []profile.Profile{w.work}, Live: live, ProcRoot: w.proc, CgroupRoot: w.cgroup, UID: 1000, Now: at})
}

func live(id string, pid int) sessions.Session {
	return sessions.Session{Profile: "work", ID: id, State: sessions.Running, PID: pid, Status: "busy"}
}

func assistant(id, model string, in, out, read, made int) string {
	return fmt.Sprintf(`{"type":"assistant","message":{"id":%q,"model":%q,"content":[],"usage":{"input_tokens":%d,"output_tokens":%d,"cache_read_input_tokens":%d,"cache_creation_input_tokens":%d}}}`+"\n",
		id, model, in, out, read, made)
}

var t0 = time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)

// A session in a scope of its own: the numbers are the cgroup's, the
// limits the kernel's, and a rate comes with the second reading.
func TestSessionInItsOwnScope(t *testing.T) {
	w := newWorld(t)
	scope := w.scope("run-p500-i1.scope")
	w.process(500, 1, 0, 1, 0, scope)
	w.process(501, 500, 0, 1, 0, scope)
	w.process(502, 501, 0, 1, 0, scope)
	files := map[string]string{
		"cpu.stat": "usage_usec 1000000\nuser_usec 1", "memory.current": "1048576", "memory.peak": "2097152",
		"memory.swap.current": "4096", "pids.current": "53", "cgroup.procs": "500\n501\n502",
		"memory.events": "low 0\noom_kill 2", "memory.high": "6442450944", "memory.max": "8589934592",
		"memory.swap.max": "max", "pids.max": "4096", "cpu.max": "200000 100000",
	}
	w.cg(scope, files)
	w.cg(w.base+"/claude-work.slice", map[string]string{"cpu.stat": "usage_usec 5000000", "memory.current": "3145728",
		"memory.max": "max", "pids.current": "60", "pids.max": "max"})
	m := New()
	snap := w.take(m, t0, live(sidA, 500))
	if len(snap.Sessions) != 1 {
		t.Fatalf("sessions: %+v", snap.Sessions)
	}
	s := snap.Sessions[0]
	if s.Scope != "run-p500-i1.scope" || !s.Limited || s.SharedWith != 0 || s.UsageFrom != FromScope || s.Account != "w@example.com" {
		t.Errorf("session: %+v", s)
	}
	if s.CPUUsec != 1000000 || s.CPUPercent != nil || s.MemoryBytes != 1<<20 || s.MemoryPeakBytes != 2<<20 || s.SwapBytes != 4096 ||
		s.Tasks != 53 || s.Procs != 3 || s.OOMKills != 2 {
		t.Errorf("usage: %+v", s.Usage)
	}
	l := s.Limits
	if l.MemoryHighBytes == nil || *l.MemoryHighBytes != 6<<30 || l.MemoryMaxBytes == nil || *l.MemoryMaxBytes != 8<<30 ||
		l.SwapMaxBytes != nil || l.TasksMax == nil || *l.TasksMax != 4096 || l.CPUQuotaPercent == nil || *l.CPUQuotaPercent != 200 {
		t.Errorf("limits: %+v", l)
	}
	// As systemctl set-property takes them, for the limits form.
	if got, want := l.Props(), map[string]string{"MemoryHigh": "6G", "MemoryMax": "8G", "MemorySwapMax": "infinity",
		"CPUQuota": "200%", "TasksMax": "4096"}; !maps.Equal(got, want) {
		t.Errorf("props %v, want %v", got, want)
	}
	if len(snap.Profiles) != 1 {
		t.Fatalf("profiles: %+v", snap.Profiles)
	}
	p := snap.Profiles[0]
	if !p.Present || p.Unit != "claude-work.slice" || p.Sessions != 1 || p.MemoryBytes != 3<<20 || p.Limits.MemoryMaxBytes != nil || p.Limits.TasksMax != nil {
		t.Errorf("slice: %+v", p)
	}
	// Two seconds on, one more CPU second: half a CPU. The slice has
	// used three more: one and a half.
	files["cpu.stat"] = "usage_usec 2000000"
	w.cg(scope, files)
	w.cg(w.base+"/claude-work.slice", map[string]string{"cpu.stat": "usage_usec 8000000"})
	next := w.take(m, t0.Add(2*time.Second), live(sidA, 500))
	s = next.Sessions[0]
	if s.CPUPercent == nil || *s.CPUPercent != 50 {
		t.Errorf("cpu_percent = %v, want 50", s.CPUPercent)
	}
	if p := next.Profiles[0]; p.CPUPercent == nil || *p.CPUPercent != 150 {
		t.Errorf("the slice's cpu_percent = %v, want 150", p.CPUPercent)
	}
	// CPU time that went down gives no rate.
	files["cpu.stat"] = "usage_usec 10"
	w.cg(scope, files)
	if s = w.take(m, t0.Add(4*time.Second), live(sidA, 500)).Sessions[0]; s.CPUPercent != nil {
		t.Errorf("cpu_percent = %v after the count went down", *s.CPUPercent)
	}
}

// A claude-profile scope that a process above the session is in (a tmux
// server started from another Claude, whose panes are in that Claude's
// scope) is not the session's own: its numbers are its processes', and
// that process is said. A process forked in the scope after the walk of
// /proc, or one its tree left behind and pid 1 adopted, is no ancestor:
// the scope is still its own, from one reading to the next.
func TestScopeOwnUnlessStartedInsideIt(t *testing.T) {
	w := newWorld(t)
	scope := w.scope("run-p400-i1.scope")
	w.process(400, 1, 0, 1, 0, scope)     // the Claude the scope was made for, not a session here
	w.process(410, 400, 0, 1, 0, scope)   // a tmux server it started
	w.process(500, 410, 100, 2, 0, scope) // a session in one of its panes
	w.process(501, 500, 0, 1, 0, scope)
	files := map[string]string{"cgroup.procs": "400\n410\n500\n501", "cpu.stat": "usage_usec 99000000",
		"memory.current": "999999", "memory.max": "8589934592", "memory.events": "oom_kill 3"}
	w.cg(scope, files)
	s := w.take(New(), t0, live(sidA, 500)).Sessions[0]
	if !s.Limited || s.SharedWith != 0 || s.OwnScope || s.Inside != 410 || s.InsideComm != "cl aude) x" {
		t.Errorf("an ancestor in the scope: %+v", s)
	}
	if s.UsageFrom != FromProcesses || s.CPUUsec != 1000000 || s.Procs != 2 || s.OOMKills != 3 || s.Limits.MemoryMaxBytes == nil {
		t.Errorf("usage: %+v", s)
	}
	// Its own scope: a process forked since /proc was walked (in
	// cgroup.procs, not in /proc), and an orphan of its tree adopted by
	// pid 1, are both in it, and it is still its own.
	w.process(500, 1, 100, 2, 0, scope)
	w.process(503, 1, 0, 1, 0, scope) // nohup … &: its parent has gone
	files["cgroup.procs"] = "500\n501\n502\n503"
	w.cg(scope, files)
	m := New()
	for i := range 2 {
		s := w.take(m, t0.Add(time.Duration(i)*time.Second), live(sidA, 500)).Sessions[0]
		if !s.OwnScope || s.Inside != 0 || s.UsageFrom != FromScope || s.CPUUsec != 99000000 {
			t.Errorf("reading %d, own scope with a fork and an orphan: %+v", i, s)
		}
	}
}

// A Claude the session runs for itself (claude -p from a hook, a plugin or
// a tool: its entrypoint is sdk-…) is one of the scope's processes, not
// another session that shares it, also once its parent has gone. The helper
// does not own the scope, and scope_shared_with counts it as before.
func TestScopeOwnWithAHelperClaudeInIt(t *testing.T) {
	for _, c := range []struct {
		parent     int
		entrypoint string
	}{{500, "sdk-cli"}, {1, "sdk-cli"}, {1, "sdk-ts"}, {1, "sdk-py"}} {
		w := newWorld(t)
		scope := w.scope("run-p500-i1.scope")
		w.process(500, 1, 100, 2, 0, scope)
		w.process(510, c.parent, 0, 1, 0, scope)
		w.cg(scope, map[string]string{"cgroup.procs": "500\n510", "cpu.stat": "usage_usec 99000000",
			"memory.current": "999999", "memory.max": "8589934592"})
		a, b := live(sidA, 500), live(sidB, 510)
		a.Entrypoint, b.Entrypoint = "cli", c.entrypoint
		got := w.take(New(), t0, a, b).Sessions
		by := map[string]Session{got[0].ID: got[0], got[1].ID: got[1]}
		if s := by[sidA]; !s.OwnScope || s.Counted || s.SharedWith != 1 || s.Sharers != 0 || s.UsageFrom != FromScope || s.CPUUsec != 99000000 {
			t.Errorf("helper %+v, the session: %+v", c, s)
		}
		if s := by[sidB]; s.OwnScope || !s.Counted || s.SharedWith != 1 || s.Sharers != 1 || s.UsageFrom != FromProcesses {
			t.Errorf("helper %+v, the helper: %+v", c, s)
		}
		// Two sessions a person drives, or two helpers with no such session,
		// do share it.
		for _, e := range []string{"cli", "sdk-cli", ""} {
			a.Entrypoint, b.Entrypoint = e, e
			for _, s := range w.take(New(), t0, a, b).Sessions {
				if s.OwnScope || s.Counted || s.Sharers != 1 {
					t.Errorf("both %q: %+v", e, s)
				}
			}
		}
	}
}

// A session with no scope of its own is its processes added up, another
// session's processes left out; two sessions in one scope are each their
// own processes, under the scope's limits.
func TestSessionsWithoutAScopeOfTheirOwn(t *testing.T) {
	w := newWorld(t)
	desktop := "/user.slice/user-1000.slice/user@1000.service/app.slice/app-claude.scope"
	w.process(600, 1, 100, 4, 10, desktop) // 1 CPU second
	w.process(601, 600, 50, 2, 5, desktop)
	w.process(602, 601, 0, 1, 1, desktop)
	// 700 was started from inside 600's tree, in a claude-profile scope
	// that it shares with 800.
	shared := w.scope("run-p700-i1.scope")
	w.process(700, 601, 1000, 7, 100, shared)
	w.process(701, 700, 0, 1, 0, shared)
	w.process(800, 1, 0, 3, 0, shared)
	w.cg(shared, map[string]string{"cpu.stat": "usage_usec 99", "memory.current": "999", "memory.max": "8589934592",
		"memory.events": "oom_kill 1", "pids.max": "4096"})
	m := New()
	snap := w.take(m, t0, live(sidA, 600), live(sidB, 700), live(sidC, 800))
	by := map[string]Session{}
	for _, s := range snap.Sessions {
		by[s.ID] = s
	}
	page := int64(os.Getpagesize())
	a := by[sidA]
	if a.Limited || a.Scope != "app-claude.scope" || a.UsageFrom != FromProcesses || a.CPUUsec != 1500000 || a.Tasks != 7 || a.Procs != 3 ||
		a.MemoryBytes != 16*page || a.Limits.MemoryMaxBytes != nil {
		t.Errorf("outside any limit: %+v", a)
	}
	// No transcript and no name: nothing to call it by.
	if a.LabelKind != "none" || a.Label != "" {
		t.Errorf("label %q of kind %q", a.Label, a.LabelKind)
	}
	b := by[sidB]
	if !b.Limited || b.SharedWith != 1 || b.UsageFrom != FromProcesses || b.CPUUsec != 10000000 || b.Procs != 2 || b.Tasks != 8 ||
		b.Limits.MemoryMaxBytes == nil || b.OOMKills != 1 {
		t.Errorf("in a shared scope: %+v", b)
	}
	if c := by[sidC]; c.SharedWith != 1 || c.Procs != 1 || c.Tasks != 3 {
		t.Errorf("the other in the shared scope: %+v", c)
	}
	// A rate for processes too.
	w.process(600, 1, 200, 4, 10, desktop)
	for _, s := range w.take(m, t0.Add(time.Second), live(sidA, 600), live(sidB, 700), live(sidC, 800)).Sessions {
		if s.ID == sidA && (s.CPUPercent == nil || *s.CPUPercent != 100) {
			t.Errorf("cpu_percent = %v, want 100", s.CPUPercent)
		}
	}
	if p := snap.Profiles[0]; !p.Present || p.Sessions != 3 {
		t.Errorf("slice: %+v", p)
	}
	// A profile with no slice at all.
	other := profile.Profile{Name: "other", Dir: filepath.Join(w.root, "home", ".claude-other")}
	in := Input{Profiles: []profile.Profile{other}, ProcRoot: w.proc, CgroupRoot: w.cgroup, UID: 1000, Now: t0}
	if p := New().Take(in).Profiles[0]; p.Present || p.Unit != "claude-other.slice" {
		t.Errorf("no slice: %+v", p)
	}
}

// Tokens are counted once for each message, whatever has been added since
// the last reading is read and no more, and sub-agents are counted.
func TestTokensModelAndSubagents(t *testing.T) {
	w := newWorld(t)
	w.process(500, 1, 0, 1, 0, "/elsewhere")
	path := w.transcript(sidA)
	body := `{"type":"user","cwd":"/src","message":{"content":"the \"usage\":{ of words"}}` + "\n" +
		assistant("m1", "claude-opus-5-5", 10, 1, 100, 5) +
		assistant("m1", "claude-opus-5-5", 10, 40, 100, 5) + // the same message, further on
		`{"type":"user","toolUseResult":{"usage":{"output_tokens":999999}},"note":"\"type\":\"assistant\""}` + "\n" +
		assistant("m2", "claude-fable-5-2-20261101", 20, 7, 300, 0) +
		assistant("m3", "<synthetic>", 0, 0, 0, 0) +
		`{"type":"custom-title","customTitle":"named"}` + "\n"
	w.write(path, body)
	agents := filepath.Join(strings.TrimSuffix(path, ".jsonl"), "subagents")
	w.write(filepath.Join(agents, "agent-a1.jsonl"), assistant("s1", "claude-haiku-5-5", 1, 11, 0, 0))
	w.write(filepath.Join(agents, "agent-a2.jsonl"), assistant("s2", "claude-haiku-5-5", 1, 22, 0, 0))
	w.write(filepath.Join(agents, "agent-a1.meta.json"), "{}")
	old := t0.Add(-time.Hour)
	if err := os.Chtimes(filepath.Join(agents, "agent-a1.jsonl"), old, old); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(filepath.Join(agents, "agent-a2.jsonl"), t0, t0); err != nil {
		t.Fatal(err)
	}
	m := New()
	s := w.take(m, t0.Add(time.Second), live(sidA, 500)).Sessions[0]
	if want := (Tokens{Input: 30, Output: 47, CacheRead: 400, CacheCreation: 5, Context: 320}); s.Tokens != want {
		t.Errorf("tokens = %+v, want %+v", s.Tokens, want)
	}
	if s.Model != "claude-fable-5-2-20261101" || s.Label != "named" || s.Cwd != "/src" || s.Transcript != path {
		t.Errorf("model %q, label %q, cwd %q, transcript %q", s.Model, s.Label, s.Cwd, s.Transcript)
	}
	if want := (Subagents{Count: 2, Active: 1, Output: 33}); s.Subagents != want {
		t.Errorf("subagents = %+v, want %+v", s.Subagents, want)
	}
	// More is written: a whole record, and one that is not finished.
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	half := assistant("m5", "claude-opus-5-5", 1, 1000, 1, 1)
	fmt.Fprint(f, assistant("m4", "claude-opus-5-5", 5, 3, 500, 0)+half[:len(half)/2])
	f.Close()
	before := m.tallies[path].offset
	s = w.take(m, t0.Add(2*time.Second), live(sidA, 500)).Sessions[0]
	if s.Tokens.Output != 50 || s.Tokens.Context != 505 || s.Model != "claude-opus-5-5" {
		t.Errorf("after more was written: %+v, %q", s.Tokens, s.Model)
	}
	if got := m.tallies[path].offset - before; got != int64(len(assistant("m4", "claude-opus-5-5", 5, 3, 500, 0))) {
		t.Errorf("read %d bytes more: the unfinished record was taken, or the start read again", got)
	}
	// The rest of the record arrives.
	f, _ = os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	fmt.Fprint(f, half[len(half)/2:])
	f.Close()
	if s = w.take(m, t0.Add(3*time.Second), live(sidA, 500)).Sessions[0]; s.Tokens.Output != 1050 {
		t.Errorf("after the record was finished: output %d, want 1050", s.Tokens.Output)
	}
	// A transcript that became shorter is read from the start.
	w.write(path, assistant("n1", "claude-opus-5-5", 1, 2, 3, 4))
	if s = w.take(m, t0.Add(4*time.Second), live(sidA, 500)).Sessions[0]; s.Tokens != (Tokens{Input: 1, Output: 2, CacheRead: 3, CacheCreation: 4, Context: 8}) {
		t.Errorf("after the transcript was rewritten: %+v", s.Tokens)
	}
	// Without transcripts: nothing from them, and nothing forgotten.
	in := Input{Profiles: []profile.Profile{w.work}, Live: []sessions.Session{live(sidA, 500)}, ProcRoot: w.proc, CgroupRoot: w.cgroup, UID: 1000, Now: t0, NoTranscripts: true}
	if s = m.Take(in).Sessions[0]; s.Model != "" || s.Tokens != (Tokens{}) || s.Transcript != "" {
		t.Errorf("without transcripts: %+v", s)
	}
	if m.tallies[path] == nil {
		t.Errorf("a reading without transcripts forgot what was read")
	}
	// A session that has gone is forgotten.
	w.take(m, t0.Add(5*time.Second))
	if len(m.tallies) != 0 || len(m.transcripts) != 0 || len(m.cpu) != 0 || len(m.labels) != 0 {
		t.Errorf("kept after the session went: %d tallies, %d transcripts, %d rates, %d labels", len(m.tallies), len(m.transcripts), len(m.cpu), len(m.labels))
	}
}

// A line longer than the reader's buffer is read whole.
func TestALongRecord(t *testing.T) {
	w := newWorld(t)
	path := filepath.Join(w.root, "long.jsonl")
	big := `{"type":"user","text":"` + strings.Repeat("x", 3*chunk) + `"}` + "\n"
	w.write(path, big+assistant("m1", "claude-opus-5-5", 1, 2, 3, 4)+big+assistant("m2", "claude-opus-5-5", 1, 5, 3, 4))
	var ta tally
	ta.read(path)
	fi, _ := os.Stat(path)
	if ta.tokens.Output != 7 || ta.offset != fi.Size() {
		t.Errorf("output %d, read to %d of %d", ta.tokens.Output, ta.offset, fi.Size())
	}
}

func tableSnap() Snapshot {
	gib := int64(8 << 30)
	pct := 96.4
	return Snapshot{
		Installed: "2.1.339",
		Profiles: []Slice{
			{Profile: "work", Account: "w@example.com", Present: true, Sessions: 2, Usage: Usage{MemoryBytes: 9 << 30, Tasks: 412, CPUPercent: &pct}},
			{Profile: "idle", Account: "w@example.com"},
			{Profile: "home", Account: "h@example.com", Sessions: 1},
		},
		Sessions: []Session{
			{Session: sessions.Session{Profile: "work", ID: sidA, Label: "a \x1b[31mname", Status: "busy", Version: "2.1.339",
				Tmux: &tmux.Pane{Session: "proj", WindowIndex: "2", WindowName: "bash\x1b]0;x\x07"}}, Limited: true, UsageFrom: FromScope,
				Usage: Usage{MemoryBytes: 15 << 29, MemoryPeakBytes: 3 << 30, Tasks: 14, CPUPercent: &pct}, Limits: Limits{MemoryMaxBytes: &gib},
				Model: "claude-fable-5-2", Tokens: Tokens{Output: 1234567, Context: 88000}, Subagents: Subagents{Count: 3, Active: 2},
				RemoteControl: RemoteOn, Chrome: &SessionChrome{Name: "work", Selected: true, Granted: []string{"work"}}},
			{Session: sessions.Session{Profile: "work", ID: sidB, Status: "waiting", Version: "2.1.337"}, Outdated: true, Limited: true,
				UsageFrom: FromProcesses, Limits: Limits{MemoryMaxBytes: &gib}, RemoteControl: RemoteFailed,
				Chrome: &SessionChrome{Name: "work", Granted: []string{"work"}}},
			{Session: sessions.Session{Profile: "home", ID: sidC, Label: "outside", Status: "idle"}, UsageFrom: FromProcesses, RemoteControl: RemoteOff},
		},
		Chromes: []Chrome{
			{Name: "work", Account: "w@example.com", Running: true, UsageFrom: FromScope, Usage: Usage{MemoryBytes: 300 << 20, Tasks: 200}, Sessions: 2, Selected: 1},
			{Name: "spare", Account: "w@example.com"},
			{Name: "granted", Account: "h@example.com", Sessions: 1},
		},
	}
}

// at is where text starts in line, in columns; -1 for nowhere.
func at(line, text string) int {
	i := strings.Index(line, text)
	if i < 0 {
		return -1
	}
	return term.Width(line[:i])
}

func TestTheTable(t *testing.T) {
	snap := tableSnap()
	rows := Rows(snap)
	var kinds []string
	for _, r := range rows {
		kinds = append(kinds, r.Kind)
	}
	// idle has no slice and nothing running, and spare is a Chrome that
	// does not run and that no session may drive: both are left out.
	if got, want := strings.Join(kinds, " "), "blank account profile tmux session tmux session chrome blank account profile tmux session chrome"; got != want {
		t.Fatalf("rows are %s, want %s", got, want)
	}
	all := View{Width: 400, Order: ColumnIDs(), Where: WhereWidth(rows)}
	text := func(i int) string { return rows[i].Text(all) }
	// The frozen part: a space, the indent, the mark, where (the window:
	// its tmux session is the row above) and the name.
	if s := text(4); !strings.HasPrefix(s, "       ● 2:bash") || at(s, "a ") != all.lead() {
		t.Errorf("the frozen part: %q", s)
	}
	// The indents: an account, its profile, the tmux session and the
	// sessions without one.
	for i, want := range map[int]string{1: " w@example.com", 2: "   work  (slice", 3: "     proj", 5: "     (no tmux)", 7: "   ◇ Chrome work"} {
		if !strings.HasPrefix(text(i), want) {
			t.Errorf("row %d: %q does not start %q", i, text(i), want)
		}
	}
	if strings.TrimSpace(text(0)) != "" || strings.TrimSpace(text(8)) != "" {
		t.Errorf("no blank line above each account: %q, %q", text(0), text(8))
	}
	for _, want := range []string{"busy", "96%", "7.5G/8.0G", "3.0G", " 14 ", "fable-5-2", "1.2M", "88k", "2/3", "2.1.339 ", "●", "⇄", "✓work"} {
		if !strings.Contains(text(4), want) {
			t.Errorf("%q is not in %q", want, text(4))
		}
	}
	for _, want := range []string{sidB, "waiting", "▲2.1.337", "✗", " work"} {
		if !strings.Contains(text(6), want) {
			t.Errorf("%q is not in %q", want, text(6))
		}
	}
	if strings.Contains(text(4), "/-  ") && strings.Contains(text(4), "TASKS") {
		t.Errorf("a task limit is shown: %q", text(4))
	}
	if !strings.Contains(text(7), "Chrome work") || !strings.Contains(text(7), "running") || !strings.Contains(text(7), "300M") {
		t.Errorf("the Chrome row: %q", text(7))
	}
	if !strings.Contains(text(13), "Chrome granted") || !strings.Contains(text(13), "stopped") || !rows[13].Dim {
		t.Errorf("a stopped Chrome a session may drive: %q", text(13))
	}
	if !rows[4].Busy || !rows[4].Alert || rows[6].Alert || rows[6].Busy || !strings.Contains(text(10), "no slice") {
		t.Errorf("busy and alert: %+v, %+v", rows[4], rows[6])
	}
	// Colours are for the cells that say something: waiting is bold red, an
	// outdated Claude Code yellow, remote control on magenta and failed bold red.
	codes := map[string]string{}
	for _, seg := range rows[6].Line(all) {
		if seg.Code != "" {
			codes[strings.TrimSpace(seg.Text)] = seg.Code
		}
	}
	for text, want := range map[string]string{"◐": "1;31", "waiting": "1;31", "▲2.1.337": "33", "✗": "1;31"} {
		if codes[text] != want {
			t.Errorf("%q is coloured %q, want %q (%v)", text, codes[text], want, codes)
		}
	}
	// A Chrome's account written in another case is the profiles' one.
	upper := tableSnap()
	upper.Chromes[0].Account = "W@Example.com"
	accounts := 0
	for _, r := range Rows(upper) {
		if r.Kind == "account" {
			accounts++
		}
	}
	if accounts != 2 {
		t.Errorf("%d account headings for two accounts", accounts)
	}
	if rows := Rows(Snapshot{}); len(rows) != 1 || !strings.Contains(rows[0].Text(all), "No session is running") {
		t.Errorf("nothing running: %+v", rows)
	}
}

// The RC column's mark stands in the middle of its column, as far from
// the version as from the Chrome, and under its heading.
func TestTheRemoteControlMarkIsCentred(t *testing.T) {
	rows := Rows(tableSnap())
	v := View{Width: 400, Order: []string{"version", "rc", "chrome"}, Where: WhereWidth(rows)}
	head := Head(v)
	for i, mark := range map[int]string{4: "⇄", 6: "✗"} {
		s := rows[i].Text(v)
		if !strings.Contains(s, "  "+mark+"  ") {
			t.Errorf("row %d: %q is not between two spaces each side in %q", i, mark, s)
		}
		if got, rc := term.Width(s[:strings.LastIndex(s, mark)]), at(head, "RC"); got != rc+1 {
			t.Errorf("row %d: %q at %d, the heading's C at %d:\n%s\n%s", i, mark, got, rc+1, head, s)
		}
	}
}

// Every row is exactly as wide as the terminal, has no escape in it, and
// has its frozen part where the heading has it; the columns shown are
// whole, start where the heading's do, and scroll by one at a time.
func TestTheTableFitsAndScrolls(t *testing.T) {
	for _, c := range Columns {
		if c.Width > widest {
			t.Errorf("%s is wider than widest", c.ID)
		}
	}
	rows := Rows(tableSnap())
	order := ColumnIDs()
	for width := MinWidth - 3; width <= 220; width++ {
		maxLeft := View{Width: width, Order: order}.MaxLeft()
		for left := 0; left <= maxLeft; left++ {
			v := View{Width: width, Order: order, Left: left, Where: WhereWidth(rows)}
			head := Head(v)
			if got := term.Width(head); got != max(width, MinWidth) {
				t.Fatalf("width %d: the heading is %d wide", width, got)
			}
			if at(head, "WHERE") != beforeWhere || at(head, "NAME") != v.lead() {
				t.Errorf("width %d: the frozen part moved: %q", width, head)
			}
			_, cols := v.fits()
			if len(cols) == 0 {
				t.Errorf("width %d, left %d: no column shown", width, left)
			}
			if left > 0 && cols[0].ID != order[left] {
				t.Errorf("width %d, left %d: the first column is %s", width, left, cols[0].ID)
			}
			for _, r := range rows {
				line := r.Text(v)
				if got := term.Width(line); got != max(width, MinWidth) {
					t.Errorf("width %d: a %s row is %d wide: %q", width, r.Kind, got, line)
				}
				if strings.ContainsAny(line, "\x1b\x07") {
					t.Errorf("an escape in %q", line)
				}
			}
			for _, c := range cols {
				if at(head, c.Head) < 0 {
					t.Errorf("width %d, left %d: %s is not whole in %q", width, left, c.Head, head)
				}
			}
			if l, r := v.Hidden(); l != left || l+len(cols)+r != len(order) {
				t.Errorf("width %d, left %d: hidden %d and %d with %d shown", width, left, l, r, len(cols))
			}
		}
		// Scrolled as far as it goes, the last column is shown.
		if _, cols := (View{Width: width, Order: order, Left: maxLeft}).fits(); cols[len(cols)-1].ID != order[len(order)-1] {
			t.Errorf("width %d: scrolled to %d, the last column is not shown", width, maxLeft)
		}
	}
	// Wider than the whole table, the name has the rest.
	wide := Session{Session: sessions.Session{Profile: "work", ID: sidA, Label: strings.Repeat("n", 60), Status: "idle"}}
	wideRows := Rows(Snapshot{Profiles: tableSnap().Profiles[:1], Sessions: []Session{wide}})
	if text := wideRows[4].Text(View{Width: 300, Order: order}); !strings.Contains(text, strings.Repeat("n", 60)) {
		t.Errorf("a wide terminal does not give the name the room: %q", text)
	}
	if text := wideRows[4].Text(View{Width: 120, Order: order}); strings.Contains(text, strings.Repeat("n", prefName+1)) {
		t.Errorf("the name is wider than its cell: %q", text)
	}
	// Columns come in the order given, and only those given.
	v := View{Width: 300, Order: []string{"rc", "cpu"}}
	if head := Head(v); at(head, "RC") > at(head, "CPU") || strings.Contains(head, "MEM") {
		t.Errorf("order: %q", head)
	}
}

// Values at the edge of their cells are shortened, not cut: a cut would
// hide the limit.
func TestCellsAreNotCut(t *testing.T) {
	gib := int64(8 << 30)
	edge := Session{Session: sessions.Session{Profile: "work", ID: sidA, Label: "edge", Status: "idle"}, Limited: true, UsageFrom: FromScope,
		Usage: Usage{MemoryBytes: 1023 << 20, MemoryPeakBytes: 1000 << 20, Tasks: 12345, OOMKills: 1}, Limits: Limits{MemoryMaxBytes: &gib},
		Model: "claude-opus-5-5", Tokens: Tokens{Output: 999999, Context: 999999}, Subagents: Subagents{Count: 1234, Active: 12}}
	huge := 1234567.0
	edge.CPUPercent = &huge
	row := Rows(Snapshot{Profiles: tableSnap().Profiles[:1], Sessions: []Session{edge}})[4]
	text := row.Text(View{Width: 300, Order: ColumnIDs()})
	for _, want := range []string{" 1.2M% ", " 1.0G/8.0G ", " 1.0G ", " 12k ", " 1.0M  1.0M ", " 12/1.2k "} {
		if !strings.Contains(text, want) {
			t.Errorf("%q is not in %q", want, text)
		}
	}
	if strings.Contains(text, "…") {
		t.Errorf("a cell was cut: %q", text)
	}
	// Far from its memory limit, but a process of its scope was killed
	// for memory.
	if !row.Alert {
		t.Errorf("a session with a process killed for memory is not marked")
	}
}

func TestShortForms(t *testing.T) {
	// Never a fifth character: the unit goes up first.
	for n, want := range map[int64]string{0: "0B", 999: "999B", 1023: "1.0K", 1024: "1.0K", 65536: "64K", 1288490188: "1.2G", 17 << 30: "17G",
		1000 << 20: "1.0G", 1023 << 20: "1.0G", 999 << 20: "999M", 1023 << 10: "1.0M", 5 << 40: "5.0T"} {
		if got := Bytes(n); got != want {
			t.Errorf("Bytes(%d) = %q, want %q", n, got, want)
		}
	}
	for n, want := range map[int64]string{0: "0", 999: "999", 1000: "1.0k", 88000: "88k", 1234567: "1.2M", 999499: "999k", 999500: "1.0M", 999999: "1.0M"} {
		if got := Count(n); got != want {
			t.Errorf("Count(%d) = %q, want %q", n, got, want)
		}
	}
	for model, want := range map[string]string{"claude-fable-5-2": "fable-5-2", "claude-opus-5-5-20261101": "opus-5-5", "other": "other", "": ""} {
		if got := ShortModel(model); got != want {
			t.Errorf("ShortModel(%q) = %q, want %q", model, got, want)
		}
	}
}

// A session that runs in two terminals is two sessions with one
// transcript: it is read once, by one reader, and both have its numbers.
func TestOneSessionRunningTwice(t *testing.T) {
	w := newWorld(t)
	w.process(500, 1, 0, 1, 0, "/a")
	w.process(600, 1, 0, 1, 0, "/b")
	var body strings.Builder
	for i := range 5000 {
		body.WriteString(assistant(fmt.Sprintf("m%d", i), "claude-opus-5-5", 1, 2, 3, 4))
	}
	w.write(w.transcript(sidA), body.String())
	m := New()
	snap := w.take(m, t0, live(sidA, 500), live(sidA, 600))
	if len(snap.Sessions) != 2 || snap.Sessions[0].Tokens.Output != 10000 || snap.Sessions[1].Tokens.Output != 10000 {
		t.Errorf("sessions: %+v", snap.Sessions)
	}
	if len(m.tallies) != 1 {
		t.Errorf("%d tallies for one transcript", len(m.tallies))
	}
}

// The slices are read before the transcripts: a rate is the CPU time
// against the time of the reading, and reading transcripts takes seconds.
func TestSlicesAreReadBeforeTranscripts(t *testing.T) {
	w := newWorld(t)
	w.process(500, 1, 0, 1, 0, "/a")
	w.write(w.transcript(sidA), assistant("m1", "claude-opus-5-5", 1, 2, 3, 4))
	dir := w.base + "/claude-work.slice"
	w.cg(dir, map[string]string{"cpu.stat": "usage_usec 1000000"})
	m := New()
	// While the transcripts are read the slice goes on using CPU: that
	// belongs to the next reading.
	m.beforeTranscripts = func() { w.cg(dir, map[string]string{"cpu.stat": "usage_usec 9000000"}) }
	if p := w.take(m, t0, live(sidA, 500)).Profiles[0]; p.CPUUsec != 1000000 {
		t.Errorf("the slice was read after the transcripts: cpu_usec %d", p.CPUUsec)
	}
}

// What a reading says of each session beyond its numbers: whether it runs
// the Claude Code installed, its remote control (failed while its
// account's .claude.json says its login for it failed, and until when),
// and the Chrome it may drive, from claude-chrome's grant.
func TestVersionRemoteControlAndChrome(t *testing.T) {
	w := newWorld(t)
	w.process(500, 1, 0, 1, 0, "/a")
	w.process(600, 1, 0, 1, 0, "/b")
	w.process(700, 1, 0, 1, 0, "/c")
	runtime := filepath.Join(w.root, "run")
	grants := state.Paths{Runtime: runtime}
	w.write(filepath.Join(runtime, "nested-chrome-sessions", sidA+".json"),
		`{"dest":"/h/.config/chrome-nested-work","device":"d1","selected":true,"name":"work","others":[{"name":"docs","dest":"/h/.config/chrome-purpose-docs","device":"d2"}]}`)
	w.write(filepath.Join(runtime, "nested-chrome-sessions", sidB+".json"),
		`{"dest":"/h/.config/chrome-nested-work","device":"d1","selected":false}`)
	a, b, c := live(sidA, 500), live(sidB, 600), live(sidC, 700)
	a.Version, b.Version, c.Version = "2.1.339", "2.1.337", ""
	a.Remote, b.Remote = "cse_a", "cse_b"
	take := func(at time.Time) map[string]Session {
		snap := w.m.Take(Input{Profiles: []profile.Profile{w.work}, Live: []sessions.Session{a, b, c}, ProcRoot: w.proc, CgroupRoot: w.cgroup,
			UID: 1000, Now: at, Home: filepath.Join(w.root, "home"), Installed: "2.1.339", Grants: &grants,
			Chromes: []KnownChrome{{Name: "work", Account: "w@example.com", Dir: "/h/.config/chrome-nested-work"}}})
		if snap.Installed != "2.1.339" || len(snap.Chromes) != 1 || snap.Chromes[0].Sessions != 2 || snap.Chromes[0].Selected != 1 || snap.Chromes[0].Running {
			t.Errorf("snapshot: installed %q, chromes %+v", snap.Installed, snap.Chromes)
		}
		by := map[string]Session{}
		for _, s := range snap.Sessions {
			by[s.ID] = s
		}
		return by
	}
	w.m = New()
	by := take(t0)
	if by[sidA].Outdated || !by[sidB].Outdated || by[sidC].Outdated {
		t.Errorf("outdated: %v %v %v", by[sidA].Outdated, by[sidB].Outdated, by[sidC].Outdated)
	}
	if by[sidA].RemoteControl != RemoteOn || by[sidC].RemoteControl != RemoteOff {
		t.Errorf("remote control: %q %q", by[sidA].RemoteControl, by[sidC].RemoteControl)
	}
	if ch := by[sidA].Chrome; ch == nil || ch.Name != "work" || !ch.Selected || strings.Join(ch.Granted, ",") != "work,docs" {
		t.Errorf("chrome of a: %+v", ch)
	}
	// Granted and not selected: named after its directory.
	if ch := by[sidB].Chrome; ch == nil || ch.Name != "work" || ch.Selected {
		t.Errorf("chrome of b: %+v", ch)
	}
	if by[sidC].Chrome != nil {
		t.Errorf("chrome of c: %+v", by[sidC].Chrome)
	}
	// The account's login for remote control fails, until an hour on.
	until := t0.Add(time.Hour).UnixMilli()
	w.write(filepath.Join(w.work.Dir, ".claude.json"), fmt.Sprintf(`{"oauthAccount":{},"bridgeOauthDeadFailCount":2,"bridgeOauthDeadExpiresAt":%d}`, until))
	by = take(t0.Add(time.Minute))
	if by[sidA].RemoteControl != RemoteFailed || by[sidC].RemoteControl != RemoteOff {
		t.Errorf("remote control while failed: %q %q", by[sidA].RemoteControl, by[sidC].RemoteControl)
	}
	if by = take(t0.Add(2 * time.Hour)); by[sidA].RemoteControl != RemoteOn {
		t.Errorf("remote control after the failure ran out: %q", by[sidA].RemoteControl)
	}
}

// A Chrome's numbers are its scope's only when every process in the scope
// is the Chrome's; a scope it shares with something else (a terminal's) is
// not charged to it. A config.json Chrome whose user-data-dir is a link
// is found by the real directory; two names for one directory are one
// Chrome, counted under the first.
func TestChromes(t *testing.T) {
	w := newWorld(t)
	home := filepath.Join(w.root, "home")
	chrome := func(pid int, dir, cgroup string) {
		w.process(pid, 1, 100, 10, 1000, cgroup)
		w.write(filepath.Join(w.proc, fmt.Sprint(pid), "cmdline"), "/opt/google/chrome/chrome\x00--user-data-dir="+dir+"\x00")
	}
	own, shared := filepath.Join(home, ".config", "chrome-nested-work"), filepath.Join(home, ".config", "chrome-purpose-docs")
	for _, d := range []string{own, shared} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	chrome(800, own, "/app.slice/run-p800.scope")
	w.process(801, 800, 50, 5, 500, "/app.slice/run-p800.scope") // a renderer
	w.cg("/app.slice/run-p800.scope", map[string]string{"cgroup.procs": "800\n801", "cpu.stat": "usage_usec 9000000", "memory.current": "777"})
	chrome(900, shared, "/user.slice/session-2.scope")
	w.process(901, 1, 0, 1, 0, "/user.slice/session-2.scope") // a login shell beside it
	w.cg("/user.slice/session-2.scope", map[string]string{"cgroup.procs": "900\n901", "cpu.stat": "usage_usec 1", "memory.current": "99999999"})
	link := filepath.Join(home, "linked")
	if err := os.Symlink(own, link); err != nil {
		t.Fatal(err)
	}
	snap := New().Take(Input{Profiles: []profile.Profile{w.work}, ProcRoot: w.proc, CgroupRoot: w.cgroup, UID: os.Getuid(), Now: t0,
		Chromes: []KnownChrome{{Name: "work", Account: "w@example.com", Dir: link}, {Name: "docs", Account: "w@example.com", Dir: shared},
			{Name: "again", Account: "w@example.com", Dir: own}},
		ChromeRoots: &chromeproc.Roots{ProcRoot: w.proc, UID: os.Getuid(), Home: home, ConfigHome: filepath.Join(home, ".config")}})
	by := map[string]Chrome{}
	for _, c := range snap.Chromes {
		by[c.Name] = c
	}
	if c := by["work"]; !c.Running || c.PID != 800 || c.UsageFrom != FromScope || c.MemoryBytes != 777 || c.Scope != "run-p800.scope" {
		t.Errorf("work, in its own scope and found through a link: %+v", c)
	}
	if c := by["docs"]; !c.Running || c.UsageFrom != FromProcesses || c.Scope != "" || c.MemoryBytes != 1000*int64(os.Getpagesize()) || c.Tasks != 10 {
		t.Errorf("docs, in a scope with a shell: %+v", c)
	}
	if c := by["again"]; c.Running {
		t.Errorf("a second name for work's directory: %+v", c)
	}
}

// The account's .claude.json is read again when it changes, and only
// then; a failure count of 0 is no failure.
func TestRemoteControlFollowsTheFile(t *testing.T) {
	w := newWorld(t)
	w.process(500, 1, 0, 1, 0, "/a")
	s := live(sidA, 500)
	s.Remote = "cse_a"
	m := New()
	take := func(at time.Time) string {
		snap := m.Take(Input{Profiles: []profile.Profile{w.work}, Live: []sessions.Session{s}, ProcRoot: w.proc, CgroupRoot: w.cgroup,
			UID: 1000, Now: at, Home: filepath.Join(w.root, "home")})
		return snap.Sessions[0].RemoteControl
	}
	path := filepath.Join(w.work.Dir, ".claude.json")
	until := t0.Add(time.Hour).UnixMilli()
	w.write(path, fmt.Sprintf(`{"bridgeOauthDeadFailCount":0,"bridgeOauthDeadExpiresAt":%d}`, until))
	if got := take(t0); got != RemoteOn {
		t.Errorf("a count of 0: %q", got)
	}
	// The same size, a later time: read again.
	w.write(path, fmt.Sprintf(`{"bridgeOauthDeadFailCount":1,"bridgeOauthDeadExpiresAt":%d}`, until))
	if err := os.Chtimes(path, t0.Add(time.Second), t0.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if got := take(t0); got != RemoteFailed {
		t.Errorf("after a change of time: %q", got)
	}
	// Another size, the same time: read again.
	w.write(path, `{"hasUsedRemoteControl":true}`)
	if err := os.Chtimes(path, t0.Add(time.Second), t0.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if got := take(t0); got != RemoteOn {
		t.Errorf("after a change of size: %q", got)
	}
	// Unchanged: what was read is kept (a file that cannot be read now
	// is not read).
	if err := os.Chmod(path, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(path, 0o644) })
	m.remote[path] = remoteFailure{mod: t0.Add(time.Second), size: int64(len(`{"hasUsedRemoteControl":true}`)), until: t0.Add(time.Hour)}
	if got := take(t0); got != RemoteFailed {
		t.Errorf("an unchanged file was read again: %q", got)
	}
}

// A grant whose selected device is another Chrome's: that one is the
// session's, selected; a grant selected for a device not granted is not
// selected.
func TestSessionChromeSelected(t *testing.T) {
	dir := t.TempDir()
	grants := state.Paths{Runtime: dir}
	write := func(id, body string) {
		if err := os.MkdirAll(filepath.Join(dir, "nested-chrome-sessions"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "nested-chrome-sessions", id+".json"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(sidA, `{"dest":"/h/chrome-nested-work","device":"d1","selected":true,"selected_device":"d2","name":"work","others":[{"name":"docs","dest":"/h/chrome-purpose-docs","device":"d2"},{"name":"third","dest":"/h/x","device":"d2"}]}`)
	write(sidB, `{"dest":"/h/chrome-nested-work","device":"d1","selected":true,"selected_device":"d9","name":"work"}`)
	if c := sessionChrome(&grants, sidA); c == nil || c.Name != "docs" || !c.Selected {
		t.Errorf("selected another: %+v", c)
	}
	if c := sessionChrome(&grants, sidB); c == nil || c.Name != "work" || c.Selected {
		t.Errorf("selected one not granted: %+v", c)
	}
	if c := sessionChrome(&grants, sidC); c != nil {
		t.Errorf("no grant: %+v", c)
	}
}

// Issue #68: Claude Desktop's profile is first, under a heading of its
// own, with its account on its row; an account's own profile, named as
// the account, is first in its account, marked.
func TestDesktopFirstAndTheAccountsOwnProfile(t *testing.T) {
	snap := Snapshot{
		Profiles: []Slice{
			{Profile: "default", Account: "me@example.org", Sessions: 1, Reserved: true},
			{Profile: "alpha", Account: "me@example.org", Present: true, Sessions: 1},
			{Profile: "me@example.org", Account: "me@example.org", Present: true, Sessions: 1, Own: true},
			{Profile: "zed", Account: "work@example.com", Sessions: 1},
		},
		Sessions: []Session{
			{Session: sessions.Session{Profile: "me@example.org", ID: sidA, Label: "own", Status: "idle"}, Account: "me@example.org"},
			{Session: sessions.Session{Profile: "default", ID: sidB, Label: "desk", Status: "idle"}, Account: "me@example.org"},
			{Session: sessions.Session{Profile: "alpha", ID: sidC, Label: "alpha's", Status: "idle"}, Account: "me@example.org"},
			{Session: sessions.Session{Profile: "zed", ID: "s-zed", Label: "zed's", Status: "idle"}, Account: "work@example.com"},
		},
	}
	all := View{Width: 200, Order: ColumnIDs()}
	var got []string
	for _, r := range Rows(snap) {
		got = append(got, r.Kind+"|"+r.Key+"|"+r.Account+"|"+r.Text(all))
	}
	// A blank line above each heading; profiles, tmux sessions and
	// sessions indented under it.
	const s = "       ◐          " // a session in no tmux pane: no window
	want := []string{
		"blank|blank:desktop||",
		"account|desktop||" + " Claude Desktop (~/.claude)",
		"profile|profile:default|me@example.org|   default  (me@example.org, no slice, 1 running)",
		"tmux|tmux:default:(no tmux)|me@example.org|     (no tmux)",
		"session|session:" + sidB + "|me@example.org|" + s + "desk",
		"blank|blank:me@example.org|me@example.org|",
		"account|account:me@example.org|me@example.org| me@example.org",
		"profile|profile:me@example.org|me@example.org|   ⌂ me@example.org  (slice, 1 running)",
		"tmux|tmux:me@example.org:(no tmux)|me@example.org|     (no tmux)",
		"session|session:" + sidA + "|me@example.org|" + s + "own",
		"profile|profile:alpha|me@example.org|   alpha  (slice, 1 running)",
		"tmux|tmux:alpha:(no tmux)|me@example.org|     (no tmux)",
		"session|session:" + sidC + "|me@example.org|" + s + "alpha's",
		"blank|blank:work@example.com|work@example.com|",
		"account|account:work@example.com|work@example.com| work@example.com",
		"profile|profile:zed|work@example.com|   zed  (no slice, 1 running)",
		"tmux|tmux:zed:(no tmux)|work@example.com|     (no tmux)",
		"session|session:s-zed|work@example.com|" + s + "zed's",
	}
	ok := len(got) == len(want)
	for i := range want {
		if ok && !strings.HasPrefix(got[i], want[i]+" ") {
			ok = false
		}
	}
	if !ok {
		t.Errorf("rows:\n got %q\nwant %q (and then spaces or cells)", got, want)
	}
	// Claude Desktop's profile not logged in says so; with nothing
	// running there, its heading is not shown.
	snap.Profiles[0].Account, snap.Sessions[1].Account = "", ""
	if rows := Rows(snap); !strings.HasPrefix(rows[2].Text(all), "   default  (not logged in, no slice, 1 running) ") {
		t.Errorf("not logged in: %q", rows[2].Text(all))
	}
	snap.Sessions = slices.Delete(snap.Sessions, 1, 2)
	snap.Profiles[0].Sessions = 0
	for _, r := range Rows(snap) {
		if r.Key == "desktop" || r.Key == "profile:default" {
			t.Errorf("Claude Desktop's section with nothing in it: %+v", r)
		}
	}
	// Reserved is not in the JSON: monitor --json keeps its keys.
	data, err := json.Marshal(snap.Profiles[0])
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "eserved") {
		t.Errorf("a slice's JSON: %s", data)
	}
}

// Take marks Claude Desktop's profiles' slices.
func TestTakeMarksTheReservedProfile(t *testing.T) {
	w := newWorld(t)
	def := profile.Profile{Name: "default", Dir: "/home/u/.claude", Default: true}
	snap := New().Take(Input{Profiles: []profile.Profile{def, w.work}, ProcRoot: w.proc, CgroupRoot: w.cgroup, UID: 1000, Now: t0})
	if len(snap.Profiles) != 2 || !snap.Profiles[0].Reserved || snap.Profiles[1].Reserved {
		t.Errorf("slices: %+v", snap.Profiles)
	}
}

// Take marks the account's own profile by the rule the picker uses
// (profile.Profile.IsOwn): a twin, or an ignored account's, is not.
func TestTakeMarksTheOwnProfile(t *testing.T) {
	w := newWorld(t)
	own := profile.Profile{Name: "me-example-org", Dir: "/home/u/.claude-me-example-org", Account: "me@example.org"}
	twin := profile.Profile{Name: "a@example.org", Dir: "/home/u/.claude-a@example.org", Account: "a@example.org", Twin: "/home/u/.claude-a-example-org"}
	ign := profile.Profile{Name: "b@example.org", Dir: "/home/u/.claude-b@example.org", Account: "b@example.org"}
	snap := New().Take(Input{Profiles: []profile.Profile{own, twin, ign, w.work}, ProcRoot: w.proc, CgroupRoot: w.cgroup, UID: 1000, Now: t0,
		Ignores: func(n string) bool { return n == "b@example.org" }})
	var got []bool
	for _, s := range snap.Profiles {
		got = append(got, s.Own)
	}
	if !slices.Equal(got, []bool{true, false, false, false}) {
		t.Errorf("own: %v", got)
	}
}

// The account's own profile (Own, which Take sets), dashed or not, is
// first and marked; another is not, whatever its name.
func TestTheOwnProfileIsFirst(t *testing.T) {
	snap := Snapshot{Profiles: []Slice{
		{Profile: "alpha", Account: "work@example.com", Present: true},
		{Profile: "work-example-com", Account: "work@example.com", Present: true, Own: true},
		{Profile: "work@example.com", Account: "work@example.com", Present: true}, // a twin: Take leaves Own false
	}}
	all := View{Width: 200, Order: ColumnIDs()}
	var got []string
	for _, r := range Rows(snap) {
		got = append(got, strings.TrimRight(r.Text(all), " "))
	}
	if len(got) < 5 || !strings.HasPrefix(got[2], "   ⌂ work-example-com  (") || !strings.HasPrefix(got[3], "   alpha  (") || !strings.HasPrefix(got[4], "   work@example.com  (") {
		t.Errorf("rows:\n%q", got)
	}
}

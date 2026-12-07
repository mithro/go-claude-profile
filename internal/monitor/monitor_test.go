package monitor

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mithro/go-claude-profile/internal/profile"
	"github.com/mithro/go-claude-profile/internal/sessions"
	"github.com/mithro/go-claude-profile/internal/term"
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

func TestTheTable(t *testing.T) {
	gib := int64(8 << 30)
	pct := 96.4
	snap := Snapshot{
		Profiles: []Slice{
			{Profile: "work", Account: "w@example.com", Present: true, Sessions: 2, Usage: Usage{MemoryBytes: 9 << 30, Tasks: 412, CPUPercent: &pct}},
			{Profile: "idle", Account: "w@example.com"},
			{Profile: "home", Account: "h@example.com", Sessions: 1},
		},
		Sessions: []Session{
			{Session: sessions.Session{Profile: "work", ID: sidA, Label: "a \x1b[31mname", Status: "busy"}, Limited: true, UsageFrom: FromScope,
				Usage: Usage{MemoryBytes: 15 << 29, MemoryPeakBytes: 3 << 30, Tasks: 14, CPUPercent: &pct}, Limits: Limits{MemoryMaxBytes: &gib},
				Model: "claude-fable-5-2", Tokens: Tokens{Output: 1234567, Context: 88000}, Subagents: Subagents{Count: 3, Active: 2}},
			{Session: sessions.Session{Profile: "work", ID: sidB, Status: "idle"}, Limited: true, UsageFrom: FromProcesses, Limits: Limits{MemoryMaxBytes: &gib}},
			{Session: sessions.Session{Profile: "home", ID: sidC, Label: "outside", Status: "idle"}, UsageFrom: FromProcesses},
		},
	}
	var widths []int
	for width := MinWidth; width <= fullWidth+2; width++ {
		widths = append(widths, width)
	}
	for _, width := range append(widths, 200) {
		rows := Rows(snap, width)
		for _, r := range rows {
			if got := term.Width(r.Text); got != width {
				t.Errorf("width %d: a %s row is %d wide: %q", width, r.Kind, got, r.Text)
			}
			if strings.ContainsRune(r.Text, '\x1b') {
				t.Errorf("an escape in %q", r.Text)
			}
		}
		var kinds []string
		for _, r := range rows {
			kinds = append(kinds, r.Kind)
		}
		// idle has no slice and nothing running: it is left out.
		if got, want := strings.Join(kinds, " "), "head account profile session session account profile session"; got != want {
			t.Errorf("width %d: rows are %s, want %s", width, got, want)
		}
		// Columns go one at a time as the width does, the name is never
		// narrower than its least, and what is always there is there.
		head, session := rows[0].Text, rows[3].Text
		from := fullWidth
		for _, c := range []struct {
			column string
			cost   int
		}{{"WHERE", wWhere + 1}, {"PEAK", wPeak + 1}, {"AGENTS", wAgents + 1}, {"CTX", wTokens + 1}, {"MODEL", wModel + 1 + wTokens + 1}, {"TASKS/MAX", wTasks + 1}} {
			if got := strings.Contains(head, c.column); got != (width >= from) {
				t.Errorf("width %d: %s shown is %v", width, c.column, got)
			}
			from -= c.cost
		}
		if got := strings.Contains(session, "● busy"); got != (width >= from) {
			t.Errorf("width %d: the state word shown is %v", width, got)
		}
		if strings.Contains(head, "OUT") != strings.Contains(head, "MODEL") {
			t.Errorf("width %d: OUT goes with MODEL: %q", width, head)
		}
		for _, want := range []string{"●", "a ", "96%", "7.5G/8.0G"} {
			if !strings.Contains(session, want) {
				t.Errorf("width %d: %q is not in %q", width, want, session)
			}
		}
		if !strings.Contains(head, "CPU") || !strings.Contains(head, "MEM/MAX") || !strings.Contains(rows[2].Text, " work") {
			t.Errorf("width %d: head %q, profile %q", width, head, rows[2].Text)
		}
	}
	// Wider than the whole table, the name has the rest.
	wide := Session{Session: sessions.Session{Profile: "work", ID: sidA, Label: strings.Repeat("n", 60), Status: "idle"}}
	wideSnap := Snapshot{Profiles: snap.Profiles[:1], Sessions: []Session{wide}}
	if text := Rows(wideSnap, fullWidth+50)[3].Text; !strings.Contains(text, strings.Repeat("n", 60)) {
		t.Errorf("a wide terminal does not give the name the room: %q", text)
	}
	if text := Rows(wideSnap, fullWidth)[3].Text; strings.Contains(text, strings.Repeat("n", minName+1)) {
		t.Errorf("the name is wider than its cell: %q", text)
	}
	rows := Rows(snap, 200)
	first := rows[3]
	for _, want := range []string{"● busy", "96%", "7.5G/8.0G", "3.0G", "14/-", "fable-5-2", "1.2M", "88k", "2/3"} {
		if !strings.Contains(first.Text, want) {
			t.Errorf("%q is not in %q", want, first.Text)
		}
	}
	if !first.Busy || !first.Alert || rows[4].Alert || rows[4].Busy {
		t.Errorf("busy and alert: %+v, %+v", first, rows[4])
	}
	if !strings.Contains(rows[4].Text, sidB) || !strings.Contains(rows[7].Text, "no limit") || !strings.Contains(rows[6].Text, "no slice") {
		t.Errorf("rows:\n%s\n%s\n%s", rows[4].Text, rows[6].Text, rows[7].Text)
	}
	// Values at the edge of their cells are shortened, not cut: a cut
	// would hide the limit.
	maxTasks := int64(629145)
	edge := Session{Session: sessions.Session{Profile: "work", ID: sidA, Label: "edge", Status: "idle"}, Limited: true, UsageFrom: FromScope,
		Usage: Usage{MemoryBytes: 1023 << 20, MemoryPeakBytes: 1000 << 20, Tasks: 12345, OOMKills: 1}, Limits: Limits{MemoryMaxBytes: &gib, TasksMax: &maxTasks},
		Model: "claude-opus-5-5", Tokens: Tokens{Output: 999999, Context: 999999}, Subagents: Subagents{Count: 1234, Active: 12}}
	huge := 1234567.0
	edge.CPUPercent = &huge
	text := Rows(Snapshot{Profiles: snap.Profiles[:1], Sessions: []Session{edge}}, fullWidth)[3]
	for _, want := range []string{" 1.2M% ", " 1.0G/8.0G ", " 1.0G ", " 12k/629k ", " 1.0M  1.0M ", " 12/1.2k "} {
		if !strings.Contains(text.Text, want) {
			t.Errorf("%q is not in %q", want, text.Text)
		}
	}
	if strings.Contains(text.Text, "…") {
		t.Errorf("a cell was cut: %q", text.Text)
	}
	// Far from its memory limit, but a process of its scope was killed
	// for memory.
	if !text.Alert {
		t.Errorf("a session with a process killed for memory is not marked")
	}
	if rows := Rows(Snapshot{}, 100); len(rows) != 2 || !strings.Contains(rows[1].Text, "No session is running") {
		t.Errorf("nothing running: %+v", rows)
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

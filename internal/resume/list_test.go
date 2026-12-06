package resume

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/mithro/go-claude-profile/internal/profile"
)

const idC = "cccccccc-1111-2222-3333-444444444444"

func TestList(t *testing.T) {
	home := t.TempDir()
	work := filepath.Join(home, ".claude-work")
	def := filepath.Join(home, ".claude")
	ps := []profile.Profile{{Name: "default", Dir: def, Default: true}, {Name: "work", Dir: work}}
	at := func(path string, daysAgo int) {
		t.Helper()
		when := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC).AddDate(0, 0, -daysAgo)
		if err := os.Chtimes(path, when, when); err != nil {
			t.Fatal(err)
		}
	}
	older := filepath.Join(work, "projects", "-src-a", idA+".jsonl")
	mkfile(t, older, "{}\n")
	at(older, 3)
	newer := filepath.Join(work, "projects", "-src-b", idB+".jsonl")
	mkfile(t, newer, "{}{}\n")
	at(newer, 1)
	// Not sessions: an old subagent transcript, project memory, a session's
	// own directory.
	mkfile(t, filepath.Join(work, "projects", "-src-a", "agent-abc123.jsonl"), "{}\n")
	mkfile(t, filepath.Join(work, "projects", "-src-a", "memory", "MEMORY.md"), "x")
	mkfile(t, filepath.Join(work, "projects", "-src-a", idA, "subagents", "agent-a1.jsonl"), "{}\n")
	// default has its own session, and a back-symlink to one of work's
	// projects, whose sessions are work's.
	own := filepath.Join(def, "projects", "-src-c", idC+".jsonl")
	mkfile(t, own, "{}\n")
	if err := os.Symlink(filepath.Join(work, "projects", "-src-a"), filepath.Join(def, "projects", "-src-a")); err != nil {
		t.Fatal(err)
	}

	got, err := List(ps, "work")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].ID != idB || got[1].ID != idA {
		t.Fatalf("List(work) = %+v, want %s then %s", got, idB, idA)
	}
	if got[0].Transcript != resolved(t, newer) || got[0].Project != "-src-b" || got[0].Size != 5 || !got[0].ModTime.Equal(time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)) {
		t.Errorf("List(work)[0] = %+v", got[0])
	}
	got, err = List(ps, "default")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != idC {
		t.Errorf("List(default) = %+v, want only %s", got, idC)
	}
	if got, err := List(ps, "nobody"); err != nil || len(got) != 0 {
		t.Errorf("List(nobody) = %+v, %v", got, err)
	}
}

func TestDescribe(t *testing.T) {
	dir := t.TempDir()
	rec := func(typ, key, val string) string {
		return `{"type":"` + typ + `","` + key + `":"` + val + `","sessionId":"` + idA + `"}`
	}
	msg := func(cwd string) string {
		return `{"type":"user","cwd":"` + cwd + `","message":{"content":"\"cwd\":\"/in/text\" \"type\":\"ai-title\""},"sessionId":"` + idA + `"}`
	}
	cases := []struct {
		name  string
		body  string
		want  Info
		label string
	}{
		{"everything, the last of each", lines(
			rec("ai-title", "aiTitle", "First guess"), msg("/src/old"), rec("custom-title", "customTitle", "old-name"),
			rec("ai-title", "aiTitle", "Fix the hook"), rec("last-prompt", "lastPrompt", "and now the tests"),
			rec("custom-title", "customTitle", "my-session"), rec("agent-name", "agentName", "coordinator"), msg("/src/new")),
			Info{Title: "my-session", Agent: "coordinator", AITitle: "Fix the hook", LastPrompt: "and now the tests", Cwd: "/src/new"}, "my-session"},
		{"an agent name", lines(rec("agent-name", "agentName", "coordinator"), rec("ai-title", "aiTitle", "Fix the hook")),
			Info{Agent: "coordinator", AITitle: "Fix the hook"}, "coordinator"},
		{"Claude's title", lines(rec("ai-title", "aiTitle", "Fix the hook"), rec("last-prompt", "lastPrompt", "go on")),
			Info{AITitle: "Fix the hook", LastPrompt: "go on"}, "Fix the hook"},
		{"only a prompt", lines(rec("last-prompt", "lastPrompt", "why does\\nthe   DRC fail")),
			Info{LastPrompt: "why does\nthe   DRC fail"}, `"why does the DRC fail"`},
		{"nothing", lines(`{"type":"user"}`, `not json`), Info{}, "(untitled)"},
		{"before the tail", lines(rec("custom-title", "customTitle", "early"), padding(300<<10)), Info{}, "(untitled)"},
	}
	for _, tc := range cases {
		path := filepath.Join(dir, "t.jsonl")
		mkfile(t, path, tc.body)
		got := Describe(path)
		if got != tc.want {
			t.Errorf("%s: Describe = %+v, want %+v", tc.name, got, tc.want)
		}
		if got.Label() != tc.label {
			t.Errorf("%s: Label = %q, want %q", tc.name, got.Label(), tc.label)
		}
	}
	if got := Describe(filepath.Join(dir, "missing.jsonl")); got != (Info{}) {
		t.Errorf("Describe(missing) = %+v", got)
	}

	// DescribeDeep looks further back, but only when the tail names nothing.
	path := filepath.Join(dir, "deep.jsonl")
	mkfile(t, path, lines(rec("custom-title", "customTitle", "early"), msg("/src/early"), padding(300<<10)))
	if got, want := DescribeDeep(path), (Info{Title: "early", Cwd: "/src/early"}); got != want {
		t.Errorf("DescribeDeep = %+v, want %+v", got, want)
	}
	mkfile(t, path, lines(rec("custom-title", "customTitle", "early"), padding(300<<10), rec("ai-title", "aiTitle", "late")))
	if got, want := DescribeDeep(path), (Info{AITitle: "late"}); got != want {
		t.Errorf("DescribeDeep with a title in the tail = %+v, want %+v", got, want)
	}
	mkfile(t, path, lines(rec("custom-title", "customTitle", "too early"), padding(deepTailBytes+1024), msg("/src/late")))
	if got, want := DescribeDeep(path), (Info{Cwd: "/src/late"}); got != want {
		t.Errorf("DescribeDeep past its reach = %+v, want %+v", got, want)
	}
}

package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mithro/go-claude-profile/internal/sessions"
)

const (
	sidFix   = "11111111-0000-4000-8000-000000000011"
	sidAgain = "22222222-0000-4000-8000-000000000022"
	sidDocs  = "33333333-0000-4000-8000-000000000033"
)

// generated writes a session in dir (a profile's directory) that has no
// name, only the title Claude Code generated for it.
func (f *fixture) generated(dir, id, cwd, aiTitle string, age time.Duration) string {
	f.t.Helper()
	if err := os.MkdirAll(cwd, 0o755); err != nil {
		f.t.Fatal(err)
	}
	path := filepath.Join(dir, "projects", sessions.Munge(cwd), id+".jsonl")
	title, err := json.Marshal(aiTitle)
	if err != nil {
		f.t.Fatal(err)
	}
	f.write(path, fmt.Sprintf(`{"type":"user","cwd":%q}`+"\n"+`{"type":"ai-title","aiTitle":%s}`+"\n", cwd, title), 0o644)
	when := time.Now().Add(-age)
	if err := os.Chtimes(path, when, when); err != nil {
		f.t.Fatal(err)
	}
	return path
}

// titleWorld is sessionWorld with three past sessions in work that have
// only generated titles.
func titleWorld(t *testing.T) (*fixture, string) {
	f, work := sessionWorld(t)
	src := filepath.Join(f.root, "src")
	f.generated(work, sidFix, filepath.Join(src, "fix"), "Fix the login bug", 3*time.Hour)
	f.generated(work, sidAgain, filepath.Join(src, "again"), "Fix the login bug again", 4*time.Hour)
	f.generated(work, sidDocs, filepath.Join(src, "docs"), "Write the docs", 5*time.Hour)
	return f, work
}

func TestSessionsSayWhichNamesAreGenerated(t *testing.T) {
	f, work := titleWorld(t)
	f.write(filepath.Join(work, "projects", "-src-prompt", "44444444-0000-4000-8000-000000000044.jsonl"),
		`{"type":"last-prompt","lastPrompt":"do it"}`+"\n", 0o644)
	if code := f.run("claude-profile", "sessions", "--state", "all", "--json"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	var out struct {
		Sessions []map[string]any
	}
	if err := json.Unmarshal(f.out.Bytes(), &out); err != nil {
		t.Fatalf("%v\n%s", err, f.out)
	}
	got := map[string]string{}
	for _, s := range out.Sessions {
		kind, ok := s["label_kind"].(string)
		if !ok {
			t.Errorf("%v has no label_kind", s["session_id"])
		}
		got[s["session_id"].(string)] = kind + " " + s["label"].(string)
	}
	want := map[string]string{
		sidRun: "set running-one", sidSusp: "set suspended-one", sidPast: "set past-one", sidOld: "set old-one",
		// label is as it was: the title itself, with no mark.
		sidFix: "generated Fix the login bug", sidAgain: "generated Fix the login bug again", sidDocs: "generated Write the docs",
		"44444444-0000-4000-8000-000000000044": `prompt "do it"`,
	}
	for id, w := range want {
		if got[id] != w {
			t.Errorf("%s: %q, want %q", id, got[id], w)
		}
	}
	if len(got) != len(want) {
		t.Errorf("sessions: %v", got)
	}

	// The text marks a generated title with "~ ", in the last column, and
	// leaves a name as it is.
	if code := f.run("claude-profile", "sessions", "--state", "all"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	for _, line := range strings.Split(strings.TrimSpace(f.out.String()), "\n") {
		switch {
		case strings.Contains(line, sidFix):
			if !strings.HasSuffix(line, "  ~ Fix the login bug") {
				t.Errorf("a generated title is not marked: %q", line)
			}
		case strings.Contains(line, sidPast):
			if !strings.HasSuffix(line, "  past-one") {
				t.Errorf("a name: %q", line)
			}
		case strings.Contains(line, "44444444-"):
			if !strings.HasSuffix(line, `  "do it"`) {
				t.Errorf("a last prompt: %q", line)
			}
		}
	}
	if n := strings.Count(f.out.String(), "~ "); n != 3 {
		t.Errorf("%d marks, want 3:\n%s", n, f.out)
	}
}

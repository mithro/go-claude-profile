package resume

import (
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"testing"

	"github.com/mithro/go-claude-profile/internal/profile"
)

func TestRefs(t *testing.T) {
	home := t.TempDir()
	work := filepath.Join(home, ".claude-work")
	other := filepath.Join(home, ".claude-other")
	mkfile(t, filepath.Join(work, "projects", "-src", idA+".jsonl"),
		lines(title("old-name", idA), padding(10), title("my session", idA), agent("coordinator", idA), padding(10)))
	mkfile(t, filepath.Join(work, "projects", "-src", "not-a-session.jsonl"), lines(title("nope", idA)))
	mkfile(t, filepath.Join(work, "sessions", "123.json"), `{"pid":123,"sessionId":"`+idB+`","name":"running-one"}`)
	mkfile(t, filepath.Join(work, "sessions", "bad.json"), `{not json`)
	// other links to work's transcript: it is work's, and listed once.
	if err := os.MkdirAll(filepath.Join(other, "projects", "-src"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(work, "projects", "-src", idA+".jsonl"), filepath.Join(other, "projects", "-src", idA+".jsonl")); err != nil {
		t.Fatal(err)
	}
	ps := []profile.Profile{{Name: "other", Dir: other}, {Name: "work", Dir: work}}
	got := Refs(ps)
	sort.Slice(got, func(i, j int) bool { return got[i].ID < got[j].ID })
	want := []Ref{
		{Profile: "work", ID: idA, Names: []string{"my session", "coordinator"}},
		{Profile: "work", ID: idB, Names: []string{"running-one"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Refs = %+v, want %+v", got, want)
	}
}

// lastValue finds what describe finds.
func TestLastValue(t *testing.T) {
	for _, body := range []string{
		lines(title("a", idA), title("b", idA)),
		lines(title("a", idA), `{"type":"custom-title","customTitle":""}`),
		lines(padding(5), `{"type":"user","text":"\"type\":\"custom-title\""}`, title("c", idA)),
		lines(`{"type":"user","text":"\"type\":\"custom-title\""}`),
		lines(title("x", idA)) + `{"type":"custom-title","customTitle":"cut`,
		"",
	} {
		path := filepath.Join(t.TempDir(), "t.jsonl")
		mkfile(t, path, body)
		wantTitle, wantAgent := Names(path)
		buf := readTail(path, tailBytes)
		if got := lastValue(buf, "custom-title", "customTitle"); got != wantTitle {
			t.Errorf("%q: title %q, Names says %q", body, got, wantTitle)
		}
		if got := lastValue(buf, "agent-name", "agentName"); got != wantAgent {
			t.Errorf("%q: agent %q, Names says %q", body, got, wantAgent)
		}
	}
}

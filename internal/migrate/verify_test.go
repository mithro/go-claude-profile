package migrate

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// sessionFiles is how many regular files session writes for one session.
const sessionFiles = 12

func applied(t *testing.T, newID string) (p *Plan, src, dst string) {
	t.Helper()
	src, dst = filepath.Join(t.TempDir(), "src"), filepath.Join(t.TempDir(), "dst")
	tr := session(t, src)
	if err := os.Symlink("tool-results/big.json", filepath.Join(src, "projects", proj, idA, "latest")); err != nil {
		t.Fatal(err)
	}
	mkfile(t, filepath.Join(dst, "history.jsonl"), `{"display":"mine","sessionId":"`+idB+`"}`+"\n")
	p = plan(t, Request{SrcDir: src, DstDir: dst, SessionID: idA, Transcript: tr, NewID: newID})
	if err := p.Apply(); err != nil {
		t.Fatal(err)
	}
	return p, src, dst
}

func TestVerify(t *testing.T) {
	for _, newID := range []string{"", idNew} {
		p, _, _ := applied(t, newID)
		v, err := p.Verify()
		if err != nil {
			t.Fatalf("NewID %q: %v", newID, err)
		}
		if v.Files != sessionFiles+1 || v.Bytes < int64(len(transcript)) {
			t.Errorf("NewID %q: verified %+v, want %d files", newID, v, sessionFiles+1)
		}
	}
}

func TestVerifyFindsDifferences(t *testing.T) {
	// Each case damages the destination after a good copy. rel is under the
	// destination profile, with ID standing for the session's ID there.
	keepTime := func(t *testing.T, path string, change func()) {
		t.Helper()
		fi, err := os.Lstat(path)
		if err != nil {
			t.Fatal(err)
		}
		change()
		if err := os.Chtimes(path, fi.ModTime(), fi.ModTime()); err != nil {
			t.Fatal(err)
		}
	}
	cases := []struct {
		name   string
		damage func(t *testing.T, dst, id string)
		want   string
	}{
		{"content of the same length", func(t *testing.T, dst, id string) {
			path := filepath.Join(dst, "file-history", id, "abc@v1")
			keepTime(t, path, func() { mkfile(t, path, "OLD contents") })
		}, "abc@v1: content differs"},
		{"a truncated transcript", func(t *testing.T, dst, id string) {
			path := filepath.Join(dst, "projects", proj, id+".jsonl")
			keepTime(t, path, func() {
				if err := os.Truncate(path, 40); err != nil {
					t.Fatal(err)
				}
			})
		}, ".jsonl: content differs"},
		{"a missing file", func(t *testing.T, dst, id string) {
			dir := filepath.Join(dst, "projects", proj, id, "subagents")
			keepTime(t, dir, func() { os.Remove(filepath.Join(dir, "agent-a1.meta.json")) })
		}, "agent-a1.meta.json: is missing"},
		{"a missing item", func(t *testing.T, dst, id string) {
			os.RemoveAll(filepath.Join(dst, "uploads", id))
		}, "uploads"},
		{"an extra file", func(t *testing.T, dst, id string) {
			dir := filepath.Join(dst, "tasks", id)
			keepTime(t, dir, func() { mkfile(t, filepath.Join(dir, "2.json"), "{}") })
		}, "2.json: is not in the source"},
		{"a mode", func(t *testing.T, dst, id string) {
			os.Chmod(filepath.Join(dst, "projects", proj, id+".jsonl"), 0o644)
		}, "mode"},
		{"a modification time", func(t *testing.T, dst, id string) {
			path := filepath.Join(dst, "debug", id+".txt")
			os.Chtimes(path, old.Add(1), old.Add(1))
		}, "modified"},
		{"a symlink's target", func(t *testing.T, dst, id string) {
			dir := filepath.Join(dst, "projects", proj, id)
			keepTime(t, dir, func() {
				os.Remove(filepath.Join(dir, "latest"))
				os.Symlink("elsewhere", filepath.Join(dir, "latest"))
			})
		}, `latest: links to "elsewhere"`},
		{"a file where a directory was", func(t *testing.T, dst, id string) {
			path := filepath.Join(dst, "session-env", id)
			os.Remove(path)
			mkfile(t, path, "")
		}, "is a file, the source a directory"},
		{"lost prompt history", func(t *testing.T, dst, id string) {
			mkfile(t, filepath.Join(dst, "history.jsonl"), `{"display":"first","sessionId":"`+id+`"}`+"\n")
		}, "lacks the session's prompt history"},
	}
	for _, newID := range []string{"", idNew} {
		id, kind := idA, "move"
		if newID != "" {
			id, kind = newID, "fork"
		}
		for _, tc := range cases {
			t.Run(kind+"/"+tc.name, func(t *testing.T) {
				p, _, dst := applied(t, newID)
				tc.damage(t, dst, id)
				_, err := p.Verify()
				if err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Errorf("err = %v, want one with %q", err, tc.want)
				}
				if err != nil && !strings.Contains(err.Error(), "in 1 places") && tc.name != "a file where a directory was" {
					t.Errorf("more than the one difference: %v", err)
				}
			})
		}
	}
}

// A fork's record that kept the old session ID is a difference.
func TestVerifyFindsAnUnrewrittenRecord(t *testing.T) {
	p, src, _ := applied(t, idNew)
	fi, err := os.Stat(p.Transcript())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p.Transcript(), []byte(read(t, filepath.Join(src, "projects", proj, idA+".jsonl"))), 0o600); err != nil {
		t.Fatal(err)
	}
	os.Chtimes(p.Transcript(), fi.ModTime(), fi.ModTime())
	if _, err := p.Verify(); err == nil || !strings.Contains(err.Error(), "content differs") {
		t.Errorf("err = %v", err)
	}
}

func TestVerifyListsAtMostTenDifferences(t *testing.T) {
	src, dst := filepath.Join(t.TempDir(), "src"), filepath.Join(t.TempDir(), "dst")
	tr := session(t, src)
	for i := range 15 {
		mkfile(t, filepath.Join(src, "uploads", idA, "f"+string(rune('a'+i))), "x")
	}
	p := plan(t, Request{SrcDir: src, DstDir: dst, SessionID: idA, Transcript: tr})
	if err := p.Apply(); err != nil {
		t.Fatal(err)
	}
	for i := range 15 {
		path := filepath.Join(dst, "uploads", idA, "f"+string(rune('a'+i)))
		fi, _ := os.Stat(path)
		mkfile(t, path, "y")
		os.Chtimes(path, fi.ModTime(), fi.ModTime())
	}
	_, err := p.Verify()
	if err == nil || !strings.Contains(err.Error(), "in 15 places") || !strings.Contains(err.Error(), "and 5 more") || strings.Count(err.Error(), "content differs") != 10 {
		t.Errorf("err = %v", err)
	}
}

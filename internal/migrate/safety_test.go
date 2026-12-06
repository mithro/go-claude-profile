package migrate

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Each test here is a way a migration could have lost or misplaced data.

func srcDst(t *testing.T) (src, dst, tr string) {
	t.Helper()
	src, dst = filepath.Join(t.TempDir(), "src"), filepath.Join(t.TempDir(), "dst")
	return src, dst, session(t, src)
}

// What appears at the destination after the plan was made is not Apply's to
// remove when it then fails.
func TestApplyLeavesWhatItDidNotCreate(t *testing.T) {
	for name, rel := range map[string]string{
		"a file in a session directory": filepath.Join("file-history", idA, "precious"),
		"the transcript":                filepath.Join("projects", proj, idA+".jsonl"),
		"a later item":                  "security_warnings_state_" + idA + ".json",
	} {
		t.Run(name, func(t *testing.T) {
			src, dst, tr := srcDst(t)
			p := plan(t, Request{SrcDir: src, DstDir: dst, SessionID: idA, Transcript: tr})
			mkfile(t, filepath.Join(dst, rel), "someone else's")
			before := tree(t, dst)
			if err := p.Apply(); err == nil {
				t.Fatal("Apply succeeded over an existing path")
			}
			if got := read(t, filepath.Join(dst, rel)); got != "someone else's" {
				t.Errorf("%s = %q", rel, got)
			}
			if got := tree(t, dst); !equal(got, before) {
				t.Errorf("destination after the rollback:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(before, "\n"))
			}
		})
	}
}

// Modes are the source's whatever the umask, and a read-only directory does
// not stop a rollback, an undo or the removal of the source.
func TestModesAndReadOnlyDirectories(t *testing.T) {
	defer syscall.Umask(syscall.Umask(0o022))
	src, dst, tr := srcDst(t)
	wide, exe := filepath.Join(src, "file-history", idA, "wide"), filepath.Join(src, "file-history", idA, "run.sh")
	mkfile(t, wide, "w")
	mkfile(t, exe, "x")
	ro := filepath.Join(src, "file-history", idA)
	for path, mode := range map[string]os.FileMode{wide: 0o666, exe: 0o775, ro: 0o500} {
		if err := os.Chmod(path, mode); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		os.Chmod(ro, 0o700)
		os.Chmod(filepath.Join(dst, "file-history", idA), 0o700)
	})

	p := plan(t, Request{SrcDir: src, DstDir: dst, SessionID: idA, Transcript: tr})
	if err := p.Apply(); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Verify(); err != nil {
		t.Fatal(err)
	}
	for rel, want := range map[string]os.FileMode{"wide": 0o666, "run.sh": 0o775, "": 0o500} {
		fi, err := os.Stat(filepath.Join(dst, "file-history", idA, rel))
		if err != nil || fi.Mode().Perm() != want {
			t.Errorf("%q: mode %v, %v; want %v", rel, fi.Mode().Perm(), err, want)
		}
	}
	if err := p.Undo(); err != nil {
		t.Fatal(err)
	}
	if got := tree(t, dst); !equal(got, []string{"history.jsonl"}) {
		t.Errorf("after Undo the destination has:\n%s", strings.Join(got, "\n"))
	}

	// A failing Apply rolls the read-only directory back too.
	fifo := filepath.Join(src, "uploads", idA, "pipe")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	p = plan(t, Request{SrcDir: src, DstDir: dst, SessionID: idA, Transcript: tr})
	if err := p.Apply(); err == nil {
		t.Fatal("Apply copied a FIFO")
	}
	if got := tree(t, dst); !equal(got, []string{"history.jsonl"}) {
		t.Errorf("after the rollback the destination has:\n%s", strings.Join(got, "\n"))
	}
	os.Remove(fifo)

	// And a move removes it from the source.
	p = plan(t, Request{SrcDir: src, DstDir: dst, SessionID: idA, Transcript: tr})
	if err := p.Apply(); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Verify(); err != nil {
		t.Fatal(err)
	}
	if err := p.RemoveSource(); err != nil {
		t.Fatal(err)
	}
	if exists(ro) {
		t.Error("the read-only directory is still in the source")
	}
}

// Undo leaves what something else put into a directory Apply made.
func TestUndoLeavesOthersFiles(t *testing.T) {
	p, _, dst := applied(t, "")
	other := filepath.Join(dst, "projects", proj, idB+".jsonl")
	mkfile(t, other, "{}\n")
	if err := p.Undo(); err != nil {
		t.Fatal(err)
	}
	if got := tree(t, dst); !equal(got, []string{"history.jsonl", "projects/", "projects/" + proj + "/", "projects/" + proj + "/" + idB + ".jsonl"}) {
		t.Errorf("after Undo the destination has:\n%s", strings.Join(got, "\n"))
	}
}

// A destination directory that is a symlink into the source profile would
// put the "migrated" session beside the original.
func TestRefusesADestinationInsideTheSource(t *testing.T) {
	for name, link := range map[string][2]string{
		"the project directory": {filepath.Join("projects", proj), filepath.Join("projects", proj)},
		"projects":              {"projects", "projects"},
		"a state directory":     {"file-history", "file-history"},
	} {
		for _, newID := range []string{"", idNew} {
			t.Run(name+" "+newID, func(t *testing.T) {
				src, dst, tr := srcDst(t)
				at := filepath.Join(dst, link[0])
				if err := os.MkdirAll(filepath.Dir(at), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(filepath.Join(src, link[1]), at); err != nil {
					t.Fatal(err)
				}
				before := tree(t, src)
				_, err := New(Request{SrcDir: src, DstDir: dst, SessionID: idA, Transcript: tr, NewID: newID})
				if err == nil || !strings.Contains(err.Error(), "is a link into the source profile") {
					t.Fatalf("New: %v", err)
				}
				if got := tree(t, src); !equal(got, before) {
					t.Error("the source changed")
				}
			})
		}
	}
	// A link that leads elsewhere (another disk, say) is the user's business.
	src, dst, tr := srcDst(t)
	elsewhere := filepath.Join(t.TempDir(), "big-disk")
	if err := os.MkdirAll(elsewhere, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dst, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, filepath.Join(dst, "projects")); err != nil {
		t.Fatal(err)
	}
	p := plan(t, Request{SrcDir: src, DstDir: dst, SessionID: idA, Transcript: tr})
	if err := p.Apply(); err != nil {
		t.Fatal(err)
	}
	if !exists(filepath.Join(elsewhere, proj, idA+".jsonl")) {
		t.Error("the transcript did not follow the link")
	}
}

// A source written after it was verified is not what the destination has.
func TestRemoveSourceRefusesAChangedSource(t *testing.T) {
	for name, change := range map[string]func(t *testing.T, src string){
		"the transcript grew": func(t *testing.T, src string) {
			f, err := os.OpenFile(filepath.Join(src, "projects", proj, idA+".jsonl"), os.O_APPEND|os.O_WRONLY, 0)
			if err != nil {
				t.Fatal(err)
			}
			f.WriteString(line("user", idA, `,"message":"one more"`))
			f.Close()
		},
		"a file was rewritten in place": func(t *testing.T, src string) {
			path := filepath.Join(src, "tasks", idA, "1.json")
			if err := os.WriteFile(path, []byte(`{"id":"2"}`), 0o644); err != nil {
				t.Fatal(err)
			}
			os.Chtimes(path, time.Now().Add(time.Hour), time.Now().Add(time.Hour))
		},
		"a file was added": func(t *testing.T, src string) {
			mkfile(t, filepath.Join(src, "projects", proj, idA, "subagents", "agent-new.jsonl"), "{}\n")
		},
		"a file was removed": func(t *testing.T, src string) {
			os.Remove(filepath.Join(src, "debug", idA+".txt"))
		},
	} {
		t.Run(name, func(t *testing.T) {
			p, src, _ := applied(t, "")
			if _, err := p.Verify(); err != nil {
				t.Fatal(err)
			}
			change(t, src)
			before := tree(t, src)
			if err := p.RemoveSource(); !errors.Is(err, ErrSourceChanged) {
				t.Fatalf("RemoveSource: %v", err)
			}
			if got := tree(t, src); !equal(got, before) {
				t.Errorf("something was removed from the source:\n%s", strings.Join(got, "\n"))
			}
		})
	}
	// Unchanged, it goes.
	p, src, _ := applied(t, "")
	if _, err := p.Verify(); err != nil {
		t.Fatal(err)
	}
	if err := p.RemoveSource(); err != nil || exists(filepath.Join(src, "projects", proj, idA+".jsonl")) {
		t.Errorf("RemoveSource: %v", err)
	}
}

// A registry entry that cannot be read as expected counts as running: the
// mistake the other way deletes what a running Claude is writing.
func TestRunningErrsTowardsRunning(t *testing.T) {
	for name, tc := range map[string]struct {
		file, body, stat string
		want             int
	}{
		"procStart is a number":      {"100.json", `{"pid":100,"sessionId":"` + idA + `","procStart":5000}`, "100 (claude) S 1 2 3 4 5 6 7 8 9 10 11 12 13 14 15 16 17 18 5000 23\n", 100},
		"that number does not match": {"100.json", `{"pid":100,"sessionId":"` + idA + `","procStart":5000}`, "100 (claude) S 1 2 3 4 5 6 7 8 9 10 11 12 13 14 15 16 17 18 7777 23\n", 0},
		"pid is a string":            {"100.json", `{"pid":"100","sessionId":"` + idA + `","procStart":"5000"}`, "100 (claude) S 1 2 3 4 5 6 7 8 9 10 11 12 13 14 15 16 17 18 5000 23\n", 100},
		"no pid: the file's name":    {"100.json", `{"sessionId":"` + idA + `"}`, "100 (claude) S 1\n", 100},
		"sessionId is nested":        {"100.json", `{"pid":100,"session":{"id":"` + idA + `"},"procStart":"1"}`, "100 (claude) S 1 2 3 4 5 6 7 8 9 10 11 12 13 14 15 16 17 18 9 23\n", 100},
		"not JSON":                   {"100.json", `pid=100 session=` + idA, "100 (claude) S 1\n", 100},
		"a short stat":               {"100.json", `{"pid":100,"sessionId":"` + idA + `","procStart":"5000"}`, "100 (claude) S 1\n", 100},
		"a stat without a command":   {"100.json", `{"pid":100,"sessionId":"` + idA + `","procStart":"5000"}`, "garbage\n", 100},
		"not JSON, and exited":       {"100.json", `pid=100 session=` + idA, "", 0},
		"another session":            {"100.json", `{"pid":100,"sessionId":"` + idB + `"}`, "100 (claude) S 1\n", 0},
		"not a registry file":        {"100.txt", `{"pid":100,"sessionId":"` + idA + `"}`, "100 (claude) S 1\n", 0},
	} {
		t.Run(name, func(t *testing.T) {
			dir, proc := filepath.Join(t.TempDir(), "p[1]*"), filepath.Join(t.TempDir(), "proc")
			mkfile(t, filepath.Join(dir, "sessions", tc.file), tc.body)
			if tc.stat != "" {
				mkfile(t, filepath.Join(proc, "100", "stat"), tc.stat)
			}
			if pid, ok := Running(dir, proc, idA); pid != tc.want || ok != (tc.want != 0) {
				t.Errorf("Running = %d, %v; want %d", pid, ok, tc.want)
			}
		})
	}
}

// A fork rewrites the ID however the JSON is spaced, and leaves the user's
// own files (uploads, file history) byte for byte.
func TestForkRewritesSpacedJSONAndLeavesUserFiles(t *testing.T) {
	src, dst, tr := srcDst(t)
	pretty := "{\n  \"sessionId\": \"" + idA + "\",\n  \"session_id\" :\t\"" + idA + "\",\n  \"note\": \"\\\"sessionId\\\": \\\"" + idA + "\\\"\",\n  \"other\": \"" + idA + "\"\n}\n"
	mkfile(t, filepath.Join(src, "tasks", idA, "pretty.json"), pretty)
	quoting := `{"sessionId":"` + idA + `"}` + "\n"
	mkfile(t, filepath.Join(src, "uploads", idA, "export.json"), quoting)
	mkfile(t, filepath.Join(src, "file-history", idA, "data.jsonl@v1"), quoting)
	p := plan(t, Request{SrcDir: src, DstDir: dst, SessionID: idA, Transcript: tr, NewID: idNew})
	if err := p.Apply(); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Verify(); err != nil {
		t.Fatal(err)
	}
	want := "{\n  \"sessionId\": \"" + idNew + "\",\n  \"session_id\" :\t\"" + idNew + "\",\n  \"note\": \"\\\"sessionId\\\": \\\"" + idA + "\\\"\",\n  \"other\": \"" + idA + "\"\n}\n"
	if got := read(t, filepath.Join(dst, "tasks", idNew, "pretty.json")); got != want {
		t.Errorf("pretty.json:\n%s\nwant:\n%s", got, want)
	}
	for _, rel := range []string{filepath.Join("uploads", idNew, "export.json"), filepath.Join("file-history", idNew, "data.jsonl@v1")} {
		if got := read(t, filepath.Join(dst, rel)); got != quoting {
			t.Errorf("%s was changed: %q", rel, got)
		}
	}
}

// Verify reads a fork's records as JSON, apart from the code that wrote them.
func TestStaleID(t *testing.T) {
	dir := t.TempDir()
	for name, tc := range map[string]struct {
		file, body string
		want       bool
	}{
		"a record":            {"t.jsonl", line("user", idNew, "") + line("user", idA, ""), true},
		"nested":              {"t.jsonl", `{"a":[{"b":{"session_id":"` + idA + `"}}]}` + "\n", true},
		"spaced":              {"t.json", "{\n \"sessionId\" : \"" + idA + "\"\n}", true},
		"no final newline":    {"t.jsonl", line("user", idNew, "") + `{"sessionId":"` + idA + `"}`, true},
		"all rewritten":       {"t.jsonl", line("user", idNew, "") + line("user", idNew, ""), false},
		"only in text":        {"t.jsonl", line("user", idNew, `,"message":"\"sessionId\":\"`+idA+`\" and `+idA+`"`), false},
		"under another key":   {"t.jsonl", `{"parent":"` + idA + `","sessionId":"` + idNew + `"}` + "\n", false},
		"not JSON":            {"t.jsonl", `"sessionId":"` + idA + `"` + "\n", false},
		"a JSON file, not it": {"t.json", `{"sessionId":"` + idNew + `"}`, false},
	} {
		path := filepath.Join(dir, tc.file)
		mkfile(t, path, tc.body)
		if got, err := staleID(path, idA); err != nil || got != tc.want {
			t.Errorf("%s: staleID = %v, %v; want %v", name, got, err, tc.want)
		}
	}
}

// The prompt history starts its own line, and comes back to a profile once.
func TestHistoryLines(t *testing.T) {
	src, dst, tr := srcDst(t)
	mkfile(t, filepath.Join(dst, "history.jsonl"), `{"display":"mine","sessionId":"`+idB+`"}`) // no newline
	p := plan(t, Request{SrcDir: src, DstDir: dst, SessionID: idA, Transcript: tr})
	if err := p.Apply(); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Verify(); err != nil {
		t.Fatal(err)
	}
	want := `{"display":"mine","sessionId":"` + idB + `"}` + "\n" +
		`{"display":"first","sessionId":"` + idA + `"}` + "\n" +
		`{"display":"second","sessionId":"` + idA + `"}` + "\n"
	if got := read(t, filepath.Join(dst, "history.jsonl")); got != want {
		t.Errorf("history.jsonl = %q\nwant %q", got, want)
	}
	if err := p.RemoveSource(); err != nil {
		t.Fatal(err)
	}
	// There and back again: the source still has the lines it kept.
	srcHistory := read(t, filepath.Join(src, "history.jsonl"))
	back := plan(t, Request{SrcDir: dst, DstDir: src, SessionID: idA, Transcript: filepath.Join(dst, "projects", proj, idA+".jsonl")})
	if err := back.Apply(); err != nil {
		t.Fatal(err)
	}
	if _, err := back.Verify(); err != nil {
		t.Fatal(err)
	}
	if got := read(t, filepath.Join(src, "history.jsonl")); got != srcHistory {
		t.Errorf("history.jsonl after the round trip = %q\nwant %q", got, srcHistory)
	}
}

// A profile's path may hold the characters a glob pattern gives meaning to.
func TestProfilePathsWithGlobCharacters(t *testing.T) {
	root := t.TempDir()
	src, dst := filepath.Join(root, "src [a-z]*?"), filepath.Join(root, "dst [0-9]*?")
	tr := session(t, src)
	// The session is already at the destination, in another project.
	mkfile(t, filepath.Join(dst, "projects", "-elsewhere", idA+".jsonl"), "{}\n")
	if _, err := New(Request{SrcDir: src, DstDir: dst, SessionID: idA, Transcript: tr}); err == nil || !strings.Contains(err.Error(), "already in the destination") {
		t.Fatalf("New: %v", err)
	}
	os.RemoveAll(filepath.Join(dst, "projects"))
	p := plan(t, Request{SrcDir: src, DstDir: dst, SessionID: idA, Transcript: tr})
	if err := p.Apply(); err != nil {
		t.Fatal(err)
	}
	// The todos and the old agent transcript are found by name.
	for _, rel := range []string{filepath.Join("todos", idA+"-agent-"+idA+".json"), filepath.Join("projects", proj, "agent-old1.jsonl")} {
		if !exists(filepath.Join(dst, rel)) {
			t.Errorf("%s was not migrated", rel)
		}
	}
}

func TestSameTime(t *testing.T) {
	at := time.Date(2026, 3, 4, 5, 6, 7, 123456789, time.UTC)
	for _, tc := range []struct {
		dst  time.Time
		want bool
	}{
		{at, true},
		{at.Truncate(time.Microsecond), true},
		{at.Truncate(time.Second), true},
		{at.Truncate(2 * time.Second), true}, // 5:06:06
		{at.Add(time.Nanosecond), false},
		{at.Truncate(time.Second).Add(time.Second), false},
		{at.Add(-time.Hour), false},
	} {
		if got := sameTime(at, tc.dst); got != tc.want {
			t.Errorf("sameTime(%v, %v) = %v", at, tc.dst, got)
		}
	}
}

// Both profiles may link a project directory to one shared place: the
// destination is then the source, by another route.
func TestRefusesADestinationThatIsTheSourceDirectory(t *testing.T) {
	for _, newID := range []string{"", idNew} {
		root := t.TempDir()
		src, dst, shared := filepath.Join(root, "src"), filepath.Join(root, "dst"), filepath.Join(root, "shared", proj)
		tr := session(t, src)
		if err := os.MkdirAll(filepath.Dir(shared), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(filepath.Join(src, "projects", proj), shared); err != nil {
			t.Fatal(err)
		}
		mkfile(t, filepath.Join(dst, "keep"), "")
		for _, profile := range []string{src, dst} {
			if err := os.MkdirAll(filepath.Join(profile, "projects"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(shared, filepath.Join(profile, "projects", proj)); err != nil {
				t.Fatal(err)
			}
		}
		before := tree(t, root)
		// The transcript as resume hands it over: resolved.
		_, err := New(Request{SrcDir: src, DstDir: dst, SessionID: idA, Transcript: filepath.Join(shared, filepath.Base(tr)), NewID: newID})
		if err == nil || !(strings.Contains(err.Error(), "are the same directory") || strings.Contains(err.Error(), "already")) {
			t.Errorf("NewID %q: New: %v", newID, err)
		}
		if newID != "" && (err == nil || !strings.Contains(err.Error(), "are the same directory")) {
			t.Errorf("a fork: New: %v", err)
		}
		if got := tree(t, root); !equal(got, before) {
			t.Error("something changed")
		}
	}
}

// Undo leaves a file that was written after Apply made it: a Claude resumed
// the session at the destination and put a turn in it.
func TestUndoLeavesAFileWrittenSince(t *testing.T) {
	p, _, dst := applied(t, "")
	tr := filepath.Join(dst, "projects", proj, idA+".jsonl")
	f, err := os.OpenFile(tr, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	f.WriteString(line("user", idA, `,"message":"typed at the destination"`))
	f.Close()
	if err := p.Undo(); err == nil || !strings.Contains(err.Error(), "was written after it was copied") {
		t.Fatalf("Undo: %v", err)
	}
	if got := tree(t, dst); !equal(got, []string{"history.jsonl", "projects/", "projects/" + proj + "/", "projects/" + proj + "/" + idA + ".jsonl"}) {
		t.Errorf("after Undo the destination has:\n%s", strings.Join(got, "\n"))
	}
	if !strings.Contains(read(t, tr), "typed at the destination") {
		t.Error("the turn is gone")
	}
}

// After a Verify that failed, RemoveSource removes nothing.
func TestRemoveSourceRefusesAfterAFailedVerify(t *testing.T) {
	p, src, dst := applied(t, "")
	if _, err := p.Verify(); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dst, "debug", idA+".txt")); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Verify(); err == nil {
		t.Fatal("Verify passed a damaged copy")
	}
	before := tree(t, src)
	if err := p.RemoveSource(); err == nil || !strings.Contains(err.Error(), "did not verify") {
		t.Fatalf("RemoveSource: %v", err)
	}
	if got := tree(t, src); !equal(got, before) {
		t.Error("something was removed from the source")
	}
}

// A live process whose registry entry cannot be read may have any session.
func TestRunningWithAnUnreadableEntry(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root reads every file")
	}
	dir, proc := filepath.Join(t.TempDir(), "p"), filepath.Join(t.TempDir(), "proc")
	entry := filepath.Join(dir, "sessions", "100.json")
	mkfile(t, entry, `{"pid":100,"sessionId":"`+idB+`"}`)
	if err := os.Chmod(entry, 0); err != nil {
		t.Fatal(err)
	}
	if _, ok := Running(dir, proc, idA); ok {
		t.Error("an exited process counts")
	}
	mkfile(t, filepath.Join(proc, "100", "stat"), "100 (claude) S 1\n")
	if pid, ok := Running(dir, proc, idA); !ok || pid != 100 {
		t.Errorf("Running = %d, %v; want 100, true", pid, ok)
	}
}

func TestReIDLeavesALongerKey(t *testing.T) {
	in := `{"x\"sessionId":"` + idA + `","sessionId":"` + idA + `"}`
	want := `{"x\"sessionId":"` + idA + `","sessionId":"` + idNew + `"}`
	if got := string(reID([]byte(in), idA, idNew)); got != want {
		t.Errorf("reID = %s\nwant   %s", got, want)
	}
}

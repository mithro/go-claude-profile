package migrate

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"testing"
	"time"
)

const (
	idA   = "11111111-2222-3333-4444-555555555555"
	idB   = "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"
	idNew = "99999999-8888-7777-6666-555555555555"
	proj  = "-home-me-src"
)

var old = time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)

func mkfile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

// tree lists every path under root, relative, directories with a trailing /.
func tree(t *testing.T, root string) []string {
	t.Helper()
	var out []string
	err := filepath.Walk(root, func(p string, fi os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		if rel == "." {
			return nil
		}
		if fi.IsDir() {
			rel += "/"
		}
		out = append(out, rel)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(out)
	return out
}

func line(typ, id, rest string) string {
	return `{"type":"` + typ + `","sessionId":"` + id + `"` + rest + `}` + "\n"
}

// The transcript of idA. One message quotes the session ID fields as text,
// which must survive a fork unchanged.
var transcript = line("custom-title", idA, `,"customTitle":"my-session"`) +
	line("user", idA, `,"session_id":"`+idA+`","message":"see \"sessionId\":\"`+idA+`\" and `+idA+`"`) +
	line("assistant", idA, `,"message":"ok"`)

// session writes every kind of file a session has into profile dir, plus
// another session and project files that are not part of it.
func session(t *testing.T, dir string) (transcriptPath string) {
	t.Helper()
	pd := filepath.Join(dir, "projects", proj)
	transcriptPath = filepath.Join(pd, idA+".jsonl")
	mkfile(t, transcriptPath, transcript)
	mkfile(t, filepath.Join(pd, idA, "subagents", "agent-a1.jsonl"), line("user", idA, `,"agentId":"a1"`))
	mkfile(t, filepath.Join(pd, idA, "subagents", "agent-a1.meta.json"), `{"agentType":"x"}`)
	mkfile(t, filepath.Join(pd, idA, "tool-results", "big.json"), `{"sessionId":"`+idA+`"}`)
	mkfile(t, filepath.Join(pd, idA, "session-memory", "summary.md"), "summary of "+idA)
	mkfile(t, filepath.Join(pd, "agent-old1.jsonl"), line("user", idA, `,"agentId":"old1"`))
	mkfile(t, filepath.Join(pd, "agent-old2.jsonl"), line("user", idB, `,"agentId":"old2"`))
	mkfile(t, filepath.Join(pd, idB+".jsonl"), line("user", idB, ""))
	mkfile(t, filepath.Join(pd, "memory", "MEMORY.md"), "project memory")
	mkfile(t, filepath.Join(dir, "file-history", idA, "abc@v1"), "old contents")
	mkfile(t, filepath.Join(dir, "file-history", idB, "abc@v1"), "other")
	if err := os.MkdirAll(filepath.Join(dir, "session-env", idA), 0o755); err != nil {
		t.Fatal(err)
	}
	mkfile(t, filepath.Join(dir, "uploads", idA, "image.png"), "png")
	mkfile(t, filepath.Join(dir, "tasks", idA, "1.json"), `{"id":"1"}`)
	mkfile(t, filepath.Join(dir, "todos", idA+"-agent-"+idA+".json"), "[]")
	mkfile(t, filepath.Join(dir, "todos", idB+"-agent-"+idB+".json"), "[]")
	mkfile(t, filepath.Join(dir, "debug", idA+".txt"), "debug log")
	mkfile(t, filepath.Join(dir, "security_warnings_state_"+idA+".json"), `{}`)
	mkfile(t, filepath.Join(dir, "history.jsonl"),
		`{"display":"first","sessionId":"`+idA+`"}`+"\n"+
			`{"display":"other","sessionId":"`+idB+`"}`+"\n"+
			`{"display":"second","sessionId":"`+idA+`"}`+"\n")
	if err := os.Chmod(transcriptPath, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(transcriptPath, old, old); err != nil {
		t.Fatal(err)
	}
	return transcriptPath
}

// sessionPaths is what belongs to session id, as session lays it out.
func sessionPaths(id string) []string {
	return []string{
		"debug/" + id + ".txt",
		"file-history/" + id + "/",
		"file-history/" + id + "/abc@v1",
		"projects/" + proj + "/" + id + ".jsonl",
		"projects/" + proj + "/" + id + "/",
		"projects/" + proj + "/" + id + "/session-memory/",
		"projects/" + proj + "/" + id + "/session-memory/summary.md",
		"projects/" + proj + "/" + id + "/subagents/",
		"projects/" + proj + "/" + id + "/subagents/agent-a1.jsonl",
		"projects/" + proj + "/" + id + "/subagents/agent-a1.meta.json",
		"projects/" + proj + "/" + id + "/tool-results/",
		"projects/" + proj + "/" + id + "/tool-results/big.json",
		"projects/" + proj + "/agent-old1.jsonl",
		"security_warnings_state_" + id + ".json",
		"session-env/" + id + "/",
		"tasks/" + id + "/",
		"tasks/" + id + "/1.json",
		"todos/" + id + "-agent-" + id + ".json",
		"uploads/" + id + "/",
		"uploads/" + id + "/image.png",
	}
}

// only keeps the paths that are in want or under one of its directories'
// parents, dropping the parent directories themselves and history.jsonl.
func only(paths []string, drop ...string) []string {
	var out []string
	for _, p := range paths {
		skip := false
		for _, d := range drop {
			if p == d {
				skip = true
			}
		}
		if !skip {
			out = append(out, p)
		}
	}
	return out
}

var parents = []string{"debug/", "file-history/", "projects/", "projects/" + proj + "/", "session-env/", "tasks/", "todos/", "uploads/", "history.jsonl"}

func plan(t *testing.T, r Request) *Plan {
	t.Helper()
	p, err := New(r)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func equal(a, b []string) bool {
	return strings.Join(a, "\n") == strings.Join(b, "\n")
}

func TestMove(t *testing.T) {
	src, dst := filepath.Join(t.TempDir(), "src"), filepath.Join(t.TempDir(), "dst")
	tr := session(t, src)
	mkfile(t, filepath.Join(dst, "history.jsonl"), `{"display":"mine","sessionId":"`+idB+`"}`+"\n")
	before := tree(t, src)

	p := plan(t, Request{SrcDir: src, DstDir: dst, SessionID: idA, Transcript: tr})
	if p.TargetID() != idA {
		t.Errorf("TargetID = %s", p.TargetID())
	}
	if want := filepath.Join(dst, "projects", proj, idA+".jsonl"); p.Transcript() != want {
		t.Errorf("Transcript = %s, want %s", p.Transcript(), want)
	}
	if exists(filepath.Join(dst, "projects")) {
		t.Fatal("New wrote to the destination")
	}
	if err := p.Apply(); err != nil {
		t.Fatal(err)
	}
	if got := tree(t, src); !equal(got, before) {
		t.Errorf("Apply changed the source:\n%s", strings.Join(got, "\n"))
	}
	if got, want := only(tree(t, dst), parents...), sessionPaths(idA); !equal(got, want) {
		t.Errorf("destination:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if got := read(t, p.Transcript()); got != transcript {
		t.Errorf("transcript changed:\n%s", got)
	}
	fi, err := os.Stat(p.Transcript())
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 || !fi.ModTime().Equal(old) {
		t.Errorf("transcript mode %v mtime %v, want 0600 %v", fi.Mode().Perm(), fi.ModTime(), old)
	}
	wantHist := `{"display":"mine","sessionId":"` + idB + `"}` + "\n" +
		`{"display":"first","sessionId":"` + idA + `"}` + "\n" +
		`{"display":"second","sessionId":"` + idA + `"}` + "\n"
	if got := read(t, filepath.Join(dst, "history.jsonl")); got != wantHist {
		t.Errorf("history.jsonl = %q", got)
	}

	if err := p.RemoveSource(); err != nil {
		t.Fatal(err)
	}
	var want []string
	for _, e := range before {
		keep := true
		for _, s := range sessionPaths(idA) {
			if e == s {
				keep = false
			}
		}
		if keep {
			want = append(want, e)
		}
	}
	if got := tree(t, src); !equal(got, want) {
		t.Errorf("source after the move:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestCopyGetsNewID(t *testing.T) {
	src, dst := filepath.Join(t.TempDir(), "src"), filepath.Join(t.TempDir(), "dst")
	tr := session(t, src)
	before := tree(t, src)
	p := plan(t, Request{SrcDir: src, DstDir: dst, SessionID: idA, Transcript: tr, NewID: idNew})
	if p.TargetID() != idNew {
		t.Errorf("TargetID = %s", p.TargetID())
	}
	if err := p.Apply(); err != nil {
		t.Fatal(err)
	}
	if got := tree(t, src); !equal(got, before) {
		t.Errorf("the copy changed the source:\n%s", strings.Join(got, "\n"))
	}
	if read(t, tr) != transcript {
		t.Error("the copy changed the source transcript")
	}
	if got, want := only(tree(t, dst), parents...), sessionPaths(idNew); !equal(got, want) {
		t.Errorf("destination:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	pd := filepath.Join(dst, "projects", proj)
	// Structure gets the new ID; text that only quotes the old one is kept.
	want := line("custom-title", idNew, `,"customTitle":"my-session"`) +
		line("user", idNew, `,"session_id":"`+idNew+`","message":"see \"sessionId\":\"`+idA+`\" and `+idA+`"`) +
		line("assistant", idNew, `,"message":"ok"`)
	if got := read(t, filepath.Join(pd, idNew+".jsonl")); got != want {
		t.Errorf("transcript:\n%s\nwant:\n%s", got, want)
	}
	if got := read(t, filepath.Join(pd, idNew, "subagents", "agent-a1.jsonl")); got != line("user", idNew, `,"agentId":"a1"`) {
		t.Errorf("subagent transcript: %s", got)
	}
	if got := read(t, filepath.Join(pd, "agent-old1.jsonl")); got != line("user", idNew, `,"agentId":"old1"`) {
		t.Errorf("old subagent transcript: %s", got)
	}
	// Payloads are not rewritten.
	if got := read(t, filepath.Join(pd, idNew, "tool-results", "big.json")); got != `{"sessionId":"`+idA+`"}` {
		t.Errorf("tool result: %s", got)
	}
	if got := read(t, filepath.Join(pd, idNew, "session-memory", "summary.md")); got != "summary of "+idA {
		t.Errorf("session memory: %s", got)
	}
	wantHist := `{"display":"first","sessionId":"` + idNew + `"}` + "\n" +
		`{"display":"second","sessionId":"` + idNew + `"}` + "\n"
	if got := read(t, filepath.Join(dst, "history.jsonl")); got != wantHist {
		t.Errorf("history.jsonl = %q", got)
	}
	fi, err := os.Stat(filepath.Join(pd, idNew+".jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 || !fi.ModTime().Equal(old) {
		t.Errorf("transcript mode %v mtime %v", fi.Mode().Perm(), fi.ModTime())
	}
}

func TestTranscriptOnly(t *testing.T) {
	src, dst := filepath.Join(t.TempDir(), "src"), filepath.Join(t.TempDir(), "dst")
	tr := filepath.Join(src, "projects", proj, idA+".jsonl")
	mkfile(t, tr, transcript)
	p := plan(t, Request{SrcDir: src, DstDir: dst, SessionID: idA, Transcript: tr})
	if len(p.Items) != 1 {
		t.Fatalf("items = %+v", p.Items)
	}
	if err := p.Apply(); err != nil {
		t.Fatal(err)
	}
	if exists(filepath.Join(dst, "history.jsonl")) {
		t.Error("an empty history was written")
	}
	if err := p.RemoveSource(); err != nil {
		t.Fatal(err)
	}
	if exists(tr) || !exists(p.Transcript()) {
		t.Error("the transcript did not move")
	}
	if exists(filepath.Dir(tr)) || !exists(filepath.Join(src, "projects")) {
		t.Error("the emptied project directory was left, or more than it was removed")
	}
}

func TestSymlinksAreRecreated(t *testing.T) {
	src, dst := filepath.Join(t.TempDir(), "src"), filepath.Join(t.TempDir(), "dst")
	tr := session(t, src)
	link := filepath.Join(src, "projects", proj, idA, "latest")
	if err := os.Symlink("tool-results/big.json", link); err != nil {
		t.Fatal(err)
	}
	p := plan(t, Request{SrcDir: src, DstDir: dst, SessionID: idA, Transcript: tr})
	if err := p.Apply(); err != nil {
		t.Fatal(err)
	}
	got, err := os.Readlink(filepath.Join(dst, "projects", proj, idA, "latest"))
	if err != nil || got != "tool-results/big.json" {
		t.Errorf("symlink = %q, %v", got, err)
	}
}

func TestRefusesAnExistingDestination(t *testing.T) {
	cases := []struct {
		name, path string
		newID      string
	}{
		{"the transcript", filepath.Join("projects", proj, idA+".jsonl"), ""},
		{"a transcript in another project", filepath.Join("projects", "-elsewhere", idA+".jsonl"), ""},
		{"checkpoints", filepath.Join("file-history", idA, "abc@v1"), ""},
		{"the fork's transcript", filepath.Join("projects", "-elsewhere", idNew+".jsonl"), idNew},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src, dst := filepath.Join(t.TempDir(), "src"), filepath.Join(t.TempDir(), "dst")
			tr := session(t, src)
			mkfile(t, filepath.Join(dst, tc.path), "already here")
			before := tree(t, dst)
			_, err := New(Request{SrcDir: src, DstDir: dst, SessionID: idA, Transcript: tr, NewID: tc.newID})
			if err == nil || !strings.Contains(err.Error(), "already") {
				t.Errorf("err = %v", err)
			}
			if got := tree(t, dst); !equal(got, before) {
				t.Errorf("destination changed:\n%s", strings.Join(got, "\n"))
			}
		})
	}
}

func TestRejectsBadRequests(t *testing.T) {
	src, dst := filepath.Join(t.TempDir(), "src"), filepath.Join(t.TempDir(), "dst")
	tr := session(t, src)
	cases := []Request{
		{SrcDir: src, DstDir: dst, SessionID: idA, Transcript: tr, NewID: idA},
		{SrcDir: src, DstDir: dst, SessionID: idA, Transcript: tr, NewID: "not-a-uuid"},
		{SrcDir: src, DstDir: dst, SessionID: "../x", Transcript: tr},
		{SrcDir: src, DstDir: dst, SessionID: idB, Transcript: tr},
		{SrcDir: src, DstDir: dst, SessionID: idA, Transcript: filepath.Join(src, "projects", proj, "missing.jsonl")},
	}
	for _, r := range cases {
		if _, err := New(r); err == nil {
			t.Errorf("New(%+v) succeeded", r)
		}
	}
}

func TestApplyRollsBack(t *testing.T) {
	src, dst := filepath.Join(t.TempDir(), "src"), filepath.Join(t.TempDir(), "dst")
	tr := session(t, src)
	mkfile(t, filepath.Join(dst, "history.jsonl"), "{}\n")
	mkfile(t, filepath.Join(dst, "projects", "-other", "keep.jsonl"), "{}\n")
	// A FIFO cannot be copied: the apply fails after other paths were copied.
	if err := syscall.Mkfifo(filepath.Join(src, "uploads", idA, "pipe"), 0o600); err != nil {
		t.Fatal(err)
	}
	srcBefore, dstBefore := tree(t, src), tree(t, dst)
	p := plan(t, Request{SrcDir: src, DstDir: dst, SessionID: idA, Transcript: tr})
	if err := p.Apply(); err == nil {
		t.Fatal("Apply succeeded")
	}
	if got := tree(t, dst); !equal(got, dstBefore) {
		t.Errorf("destination after the rollback:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(dstBefore, "\n"))
	}
	if got := read(t, filepath.Join(dst, "history.jsonl")); got != "{}\n" {
		t.Errorf("history.jsonl = %q", got)
	}
	if got := tree(t, src); !equal(got, srcBefore) {
		t.Error("the source changed")
	}
}

func TestRunning(t *testing.T) {
	dir, proc := filepath.Join(t.TempDir(), "p"), filepath.Join(t.TempDir(), "proc")
	stat := func(pid, start string) {
		// comm may hold spaces and parentheses; starttime is field 22.
		mkfile(t, filepath.Join(proc, pid, "stat"), pid+" (cl) au (de) S 1 2 3 4 5 6 7 8 9 10 11 12 13 14 15 16 17 18 "+start+" 23 24\n")
	}
	reg := func(pid, id, start string) {
		body := `{"pid":` + pid + `,"sessionId":"` + id + `"`
		if start != "" {
			body += `,"procStart":"` + start + `"`
		}
		mkfile(t, filepath.Join(dir, "sessions", pid+".json"), body+"}")
	}
	reg("100", idA, "5000") // exited: no /proc/100
	if pid, ok := Running(dir, proc, idA); ok {
		t.Errorf("an exited session is running as %d", pid)
	}
	stat("100", "7777") // the PID was reused by another process
	if _, ok := Running(dir, proc, idA); ok {
		t.Error("a reused PID counts as running")
	}
	reg("200", idA, "6000")
	stat("200", "6000")
	if pid, ok := Running(dir, proc, idA); !ok || pid != 200 {
		t.Errorf("Running = %d, %v; want 200, true", pid, ok)
	}
	if _, ok := Running(dir, proc, idB); ok {
		t.Error("another session is running")
	}
	reg("300", idB, "") // an entry without procStart: alive is enough
	stat("300", "1")
	if pid, ok := Running(dir, proc, idB); !ok || pid != 300 {
		t.Errorf("Running = %d, %v; want 300, true", pid, ok)
	}
}

func TestRestricted(t *testing.T) {
	dir := t.TempDir()
	plain := filepath.Join(dir, "plain.jsonl")
	mkfile(t, plain, line("session-owner", idA, `,"accountUuid":"a","organizationUuid":"o"`)+
		line("user", idA, `,"message":"\"type\":\"session-owner\" \"restricted\""`))
	if Restricted(plain) {
		t.Error("an unrestricted session is restricted")
	}
	held := filepath.Join(dir, "held.jsonl")
	mkfile(t, held, line("user", idA, "")+line("session-owner", idA, `,"accountUuid":"a","restricted":["ldr"]`))
	if !Restricted(held) {
		t.Error("a restricted session is not")
	}
	if Restricted(filepath.Join(dir, "missing.jsonl")) {
		t.Error("a missing transcript is restricted")
	}
}

func TestNewID(t *testing.T) {
	a, err := NewID()
	if err != nil {
		t.Fatal(err)
	}
	b, _ := NewID()
	if !uuidRE.MatchString(a) || a == b || a[14] != '4' {
		t.Errorf("NewID = %s, %s", a, b)
	}
}

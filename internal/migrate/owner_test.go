package migrate

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	acctA = "aaaa0000-0000-4000-8000-000000000001"
	orgA  = "aaaa0000-0000-4000-8000-000000000002"
	acctB = "bbbb0000-0000-4000-8000-000000000001"
	orgB  = "bbbb0000-0000-4000-8000-000000000002"
)

// ownerLine is a session-owner record as Claude Code writes it.
func ownerLine(account, org, rest, id string) string {
	return `{"type":"session-owner","accountUuid":"` + account + `","organizationUuid":"` + org + `"` + rest + `,"sessionId":"` + id + `"}` + "\n"
}

// owned is a plan for session idA, whose transcript is body, into a profile
// logged in as login.
func owned(t *testing.T, body, newID string, login Owner) *Plan {
	t.Helper()
	src, dst := filepath.Join(t.TempDir(), "src"), filepath.Join(t.TempDir(), "dst")
	tr := session(t, src)
	mkfile(t, tr, body)
	if err := os.Chtimes(tr, old, old); err != nil {
		t.Fatal(err)
	}
	return plan(t, Request{SrcDir: src, DstDir: dst, SessionID: idA, Transcript: tr, NewID: newID, Login: login,
		// Some of the sessions say it of the destination: see TestRetention.
		AllowLimitedRetention: true})
}

func TestOwnerState(t *testing.T) {
	a, b := Owner{acctA, orgA}, Owner{acctB, orgB}
	login := `,"via":"login"`
	for _, tc := range []struct {
		name  string
		body  string
		login Owner
		want  OwnerState
	}{
		{"another account", transcript + ownerLine(acctA, orgA, login, idA), b, OwnerChanged},
		{"the same account", transcript + ownerLine(acctA, orgA, login, idA), a, OwnerSame},
		{"the same account in another organisation", transcript + ownerLine(acctA, orgA, "", idA), Owner{acctA, orgB}, OwnerChanged},
		{"a login that names no organisation", transcript + ownerLine(acctA, orgA, "", idA), Owner{acctA, ""}, OwnerChanged},
		{"no owner recorded", transcript, b, OwnerNone},
		{"no owner, and no account either", transcript, Owner{}, OwnerNone},
		{"no account at the destination", transcript + ownerLine(acctA, orgA, "", idA), Owner{}, OwnerUnknown},
		{"the last record counts", ownerLine(acctB, orgB, "", idA) + transcript + ownerLine(acctA, orgA, "", idA), b, OwnerChanged},
		{"the last record counts, the other way", ownerLine(acctA, orgA, "", idA) + transcript + ownerLine(acctB, orgB, "", idA), b, OwnerSame},
		{"another session's record", transcript + ownerLine(acctA, orgA, "", idB), b, OwnerNone},
		{"a record that names no account", transcript + `{"type":"session-owner","accountUuid":"","sessionId":"` + idA + `"}` + "\n", b, OwnerNone},
		{"a message that quotes one", transcript + line("user", idA, `,"message":"{\"type\":\"session-owner\",\"accountUuid\":\"x\"}"`), b, OwnerNone},
		{"restricted", transcript + ownerLine(acctA, orgA, `,"restricted":["ldr"]`, idA), b, OwnerRestricted},
		{"restricted for a reason not known here", transcript + ownerLine(acctA, orgA, `,"restricted":"new"`, idA), b, OwnerRestricted},
		// Claude Code keeps the mark of any record, not only the last.
		{"restricted once", ownerLine(acctA, orgA, `,"restricted":["ldr"]`, idA) + transcript + ownerLine(acctB, orgB, "", idA), b, OwnerRestricted},
		{"restricted under another session's ID", ownerLine(acctA, orgA, `,"restricted":["ldr"]`, idB) + transcript, b, OwnerRestricted},
		{"restricted, and the same account", transcript + ownerLine(acctA, orgA, `,"restricted":["ldr"]`, idA), a, OwnerSame},
		// Records that are not read as a whole, with an older plain one that
		// must not count for them.
		{"restricted, after NULs", ownerLine(acctA, orgA, "", idA) + transcript + "\x00\x00\x00" + ownerLine(acctA, orgA, `,"restricted":["ldr"]`, idA), b, OwnerRestricted},
		{"restricted, its type escaped", ownerLine(acctA, orgA, "", idA) + strings.Replace(ownerLine(acctA, orgA, `,"restricted":["ldr"]`, idA), "session-owner", `session\u002downer`, 1), b, OwnerRestricted},
		{"restricted, its key escaped", ownerLine(acctA, orgA, "", idA) + strings.Replace(ownerLine(acctA, orgA, `,"restricted":["ldr"]`, idA), "restricted", `restricte\u0064`, 1), b, OwnerRestricted},
		{"restricted, with no account", ownerLine(acctA, orgA, "", idA) + `{"type":"session-owner","restricted":["ldr"],"sessionId":"` + idA + `"}` + "\n", b, OwnerRestricted},
		{"restricted, with no account, and alone", `{"type":"session-owner","restricted":["ldr"],"sessionId":"` + idA + `"}` + "\n", b, OwnerRestricted},
		{"restricted, after a byte order mark", "\ufeff" + ownerLine(acctA, orgA, `,"restricted":["ldr"]`, idA) + transcript, b, OwnerRestricted},
		{"restricted, and not whole JSON", ownerLine(acctA, orgA, "", idA) + `{"type":"session-owner","accountUuid":"` + acctA + `","restricted":["ldr"],"sess` + "\n", b, OwnerRestricted},
		{"restricted, and no account at the destination", ownerLine(acctA, orgA, `,"restricted":["ldr"]`, idA), Owner{}, OwnerRestricted},
		{"an owner after NULs", transcript + "\x00\x00" + ownerLine(acctA, orgA, "", idA), b, OwnerChanged},
		{"a message that quotes a restricted one", transcript + ownerLine(acctA, orgA, "", idA) + line("user", idA, `,"message":"\u0061 {\"type\":\"session-owner\",\"restricted\":[\"ldr\"]}"`), b, OwnerChanged},
		{"an empty list is no restriction", transcript + ownerLine(acctA, orgA, `,"restricted":[]`, idA), b, OwnerChanged},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := owned(t, tc.body, "", tc.login)
			if p.Owner != tc.want {
				t.Errorf("owner %q, want %q", p.Owner, tc.want)
			}
			if err := p.Apply(); err != nil {
				t.Fatal(err)
			}
			if _, err := p.Verify(); err != nil {
				t.Fatal(err)
			}
			got := read(t, p.Transcript())
			if tc.want != OwnerChanged && got != tc.body {
				t.Errorf("the transcript is not as it was:\n%s", got)
			}
			if tc.want == OwnerChanged && !strings.HasPrefix(got, tc.body) {
				t.Errorf("what was there is not as it was:\n%s", got)
			}
		})
	}
}

// The destination's copy is the source's, and one record after it: what
// Claude Code itself appends when a session goes to another account. The
// source has none of it.
func TestOwnerIsAppended(t *testing.T) {
	body := transcript + ownerLine(acctA, orgA, `,"via":"login"`, idA) + line("bridge-session", idA, `,"ownerAccountUuid":"`+acctA+`"`)
	for _, newID := range []string{"", idNew} {
		p := owned(t, body, newID, Owner{acctB, orgB})
		if err := p.Apply(); err != nil {
			t.Fatal(err)
		}
		v, err := p.Verify()
		if err != nil {
			t.Fatal(err)
		}
		id := p.TargetID()
		want := string(reID([]byte(body), idA, id)) + ownerLine(acctB, orgB, "", id)
		got := read(t, p.Transcript())
		if got != want {
			t.Errorf("NewID %q: transcript\n%s\nwant\n%s", newID, got, want)
		}
		if read(t, p.Request.Transcript) != body {
			t.Errorf("NewID %q: the source changed", newID)
		}
		if fi, _ := os.Stat(p.Transcript()); !fi.ModTime().Equal(old) {
			t.Errorf("NewID %q: modified %v, want %v", newID, fi.ModTime(), old)
		}
		if v.Files != sessionFiles {
			t.Errorf("NewID %q: verified %+v", newID, v)
		}
		// Nothing else of the session has it.
		if n := strings.Count(read(t, filepath.Join(filepath.Dir(p.Transcript()), id, "subagents", "agent-a1.jsonl")), "session-owner"); n != 0 {
			t.Errorf("NewID %q: a subagent's transcript has an owner", newID)
		}
		if err := p.RemoveSource(); err != nil {
			t.Error(err)
		}
	}
}

// A login that names no organisation: the record has none, not an empty one,
// which Claude Code would compare as another.
func TestOwnerWithoutOrganisation(t *testing.T) {
	p := owned(t, transcript+ownerLine(acctA, orgA, "", idA), "", Owner{Account: acctB})
	if err := p.Apply(); err != nil {
		t.Fatal(err)
	}
	if got, want := read(t, p.Transcript()), `{"type":"session-owner","accountUuid":"`+acctB+`","sessionId":"`+idA+`"}`+"\n"; !strings.HasSuffix(got, "\n"+want) {
		t.Errorf("ends %q", got[len(got)-200:])
	}
}

// A transcript cut off in its last line: the record starts a line of its
// own, and the cut line stays as it is.
func TestOwnerAfterACutLine(t *testing.T) {
	body := transcript + ownerLine(acctA, orgA, "", idA) + `{"type":"user","mess`
	p := owned(t, body, "", Owner{acctB, orgB})
	if err := p.Apply(); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Verify(); err != nil {
		t.Error(err)
	}
	if got, want := read(t, p.Transcript()), body+"\n"+ownerLine(acctB, orgB, "", idA); got != want {
		t.Errorf("transcript\n%s\nwant\n%s", got, want)
	}
}

// Verify allows the one record and nothing looser.
func TestVerifyHoldsTheOwnerRecord(t *testing.T) {
	body := transcript + ownerLine(acctA, orgA, "", idA)
	good := ownerLine(acctB, orgB, "", idA)
	for name, damaged := range map[string]string{
		"missing":                      body,
		"another account":              body + ownerLine(acctA, orgB, "", idA),
		"another organisation":         body + ownerLine(acctB, orgA, "", idA),
		"more in the record":           body + ownerLine(acctB, orgB, `,"restricted":["ldr"]`, idA),
		"twice":                        body + good + good,
		"a record after it":            body + good + line("user", idA, ""),
		"a record before it":           body + line("user", idA, "") + good,
		"the old owner's record gone":  transcript + good,
		"a message changed beside it":  strings.Replace(body, `"ok"`, `"no"`, 1) + good,
		"at the start, not at the end": good + body,
	} {
		for _, newID := range []string{"", idNew} {
			p := owned(t, body, newID, Owner{acctB, orgB})
			if err := p.Apply(); err != nil {
				t.Fatal(err)
			}
			fi, err := os.Stat(p.Transcript())
			if err != nil {
				t.Fatal(err)
			}
			mkfile(t, p.Transcript(), string(reID([]byte(damaged), idA, p.TargetID())))
			if err := os.Chtimes(p.Transcript(), fi.ModTime(), fi.ModTime()); err != nil {
				t.Fatal(err)
			}
			if _, err := p.Verify(); err == nil {
				t.Errorf("%s, NewID %q: verified", name, newID)
			}
			if err := p.RemoveSource(); err == nil || !exists(p.Request.Transcript) {
				t.Errorf("%s, NewID %q: the source was removed", name, newID)
			}
		}
	}
}

// The record is read back as JSON as well: a record made wrong would
// otherwise verify, since the copy and the comparison both add it.
func TestVerifyReadsTheOwnerRecordBack(t *testing.T) {
	p := owned(t, transcript+ownerLine(acctA, orgA, "", idA), "", Owner{acctB, orgB})
	p.owner = []byte(ownerLine(acctA, orgA, "", idA))
	if err := p.Apply(); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Verify(); err == nil || !strings.Contains(err.Error(), "owner") {
		t.Errorf("a wrong record verified: %v", err)
	}
}

// A transcript that is a symlink is copied as the link it is, and so cannot
// be given to another account: that is refused before anything is copied.
// With no owner to change it goes as any other file does.
func TestOwnerOfALinkedTranscript(t *testing.T) {
	for _, tc := range []struct {
		login   Owner
		refused bool
	}{{Owner{acctB, orgB}, true}, {Owner{acctA, orgA}, false}, {Owner{}, false}} {
		src, dst := filepath.Join(t.TempDir(), "src"), filepath.Join(t.TempDir(), "dst")
		tr := session(t, src)
		real := filepath.Join(t.TempDir(), "real.jsonl")
		mkfile(t, real, transcript+ownerLine(acctA, orgA, "", idA))
		if err := os.Remove(tr); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(real, tr); err != nil {
			t.Fatal(err)
		}
		p, err := New(Request{SrcDir: src, DstDir: dst, SessionID: idA, Transcript: tr, Login: tc.login})
		if tc.refused {
			if err == nil || !strings.Contains(err.Error(), "symlink") || !strings.Contains(err.Error(), "account") {
				t.Errorf("not refused with the reason: %v", err)
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		if err := p.Apply(); err != nil {
			t.Fatal(err)
		}
		if _, err := p.Verify(); err != nil {
			t.Error(err)
		}
		if got, _ := os.Readlink(p.Transcript()); got != real {
			t.Errorf("links to %q, want %q", got, real)
		}
	}
}

// Terminal colours and what Go writes for < and > put an escape in many
// long lines. Those are passed over unparsed, which takes no memory; an
// owner's is not, however it is written.
func TestOwnerRecordWithEscapes(t *testing.T) {
	long := []byte(line("user", idA, `,"message":"`+strings.Repeat(`\u001b[31m\u003cb\u003e text `, 100)+`"`))
	if n := testing.AllocsPerRun(10, func() { ownerRecord(long) }); n != 0 {
		t.Errorf("a line of terminal output took %v allocations", n)
	}
	const name = "session-owner"
	all := ""
	for i, c := range name {
		for _, form := range []string{`\u%04x`, `\u%04X`} {
			esc := fmt.Sprintf(form, c)
			escaped := strings.Replace(ownerLine(acctA, orgA, `,"restricted":["ldr"]`, idA), name, name[:i]+esc+name[i+1:], 1)
			if _, _, restricted, ok := ownerRecord([]byte(escaped)); !ok || !restricted {
				t.Errorf("not read: %s", escaped)
			}
		}
		all += fmt.Sprintf(`\u%04x`, c)
	}
	escaped := strings.Replace(ownerLine(acctA, orgA, `,"restricted":["ldr"],"note":"\u001b"`, idA), name, all, 1)
	if _, _, restricted, ok := ownerRecord([]byte(escaped)); !ok || !restricted {
		t.Errorf("not read: %s", escaped)
	}
}

func TestUndoTakesTheOwnedCopyAway(t *testing.T) {
	p := owned(t, transcript+ownerLine(acctA, orgA, "", idA), "", Owner{acctB, orgB})
	before := read(t, p.Request.Transcript)
	if err := p.Apply(); err != nil {
		t.Fatal(err)
	}
	if err := p.Undo(); err != nil {
		t.Fatal(err)
	}
	if exists(p.Transcript()) || read(t, p.Request.Transcript) != before {
		t.Error("the copy is still there, or the source changed")
	}
}

// Moved there and back, the session is its first account's again.
func TestOwnerThereAndBack(t *testing.T) {
	p := owned(t, transcript+ownerLine(acctA, orgA, `,"via":"login"`, idA), "", Owner{acctB, orgB})
	src, dst := p.SrcDir, p.DstDir
	for i, login := range []Owner{{acctB, orgB}, {acctA, orgA}} {
		if i == 1 {
			p = plan(t, Request{SrcDir: dst, DstDir: src, SessionID: idA, Transcript: p.Transcript(), Login: login})
		}
		if p.Owner != OwnerChanged {
			t.Fatalf("move %d: owner %q", i, p.Owner)
		}
		if err := p.Apply(); err != nil {
			t.Fatal(err)
		}
		if _, err := p.Verify(); err != nil {
			t.Fatal(err)
		}
		if err := p.RemoveSource(); err != nil {
			t.Fatal(err)
		}
	}
	lines := strings.Split(strings.TrimSpace(read(t, p.Transcript())), "\n")
	var r map[string]string
	if err := json.Unmarshal([]byte(lines[len(lines)-1]), &r); err != nil || r["accountUuid"] != acctA {
		t.Errorf("last record %v: %v", r, err)
	}
}

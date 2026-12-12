//go:build claudelive

package cli

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mithro/go-claude-profile/internal/migrate"
	"github.com/mithro/go-claude-profile/internal/profile"
	"github.com/mithro/go-claude-profile/internal/resume"
)

// TestLiveMigrateResume proves a migrated session resumes in the real Claude
// Code: the one thing the other tests, which only compare files, cannot.
//
// It makes a throwaway session in one real profile, in which Claude is told
// a random word; moves it to another profile and asks Claude there, resuming
// it, for the word; then forks it back and asks the fork. Each answer can
// only come from the migrated history.
//
// With profiles on two accounts it also shows that the moved session is the
// destination's account's: Claude Code 2.1.341 and later can refuse to go
// on with another account's session under -p. The dialog of the same name
// is shown only at a terminal, and this does not look for it.
//
// It needs two logged-in profiles, named by MIGRATE_LIVE_FROM and
// MIGRATE_LIVE_TO, and makes four small requests on their accounts (the
// model is MIGRATE_LIVE_MODEL, default haiku). It removes the sessions it
// made; lines Claude Code itself added to shared files (history.jsonl,
// .claude.json) stay.
func TestLiveMigrateResume(t *testing.T) {
	fromName, toName := os.Getenv("MIGRATE_LIVE_FROM"), os.Getenv("MIGRATE_LIVE_TO")
	if fromName == "" || toName == "" {
		t.Skip("set MIGRATE_LIVE_FROM and MIGRATE_LIVE_TO to two logged-in profiles")
	}
	claude := os.Getenv("MIGRATE_LIVE_CLAUDE")
	if claude == "" {
		var err error
		if claude, err = exec.LookPath("claude"); err != nil {
			t.Skip("no claude on PATH")
		}
	}
	model := os.Getenv("MIGRATE_LIVE_MODEL")
	if model == "" {
		model = "haiku"
	}
	d := OSDeps()
	w, err := load(d)
	if err != nil {
		t.Fatal(err)
	}
	from, ok1 := profile.Find(w.profiles, fromName)
	to, ok2 := profile.Find(w.profiles, toName)
	if !ok1 || !ok2 || from.Account == "" || to.Account == "" {
		t.Fatalf("profiles %q and %q must both exist and be logged in", fromName, toName)
	}

	// Claude Code files a session under its working directory, so every run
	// of it here uses this one.
	work := t.TempDir()
	command := func(ctx context.Context, p profile.Profile, args ...string) *exec.Cmd {
		cmd := exec.CommandContext(ctx, claude, args...)
		cmd.Dir = work
		// Not the session this test may itself be running inside.
		for _, kv := range os.Environ() {
			if k, _, _ := strings.Cut(kv, "="); k == "CLAUDE_CONFIG_DIR" || k == "CLAUDECODE" || strings.HasPrefix(k, "CLAUDE_CODE_") || k == "CLAUDE_PROFILE" {
				continue
			}
			cmd.Env = append(cmd.Env, kv)
		}
		if !p.Default {
			cmd.Env = append(cmd.Env, "CLAUDE_CONFIG_DIR="+p.Dir)
		}
		return cmd
	}
	// A profile whose login has expired still names its account in
	// .claude.json; ask Claude Code itself, before anything is created.
	for _, p := range []profile.Profile{from, to} {
		out, err := command(context.Background(), p, "auth", "status").Output()
		var st struct {
			LoggedIn bool `json:"loggedIn"`
		}
		if err != nil || json.Unmarshal(out, &st) != nil || !st.LoggedIn {
			t.Fatalf("profile %s has no valid login (claude auth status: %v %s); log it in with: CLAUDE_CONFIG_DIR=%s claude auth login", p.Name, err, strings.TrimSpace(string(out)), p.Dir)
		}
	}
	ask := func(p profile.Profile, prompt string, args ...string) string {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		cmd := command(ctx, p, append(append([]string{"-p", "--model", model}, args...), prompt)...)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("claude %v in profile %s: %v\nstdout: %s\nstderr: %s", args, p.Name, err, out, stderr.String())
		}
		t.Logf("profile %s, claude %v: %q", p.Name, args, strings.TrimSpace(string(out)))
		return string(out)
	}
	run := func(args ...string) migrateResult {
		t.Helper()
		var out, errb bytes.Buffer
		d := d
		d.Stdout, d.Stderr = &out, &errb
		if code := RunMultiCall(toolName, append([]string{"migrate", "--json"}, args...), d); code != exitOK {
			t.Fatalf("migrate %v: exit %d: %s", args, code, errb.String())
		}
		var res migrateResult
		if err := json.Unmarshal(out.Bytes(), &res); err != nil {
			t.Fatalf("migrate %v: %v in %s", args, err, out.String())
		}
		t.Logf("migrate %v: %s session %s -> %s in %s, verified %d files, %d bytes", args, res.Action, res.SourceSessionID, res.SessionID, res.To, res.Verified.Files, res.Verified.Bytes)
		return res
	}
	owners := func(id string) []string {
		t.Helper()
		hits, err := resume.Lookup(w.profiles, id)
		if err != nil {
			t.Fatal(err)
		}
		return hitOwners(hits)
	}
	// Whatever happens, leave no session of this test behind, wherever it is.
	var made []string
	t.Cleanup(func() {
		for _, id := range made {
			hits, _ := resume.Lookup(w.profiles, id)
			for _, h := range hits {
				p, _ := profile.Find(w.profiles, h.Profile)
				plan, err := migrate.New(migrate.Request{SrcDir: p.Dir, DstDir: t.TempDir(), SessionID: id, Transcript: h.Transcript})
				if err == nil {
					err = plan.RemoveSource()
				}
				if err != nil {
					t.Errorf("could not remove session %s from profile %s: %v", id, h.Profile, err)
				}
			}
		}
	})

	id, err := migrate.NewID()
	if err != nil {
		t.Fatal(err)
	}
	var b [6]byte
	rand.Read(b[:])
	word := "zq" + hex.EncodeToString(b[:])
	made = append(made, id)
	ask(from, "The secret word is "+word+". Remember it; I will ask for it later. Reply with just: OK", "--session-id", id)
	if got := owners(id); len(got) != 1 || got[0] != from.Name {
		t.Fatalf("the new session is in %v, want only %s", got, from.Name)
	}
	const question = "What is the secret word I told you earlier? Reply with just the word."

	// Move, and resume where it went.
	res := run("--move", "--to", to.Name, id)
	if res.SessionID != id {
		t.Errorf("a move changed the session ID to %s", res.SessionID)
	}
	checkOwner := func(p profile.Profile) {
		t.Helper()
		account, organization, _ := profile.ReadAccountIDs(p.GlobalJSON(w.home))
		plan, err := migrate.New(migrate.Request{SrcDir: p.Dir, DstDir: t.TempDir(), SessionID: res.SessionID, Transcript: res.Transcript,
			Login: migrate.Owner{Account: account, Organization: organization}, AllowLimitedRetention: true})
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("migrate says the owner is %s; in %s it is now %s", res.Owner, p.Name, plan.Owner)
		if plan.Owner != migrate.OwnerSame && plan.Owner != migrate.OwnerNone && plan.Owner != migrate.OwnerRestricted {
			t.Errorf("the session in %s does not belong to its account: %s", p.Name, plan.Owner)
		}
	}
	checkOwner(to)
	if got := owners(id); len(got) != 1 || got[0] != to.Name {
		t.Fatalf("after the move the session is in %v, want only %s", got, to.Name)
	}
	if out := ask(to, question, "--resume", id); !strings.Contains(out, word) {
		t.Errorf("resumed in %s after the move, Claude did not know the word %s: %q", to.Name, word, out)
	}

	// Fork it back, and resume the fork. Its history now also holds the
	// question and answer above.
	res = run("--copy", "--to", from.Name, id)
	fork := res.SessionID
	made = append(made, fork)
	if fork == id {
		t.Fatal("the fork kept the session ID")
	}
	checkOwner(from)
	if got := owners(fork); len(got) != 1 || got[0] != from.Name {
		t.Fatalf("the fork is in %v, want only %s", got, from.Name)
	}
	before, err := os.Stat(res.Transcript)
	if err != nil {
		t.Fatal(err)
	}
	if out := ask(from, question, "--resume", fork); !strings.Contains(out, word) {
		t.Errorf("resuming the fork in %s, Claude did not know the word %s: %q", from.Name, word, out)
	}
	// Claude Code kept writing the fork under the fork's ID.
	data, err := os.ReadFile(res.Transcript)
	if err != nil {
		t.Fatal(err)
	}
	if n := bytes.Count(data, []byte(`"sessionId":"`+id+`"`)); n != 0 {
		t.Errorf("the fork's transcript has %d records with the original's session ID", n)
	}
	if after, err := os.Stat(res.Transcript); err != nil || after.Size() <= before.Size() {
		t.Errorf("resuming the fork did not add to its transcript %s: %v", res.Transcript, err)
	}
	// The original, in the other profile, still resumes too.
	if out := ask(to, question, "--resume", id); !strings.Contains(out, word) {
		t.Errorf("the original no longer resumes in %s: %q", to.Name, out)
	}
	if exists(filepath.Join(from.Dir, "projects", filepath.Base(filepath.Dir(res.Transcript)), id+".jsonl")) {
		t.Error("the moved session is back in the source profile")
	}
}

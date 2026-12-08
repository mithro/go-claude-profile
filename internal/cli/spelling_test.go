package cli

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/mithro/go-claude-profile/internal/menu"
)

// The owner, 8 December 2026: "Make me@example.org and me-example-org be the same
// profile and config" (the owner gave their own address as the example).
// Which spelling is the real one: "Whichever exists".
// Either may be on disk; both names find it; both on disk is an error
// doctor reports and every launch refuses.

// spellingFixture has the profile of me@example.org on disk under the
// dashed spelling.
func spellingFixture(t *testing.T) *fixture {
	t.Helper()
	f := newFixture(t)
	f.profile("default", "d@example.com")
	f.profile("me-example-org", "me@example.org")
	f.profile("work", "w@example.com")
	return f
}

func TestEitherSpellingFindsTheProfile(t *testing.T) {
	for _, argv := range [][]string{
		{"claude-profile", "run", "--profile", "me@example.org", "--"},
		{"claude-profile", "run", "--profile", "me-example-org", "--"},
		{"claude-me@example.org"},
		{"claude-me-example-org"},
	} {
		t.Run(strings.Join(argv, " "), func(t *testing.T) {
			f := spellingFixture(t)
			code, e, stderr := f.lastExec(argv[0], argv[1:]...)
			if e.path == "" {
				t.Fatalf("started nothing: exit %d: %s", code, stderr)
			}
			// What is recorded and given to Claude is the name on disk.
			if got := envOf(e.env)["CLAUDE_PROFILE"]; got != "me-example-org" {
				t.Errorf("CLAUDE_PROFILE = %q", got)
			}
			if got := envOf(e.env)["CLAUDE_CONFIG_DIR"]; got != filepath.Join(f.home, ".claude-me-example-org") {
				t.Errorf("CLAUDE_CONFIG_DIR = %q", got)
			}
		})
	}
	// The inherited CLAUDE_PROFILE, in the other spelling.
	f := spellingFixture(t)
	f.d.Env["CLAUDE_PROFILE"] = "me@example.org"
	if _, e, stderr := f.lastExec("/home/u/bin/cc"); envOf(e.env)["CLAUDE_PROFILE"] != "me-example-org" {
		t.Errorf("inherited: %+v; %s", e, stderr)
	}
	// The commands that name a profile.
	for _, args := range [][]string{
		{"show", "me@example.org"},
		{"settings", "--path", "me@example.org"},
		{"sessions", "--profile", "me@example.org"},
	} {
		if code := f.run("claude-profile", args...); code != exitOK {
			t.Errorf("%q: exit %d: %s", args, code, f.errb)
		}
	}
	if code := f.run("claude-profile", "show", "--json", "me@example.org"); code != exitOK || !strings.Contains(f.out.String(), `"profile": "me-example-org"`) {
		t.Errorf("show --json: exit %d: %s%s", code, f.out, f.errb)
	}
	// Half dashed is not the other spelling.
	if code := f.run("claude-profile", "show", "me-example.org"); code != exitUsage {
		t.Errorf("show me-example.org: exit %d", code)
	}
}

func TestBothSpellingsOnDiskAreRefused(t *testing.T) {
	f := spellingFixture(t)
	f.profile("me@example.org", "me@example.org")
	both := []string{"~/.claude-me@example.org", "~/.claude-me-example-org"}
	for _, argv := range [][]string{
		{"claude-profile", "run", "--profile", "me@example.org", "--"},
		{"claude-profile", "run", "--profile", "me-example-org", "--"},
		{"claude-me@example.org"},
		{"claude-me-example-org"},
		{"claude-profile", "show", "me@example.org"},
	} {
		code, e, stderr := f.lastExec(argv[0], argv[1:]...)
		if code != exitUsage || e.path != "" || !strings.Contains(stderr, "both spellings") ||
			!strings.Contains(stderr, both[0]) || !strings.Contains(stderr, both[1]) || !strings.Contains(stderr, "remove or merge one") {
			t.Errorf("%q: exit %d, exec %v: %s", argv, code, e.path != "", stderr)
		}
	}
	if code := f.run("claude-profile", "doctor"); code != exitFail {
		t.Errorf("doctor: exit %d", code)
	}
	for _, name := range []string{"me@example.org", "me-example-org"} {
		if !strings.Contains(f.out.String(), "FAIL  profile "+name+": ") {
			t.Errorf("doctor says nothing of %s:\n%s", name, f.out)
		}
	}
	// list shows both, each saying so.
	if code := f.run("claude-profile", "list"); code != exitOK || strings.Count(f.out.String(), "also on disk as") != 2 {
		t.Errorf("list: exit %d:\n%s%s", code, f.out, f.errb)
	}
	// The picker shows them with the warning, and neither as the account's own.
	w, err := load(f.d)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range pickerRows(w) {
		if r.Profile == "me@example.org" || r.Profile == "me-example-org" {
			if r.Own || !strings.Contains(r.Warn, "remove or merge one") {
				t.Errorf("row %+v", r)
			}
		}
	}
}

func TestNewRefusesTheOtherSpelling(t *testing.T) {
	f := spellingFixture(t)
	for _, name := range []string{"me@example.org", "me-example-org"} {
		if code := f.run("claude-profile", "new", name); code != exitUsage || !strings.Contains(f.errb.String(), "already exists") {
			t.Errorf("new %s: exit %d: %s", name, code, f.errb)
		}
	}
	if code := f.run("claude-profile", "new", "me@example.org"); !strings.Contains(f.errb.String(), "already exists as me-example-org") {
		t.Errorf("new me@example.org: exit %d: %s", code, f.errb)
	}
	if _, err := os.Stat(filepath.Join(f.home, ".claude-me@example.org")); err == nil {
		t.Error("made it all the same")
	}
}

// The dashed profile logged in to the address is that account's own, with
// the mark, and no row offers to create it.
func TestTheDashedProfileIsTheAccountsOwn(t *testing.T) {
	f := spellingFixture(t)
	w, err := load(f.d)
	if err != nil {
		t.Fatal(err)
	}
	keys := rowKeys(pickerRows(w))
	i := slices.Index(keys, "# me@example.org")
	if i < 0 || i+1 >= len(keys) || keys[i+1] != "profile:me-example-org (own)" {
		t.Errorf("rows: %q", keys)
	}
	for _, k := range keys {
		if strings.HasPrefix(k, "make:me") {
			t.Errorf("a row creates %s: %q", k, keys)
		}
	}
}

// What last.json remembers under the other spelling is the profile on
// disk: a help request runs in it, and the picker starts on it.
func TestTheRememberedSpellingIsTheProfileOnDisk(t *testing.T) {
	f := spellingFixture(t)
	f.write(menu.StatePath(f.d.Env, f.home), `{"last":"profile:me@example.org","did":{"profile:me@example.org":"resume"}}`, 0o600)
	w, err := load(f.d)
	if err != nil {
		t.Fatal(err)
	}
	st := lastSeen(f.d, w)
	if st.Last != "profile:me-example-org" || st.Did["profile:me-example-org"] != "resume" {
		t.Errorf("lastSeen: %+v", st)
	}
	if name, ok := profileForHelp(f.d, w); !ok || name != "me-example-org" {
		t.Errorf("profileForHelp = %q, %v", name, ok)
	}
}

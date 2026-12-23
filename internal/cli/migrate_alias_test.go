package cli

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

// move is migrate --move under its own name.
func TestMoveCommand(t *testing.T) {
	f, dst, work := migrateFixture(t)
	if got := f.run("claude-profile", "move", "--to", "home", sid); got != exitOK {
		t.Fatalf("exit %d: %s", got, f.errb)
	}
	if want := "moved session " + sid + " from work to home"; !strings.Contains(f.out.String(), want) {
		t.Errorf("output lacks %q:\n%s", want, f.out)
	}
	rel := filepath.Join("projects", "-src", sid+".jsonl")
	if exists(filepath.Join(work, rel)) || !exists(filepath.Join(dst, rel)) {
		t.Errorf("%s did not move", rel)
	}
}

// copy is migrate --copy under its own name: the source stays, and the
// destination's copy has a new ID.
func TestCopyCommand(t *testing.T) {
	f, dst, work := migrateFixture(t)
	if got := f.run("claude-profile", "copy", "--json", "--to", "home", sid); got != exitOK {
		t.Fatalf("exit %d: %s", got, f.errb)
	}
	var res migrateResult
	if err := json.Unmarshal(f.out.Bytes(), &res); err != nil {
		t.Fatalf("%v in %s", err, f.out)
	}
	if res.Action != "copy" || res.SourceSessionID != sid || res.SessionID == sid || res.From != "work" || res.To != "home" {
		t.Errorf("result: %+v", res)
	}
	if !exists(filepath.Join(work, "projects", "-src", sid+".jsonl")) {
		t.Error("the source was removed")
	}
	if !exists(filepath.Join(dst, "projects", "-src", res.SessionID+".jsonl")) {
		t.Error("the copy is not in the destination")
	}
}

// move and copy take neither --move nor --copy, and their usage errors and
// the command line they suggest name them, not migrate.
func TestMoveCopyRefusals(t *testing.T) {
	cases := []struct {
		args []string
		want string
	}{
		{[]string{"move", "--copy", "--to", "home", sid}, "flag provided but not defined: -copy"},
		{[]string{"move", "--move", "--to", "home", sid}, "flag provided but not defined: -move"},
		{[]string{"copy", "--move", "--to", "home", sid}, "flag provided but not defined: -move"},
		{[]string{"move", sid}, "--to PROFILE is required (usage: claude-profile move [--to PROFILE] [--from PROFILE]"},
		{[]string{"copy", sid, sid2}, "usage: claude-profile copy [--to PROFILE]"},
		{[]string{"move", "--to", "home"}, "a session must be named: the session picker cannot open (stdin is not a terminal). Use claude-profile move --to home SESSION-UUID|SESSION-NAME"},
		{[]string{"copy"}, "a session must be named, with --to PROFILE: the session picker cannot open (stdin is not a terminal). Use claude-profile copy --to PROFILE SESSION-UUID|SESSION-NAME"},
	}
	for _, c := range cases {
		t.Run(strings.Join(c.args, " "), func(t *testing.T) {
			f, dst, work := migrateFixture(t)
			if got := f.run("claude-profile", c.args...); got != exitUsage {
				t.Errorf("exit %d, want %d", got, exitUsage)
			}
			if !strings.Contains(f.errb.String(), c.want) {
				t.Errorf("stderr lacks %q:\n%s", c.want, f.errb)
			}
			if !exists(filepath.Join(work, "projects", "-src", sid+".jsonl")) || exists(filepath.Join(dst, "projects")) {
				t.Error("something was migrated")
			}
		})
	}
}

func TestHelpListsMoveAndCopy(t *testing.T) {
	f := newFixture(t)
	if got := f.run("claude-profile", "help"); got != exitOK {
		t.Fatalf("exit %d", got)
	}
	for _, want := range []string{"\n  copy       fork a session", "\n  move       move a session"} {
		if !strings.Contains(f.out.String(), want) {
			t.Errorf("help lacks %q:\n%s", want, f.out)
		}
	}
}

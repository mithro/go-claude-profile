package cli

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mithro/go-claude-profile/internal/resume"
)

// In migrateFixture's menus, accounts sort c@example.com (work) before
// me@example.com (home); work's one session is row 1.

func TestMigratePickEverything(t *testing.T) {
	f, dst, work := migrateFixture(t)
	f.tty = "1\n1\n1\nm\ny\n" // from work, its session, to home, move, yes
	if got := f.run("claude-profile", "migrate"); got != exitOK {
		t.Fatalf("exit %d: %s", got, f.errb)
	}
	for _, want := range []string{
		"Migrate a session from which profile?", "(1 session)", "(0 sessions)",
		"Sessions in work, newest first (1)", "my-session",
		"Migrate it to which profile?", "Move it there (m), or copy it",
		"Move session " + sid, "from work to home", "Proceed? [y/N]",
	} {
		if !strings.Contains(f.errb.String(), want) {
			t.Errorf("prompts lack %q:\n%s", want, f.errb)
		}
	}
	// The destination menu does not offer the source.
	if _, rest, _ := strings.Cut(f.errb.String(), "Migrate it to which profile?"); strings.Contains(rest, ".claude-work") {
		t.Errorf("the destination menu offers the source:\n%s", rest)
	}
	if !strings.Contains(f.out.String(), "moved session "+sid+" from work to home") || !strings.Contains(f.out.String(), "verified: 2 files") {
		t.Errorf("output:\n%s", f.out)
	}
	rel := filepath.Join("projects", "-src", sid+".jsonl")
	if exists(filepath.Join(work, rel)) || !exists(filepath.Join(dst, rel)) {
		t.Error("the session did not move")
	}
}

func TestMigratePickOnlyTheSession(t *testing.T) {
	f, dst, work := migrateFixture(t)
	f.tty = "1\ny\n"
	if got := f.run("claude-profile", "migrate", "--copy", "--from", "work", "--to", "home"); got != exitOK {
		t.Fatalf("exit %d: %s", got, f.errb)
	}
	for _, unwanted := range []string{"which profile?", "Move it there"} {
		if strings.Contains(f.errb.String(), unwanted) {
			t.Errorf("asked %q although the flag answered it:\n%s", unwanted, f.errb)
		}
	}
	if !strings.Contains(f.errb.String(), "Copy session "+sid) || !strings.Contains(f.out.String(), "copied session "+sid+" from work to home as ") {
		t.Errorf("stderr:\n%s\nstdout:\n%s", f.errb, f.out)
	}
	if !exists(filepath.Join(work, "projects", "-src", sid+".jsonl")) || !exists(filepath.Join(dst, "projects", "-src")) {
		t.Error("the copy is missing or the source is gone")
	}
}

func TestMigratePickChangesNothingUnlessConfirmed(t *testing.T) {
	for name, tty := range map[string]string{
		"no":                   "1\n1\n1\nc\nn\n",
		"Enter":                "1\n1\n1\nc\n\n",
		"quit at the mode":     "1\n1\n1\nq\n",
		"quit at the sessions": "1\nq\n",
		"quit at the profiles": "q\n",
		"end of input":         "1\n1\n",
	} {
		t.Run(name, func(t *testing.T) {
			f, dst, work := migrateFixture(t)
			f.tty = tty
			if got := f.run("claude-profile", "migrate"); got != exitFail || !strings.Contains(f.errb.String(), "cancelled") {
				t.Errorf("exit %d:\n%s", got, f.errb)
			}
			if !exists(filepath.Join(work, "projects", "-src", sid+".jsonl")) || exists(filepath.Join(dst, "projects")) {
				t.Error("something was migrated")
			}
		})
	}
}

func TestMigratePickDryRunDoesNotAsk(t *testing.T) {
	f, dst, work := migrateFixture(t)
	f.tty = "1\n"
	if got := f.run("claude-profile", "migrate", "--move", "--dry-run", "--from", "work", "--to", "home"); got != exitOK {
		t.Fatalf("exit %d: %s", got, f.errb)
	}
	if strings.Contains(f.errb.String(), "Proceed?") || !strings.Contains(f.out.String(), "would move session "+sid) {
		t.Errorf("stderr:\n%s\nstdout:\n%s", f.errb, f.out)
	}
	if !exists(filepath.Join(work, "projects", "-src", sid+".jsonl")) || exists(filepath.Join(dst, "projects")) {
		t.Error("a dry run changed something")
	}
}

func TestMigratePickRefusals(t *testing.T) {
	t.Run("a running session cannot be picked", func(t *testing.T) {
		f, _, work := migrateFixture(t)
		f.write(filepath.Join(work, "sessions", "4242.json"), `{"pid":4242,"sessionId":"`+sid+`"}`, 0o644)
		f.write(filepath.Join(f.root, "proc", "4242", "stat"), "4242 (claude) S 1\n", 0o644)
		f.tty = "1\n1\nq\n"
		if got := f.run("claude-profile", "migrate"); got != exitFail {
			t.Errorf("exit %d", got)
		}
		for _, want := range []string{"running (PID 4242)", "That session is running (PID 4242); exit it first."} {
			if !strings.Contains(f.errb.String(), want) {
				t.Errorf("prompts lack %q:\n%s", want, f.errb)
			}
		}
	})
	t.Run("a profile without sessions", func(t *testing.T) {
		f, _, _ := migrateFixture(t)
		f.tty = "2\n"
		if got := f.run("claude-profile", "migrate"); got != exitFail || !strings.Contains(f.errb.String(), "profile home has no sessions") {
			t.Errorf("exit %d:\n%s", got, f.errb)
		}
	})
	t.Run("no other profile", func(t *testing.T) {
		f := newFixture(t)
		// The reserved profile is offered as the source.
		def := f.profile("default", "me@example.com")
		f.write(filepath.Join(def, "projects", "-src", sid+".jsonl"), "{}\n", 0o600)
		f.tty = "1\n1\n"
		if got := f.run("claude-profile", "migrate"); got != exitFail || !strings.Contains(f.errb.String(), "no other profile") {
			t.Errorf("exit %d:\n%s", got, f.errb)
		}
	})
	t.Run("no terminal", func(t *testing.T) {
		f, _, _ := migrateFixture(t)
		if got := f.run("claude-profile", "migrate"); got != exitUsage || !strings.Contains(f.errb.String(), "no terminal to pick one on") {
			t.Errorf("exit %d:\n%s", got, f.errb)
		}
	})
	t.Run("both modes", func(t *testing.T) {
		f, _, _ := migrateFixture(t)
		f.tty = "1\n"
		if got := f.run("claude-profile", "migrate", "--move", "--copy"); got != exitUsage {
			t.Errorf("exit %d:\n%s", got, f.errb)
		}
	})
}

func TestSessionLine(t *testing.T) {
	when := time.Date(2026, 12, 4, 9, 5, 0, 0, time.Local)
	s := resume.Session{ID: sid, Project: "-home-me-src-thing", ModTime: when, Size: 13 << 20}
	cases := []struct {
		info resume.Info
		pid  int
		want string
	}{
		{resume.Info{Title: "my-session", Cwd: "/home/me/src/thing"}, 0,
			"2026-12-04 09:05  ~/src/thing                     my-session                                     13.0 MiB"},
		{resume.Info{LastPrompt: "why does the design rule check fail on the second metal layer", Cwd: "/srv/a-very/long/path/that/does/not/fit/in/the/column"}, 0,
			"2026-12-04 09:05  …at/does/not/fit/in/the/column  \"why does the design rule check fail on the…   13.0 MiB"},
		// Nothing from a transcript reaches the terminal as an escape sequence
		// or breaks the row.
		{resume.Info{Title: "evil\x1b[2J\x07 title\nline two\u202e", Cwd: "/home/me/a\rb\tc"}, 0,
			"2026-12-04 09:05  ~/a b c                         evil [2J title line two                        13.0 MiB"},
		{resume.Info{}, 4242,
			"2026-12-04 09:05  -home-me-src-thing              (untitled)                                     13.0 MiB  running (PID 4242)"},
	}
	for _, tc := range cases {
		if got := sessionLine(s, tc.info, "/home/me", tc.pid); got != tc.want {
			t.Errorf("sessionLine:\n got %q\nwant %q", got, tc.want)
		}
	}
	for n, want := range map[int64]string{0: "0 B", 1023: "1023 B", 1024: "1.0 KiB", 5 << 30: "5.0 GiB"} {
		if got := humanBytes(n); got != want {
			t.Errorf("humanBytes(%d) = %q, want %q", n, got, want)
		}
	}
}

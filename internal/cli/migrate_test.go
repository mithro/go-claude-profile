package cli

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mithro/go-claude-profile/internal/migrate"
)

const sid2 = "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

// migrateFixture has profiles home and work, and session sid, named
// "my-session", in work. (Nothing is migrated into the default profile,
// which is reserved for Claude Desktop: see reserved_test.go.)
func migrateFixture(t *testing.T) (f *fixture, dst, work string) {
	t.Helper()
	f = newFixture(t)
	dst = f.profile("home", "me@example.com")
	work = f.profile("work", "c@example.com")
	f.write(filepath.Join(work, "projects", "-src", sid+".jsonl"),
		`{"type":"custom-title","customTitle":"my-session","sessionId":"`+sid+`"}`+"\n", 0o600)
	f.write(filepath.Join(work, "file-history", sid, "abc@v1"), "old", 0o644)
	f.write(filepath.Join(work, "history.jsonl"), `{"display":"hi","sessionId":"`+sid+`"}`+"\n", 0o600)
	return f, dst, work
}

func TestMigrateMove(t *testing.T) {
	f, dst, work := migrateFixture(t)
	if got := f.run("claude-profile", "migrate", "--move", "--to", "home", sid); got != exitOK {
		t.Fatalf("exit %d: %s", got, f.errb)
	}
	for _, want := range []string{"moved session " + sid + " from work to home", "claude-profile run -- --resume " + sid} {
		if !strings.Contains(f.out.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, f.out)
		}
	}
	for _, rel := range []string{filepath.Join("projects", "-src", sid+".jsonl"), filepath.Join("file-history", sid, "abc@v1")} {
		if exists(filepath.Join(work, rel)) || !exists(filepath.Join(dst, rel)) {
			t.Errorf("%s did not move", rel)
		}
	}
	// The launcher and which now find it in the destination.
	if got := f.run("claude-profile", "which", sid); got != exitOK || !strings.HasPrefix(f.out.String(), "home\t") {
		t.Errorf("which: exit %d, %q", got, f.out)
	}
}

func TestMigrateCopyByName(t *testing.T) {
	f, dst, work := migrateFixture(t)
	if got := f.run("claude-profile", "migrate", "--copy", "--json", "--to", "home", "my-session"); got != exitOK {
		t.Fatalf("exit %d: %s", got, f.errb)
	}
	var res migrateResult
	if err := json.Unmarshal(f.out.Bytes(), &res); err != nil {
		t.Fatalf("%v in %s", err, f.out)
	}
	if res.Action != "copy" || res.DryRun || res.From != "work" || res.To != "home" || res.SourceSessionID != sid ||
		res.SessionID == sid || res.SessionID == "" || len(res.Paths) != 2 {
		t.Errorf("result = %+v", res)
	}
	if want := filepath.Join(dst, "projects", "-src", res.SessionID+".jsonl"); res.Transcript != want || !exists(want) {
		t.Errorf("transcript = %s, want %s", res.Transcript, want)
	}
	data, err := os.ReadFile(res.Transcript)
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"type":"custom-title","customTitle":"my-session","sessionId":"` + res.SessionID + `"}` + "\n"; string(data) != want {
		t.Errorf("fork transcript = %s", data)
	}
	if !exists(filepath.Join(work, "projects", "-src", sid+".jsonl")) || !exists(filepath.Join(work, "file-history", sid, "abc@v1")) {
		t.Error("the copy removed the source")
	}
}

func TestMigrateDryRun(t *testing.T) {
	f, dst, work := migrateFixture(t)
	if got := f.run("claude-profile", "migrate", "--move", "--dry-run", "--to", "home", sid); got != exitOK {
		t.Fatalf("exit %d: %s", got, f.errb)
	}
	src, dst := filepath.Join(work, "projects", "-src", sid+".jsonl"), filepath.Join(dst, "projects", "-src", sid+".jsonl")
	for _, want := range []string{"would move session " + sid + " from work to home", src + " -> " + dst} {
		if !strings.Contains(f.out.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, f.out)
		}
	}
	if !exists(src) || exists(filepath.Join(dst, "projects")) || exists(filepath.Join(dst, "history.jsonl")) {
		t.Error("a dry run changed something")
	}
}

func TestMigrateRefusals(t *testing.T) {
	cases := []struct {
		name  string
		setup func(f *fixture, dst, work string)
		args  []string
		exit  int
		want  string
	}{
		{"no mode", nil, []string{"--to", "home", sid}, exitUsage, "--move or --copy"},
		{"both modes", nil, []string{"--move", "--copy", "--to", "home", sid}, exitUsage, "--move or --copy"},
		{"no destination", nil, []string{"--move", sid}, exitUsage, "--to"},
		{"no session", nil, []string{"--move", "--to", "home"}, exitUsage, "a session must be named: the session picker cannot open (stdin is not a terminal). Use claude-profile migrate --move --to home SESSION-UUID|SESSION-NAME"},
		{"unknown destination", nil, []string{"--move", "--to", "nope", sid}, exitUsage, `no profile named "nope"`},
		{"unknown source", nil, []string{"--move", "--from", "nope", "--to", "home", sid}, exitUsage, `no profile named "nope"`},
		{"unknown session", nil, []string{"--move", "--to", "home", sid2}, exitFail, "no session"},
		{"not in --from", nil, []string{"--move", "--from", "home", "--to", "work", sid}, exitFail, "no session"},
		{"already there", nil, []string{"--move", "--to", "work", sid}, exitUsage, "already in profile work"},
		{"running", func(f *fixture, dst, work string) {
			f.write(filepath.Join(work, "sessions", "4242.json"), `{"pid":4242,"sessionId":"`+sid+`"}`, 0o644)
			f.write(filepath.Join(f.root, "proc", "4242", "stat"), "4242 (claude) S 1\n", 0o644)
		}, []string{"--copy", "--to", "home", sid}, exitFail, "is running (PID 4242) in profile work"},
		{"running, a move", func(f *fixture, dst, work string) {
			f.write(filepath.Join(work, "sessions", "4242.json"), `{"pid":4242,"sessionId":"`+sid+`"}`, 0o644)
			f.write(filepath.Join(f.root, "proc", "4242", "stat"), "4242 (claude) S 1\n", 0o644)
		}, []string{"--move", "--to", "home", sid}, exitFail, "is running (PID 4242) in profile work"},
		// A Claude of another profile can have it open through a symlink.
		{"running in another profile", func(f *fixture, dst, work string) {
			third := f.profile("third", "t@example.com")
			f.write(filepath.Join(third, "sessions", "4242.json"), `{"pid":4242,"sessionId":"`+sid+`"}`, 0o644)
			f.write(filepath.Join(f.root, "proc", "4242", "stat"), "4242 (claude) S 1\n", 0o644)
		}, []string{"--move", "--to", "home", sid}, exitFail, "is running (PID 4242) in profile third"},
		{"the destination links into the source", func(f *fixture, dst, work string) {
			if err := os.MkdirAll(filepath.Join(dst, "projects"), 0o755); err != nil {
				panic(err)
			}
			if err := os.Symlink(filepath.Join(work, "projects", "-src"), filepath.Join(dst, "projects", "-src")); err != nil {
				panic(err)
			}
		}, []string{"--copy", "--to", "home", sid}, exitFail, "is a link into the source profile"},
		{"in two profiles", func(f *fixture, dst, work string) {
			f.write(filepath.Join(dst, "projects", "-src", sid+".jsonl"), "{}\n", 0o600)
			f.profile("third", "t@example.com")
		}, []string{"--move", "--to", "third", sid}, exitUsage, "--from"},
		{"destination has it", func(f *fixture, dst, work string) {
			f.write(filepath.Join(dst, "projects", "-other", sid+".jsonl"), "{}\n", 0o600)
		}, []string{"--move", "--from", "work", "--to", "home", sid}, exitFail, "already in the destination"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f, dst, work := migrateFixture(t)
			if tc.setup != nil {
				tc.setup(f, dst, work)
			}
			got := f.run("claude-profile", append([]string{"migrate"}, tc.args...)...)
			if got != tc.exit || !strings.Contains(f.errb.String(), tc.want) {
				t.Errorf("exit %d, want %d with %q:\n%s", got, tc.exit, tc.want, f.errb)
			}
			if tc.setup == nil && exists(filepath.Join(dst, "projects")) {
				t.Error("something was written to the destination")
			}
			if !exists(filepath.Join(work, "projects", "-src", sid+".jsonl")) {
				t.Error("the source transcript is gone")
			}
		})
	}
}

func TestMigrateFromPicksAmongProfiles(t *testing.T) {
	f, dst, work := migrateFixture(t)
	f.write(filepath.Join(dst, "projects", "-src", sid+".jsonl"), "{}\n", 0o600)
	third := f.profile("third", "t@example.com")
	if got := f.run("claude-profile", "migrate", "--move", "--from", "work", "--to", "third", sid); got != exitOK {
		t.Fatalf("exit %d: %s", got, f.errb)
	}
	if exists(filepath.Join(work, "projects", "-src", sid+".jsonl")) || !exists(filepath.Join(dst, "projects", "-src", sid+".jsonl")) ||
		!exists(filepath.Join(third, "projects", "-src", sid+".jsonl")) {
		t.Error("the wrong profile's session moved")
	}
}

func TestMigrateWarnings(t *testing.T) {
	f, _, work := migrateFixture(t)
	f.profile("fresh", "")
	f.write(filepath.Join(work, "projects", "-src", sid+".jsonl"),
		`{"type":"session-owner","accountUuid":"a","restricted":["ldr"],"sessionId":"`+sid+`"}`+"\n", 0o600)
	if got := f.run("claude-profile", "migrate", "--copy", "--to", "fresh", sid); got != exitOK {
		t.Fatalf("exit %d: %s", got, f.errb)
	}
	for _, want := range []string{"profile fresh is not logged in", "limited retention"} {
		if !strings.Contains(f.errb.String(), want) {
			t.Errorf("warnings lack %q:\n%s", want, f.errb)
		}
	}
}

// An expired login leaves the account in .claude.json: Claude Code is asked.
func TestMigrateWarnsOfAnExpiredLogin(t *testing.T) {
	for _, tc := range []struct {
		name, status string
		warns        bool
	}{
		{"expired", `{"loggedIn": false, "authMethod": "none"}`, true},
		{"valid", `{"loggedIn": true}`, false},
		{"no answer", ``, false},
		{"not JSON", `claude: unknown command auth`, false},
		{"no loggedIn key", `{"authMethod": "none"}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, dst, _ := migrateFixture(t)
			var asked [][]string
			f.d.Run = func(argv, env []string, stdin io.Reader, stdout, stderr io.Writer) error {
				asked = append(asked, append(argv[1:], env...))
				io.WriteString(stdout, tc.status)
				return errors.New("exit status 1")
			}
			if got := f.run("claude-profile", "migrate", "--copy", "--to", "home", sid); got != exitOK {
				t.Fatalf("exit %d: %s", got, f.errb)
			}
			if got := strings.Contains(f.errb.String(), "profile home is not logged in"); got != tc.warns {
				t.Errorf("warned %v, want %v:\n%s", got, tc.warns, f.errb)
			}
			// It asked once, about the destination, through CLAUDE_CONFIG_DIR.
			// (The default profile, the one without CLAUDE_CONFIG_DIR, is
			// never a destination now: it is reserved for Claude Desktop.)
			if len(asked) != 1 || !slices.Equal(asked[0][:2], []string{"auth", "status"}) ||
				!slices.Contains(asked[0], "CLAUDE_CONFIG_DIR="+dst) {
				t.Errorf("asked %q", asked)
			}
			if tc.warns && !strings.Contains(f.errb.String(), "CLAUDE_CONFIG_DIR="+dst+" claude auth login") {
				t.Errorf("the warning does not say how to log in:\n%s", f.errb)
			}
		})
	}
	t.Run("a named profile is asked through CLAUDE_CONFIG_DIR", func(t *testing.T) {
		f, dst, work := migrateFixture(t)
		f.write(filepath.Join(dst, "projects", "-src", sid2+".jsonl"), "{}\n", 0o600)
		var envs [][]string
		f.d.Run = func(argv, env []string, stdin io.Reader, stdout, stderr io.Writer) error {
			envs = append(envs, env)
			return nil
		}
		if got := f.run("claude-profile", "migrate", "--copy", "--to", "work", sid2); got != exitOK {
			t.Fatalf("exit %d: %s", got, f.errb)
		}
		if len(envs) != 1 || !slices.Contains(envs[0], "CLAUDE_CONFIG_DIR="+work) {
			t.Errorf("asked with %q", envs)
		}
	})
}

// What can go wrong between the copy and the removal of a move's source
// leaves the session where it was, whole, and takes the copy away again.
func TestMigrateKeepsTheSourceUnlessTheCopyChecksOut(t *testing.T) {
	real := verifyPlan
	defer func() { verifyPlan = real }()
	for _, tc := range []struct {
		name   string
		during func(t *testing.T, f *fixture, p *migrate.Plan, dst, work string) (migrate.Verified, error)
		want   string
		copyOK bool // a --copy still succeeds
	}{
		{"the copy is damaged", func(t *testing.T, f *fixture, p *migrate.Plan, dst, work string) (migrate.Verified, error) {
			if err := os.Remove(filepath.Join(dst, "file-history", p.TargetID(), "abc@v1")); err != nil {
				t.Fatal(err)
			}
			return real(p)
		}, "its copy did not check out, and the copy in profile home was removed again", false},
		{"the session is started meanwhile", func(t *testing.T, f *fixture, p *migrate.Plan, dst, work string) (migrate.Verified, error) {
			f.write(filepath.Join(work, "sessions", "4242.json"), `{"pid":4242,"sessionId":"`+sid+`"}`, 0o644)
			f.write(filepath.Join(f.root, "proc", "4242", "stat"), "4242 (claude) S 1\n", 0o644)
			return real(p)
		}, "it was started (PID 4242, in profile work) while it was being copied, and the copy in profile home was removed again", true},
		{"the source is written after the check", func(t *testing.T, f *fixture, p *migrate.Plan, dst, work string) (migrate.Verified, error) {
			v, err := real(p)
			tr := filepath.Join(work, "projects", "-src", sid+".jsonl")
			data, _ := os.ReadFile(tr)
			f.write(tr, string(data)+`{"type":"user","sessionId":"`+sid+`"}`+"\n", 0o600)
			return v, err
		}, "the source changed after it was verified", true},
	} {
		for _, mode := range []string{"--move", "--copy"} {
			t.Run(tc.name+" "+mode, func(t *testing.T) {
				f, dst, work := migrateFixture(t)
				verifyPlan = func(p *migrate.Plan) (migrate.Verified, error) { return tc.during(t, f, p, dst, work) }
				got := f.run("claude-profile", "migrate", mode, "--to", "home", sid)
				tr := filepath.Join(work, "projects", "-src", sid+".jsonl")
				if !exists(tr) || !exists(filepath.Join(work, "file-history", sid, "abc@v1")) {
					t.Fatalf("the source is gone:\n%s", f.errb)
				}
				if mode == "--copy" && tc.copyOK {
					if got != exitOK {
						t.Errorf("exit %d:\n%s", got, f.errb)
					}
					return
				}
				if got != exitFail || !strings.Contains(f.errb.String(), tc.want) || !strings.Contains(f.errb.String(), "is still in profile work, untouched") {
					t.Errorf("exit %d, want %d with %q:\n%s", got, exitFail, tc.want, f.errb)
				}
				if strings.Contains(f.out.String(), "moved") || strings.Contains(f.out.String(), "copied") {
					t.Errorf("reported a migration:\n%s", f.out)
				}
				// The session is in one profile only, and the destination holds
				// nothing of it but the prompt-history lines.
				for _, rel := range []string{"projects", "file-history"} {
					if exists(filepath.Join(dst, rel)) {
						t.Errorf("%s is left in the destination", rel)
					}
				}
				f.out.Reset()
				if got := f.run("claude-profile", "which", sid); got != exitOK || !strings.HasPrefix(f.out.String(), "work\t") {
					t.Errorf("which: exit %d, %q", got, f.out)
				}
			})
		}
	}
}

func TestMigrateDryRunCopySaysTheIDIsAnExample(t *testing.T) {
	f, _, _ := migrateFixture(t)
	if got := f.run("claude-profile", "migrate", "--copy", "--dry-run", "--to", "home", sid); got != exitOK || !strings.Contains(f.out.String(), "(an example: the copy gets a new random ID each time)") {
		t.Errorf("exit %d:\n%s", got, f.out)
	}
}

// A copy that was written at the destination before it was checked (a Claude
// resumed it there) is not the source's any more, and not migrate's to
// delete: both sides stay, and the error says so.
func TestMigrateLeavesACopyThatWasWrittenTo(t *testing.T) {
	real := verifyPlan
	defer func() { verifyPlan = real }()
	f, dst, work := migrateFixture(t)
	var copyPath string
	verifyPlan = func(p *migrate.Plan) (migrate.Verified, error) {
		copyPath = p.Transcript()
		data, _ := os.ReadFile(copyPath)
		f.write(copyPath, string(data)+`{"type":"user","sessionId":"`+sid+`"}`+"\n", 0o600)
		return real(p)
	}
	got := f.run("claude-profile", "migrate", "--move", "--to", "home", sid)
	for _, want := range []string{"is still in profile work, untouched", "could not be removed again", "was written after it was copied, and is left in place"} {
		if got != exitFail || !strings.Contains(f.errb.String(), want) {
			t.Errorf("exit %d, want %d with %q:\n%s", got, exitFail, want, f.errb)
		}
	}
	if !exists(filepath.Join(work, "projects", "-src", sid+".jsonl")) || !exists(copyPath) {
		t.Error("a transcript is gone")
	}
	// What was not written to is removed.
	if exists(filepath.Join(dst, "file-history")) {
		t.Error("file-history is left in the destination")
	}
}

func TestMigrateDoesNotWaitForAClaudeThatHangs(t *testing.T) {
	old := authStatusTimeout
	authStatusTimeout = 20 * time.Millisecond
	defer func() { authStatusTimeout = old }()
	f, _, _ := migrateFixture(t)
	hang := make(chan struct{})
	defer close(hang)
	f.d.Run = func(argv, env []string, stdin io.Reader, stdout, stderr io.Writer) error {
		<-hang
		return nil
	}
	if got := f.run("claude-profile", "migrate", "--copy", "--to", "home", sid); got != exitOK || strings.Contains(f.errb.String(), "not logged in") {
		t.Errorf("exit %d:\n%s", got, f.errb)
	}
}

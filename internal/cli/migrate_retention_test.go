package cli

import (
	"encoding/json"
	"maps"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mithro/go-claude-profile/internal/migrate"
	"github.com/mithro/go-claude-profile/internal/sessions"
	"github.com/mithro/go-claude-profile/internal/tui"
)

// limit gives the profile at dir the policy of an organisation with limited
// retention, as Claude Code keeps it.
func (f *fixture) limit(dir string) {
	f.write(filepath.Join(dir, "policy-limits.json"), `{"restrictions":{},"compliance_taints":["ldr"]}`, 0o600)
}

func TestMigrateRefusesALimitedRetentionAccount(t *testing.T) {
	for _, mode := range []string{"--move", "--copy"} {
		for _, also := range [][]string{nil, {"--dry-run"}, {"--json"}} {
			t.Run(mode+strings.Join(also, ""), func(t *testing.T) {
				f, dst, work := migrateFixture(t)
				f.loginAs(dst, "me@example.com", "home")
				f.limit(dst)
				before := f.tree(dst, work)
				args := append([]string{"migrate", mode, "--to", "home"}, also...)
				if got := f.run("claude-profile", append(args, sid)...); got != exitFail {
					t.Errorf("exit %d, want %d: %s", got, exitFail, f.errb)
				}
				for _, want := range []string{"profile home", "limited retention", "may not be able to come back", "--allow-limited-retention", filepath.Join(dst, "policy-limits.json")} {
					if !strings.Contains(f.errb.String(), want) {
						t.Errorf("stderr lacks %q:\n%s", want, f.errb)
					}
				}
				if f.out.Len() != 0 {
					t.Errorf("stdout: %s", f.out)
				}
				if after := f.tree(dst, work); !maps.Equal(before, after) {
					t.Errorf("something changed on disk:\nbefore %q\n after %q", before, after)
				}
				if got := f.run("claude-profile", append(args, "--allow-limited-retention", sid)...); got != exitOK {
					t.Errorf("allowed: exit %d: %s", got, f.errb)
				}
				if len(also) == 1 && also[0] == "--json" {
					var res migrateResult
					if err := json.Unmarshal(f.out.Bytes(), &res); err != nil || res.Retention != migrate.RetentionLimited {
						t.Errorf("%v: %s", err, f.out)
					}
				}
			})
		}
	}
}

// The flag lifts only that refusal: the owner of a restricted session is
// left alone, and the warning stays.
func TestAllowLimitedRetentionLiftsNoRestriction(t *testing.T) {
	f, dst, work := migrateFixture(t)
	f.loginAs(dst, "me@example.com", "home")
	f.limit(dst)
	f.write(filepath.Join(work, "projects", "-src", sid+".jsonl"), ownerRecord("work", `,"restricted":["ldr"]`, sid), 0o600)
	if got := f.run("claude-profile", "migrate", "--move", "--allow-limited-retention", "--to", "home", sid); got != exitOK {
		t.Fatalf("exit %d: %s", got, f.errb)
	}
	if !strings.Contains(f.out.String(), "owner: left as it is: the session is restricted") || !strings.Contains(f.errb.String(), "Claude Code may refuse to resume it") {
		t.Errorf("stdout %s\nstderr %s", f.out, f.errb)
	}
	if got := f.run("claude-profile", "migrate", "--move", "--allow-limited-retention", "--to", "work", sid2); got != exitFail {
		t.Errorf("no such session: exit %d", got)
	}
}

// An account that cannot be limited is migrated to in silence; one whose
// files do not say is too, with a warning when it is an organisation's.
func TestMigrateRetentionUnlimitedOrUnknown(t *testing.T) {
	for _, tc := range []struct {
		kind  string
		want  migrate.Retention
		warns bool
	}{
		{"claude_max", migrate.RetentionOrdinary, false},
		{"claude_pro", migrate.RetentionOrdinary, false},
		{"claude_team", migrate.RetentionUnknown, true},
		{"claude_enterprise", migrate.RetentionUnknown, true},
		{"", migrate.RetentionUnknown, false},
	} {
		f, dst, _ := migrateFixture(t)
		f.write(filepath.Join(dst, ".claude.json"), `{"oauthAccount": {"emailAddress": "me@example.com", "accountUuid": "acct-home", "organizationUuid": "org-home", "organizationType": "`+tc.kind+`"}}`, 0o644)
		if got := f.run("claude-profile", "migrate", "--move", "--json", "--to", "home", sid); got != exitOK {
			t.Fatalf("%s: exit %d: %s", tc.kind, got, f.errb)
		}
		var res migrateResult
		if err := json.Unmarshal(f.out.Bytes(), &res); err != nil || res.Retention != tc.want {
			t.Errorf("%s: %v, retention %q, want %q", tc.kind, err, res.Retention, tc.want)
		}
		if got := strings.Contains(f.errb.String(), "cannot tell whether profile home's organisation has limited retention"); got != tc.warns {
			t.Errorf("%s: warned %v: %s", tc.kind, got, f.errb)
		}
	}
}

// A saved policy that cannot be used is told of whatever the login is: it
// may say what is not known.
func TestMigrateWarnsOfAPolicyItCannotUse(t *testing.T) {
	for _, kind := range []string{"claude_max", "claude_enterprise", ""} {
		for _, policy := range []string{"not JSON", "null", `{"restrictions":{},"compliance_taints":[{"name":"ldr"}]}`} {
			f, dst, _ := migrateFixture(t)
			f.write(filepath.Join(dst, ".claude.json"), `{"oauthAccount": {"emailAddress": "me@example.com", "accountUuid": "acct-home", "organizationUuid": "org-home", "organizationType": "`+kind+`"}}`, 0o644)
			path := filepath.Join(dst, "policy-limits.json")
			f.write(path, policy, 0o600)
			if got := f.run("claude-profile", "migrate", "--copy", "--json", "--to", "home", sid); got != exitOK {
				t.Fatalf("%s, %s: exit %d: %s", kind, policy, got, f.errb)
			}
			if !strings.Contains(f.out.String(), `"retention": "unknown"`) || !strings.Contains(f.errb.String(), "cannot tell whether profile home's organisation has limited retention") || !strings.Contains(f.errb.String(), path) {
				t.Errorf("%s, %s: stdout %s\nstderr %s", kind, policy, f.out, f.errb)
			}
		}
	}
}

func TestMoveRefusesALimitedRetentionAccount(t *testing.T) {
	w := newMoveWorld(t)
	shortMoveWait(t, 5*time.Second)
	w.loginAs(w.home, "c@example.com", "home")
	w.limit(w.home)
	before := w.tree(w.work, w.home)
	past := sessions.Session{Profile: "work", ID: sidPast, State: sessions.Past, Label: "past-one"}
	for _, s := range []sessions.Session{w.running(), past} {
		note, err := moveSession(w.d, s, "home")
		if err == nil || !strings.Contains(err.Error(), "limited retention") ||
			!strings.Contains(err.Error(), "claude-profile migrate --move --allow-limited-retention --to home "+s.ID) {
			t.Errorf("%s: note %q err %v", s.Label, note, err)
		} else if got := strings.Contains(err.Error(), "once it is suspended"); got != (s.State == sessions.Running) {
			t.Errorf("%s: %v", s.Label, err)
		}
	}
	if len(w.events) != 0 || len(suspendRuns(w.fixture)) != 0 {
		t.Errorf("ran %q", w.events)
	}
	if after := w.tree(w.work, w.home); !maps.Equal(before, after) {
		t.Errorf("something changed on disk:\nbefore %q\n after %q", before, after)
	}
}

// The move resumes the session at once, and that is what can restrict it:
// where the command would warn that it cannot tell, the screens refuse, and
// give the command. Where it would not warn, they move.
func TestMoveWhereTheRetentionIsNotKnown(t *testing.T) {
	login := func(kind string) string {
		return `{"oauthAccount": {"emailAddress": "c@example.com", "accountUuid": "acct-home", "organizationUuid": "org-home", "organizationType": "` + kind + `"}}`
	}
	for _, tc := range []struct {
		kind, policy string
		moves        bool
	}{
		{"claude_enterprise", "", false},
		{"claude_team", "", false},
		{"claude_max", "null", false},
		{"", "null", false},
		{"claude_max", "", true},
		{"claude_pro", "", true},
		{"", "", true},
		{"claude_enterprise", `{"restrictions":{},"compliance_taints":[]}`, true},
	} {
		for _, state := range []string{sessions.Running, sessions.Past} {
			w := newMoveWorld(t)
			shortMoveWait(t, 5*time.Second)
			w.write(filepath.Join(w.home, ".claude.json"), login(tc.kind), 0o644)
			if tc.policy != "" {
				w.write(filepath.Join(w.home, "policy-limits.json"), tc.policy, 0o600)
			}
			s := w.running()
			if state == sessions.Past {
				s = sessions.Session{Profile: "work", ID: sidPast, State: sessions.Past, Label: "past-one"}
			}
			before := w.tree(w.work, w.home)
			note, err := moveSession(w.d, s, "home")
			if tc.moves {
				if err != nil || note != "moved "+s.Label+" to home" || w.where(s.ID) != "home" {
					t.Errorf("%q, %s, %s: note %q err %v", tc.kind, tc.policy, s.Label, note, err)
				}
				continue
			}
			if err == nil || !strings.Contains(err.Error(), "moved nothing: cannot tell whether profile home's organisation has limited retention") ||
				!strings.HasSuffix(err.Error(), ": claude-profile migrate --move --to home "+s.ID) ||
				strings.Contains(err.Error(), "once it is suspended") != (state == sessions.Running) {
				t.Errorf("%q, %s, %s: note %q err %v", tc.kind, tc.policy, s.Label, note, err)
			}
			if len(w.events) != 0 || len(suspendRuns(w.fixture)) != 0 {
				t.Errorf("%q, %s, %s: ran %q", tc.kind, tc.policy, s.Label, w.events)
			}
			if after := w.tree(w.work, w.home); !maps.Equal(before, after) {
				t.Errorf("%q, %s, %s: something changed on disk", tc.kind, tc.policy, s.Label)
			}
		}
	}
}

// The screens get a refusal's command apart from its reason, to show it
// whole (tui.MsgDone); in an error, and on stderr, the two are one line.
func TestMoveRefusalGivesTheScreenItsCommand(t *testing.T) {
	for _, limited := range []bool{true, false} {
		w := newMoveWorld(t)
		w.write(filepath.Join(w.home, ".claude.json"), `{"oauthAccount": {"emailAddress": "c@example.com", "accountUuid": "acct-home", "organizationUuid": "org-home", "organizationType": "claude_team"}}`, 0o644)
		flag, why := "", "cannot tell whether profile home's organisation has limited retention"
		if limited {
			w.limit(w.home)
			flag, why = " --allow-limited-retention", "profile home is used with an organisation that has limited retention"
		}
		s := w.running()
		msg, ok := runAction(w.d, tui.Action{Kind: tui.ActMove, Session: s, To: "home"}).(tui.MsgDone)
		if want := "claude-profile migrate --move" + flag + " --to home " + s.ID; !ok || msg.Command != want {
			t.Errorf("command %q, want %q", msg.Command, want)
		}
		if !strings.HasPrefix(msg.Note, "moved nothing: "+why) || strings.Contains(msg.Note, w.home) || len(msg.Note) > 240 || !strings.HasSuffix(msg.Note, "once it is suspended or has exited:") {
			t.Errorf("reason %q", msg.Note)
		}
		if _, err := moveSession(w.d, s, "home"); err == nil || err.Error() != msg.Note+" "+msg.Command {
			t.Errorf("%v", err)
		}
	}
}

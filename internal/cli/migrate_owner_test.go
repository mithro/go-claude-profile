package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mithro/go-claude-profile/internal/migrate"
	"github.com/mithro/go-claude-profile/internal/sessions"
)

func ownerRecord(who, rest, id string) string {
	return `{"type":"session-owner","accountUuid":"acct-` + who + `","organizationUuid":"org-` + who + `"` + rest + `,"sessionId":"` + id + `"}` + "\n"
}

// loginAs gives the profile at dir a login with the UUIDs acct-who and
// org-who.
func (f *fixture) loginAs(dir, email, who string) {
	f.t.Helper()
	f.write(filepath.Join(dir, ".claude.json"), `{"oauthAccount": {"emailAddress": "`+email+`", "accountUuid": "acct-`+who+`", "organizationUuid": "org-`+who+`"}}`, 0o644)
}

func TestMigrateOwner(t *testing.T) {
	for _, tc := range []struct {
		name, owner string // the record in the transcript
		to          string // who home is logged in as; "" names no account
		want        migrate.OwnerState
		line, would string // what is said; "" for no line
		warns       bool
	}{
		{"another account", ownerRecord("work", `,"via":"login"`, sid), "home", "changed", "owner: now profile home's account", "owner: would become profile home's account", false},
		{"the same account", ownerRecord("home", "", sid), "home", "same", "", "", false},
		{"no owner", "", "home", "none", "", "", false},
		{"no account named", ownerRecord("work", "", sid), "", "unknown", "owner: left as it is: profile home names no account to give the session to", "", false},
		{"restricted", ownerRecord("work", `,"restricted":["ldr"]`, sid), "home", "restricted", "owner: left as it is: the session is restricted to its organisation", "", true},
	} {
		for _, mode := range []string{"--move", "--copy"} {
			t.Run(tc.name+" "+mode, func(t *testing.T) {
				f, dst, work := migrateFixture(t)
				if tc.to != "" {
					f.loginAs(dst, "me@example.com", tc.to)
				}
				path := filepath.Join(work, "projects", "-src", sid+".jsonl")
				body := `{"type":"custom-title","customTitle":"my-session","sessionId":"` + sid + `"}` + "\n" + tc.owner
				f.write(path, body, 0o600)
				would := tc.would
				if would == "" {
					would = tc.line
				}
				says := func(want string) {
					t.Helper()
					if want == "" && strings.Contains(f.out.String(), "owner: ") || !strings.Contains(f.out.String(), want) {
						t.Errorf("output, want %q:\n%s", want, f.out)
					}
					if got := strings.Contains(f.errb.String(), "limited retention"); got != tc.warns {
						t.Errorf("warned %v, want %v:\n%s", got, tc.warns, f.errb)
					}
				}
				if got := f.run("claude-profile", "migrate", mode, "--dry-run", "--to", "home", sid); got != exitOK {
					t.Fatalf("exit %d: %s", got, f.errb)
				}
				says(would)
				if data, _ := os.ReadFile(path); string(data) != body {
					t.Error("the dry run changed the source")
				}
				if got := f.run("claude-profile", "migrate", mode, "--dry-run", "--json", "--to", "home", sid); got != exitOK || !strings.Contains(f.out.String(), `"owner": "`+string(tc.want)+`"`) {
					t.Errorf("exit %d, JSON %s", got, f.out)
				}
				if got := f.run("claude-profile", "migrate", mode, "--to", "home", sid); got != exitOK {
					t.Fatalf("exit %d: %s", got, f.errb)
				}
				says(tc.line)
				if got := strings.Contains(f.out.String(), "identical to the source but for the owner record\n"); got != (tc.want == "changed") {
					t.Errorf("verified as:\n%s", f.out)
				}
				made, _ := filepath.Glob(filepath.Join(dst, "projects", "-src", "*.jsonl"))
				if len(made) != 1 {
					t.Fatalf("transcripts %q", made)
				}
				id := strings.TrimSuffix(filepath.Base(made[0]), ".jsonl")
				want := strings.ReplaceAll(body, sid, id)
				if tc.want == "changed" {
					want += ownerRecord("home", "", id)
				}
				if data, _ := os.ReadFile(made[0]); string(data) != want {
					t.Errorf("transcript\n%s\nwant\n%s", data, want)
				}
				if data, _ := os.ReadFile(path); mode == "--copy" && string(data) != body {
					t.Error("the copy changed the source")
				}
			})
		}
	}
}

// A session restricted to another organisation is warned about though the
// email is the same in both.
func TestMigrateWarnsOfAnotherOrganisationWithTheSameEmail(t *testing.T) {
	f, dst, work := migrateFixture(t)
	f.loginAs(work, "me@example.com", "work")
	f.loginAs(dst, "me@example.com", "home")
	f.write(filepath.Join(work, "projects", "-src", sid+".jsonl"), ownerRecord("work", `,"restricted":["ldr"]`, sid), 0o600)
	if got := f.run("claude-profile", "migrate", "--copy", "--json", "--to", "home", sid); got != exitOK || !strings.Contains(f.errb.String(), "limited retention") {
		t.Errorf("exit %d: %s", got, f.errb)
	}
	var res migrateResult
	if err := json.Unmarshal(f.out.Bytes(), &res); err != nil || res.Owner != migrate.OwnerRestricted {
		t.Errorf("%v: %s", err, f.out)
	}
}

// A restricted session is warned about though neither profile names an
// email to compare, nor the destination an account.
func TestMigrateWarnsOfARestrictedSessionWithoutAccounts(t *testing.T) {
	f, _, work := migrateFixture(t)
	f.profile("work", "")
	f.profile("home", "")
	f.write(filepath.Join(work, "projects", "-src", sid+".jsonl"), ownerRecord("work", `,"restricted":["ldr"]`, sid), 0o600)
	if got := f.run("claude-profile", "migrate", "--copy", "--dry-run", "--to", "home", sid); got != exitOK || !strings.Contains(f.errb.String(), "limited retention") {
		t.Errorf("exit %d: %s", got, f.errb)
	}
}

// The screens' move gives the session to its new profile's account, and
// says so on the footer.
func TestMoveSaysTheOwner(t *testing.T) {
	for _, tc := range []struct{ rest, want string }{
		{"", "moved past-one to home (owner now profile home's account)"},
		{`,"restricted":["ldr"]`, "moved past-one to home (owner left as it is: the session is restricted to its organisation)"},
	} {
		w := newMoveWorld(t)
		w.loginAs(w.home, "c@example.com", "home")
		m, _ := filepath.Glob(filepath.Join(w.work, "projects", "*", sidPast+".jsonl"))
		if len(m) != 1 {
			t.Fatalf("transcripts %q", m)
		}
		w.write(m[0], ownerRecord("work", tc.rest, sidPast), 0o600)
		s := sessions.Session{Profile: "work", ID: sidPast, State: sessions.Past, Label: "past-one"}
		note, err := moveSession(w.d, s, "home")
		if err != nil || note != tc.want {
			t.Errorf("note %q err %v, want %q", note, err, tc.want)
		}
		m, _ = filepath.Glob(filepath.Join(w.home, "projects", "*", sidPast+".jsonl"))
		if len(m) != 1 {
			t.Fatalf("moved transcripts %q", m)
		}
		data, _ := os.ReadFile(m[0])
		if got := strings.HasSuffix(string(data), ownerRecord("home", "", sidPast)); got != (tc.rest == "") {
			t.Errorf("transcript:\n%s", data)
		}
	}
}

package cli

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestListJSON(t *testing.T) {
	f := newFixture(t)
	f.profile("default", "me@example.com")
	f.profile("work", "c@example.com")
	f.profile("fresh", "")
	f.config(`{"accounts": ["w@example.com"], "profiles": {"work": {"account": "w@example.com"}},
		"configs": {"work": {"from": "clean", "settings": {"model": "opus"}}, "base": {"from": "~/base"}, "lean": {"from": "work"}}}`)
	if got := f.run("claude-profile", "list", "--json"); got != exitOK {
		t.Fatalf("exit %d: %s", got, f.errb)
	}
	var out listOutput
	if err := json.Unmarshal(f.out.Bytes(), &out); err != nil {
		t.Fatalf("%v in %s", err, f.out)
	}
	if want := []string{"c@example.com", "me@example.com", "w@example.com"}; !reflect.DeepEqual(out.Accounts, want) {
		t.Errorf("accounts = %q, want %q", out.Accounts, want)
	}
	var names []string
	for _, p := range out.Profiles {
		names = append(names, p.Name)
	}
	if want := []string{"default", "fresh", "work"}; !reflect.DeepEqual(names, want) {
		t.Errorf("profiles = %q, want %q", names, want)
	}
	work := out.Profiles[2]
	if work.Account != "c@example.com" || work.ExpectedAccount != "w@example.com" || !work.LoggedIn || work.Dir != f.home+"/.claude-work" {
		t.Errorf("work = %+v", work)
	}
	if out.Profiles[1].LoggedIn {
		t.Error("fresh is logged in")
	}
	// The two built in, then config.json's by name; a directory is given
	// whole.
	want := []configOut{{Name: "default", From: "default"}, {Name: "clean", From: "clean"},
		{Name: "base", From: f.home + "/base"}, {Name: "lean", From: "work"}, {Name: "work", From: "clean"}}
	if !reflect.DeepEqual(out.Configs, want) {
		t.Errorf("configs = %+v, want %+v", out.Configs, want)
	}
}

func TestListText(t *testing.T) {
	f := newFixture(t)
	f.profile("default", "me@example.com")
	if got := f.run("claude-profile", "list"); got != exitOK {
		t.Fatalf("exit %d: %s", got, f.errb)
	}
	if !strings.Contains(f.out.String(), "me@example.com\n  default ") || strings.Contains(f.out.String(), "new profile") {
		t.Errorf("list = %q", f.out.String())
	}
	// The configs come last: the two built in, then config.json's.
	if want := "not logged in\nconfigs\n  default          from default\n  clean            from clean\n"; !strings.HasSuffix(f.out.String(), want) {
		t.Errorf("list = %q, want it to end %q", f.out.String(), want)
	}
	f.config(`{"configs": {"lean": {"from": "~/base", "settings": {"model": "opus"}}}}`)
	if got := f.run("claude-profile", "list"); got != exitOK {
		t.Fatalf("exit %d: %s", got, f.errb)
	}
	if want := "  clean            from clean\n  lean             from ~/base\n"; !strings.HasSuffix(f.out.String(), want) {
		t.Errorf("list = %q, want it to end %q", f.out.String(), want)
	}
}

// keys returns the sorted key set of a decoded JSON object.
func keys(m map[string]any) []string {
	var ks []string
	for k := range m {
		ks = append(ks, k)
	}
	slices.Sort(ks)
	return ks
}

func TestListJSONKeys(t *testing.T) {
	f := newFixture(t)
	f.profile("default", "me@example.com")
	f.profile("work", "c@example.com")
	f.config(`{"profiles": {"work": {"account": "w@example.com"}}}`)
	if got := f.run("claude-profile", "list", "--json"); got != exitOK {
		t.Fatalf("exit %d: %s", got, f.errb)
	}
	var out map[string]any
	if err := json.Unmarshal(f.out.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if got, want := keys(out), []string{"account_details", "accounts", "chromes", "configs", "profiles"}; !reflect.DeepEqual(got, want) {
		t.Errorf("top-level keys = %q, want %q", got, want)
	}
	profs := out["profiles"].([]any)
	base := []string{"account", "chromes", "default", "dir", "logged_in", "name", "reserved"}
	if got := keys(profs[0].(map[string]any)); !reflect.DeepEqual(got, base) {
		t.Errorf("default profile keys = %q, want %q", got, base)
	}
	withExpected := append(slices.Clone(base), "expected_account")
	slices.Sort(withExpected)
	if got := keys(profs[1].(map[string]any)); !reflect.DeepEqual(got, withExpected) {
		t.Errorf("work profile keys = %q, want %q", got, withExpected)
	}
	// configs is always there, and never empty: the two built in.
	cfgs := out["configs"].([]any)
	if len(cfgs) != 2 {
		t.Fatalf("configs = %v, want the two built in", cfgs)
	}
	for _, c := range cfgs {
		if got, want := keys(c.(map[string]any)), []string{"from", "name"}; !reflect.DeepEqual(got, want) {
			t.Errorf("config keys = %q, want %q", got, want)
		}
	}
}

func TestListJSONNoteKey(t *testing.T) {
	f := newFixture(t)
	f.profile("default", "me@example.com")
	f.write(f.home+"/.claude-broken/.claude.json", "{not json", 0o644)
	if got := f.run("claude-profile", "list", "--json"); got != exitOK {
		t.Fatalf("exit %d: %s", got, f.errb)
	}
	var out struct {
		Profiles []map[string]any `json:"profiles"`
	}
	if err := json.Unmarshal(f.out.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	for _, p := range out.Profiles {
		if p["name"] == "broken" {
			if _, ok := p["note"]; !ok {
				t.Errorf("broken profile has no note key: %v", p)
			}
			return
		}
	}
	t.Errorf("no broken profile in %s", f.out)
}

// Limits config.json sets that cannot take effect are a warning on stderr
// from list, text or --json; the output itself and the exit status are
// unchanged, as other tools read them.
func TestListWarnsLimitsWithoutEffect(t *testing.T) {
	const limits = `{"profiles": {"default": {"slice_limits": {"MemoryMax": "20G"}, "session_limits": {"TasksMax": "100"}}}}`
	cases := map[string]struct {
		config           string
		setUp, isProfile bool
		want, dontWant   []string
	}{
		"neither set up nor through claude-profile": {limits, false, false,
			[]string{
				"claude-profile: warning: profiles.default.slice_limits do not take effect: the slice units are not set up; run claude-profile setup install\n",
				"claude-profile: warning: profiles.default.session_limits, profiles.default.slice_limits do not take effect for sessions started as claude: ",
				"/bin/claude is not claude-profile (see claude-profile doctor)\n",
			}, nil},
		"set up, through claude-profile": {limits, true, true, nil, []string{"warning"}},
		"no limits configured":           {`{}`, false, false, nil, []string{"warning"}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			for _, args := range [][]string{{"list"}, {"list", "--json"}} {
				f := newFixture(t)
				f.profile("default", "me@example.com")
				f.config(tc.config)
				if tc.isProfile {
					f.claudeIsProfile()
				}
				if tc.setUp {
					f.run("claude-profile", "setup", "install")
				}
				if got := f.run("claude-profile", args...); got != exitOK {
					t.Fatalf("%q: exit %d: %s", args, got, f.errb)
				}
				if args[len(args)-1] == "--json" && !json.Valid(f.out.Bytes()) {
					t.Errorf("list --json output is not JSON: %s", f.out)
				}
				for _, w := range tc.want {
					if !strings.Contains(f.errb.String(), w) {
						t.Errorf("%q: stderr lacks %q:\n%s", args, w, f.errb)
					}
				}
				for _, w := range tc.dontWant {
					if strings.Contains(f.errb.String(), w) {
						t.Errorf("%q: stderr has %q:\n%s", args, w, f.errb)
					}
				}
			}
		})
	}
}

package cli

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// firstRunFixture is configsFixture with a default profile that has been
// through the first-run screens, and the config work, which trusts ~/local.
func firstRunFixture(t *testing.T) (f *fixture, local string) {
	t.Helper()
	f, _, _ = configsFixture(t)
	f.write(filepath.Join(f.home, ".claude.json"), `{"oauthAccount": {"emailAddress": "me@example.com"}, "hasCompletedOnboarding": true}`, 0o600)
	if err := os.Mkdir(filepath.Join(f.home, "local"), 0o755); err != nil {
		t.Fatal(err)
	}
	// As Claude Code records it: the temporary directory may be a link.
	local, err := filepath.EvalSymlinks(filepath.Join(f.home, "local"))
	if err != nil {
		t.Fatal(err)
	}
	f.config(`{"configs": {"work": {"from": "clean", "trusted_folders": ["~/local"]}}}`)
	return f, local
}

func trustedIn(t *testing.T, globalJSON string) []string {
	t.Helper()
	var out []string
	projects, _ := readJSON(t, globalJSON)["projects"].(map[string]any)
	for folder, v := range projects {
		if entry, _ := v.(map[string]any); entry["hasTrustDialogAccepted"] == true {
			out = append(out, folder)
		}
	}
	slices.Sort(out)
	return out
}

// A new profile does not show the first-run screens again, and trusts the
// folders its config lists; doctor finds nothing missing.
func TestNewMarksTheFirstRunAndTrust(t *testing.T) {
	f, local := firstRunFixture(t)
	if code := f.run("claude-profile", "new", "work"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	for _, want := range []string{".claude.json: the first run marked as done", ".claude.json: the folder " + local + " recorded as trusted"} {
		if !strings.Contains(f.errb.String(), want) {
			t.Errorf("%q is not said: %s", want, f.errb)
		}
	}
	global := filepath.Join(f.home, ".claude-work", ".claude.json")
	if v := readJSON(t, global); v["hasCompletedOnboarding"] != true || !slices.Equal(trustedIn(t, global), []string{local}) {
		t.Errorf("%v", v)
	}
	if got := f.doctorLines(); got != "ok    profile work config (work)" {
		t.Errorf("doctor: %s", got)
	}
	// With no list, no folder; the first run all the same.
	if code := f.run("claude-profile", "new", "clean"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	if v := readJSON(t, filepath.Join(f.home, ".claude-clean", ".claude.json")); v["hasCompletedOnboarding"] != true || v["projects"] != nil {
		t.Errorf("clean: %v", v)
	}
}

// Where the default profile has not been through the screens, the new one
// shows them.
func TestNewLeavesTheFirstRunWhereTheBaseHasNotHadIt(t *testing.T) {
	f, _, _ := configsFixture(t)
	if code := f.run("claude-profile", "new", "clean"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	if v := readJSON(t, filepath.Join(f.home, ".claude-clean", ".claude.json")); v["hasCompletedOnboarding"] != nil {
		t.Errorf("%v", v)
	}
}

// doctor, apply --dry-run and inventory report what is missing, apply
// mends it, and the rest of .claude.json stays; nothing of it is printed.
func TestApplyMendsTheFirstRunAndTrust(t *testing.T) {
	f, local := firstRunFixture(t)
	global := filepath.Join(f.profile("work", "w@example.com"), ".claude.json")
	f.write(filepath.Join(filepath.Dir(global), "settings.json"), `{"statusLine": {"type": "command", "command": "~/.claude/bin/statusline.py"}}`, 0o644)
	before := `{"oauthAccount": {"emailAddress": "w@example.com", "secret": "sekrit"}, "big": 12345678901234567890123, "projects": {"/own": {"hasTrustDialogAccepted": true}}}`
	f.write(global, before, 0o600)
	if err := os.Chmod(global, 0o600); err != nil {
		t.Fatal(err)
	}
	f.config(`{"configs": {"work": {"from": "clean", "exact": true, "trusted_folders": ["~/local", "~/gone"]}}, "profiles": {"work": {"config": "work"}}}`)

	doctor := f.doctorLines()
	for _, want := range []string{"2 differences", ".claude.json hasCompletedOnboarding: missing", "trusted folder " + local + ": missing"} {
		if !strings.Contains(doctor, want) {
			t.Errorf("doctor does not say %q:\n%s", want, doctor)
		}
	}
	if !strings.Contains(f.out.String(), "note  profile work: trusted folder "+filepath.Join(f.home, "gone")+" is not a folder here") {
		t.Errorf("doctor does not note the folder that is not there:\n%s", f.out)
	}
	if strings.Contains(doctor, "/own") {
		t.Errorf("doctor reports trust of the profile's own:\n%s", doctor)
	}
	f.run("claude-profile", "inventory", "work")
	for _, want := range []string{".claude.json hasCompletedOnboarding", "trusted folder " + local} {
		if !strings.Contains(f.out.String(), want) {
			t.Errorf("inventory has no row %q:\n%s", want, f.out)
		}
	}
	if strings.Count(f.out.String(), "✗ missing") != 2 {
		t.Errorf("inventory:\n%s", f.out)
	}

	if code := f.run("claude-profile", "apply", "--dry-run", "work"); code != exitFail || !strings.Contains(f.out.String(), "2 changes") {
		t.Errorf("dry run: exit %d: %s%s", code, f.out, f.errb)
	}
	if data, _ := os.ReadFile(global); string(data) != before {
		t.Errorf("a dry run wrote: %s", data)
	}
	if code := f.run("claude-profile", "apply", "work"); code != exitOK {
		t.Fatalf("apply: exit %d: %s", code, f.errb)
	}
	if strings.Contains(f.out.String()+f.errb.String(), "sekrit") {
		t.Errorf("the file's contents are printed: %s", f.errb)
	}
	data, err := os.ReadFile(global)
	if err != nil || !strings.HasPrefix(string(data), before[:strings.Index(before, `}}}`)]) || !strings.Contains(string(data), "12345678901234567890123") {
		t.Errorf("%v %s", err, data)
	}
	if got := trustedIn(t, global); !slices.Equal(got, slices.Sorted(slices.Values([]string{local, "/own"}))) {
		t.Errorf("trusted: %q", got)
	}
	if fi, err := os.Stat(global); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("mode %v %v", fi.Mode(), err)
	}
	if got := f.doctorLines(); got != "ok    profile work config (work)" {
		t.Errorf("doctor: %s", got)
	}
}

// A .claude.json that is a link is another profile's file too.
func TestApplyDoesNotMarkALinkedGlobalFile(t *testing.T) {
	f, local := firstRunFixture(t)
	dir := f.profile("work", "w@example.com")
	other := filepath.Join(f.home, "other.json")
	if err := os.Rename(filepath.Join(dir, ".claude.json"), other); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, filepath.Join(dir, ".claude.json")); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(other)
	for _, args := range [][]string{{"apply", "--dry-run", "--config", "work", "work"}, {"apply", "--config", "work", "work"}} {
		if code := f.run("claude-profile", args...); code != exitFail {
			t.Errorf("%v: exit %d", args, code)
		}
		for _, want := range []string{"the first run", local, "a link to a file other profiles use"} {
			if !strings.Contains(f.errb.String(), want) {
				t.Errorf("%v does not say %q: %s", args, want, f.errb)
			}
		}
	}
	if after, _ := os.ReadFile(other); string(after) != string(before) {
		t.Errorf("written through the link: %s", after)
	}
}

// A launch writes nothing to .claude.json, whatever the config gives.
func TestALaunchDoesNotMarkAnything(t *testing.T) {
	f, _ := firstRunFixture(t)
	global := filepath.Join(f.profile("work", "w@example.com"), ".claude.json")
	f.config(`{"configs": {"work": {"from": "clean", "trusted_folders": ["~/local"]}}, "profiles": {"work": {"config": "work"}}}`)
	before, err := os.Stat(global)
	if err != nil {
		t.Fatal(err)
	}
	f.run("claude-profile", "run", "--profile", "work")
	if len(f.execs) != 1 {
		t.Fatalf("no launch: %s", f.errb)
	}
	if after, err := os.Stat(global); err != nil || !os.SameFile(before, after) || !after.ModTime().Equal(before.ModTime()) {
		t.Errorf("the launch wrote to .claude.json: %v", err)
	}
}

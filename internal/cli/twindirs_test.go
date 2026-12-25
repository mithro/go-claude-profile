package cli

import (
	"maps"
	"path/filepath"
	"strings"
	"testing"
)

// A profile named by an address whose files are under profiles/ in both
// spellings of its name: doctor fails it and names the two directories, and
// apply, show --expected and import refuse it, changing nothing. Another
// profile is checked all the same.
func TestTwoSpellingsOfAProfilesFiles(t *testing.T) {
	f, _ := doctorFixture(t)
	dir := f.profile("u@example.com", "u@example.com")
	f.write(filepath.Join(dir, "settings.json"), `{"model": "sonnet"}`, 0o644)
	f.layer("configs/base/settings.base.json", `{}`)
	f.layer("profiles/u@example.com/settings.local.json", `{"model": "opus"}`)
	f.layer("profiles/u-example-com/settings.local.json", `{"theme": "dark"}`)
	f.run("claude-profile", "setup", "install")
	const both = "profiles/u-example-com and profiles/u@example.com are the same profile's files under the two spellings of its name: remove or merge one"

	if code := f.run("claude-profile", "doctor"); code != exitFail {
		t.Errorf("doctor: exit %d", code)
	}
	f.wantOut([]string{"FAIL  profile u@example.com config (base): " + both + "\n", "ok    profile work config (base)\n"}, nil)

	before := f.tree(f.home)
	for _, args := range [][]string{
		{"apply", "u@example.com"},
		{"apply", "--dry-run", "u-example-com"},
		{"show", "--expected", "u@example.com"},
		{"import", "u@example.com", "settings:model"},
		{"import", "--drift", "u-example-com"},
	} {
		if code := f.run("claude-profile", args...); code == exitOK {
			t.Errorf("%q: exit %d, want a refusal:\n%s", args, code, f.out)
		}
		if !strings.Contains(f.errb.String(), both) {
			t.Errorf("%q does not name the two directories: %s", args, f.errb)
		}
		if f.out.Len() != 0 {
			t.Errorf("%q prints %q", args, f.out)
		}
	}
	if !maps.Equal(before, f.tree(f.home)) {
		t.Errorf("a refused command changed something")
	}
}

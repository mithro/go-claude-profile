package cli

import (
	"maps"
	"path/filepath"
	"strings"
	"testing"
)

// A settings.json that is not one JSON object, in a profile with a managed
// key: doctor fails and says apply cannot mend it, and apply refuses the
// profile, with --dry-run in the same words, naming the file and saying to
// mend or remove it by hand. Nothing is written and no copy is kept.
func TestApplyRefusesASettingsThatDoesNotParse(t *testing.T) {
	f, work := doctorFixture(t)
	f.layer("configs/base/settings.base.json", `{"model": "opus"}`)
	path := filepath.Join(work, "settings.json")
	f.write(path, `{"theme": "dark", `, 0o644)
	const byHand = "apply does not replace it: mend it, or remove it, by hand"

	if code := f.run("claude-profile", "doctor"); code != exitFail {
		t.Errorf("doctor: exit %d", code)
	}
	f.wantOut([]string{
		"FAIL  profile work config (base): 1 difference, which apply cannot mend: see below\n",
		"      settings.json (the file): " + path + ": not a JSON object: unexpected EOF; " + byHand + "\n",
	}, []string{"to mend, run"})

	before := f.tree(f.home)
	var said []string
	for _, args := range [][]string{{"apply", "--dry-run", "work"}, {"apply", "work"}} {
		if code := f.run("claude-profile", args...); code != exitFail {
			t.Errorf("%q: exit %d, want %d", args, code, exitFail)
		}
		for _, word := range []string{path, "not a JSON object", byHand} {
			if !strings.Contains(f.errb.String(), word) {
				t.Errorf("%q does not say %q: %s", args, word, f.errb)
			}
		}
		// The refusal itself, after the line that says what is being done.
		_, refusal, _ := strings.Cut(f.errb.String(), "\n")
		said = append(said, refusal)
	}
	if said[0] != said[1] {
		t.Errorf("apply --dry-run says %q, and apply %q", said[0], said[1])
	}
	if !maps.Equal(before, f.tree(f.home)) {
		t.Errorf("a refused apply changed something")
	}
}

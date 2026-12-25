package cli

import (
	"os"
	"path/filepath"
	"testing"
)

// An import changes the keys it imports and nothing else of the file: a
// one-key import through a link into a checkout is a one-line diff there.
// The order of the keys, the spacing, the other values as they are written
// and a member a set has twice all stay.
func TestImportChangesOnlyItsKeys(t *testing.T) {
	const before = `{
    "zeta": "a\ud800b",
    "model":   "opus",
    "permissions": {"deny": ["x", "x"], "allow": [
        "B",
        "A"
    ]},
    "env": {"KEEP": 1.0,
            "TOKEN": "old"},
    "alpha": [3, 1E2, 1.0]
}
`
	f := importFixture(t, `{}`,
		`{"model": "sonnet", "theme": "dark", "permissions": {"allow": ["A", "C"]}, "env": {"TOKEN": "s3cret", "NEW": "s3cret2"}}`, `{}`)
	link, target := f.layerPath(baseSettings), filepath.Join(f.root, "checkout", "settings.base.json")
	f.write(target, before, 0o600)
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	text := func() string {
		t.Helper()
		data, err := os.ReadFile(target)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}

	f.imports(exitOK, "--file", baseSettings, "work", "settings:model")
	const one = `{
    "zeta": "a\ud800b",
    "model":   "sonnet",
    "permissions": {"deny": ["x", "x"], "allow": [
        "B",
        "A"
    ]},
    "env": {"KEEP": 1.0,
            "TOKEN": "old"},
    "alpha": [3, 1E2, 1.0]
}
`
	if got := text(); got != one {
		t.Errorf("after one key:\n got %s\nwant %s", got, one)
	}

	// A member of a set, an entry of env and a new one, and a new key. A
	// new entry is set apart as the first of its object is from the brace.
	f.imports(exitOK, "--file", baseSettings, "work", "settings:permissions.allow", "settings:env", "settings:theme")
	const all = `{
    "zeta": "a\ud800b",
    "model":   "sonnet",
    "permissions": {"deny": ["x", "x"], "allow": [
        "B",
        "A",
        "C"
    ]},
    "env": {"KEEP": 1.0,
            "TOKEN": "s3cret","NEW": "s3cret2"},
    "alpha": [3, 1E2, 1.0],
    "theme": "dark"
}
`
	if got := text(); got != all {
		t.Errorf("after the rest:\n got %s\nwant %s", got, all)
	}
	if got, err := os.Readlink(link); err != nil || got != target {
		t.Errorf("the link leads to %q (%v), want %q", got, err, target)
	}

	// What is there already is not written again in other words.
	f.imports(exitOK, "--file", baseSettings, "work", "settings:model", "settings:permissions.allow")
	if got := text(); got != all {
		t.Errorf("after the same again:\n got %s\nwant %s", got, all)
	}
}

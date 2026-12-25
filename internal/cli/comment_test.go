package cli

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/mithro/go-claude-profile/internal/config"
)

// commentFirst reports whether config.json starts with the note on who
// writes it, as every write leaves it.
func (f *fixture) commentFirst() bool {
	f.t.Helper()
	data, err := os.ReadFile(filepath.Join(f.home, ".config", "claude-profile", "config.local.json"))
	if err != nil {
		f.t.Fatal(err)
	}
	return strings.HasPrefix(string(data), "{\n  \"_comment\": "+strconv.Quote(config.ManagedComment)+",\n") &&
		strings.Count(string(data), `"_comment"`) == 1
}

// `chrome PROFILE CHROME` writes config.json, so it leaves the note
// first: in a file that had none, and in one that had another.
func TestChromeCommandWritesTheComment(t *testing.T) {
	for _, body := range []string{
		`{"chromes": {"one": {"account": "b@example.com"}}}`,
		`{"chromes": {"one": {"account": "b@example.com"}}, "_comment": "mine"}`,
	} {
		f := newFixture(t)
		f.profile("work", "b@example.com")
		f.config(body)
		if code := f.run("claude-profile", "chrome", "work", "one"); code != exitOK {
			t.Fatalf("%s: exit %d: %s", body, code, f.errb)
		}
		if !f.commentFirst() {
			data, _ := os.ReadFile(filepath.Join(f.home, ".config", "claude-profile", "config.local.json"))
			t.Errorf("%s became:\n%s", body, data)
		}
		// The file with the comment is one the next command reads.
		if code := f.run("claude-profile", "chrome", "work"); code != exitOK || !strings.HasPrefix(f.out.String(), "one\tdefault\t") {
			t.Errorf("%s: reading it back: %d %q %s", body, code, f.out, f.errb)
		}
	}
}

// `new` makes the config.json that records the profile's config when there
// is none: that file has the note too. So does one `apply` writes.
func TestNewAndApplyWriteTheComment(t *testing.T) {
	f, _, _ := configsFixture(t)
	path := filepath.Join(f.home, ".config", "claude-profile", "config.local.json")
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if code := f.run("claude-profile", "new", "fresh"); code != exitOK {
		t.Fatalf("new: exit %d: %s", code, f.errb)
	}
	if got := f.recordedConfig("fresh"); got != "default" || !f.commentFirst() {
		data, _ := os.ReadFile(path)
		t.Errorf("after new (config %q):\n%s", got, data)
	}

	// apply, on a file written by hand without the comment.
	work := f.profile("work", "w@example.com")
	f.write(filepath.Join(work, "settings.json"), `{}`, 0o644)
	f.config(`{"profiles": {"fresh": {"config": "default"}}}`)
	if code := f.run("claude-profile", "apply", "--config", "clean", "work"); code != exitOK {
		t.Fatalf("apply: exit %d: %s", code, f.errb)
	}
	if got := f.recordedConfig("work"); got != "clean" || !f.commentFirst() {
		data, _ := os.ReadFile(path)
		t.Errorf("after apply (config %q):\n%s", got, data)
	}
}

// The comment is no part of what the commands print for other tools: the
// JSON is the same, byte for byte, with it and without it.
func TestTheCommentIsInNoJSONOutput(t *testing.T) {
	const rest = `"chromes": {"one": {"account": "b@example.com"}}, "profiles": {"work": {"chromes": ["one"], "account": "b@example.com"}}, "accounts": ["x@example.com"]`
	for _, args := range [][]string{
		{"list", "--json"},
		{"show", "--json", "work"},
		{"sessions", "--json"},
		{"which", "--json", sidRun},
	} {
		f, _ := sessionWorld(t)
		f.config(`{` + rest + `}`)
		if code := f.run("claude-profile", args...); code != exitOK {
			t.Fatalf("%v: exit %d: %s", args, code, f.errb)
		}
		without := f.out.String()
		f.config(`{"_comment": ` + strconv.Quote(config.ManagedComment) + `, ` + rest + `}`)
		if code := f.run("claude-profile", args...); code != exitOK {
			t.Fatalf("%v with the comment: exit %d: %s", args, code, f.errb)
		}
		if with := f.out.String(); with != without {
			t.Errorf("%v differs with the comment:\n%s\nwithout:\n%s", args, with, without)
		}
		if strings.Contains(without, "_comment") || strings.Contains(f.out.String(), config.ManagedComment[:30]) {
			t.Errorf("%v prints the comment:\n%s", args, f.out)
		}
		if len(without) < 20 {
			t.Errorf("%v printed too little to compare: %q", args, without)
		}
	}
}

// A _comment that is not a string is a config error, as any other
// mistake in the file.
func TestACommentThatIsNotAStringIsAConfigError(t *testing.T) {
	f := newFixture(t)
	f.profile("work", "b@example.com")
	f.config(`{"_comment": ["managed"]}`)
	if code := f.run("claude-profile", "list"); code == exitOK || !strings.Contains(f.errb.String(), "_comment: must be a string") {
		t.Errorf("exit %d: %s", code, f.errb)
	}
}

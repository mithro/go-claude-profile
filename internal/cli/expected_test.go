package cli

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/mithro/go-claude-profile/internal/layers"
)

// expectedFixture has a profile, work, with the config base, whose two
// files hold settings and global.
func expectedFixture(t *testing.T, settings, global string) *fixture {
	t.Helper()
	f, _, _ := configsFixture(t)
	f.profile("work", "w@example.com")
	f.layer("configs/base/settings.base.json", settings)
	f.layer("configs/base/claude.base.json", global)
	f.config(`{"profiles": {"work": {"config": "base"}}}`)
	return f
}

// shows runs show with the flag for the profile work, and checks that what
// it prints is the JSON want.
func (f *fixture) shows(flag, want string) {
	f.t.Helper()
	if code := f.run("claude-profile", "show", flag, "work"); code != exitOK {
		f.t.Fatalf("show %s: exit %d: %s", flag, code, f.errb)
	}
	var got, w any
	if err := json.Unmarshal(f.out.Bytes(), &got); err != nil {
		f.t.Fatalf("show %s: %v:\n%s", flag, err, f.out)
	}
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		f.t.Fatal(err)
	}
	if !reflect.DeepEqual(got, w) {
		f.t.Errorf("show %s:\n got %s\nwant %s", flag, f.out, want)
	}
	if all := f.out.String() + f.errb.String(); strings.Contains(all, "s3cret") {
		f.t.Errorf("show %s prints a secret:\n%s", flag, all)
	}
}

func TestShowExpected(t *testing.T) {
	f := expectedFixture(t,
		`{"model": "opus", "env": {"TOKEN": "s3cret", "GONE": null}, "permissions": {"allow": ["A"]}}`, `{}`)
	f.shows("--expected", `{"model": "opus", "env": {"TOKEN": "(not shown)", "GONE": null}, "permissions": {"allow": ["A"]}}`)
}

// An env entry that is an object is hidden whole: the names in it may be
// secret too.
func TestShowExpectedEnvEntryIsAnObject(t *testing.T) {
	f := expectedFixture(t, `{"env": {"TOKEN": {"s3cret-name": "s3cret", "b": ["s3cret"]}, "EMPTY": {}}}`, `{}`)
	f.shows("--expected", `{"env": {"TOKEN": "(not shown)", "EMPTY": "(not shown)"}}`)
}

// An env that is no object never gets as far as being shown: the files are
// refused, and the error has no value in it.
func TestShowExpectedEnvIsNotAnObject(t *testing.T) {
	f := expectedFixture(t, `{"env": "s3cret"}`, `{}`)
	code := f.run("claude-profile", "show", "--expected", "work")
	if code != exitFail || f.out.Len() != 0 || !strings.Contains(f.errb.String(), "env") || strings.Contains(f.errb.String(), "s3cret") {
		t.Errorf("exit %d, stdout %q, stderr %q", code, f.out, f.errb)
	}
	// Were it to, it would be hidden.
	if got := redact(layers.Settings, []string{"env"}, "s3cret"); got != notShown {
		t.Errorf("redact gives %v", got)
	}
}

// A dot in an MCP server's name is part of the name, not a way into the
// definition.
func TestShowExpectedServerWithADot(t *testing.T) {
	f := expectedFixture(t, `{}`, `{"mcpServers": {"my.server": {"command": "s3cret", "env": {"TOKEN": "s3cret"}}, "env.x": {"url": "s3cret"}}}`)
	f.shows("--expected-global", `{"mcpServers": {"my.server": "(not shown)", "env.x": "(not shown)"}}`)
}

// The output is indented, in key order, ends in a newline and escapes no
// HTML. An env that must be absent altogether stays null.
func TestShowExpectedForm(t *testing.T) {
	f := expectedFixture(t, `{"model": "<a&b>", "env": null, "cleanupPeriodDays": 1095}`, `{}`)
	f.shows("--expected", `{"cleanupPeriodDays": 1095, "env": null, "model": "<a&b>"}`)
	want := "{\n  \"cleanupPeriodDays\": 1095,\n  \"env\": null,\n  \"model\": \"<a&b>\"\n}\n"
	if got := f.out.String(); got != want {
		t.Errorf("got  %q\nwant %q", got, want)
	}
}

// .claude.json is the account's: no value of it is shown, only the names of
// the managed keys and of the MCP servers.
func TestShowExpectedGlobal(t *testing.T) {
	f := expectedFixture(t, `{}`,
		`{"mcpServers": {"p": {"command": "srv", "env": {"TOKEN": "s3cret"}}, "q": null},
		  "theme": "s3cret-theme", "count": 2, "gone": null}`)
	f.shows("--expected-global", `{"mcpServers": {"p": "(not shown)", "q": null},
		"theme": "(not shown)", "count": "(not shown)", "gone": null}`)
}

func TestShowExpectedNothingManaged(t *testing.T) {
	f := newFixture(t)
	f.profile("work", "w@example.com")
	for _, flag := range []string{"--expected", "--expected-global"} {
		if code := f.run("claude-profile", "show", flag, "work"); code != exitOK {
			t.Fatalf("show %s: exit %d: %s", flag, code, f.errb)
		}
		if got := f.out.String(); got != "{}\n" {
			t.Errorf("show %s: %q, want {}", flag, got)
		}
	}
}

// A listed file that does not parse is an error, which names no value.
func TestShowExpectedError(t *testing.T) {
	f := expectedFixture(t, `{"env": {"TOKEN": "s3cret"}`, `{}`)
	if code := f.run("claude-profile", "show", "--expected", "work"); code != exitFail {
		t.Errorf("exit %d, want %d: %s", code, exitFail, f.errb)
	}
	if f.out.Len() != 0 || !strings.Contains(f.errb.String(), "settings.base.json") || strings.Contains(f.errb.String(), "s3cret") {
		t.Errorf("stdout %q, stderr %q", f.out, f.errb)
	}
}

func TestShowExpectedUsage(t *testing.T) {
	f := expectedFixture(t, `{}`, `{}`)
	for _, flags := range [][]string{
		{"--expected", "--expected-global"},
		{"--expected", "--json"},
		{"--expected-global", "--json"},
	} {
		args := append(append([]string{"show"}, flags...), "work")
		if code := f.run("claude-profile", args...); code != exitUsage {
			t.Errorf("%q: exit %d, want %d: %s", args, code, exitUsage, f.errb)
		}
		if f.out.Len() != 0 {
			t.Errorf("%q prints %q", args, f.out)
		}
	}
}

// ~/.claude is not managed, so nothing is expected of it.
func TestShowExpectedDefault(t *testing.T) {
	f := expectedFixture(t, `{}`, `{}`)
	for _, flag := range []string{"--expected", "--expected-global"} {
		if code := f.run("claude-profile", "show", flag, "default"); code != exitUsage {
			t.Errorf("show %s default: exit %d, want %d: %s", flag, code, exitUsage, f.errb)
		}
		if f.out.Len() != 0 || !strings.Contains(f.errb.String(), "not managed") {
			t.Errorf("show %s default: stdout %q, stderr %q", flag, f.out, f.errb)
		}
	}
}

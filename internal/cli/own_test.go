package cli

import (
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/mithro/go-claude-profile/internal/tui"
)

// Issue #68: Claude Desktop's profile in a section of its own, first; each
// account's own profile (named as the account) first in its account, and
// a row that makes it where there is none.

// firstLogin is the first login of calls: the picker asks claude for its
// version too.
func firstLogin(calls []string) string {
	for _, c := range calls {
		if strings.HasPrefix(c, "auth login") {
			return c
		}
	}
	return ""
}

func rowKeys(rows []tui.Row) []string {
	var out []string
	for _, r := range rows {
		key := r.Key()
		switch r.Kind {
		case tui.RowHeading:
			key = "# " + r.Text
		case tui.RowInfo:
			key = "  " + r.Text
		}
		if r.Own {
			key += " (own)"
		}
		out = append(out, key)
	}
	return out
}

func TestPickerRowsOwnProfiles(t *testing.T) {
	f := newFixture(t)
	f.profile("default", "me@example.com")
	f.profile("me@example.org", "me@example.org")
	f.profile("work", "me@example.org")
	// A profile named as an account it is not logged in to is not that
	// account's own, and is not made again.
	f.profile("other@example.com", "me@example.org")
	f.profile("out", "")
	f.config(`{"accounts": ["other@example.com", "Upper@Example.com", "profile@example.com", "ignored@example.com", "pinned@example.com"],
		"ignore_profiles": ["ignored@example.com"]}`)
	w, err := load(f.d)
	if err != nil {
		t.Fatal(err)
	}
	got := rowKeys(pickerRows(w))
	want := []string{
		"# Claude Desktop (~/.claude)",
		"profile:default",
		"  as me@example.com",
		"# me@example.com",
		"make:me@example.com (own)",
		"new:me@example.com",
		"# me@example.org",
		"profile:me@example.org (own)", // first, before other@ and work, which sort before it
		"profile:other@example.com",
		"profile:work",
		"new:me@example.org",
		// Accounts only listed in config.json: an address that is not a
		// profile's name (upper case, a reserved word) or that is in
		// ignore_profiles has no such row.
		"# other@example.com",
		"new:other@example.com",
		"# Upper@Example.com",
		"new:Upper@Example.com",
		"# profile@example.com",
		"new:profile@example.com",
		"# ignored@example.com",
		"new:ignored@example.com",
		"# pinned@example.com",
		"make:pinned@example.com (own)",
		"new:pinned@example.com",
		"# not logged in",
		"profile:out",
		"new:",
	}
	if !slices.Equal(got, want) {
		t.Errorf("rows:\n got %q\nwant %q", got, want)
	}
	// list keeps its order: default under its account.
	if code := f.run("claude-profile", "list"); code != exitOK {
		t.Fatalf("list: %d %s", code, f.errb)
	}
	if out := f.out.String(); !strings.HasPrefix(out, "me@example.com\n") || !strings.Contains(out, "default") {
		t.Errorf("list:\n%s", out)
	}
}

// Claude Desktop's profile not logged in, and another name for its
// directory, are in its section too.
func TestPickerRowsDesktopNotLoggedIn(t *testing.T) {
	f := newFixture(t)
	f.profile("default", "")
	f.profile("work", "me@example.org")
	f.config(`{"extra_profiles": {"desk": "~/.claude"}}`)
	w, err := load(f.d)
	if err != nil {
		t.Fatal(err)
	}
	got := rowKeys(pickerRows(w))
	want := []string{
		"# Claude Desktop (~/.claude)",
		"profile:default", "  not logged in",
		"profile:desk", "  not logged in",
		"# me@example.org", "make:me@example.org (own)", "profile:work", "new:me@example.org",
		"# not logged in", "new:",
	}
	if !slices.Equal(got, want) {
		t.Errorf("rows:\n got %q\nwant %q", got, want)
	}
}

// Enter on an account's own profile with no profile yet ("+ create") creates it as new
// --account ADDRESS ADDRESS does, from the account's config, and starts a
// session in it; the base is only read.
func TestPickerMakesTheAccountsOwnProfile(t *testing.T) {
	f, c, _ := configsFixture(t)
	c.account = "work@example.com" // the login goes to the account asked for
	f.profile("work", "work@example.com")
	f.config(`{"configs": {"work@example.com": {"from": "clean", "settings": {"model": "haiku"}}}}`)
	before := f.desktop()
	// The cursor starts on work; the row above it is work@example.com's
	// own, with no profile yet ("+ create").
	code, p := f.pickerRun("k\r", "claude-profile")
	if !p.pickerShown() {
		t.Fatalf("no picker; stderr %s", f.errb)
	}
	if code != exitOK && len(f.execs) == 0 {
		t.Fatalf("exit %d, nothing started; stderr %s", code, f.errb)
	}
	if want := "auth login --claudeai --email work@example.com"; firstLogin(c.calls) != want {
		t.Errorf("claude was run as %q, want %q", c.calls, want)
	}
	const name = "work@example.com"
	dir := filepath.Join(f.home, ".claude-"+name)
	if got := f.recordedConfig(name); got != name {
		t.Errorf("profiles.%s.config = %q, want the account's config", name, got)
	}
	if got := readJSON(t, filepath.Join(dir, "settings.json"))["model"]; got != "haiku" {
		t.Errorf("model = %v, want haiku", got)
	}
	if len(f.execs) != 1 {
		t.Fatalf("%d execs; stderr %s", len(f.execs), f.errb)
	}
	if env := envOf(f.execs[0].env); env["CLAUDE_PROFILE"] != name || env["CLAUDE_CONFIG_DIR"] != dir {
		t.Errorf("started in %q (%q)", env["CLAUDE_PROFILE"], env["CLAUDE_CONFIG_DIR"])
	}
	if after := f.desktop(); !maps.Equal(before, after) {
		t.Errorf("the default profile changed")
	}
}

// "+ new profile" under an account with a config of its own starts the
// chooser on that config, and Enter there makes the profile with it.
func TestPickerNewProfileStartsOnTheAccountsConfig(t *testing.T) {
	f, c, _ := configsFixture(t)
	c.account = "work@example.com" // the login goes to the account asked for
	f.profile("work", "work@example.com")
	f.config(`{"configs": {"work@example.com": {"from": "clean", "settings": {"model": "haiku"}}, "zzz": {"from": "clean"}}}`)
	before := f.desktop()
	// From work, + is work@example.com's "+ new profile".
	f.pickerRun("+side\r\r", "claude-profile")
	if firstLogin(c.calls) != "auth login --claudeai --email work@example.com" {
		t.Errorf("claude was run as %q; stderr %s", c.calls, f.errb)
	}
	if got := f.recordedConfig("side"); got != "work@example.com" {
		t.Errorf("profiles.side.config = %q, want the account's config", got)
	}
	if after := f.desktop(); !maps.Equal(before, after) {
		t.Errorf("the default profile changed")
	}
}

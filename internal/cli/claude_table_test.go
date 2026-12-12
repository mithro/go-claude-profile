package cli

import (
	"slices"
	"strings"
	"testing"

	"github.com/mithro/go-claude-profile/internal/completion"
)

// complete runs a __complete command and returns its lines.
func (f *fixture) complete(args ...string) []string {
	f.t.Helper()
	if code := f.run("claude-profile", args...); code != 0 {
		f.t.Fatalf("%q: exit %d", args, code)
	}
	if f.errb.Len() != 0 {
		f.t.Errorf("%q: stderr %q", args, f.errb)
	}
	out := strings.TrimSuffix(f.out.String(), "\n")
	if out == "" {
		return nil
	}
	return strings.Split(out, "\n")
}

func TestLauncherComplete(t *testing.T) {
	f := newFixture(t)
	f.profile("work", "work@example.org")
	cases := []struct {
		args []string
		want []string
	}{
		{[]string{"claude-work", "--", "claude-work", "--resu"}, []string{"--resume"}},
		{[]string{"claude-gone", "--", "claude-gone", "--mo"}, []string{"--model"}},
		{[]string{"claude", "--", "claude", "--model", "op"}, []string{"opus"}},
		{[]string{"cc", "--", "cc", "--permission-mode", "a"}, []string{"acceptEdits", "auto"}},
		{[]string{"claude", "--", "claude", "mcp", ""}, []string{"add", "add-from-claude-desktop", "add-json", "get", "help",
			"list", "login", "logout", "remove", "reset-project-choices", "serve"}},
		{[]string{"claude", "--", "claude", "plugin", "marketplace", "r"}, []string{"remove", "rm"}},
		{[]string{"claude", "--", "claude", "mcp", "add", "--scope", ""}, []string{"local", "project", "user"}},
		{[]string{"claude", "--", "claude", "pl"}, []string{"plugin", "plugins"}},
	}
	for _, c := range cases {
		got := f.complete(append([]string{"__complete-launcher"}, c.args...)...)
		if !slices.Equal(got, c.want) {
			t.Errorf("%q: %q, want %q", c.args, got, c.want)
		}
	}
	// claude-profile run passes the words after -- to Claude's table.
	if got := f.complete("__complete", "--", "claude-profile", "run", "--profile", "work", "--", "--effort", ""); !slices.Equal(got,
		[]string{"high", "low", "max", "medium", "xhigh"}) {
		t.Errorf("run -- --effort: %q", got)
	}
}

// TestClaudeTableShape checks what a hand-kept table can get wrong: a
// name twice in one command, and a command without -h and --help.
func TestClaudeTableShape(t *testing.T) {
	var walk func(path string, c completion.Cmd)
	walk = func(path string, c completion.Cmd) {
		var names []string
		for _, f := range c.Flags {
			names = append(names, f.Names...)
		}
		for _, s := range c.Subs {
			names = append(names, append([]string{s.Name}, s.Aliases...)...)
		}
		sorted := slices.Sorted(slices.Values(names))
		if len(slices.Compact(sorted)) != len(names) {
			t.Errorf("%s: a name is there twice: %q", path, names)
		}
		if !slices.Contains(names, "--help") || !slices.Contains(names, "-h") {
			t.Errorf("%s: no -h and --help", path)
		}
		for _, s := range c.Subs {
			walk(path+" "+s.Name, s)
		}
	}
	walk("claude", claudeTable())
	subs := claudeTable().Subs
	for _, name := range []string{"accept-program", "attach", "auto-mode", "gateway", "import", "logs", "purge"} {
		if !slices.ContainsFunc(subs, func(c completion.Cmd) bool { return c.Name == name }) {
			t.Errorf("no %s", name)
		}
	}
}

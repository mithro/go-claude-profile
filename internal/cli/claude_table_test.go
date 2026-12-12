package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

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
		// Claude's table is kept by hand: a flag it does not know (a
		// newer one, or short flags run together) is skipped, not the
		// end of completion (review of PR #100).
		{[]string{"cc", "--", "cc", "-pc", "--mo"}, []string{"--model"}},
		{[]string{"claude", "--", "claude", "--flag-from-a-newer-claude", "--effort", "x"}, []string{"xhigh"}},
		{[]string{"claude", "--", "claude", "mcp", "add", "--newer", "--scope", "u"}, []string{"user"}},
		// --prompt-suggestions takes every value its help lists; --tmux
		// takes "classic" only after = (--tmux alone is a flag, and a
		// word after it is the prompt).
		{[]string{"claude", "--", "claude", "--prompt-suggestions", "o"}, []string{"off", "on"}},
		{[]string{"claude", "--", "claude", "--tmux="}, []string{"--tmux=classic"}},
		{[]string{"claude", "--", "claude", "--tmux", "--eff"}, []string{"--effort"}},
		{[]string{"claude", "--", "claude", "--tmux", "a"}, []string{"accept-program", "agents", "attach", "auth", "auto-mode"}},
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

func TestLauncherResume(t *testing.T) {
	f := newFixture(t)
	work := f.profile("work", "work@example.org")
	other := f.profile("other", "me@example.com")
	const idW, idO = "11111111-2222-3333-4444-555555555555", "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"
	f.transcript(work, idW, filepath.Join(f.root, "src"), "work-session", 0)
	f.transcript(other, idO, filepath.Join(f.root, "src"), "other session", 0)
	cases := []struct {
		args []string
		want []string
	}{
		{[]string{"claude-work", "--", "claude-work", "--resume", ""}, []string{idW, "work-session"}},
		{[]string{"claude-work", "--", "claude-work", "-r", "w"}, []string{"work-session"}},
		{[]string{"claude-work", "--", "claude-work", "--resume=w"}, []string{"--resume=work-session"}},
		{[]string{"claude", "--", "claude", "--resume", ""}, []string{idW, idO, "other session", "work-session"}},
		{[]string{"cc", "--", "cc", "-r", "o"}, []string{"other session"}},
		{[]string{"claude-gone", "--", "claude-gone", "--resume", ""}, nil},
		{[]string{"claude-gone", "--", "claude-gone", "--mo"}, []string{"--model"}},
	}
	for _, c := range cases {
		got := f.complete(append([]string{"__complete-launcher"}, c.args...)...)
		if !slices.Equal(got, c.want) {
			t.Errorf("%q: %q, want %q", c.args, got, c.want)
		}
	}
	if got := f.complete("__complete", "--", "claude-profile", "resume", "w"); !slices.Equal(got, []string{"work-session"}) {
		t.Errorf("resume w: %q", got)
	}
}

// TestSessionNamesFast: a Tab reads no more of a transcript than its tail,
// however many and however long they are.
func TestSessionNamesFast(t *testing.T) {
	f := newFixture(t)
	work := f.profile("work", "work@example.org")
	const n, size = 200, 2 << 20
	var want []string
	for i := range n {
		id := fmt.Sprintf("%08x-0000-4000-8000-%012x", i, i)
		name := fmt.Sprintf("session-%03d", i)
		want = append(want, id, name)
		path := f.transcript(work, id, filepath.Join(f.root, "src"), name, 0)
		// 2 MiB long, and sparse: the hole before the records reads as
		// zeros, and takes no room on disk.
		tail, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		file, err := os.OpenFile(path, os.O_WRONLY|os.O_TRUNC, 0)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := file.WriteAt(append([]byte("\n"), tail...), size-int64(len(tail))-1); err != nil {
			t.Fatal(err)
		}
		if err := file.Close(); err != nil {
			t.Fatal(err)
		}
	}
	slices.Sort(want)
	start := time.Now()
	got := f.complete("__complete", "--", "claude-profile", "resume", "")
	took := time.Since(start)
	if !slices.Equal(got, want) {
		t.Errorf("got %d candidates, want %d: %q…", len(got), len(want), got[:min(4, len(got))])
	}
	if took > 300*time.Millisecond {
		t.Errorf("took %v, more than 300ms", took)
	}
}

func TestChromeNamesComplete(t *testing.T) {
	f := newFixture(t)
	f.profile("work", "work@example.org")
	f.config(`{"chromes": {"work": {"account": "work@example.org"}, "docs": {"account": "work@example.org", "purpose": "docs"}}}`)
	if got := f.complete("__complete", "--", "claude-profile", "chrome", "work", ""); !slices.Equal(got, []string{"docs", "work"}) {
		t.Errorf("chrome work: %q", got)
	}
}

package completion

import (
	"slices"
	"testing"
)

type fakeSource map[Kind][]string

func (f fakeSource) Names(k Kind) []string { return f[k] }

var src = fakeSource{
	Profile: {"work", "work2", "me@example.com"},
	Config:  {"default", "clean"},
	Session: {"0b7c3f7e-1111-2222-3333-444455556666", "my session"},
}

var inner = Cmd{
	Name:  "claude",
	Flags: []Flag{{Names: []string{"--model"}, Value: &Arg{Kind: Words, Words: []string{"opus", "sonnet"}}}, {Names: []string{"--resume", "-r"}, Value: &Arg{Kind: Session}, Optional: true}, {Names: []string{"--add-dir"}, Value: &Arg{Kind: Dir}, Many: true}, {Names: []string{"--print", "-p"}}},
	Subs:  []Cmd{{Name: "mcp", Subs: []Cmd{{Name: "add"}, {Name: "list"}}}, {Name: "plugin", Aliases: []string{"plugins"}}},
}

var table = Cmd{
	Name: "claude-profile",
	Subs: []Cmd{
		{Name: "run", Flags: []Flag{{Names: []string{"--profile"}, Value: &Arg{Kind: Profile}}}, Pass: &inner},
		{Name: "show", Flags: []Flag{{Names: []string{"--json"}}}, Args: []Arg{{Kind: Profile}}},
		{Name: "chrome", Args: []Arg{{Kind: Profile}, {Kind: Words, Words: []string{"red", "blue"}}}},
		{Name: "inventory", Rest: &Arg{Kind: Profile}},
		{Name: "setup", Subs: []Cmd{{Name: "install"}, {Name: "status"}, {Name: "uninstall"}}},
		{Name: "color", Hidden: true, Args: []Arg{{Kind: Config}}},
		{Name: "screenshot", Flags: []Flag{{Names: []string{"-o"}, Value: &Arg{Kind: File}}}},
	},
}

func check(t *testing.T, words []string, want ...string) {
	t.Helper()
	got := Complete(table, words, len(words)-1, src)
	if want == nil {
		want = []string{}
	}
	if got == nil {
		got = []string{}
	}
	if !slices.Equal(got, want) {
		t.Errorf("Complete(%q) = %q, want %q", words, got, want)
	}
}

func TestCompleteSubcommands(t *testing.T) {
	check(t, []string{"claude-profile", ""}, "chrome", "inventory", "run", "screenshot", "setup", "show")
	check(t, []string{"claude-profile", "s"}, "screenshot", "setup", "show")
	check(t, []string{"claude-profile", "setup", "u"}, "uninstall")
	check(t, []string{"claude-profile", "setup", "install", ""})
	// A hidden command is not offered, but completes once typed.
	check(t, []string{"claude-profile", "col"})
	check(t, []string{"claude-profile", "color", "c"}, "clean")
	check(t, []string{"claude-profile", "nosuch", ""})
}

func TestCompleteFlags(t *testing.T) {
	check(t, []string{"claude-profile", "show", "-"}, "--json")
	check(t, []string{"claude-profile", "show", "--json", "w"}, "work", "work2")
	check(t, []string{"claude-profile", "run", "--p"}, "--profile")
}

func TestCompleteFlagValue(t *testing.T) {
	check(t, []string{"claude-profile", "run", "--profile", "w"}, "work", "work2")
	check(t, []string{"claude-profile", "run", "--profile", "me@"}, "me@example.com")
	check(t, []string{"claude-profile", "screenshot", "-o", "x"}, FileMarker)
}

func TestCompleteFlagEquals(t *testing.T) {
	check(t, []string{"claude-profile", "run", "--profile=wo"}, "--profile=work", "--profile=work2")
	check(t, []string{"claude-profile", "run", "--profile=work", "--"}, "--", "--profile")
	check(t, []string{"claude-profile", "screenshot", "-o=x"}, FileMarker)
}

func TestCompleteAfterDoubleDash(t *testing.T) {
	check(t, []string{"claude-profile", "run", "--", "--mo"}, "--model")
	check(t, []string{"claude-profile", "run", "--", "--model", ""}, "opus", "sonnet")
	check(t, []string{"claude-profile", "run", "--profile", "work", "--", "m"}, "mcp")
	check(t, []string{"claude-profile", "run", "--", "mcp", ""}, "add", "list")
	check(t, []string{"claude-profile", "run", "--", "p"}, "plugin", "plugins")
	// Without --, the first word that is no flag starts Claude's line.
	check(t, []string{"claude-profile", "run", "mcp", "l"}, "list")
	check(t, []string{"claude-profile", "run", ""}, "mcp", "plugin", "plugins")
	check(t, []string{"claude-profile", "run", "-"}, "--", "--profile")
	// After --, the rest of a command without Pass: Rest only, no flags.
	check(t, []string{"claude-profile", "inventory", "--", "-"})
	check(t, []string{"claude-profile", "inventory", "--", "w"}, "work", "work2")
}

func TestCompletePositionals(t *testing.T) {
	check(t, []string{"claude-profile", "chrome", "w"}, "work", "work2")
	check(t, []string{"claude-profile", "chrome", "work", ""}, "blue", "red")
	check(t, []string{"claude-profile", "chrome", "work", "red", ""})
	check(t, []string{"claude-profile", "inventory", "work", "work2", "m"}, "me@example.com")
}

func TestCompleteOptionalAndMany(t *testing.T) {
	check(t, []string{"claude-profile", "run", "--", "--resume", ""}, "0b7c3f7e-1111-2222-3333-444455556666", "my session")
	check(t, []string{"claude-profile", "run", "--", "-r", "--p"}, "--print")
	check(t, []string{"claude-profile", "run", "--", "--add-dir", "a", "b"}, DirMarker)
	check(t, []string{"claude-profile", "run", "--", "--add-dir", "a", "-p", "m"}, "mcp")
}

// An EqOnly flag's value is offered after = and is never the next word:
// alone, the flag takes no value (Claude Code's --tmux=classic).
func TestCompleteEqOnly(t *testing.T) {
	c := Cmd{Name: "p", Flags: []Flag{{Names: []string{"--tmux"}, EqOnly: true, Value: &Arg{Kind: Words, Words: []string{"classic"}}}},
		Args: []Arg{{Kind: Profile}}}
	cases := []struct {
		words []string
		want  []string
	}{
		{[]string{"p", "--tmux="}, []string{"--tmux=classic"}},
		{[]string{"p", "--tmux", "w"}, []string{"work", "work2"}},
		{[]string{"p", "--tmux=classic", "w"}, []string{"work", "work2"}},
	}
	for _, tc := range cases {
		if got := Complete(c, tc.words, len(tc.words)-1, src); !slices.Equal(got, tc.want) {
			t.Errorf("Complete(%q) = %q, want %q", tc.words, got, tc.want)
		}
	}
}

// A command whose flags are parsed with Go's flag package takes them only
// before its first positional argument: after it, a word is an argument.
func TestCompleteFlagsFirst(t *testing.T) {
	first := Cmd{Name: "p", Subs: []Cmd{
		{Name: "show", FlagsFirst: true, Flags: []Flag{{Names: []string{"--json"}}}, Rest: &Arg{Kind: Profile}},
		{Name: "colour", Flags: []Flag{{Names: []string{"--json"}}}, Args: []Arg{{Kind: Profile}}},
	}}
	cases := []struct {
		words []string
		want  []string
	}{
		{[]string{"p", "show", "--j"}, []string{"--json"}},
		{[]string{"p", "show", "work", "--j"}, nil},
		{[]string{"p", "show", "work", "--json", "w"}, []string{"work", "work2"}},
		{[]string{"p", "colour", "work", "--j"}, []string{"--json"}},
	}
	for _, c := range cases {
		if got := Complete(first, c.words, len(c.words)-1, src); !slices.Equal(got, c.want) {
			t.Errorf("Complete(%q) = %q, want %q", c.words, got, c.want)
		}
	}
}

// A flag the command does not take ends completion: the line is an error.
func TestCompleteUnknownFlag(t *testing.T) {
	check(t, []string{"claude-profile", "run", "--resume", ""})
	check(t, []string{"claude-profile", "run", "--nosuch", "--", "--mo"})
	check(t, []string{"claude-profile", "show", "--nosuch", "w"})
	check(t, []string{"claude-profile", "run", "--", "--resume", "m"}, "my session")
}

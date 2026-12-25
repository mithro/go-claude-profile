package cli

import (
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/mithro/go-claude-profile/internal/completion"
)

// summaryFlagRE finds the flags a command's summary names.
var summaryFlagRE = regexp.MustCompile(`(?:^|[\s\[|])(--?[a-z][a-z-]*)`)

func tableFlags(c completion.Cmd) []string {
	var out []string
	for _, f := range c.Flags {
		out = append(out, f.Names...)
	}
	return out
}

func TestProfileTableCoversHelp(t *testing.T) {
	table := profileTable()
	var offered []string
	for _, s := range table.Subs {
		if !s.Hidden {
			offered = append(offered, s.Name)
		}
	}
	want := []string{"help", "version"}
	for _, c := range commands {
		if c.summary != "" {
			want = append(want, c.name)
		}
	}
	slices.Sort(want)
	slices.Sort(offered)
	if !slices.Equal(offered, want) {
		t.Fatalf("the table offers %q, help lists %q", offered, want)
	}
	for _, c := range commands {
		if c.summary == "" {
			continue
		}
		i := slices.IndexFunc(table.Subs, func(s completion.Cmd) bool { return s.Name == c.name })
		entry := table.Subs[i]
		// The flags of the command and of its subcommands (plugins update).
		have := tableFlags(entry)
		for _, s := range entry.Subs {
			have = append(have, tableFlags(s)...)
		}
		for _, m := range summaryFlagRE.FindAllStringSubmatch(c.summary, -1) {
			if !slices.Contains(have, m[1]) {
				t.Errorf("%s: its summary names %s, which the table does not have", c.name, m[1])
			}
		}
		check := func(prefix []string, flags []string) {
			for _, fl := range flags {
				f := newFixture(t)
				f.config(`{}`)
				f.run("claude-profile", append(prefix, fl+"=1", "--no-such-flag-xyz")...)
				name := strings.TrimLeft(fl, "-")
				if strings.Contains(f.errb.String(), "not defined: -"+name+"\n") {
					t.Errorf("%s: the table has %s, which the command does not take", strings.Join(prefix, " "), fl)
				}
				if !strings.Contains(f.errb.String(), "no-such-flag-xyz") && !strings.Contains(f.errb.String(), "for flag -"+name+":") {
					t.Errorf("%s %s: the flags were not parsed: stderr %q", strings.Join(prefix, " "), fl, f.errb)
				}
			}
		}
		check([]string{c.name}, tableFlags(entry))
		for _, s := range entry.Subs {
			check([]string{c.name, s.Name}, tableFlags(s))
		}
	}
}

func TestCompleteCommandOutput(t *testing.T) {
	f := newFixture(t)
	f.profile("work", "work@example.org")
	f.profile("work2", "me@example.com")
	if code := f.run("claude-profile", "__complete", "--", "claude-profile", "show", "wo"); code != 0 {
		t.Fatalf("exit %d", code)
	}
	if got := f.out.String(); got != "work\nwork2\n" {
		t.Errorf("show wo: %q", got)
	}
	f.run("claude-profile", "__complete", "--", "claude-profile", "colour", "me@")
	if got := f.out.String(); got != "me@example.com\n" {
		t.Errorf("colour me@: %q", got)
	}
	if f.errb.Len() != 0 {
		t.Errorf("stderr: %q", f.errb)
	}
}

func TestCompleteBrokenConfig(t *testing.T) {
	f := newFixture(t)
	f.profile("work", "work@example.org")
	f.config(`{not json`)
	if code := f.run("claude-profile", "__complete", "--", "claude-profile", ""); code != 0 {
		t.Fatalf("exit %d", code)
	}
	if got := f.out.String(); !strings.HasPrefix(got, "apply\nchrome\ncolour\ncopy\ndoctor\n") || !strings.Contains(got, "\nwhich\n") {
		t.Errorf("subcommands: %q", got)
	}
	f.run("claude-profile", "__complete", "--", "claude-profile", "show", "")
	if f.out.Len() != 0 {
		t.Errorf("names with a broken config: %q", f.out)
	}
	f.run("claude-profile", "__complete", "--", "claude-profile", "show", "--")
	if f.out.String() != "--expected\n--expected-global\n--json\n" {
		t.Errorf("flags with a broken config: %q", f.out)
	}
	if f.errb.Len() != 0 {
		t.Errorf("stderr: %q", f.errb)
	}
	// No HOME at all, and no words: nothing, and no error.
	delete(f.d.Env, "HOME")
	if code := f.run("claude-profile", "__complete", "--", "claude-profile", "show", ""); code != 0 || f.out.Len()+f.errb.Len() != 0 {
		t.Errorf("no HOME: exit %d, %q %q", code, f.out, f.errb)
	}
	if code := f.run("claude-profile", "__complete"); code != 0 || f.out.Len()+f.errb.Len() != 0 {
		t.Errorf("no words: exit %d, %q %q", code, f.out, f.errb)
	}
}

// FlagsFirst is what each command's parsing does: a flag after an
// argument is taken as a flag (an unknown one is refused as one) only by a
// command whose flags come anywhere.
func TestProfileTableFlagsFirst(t *testing.T) {
	for _, entry := range profileTable().Subs {
		if entry.Hidden {
			continue
		}
		cmds := map[string]completion.Cmd{entry.Name: entry}
		for _, s := range entry.Subs {
			cmds[entry.Name+" "+s.Name] = s
		}
		for path, c := range cmds {
			if len(c.Flags) == 0 || (len(c.Args) == 0 && c.Rest == nil && c.Pass == nil) {
				continue
			}
			f := newFixture(t)
			f.config(`{}`)
			f.run("claude-profile", append(strings.Fields(path), "nosuchprofile", "--no-such-flag-xyz")...)
			parsed := strings.Contains(f.errb.String(), "not defined: -no-such-flag-xyz")
			if parsed == c.FlagsFirst {
				t.Errorf("%s: FlagsFirst is %v, but a flag after an argument is parsed: %v (stderr %q)", path, c.FlagsFirst, parsed, f.errb)
			}
		}
	}
}

func TestCompleteNoFlagsAfterArgument(t *testing.T) {
	f := newFixture(t)
	f.profile("work", "work@example.org")
	if got := f.complete("__complete", "--", "claude-profile", "show", "work", "--j"); got != nil {
		t.Errorf("show work --j: %q", got)
	}
	if got := f.complete("__complete", "--", "claude-profile", "run", "--resume", ""); got != nil {
		t.Errorf("run --resume: %q", got)
	}
	if got := f.complete("__complete", "--", "claude-profile", "show", "--j"); !slices.Equal(got, []string{"--json"}) {
		t.Errorf("show --j: %q", got)
	}
}

package chromecli

import (
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/mithro/go-claude-profile/internal/completion"
)

func (f *fixture) complete(words ...string) []string {
	f.t.Helper()
	f.out.Reset()
	f.errb.Reset()
	if code := Run(append([]string{"__complete", "--", "claude-chrome"}, words...), f.d); code != 0 {
		f.t.Fatalf("%q: exit %d", words, code)
	}
	if f.errb.Len() != 0 {
		f.t.Errorf("%q: stderr %q", words, f.errb)
	}
	out := strings.TrimSuffix(f.out.String(), "\n")
	if out == "" {
		return nil
	}
	return strings.Split(out, "\n")
}

func TestChromeComplete(t *testing.T) {
	f := newFixture(t)
	f.write(filepath.Join(f.home, ".config", "claude-profile", "config.local.json"),
		`{"chromes": {"work": {"account": "work@example.org"}, "docs": {"account": "work@example.org", "purpose": "docs"}}}`)
	if got := f.complete("stop", ""); !slices.Equal(got, []string{"docs", "work"}) {
		t.Errorf("stop: %q", got)
	}
	if got := f.complete("cdp", "work", "t"); !slices.Equal(got, []string{"tabs"}) {
		t.Errorf("cdp work t: %q", got)
	}
	if got := f.complete("start", "--fresh", "w"); !slices.Equal(got, []string{"work"}) {
		t.Errorf("start --fresh w: %q", got)
	}
	// Flags come anywhere (interspersed); one the command does not take
	// ends completion.
	if got := f.complete("start", "work", "--fr"); !slices.Equal(got, []string{"--fresh"}) {
		t.Errorf("start work --fr: %q", got)
	}
	if got := f.complete("start", "--no-such-flag", "w"); got != nil {
		t.Errorf("start --no-such-flag w: %q", got)
	}
	got := f.complete("")
	for _, internal := range []string{"clipbridge", "scope-exec", "cdp-broker", "__complete"} {
		if slices.Contains(got, internal) {
			t.Errorf("offers %s: %q", internal, got)
		}
	}
	if !slices.Contains(got, "stop-display") || !slices.Contains(got, "guard") {
		t.Errorf("commands: %q", got)
	}
	// A config.json that does not load: commands still complete, and no
	// Chrome does.
	f.write(filepath.Join(f.home, ".config", "claude-profile", "config.local.json"), `{not json`)
	if got := f.complete("stop", ""); got != nil {
		t.Errorf("stop with a broken config: %q", got)
	}
	if got := f.complete("sto"); !slices.Equal(got, []string{"stop", "stop-display"}) {
		t.Errorf("sto: %q", got)
	}
}

var summaryFlagRE = regexp.MustCompile(`(?:^|[\s\[|])(--?[a-z][a-z-]*)`)

func TestChromeTableCoversHelp(t *testing.T) {
	table := chromeTable()
	var offered []string
	for _, s := range table.Subs {
		offered = append(offered, s.Name)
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
		entry := table.Subs[slices.IndexFunc(table.Subs, func(s completion.Cmd) bool { return s.Name == c.name })]
		var have []string
		for _, f := range entry.Flags {
			have = append(have, f.Names...)
		}
		for _, m := range summaryFlagRE.FindAllStringSubmatch(c.summary, -1) {
			if !slices.Contains(have, m[1]) {
				t.Errorf("%s: its summary names %s, which the table does not have", c.name, m[1])
			}
		}
		for _, fl := range have {
			f := newFixture(t)
			Run([]string{c.name, fl + "=1", "--no-such-flag-xyz"}, f.d)
			name := strings.TrimLeft(fl, "-")
			if strings.Contains(f.errb.String(), "not defined: -"+name+"\n") {
				t.Errorf("%s: the table has %s, which the command does not take", c.name, fl)
			}
			if !strings.Contains(f.errb.String(), "no-such-flag-xyz") && !strings.Contains(f.errb.String(), "for flag -"+name+":") {
				t.Errorf("%s %s: the flags were not parsed: stderr %q", c.name, fl, f.errb)
			}
		}
	}
}

package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// readmePart is the README's text from the heading from up to the heading to.
func readmePart(t *testing.T, from, to string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	_, part, ok := strings.Cut(string(data), "\n"+from+"\n")
	if ok {
		part, _, ok = strings.Cut(part, "\n"+to+"\n")
	}
	if !ok {
		t.Fatalf("README.md does not have %q and then %q", from, to)
	}
	return part
}

// readmeBlock is a fenced block of the README: its language, its text
// without the indentation of the fence, and the text between it and the
// block before it.
type readmeBlock struct{ lang, text, before string }

var readmeFence = regexp.MustCompile("(?ms)^( *)```(\\w*)\n(.*?)^ *```$")

func readmeBlocks(part string) []readmeBlock {
	var blocks []readmeBlock
	end := 0
	for _, m := range readmeFence.FindAllStringSubmatchIndex(part, -1) {
		indent := part[m[2]:m[3]]
		text := strings.ReplaceAll("\n"+part[m[6]:m[7]], "\n"+indent, "\n")[1:]
		blocks = append(blocks, readmeBlock{part[m[4]:m[5]], text, part[end:m[0]]})
		end = m[1]
	}
	return blocks
}

// readmeJSON is the first JSON block that comes straight after a paragraph
// which has the text name.
func readmeJSON(t *testing.T, blocks []readmeBlock, name string) string {
	t.Helper()
	for _, b := range blocks {
		paras := strings.Split(strings.TrimSpace(b.before), "\n\n")
		if b.lang == "json" && strings.Contains(paras[len(paras)-1], name) {
			return b.text
		}
	}
	t.Fatalf("README.md has no JSON block after a paragraph with %q", name)
	return ""
}

// readmeCommand is a claude-profile command line of the README: its
// arguments, and what the README shows it to print ("" when it shows
// nothing).
type readmeCommand struct {
	line string
	args []string
	out  string
}

func readmeCommands(blocks []readmeBlock) []readmeCommand {
	var cmds []readmeCommand
	for _, b := range blocks {
		shows := false
		for _, l := range strings.SplitAfter(b.text, "\n") {
			line, prompt := strings.CutPrefix(l, "$ ")
			if !strings.HasPrefix(line, "claude-profile ") || !prompt && shows {
				if shows {
					cmds[len(cmds)-1].out += l
				}
				continue
			}
			shows = prompt
			line, _, _ = strings.Cut(strings.TrimSpace(line), " #")
			line = strings.TrimSpace(line)
			var args []string
			for _, a := range strings.Fields(line)[1:] {
				args = append(args, strings.Trim(a, "'"))
			}
			cmds = append(cmds, readmeCommand{line: line, args: args})
		}
	}
	return cmds
}

// runReadme runs a command of the README, which must exit with code and
// print what the README shows: "…" there stands for anything.
func (f *fixture) runReadme(c readmeCommand, code int) {
	f.t.Helper()
	if got := f.run("claude-profile", c.args...); got != code {
		f.t.Fatalf("%s: exit %d, want %d:\n%s%s", c.line, got, code, f.out, f.errb)
	}
	want := strings.ReplaceAll(regexp.QuoteMeta(c.out), "…", "(?s:.*)")
	if c.out != "" && !regexp.MustCompile("^"+want).MatchString(f.out.String()) {
		f.t.Errorf("%s prints\n%s\nand README.md shows\n%s", c.line, f.out, c.out)
	}
}

// readmeProfile is a fixture with the files of the README's first example
// and the profile it makes with them, by the command it shows.
func readmeProfile(t *testing.T, blocks []readmeBlock, create readmeCommand) *fixture {
	t.Helper()
	f, c, _ := configsFixture(t)
	if err := os.Remove(f.layerPath("configs/base/CLAUDE.md")); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"config.base.json", "configs/base/settings.base.json", "configs/base/claude.base.json"} {
		f.layer(name, readmeJSON(t, blocks, name))
	}
	c.account = "work@example.com"
	f.runReadme(create, exitOK)
	return f
}

// change edits a JSON file of the profile work.
func (f *fixture) change(name string, edit func(map[string]any)) {
	f.t.Helper()
	path := filepath.Join(f.home, ".claude-work", name)
	v := readJSON(f.t, path)
	edit(v)
	data, err := json.Marshal(v)
	if err != nil {
		f.t.Fatal(err)
	}
	f.write(path, string(data), 0o600)
}

// Every claude-profile command line that the README's Configs sections show
// works with the files they show, exits as listed here, and prints what
// they show.
func TestReadmeConfigsExamples(t *testing.T) {
	blocks := readmeBlocks(readmePart(t, "## Configs", "### Updating plugins"))
	cmds := readmeCommands(blocks)
	if len(cmds) == 0 {
		t.Fatal("no command line found")
	}

	model := func(f *fixture) {
		f.change("settings.json", func(v map[string]any) { v["model"] = "haiku" })
	}
	drifted := func(f *fixture) {
		model(f)
		f.change(".claude.json", func(v map[string]any) { delete(v, "mcpServers") })
	}
	local := func(f *fixture) {
		f.layer("profiles/work/settings.local.json", readmeJSON(f.t, blocks, "profiles/work/settings.local.json"))
	}
	own := func(f *fixture) {
		f.change("settings.json", func(v map[string]any) {
			v["env"] = map[string]any{"EDITOR": "vi"}
			v["permissions"] = map[string]any{"allow": []any{"Bash(git status:*)", "Bash(ls:*)"}}
		})
		f.change(".claude.json", func(v map[string]any) {
			servers := v["mcpServers"].(map[string]any)
			servers["scratch"] = map[string]any{"command": "scratch"}
			servers["my.server"] = map[string]any{"command": "mine"}
		})
	}
	// What the profile is like before each command, and its exit status.
	runs := map[string]struct {
		before func(*fixture)
		code   int
	}{
		"claude-profile doctor":                                                                        {drifted, exitFail},
		"claude-profile apply --dry-run work":                                                          {drifted, exitFail},
		"claude-profile apply work":                                                                    {drifted, exitOK},
		"claude-profile show --expected work":                                                          {local, exitOK},
		"claude-profile show --expected-global work":                                                   {local, exitOK},
		"claude-profile import work settings:model":                                                    {model, exitOK},
		"claude-profile import --drift work":                                                           {model, exitOK},
		"claude-profile import work settings:env.EDITOR global:mcpServers.scratch":                     {own, exitOK},
		"claude-profile import --file configs/base/settings.base.json work settings:permissions.allow": {own, exitOK},
		"claude-profile import --for work default settings:model":                                      {own, exitOK},
		`claude-profile import work 'global:mcpServers.my\.server'`:                                    {own, exitOK},
	}
	create := slices.IndexFunc(cmds, func(c readmeCommand) bool { return c.args[0] == "new" })
	if create < 0 {
		t.Fatal("the README shows no new command")
	}
	shown := map[string]bool{}
	for i, c := range cmds {
		if i == create {
			continue // run by readmeProfile, for each of the others
		}
		shown[c.line] = true
		t.Run(c.line, func(t *testing.T) {
			run, ok := runs[c.line]
			if !ok {
				t.Fatal("README.md shows a command this test does not know: add it, with its exit status")
			}
			f := readmeProfile(t, blocks, cmds[create])
			run.before(f)
			f.runReadme(c, run.code)
		})
	}
	for line := range runs {
		if !shown[line] {
			t.Errorf("README.md no longer shows %s: take it out of this test", line)
		}
	}
}

// The parts of the configuration the Configs sections show load, and every
// JSON block of theirs is JSON.
func TestReadmeConfigsJSON(t *testing.T) {
	for _, b := range readmeBlocks(readmePart(t, "## Configs", "### Updating plugins")) {
		if b.lang != "json" {
			continue
		}
		text := b.text
		if strings.HasPrefix(text, `"`) { // a key of the configuration
			text = "{" + text + "}"
			f := newFixture(t)
			f.config(text)
			if code := f.run("claude-profile", "list"); code != exitOK {
				t.Errorf("exit %d with\n%s\n%s", code, text, f.errb)
			}
		}
		if !json.Valid([]byte(text)) {
			t.Errorf("not JSON:\n%s", b.text)
		}
	}
}

// The files that the Upgrading entry writes by hand work, and so do its
// commands, one after the other.
func TestReadmeUpgradingExample(t *testing.T) {
	blocks := readmeBlocks(readmePart(t, "### Upgrading: configs are settings files", "### Upgrading: launch presets and setups"))
	f, _, def := configsFixture(t)
	f.write(filepath.Join(def, "skills", "notes", "SKILL.md"), "notes", 0o644)
	f.profile("home", "me@example.com")
	work := f.profile("work", "work@example.com")
	f.write(filepath.Join(work, "settings.json"), `{"cleanupPeriodDays": 365}`, 0o644)
	for _, name := range []string{"configs/base/settings.base.json", "configs/base/claude.base.json", "configs/work/settings.base.json"} {
		f.layer(name, readmeJSON(t, blocks, name))
	}
	// Step 1: a definition with a token goes in the file beside it.
	f.layer("configs/base/claude.local.json", `{"mcpServers": {"tokened": {"command": "x", "env": {"TOKEN": "s3cret"}}}}`)
	f.config(readmeJSON(t, blocks, "`config.local.json`"))
	if err := os.Remove(f.layerPath("config.base.json")); err != nil {
		t.Fatal(err)
	}
	f.layer("config.json", blocks[0].text)
	f.run("claude-profile", "doctor")
	if got := strings.Count(f.out.String(), "config.json is no longer read"); got != 1 {
		t.Errorf("doctor says %d times that config.json is no longer read:\n%s", got, f.out)
	}
	if err := os.Remove(f.layerPath("config.json")); err != nil {
		t.Fatal(err)
	}

	codes := map[string]int{
		"claude-profile show --expected work":                   exitOK,
		"claude-profile doctor":                                 exitFail,
		"claude-profile apply --dry-run work":                   exitFail,
		"claude-profile import work settings:cleanupPeriodDays": exitOK,
		"claude-profile apply work":                             exitOK,
	}
	cmds := readmeCommands(blocks)
	if len(cmds) != len(codes) {
		t.Errorf("README.md shows %d commands, and this test knows %d", len(cmds), len(codes))
	}
	for _, c := range cmds {
		code, ok := codes[c.line]
		if !ok {
			t.Fatalf("README.md shows a command this test does not know: %s", c.line)
		}
		f.runReadme(c, code)
	}
	if got, want := f.doctorLines(), "ok    profile work config (work)"; !strings.Contains(got, want) {
		t.Errorf("doctor after them says\n%s\nand not %s", got, want)
	}
	f.shows("--expected", `{"model": "opus", "cleanupPeriodDays": 365, "env": {"EDITOR": "(not shown)"},
		"statusLine": {"type": "command", "command": "~/bin/statusline"}}`)
	f.shows("--expected-global", `{"mcpServers": {"playwright": "(not shown)", "tokened": "(not shown)"}}`)
	f.change(".claude.json", func(v map[string]any) { v["theme"] = "dark" })
	f.imports(exitOK, "work", "global:theme")
	f.holds("profiles/work/claude.local.json", `{"theme": "dark"}`)
	for _, name := range []string{"CLAUDE.md", "skills/notes/SKILL.md"} {
		if _, err := os.Stat(filepath.Join(work, name)); err != nil {
			t.Errorf("the profile lacks what the old config gave: %v", err)
		}
	}
}

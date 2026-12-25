package cli

import (
	"cmp"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// inventoryFixture makes three profiles: work, checked against the config
// lean (which gives plugins, MCP servers, links to the skills of ~/base and
// an allow list of claude.ai connectors); personal, with nothing managed;
// and bare, with nothing in it.
func inventoryFixture(t *testing.T) *fixture {
	t.Helper()
	f := newFixture(t)
	base := filepath.Join(f.home, "base")
	f.layer("configs/lean/settings.base.json", `{"enabledPlugins": {"sp@mkt": true, "dis@mkt": true, "gone@mkt": true, "quiet@mkt": false}}`)
	f.layer("configs/lean/claude.base.json", `{"mcpServers": {"srv": {"command": "srv"}, "srv2": {"command": "srv2"}, "srv3": {"command": "srv3"}}}`)
	f.write(filepath.Join(base, "skills", "linked", "SKILL.md"), "x", 0o644)
	f.write(filepath.Join(base, "skills", "linked2", "SKILL.md"), "x", 0o644)
	// A hidden entry holds no skill: not a row, though the config links it.
	f.write(filepath.Join(base, "skills", ".trash", "old", "SKILL.md"), "x", 0o644)
	f.config(`{"configs": {"lean": {"links": {"skills/linked": "~/base/skills/linked", "skills/linked2": "~/base/skills/linked2", "skills/.trash": "~/base/skills/.trash"},
		"claude_ai": {"connectors": ["Gmail", "Drive"]}}},
		"profiles": {"work": {"config": "lean"}}}`)

	work := f.profile("work", "work@example.org")
	f.write(filepath.Join(work, "settings.json"), `{"enabledPlugins": {"sp@mkt": true, "dis@mkt": false, "extra@mkt": true, "quiet@mkt": false},
		"deniedMcpServers": [{"serverName": "claude.ai Drive"}]}`, 0o644)
	f.write(filepath.Join(work, "plugins", "installed_plugins.json"), `{"version": 2, "plugins": {
		"sp@mkt": [{"scope": "user", "version": "1.6.0", "installPath": "`+filepath.Join(f.root, "store", "sp")+`"}],
		"dis@mkt": [{"scope": "user", "version": "2.0"}],
		"extra@mkt": [{"scope": "user", "version": "0.1"}],
		"idle@other": [{"scope": "user", "version": "3"}]}}`, 0o644)
	f.write(filepath.Join(f.root, "store", "sp", "skills", "plugged", "SKILL.md"), "x", 0o644)
	f.write(filepath.Join(work, ".claude.json"), `{"oauthAccount": {"emailAddress": "work@example.org"},
		"mcpServers": {"srv": {"command": "srv"}, "srv2": {"type": "http", "url": "https://mcp.example.com"}, "mine": {"command": "mine"}},
		"claudeAiMcpEverConnected": ["claude.ai Gmail", "claude.ai Slack"]}`, 0o644)
	if err := os.MkdirAll(filepath.Join(work, "skills"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(base, "skills", "linked"), filepath.Join(work, "skills", "linked")); err != nil {
		t.Fatal(err)
	}
	f.write(filepath.Join(work, "skills", "own", "SKILL.md"), "x", 0o644)
	// The same skill synced from two accounts is one row.
	f.write(filepath.Join(work, "skills", "synced", "acct-1", "syncy", "SKILL.md"), "x", 0o644)

	personal := f.profile("personal", "me@example.com")
	f.write(filepath.Join(personal, "settings.json"), `{"enabledPlugins": {"sp@mkt": true},
		"deniedMcpServers": [{"serverName": "claude.ai Drive"}]}`, 0o644)
	f.write(filepath.Join(personal, "plugins", "installed_plugins.json"), `{"version": 2, "plugins": {"sp@mkt": [{"scope": "user", "version": "1.5.0"}]}}`, 0o644)
	f.write(filepath.Join(personal, "skills", "mine2", "SKILL.md"), "x", 0o644)
	f.write(filepath.Join(personal, "skills", "synced", "acct-2", "syncy", "SKILL.md"), "x", 0o644)

	f.profile("bare", "")
	return f
}

// cells reads the column table: for each row's label (its first word),
// the text in each profile's column, by the profile's name, found where
// the header line puts the name.
func cells(t *testing.T, out string, profiles ...string) map[string]map[string]string {
	t.Helper()
	lines := strings.Split(out, "\n")
	starts := map[string]int{}
	for _, p := range profiles {
		i := strings.Index(lines[0], " "+p)
		if i < 0 {
			t.Fatalf("no column %s in the header %q", p, lines[0])
		}
		starts[p] = len([]rune(lines[0][:i])) + 1
	}
	ends := map[string]int{}
	for _, p := range profiles {
		ends[p] = 1 << 30
		for _, q := range profiles {
			if starts[q] > starts[p] && starts[q] < ends[p] {
				ends[p] = starts[q]
			}
		}
	}
	got := map[string]map[string]string{}
	for _, line := range lines[2:] {
		r := []rune(line)
		label := strings.Fields(line)
		if len(label) == 0 {
			continue
		}
		row := map[string]string{}
		for _, p := range profiles {
			s, e := starts[p], min(ends[p], len(r))
			if s < len(r) {
				row[p] = strings.TrimSpace(string(r[s:e]))
			} else {
				row[p] = ""
			}
		}
		got[label[0]] = row
	}
	return got
}

func TestInventoryColumns(t *testing.T) {
	f := inventoryFixture(t)
	if code := f.run("claude-profile", "inventory"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	out := f.out.String()
	if len(f.runs) != 0 || len(f.execs) != 0 {
		t.Errorf("inventory ran programs: %q %v", f.runs, f.execs)
	}
	if strings.Contains(out, "\x1b") {
		t.Errorf("colour when stdout is no terminal:\n%s", out)
	}
	lines := strings.Split(out, "\n")
	if !strings.Contains(lines[1], "lean") || !strings.Contains(lines[1], "—") {
		t.Errorf("the second header line gives no config: %q", lines[1])
	}
	got := cells(t, out, "work", "personal", "bare")
	want := map[string]map[string]string{
		// Plugins.
		"sp":   {"work": "✓ 1.6.0", "personal": "✓ 1.5.0", "bare": ""},
		"dis":  {"work": "✗ 2.0", "personal": "", "bare": ""},
		"gone": {"work": "✗", "personal": "", "bare": ""},
		// The profile's own, which doctor says nothing of.
		"extra": {"work": "✓ 0.1", "personal": "", "bare": ""},
		"idle":  {"work": "- 3", "personal": "", "bare": ""},
		// Off and not installed: no mark, though doctor finds it as wanted.
		"quiet": {"work": "", "personal": "", "bare": ""},
		// MCP servers.
		"srv":  {"work": "✓ stdio", "personal": "", "bare": ""},
		"srv2": {"work": "✗ http", "personal": "", "bare": ""},
		"srv3": {"work": "✗", "personal": "", "bare": ""},
		"mine": {"work": "+ stdio", "personal": "", "bare": ""},
		// claude.ai connectors.
		"Gmail": {"work": "✓", "personal": "", "bare": ""},
		// Denied, though allowed: doctor fails it.
		"Drive": {"work": "✗ denied", "personal": "- denied", "bare": ""},
		// On, and not allowed: doctor fails it.
		"Slack": {"work": "✗", "personal": "", "bare": ""},
		// Skills.
		"linked":  {"work": "✓ link", "personal": "", "bare": ""},
		"linked2": {"work": "✗", "personal": "", "bare": ""},
		// A skill directory of the profile's own: doctor counts only links.
		"own": {"work": "✓ dir", "personal": "", "bare": ""},
		// The other differences, by doctor's names.
		"skills/.trash": {"work": "✗ missing", "personal": "", "bare": ""},
		"mine2":         {"work": "", "personal": "✓ dir", "bare": ""},
		"syncy":         {"work": "✓ dir", "personal": "✓ dir", "bare": ""},
	}
	for label, row := range want {
		for p, cell := range row {
			if got[label][p] != cell {
				t.Errorf("%s in %s: %q, want %q\n%s", label, p, got[label][p], cell, out)
			}
		}
	}
	// A skill that comes with a plugin is not a row.
	if _, ok := got["plugged"]; ok {
		t.Errorf("a plugin's skill is a row:\n%s", out)
	}
	if strings.Contains(out, "old") {
		t.Errorf("a hidden entry's skill is a row:\n%s", out)
	}
	// The connectors' rows carry deniedMcpServers' differences; a plugin
	// off and not installed is in the JSON only.
	if strings.Contains(out, "deniedMcpServers") || strings.Contains(out, "quiet") {
		t.Errorf("a row too many:\n%s", out)
	}
	// The groups, in order, each under its heading.
	at := func(s string) int {
		i := strings.Index(out, s)
		if i < 0 {
			t.Fatalf("no %q in:\n%s", s, out)
		}
		return i
	}
	order := []int{at("\nPlugins\n"), at("\n  mkt\n"), at("\n    dis "), at("\n    sp "), at("\n  other\n"), at("\n    idle "),
		at("\nMCP servers\n"), at("\n    mine "), at("\n    srv "), at("\n  claude.ai connectors\n"), at("\n    Drive "),
		at("\nSkills\n  user scope\n"), at("\n    linked "), at("\n  claude.ai synced\n"), at("\n    syncy "), at("\nSettings and files\n"), at("\nTotals\n"), at("\n✓ ")}
	if !slices.IsSorted(order) {
		t.Errorf("groups out of order %v:\n%s", order, out)
	}
	// The totals of each profile, under its column.
	for mark, row := range map[string]map[string]string{
		"✓": {"work": "7", "personal": "3", "bare": "0"},
		"✗": {"work": "8", "personal": "0", "bare": "0"},
		"+": {"work": "1", "personal": "0", "bare": "0"},
		"-": {"work": "1", "personal": "1", "bare": "0"},
		"!": {"work": "0", "personal": "0", "bare": "0"},
	} {
		for p, n := range row {
			if got[mark][p] != n {
				t.Errorf("total %s in %s: %q, want %q\n%s", mark, p, got[mark][p], n, out)
			}
		}
	}
}

// Naming profiles narrows the table to them, in the order named; a name
// that is no profile's is the caller's mistake.
func TestInventoryProfilesNamed(t *testing.T) {
	f := inventoryFixture(t)
	if code := f.run("claude-profile", "inventory", "personal"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	header := strings.Split(f.out.String(), "\n")[0]
	if strings.Contains(header, "work") || !strings.Contains(header, "personal") {
		t.Errorf("header: %q", header)
	}
	// Rows only one of the named profiles has.
	if strings.Contains(f.out.String(), "srv2") {
		t.Errorf("a row no named profile has:\n%s", f.out)
	}
	if code := f.run("claude-profile", "inventory", "personal", "work"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	header = strings.Split(f.out.String(), "\n")[0]
	if strings.Index(header, "personal") > strings.Index(header, "work") {
		t.Errorf("not in the order named: %q", header)
	}
	if code := f.run("claude-profile", "inventory", "nosuch"); code != exitUsage {
		t.Errorf("an unknown profile: exit %d, want %d", code, exitUsage)
	}
	if !strings.Contains(f.errb.String(), `no profile named "nosuch"`) {
		t.Errorf("stderr: %s", f.errb)
	}
	if code := f.run("claude-profile", "inventory", "--json", "nosuch"); code != exitUsage {
		t.Errorf("an unknown profile with --json: exit %d, want %d", code, exitUsage)
	}
}

func TestInventoryJSON(t *testing.T) {
	f := inventoryFixture(t)
	if code := f.run("claude-profile", "inventory", "--json"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	if len(f.runs) != 0 || len(f.execs) != 0 {
		t.Errorf("inventory --json ran programs: %q %v", f.runs, f.execs)
	}
	var out struct {
		Profiles []map[string]json.RawMessage `json:"profiles"`
	}
	if err := json.Unmarshal(f.out.Bytes(), &out); err != nil {
		t.Fatalf("%v\n%s", err, f.out)
	}
	keys := func(m map[string]json.RawMessage) []string {
		var k []string
		for key := range m {
			k = append(k, key)
		}
		slices.Sort(k)
		return k
	}
	byName := map[string]map[string]json.RawMessage{}
	for _, p := range out.Profiles {
		if got, want := keys(p), []string{"account", "config", "connectors", "mcp_servers", "notes", "other_differences", "plugins", "profile", "skills"}; !slices.Equal(got, want) {
			t.Errorf("profile keys %v, want %v", got, want)
		}
		var name string
		json.Unmarshal(p["profile"], &name)
		byName[name] = p
	}
	// Every list is there, and a list, for a profile with nothing.
	for _, key := range []string{"plugins", "mcp_servers", "connectors", "skills", "other_differences"} {
		if string(byName["bare"][key]) != "[]" {
			t.Errorf("bare's %s: %s", key, byName["bare"][key])
		}
	}
	var notes []string
	if err := json.Unmarshal(byName["bare"]["notes"], &notes); err != nil || !slices.Equal(notes, []string{notLoggedIn}) {
		t.Errorf("bare's notes: %s", byName["bare"]["notes"])
	}
	entryKeys := map[string][]string{
		"plugins":     {"config", "id", "installed", "marketplace", "skills", "state", "version"},
		"mcp_servers": {"config", "name", "scope", "type"},
		"connectors":  {"config", "name", "state"},
		"skills":      {"config", "kind", "name", "target"},
	}
	configOf := map[string]map[string]string{}
	for key, want := range entryKeys {
		var entries []map[string]json.RawMessage
		if err := json.Unmarshal(byName["work"][key], &entries); err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			if got := keys(e); !slices.Equal(got, want) {
				t.Errorf("%s entry keys %v, want %v", key, got, want)
			}
			var name, config string
			json.Unmarshal(e["name"], &name)
			json.Unmarshal(e["id"], &name)
			json.Unmarshal(e["config"], &config)
			if configOf[key] == nil {
				configOf[key] = map[string]string{}
			}
			configOf[key][name] = config
		}
	}
	want := map[string]map[string]string{
		"plugins":     {"sp@mkt": "match", "dis@mkt": "differs", "gone@mkt": "missing", "extra@mkt": "extra", "idle@other": "match", "quiet@mkt": "match"},
		"mcp_servers": {"srv": "match", "srv2": "differs", "srv3": "missing", "mine": "extra"},
		"connectors":  {"Gmail": "match", "Drive": "differs", "Slack": "differs"},
		"skills":      {"linked": "match", "linked2": "missing", "own": "extra", "synced/acct-1/syncy": "match"},
	}
	for key, m := range want {
		if len(configOf[key]) != len(m) {
			t.Errorf("work's %s: %v, want %v", key, configOf[key], m)
		}
		for name, c := range m {
			if configOf[key][name] != c {
				t.Errorf("work's %s %s: config %q, want %q", key, name, configOf[key][name], c)
			}
		}
	}
	var others []map[string]string
	if err := json.Unmarshal(byName["work"]["other_differences"], &others); err != nil || len(others) != 1 ||
		others[0]["name"] != "skills/.trash" || others[0]["kind"] != "link" || !strings.HasPrefix(others[0]["what"], "missing") {
		t.Errorf("work's other differences: %v %v", err, others)
	}
	var personal struct {
		Config  string `json:"config"`
		Plugins []struct {
			ID, Config, Version string
			Skills              []string
		} `json:"plugins"`
		Skills []struct{ Name, Kind, Config string } `json:"skills"`
	}
	raw, _ := json.Marshal(byName["personal"])
	json.Unmarshal(raw, &personal)
	if personal.Config != "" || len(personal.Plugins) != 1 || personal.Plugins[0].Config != "unchecked" || personal.Plugins[0].Version != "1.5.0" ||
		len(personal.Skills) != 2 || personal.Skills[0].Kind != "dir" || personal.Skills[0].Config != "unchecked" {
		t.Errorf("personal: %+v", personal)
	}
	var work struct {
		Config  string `json:"config"`
		Account string `json:"account"`
		Plugins []struct {
			ID     string   `json:"id"`
			Skills []string `json:"skills"`
		} `json:"plugins"`
		Skills []struct{ Name, Kind, Target string } `json:"skills"`
	}
	raw, _ = json.Marshal(byName["work"])
	json.Unmarshal(raw, &work)
	if work.Config != "lean" || work.Account != "work@example.org" {
		t.Errorf("work: %+v", work)
	}
	for _, p := range work.Plugins {
		if p.ID == "sp@mkt" && !slices.Equal(p.Skills, []string{"plugged"}) {
			t.Errorf("sp@mkt's skills: %q", p.Skills)
		}
	}
	for _, s := range work.Skills {
		if s.Name == "linked" && (s.Kind != "link" || s.Target != filepath.Join(f.home, "base", "skills", "linked")) {
			t.Errorf("linked: %+v", s)
		}
	}
}

// Headers are cut to fit a terminal of the width COLUMNS gives, never
// wrapped; with no width known they are not cut.
func TestInventoryHeadersShortened(t *testing.T) {
	f := newFixture(t)
	long := "a-profile-with-a-very-long-name"
	dir := f.profile(long, "me@example.com")
	f.write(filepath.Join(dir, "skills", "s", "SKILL.md"), "x", 0o644)
	f.profile("other-profile-with-a-long-name", "me@example.com")
	if code := f.run("claude-profile", "inventory"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	if !strings.Contains(f.out.String(), long) {
		t.Errorf("a header is cut with no width known:\n%s", f.out)
	}
	f.d.Env["COLUMNS"] = "40"
	if code := f.run("claude-profile", "inventory"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	lines := strings.Split(f.out.String(), "\n")
	for _, l := range lines[:2] {
		if n := len([]rune(l)); n > 40 {
			t.Errorf("header line of %d columns: %q", n, l)
		}
	}
	if !strings.Contains(lines[0], "…") || strings.Contains(f.out.String(), long) {
		t.Errorf("header not cut:\n%s", f.out)
	}
	if !strings.Contains(f.out.String(), "✓ dir") {
		t.Errorf("a cell is cut:\n%s", f.out)
	}
}

// What comes from a profile's files reaches the terminal as text only.
func TestInventoryControlCharacters(t *testing.T) {
	f := newFixture(t)
	dir := f.profile("work", "me@example.com")
	f.write(filepath.Join(dir, "skills", "evil\x1b]0;title\x07", "SKILL.md"), "x", 0o644)
	f.write(filepath.Join(dir, ".claude.json"), `{"oauthAccount": {"emailAddress": "me@example.com"}, "mcpServers": {"bad\u001b[31m": {"command": "x"}}}`, 0o644)
	if code := f.run("claude-profile", "inventory"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	if strings.ContainsAny(f.out.String(), "\x1b\x07") {
		t.Errorf("a control character reaches the terminal: %q", f.out)
	}
}

// Marks are coloured only when asked.
func TestInventoryColour(t *testing.T) {
	cells := []invCell{{mark: markOK, text: "✓ 1.0"}, {mark: markBad, text: "✗"}, {mark: markExtra, text: "+ 2"}, {mark: markOff, text: "- 3"}}
	plain := paintCell(cells[0], 7, false)
	if plain != "✓ 1.0  " {
		t.Errorf("plain: %q", plain)
	}
	for _, c := range cells[:3] {
		got := paintCell(c, 7, true)
		if !strings.HasPrefix(got, "\x1b[") || !strings.Contains(got, "\x1b[0m") {
			t.Errorf("not coloured: %q", got)
		}
	}
}

// A profile whose config cannot be worked out is shown unchecked, and a
// note says why; it is no failure.
func TestInventoryConfigThatCannotBeWorkedOut(t *testing.T) {
	f := newFixture(t)
	dir := f.profile("work", "me@example.com")
	f.write(filepath.Join(dir, "skills", "s", "SKILL.md"), "x", 0o644)
	f.config(`{"configs": {"gone": {"links": {"skills": "/nowhere/at/all"}}}, "profiles": {"work": {"config": "gone"}}}`)
	if code := f.run("claude-profile", "inventory"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	if !strings.Contains(f.out.String(), "gone (unchecked)") || !strings.Contains(f.out.String(), "✓ dir") {
		t.Errorf("not shown unchecked:\n%s", f.out)
	}
	if !strings.Contains(f.errb.String(), "warning: profile work: not checked against config gone: config gone: the link skills would lead nowhere: stat /nowhere/at/all") {
		t.Errorf("stderr: %s", f.errb)
	}
	if code := f.run("claude-profile", "inventory", "--json"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	var out struct {
		Profiles []struct {
			Config string
			Notes  []string
			Skills []struct{ Config string }
		}
	}
	if err := json.Unmarshal(f.out.Bytes(), &out); err != nil || len(out.Profiles) != 1 || out.Profiles[0].Config != "gone" ||
		len(out.Profiles[0].Notes) != 1 || out.Profiles[0].Skills[0].Config != "unchecked" {
		t.Errorf("%v %+v", err, out)
	}
}

// A config that links skills/ itself gives every skill there: each is ✓
// through that link, and ✗ once skills/ is the profile's own directory.
func TestInventorySkillsDirectoryLinked(t *testing.T) {
	f := newFixture(t)
	shared := filepath.Join(f.home, "shared-skills")
	f.write(filepath.Join(shared, "one", "SKILL.md"), "x", 0o644)
	f.write(filepath.Join(shared, "two", "SKILL.md"), "x", 0o644)
	f.config(`{"configs": {"s": {"links": {"skills": "~/shared-skills"}}}, "profiles": {"work": {"config": "s"}}}`)
	dir := f.profile("work", "me@example.com")
	if err := os.Symlink(shared, filepath.Join(dir, "skills")); err != nil {
		t.Fatal(err)
	}
	if code := f.run("claude-profile", "inventory"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	got := cells(t, f.out.String(), "work")
	if got["one"]["work"] != "✓ link" || got["two"]["work"] != "✓ link" {
		t.Errorf("through the link:\n%s", f.out)
	}
	if err := os.Remove(filepath.Join(dir, "skills")); err != nil {
		t.Fatal(err)
	}
	f.write(filepath.Join(dir, "skills", "one", "SKILL.md"), "x", 0o644)
	if code := f.run("claude-profile", "inventory"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	got = cells(t, f.out.String(), "work")
	if got["one"]["work"] != "✗ dir" || got["two"]["work"] != "✗" || !strings.Contains(f.out.String(), "\n✗ ") {
		t.Errorf("the profile's own skills/:\n%s", f.out)
	}
}

// The rule the marks keep: the differences behind a profile's ✗ cells and
// its other differences are, by name, exactly the ones doctor reports for
// it. One config gives settings, CLAUDE.md, an MCP server and links (an
// agent, a skill); another limits the claude.ai connectors, for which
// doctor asks the fake claude mcp list.
func TestInventoryAgreesWithDoctor(t *testing.T) {
	f := newFixture(t)
	base := filepath.Join(f.home, "base")
	for _, name := range []string{"c", "tr", "lim"} {
		f.layer("configs/"+name+"/settings.base.json", `{"model": "opus", "enabledPlugins": {"p@m": false}}`)
		f.layer("configs/"+name+"/CLAUDE.md", "be brief\n")
		f.layer("configs/"+name+"/claude.base.json", `{"mcpServers": {"srv": {"command": "srv"}}}`)
	}
	const links = `"links": {"agents/helper.md": "~/base/agents/helper.md", "skills/plan": "~/base/skills/plan"}`
	f.write(filepath.Join(base, "agents", "helper.md"), "x", 0o644)
	f.write(filepath.Join(base, "skills", "plan", "SKILL.md"), "x", 0o644)
	f.write(filepath.Join(f.home, "elsewhere", "plan", "SKILL.md"), "x", 0o644)
	f.config(`{"configs": {"c": {` + links + `}, "tr": {` + links + `, "trusted_folders": ["~/elsewhere"]}, "lim": {` + links + `, "claude_ai": {"connectors": ["Gmail", "Google Drive"]}}},
		"profiles": {"good": {"config": "c"}, "model": {"config": "c"}, "claudemd": {"config": "c"}, "agent": {"config": "c"},
		"plugin": {"config": "c"}, "skill": {"config": "c"}, "conn": {"config": "lim"}, "connok": {"config": "lim"},
		"unmarked": {"config": "c"}, "untrusted": {"config": "tr"}}}`)
	f.write(filepath.Join(f.home, ".claude.json"), `{"hasCompletedOnboarding": true}`, 0o600)
	// The connectors the fake claude mcp list reports, for every profile:
	// those connected to and not denied.
	f.runOut = map[string]string{filepath.Join(f.bin, "claude") + " mcp list": "claude.ai Gmail: https://mcp.example.com/1 - ✔ Connected\n" +
		"claude.ai Slack: https://mcp.example.com/2 - ✔ Connected\nlocal: srv - ✔ Connected\n"}
	names := []string{"good", "model", "claudemd", "agent", "plugin", "skill", "conn", "connok", "unmarked", "untrusted"}
	// good and connok match; each other profile differs in one way.
	for _, name := range names {
		dir := f.profile(name, name+"@example.com")
		settings := map[string]string{
			"model":  `{"model": "sonnet", "enabledPlugins": {"p@m": false}}`,
			"plugin": `{"model": "opus", "enabledPlugins": {"p@m": true}}`,
			// Slack, on and not allowed, is not denied; Google Drive,
			// allowed, is.
			"conn":   `{"model": "opus", "enabledPlugins": {"p@m": false}, "deniedMcpServers": [{"serverName": "claude.ai Google Drive"}]}`,
			"connok": `{"model": "opus", "enabledPlugins": {"p@m": false}, "deniedMcpServers": [{"serverName": "claude.ai Slack"}]}`,
		}[name]
		f.write(filepath.Join(dir, "settings.json"), cmp.Or(settings, `{"model": "opus", "enabledPlugins": {"p@m": false}}`), 0o644)
		if name != "claudemd" {
			f.write(filepath.Join(dir, "CLAUDE.md"), "be brief\n", 0o644)
		}
		f.write(filepath.Join(dir, ".claude.json"), `{"oauthAccount": {"emailAddress": "`+name+`@example.com"},
			"mcpServers": {"srv": {"command": "srv"}, "own": {"command": "own"}},
			"hasCompletedOnboarding": `+strconv.FormatBool(name != "unmarked")+`,
			"claudeAiMcpEverConnected": ["claude.ai Gmail", "claude.ai Slack"]}`, 0o644)
		link := func(target, at string) {
			if err := os.MkdirAll(filepath.Dir(at), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, at); err != nil {
				t.Fatal(err)
			}
		}
		if name != "agent" {
			link(filepath.Join(base, "agents", "helper.md"), filepath.Join(dir, "agents", "helper.md"))
		}
		if name == "skill" {
			link(filepath.Join(f.home, "elsewhere", "plan"), filepath.Join(dir, "skills", "plan"))
		} else {
			link(filepath.Join(base, "skills", "plan"), filepath.Join(dir, "skills", "plan"))
		}
		// A skill of its own, and an MCP server the config does not give:
		// doctor notes the server, and fails neither.
		f.write(filepath.Join(dir, "skills", "mine", "SKILL.md"), "x", 0o644)
	}
	f.run("claude-profile", "doctor", "--configs=warn")
	doctor := f.out.String()
	// doctor's differences for each profile: the lines under its check.
	reported := map[string][]string{}
	var at string
	for _, line := range strings.Split(doctor, "\n") {
		switch {
		case strings.HasPrefix(line, "ok    profile ") || strings.HasPrefix(line, "warn  profile "):
			at = strings.Fields(line)[2]
			reported[at] = []string{}
		case strings.HasPrefix(line, "       "):
			// A line of a diff under a difference.
		case strings.HasPrefix(line, "      ") && at != "":
			name, _, _ := strings.Cut(strings.TrimSpace(line), ": ")
			reported[at] = append(reported[at], name)
		default:
			at = ""
		}
	}
	w, err := load(f.d)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		want, ok := reported[name]
		if !ok {
			t.Fatalf("doctor says nothing of %s:\n%s", name, doctor)
		}
		p, err := w.lookup(name)
		if err != nil {
			t.Fatal(err)
		}
		inv := profileInventory(w, p)
		got := map[string]bool{}
		add := func(mark string, diffs []string) {
			if mark == markBad {
				if len(diffs) == 0 {
					t.Errorf("%s: a ✗ with no difference behind it", name)
				}
				for _, d := range diffs {
					got[d] = true
				}
			}
		}
		for _, o := range inv.Plugins {
			add(o.mark, o.diffs)
		}
		for _, o := range inv.MCPServers {
			add(o.mark, o.diffs)
		}
		for _, o := range inv.Connectors {
			add(o.mark, o.diffs)
		}
		for _, o := range inv.Skills {
			add(o.mark, o.diffs)
		}
		for _, d := range inv.OtherDifferences {
			got[d.Name] = true
		}
		slices.Sort(want)
		if keys := slices.Sorted(maps.Keys(got)); !slices.Equal(keys, slices.Compact(want)) {
			t.Errorf("%s: inventory's differences %q, doctor's %q\n%s", name, keys, want, doctor)
		}
	}
	for _, name := range []string{"good", "connok"} {
		if len(reported[name]) != 0 {
			t.Errorf("the fixture's %s fails doctor:\n%s", name, doctor)
		}
	}
	for _, name := range append(slices.Clone(names[1:6]), names[8:]...) {
		if len(reported[name]) != 1 {
			t.Errorf("the fixture's %s does not differ in one way: %q", name, reported[name])
		}
	}

	if code := f.run("claude-profile", "inventory"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	table := f.out.String()
	got := cells(t, table, names...)
	for row, want := range map[string]map[string]string{
		"settings.json":    {"model": "✗ differs"},
		"CLAUDE.md":        {"claudemd": "✗ missing"},
		"agents/helper.md": {"agent": "✗ missing"},
		"p":                {"plugin": "✗"},
		"plan":             {"skill": "✗ link", "good": "✓ link"},
		"Slack":            {"conn": "✗", "connok": "- denied"},
		"Google":           {"conn": "✗ denied", "connok": ""},
		"own":              {"good": "+ stdio"},
		"mine":             {"good": "✓ dir"},
	} {
		for p, cell := range want {
			if got[row][p] != cell {
				t.Errorf("%s in %s: %q, want %q\n%s", row, p, got[row][p], cell, table)
			}
		}
	}
	for _, name := range names {
		if bad := got["✗"][name] != "0"; bad != (len(reported[name]) > 0) {
			t.Errorf("%s: %s ✗, doctor reports %q", name, got["✗"][name], reported[name])
		}
	}
}

// Under an exact config, the extras doctor fails are ✗, their config
// extra.
func TestInventoryExactConfig(t *testing.T) {
	f := newFixture(t)
	f.layer("configs/x/claude.base.json", `{"mcpServers": {"srv": {"command": "srv"}}}`)
	f.config(`{"configs": {"x": {"exact": true}}, "profiles": {"work": {"config": "x"}}}`)
	dir := f.profile("work", "me@example.com")
	f.write(filepath.Join(dir, ".claude.json"), `{"oauthAccount": {"emailAddress": "me@example.com"},
		"mcpServers": {"srv": {"command": "srv"}, "own": {"command": "own"}}}`, 0o644)
	f.write(filepath.Join(dir, "plugins", "installed_plugins.json"), `{"version": 2, "plugins": {"extra@m": [{"scope": "user", "version": "1.0"}]}}`, 0o644)
	if code := f.run("claude-profile", "inventory"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	got := cells(t, f.out.String(), "work")
	if got["own"]["work"] != "✗ stdio" || got["extra"]["work"] != "✗ 1.0" || got["srv"]["work"] != "✓ stdio" {
		t.Errorf("exact:\n%s", f.out)
	}
	f.run("claude-profile", "inventory", "--json")
	if !strings.Contains(f.out.String(), `"name": "own",
          "scope": "user",
          "type": "stdio",
          "config": "extra"`) {
		t.Errorf("json:\n%s", f.out)
	}
}

// A config that gives a link in skills/ while the profile's skills/ is a
// link itself: doctor fails it, so the skills under it are ✗.
func TestInventorySkillsThroughASharedDirectory(t *testing.T) {
	f := newFixture(t)
	base := filepath.Join(f.home, "base")
	f.write(filepath.Join(base, "skills", "x", "SKILL.md"), "x", 0o644)
	f.config(`{"configs": {"c": {"links": {"skills/x": "~/base/skills/x"}}}, "profiles": {"work": {"config": "c"}}}`)
	dir := f.profile("work", "me@example.com")
	if err := os.Symlink(filepath.Join(base, "skills"), filepath.Join(dir, "skills")); err != nil {
		t.Fatal(err)
	}
	if code := f.run("claude-profile", "inventory"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	if got := cells(t, f.out.String(), "work"); got["x"]["work"] != "✗ link" {
		t.Errorf("x: %q\n%s", got["x"]["work"], f.out)
	}
}

// A plugin switched on and not installed is ✗ where doctor fails it (under
// a config, any but one synced from the account), and ! where doctor does
// not (a synced one; or no config). Off and not installed is no mark at
// all.
func TestInventoryPluginsNotInstalled(t *testing.T) {
	f := newFixture(t)
	f.layer("configs/c/settings.base.json", `{"enabledPlugins": {"known@mkt": true, "p@synced": true},
		"extraKnownMarketplaces": {"mkt": {"source": {"source": "github", "repo": "example/mkt"}}}}`)
	f.config(`{"configs": {"c": {}}, "profiles": {"work": {"config": "c"}}}`)
	work := f.profile("work", "me@example.com")
	f.write(filepath.Join(work, "settings.json"), `{"enabledPlugins": {"known@mkt": true, "p@synced": true},
		"extraKnownMarketplaces": {"mkt": {"source": {"source": "github", "repo": "example/mkt"}}}}`, 0o644)
	loose := f.profile("loose", "me@example.com")
	f.write(filepath.Join(loose, "settings.json"), `{"enabledPlugins": {"known@mkt": true, "off@mkt": false, "gone@lonely": false}}`, 0o644)
	if code := f.run("claude-profile", "inventory"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	got := cells(t, f.out.String(), "work", "loose")
	for row, want := range map[string]map[string]string{
		"known": {"work": "✗ not installed", "loose": "! not installed"},
		"p":     {"work": "! not installed", "loose": ""},
		"off":   {"work": "", "loose": ""},
	} {
		for p, cell := range want {
			if got[row][p] != cell {
				t.Errorf("%s in %s: %q, want %q\n%s", row, p, got[row][p], cell, f.out)
			}
		}
	}
	// A row with no mark in any column is left out, and so is a heading
	// left with no row.
	if strings.Contains(f.out.String(), "\n    off") || strings.Contains(f.out.String(), "lonely") {
		t.Errorf("an empty row or heading:\n%s", f.out)
	}
	f.run("claude-profile", "inventory", "--json", "loose")
	if !strings.Contains(f.out.String(), `"id": "off@mkt"`) || !strings.Contains(f.out.String(), `"id": "gone@lonely"`) || !strings.Contains(f.out.String(), `"installed": false`) {
		t.Errorf("an off plugin not installed is not in the JSON:\n%s", f.out)
	}
}

// A connector is one row whatever the case its name has in each profile.
func TestInventoryConnectorsIgnoreCase(t *testing.T) {
	f := newFixture(t)
	a := f.profile("a", "me@example.com")
	f.write(filepath.Join(a, ".claude.json"), `{"oauthAccount": {"emailAddress": "me@example.com"}, "claudeAiMcpEverConnected": ["claude.ai Google Drive"]}`, 0o644)
	b := f.profile("b", "me@example.com")
	f.write(filepath.Join(b, ".claude.json"), `{"oauthAccount": {"emailAddress": "me@example.com"}, "claudeAiMcpEverConnected": ["claude.ai google drive"]}`, 0o644)
	if code := f.run("claude-profile", "inventory"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	if n := strings.Count(strings.ToLower(f.out.String()), "google drive"); n != 1 {
		t.Errorf("%d rows:\n%s", n, f.out)
	}
	if got := cells(t, f.out.String(), "a", "b"); got["Google"]["a"] != "✓" || got["Google"]["b"] != "✓" {
		t.Errorf("not one row with the first spelling:\n%s", f.out)
	}
}

// Claude Desktop's directory under another name is not checked against
// the config recorded for it, as doctor does not check it.
func TestInventoryReservedProfileIsUnchecked(t *testing.T) {
	f := newFixture(t)
	f.profile("default", "me@example.com")
	f.write(filepath.Join(f.home, ".claude", ".credentials.json"), "{}", 0o600)
	if err := os.Symlink(filepath.Join(f.home, ".claude"), filepath.Join(f.home, ".claude-desk")); err != nil {
		t.Fatal(err)
	}
	f.config(`{"profiles": {"desk": {"config": "clean"}}}`)
	if code := f.run("claude-profile", "inventory", "desk"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	if !strings.Contains(f.out.String(), "clean (unchecked)") || !strings.Contains(f.errb.String(), "has no config") {
		t.Errorf("out:\n%s\nerr: %s", f.out, f.errb)
	}
}

// With NO_COLOR set, nothing is coloured, even where colour could be.
func TestInventoryNoColour(t *testing.T) {
	ps := []invProfile{{Profile: "work", checked: true, Config: "c", Plugins: []invPlugin{{ID: "p@m", Marketplace: "m", Version: "1", mark: markOK}},
		MCPServers: []invMCP{{Name: "s", Type: "stdio", Config: cfgMissing, mark: markBad}}, Connectors: []invConnector{{Name: "G", State: "on", mark: markExtra}}}}
	var b strings.Builder
	renderInventory(&b, ps, 0, colourOn(Deps{Env: map[string]string{"NO_COLOR": "1"}}, os.Stdout))
	if strings.Contains(b.String(), "\x1b") {
		t.Errorf("coloured with NO_COLOR: %q", b.String())
	}
	b.Reset()
	renderInventory(&b, ps, 0, true)
	if !strings.Contains(b.String(), "\x1b[32m✓\x1b[0m") || !strings.Contains(b.String(), "\x1b[31m✗\x1b[0m") {
		t.Errorf("not coloured: %q", b.String())
	}
}

// The entries of deniedMcpServers that name no connector are the profile's
// own unless a listed file gives them: then the list must have them, and
// may have more. Each entry's difference is in one place, as doctor has it:
// a connector's in its row, another's with the settings.
func TestInventoryDeniedServers(t *testing.T) {
	f := newFixture(t)
	f.config(`{"configs": {"c": {"claude_ai": {"connectors": ["Gmail"]}}, "files": {}},
		"profiles": {"own": {"config": "c"}, "lacks": {"config": "c"}, "file": {"config": "files"}, "filok": {"config": "files"}}}`)
	f.layer("configs/c/settings.base.json", `{"deniedMcpServers": [{"serverName": "web"}]}`)
	f.layer("configs/files/settings.base.json", `{"deniedMcpServers": [{"serverName": "claude.ai Drive"}]}`)
	settings := map[string]string{
		"own":   `{"deniedMcpServers": [{"serverName": "mine"}, {"serverName": "web"}, {"serverName": "claude.ai Slack"}]}`,
		"lacks": `{"deniedMcpServers": [{"serverName": "mine"}, {"serverName": "claude.ai Slack"}]}`,
		"file":  `{"deniedMcpServers": [{"serverName": "claude.ai Slack"}]}`,
		"filok": `{"deniedMcpServers": [{"serverName": "claude.ai Slack"}, {"serverName": "claude.ai Drive"}]}`,
	}
	for name, body := range settings {
		dir := f.profile(name, name+"@example.com")
		f.write(filepath.Join(dir, "settings.json"), body, 0o644)
		f.write(filepath.Join(dir, ".claude.json"), `{"oauthAccount": {"emailAddress": "`+name+`@example.com"}, "claudeAiMcpEverConnected": ["claude.ai Slack"]}`, 0o644)
	}
	if code := f.run("claude-profile", "inventory", "own", "lacks", "file", "filok"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	got := cells(t, f.out.String(), "own", "lacks", "file", "filok")
	for row, want := range map[string]map[string]string{
		"Slack":         {"own": "- denied", "lacks": "- denied", "file": "- denied", "filok": "- denied"},
		"Drive":         {"own": "", "lacks": "", "file": "✗ absent", "filok": "- denied"},
		"settings.json": {"own": "", "lacks": "✗ differs", "file": "", "filok": ""},
	} {
		for p, cell := range want {
			if got[row][p] != cell {
				t.Errorf("%s in %s: %q, want %q\n%s", row, p, got[row][p], cell, f.out)
			}
		}
	}
}

// A profile with no config recorded is checked against the files it lists,
// as doctor checks it; an MCP server and a plugin given as null are extra
// where they are, and no row where they are not.
func TestInventoryWithNoConfigRecorded(t *testing.T) {
	f := newFixture(t)
	f.layer("configs/base/settings.base.json", `{"model": "opus", "enabledPlugins": {"a.b@m": null, "c@m": null}}`)
	f.layer("configs/base/claude.base.json", `{"mcpServers": {"gone": null, "never": null}}`)
	dir := f.profile("work", "me@example.com")
	f.write(filepath.Join(dir, "settings.json"), `{"model": "opus", "enabledPlugins": {"a.b@m": false}}`, 0o644)
	f.write(filepath.Join(dir, ".claude.json"), `{"oauthAccount": {"emailAddress": "me@example.com"}, "mcpServers": {"gone": {"command": "x"}}}`, 0o644)
	if code := f.run("claude-profile", "inventory", "--json"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	var out inventoryOutput
	if err := json.Unmarshal(f.out.Bytes(), &out); err != nil || len(out.Profiles) != 1 {
		t.Fatalf("%v\n%s", err, f.out)
	}
	p := out.Profiles[0]
	if p.Config != "" || len(p.Notes) != 0 || len(p.OtherDifferences) != 0 {
		t.Errorf("work: %+v", p)
	}
	if len(p.Plugins) != 1 || p.Plugins[0].ID != "a.b@m" || p.Plugins[0].Config != "extra" {
		t.Errorf("plugins: %+v", p.Plugins)
	}
	if len(p.MCPServers) != 1 || p.MCPServers[0].Name != "gone" || p.MCPServers[0].Config != "extra" {
		t.Errorf("servers: %+v", p.MCPServers)
	}
	f.run("claude-profile", "inventory")
	if header := strings.Split(f.out.String(), "\n")[1]; !strings.Contains(header, "settings files") {
		t.Errorf("the second header line: %q", header)
	}
	if got := cells(t, f.out.String(), "work"); got["gone"]["work"] != "✗ stdio" || got["✗"]["work"] != "2" {
		t.Errorf("table:\n%s", f.out)
	}
}

// A profile that is not logged in is not checked, as doctor does not check
// it: no thing of it is marked as a difference or an extra, in the table
// and in the JSON, and the note is doctor's. Logged in, it is checked.
func TestInventoryOfAProfileNotLoggedIn(t *testing.T) {
	for name, recorded := range map[string]string{"with a config": `"config": "base"`, "with none": ``} {
		t.Run(name, func(t *testing.T) {
			f, _, _ := configsFixture(t)
			f.config(`{"profiles": {"out": {` + recorded + `}}}`)
			dir := f.profile("out", "")
			f.write(filepath.Join(dir, ".claude.json"), `{"mcpServers": {"mine": {"command": "x"}}}`, 0o600)

			f.run("claude-profile", "doctor")
			if want := "note  profile out: " + notLoggedIn + "\n"; !strings.Contains(f.out.String(), want) {
				t.Fatalf("doctor lacks %q:\n%s", want, f.out)
			}
			if code := f.run("claude-profile", "inventory", "out"); code != exitOK {
				t.Fatalf("exit %d: %s", code, f.errb)
			}
			table, _, _ := strings.Cut(f.out.String(), "Totals")
			if strings.ContainsAny(table, "✗+") || !strings.Contains(table, "mine") {
				t.Errorf("the table marks an unchecked profile:\n%s", table)
			}
			if got := strings.Contains(table, "base (unchecked)"); got != (recorded != "") {
				t.Errorf("the header says (unchecked): %v\n%s", got, table)
			}
			if want := "profile out: " + notLoggedIn + "\n"; !strings.Contains(f.errb.String(), want) {
				t.Errorf("stderr lacks %q:\n%s", want, f.errb)
			}
			read := func() invProfile {
				t.Helper()
				f.run("claude-profile", "inventory", "--json", "out")
				var out inventoryOutput
				if err := json.Unmarshal(f.out.Bytes(), &out); err != nil || len(out.Profiles) != 1 {
					t.Fatalf("%v:\n%s", err, f.out)
				}
				return out.Profiles[0]
			}
			p := read()
			if len(p.OtherDifferences) != 0 || len(p.MCPServers) != 1 || p.MCPServers[0].Config != cfgUnchecked || !slices.Equal(p.Notes, []string{notLoggedIn}) {
				t.Errorf("--json: %+v", p)
			}

			f.write(filepath.Join(dir, ".claude.json"), `{"oauthAccount": {"emailAddress": "o@example.com"}, "mcpServers": {"mine": {"command": "x"}}}`, 0o600)
			if p := read(); len(p.OtherDifferences) == 0 || len(p.MCPServers) != 3 {
				t.Errorf("logged in, it is not checked: %+v", p)
			}
		})
	}
}

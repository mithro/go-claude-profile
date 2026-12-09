package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// inventoryFixture makes three profiles: work, checked against the config
// lean (made from ~/base, which gives plugins, MCP servers, skill links
// and an allow list of claude.ai connectors); personal, with no config;
// and bare, with nothing in it.
func inventoryFixture(t *testing.T) *fixture {
	t.Helper()
	f := newFixture(t)
	base := filepath.Join(f.home, "base")
	f.write(filepath.Join(base, "settings.json"), `{"enabledPlugins": {"sp@mkt": true, "dis@mkt": true, "gone@mkt": true, "quiet@mkt": false}}`, 0o644)
	f.write(filepath.Join(base, ".claude.json"), `{"mcpServers": {"srv": {"command": "srv"}, "srv2": {"command": "srv2"}, "srv3": {"command": "srv3"}}}`, 0o644)
	f.write(filepath.Join(base, "skills", "linked", "SKILL.md"), "x", 0o644)
	f.write(filepath.Join(base, "skills", "linked2", "SKILL.md"), "x", 0o644)
	// A hidden entry holds no skill: not a row, though the config links it.
	f.write(filepath.Join(base, "skills", ".trash", "old", "SKILL.md"), "x", 0o644)
	f.config(`{"configs": {"lean": {"from": "~/base", "claude_ai": {"connectors": ["Gmail", "Drive"]}}},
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
		"sp":    {"work": "✓ 1.6.0", "personal": "✓ 1.5.0", "bare": ""},
		"dis":   {"work": "✗ 2.0", "personal": "", "bare": ""},
		"gone":  {"work": "✗", "personal": "", "bare": ""},
		"extra": {"work": "+ 0.1", "personal": "", "bare": ""},
		"idle":  {"work": "- 3", "personal": "", "bare": ""},
		"quiet": {"work": "-", "personal": "", "bare": ""},
		// MCP servers.
		"srv":  {"work": "✓ stdio", "personal": "", "bare": ""},
		"srv2": {"work": "✗ http", "personal": "", "bare": ""},
		"srv3": {"work": "✗", "personal": "", "bare": ""},
		"mine": {"work": "+ stdio", "personal": "", "bare": ""},
		// claude.ai connectors.
		"Gmail": {"work": "✓", "personal": "", "bare": ""},
		"Drive": {"work": "✗ denied", "personal": "- denied", "bare": ""},
		"Slack": {"work": "+", "personal": "", "bare": ""},
		// Skills.
		"linked":  {"work": "✓ link", "personal": "", "bare": ""},
		"linked2": {"work": "✗", "personal": "", "bare": ""},
		"own":     {"work": "+ dir", "personal": "", "bare": ""},
		"mine2":   {"work": "", "personal": "✓ dir", "bare": ""},
		"syncy":   {"work": "✓ dir", "personal": "✓ dir", "bare": ""},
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
	if strings.Contains(out, ".trash") || strings.Contains(out, "old") {
		t.Errorf("a hidden entry's skill is a row:\n%s", out)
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
		at("\nSkills\n  user scope\n"), at("\n    linked "), at("\n  claude.ai synced\n"), at("\n    syncy "), at("\nTotals\n"), at("\n✓ ")}
	if !slices.IsSorted(order) {
		t.Errorf("groups out of order %v:\n%s", order, out)
	}
	// The totals of each profile, under its column.
	for mark, row := range map[string]map[string]string{
		"✓": {"work": "5", "personal": "3", "bare": "0"},
		"✗": {"work": "6", "personal": "0", "bare": "0"},
		"+": {"work": "4", "personal": "0", "bare": "0"},
		"-": {"work": "2", "personal": "1", "bare": "0"},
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
		if got, want := keys(p), []string{"account", "config", "connectors", "mcp_servers", "notes", "plugins", "profile", "skills"}; !slices.Equal(got, want) {
			t.Errorf("profile keys %v, want %v", got, want)
		}
		var name string
		json.Unmarshal(p["profile"], &name)
		byName[name] = p
	}
	// Every list is there, and a list, for a profile with nothing.
	for _, key := range []string{"plugins", "mcp_servers", "connectors", "skills", "notes"} {
		if string(byName["bare"][key]) != "[]" {
			t.Errorf("bare's %s: %s", key, byName["bare"][key])
		}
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
		"plugins":     {"sp@mkt": "match", "dis@mkt": "differs", "gone@mkt": "missing", "extra@mkt": "extra", "idle@other": "extra", "quiet@mkt": "match"},
		"mcp_servers": {"srv": "match", "srv2": "differs", "srv3": "missing", "mine": "extra"},
		"connectors":  {"Gmail": "match", "Drive": "differs", "Slack": "extra"},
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
	f.config(`{"configs": {"gone": {"from": "/nowhere/at/all"}}, "profiles": {"work": {"config": "gone"}}}`)
	if code := f.run("claude-profile", "inventory"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	if !strings.Contains(f.out.String(), "gone (unchecked)") || !strings.Contains(f.out.String(), "✓ dir") {
		t.Errorf("not shown unchecked:\n%s", f.out)
	}
	if !strings.Contains(f.errb.String(), "warning: profile work: config gone cannot be worked out") {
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
	f.config(`{"configs": {"s": {"from": "clean", "links": {"skills": "~/shared-skills"}}}, "profiles": {"work": {"config": "s"}}}`)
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
	if got["one"]["work"] != "✗ dir" || got["two"]["work"] != "✗" {
		t.Errorf("the profile's own skills/:\n%s", f.out)
	}
}

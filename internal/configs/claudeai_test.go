package configs

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/mithro/go-claude-profile/internal/layers"
)

func TestParseMCPList(t *testing.T) {
	out := "Checking MCP server health…\n\n" +
		"claude.ai Claude Docs: https://api.example.com/v1/pages/mcp - ✔ Connected\n" +
		"claude.ai Gmail: https://gmail.example.com/mcp/v1 - ✔ Connected\r\n" +
		"claude.ai lastminute.com: https://lm.example.com/mcp - ! Needs authentication\n" +
		"claude.ai Notes: Work - Home: https://notes.example.com/mcp - ✘ Failed to connect: timed out\n" +
		"plugin:x:y: node /p/server.js - - Not checked (folder not trusted; run `claude` here)\n" +
		"playwright: http://127.0.0.1:1/mcp (HTTP) - ✔ Connected\n" +
		"claude.ai Gmail: https://gmail.example.com/mcp/v1 - ✔ Connected\n"
	got, err := ParseMCPList(out)
	if want := []string{"Claude Docs", "Gmail", "Notes: Work - Home", "lastminute.com"}; err != nil || !slices.Equal(got, want) {
		t.Errorf("ParseMCPList = %q, %v; want %q", got, err, want)
	}

	// Colours and CRLF are taken off.
	coloured := "\x1b[2mChecking MCP server health…\x1b[0m\r\n\r\n\x1b[1mclaude.ai Gmail\x1b[0m: https://g.example.com/mcp - \x1b[32m✔ Connected\x1b[39m\r\n"
	if got, err := ParseMCPList(coloured); err != nil || !slices.Equal(got, []string{"Gmail"}) {
		t.Errorf("coloured: %q, %v", got, err)
	}

	// Servers, and no connector: none, and not nil.
	if got, err := ParseMCPList("Checking MCP server health…\n\nplaywright: http://127.0.0.1:1/mcp (HTTP) - ✔ Connected\n"); err != nil || got == nil || len(got) != 0 {
		t.Errorf("no connector: %q, %v", got, err)
	}
	if got, err := ParseMCPList("No MCP servers configured. Use `claude mcp add` to add a server.\n"); err != nil || got == nil || len(got) != 0 {
		t.Errorf("no servers: %q, %v", got, err)
	}

	// An answer that cannot be read is no answer: it denies nothing by
	// mistake.
	for name, out := range map[string]string{
		"empty":       "",
		"header only": "Checking MCP server health…\n\n",
		"disabled": "Checking MCP server health…\n\nclaude.ai connectors are disabled because ANTHROPIC_API_KEY or another auth source is set\n" +
			"playwright: http://127.0.0.1:1/mcp (HTTP) - ✔ Connected\n",
		"a connector line of another shape": "Checking MCP server health…\n\nclaude.ai Gmail (https://g.example.com/mcp) Connected\n",
		"lines of another shape":            "Checking MCP server health…\n\n* Gmail [connected]\n* playwright [connected]\n",
	} {
		if got, err := ParseMCPList(out); err == nil {
			t.Errorf("%s: %q and no error", name, got)
		}
	}
}

func TestSeenAndDeniedConnectors(t *testing.T) {
	home := newHome(t)
	path := filepath.Join(home, ".claude.json")
	write(t, path, `{"claudeAiMcpEverConnected": ["claude.ai Gmail", "claude.ai Claude Docs", "other", 5, "claude.ai Gmail"]}`)
	seen, err := SeenConnectors(path)
	if err != nil || !slices.Equal(seen, []string{"Claude Docs", "Gmail"}) {
		t.Errorf("SeenConnectors = %q, %v", seen, err)
	}
	if seen, err := SeenConnectors(filepath.Join(home, "absent.json")); err != nil || seen != nil {
		t.Errorf("no file: %q, %v", seen, err)
	}
	write(t, path, `[1]`)
	if _, err := SeenConnectors(path); err == nil {
		t.Error("a .claude.json that is not an object: no error")
	}
	settings := object(t, `{"deniedMcpServers": [{"serverName": "claude.ai Gmail"}, {"serverName": "web"}, {"serverUrl": "https://x"}, "x"]}`)
	if got := DeniedConnectors(settings); !slices.Equal(got, []string{"Gmail"}) {
		t.Errorf("DeniedConnectors = %q", got)
	}
}

// claudeAIProfile is a config, w, with the given claude_ai and
// settings.local.json, resolved, and a profile directory with the given
// settings.json and .claude.json ("" for none).
func claudeAIProfile(t *testing.T, claudeAI, configSettings, settings, global string) (*Expected, Dir) {
	t.Helper()
	home := newHome(t)
	files := map[string]string{"config.local.json": `{"configs": {"w": {"claude_ai": ` + claudeAI + `}}}`}
	if configSettings != "" {
		files["configs/w/settings.local.json"] = configSettings
	}
	e := resolve(t, tree(t, home, files), home, "p", "w")
	dir := Dir{Path: filepath.Join(home, ".claude-w"), GlobalJSON: filepath.Join(home, ".claude-w", ".claude.json")}
	mkdir(t, dir.Path)
	if settings != "" {
		write(t, filepath.Join(dir.Path, "settings.json"), settings)
	}
	if global != "" {
		write(t, dir.GlobalJSON, global)
	}
	return e, dir
}

func deniedOf(t *testing.T, e *Expected) string {
	t.Helper()
	return strings.TrimSpace(string(pretty(e.Settings.Values[keyDenied])))
}

func TestResolveSyncedPlugins(t *testing.T) {
	for claudeAI, want := range map[string]any{
		`{"synced_plugins": false}`: false,
		`{"synced_plugins": true}`:  true,
		`{}`:                        nil,
		`{"connectors": []}`:        nil,
	} {
		e, _ := claudeAIProfile(t, claudeAI, "", "", "")
		if got, ok := e.Settings.Values[keySyncedPlugins]; got != want || (want == nil && ok) {
			t.Errorf("%s: syncClaudeAiPlugins = %v (set: %v), want %v", claudeAI, got, ok, want)
		}
	}
}

func TestForProfileDeniesWhatIsNotAllowed(t *testing.T) {
	// Reported: Gmail, Claude Docs. Connected to before: Google Drive.
	// Denied already: Old (no longer reported, as a denied one never is).
	e, dir := claudeAIProfile(t, `{"connectors": ["claude.ai Claude Docs"]}`,
		`{"deniedMcpServers": [{"serverName": "web"}, {"serverName": "claude.ai Gmail"}]}`,
		`{"deniedMcpServers": [{"serverName": "claude.ai Old"}]}`,
		`{"claudeAiMcpEverConnected": ["claude.ai Google Drive"]}`)
	if !e.LimitsConnectors || !slices.Equal(e.ConnectorsAllowed, []string{"Claude Docs"}) {
		t.Fatalf("allowed: %v %q", e.LimitsConnectors, e.ConnectorsAllowed)
	}
	before := deniedOf(t, e)
	got, err := e.ForProfile(dir, []string{"Gmail", "Claude Docs"})
	if err != nil {
		t.Fatal(err)
	}
	want := `[
  {
    "serverName": "web"
  },
  {
    "serverName": "claude.ai Gmail"
  },
  {
    "serverName": "claude.ai Google Drive"
  },
  {
    "serverName": "claude.ai Old"
  }
]`
	if d := deniedOf(t, got); d != want {
		t.Errorf("deniedMcpServers =\n%s\nwant\n%s", d, want)
	}
	if !slices.Equal(got.AccountConnectors, []string{"Claude Docs", "Gmail", "Google Drive"}) || !got.ReportedConnectors {
		t.Errorf("account: %q %v", got.AccountConnectors, got.ReportedConnectors)
	}
	for name, source := range map[string]string{"claude.ai Gmail": "configs/w/settings.local.json", "claude.ai Google Drive": "config w: claude_ai"} {
		drifts := layers.Diff(got.Settings, map[string]any{})
		if !slices.ContainsFunc(drifts, func(d layers.Drift) bool {
			return Equal(d.Want, map[string]any{"serverName": name}) && d.Source == source
		}) {
			t.Errorf("%s is not from %s: %+v", name, source, drifts)
		}
	}
	if deniedOf(t, e) != before {
		t.Error("ForProfile changed the Expected it was given")
	}
}

func TestForProfileWithoutALimit(t *testing.T) {
	e, dir := claudeAIProfile(t, `{"synced_plugins": false}`, "", `{"deniedMcpServers": [{"serverName": "claude.ai Gmail"}]}`, "")
	got, err := e.ForProfile(dir, []string{"Gmail"})
	if err != nil || got != e {
		t.Errorf("ForProfile = %p, %v; want the same Expected", got, err)
	}
}

func TestForProfileNoConnectors(t *testing.T) {
	// connectors: [] allows none; one an earlier list allowed and the
	// profile has no denial for is denied once it is known.
	e, dir := claudeAIProfile(t, `{"connectors": []}`, "", "", "")
	got, err := e.ForProfile(dir, []string{"Gmail"})
	if err != nil {
		t.Fatal(err)
	}
	if d := deniedOf(t, got); !strings.Contains(d, `"claude.ai Gmail"`) {
		t.Errorf("deniedMcpServers = %s", d)
	}
	// Nothing known: nothing to deny, and no key.
	got, err = e.ForProfile(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := got.Settings.Values[keyDenied]; ok || got.ReportedConnectors {
		t.Errorf("nothing known: %v, reported %v", got.Settings.Values[keyDenied], got.ReportedConnectors)
	}
}

func TestForProfileAllowsADeniedOneAgain(t *testing.T) {
	e, dir := claudeAIProfile(t, `{"connectors": ["Gmail"]}`, "",
		`{"deniedMcpServers": [{"serverName": "claude.ai Gmail"}, {"serverName": "claude.ai Drive"}]}`, "")
	got, err := e.ForProfile(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	if d := deniedOf(t, got); strings.Contains(d, "Gmail") || !strings.Contains(d, "claude.ai Drive") {
		t.Errorf("deniedMcpServers = %s", d)
	}
}

func TestApplyAndDiffConnectors(t *testing.T) {
	e, dir := claudeAIProfile(t, `{"connectors": ["Claude Docs"], "synced_plugins": false}`, "", `{}`, "")
	got, err := e.ForProfile(dir, []string{"Claude Docs", "Gmail"})
	if err != nil {
		t.Fatal(err)
	}
	diffs, err := Diff(got, dir)
	if err != nil {
		t.Fatal(err)
	}
	// One difference for the connector, not a second for the entry of
	// deniedMcpServers that would deny it.
	expect(t, diffs,
		Difference{Kind: KindSettings, Key: keySyncedPlugins, What: "missing", Source: "config w: claude_ai", Want: []byte("false\n")},
		Difference{Kind: KindConnector, Key: "Gmail", What: "not allowed by the config, and not denied: a session gets it (new on claude.ai since the last apply?)", Source: "config w: claude_ai"})
	if len(diffs) == 2 && (!diffs[1].Mismatch() || diffs[1].Name() != "claude.ai connector Gmail") {
		t.Errorf("connector difference: mismatch %v, name %q", diffs[1].Mismatch(), diffs[1].Name())
	}
	if _, err := ApplyFiles(got, dir.Path, false); err != nil {
		t.Fatal(err)
	}
	settings := read(t, filepath.Join(dir.Path, "settings.json"))
	if !strings.Contains(settings, `"serverName": "claude.ai Gmail"`) || !strings.Contains(settings, `"syncClaudeAiPlugins": false`) {
		t.Errorf("settings.json:\n%s", settings)
	}
	// Claude Code no longer reports the denied one: it stays denied.
	again, err := e.ForProfile(dir, []string{"Claude Docs"})
	if err != nil {
		t.Fatal(err)
	}
	if diffs, err := Diff(again, dir); err != nil || len(diffs) != 0 {
		t.Errorf("after apply: %s, %v", show(diffs), err)
	}
	// A connector added on claude.ai since.
	again, err = e.ForProfile(dir, []string{"Claude Docs", "Google Drive"})
	if err != nil {
		t.Fatal(err)
	}
	diffs, err = Diff(again, dir)
	if err != nil {
		t.Fatal(err)
	}
	expect(t, diffs,
		Difference{Kind: KindConnector, Key: "Google Drive", What: "not allowed by the config, and not denied: a session gets it (new on claude.ai since the last apply?)", Source: "config w: claude_ai"})
}

// A member that deniedMcpServers lacks for any other reason is reported as
// the set's: one a listed file gives that is no claude.ai connector, one
// for a connector the account is not known to have, and one with more in
// it than the connector's name. A connector that a listed file denies and
// the account has is the connector's one difference, from that file.
func TestDiffOtherDeniedMembersAreStillReported(t *testing.T) {
	denied := func(name string) []byte { return []byte("{\n  \"serverName\": \"" + name + "\"\n}\n") }
	e, dir := claudeAIProfile(t, `{"connectors": ["Claude Docs"]}`,
		`{"deniedMcpServers": [{"serverName": "other"}, {"serverName": "claude.ai Elsewhere"}, {"serverName": "claude.ai Gmail"},
			{"serverName": "claude.ai Slack", "more": true}]}`, `{}`, "")
	got, err := e.ForProfile(dir, []string{"Claude Docs", "Gmail", "Slack"})
	if err != nil {
		t.Fatal(err)
	}
	diffs, err := Diff(got, dir)
	if err != nil {
		t.Fatal(err)
	}
	const file = "configs/w/settings.local.json"
	expect(t, diffs,
		Difference{Kind: KindSettings, Key: keyDenied, What: "lacks a member", Source: file, Want: denied("other")},
		Difference{Kind: KindSettings, Key: keyDenied, What: "lacks a member", Source: file, Want: denied("claude.ai Elsewhere")},
		Difference{Kind: KindSettings, Key: keyDenied, What: "lacks a member", Source: file,
			Want: []byte("{\n  \"more\": true,\n  \"serverName\": \"claude.ai Slack\"\n}\n")},
		Difference{Kind: KindConnector, Key: "Gmail", What: "not allowed by the config, and not denied: a session gets it (new on claude.ai since the last apply?)", Source: file},
		Difference{Kind: KindConnector, Key: "Slack", What: "not allowed by the config, and not denied: a session gets it (new on claude.ai since the last apply?)"})
	if len(diffs) == 5 && diffs[4].Source != "" {
		t.Errorf("the connector Slack is said to be from %q", diffs[4].Source)
	}
	if _, err := ApplyFiles(got, dir.Path, false); err != nil {
		t.Fatal(err)
	}
	if diffs, err := Diff(got, dir); err != nil || len(diffs) != 0 {
		t.Errorf("after apply: %s, %v", show(diffs), err)
	}
}

func TestDiffAllowedConnectorTheAccountLacks(t *testing.T) {
	e, dir := claudeAIProfile(t, `{"connectors": ["Claude Docs", "Gmial"]}`, "", "", "")
	got, err := e.ForProfile(dir, []string{"Claude Docs"})
	if err != nil {
		t.Fatal(err)
	}
	diffs, err := Diff(got, dir)
	if err != nil {
		t.Fatal(err)
	}
	expect(t, diffs, Difference{Kind: KindUnknownConnector, Key: "Gmial", What: "allowed by the config, and the account has no connector by that name"})
	if diffs[0].Mismatch() {
		t.Error("an allowed connector the account lacks is a mismatch")
	}
	// Not said when Claude Code could not be asked.
	got, _ = e.ForProfile(dir, nil)
	if diffs, _ := Diff(got, dir); len(diffs) != 0 {
		t.Errorf("not reported: %s", show(diffs))
	}
}

// The profile's own denials of other servers are kept, in their place; one a
// listed file gives too is not repeated.
func TestForProfileKeepsTheProfilesOtherDenials(t *testing.T) {
	e, dir := claudeAIProfile(t, `{"connectors": []}`,
		`{"deniedMcpServers": [{"serverName": "web"}, {"serverName": "new"}]}`,
		`{"deniedMcpServers": [{"serverName": "claude.ai Gmail"}, {"serverUrl": "https://x.example.com/*"}, {"serverName": "web"}, {"serverName": "tracker"}, "odd"]}`, "")
	got, err := e.ForProfile(dir, []string{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ApplyFiles(got, dir.Path, false); err != nil {
		t.Fatal(err)
	}
	want := `[{"serverName":"claude.ai Gmail"},{"serverUrl":"https://x.example.com/*"},{"serverName":"web"},{"serverName":"tracker"},"odd",{"serverName":"new"}]`
	have := object(t, read(t, filepath.Join(dir.Path, "settings.json")))
	if d, _ := json.Marshal(have[keyDenied]); string(d) != want {
		t.Errorf("deniedMcpServers =\n%s\nwant\n%s", d, want)
	}
	// And so the profile matches once applied.
	again, _ := e.ForProfile(dir, []string{})
	if diffs, err := Diff(again, dir); err != nil || len(diffs) != 0 {
		t.Errorf("after apply: %s, %v", show(diffs), err)
	}
}

// A config's names are compared with the account's without case; the
// denial names a connector as Claude Code does.
func TestForProfileComparesNamesWithoutCase(t *testing.T) {
	e, dir := claudeAIProfile(t, `{"connectors": ["gmail", "google DRIVE", "Nothing"]}`, "",
		`{"deniedMcpServers": [{"serverName": "claude.ai Gmail"}]}`, "")
	got, err := e.ForProfile(dir, []string{"Google Drive", "Claude Docs"})
	if err != nil {
		t.Fatal(err)
	}
	if d := deniedOf(t, got); strings.Contains(d, "Gmail") || strings.Contains(d, "Drive") || !strings.Contains(d, `"claude.ai Claude Docs"`) {
		t.Errorf("deniedMcpServers = %s", d)
	}
	if _, err := ApplyFiles(got, dir.Path, false); err != nil {
		t.Fatal(err)
	}
	diffs, err := Diff(got, dir)
	if err != nil {
		t.Fatal(err)
	}
	// gmail: no longer denied, and not reported (it was denied when asked):
	// noted like Nothing, which matches nothing.
	expect(t, diffs,
		Difference{Kind: KindUnknownConnector, Key: "Nothing", What: "allowed by the config, and the account has no connector by that name"},
		Difference{Kind: KindUnknownConnector, Key: "gmail", What: "allowed by the config, and the account has no connector by that name"})
}

// A file that says there must be no deniedMcpServers and a config whose
// connectors are kept to by that key contradict each other: neither is
// dropped without a word.
func TestForProfileWithDeniedAsNull(t *testing.T) {
	for _, reported := range [][]string{{"Gmail"}, nil} {
		e, dir := claudeAIProfile(t, `{"connectors": []}`, `{"deniedMcpServers": null}`, "", "")
		_, err := e.ForProfile(dir, reported)
		if err == nil {
			t.Fatalf("reported %q: no error", reported)
		}
		for _, want := range []string{"configs/w/settings.local.json", "deniedMcpServers", "null", "config w", "claude_ai"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("the error lacks %q: %v", want, err)
			}
		}
	}
	// With no connectors named, the null is a null as any other.
	e, dir := claudeAIProfile(t, `{"synced_plugins": false}`, `{"deniedMcpServers": null}`, "", "")
	if got, err := e.ForProfile(dir, []string{"Gmail"}); err != nil || got != e {
		t.Errorf("without a limit: %v", err)
	}
}

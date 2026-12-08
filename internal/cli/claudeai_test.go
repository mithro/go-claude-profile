package cli

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const claudeAIConfig = `{"configs": {"work": {"from": "clean", "claude_ai": {"connectors": ["Claude Docs"], "synced_plugins": false}}}}`

// deniedIn is the serverName of each deniedMcpServers entry of a profile's
// settings.json.
func deniedIn(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	list, _ := readJSON(t, filepath.Join(dir, "settings.json"))["deniedMcpServers"].([]any)
	for _, v := range list {
		out = append(out, v.(map[string]any)["serverName"].(string))
	}
	return out
}

// new, after the login, asks Claude Code which connectors the account has,
// in an empty directory of its own and outside the calling session, and
// denies every one the config does not allow.
func TestNewDeniesTheConnectorsTheConfigDoesNotAllow(t *testing.T) {
	f, c, _ := configsFixture(t)
	f.config(claudeAIConfig)
	c.connectors = []string{"Claude Docs", "Gmail", "Google Drive"}
	f.d.Env["CLAUDECODE"] = "1"
	if code := f.run("claude-profile", "new", "work"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	dir := filepath.Join(f.home, ".claude-work")
	if got, want := deniedIn(t, dir), []string{"claude.ai Gmail", "claude.ai Google Drive"}; !slices.Equal(got, want) {
		t.Errorf("deniedMcpServers = %q, want %q", got, want)
	}
	if got := readJSON(t, filepath.Join(dir, "settings.json"))["syncClaudeAiPlugins"]; got != false {
		t.Errorf("syncClaudeAiPlugins = %v", got)
	}
	if i, j := slices.Index(c.calls, "auth login --claudeai"), slices.Index(c.calls, "mcp list"); i < 0 || j < i {
		t.Errorf("mcp list is not run after the login: %q", c.calls)
	}
	j := slices.Index(c.calls, "mcp list")
	if env := c.envs[j]; env["CLAUDE_CONFIG_DIR"] != dir || env["CLAUDECODE"] != "" {
		t.Errorf("mcp list's environment: %v", env)
	}
	if len(c.listDirs) != 1 || !strings.HasPrefix(c.listDirs[0], filepath.Join(f.home, ".claude-tmp")+"/") {
		t.Errorf("mcp list was run in %q", c.listDirs)
	} else if _, err := os.Lstat(c.listDirs[0]); !os.IsNotExist(err) {
		t.Errorf("the directory mcp list was run in is left: %v", err)
	}
	if got, want := f.doctorLines(), "ok    profile work config (work)"; got != want {
		t.Errorf("doctor:\n got %s\nwant %s", got, want)
	}
}

// A connector added on claude.ai since the last apply fails doctor, and
// apply denies it.
func TestDoctorFailsOnANewConnector(t *testing.T) {
	f, c, _ := configsFixture(t)
	f.config(claudeAIConfig)
	c.connectors = []string{"Claude Docs", "Gmail"}
	if code := f.run("claude-profile", "new", "work"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	c.connectors = append(c.connectors, "Google Calendar")
	got := f.doctorLines()
	for _, want := range []string{
		"FAIL  profile work config (work): 2 differences; to mend, run claude-profile apply work",
		"      settings.json deniedMcpServers: differs",
		`+    "serverName": "claude.ai Google Calendar"`,
		"      claude.ai connector Google Calendar: not allowed by the config, and not denied: a session gets it (new on claude.ai since the last apply?)",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("doctor does not say %q:\n%s", want, got)
		}
	}
	if code := f.run("claude-profile", "apply", "work"); code != exitOK {
		t.Fatalf("apply: exit %d: %s", code, f.errb)
	}
	dir := filepath.Join(f.home, ".claude-work")
	if got, want := deniedIn(t, dir), []string{"claude.ai Gmail", "claude.ai Google Calendar"}; !slices.Equal(got, want) {
		t.Errorf("deniedMcpServers = %q, want %q", got, want)
	}
	if got, want := f.doctorLines(), "ok    profile work config (work)"; got != want {
		t.Errorf("doctor after apply:\n got %s\nwant %s", got, want)
	}
	// Allowing one again takes its denial away.
	f.config(`{"configs": {"work": {"from": "clean", "claude_ai": {"connectors": ["Claude Docs", "Gmail"], "synced_plugins": false}}}, "profiles": {"work": {"config": "work", "account": "new@example.com"}}}`)
	if code := f.run("claude-profile", "apply", "work"); code != exitOK {
		t.Fatalf("apply: exit %d: %s", code, f.errb)
	}
	if got, want := deniedIn(t, dir), []string{"claude.ai Google Calendar"}; !slices.Equal(got, want) {
		t.Errorf("deniedMcpServers = %q, want %q", got, want)
	}
}

// When Claude Code cannot be asked, apply denies what is known and fails,
// and doctor notes it.
func TestConnectorsWhenClaudeCannotBeAsked(t *testing.T) {
	f, c, _ := configsFixture(t)
	f.config(claudeAIConfig)
	if code := f.run("claude-profile", "new", "work"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	dir := filepath.Join(f.home, ".claude-work")
	f.write(filepath.Join(dir, ".claude.json"), `{"oauthAccount": {"emailAddress": "new@example.com"}, "claudeAiMcpEverConnected": ["claude.ai Gmail", "claude.ai Claude Docs"]}`, 0o600)
	c.fail["mcp list"] = true
	if code := f.run("claude-profile", "apply", "work"); code != exitFail {
		t.Errorf("apply: exit %d, want %d", code, exitFail)
	}
	if !strings.Contains(f.errb.String(), "FAILED: claude.ai connectors: Claude Code could not be asked which the account has (claude mcp list: exit status 1: the last line of the error)") {
		t.Errorf("apply's output:\n%s", f.errb)
	}
	if got, want := deniedIn(t, dir), []string{"claude.ai Gmail"}; !slices.Equal(got, want) {
		t.Errorf("deniedMcpServers = %q, want %q", got, want)
	}
	f.run("claude-profile", "doctor")
	if !strings.Contains(f.out.String(), "note  profile work: claude.ai connectors: Claude Code could not be asked") ||
		!strings.Contains(f.out.String(), "ok    profile work config (work)") {
		t.Errorf("doctor:\n%s", f.out)
	}
}

// A config that names no connectors does not ask Claude Code for them.
func TestNoConnectorListNoMCPList(t *testing.T) {
	f, c, _ := configsFixture(t)
	f.config(`{"configs": {"work": {"from": "clean", "claude_ai": {"synced_plugins": false}}}}`)
	c.connectors = []string{"Gmail"}
	if code := f.run("claude-profile", "new", "work"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	f.doctorLines()
	if slices.Contains(c.calls, "mcp list") {
		t.Errorf("mcp list was run: %q", c.calls)
	}
	dir := filepath.Join(f.home, ".claude-work")
	if s := readJSON(t, filepath.Join(dir, "settings.json")); s["syncClaudeAiPlugins"] != false || s["deniedMcpServers"] != nil {
		t.Errorf("settings.json: %v", s)
	}
}

// apply --dry-run asks too, and changes nothing.
func TestApplyDryRunShowsTheDenials(t *testing.T) {
	f, c, _ := configsFixture(t)
	f.config(claudeAIConfig)
	if code := f.run("claude-profile", "new", "work"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	c.connectors = []string{"Claude Docs", "Gmail"}
	dir := filepath.Join(f.home, ".claude-work")
	before := readJSON(t, filepath.Join(dir, "settings.json"))
	if code := f.run("claude-profile", "apply", "--dry-run", "work"); code != exitFail {
		t.Errorf("exit %d: %s", code, f.errb)
	}
	if !strings.Contains(f.errb.String(), `+  "deniedMcpServers": [`) {
		t.Errorf("dry run:\n%s", f.errb)
	}
	if after := readJSON(t, filepath.Join(dir, "settings.json")); mustJSON(t, after) != mustJSON(t, before) {
		t.Error("the dry run changed settings.json")
	}
}

package cli

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

const claudeAIConfig = `{"configs": {"work": {"claude_ai": {"connectors": ["Claude Docs"], "synced_plugins": false}}}}`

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
	f.d.Env["CLAUDE_CODE_ENTRYPOINT"] = "cli"
	f.d.Env["ANTHROPIC_API_KEY"] = "sk-example"
	f.d.Env["ANTHROPIC_AUTH_TOKEN"] = "token-example"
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
	if env := c.envs[j]; env["CLAUDE_CONFIG_DIR"] != dir || env["CLAUDECODE"] != "" || env["CLAUDE_CODE_ENTRYPOINT"] != "" ||
		env["ANTHROPIC_API_KEY"] != "" || env["ANTHROPIC_AUTH_TOKEN"] != "" {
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
		"FAIL  profile work config (work): 1 difference; to mend, run claude-profile apply work",
		"      claude.ai connector Google Calendar: not allowed by the config, and not denied: a session gets it (new on claude.ai since the last apply?) (from config work: claude_ai)",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("doctor does not say %q:\n%s", want, got)
		}
	}
	// The one connector is one difference: the entry that would deny it
	// is not a second.
	if strings.Contains(got, "deniedMcpServers") {
		t.Errorf("doctor reports the connector twice:\n%s", got)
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
	f.config(`{"configs": {"work": {"claude_ai": {"connectors": ["Claude Docs", "Gmail"], "synced_plugins": false}}}, "profiles": {"work": {"config": "work", "account": "new@example.com"}}}`)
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
	f.config(`{"configs": {"work": {"claude_ai": {"synced_plugins": false}}}}`)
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

func realPath(t *testing.T, path string) string {
	t.Helper()
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatal(err)
	}
	return real
}

// Whenever Claude Code's answer cannot be had or read, apply denies what it
// knows and fails, and doctor notes it: nothing is taken for "no
// connectors".
func TestConnectorsWhenTheAnswerIsNoAnswer(t *testing.T) {
	disabled := "Checking MCP server health…\n\nclaude.ai connectors are disabled because ANTHROPIC_API_KEY or another auth source is set\n"
	garbled := "Checking MCP server health…\n\n* Gmail [connected]\n"
	for name, tc := range map[string]struct {
		prepare func(f *fixture, c *fakeClaude, dir string)
		why     string
	}{
		"it hangs": {func(f *fixture, c *fakeClaude, dir string) { c.hang = true }, "claude mcp list did not finish within 50ms"},
		"connectors disabled": {func(f *fixture, c *fakeClaude, dir string) { c.listOut = &disabled },
			"Claude Code says: claude.ai connectors are disabled because ANTHROPIC_API_KEY or another auth source is set"},
		"another shape": {func(f *fixture, c *fakeClaude, dir string) { c.listOut = &garbled }, "claude mcp list listed no server, and did not say there is none"},
		".claude.json a link": {func(f *fixture, c *fakeClaude, dir string) {
			shared := filepath.Join(f.home, "shared.json")
			if err := os.Rename(filepath.Join(dir, ".claude.json"), shared); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(shared, filepath.Join(dir, ".claude.json")); err != nil {
				t.Fatal(err)
			}
		}, "not asked: " + "DIR/.claude.json is a link to a file other profiles use, which Claude Code could write to"},
		".credentials.json a link": {func(f *fixture, c *fakeClaude, dir string) {
			f.write(filepath.Join(f.home, "creds.json"), "{}", 0o600)
			if err := os.Symlink(filepath.Join(f.home, "creds.json"), filepath.Join(dir, ".credentials.json")); err != nil {
				t.Fatal(err)
			}
		}, "not asked: DIR/.credentials.json is a link"},
		"trusted by hand": {func(f *fixture, c *fakeClaude, dir string) {
			if err := c.edit(filepath.Join(dir, ".claude.json"), func(v map[string]any) {
				object(object(v, "projects"), realPath(t, f.home))["hasTrustDialogAccepted"] = true
			}); err != nil {
				t.Fatal(err)
			}
		}, "not asked: the profile trusts HOME, which holds the temp directory HOME/.claude-tmp"},
		"trusted by the config": {func(f *fixture, c *fakeClaude, dir string) {
			f.config(`{"tmp_dir": "~/local/tmp", "profiles": {"work": {"config": "work"}}, "configs": {"work": {"trusted_folders": ["~/local"],
				"claude_ai": {"connectors": ["Claude Docs"], "synced_plugins": false}}}}`)
		}, "not asked: the profile trusts HOME/local, which holds the temp directory HOME/local/tmp"},
	} {
		t.Run(name, func(t *testing.T) {
			f, c, _ := configsFixture(t)
			f.config(claudeAIConfig)
			c.connectors = []string{"Claude Docs", "Gmail"}
			if code := f.run("claude-profile", "new", "work"); code != exitOK {
				t.Fatalf("exit %d: %s", code, f.errb)
			}
			dir := filepath.Join(f.home, ".claude-work")
			defer func(old time.Duration) { connectorsTimeout = old }(connectorsTimeout)
			connectorsTimeout = 50 * time.Millisecond
			tc.prepare(f, c, dir)
			c.calls = nil
			why := strings.NewReplacer("DIR", dir, "HOME", realPath(t, f.home)).Replace(tc.why)
			if code := f.run("claude-profile", "apply", "work"); code != exitFail || !strings.Contains(f.errb.String(), "FAILED: claude.ai connectors: Claude Code could not be asked which the account has ("+why) {
				t.Errorf("apply: exit %d:\n%s", code, f.errb)
			}
			if got, want := deniedIn(t, dir), []string{"claude.ai Gmail"}; !slices.Equal(got, want) {
				t.Errorf("deniedMcpServers = %q, want %q", got, want)
			}
			f.run("claude-profile", "doctor")
			if !strings.Contains(f.out.String(), "note  profile work: claude.ai connectors: Claude Code could not be asked which the account has ("+why) {
				t.Errorf("doctor:\n%s", f.out)
			}
			if strings.HasPrefix(tc.why, "not asked") && slices.Contains(c.calls, "mcp list") {
				t.Errorf("mcp list was run: %q", c.calls)
			}
		})
	}
}

// The real RunIn stops the program when its deadline passes, and runs it in
// the directory it is given.
func TestOSRunInStopsAtTheDeadline(t *testing.T) {
	sleep, err := exec.LookPath("sleep")
	if err != nil {
		t.Skip("no sleep")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	if err := OSDeps().RunIn(ctx, t.TempDir(), []string{sleep, "30"}, nil, io.Discard, io.Discard); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v", err)
	}
	if took := time.Since(start); took > 10*time.Second {
		t.Errorf("took %v", took)
	}
	dir := t.TempDir()
	var out strings.Builder
	if err := OSDeps().RunIn(context.Background(), dir, []string{"/bin/sh", "-c", "pwd"}, nil, &out, io.Discard); err != nil || strings.TrimSpace(out.String()) != dir {
		t.Errorf("pwd: %q, %v", out.String(), err)
	}
}

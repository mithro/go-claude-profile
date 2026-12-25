package cli

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
)

// fakeClaude stands in for Claude Code's login, plugin and mcp commands.
// It writes what the real one (2.1.337) was found to write: see "Plugins"
// in the configs design document.
type fakeClaude struct {
	f *fixture
	// markets maps what `plugin marketplace add` is given to the
	// marketplace's name.
	markets map[string]string
	// fail maps the start of a command line (after "claude ") to make it
	// fail.
	fail map[string]bool
	// account is the one auth login logs in as, whatever it is asked:
	// new@example.com when it is "".
	account string
	// logoutKeeps makes auth logout exit 0 and leave the login as it is.
	logoutKeeps bool
	// calls are the command lines, without the program; envs their
	// environments; stdins what each was given on stdin.
	mu     sync.Mutex
	calls  []string
	envs   []map[string]string
	stdins []string
	// connectors are the claude.ai connectors of the account: mcp list
	// prints those settings.json does not deny, as the real one does.
	// listDirs are the directories it was run in.
	connectors []string
	listDirs   []string
	// hang makes mcp list wait until it is stopped; listOut, when set, is
	// what it prints instead.
	hang    bool
	listOut *string
}

func (c *fakeClaude) edit(path string, change func(map[string]any)) error {
	v := map[string]any{}
	if data, err := os.ReadFile(path); err == nil {
		if err := json.Unmarshal(data, &v); err != nil {
			return err
		}
	}
	change(v)
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

func object(v map[string]any, key string) map[string]any {
	m, _ := v[key].(map[string]any)
	if m == nil {
		m = map[string]any{}
		v[key] = m
	}
	return m
}

func (c *fakeClaude) run(argv, env []string, stdin io.Reader, stdout, stderr io.Writer) error {
	if filepath.Base(argv[0]) != "claude" {
		return nil // systemctl and the like
	}
	args := argv[1:]
	line := strings.Join(args, " ")
	e := envOf(env)
	in := ""
	if stdin != nil {
		data, _ := io.ReadAll(stdin)
		in = string(data)
	}
	// The picker's loaders run programs too, from goroutines of their own.
	c.mu.Lock()
	c.calls, c.envs, c.stdins = append(c.calls, line), append(c.envs, e), append(c.stdins, in)
	c.mu.Unlock()
	for prefix := range c.fail {
		if strings.HasPrefix(line, prefix) {
			io.WriteString(stderr, "some detail\nthe last line of the error\n")
			return errors.New("exit status 1")
		}
	}
	dir := e["CLAUDE_CONFIG_DIR"]
	if dir == "" {
		return errors.New("the fake claude was run without CLAUDE_CONFIG_DIR")
	}
	settings, global := filepath.Join(dir, "settings.json"), filepath.Join(dir, ".claude.json")
	switch {
	case strings.HasPrefix(line, "auth login"):
		return c.edit(global, func(v map[string]any) {
			v["oauthAccount"] = map[string]any{"emailAddress": cmp.Or(c.account, "new@example.com")}
		})
	case line == "auth logout":
		if c.logoutKeeps {
			return nil
		}
		return c.edit(global, func(v map[string]any) { delete(v, "oauthAccount") })
	case strings.HasPrefix(line, "mcp add-json --scope user ") && len(args) == 6 && args[5] == "-":
		// The real one refuses stdin inside a session.
		if e["CLAUDECODE"] != "" {
			return errors.New("stdin refused inside a session")
		}
		var def any
		if err := json.Unmarshal([]byte(in), &def); err != nil {
			return err
		}
		return c.edit(global, func(v map[string]any) { object(v, "mcpServers")[args[4]] = def })
	case line == "mcp list":
		var s struct {
			Denied []struct {
				ServerName string `json:"serverName"`
			} `json:"deniedMcpServers"`
		}
		if data, err := os.ReadFile(settings); err == nil {
			json.Unmarshal(data, &s)
		}
		io.WriteString(stdout, "Checking MCP server health…\n\n")
		for _, name := range c.connectors {
			if !slices.ContainsFunc(s.Denied, func(d struct {
				ServerName string `json:"serverName"`
			}) bool {
				return d.ServerName == "claude.ai "+name
			}) {
				fmt.Fprintf(stdout, "claude.ai %s: https://mcp.example.com/%d - ✔ Connected\n", name, len(name))
			}
		}
		io.WriteString(stdout, "local: srv --port 1 - ✔ Connected\n")
		return nil
	case strings.HasPrefix(line, "mcp remove --scope user ") && len(args) == 5:
		return c.edit(global, func(v map[string]any) { delete(object(v, "mcpServers"), args[4]) })
	case strings.HasPrefix(line, "plugin marketplace add ") && len(args) == 4:
		name, ok := c.markets[args[3]]
		if !ok {
			return errors.New("no such marketplace source")
		}
		source := map[string]any{"source": "github", "repo": args[3]}
		if err := c.edit(filepath.Join(dir, "plugins", "known_marketplaces.json"), func(v map[string]any) {
			v[name] = map[string]any{"source": source, "installLocation": filepath.Join(dir, "plugins", "marketplaces", name)}
		}); err != nil {
			return err
		}
		return c.edit(settings, func(v map[string]any) {
			if m := object(v, "extraKnownMarketplaces"); m[name] == nil {
				m[name] = map[string]any{"source": source}
			}
		})
	case strings.HasPrefix(line, "plugin install ") && len(args) == 5 && args[3] == "--scope" && args[4] == "user":
		id := args[2]
		_, market, _ := strings.Cut(id, "@")
		known := map[string]any{}
		if data, err := os.ReadFile(filepath.Join(dir, "plugins", "known_marketplaces.json")); err == nil {
			json.Unmarshal(data, &known)
		}
		// The plugin directory needs no marketplace added, as in the real
		// one.
		if known[market] == nil && market != "anthropic-plugin-directory" {
			io.WriteString(stderr, "not found in marketplace\n")
			return errors.New("exit status 1")
		}
		if err := c.edit(filepath.Join(dir, "plugins", "installed_plugins.json"), func(v map[string]any) {
			v["version"] = 2
			object(v, "plugins")[id] = []any{map[string]any{"scope": "user"}}
		}); err != nil {
			return err
		}
		return c.edit(settings, func(v map[string]any) { object(v, "enabledPlugins")[id] = true })
	case strings.HasPrefix(line, "plugin uninstall ") && len(args) == 6 && args[3] == "--scope" && args[4] == "user" && args[5] == "--keep-data":
		id := args[2]
		// Only the user-scope install goes: one for a project stays.
		if err := c.edit(filepath.Join(dir, "plugins", "installed_plugins.json"), func(v map[string]any) {
			plugins := object(v, "plugins")
			entries, _ := plugins[id].([]any)
			var rest []any
			for _, entry := range entries {
				if m, _ := entry.(map[string]any); m["scope"] != "user" {
					rest = append(rest, entry)
				}
			}
			if len(rest) == 0 {
				delete(plugins, id)
			} else {
				plugins[id] = rest
			}
		}); err != nil {
			return err
		}
		return c.edit(settings, func(v map[string]any) { delete(object(v, "enabledPlugins"), id) })
	}
	return errors.New("the fake claude does not know: " + line)
}

const baseSettingsJSON = `{
  "model": "opus",
  "statusLine": {"type": "command", "command": "~/.claude/bin/statusline.py"},
  "cleanupPeriodDays": 1095,
  "enabledPlugins": {"review@official": true, "notes@mine": true, "data@synced": true, "off@official": false},
  "extraKnownMarketplaces": {"mine": {"source": {"source": "github", "repo": "me/plugins"}}}
}`

// configsFixture has the default profile as a base worth copying: settings,
// CLAUDE.md, a skill and an agent, two MCP servers (one holding a token),
// and plugins from a marketplace its settings list and one only its
// plugins/known_marketplaces.json knows.
func configsFixture(t *testing.T) (*fixture, *fakeClaude, string) {
	t.Helper()
	f := newFixture(t)
	def := f.profile("default", "me@example.com")
	f.write(filepath.Join(def, "settings.json"), baseSettingsJSON, 0o644)
	f.write(filepath.Join(def, "CLAUDE.md"), "# Global instructions\n\nBe brief.\n", 0o644)
	f.write(filepath.Join(def, "skills", "tidy", "SKILL.md"), "tidy", 0o644)
	f.write(filepath.Join(def, "agents", "helper.md"), "helper", 0o644)
	f.write(filepath.Join(def, ".credentials.json"), `{"secret": true}`, 0o600)
	f.write(filepath.Join(def, "plugins", "known_marketplaces.json"),
		`{"official": {"source": {"source": "github", "repo": "anthropics/official"}}, "mine": {"source": {"source": "github", "repo": "me/plugins"}}}`, 0o644)
	f.write(filepath.Join(f.home, ".claude.json"),
		`{"oauthAccount": {"emailAddress": "me@example.com"}, "mcpServers": {"tracker": {"type": "http", "url": "https://example.com/mcp", "headers": {"Authorization": "Bearer sekrit-token"}}, "local": {"command": "srv", "args": ["--port", 1]}}}`, 0o644)
	// The installed version from the link: the picker's loaders run no
	// claude --version beside what the test runs and reads.
	f.nativeClaude("2.1.339")
	c := &fakeClaude{f: f, markets: map[string]string{"anthropics/official": "official", "me/plugins": "mine"}, fail: map[string]bool{}}
	f.d.Run = c.run
	f.d.RunIn = func(ctx context.Context, dir string, argv, env []string, stdout, stderr io.Writer) error {
		c.listDirs = append(c.listDirs, dir)
		if c.hang {
			<-ctx.Done()
			return ctx.Err()
		}
		if c.listOut != nil {
			_, err := io.WriteString(stdout, *c.listOut)
			return err
		}
		if entries, err := os.ReadDir(dir); err != nil || len(entries) > 0 {
			return fmt.Errorf("not run in an empty directory: %v %v", entries, err)
		}
		return c.run(argv, env, nil, stdout, stderr)
	}
	return f, c, def
}

func readJSON(t *testing.T, path string) map[string]any {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var v map[string]any
	if err := json.Unmarshal(data, &v); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	return v
}

func (f *fixture) recordedConfig(name string) string {
	f.t.Helper()
	data, err := os.ReadFile(filepath.Join(f.home, ".config", "claude-profile", "config.local.json"))
	if err != nil {
		return ""
	}
	var cfg struct {
		Profiles map[string]struct {
			Config string `json:"config"`
		} `json:"profiles"`
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		f.t.Fatal(err)
	}
	return cfg.Profiles[name].Config
}

// doctorLines are doctor's lines about configs (the fixture has no systemd,
// so other checks fail and the exit status says nothing here).
func (f *fixture) doctorLines(args ...string) string {
	f.t.Helper()
	f.run("claude-profile", append([]string{"doctor"}, args...)...)
	var out []string
	keep := false
	for _, l := range strings.Split(f.out.String(), "\n") {
		switch {
		case strings.Contains(l, " config (") || strings.HasPrefix(l, "note  profile") && strings.Contains(l, "MCP server"):
			keep = true
		case !strings.HasPrefix(l, "      "):
			keep = false
		}
		if keep {
			out = append(out, l)
		}
	}
	return strings.Join(out, "\n")
}

// A new profile gets the default profile's config, its own copy of the
// settings, and passes doctor straight away; nothing of the default
// profile's is changed.
func TestNewGivesTheDefaultConfig(t *testing.T) {
	f, c, def := configsFixture(t)
	before := f.desktop()
	if code := f.run("claude-profile", "new", "fresh"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	dir := filepath.Join(f.home, ".claude-fresh")
	got := readJSON(t, filepath.Join(dir, "settings.json"))
	want := readJSON(t, filepath.Join(def, "settings.json"))
	// The marketplace the base's settings did not list is listed now.
	want["extraKnownMarketplaces"].(map[string]any)["official"] = map[string]any{"source": map[string]any{"source": "github", "repo": "anthropics/official"}}
	if g, w := mustJSON(t, got), mustJSON(t, want); g != w {
		t.Errorf("settings.json:\n got %s\nwant %s", g, w)
	}
	if fi, err := os.Lstat(filepath.Join(dir, "settings.json")); err != nil || !fi.Mode().IsRegular() {
		t.Errorf("settings.json is not the profile's own file: %v %v", fi, err)
	}
	md, err := os.ReadFile(filepath.Join(dir, "CLAUDE.md"))
	if fi, lerr := os.Lstat(filepath.Join(dir, "CLAUDE.md")); err != nil || lerr != nil || !fi.Mode().IsRegular() || string(md) != "# Global instructions\n\nBe brief.\n" {
		t.Errorf("CLAUDE.md: %q %v %v", md, err, lerr)
	}
	for link, target := range map[string]string{"skills/tidy": filepath.Join(def, "skills", "tidy"), "agents/helper.md": filepath.Join(def, "agents", "helper.md")} {
		if got, err := os.Readlink(filepath.Join(dir, link)); err != nil || got != target {
			t.Errorf("%s -> %q, %v; want %s", link, got, err, target)
		}
	}
	for _, not := range []string{".credentials.json", "projects"} {
		if _, err := os.Lstat(filepath.Join(dir, not)); !os.IsNotExist(err) {
			t.Errorf("%s was taken from the base: %v", not, err)
		}
	}
	global := readJSON(t, filepath.Join(dir, ".claude.json"))
	if g, w := mustJSON(t, global["mcpServers"]), mustJSON(t, readJSON(t, filepath.Join(f.home, ".claude.json"))["mcpServers"]); g != w {
		t.Errorf("mcpServers:\n got %s\nwant %s", g, w)
	}
	// The login first, then the servers, then each marketplace before its
	// plugins; the synced plugin and the one switched off are not installed.
	wantCalls := []string{
		"auth login --claudeai",
		"mcp add-json --scope user local -",
		"mcp add-json --scope user tracker -",
		"plugin marketplace add me/plugins",
		"plugin install notes@mine --scope user",
		"plugin marketplace add anthropics/official",
		"plugin install review@official --scope user",
	}
	if !slices.Equal(c.calls, wantCalls) {
		t.Errorf("claude was run as:\n %s\nwant:\n %s", strings.Join(c.calls, "\n "), strings.Join(wantCalls, "\n "))
	}
	// A server's definition goes on stdin, and is printed nowhere.
	for _, where := range []string{strings.Join(c.calls, "\n"), f.errb.String(), f.out.String()} {
		if strings.Contains(where, "sekrit-token") {
			t.Errorf("the token is shown: %s", where)
		}
	}
	if !strings.Contains(strings.Join(c.stdins, "\n"), "sekrit-token") {
		t.Errorf("the definition was not given on stdin: %q", c.stdins)
	}
	if got := f.recordedConfig("fresh"); got != "default" {
		t.Errorf("profiles.fresh.config = %q", got)
	}
	if !strings.Contains(f.errb.String(), "data@synced") {
		t.Errorf("nothing says the synced plugin was left out: %s", f.errb)
	}
	if after := f.desktop(); !maps.Equal(before, after) {
		t.Errorf("the default profile changed")
	}
	if got, want := f.doctorLines(), "ok    profile fresh config (default)"; got != want {
		t.Errorf("doctor:\n got %s\nwant %s", got, want)
	}
	if after := f.desktop(); !maps.Equal(before, after) {
		t.Errorf("doctor changed the default profile")
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	data, err := json.MarshalIndent(v, "", " ")
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// Claude Code's own commands are run for the new profile, and not as part
// of the session new is run from.
func TestConfigCommandsRunOutsideTheSession(t *testing.T) {
	f, c, _ := configsFixture(t)
	f.d.Env["CLAUDECODE"] = "1"
	f.d.Env["CLAUDE_CODE_ENTRYPOINT"] = "cli"
	f.d.Env["CLAUDE_CONFIG_DIR"] = filepath.Join(f.home, ".claude")
	if code := f.run("claude-profile", "new", "fresh"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	for i, e := range c.envs {
		if e["CLAUDE_CONFIG_DIR"] != filepath.Join(f.home, ".claude-fresh") {
			t.Errorf("%s: CLAUDE_CONFIG_DIR=%s", c.calls[i], e["CLAUDE_CONFIG_DIR"])
		}
		if i > 0 && (e["CLAUDECODE"] != "" || e["CLAUDE_CODE_ENTRYPOINT"] != "") {
			t.Errorf("%s: run with the session's variables: %v", c.calls[i], e)
		}
	}
}

func TestNewWithTheCleanConfig(t *testing.T) {
	f, c, _ := configsFixture(t)
	if code := f.run("claude-profile", "new", "--config", "clean", "bare"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	dir := filepath.Join(f.home, ".claude-bare")
	if g, w := mustJSON(t, readJSON(t, filepath.Join(dir, "settings.json"))), mustJSON(t, map[string]any{"statusLine": map[string]any{"type": "command", "command": "~/.claude/bin/statusline.py"}}); g != w {
		t.Errorf("settings.json = %s, want only the status line", g)
	}
	entries, _ := os.ReadDir(dir)
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	if want := []string{".claude.json", "settings.json"}; !slices.Equal(names, want) {
		t.Errorf("the clean profile holds %q, want %q", names, want)
	}
	if !slices.Equal(c.calls, []string{"auth login --claudeai"}) {
		t.Errorf("claude was run as %q", c.calls)
	}
	if got := f.recordedConfig("bare"); got != "clean" {
		t.Errorf("profiles.bare.config = %q", got)
	}
	if got, want := f.doctorLines(), "ok    profile bare config (clean)"; got != want {
		t.Errorf("doctor: %s", got)
	}
}

func TestNewWithAConfigFromTheConfig(t *testing.T) {
	f, c, _ := configsFixture(t)
	f.config(`{"configs": {"review": {"from": "clean", "settings": {"model": "sonnet"}, "plugins": ["review@official"]}}}`)
	if code := f.run("claude-profile", "new", "--config", "review", "rev"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	got := readJSON(t, filepath.Join(f.home, ".claude-rev", "settings.json"))
	if got["model"] != "sonnet" || mustJSON(t, got["enabledPlugins"]) != mustJSON(t, map[string]any{"review@official": true}) {
		t.Errorf("settings.json = %s", mustJSON(t, got))
	}
	if want := []string{"auth login --claudeai", "plugin marketplace add anthropics/official", "plugin install review@official --scope user"}; !slices.Equal(c.calls, want) {
		t.Errorf("claude was run as %q", c.calls)
	}
	if got, want := f.doctorLines(), "ok    profile rev config (review)"; got != want {
		t.Errorf("doctor: %s", got)
	}
}

// A config that cannot be worked out stops new before anything is made.
func TestNewWithAConfigThatCannotBeUsed(t *testing.T) {
	for name, tc := range map[string]struct {
		file, use, want string
		exit            int
	}{
		"unknown":         {`{}`, "nope", `no config named "nope" (configs: default, clean)`, exitUsage},
		"base is missing": {`{"configs": {"gone": {"from": "/nowhere/at/all"}}}`, "gone", "/nowhere/at/all", exitFail},
	} {
		t.Run(name, func(t *testing.T) {
			f, c, _ := configsFixture(t)
			f.config(tc.file)
			code := f.run("claude-profile", "new", "--config", tc.use, "fresh")
			if code != tc.exit || !strings.Contains(f.errb.String(), tc.want) {
				t.Errorf("exit %d, want %d; stderr %s", code, tc.exit, f.errb)
			}
			if _, err := os.Lstat(filepath.Join(f.home, ".claude-fresh")); !os.IsNotExist(err) || len(c.calls) != 0 {
				t.Errorf("something was made or run: %v, %q", err, c.calls)
			}
		})
	}
}

// A login that fails leaves nothing of the config behind.
func TestNewLoginFailsAfterTheConfigsFiles(t *testing.T) {
	f, c, _ := configsFixture(t)
	before := f.desktop()
	c.fail["auth login"] = true
	if code := f.run("claude-profile", "new", "fresh"); code != exitFail {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	if _, err := os.Lstat(filepath.Join(f.home, ".claude-fresh")); !os.IsNotExist(err) {
		t.Errorf("the profile directory is left behind: %v (%s)", err, f.errb)
	}
	if f.recordedConfig("fresh") != "" || !maps.Equal(before, f.desktop()) {
		t.Errorf("a config was recorded, or the default profile changed")
	}
}

// A plugin that cannot be installed is said so, the rest carries on, the
// config is recorded, and doctor and apply take it from there.
func TestNewWithAPluginThatFails(t *testing.T) {
	f, c, _ := configsFixture(t)
	c.fail["plugin install notes@mine"] = true
	if code := f.run("claude-profile", "new", "fresh"); code != exitFail {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	for _, want := range []string{"FAILED: plugin notes@mine: installed: exit status 1: the last line of the error", "claude-profile apply fresh"} {
		if !strings.Contains(f.errb.String(), want) {
			t.Errorf("stderr lacks %q:\n%s", want, f.errb)
		}
	}
	if !slices.Contains(c.calls, "plugin install review@official --scope user") {
		t.Errorf("the other plugin was not installed: %q", c.calls)
	}
	if got := f.recordedConfig("fresh"); got != "default" {
		t.Errorf("profiles.fresh.config = %q", got)
	}
	got := f.doctorLines()
	if !strings.HasPrefix(got, "FAIL  profile fresh config (default): 1 difference; to mend, run claude-profile apply fresh") ||
		!strings.Contains(got, "\n      plugin notes@mine: switched on, and not installed") {
		t.Errorf("doctor:\n%s", got)
	}
	// Mended, apply finishes the job with the one step that was left.
	delete(c.fail, "plugin install notes@mine")
	c.calls = nil
	if code := f.run("claude-profile", "apply", "fresh"); code != exitOK {
		t.Fatalf("apply: exit %d: %s", code, f.errb)
	}
	if want := []string{"plugin install notes@mine --scope user"}; !slices.Equal(c.calls, want) {
		t.Errorf("apply ran %q, want %q", c.calls, want)
	}
	if got, want := f.doctorLines(), "ok    profile fresh config (default)"; got != want {
		t.Errorf("doctor after apply: %s", got)
	}
}

// A marketplace that cannot be added fails its plugins without trying them.
func TestNewWithAMarketplaceThatFails(t *testing.T) {
	f, c, _ := configsFixture(t)
	c.fail["plugin marketplace add me/plugins"] = true
	if code := f.run("claude-profile", "new", "fresh"); code != exitFail {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	if slices.Contains(c.calls, "plugin install notes@mine --scope user") {
		t.Errorf("the plugin was tried without its marketplace: %q", c.calls)
	}
	if !strings.Contains(f.errb.String(), "plugin notes@mine: not installed, its marketplace could not be added") {
		t.Errorf("stderr: %s", f.errb)
	}
}

// doctor shows a short diff, and only the counts of a long one.
func TestDoctorShowsHowAProfileDiffers(t *testing.T) {
	f, _, def := configsFixture(t)
	if code := f.run("claude-profile", "new", "fresh"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	dir := filepath.Join(f.home, ".claude-fresh")
	// The profile changes its model; the base gets a long new CLAUDE.md;
	// a server is added to the profile only.
	settings := readJSON(t, filepath.Join(dir, "settings.json"))
	settings["model"] = "sonnet"
	f.write(filepath.Join(dir, "settings.json"), mustJSON(t, settings), 0o644)
	f.write(filepath.Join(def, "CLAUDE.md"), strings.Repeat("a new line\n", 30), 0o644)
	global := readJSON(t, filepath.Join(dir, ".claude.json"))
	global["mcpServers"].(map[string]any)["mine-only"] = map[string]any{"command": "x"}
	f.write(filepath.Join(dir, ".claude.json"), mustJSON(t, global), 0o644)

	want := strings.Join([]string{
		"FAIL  profile fresh config (default): 2 differences; to mend, run claude-profile apply fresh (claude-profile apply --dry-run fresh shows what it would do)",
		"      settings.json model: differs",
		`        -"sonnet"`,
		`        +"opus"`,
		"      CLAUDE.md: differs",
		"        3 lines removed, 30 lines added",
		"note  profile fresh: MCP server mine-only is not in the config",
	}, "\n")
	if got := f.doctorLines(); got != want {
		t.Errorf("doctor:\n got:\n%s\nwant:\n%s", got, want)
	}
	if got := f.doctorLines("--configs=warn"); got != strings.Replace(want, "FAIL  ", "warn  ", 1) {
		t.Errorf("doctor --configs=warn:\n%s", got)
	}
	if got := f.doctorLines("--configs=skip"); got != "" {
		t.Errorf("doctor --configs=skip:\n%s", got)
	}
	if code := f.run("claude-profile", "doctor", "--configs=loud"); code != exitUsage {
		t.Errorf("doctor --configs=loud: exit %d", code)
	}
	if code := f.run("claude-profile", "doctor", "extra"); code != exitUsage {
		t.Errorf("doctor extra: exit %d", code)
	}
}

// Whether a difference fails doctor is what --configs decides.
func TestDoctorConfigsDecidesTheExitStatus(t *testing.T) {
	f, _, _ := configsFixture(t)
	if code := f.run("claude-profile", "new", "--config", "clean", "bare"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	count := func(args ...string) int {
		f.run("claude-profile", append([]string{"doctor"}, args...)...)
		return strings.Count(f.out.String(), "FAIL  ")
	}
	base := count()
	f.write(filepath.Join(f.home, ".claude-bare", "settings.json"), `{}`, 0o644)
	if got := count(); got != base+1 {
		t.Errorf("a difference adds %d failed checks, want 1", got-base)
	}
	if got := count("--configs=warn"); got != base {
		t.Errorf("--configs=warn: %d failed checks, want %d", got, base)
	}
	if got := count("--configs=skip"); got != base {
		t.Errorf("--configs=skip: %d failed checks, want %d", got, base)
	}
}

// A plugin the config switches on whose marketplace has no source the
// config knows: new and apply fail on it, saying how to mend it, and
// doctor and inventory report it, without sending the reader to apply.
func TestPluginApplyCannotInstall(t *testing.T) {
	f, c, _ := configsFixture(t)
	f.config(`{"configs": {"c": {"from": "default", "plugins": ["lone@nowhere"]}}}`)
	why := "plugin lone@nowhere: not installed: no source is known for its marketplace nowhere, so apply cannot install it; list nowhere under extraKnownMarketplaces in the config's settings"
	if code := f.run("claude-profile", "new", "--config", "c", "work"); code != exitFail || !strings.Contains(f.errb.String(), why) {
		t.Fatalf("new: exit %d\n%s", code, f.errb)
	}
	for _, call := range c.calls {
		if strings.Contains(call, "nowhere") {
			t.Errorf("claude was asked: %s", call)
		}
	}
	if code := f.run("claude-profile", "apply", "--dry-run", "work"); code != exitFail || strings.Contains(f.out.String(), "nothing to do") ||
		!strings.Contains(f.errb.String(), "cannot be done: "+why) {
		t.Errorf("apply --dry-run: exit %d\n%s%s", code, f.out, f.errb)
	}
	if code := f.run("claude-profile", "apply", "work"); code != exitFail || strings.Contains(f.out.String(), "nothing to do") ||
		!strings.Contains(f.errb.String(), "FAILED: "+why) {
		t.Errorf("apply: exit %d\n%s%s", code, f.out, f.errb)
	}
	got := f.doctorLines()
	for _, want := range []string{
		"FAIL  profile work config (c): 1 difference, which apply cannot mend: see below\n",
		"      plugin lone@nowhere: switched on, and not installed: no source is known for its marketplace nowhere",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("doctor lacks %q:\n%s", want, got)
		}
	}
	// With one apply can mend as well, apply is named for that one.
	work := filepath.Join(f.home, ".claude-work")
	f.write(filepath.Join(work, "CLAUDE.md"), "changed\n", 0o644)
	if got := f.doctorLines(); !strings.Contains(got, "FAIL  profile work config (c): 2 differences; to mend, run claude-profile apply work (claude-profile apply --dry-run work shows what it would do), which cannot mend 1 of them: see below\n") {
		t.Errorf("doctor, with a difference apply can mend too:\n%s", got)
	}
	// Once the profile knows the marketplace (added by hand), apply
	// installs the plugin from it.
	f.write(filepath.Join(work, "plugins", "known_marketplaces.json"), `{"nowhere": {"source": {"source": "github", "repo": "o/n"}}, "synced": {}}`, 0o644)
	c.markets["o/n"] = "nowhere"
	if got := f.doctorLines(); !strings.Contains(got, "FAIL  profile work config (c): 2 differences; to mend, run claude-profile apply work (claude-profile apply --dry-run work shows what it would do)\n") {
		t.Errorf("doctor, with the marketplace known to the profile:\n%s", got)
	}
	if code := f.run("claude-profile", "apply", "work"); code != exitOK || !strings.Contains(f.out.String()+f.errb.String(), "plugin lone@nowhere: installed") {
		t.Errorf("apply, with the marketplace known to the profile: exit %d\n%s%s", code, f.out, f.errb)
	}
	// A synced plugin is not installed, even where the profile has an
	// entry named synced.
	for _, call := range c.calls {
		if strings.Contains(call, "@synced") {
			t.Errorf("claude was asked: %s", call)
		}
	}
	f.write(filepath.Join(work, "plugins", "known_marketplaces.json"), `{}`, 0o644)
	f.write(filepath.Join(work, "plugins", "installed_plugins.json"), `{"version": 2, "plugins": {}}`, 0o644)
	if code := f.run("claude-profile", "inventory", "--json", "work"); code != exitOK {
		t.Fatalf("inventory: exit %d\n%s", code, f.errb)
	}
	var inv struct {
		Profiles []struct {
			Plugins []struct{ ID, Config string }
		}
	}
	if err := json.Unmarshal(f.out.Bytes(), &inv); err != nil || len(inv.Profiles) != 1 {
		t.Fatalf("inventory --json: %v\n%s", err, f.out)
	}
	found := false
	for _, p := range inv.Profiles[0].Plugins {
		if p.ID == "lone@nowhere" {
			found = true
			if p.Config != "missing" {
				t.Errorf("inventory --json: lone@nowhere is %q, want missing", p.Config)
			}
		}
	}
	if !found {
		t.Errorf("inventory --json has no lone@nowhere:\n%s", f.out)
	}
	f.run("claude-profile", "inventory", "work")
	if got := cells(t, f.out.String(), "work"); got["lone"]["work"] != "✗ not installed" {
		t.Errorf("inventory: lone is %q, want ✗ not installed\n%s", got["lone"]["work"], f.out)
	}
}

// apply installs a plugin from the plugin directory with no marketplace
// added first: Claude Code resolves that marketplace itself.
func TestApplyInstallsFromThePluginDirectory(t *testing.T) {
	f, c, _ := configsFixture(t)
	f.config(`{"configs": {"c": {"from": "clean", "plugins": ["g@anthropic-plugin-directory"]}}}`)
	if code := f.run("claude-profile", "new", "--config", "c", "work"); code != exitOK {
		t.Fatalf("new: exit %d\n%s", code, f.errb)
	}
	var asked []string
	for _, call := range c.calls {
		if strings.HasPrefix(call, "plugin ") {
			asked = append(asked, call)
		}
	}
	if want := []string{"plugin install g@anthropic-plugin-directory --scope user"}; !slices.Equal(asked, want) {
		t.Errorf("claude was asked %q, want %q", asked, want)
	}
}

func TestDoctorConfigThatCannotBeChecked(t *testing.T) {
	f, _, _ := configsFixture(t)
	f.profile("work", "w@example.com")
	f.config(`{"configs": {"gone": {"from": "/nowhere/at/all"}}, "profiles": {"work": {"config": "gone"}, "ghost": {"config": "clean"}}}`)
	got := f.doctorLines()
	for _, want := range []string{"FAIL  profile ghost config (clean): the profile does not exist", "FAIL  profile work config (gone): config gone: "} {
		if !strings.Contains(got, want) {
			t.Errorf("doctor lacks %q:\n%s", want, got)
		}
	}
}

// apply brings a profile back, keeps what it replaced, and says what it
// did; --dry-run says it and does nothing.
func TestApplyMendsAProfile(t *testing.T) {
	f, c, def := configsFixture(t)
	if code := f.run("claude-profile", "new", "fresh"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	dir := filepath.Join(f.home, ".claude-fresh")
	if code := f.run("claude-profile", "apply", "--dry-run", "fresh"); code != exitOK || !strings.Contains(f.out.String(), "nothing to do") {
		t.Fatalf("dry run on a profile that matches: exit %d, %s%s", code, f.out, f.errb)
	}
	settings := readJSON(t, filepath.Join(dir, "settings.json"))
	settings["model"] = "sonnet"
	drifted := mustJSON(t, settings)
	f.write(filepath.Join(dir, "settings.json"), drifted, 0o644)
	if err := os.Remove(filepath.Join(dir, "skills", "tidy")); err != nil {
		t.Fatal(err)
	}
	// The tracker's definition changed in the base.
	f.write(filepath.Join(f.home, ".claude.json"),
		`{"oauthAccount": {"emailAddress": "me@example.com"}, "mcpServers": {"tracker": {"type": "http", "url": "https://example.com/v2"}, "local": {"command": "srv", "args": ["--port", 1]}}}`, 0o644)

	before := f.tree(dir)
	c.calls = nil
	code := f.run("claude-profile", "apply", "--dry-run", "fresh")
	if code != exitFail || len(c.calls) != 0 || !maps.Equal(before, f.tree(dir)) {
		t.Fatalf("dry run: exit %d, ran %q, changed %v", code, c.calls, !maps.Equal(before, f.tree(dir)))
	}
	for _, want := range []string{"settings.json: replaced", `-  "model": "sonnet"`, `+  "model": "opus"`, "skills/tidy: ", "MCP server tracker: removed, to be added again (would run: claude mcp remove --scope user tracker)", "MCP server tracker: added (would run: claude mcp add-json --scope user tracker -)"} {
		if !strings.Contains(f.errb.String(), want) {
			t.Errorf("the dry run does not say %q:\n%s", want, f.errb)
		}
	}
	if !strings.Contains(f.out.String(), "4 changes (nothing was changed)") {
		t.Errorf("dry run stdout: %s", f.out)
	}

	if code := f.run("claude-profile", "apply", "fresh"); code != exitOK {
		t.Fatalf("apply: exit %d: %s", code, f.errb)
	}
	if !strings.Contains(f.out.String(), "profile fresh now matches config default (4 changes)") {
		t.Errorf("apply stdout: %s", f.out)
	}
	if want := []string{"mcp remove --scope user tracker", "mcp add-json --scope user tracker -"}; !slices.Equal(c.calls, want) {
		t.Errorf("apply ran %q, want %q", c.calls, want)
	}
	if kept, err := os.ReadFile(filepath.Join(dir, "settings.json.before-apply")); err != nil || string(kept) != drifted {
		t.Errorf("the replaced settings.json was not kept: %v", err)
	}
	if got, err := os.Readlink(filepath.Join(dir, "skills", "tidy")); err != nil || got != filepath.Join(def, "skills", "tidy") {
		t.Errorf("skills/tidy: %q %v", got, err)
	}
	if got, want := f.doctorLines(), "ok    profile fresh config (default)"; got != want {
		t.Errorf("doctor after apply: %s", got)
	}
	c.calls = nil
	if code := f.run("claude-profile", "apply", "fresh"); code != exitOK || len(c.calls) != 0 || !strings.Contains(f.out.String(), "nothing to do") {
		t.Errorf("a second apply: exit %d, ran %q, %s", code, c.calls, f.out)
	}
}

// apply --config gives a profile made before configs one, and records it.
func TestApplyGivesAnOldProfileAConfig(t *testing.T) {
	f, _, _ := configsFixture(t)
	work := f.profile("work", "w@example.com")
	f.write(filepath.Join(work, "settings.json"), `{"model": "haiku"}`, 0o644)
	if got := f.doctorLines(); got != "" {
		t.Errorf("a profile with no config is checked: %s", got)
	}
	if code := f.run("claude-profile", "apply", "work"); code != exitUsage || !strings.Contains(f.errb.String(), "has no config recorded") {
		t.Errorf("apply with no config: exit %d, %s", code, f.errb)
	}
	// A dry run records nothing.
	if code := f.run("claude-profile", "apply", "--dry-run", "--config", "clean", "work"); code != exitFail || f.recordedConfig("work") != "" {
		t.Errorf("dry run: exit %d, recorded %q", code, f.recordedConfig("work"))
	}
	if code := f.run("claude-profile", "apply", "--config", "clean", "work"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	if got := f.recordedConfig("work"); got != "clean" {
		t.Errorf("profiles.work.config = %q", got)
	}
	if got, want := f.doctorLines(), "ok    profile work config (clean)"; got != want {
		t.Errorf("doctor: %s", got)
	}
}

func TestApplyRefusals(t *testing.T) {
	f, c, _ := configsFixture(t)
	f.profile("work", "w@example.com")
	f.profile("out", "")
	before := f.desktop()
	for name, tc := range map[string]struct {
		args []string
		want string
	}{
		"the reserved profile": {[]string{"--config", "clean", "default"}, "reserved for Claude Desktop"},
		"not logged in":        {[]string{"--config", "clean", "out"}, "is not logged in"},
		"no such profile":      {[]string{"--config", "clean", "nope"}, `no profile named "nope"`},
		"no such config":       {[]string{"--config", "nope", "work"}, `no config named "nope"`},
		"no profile":           {[]string{"--config", "clean"}, "usage:"},
		"two profiles":         {[]string{"work", "out"}, "usage:"},
	} {
		code := f.run("claude-profile", append([]string{"apply"}, tc.args...)...)
		if code != exitUsage || !strings.Contains(f.errb.String(), tc.want) {
			t.Errorf("%s: exit %d, stderr %s", name, code, f.errb)
		}
	}
	if len(c.calls) != 0 || !maps.Equal(before, f.desktop()) || f.recordedConfig("work") != "" {
		t.Errorf("a refused apply did something: %q", c.calls)
	}
}

// A file where a link belongs is never replaced: apply says so and fails.
func TestApplyDoesNotReplaceAFileWhereALinkBelongs(t *testing.T) {
	f, _, _ := configsFixture(t)
	if code := f.run("claude-profile", "new", "fresh"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	path := filepath.Join(f.home, ".claude-fresh", "agents", "helper.md")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	f.write(path, "my own", 0o644)
	if code := f.run("claude-profile", "apply", "fresh"); code != exitFail || !strings.Contains(f.errb.String(), "agents/helper.md") {
		t.Errorf("exit %d, stderr %s", code, f.errb)
	}
	if data, _ := os.ReadFile(path); string(data) != "my own" {
		t.Errorf("the file was replaced: %q", data)
	}
}

// The picker offers default, clean, then the config's configs by name.
func TestPickerConfigs(t *testing.T) {
	f, _, _ := configsFixture(t)
	f.config(`{"configs": {"zeta": {"from": "~/base", "exact": true, "trusted_folders": ["~/local"]}, "alpha": {"from": "default", "settings": {"model": "x", "theme": "y"}, "plugins": ["a@b"]},
		"beta": {"from": "clean", "claude_ai": {"connectors": ["Gmail"], "synced_plugins": false}}, "gamma": {"from": "clean", "claude_ai": {"connectors": []}}}}`)
	w, err := load(f.d)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, s := range pickerConfigs(w) {
		got = append(got, s.Name+": "+s.About)
	}
	want := []string{
		"default: your usual: what ~/.claude has",
		"clean: nothing but the status line",
		"alpha: from default, with 2 settings, 1 plugin",
		"beta: from clean, with 1 claude.ai connector, no synced plugins",
		"gamma: from clean, with no claude.ai connectors",
		"zeta: from ~/base, with 1 trusted folder, exact",
	}
	if !slices.Equal(got, want) {
		t.Errorf("got  %q\nwant %q", got, want)
	}
}

// show names the profile's config; the JSON key is always there.
func TestShowNamesTheConfig(t *testing.T) {
	f, _, _ := configsFixture(t)
	f.profile("old", "o@example.com")
	if code := f.run("claude-profile", "new", "--config", "clean", "bare"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	for name, want := range map[string]string{"bare": "clean", "old": ""} {
		if code := f.run("claude-profile", "show", "--json", name); code != exitOK {
			t.Fatalf("show %s: exit %d: %s", name, code, f.errb)
		}
		var out map[string]any
		if err := json.Unmarshal(f.out.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		if got, ok := out["config"]; !ok || got != want {
			t.Errorf("show --json %s: config = %v (present %v), want %q", name, got, ok, want)
		}
	}
	f.run("claude-profile", "show", "bare")
	if !strings.Contains(f.out.String(), "config           clean\n") {
		t.Errorf("show bare:\n%s", f.out)
	}
	f.run("claude-profile", "show", "old")
	if !strings.Contains(f.out.String(), "config           (none)\n") {
		t.Errorf("show old:\n%s", f.out)
	}
}

// A profile made by hand may share a directory with the base through a
// link. Nothing is made, replaced or removed through it: the base is as it
// was, and apply and doctor say what is in the way.
func TestApplyWritesNothingThroughALinkedDirectory(t *testing.T) {
	f, c, def := configsFixture(t)
	// The base has what apply would otherwise "mend": a link that leads
	// nowhere, and a relative link.
	if err := os.Symlink("/nowhere/at/all", filepath.Join(def, "skills", "stale")); err != nil {
		t.Fatal(err)
	}
	f.write(filepath.Join(def, "commands", "real.md"), "real", 0o644)
	if err := os.Symlink("real.md", filepath.Join(def, "commands", "c.md")); err != nil {
		t.Fatal(err)
	}
	work := f.profile("work", "w@example.com")
	for _, sub := range []string{"skills", "commands"} {
		if err := os.Symlink(filepath.Join(def, sub), filepath.Join(work, sub)); err != nil {
			t.Fatal(err)
		}
	}
	before := f.desktop()
	for _, args := range [][]string{{"apply", "--dry-run", "--config", "default", "work"}, {"apply", "--config", "default", "work"}, {"apply", "work"}} {
		code := f.run("claude-profile", args...)
		if after := f.desktop(); !maps.Equal(before, after) {
			t.Fatalf("%v changed the default profile:\nbefore %q\n after %q", args, before, after)
		}
		if code != exitFail || !strings.Contains(f.errb.String(), "skills/tidy") || !strings.Contains(f.errb.String(), "commands/c.md") {
			t.Errorf("%v: exit %d, stderr %s", args, code, f.errb)
		}
	}
	got := f.doctorLines()
	if !strings.Contains(got, "skills/tidy: skills is not a directory of the profile's own, so no link can be put in it") {
		t.Errorf("doctor:\n%s", got)
	}
	if after := f.desktop(); !maps.Equal(before, after) {
		t.Errorf("doctor changed the default profile")
	}
	_ = c
}

// A config whose own link holds a link the base gives is refused: the inner
// one would be made in the base.
func TestAConfigWithALinkInsideALinkIsRefused(t *testing.T) {
	f, c, _ := configsFixture(t)
	f.config(`{"configs": {"shared": {"from": "default", "links": {"skills": "~/.claude/skills"}}}}`)
	before := f.desktop()
	code := f.run("claude-profile", "new", "--config", "shared", "fresh")
	if code != exitFail || !strings.Contains(f.errb.String(), "the link skills/tidy is inside the link skills") {
		t.Errorf("exit %d, stderr %s", code, f.errb)
	}
	if _, err := os.Lstat(filepath.Join(f.home, ".claude-fresh")); !os.IsNotExist(err) || len(c.calls) != 0 || !maps.Equal(before, f.desktop()) {
		t.Errorf("something was made, run or changed: %v %q", err, c.calls)
	}
}

// Text from files (a CLAUDE.md, a plugin's ID, what claude prints) reaches
// the terminal without its escape sequences.
func TestConfigOutputHasNoEscapes(t *testing.T) {
	f, c, def := configsFixture(t)
	if code := f.run("claude-profile", "new", "fresh"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	f.write(filepath.Join(def, "CLAUDE.md"), "# Global \x1b[31minstructions\n", 0o644)
	settings := readJSON(t, filepath.Join(def, "settings.json"))
	settings["enabledPlugins"].(map[string]any)["evil\x1b[31m@mine"] = true
	settings["model"] = "o\x1b[2Jpus"
	f.write(filepath.Join(def, "settings.json"), mustJSON(t, settings), 0o644)
	c.fail["plugin install evil"] = true
	path := filepath.Join(f.home, ".claude-fresh", "agents", "helper.md")
	os.Remove(path)
	f.write(path, "in the way", 0o644)
	for _, args := range [][]string{{"doctor"}, {"apply", "--dry-run", "fresh"}, {"apply", "fresh"}} {
		f.run("claude-profile", args...)
		if all := f.out.String() + f.errb.String(); strings.Contains(all, "\x1b") {
			t.Errorf("%v prints an escape character:\n%q", args, all)
		} else if !strings.Contains(all, "evil") && !strings.Contains(all, "instructions") {
			t.Errorf("%v says nothing of what differs:\n%s", args, all)
		}
	}
}

// doctor and apply agree: what one calls a match, the other leaves alone.
func TestDoctorAndApplyAgree(t *testing.T) {
	for name, tc := range map[string]struct{ base, profile string }{
		"empty plugin objects":  {`{"statusLine": {"type": "command", "command": "x"}}`, `{"statusLine": {"type": "command", "command": "x"}, "enabledPlugins": {}, "extraKnownMarketplaces": {}}`},
		"numbers written anew":  {`{"statusLine": {"n": 1.0, "m": 1e2}}`, `{"statusLine": {"n": 1, "m": 100}}`},
		"key order and spacing": {`{"statusLine": {"a": 1, "b": [1, 2]}}`, "{\"statusLine\":{\"b\":[1,2],\"a\":1}}"},
	} {
		t.Run(name, func(t *testing.T) {
			f, _, def := configsFixture(t)
			f.write(filepath.Join(def, "settings.json"), tc.base, 0o644)
			work := f.profile("work", "w@example.com")
			f.write(filepath.Join(work, "settings.json"), tc.profile, 0o644)
			f.config(`{"profiles": {"work": {"config": "clean"}}}`)
			if got, want := f.doctorLines(), "ok    profile work config (clean)"; got != want {
				t.Errorf("doctor: %s", got)
			}
			if code := f.run("claude-profile", "apply", "--dry-run", "work"); code != exitOK {
				t.Errorf("apply --dry-run: exit %d: %s%s", code, f.out, f.errb)
			}
			if code := f.run("claude-profile", "apply", "work"); code != exitOK {
				t.Errorf("apply: exit %d", code)
			}
			if data, _ := os.ReadFile(filepath.Join(work, "settings.json")); string(data) != tc.profile {
				t.Errorf("apply rewrote a file that matched: %s", data)
			}
		})
	}
}

// The file apply keeps is the one that was there before it ran, even when
// one of Claude Code's commands then writes something more and the file is
// put right a second time. A settings.json only its owner can read stays so.
func TestApplyKeepsTheOriginalFile(t *testing.T) {
	f, c, _ := configsFixture(t)
	work := f.profile("work", "w@example.com")
	const original = `{"mine": "the original"}`
	f.write(filepath.Join(work, "settings.json"), original, 0o600)
	inner := c.run
	f.d.Run = func(argv, env []string, stdin io.Reader, stdout, stderr io.Writer) error {
		err := inner(argv, env, stdin, stdout, stderr)
		if len(argv) > 2 && argv[1] == "plugin" && argv[2] == "install" {
			c.edit(filepath.Join(work, "settings.json"), func(v map[string]any) { v["addedByClaude"] = true })
		}
		return err
	}
	if code := f.run("claude-profile", "apply", "--config", "default", "work"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	if kept, err := os.ReadFile(filepath.Join(work, "settings.json.before-apply")); err != nil || string(kept) != original {
		t.Errorf("the file kept is %q, %v; want the original", kept, err)
	}
	if got := readJSON(t, filepath.Join(work, "settings.json")); got["addedByClaude"] != nil || got["model"] != "opus" {
		t.Errorf("settings.json was not put right again: %v", got)
	}
	if !strings.Contains(f.errb.String(), "after Claude Code changed it") {
		t.Errorf("nothing says the file was put right again: %s", f.errb)
	}
	if fi, err := os.Stat(filepath.Join(work, "settings.json")); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("settings.json's mode: %v %v, want 0600", fi.Mode().Perm(), err)
	}
	if got, want := f.doctorLines(), "ok    profile work config (default)"; got != want {
		t.Errorf("doctor: %s", got)
	}
}

// A config made from the profile it is given to is refused, and recorded
// by hand it is a failed check that says what to do.
func TestAConfigMadeFromTheProfileItself(t *testing.T) {
	f, c, _ := configsFixture(t)
	work := f.profile("work", "w@example.com")
	f.write(filepath.Join(work, "skills", "mine", "SKILL.md"), "mine", 0o644)
	f.config(`{"configs": {"w": {"from": "work"}}}`)
	before := f.tree(work)
	code := f.run("claude-profile", "apply", "--config", "w", "work")
	if code != exitUsage || !strings.Contains(f.errb.String(), "is made from profile work itself") {
		t.Errorf("exit %d, stderr %s", code, f.errb)
	}
	if !maps.Equal(before, f.tree(work)) || f.recordedConfig("work") != "" || len(c.calls) != 0 {
		t.Errorf("the refused apply did something")
	}
	f.config(`{"configs": {"w": {"from": "work"}}, "profiles": {"work": {"config": "w"}}}`)
	if got := f.doctorLines(); !strings.Contains(got, "FAIL  profile work config (w): the config is made from this profile itself") {
		t.Errorf("doctor: %s", got)
	}
	// Another profile can have it.
	f.profile("other", "o@example.com")
	if code := f.run("claude-profile", "apply", "--config", "w", "other"); code != exitOK {
		t.Errorf("apply to another profile: exit %d: %s", code, f.errb)
	}
}

// A login that ends with nobody logged in leaves the directory, and says
// how to finish; that way then works.
func TestNewWhenTheLoginLogsNobodyIn(t *testing.T) {
	f, c, _ := configsFixture(t)
	inner := c.run
	loggedIn := false
	f.d.Run = func(argv, env []string, stdin io.Reader, stdout, stderr io.Writer) error {
		if len(argv) > 2 && argv[1] == "auth" && !loggedIn {
			c.calls = append(c.calls, "auth login (nobody)")
			return nil
		}
		return inner(argv, env, stdin, stdout, stderr)
	}
	code := f.run("claude-profile", "new", "fresh")
	dir := filepath.Join(f.home, ".claude-fresh")
	want := "profile fresh is still not logged in after the login; " + dir + " is left as it is: log it in with CLAUDE_CONFIG_DIR=" + dir +
		" claude auth login, then finish its config with claude-profile apply --config default fresh\n"
	if code != exitFail || !strings.HasSuffix(f.errb.String(), want) {
		t.Fatalf("exit %d, stderr %q", code, f.errb)
	}
	// The files were written before the login.
	if _, err := os.Stat(filepath.Join(dir, "settings.json")); err != nil {
		t.Errorf("settings.json: %v", err)
	}
	// What the message says: the login, then apply.
	f.write(filepath.Join(dir, ".claude.json"), `{"oauthAccount": {"emailAddress": "new@example.com"}}`, 0o600)
	if code := f.run("claude-profile", "apply", "--config", "default", "fresh"); code != exitOK {
		t.Fatalf("apply: exit %d: %s", code, f.errb)
	}
	if got, want := f.doctorLines(), "ok    profile fresh config (default)"; got != want {
		t.Errorf("doctor: %s", got)
	}
}

// The files and links are there before the login runs.
func TestNewWritesTheFilesBeforeTheLogin(t *testing.T) {
	f, c, _ := configsFixture(t)
	inner := c.run
	var atLogin []string
	f.d.Run = func(argv, env []string, stdin io.Reader, stdout, stderr io.Writer) error {
		if len(argv) > 2 && argv[1] == "auth" {
			for _, name := range []string{"settings.json", "CLAUDE.md", "skills/tidy"} {
				if _, err := os.Lstat(filepath.Join(envOf(env)["CLAUDE_CONFIG_DIR"], name)); err == nil {
					atLogin = append(atLogin, name)
				}
			}
		}
		return inner(argv, env, stdin, stdout, stderr)
	}
	if code := f.run("claude-profile", "new", "fresh"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	if want := []string{"settings.json", "CLAUDE.md", "skills/tidy"}; !slices.Equal(atLogin, want) {
		t.Errorf("at the login the profile held %q, want %q", atLogin, want)
	}
}

// What claude prints when an MCP command fails is not repeated: it may
// hold the definition. A .claude.json that is a link is not changed.
func TestMCPFailuresAndSharedFiles(t *testing.T) {
	f, c, _ := configsFixture(t)
	c.fail["mcp add-json --scope user tracker"] = true
	code := f.run("claude-profile", "new", "fresh")
	if code != exitFail || strings.Contains(f.errb.String(), "the last line of the error") || !strings.Contains(f.errb.String(), "FAILED: MCP server tracker: added: exit status 1: run it by hand") {
		t.Errorf("exit %d, stderr %s", code, f.errb)
	}
	if got := f.doctorLines(); !strings.Contains(got, "MCP server tracker: missing") {
		t.Errorf("doctor: %s", got)
	}

	shared := f.profile("shared", "")
	os.Remove(filepath.Join(shared, ".claude.json"))
	if err := os.Symlink(filepath.Join(f.home, ".claude.json"), filepath.Join(shared, ".claude.json")); err != nil {
		t.Fatal(err)
	}
	f.write(filepath.Join(f.home, ".config", "claude-profile", "config.local.json"), `{"configs": {"one": {"from": "fresh"}}}`, 0o644)
	// fresh has the server "local" and not "tracker"; shared reads the
	// default profile's .claude.json through its link.
	global := readJSON(t, filepath.Join(f.home, ".claude-fresh", ".claude.json"))
	global["mcpServers"].(map[string]any)["only-fresh"] = map[string]any{"command": "x"}
	f.write(filepath.Join(f.home, ".claude-fresh", ".claude.json"), mustJSON(t, global), 0o600)
	before := f.desktop()
	c.calls = nil
	code = f.run("claude-profile", "apply", "--config", "one", "shared")
	if code != exitFail || !strings.Contains(f.errb.String(), "MCP server only-fresh: not changed") {
		t.Errorf("exit %d, stderr %s", code, f.errb)
	}
	for _, call := range c.calls {
		if strings.HasPrefix(call, "mcp ") {
			t.Errorf("claude was asked to change the shared file: %s", call)
		}
	}
	if !maps.Equal(before, f.desktop()) {
		t.Errorf("the default profile changed")
	}
}

// --configs=warn does not fail doctor; fail does.
func TestDoctorConfigsModes(t *testing.T) {
	f, _, _ := configsFixture(t)
	work := f.profile("work", "w@example.com")
	f.write(filepath.Join(work, "settings.json"), `{"model": "x"}`, 0o644)
	f.config(`{"profiles": {"work": {"config": "clean"}}}`)
	w, err := load(f.d)
	if err != nil {
		t.Fatal(err)
	}
	for mode, want := range map[string]bool{"fail": true, "warn": false, "skip": false} {
		if got := doctorConfigs(f.d, w, mode); got != want {
			t.Errorf("doctorConfigs(%s) = %v, want %v", mode, got, want)
		}
	}
}

// A profile whose plugins directory is a link to the base's: claude would
// install into the base, so it is not asked to.
func TestApplyInstallsNothingThroughALinkedPluginStore(t *testing.T) {
	for _, linked := range []string{"plugins", "plugins/installed_plugins.json", "plugins/known_marketplaces.json",
		"plugins/marketplaces", "plugins/cache", ".claude.json", ".credentials.json"} {
		t.Run(linked, func(t *testing.T) {
			f, c, def := configsFixture(t)
			work := f.profile("work", "w@example.com")
			target := filepath.Join(def, linked)
			if strings.HasPrefix(linked, "plugins/") && !strings.HasSuffix(linked, ".json") {
				if err := os.MkdirAll(target, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			if linked == ".claude.json" {
				target = filepath.Join(f.home, ".claude.json")
				os.Remove(filepath.Join(work, linked))
			}
			if err := os.MkdirAll(filepath.Dir(filepath.Join(work, linked)), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, filepath.Join(work, linked)); err != nil {
				t.Fatal(err)
			}
			before := f.desktop()
			code := f.run("claude-profile", "apply", "--config", "default", "work")
			if after := f.desktop(); !maps.Equal(before, after) {
				t.Fatalf("the default profile changed:\nbefore %q\n after %q", before, after)
			}
			if code != exitFail || !strings.Contains(f.errb.String(), "plugin notes@mine: not installed") {
				t.Errorf("exit %d, stderr %s", code, f.errb)
			}
			for _, call := range c.calls {
				if strings.HasPrefix(call, "plugin ") || strings.HasPrefix(linked, ".c") {
					t.Errorf("claude was asked: %s", call)
				}
			}
		})
	}
}

// A login that fails after Claude put files of its own in the directory
// leaves the config's files too, and says how to finish.
func TestNewLoginFailsAfterClaudeWroteItsFiles(t *testing.T) {
	f, c, _ := configsFixture(t)
	f.d.Run = func(argv, env []string, stdin io.Reader, stdout, stderr io.Writer) error {
		if len(argv) > 2 && argv[1] == "auth" {
			f.write(filepath.Join(envOf(env)["CLAUDE_CONFIG_DIR"], ".claude.json"), `{}`, 0o600)
			return errors.New("exit status 130")
		}
		return c.run(argv, env, stdin, stdout, stderr)
	}
	code := f.run("claude-profile", "new", "fresh")
	dir := filepath.Join(f.home, ".claude-fresh")
	want := dir + " is left as it is: log it in with CLAUDE_CONFIG_DIR=" + dir + " claude auth login, then finish its config with claude-profile apply --config default fresh)\n"
	if code != exitFail || !strings.HasSuffix(f.errb.String(), want) {
		t.Errorf("exit %d, stderr %q", code, f.errb)
	}
	for _, name := range []string{"settings.json", "CLAUDE.md", "skills/tidy", ".claude.json"} {
		if _, err := os.Lstat(filepath.Join(dir, name)); err != nil {
			t.Errorf("%s is gone: %v", name, err)
		}
	}
}

// A name that would read as an option, or as the "-" that means stdin, is
// never handed to claude.
func TestNamesThatWouldBeOptions(t *testing.T) {
	f, c, _ := configsFixture(t)
	f.write(filepath.Join(f.home, ".claude.json"),
		`{"oauthAccount": {"emailAddress": "me@example.com"}, "mcpServers": {"-": {"command": "a"}, "--scope": {"command": "b"}, "-x": {"command": "c"}, "fine": {"command": "d"}}}`, 0o644)
	code := f.run("claude-profile", "new", "--config", "clean", "bare")
	if code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	f.config(`{"configs": {"s": {"from": "default"}}, "profiles": {"bare": {"config": "clean"}}}`)
	c.calls = nil
	code = f.run("claude-profile", "apply", "--config", "s", "bare")
	var mcp []string
	for _, call := range c.calls {
		if strings.HasPrefix(call, "mcp ") {
			mcp = append(mcp, call)
		}
	}
	if want := []string{"mcp add-json --scope user fine -"}; code != exitFail || !slices.Equal(mcp, want) {
		t.Errorf("exit %d, mcp calls %q, want %q", code, mcp, want)
	}
	for _, name := range []string{`"-"`, `"--scope"`, `"-x"`} {
		if !strings.Contains(f.errb.String(), name+" cannot be given to claude as an argument") {
			t.Errorf("stderr does not refuse %s:\n%s", name, f.errb)
		}
	}
}

// With nothing to write (a clean config and no status line), doctor and
// apply agree that a profile with no settings.json matches.
func TestCleanConfigWithNoStatusLine(t *testing.T) {
	f, _, def := configsFixture(t)
	f.write(filepath.Join(def, "settings.json"), `{"model": "opus"}`, 0o644)
	f.profile("work", "w@example.com")
	f.config(`{"profiles": {"work": {"config": "clean"}}}`)
	if got, want := f.doctorLines(), "ok    profile work config (clean)"; got != want {
		t.Errorf("doctor: %s", got)
	}
	if code := f.run("claude-profile", "apply", "--dry-run", "work"); code != exitOK {
		t.Errorf("apply --dry-run: exit %d: %s%s", code, f.out, f.errb)
	}
}

// A config that cannot be recorded says so, and how to finish.
func TestNewWhenTheConfigCannotBeRecorded(t *testing.T) {
	f, c, _ := configsFixture(t)
	// The config directory cannot be written from the login on.
	cfgDir := filepath.Join(f.home, ".config", "claude-profile")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(cfgDir, 0o755) })
	f.d.Run = func(argv, env []string, stdin io.Reader, stdout, stderr io.Writer) error {
		if len(argv) > 2 && argv[1] == "auth" {
			os.Chmod(cfgDir, 0o500)
		}
		return c.run(argv, env, stdin, stdout, stderr)
	}
	code := f.run("claude-profile", "new", "fresh")
	if code != exitFail || !strings.Contains(f.errb.String(), "could not be recorded") || !strings.Contains(f.errb.String(), "claude-profile apply --config default fresh") {
		t.Errorf("exit %d, stderr %s", code, f.errb)
	}
}

// A profile with no recorded config is reported: the config it matches, or
// the nearest. That is a note, never a failure, and skip leaves it out.
func TestDoctorReportsProfilesWithNoConfig(t *testing.T) {
	f, _, _ := configsFixture(t)
	f.config(`{"configs": {"lean": {"from": "clean", "settings": {"model": "haiku"}}}}`)
	for _, args := range [][]string{
		{"new", "same"},                      // then forgotten: matches default
		{"new", "--config", "clean", "bare"}, // matches clean
		{"new", "--config", "lean", "odd"},   // changed below: matches none
		{"new", "kept"},                      // keeps its record
	} {
		if code := f.run("claude-profile", args...); code != exitOK {
			t.Fatalf("%v: exit %d: %s", args, code, f.errb)
		}
	}
	f.write(filepath.Join(f.home, ".claude-odd", "settings.json"), `{"model": "sonnet", "statusLine": {"type": "command", "command": "other"}}`, 0o644)
	f.config(`{"configs": {"lean": {"from": "clean", "settings": {"model": "haiku"}}}, "profiles": {"kept": {"config": "default"}}}`)
	before := f.desktop()
	lines := func(args ...string) (out []string, code int) {
		code = f.run("claude-profile", append([]string{"doctor"}, args...)...)
		for _, l := range strings.Split(f.out.String(), "\n") {
			if strings.Contains(l, "has no config recorded") {
				out = append(out, l)
			}
		}
		return out, code
	}
	want := []string{
		"note  profile bare has no config recorded, so it is not checked: it matches clean; record that with claude-profile apply --config clean bare",
		"note  profile odd has no config recorded, so it is not checked: it matches none, and is nearest to clean (2 differences); claude-profile apply --dry-run --config clean odd shows them",
		"note  profile same has no config recorded, so it is not checked: it matches default; record that with claude-profile apply --config default same",
	}
	got, _ := lines()
	if !slices.Equal(got, want) {
		t.Errorf("doctor:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if strings.Contains(f.out.String(), "profile kept has no config") {
		t.Errorf("a profile with a recorded config is reported:\n%s", f.out)
	}
	w, err := load(f.d)
	if err != nil {
		t.Fatal(err)
	}
	if doctorConfigs(f.d, w, "fail") {
		t.Errorf("a profile with no config is a failure")
	}
	if got, _ := lines("--configs=warn"); !slices.Equal(got, want) {
		t.Errorf("--configs=warn: %q", got)
	}
	if got, _ := lines("--configs=skip"); len(got) != 0 {
		t.Errorf("--configs=skip: %q", got)
	}
	if !maps.Equal(before, f.desktop()) {
		t.Errorf("the default profile changed")
	}
	// The command it gives records the config and changes nothing.
	if code := f.run("claude-profile", "apply", "--config", "clean", "bare"); code != exitOK || !strings.Contains(f.out.String(), "nothing to do") {
		t.Errorf("apply: exit %d: %s%s", code, f.out, f.errb)
	}
	if got, _ := lines(); len(got) != 2 || strings.Contains(strings.Join(got, ""), "bare") {
		t.Errorf("after apply: %q", got)
	}
}

// The cases with no single command to give: a profile that is not logged
// in, one that matches several configs, one a config is made from, and one
// that cannot be read.
func TestDoctorNoConfigOddCases(t *testing.T) {
	f, _, _ := configsFixture(t)
	f.config(`{"configs": {"fromwork": {"from": "work"}, "gone": {"from": "~/nowhere"}}}`)
	for _, args := range [][]string{{"new", "work"}, {"new", "--config", "fromwork", "child"}, {"new", "broken"}} {
		if code := f.run("claude-profile", args...); code != exitOK {
			t.Fatalf("%v: exit %d: %s", args, code, f.errb)
		}
	}
	f.config(`{"configs": {"fromwork": {"from": "work"}, "gone": {"from": "~/nowhere"}}}`)
	f.profile("out", "")
	f.write(filepath.Join(f.home, ".claude-broken", "settings.json"), `{"model": `, 0o644)
	bad := filepath.Join(f.home, ".claude-broken", "skills")
	os.RemoveAll(bad)
	f.write(bad, "a file where a directory belongs", 0o644)
	f.run("claude-profile", "doctor")
	out := f.out.String()
	pre := "note  profile %s has no config recorded, so it is not checked: "
	for _, want := range []string{
		fmt.Sprintf(pre+"it is not logged in, and can be given one only when it is\n", "out"),
		// work is what fromwork is made from: it is not said to match it.
		fmt.Sprintf(pre+"it matches default; record that with claude-profile apply --config default work\n", "work"),
		fmt.Sprintf(pre+"it matches default and fromwork; record the one it is to keep to with claude-profile apply --config NAME child\n", "child"),
		fmt.Sprintf(pre+"it matches none, and is nearest to ", "broken"),
	} {
		if !strings.Contains(out, want) {
			t.Errorf("doctor does not say %q:\n%s", want, out)
		}
	}
}

func (f *fixture) recordedAccount(name string) string {
	f.t.Helper()
	data, err := os.ReadFile(filepath.Join(f.home, ".config", "claude-profile", "config.local.json"))
	if err != nil {
		return ""
	}
	var cfg struct {
		Profiles map[string]struct {
			Account string `json:"account"`
		} `json:"profiles"`
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		f.t.Fatal(err)
	}
	return cfg.Profiles[name].Account
}

// new without --config gives the profile the config that has its name,
// else the one that has its account's address (--account, else
// profiles.<name>.account), and the default config when there is neither;
// --config wins over both (issue #68).
func TestNewUsesTheConfigNamedAfterTheProfile(t *testing.T) {
	const file = `{"configs": {"fresh": {"from": "clean", "settings": {"model": "opus"}}, "me@example.com": {"from": "clean", "settings": {"model": "haiku"}}}`
	const withAccount = `, "profiles": {"side": {"account": "me@example.com"}}`
	for name, tc := range map[string]struct {
		argv        []string
		config, dir string
		model       any
		profiles    bool // config.json gives side the account me@example.com
	}{
		"the profile's name":               {[]string{"new", "fresh"}, "fresh", ".claude-fresh", "opus", false},
		"an account's address":             {[]string{"new", "me@example.com"}, "me@example.com", ".claude-me@example.com", "haiku", false},
		"no config of the name":            {[]string{"new", "other"}, "default", ".claude-other", "sonnet", false},
		"--config wins":                    {[]string{"new", "--config", "clean", "fresh"}, "clean", ".claude-fresh", nil, false},
		"--config after":                   {[]string{"new", "fresh", "--config", "default"}, "default", ".claude-fresh", "sonnet", false},
		"the account's config":             {[]string{"new", "--account", "me@example.com", "side"}, "me@example.com", ".claude-side", "haiku", false},
		"the account in config.json":       {[]string{"new", "side"}, "me@example.com", ".claude-side", "haiku", true},
		"the profile's name before":        {[]string{"new", "--account", "me@example.com", "fresh"}, "fresh", ".claude-fresh", "opus", false},
		"an account with no config":        {[]string{"new", "--account", "work@example.com", "side"}, "default", ".claude-side", "sonnet", false},
		"--config wins over the account's": {[]string{"new", "--account", "me@example.com", "--config", "default", "side"}, "default", ".claude-side", "sonnet", false},
		// An address and its dashed spelling are one name (the owner, 8
		// December 2026): the config is recorded as config.json spells it.
		"the profile's dashed name":       {[]string{"new", "me-example-com"}, "me@example.com", ".claude-me-example-com", "haiku", false},
		"--config in the dashed spelling": {[]string{"new", "--config", "me-example-com", "side"}, "me@example.com", ".claude-side", "haiku", false},
	} {
		t.Run(name, func(t *testing.T) {
			f, c, def := configsFixture(t)
			// The login goes to the account it is asked for: --account,
			// else the one config.json gives the profile.
			if i := slices.Index(tc.argv, "--account"); i >= 0 {
				c.account = tc.argv[i+1]
			} else if tc.profiles {
				c.account = "me@example.com"
			}
			f.write(filepath.Join(def, "settings.json"), `{"model": "sonnet"}`, 0o644)
			if tc.profiles {
				f.config(file + withAccount + "}")
			} else {
				f.config(file + "}")
			}
			before := f.desktop()
			if code := f.run("claude-profile", tc.argv...); code != exitOK {
				t.Fatalf("exit %d: %s", code, f.errb)
			}
			profileName := strings.TrimPrefix(tc.dir, ".claude-")
			if got := f.recordedConfig(profileName); got != tc.config {
				t.Errorf("profiles.%s.config = %q, want %q", profileName, got, tc.config)
			}
			// The clean config of a base with no status line gives no
			// settings.json at all.
			var got any
			if _, err := os.Stat(filepath.Join(f.home, tc.dir, "settings.json")); err == nil {
				got = readJSON(t, filepath.Join(f.home, tc.dir, "settings.json"))["model"]
			}
			if got != tc.model {
				t.Errorf("model = %v, want %v", got, tc.model)
			}
			if !strings.Contains(f.errb.String(), "Giving profile "+profileName+" the config "+tc.config+":\n") {
				t.Errorf("stderr does not name the config %s:\n%s", tc.config, f.errb)
			}
			if after := f.desktop(); !maps.Equal(before, after) {
				t.Errorf("the default profile changed")
			}
		})
	}
}

// A config's account is the one new logs in with, and is recorded as the
// profile's; --account wins, and then nothing is recorded, as without a
// config's account.
func TestNewLogsInWithTheConfigsAccount(t *testing.T) {
	const file = `{"configs": {"fresh": {"from": "clean", "account": "new@example.com"}, "plain": {"from": "clean"}}}`
	// The account config.json already gives the profile comes before the
	// config's: it is the one doctor will compare the login with.
	const profilesAccountRow = "the profile's own account in config.json wins over the config's"
	for name, tc := range map[string]struct {
		argv            []string
		login, recorded string
	}{
		profilesAccountRow:            {[]string{"new", "fresh"}, "auth login --claudeai --email mine@example.com", "mine@example.com"},
		"the config's account":        {[]string{"new", "fresh"}, "auth login --claudeai --email new@example.com", "new@example.com"},
		"named with --config":         {[]string{"new", "--config", "fresh", "other"}, "auth login --claudeai --email new@example.com", "new@example.com"},
		"--account wins":              {[]string{"new", "--account", "o@example.com", "fresh"}, "auth login --claudeai --email o@example.com", ""},
		"a config with no account":    {[]string{"new", "--config", "plain", "fresh"}, "auth login --claudeai", ""},
		"the default config has none": {[]string{"new", "other"}, "auth login --claudeai", ""},
	} {
		t.Run(name, func(t *testing.T) {
			f, c, _ := configsFixture(t)
			f.config(file)
			if name == profilesAccountRow {
				f.config(`{"configs": {"fresh": {"from": "clean", "account": "new@example.com"}}, "profiles": {"fresh": {"account": "mine@example.com"}}}`)
			}
			f.run("claude-profile", tc.argv...)
			if len(c.calls) == 0 || c.calls[0] != tc.login {
				t.Fatalf("claude was run as %q, want first %q; stderr %s", c.calls, tc.login, f.errb)
			}
			profileName := tc.argv[len(tc.argv)-1]
			if got := f.recordedAccount(profileName); got != tc.recorded {
				t.Errorf("profiles.%s.account = %q, want %q", profileName, got, tc.recorded)
			}
		})
	}
}

// The picker's "+ new profile" under an account's group asks for that
// account (tui's Action.Account, handed to createProfile as it is), as
// --account does: it comes before the config's, and is not recorded.
func TestNewFromThePickersGroupLogsInWithTheGroupsAccount(t *testing.T) {
	f, c, _ := configsFixture(t)
	f.config(`{"configs": {"fresh": {"from": "clean", "account": "new@example.com"}}}`)
	c.account = "group@example.com"
	w, err := load(f.d)
	if err != nil {
		t.Fatal(err)
	}
	if err := createProfile(f.d, w, "fresh", "group@example.com", "fresh"); err != nil {
		t.Fatal(err)
	}
	if want := "auth login --claudeai --email group@example.com"; len(c.calls) == 0 || c.calls[0] != want {
		t.Errorf("claude was run as %q, want first %q", c.calls, want)
	}
	if got := f.recordedAccount("fresh"); got != "" {
		t.Errorf("profiles.fresh.account = %q, want none", got)
	}
}

// The config named after the profile is its config when it is a built-in
// one too: new clean uses clean, where the picker's chooser starts for
// that name. (default cannot be a profile's name.)
func TestNewUsesTheBuiltInConfigNamedAfterTheProfile(t *testing.T) {
	f, _, _ := configsFixture(t)
	if code := f.run("claude-profile", "new", "clean"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	if got := f.recordedConfig("clean"); got != "clean" {
		t.Errorf("profiles.clean.config = %q, want clean", got)
	}
	if want := "Giving profile clean the config clean:"; !strings.Contains(f.errb.String(), want) {
		t.Errorf("stderr lacks %q:\n%s", want, f.errb)
	}
	if _, err := os.Lstat(filepath.Join(f.home, ".claude-clean", "skills")); !os.IsNotExist(err) {
		t.Errorf("the profile has the default config's skills: %v", err)
	}
}

// The account a config names is not something a profile is compared with:
// apply and doctor's config check find no difference in it. What doctor
// compares is the account the profile is logged in as with the one
// recorded for the profile, which new took from the config. (new itself
// refuses a login into another account: login_test.go.)
func TestAConfigsAccountIsNotADifference(t *testing.T) {
	f, _, _ := configsFixture(t)
	// The fake login logs in as new@example.com whatever it is asked.
	f.config(`{"configs": {"fresh": {"from": "clean", "account": "new@example.com"}}}`)
	if code := f.run("claude-profile", "new", "fresh"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	if got := f.recordedAccount("fresh"); got != "new@example.com" {
		t.Errorf("profiles.fresh.account = %q", got)
	}
	// Both accounts changed by hand afterwards: the config's, and the one
	// recorded for the profile.
	f.config(`{"configs": {"fresh": {"from": "clean", "account": "else@example.com"}}, "profiles": {"fresh": {"config": "fresh", "account": "else@example.com"}}}`)
	if code := f.run("claude-profile", "apply", "--dry-run", "fresh"); code != exitOK || !strings.Contains(f.out.String(), "profile fresh matches config fresh: nothing to do") {
		t.Errorf("apply --dry-run: exit %d, %s%s", code, f.out, f.errb)
	}
	f.run("claude-profile", "doctor")
	for _, want := range []string{"FAIL  profile fresh: logged in as new@example.com, expected else@example.com", "ok    profile fresh config (fresh)"} {
		if !strings.Contains(f.out.String(), want) {
			t.Errorf("doctor lacks %q:\n%s", want, f.out)
		}
	}
	// The config's account changed afterwards: still no difference, and
	// the profile's recorded account is not rewritten.
	f.config(`{"configs": {"fresh": {"from": "clean", "account": "third@example.com"}}, "profiles": {"fresh": {"config": "fresh", "account": "new@example.com"}}}`)
	if code := f.run("claude-profile", "apply", "fresh"); code != exitOK {
		t.Errorf("apply: exit %d, %s%s", code, f.out, f.errb)
	}
	if got := f.recordedAccount("fresh"); got != "new@example.com" {
		t.Errorf("after apply profiles.fresh.account = %q", got)
	}
	f.run("claude-profile", "doctor")
	if strings.Contains(f.out.String(), "third@example.com") || strings.Contains(f.out.String(), "FAIL  profile fresh") {
		t.Errorf("doctor:\n%s", f.out)
	}
}

// A profile and a config sharing a name is the normal case: nothing about
// it is refused, by new, by the picker's name check or by config.json.
func TestAProfileAndAConfigMayShareAName(t *testing.T) {
	f, _, _ := configsFixture(t)
	f.profile("work", "w@example.com")
	f.config(`{"configs": {"work": {"from": "clean"}, "fresh": {"from": "work"}}, "profiles": {"work": {"config": "work"}}}`)
	w, err := load(f.d)
	if err != nil {
		t.Fatal(err)
	}
	if err := checkNewProfile(w, "fresh"); err != nil {
		t.Errorf("checkNewProfile(fresh) = %v", err)
	}
	if code := f.run("claude-profile", "new", "fresh"); code != exitOK {
		t.Fatalf("exit %d: %s", code, f.errb)
	}
	if got := f.recordedConfig("fresh"); got != "fresh" {
		t.Errorf("profiles.fresh.config = %q", got)
	}
}

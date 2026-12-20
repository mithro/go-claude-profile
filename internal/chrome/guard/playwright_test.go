package guard

import (
	"bufio"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Ported from the dot-claude nested-chrome plugin's test_guard_playwright.py.

var stealth = []string{"--browser", "chrome", "--executable-path", "/usr/bin/google-chrome"}

const (
	plugin = "mcp__plugin_playwright_playwright__"
	user   = "mcp__playwright-stealth__"
)

var xservers = map[string]string{":99": "/usr/bin/Xvnc :99 -desktop playwright", ":40": "Xephyr :40 -screen 10x10",
	":97": "Xvfb :97", ":0": "/usr/bin/Xwayland :0 -rootless", ":1": "/usr/lib/xorg/Xorg :1"}

type pw struct {
	servers []Server
	p       *Playwright
}

func newPW() *pw {
	w := &pw{}
	w.p = &Playwright{
		Servers:        func() []Server { return w.servers },
		UserServerArgs: func() (map[string][]string, error) { return map[string][]string{"playwright-stealth": stealth}, nil },
		XServer:        func(d string) string { return xservers[d] },
	}
	return w
}

func (w *pw) server(args []string, opened bool, env ...string) {
	e := map[string]string{}
	for i := 0; i < len(env); i += 2 {
		e[env[i]] = env[i+1]
	}
	w.servers = append(w.servers, Server{Args: args, Env: e, Opened: opened})
}

func (w *pw) ask(tool string) bool {
	d, err := w.p.Decide(tool, work)
	if err != nil {
		panic(err)
	}
	return d.Permission == "ask"
}

func TestVirtualDisplaysAllowed(t *testing.T) {
	for _, d := range []string{":99", ":40", ":97", ":40.0"} {
		w := newPW()
		w.server(nil, false, "DISPLAY", d)
		if w.ask(plugin + "browser_navigate") {
			t.Error(d)
		}
	}
}

func TestDesktopOrUnknownDisplayAsks(t *testing.T) {
	for _, d := range []string{":0", ":1", ":0.0", ":55", "otherhost:0", ""} {
		w := newPW()
		w.server(nil, false, "DISPLAY", d)
		if !w.ask(plugin + "browser_navigate") {
			t.Error(d)
		}
	}
}

func TestNoDisplayAtAllAsks(t *testing.T) {
	w := newPW()
	w.server(nil, false)
	if !w.ask(plugin + "browser_navigate") {
		t.Error("allowed")
	}
}

func TestWaylandSocketAsksEvenWithAVirtualDisplay(t *testing.T) {
	w := newPW()
	w.server(nil, false, "DISPLAY", ":99", "WAYLAND_DISPLAY", "wayland-0")
	if !w.ask(plugin + "browser_navigate") {
		t.Error("allowed")
	}
}

func TestWaylandSessionAsks(t *testing.T) {
	w := newPW()
	w.server(nil, false, "DISPLAY", ":99", "XDG_SESSION_TYPE", "wayland")
	if !w.ask(plugin + "browser_navigate") {
		t.Error("allowed")
	}
}

func TestEmptyWaylandVariableIsNoWayland(t *testing.T) {
	w := newPW()
	w.server(nil, false, "DISPLAY", ":99", "WAYLAND_DISPLAY", "", "XDG_SESSION_TYPE", "x11")
	if w.ask(plugin + "browser_navigate") {
		t.Error("asked")
	}
}

func TestHeadlessAllowed(t *testing.T) {
	w := newPW()
	w.server([]string{"--headless"}, false, "DISPLAY", ":0")
	if w.ask(plugin + "browser_navigate") {
		t.Error("asked")
	}
}

func TestAttachingToARunningBrowserAsks(t *testing.T) {
	for _, args := range [][]string{{"--cdp-endpoint", "http://x"}, {"--extension"}, {"--cdp-endpoint=x"},
		{"--headless", "--extension"}, {"--config", "x.json"}, {"--headless", "--config=x.json"}} {
		w := newPW()
		w.server(args, false, "DISPLAY", ":99")
		if !w.ask(plugin + "browser_navigate") {
			t.Error(args)
		}
	}
}

func TestConfirmedBrowserAlreadyOpenDoesNotAskAgain(t *testing.T) {
	w := newPW()
	w.server(nil, true, "DISPLAY", ":0")
	if w.ask(plugin + "browser_navigate") {
		t.Error("asked")
	}
}

func TestEachServerJudgedOnItsOwn(t *testing.T) {
	w := newPW()
	w.server(nil, false, "DISPLAY", ":0")
	w.server(stealth, false, "DISPLAY", ":99")
	if !w.ask(plugin+"browser_navigate") || w.ask(user+"browser_navigate") {
		t.Error("wrong")
	}
}

func TestServerNotFoundAsks(t *testing.T) {
	if !newPW().ask(plugin + "browser_navigate") {
		t.Error("allowed")
	}
}

func TestAnyOfSeveralCandidatesOnTheDesktopAsks(t *testing.T) {
	w := newPW()
	w.server(nil, false, "DISPLAY", ":99")
	w.server(nil, false, "DISPLAY", ":0")
	if !w.ask(plugin + "browser_navigate") {
		t.Error("allowed")
	}
}

func TestClosingNeverAsks(t *testing.T) {
	w := newPW()
	w.server(nil, false, "DISPLAY", ":0")
	if w.ask(plugin + "browser_close") {
		t.Error("asked")
	}
}

func TestPlaywrightThroughRun(t *testing.T) {
	w := newWorld(t)
	w.g.Playwright = newPW().p
	out, err := run(t, w.g, `{"hook_event_name": "PreToolUse", "tool_name": "`+plugin+`browser_navigate"}`)
	if err != nil || !strings.Contains(out, `"permissionDecision":"ask"`) || !strings.Contains(out, "desktop") {
		t.Errorf("%s %v", out, err)
	}
	if out, _ := run(t, w.g, `{"hook_event_name": "PreToolUse", "tool_name": "Bash"}`); out != "" {
		t.Error(out)
	}
}

func TestBrokenClaudeJSONIsAnError(t *testing.T) {
	home := t.TempDir()
	os.WriteFile(filepath.Join(home, ".claude.json"), []byte("{"), 0o600)
	if _, err := UserServerArgs(map[string]string{"HOME": home}); err == nil {
		t.Error("no error")
	}
	os.WriteFile(filepath.Join(home, ".claude.json"), []byte(`{"mcpServers": {"pw": {"args": ["-y", "@playwright/mcp@latest", "--isolated"]}}}`), 0o600)
	got, err := UserServerArgs(map[string]string{"CLAUDE_CONFIG_DIR": home})
	if err != nil || !slices.Equal(got["pw"], []string{"--isolated"}) {
		t.Errorf("%v %v", got, err)
	}
}

// A stand-in server below this test process, read from /proc.
func TestRealProcessTree(t *testing.T) {
	dir := t.TempDir()
	mcp := filepath.Join(dir, "playwright-mcp")
	os.WriteFile(mcp, []byte("#!/bin/sh\necho up\nread x\n"), 0o755)
	cmd := exec.Command(mcp, "--isolated")
	cmd.Env = []string{"DISPLAY=:77", "PATH=/usr/bin:/bin"}
	in, _ := cmd.StdinPipe()
	out, _ := cmd.StdoutPipe()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { in.Close(); cmd.Wait() }()
	bufio.NewReader(out).ReadString('\n')
	p := Proc{Root: "/proc", PPID: os.Getppid()}
	var found []Server
	for _, s := range p.Servers(os.Getpid()) {
		if slices.Equal(s.Args, []string{"--isolated"}) {
			found = append(found, s)
		}
	}
	if len(found) != 1 || found[0].Env["DISPLAY"] != ":77" {
		t.Errorf("%+v", found)
	}
	for _, s := range p.Servers(cmd.Process.Pid) {
		if slices.Equal(s.Args, []string{"--isolated"}) {
			t.Error("a server is not below itself")
		}
	}
}

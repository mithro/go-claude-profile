package guard

import (
	"bufio"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// The user's shared server, as setup registers it: reached at a URL, not
// started by Claude Code.
const shared = "mcp__playwright__"

var sharedArgs = []string{"--headless", "--isolated", "--host", "127.0.0.1", "--port", "26371"}

// work is the directory the test sessions run in.
const work = "/work"

// urlPW is newPW with the user's server "playwright" at URL, what listens
// on port 26271, and a Claude Code that runs in work.
func urlPW(url string, ok bool, listening ...Server) *pw {
	w := newPW()
	w.p.UserServerURLs = func() (map[string]string, error) { return map[string]string{"playwright": url}, nil }
	w.p.Scope = func([]string, string) Scope { return ScopeUser }
	w.p.ProjectDir = work
	w.p.Session = func() (Session, bool) { return Session{Args: []string{"claude", "--resume", "x"}, Cwd: work}, true }
	w.p.Listeners = func(port int) ([]Server, bool) {
		if port != 26271 {
			return nil, false
		}
		return listening, ok
	}
	return w
}

func TestSharedHeadlessServerAllowed(t *testing.T) {
	w := urlPW("http://127.0.0.1:26271/mcp", true, Server{Args: sharedArgs, Env: map[string]string{}})
	if w.ask(shared + "browser_navigate") {
		t.Error("asked")
	}
}

// The case of issue 122: the session still has a plugin's server from
// before the plugin was disabled. The call does not go to it.
func TestSharedServerIsNotJudgedByAPluginsLeftover(t *testing.T) {
	w := urlPW("http://127.0.0.1:26271/mcp", true, Server{Args: sharedArgs, Env: map[string]string{}})
	w.server(nil, false)
	w.server(nil, false, "DISPLAY", ":0")
	if w.ask(shared + "browser_navigate") {
		t.Error("asked")
	}
	if !w.ask(plugin + "browser_navigate") {
		t.Error("the plugin's own tool is still judged by the plugin's server")
	}
}

func TestSharedServerOnAVirtualDisplayAllowed(t *testing.T) {
	w := urlPW("http://localhost:26271/mcp", true, Server{Args: stealth, Env: map[string]string{"DISPLAY": ":97"}})
	if w.ask(shared + "browser_navigate") {
		t.Error("asked")
	}
}

func TestSharedServerOnTheDesktopAsks(t *testing.T) {
	for _, env := range []map[string]string{{"DISPLAY": ":0"}, {}, {"DISPLAY": ":97", "WAYLAND_DISPLAY": "wayland-0"}} {
		w := urlPW("http://127.0.0.1:26271/mcp", true, Server{Args: stealth, Env: env})
		d, _ := w.p.Decide(shared+"browser_navigate", work)
		if d.Permission != "ask" || !strings.Contains(d.Reason, "DISPLAY=") {
			t.Errorf("%v: %+v", env, d)
		}
	}
}

// Another session may have opened the shared server's browser: that it is
// open says nothing about this user having confirmed it.
func TestSharedServerWithABrowserOpenStillAsks(t *testing.T) {
	w := urlPW("http://127.0.0.1:26271/mcp", true, Server{Env: map[string]string{"DISPLAY": ":0"}, Opened: true})
	if !w.ask(shared + "browser_navigate") {
		t.Error("allowed")
	}
}

func TestAnyOfSeveralSharedListenersOnTheDesktopAsks(t *testing.T) {
	w := urlPW("http://127.0.0.1:26271/mcp", true,
		Server{Args: sharedArgs, Env: map[string]string{}}, Server{Env: map[string]string{"DISPLAY": ":0"}})
	if !w.ask(shared + "browser_navigate") {
		t.Error("allowed")
	}
}

func TestSharedServerNotEstablishedAsks(t *testing.T) {
	headless := Server{Args: sharedArgs, Env: map[string]string{}}
	for name, w := range map[string]*pw{
		"nothing found":        urlPW("http://127.0.0.1:26271/mcp", false),
		"found but not sure":   urlPW("http://127.0.0.1:26271/mcp", false, headless),
		"sure of nothing":      urlPW("http://127.0.0.1:26271/mcp", true),
		"another port":         urlPW("http://127.0.0.1:9/mcp", true, headless),
		"another machine":      urlPW("http://192.0.2.7:26271/mcp", true, headless),
		"a name":               urlPW("http://example.com:26271/mcp", true, headless),
		"no port":              urlPW("http://127.0.0.1/mcp", true, headless),
		"not http":             urlPW("ws://127.0.0.1:26271/mcp", true, headless),
		"credentials":          urlPW("http://u@127.0.0.1:26271/mcp", true, headless),
		"not a URL":            urlPW("://", true, headless),
		"127.0.0.1 as a label": urlPW("http://127.0.0.1.example.com:26271/mcp", true, headless),
	} {
		d, err := w.p.Decide(shared+"browser_navigate", work)
		if err != nil || d.Permission != "ask" || !strings.Contains(d.Reason, "desktop") {
			t.Errorf("%s: %+v %v", name, d, err)
		}
	}
	w := urlPW("http://127.0.0.1:26271/mcp", true, headless)
	w.p.Listeners = nil
	if !w.ask(shared + "browser_navigate") {
		t.Error("allowed with nothing to look the port up")
	}
}

func TestSharedServerClosingNeverAsks(t *testing.T) {
	if urlPW("http://127.0.0.1:26271/mcp", false).ask(shared + "browser_close") {
		t.Error("asked")
	}
}

func TestLoopbackPort(t *testing.T) {
	for raw, want := range map[string]int{
		"http://127.0.0.1:26271/mcp": 26271, "https://localhost:1/": 1, "http://[::1]:65535": 65535,
		"http://127.9.9.9:80/x": 80,
		"http://127.0.0.1:0/":   0, "http://127.0.0.1:65536/": 0, "http://[::2]:80/": 0, "http://0.0.0.0:80/": 0,
		"http://LOCALHOST.example:80/": 0, "file:///x": 0, "": 0,
	} {
		got, ok := loopbackPort(raw)
		if got != want || ok != (want != 0) {
			t.Errorf("%q: %d %v", raw, got, ok)
		}
	}
}

// When it cannot be told which server of the name the session has, the
// call may go to the user's URL or to a server below the session: it asks,
// whatever either of them looks like.
func TestSharedServerNotKnownToBeTheSessionsAsks(t *testing.T) {
	headless := Server{Args: sharedArgs, Env: map[string]string{}}
	session := func(args ...string) func() (Session, bool) {
		return func() (Session, bool) { return Session{Args: append([]string{"claude"}, args...), Cwd: work}, true }
	}
	for name, change := range map[string]func(w *pw) string{
		"Claude Code not found": func(w *pw) string {
			w.p.Session = func() (Session, bool) { return Session{}, false }
			return work
		},
		"nothing to find Claude Code with": func(w *pw) string { w.p.Session = nil; return work },
		"Claude Code's directory not known": func(w *pw) string {
			w.p.Session = func() (Session, bool) { return Session{Args: []string{"claude"}}, true }
			return work
		},
		"the call's directory not known":       func(w *pw) string { return "" },
		"the call's directory not a path":      func(w *pw) string { return "work" },
		"the session's directory not known":    func(w *pw) string { w.p.ProjectDir = ""; return work },
		"the session's directory not a path":   func(w *pw) string { w.p.ProjectDir = "work"; return work },
		"--mcp-config":                         func(w *pw) string { w.p.Session = session("--mcp-config", "x.json"); return work },
		"--mcp-config=":                        func(w *pw) string { w.p.Session = session("--mcp-config=x.json"); return work },
		"--strict-mcp-config":                  func(w *pw) string { w.p.Session = session("--strict-mcp-config"); return work },
		"nothing to tell whose the server is":  func(w *pw) string { w.p.Scope = nil; return work },
		"whose the server is cannot be told":   func(w *pw) string { w.p.Scope = func([]string, string) Scope { return ScopeUnknown }; return work },
		"an answer that is none of the scopes": func(w *pw) string { w.p.Scope = func([]string, string) Scope { return Scope(99) }; return work },
	} {
		w := urlPW("http://127.0.0.1:26271/mcp", true, headless)
		// A server below the session that would pass on its own.
		w.server([]string{"--headless"}, true, "DISPLAY", ":99")
		cwd := change(w)
		d, err := w.p.Decide(shared+"browser_navigate", cwd)
		if err != nil || d.Permission != "ask" || !strings.Contains(d.Reason, "could not be told") {
			t.Errorf("%s: %+v %v", name, d, err)
		}
	}
}

// A server that Claude Code starts stands in for the user's: the call goes
// to a process below the session, which is judged as before, and the
// user's headless server at the URL says nothing about it.
func TestSharedServerReplacedByAStartedOneIsJudgedByTheSessionsChildren(t *testing.T) {
	w := urlPW("http://127.0.0.1:26271/mcp", true, Server{Args: sharedArgs, Env: map[string]string{}})
	w.p.ProjectDir = "/project"
	w.p.Scope = func(dirs []string, name string) Scope {
		if !slices.Equal(dirs, []string{"/project", "/call", work}) || name != "playwright" {
			t.Errorf("asked about %v %s", dirs, name)
		}
		return ScopeStarted
	}
	d, err := w.p.Decide(shared+"browser_navigate", "/call")
	if err != nil || d.Permission != "ask" || !strings.Contains(d.Reason, "its server was not found") {
		t.Errorf("nothing below the session: %+v %v", d, err)
	}
	w.server(nil, false, "DISPLAY", ":0")
	d, err = w.p.Decide(shared+"browser_navigate", "/call")
	if err != nil || d.Permission != "ask" || !strings.Contains(d.Reason, "DISPLAY=:0") {
		t.Errorf("a server on the desktop: %+v %v", d, err)
	}
	w.servers = nil
	w.server([]string{"--headless"}, false)
	if d, err := w.p.Decide(shared+"browser_navigate", "/call"); err != nil || d.Permission != "" {
		t.Errorf("a headless server below the session: %+v %v", d, err)
	}
	// The stand-in may not be in use, so the one at the URL must pass too.
	w.p.Listeners = func(int) ([]Server, bool) { return []Server{{Env: map[string]string{"DISPLAY": ":0"}}}, true }
	d, err = w.p.Decide(shared+"browser_navigate", "/call")
	if err != nil || d.Permission != "ask" || !strings.Contains(d.Reason, "DISPLAY=:0") {
		t.Errorf("the server at the URL is on the desktop: %+v %v", d, err)
	}
	w.p.Listeners = func(int) ([]Server, bool) { return nil, false }
	if d, err := w.p.Decide(shared+"browser_navigate", "/call"); err != nil || d.Permission != "ask" {
		t.Errorf("the server at the URL is not found: %+v %v", d, err)
	}
}

// Claude Code writes a server's name into a tool's name with every other
// character than letters, digits, - and _ as _.
func TestSharedServerNameAsInTheToolName(t *testing.T) {
	w := urlPW("http://127.0.0.1:26271/mcp", true, Server{Args: sharedArgs, Env: map[string]string{}})
	w.p.UserServerURLs = func() (map[string]string, error) {
		return map[string]string{"my.playwright srv": "http://127.0.0.1:26271/mcp"}, nil
	}
	var asked string
	w.p.Scope = func(_ []string, name string) Scope { asked = name; return ScopeUser }
	if w.ask("mcp__my_playwright_srv__browser_navigate") || asked != "my.playwright srv" {
		t.Errorf("asked, or about %q", asked)
	}
	if !w.ask("mcp__my_playwright__browser_navigate") {
		t.Error("another name allowed")
	}
}

func TestSharedServerThroughRunUsesTheEventsDirectory(t *testing.T) {
	w := newWorld(t)
	u := urlPW("http://127.0.0.1:26271/mcp", true, Server{Args: sharedArgs, Env: map[string]string{}})
	var asked []string
	u.p.Scope = func(dirs []string, _ string) Scope { asked = dirs; return ScopeUser }
	w.g.Playwright = u.p
	out, err := run(t, w.g, `{"hook_event_name": "PreToolUse", "cwd": "/call", "tool_name": "`+shared+`browser_navigate"}`)
	if err != nil || out != "" || !slices.Equal(asked, []string{work, "/call", work}) {
		t.Errorf("%q %v %v", out, err, asked)
	}
	out, err = run(t, w.g, `{"hook_event_name": "PreToolUse", "tool_name": "`+shared+`browser_navigate"}`)
	if err != nil || !strings.Contains(out, `"permissionDecision":"ask"`) {
		t.Errorf("without a directory: %q %v", out, err)
	}
}

func TestUserServerURLs(t *testing.T) {
	home := t.TempDir()
	os.WriteFile(filepath.Join(home, ".claude.json"), []byte(`{"mcpServers": {
		"playwright": {"type": "http", "url": "http://127.0.0.1:26271/mcp"},
		"pw": {"command": "npx", "args": ["-y", "@playwright/mcp@latest", "--isolated"]},
		"both": {"command": "npx", "args": ["@playwright/mcp"], "url": "http://127.0.0.1:1/"},
		"other": {"command": "x"}},
		"projects": {"/p": {"mcpServers": {"local": {"url": "http://127.0.0.1:2/"}}}}}`), 0o600)
	env := map[string]string{"CLAUDE_CONFIG_DIR": home}
	urls, err := UserServerURLs(env)
	if err != nil || len(urls) != 1 || urls["playwright"] != "http://127.0.0.1:26271/mcp" {
		t.Errorf("%v %v", urls, err)
	}
	args, err := UserServerArgs(env)
	if err != nil || len(args) != 2 || !slices.Equal(args["pw"], []string{"--isolated"}) || args["both"] == nil {
		t.Errorf("%v %v", args, err)
	}
	os.WriteFile(filepath.Join(home, ".claude.json"), []byte("{"), 0o600)
	if _, err := UserServerURLs(env); err == nil {
		t.Error("no error")
	}
	if urls, err := UserServerURLs(map[string]string{"HOME": t.TempDir()}); err != nil || len(urls) != 0 {
		t.Errorf("%v %v", urls, err)
	}
}

func TestServerScope(t *testing.T) {
	home := t.TempDir()
	dir := t.TempDir()
	sub := filepath.Join(dir, "a", "b")
	os.MkdirAll(sub, 0o755)
	other := t.TempDir()
	none := filepath.Join(home, "no-such-file")
	claude := func(projects string) {
		os.WriteFile(filepath.Join(home, ".claude.json"), []byte(`{"mcpServers": {
		"playwright": {"type": "http", "url": "http://127.0.0.1:26271/mcp"},
		"playwright-stealth": {"type": "http", "url": "http://127.0.0.1:26272/mcp"},
		"playwright_stealth": {"type": "http", "url": "http://127.0.0.1:26273/mcp"}},
		"projects": {`+projects+`}}`), 0o600)
	}
	env := map[string]string{"CLAUDE_CONFIG_DIR": home}
	scope := func(name string, dirs ...string) Scope { return ServerScope(env, dirs, none, name) }
	const stdio = `{"mcpServers": {"playwright": {"command": "npx", "args": ["@playwright/mcp@latest"]}}}`
	const remote = `{"mcpServers": {"playwright": {"type": "http", "url": "https://example.com/mcp"}}}`
	const noServers = `{"mcpServers": {}, "allowedTools": []}`

	claude(`"` + dir + `": ` + noServers + `, "` + other + `": {}`)
	if got := scope("playwright", sub, dir); got != ScopeUser {
		t.Errorf("no other server: %v", got)
	}
	if got := scope("playwright"); got != ScopeUnknown {
		t.Errorf("no directories: %v", got)
	}
	if got := scope("playwright", sub, "a/b"); got != ScopeUnknown {
		t.Errorf("a directory that is no path: %v", got)
	}

	// A server for a project directory: started, in it and below it.
	claude(`"` + dir + `": ` + stdio)
	for _, dirs := range [][]string{{dir}, {sub}, {other, sub}, {sub, other}, {dir + "/"}} {
		if got := scope("playwright", dirs...); got != ScopeStarted {
			t.Errorf("a project's server, in %v: %v", dirs, got)
		}
		if got := scope("playwright-stealth", dirs...); got != ScopeUser {
			t.Errorf("another name, in %v: %v", dirs, got)
		}
	}
	// For a directory that is not above the session's: how Claude Code
	// names the session's project is not relied on.
	if got := scope("playwright", other, filepath.Dir(dir)); got != ScopeUnknown {
		t.Errorf("another project's server: %v", got)
	}
	claude(`"` + dir + `/": ` + stdio)
	if got := scope("playwright", sub); got != ScopeStarted {
		t.Errorf("a key with a slash at its end: %v", got)
	}
	// One that Claude Code does not start is at another URL: unknown.
	claude(`"` + dir + `": ` + remote)
	if got := scope("playwright", sub); got != ScopeUnknown {
		t.Errorf("a project's server at a URL: %v", got)
	}
	claude(`"` + dir + `": {"mcpServers": {"playwright": {"command": "npx", "url": "https://example.com/mcp"}}}`)
	if got := scope("playwright", sub); got != ScopeUnknown {
		t.Errorf("a project's server with a command and a URL: %v", got)
	}
	for _, entry := range []string{`{}`, `null`, `{"type": "sse"}`} {
		claude(`"` + dir + `": {"mcpServers": {"playwright": ` + entry + `}}`)
		if got := scope("playwright", sub); got != ScopeUnknown {
			t.Errorf("a project's server that is %s: %v", entry, got)
		}
	}
	// Another project's server whose name only makes the same tool name.
	claude(`"` + other + `": {"mcpServers": {"playwright.stealth": {"command": "npx"}}}`)
	if got := scope("playwright_stealth", sub); got != ScopeUnknown {
		t.Errorf("another project's server, spelled otherwise: %v", got)
	}
	if got := scope("playwright", sub); got != ScopeUser {
		t.Errorf("another project's server of another name: %v", got)
	}
	// A name that makes the same tool name.
	claude(`"` + dir + `": {"mcpServers": {"playwright.stealth": {"command": "npx"}}}`)
	if got := scope("playwright_stealth", sub); got != ScopeStarted {
		t.Errorf("a name spelled otherwise: %v", got)
	}

	// A .mcp.json, in the directory or above it.
	claude("")
	mcpJSON := filepath.Join(dir, "a", ".mcp.json")
	os.WriteFile(mcpJSON, []byte(stdio), 0o600)
	for _, d := range []string{sub, filepath.Dir(sub)} {
		if got := scope("playwright", d); got != ScopeStarted {
			t.Errorf(".mcp.json at or above %s: %v", d, got)
		}
		if got := scope("playwright-stealth", d); got != ScopeUser {
			t.Errorf(".mcp.json, another name, %s: %v", d, got)
		}
	}
	if got := scope("playwright", dir); got != ScopeUser {
		t.Errorf(".mcp.json below: %v", got)
	}
	os.WriteFile(mcpJSON, []byte(remote), 0o600)
	if got := scope("playwright", sub); got != ScopeUnknown {
		t.Errorf(".mcp.json with a server at a URL: %v", got)
	}
	// Started in one place and at a URL in another: unknown.
	claude(`"` + dir + `": ` + stdio)
	if got := scope("playwright", sub); got != ScopeUnknown {
		t.Errorf("two servers in its place, one at a URL: %v", got)
	}
	claude("")
	// One that cannot be understood, or read, makes every name unknown.
	os.WriteFile(mcpJSON, []byte(`{"mcpServers": [`), 0o600)
	if got := scope("playwright-stealth", sub); got != ScopeUnknown {
		t.Errorf("a broken .mcp.json: %v", got)
	}
	os.Remove(mcpJSON)
	os.Mkdir(mcpJSON, 0o755)
	if got := scope("playwright", sub); got != ScopeUnknown {
		t.Errorf("a .mcp.json that is no file: %v", got)
	}
	os.Remove(mcpJSON)
	if got := scope("playwright", sub); got != ScopeUser {
		t.Errorf("after it is gone: %v", got)
	}
	// A directory of the session that is below a file has no .mcp.json.
	file := filepath.Join(dir, "file")
	os.WriteFile(file, nil, 0o600)
	if got := scope("playwright", filepath.Join(file, "x")); got != ScopeUser {
		t.Errorf("a directory below a file: %v", got)
	}

	// Two of the user's own whose names make one tool name, and none.
	os.WriteFile(filepath.Join(home, ".claude.json"), []byte(`{"mcpServers": {
		"my.playwright": {"type": "http", "url": "http://127.0.0.1:26271/mcp"},
		"my_playwright": {"command": "npx", "args": ["@playwright/mcp@latest"]},
		"playwright": {"type": "http", "url": "http://127.0.0.1:26271/mcp"}}}`), 0o600)
	for _, name := range []string{"my.playwright", "my_playwright", "no-such-server"} {
		if got := scope(name, sub); got != ScopeUnknown {
			t.Errorf("%s: %v", name, got)
		}
	}
	if got := scope("playwright", sub); got != ScopeUser {
		t.Errorf("the one beside them: %v", got)
	}
	claude("")

	// What makes the user's own servers not the session's at all.
	managed := filepath.Join(home, "managed-mcp.json")
	os.WriteFile(managed, []byte("{}"), 0o600)
	if got := ServerScope(env, []string{sub}, managed, "playwright"); got != ScopeUnknown {
		t.Errorf("managed servers: %v", got)
	}
	if got := ServerScope(env, []string{sub}, filepath.Join(managed, "below-a-file"), "playwright"); got != ScopeUnknown {
		t.Errorf("a managed file that cannot be looked for: %v", got)
	}
	for _, v := range []string{"HTTP_PROXY", "https_proxy", "ALL_PROXY", "http_proxy", "HTTPS_PROXY", "all_proxy"} {
		e := map[string]string{"CLAUDE_CONFIG_DIR": home, v: "http://proxy:3128"}
		if got := ServerScope(e, []string{sub}, none, "playwright"); got != ScopeUnknown {
			t.Errorf("%s: %v", v, got)
		}
	}
	e := map[string]string{"CLAUDE_CONFIG_DIR": home, "HTTP_PROXY": ""}
	if got := ServerScope(e, []string{sub}, none, "playwright"); got != ScopeUser {
		t.Errorf("an empty proxy variable: %v", got)
	}
	os.WriteFile(filepath.Join(home, ".claude.json"), []byte("{"), 0o600)
	if got := scope("playwright", sub); got != ScopeUnknown {
		t.Errorf("a broken .claude.json: %v", got)
	}
}

// fakeProc is a /proc with listening sockets and the processes that hold
// them.
type fakeProc struct {
	t    *testing.T
	root string
	tcp  []string
	tcp6 []string
}

// netns is the network namespace of the fake /proc's reader and of its
// processes.
const netns = "net:[4026531840]"

func newFakeProc(t *testing.T) *fakeProc {
	f := &fakeProc{t: t, root: t.TempDir()}
	os.MkdirAll(filepath.Join(f.root, "net"), 0o755)
	os.MkdirAll(filepath.Join(f.root, "self", "ns"), 0o755)
	os.Symlink(netns, filepath.Join(f.root, "self", "ns", "net"))
	return f
}

// namespace puts the process in the network namespace ns; "": it cannot
// be read.
func (f *fakeProc) namespace(pid int, ns string) {
	link := filepath.Join(f.root, strconv.Itoa(pid), "ns", "net")
	os.Remove(link)
	if ns != "" {
		os.Symlink(ns, link)
	}
}

// listen adds a socket in state st (0A: listening) on addr, in the form of
// /proc/net/tcp, e.g. 0100007F for 127.0.0.1.
func (f *fakeProc) listen(addr string, port, inode int, st string) {
	line := fmt.Sprintf("   0: %s:%04X 00000000:0000 %s 00000000:00000000 00:00000000 00000000  1000        0 %d 1 0000000000000000 100 0 0 10 0",
		addr, port, st, inode)
	if len(addr) > 8 {
		f.tcp6 = append(f.tcp6, line)
	} else {
		f.tcp = append(f.tcp, line)
	}
	head := "  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode\n"
	os.WriteFile(filepath.Join(f.root, "net", "tcp"), []byte(head+strings.Join(f.tcp, "\n")+"\n"), 0o644)
	os.WriteFile(filepath.Join(f.root, "net", "tcp6"), []byte(head+strings.Join(f.tcp6, "\n")+"\n"), 0o644)
}

// process adds a process with the command line argv, the environment env
// and the sockets with these inodes open.
func (f *fakeProc) process(pid int, argv []string, env []string, inodes ...int) {
	dir := filepath.Join(f.root, strconv.Itoa(pid))
	os.RemoveAll(dir)
	if err := os.MkdirAll(filepath.Join(dir, "fd"), 0o755); err != nil {
		f.t.Fatal(err)
	}
	os.Mkdir(filepath.Join(dir, "ns"), 0o755)
	f.namespace(pid, netns)
	os.WriteFile(filepath.Join(dir, "cmdline"), []byte(strings.Join(argv, "\x00")+"\x00"), 0o644)
	os.WriteFile(filepath.Join(dir, "environ"), []byte(strings.Join(env, "\x00")+"\x00"), 0o644)
	os.Symlink("/dev/null", filepath.Join(dir, "fd", "0"))
	for i, in := range inodes {
		os.Symlink(fmt.Sprintf("socket:[%d]", in), filepath.Join(dir, "fd", strconv.Itoa(3+i)))
	}
}

var (
	manager  = []string{"/usr/lib/systemd/systemd", "--user"}
	proxy    = []string{"/usr/lib/systemd/systemd-socket-proxyd", "--exit-idle-time=30min", "127.0.0.1:26371"}
	mcp      = []string{"node", "/home/u/.local/share/playwright-mcp/node_modules/.bin/playwright-mcp", "--headless", "--isolated"}
	mcpArgs  = []string{"--headless", "--isolated"}
	lo4, lo6 = "0100007F", "00000000000000000000000001000000"
)

// socketActivated is the set-up of the shared server: the manager and the
// proxy hold the front door 26271, the server listens on 26371.
func socketActivated(t *testing.T) *fakeProc {
	f := newFakeProc(t)
	f.listen(lo4, 26271, 100, "0A")
	f.listen(lo4, 26371, 200, "0A")
	f.listen(lo4, 26271, 300, "01") // an established connection is no listener
	f.process(10, manager, nil, 100)
	f.process(20, proxy, nil, 100, 300)
	f.process(30, mcp, []string{"HOME=/home/u", "DISPLAY=:97", "XDG_SESSION_TYPE=x11"}, 200)
	f.process(40, []string{"bash"}, nil)
	return f
}

func TestListenersThroughTheSocketProxy(t *testing.T) {
	f := socketActivated(t)
	p := Proc{Root: f.root}
	for _, port := range []int{26271, 26371} {
		got, ok := p.Listeners(port)
		if !ok || len(got) != 1 || !slices.Equal(got[0].Args, mcpArgs) || got[0].Opened ||
			got[0].Env["DISPLAY"] != ":97" || got[0].Env["XDG_SESSION_TYPE"] != "x11" || got[0].Env["HOME"] != "" {
			t.Errorf("%d: %+v %v", port, got, ok)
		}
	}
	if got, ok := p.Listeners(26272); ok || got != nil {
		t.Errorf("nothing listens there: %+v %v", got, ok)
	}
}

func TestListenersFromRealPlaywrightDecision(t *testing.T) {
	f := socketActivated(t)
	p := Proc{Root: f.root}
	w := urlPW("http://127.0.0.1:26271/mcp", false)
	w.p.Listeners = p.Listeners
	if w.ask(shared + "browser_navigate") {
		t.Error("asked")
	}
}

func TestListenersNotEstablished(t *testing.T) {
	for name, change := range map[string]func(f *fakeProc){
		"the proxy is not running: only the manager holds the socket": func(f *fakeProc) {
			os.RemoveAll(filepath.Join(f.root, "20"))
		},
		"nothing behind the proxy": func(f *fakeProc) { os.RemoveAll(filepath.Join(f.root, "30")) },
		"another program listens on the port too": func(f *fakeProc) {
			f.process(50, []string{"python3", "-m", "http.server"}, nil, 100)
		},
		"another program behind the proxy": func(f *fakeProc) {
			f.process(30, []string{"node", "server.js"}, nil, 200)
		},
		"a second socket on the port that nobody readable holds": func(f *fakeProc) {
			f.listen("00000000", 26271, 400, "0A")
		},
		"a second socket on the IPv6 loopback, held by another program": func(f *fakeProc) {
			f.listen(lo6, 26271, 500, "0A")
			f.process(60, []string{"nc", "-l"}, nil, 500)
		},
		"a holder whose command line cannot be read": func(f *fakeProc) {
			os.Remove(filepath.Join(f.root, "30", "cmdline"))
		},
		"a proxy to another machine": func(f *fakeProc) {
			f.process(20, []string{"systemd-socket-proxyd", "192.0.2.7:26371"}, nil, 100)
		},
		"a proxy to a unix socket": func(f *fakeProc) {
			f.process(20, []string{"systemd-socket-proxyd", "/run/x.sock"}, nil, 100)
		},
		"a proxy with two targets": func(f *fakeProc) {
			f.process(20, []string{"systemd-socket-proxyd", "127.0.0.1:26371", "127.0.0.1:26371"}, nil, 100)
		},
		"a proxy to itself": func(f *fakeProc) {
			f.process(20, []string{"systemd-socket-proxyd", "127.0.0.1:26271"}, nil, 100)
		},
		"a playwright-mcp that is not the program": func(f *fakeProc) {
			f.process(30, []string{"node", "x.js", "playwright-mcp", "--headless"}, nil, 200)
		},
		"a holder without a command line, beside the proxy": func(f *fakeProc) {
			f.process(50, nil, nil, 100)
			os.WriteFile(filepath.Join(f.root, "50", "cmdline"), nil, 0o644)
		},
		"a second proxy that leads nowhere, beside the first": func(f *fakeProc) {
			f.process(50, []string{"systemd-socket-proxyd", "127.0.0.1:9"}, nil, 100)
		},
		"another systemd program holds the socket too": func(f *fakeProc) {
			f.process(50, []string{"/usr/bin/systemd-socket-activate", "-l", "26271", "x"}, nil, 100)
		},
		"a second socket that only the manager holds": func(f *fakeProc) {
			f.listen(lo4, 26271, 400, "0A")
			f.process(10, manager, nil, 100, 400)
		},
		"a second socket of a program that calls itself systemd": func(f *fakeProc) {
			f.listen(lo4, 26271, 400, "0A")
			f.process(50, []string{"systemd"}, nil, 400)
		},
		"a socket of the server's that only the manager holds": func(f *fakeProc) {
			f.listen(lo4, 26371, 600, "0A")
			f.process(10, manager, nil, 100, 600)
		},
		"a listening socket without an inode": func(f *fakeProc) {
			f.listen(lo4, 26271, 0, "0A")
		},
		"the proxy is in another network namespace": func(f *fakeProc) {
			f.namespace(20, "net:[4026532999]")
		},
		"the proxy's network namespace cannot be read": func(f *fakeProc) {
			f.namespace(20, "")
		},
		"this process's network namespace cannot be read": func(f *fakeProc) {
			os.Remove(filepath.Join(f.root, "self", "ns", "net"))
		},
	} {
		f := socketActivated(t)
		change(f)
		if got, ok := (Proc{Root: f.root}).Listeners(26271); ok || got != nil {
			t.Errorf("%s: %+v %v", name, got, ok)
		}
	}
}

func TestListenersProxyChainIsBounded(t *testing.T) {
	f := newFakeProc(t)
	// 1 -> 2 -> 3 -> the server on 4: one proxy more than is followed.
	for i := 1; i <= 3; i++ {
		f.listen(lo4, i, 100+i, "0A")
		f.process(10+i, []string{"systemd-socket-proxyd", fmt.Sprintf("127.0.0.1:%d", i+1)}, nil, 100+i)
	}
	f.listen(lo4, 4, 104, "0A")
	f.process(30, mcp, nil, 104)
	p := Proc{Root: f.root}
	if got, ok := p.Listeners(2); !ok || len(got) != 1 {
		t.Errorf("two proxies: %+v %v", got, ok)
	}
	if got, ok := p.Listeners(1); ok || got != nil {
		t.Errorf("three proxies: %+v %v", got, ok)
	}
	// Two proxies that point at each other end, too.
	g := newFakeProc(t)
	g.listen(lo4, 1, 101, "0A")
	g.listen(lo4, 2, 102, "0A")
	g.process(11, []string{"systemd-socket-proxyd", "127.0.0.1:2"}, nil, 101)
	g.process(12, []string{"systemd-socket-proxyd", "127.0.0.1:1"}, nil, 102)
	if got, ok := (Proc{Root: g.root}).Listeners(1); ok || got != nil {
		t.Errorf("a loop: %+v %v", got, ok)
	}
}

func TestListenersOnIPv6AndEveryAddress(t *testing.T) {
	for _, addr := range []string{lo6, "00000000", "00000000000000000000000000000000"} {
		f := newFakeProc(t)
		f.listen(addr, 26371, 200, "0A")
		f.process(30, mcp, nil, 200)
		if got, ok := (Proc{Root: f.root}).Listeners(26371); !ok || len(got) != 1 {
			t.Errorf("%s: %+v %v", addr, got, ok)
		}
	}
}

// What does not listen on the port is not looked at, whoever holds it.
func TestListenersIgnoreSocketsThatDoNotListen(t *testing.T) {
	f := socketActivated(t)
	f.listen(lo4, 26271, 700, "01")
	f.listen(lo4, 26271, 701, "01")
	f.process(50, []string{"curl", "http://127.0.0.1:26271/mcp"}, nil, 700)
	f.listen(lo4, 26371, 702, "06")
	if got, ok := (Proc{Root: f.root}).Listeners(26271); !ok || len(got) != 1 {
		t.Errorf("%+v %v", got, ok)
	}
}

func TestListenersProxyOptions(t *testing.T) {
	for _, tc := range []struct {
		args []string
		ok   bool
	}{
		{[]string{"127.0.0.1:26371"}, true},
		{[]string{"--exit-idle-time=30min", "127.0.0.1:26371"}, true},
		{[]string{"--exit-idle-time", "30min", "127.0.0.1:26371"}, true},
		{[]string{"-c", "5", "localhost:26371"}, true},
		{[]string{"--connections-max", "5", "[::1]:26371", "--exit-idle-time", "1h"}, true},
		{[]string{"--connections-max=5", "127.0.0.1:26371"}, true},
		{[]string{"--exit-idle-time", "127.0.0.1:26371"}, false},
		{[]string{"-c", "5"}, false},
		{[]string{"--unknown", "5", "127.0.0.1:26371"}, false},
		{[]string{"127.0.0.1:26371", "extra"}, false},
		{[]string{"26371"}, false},
		{[]string{"127.0.0.1:0"}, false},
		{nil, false},
	} {
		f := socketActivated(t)
		f.process(20, append([]string{"/usr/lib/systemd/systemd-socket-proxyd"}, tc.args...), nil, 100)
		if got, ok := (Proc{Root: f.root}).Listeners(26271); ok != tc.ok || (ok && len(got) != 1) {
			t.Errorf("%v: %+v %v", tc.args, got, ok)
		}
	}
}

// stat writes the part of /proc/<pid>/stat that names the parent.
func (f *fakeProc) stat(pid, ppid int) {
	os.WriteFile(filepath.Join(f.root, strconv.Itoa(pid), "stat"),
		[]byte(fmt.Sprintf("%d (a b) c) S %d 1 1 0\n", pid, ppid)), 0o644)
}

func TestSessionFromProc(t *testing.T) {
	f := newFakeProc(t)
	f.process(5, []string{"/home/u/.local/bin/claude", "--resume", "x"}, nil)
	f.process(6, []string{"sh", "-c", "guard.sh"}, nil)
	f.process(7, []string{"bash"}, nil)
	f.stat(5, 7)
	f.stat(6, 5)
	f.stat(7, 1)
	os.Symlink("/work/project", filepath.Join(f.root, "5", "cwd"))
	s, ok := Proc{Root: f.root, PPID: 6}.Session()
	if !ok || s.Cwd != "/work/project" || !slices.Equal(s.Args, []string{"/home/u/.local/bin/claude", "--resume", "x"}) {
		t.Errorf("%+v %v", s, ok)
	}
	if s, ok := (Proc{Root: f.root, PPID: 7}).Session(); ok {
		t.Errorf("no Claude Code above the shell: %+v", s)
	}
	os.Remove(filepath.Join(f.root, "5", "cwd"))
	if s, ok := (Proc{Root: f.root, PPID: 6}).Session(); ok {
		t.Errorf("its directory cannot be read: %+v", s)
	}
	os.Symlink("work", filepath.Join(f.root, "5", "cwd"))
	if s, ok := (Proc{Root: f.root, PPID: 6}).Session(); ok {
		t.Errorf("its directory is no path: %+v", s)
	}
}

// TestMain lets this test binary stand in for a Playwright MCP server that
// listens on a loopback port: see TestRealListener.
func TestMain(m *testing.M) {
	if os.Getenv("GUARD_TEST_LISTEN") == "1" {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			fmt.Println("error", err)
			os.Exit(1)
		}
		fmt.Println(l.Addr().(*net.TCPAddr).Port)
		bufio.NewReader(os.Stdin).ReadString('\n')
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// A real listening socket, found through the real /proc.
func TestRealListener(t *testing.T) {
	p := Proc{Root: "/proc"}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skip(err)
	}
	defer l.Close()
	mine := l.Addr().(*net.TCPAddr).Port
	if got, ok := p.Listeners(mine); ok || got != nil {
		t.Errorf("this test is no Playwright MCP server: %+v %v", got, ok)
	}

	// The same binary under the server's name, with its arguments.
	dir := t.TempDir()
	name := filepath.Join(dir, "playwright-mcp")
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(self, name); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(name, "--headless", "--isolated")
	cmd.Env = []string{"GUARD_TEST_LISTEN=1", "DISPLAY=:77"}
	in, _ := cmd.StdinPipe()
	out, _ := cmd.StdoutPipe()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { in.Close(); cmd.Wait() }()
	line, _ := bufio.NewReader(out).ReadString('\n')
	port, err := strconv.Atoi(strings.TrimSpace(line))
	if err != nil {
		t.Fatalf("the stand-in said %q", line)
	}
	got, ok := p.Listeners(port)
	if !ok || len(got) != 1 || !slices.Equal(got[0].Args, mcpArgs) || got[0].Env["DISPLAY"] != ":77" {
		t.Fatalf("%+v %v", got, ok)
	}
	w := urlPW(fmt.Sprintf("http://127.0.0.1:%d/mcp", port), false)
	w.p.Listeners = p.Listeners
	if w.ask(shared + "browser_navigate") {
		t.Error("asked about a headless server")
	}
}

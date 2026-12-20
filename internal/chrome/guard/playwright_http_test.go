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

// urlPW is newPW with the user's server "playwright" at URL and what
// listens on port 26271.
func urlPW(url string, ok bool, listening ...Server) *pw {
	w := newPW()
	w.p.UserServerURLs = func() (map[string]string, error) { return map[string]string{"playwright": url}, nil }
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
		d, _ := w.p.Decide(shared + "browser_navigate")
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
		d, err := w.p.Decide(shared + "browser_navigate")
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

func TestUserServerURLs(t *testing.T) {
	home := t.TempDir()
	os.WriteFile(filepath.Join(home, ".claude.json"), []byte(`{"mcpServers": {
		"playwright": {"type": "http", "url": "http://127.0.0.1:26271/mcp"},
		"pw": {"command": "npx", "args": ["-y", "@playwright/mcp@latest", "--isolated"]},
		"both": {"command": "npx", "args": ["@playwright/mcp"], "url": "http://127.0.0.1:1/"},
		"other": {"command": "x"}}}`), 0o600)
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

// fakeProc is a /proc with listening sockets and the processes that hold
// them.
type fakeProc struct {
	t    *testing.T
	root string
	tcp  []string
	tcp6 []string
}

func newFakeProc(t *testing.T) *fakeProc {
	f := &fakeProc{t: t, root: t.TempDir()}
	os.MkdirAll(filepath.Join(f.root, "net"), 0o755)
	return f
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
	if err := os.MkdirAll(filepath.Join(dir, "fd"), 0o755); err != nil {
		f.t.Fatal(err)
	}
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
	w := newPW()
	w.p.UserServerURLs = func() (map[string]string, error) {
		return map[string]string{"playwright": "http://127.0.0.1:26271/mcp"}, nil
	}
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
	w := newPW()
	w.p.UserServerURLs = func() (map[string]string, error) {
		return map[string]string{"playwright": fmt.Sprintf("http://127.0.0.1:%d/mcp", port)}, nil
	}
	w.p.Listeners = p.Listeners
	if w.ask(shared + "browser_navigate") {
		t.Error("asked about a headless server")
	}
}

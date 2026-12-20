package guard

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/mithro/go-claude-profile/internal/chromeproc"
)

// Server is one running Playwright MCP server.
type Server struct {
	Args   []string          // its arguments after the package
	Env    map[string]string // DISPLAY, WAYLAND_DISPLAY, XDG_SESSION_TYPE
	Opened bool              // it has a child: its browser is open already
}

// Playwright judges the Playwright MCP servers of this session from their
// own arguments and environment, since the configuration may have changed
// after they started. Anything it cannot establish counts as the desktop.
type Playwright struct {
	// Servers lists the Playwright servers below this session's Claude Code.
	Servers func() []Server
	// UserServerArgs maps the user's own MCP servers' names to their
	// arguments after the package.
	UserServerArgs func() (map[string][]string, error)
	// XServer is the command line of the X server of a local display.
	XServer func(display string) string
	// UserServerURLs maps the user's own MCP servers that are reached at a
	// URL to it; nil: none.
	UserServerURLs func() (map[string]string, error)
	// Listeners lists the Playwright servers that answer on a loopback
	// port; ok is false when that cannot be established. nil: never.
	Listeners func(port int) (servers []Server, ok bool)
}

var virtualX = []string{"Xephyr", "Xvfb", "Xvnc", "Xtigervnc"}

// opaque attach to a running browser, or set things this rule does not read.
var opaque = []string{"--cdp-endpoint", "--extension", "--config"}

var (
	toolRE    = regexp.MustCompile(`^mcp__(.*[Pp]laywright.*?)__(browser_\w+)$`)
	displayRE = regexp.MustCompile(`^(:\d+)(\.\d+)?$`)
)

func (p *Playwright) offDesktop(s Server) bool {
	for _, a := range s.Args {
		if k, _, _ := strings.Cut(a, "="); slices.Contains(opaque, k) {
			return false
		}
	}
	if slices.Contains(s.Args, "--headless") {
		return true
	}
	if s.Env["WAYLAND_DISPLAY"] != "" || s.Env["XDG_SESSION_TYPE"] == "wayland" {
		return false // Chrome may prefer Wayland, whatever DISPLAY says
	}
	m := displayRE.FindStringSubmatch(s.Env["DISPLAY"])
	if m == nil {
		return false
	}
	server := strings.Fields(p.XServer(m[1]))
	return len(server) > 0 && slices.Contains(virtualX, filepath.Base(server[0]))
}

// Decide asks the user before a Playwright call that could open a browser
// on their desktop.
func (p *Playwright) Decide(tool string) (Decision, error) {
	m := toolRE.FindStringSubmatch(tool)
	if m == nil || m[2] == "browser_close" {
		return Decision{}, nil
	}
	configured, err := p.UserServerArgs()
	if err != nil {
		return Decision{}, err
	}
	if p.UserServerURLs != nil {
		urls, err := p.UserServerURLs()
		if err != nil {
			return Decision{}, err
		}
		// The call goes to that URL and to no server below this session:
		// those are not looked at for it.
		if u, ok := urls[m[1]]; ok {
			return p.decideURL(m[1], u), nil
		}
	}
	var mine []Server
	for _, s := range p.Servers() {
		if want, ok := configured[m[1]]; ok {
			if slices.Equal(s.Args, want) {
				mine = append(mine, s)
			}
			continue
		}
		// A plugin's: any server that is none of the user's own.
		own := false
		for _, a := range configured {
			if slices.Equal(s.Args, a) {
				own = true
			}
		}
		if !own {
			mine = append(mine, s)
		}
	}
	ok := len(mine) > 0
	for _, s := range mine {
		ok = ok && (s.Opened || p.offDesktop(s))
	}
	if ok {
		return Decision{}, nil
	}
	seen := map[string]bool{}
	for _, s := range mine {
		seen[fmt.Sprintf("DISPLAY=%s WAYLAND_DISPLAY=%s", orNone(s.Env, "DISPLAY"), orNone(s.Env, "WAYLAND_DISPLAY"))] = true
	}
	var where []string
	for k := range seen {
		where = append(where, k)
	}
	sort.Strings(where)
	w := strings.Join(where, ", ")
	if w == "" {
		w = "its server was not found"
	}
	return Decision{Permission: "ask", Reason: fmt.Sprintf(
		"Playwright would open a browser on your desktop, or might (%s). Allow it?", w)}, nil
}

func orNone(env map[string]string, k string) string {
	if v, ok := env[k]; ok {
		return v
	}
	return "None"
}

// Proc reads the process tree under Root (/proc).
type Proc struct {
	Root string
	// PPID is the hook's parent, where the search for Claude Code starts.
	PPID int
}

func (p Proc) read(pid int, name string) string {
	f, err := chromeproc.OpenForRead(filepath.Join(p.Root, strconv.Itoa(pid), name))
	if err != nil {
		return ""
	}
	defer f.Close()
	data, _ := readAll(f)
	return string(data)
}

func readAll(f *os.File) ([]byte, error) {
	var out []byte
	buf := make([]byte, 1<<16)
	for len(out) < chromeproc.MaxProcFile {
		n, err := f.Read(buf)
		out = append(out, buf[:n]...)
		if err != nil {
			break
		}
	}
	return out, nil
}

// tree maps pid to parent pid.
func (p Proc) tree() map[int]int {
	out := map[int]int{}
	pids := chromeproc.PIDs(p.Root)
	for _, pid := range pids {
		st := p.read(pid, "stat")
		i := strings.LastIndexByte(st, ')')
		if i < 0 {
			continue
		}
		f := strings.Fields(st[i+1:])
		if len(f) < 2 {
			continue
		}
		if pp, err := strconv.Atoi(f[1]); err == nil {
			out[pid] = pp
		}
	}
	return out
}

func argv(cmdline string) []string {
	a := strings.Split(cmdline, "\x00")
	if len(a) > 0 && a[len(a)-1] == "" {
		a = a[:len(a)-1]
	}
	return a
}

func under(pid, root int, tree map[int]int) bool {
	for seen := 0; seen < 4096; seen++ {
		if pid == root {
			return true
		}
		pp, ok := tree[pid]
		if !ok || pp == pid {
			return false
		}
		pid = pp
	}
	return false
}

// ClaudePID is the nearest ancestor that runs Claude Code; 0 if none.
func (p Proc) ClaudePID(tree map[int]int) int {
	for pid, n := p.PPID, 0; n < 4096; n++ {
		if a := argv(p.read(pid, "cmdline")); len(a) > 0 && filepath.Base(a[0]) == "claude" {
			return pid
		}
		pp, ok := tree[pid]
		if !ok || pp == pid {
			return 0
		}
		pid = pp
	}
	return 0
}

// Servers lists the Playwright MCP servers below root (0: this session's
// Claude Code).
func (p Proc) Servers(root int) []Server {
	tree := p.tree()
	if root == 0 {
		root = p.ClaudePID(tree)
	}
	parents := map[int]bool{}
	for _, pp := range tree {
		parents[pp] = true
	}
	var out []Server
	pids := make([]int, 0, len(tree))
	for pid := range tree {
		pids = append(pids, pid)
	}
	sort.Ints(pids)
	for _, pid := range pids {
		s, ok := p.server(pid, argv(p.read(pid, "cmdline")))
		if !ok || pid == root || root == 0 || !under(pid, root, tree) {
			continue
		}
		s.Opened = parents[pid]
		out = append(out, s)
	}
	return out
}

// XServer is the command line of the X server of a local display.
func (p Proc) XServer(display string) string {
	pids := chromeproc.PIDs(p.Root)
	for _, pid := range pids {
		a := argv(p.read(pid, "cmdline"))
		if len(a) > 0 && strings.HasPrefix(filepath.Base(a[0]), "X") && slices.Contains(a[1:], display) {
			return strings.Join(a, " ")
		}
	}
	return ""
}

// userServer is one of the user's own MCP servers in .claude.json.
type userServer struct {
	Command string   `json:"command"`
	Args    []string `json:"args"`
	URL     string   `json:"url"`
}

// userServers reads the user's own MCP servers from .claude.json in
// CLAUDE_CONFIG_DIR, else the home directory.
func userServers(env map[string]string) (map[string]userServer, error) {
	dir := env["CLAUDE_CONFIG_DIR"]
	if dir == "" {
		dir = env["HOME"]
	}
	path := filepath.Join(dir, ".claude.json")
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var cfg struct {
		MCPServers map[string]userServer `json:"mcpServers"`
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return cfg.MCPServers, nil
}

// UserServerArgs maps the user's own MCP servers that Claude Code starts
// as a Playwright MCP server to their arguments after the package.
func UserServerArgs(env map[string]string) (map[string][]string, error) {
	servers, err := userServers(env)
	if err != nil {
		return nil, err
	}
	out := map[string][]string{}
	for name, s := range servers {
		for i, a := range s.Args {
			if strings.Contains(a, "@playwright/mcp") {
				out[name] = append([]string{}, s.Args[i+1:]...)
				break
			}
		}
	}
	return out, nil
}

// UserServerURLs maps the user's own MCP servers that Claude Code reaches
// at a URL, and does not start, to that URL.
func UserServerURLs(env map[string]string) (map[string]string, error) {
	servers, err := userServers(env)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for name, s := range servers {
		if s.URL != "" && s.Command == "" {
			out[name] = s.URL
		}
	}
	return out, nil
}

// RealPlaywright reads the real process tree.
func RealPlaywright(procRoot string, ppid int, env map[string]string) *Playwright {
	p := Proc{Root: procRoot, PPID: ppid}
	return &Playwright{
		Servers:        func() []Server { return p.Servers(0) },
		UserServerArgs: func() (map[string][]string, error) { return UserServerArgs(env) },
		XServer:        p.XServer,
		UserServerURLs: func() (map[string]string, error) { return UserServerURLs(env) },
		Listeners:      p.Listeners,
	}
}

package guard

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"syscall"

	"github.com/mithro/go-claude-profile/internal/chromeproc"
)

// A Playwright MCP server may be one that the session does not start: a
// shared one that the user registered with a URL (`"type": "http"`), such
// as a socket-activated systemd user service. It is no child of Claude
// Code, so it is found through the port it listens on.

// ManagedMCP is where an administrator sets the MCP servers of every user
// of the machine. With it, the user's own are not what a session gets.
const ManagedMCP = "/etc/claude-code/managed-mcp.json"

// Session is a session's Claude Code: its command line, and the directory
// it runs in.
type Session struct {
	Args []string
	Cwd  string
}

// Session reads this session's Claude Code; ok is false when it is not
// found or its directory cannot be read.
func (p Proc) Session() (Session, bool) {
	pid := p.ClaudePID(p.tree())
	if pid == 0 {
		return Session{}, false
	}
	a := argv(p.read(pid, "cmdline"))
	cwd, err := os.Readlink(filepath.Join(p.Root, strconv.Itoa(pid), "cwd"))
	if len(a) == 0 || err != nil || !filepath.IsAbs(cwd) {
		return Session{}, false
	}
	return Session{Args: a, Cwd: cwd}, true
}

// scopeDirs lists the directories whose MCP servers this session may have
// in place of the user's own: the one the session started in, the one the
// call was made in and the one Claude Code runs in. ok is false when the
// user's own servers cannot be known to be the session's: Claude Code is
// not found, a directory is not known, or the command line names MCP
// servers itself.
func (p *Playwright) scopeDirs(cwd string) (dirs []string, ok bool) {
	if p.Session == nil || !filepath.IsAbs(cwd) || !filepath.IsAbs(p.ProjectDir) {
		return nil, false
	}
	s, ok := p.Session()
	if !ok || !filepath.IsAbs(s.Cwd) {
		return nil, false
	}
	for _, a := range s.Args {
		if k, _, _ := strings.Cut(a, "="); k == "--mcp-config" || k == "--strict-mcp-config" {
			return nil, false
		}
	}
	return []string{p.ProjectDir, cwd, s.Cwd}, true
}

// Scope says whose the MCP server of a name is in a session.
type Scope int

const (
	// ScopeUnknown: it cannot be told which server the session has.
	ScopeUnknown Scope = iota
	// ScopeUser: the user's own, from the mcpServers of .claude.json.
	ScopeUser
	// ScopeStarted: one that Claude Code starts stands in for the user's:
	// it is a process below the session.
	ScopeStarted
)

// proxyVars send HTTP requests somewhere else than where their URL says.
var proxyVars = []string{"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "http_proxy", "https_proxy", "all_proxy"}

// toolServerName is an MCP server's name as Claude Code writes it in a
// tool's name.
func toolServerName(name string) string {
	return strings.Map(func(r rune) rune {
		if r == '_' || r == '-' || (r >= '0' && r <= '9') || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') {
			return r
		}
		return '_'
	}, name)
}

// UserServerURLs maps the user's own MCP servers that Claude Code reaches
// at a URL, and does not start, to that URL.
func UserServerURLs(env map[string]string) (map[string]string, error) {
	cfg, err := readClaudeJSON(env)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for name, s := range cfg.MCPServers {
		if s.URL != "" && s.Command == "" {
			out[name] = s.URL
		}
	}
	return out, nil
}

// ServerScope says whose the MCP server called name is, for a session that
// works in dirs. Claude Code prefers a server for a project directory in
// .claude.json, and one in a .mcp.json, to the user's own of the same
// name; dirs and the directories above them are searched for both. A
// server for another project directory makes it unknown: how Claude Code
// names a session's project (a linked worktree, a symlink) is not relied
// on. It is unknown as well when a file cannot be read, when the file
// managed exists (the user's own servers are then not used), and when the
// environment sends HTTP requests through a proxy, and when the user has
// two servers of their own whose names make the same tool name.
func ServerScope(env map[string]string, dirs []string, managed, name string) Scope {
	cfg, err := readClaudeJSON(env)
	if err != nil || len(dirs) == 0 {
		return ScopeUnknown
	}
	if _, err := os.Lstat(managed); !errors.Is(err, fs.ErrNotExist) {
		return ScopeUnknown
	}
	for _, v := range proxyVars {
		if env[v] != "" {
			return ScopeUnknown
		}
	}
	want := toolServerName(name)
	// Two of the user's own with one tool name: which of them a call goes
	// to is Claude Code's choice.
	own := 0
	for n := range cfg.MCPServers {
		if toolServerName(n) == want {
			own++
		}
	}
	if own != 1 {
		return ScopeUnknown
	}
	// found is set by a server of that name that stands in for the user's.
	started, found := true, false
	see := func(servers map[string]userServer) {
		for n, s := range servers {
			if toolServerName(n) == want {
				found = true
				started = started && s.Command != "" && s.URL == ""
			}
		}
	}
	above := map[string]bool{}
	for _, dir := range dirs {
		if !filepath.IsAbs(dir) {
			return ScopeUnknown
		}
		for d := filepath.Clean(dir); ; d = filepath.Dir(d) {
			above[d] = true
			data, err := os.ReadFile(filepath.Join(d, ".mcp.json"))
			if err == nil {
				var f struct {
					MCPServers map[string]userServer `json:"mcpServers"`
				}
				if json.Unmarshal(data, &f) != nil {
					return ScopeUnknown
				}
				see(f.MCPServers)
			} else if !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, syscall.ENOTDIR) {
				return ScopeUnknown
			}
			if d == filepath.Dir(d) {
				break
			}
		}
	}
	for key, project := range cfg.Projects {
		if above[filepath.Clean(key)] {
			see(project.MCPServers)
			continue
		}
		for n := range project.MCPServers {
			if toolServerName(n) == want {
				return ScopeUnknown
			}
		}
	}
	switch {
	case !found:
		return ScopeUser
	case started:
		return ScopeStarted
	}
	return ScopeUnknown
}

// maxProxyHops is how many systemd-socket-proxyd are followed from the
// URL's port to the server: one is the socket-activated set-up, the second
// is room for a proxy in front of it.
const maxProxyHops = 2

// loopbackPort is the port of an http(s) URL on this machine; ok is false
// for any other URL, and for one without a port.
func loopbackPort(raw string) (port int, ok bool) {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil {
		return 0, false
	}
	return loopbackHostPort(u.Hostname(), u.Port())
}

func loopbackHostPort(host, port string) (int, bool) {
	if host != "localhost" {
		ip := net.ParseIP(host)
		if ip == nil || !ip.IsLoopback() {
			return 0, false
		}
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 {
		return 0, false
	}
	return n, true
}

// decideUserURL decides a call to the server called name, which is one of
// the user's own at a URL. done is false when a server that Claude Code
// starts stands in for it in this session, and the one at the URL would
// pass: the servers below the session are then judged as well, since the
// stand-in may not be in use (a .mcp.json server waits for approval).
// When it cannot be told which server the session has, the call may go to
// the URL or to one of those, so it asks.
func (p *Playwright) decideUserURL(name, raw, cwd string) (d Decision, done bool) {
	scope := ScopeUnknown
	if dirs, ok := p.scopeDirs(cwd); ok && p.Scope != nil {
		scope = p.Scope(dirs, name)
	}
	switch scope {
	case ScopeUser:
		return p.decideURL(name, raw), true
	case ScopeStarted:
		if d := p.decideURL(name, raw); d.Permission != "" {
			return d, true
		}
		return Decision{}, false
	}
	return Decision{Permission: "ask", Reason: fmt.Sprintf(
		"Playwright would open a browser on your desktop, or might (which server %s is in this session could not be told). Allow it?", name)}, true
}

// decideURL judges a call to the user's own server NAME at URL: allowed
// only when every server found listening there keeps its browser off the
// desktop. That a server has a browser open does not count here: another
// session may have opened it.
func (p *Playwright) decideURL(name, raw string) Decision {
	ask := func(why string) Decision {
		return Decision{Permission: "ask", Reason: fmt.Sprintf(
			"Playwright would open a browser on your desktop, or might (%s). Allow it?", why)}
	}
	port, ok := loopbackPort(raw)
	if !ok {
		return ask(fmt.Sprintf("the server %s is at %s, which is not a port of this machine", name, raw))
	}
	var servers []Server
	if p.Listeners != nil {
		servers, ok = p.Listeners(port)
	}
	if !ok || len(servers) == 0 {
		return ask(fmt.Sprintf("the server %s on port %d was not found, or is not only a Playwright MCP server", name, port))
	}
	seen := map[string]bool{}
	for _, s := range servers {
		if !p.offDesktop(s) {
			seen[fmt.Sprintf("DISPLAY=%s WAYLAND_DISPLAY=%s", orNone(s.Env, "DISPLAY"), orNone(s.Env, "WAYLAND_DISPLAY"))] = true
		}
	}
	if len(seen) == 0 {
		return Decision{}
	}
	var where []string
	for k := range seen {
		where = append(where, k)
	}
	sort.Strings(where)
	return ask(strings.Join(where, ", "))
}

// listening lists the inodes of the TCP sockets that listen on port, on
// any address: one bound to another address than the loopback must be a
// Playwright MCP server as well, which errs on the side of asking. ok is
// false when a socket has no inode to find its holder by.
func (p Proc) listening(port int) (inodes map[string]bool, ok bool) {
	inodes = map[string]bool{}
	for _, name := range []string{"net/tcp", "net/tcp6"} {
		f, err := chromeproc.OpenForRead(filepath.Join(p.Root, name))
		if err != nil {
			continue
		}
		data, _ := readAll(f)
		f.Close()
		for _, line := range strings.Split(string(data), "\n") {
			f := strings.Fields(line)
			// sl local_address rem_address st ... inode (the tenth field)
			if len(f) < 10 || f[3] != "0A" {
				continue
			}
			i := strings.LastIndexByte(f[1], ':')
			if i < 0 {
				continue
			}
			if n, err := strconv.ParseUint(f[1][i+1:], 16, 16); err != nil || int(n) != port {
				continue
			}
			if f[9] == "0" {
				return nil, false
			}
			inodes[f[9]] = true
		}
	}
	return inodes, true
}

// holders maps each process that holds one of the sockets open to the
// sockets it holds. A process whose descriptors cannot be listed (another
// user's) is not in it.
func (p Proc) holders(inodes map[string]bool) map[int][]string {
	out := map[int][]string{}
	for _, pid := range chromeproc.PIDs(p.Root) {
		files, ok := chromeproc.OpenFiles(filepath.Join(p.Root, strconv.Itoa(pid)))
		if !ok {
			continue
		}
		for _, f := range files {
			if in, found := strings.CutPrefix(f, "socket:["); found && inodes[strings.TrimSuffix(in, "]")] {
				out[pid] = append(out[pid], strings.TrimSuffix(in, "]"))
			}
		}
	}
	return out
}

// proxyValueOptions are the options of systemd-socket-proxyd whose value
// may be the next argument.
var proxyValueOptions = []string{"-c", "--connections-max", "--exit-idle-time"}

// proxyTarget is the loopback port that a systemd-socket-proxyd command
// line forwards to: its one argument that is no option.
func proxyTarget(a []string) (int, bool) {
	var targets []string
	for i := 1; i < len(a); i++ {
		switch {
		case slices.Contains(proxyValueOptions, a[i]):
			i++
		case !strings.HasPrefix(a[i], "-"):
			targets = append(targets, a[i])
		}
	}
	if len(targets) != 1 {
		return 0, false
	}
	host, port, err := net.SplitHostPort(targets[0])
	if err != nil {
		return 0, false
	}
	return loopbackHostPort(host, port)
}

// sameNetwork reports whether the process is in this process's network
// namespace: only then is its loopback the one whose sockets are read.
func (p Proc) sameNetwork(pid int) bool {
	mine, err := os.Readlink(filepath.Join(p.Root, "self", "ns", "net"))
	if err != nil {
		return false
	}
	its, err := os.Readlink(filepath.Join(p.Root, strconv.Itoa(pid), "ns", "net"))
	return err == nil && its == mine
}

// Listeners lists the Playwright MCP servers that answer on a loopback
// port. ok is false when that cannot be established: nothing listens
// there, or a socket that listens there is not held by a process that can
// be read and is a Playwright MCP server or a systemd-socket-proxyd in
// front of one. The systemd that keeps a unit's socket may hold it as
// well, but not alone: what it would start is not known. A process that
// cannot be read (another user's, root's) and shares a socket with one
// that can is not seen.
func (p Proc) Listeners(port int) (servers []Server, ok bool) {
	return p.listeners(port, maxProxyHops)
}

func (p Proc) listeners(port, hops int) ([]Server, bool) {
	inodes, ok := p.listening(port)
	if !ok || len(inodes) == 0 {
		return nil, false
	}
	holders := p.holders(inodes)
	pids := make([]int, 0, len(holders))
	for pid := range holders {
		pids = append(pids, pid)
	}
	sort.Ints(pids)
	judged := map[string]bool{}
	var out []Server
	for _, pid := range pids {
		a := argv(p.read(pid, "cmdline"))
		if len(a) == 0 {
			return nil, false
		}
		switch filepath.Base(a[0]) {
		case "systemd":
			continue
		case "systemd-socket-proxyd":
			target, ok := proxyTarget(a)
			if !ok || hops == 0 || target == port || !p.sameNetwork(pid) {
				return nil, false
			}
			behind, ok := p.listeners(target, hops-1)
			if !ok {
				return nil, false
			}
			out = append(out, behind...)
		default:
			s, ok := p.server(pid, a)
			if !ok {
				return nil, false
			}
			out = append(out, s)
		}
		for _, in := range holders[pid] {
			judged[in] = true
		}
	}
	if len(out) == 0 || len(judged) != len(inodes) {
		return nil, false
	}
	return out, true
}

// server reads the Playwright MCP server with the command line a; ok is
// false when a is no such server.
func (p Proc) server(pid int, a []string) (Server, bool) {
	at := -1
	for i := 0; i < len(a) && i < 2; i++ {
		if filepath.Base(a[i]) == "playwright-mcp" {
			at = i
			break
		}
	}
	if at < 0 {
		return Server{}, false
	}
	env := map[string]string{}
	for _, kv := range argv(p.read(pid, "environ")) {
		if k, v, ok := strings.Cut(kv, "="); ok && slices.Contains([]string{"DISPLAY", "WAYLAND_DISPLAY", "XDG_SESSION_TYPE"}, k) {
			env[k] = v
		}
	}
	return Server{Args: append([]string{}, a[at+1:]...), Env: env}, true
}

package guard

import (
	"fmt"
	"net"
	"net/url"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/mithro/go-claude-profile/internal/chromeproc"
)

// A Playwright MCP server may be one that the session does not start: a
// shared one that the user registered with a URL (`"type": "http"`), such
// as a socket-activated systemd user service. It is no child of Claude
// Code, so it is found through the port it listens on.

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

// listening maps the inode of each TCP socket that listens on port, on an
// address that a connection to this machine's loopback reaches, to true.
func (p Proc) listening(port int) map[string]bool {
	out := map[string]bool{}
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
			if f[9] != "0" {
				out[f[9]] = true
			}
		}
	}
	return out
}

// holders lists the processes that hold one of the sockets open. ok is
// false when one of the sockets has no holder that can be read: a process
// of another user has it, and what that process is cannot be told.
func (p Proc) holders(inodes map[string]bool) (pids []int, ok bool) {
	held := map[string]bool{}
	all := chromeproc.PIDs(p.Root)
	sort.Ints(all)
	for _, pid := range all {
		files, ok := chromeproc.OpenFiles(filepath.Join(p.Root, strconv.Itoa(pid)))
		if !ok {
			continue
		}
		holds := false
		for _, f := range files {
			if in, found := strings.CutPrefix(f, "socket:["); found && inodes[strings.TrimSuffix(in, "]")] {
				held[strings.TrimSuffix(in, "]")] = true
				holds = true
			}
		}
		if holds {
			pids = append(pids, pid)
		}
	}
	return pids, len(held) == len(inodes)
}

// proxyTarget is the loopback port that a systemd-socket-proxyd command
// line forwards to: its one argument that is no option.
func proxyTarget(a []string) (int, bool) {
	var targets []string
	for _, arg := range a[1:] {
		if !strings.HasPrefix(arg, "-") {
			targets = append(targets, arg)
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

// Listeners lists the Playwright MCP servers that answer on a loopback
// port. ok is false when that cannot be established: nothing listens
// there, the process that does cannot be read (another user's), or a
// process other than a Playwright MCP server, a systemd-socket-proxyd in
// front of one, or the systemd that holds a unit's socket listens there.
func (p Proc) Listeners(port int) (servers []Server, ok bool) {
	return p.listeners(port, maxProxyHops)
}

func (p Proc) listeners(port, hops int) ([]Server, bool) {
	inodes := p.listening(port)
	if len(inodes) == 0 {
		return nil, false
	}
	pids, ok := p.holders(inodes)
	if !ok {
		return nil, false
	}
	var out []Server
	for _, pid := range pids {
		a := argv(p.read(pid, "cmdline"))
		if len(a) == 0 {
			return nil, false
		}
		switch base := filepath.Base(a[0]); {
		case base == "systemd":
			// The manager keeps the socket of a socket-activated unit;
			// what it starts holds the socket too, and is judged.
		case base == "systemd-socket-proxyd":
			target, ok := proxyTarget(a)
			if !ok || hops == 0 || target == port {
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
	}
	return out, len(out) > 0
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

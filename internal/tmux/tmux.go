// Package tmux asks tmux which panes exist and builds the commands that
// open a window or go to one. It only runs the tmux program: it speaks to
// every server whose socket it can find, since a session's own record
// names its tmux session and pane but not the server.
package tmux

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// Runner runs a command and returns its standard output.
type Runner func(argv []string) ([]byte, error)

// Pane is one pane of one tmux server.
type Pane struct {
	Socket      string `json:"socket"`
	Session     string `json:"session"`
	WindowID    string `json:"window_id"`    // @N
	WindowIndex string `json:"window_index"` // the number in the status line
	WindowName  string `json:"window_name"`
	PaneID      string `json:"pane_id"` // %N
	PID         int    `json:"-"`       // the pane's first process
}

// Label is how a person names the pane's window: "9" in the session they
// are in, otherwise "session:9".
func (p Pane) Label(currentSession string) string {
	if p.Session == currentSession {
		return p.WindowIndex
	}
	return p.Session + ":" + p.WindowIndex
}

// Current is where this process runs: the server's socket and the pane,
// from TMUX and TMUX_PANE. ok is false outside tmux.
func Current(env map[string]string) (socket, pane string, ok bool) {
	socket, _, ok = Server(env)
	if !ok {
		return "", "", false
	}
	return socket, env["TMUX_PANE"], true
}

// Server is the tmux server this process runs under, from TMUX
// (SOCKET,PID,SESSION): its socket and its pid, 0 when TMUX does not give
// one. TMUX is read from the right, so a socket whose path has a comma in
// it is whole. ok is false outside tmux.
func Server(env map[string]string) (socket string, pid int, ok bool) {
	v := env["TMUX"]
	socket = v
	if i := strings.LastIndex(v, ","); i >= 0 {
		socket = v[:i]
		if j := strings.LastIndex(v[:i], ","); j >= 0 {
			socket = v[:j]
			if n, err := strconv.Atoi(v[j+1 : i]); err == nil && n > 0 {
				pid = n
			}
		}
	}
	if socket == "" {
		return "", 0, false
	}
	return socket, pid, true
}

// SocketDir is tmux's own directory for a user's sockets: $TMUX_TMPDIR,
// else /tmp, then tmux-<uid>.
func SocketDir(env map[string]string, uid int) string {
	base := env["TMUX_TMPDIR"]
	if base == "" {
		base = "/tmp"
	}
	return filepath.Join(base, "tmux-"+strconv.Itoa(uid))
}

// Sockets lists the tmux servers' sockets: the one this process is in
// first, then every socket in tmux's directory ($TMUX_TMPDIR, else /tmp,
// then tmux-<uid>).
func Sockets(env map[string]string, uid int) []string {
	var out []string
	if s, _, ok := Current(env); ok {
		out = append(out, s)
	}
	dir := SocketDir(env, uid)
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if e.Type()&os.ModeSocket == 0 {
			continue
		}
		if p := filepath.Join(dir, e.Name()); !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	return out
}

// paneFormat separates with ":", which a session's name cannot contain,
// and puts the window's name, which can, last. Not a tab: tmux prints a
// control character as "_" unless the locale is UTF-8, and a launch from
// cron or ssh may have no locale at all.
const paneFormat = "#{pane_id}:#{window_id}:#{window_index}:#{pane_pid}:#{session_name}:#{window_name}"

// ListPanes lists every pane of the server on socket. A pane of a window
// shared by grouped sessions is listed once per session.
func ListPanes(run Runner, socket string) ([]Pane, error) {
	out, err := run([]string{"tmux", "-S", socket, "list-panes", "-a", "-F", paneFormat})
	if err != nil {
		return nil, err
	}
	return parsePanes(socket, string(out)), nil
}

func parsePanes(socket, out string) []Pane {
	var panes []Pane
	for _, line := range strings.Split(out, "\n") {
		f := strings.SplitN(line, ":", 6)
		if len(f) != 6 || !strings.HasPrefix(f[0], "%") || !strings.HasPrefix(f[1], "@") {
			continue
		}
		pid, _ := strconv.Atoi(f[3])
		panes = append(panes, Pane{Socket: socket, Session: f[4], WindowID: f[1], WindowIndex: f[2], WindowName: f[5], PaneID: f[0], PID: pid})
	}
	return panes
}

// AllPanes lists the panes of every server; a server that does not answer
// (a stale socket) is skipped.
func AllPanes(run Runner, sockets []string) []Pane {
	var all []Pane
	for _, s := range sockets {
		if panes, err := ListPanes(run, s); err == nil {
			all = append(all, panes...)
		}
	}
	return all
}

// Find returns the pane a session's record names ("session:@window.%pane").
// The record does not name the server, and window and pane IDs are small
// numbers every server counts for itself, so holds says whether a pane is
// really the session's (its process runs below the pane's): the pane it
// holds for wins, in the named tmux session first, then in any (the tmux
// session was renamed since). When it holds for none, none is found: the
// session's server may be one that was not listed, and a tmux session of
// the same name on another server is no evidence. A nil holds takes the
// first pane with those IDs.
func Find(panes []Pane, ref string, holds func(Pane) bool) (Pane, bool) {
	session, rest, ok := strings.Cut(ref, ":@")
	if !ok {
		return Pane{}, false
	}
	win, pane, ok := strings.Cut(rest, ".")
	if !ok {
		return Pane{}, false
	}
	win = "@" + win
	var named, renamed []Pane
	for _, p := range panes {
		switch {
		case p.WindowID != win || p.PaneID != pane:
		case p.Session == session:
			named = append(named, p)
		default:
			renamed = append(renamed, p)
		}
	}
	if holds != nil {
		for _, p := range append(slices.Clone(named), renamed...) {
			if holds(p) {
				return p, true
			}
		}
		return Pane{}, false
	}
	for _, p := range append(named, renamed...) {
		return p, true
	}
	return Pane{}, false
}

// SessionOf is the session the pane with ID pane is shown in on socket:
// with grouped sessions a pane is in several, and the first listed is
// tmux's own answer for the client.
func SessionOf(run Runner, socket, pane string) string {
	if pane == "" {
		return ""
	}
	out, err := run([]string{"tmux", "-S", socket, "display-message", "-p", "-t", pane, "#{session_name}"})
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// NewWindow is the command that opens a window on socket, in directory dir
// (unless ""), named name, running cmd. tmux runs a command given as
// several arguments directly, without a shell.
func NewWindow(socket, name, dir string, cmd []string) []string {
	argv := []string{"tmux", "-S", socket, "new-window", "-n", name}
	if dir != "" {
		argv = append(argv, "-c", dir)
	}
	return append(append(argv, "--"), cmd...)
}

// Goto is the commands that bring the user to pane p. Inside tmux on the
// same server, with the window in the session the user is in (inSession),
// the window is selected there; in another session of that server the
// client is switched to it. From anywhere else the last command attaches,
// and must be given the terminal (exec is true).
func Goto(p Pane, env map[string]string, inSession string, sameSession bool) (cmds [][]string, exec bool) {
	socket, _, inside := Current(env)
	base := []string{"tmux", "-S", p.Socket}
	selectPane := append(slices.Clone(base), "select-pane", "-t", p.PaneID)
	switch {
	case inside && socket == p.Socket && sameSession:
		return [][]string{
			append(slices.Clone(base), "select-window", "-t", fmt.Sprintf("%s:%s", inSession, p.WindowID)),
			selectPane,
		}, false
	case inside && socket == p.Socket:
		return [][]string{
			append(slices.Clone(base), "switch-client", "-t", fmt.Sprintf("%s:%s", p.Session, p.WindowID)),
			selectPane,
		}, false
	default:
		return [][]string{
			append(slices.Clone(base), "select-window", "-t", fmt.Sprintf("%s:%s", p.Session, p.WindowID)),
			selectPane,
			append(slices.Clone(base), "attach-session", "-t", p.Session),
		}, true
	}
}

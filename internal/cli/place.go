package cli

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/mithro/go-claude-profile/internal/chromeproc"
	"github.com/mithro/go-claude-profile/internal/menu"
	"github.com/mithro/go-claude-profile/internal/tmux"
)

// terminalPlace is the terminal this program was started at, for what is
// remembered per terminal (menu.Place):
//
//   - inside tmux (TMUX and TMUX_PANE set, and the leader of this process's
//     session, the pane's shell, a child of the tmux server), the pane:
//     tmux:SOCKET:PANE, guarded by the tmux server (its pid, from TMUX, and
//     start time), since a pane's id is never given to another pane while
//     the server runs and a new server on the same socket numbers its panes
//     again from %0. A terminal started from a pane (an xterm, an IDE)
//     inherits both variables, but its shell is not the server's child: it
//     is a terminal of its own, by its device;
//   - else the terminal device of stdin (/proc/self/fd/0, a pseudo-terminal
//     or a virtual console: terminalDevice): tty:/dev/pts/N or tty:/dev/ttyN,
//     guarded by the leader of this process's session (its pid and start
//     time), which is the shell the terminal was opened with: a terminal
//     opened later on the same device has another.
//
// The zero Place when neither can be read: then only the machine's record
// is used. Stdin is not checked to be a terminal here: atTerminal is.
func terminalPlace(d Deps) menu.Place {
	sid := 0
	if f, err := chromeproc.StatFields(nil, filepath.Join(d.ProcRoot, "self")); err == nil && len(f) >= 4 {
		if n, err := strconv.Atoi(f[3]); err == nil && n > 0 {
			sid = n
		}
	}
	if sid == 0 {
		return menu.Place{}
	}
	if socket, pane, ok := tmux.Current(d.Env); ok && pane != "" {
		if _, pid, _ := tmux.Server(d.Env); pid > 0 && parentOf(d.ProcRoot, sid) == pid {
			if g := processGuard(d.ProcRoot, pid); g != "" {
				return menu.Place{Key: "tmux:" + socket + ":" + pane, Guard: g}
			}
		}
	}
	dev, err := os.Readlink(filepath.Join(d.ProcRoot, "self", "fd", "0"))
	if err != nil || !terminalDevice(dev) {
		return menu.Place{}
	}
	g := processGuard(d.ProcRoot, sid)
	if g == "" {
		return menu.Place{}
	}
	return menu.Place{Key: "tty:" + dev, Guard: g}
}

// parentOf is the pid of the parent of the process pid, 0 when its stat
// cannot be read.
func parentOf(procRoot string, pid int) int {
	f, err := chromeproc.StatFields(nil, filepath.Join(procRoot, strconv.Itoa(pid)))
	if err != nil || len(f) < 2 {
		return 0
	}
	n, _ := strconv.Atoi(f[1])
	return n
}

// terminalDevice reports whether dev names a terminal a person types at:
// a pseudo-terminal, /dev/pts/N, or a virtual console, /dev/ttyN. Not
// /dev/null, /dev/tty (which is whichever terminal opens it) or a serial
// line.
func terminalDevice(dev string) bool {
	digits := func(s string) bool {
		return s != "" && strings.Trim(s, "0123456789") == ""
	}
	if n, ok := strings.CutPrefix(dev, "/dev/pts/"); ok {
		return digits(n)
	}
	n, ok := strings.CutPrefix(dev, "/dev/tty")
	return ok && digits(n)
}

// processGuard is PID:STARTTIME of the process pid, "" when it is gone,
// a zombie, or its stat cannot be read.
func processGuard(procRoot string, pid int) string {
	f, err := chromeproc.StatFields(nil, filepath.Join(procRoot, strconv.Itoa(pid)))
	if err != nil || len(f) < 20 || f[0] == "Z" {
		return ""
	}
	return strconv.Itoa(pid) + ":" + f[19]
}

// placeGone reports whether the terminal of a record is gone: the process
// its guard names is no longer running, or is another process with the
// same pid. A pane closed while its tmux server runs is not seen as gone:
// its record goes with the server, or when menu.MaxTerminals newer records
// push it out.
func placeGone(procRoot string) func(menu.Place) bool {
	return func(p menu.Place) bool {
		pidText, _, _ := strings.Cut(p.Guard, ":")
		pid, err := strconv.Atoi(pidText)
		return err != nil || pid <= 0 || processGuard(procRoot, pid) != p.Guard
	}
}

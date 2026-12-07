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
//   - inside tmux (TMUX and TMUX_PANE set), the pane: tmux:SOCKET:PANE,
//     guarded by the tmux server (its pid, from TMUX, and start time), since
//     a pane's id is never given to another pane while the server runs and
//     a new server on the same socket numbers its panes again from %0;
//   - else the terminal device of stdin (/proc/self/fd/0): tty:/dev/pts/N,
//     guarded by the leader of this process's session (its pid and start
//     time), which is the shell the terminal was opened with: a terminal
//     opened later on the same device has another.
//
// The zero Place when neither can be read: then only the machine's record
// is used. Stdin is not checked to be a terminal here: atTerminal is.
func terminalPlace(d Deps) menu.Place {
	if socket, pane, ok := tmux.Current(d.Env); ok && pane != "" {
		_, rest, _ := strings.Cut(d.Env["TMUX"], ",")
		pidText, _, _ := strings.Cut(rest, ",")
		if pid, err := strconv.Atoi(pidText); err == nil && pid > 0 {
			if g := processGuard(d.ProcRoot, pid); g != "" {
				return menu.Place{Key: "tmux:" + socket + ":" + pane, Guard: g}
			}
		}
	}
	dev, err := os.Readlink(filepath.Join(d.ProcRoot, "self", "fd", "0"))
	if err != nil || !strings.HasPrefix(dev, "/dev/") {
		return menu.Place{}
	}
	f, err := chromeproc.StatFields(nil, filepath.Join(d.ProcRoot, "self"))
	if err != nil || len(f) < 4 {
		return menu.Place{}
	}
	sid, err := strconv.Atoi(f[3])
	if err != nil || sid <= 0 {
		return menu.Place{}
	}
	g := processGuard(d.ProcRoot, sid)
	if g == "" {
		return menu.Place{}
	}
	return menu.Place{Key: "tty:" + dev, Guard: g}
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

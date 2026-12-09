package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/mithro/go-claude-profile/internal/launch"
	"github.com/mithro/go-claude-profile/internal/profile"
	"github.com/mithro/go-claude-profile/internal/sessions"
	"github.com/mithro/go-claude-profile/internal/tmux"
	"github.com/mithro/go-claude-profile/internal/tui"
	"github.com/mithro/go-claude-profile/internal/usage"
)

func init() {
	register(command{"suspend", "suspend a running session in its tmux pane (needs claude-suspend): suspend SESSION", func(args []string, d Deps) int {
		return cmdSuspendRestart("suspend", false, args, d)
	}})
	register(command{"restart", "suspend a running session and start it again at once (needs claude-suspend): restart SESSION", func(args []string, d Deps) int {
		return cmdSuspendRestart("restart", true, args, d)
	}})
}

func cmdSuspendRestart(name string, restart bool, args []string, d Deps) int {
	if len(args) == 1 && (args[0] == "-h" || args[0] == "--help") {
		fmt.Fprintf(d.Stdout, "usage: %s %s SESSION-UUID|SESSION-NAME|GENERATED-TITLE|PID\n", toolName, name)
		return exitOK
	}
	if len(args) != 1 || strings.HasPrefix(args[0], "-") {
		return fail(d, usage.Errorf("usage: %s %s SESSION-UUID|SESSION-NAME|GENERATED-TITLE|PID", toolName, name))
	}
	w, err := load(d)
	if err != nil {
		return fail(d, err)
	}
	s, err := findOneActive(d, w, args[0])
	if err != nil {
		return fail(d, err)
	}
	note, err := suspendSession(d, s, restart)
	if err != nil {
		// Not err itself: a failure is exit 1, never a usage error's 2.
		return fail(d, errors.New(err.Error()))
	}
	fmt.Fprintln(d.Stdout, note)
	return exitOK
}

// suspendResult is one of claude-suspend --json's objects; the keys are
// its interface.
type suspendResult struct {
	Pane      string `json:"pane"`
	Target    string `json:"target"`
	SessionID string `json:"session_id"`
	Result    string `json:"result"`
	Reason    string `json:"reason"`
}

// suspendSession suspends the running session s in its tmux pane through
// claude-suspend (with restart, and starts it again at once), and says what
// was done in one line. Any result but "suspended" is the error, with
// claude-suspend's reason.
func suspendSession(d Deps, s sessions.Session, restart bool) (string, error) {
	verb, done := "suspend", "suspended"
	if restart {
		verb, done = "restart", "restarted"
	}
	// The monitor knows nothing of reserved profiles: ask the profiles.
	if w, err := load(d); err != nil {
		return "", err
	} else if p, ok := profile.Find(w.profiles, s.Profile); !ok {
		return "", errors.New("unknown profile " + s.Profile)
	} else if p.Reserved() {
		return "", errors.New(s.Profile + " " + tui.ReservedNote)
	}
	if s.State != sessions.Running {
		return "", fmt.Errorf("%s: the session is not running", verb)
	}
	if s.Tmux == nil || s.Tmux.PaneID == "" {
		return "", errors.New("not in a tmux pane")
	}
	exe, err := d.LookPath("claude-suspend")
	if err != nil {
		return "", errors.New("needs claude-suspend (go-tmux-saver) on PATH")
	}
	// Pane IDs are per server, and claude-suspend reaches a server by its
	// -L name only: say which, so its config's default never decides.
	if filepath.Dir(s.Tmux.Socket) != tmux.SocketDir(d.Env, d.UID) {
		return "", fmt.Errorf("the pane is on tmux server %s, which claude-suspend cannot reach (only -L servers)", s.Tmux.Socket)
	}
	argv := []string{exe, "--socket", filepath.Base(s.Tmux.Socket), "--pane", s.Tmux.PaneID, "--json"}
	if restart {
		argv = append(argv, "--restart")
	}
	var out, errb bytes.Buffer
	runErr := d.Run(argv, launch.EnvList(d.Env), nil, &out, &errb)
	var rs []suspendResult
	if jerr := json.Unmarshal(bytes.TrimSpace(out.Bytes()), &rs); jerr != nil || len(rs) == 0 {
		msg := strings.TrimSpace(errb.String())
		switch {
		case msg != "":
		case runErr != nil:
			msg = runErr.Error()
		default:
			msg = "claude-suspend reported nothing"
		}
		return "", fmt.Errorf("%s: %s", verb, msg)
	}
	for _, r := range rs {
		if r.Result != "suspended" {
			reason := r.Reason
			if reason == "" {
				reason = r.Result
			}
			return "", errors.New(reason)
		}
	}
	title := s.Label
	if title == "" {
		title = s.ID
	}
	return done + " " + title, nil
}

// resumeSuspended resumes the suspended session s where it waits: an Enter
// sent to the placeholder in its pane. It needs no claude-suspend. The pane
// is asked for its process again and must still run the placeholder for s,
// or nothing is sent: the pane may since have been given back to a shell.
func resumeSuspended(d Deps, s sessions.Session) (string, error) {
	title := s.Label
	if title == "" {
		title = s.ID
	}
	if w, err := load(d); err != nil {
		return "", err
	} else if p, ok := profile.Find(w.profiles, s.Profile); !ok {
		return "", errors.New("unknown profile " + s.Profile)
	} else if p.Reserved() {
		return "", errors.New(s.Profile + " " + tui.ReservedNote)
	}
	if s.State != sessions.Suspended {
		return "", errors.New("resume: the session is not suspended")
	}
	if s.Tmux == nil || s.Tmux.PaneID == "" || s.Tmux.Socket == "" {
		return "", errors.New("not in a tmux pane")
	}
	refused := title + ": its pane no longer holds the placeholder; nothing sent"
	tmuxArgv := func(args ...string) []string {
		return append([]string{"tmux", "-S", s.Tmux.Socket}, args...)
	}
	var out, errb bytes.Buffer
	if err := d.Run(tmuxArgv("display-message", "-p", "-t", s.Tmux.PaneID, "#{pane_pid}"), launch.EnvList(d.Env), nil, &out, &errb); err != nil {
		return "", errors.New(refused)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(out.String()))
	if err != nil || !sessions.HoldsPlaceholder(d.ProcRoot, pid, s.ID) {
		return "", errors.New(refused)
	}
	errb.Reset()
	if err := d.Run(tmuxArgv("send-keys", "-t", s.Tmux.PaneID, "Enter"), launch.EnvList(d.Env), nil, &out, &errb); err != nil {
		msg := strings.TrimSpace(errb.String())
		if msg == "" {
			msg = err.Error()
		}
		return "", fmt.Errorf("resume %s: %s", title, msg)
	}
	return "resumed " + title, nil
}

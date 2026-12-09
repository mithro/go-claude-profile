package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/mithro/go-claude-profile/internal/launch"
	"github.com/mithro/go-claude-profile/internal/migrate"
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
	exe, err := canSuspend(d, s, verb)
	if err != nil {
		return "", err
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

// canSuspend is the path of claude-suspend, or why the session s cannot be
// suspended (verb: by suspend or restart), found without running anything.
func canSuspend(d Deps, s sessions.Session, verb string) (string, error) {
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
	return exe, nil
}

// errNoPlaceholder: the pane of a suspended session has been given back to
// something else (a shell) since it was found holding its placeholder.
var errNoPlaceholder = errors.New("its pane no longer holds the placeholder; nothing sent")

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
	refused := fmt.Errorf("%s: %w", title, errNoPlaceholder)
	tmuxArgv := func(args ...string) []string {
		return append([]string{"tmux", "-S", s.Tmux.Socket}, args...)
	}
	var out, errb bytes.Buffer
	if err := d.Run(tmuxArgv("display-message", "-p", "-t", s.Tmux.PaneID, "#{pane_pid}"), launch.EnvList(d.Env), nil, &out, &errb); err != nil {
		return "", refused
	}
	pid, err := strconv.Atoi(strings.TrimSpace(out.String()))
	if err != nil || !sessions.HoldsPlaceholder(d.ProcRoot, pid, s.ID) {
		return "", refused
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

// How long a suspended session's Claude gets to exit and leave its
// placeholder in its pane before a move gives up, and how often it is
// looked for meanwhile. Tests make them short.
var (
	moveWait = 30 * time.Second
	movePoll = 250 * time.Millisecond
)

// moveSession moves the session s to the profile to, as migrate --move
// does, and says what was done in one line. A running session is suspended
// first (claude-suspend) and, as a suspended one is, resumed afterwards in
// its pane: its placeholder runs claude-profile run -- --resume, which finds
// it in its new profile. A past one is only moved. Everything that would
// refuse it is checked before anything is suspended; a failure once it has
// been says what is true: the session is left suspended where it was.
func moveSession(d Deps, s sessions.Session, to string) (string, error) {
	title := s.Label
	if title == "" {
		title = s.ID
	}
	w, err := load(d)
	if err != nil {
		return "", err
	}
	src, ok := profile.Find(w.profiles, s.Profile)
	switch {
	case !ok:
		return "", errors.New("unknown profile " + s.Profile)
	case src.Reserved():
		return "", errors.New(s.Profile + " " + tui.ReservedNote)
	}
	dst, err := w.lookup(to)
	switch {
	case err != nil:
		return "", err
	case dst.Reserved():
		return "", errors.New(dst.Name + " " + tui.ReservedNote)
	case dst.Name == src.Name:
		return "", fmt.Errorf("%s is already in profile %s", title, dst.Name)
	}
	switch s.State {
	case sessions.Running:
		if _, err := canSuspend(d, s, "move"); err != nil {
			return "", err
		}
	case sessions.Suspended:
		if s.Tmux == nil || s.Tmux.PaneID == "" {
			return "", errors.New("not in a tmux pane")
		}
		fallthrough
	default:
		if pid, in, running := runningAnywhere(d, w, s.ID); running {
			return "", fmt.Errorf("%s is running (PID %d) in profile %s", title, pid, in)
		}
	}
	// migrate's plan reads only: what it would refuse (a destination that
	// has the session already) is refused before the suspend.
	hit, err := migrateSource(w, s.ID, src.Name)
	if err != nil {
		return "", err
	}
	if _, err := migrate.New(migrateRequest(w, src, dst, hit)); err != nil {
		return "", err
	}
	if !loggedIn(d, w, dst) {
		return "", fmt.Errorf("profile %s is not logged in: the session could not be resumed there (log it in with: CLAUDE_CONFIG_DIR=%s claude auth login)", dst.Name, dst.Dir)
	}

	parked := s
	if s.State == sessions.Running {
		if _, err := suspendSession(d, s, false); err != nil {
			return "", fmt.Errorf("moved nothing: %w", err)
		}
		if parked, err = awaitSuspended(d, w, s, title); err != nil {
			return "", fmt.Errorf("moved nothing: %w", err)
		}
	}
	leftIn := ""
	if parked.State == sessions.Suspended {
		leftIn = "; left suspended in " + src.Name
	}
	// Planned again: Claude may have written more as it exited.
	plan, err := migrate.New(migrateRequest(w, src, dst, hit))
	if err != nil {
		return "", fmt.Errorf("moved nothing: %w%s", err, leftIn)
	}
	if _, err := applyMigration(d, w, plan, src, dst, true); err != nil {
		var me *migrateError
		switch {
		case errors.As(err, &me) && me.moved:
			if parked.State == sessions.Suspended {
				return "", fmt.Errorf("%w; left suspended (Enter in its pane resumes it)", err)
			}
			return "", err
		case errors.As(err, &me) && me.copyLeft:
			return "", fmt.Errorf("not moved: %w%s", err, leftIn)
		}
		return "", fmt.Errorf("moved nothing: %w%s", err, leftIn)
	}
	done := "moved " + title + " to " + dst.Name
	if parked.State != sessions.Suspended {
		return done, nil
	}
	parked.Profile = dst.Name
	if _, err := resumeSuspended(d, parked); errors.Is(err, errNoPlaceholder) {
		return "", fmt.Errorf("%s, not resumed: %w; %s resume %s resumes it there", done, err, toolName, s.ID)
	} else if err != nil {
		return "", fmt.Errorf("%s, not resumed: %w; Enter in its pane resumes it in %s", done, err, dst.Name)
	}
	return done, nil
}

// awaitSuspended waits, at most moveWait, for the session s that has just
// been suspended to stop running and its placeholder to be in a pane, and
// gives the session as it is then.
func awaitSuspended(d Deps, w *world, s sessions.Session, title string) (sessions.Session, error) {
	deadline := time.Now().Add(moveWait)
	for {
		snap := sessions.Scan(w.profiles, d.ProcRoot, d.panes())
		running := slices.ContainsFunc(snap.Live, func(l sessions.Session) bool { return l.ID == s.ID })
		if !running {
			if i := slices.IndexFunc(snap.Suspended, func(p sessions.Session) bool { return p.ID == s.ID }); i >= 0 {
				p := snap.Suspended[i]
				p.Profile, p.Label = s.Profile, s.Label
				return p, nil
			}
		}
		if time.Now().After(deadline) {
			if running {
				return s, fmt.Errorf("%s is still running %s after it was suspended", title, moveWait)
			}
			return s, fmt.Errorf("%s has stopped, but no placeholder came up in its pane within %s", title, moveWait)
		}
		time.Sleep(movePoll)
	}
}

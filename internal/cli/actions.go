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
	if _, err := canSuspend(d, s, verb); err != nil {
		return "", err
	}
	// The screen's copy may be seconds old, and its pane may hold another
	// Claude since: found again, and its pane now is the one used.
	w, err := load(d)
	if err != nil {
		return "", err
	}
	if s, err = stillRunning(d, w, s, verb); err != nil {
		return "", err
	}
	exe, err := canSuspend(d, s, verb)
	if err != nil {
		return "", err
	}
	title := s.Label
	if title == "" {
		title = s.ID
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
	// What claude-suspend acted on is the session it names: one that is
	// not s means the pane held another between the scan and the suspend.
	for _, r := range rs {
		if r.SessionID != "" && r.SessionID != s.ID {
			if r.Result == "suspended" {
				return "", fmt.Errorf("%s: the pane held another session: %s %s, not %s", verb, done, r.SessionID, title)
			}
			return "", fmt.Errorf("%s: the pane holds another session (%s), not %s; nothing done", verb, r.SessionID, title)
		}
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
	return done + " " + title, nil
}

// stillRunning is the running session s found again by its ID, as it is
// now (its pane included), or why nothing is to be done to it: it no
// longer runs, or runs as another process than the one s was (a PID or a
// start that differs: it has been restarted), so what was chosen is not
// what is there. Its label is kept.
func stillRunning(d Deps, w *world, s sessions.Session, verb string) (sessions.Session, error) {
	title := s.Label
	if title == "" {
		title = s.ID
	}
	snap := sessions.Scan(w.profiles, d.ProcRoot, d.panes())
	// The same process first: the session may also be open elsewhere,
	// which the caller judges.
	i := slices.IndexFunc(snap.Live, func(l sessions.Session) bool { return l.ID == s.ID && l.PID == s.PID })
	if i < 0 {
		i = slices.IndexFunc(snap.Live, func(l sessions.Session) bool { return l.ID == s.ID })
	}
	switch {
	case i < 0 && slices.ContainsFunc(snap.Suspended, func(p sessions.Session) bool { return p.ID == s.ID }):
		return s, fmt.Errorf("%s: %s is suspended now, no longer running; nothing done", verb, title)
	case i < 0:
		return s, fmt.Errorf("%s: %s is no longer running; nothing done", verb, title)
	}
	now := snap.Live[i]
	if now.PID != s.PID || !now.StartedAt.Equal(s.StartedAt) {
		return s, fmt.Errorf("%s: %s now runs as another process (PID %d) than the one shown (PID %d); nothing done: choose it again", verb, title, now.PID, s.PID)
	}
	if s.Label != "" {
		now.Label = s.Label
	}
	return now, nil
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

// moveRefusal is moveSession's refusal of what the command would do when
// told to. The screens show the command whole, under the reason, which is
// short for that: what it rests on is the command's to say.
type moveRefusal struct{ reason, command string }

func (e *moveRefusal) Error() string { return e.reason + " " + e.command }

// moveSession moves the session s to the profile to, as migrate --move
// does, and says what was done in one line, the session's new owner
// included (ownerLine). A running session is suspended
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
	// What else has the session open: for a running one, any Claude but
	// its own (an entry that cannot be read counts as having it open).
	except := 0
	switch s.State {
	case sessions.Running:
		if _, err := canSuspend(d, s, "move"); err != nil {
			return "", err
		}
		// As it is now, not as the screen last saw it: the same process,
		// in the pane it is in now (suspendSession checks again).
		if s, err = stillRunning(d, w, s, "move"); err != nil {
			return "", err
		}
		if _, err := canSuspend(d, s, "move"); err != nil {
			return "", err
		}
		except = s.PID
	case sessions.Suspended:
		if s.Tmux == nil || s.Tmux.PaneID == "" {
			return "", errors.New("not in a tmux pane")
		}
	}
	if pid, in, unread, running := runningBesides(d, w, s.ID, except); unread {
		return "", fmt.Errorf("a running Claude (PID %d, in profile %s) may have %s open: its registry entry cannot be read", pid, in, title)
	} else if running && except != 0 {
		return "", fmt.Errorf("%s is also running elsewhere (PID %d, in profile %s)", title, pid, in)
	} else if running {
		return "", fmt.Errorf("%s is running (PID %d) in profile %s", title, pid, in)
	}
	// migrate's plan reads only: what it would refuse (a destination that
	// has the session already) is refused before the suspend.
	hit, err := migrateSource(w, s.ID, src.Name)
	if err != nil {
		return "", err
	}
	plan, err := migrate.New(migrateRequest(w, src, dst, hit))
	// Nor is a session put where that may be what keeps it, which the
	// command only warns of: here it is resumed at once, before anyone has
	// read a warning.
	why, _ := limitedRetention(dst, err)
	flag := " --allow-limited-retention"
	if err == nil {
		why, _ = unknownRetention(dst, plan)
		flag = ""
	}
	if why != "" {
		first := ""
		if s.State == sessions.Running {
			first = ", once it is suspended or has exited"
		}
		return "", &moveRefusal{"moved nothing: " + why + ". To move it all the same" + first + ":",
			fmt.Sprintf("%s migrate --move%s --to %s %s", toolName, flag, dst.Name, s.ID)}
	}
	if err != nil {
		return "", err
	}
	if !loggedIn(d, w, dst) {
		return "", fmt.Errorf("profile %s is not logged in: the session could not be resumed there (log it in with: CLAUDE_CONFIG_DIR=%s claude auth login)", dst.Name, dst.Dir)
	}

	parked := s
	if s.State == sessions.Running {
		// Taken before the suspend: the Claude that is waited for is this
		// one, not a later process given its PID.
		started, _ := sessions.StartTime(d.ProcRoot, s.PID)
		if _, err := suspendSession(d, s, false); err != nil {
			return "", fmt.Errorf("moved nothing: %w%s", err, nowNote(d, w, s.ID, src.Name, s.PID))
		}
		var ok bool
		if parked, ok = awaitSuspended(d, w, s, started); !ok {
			// What is true now, looked for again: its own Claude still
			// there, or another registered, or a placeholder come late.
			if now, alive := sessions.StartTime(d.ProcRoot, s.PID); alive && now == started {
				return "", fmt.Errorf("moved nothing: %s is still running %s after it was asked to stop; it may yet stop and wait in its pane", title, moveWait)
			}
			return "", fmt.Errorf("moved nothing: %s did not come to wait in its pane within %s%s", title, moveWait, nowNote(d, w, s.ID, src.Name, 0))
		}
	}
	// What is true of the session after a failure from here on, found
	// again, not assumed.
	now := func() string {
		if parked.State != sessions.Suspended {
			return ""
		}
		return nowNote(d, w, s.ID, src.Name, 0)
	}
	// Planned again: Claude may have written more as it exited.
	plan, err = migrate.New(migrateRequest(w, src, dst, hit))
	if err != nil {
		return "", fmt.Errorf("moved nothing: %w%s", err, now())
	}
	if _, err := applyMigration(d, w, plan, src, dst, true); err != nil {
		var me *migrateError
		switch {
		case errors.As(err, &me) && me.moved && len(me.left) == 0:
			// RemoveSource failed, yet nothing of it is left: it moved.
			return "", fmt.Errorf("moved %s to %s, but removing it from %s reported %v, though none of its files are left there; not resumed: %s resume %s resumes it in %s",
				title, dst.Name, src.Name, errors.Unwrap(me.err), toolName, s.ID, dst.Name)
		case errors.As(err, &me) && me.moved:
			// Not resumed: where it would resume is not certain while
			// part of it is in both.
			return "", fmt.Errorf("moved %s to %s, but not all of it could be removed from %s (%w); left there: %s; remove them before resuming it in %s",
				title, dst.Name, src.Name, errors.Unwrap(me.err), strings.Join(me.left, ", "), dst.Name)
		case errors.As(err, &me) && me.copyLeft:
			return "", fmt.Errorf("not moved: %w%s", err, now())
		}
		return "", fmt.Errorf("moved nothing: %w%s", err, now())
	}
	done := "moved " + title + " to " + dst.Name
	if line := ownerLine(plan.Owner, dst.Name, false); line != "" {
		done += " (owner " + line + ")"
	}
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

// runningBesides reports a live Claude, other than the process except (0:
// none left out), that has session id open in any profile, and in which;
// unread: its registry entry cannot be read, so it may have any session.
func runningBesides(d Deps, w *world, id string, except int) (pid int, in string, unread, running bool) {
	for _, p := range w.profiles {
		all := migrate.RunningSessionsExcept(p.Dir, d.ProcRoot, except)
		if pid, ok := all[id]; ok {
			return pid, p.Name, false, true
		}
		if pid, ok := all[migrate.AnySession]; ok {
			return pid, p.Name, true, true
		}
	}
	return 0, "", false, false
}

// nowNote is what is true of session id now, after a move from profile
// from failed, as the end of the note: left suspended, started again (by
// another process than ignore), or neither.
func nowNote(d Deps, w *world, id, from string, ignore int) string {
	snap := sessions.Scan(w.profiles, d.ProcRoot, d.panes())
	for _, l := range snap.Live {
		if l.ID == id {
			if l.PID == ignore {
				return "" // still running as it was: nothing to add
			}
			return fmt.Sprintf("; it was started again (PID %d) in %s", l.PID, l.Profile)
		}
	}
	if slices.ContainsFunc(snap.Suspended, func(p sessions.Session) bool { return p.ID == id }) {
		return "; left suspended in " + from + "; Enter in its pane resumes it"
	}
	return "; it is neither running nor suspended now"
}

// awaitSuspended waits, at most moveWait, for the session s that has just
// been suspended to stop running and its placeholder to be in a pane, and
// gives the session as it is then; ok is false when the wait is over first.
// Stopped means out of the registry and its process (s.PID, which started
// at started) gone.
func awaitSuspended(d Deps, w *world, s sessions.Session, started string) (_ sessions.Session, ok bool) {
	deadline := time.Now().Add(moveWait)
	for {
		snap := sessions.Scan(w.profiles, d.ProcRoot, d.panes())
		running := slices.ContainsFunc(snap.Live, func(l sessions.Session) bool { return l.ID == s.ID })
		if s.PID > 0 {
			if now, alive := sessions.StartTime(d.ProcRoot, s.PID); alive && now == started {
				running = true
			}
		}
		if !running {
			if i := slices.IndexFunc(snap.Suspended, func(p sessions.Session) bool { return p.ID == s.ID }); i >= 0 {
				p := snap.Suspended[i]
				p.Profile, p.Label = s.Profile, s.Label
				return p, true
			}
		}
		if time.Now().After(deadline) {
			return s, false
		}
		time.Sleep(movePoll)
	}
}

package cli

import (
	"errors"
	"fmt"
	"os"
	"os/signal"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/mithro/go-claude-profile/internal/sessions"
	"github.com/mithro/go-claude-profile/internal/tui"
)

// runAction does a background action and gives the message that ends it:
// MsgDone, or the limits form's values. Tests put a slow one in its place.
var runAction = func(d Deps, a tui.Action) any {
	if a.Kind == tui.ActLimits && a.Limits == nil {
		// L: the form's values first (tui.MsgLimitsForm), or why
		// there is no form (MsgDone). Its Enter comes back here
		// with the values to set.
		return limitsForm(d, a)
	}
	if a.Kind == tui.ActMove {
		note, err := moveSession(d, a.Session, a.To)
		var no *moveRefusal
		if errors.As(err, &no) {
			return tui.MsgDone{Session: a.Session.ID, Note: no.reason, Command: no.command}
		}
		if err != nil {
			note = err.Error()
		}
		return tui.MsgDone{Session: a.Session.ID, Note: note}
	}
	return tui.MsgDone{Session: a.Session.ID, Note: sessionAction(d, a)}
}

// backgroundActions are the session actions a screen has started in the
// background. The screen refuses another while one runs, and refuses to be
// left by a key; a signal or the terminal going away ends it all the same,
// and then its caller waits (end) before the process ends: a move cut off
// would leave a session's files half moved.
type backgroundActions struct {
	wg      sync.WaitGroup
	mu      sync.Mutex
	running map[int]string // "<action> of <session>", by start
	next    int
	late    []string // notes the screen was gone for
	held    chan os.Signal
}

// endingSignals are the signals that would end the process.
var endingSignals = []os.Signal{syscall.SIGTERM, syscall.SIGHUP, syscall.SIGINT, syscall.SIGQUIT}

// hold catches the signals that would end the process, from before the
// screen comes up until end: the screen ends on one, and no second one
// (a tmux window closed sends SIGHUP more than once, a Ctrl-C at the
// terminal given back) ends the process while an action is waited for.
// One ignored as the process started stays ignored.
func (b *backgroundActions) hold() {
	b.held = make(chan os.Signal, 1) // the first is kept; later ones are dropped
	for _, sig := range endingSignals {
		if !signal.Ignored(sig) {
			signal.Notify(b.held, sig)
		}
	}
}

// raiseSignal ends the process as sig would have; tests put a recorder in
// its place.
var raiseSignal = func(sig os.Signal) {
	signal.Reset(sig)
	if syscall.Kill(os.Getpid(), sig.(syscall.Signal)) == nil {
		time.Sleep(time.Second)
	}
}

// start runs a, chosen in a screen (a.Background()), in a goroutine, so
// that the screen goes on while it runs, and sends the message that ends
// it on the screen's messages. send reports whether the screen took it; it
// must not block the screen's loop, and must give up once the screen has
// gone. A note the screen did not take is kept for end.
func (b *backgroundActions) start(d Deps, a tui.Action, send func(any) bool) {
	title := a.Session.Label
	if title == "" {
		title = a.Session.ID
	}
	b.mu.Lock()
	if b.running == nil {
		b.running = map[int]string{}
	}
	n := b.next
	b.next++
	b.running[n] = tui.ActionName(a.Kind) + " of " + title
	b.mu.Unlock()
	b.wg.Add(1)
	go func() {
		defer b.wg.Done()
		msg := runAction(d, a)
		b.mu.Lock()
		delete(b.running, n)
		b.mu.Unlock()
		if send(msg) {
			return
		}
		if done, ok := msg.(tui.MsgDone); ok {
			b.addLate(strings.TrimSpace(done.Note + " " + done.Command))
		}
	}()
}

// addLate keeps a note the screen did not show, to be said on stderr.
func (b *backgroundActions) addLate(note string) {
	if note == "" {
		return
	}
	b.mu.Lock()
	b.late = append(b.late, note)
	b.mu.Unlock()
}

// release stops catching the ending signals, as before hold, and gives the
// first that came while they were caught (nil for none); none is kept for
// later. The picker lets them go while $EDITOR has the terminal (nothing
// runs then: no settings while an action does), so that one sent meanwhile
// is not swallowed, nor an editor's Ctrl-C taken later for one.
func (b *backgroundActions) release() os.Signal {
	if b.held == nil {
		return nil
	}
	signal.Stop(b.held)
	var first os.Signal
	select {
	case first = <-b.held:
	default:
	}
	b.held = nil
	return first
}

// end is called once the screen has gone and its send gives up. It says
// on stderr what is still running, waits for it with no time limit (a
// move must finish), takes what drain (nil for none) finds the screen did
// not read, and says on stderr what each action the screen did not show
// did. Then it stops catching the signals, and gives the signal the
// process is to end as, once the caller has put things back (nil for
// none): endedBy, the one that ended the screen while an action ran
// (Action.Signal: known then, though the action may be over by now), else
// the first that came while an action was waited for.
func (b *backgroundActions) end(d Deps, drain func(), endedBy os.Signal) os.Signal {
	b.mu.Lock()
	var waiting []string
	for _, what := range b.running {
		waiting = append(waiting, what)
	}
	b.mu.Unlock()
	slices.Sort(waiting)
	for _, what := range waiting {
		fmt.Fprintf(d.Stderr, "%s: waiting for %s to finish…\n", toolName, what)
	}
	b.wg.Wait()
	if drain != nil {
		drain()
	}
	b.mu.Lock()
	for _, note := range b.late {
		fmt.Fprintf(d.Stderr, "%s: %s\n", toolName, note)
	}
	b.late = nil
	b.mu.Unlock()
	first := b.release()
	switch {
	case endedBy != nil:
		return endedBy
	case first != nil && len(waiting) > 0:
		return first
	}
	return nil
}

// sessionAction does a, any but a move, and says what was done, or why not, in one line.
func sessionAction(d Deps, a tui.Action) string {
	switch a.Kind {
	case tui.ActResume:
		if a.Session.State == sessions.Suspended {
			note, err := resumeSuspended(d, a.Session)
			if err != nil {
				return err.Error()
			}
			return note
		}
	case tui.ActLimits:
		note, err := applyLimits(d, a)
		if err != nil {
			return err.Error()
		}
		return note
	case tui.ActRestart:
		// A suspended session is restarted by resuming it: the Claude
		// the placeholder starts is the installed one, with the
		// profile's settings as they are now.
		if a.Session.State == sessions.Suspended {
			note, err := resumeSuspended(d, a.Session)
			if err != nil {
				return err.Error()
			}
			return "restarted " + strings.TrimPrefix(note, "resumed ")
		}
		note, err := suspendSession(d, a.Session, true)
		if err != nil {
			return err.Error()
		}
		return note
	case tui.ActSuspend:
		note, err := suspendSession(d, a.Session, false)
		if err != nil {
			return err.Error()
		}
		return note
	}
	return tui.ActionName(a.Kind) + ": not yet"
}

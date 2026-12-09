package cli

import (
	"fmt"
	"sync"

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
	return tui.MsgDone{Session: a.Session.ID, Note: sessionAction(d, a)}
}

// backgroundActions are the session actions a screen has started in the
// background. The screen refuses another while one runs, and refuses to be
// left by a key; a signal or the terminal going away ends it all the same,
// and then its caller waits (finish) before the process ends: a move cut
// off would leave a session's files half moved.
type backgroundActions struct {
	wg   sync.WaitGroup
	mu   sync.Mutex
	late []string // notes the screen was gone for
}

// start runs a, chosen in a screen (a.Background()), in a goroutine, so
// that the screen goes on while it runs, and sends the message that ends
// it on the screen's messages. send reports whether the screen took it; it
// must not block the screen's loop, and must give up once the screen has
// gone. A note the screen did not take is kept for finish.
func (b *backgroundActions) start(d Deps, a tui.Action, send func(any) bool) {
	b.wg.Add(1)
	go func() {
		defer b.wg.Done()
		msg := runAction(d, a)
		if send(msg) {
			return
		}
		if done, ok := msg.(tui.MsgDone); ok && done.Note != "" {
			b.mu.Lock()
			b.late = append(b.late, done.Note)
			b.mu.Unlock()
		}
	}()
}

// finish waits, with no time limit, for every action started, once the
// screen has gone (its send gives up), and says on stderr what each the
// screen did not show did.
func (b *backgroundActions) finish(d Deps) {
	b.wg.Wait()
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, note := range b.late {
		fmt.Fprintf(d.Stderr, "%s: %s\n", toolName, note)
	}
	b.late = nil
}

// sessionAction does a and says what was done, or why not, in one line.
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
	case tui.ActMove:
		note, err := moveSession(d, a.Session, a.To)
		if err != nil {
			return err.Error()
		}
		return note
	case tui.ActSuspend, tui.ActRestart:
		note, err := suspendSession(d, a.Session, a.Kind == tui.ActRestart)
		if err != nil {
			return err.Error()
		}
		return note
	}
	return tui.ActionName(a.Kind) + ": not yet"
}

package cli

import (
	"github.com/mithro/go-claude-profile/internal/sessions"
	"github.com/mithro/go-claude-profile/internal/tui"
)

// background runs a session action chosen in a screen (a.Background()) in
// a goroutine, so that the screen goes on while it runs, and sends its one
// line on the screen's messages as tui.MsgDone when it ends. The screen
// refuses another until then. send must not block the screen's loop, and
// must give up once the screen has gone.
func background(d Deps, a tui.Action, send func(any)) {
	go func() {
		if a.Kind == tui.ActLimits && a.Limits == nil {
			// L: the form's values first (tui.MsgLimitsForm), or why
			// there is no form (MsgDone). Its Enter comes back here
			// with the values to set.
			send(limitsForm(d, a))
			return
		}
		send(tui.MsgDone{Session: a.Session.ID, Note: sessionAction(d, a)})
	}()
}

// sessionAction does a and says what was done, or why not, in one line.
func sessionAction(d Deps, a tui.Action) string {
	// Each action is added here as it is made (resume of a suspended
	// session, limits, move); until then it does nothing and says so.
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
	case tui.ActSuspend, tui.ActRestart:
		note, err := suspendSession(d, a.Session, a.Kind == tui.ActRestart)
		if err != nil {
			return err.Error()
		}
		return note
	}
	return tui.ActionName(a.Kind) + ": not yet"
}

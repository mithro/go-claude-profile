package cli

import (
	"testing"
	"time"

	"github.com/mithro/go-claude-profile/internal/sessions"
	"github.com/mithro/go-claude-profile/internal/tui"
)

// An action chosen in a screen ends with one MsgDone for its session, with
// what was done or why not; one not made (the resume of a session that is
// not suspended reaches no action here) says so rather than doing anything.
func TestBackgroundEndsWithMsgDone(t *testing.T) {
	for kind, note := range map[tui.ActionKind]string{tui.ActResume: "resume: not yet", tui.ActMove: "HOME is not set"} {
		got := make(chan any, 2)
		a := tui.Action{Kind: kind, Keeps: true, Session: sessions.Session{ID: "id-1"}}
		if !a.Background() {
			t.Fatalf("%v is not a background action", kind)
		}
		new(backgroundActions).start(Deps{}, a, func(msg any) bool { got <- msg; return true })
		select {
		case msg := <-got:
			if want := (tui.MsgDone{Session: "id-1", Note: note}); msg != want {
				t.Errorf("%v: %#v, want %#v", kind, msg, want)
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("%v: no MsgDone", kind)
		}
	}
}

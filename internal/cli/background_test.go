package cli

import (
	"testing"
	"time"

	"github.com/mithro/go-claude-profile/internal/sessions"
	"github.com/mithro/go-claude-profile/internal/tui"
)

// An action chosen in a screen ends with one MsgDone for its session; one
// not made yet says so rather than doing anything.
func TestBackgroundEndsWithMsgDone(t *testing.T) {
	for _, kind := range []tui.ActionKind{tui.ActSuspend, tui.ActResume, tui.ActRestart, tui.ActLimits, tui.ActMove} {
		got := make(chan any, 2)
		a := tui.Action{Kind: kind, Keeps: true, Session: sessions.Session{ID: "id-1"}}
		if !a.Background() {
			t.Fatalf("%v is not a background action", kind)
		}
		background(Deps{}, a, func(msg any) { got <- msg })
		select {
		case msg := <-got:
			want := tui.MsgDone{Session: "id-1", Note: tui.ActionName(kind) + ": not yet"}
			if msg != want {
				t.Errorf("%v: %#v, want %#v", kind, msg, want)
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("%v: no MsgDone", kind)
		}
	}
}

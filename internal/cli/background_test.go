package cli

import (
	"io"
	"os"
	"syscall"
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

// The signal that ended a screen while an action ran is the one the
// process ends as, though the action is over by the time end looks.
func TestEndGivesTheSignalThatEndedABusyScreen(t *testing.T) {
	var b backgroundActions
	if sig := b.end(Deps{Stderr: io.Discard}, nil, syscall.SIGTERM); sig != syscall.SIGTERM {
		t.Errorf("ends as %v, want SIGTERM", sig)
	}
	// Nothing ended it, nothing was waited for: nothing to end as.
	if sig := b.end(Deps{Stderr: io.Discard}, nil, nil); sig != nil {
		t.Errorf("ends as %v", sig)
	}
}

// release gives the signal caught before it, and keeps none: one caught
// before the picker let the signals go (for $EDITOR) never becomes, after
// hold again, the one the process ends as.
func TestReleaseKeepsNoSignalForLater(t *testing.T) {
	var b backgroundActions
	b.hold()
	if err := syscall.Kill(os.Getpid(), syscall.SIGINT); err != nil {
		t.Fatal(err)
	}
	var sig os.Signal
	for end := time.Now().Add(5 * time.Second); sig == nil && time.Now().Before(end); time.Sleep(time.Millisecond) {
		select {
		case sig = <-b.held:
		default:
		}
	}
	if sig != syscall.SIGINT {
		t.Fatalf("caught %v", sig)
	}
	b.held <- sig // as if not yet read
	if got := b.release(); got != syscall.SIGINT || b.held != nil {
		t.Errorf("release = %v", got)
	}
	b.hold()
	b.running = map[int]string{0: "move of x"} // as if one were waited for
	if got := b.end(Deps{Stderr: io.Discard}, nil, nil); got != nil {
		t.Errorf("ends as %v, caught before the release", got)
	}
}

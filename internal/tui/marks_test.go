package tui

import "github.com/mithro/go-claude-profile/internal/marks"

// The symbols the tests look for, read from the table the screens draw
// from, so a change of a mark there is not a failure here.
var (
	symBusy      = marks.For(marks.Busy).Text
	symIdle      = marks.For(marks.Idle).Text
	symWaiting   = marks.For(marks.Waiting).Text
	symSuspended = marks.For(marks.Suspended).Text
	symNone      = marks.For(marks.Past).Text
	symOutdated  = marks.Outdated.Text
	symRemote    = marks.Remote.Text
)

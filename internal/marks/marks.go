// Package marks is the one table of a session's status marks and their
// colours, for the monitor and the picker, so the two cannot drift apart.
package marks

import (
	"time"

	"github.com/mithro/go-claude-profile/internal/sessions"
)

// State is what a session looks like in a row.
type State int

const (
	Busy      State = iota // running, working now
	Idle                   // running, waiting for the user
	IdleLong               // idle for IdleLongAfter or more
	Waiting                // waiting for an answer or a permission
	Suspended              // suspended in a tmux pane
	Past                   // not running
)

// IdleLongAfter is how long a session idles before it is drawn faint. It is
// the picker's existing threshold, sessions.FreshFor. (The brief names it
// IdleLong, which is also the State: the two cannot share a name.)
const IdleLongAfter = sessions.FreshFor

// Mark is a symbol and the SGR parameters it is drawn with.
type Mark struct{ Text, SGR string }

var table = [...]Mark{
	Busy:      {"●", "33"},
	Idle:      {"◐", "32"},
	IdleLong:  {"◐", "32;2"},
	Waiting:   {"◐", "1;31"},
	Suspended: {"‖", "36"},
	Past:      {"○", "2"},
}

// Marks beside a session's state, not states themselves.
var (
	Outdated     = Mark{"▲", "33"}
	Remote       = Mark{"⇄", "35"}
	RemoteFailed = Mark{"✗", "1;31"}
)

// For is the mark of a state.
func For(s State) Mark { return table[s] }

// Of works out a session's state from Claude Code's status word, whether it
// is suspended or past, and how long a running, not-busy session has been
// idle. Past wins over everything, then suspended. An idleFor is taken as it
// is (zero is not long). A session whose status has no time is not known
// to be recent: IdleFor turns that into a long idle, as Session.Fresh does.
func Of(status string, suspended, past bool, idleFor time.Duration) State {
	switch {
	case past:
		return Past
	case suspended:
		return Suspended
	case status == "busy":
		return Busy
	case status == "waiting":
		return Waiting
	case idleFor >= IdleLongAfter:
		return IdleLong
	}
	return Idle
}

// Line is one row of the legend.
type Line = struct {
	Mark          Mark
	Word, Meaning string
}

// Legend is one line per state, in the order of the states, for both help
// screens.
func Legend() []struct {
	Mark          Mark
	Word, Meaning string
} {
	return []Line{
		{For(Busy), "busy", "running, and working now"},
		{For(Idle), "idle", "running, waiting for you"},
		{For(IdleLong), "idle", "idle for over 15 minutes"},
		{For(Waiting), "waiting", "waiting for an answer or a permission"},
		{For(Suspended), "suspended", "suspended in a tmux pane"},
		{For(Past), "past", "not running; can be resumed"},
	}
}

// IdleFor is how long a session has been in its status at now. A status with
// no time is as old as can be (IdleLongAfter), because Session.Fresh does
// not call such a session fresh, and the picker drew it faint; this keeps
// that.
func IdleFor(s sessions.Session, now time.Time) time.Duration {
	if s.StatusAt.IsZero() {
		return IdleLongAfter
	}
	return now.Sub(s.StatusAt)
}

// OfSession is the state of a session the picker lists: one that is
// neither running nor suspended is past. Its idle time is IdleFor's, so a
// zero StatusAt is a long idle, as with Session.Fresh.
func OfSession(s sessions.Session, now time.Time) State {
	past := s.State != sessions.Running && s.State != sessions.Suspended
	return Of(s.Status, s.State == sessions.Suspended, past, IdleFor(s, now))
}

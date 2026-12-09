package tui

import (
	"github.com/mithro/go-claude-profile/internal/sessions"
	"github.com/mithro/go-claude-profile/internal/term"
)

// MoveBox is the move of one session to another profile, in a box over
// the screen: first the profiles it can go to, then the question, "Move
// <label> from <a> to <b>?". The screens return ActAsk each time it shows
// something new to answer, so nothing typed before it is drawn answers it.
// The go-ahead is Enter alone, as migrate's is a key no text holds: no y,
// and no letter does anything there. Esc, at either step, moves nothing.
type MoveBox struct {
	Session sessions.Session
	From    string
	dests   []MigrateProfile
	Cur     int
	asking  bool
}

// destinations are the profiles a session of profile from can be put in:
// not reserved, not its own (migrate's picker's rule).
func destinations(profiles []MigrateProfile, from string) []MigrateProfile {
	var out []MigrateProfile
	for _, p := range profiles {
		if !p.Reserved && p.Name != from {
			out = append(out, p)
		}
	}
	return out
}

// newMoveBox is the move of s, in profile from, to one of profiles that
// migrate would put it in and that is logged in (has an account: the
// session is resumed there). With none, it is nil and note says so.
func newMoveBox(s sessions.Session, from string, profiles []MigrateProfile) (box *MoveBox, note string) {
	var dests []MigrateProfile
	for _, p := range destinations(profiles, from) {
		if p.Account != "" {
			dests = append(dests, p)
		}
	}
	if len(dests) == 0 {
		return nil, "move: there is no other profile, logged in, to move it to"
	}
	return &MoveBox{Session: s, From: from, dests: dests}, ""
}

// To is the profile chosen, or that the cursor is on.
func (b *MoveBox) To() string { return b.dests[b.Cur].Name }

// Question is what the box asks before the move.
func (b *MoveBox) Question() string {
	return "Move " + sessionTitle(b.Session) + " from " + b.From + " to " + b.To() + "?"
}

// Key applies a key. ask: the question has come up; to: Enter answered
// it, and the session is to be moved there; closed: the box is done,
// moved or not. A pasted key is no key.
func (b *MoveBox) Key(k term.Key) (ask bool, to string, closed bool) {
	if k.Paste {
		return false, "", false
	}
	if k.Type == term.KeyEsc {
		return false, "", true
	}
	if b.asking {
		if k.Type == term.KeyEnter {
			return false, b.To(), true
		}
		return false, "", false
	}
	switch {
	case k.Type == term.KeyUp, k.Type == term.KeyRune && k.Rune == 'k':
		b.Cur = max(b.Cur-1, 0)
	case k.Type == term.KeyDown, k.Type == term.KeyRune && k.Rune == 'j':
		b.Cur = min(b.Cur+1, len(b.dests)-1)
	case k.Type == term.KeyEnter:
		b.asking = true
		return true, "", false
	}
	return false, "", false
}

func (b *MoveBox) title() string { return "move " + sessionTitle(b.Session) + " to" }

// boxWidth is the box's fixed width, the same at both steps: the widest of
// its title, its profiles and the longest question, at most width.
func (b *MoveBox) boxWidth(width int) int {
	w := term.Width(" " + b.title() + " ")
	for i, p := range b.dests {
		w = max(w, term.Width(b.row(p).head+b.row(p).rest))
		q := MoveBox{Session: b.Session, From: b.From, dests: b.dests, Cur: i}
		w = max(w, term.Width(q.Question()))
	}
	return max(min(w+4, width), 0)
}

func (b *MoveBox) row(p MigrateProfile) boxRow {
	return boxRow{head: term.Printable(p.Name), rest: "  " + term.Printable(p.Account), sgr: "2"}
}

// drawIn is the box no wider than width, in at most height lines.
func (b *MoveBox) drawIn(width, height int, colour bool) []string {
	bw := b.boxWidth(width)
	iw := bw - 4
	if b.asking {
		rows := []boxRow{{head: term.Truncate(term.Printable(b.Question()), iw)}}
		return drawBox("move", rows, -1, bw, height, colour)
	}
	rows := make([]boxRow, len(b.dests))
	for i, p := range b.dests {
		r := b.row(p)
		r.head = term.Truncate(r.head, iw)
		r.rest = term.Fit(r.rest, iw-term.Width(r.head))
		rows[i] = r
	}
	return drawBox(b.title(), rows, b.Cur, bw, height, colour)
}

// Lines is the box no wider than width, plain.
func (b *MoveBox) Lines(width int) []string {
	return b.drawIn(width, len(b.dests)+2, false)
}

// over puts the box on lines[first:last] as Menu.over puts a menu.
func (b *MoveBox) over(lines []string, first, last, anchor, width int, colour bool) {
	placeBox(lines, b.drawIn(width-1, last-first, colour), b.boxWidth(width-1), first, last, anchor, width)
}

// Foot is the footer while the box is open, in the longest form that fits
// w: at the question, the question itself.
func (b *MoveBox) Foot(w int) string {
	forms := []string{" ↑↓ choose the profile  Enter  Esc moves nothing", " ↑↓  Enter  Esc", " Esc"}
	if b.asking {
		forms = []string{" " + b.Question() + "  Enter moves it  Esc: no", " Enter moves it  Esc: no", " Enter  Esc"}
	}
	for _, f := range forms {
		if term.Width(f) <= w {
			return f
		}
	}
	return " Esc"
}

// moveKey is a key while a screen's move box is open (now is its session
// as the screen has it now, nil for gone): the action that moves it, an
// ActAsk when the question comes up, or none. A box whose session has
// ended or changed closes, with the note, and does nothing.
func moveKey(box **MoveBox, running *actionRunning, note *string, now *sessions.Session, k term.Key) Action {
	b := *box
	if stale := staleNote(now, b.Session); stale != "" {
		*box, *note = nil, stale
		return Action{}
	}
	ask, to, closed := b.Key(k)
	switch {
	case ask:
		return Action{Kind: ActAsk}
	case !closed:
		return Action{}
	}
	*box = nil
	if to == "" {
		*note = "move: nothing moved"
		return Action{}
	}
	act, busy := running.start(ActMove, b.From, *now)
	*note = busy
	act.To = to
	if busy != "" {
		return Action{}
	}
	return act
}

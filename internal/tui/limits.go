package tui

import (
	"fmt"
	"strings"

	"github.com/mithro/go-claude-profile/internal/sessions"
	"github.com/mithro/go-claude-profile/internal/slice"
	"github.com/mithro/go-claude-profile/internal/term"
)

// MsgLimitsForm opens the limits form of Session (in Profile): Values are
// the limits in force on its own scope and Slice its profile's slice's, by
// property (slice.Props), as slice.ParseLimit writes them. It is the answer
// to an ActLimits with no Limits, which asks for it; the action is still
// running (one at a time) until the form is left or what it set is done.
type MsgLimitsForm struct {
	Session       sessions.Session
	Profile       string
	Scope         string // the scope the values were read from
	Values, Slice map[string]string
}

// The form's cells: the property, its value as typed, and the slice's
// (" (slice infinity)" at most), then a mark. Their widths are fixed, so
// typing moves nothing; a value longer than its cell shows its end.
const (
	limitNameW  = 13 // MemorySwapMax
	limitValueW = 9  // infinity_ (the cursor's line)
	limitSliceW = 16 // (slice infinity)
	limitBase   = limitNameW + 1 + limitValueW + 1 + limitSliceW
	warnAbove   = " ! above the profile's limit"
	warnInvalid = " ✗ not a value it takes"
)

// LimitsForm is the limits of one running session's own scope, one line a
// property, the cursor's line the one typed into. Enter gives the values
// changed; Esc leaves.
type LimitsForm struct {
	Session       sessions.Session
	Profile       string
	Scope         string
	Values, Slice map[string]string
	text          []string // as typed, by slice.Props
	Cur           int
}

// NewLimitsForm is the form msg opens, filled with the values in force.
func NewLimitsForm(msg MsgLimitsForm) *LimitsForm {
	f := &LimitsForm{Session: msg.Session, Profile: msg.Profile, Scope: msg.Scope, Values: msg.Values, Slice: msg.Slice}
	for _, p := range slice.Props {
		f.text = append(f.text, msg.Values[p])
	}
	return f
}

// check is line i's value as it would be set, or why it cannot be
// (slice.ParseLiveLimit: a size's unit, the floor). The value in force,
// untouched, is taken as it is: it is not set again, whatever set it.
func (f *LimitsForm) check(i int) (string, error) {
	p := slice.Props[i]
	if v, ok := f.Values[p]; ok && f.text[i] == v {
		return v, nil
	}
	return slice.ParseLiveLimit(p, f.text[i])
}

// above reports whether line i's value is above the profile's slice's. No
// limit of its own (infinity) is not: the profile's is then the one that
// holds.
func (f *LimitsForm) above(i int) bool {
	v, err := f.check(i)
	return err == nil && v != slice.Infinity && slice.Above(slice.Props[i], v, f.Slice[slice.Props[i]])
}

// Key applies a key. With closed, the form is done: changed is what Enter
// set (nil for Esc, empty when nothing differs from the values in force).
// Enter with a value that does not parse leaves the form open on it.
func (f *LimitsForm) Key(k term.Key) (changed map[string]string, closed bool) {
	n := len(slice.Props)
	switch k.Type {
	case term.KeyEsc:
		return nil, true
	case term.KeyUp, term.KeyBackTab:
		f.Cur = (f.Cur + n - 1) % n
	case term.KeyDown, term.KeyTab:
		f.Cur = (f.Cur + 1) % n
	case term.KeyBackspace:
		if r := []rune(f.text[f.Cur]); len(r) > 0 {
			f.text[f.Cur] = string(r[:len(r)-1])
		}
	case term.KeyCtrlU:
		f.text[f.Cur] = ""
	case term.KeyRune:
		f.text[f.Cur] += string(k.Rune)
	case term.KeyEnter:
		changed = map[string]string{}
		for i, p := range slice.Props {
			v, err := f.check(i)
			if err != nil {
				f.Cur = i
				return nil, false
			}
			if v != f.Values[p] {
				changed[p] = v
			}
		}
		return changed, true
	}
	return nil, false
}

// boxWidth is the form's fixed width: every cell and the longest mark, at
// most width.
func (f *LimitsForm) boxWidth(width int) int {
	return max(min(limitBase+term.Width(warnAbove)+4, width), 0)
}

// title is the box's.
func (f *LimitsForm) title() string { return "limits of " + sessionTitle(f.Session) }

// rows are the form's lines in a box bw wide.
func (f *LimitsForm) rows(bw int) []boxRow {
	iw := bw - 4
	rows := make([]boxRow, len(slice.Props))
	for i, p := range slice.Props {
		shown := f.text[i]
		if i == f.Cur {
			shown += "_"
		}
		head := term.Fit(p, limitNameW) + " " + term.FitLeft(shown, limitValueW) +
			" " + term.Fit("(slice "+f.Slice[p]+")", limitSliceW)
		// One column is always left for a mark's sign: on the monitor's
		// narrowest screen the slice's cell gives it up.
		head = term.Truncate(head, min(max(iw-1, 0), limitBase))
		rows[i] = boxRow{head: head}
		mark := ""
		if _, err := f.check(i); err != nil {
			mark = warnInvalid
		} else if f.above(i) {
			mark = warnAbove
		}
		// On a narrow screen the mark is its sign alone; the footer says
		// the rest for the cursor's line.
		if room := iw - term.Width(head); mark != "" && room < term.Width(mark) {
			sign := []rune(strings.TrimSpace(mark))[:1]
			switch {
			case room >= 2:
				mark = " " + string(sign)
			case room == 1:
				mark = string(sign)
			default:
				mark = ""
			}
		}
		if mark != "" {
			rows[i].rest, rows[i].sgr = mark, "1"
		}
	}
	return rows
}

// drawIn is the form as a box no wider than width, in at most height lines
// (drawBox).
func (f *LimitsForm) drawIn(width, height int, colour bool) []string {
	bw := f.boxWidth(width)
	return drawBox(f.title(), f.rows(bw), f.Cur, bw, height, colour)
}

// Lines is the form as a box no wider than width, plain.
func (f *LimitsForm) Lines(width int) []string {
	return f.drawIn(width, len(slice.Props)+2, false)
}

// over puts the form on lines[first:last] as Menu.over puts a menu.
func (f *LimitsForm) over(lines []string, first, last, anchor, width int, colour bool) {
	placeBox(lines, f.drawIn(width-1, last-first, colour), f.boxWidth(width-1), first, last, anchor, width)
}

// Foot is the footer while the form is open: why the cursor's value (else
// another line's) is not taken, that it is above the profile's limit, or
// the keys, in the longest form that fits w.
func (f *LimitsForm) Foot(w int) string {
	if _, err := f.check(f.Cur); err != nil {
		return " " + err.Error()
	}
	for i := range slice.Props {
		if _, err := f.check(i); err != nil {
			return " " + err.Error()
		}
	}
	if f.above(f.Cur) {
		p := slice.Props[f.Cur]
		return fmt.Sprintf(" %s: above the profile's limit (%s), which still holds; Enter sets it anyway", p, f.Slice[p])
	}
	for _, keys := range []string{" ↑↓ property  type a value (2G, 150%, max)  Enter sets  Esc leaves", " ↑↓  type  Enter sets  Esc leaves", " Enter sets  Esc leaves"} {
		if term.Width(keys) <= w {
			return keys
		}
	}
	return " Esc leaves"
}

// limitsKey is a key while a screen's limits form is open: the action that
// sets what Enter changed, or none. Leaving the form, with Esc or with an
// Enter that changes nothing, ends the action it belongs to (running).
func limitsKey(form **LimitsForm, running *actionRunning, note *string, k term.Key) Action {
	f := *form
	changed, closed := f.Key(k)
	if !closed {
		return Action{}
	}
	*form = nil
	if len(changed) == 0 {
		*running = ""
		if changed != nil {
			*note = f.title() + ": nothing changed"
		}
		return Action{}
	}
	return Action{Kind: ActLimits, Profile: f.Profile, Session: f.Session, Keeps: true, Limits: changed, Scope: f.Scope}
}

// staleNote is why a menu or form made for the session was, now that it is
// now (nil: gone), must close: it has ended, or is in another state or
// tmux pane, so what it would do would act on something else. "" when it
// is as it was.
func staleNote(now *sessions.Session, was sessions.Session) string {
	switch {
	case now == nil:
		return "That session has ended."
	case now.State != was.State || !samePane(*now, was):
		return "That session is now " + now.State + "; open its menu again."
	}
	return ""
}

// movedOn is the note when a form's values arrive after the person has
// gone on to something else: the form is not opened, and its action ends.
func movedOn(t MsgLimitsForm) string {
	return "limits of " + sessionTitle(t.Session) + ": not opened (you moved on)"
}

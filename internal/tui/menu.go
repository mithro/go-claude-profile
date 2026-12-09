package tui

import (
	"strings"

	"github.com/mithro/go-claude-profile/internal/sessions"
	"github.com/mithro/go-claude-profile/internal/term"
)

// What a session can be told to do from its menu. An item whose action
// cannot be done yet has a Why and is never chosen.
const (
	whyNeedsSuspend = "needs claude-suspend"
	whyNoPane       = "no tmux pane"
)

// MenuItem is one line of a Menu. Key is the letter that chooses it. Why,
// when not empty, is what keeps the item from being chosen: it is drawn
// faint after the label, and is what choosing it says.
type MenuItem struct {
	Key   rune
	Label string
	Kind  ActionKind
	Why   string
}

// Menu is what can be done to one session: the screens draw it over their
// table and send it the keys until it closes.
type Menu struct {
	Title string
	Items []MenuItem
	Cur   int
}

// Abilities is what the machine can do beyond what claude-profile does
// itself. The screens' Can field holds it.
type Abilities struct{ Suspend bool }

// menuKeys are the letters a session's menu answers to, in the order of
// its items; the screens give them the same meaning with no menu open.
const menuKeys = "wzrRLm"

// SessionMenu is the menu of s. The first item is what Enter did before
// there was a menu (go to its window; in the picker, resume a past
// session), so Enter twice is still the old Enter. An action that does not
// make sense for the session is left out; one that cannot be done has a Why.
func SessionMenu(s sessions.Session, inPicker bool, can Abilities) Menu {
	suspendWhy := whyNeedsSuspend
	if can.Suspend {
		suspendWhy = ""
		if s.Tmux == nil {
			suspendWhy = whyNoPane // claude-suspend works on a pane
		}
	}
	title := sessionTitle(s)
	var items []MenuItem
	add := func(key rune, label string, kind ActionKind, why string) {
		items = append(items, MenuItem{Key: key, Label: label, Kind: kind, Why: why})
	}
	pane := ""
	if s.Tmux == nil {
		pane = whyNoPane
	}
	add('w', "go to its window", ActGoto, pane)
	// A suspended session is already suspended; restarting it is resuming.
	if s.State == sessions.Running {
		add('z', "suspend", ActSuspend, suspendWhy)
	}
	switch {
	case s.State == sessions.Suspended:
		add('r', "resume", ActResume, pane)
	case s.State == sessions.Past && inPicker:
		add('r', "resume", ActResume, "")
	}
	// Restarting a suspended session is resuming it: an Enter to its
	// placeholder, which needs no claude-suspend.
	switch s.State {
	case sessions.Running:
		add('R', "restart", ActRestart, suspendWhy)
	case sessions.Suspended:
		add('R', "restart", ActRestart, pane)
	}
	// Limits are a running session's own scope's: the screens' L asks for
	// them, and is told why not when it has no scope of its own.
	if s.State == sessions.Running {
		add('L', "limits", ActLimits, "")
	}
	// A running session is moved through a suspend (claude-suspend); a
	// suspended one is resumed after by Enter in its pane, as r does.
	moveWhy := ""
	switch s.State {
	case sessions.Running:
		moveWhy = suspendWhy
	case sessions.Suspended:
		moveWhy = pane
	}
	add('m', "move", ActMove, moveWhy)
	// The old Enter goes first.
	first := -1
	switch {
	case s.State == sessions.Past && inPicker:
		first = slicesIndexKey(items, 'r')
	case s.Tmux != nil:
		first = 0
	}
	if first > 0 {
		it := items[first]
		items = append([]MenuItem{it}, append(items[:first:first], items[first+1:]...)...)
	}
	return Menu{Title: title, Items: items}
}

// sessionTitle is what the screens call s in its menu and their notes: its
// label, else its ID.
func sessionTitle(s sessions.Session) string {
	if s.Label != "" {
		return s.Label
	}
	return s.ID
}

// actionRunning is the action a screen has running in the background:
// "" for none, else "<action> on <session>".
type actionRunning string

// start is the action kind on s, in profile, to run in the background. With
// one running already it is no action, and note says which: a second is
// refused, not queued (it would act on what the first has changed).
func (r *actionRunning) start(kind ActionKind, profile string, s sessions.Session) (act Action, note string) {
	if *r != "" {
		return Action{}, "busy: " + string(*r)
	}
	*r = actionRunning(ActionName(kind) + " on " + sessionTitle(s))
	return Action{Kind: kind, Profile: profile, Session: s, Keeps: true}, ""
}

func slicesIndexKey(items []MenuItem, key rune) int {
	for i, it := range items {
		if it.Key == key {
			return i
		}
	}
	return -1
}

// Item is the one a letter chooses, nil for none.
func (m Menu) Item(key rune) *MenuItem {
	if i := slicesIndexKey(m.Items, key); i >= 0 {
		it := m.Items[i]
		return &it
	}
	return nil
}

// Key applies a key. chosen is the item Enter or its letter chose (it may
// have a Why: the caller says that instead of acting); closed says the menu
// is done, chosen or not.
func (m *Menu) Key(k term.Key) (chosen *MenuItem, closed bool) {
	move := func(d int) {
		m.Cur = max(0, min(m.Cur+d, len(m.Items)-1))
	}
	switch {
	case k.Type == term.KeyEsc:
		return nil, true
	case k.Type == term.KeyUp, k.Type == term.KeyRune && k.Rune == 'k':
		move(-1)
	case k.Type == term.KeyDown, k.Type == term.KeyRune && k.Rune == 'j':
		move(1)
	case k.Type == term.KeyEnter:
		if m.Cur >= 0 && m.Cur < len(m.Items) {
			it := m.Items[m.Cur]
			return &it, true
		}
	case k.Type == term.KeyRune:
		if i := slicesIndexKey(m.Items, k.Rune); i >= 0 {
			m.Cur = i
			it := m.Items[i]
			return &it, true
		}
	}
	return nil, false
}

// boxWidth is the menu's fixed width: its widest item and the box round it,
// at most width.
func (m Menu) boxWidth(width int) int {
	w := term.Width(" " + m.Title + " ")
	for _, it := range m.Items {
		w = max(w, term.Width(itemText(it)))
	}
	return max(min(w+4, width), 0)
}

func itemText(it MenuItem) string {
	t := string(it.Key) + "  " + it.Label
	if it.Why != "" {
		t += " — " + it.Why
	}
	return t
}

// Lines is the menu as a box no wider than width, plain: the current item
// is marked with >.
func (m Menu) Lines(width int) []string { return m.draw(width, false) }

// draw is Lines, and with colour the current item reversed and a Why faint.
func (m Menu) draw(width int, colour bool) []string {
	return m.drawIn(width, len(m.Items)+2, colour)
}

// drawIn is draw in at most height lines. When the items do not all fit,
// as many as do are shown, the current one among them, and the bottom
// border says with ↑ and ↓ which way there are more. Under three lines
// (both borders and one item) there is no box.
func (m Menu) drawIn(width, height int, colour bool) []string {
	bw := m.boxWidth(width)
	iw := bw - 4
	rows := make([]boxRow, len(m.Items))
	for i, it := range m.Items {
		head := term.Truncate(term.Printable(string(it.Key)+"  "+it.Label), iw)
		rows[i] = boxRow{head: head}
		if it.Why != "" {
			rows[i].rest, rows[i].sgr = term.Fit(" — "+it.Why, iw-term.Width(head)), "2"
		}
	}
	return drawBox(m.Title, rows, m.Cur, bw, height, colour)
}

// boxRow is one line in a box: head, then rest, which is drawn in sgr
// (faint for a menu item's Why) unless it is the current line.
type boxRow struct{ head, rest, sgr string }

// drawBox draws rows in a box bw wide, with title in its top border, in at
// most height lines: when they do not all fit, as many as do are shown,
// cur among them, and the bottom border says with ↑ and ↓ which way there
// are more. The current row is reversed with colour, marked with > without.
// Under three lines, or five columns, there is no box.
func drawBox(title string, rows []boxRow, cur, bw, height int, colour bool) []string {
	if bw < 5 || height < 3 {
		return nil
	}
	iw := bw - 4
	top := term.Truncate(" "+term.Printable(title)+" ", bw-2)
	out := []string{"┌" + top + strings.Repeat("─", bw-2-term.Width(top)) + "┐"}
	from, to := 0, len(rows)
	if n := height - 2; n < to {
		from = max(0, min(cur-n+1, len(rows)-n))
		to = from + n
	}
	for i := from; i < to; i++ {
		head, rest := rows[i].head, rows[i].rest
		rest += strings.Repeat(" ", max(iw-term.Width(head)-term.Width(rest), 0))
		switch {
		case i == cur && colour:
			out = append(out, "│"+sgr("7", " "+head+rest+" ")+"│")
		case colour && rows[i].sgr != "":
			out = append(out, "│ "+head+sgr(rows[i].sgr, rest)+" │")
		case i == cur:
			out = append(out, "│>"+head+rest+" │")
		default:
			out = append(out, "│ "+head+rest+" │")
		}
	}
	more := ""
	if from > 0 {
		more += "↑"
	}
	if to < len(rows) {
		more += "↓"
	}
	if more != "" && bw-2 >= term.Width(more)+3 {
		more = " " + more + " "
		return append(out, "└"+strings.Repeat("─", bw-2-term.Width(more)-1)+more+"─┘")
	}
	return append(out, "└"+strings.Repeat("─", bw-2)+"┘")
}

// over puts the menu on lines[first:last], in a screen width wide, as a box
// whose top is just under row anchor (the session's), or above it when it
// does not fit below. Each line it covers is replaced whole, to the width of
// the screen: nothing of the table is cut in the middle of a coloured cell.
// A box taller than last-first is shortened to fit (drawIn).
func (m Menu) over(lines []string, first, last, anchor, width int, colour bool) {
	placeBox(lines, m.drawIn(width-1, last-first, colour), m.boxWidth(width-1), first, last, anchor, width)
}

// placeBox puts box, bw wide, on lines[first:last] as Menu.over does.
func placeBox(lines, box []string, bw, first, last, anchor, width int) {
	if len(box) == 0 {
		return
	}
	start := anchor + 1
	if start+len(box) > last {
		start = anchor - len(box)
	}
	start = max(start, first)
	for i, l := range box {
		if at := start + i; at >= first && at < last && at < len(lines) {
			lines[at] = " " + l + strings.Repeat(" ", max(width-1-bw, 0))
		}
	}
}

// samePane reports whether two readings of a session have it in the same
// tmux pane: the registry's record and the pane found, which a suspended
// session's placeholder has without the record, and which is gone when the
// pane can no longer be reached.
func samePane(a, b sessions.Session) bool {
	if a.TmuxRef != b.TmuxRef || (a.Tmux == nil) != (b.Tmux == nil) {
		return false
	}
	return a.Tmux == nil || (a.Tmux.Socket == b.Tmux.Socket && a.Tmux.PaneID == b.Tmux.PaneID)
}

// holds is act, unless an action is running and act would leave the
// screen (quit, launch, go to a window from the picker, resume a past
// session): that is refused, with a note, until the action has ended.
// Cut off, a move would be left half done.
func (r actionRunning) holds(act Action, note *string) Action {
	if r != "" && !act.Stays() {
		*note = "busy: " + string(r)
		return Action{}
	}
	return act
}

// Busy reports whether an action is running: the screen's caller must let
// it finish before the process ends, and a signal does not end it.
func (m *Model) Busy() bool { return m.running != "" }

// Busy reports whether an action is running, as Model.Busy.
func (m *Monitor) Busy() bool { return m.running != "" }

// sameSession reports whether now is the session was as a later reading
// has it: the same ID and the same process (PID; none for a suspended or
// past one). One session can be open in two terminals, two entries with
// one ID: the other is not it, and nothing is done to it in its place.
func sameSession(now, was sessions.Session) bool {
	return now.ID == was.ID && now.PID == was.PID
}

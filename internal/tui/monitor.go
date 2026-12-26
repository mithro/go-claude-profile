package tui

import (
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/mithro/go-claude-profile/internal/monitor"
	"github.com/mithro/go-claude-profile/internal/sessions"
	"github.com/mithro/go-claude-profile/internal/term"
)

// What the monitor asks of the terminal: to say when it gains and loses the
// focus, and to keep its title, which the monitor's own replaces, to be put
// back on leaving. A terminal that does not know a request ignores it; one
// that never reports the focus leaves the monitor counting as looked at all
// the time.
const (
	MonitorEnter = "\x1b[22;0t\x1b[?1004h"
	MonitorLeave = "\x1b[?1004l\x1b[23;0t"
)

// MsgMonitor is a reading. Full is false for one made without the
// transcripts: its tokens, models and sub-agents are still to come.
type MsgMonitor struct {
	Snap monitor.Snapshot
	Full bool
}

// MsgMachines is a reading of several machines, for global-monitor's
// screen: this machine's, when it is shown, and each other one's as its
// link has it. At is when it was put together; Full, whether every
// reading that is current has what the transcripts say.
type MsgMachines struct {
	Machines []monitor.Machine
	At       time.Time
	Full     bool
}

// Monitor is the monitor's screen: the table of a reading, with a cursor
// row, scrolled down and across. The mark, where a session is and its name
// stay on the left; the other columns scroll. Like the picker's Model it
// reads nothing itself.
type Monitor struct {
	W, H   int
	Colour bool
	// Xterm is each account's xterm-256 colour.
	Xterm map[string]int
	// Fast and Slow are how often a reading is made while the screen is
	// looked at and while it is not: shown, not acted on here.
	Fast, Slow time.Duration
	// Viewed is whether the terminal has the focus. The caller's timer
	// reads it; it starts true, and stays so on a terminal that never
	// says.
	Viewed *atomic.Bool

	// Local is this machine's name among the machines of global-monitor:
	// its sessions are acted on as in the monitor, and every other
	// machine's are looked at only. "" when this machine is not shown.
	Local string
	// machines are global-monitor's, and global says the screen is its:
	// the table is then the machines' rows, and snap this machine's
	// reading (an empty one when it is not shown).
	machines []monitor.Machine
	global   bool

	snap   *monitor.Snapshot
	full   bool
	cur    int // the cursor's row of the table (not counting its heading)
	dir    int // which way the cursor last moved: -1 up, 1 down
	top    int // the first row of the table shown
	left   int // the first column shown after the frozen part
	order  []string
	hidden map[string]bool

	settings bool // the list of columns is open
	setCur   int
	help     bool     // the help is open
	note     string   // shown on the footer line until the next key
	told     *refusal // in its place, over the last lines
	joined   []int    // the rows of View that go on from the one before
	// menu is open over the cursor's session, the one with menuID: it is
	// looked up again when an item is chosen, since a reading may have
	// come between.
	menu   *Menu
	menuID string
	// menuFor is the session as it was when the menu was built, to tell a
	// session that has changed state or pane since.
	menuFor monitor.Session
	// Can is what the machine can do beyond claude-profile itself; the menus
	// are made with it.
	Can Abilities
	// running is the action in the background, until its MsgDone.
	running actionRunning
	// limits is the limits form, open from its MsgLimitsForm until it is
	// left; running is its action all the while.
	limits *LimitsForm
	// limitsAsked: L was chosen and its form's values are being read.
	// Nothing that would hide the form when it opens (the columns, the
	// help) is opened meanwhile.
	limitsAsked bool
	// MoveTo are the profiles, as migrate's picker lists them, that a session
	// can be moved to (m); the caller sets them.
	MoveTo []MigrateProfile
	// move is a session's move, open from m until it is done or left.
	move *MoveBox
}

func NewMonitor() *Monitor {
	m := &Monitor{Viewed: &atomic.Bool{}, Xterm: map[string]int{}, Fast: 5 * time.Second, Slow: 15 * time.Minute}
	m.Viewed.Store(true)
	m.SetColumns(nil, nil)
	return m
}

// SetColumns puts the columns in order, hiding those in hidden. A column
// order leaves out comes after the others, in its own default place; what
// is not a column is ignored. A nil order is the default.
func (m *Monitor) SetColumns(order, hidden []string) {
	m.order = monitor.CleanOrder(order)
	for _, id := range monitor.ColumnIDs() {
		if !slices.Contains(m.order, id) {
			m.order = append(m.order, id)
		}
	}
	m.hidden = map[string]bool{}
	for _, id := range monitor.CleanOrder(hidden) {
		m.hidden[id] = true
	}
}

// Columns are the columns in their order, and those hidden.
func (m *Monitor) Columns() (order, hidden []string) {
	order = slices.Clone(m.order)
	hidden = []string{}
	for _, id := range m.order {
		if m.hidden[id] {
			hidden = append(hidden, id)
		}
	}
	return order, hidden
}

// view is how the table is laid out now.
func (m *Monitor) view() monitor.View {
	var shown []string
	for _, id := range m.order {
		if !m.hidden[id] {
			shown = append(shown, id)
		}
	}
	return monitor.View{Width: m.W, Order: shown, Left: m.left, Where: monitor.WhereWidth(m.rows())}
}

// minMonitorRows is the title, the table's heading, one row of it and the
// footer.
const minMonitorRows = 4

// room is how many rows of the table fit: the screen less the title, the
// table's heading and the footer.
func (m *Monitor) room() int { return max(m.H-3, 0) }

func (m *Monitor) rows() []monitor.Row {
	if m.global {
		return monitor.MachineRows(m.machines)
	}
	if m.snap == nil {
		return nil
	}
	return monitor.Rows(*m.snap)
}

// remote is the machine of the cursor's row when that is a session of
// another machine than this one, which is looked at only; "" otherwise.
func (m *Monitor) remote() string {
	rows := m.rows()
	if !m.global || m.cur < 0 || m.cur >= len(rows) {
		return ""
	}
	if r := rows[m.cur]; r.Kind == "session" && r.Machine != m.Local {
		return r.Machine
	}
	return ""
}

// Update applies one message. While an action runs, nothing leaves the
// screen (q, Esc, Ctrl-C): cut off, a move would be left half done.
func (m *Monitor) Update(msg any) Action {
	return m.running.holds(m.update(msg), &m.note)
}

func (m *Monitor) update(msg any) Action {
	switch t := msg.(type) {
	case MsgNote:
		m.note = t.Text
	case MsgDone:
		m.running, m.note, m.told, m.limitsAsked = "", t.Note, nil, false
		if t.Command != "" {
			// As for the form: nothing is left over it, or under it.
			m.menu, m.settings, m.help = nil, false, false
			m.note, m.told = "", &refusal{t.Note, t.Command}
		}
		return Action{Kind: ActRefresh, Quiet: true}
	case MsgLimitsForm:
		m.limitsAsked = false
		var now *sessions.Session
		if s := m.sessionOf(t.Session); s != nil {
			now = &s.Session
		}
		switch {
		case m.menu != nil && (m.menuID != t.Session.ID || m.menuFor.PID != t.Session.PID), m.move != nil:
			m.running, m.note = "", movedOn(t)
		case staleNote(now, t.Session) != "":
			m.running, m.note = "", staleNote(now, t.Session)
		default:
			// Nothing is left over it: keys go to the form, so it is drawn.
			m.menu, m.settings, m.help = nil, false, false
			m.limits, m.note = NewLimitsForm(t), ""
		}
	case MsgResize:
		if t.W > 0 && t.H > 0 {
			m.W, m.H = t.W, t.H
		}
	case MsgMachines:
		m.took(func() {
			m.machines, m.global, m.full = t.Machines, true, t.Full
			// This machine's reading is what its sessions are acted on
			// from; with none, there is nothing to act on.
			m.snap = &monitor.Snapshot{TakenAt: t.At}
			for _, mc := range t.Machines {
				if mc.Name == m.Local && mc.Local() && mc.Snap != nil {
					local := *mc.Snap
					local.TakenAt = t.At
					m.snap = &local
				}
				// An account's colour is its machine's, where this one
				// has none for it.
				for account, c := range mc.Colours {
					if _, ok := m.Xterm[account]; !ok && c.Xterm > 0 {
						m.Xterm[account] = c.Xterm
					}
				}
			}
		})
	case MsgMonitor:
		// A reading without transcripts does not take the place of one
		// with: the numbers it lacks would blink out.
		if t.Full || !m.full {
			m.took(func() { m.snap, m.full = &t.Snap, t.Full })
		}
	case term.Key:
		// What is pasted is text for the limits form's value, and no key
		// anywhere else: a pasted z or q does nothing.
		if t.Paste && m.limits == nil {
			return Action{}
		}
		if t.Type != term.KeyFocusIn && t.Type != term.KeyFocusOut {
			closes := m.told != nil && !m.footInUse() && !m.tooSmall() && closesRefusal(t)
			m.note, m.told = "", nil
			if closes {
				return Action{}
			}
		}
		switch {
		case t.Type == term.KeyCtrlC:
			return Action{Kind: ActQuit}
		case t.Type == term.KeyFocusIn:
			// Looked at again: what is shown may be a quarter of an hour
			// old.
			m.Viewed.Store(true)
			return Action{Kind: ActRefresh}
		case t.Type == term.KeyFocusOut:
			m.Viewed.Store(false)
		case m.limits != nil:
			return limitsKey(&m.limits, &m.running, &m.note, t)
		case m.move != nil:
			return moveKey(&m.move, &m.running, &m.note, m.sessionNow(m.move.Session), t)
		case m.menu != nil:
			return m.menuKey(t)
		case m.settings:
			return m.settingsKey(t)
		case m.help:
			if t.Type == term.KeyEsc || t.Type == term.KeyRune && (t.Rune == 'q' || t.Rune == '?') {
				m.help = false
			}
		case t.Type == term.KeyEsc, t.Type == term.KeyRune && t.Rune == 'q':
			return Action{Kind: ActQuit}
		case m.limitsAsked && t.Type == term.KeyRune && (t.Rune == 'o' || t.Rune == '?'):
			m.note = "busy: " + string(m.running)
		case t.Type == term.KeyRune && t.Rune == 'o':
			m.settings, m.setCur = true, 0
		case t.Type == term.KeyRune && t.Rune == '?':
			m.help = true
		case t.Type == term.KeyRune && (t.Rune == 's' || t.Rune == 'c'):
			m.note = "Columns: o."
		case m.remote() != "" && (t.Type == term.KeyEnter || t.Type == term.KeyRune && strings.ContainsRune("wzRrLm", t.Rune)):
			// What acts on a session, on one of another machine: said,
			// and nothing done.
			m.note = "on " + m.remote() + ": this screen only looks; act on it there"
		case t.Type == term.KeyEnter:
			// Only a session has a menu; on any other row Enter does nothing.
			if s := m.cursorSession(); s != nil {
				menu := SessionMenu(s.Session, false, m.Can)
				m.menu, m.menuID, m.menuFor = &menu, s.ID, *s
			}
		case t.Type == term.KeyRune && m.menuLetter(t.Rune) != nil:
			// A menu's letter does what choosing it in the menu does.
			s := m.cursorSession()
			return m.choose(*m.menuLetter(t.Rune), *s)
		case t.Type == term.KeyRune && t.Rune == 'r':
			// r is resume, as in the picker, on a session whose menu has
			// it; it is no longer "read again".
			m.note = "Read again: Ctrl-R."
		case t.Type == term.KeyCtrlR:
			return Action{Kind: ActRefresh}
		case t.Type == term.KeyUp, t.Type == term.KeyRune && t.Rune == 'k':
			m.cur, m.dir = m.cur-1, -1
		case t.Type == term.KeyDown, t.Type == term.KeyRune && t.Rune == 'j':
			m.cur, m.dir = m.cur+1, 1
		case t.Type == term.KeyPgUp:
			m.cur, m.dir = m.cur-max(m.room()-1, 1), -1
		case t.Type == term.KeyPgDn, t.Type == term.KeyRune && t.Rune == ' ':
			m.cur, m.dir = m.cur+max(m.room()-1, 1), 1
		case t.Type == term.KeyHome, t.Type == term.KeyRune && t.Rune == 'g':
			m.cur, m.dir = 0, 1
		case t.Type == term.KeyEnd, t.Type == term.KeyRune && t.Rune == 'G':
			m.cur, m.dir = 1<<30, -1
		case t.Type == term.KeyLeft, t.Type == term.KeyRune && t.Rune == 'h':
			m.left--
		case t.Type == term.KeyRight, t.Type == term.KeyRune && t.Rune == 'l':
			m.left++
		}
	}
	m.clamp()
	return Action{}
}

// took puts a reading in place (set does) and keeps what is on the screen
// about what it was about: the cursor stays on its row (a session that
// has ended takes it to the row now in its place), and a menu or a form
// whose session has gone or changed is closed, with a note.
func (m *Monitor) took(set func()) {
	key := ""
	if rows := m.rows(); m.cur >= 0 && m.cur < len(rows) {
		key = rows[m.cur].Key
	}
	set()
	for i, r := range m.rows() {
		if key != "" && r.Key == key {
			m.cur = i
			break
		}
	}
	if m.menu != nil {
		// What the menu was about has gone or changed: nothing is
		// done on whichever row is now under the cursor.
		if s := m.sessionOf(m.menuFor.Session); s == nil {
			m.menu, m.note = nil, "That session has ended."
			if other := m.anyWithID(m.menuID); other != nil {
				// Another process with its ID: said, never acted on.
				m.note = "That session is now " + other.State + "; open its menu again."
			}
		} else if s.State != m.menuFor.State || !samePane(s.Session, m.menuFor.Session) {
			m.menu, m.note = nil, "That session is now "+s.State+"; open its menu again."
		}
	}
	if m.limits != nil {
		// The same for the form, which ends its action.
		var now *sessions.Session
		if s := m.sessionOf(m.limits.Session); s != nil {
			now = &s.Session
		}
		if note := staleNote(now, m.limits.Session); note != "" {
			m.limits, m.running, m.note = nil, "", note
		}
	}
	if m.move != nil {
		if note := staleNote(m.sessionNow(m.move.Session), m.move.Session); note != "" {
			m.move, m.note = nil, note
		}
	}
}

// clamp keeps the cursor on a row, the rows shown around it, and the
// columns from scrolling past the last.
func (m *Monitor) clamp() {
	rows := m.rows()
	n := len(rows)
	m.cur = max(0, min(m.cur, n-1))
	// The cursor is never on the blank line above an account: it goes on
	// the way it was going, or back when there is nothing that way.
	if m.cur < n && rows[m.cur].Kind == "blank" {
		dir := m.dir
		if dir == 0 {
			dir = 1
		}
		if next := m.cur + dir; next >= 0 && next < n {
			m.cur = next
		} else if back := m.cur - dir; back >= 0 && back < n {
			m.cur = back
		}
	}
	room := max(m.room(), 1)
	if m.cur < m.top {
		m.top = m.cur
	}
	// The blank line above the cursor's account is shown with it.
	if m.top == m.cur && m.cur > 0 && rows[m.cur-1].Kind == "blank" && room > 1 {
		m.top--
	}
	if m.cur >= m.top+room {
		m.top = m.cur - room + 1
	}
	m.top = max(0, min(m.top, n-room))
	m.left = max(0, min(m.left, m.view().MaxLeft()))
	m.setCur = max(0, min(m.setCur, len(m.order)-1))
}

// cursorSession is the session the cursor's row is about; nil on any other
// row.
func (m *Monitor) cursorSession() *monitor.Session {
	rows := m.rows()
	if m.cur < 0 || m.cur >= len(rows) {
		return nil
	}
	// In global-monitor only this machine's sessions are acted on: a row
	// of another machine has no session to act on.
	if m.global && rows[m.cur].Machine != m.Local {
		return nil
	}
	return rows[m.cur].Session
}

// sessionOf is was as it is now in the reading: the session with its ID
// and its process (PID; none for a suspended one); nil for none. One
// session can be open in two terminals, two rows with one ID: an entry
// with the ID but another process is not it.
func (m *Monitor) sessionOf(was sessions.Session) *monitor.Session {
	if m.snap == nil {
		return nil
	}
	for i := range m.snap.Sessions {
		if sameSession(m.snap.Sessions[i].Session, was) {
			return &m.snap.Sessions[i]
		}
	}
	return nil
}

// menuKey is a key while the session's menu is open: no other key reaches
// the screen.
func (m *Monitor) menuKey(k term.Key) Action {
	chosen, closed := m.menu.Key(k)
	if closed {
		m.menu = nil
	}
	if chosen == nil {
		return Action{}
	}
	s := m.sessionOf(m.menuFor.Session)
	if s == nil {
		m.note = "That session has ended."
		return Action{}
	}
	return m.choose(*chosen, *s)
}

// choose does a menu item to s, or says why it cannot be done.
func (m *Monitor) choose(it MenuItem, s monitor.Session) Action {
	if it.Why != "" {
		m.note = it.Why
		return Action{}
	}
	if it.Kind == ActGoto {
		// The monitor goes on: the window is switched to and the monitor
		// is still there to come back to.
		return Action{Kind: ActGoto, Profile: s.Profile, Session: s.Session, Keeps: true}
	}
	if it.Kind == ActMove {
		return m.openMove(s)
	}
	if ActionName(it.Kind) == "" {
		return Action{}
	}
	act, note := m.running.start(it.Kind, s.Profile, s.Session)
	m.note = note
	if act.Kind == ActLimits {
		m.limitsAsked = true
	}
	return act
}

// settingsKey is a key while the list of columns is open.
func (m *Monitor) settingsKey(k term.Key) Action {
	moveBy := func(d int) {
		to := m.setCur + d
		if to < 0 || to >= len(m.order) {
			return
		}
		m.order[m.setCur], m.order[to] = m.order[to], m.order[m.setCur]
		m.setCur = to
	}
	changed := true
	switch {
	case k.Type == term.KeyEsc, k.Type == term.KeyEnter, k.Type == term.KeyRune && (k.Rune == 'o' || k.Rune == 'q'):
		m.settings, changed = false, false
	case k.Type == term.KeyUp, k.Type == term.KeyRune && k.Rune == 'k':
		m.setCur, changed = m.setCur-1, false
	case k.Type == term.KeyDown, k.Type == term.KeyRune && k.Rune == 'j':
		m.setCur, changed = m.setCur+1, false
	case k.Type == term.KeyRune && (k.Rune == '-' || k.Rune == '[' || k.Rune == 'K'), k.Type == term.KeyLeft:
		moveBy(-1)
	case k.Type == term.KeyRune && (k.Rune == '+' || k.Rune == '=' || k.Rune == ']' || k.Rune == 'J'), k.Type == term.KeyRight:
		moveBy(1)
	case k.Type == term.KeyRune && (k.Rune == ' ' || k.Rune == 'x'):
		id := m.order[m.setCur]
		m.hidden[id] = !m.hidden[id]
	case k.Type == term.KeyRune && k.Rune == '0':
		m.SetColumns(nil, nil)
	default:
		changed = false
	}
	m.clamp()
	if !changed {
		return Action{}
	}
	return Action{Kind: ActColumns}
}

func (m *Monitor) style(code string) styler {
	if !m.Colour || code == "" {
		return plain
	}
	return func(s string) string { return sgr(code, s) }
}

// totals are the running sessions' counts and what they use together.
func (m *Monitor) totals() (running, busy, waiting, suspended int, cpu float64, mem int64) {
	if m.snap == nil {
		return
	}
	t := m.snap.Totals()
	if m.global {
		t, _, _ = monitor.MachineTotals(m.machines)
	}
	return t.Running, t.Busy, t.Waiting, t.Suspended, t.CPU, t.Memory
}

// Title is the terminal's title while the monitor is shown: its figures,
// for a window or tab that is not the one looked at.
func (m *Monitor) Title() string {
	if m.global {
		return monitor.MachinesTitle(m.machines)
	}
	if m.snap == nil {
		return "claude monitor"
	}
	return m.snap.Title()
}

// line draws one row of the table, the cursor's reversed.
func (m *Monitor) line(r monitor.Row, v monitor.View, cursor bool) string {
	base := ""
	switch r.Kind {
	case "account":
		base = "1"
		if n := m.Xterm[r.Account]; n > 0 {
			base = fmt.Sprintf("38;5;%d;1", n)
		}
	case "profile":
		base = "1"
	case "machine":
		// A machine's heading: bold and underlined, faint when what is
		// under it is old.
		base = "1;4"
		if r.Dim {
			base = "2;4"
		}
	case "chrome":
		if r.Dim {
			base = "2"
		}
	case "session":
		switch {
		case r.Alert:
			base = "31;1"
		case r.Dim:
			// Suspended: dark grey, apart from the faint of a session
			// that runs and is not busy (which some terminals barely
			// draw differently from plain text).
			base = "90"
		case !r.Busy:
			base = "2"
		}
	case "note":
		base = "2"
	}
	segs := r.Line(v)
	if cursor && !m.Colour && len(segs) > 0 && strings.HasPrefix(segs[0].Text, " ") {
		// Without colours the cursor is a mark of its own.
		segs[0].Text = ">" + segs[0].Text[1:]
	}
	var b strings.Builder
	for _, s := range segs {
		code := s.Code
		if code == "" || (r.Alert && r.Kind == "session") {
			code = base
		}
		if cursor {
			code = cursorCode(code)
		}
		b.WriteString(m.style(code)(s.Text))
	}
	return b.String()
}

// cursorCode is code reversed for the cursor's row, without faint (2)
// and dark grey (90): reversed, they colour the bar, and the text on it,
// drawn in the terminal's background, is then barely readable. The
// numbers of a 256-colour or RGB colour (38;5;N, 38;2;R;G;B, and 48
// alike) are kept as they are.
func cursorCode(code string) string {
	var out []string
	ps := strings.Split(code, ";")
	for i := 0; i < len(ps); i++ {
		p := ps[i]
		if (p == "38" || p == "48") && i+1 < len(ps) {
			n := map[string]int{"5": 2, "2": 4}[ps[i+1]]
			end := min(i+n, len(ps)-1)
			out = append(out, ps[i:end+1]...)
			i = end
			continue
		}
		if p == "" || p == "2" || p == "90" {
			continue
		}
		out = append(out, p)
	}
	return strings.Join(append(out, "7"), ";")
}

// footInUse reports whether the footer is what keys go to, as the picker's.
func (m *Monitor) footInUse() bool { return m.limits != nil || m.move != nil }

// tooSmall reports whether the terminal has no room for the table, nor for
// anything over it.
func (m *Monitor) tooSmall() bool { return m.W < monitor.MinWidth || m.H < minMonitorRows }

// Joined is the rows of the last View that the terminal is to take for the
// end of the row before (see frame).
func (m *Monitor) Joined() []int { return m.joined }

func (m *Monitor) View() []string {
	w, h := m.W, m.H
	m.joined = nil
	if w <= 0 || h <= 0 {
		return nil
	}
	lines := make([]string, 0, h)
	blank := func() {
		for len(lines) < h-1 {
			lines = append(lines, strings.Repeat(" ", w))
		}
	}
	if m.tooSmall() {
		lines = append(lines, term.Fit(fmt.Sprintf("Too small: %dx%d, needs %dx%d. q quits.", w, h, monitor.MinWidth, minMonitorRows), w))
		for len(lines) < h {
			lines = append(lines, strings.Repeat(" ", w))
		}
		return lines[:h]
	}
	lines = append(lines, m.style("1")(m.titleLine()))
	if m.settings {
		return m.settingsView(lines)
	}
	if m.help {
		return m.helpView(lines)
	}
	v := m.view()
	lines = append(lines, m.style("2")(monitor.Head(v)))
	rows := m.rows()
	for i := m.top; i < len(rows) && len(lines) < h-1; i++ {
		lines = append(lines, m.line(rows[i], v, i == m.cur))
	}
	blank()
	if m.menu != nil {
		// The box goes over the table's rows. On a screen with fewer than
		// three of them, too few for both its borders and the cursor's
		// item, it goes over the heading and then the title as well.
		first := max(min(2, h-1-3), 0)
		m.menu.over(lines, first, h-1, 2+m.cur-m.top, w, m.Colour)
	}
	if m.limits != nil {
		// Over the table as the menu is, and as the menu made room.
		first := max(min(2, h-1-3), 0)
		m.limits.over(lines, first, h-1, 2+m.cur-m.top, w, m.Colour)
	}
	if m.move != nil {
		first := max(min(2, h-1-3), 0)
		m.move.over(lines, first, h-1, 2+m.cur-m.top, w, m.Colour)
	}
	// The footer says what fits: what is past the edges before the keys,
	// and how to leave before the rest of them.
	more := ""
	if below := len(rows) - m.top - m.room(); below > 0 {
		more += fmt.Sprintf("   %d more below", below)
	}
	if left, right := v.Hidden(); left > 0 || right > 0 {
		more += fmt.Sprintf("   columns ◀%d %d▶", left, right)
	}
	foot := " q quit"
	for _, keys := range []string{" ↑↓ rows  ←→ columns  Ctrl-R read  Enter ? o q" + more,
		" ↑↓ ←→  Enter ? o q" + more, " Enter ? o q" + more, " q quit" + more} {
		if term.Width(keys) <= w {
			foot = keys
			break
		}
	}
	if m.menu != nil {
		foot = menuFoot(w)
	}
	if m.note != "" {
		foot = " " + m.note
	}
	if m.limits != nil {
		foot = m.limits.Foot(w)
	}
	if m.move != nil {
		foot = m.move.Foot(w)
	}
	lines = append(lines, m.style("2")(term.Fit(foot, w)))
	if m.told != nil {
		m.joined = m.told.over(lines, m.footInUse(), w, m.style("1"))
	}
	return lines
}

// menuFoot is the footer while a session's menu is open, in the longest
// form that fits.
func menuFoot(w int) string {
	for _, keys := range []string{" ↑↓ choose  Enter or its letter does it  Esc closes", " ↑↓  Enter  letter  Esc", " Esc closes"} {
		if term.Width(keys) <= w {
			return keys
		}
	}
	return " Esc"
}

// titleLine is the first line: the monitor's name, and on the right how
// many run, when it was read and how often it is.
func (m *Monitor) titleLine() string {
	w := m.W
	every, seen := m.Fast, "viewed"
	if !m.Viewed.Load() {
		every, seen = m.Slow, "not viewed"
	}
	title, right := " claude-profile monitor", "starting "
	if m.global {
		title = " claude-profile global-monitor"
	}
	if m.snap != nil {
		running, busy, _, _, _, _ := m.totals()
		installed := ""
		if m.snap.Installed != "" {
			installed = "claude " + m.snap.Installed + "   "
		}
		// Each part has its width whatever it says, so that a reading
		// moves nothing. On a narrow terminal the parts on the left go
		// first: how often it is read, and whether it counts as looked
		// at, is what only this line says.
		reading := term.Fit("", 23)
		if !m.full {
			reading = term.Fit("reading transcripts…", 23)
		}
		// Sessions on an old Claude Code, and what brings one up to date:
		// /restart typed in it (the README says more). It takes room
		// only when there are some, and is the first to go when the
		// line is short of it, so it moves nothing else.
		old := ""
		n, _ := m.snap.OldVersions()
		// How many machines answer, of how many: a part of its own, as
		// wide whatever it says.
		machines := ""
		if m.global {
			n = 0
			for _, mc := range m.machines {
				if mc.Current() {
					outdated, _ := mc.Snap.OldVersions()
					n += outdated
				}
			}
			_, all, answering := monitor.MachineTotals(m.machines)
			machines = fmt.Sprintf("%2d/%2d machines   ", answering, all)
		}
		if n > 0 {
			old = fmt.Sprintf("%3d outdated: /restart   ", n)
		}
		parts := []string{old, reading, installed, machines, fmt.Sprintf("%3d running, %3d busy   ", running, busy),
			m.snap.TakenAt.Format("15:04:05") + "   ", "every " + term.Fit(shortDuration(every)+" ("+seen+")", 16) + " "}
		for len(parts) > 1 && term.Width(title)+1+term.Width(strings.Join(parts, "")) > w {
			parts = parts[1:]
		}
		right = strings.Join(parts, "")
		// Narrower still, the program's name gives way to it.
		if term.Width(title)+1+term.Width(right) > w {
			title = " monitor"
		}
	}
	gap := w - term.Width(title) - term.Width(right)
	if gap < 1 {
		right, gap = "", w-term.Width(title)
	}
	return term.Fit(title+strings.Repeat(" ", gap)+right, w)
}

// settingsView is the list of columns, to put in order and show or hide.
func (m *Monitor) settingsView(lines []string) []string {
	w, h := m.W, m.H
	lines = append(lines, m.style("2")(term.Fit(" Columns, left to right after where and the name:", w)))
	room := max(h-3, 1)
	top := max(0, min(m.setCur-room/2, len(m.order)-room))
	for i := top; i < len(m.order) && len(lines) < h-1; i++ {
		c, _ := monitor.ColumnByID(m.order[i])
		box := "[x]"
		if m.hidden[c.ID] {
			box = "[ ]"
		}
		text := term.Fit(fmt.Sprintf("  %s %-8s %s", box, c.Head, c.About), w)
		switch {
		case i == m.setCur && m.Colour:
			text = m.style("7")(text)
		case i == m.setCur:
			text = ">" + text[1:]
		case m.hidden[c.ID]:
			text = m.style("2")(text)
		}
		lines = append(lines, text)
	}
	for len(lines) < h-1 {
		lines = append(lines, strings.Repeat(" ", w))
	}
	foot := " q done"
	for _, keys := range []string{" ↑↓ choose  -/+ move left/right  space show/hide  0 default  Esc done",
		" ↑↓  -/+ move  space show  0 default  Esc", " -/+ space 0 Esc"} {
		if term.Width(keys) <= w {
			foot = keys
			break
		}
	}
	return append(lines, m.style("2")(term.Fit(foot, w)))
}

// shortDuration is 5s, 15m, 2h.
func shortDuration(d time.Duration) string {
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	default:
		return fmt.Sprintf("%dh", int(d.Hours()))
	}
}

// menuLetter is the item of the cursor's session's menu that the letter
// chooses; nil on a row that is no session or a letter the menu lacks.
func (m *Monitor) menuLetter(r rune) *MenuItem {
	s := m.cursorSession()
	if s == nil || !strings.ContainsRune(menuKeys, r) {
		return nil
	}
	return SessionMenu(s.Session, false, m.Can).Item(r)
}

// monitorKeys are the keys the help lists: the picker's, where the monitor
// has them, and the monitor's own.
var monitorKeys = []helpKey{
	{"↑ ↓  j k", "move; also PgUp PgDn Home End", nil},
	{"← →  h l", "scroll the columns", nil},
	{"Enter", "the menu of what can be done to the row", nil},
	{"w", "go to the session's window", nil},
	{"r", "resume a suspended session (the menu says why not)", nil},
	{"z  R", "suspend the session; restart it", nil},
	{"L", "change the session's limits, until it ends", nil},
	{"m", "move the session to another profile (asks first)", nil},
	{"Ctrl-R", "read again", nil},
	{"o", "the columns: order, show, hide", nil},
	{"?", "this help", nil},
	{"q  Esc", "quit", nil},
}

// helpView is the help over the table: the title, then as many of its lines
// as fit.
func (m *Monitor) helpView(lines []string) []string {
	w, h := m.W, m.H
	for _, l := range helpLines(w, monitorKeys) {
		if len(lines) >= h-1 {
			break
		}
		lines = append(lines, l)
	}
	for len(lines) < h-1 {
		lines = append(lines, strings.Repeat(" ", w))
	}
	foot := " q close"
	for _, keys := range []string{" Esc, ? or q closes the help", " Esc ? q close"} {
		if term.Width(keys) <= w {
			foot = keys
			break
		}
	}
	return append(lines, m.style("2")(term.Fit(foot, w)))
}

// anyWithID is a session in the reading with that ID, whichever process;
// only for saying what is there, never to act on.
func (m *Monitor) anyWithID(id string) *monitor.Session {
	if m.snap == nil {
		return nil
	}
	for i := range m.snap.Sessions {
		if m.snap.Sessions[i].ID == id {
			return &m.snap.Sessions[i]
		}
	}
	return nil
}

// sessionNow is was as it is now in the reading (sessionOf), as a
// session; nil for none.
func (m *Monitor) sessionNow(was sessions.Session) *sessions.Session {
	if s := m.sessionOf(was); s != nil {
		return &s.Session
	}
	return nil
}

// openMove opens the move of s: the profiles it can go to. It is a
// question (ActAsk): nothing typed before it is drawn chooses one.
func (m *Monitor) openMove(s monitor.Session) Action {
	if m.running != "" {
		m.note = "busy: " + string(m.running)
		return Action{}
	}
	box, note := newMoveBox(s.Session, s.Profile, m.MoveTo)
	m.move, m.note = box, note
	if box == nil {
		return Action{}
	}
	return Action{Kind: ActAsk}
}

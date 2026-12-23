package tui

import (
	"fmt"
	"strings"
	"time"

	"github.com/mithro/go-claude-profile/internal/resume"
	"github.com/mithro/go-claude-profile/internal/term"
)

// MigrateProfile is a profile a session can be migrated from or to.
type MigrateProfile struct {
	Name, Account string
	Xterm         int
	// Reserved: the profile is Claude Desktop's. A session can be taken out
	// of it; it is never offered as where to put one.
	Reserved bool
}

// MigrateSession is one session of a profile, as migrate's picker lists it.
type MigrateSession struct {
	ID      string
	Project string // the project directory's name: shown until Cwd is known
	ModTime time.Time
	Size    string // of its transcript, as it is shown: at most 9 columns
	// From the transcript; they arrive later, as a MsgDescribed.
	Cwd, Label, LabelKind string
	// State is the last cell of the row ("running"); Blocked is why the
	// session cannot be migrated now, "" when it can.
	State, Blocked string
}

type migrateStep int

// What migrate's picker asks, in this order. A step whose answer was given
// on the command line is not asked.
const (
	stepFrom migrateStep = iota
	stepSession
	stepTo
	stepMode
	stepConfirm
	numSteps
)

// Migrate is the state of migrate's picker: one full-screen list after
// another for the source profile, the session, the destination profile and
// whether to copy or move, then a yes or no. Like Model it is all logic,
// reads nothing, and draws every cell with a fixed width; Run's twin
// RunMigrate connects one to a terminal.
//
// A question is answered only by what is typed once it is on the screen.
// Update cannot know what is drawn, so it says when the question changes
// (ActAsk), and RunMigrate drops what was typed before the new one is
// drawn. What is pasted answers nothing (term.Key.Paste): it is text for
// the filter and nothing else. And the go-ahead takes a yes from nothing
// that text can hold: see key.
type Migrate struct {
	// Set by the caller before the first View.
	Profiles []MigrateProfile            // in the order to list them
	Sessions map[string][]MigrateSession // by profile, newest first
	// Command is the command that shows it: migrate, or move or copy,
	// which are migrate with the mode given. "" is migrate.
	Command string
	// What the command line gave, and then what was chosen.
	From, To   string
	Move, Copy bool
	// DryRun: nothing will be changed, so no go-ahead is asked for.
	DryRun bool
	Home   string
	Colour bool

	W, H int

	asked     [numSteps]bool
	step      migrateStep
	sel, off  [numSteps]int
	session   string // the ID chosen at stepSession
	described map[[2]string]bool
	filter    string
	typing    bool       // the filter is being typed
	input     lineEditor // the filter being typed
	note      string
	up, down  int // rows of the list out of sight
}

// NewMigrate makes migrate's picker. from, to, move and copy are what the
// command line gave: "" and false for what is to be asked.
func NewMigrate(profiles []MigrateProfile, sessions map[string][]MigrateSession, from, to string, move, copy, dryRun bool) *Migrate {
	m := &Migrate{Profiles: profiles, Sessions: sessions, From: from, To: to, Move: move, Copy: copy, DryRun: dryRun,
		W: 100, H: 30, described: map[[2]string]bool{}}
	m.asked = [numSteps]bool{stepFrom: from == "", stepSession: true, stepTo: to == "", stepMode: !move && !copy, stepConfirm: !dryRun}
	if !m.asked[stepFrom] {
		m.step = stepSession
	}
	return m
}

// Chosen is the migration that was chosen, once Update has returned
// ActMigrate.
func (m *Migrate) Chosen() (from string, s MigrateSession, to string, move bool) {
	s, _ = m.chosenSession()
	return m.From, s, m.To, m.Move
}

func (m *Migrate) chosenSession() (MigrateSession, bool) {
	for _, s := range m.Sessions[m.From] {
		if s.ID == m.session {
			return s, true
		}
	}
	return MigrateSession{}, false
}

// sources are the profiles a session can be taken from: not the
// destination, when the command line named it.
func (m *Migrate) sources() []MigrateProfile {
	var out []MigrateProfile
	for _, p := range m.Profiles {
		if m.asked[stepTo] || p.Name != m.To {
			out = append(out, p)
		}
	}
	return out
}

// dests are the profiles a session of profile from can be put in.
func (m *Migrate) dests(from string) []MigrateProfile { return destinations(m.Profiles, from) }

// visible is the source profile's sessions, through the filter.
func (m *Migrate) visible() []MigrateSession {
	all := m.Sessions[m.From]
	if m.filter == "" {
		return all
	}
	want := strings.ToLower(m.filter)
	var list []MigrateSession
	for _, s := range all {
		if strings.Contains(strings.ToLower(s.Label+" "+s.Cwd+" "+s.Project+" "+s.ID+" "+s.State), want) {
			list = append(list, s)
		}
	}
	return list
}

// count is how many rows the step shown has.
func (m *Migrate) count() int {
	switch m.step {
	case stepFrom:
		return len(m.sources())
	case stepSession:
		return len(m.visible())
	case stepTo:
		return len(m.dests(m.From))
	}
	return 2 // copy or move; no or yes
}

// The rows of the copy-or-move list. Copy is first, and so where the
// cursor starts: Enter alone never chooses the one that takes the session
// away from its profile.
const (
	modeCopy = iota
	modeMove
)

// cursorSession is the ID of the session the cursor is on; "" when the
// sessions are not what is shown.
func (m *Migrate) cursorSession() string {
	if m.step != stepSession {
		return ""
	}
	if list, i := m.visible(), m.sel[stepSession]; i >= 0 && i < len(list) {
		return list[i].ID
	}
	return ""
}

// stayOn puts the cursor back on the session with that ID after the list
// changed under it: Enter must take the session the user chose.
func (m *Migrate) stayOn(id string) {
	if id == "" {
		return
	}
	for i, s := range m.visible() {
		if s.ID == id {
			m.sel[stepSession] = i
			return
		}
	}
}

func (m *Migrate) clamp() {
	m.sel[m.step] = max(0, min(m.sel[m.step], m.count()-1))
}

// Update applies one message: a key press or data that arrived.
func (m *Migrate) Update(msg any) Action {
	switch t := msg.(type) {
	case term.Key:
		return m.key(t)
	case MsgResize:
		if t.W > 0 && t.H > 0 {
			m.W, m.H = t.W, t.H
		}
	case MsgDescribed:
		// A label that arrives can bring a session into a kept filter,
		// above the one the cursor is on.
		on := m.cursorSession()
		list := m.Sessions[t.Profile]
		for i := range list {
			if list[i].ID == t.ID {
				list[i].Label, list[i].LabelKind, list[i].Cwd = t.Label, t.Kind, t.Cwd
			}
		}
		m.described[[2]string{t.Profile, t.ID}] = true
		m.stayOn(on)
	case MsgNote:
		m.note = t.Text
	}
	return Action{}
}

// key applies one key press.
//
// At the go-ahead the answer is the row the cursor is on when Enter is
// pressed, and the cursor starts on No. It moves there only with keys that
// are not characters (the arrows, Home, End, PgUp, PgDn): j and k, which
// move it everywhere else, do nothing, and there is no y. So no text,
// typed ahead or pasted, says yes: at worst its line end says no.
func (m *Migrate) key(k term.Key) Action {
	if k.Type == term.KeyCtrlC {
		return Action{Kind: ActQuit}
	}
	if k.Type == term.KeyUnknown || k.Type == term.KeyFocusIn || k.Type == term.KeyFocusOut {
		// Not a key press: not even the note goes for it. A focus report
		// comes from a terminal another program left reporting; this
		// picker does not ask for them.
		return Action{}
	}
	if k.Paste {
		// Pasted text is text for the filter, and no key anywhere.
		if m.typing && k.Type == term.KeyRune && m.W >= minW && m.H >= minH {
			m.note = ""
			m.keyFilter(k)
		}
		return Action{}
	}
	if m.W < minW || m.H < minH {
		// Nothing is shown to act on: only leaving works.
		if k.Type == term.KeyEsc || (k.Type == term.KeyRune && k.Rune == 'q') {
			return Action{Kind: ActQuit}
		}
		return Action{}
	}
	m.note = ""
	if m.typing {
		m.keyFilter(k)
		return Action{}
	}
	m.clamp()
	page := max(1, m.listRows()-1)
	switch k.Type {
	case term.KeyUp:
		m.sel[m.step]--
	case term.KeyDown:
		m.sel[m.step]++
	case term.KeyPgUp:
		m.sel[m.step] -= page
	case term.KeyPgDn:
		m.sel[m.step] += page
	case term.KeyHome:
		m.sel[m.step] = 0
	case term.KeyEnd:
		m.sel[m.step] = m.count() - 1
	case term.KeyLeft:
		return m.back()
	case term.KeyEsc:
		if m.step == stepSession && m.filter != "" {
			m.setFilter("")
			break
		}
		return Action{Kind: ActQuit}
	case term.KeyEnter:
		return m.choose()
	case term.KeyRune:
		switch k.Rune {
		case 'q':
			return Action{Kind: ActQuit}
		case 'k':
			if m.step != stepConfirm {
				m.sel[m.step]--
			}
		case 'j':
			if m.step != stepConfirm {
				m.sel[m.step]++
			}
		case 'h':
			return m.back()
		case '/':
			if m.step == stepSession {
				m.typing = true
				m.input.set(m.filter)
			}
		case 'n':
			if m.step == stepConfirm {
				return Action{Kind: ActQuit}
			}
		}
	}
	m.clamp()
	return Action{}
}

func (m *Migrate) setFilter(text string) {
	m.filter, m.sel[stepSession], m.off[stepSession] = text, 0, 0
}

func (m *Migrate) keyFilter(k term.Key) {
	done, cancelled := m.input.key(k)
	if text := m.input.String(); text != m.filter {
		// Not for a key that leaves the text as it is (Enter, to keep it,
		// or one that moves the cursor in the line): the cursor stays on
		// the session it was moved to.
		m.setFilter(text)
	}
	switch {
	case cancelled:
		m.setFilter("")
		m.typing = false
	case done:
		if m.filter != "" && len(m.visible()) == 0 {
			break // nothing to keep: the filter stays open to be changed
		}
		m.typing = false
	}
}

// choose is Enter: the row the cursor is on answers the step.
func (m *Migrate) choose() Action {
	i := m.sel[m.step]
	switch m.step {
	case stepFrom:
		list := m.sources()
		if i >= len(list) {
			return Action{}
		}
		p := list[i]
		switch {
		case len(m.Sessions[p.Name]) == 0:
			m.note = p.Name + " has no sessions."
			return Action{}
		case m.asked[stepTo] && len(m.dests(p.Name)) == 0:
			m.note = "There is no other profile to migrate a session of " + p.Name + " to: make one with claude-profile new NAME."
			return Action{}
		}
		if p.Name != m.From {
			m.setFilter("")
			m.sel[stepTo], m.off[stepTo] = 0, 0
		}
		m.From = p.Name
	case stepSession:
		list := m.visible()
		if i >= len(list) {
			return Action{}
		}
		if list[i].Blocked != "" {
			m.note = list[i].Blocked
			return Action{}
		}
		m.session = list[i].ID
	case stepTo:
		list := m.dests(m.From)
		if i >= len(list) {
			return Action{}
		}
		m.To = list[i].Name
	case stepMode:
		m.Move, m.Copy = i == modeMove, i != modeMove
	case stepConfirm:
		if i != 1 {
			return Action{Kind: ActQuit}
		}
		return Action{Kind: ActMigrate}
	}
	for s := m.step + 1; s < numSteps; s++ {
		if m.asked[s] {
			m.step = s
			if s == stepConfirm {
				m.sel[s] = 0 // on "No"
			}
			return Action{Kind: ActAsk}
		}
	}
	return Action{Kind: ActMigrate}
}

// back returns to the question asked before this one, if there was one.
func (m *Migrate) back() Action {
	for s := m.step - 1; s >= 0; s-- {
		if m.asked[s] {
			m.step = s
			return Action{Kind: ActAsk}
		}
	}
	return Action{}
}

func (m *Migrate) hasBack() bool {
	for s := m.step - 1; s >= 0; s-- {
		if m.asked[s] {
			return true
		}
	}
	return false
}

func (m *Migrate) bodyRows() int { return max(1, m.H-4) }

// listTop is the body's lines above a list's first row: the question,
// what is decided so far, an empty line and the columns' names.
const listTop = 4

func (m *Migrate) listRows() int { return max(1, m.bodyRows()-listTop) }

// View is the screen: exactly H lines of exactly W columns each.
func (m *Migrate) View() []string {
	if m.W < minW || m.H < minH {
		out := make([]string, 0, m.H)
		out = append(out, term.Fit(fmt.Sprintf("The session picker needs %d×%d; this terminal is %d×%d.", minW, minH, m.W, m.H), m.W))
		out = append(out, term.Fit("Enlarge it, or q and: "+m.commandLine()+" --to PROFILE SESSION", m.W))
		for len(out) < m.H {
			out = append(out, strings.Repeat(" ", m.W))
		}
		return out[:max(0, m.H)]
	}
	m.clamp()
	m.up, m.down = 0, 0
	rows := m.bodyRows()
	body := m.body(m.W, rows)
	out := make([]string, 0, m.H)
	out = append(out, m.header(), dim(border(m.W, m.up, "↑")))
	out = append(out, body...)
	return append(out, dim(border(m.W, m.down, "↓")), m.footer())
}

// command is the name of the command that shows the picker.
func (m *Migrate) command() string {
	if m.Command == "" {
		return "migrate"
	}
	return m.Command
}

// commandLine is the start of the command line that names everything:
// migrate needs its mode, move and copy are their mode.
func (m *Migrate) commandLine() string {
	if m.command() == "migrate" {
		return "claude-profile migrate --move|--copy"
	}
	return "claude-profile " + m.command()
}

func (m *Migrate) header() string {
	var l line
	l.add(" claude-profile "+m.command(), bold)
	if m.DryRun {
		l.add("  dry run: nothing will be changed", fgStyle(m.Colour, yellow))
	}
	return render(l, m.W, false)
}

func (m *Migrate) footer() string {
	if m.typing {
		return typedLine(m.W, " Filter sessions: ", &m.input, "   Enter keep · Esc clear", dim)
	}
	if m.note != "" {
		var l line
		l.add(" "+m.note, bold)
		return render(l, m.W, false)
	}
	back := ""
	if m.hasBack() {
		back = "  ← back"
	}
	var help []string
	switch m.step {
	case stepSession:
		help = []string{" ↑↓ PgUp PgDn move  Enter choose  / filter" + back + "  q quit: nothing is changed", " ↑↓ move  Enter choose  / filter" + back + "  q quit"}
	case stepConfirm:
		help = []string{" ↑↓ move  Enter choose  n no" + back + "  q quit: nothing is changed", " ↑↓ move  Enter choose  n no" + back + "  q quit"}
	default:
		help = []string{" ↑↓ move  Enter choose" + back + "  q quit: nothing is changed", " ↑↓ move  Enter choose" + back + "  q quit"}
	}
	for _, h := range help {
		if term.Width(h) <= m.W {
			return dim(term.Fit(h, m.W))
		}
	}
	return dim(term.Fit(help[len(help)-1], m.W))
}

// sessionName is what a session is called where one line names it.
func (m *Migrate) sessionName(s MigrateSession) string {
	if label := term.Clean(s.Label); label != "" {
		return label
	}
	return s.ID
}

// trail is what is decided so far, by the command line or by a choice.
func (m *Migrate) trail() string {
	var parts []string
	if !m.asked[stepFrom] || m.step > stepFrom {
		parts = append(parts, "from "+m.From)
	}
	if s, ok := m.chosenSession(); ok && m.step > stepSession {
		parts = append(parts, "session "+m.sessionName(s))
	}
	if !m.asked[stepTo] || m.step > stepTo {
		parts = append(parts, "to "+m.To)
	}
	if !m.asked[stepMode] || m.step > stepMode {
		if m.Move {
			parts = append(parts, "move")
		} else {
			parts = append(parts, "copy")
		}
	}
	return strings.Join(parts, " · ")
}

func (m *Migrate) body(w, rows int) []string {
	question := map[migrateStep]string{
		stepFrom:    "Migrate a session from which profile?",
		stepSession: "Which session of " + m.From + "? (newest first)",
		stepTo:      "Migrate it to which profile?",
		stepMode:    "Copy it there, or move it?",
		stepConfirm: "Move this session?",
	}[m.step]
	if m.step == stepConfirm && m.Copy {
		question = "Copy this session?"
	}
	var q, t line
	q.add(" "+question, bold)
	t.add(" "+m.trail(), dim)
	out := []string{render(q, w, false), render(t, w, false), strings.Repeat(" ", w)}
	switch m.step {
	case stepFrom:
		out = append(out, m.profileLines(w, rows-len(out), m.sources())...)
	case stepSession:
		out = append(out, m.sessionLines(w, rows-len(out))...)
	case stepTo:
		out = append(out, m.profileLines(w, rows-len(out), m.dests(m.From))...)
	case stepMode:
		out = append(out, m.modeLines(w)...)
	case stepConfirm:
		out = append(out, m.confirmLines(w)...)
	}
	return pad(out, w, rows)
}

// window is which of n rows are drawn in a list of rows lines, moved so
// that the selected one is among them.
func (m *Migrate) window(n, rows int) (first, last int) {
	sel, off := m.sel[m.step], m.off[m.step]
	if sel < off {
		off = sel
	}
	if sel >= off+rows {
		off = sel - rows + 1
	}
	off = max(0, min(off, max(0, n-rows)))
	m.off[m.step] = off
	last = min(n, off+rows)
	m.up, m.down = off, n-last
	return off, last
}

func mark(selected bool) string {
	if selected {
		return " " + symCursor + " "
	}
	return "   "
}

// profileLines is a list of profiles: the columns' names, then a row each.
// Each row has the same widths whatever the profiles are.
func (m *Migrate) profileLines(w, rows int, list []MigrateProfile) []string {
	const nameW, countW = 24, 8
	accountW := max(1, w-3-nameW-1-1-countW-1)
	var h line
	h.add("   "+term.Fit("profile", nameW)+" "+term.Fit("account", accountW)+" "+term.FitRight("sessions", countW), dim)
	out := []string{render(h, w, false)}
	first, last := m.window(len(list), max(1, rows-1))
	for i := first; i < last; i++ {
		p := list[i]
		selected := i == m.sel[m.step]
		account := p.Account
		if account == "" {
			account = "not logged in"
		}
		if p.Reserved {
			account += " (Claude Desktop's)"
		}
		var l line
		l.add(mark(selected), bold)
		l.add(term.Fit(p.Name, nameW), xtermStyle(m.Colour, p.Xterm, selected))
		l.add(" "+term.Fit(account, accountW), dim)
		l.add(" "+term.FitRight(fmt.Sprint(len(m.Sessions[p.Name])), countW), plain)
		out = append(out, render(l, w, selected))
	}
	return out
}

// migrateCols is how wide the directory and the label of a session's row
// are in a list w columns wide. A narrow one drops the directory: the
// session's name is what tells one from another.
type migrateCols struct{ cwd, label int }

func migrateSessionCols(w int) migrateCols {
	// marker(3) written(16) size(1+9) state(1+7)
	rest := w - (3 + 16 + 10 + 8)
	var c migrateCols
	if rest >= 44 {
		c.cwd = max(10, min(32, (rest-2)*2/5))
		rest -= c.cwd + 1
	}
	c.label = max(1, rest-1)
	return c
}

func (m *Migrate) short(path string) string {
	if m.Home != "" && (path == m.Home || strings.HasPrefix(path, m.Home+"/")) {
		return "~" + strings.TrimPrefix(path, m.Home)
	}
	return path
}

// sessionLines is the source profile's sessions: when each was last
// written, where it worked, what it is called, how big its transcript is,
// and that it is running.
func (m *Migrate) sessionLines(w, rows int) []string {
	c := migrateSessionCols(w)
	list := m.visible()
	tail := fmt.Sprintf("session  (%d)", len(list))
	if m.filter != "" {
		tail += " /" + m.filter
	}
	var h line
	h.add("   "+term.Fit("last written", 16), dim)
	if c.cwd > 0 {
		h.add(" "+term.Fit("directory", c.cwd), dim)
	}
	h.add(" "+term.Fit(tail, c.label)+" "+term.FitRight("size", 9), dim)
	out := []string{render(h, w, false)}
	if len(list) == 0 {
		text := "no sessions"
		if m.filter != "" {
			text = "no session matches /" + m.filter
		}
		var l line
		l.add("   "+text, dim)
		return append(out, render(l, w, false))
	}
	first, last := m.window(len(list), max(1, rows-1))
	for i := first; i < last; i++ {
		s := list[i]
		selected := i == m.sel[stepSession]
		known := m.described[[2]string{m.From, s.ID}]
		text := plain
		if s.Blocked != "" {
			text = dim
		}
		cwd, label := term.Clean(m.short(s.Cwd)), term.Clean(s.Label)
		switch {
		case cwd == "" && known:
			cwd = term.Clean(s.Project)
		case cwd == "":
			cwd = symLoading
		}
		labelStyle := text
		switch {
		case label == "" && known:
			label = "(untitled)"
		case label == "":
			label, labelStyle = symLoading, dim
		case s.LabelKind == resume.KindGenerated:
			label = symGenerated + " " + label
		}
		var l line
		l.add(mark(selected), bold)
		l.add(term.Fit(s.ModTime.Local().Format("2006-01-02 15:04"), 16), text)
		if c.cwd > 0 {
			l.add(" "+term.FitLeft(cwd, c.cwd), dim)
		}
		l.add(" "+term.Fit(label, c.label), labelStyle)
		l.add(" "+term.FitRight(s.Size, 9), text)
		l.add(" "+term.Fit(s.State, 7), fgStyle(m.Colour, yellow))
		out = append(out, render(l, w, selected))
	}
	return out
}

func (m *Migrate) modeLines(w int) []string {
	rows := []struct{ name, about string }{
		modeCopy: {"Copy", m.From + " keeps it: " + m.To + " gets a fork of it, under a new ID"},
		modeMove: {"Move", m.From + " no longer has it afterwards: " + m.To + " has it, under the same ID"},
	}
	var h line
	h.add("   "+term.Fit("what", 6)+" what it does", dim)
	out := []string{render(h, w, false)}
	for i, r := range rows {
		selected := i == m.sel[stepMode]
		var l line
		l.add(mark(selected), bold)
		l.add(term.Fit(r.name, 6), bold)
		l.add(" "+r.about, plain)
		out = append(out, render(l, w, selected))
	}
	return out
}

func (m *Migrate) confirmLines(w int) []string {
	s, _ := m.chosenSession()
	var id, what line
	id.add("   "+s.ID+"  ", plain)
	// Not the ID a second time, where the session has nothing to call it by.
	if label := term.Clean(s.Label); label != "" {
		id.add(label, bold)
	} else {
		id.add("(untitled)", dim)
	}
	verb := "move"
	if m.Copy {
		verb = "copy"
		what.add("   "+m.From+" keeps it: "+m.To+" gets a fork of it, under a new ID.", plain)
	} else {
		what.add("   "+m.From+" no longer has it afterwards: "+m.To+" has it, under the same ID.", plain)
	}
	out := []string{render(id, w, false), render(what, w, false), strings.Repeat(" ", w)}
	for i, text := range []string{"No: change nothing", "Yes: " + verb + " it"} {
		selected := i == m.sel[stepConfirm]
		var l line
		l.add(mark(selected), bold)
		l.add(text, plain)
		out = append(out, render(l, w, selected))
	}
	return out
}

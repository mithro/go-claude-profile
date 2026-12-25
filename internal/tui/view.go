package tui

import (
	"fmt"
	"strings"
	"time"

	"github.com/mithro/go-claude-profile/internal/inventory"
	"github.com/mithro/go-claude-profile/internal/marks"
	"github.com/mithro/go-claude-profile/internal/resume"
	"github.com/mithro/go-claude-profile/internal/sessions"
	"github.com/mithro/go-claude-profile/internal/term"
)

// The symbols are all one column wide in every terminal; true emoji are
// two columns in some and one in others, which breaks the columns.
const (
	// A session's marks (busy, idle, waiting, suspended, past, outdated,
	// remote control) are in internal/marks, the table the monitor draws
	// from too. These are not states of a session: a Chrome that runs or not.
	symRunning = "●"
	symStopped = "○"
	// symDeleted is in the outdated mark's place when the Claude Code a
	// session runs has had its file deleted (an update removed it).
	symDeleted = "!"
	symCursor  = "▸"
	symLoading = "·"
	// symGenerated is put before a title Claude Code generated, inside the
	// label's cell: it is not a name the session was given, and changes as
	// the session goes on. claude-profile sessions marks them the same way.
	symGenerated = "~"
	// symOwn marks an account's own profile, named as the account: the
	// house is where the account lives.
	symOwn = "⌂"
	symOn  = "on"
	symOff = "off"
)

const (
	minW = 72
	minH = 14
	// rightTop is the right pane's lines above the first session.
	rightTop = 9
)

// Basic colours, as SGR codes.
const (
	red     = 31
	green   = 32
	yellow  = 33
	magenta = 35
	cyan    = 36
)

type styler func(string) string

func sgr(code, s string) string {
	if s == "" {
		return ""
	}
	return "\x1b[" + code + "m" + s + "\x1b[0m"
}

func plain(s string) string { return s }
func bold(s string) string  { return sgr("1", s) }
func dim(s string) string   { return sgr("2", s) }
func rev(s string) string   { return sgr("7", s) }

// fg colours s with a basic colour, when colours are on.
func (m *Model) fg(code int) styler { return fgStyle(m.Colour, code) }

// mark is a table mark's text and how to draw it.
func (m *Model) mark(mk marks.Mark) (string, styler) {
	if !m.Colour {
		return mk.Text, plain
	}
	return mk.Text, func(s string) string { return sgr(mk.SGR, s) }
}

func fgStyle(colour bool, code int) styler {
	if !colour {
		return plain
	}
	return func(s string) string { return sgr(fmt.Sprint(code), s) }
}

// xterm colours s with an xterm-256 colour: an account's colour, the same
// index the status line uses.
func (m *Model) xterm(n int, alsoBold bool) styler { return xtermStyle(m.Colour, n, alsoBold) }

func xtermStyle(colour bool, n int, alsoBold bool) styler {
	return func(s string) string {
		code := ""
		if colour && n > 0 {
			code = fmt.Sprintf("38;5;%d", n)
		}
		if alsoBold {
			code = strings.TrimPrefix(code+";1", ";")
		}
		if code == "" {
			return s
		}
		return sgr(code, s)
	}
}

type seg struct {
	text  string
	style styler
}

type line []seg

func (l *line) add(text string, style styler) {
	if style == nil {
		style = plain
	}
	// Names, paths and versions come from files and from tmux: nothing in
	// them may reach the terminal as a control sequence.
	*l = append(*l, seg{term.Printable(text), style})
}

// render draws l in exactly w columns. A selected line is drawn in reverse
// video, without its own colours.
func render(l line, w int, selected bool) string {
	var text strings.Builder
	for _, s := range l {
		text.WriteString(s.text)
	}
	if selected || term.Width(text.String()) > w {
		out := term.Fit(text.String(), w)
		if selected {
			return rev(out)
		}
		return out
	}
	var b strings.Builder
	for _, s := range l {
		b.WriteString(s.style(s.text))
	}
	b.WriteString(strings.Repeat(" ", w-term.Width(text.String())))
	return b.String()
}

// minTyped is the fewest columns a line being typed is given.
const minTyped = 12

// typedLine draws, in exactly w columns, a line being typed: its label in
// bold, the line with its cursor, and the hint after it. The cursor is a
// block at the end of the line, and anywhere else the character under it
// in reverse video. The line has the columns the label and the hint leave
// it, all of them whatever is typed, and scrolls in them to keep the
// cursor in sight: the hint is at the right edge.
//
// Where that leaves the line under minTyped columns, the line has
// minTyped (the label's end is cut when it must be, to give them), and
// the hint is cut to what is left. How much of the hint shows, and where,
// depends on the terminal and the label, never on what is typed; a hint
// that is an error shows as long as a column is left for it.
func typedLine(w int, label string, in *lineEditor, hint string, hintStyle styler) string {
	label, hint = term.Printable(label), term.Printable(hint)
	if w-term.Width(label) < minTyped {
		label = term.Truncate(label, max(0, w-minTyped))
	}
	free := w - term.Width(label) // for the line and the hint
	room := free - term.Width(hint)
	if room < minTyped {
		room = max(2, min(minTyped, free))
		hint = term.Truncate(" "+strings.TrimLeft(hint, " "), free-room)
	}
	before, under, after := in.view(room)
	var l line
	l.add(label, bold)
	l.add(before, plain)
	if under == "" {
		l.add("█", plain)
	} else {
		l.add(under, rev)
	}
	l.add(after, plain)
	// The line takes all its room, wherever the cursor is in it and
	// however long it is: the hint never moves.
	if drawn := term.Width(before) + max(1, term.Width(under)) + term.Width(after); drawn < room {
		l.add(strings.Repeat(" ", room-drawn), plain)
	}
	l.add(hint, hintStyle)
	return render(l, w, false)
}

func (m *Model) bodyRows() int    { return max(1, m.H-4) }
func (m *Model) sessionRows() int { return max(1, m.bodyRows()-rightTop) }
func (m *Model) rightW() int      { return max(1, m.W-m.leftW()-1) }

// leftW is the left pane's width: narrower in a narrow terminal, where
// the sessions need the columns more.
func (m *Model) leftW() int {
	if m.W < 110 {
		return 28
	}
	return 34
}

// border is a horizontal rule of w columns that says how many lines are
// out of sight past it.
func border(w, hidden int, arrow string) string {
	text := ""
	if hidden > 0 {
		text = fmt.Sprintf(" %s %d more ", arrow, hidden)
	}
	if term.Width(text)+4 > w {
		return strings.Repeat("─", w)
	}
	return "──" + text + strings.Repeat("─", w-2-term.Width(text))
}

func (m *Model) short(path string) string {
	if m.Home != "" && (path == m.Home || strings.HasPrefix(path, m.Home+"/")) {
		return "~" + strings.TrimPrefix(path, m.Home)
	}
	return path
}

// age is how long ago t was, in at most 6 columns.
func age(now, t time.Time) string {
	if t.IsZero() {
		return ""
	}
	d := now.Sub(t)
	switch {
	case d < time.Minute:
		return "now"
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	case d < 7*24*time.Hour:
		return fmt.Sprintf("%dd", int(d.Hours()/24))
	case d < 300*24*time.Hour:
		return t.Format("02 Jan")
	}
	return t.Format("2006")
}

// Joined is the rows of the last View that the terminal is to take for the
// end of the row before (see frame).
func (m *Model) Joined() []int { return m.joined }

// View is the screen: exactly H lines of exactly W columns each.
func (m *Model) View() []string {
	m.joined = nil
	if m.W < minW || m.H < minH {
		out := make([]string, 0, m.H)
		out = append(out, term.Fit(fmt.Sprintf("The profile picker needs %d×%d; this terminal is %d×%d.", minW, minH, m.W, m.H), m.W))
		out = append(out, term.Fit("Enlarge it, or q and: claude-profile run --profile NAME", m.W))
		for len(out) < m.H {
			out = append(out, strings.Repeat(" ", m.W))
		}
		return out[:max(0, m.H)]
	}
	m.clamp()
	leftW, rw, rows := m.leftW(), m.rightW(), m.bodyRows()
	m.rightUp, m.rightDown = 0, 0
	left := m.leftPane(rows)
	var right []string
	switch m.mode {
	case modeInventory:
		right = m.scrollPane(rw, rows, ": plugins, skills, MCP servers", m.inventoryLines(rw, m.inv[m.Selected()]))
	case modeHelp:
		right = m.scrollPane(rw, rows, "", m.helpLines(rw))
	case modeChrome:
		right = m.chromePane(rw, rows)
	case modeConfig:
		right = m.configPane(rw, rows)
	default:
		right = m.rightPane(rw, rows)
	}
	if m.menu != nil && m.mode == modeMain {
		m.menu.over(right, 0, rows, rightTop+m.rsel-numActions-m.roff, rw, m.Colour)
	}
	out := make([]string, 0, m.H)
	out = append(out, m.header())
	out = append(out, dim(border(leftW, m.leftUp, "↑")+"┬"+border(rw, m.rightUp, "↑")))
	for i := range rows {
		out = append(out, left[i]+dim("│")+right[i])
	}
	out = append(out, dim(border(leftW, m.leftDown, "↓")+"┴"+border(rw, m.rightDown, "↓")))
	if m.limits != nil {
		// Over both panes: the right one alone is narrower than the form.
		m.limits.over(out, 2, 2+rows, 2+rightTop+m.rsel-numActions-m.roff, m.W, m.Colour)
	}
	if m.move != nil {
		m.move.over(out, 2, 2+rows, 2+rightTop+m.rsel-numActions-m.roff, m.W, m.Colour)
	}
	out = append(out, m.footer())
	if m.told != nil {
		m.joined = m.told.over(out, m.footInUse(), m.W, bold)
	}
	return out
}

// clamp keeps the cursors on rows that exist and the scroll offsets on the
// cursors.
func (m *Model) clamp() {
	rows := m.bodyRows()
	if m.lsel < m.loff {
		m.loff = m.lsel
	}
	if m.lsel >= m.loff+rows {
		m.loff = m.lsel - rows + 1
	}
	// Keep the account's heading on screen with its first profile.
	if m.loff > 0 && m.lsel-1 >= 0 && m.Rows[m.lsel-1].Kind == RowHeading && m.loff == m.lsel {
		m.loff--
	}
	m.loff = max(0, min(m.loff, max(0, len(m.Rows)-rows)))

	list, _ := m.visible()
	m.rsel = max(0, min(m.rsel, numActions+len(list)-1))
	srows := m.sessionRows()
	if i := m.rsel - numActions; i >= 0 {
		if i < m.roff {
			m.roff = i
		}
		if i >= m.roff+srows {
			m.roff = i - srows + 1
		}
	} else {
		m.roff = 0
	}
	m.roff = max(0, min(m.roff, max(0, len(list)-srows)))
}

func (m *Model) header() string {
	var l line
	l.add(" claude-profile", bold)
	if m.Title != "" {
		l.add("  "+m.Title, m.fg(yellow))
	}
	version := symLoading
	if m.installedKnown {
		version = m.installed
		if version == "" {
			version = "?"
		}
	}
	// The same number of columns whichever way the switch stands, so Tab
	// moves nothing.
	here, other := "this window", "new tmux window"
	if m.Window == NewWindow {
		here, other = "a new tmux window", "this window"
	}
	var full, short, least line
	if m.InTmux {
		full.add("launch in: ", dim)
		full.add(here, bold)
		full.add(term.Fit(" (Tab: "+other+")", 36-term.Width(here)), dim)
		short.add("launch in: ", dim)
		short.add(here, bold)
		short.add(term.Fit(" (Tab)", 23-term.Width(here)), dim)
		least.add(term.Fit(here, 17), bold)
	} else {
		full.add("not in tmux: sessions start in this terminal", dim)
		short.add("not in tmux", dim)
	}
	full.add("   claude "+term.Fit(version, 10), dim)
	short.add("   claude "+term.Fit(version, 10), dim)
	lwidth := 0
	for _, s := range l {
		lwidth += term.Width(s.text)
	}
	for _, r := range []line{full, short, least} {
		rwidth := 0
		for _, s := range r {
			rwidth += term.Width(s.text)
		}
		if rwidth > 0 && lwidth+2+rwidth+1 <= m.W {
			return render(l, m.W-rwidth-1, false) + render(r, rwidth, false) + " "
		}
	}
	return render(l, m.W, false)
}

// footInUse reports whether the footer is what keys go to: a line being
// typed, or a box's or form's question.
func (m *Model) footInUse() bool {
	return m.move != nil || m.limits != nil || m.mode == modeName || m.mode == modeFilter
}

func (m *Model) footer() string {
	if m.move != nil {
		var l line
		l.add(m.move.Foot(m.W), bold)
		return render(l, m.W, false)
	}
	if m.limits != nil {
		var l line
		l.add(m.limits.Foot(m.W), bold)
		return render(l, m.W, false)
	}
	switch m.mode {
	case modeName:
		who := m.row().Account
		if who == "" {
			who = "any account"
		}
		label := " Name for the new profile (" + who + "): "
		if m.note != "" {
			return typedLine(m.W, label, &m.input, "   not a name that can be used", m.fg(red))
		}
		return typedLine(m.W, label, &m.input, "   Enter create and log in · Esc cancel", dim)
	case modeFilter:
		return typedLine(m.W, " Filter sessions: ", &m.input, "   Enter keep · Esc clear", dim)
	}
	if m.note != "" {
		var l line
		l.add(" "+m.note, bold)
		return render(l, m.W, false)
	}
	if m.menu != nil {
		return dim(term.Fit(menuFoot(m.W), m.W))
	}
	// The keys that do something where the cursor is, in the longest form
	// that fits.
	var help []string
	switch {
	case m.mode == modeInventory:
		help = []string{" ↑↓ PgUp PgDn scroll  s open settings  Esc back"}
	case m.mode == modeHelp:
		help = []string{" ↑↓ PgUp PgDn scroll  Esc back"}
	case m.mode == modeChrome:
		help = []string{" ↑↓ move  Enter make it this profile's default Chrome  Esc back", " ↑↓ move  Enter make default  Esc back"}
	case m.mode == modeConfig:
		help = []string{" ↑↓ move  Enter make the profile with this config and log it in  Esc back to the name", " ↑↓ move  Enter make it  Esc back"}
	case m.row().Reserved:
		help = []string{
			" Reserved for Claude Desktop: nothing is started or changed here.  ↑↓ move  p plugins  / filter  ? help  q quit",
			" Reserved for Claude Desktop.  ↑↓ move  p plugins  / filter  ? help  q quit",
			" Reserved for Claude Desktop.  ↑↓ move  ? help  q quit",
		}
	case m.row().Kind == RowMake:
		help = []string{" ↑↓ move  Enter create it, log it in and start a session  ? keys and symbols  q quit", " ↑↓ move  Enter create it  ? help  q quit"}
	case m.row().Kind == RowNew:
		help = []string{" ↑↓ move  Enter name the new profile and log it in  ? keys and symbols  q quit", " ↑↓ move  Enter name it  ? help  q quit"}
	case m.focus == focusLeft:
		help = []string{
			" ↑↓ move  Enter open  1-9 profile  n new session  + new profile  Tab window  ? keys and symbols  q quit",
			" ↑↓ move  Enter open  1-9 profile  n new  + profile  Tab window  ? help  q quit",
			" ↑↓ move  Enter open  n new  + profile  Tab window  ? help  q quit",
		}
	default:
		help = []string{
			" ↑↓ move  Enter select  n new  r resume  s settings  c chrome  p plugins  / filter  Tab window  ← back  ? help",
			" ↑↓ Enter select  n new  r resume  s c p  / filter  Tab window  ← back  ? help",
			" Enter select  n new  r resume  / filter  Tab window  ← back  ? help",
		}
	}
	for _, h := range help {
		if term.Width(h) <= m.W {
			return dim(term.Fit(h, m.W))
		}
	}
	return dim(term.Fit(help[len(help)-1], m.W))
}

// helpLines is every key and what every symbol means.
func (m *Model) helpLines(w int) []string {
	key := m.fg(cyan)
	k := func(k, text string) helpKey { return helpKey{k, text, key} }
	p := func(k, text string) helpKey { return helpKey{k, text, plain} }
	keys := []helpKey{
		k("↑ ↓  j k", "move; also PgUp PgDn Home End"),
		k("Enter  →", "open the profile; do the row"),
		k("←  Esc", "back; Esc on the left quits"),
		k("1-9", "that profile (not Claude Desktop's)"),
		k("n", "new session (where Tab says)"),
		k("N", "the same, in a new tmux window"),
		k("r", "resume a past session; else jump to the newest"),
		k("s", "edit the profile's settings"),
		k("c", "choose its default Chrome"),
		k("p", "plugins, skills, MCP servers"),
		k("+", "new profile under this account"),
		k("Enter", "on "+symOwn+" + create: create, start (→ no)"),
		k("/", "filter the sessions"),
		k("Tab", "here / in a new tmux window"),
		k("Ctrl-R", "load everything again"),
		k("q  Ctrl-C", "quit"),
	}
	onSession := []helpKey{
		p("Enter", "opens its menu: w window, z suspend, r resume, R restart, L limits, m move"),
		p("Enter Enter", "the first item: a running or suspended one's window, a past one resumed"),
	}
	outdated, outdatedStyle := m.mark(marks.Outdated)
	rem, remStyle := m.mark(marks.Remote)
	symbols := append(legendKeys(m.mark),
		helpKey{outdated, "not the installed version", outdatedStyle},
		helpKey{symDeleted, "a version since deleted: /restart in it", m.fg(red)},
		helpKey{rem, "remote control attached", remStyle},
		helpKey{symLoading, "not known yet", dim},
		p(symGenerated+" title", "generated by Claude Code, not a name"))
	beside := []helpKey{
		p(marks.For(marks.Waiting).Text+"3 "+marks.For(marks.Busy).Text+"3 "+marks.For(marks.Idle).Text+"3", "3 running: waiting / busy / all idle"),
		{marks.For(marks.Past).Text, "nothing running", dim},
		p("1"+symOwn+"name", "the account's own profile (its address)"),
		p(marks.For(marks.Suspended).Text+"1  "+marks.Outdated.Text+"1", "1 suspended; 1 other version"),
	}
	kw := keyWidth(keys, onSession, symbols, beside)
	out := helpSection(nil, w, kw, bold, "Keys", keys)
	out = helpSection(out, w, kw, bold, "Enter on a session", onSession)
	out = helpSection(out, w, kw, bold, "Symbols", symbols)
	return helpSection(out, w, kw, bold, "Beside a profile", beside)
}

// count is one 4-column cell of a profile's row: a symbol and a number.
func (m *Model) count(l *line, known bool, n int, mk marks.Mark, zero string) {
	sym, style := m.mark(mk)
	switch {
	case !known:
		l.add(symLoading+"   ", dim)
	case n == 0:
		l.add(term.Fit(zero, 4), dim)
	default:
		l.add(term.Fit(fmt.Sprintf("%s%d", sym, min(n, 99)), 4), style)
	}
}

func (m *Model) leftPane(rows int) []string {
	leftW := m.leftW()
	m.leftUp, m.leftDown = m.loff, max(0, len(m.Rows)-m.loff-rows)
	out := make([]string, 0, rows)
	number := 0
	for i, r := range m.Rows {
		if r.Kind == RowProfile && !r.Reserved {
			number++ // as jumpProfile counts: a reserved profile has no number
		}
		if i < m.loff || len(out) >= rows {
			continue
		}
		selected := i == m.lsel
		var l line
		mark := " "
		if selected {
			mark = symCursor
		}
		switch r.Kind {
		case RowHeading:
			l.add(" "+term.Fit(r.Text, leftW-1), m.xterm(r.Xterm, true))
		case RowInfo:
			l.add("   "+term.Fit(r.Text, leftW-3), m.xterm(r.Xterm, false))
		case RowProfile:
			digit := " "
			if number <= 9 && !r.Reserved {
				digit = fmt.Sprint(number)
			}
			l.add(mark, bold)
			l.add(digit, dim)
			if r.Own {
				l.add(symOwn, m.xterm(r.Xterm, true))
			} else {
				l.add(" ", plain)
			}
			name := r.Profile
			if r.Warn != "" {
				name += " !"
			}
			l.add(term.Fit(name, leftW-16), m.xterm(r.Xterm, selected))
			l.add(" ", plain)
			var c sessions.Counts
			if m.snap != nil {
				c = m.snap.Count(r.Profile, m.installed)
			}
			// The running count's mark is the most urgent state among the
			// running sessions: waiting, else busy, else idle.
			run := marks.For(marks.Idle)
			switch {
			case c.Waiting > 0:
				run = marks.For(marks.Waiting)
			case c.Busy > 0:
				run = marks.For(marks.Busy)
			}
			known := m.snap != nil
			m.count(&l, known, c.Running, run, marks.For(marks.Past).Text)
			m.count(&l, known, c.Suspended, marks.For(marks.Suspended), "")
			// A session on a deleted file is outdated before the installed
			// version is known, as its row says.
			m.count(&l, known && (m.installedKnown || c.Deleted > 0), c.Outdated, marks.Outdated, "")
		case RowNew:
			l.add(mark, bold)
			l.add("  "+term.Fit("+ new profile", leftW-3), dim)
		case RowMake:
			// The cells of a profile's counts say it can be created: the
			// same columns, whatever arrives.
			l.add(mark, bold)
			l.add(" "+symOwn, dim)
			l.add(term.Fit(r.Profile, leftW-16)+" ", dim)
			l.add(term.Fit("+ create", 12), dim)
		}
		out = append(out, render(l, leftW, selected && m.focus == focusLeft && m.mode != modeName))
	}
	for len(out) < rows {
		out = append(out, strings.Repeat(" ", leftW))
	}
	return out
}

// wrap breaks text at spaces into lines of at most w columns.
func wrap(text string, w int) []string {
	var out []string
	line := ""
	for _, word := range strings.Fields(text) {
		if line != "" && term.Width(line)+1+term.Width(word) > w {
			out = append(out, line)
			line = ""
		}
		if line != "" {
			line += " "
		}
		line += word
	}
	if line != "" {
		out = append(out, line)
	}
	return out
}

// pad fills a pane to its height.
func pad(lines []string, w, rows int) []string {
	for len(lines) < rows {
		lines = append(lines, strings.Repeat(" ", w))
	}
	return lines[:rows]
}

func (m *Model) titleLine(w int, suffix string) string {
	r := m.row()
	p, ok := m.Profiles[r.Profile]
	if !ok {
		// A row with no profile behind it yet ("+ new profile", one not
		// made yet): its account is the row's.
		p = Profile{Account: r.Account, Xterm: r.Xterm}
	}
	var l line
	l.add(" "+r.Profile, m.xterm(p.Xterm, true))
	l.add(suffix, bold)
	l.add("  "+m.short(p.Dir), dim)
	account := p.Account
	if account == "" {
		account = "not logged in"
	}
	lw := 0
	for _, s := range l {
		lw += term.Width(s.text)
	}
	aw := term.Width(account) + 1
	if lw+aw+2 > w {
		return render(l, w, false)
	}
	var a line
	a.add(account+" ", m.xterm(p.Xterm, false))
	return render(l, w-aw, false) + render(a, aw, false)
}

// labelW is the width of the right pane's label column, and label the
// form of a label that fits it.
func labelW(w int) int {
	if w < 70 {
		return 12
	}
	return 24
}

func label(w int, long, short string) string {
	if term.Width(long) < labelW(w) {
		return term.Fit(long, labelW(w))
	}
	return term.Fit(short, labelW(w))
}

func (m *Model) actionLine(w, index int, key, label string, detail line) string {
	selected := m.cursor() == index && m.mode == modeMain
	var l line
	mark := "  "
	if selected && !m.pendingResume {
		mark = symCursor + " "
	}
	l.add(" "+mark, bold)
	l.add(term.Fit(key, 3), m.fg(cyan))
	l.add(label, plain)
	l = append(l, detail...)
	return render(l, w, selected && m.focus == focusRight && !m.pendingResume)
}

func (m *Model) rightPane(w, rows int) []string {
	r := m.row()
	if r.Kind == RowMake {
		return m.makePane(r, w, rows)
	}
	if r.Kind == RowNew {
		who := r.Account
		if who == "" {
			who = "an account you choose at login"
		}
		var t line
		t.add(" New profile for "+who, m.xterm(r.Xterm, true))
		out := []string{render(t, w, false), strings.Repeat(" ", w)}
		if m.mode == modeName && m.note != "" {
			for _, l := range wrap(m.note, w-2) {
				out = append(out, m.fg(red)(term.Fit(" "+l, w)))
			}
			out = append(out, strings.Repeat(" ", w))
		}
		text := "Press Enter and type a name. Claude's own login then runs in the new profile, and a session starts in it. " +
			"Nothing is copied from other profiles."
		if len(m.Configs) > 0 {
			text = "Press Enter, type a name, and choose the profile's config: clean, which manages nothing, " +
				"or one of the configuration's. Claude's own login then runs in the new profile, and a session starts in it. " +
				"No login, history or session is copied from other profiles."
		}
		for _, l := range wrap(text, w-2) {
			out = append(out, dim(term.Fit(" "+l, w)))
		}
		out = append(out, strings.Repeat(" ", w))
		for _, l := range wrap("From the command line: claude-profile new --account EMAIL [--config NAME] NAME", w-2) {
			out = append(out, dim(term.Fit(" "+l, w)))
		}
		return pad(out, w, rows)
	}
	p := m.Profiles[r.Profile]
	inv := m.inv[r.Profile]
	out := []string{m.titleLine(w, ""), strings.Repeat(" ", w)}

	var d line
	where := "in this window"
	if !m.InTmux {
		where = "in this terminal"
	} else if m.Window == NewWindow {
		where = "in a new tmux window"
	}
	d.add(where, dim)
	if r.Reserved {
		d = nil
		d.add("not here: reserved for Claude Desktop", m.fg(yellow))
	}
	out = append(out, m.actionLine(w, actNew, "n", label(w, "New session", "New session"), d))

	d = nil
	if inv == nil {
		d.add(symLoading, dim)
	} else {
		d.add(m.short(inv.Settings), dim)
		switch {
		case inv.SettingsTarget != "" && !inv.SettingsExists:
			d.add(" → missing: "+m.short(inv.SettingsTarget), m.fg(red))
		case inv.SettingsTarget != "":
			d.add(" → "+m.short(inv.SettingsTarget)+" (shared)", m.fg(cyan))
		case !inv.SettingsExists:
			d.add(" (not created yet)", dim)
		}
	}
	out = append(out, m.actionLine(w, actSettings, "s", label(w, "Settings", "Settings"), d))

	d = nil
	if len(p.Chromes) == 0 {
		d.add("none set", dim)
		d.add(" (the Chrome tools use whichever browser is connected)", dim)
	} else {
		name := p.Chromes[0]
		x := 0
		for _, c := range m.Chromes {
			if c.Name == name {
				x = c.Xterm
			}
		}
		d.add(name, m.xterm(x, false))
		switch {
		case m.chromeRunning == nil:
			d.add(" "+symLoading+"        ", dim)
		case m.chromeRunning[name]:
			d.add(" "+symRunning+" running", m.fg(green))
		default:
			d.add(" "+symStopped+" stopped", dim)
		}
		if n := len(p.Chromes) - 1; n > 0 {
			d.add(fmt.Sprintf("  (+%d more it may use)", n), dim)
		}
	}
	out = append(out, m.actionLine(w, actChrome, "c", label(w, "Chrome", "Chrome"), d))

	d = nil
	if inv == nil {
		d.add(symLoading, dim)
	} else {
		on, off := inv.Counts()
		d.add(fmt.Sprintf("%d on", on), m.fg(green))
		d.add(fmt.Sprintf(" · %d off · %d skills · %d MCP", off, len(inv.Skills), len(inv.MCP)), dim)
		if w < 70 {
			d = d[:1]
			d.add(fmt.Sprintf(", %d off, %d skills, %d MCP", off, len(inv.Skills), len(inv.MCP)), dim)
		}
	}
	out = append(out, m.actionLine(w, actPlugins, "p", label(w, "Plugins, skills, MCPs", "Plugins"), d))

	var rc line
	rc.add("      "+label(w, "Remote control", "Remote"), dim)
	if inv == nil {
		rc.add(symLoading, dim)
	} else {
		switch inv.RemoteControl {
		case "on":
			rc.add("on at startup", m.fg(green))
		case "off":
			rc.add("off at startup", dim)
		default:
			rc.add("not set", dim)
		}
	}
	if m.snap != nil {
		if c := m.snap.Count(r.Profile, ""); c.Running > 0 {
			what := "running attached"
			if w < 70 {
				what = "attached"
			}
			rc.add(fmt.Sprintf(" · %s %d of %d %s", marks.Remote.Text, c.Remote, c.Running, what), dim)
		}
	}
	out = append(out, render(rc, w, false), strings.Repeat(" ", w))

	return pad(append(out, m.sessionLines(w, rows-len(out))...), w, rows)
}

// makePane is the right pane on an account's own profile with no profile yet.
func (m *Model) makePane(r Row, w, rows int) []string {
	var t line
	t.add(" "+r.Profile, m.xterm(r.Xterm, true))
	t.add(": no profile yet", bold)
	out := []string{render(t, w, false), strings.Repeat(" ", w)}
	para := func(text string, style styler) {
		for _, l := range wrap(text, w-2) {
			out = append(out, style(term.Fit(" "+l, w)))
		}
		out = append(out, strings.Repeat(" ", w))
	}
	para(symOwn+" "+r.Profile+" is the account's own profile: the one named as the account.", plain)
	from := ""
	if c := m.startConfig(r.Profile, r.Account); c != "" {
		from = ", from the config " + c
	} else if len(m.Configs) > 0 {
		from = " and choose its config"
	}
	para("Press Enter to create it"+from+". Claude's own login then runs in it, for "+r.Account+
		", and a session starts in it. No login, history or session is copied from other profiles.", dim)
	para("From the command line: claude-profile new --account "+r.Account+" "+r.Profile, dim)
	return pad(out, w, rows)
}

// cols is which columns of a session fit in the right pane, and how wide.
// A narrow pane drops the version (the ▲ stays), then the state's word
// (the symbol stays), then the directory: the session's name is what
// tells one from another.
type cols struct {
	state, version  bool
	win, cwd, label int
}

func sessionCols(w int) cols {
	c := cols{state: w >= 60, version: w >= 84, win: 9}
	if w >= 110 {
		c.win = 14 // room for the window's name
	}
	// marker(3) symbol(1) when(1+6) window(1+win) outdated(2) remote(2)
	fixed := 3 + 1 + 7 + 1 + c.win + 2 + 2
	if c.state {
		fixed += 6
	}
	if c.version {
		fixed += 10
	}
	rest := w - fixed
	if rest >= 30 {
		c.cwd = max(10, min(32, (rest-1)*2/5))
		rest -= c.cwd + 1
	}
	c.label = max(1, rest-1)
	return c
}

func (m *Model) sessionLines(w, rows int) []string {
	c := sessionCols(w)
	list, loaded := m.visible()

	var h line
	h.add("    ", dim)
	if c.state {
		h.add(" "+term.Fit("state", 5), dim)
	}
	h.add(" "+term.FitRight("active", 6)+" "+term.Fit("window", c.win), dim)
	if c.version {
		h.add(" "+term.Fit("version", 9), dim)
	}
	h.add("    ", dim)
	if c.cwd > 0 {
		h.add(" "+term.Fit("directory", c.cwd), dim)
	}
	tail := "session"
	switch {
	case loaded && m.filter != "":
		tail = fmt.Sprintf("session  (%d) /%s", len(list), m.filter)
	case loaded:
		tail = fmt.Sprintf("session  (%d)", len(list))
	}
	h.add(" "+term.Fit(tail, c.label), dim)
	out := []string{render(h, w, false)}
	rows--

	if !loaded || len(list) == 0 {
		text := "loading sessions…"
		switch {
		case loaded && m.filter != "":
			text = "no session matches /" + m.filter
		case loaded:
			text = "no sessions yet"
		}
		var l line
		mark := "  "
		if m.pendingResume {
			mark = symCursor + " "
		}
		l.add(" "+mark, bold)
		l.add(text, dim)
		return pad(append(out, render(l, w, m.pendingResume && m.focus == focusRight)), w, rows+1)
	}
	m.rightUp, m.rightDown = m.roff, max(0, len(list)-m.roff-rows)

	now := m.Now()
	for i := m.roff; i < len(list) && len(out) <= rows; i++ {
		s := list[i]
		selected := m.cursor() == numActions+i && m.mode == modeMain
		var l line
		mark := "  "
		if selected {
			mark = symCursor + " "
		}
		l.add(" "+mark, bold)
		st := marks.OfSession(s, now)
		sym, style := m.mark(marks.For(st))
		l.add(sym, style)
		text := plain
		if st == marks.IdleLong {
			text = dim
		}
		if c.state {
			state := s.Status
			switch s.State {
			case sessions.Suspended:
				state = "susp"
			case sessions.Past:
				state = ""
			}
			l.add(" "+term.Fit(state, 5), text)
		}
		l.add(" "+term.FitRight(age(now, s.LastActive()), 6), text)
		win := ""
		switch {
		case s.Tmux != nil:
			win = s.Tmux.Label(m.TmuxSession)
			if c.win >= 14 {
				win += " " + term.Clean(s.Tmux.WindowName)
			}
		case s.State == sessions.Running && s.TmuxRef != "":
			win = "?"
		case s.State == sessions.Running:
			win = fmt.Sprintf("pid %d", s.PID)
		}
		l.add(" "+term.Fit(win, c.win), text)
		if c.version {
			l.add(" "+term.Fit(s.Version, 9), dim)
		}
		switch {
		case s.State == sessions.Running && s.BinaryDeleted:
			l.add(" "+symDeleted, m.fg(red))
		case m.installedKnown && s.OnOldVersion(m.installed):
			ot, otStyle := m.mark(marks.Outdated)
			l.add(" "+ot, otStyle)
		default:
			l.add("  ", plain)
		}
		if s.Remote != "" {
			rt, rs := m.mark(marks.Remote)
			l.add(" "+rt, rs)
		} else {
			l.add("  ", plain)
		}
		known := m.described[s.ID]
		cwd, label := term.Clean(m.short(s.Cwd)), term.Clean(s.Label)
		if cwd == "" && !known {
			cwd = symLoading
		}
		if label == "" {
			label = symLoading
			if known {
				label = "(untitled)"
			}
		} else if s.LabelKind == resume.KindGenerated {
			label = symGenerated + " " + label
		}
		if c.cwd > 0 {
			l.add(" "+term.FitLeft(cwd, c.cwd), dim)
		}
		labelStyle := text
		if label == symLoading {
			labelStyle = dim
		}
		l.add(" "+term.Fit(label, c.label), labelStyle)
		out = append(out, render(l, w, selected && m.focus == focusRight))
	}
	return pad(out, w, rows+1)
}

// inventoryLines is everything the inventory view can scroll through.
func (m *Model) inventoryLines(w int, inv *inventory.Inventory) []string {
	if inv == nil {
		return []string{dim(term.Fit(" loading…", w))}
	}
	var out []string
	head := func(text string) {
		if len(out) > 0 {
			out = append(out, strings.Repeat(" ", w))
		}
		out = append(out, bold(term.Fit(" "+text, w)))
	}
	idW := 0
	for _, p := range inv.Plugins {
		idW = max(idW, term.Width(p.ID))
	}
	idW = min(idW, max(10, w-24))
	item := func(sym string, style styler, text, detail string) {
		var l line
		l.add("  "+term.Fit(sym, 3)+" ", style)
		l.add(text, plain)
		if detail != "" {
			l.add("  "+detail, dim)
		}
		out = append(out, render(l, w, false))
	}
	head("Settings")
	settings := m.short(inv.Settings)
	if inv.SettingsTarget != "" && !inv.SettingsExists {
		settings += " → missing: " + m.short(inv.SettingsTarget)
	} else if inv.SettingsTarget != "" {
		settings += " → " + m.short(inv.SettingsTarget) + " (shared)"
	} else if !inv.SettingsExists {
		settings += " (not created yet)"
	}
	item(" ", plain, settings, "")
	if name := m.Profiles[m.Selected()].Config; name != "" {
		item(" ", plain, "Config: "+name, "doctor compares the profile with it")
	} else {
		item(" ", plain, "Config: none", "give it one with apply --config NAME")
	}
	item(" ", plain, "Remote control at startup: "+inv.RemoteControl, "")
	if inv.Model != "" {
		item(" ", plain, "Model: "+inv.Model, "")
	}
	on, off := inv.Counts()
	head(fmt.Sprintf("Plugins (%d on, %d off, %d known)", on, off, len(inv.Plugins)))
	for _, p := range inv.Plugins {
		detail := p.Version
		if !p.Installed {
			detail = "not installed yet"
		}
		switch {
		case p.Setting != "":
			item("?", m.fg(yellow), term.Fit(p.ID, idW), "settings.json says "+p.Setting+", not true or false")
		case p.State == inventory.Enabled:
			item(symOn, m.fg(green), term.Fit(p.ID, idW), detail)
		case p.State == inventory.Disabled && p.Versions != "":
			item(symOff, m.fg(red), term.Fit(p.ID, idW), "settings.json says "+p.Versions+": a list of versions leaves it off")
		case p.State == inventory.Disabled:
			item(symOff, m.fg(red), term.Fit(p.ID, idW), "")
		default:
			item(symLoading, dim, term.Fit(p.ID, idW), "installed, not switched on in settings.json")
		}
	}
	if len(inv.Plugins) == 0 {
		item(" ", plain, "none", "")
	}
	head(fmt.Sprintf("Skills in the profile's skills directory (%d)", len(inv.Skills)))
	for _, s := range inv.Skills {
		item(symOn, m.fg(green), s, "")
	}
	if len(inv.Skills) == 0 {
		item(" ", plain, "none (plugins bring their own)", "")
	}
	head(fmt.Sprintf("MCP servers for every project (%d)", len(inv.MCP)))
	for _, s := range inv.MCP {
		item(symOn, m.fg(green), s.Name, s.Type)
	}
	if len(inv.MCP) == 0 {
		item(" ", plain, "none (plugins and projects bring their own)", "")
	}
	head(fmt.Sprintf("Plugin marketplaces (%d)", len(inv.Marketplaces)))
	for _, s := range inv.Marketplaces {
		item(" ", plain, s, "")
	}
	head(fmt.Sprintf("claude.ai connectors (%d)", len(inv.ClaudeAI.Connectors)))
	for _, c := range inv.ClaudeAI.Connectors {
		switch c.State {
		case inventory.ConnectorOn:
			item(symOn, m.fg(green), c.Name, "")
		case inventory.ConnectorDenied:
			item(symOff, m.fg(red), c.Name, "denied in settings.json")
		default:
			item(symOff, m.fg(red), c.Name, "settings.json turns every connector off")
		}
	}
	if len(inv.ClaudeAI.Connectors) == 0 {
		item(" ", plain, "none yet", "")
	}
	switch inv.ClaudeAI.SyncedPlugins {
	case "off":
		item(symOff, m.fg(red), "Plugins synced from claude.ai: off", "")
	case "on":
		item(symOn, m.fg(green), "Plugins synced from claude.ai: on", "")
	default:
		item(symOn, m.fg(green), "Plugins synced from claude.ai: on", "Claude Code's default")
	}
	for _, n := range inv.Notes {
		head("Could not read")
		item("!", m.fg(red), n, "")
	}
	return out
}

// scrollPane is a title over lines that scroll.
func (m *Model) scrollPane(w, rows int, suffix string, lines []string) []string {
	out := []string{m.titleLine(w, suffix), strings.Repeat(" ", w)}
	space := rows - len(out)
	m.scroll = max(0, min(m.scroll, len(lines)-space))
	end := min(len(lines), m.scroll+space)
	m.rightUp, m.rightDown = m.scroll, len(lines)-end
	return pad(append(out, lines[m.scroll:end]...), w, rows)
}

// configPane is the chooser of what a new profile starts with. Each row
// has the same widths whatever the configs are.
func (m *Model) configPane(w, rows int) []string {
	out := []string{bold(term.Fit(" new profile "+m.newName+": what it starts with", w)), strings.Repeat(" ", w)}
	nameW := 20
	if w < 60 {
		nameW = 12
	}
	var h line
	h.add("   "+term.Fit("config", nameW)+" what it gives", dim)
	out = append(out, render(h, w, false))
	// As many as fit between the heading and the three lines below, moved
	// so that the selected one is among them.
	fit := max(1, rows-len(out)-3)
	first := max(0, min(m.ssel-fit+1, len(m.Configs)-fit))
	last := min(len(m.Configs), first+fit)
	m.rightUp, m.rightDown = first, len(m.Configs)-last
	for i := first; i < last; i++ {
		s := m.Configs[i]
		var l line
		if i == m.ssel {
			l.add(" "+symCursor+" "+term.Fit(s.Name, nameW), bold)
		} else {
			l.add("   "+term.Fit(s.Name, nameW), plain)
		}
		l.add(" "+s.About, dim)
		out = append(out, render(l, w, i == m.ssel))
	}
	out = append(out, strings.Repeat(" ", w),
		dim(term.Fit(" The profile keeps its own copy of the settings: doctor says when it", w)),
		dim(term.Fit(" differs from this config, and apply brings it back.", w)))
	return pad(out, w, rows)
}

func (m *Model) chromePane(w, rows int) []string {
	p := m.Profiles[m.Selected()]
	out := []string{m.titleLine(w, ": default Chrome"), strings.Repeat(" ", w)}
	if len(m.Chromes) == 0 {
		out = append(out,
			dim(term.Fit(" The configuration has no Chromes. Add one under \"chromes\" (see the", w)),
			dim(term.Fit(" README, \"Colours and Chromes\"), then choose it here.", w)))
		return pad(out, w, rows)
	}
	// name, state and what it is to this profile always; its kind and its
	// account where there is room.
	nameW, accountW := 24, 28
	if w < 84 {
		nameW, accountW = 18, 0
	}
	var h line
	h.add("   "+term.Fit("chrome", nameW)+" "+term.Fit("state", 9)+" "+term.Fit("here", 8), dim)
	if accountW > 0 {
		h.add(" "+term.Fit("kind", 8)+" "+term.Fit("logged in as", accountW), dim)
	}
	out = append(out, render(h, w, false))
	// As many as fit between the heading and the four lines below, moved
	// so that the selected one is among them.
	fit := max(1, rows-len(out)-4)
	first := max(0, min(m.csel-fit+1, len(m.Chromes)-fit))
	last := min(len(m.Chromes), first+fit)
	for i := first; i < last; i++ {
		c := m.Chromes[i]
		selected := i == m.csel
		var l line
		mark := "  "
		if selected {
			mark = symCursor + " "
		}
		l.add(" "+mark, bold)
		l.add(term.Fit(c.Name, nameW), m.xterm(c.Xterm, false))
		switch {
		case m.chromeRunning == nil:
			l.add(" "+term.Fit(symLoading, 9), dim)
		case m.chromeRunning[c.Name]:
			l.add(" "+symRunning+" running", m.fg(green))
		default:
			l.add(" "+symStopped+" stopped", dim)
		}
		use := ""
		for j, name := range p.Chromes {
			if name == c.Name && j == 0 {
				use = "default"
			} else if name == c.Name {
				use = "may use"
			}
		}
		if use == "default" {
			l.add(" "+term.Fit(use, 8), bold)
		} else {
			l.add(" "+term.Fit(use, 8), dim)
		}
		if accountW > 0 {
			l.add(" "+term.Fit(c.Kind, 8), dim)
			account := dim
			if c.Account != "" && p.Account != "" && !strings.EqualFold(c.Account, p.Account) {
				account = m.fg(yellow) // not this profile's account
			}
			l.add(" "+term.Fit(c.Account, accountW), account)
		}
		out = append(out, render(l, w, selected))
	}
	more := ""
	if first > 0 {
		more = fmt.Sprintf(" ↑ %d more", first)
	}
	if last < len(m.Chromes) {
		more += fmt.Sprintf(" ↓ %d more", len(m.Chromes)-last)
	}
	out = append(out, dim(term.Fit(more, w)),
		dim(term.Fit(" Enter puts it first in the profile's list", w)),
		dim(term.Fit(" in config.local.json. To remove one, or to", w)),
		dim(term.Fit(" set none, edit that file.", w)))
	return pad(out, w, rows)
}

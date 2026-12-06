package tui

import (
	"fmt"
	"strings"
	"time"

	"github.com/mithro/go-claude-profile/internal/inventory"
	"github.com/mithro/go-claude-profile/internal/sessions"
	"github.com/mithro/go-claude-profile/internal/term"
)

// The symbols are all one column wide in every terminal; true emoji are
// two columns in some and one in others, which breaks the columns.
const (
	symBusy      = "●"
	symIdle      = "◐"
	symNone      = "○"
	symSuspended = "‖"
	symOutdated  = "▲"
	symRemote    = "⇄"
	symCursor    = "▸"
	symLoading   = "·"
	symOn        = "✔"
	symOff       = "✘"
)

const (
	leftW = 34
	minW  = 72
	minH  = 14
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
func (m *Model) fg(code int) styler {
	if !m.Colour {
		return plain
	}
	return func(s string) string { return sgr(fmt.Sprint(code), s) }
}

// xterm colours s with an xterm-256 colour: an account's colour, the same
// index the status line uses.
func (m *Model) xterm(n int, alsoBold bool) styler {
	return func(s string) string {
		code := ""
		if m.Colour && n > 0 {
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
	*l = append(*l, seg{text, style})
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

func (m *Model) bodyRows() int    { return max(1, m.H-4) }
func (m *Model) sessionRows() int { return max(1, m.bodyRows()-rightTop) }
func (m *Model) rightW() int      { return max(1, m.W-leftW-1) }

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

// View is the screen: exactly H lines of exactly W columns each.
func (m *Model) View() []string {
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
	rw, rows := m.rightW(), m.bodyRows()
	left := m.leftPane(rows)
	var right []string
	switch m.mode {
	case modeInventory:
		right = m.inventoryPane(rw, rows)
	case modeChrome:
		right = m.chromePane(rw, rows)
	default:
		right = m.rightPane(rw, rows)
	}
	out := make([]string, 0, m.H)
	out = append(out, m.header())
	out = append(out, dim(strings.Repeat("─", leftW)+"┬"+strings.Repeat("─", rw)))
	for i := range rows {
		out = append(out, left[i]+dim("│")+right[i])
	}
	out = append(out, dim(strings.Repeat("─", leftW)+"┴"+strings.Repeat("─", rw)))
	out = append(out, m.footer())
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
	var r line
	switch {
	case !m.InTmux:
		r.add("not in tmux: sessions start in this terminal", dim)
	case m.Window == NewWindow:
		r.add("launch in: ", dim)
		r.add("a new tmux window", bold)
		r.add(" (Tab: this window)", dim)
	default:
		r.add("launch in: ", dim)
		r.add("this window", bold)
		r.add(" (Tab: new tmux window)", dim)
	}
	version := symLoading
	if m.installedKnown {
		version = m.installed
		if version == "" {
			version = "?"
		}
	}
	r.add("   claude "+term.Fit(version, 10), dim)
	rwidth := 0
	for _, s := range r {
		rwidth += term.Width(s.text)
	}
	if rwidth >= m.W-16 {
		return render(l, m.W, false)
	}
	return render(l, m.W-rwidth, false) + render(r, rwidth, false)
}

func (m *Model) footer() string {
	switch m.mode {
	case modeName:
		who := m.row().Account
		if who == "" {
			who = "any account"
		}
		var l line
		l.add(" Name for the new profile ("+who+"): ", bold)
		l.add(m.input+"█", plain)
		l.add("   Enter create and log in · Esc cancel", dim)
		return render(l, m.W, false)
	case modeFilter:
		var l line
		l.add(" Filter sessions: ", bold)
		l.add(m.input+"█", plain)
		l.add("   Enter keep · Esc clear", dim)
		return render(l, m.W, false)
	}
	if m.note != "" {
		var l line
		l.add(" "+m.note, bold)
		return render(l, m.W, false)
	}
	help := " ↑↓ move  ⏎ select  1-9 profile  n new  r resume  s settings  c chrome  p plugins  / filter  Tab window  q quit"
	switch m.mode {
	case modeInventory:
		help = " ↑↓ scroll  s open settings  Esc back"
	case modeChrome:
		help = " ↑↓ move  ⏎ make it this profile's default Chrome  Esc back"
	}
	return dim(term.Fit(help, m.W))
}

// count is one 4-column cell of a profile's row: a symbol and a number.
func count(l *line, known bool, n int, sym string, style styler, zero string) {
	switch {
	case !known:
		l.add(" "+symLoading+"  ", dim)
	case n == 0:
		l.add(term.Fit(zero, 4), dim)
	default:
		l.add(term.Fit(fmt.Sprintf("%s%d", sym, min(n, 99)), 4), style)
	}
}

func (m *Model) leftPane(rows int) []string {
	out := make([]string, 0, rows)
	number := 0
	for i, r := range m.Rows {
		if r.Kind == RowProfile {
			number++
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
		case RowProfile:
			digit := " "
			if number <= 9 {
				digit = fmt.Sprint(number)
			}
			l.add(mark, bold)
			l.add(digit+" ", dim)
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
			running := m.fg(green)
			if c.Busy > 0 {
				running = m.fg(yellow)
			}
			count(&l, m.snap != nil, c.Running, symBusy, running, symNone)
			count(&l, m.snap != nil, c.Suspended, symSuspended, m.fg(cyan), "")
			count(&l, m.snap != nil && m.installedKnown, c.Outdated, symOutdated, m.fg(yellow), "")
		case RowConfig:
			l.add(mark, bold)
			l.add("    "+term.Fit(r.Config+" (config)", leftW-5), plain)
		case RowNew:
			l.add(mark, bold)
			l.add("  "+term.Fit("+ new profile", leftW-3), dim)
		}
		out = append(out, render(l, leftW, selected && m.focus == focusLeft && m.mode != modeName))
	}
	for len(out) < rows {
		out = append(out, strings.Repeat(" ", leftW))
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
	p := m.Profiles[r.Profile]
	var l line
	l.add(" "+r.Profile, m.xterm(p.Xterm, true))
	if r.Kind == RowConfig {
		l.add(" with config "+r.Config, bold)
	}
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

func (m *Model) actionLine(w, index int, key, label string, detail line) string {
	selected := m.rsel == index && m.mode == modeMain
	var l line
	mark := "  "
	if selected && !m.pendingResume {
		mark = symCursor + " "
	}
	l.add(" "+mark, bold)
	l.add(term.Fit(key, 3), m.fg(cyan))
	l.add(term.Fit(label, 24), plain)
	l = append(l, detail...)
	return render(l, w, selected && m.focus == focusRight && !m.pendingResume)
}

func (m *Model) rightPane(w, rows int) []string {
	r := m.row()
	if r.Kind == RowNew {
		who := r.Account
		if who == "" {
			who = "an account you choose at login"
		}
		var t line
		t.add(" New profile for "+who, m.xterm(r.Xterm, true))
		return pad([]string{
			render(t, w, false),
			strings.Repeat(" ", w),
			dim(term.Fit(" Press Enter and type a name. Claude's own login then runs in the new", w)),
			dim(term.Fit(" profile, and a session starts in it. Nothing is copied from other profiles.", w)),
			strings.Repeat(" ", w),
			dim(term.Fit(" The same from the command line:  claude-profile new --account EMAIL NAME", w)),
		}, w, rows)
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
	out = append(out, m.actionLine(w, actNew, "n", "New session", d))

	d = nil
	if inv == nil {
		d.add(symLoading, dim)
	} else {
		d.add(m.short(inv.Settings), dim)
		switch {
		case inv.SettingsTarget != "":
			d.add(" → "+m.short(inv.SettingsTarget)+" (shared)", m.fg(cyan))
		case !inv.SettingsExists:
			d.add(" (not created yet)", dim)
		}
	}
	out = append(out, m.actionLine(w, actSettings, "s", "Settings", d))

	d = nil
	if len(p.Chromes) == 0 {
		d.add("none set (the Chrome tools use whichever browser is connected)", dim)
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
			d.add(" "+symBusy+" running", m.fg(green))
		default:
			d.add(" "+symNone+" stopped", dim)
		}
		if n := len(p.Chromes) - 1; n > 0 {
			d.add(fmt.Sprintf("  (+%d more it may use)", n), dim)
		}
	}
	out = append(out, m.actionLine(w, actChrome, "c", "Chrome", d))

	d = nil
	if inv == nil {
		d.add(symLoading, dim)
	} else {
		on, off := inv.Counts()
		d.add(fmt.Sprintf("%d on", on), m.fg(green))
		d.add(fmt.Sprintf(" · %d off · %d skills · %d MCP", off, len(inv.Skills), len(inv.MCP)), dim)
	}
	out = append(out, m.actionLine(w, actPlugins, "p", "Plugins, skills, MCPs", d))

	var rc line
	rc.add("      "+term.Fit("Remote control", 24), dim)
	if inv == nil {
		rc.add(symLoading, dim)
	} else {
		switch inv.RemoteControl {
		case "on":
			rc.add("on at startup", m.fg(green))
		case "off":
			rc.add("off at startup", dim)
		default:
			rc.add("not set (Claude Code's default)", dim)
		}
	}
	if m.snap != nil {
		if c := m.snap.Count(r.Profile, ""); c.Running > 0 {
			rc.add(fmt.Sprintf(" · %s %d of %d running attached", symRemote, c.Remote, c.Running), dim)
		}
	}
	out = append(out, render(rc, w, false), strings.Repeat(" ", w))

	return pad(append(out, m.sessionLines(w, rows-len(out))...), w, rows)
}

// Session columns: marker(3) glyph(1) state(6) when(7) window(10)
// version(10) outdated(2) remote(2), then the directory and the label.
const sessionFixed = 3 + 1 + 1 + 6 + 7 + 10 + 10 + 2 + 2

func (m *Model) cwdWidth(w int) int { return max(12, min(32, (w-sessionFixed)*2/5)) }

func (m *Model) sessionLines(w, rows int) []string {
	cw := m.cwdWidth(w)
	lw := max(1, w-sessionFixed-cw-1)
	list, loaded := m.visible()

	var h line
	h.add("     "+term.Fit("state", 5)+" "+term.FitRight("active", 6)+" "+term.Fit("window", 9)+
		" "+term.Fit("version", 9)+"     "+term.Fit("directory", cw)+" ", dim)
	tail := "session"
	switch {
	case loaded && m.filter != "":
		tail = fmt.Sprintf("session  (%d match)", len(list))
	case loaded:
		tail = fmt.Sprintf("session  (%d)", len(list))
	}
	h.add(term.Fit(tail, lw), dim)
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

	now := m.Now()
	for i := m.roff; i < len(list) && len(out) <= rows; i++ {
		s := list[i]
		selected := m.rsel == numActions+i && m.mode == modeMain
		var l line
		mark := "  "
		if selected {
			mark = symCursor + " "
		}
		l.add(" "+mark, bold)
		fresh := s.Fresh(now)
		text := plain
		switch {
		case s.State == sessions.Running && s.Status == "busy":
			l.add(symBusy, m.fg(yellow))
		case s.State == sessions.Running && fresh:
			l.add(symIdle, m.fg(green))
		case s.State == sessions.Running:
			l.add(symIdle, dim)
			text = dim
		case s.State == sessions.Suspended:
			l.add(symSuspended, m.fg(cyan))
		default:
			l.add(symNone, dim)
		}
		state := s.Status
		switch s.State {
		case sessions.Suspended:
			state = "susp"
		case sessions.Past:
			state = ""
		}
		l.add(" "+term.Fit(state, 5), text)
		l.add(" "+term.FitRight(age(now, s.LastActive()), 6), text)
		win := ""
		switch {
		case s.Tmux != nil:
			win = s.Tmux.Label(m.TmuxSession)
		case s.State == sessions.Running && s.TmuxRef != "":
			win = "?"
		case s.State == sessions.Running:
			win = fmt.Sprintf("pid %d", s.PID)
		}
		l.add(" "+term.Fit(win, 9), text)
		l.add(" "+term.Fit(s.Version, 9), dim)
		if m.installedKnown && m.installed != "" && s.Version != "" && s.Version != m.installed {
			l.add(" "+symOutdated, m.fg(yellow))
		} else {
			l.add("  ", plain)
		}
		if s.Remote != "" {
			l.add(" "+symRemote, m.fg(magenta))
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
		}
		l.add(" "+term.FitLeft(cwd, cw), dim)
		labelStyle := text
		if label == symLoading {
			labelStyle = dim
		}
		l.add(" "+term.Fit(label, lw), labelStyle)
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
	item := func(sym string, style styler, text, detail string) {
		var l line
		l.add("  "+sym+" ", style)
		l.add(text, plain)
		if detail != "" {
			l.add("  "+detail, dim)
		}
		out = append(out, render(l, w, false))
	}
	head("Settings")
	settings := m.short(inv.Settings)
	if inv.SettingsTarget != "" {
		settings += " → " + m.short(inv.SettingsTarget) + " (shared)"
	} else if !inv.SettingsExists {
		settings += " (not created yet)"
	}
	item(" ", plain, settings, "")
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
		switch p.State {
		case inventory.Enabled:
			item(symOn, m.fg(green), p.ID, detail)
		case inventory.Disabled:
			item(symOff, m.fg(red), p.ID, "off")
		default:
			item(symLoading, dim, p.ID, "installed, not switched on in settings.json")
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
	for _, n := range inv.Notes {
		head("Could not read")
		item("!", m.fg(red), n, "")
	}
	return out
}

func (m *Model) inventoryPane(w, rows int) []string {
	out := []string{m.titleLine(w, ": plugins, skills, MCP servers"), strings.Repeat(" ", w)}
	lines := m.inventoryLines(w, m.inv[m.Selected()])
	space := rows - len(out)
	m.scroll = max(0, min(m.scroll, len(lines)-space))
	end := min(len(lines), m.scroll+space)
	out = append(out, lines[m.scroll:end]...)
	if end < len(lines) && len(out) > 0 {
		out[len(out)-1] = dim(term.Fit(fmt.Sprintf("  ↓ %d more", len(lines)-end+1), w))
	}
	return pad(out, w, rows)
}

func (m *Model) chromePane(w, rows int) []string {
	p := m.Profiles[m.Selected()]
	out := []string{m.titleLine(w, ": default Chrome"), strings.Repeat(" ", w)}
	if len(m.Chromes) == 0 {
		out = append(out,
			dim(term.Fit(" config.json has no Chromes. Add one under \"chromes\" (see the README,", w)),
			dim(term.Fit(" \"Colours and Chromes\"), then choose it here.", w)))
		return pad(out, w, rows)
	}
	for i, c := range m.Chromes {
		selected := i == m.csel
		var l line
		mark := "  "
		if selected {
			mark = symCursor + " "
		}
		l.add(" "+mark, bold)
		l.add(term.Fit(c.Name, 24), m.xterm(c.Xterm, false))
		l.add(" "+term.Fit(c.Kind, 8), dim)
		l.add(" "+term.Fit(c.Account, 28), dim)
		switch {
		case m.chromeRunning == nil:
			l.add(" "+symLoading+"        ", dim)
		case m.chromeRunning[c.Name]:
			l.add(" "+symBusy+" running", m.fg(green))
		default:
			l.add(" "+symNone+" stopped", dim)
		}
		for j, name := range p.Chromes {
			if name != c.Name {
				continue
			}
			if j == 0 {
				l.add("  default", bold)
			} else {
				l.add("  may use", dim)
			}
		}
		out = append(out, render(l, w, selected))
	}
	return pad(out, w, rows)
}

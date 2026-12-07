package tui

import (
	"fmt"
	"math"
	"strings"
	"sync/atomic"
	"time"

	"github.com/mithro/go-claude-profile/internal/monitor"
	"github.com/mithro/go-claude-profile/internal/term"
)

// What the monitor asks of the terminal: to say when it gains and loses the
// focus. A terminal that does not know the request says nothing, and the
// monitor then counts as looked at all the time.
const (
	MonitorEnter = "\x1b[?1004h"
	MonitorLeave = "\x1b[?1004l"
)

// MsgMonitor is a reading. Full is false for one made without the
// transcripts: its tokens, models and sub-agents are still to come.
type MsgMonitor struct {
	Snap monitor.Snapshot
	Full bool
}

// Monitor is the monitor's screen: the table of a reading, scrolled. Like
// the picker's Model it reads nothing itself.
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

	snap *monitor.Snapshot
	full bool
	top  int // the first row of the table shown
}

func NewMonitor() *Monitor {
	m := &Monitor{Viewed: &atomic.Bool{}, Xterm: map[string]int{}, Fast: 5 * time.Second, Slow: 15 * time.Minute}
	m.Viewed.Store(true)
	return m
}

// minMonitorRows is the title, the table's heading, one row of it and the
// footer.
const minMonitorRows = 4

// room is how many rows of the table fit: the screen less the title, the
// table's heading and the footer.
func (m *Monitor) room() int { return max(m.H-3, 0) }

func (m *Monitor) rows() []monitor.Row {
	if m.snap == nil {
		return nil
	}
	return monitor.Rows(*m.snap, m.W)
}

func (m *Monitor) Update(msg any) Action {
	switch t := msg.(type) {
	case MsgResize:
		if t.W > 0 && t.H > 0 {
			m.W, m.H = t.W, t.H
		}
	case MsgMonitor:
		// A reading without transcripts does not take the place of one
		// with: the numbers it lacks would blink out.
		if t.Full || !m.full {
			m.snap, m.full = &t.Snap, t.Full
		}
	case term.Key:
		switch {
		case t.Type == term.KeyCtrlC, t.Type == term.KeyEsc, t.Type == term.KeyRune && t.Rune == 'q':
			return Action{Kind: ActQuit}
		case t.Type == term.KeyFocusIn:
			// Looked at again: what is shown may be a quarter of an hour
			// old.
			m.Viewed.Store(true)
			return Action{Kind: ActRefresh}
		case t.Type == term.KeyFocusOut:
			m.Viewed.Store(false)
		case t.Type == term.KeyRune && t.Rune == 'r', t.Type == term.KeyCtrlR:
			return Action{Kind: ActRefresh}
		case t.Type == term.KeyUp, t.Type == term.KeyRune && t.Rune == 'k':
			m.top--
		case t.Type == term.KeyDown, t.Type == term.KeyRune && t.Rune == 'j':
			m.top++
		case t.Type == term.KeyPgUp:
			m.top -= m.room()
		case t.Type == term.KeyPgDn, t.Type == term.KeyRune && t.Rune == ' ':
			m.top += m.room()
		case t.Type == term.KeyHome:
			m.top = 0
		case t.Type == term.KeyEnd:
			m.top = math.MaxInt32
		}
	}
	// The table's heading is its first row and is always shown.
	m.top = max(0, min(m.top, len(m.rows())-1-m.room()))
	return Action{}
}

func (m *Monitor) style(code string) styler {
	if !m.Colour {
		return plain
	}
	return func(s string) string { return sgr(code, s) }
}

func (m *Monitor) View() []string {
	w, h := m.W, m.H
	if w <= 0 || h <= 0 {
		return nil
	}
	lines := make([]string, 0, h)
	if w < monitor.MinWidth || h < minMonitorRows {
		lines = append(lines, term.Fit(fmt.Sprintf("Too small: %dx%d, needs %dx%d. q quits.", w, h, monitor.MinWidth, minMonitorRows), w))
		for len(lines) < h {
			lines = append(lines, strings.Repeat(" ", w))
		}
		return lines[:h]
	}
	every, seen := m.Fast, "viewed"
	if !m.Viewed.Load() {
		every, seen = m.Slow, "not viewed"
	}
	title, right := " claude-profile monitor", "starting "
	if m.snap != nil {
		busy := 0
		for _, s := range m.snap.Sessions {
			if s.Status == "busy" {
				busy++
			}
		}
		// Each part has its width whatever it says, so that a reading
		// moves nothing. On a narrow terminal the parts on the left go
		// first: how often it is read, and whether it counts as looked
		// at, is what only this line says.
		reading := term.Fit("", 23)
		if !m.full {
			reading = term.Fit("reading transcripts…", 23)
		}
		parts := []string{reading, fmt.Sprintf("%3d running, %3d busy   ", len(m.snap.Sessions), busy),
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
	lines = append(lines, m.style("1")(term.Fit(title+strings.Repeat(" ", gap)+right, w)))
	rows := m.rows()
	if len(rows) == 0 {
		rows = []monitor.Row{{Kind: "head", Text: strings.Repeat(" ", w)}}
	}
	lines = append(lines, m.style("2")(rows[0].Text))
	body := rows[1:]
	for i := m.top; i < len(body) && len(lines) < h-1; i++ {
		r := body[i]
		text := r.Text
		switch r.Kind {
		case "account":
			code := "1"
			if n := m.Xterm[r.Account]; n > 0 {
				code = fmt.Sprintf("38;5;%d;1", n)
			}
			text = m.style(code)(text)
		case "profile":
			text = m.style("1")(text)
		case "session":
			// The mark is the third character; it alone says busy, and
			// the whole row says trouble.
			runes := []rune(text)
			mark, rest := string(runes[:3]), string(runes[3:])
			switch {
			case r.Alert:
				text = m.style("31;1")(text)
			case r.Busy:
				text = m.style("32")(mark) + rest
			default:
				text = mark + m.style("2")(rest)
			}
		case "note":
			text = m.style("2")(text)
		}
		lines = append(lines, text)
	}
	for len(lines) < h-1 {
		lines = append(lines, strings.Repeat(" ", w))
	}
	// The footer says what fits: how much is below before the keys, and
	// how to leave before the rest of them.
	more := ""
	if hidden := len(body) - m.top - m.room(); hidden > 0 {
		more = fmt.Sprintf("   %d more below", hidden)
	}
	foot := " q quit"
	for _, keys := range []string{" ↑↓ PgUp PgDn scroll   r read now   q quit" + more, " ↑↓ scroll   r read   q quit" + more,
		" ↑↓  r  q quit" + more, " q quit" + more} {
		if term.Width(keys) <= w {
			foot = keys
			break
		}
	}
	lines = append(lines, m.style("2")(term.Fit(foot, w)))
	return lines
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

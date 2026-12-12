package tui

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mithro/go-claude-profile/internal/marks"
	"github.com/mithro/go-claude-profile/internal/monitor"
	"github.com/mithro/go-claude-profile/internal/sessions"
	"github.com/mithro/go-claude-profile/internal/term"
	"github.com/mithro/go-claude-profile/internal/tmux"
)

func monitorSnap(n int) monitor.Snapshot {
	snap := monitor.Snapshot{TakenAt: time.Date(2026, 12, 7, 13, 14, 15, 0, time.UTC),
		Profiles: []monitor.Slice{{Profile: "work", Account: "w@example.com", Present: true, Sessions: n}}}
	for i := range n {
		status := "idle"
		if i == 0 {
			status = "busy"
		}
		snap.Sessions = append(snap.Sessions, monitor.Session{
			Session: sessions.Session{Profile: "work", State: sessions.Running, ID: fmt.Sprintf("id-%02d", i), Label: fmt.Sprintf("session-%02d", i), Status: status},
			Model:   "claude-opus-5-5"})
	}
	return snap
}

// stripSGR takes the colour sequences out.
func stripSGR(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\x1b' {
			for i < len(s) && s[i] != 'm' {
				i++
			}
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// Every line is the terminal's width and there are as many as rows, at
// every size, with and without colour and before a reading has come.
func TestMonitorFillsTheScreen(t *testing.T) {
	sizes := [][2]int{{monitor.MinWidth, minMonitorRows}, {80, 24}, {100, 10}, {150, 40}, {250, 60}, {20, 10}, {100, 3}, {1, 1}}
	for w := monitor.MinWidth - 2; w < 100; w += 3 {
		sizes = append(sizes, [2]int{w, 12})
	}
	for _, size := range sizes {
		for _, colour := range []bool{false, true} {
			m := NewMonitor()
			m.Colour = colour
			m.Xterm["w@example.com"] = 208
			m.Update(MsgResize{size[0], size[1]})
			check := func(when string) {
				lines := m.View()
				if len(lines) != size[1] {
					t.Errorf("%dx%d %s: %d lines", size[0], size[1], when, len(lines))
				}
				for i, l := range lines {
					if got := term.Width(stripSGR(l)); got != size[0] {
						t.Errorf("%dx%d %s: line %d is %d wide: %q", size[0], size[1], when, i, got, l)
					}
				}
			}
			check("before a reading")
			m.Update(MsgMonitor{Snap: monitorSnap(30)})
			check("with a quick reading")
			m.Update(MsgMonitor{Snap: monitorSnap(30), Full: true})
			m.Update(term.Key{Type: term.KeyFocusOut})
			m.Update(term.Key{Type: term.KeyEnd})
			check("scrolled, not viewed")
		}
	}
}

func TestMonitorKeys(t *testing.T) {
	m := NewMonitor()
	m.Update(MsgResize{120, 10})
	m.Update(MsgMonitor{Snap: monitorSnap(30), Full: true})
	screen := func() string { return strings.Join(m.View(), "\n") }
	if s := screen(); !strings.Contains(s, "30 running,   1 busy") || !strings.Contains(s, "13:14:15") || !strings.Contains(s, "every 5s (viewed)") ||
		!strings.Contains(s, "session-00") || strings.Contains(s, "session-29") || !strings.Contains(s, "more below") {
		t.Errorf("the screen:\n%s", s)
	}
	// Focus: lost, the wait is the long one and nothing is asked for;
	// regained, a reading is asked for at once.
	if act := m.Update(term.Key{Type: term.KeyFocusOut}); act.Kind != ActNone || m.Viewed.Load() || !strings.Contains(screen(), "every 15m (not viewed)") {
		t.Errorf("focus out: %+v, viewed %v\n%s", act, m.Viewed.Load(), screen())
	}
	if act := m.Update(term.Key{Type: term.KeyFocusIn}); act.Kind != ActRefresh || !m.Viewed.Load() {
		t.Errorf("focus in: %+v, viewed %v", act, m.Viewed.Load())
	}
	if act := m.Update(term.Key{Type: term.KeyCtrlR}); act.Kind != ActRefresh {
		t.Errorf("Ctrl-R: %+v", act)
	}
	for _, k := range []term.Key{{Type: term.KeyRune, Rune: 'q'}, {Type: term.KeyEsc}, {Type: term.KeyCtrlC}} {
		if act := m.Update(k); act.Kind != ActQuit {
			t.Errorf("%+v: %+v", k, act)
		}
	}
	// Scrolling stops at both ends, and the heading stays.
	m.Update(term.Key{Type: term.KeyUp})
	if !strings.Contains(screen(), "w@example.com") {
		t.Errorf("scrolled above the top:\n%s", screen())
	}
	m.Update(term.Key{Type: term.KeyEnd})
	m.Update(term.Key{Type: term.KeyPgDn})
	if s := screen(); !strings.Contains(s, "session-29") || strings.Contains(s, "more below") || !strings.Contains(s, "MEM/MAX") {
		t.Errorf("at the end:\n%s", s)
	}
	last := m.View()[m.H-2]
	if !strings.Contains(last, "session-29") {
		t.Errorf("the last row is not at the bottom: %q", last)
	}
	m.Update(term.Key{Type: term.KeyHome})
	if !strings.Contains(screen(), "session-00") {
		t.Errorf("Home:\n%s", screen())
	}
	// Fewer sessions than the scroll position: it comes back.
	m.Update(term.Key{Type: term.KeyEnd})
	m.Update(MsgMonitor{Snap: monitorSnap(2), Full: true})
	if !strings.Contains(screen(), "session-00") {
		t.Errorf("after the list got shorter:\n%s", screen())
	}
}

// A reading made without the transcripts does not take the place of one
// made with them, and says it is waiting for them when it is all there is.
func TestMonitorQuickReading(t *testing.T) {
	m := NewMonitor()
	m.Update(MsgResize{120, 10})
	quick := monitorSnap(1)
	quick.Sessions[0].Model = ""
	m.Update(MsgMonitor{Snap: quick})
	if s := strings.Join(m.View(), "\n"); !strings.Contains(s, "reading transcripts") || strings.Contains(s, "opus-5-5") {
		t.Errorf("a quick reading:\n%s", s)
	}
	m.Update(MsgMonitor{Snap: monitorSnap(1), Full: true})
	m.Update(MsgMonitor{Snap: quick})
	if s := strings.Join(m.View(), "\n"); strings.Contains(s, "reading transcripts") || !strings.Contains(s, "opus-5-5") {
		t.Errorf("a quick reading after a full one:\n%s", s)
	}
}

// Nothing moves when a reading arrives: the title's parts and the table's
// columns are where they were.
func TestMonitorNothingMoves(t *testing.T) {
	m := NewMonitor()
	m.Update(MsgResize{130, 12})
	quick := monitorSnap(3)
	m.Update(MsgMonitor{Snap: quick})
	before := m.View()
	full := monitorSnap(3)
	pct := 1234.0
	full.Sessions[1].CPUPercent = &pct
	full.Sessions[1].Tokens.Output = 999999999
	m.Update(MsgMonitor{Snap: full, Full: true})
	m.Update(term.Key{Type: term.KeyFocusOut})
	after := m.View()
	col := func(lines []string, text string) int {
		for _, l := range lines {
			if i := strings.Index(l, text); i >= 0 {
				return term.Width(l[:i])
			}
		}
		return -1
	}
	for _, text := range []string{"running,", "13:14:15", "every", "session-02", "MODEL", "opus-5-5", "TASKS"} {
		if a, b := col(before, text), col(after, text); a < 0 || a != b {
			t.Errorf("%q was at column %d and is at %d", text, a, b)
		}
	}
}

// The picker takes a terminal's focus reports for nothing.
func TestPickerIgnoresFocusReports(t *testing.T) {
	m := testModel("")
	m.Update(MsgResize{120, 30})
	before := strings.Join(m.View(), "\n")
	for _, k := range term.Parse([]byte("\x1b[I\x1b[O")) {
		if act := m.Update(k); act.Kind != ActNone {
			t.Errorf("%+v: %+v", k, act)
		}
	}
	if after := strings.Join(m.View(), "\n"); after != before {
		t.Errorf("the picker changed on a focus report")
	}
}

// One screen through many sizes, as a terminal being resized: at each it
// is exactly that size, with the cursor's row on it, with the frozen part
// and the columns that fit; and a size too small to draw in says so and
// comes back.
func TestMonitorResizes(t *testing.T) {
	m := NewMonitor()
	m.Update(MsgResize{150, 40})
	m.Update(MsgMonitor{Snap: monitorSnap(30), Full: true})
	m.Update(term.Key{Type: term.KeyEnd})
	for _, size := range [][2]int{{150, 12}, {100, 8}, {60, 6}, {40, 5}, {monitor.MinWidth, minMonitorRows}, {30, 4}, {120, 3}, {170, 14}, {96, 50}, {200, 7}} {
		w, h := size[0], size[1]
		// A change of size keeps the cursor's row on the screen: it is on
		// the last row of the table, so the table's end is at the bottom.
		m.Update(MsgResize{w, h})
		if want := max(0, 34-max(m.room(), 1)); m.top != want || m.cur != 33 {
			t.Errorf("%dx%d: the screen starts at row %d, want %d; the cursor is at %d", w, h, m.top, want, m.cur)
		}
		lines := m.View()
		if len(lines) != h {
			t.Fatalf("%dx%d: %d lines", w, h, len(lines))
		}
		for i, l := range lines {
			if got := term.Width(l); got != w {
				t.Errorf("%dx%d: line %d is %d wide: %q", w, h, i, got, l)
			}
		}
		screen := strings.Join(lines, "\n")
		if w < monitor.MinWidth || h < minMonitorRows {
			if !strings.Contains(screen, "Too small") {
				t.Errorf("%dx%d:\n%s", w, h, screen)
			}
			continue
		}
		// At the end, the last session is on the last row of the table,
		// and nothing is said to be below.
		last := lines[h-2]
		if m.room() > 34 {
			last = screen // the whole table is shown, with room over
		}
		if !strings.Contains(last, "session-29") || strings.Contains(screen, "more below") {
			t.Errorf("%dx%d: not at the end:\n%s", w, h, screen)
		}
		if !strings.Contains(lines[1], "WHERE") || !strings.Contains(lines[1], "STATE") || !(strings.Contains(lines[h-1], "o q") || strings.Contains(lines[h-1], "q quit")) || !strings.Contains(lines[0], "monitor") {
			t.Errorf("%dx%d: heading, footer or title:\n%s", w, h, screen)
		}
		if w >= 34 && !strings.Contains(lines[0], "every 5s") {
			t.Errorf("%dx%d: the title does not say how often it is read: %q", w, h, lines[0])
		}
	}
	// A screen that has grown past the table shows all of it.
	m.Update(MsgResize{120, 60})
	if screen := strings.Join(m.View(), "\n"); !strings.Contains(screen, "session-00") || !strings.Contains(screen, "session-29") {
		t.Errorf("grown past the table:\n%s", screen)
	}
}

// The cursor on an idle session is readable: reverse video with faint
// would draw the text in nearly the colour of the bar, so the cursor's
// row is drawn without faint and without dark grey.
func TestMonitorCursorOnAnIdleSessionIsNotFaint(t *testing.T) {
	m := NewMonitor()
	m.Colour = true
	m.Update(MsgResize{140, 10})
	m.Update(MsgMonitor{Snap: monitorSnap(30), Full: true})
	for range 4 { // the profile, its group, session-00 (busy), session-01 (idle)
		m.Update(term.Key{Type: term.KeyDown})
	}
	var line string
	for _, l := range m.View()[2:] {
		if strings.Contains(l, ";7m") || strings.Contains(l, "[7m") {
			line = l
		}
	}
	if !strings.Contains(stripSGR(line), "session-01") {
		t.Fatalf("the cursor is on %q, want session-01", stripSGR(line))
	}
	for _, seq := range strings.Split(line, "\x1b[")[1:] {
		params := seq[:strings.IndexByte(seq, 'm')]
		for _, p := range strings.Split(params, ";") {
			if p == "2" || p == "90" {
				t.Errorf("the cursor's row has %q in \\x1b[%sm: %q", p, params, line)
			}
		}
	}
}

func TestCursorCode(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"", "7"},
		{"2", "7"},
		{"90", "7"},
		{"31;1", "31;1;7"},
		{"33", "33;7"},
		{"38;5;90;1", "38;5;90;1;7"}, // a 256-colour 90 is a colour, not dark grey
		{"38;2;2;90;2;2", "38;2;2;90;2;7"},
		{"48;5;2", "48;5;2;7"},
		{"38;5", "38;5;7"}, // truncated: kept as it is
		{"38", "38;7"},
	} {
		if got := cursorCode(c.in); got != c.want {
			t.Errorf("cursorCode(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

// The cursor: ↑↓ move it a row, PgUp PgDn a screen, Home End to the
// ends, and the rows shown follow it. It is reversed in colour, and
// marked with > without.
func TestMonitorCursor(t *testing.T) {
	for _, colour := range []bool{false, true} {
		m := NewMonitor()
		m.Colour = colour
		m.Update(MsgResize{140, 10})
		m.Update(MsgMonitor{Snap: monitorSnap(30), Full: true})
		cursorLine := func() string {
			for _, l := range m.View()[2:] {
				reversed := strings.Contains(l, ";7m") || strings.Contains(l, "[7m")
				if (colour && reversed) || (!colour && strings.HasPrefix(l, ">")) {
					return stripSGR(l)
				}
			}
			return ""
		}
		if l := cursorLine(); !strings.Contains(l, "w@example.com") {
			t.Errorf("colour %v: the cursor starts on %q", colour, l)
		}
		// The profile, its sessions in no tmux pane, the first of them.
		for range 3 {
			m.Update(term.Key{Type: term.KeyDown})
		}
		if l := cursorLine(); !strings.Contains(l, "session-00") {
			t.Errorf("colour %v: three down is %q", colour, l)
		}
		// A screen down is the rows shown less one, so that the row the
		// cursor was on is still on the screen.
		m.Update(term.Key{Type: term.KeyPgDn})
		if l := cursorLine(); !strings.Contains(l, fmt.Sprintf("session-%02d", m.room()-1)) {
			t.Errorf("colour %v: a page down is %q (room %d)", colour, l, m.room())
		}
		m.Update(term.Key{Type: term.KeyEnd})
		if l := cursorLine(); !strings.Contains(l, "session-29") || !strings.Contains(stripSGR(m.View()[m.H-2]), "session-29") {
			t.Errorf("colour %v: End is %q", colour, l)
		}
		m.Update(term.Key{Type: term.KeyDown})
		if m.cur != 33 {
			t.Errorf("colour %v: past the end: %d", colour, m.cur)
		}
		// Never on the blank line above an account, which is shown above
		// the first.
		m.Update(term.Key{Type: term.KeyPgUp})
		m.Update(term.Key{Type: term.KeyHome})
		m.Update(term.Key{Type: term.KeyUp})
		if m.cur != 1 || m.top != 0 {
			t.Errorf("colour %v: before the start: %d %d", colour, m.cur, m.top)
		}
	}
}

// ←→ scroll the columns one at a time, never past the last; where and
// the name stay.
func TestMonitorColumnsScroll(t *testing.T) {
	m := NewMonitor()
	m.Update(MsgResize{100, 10})
	m.Update(MsgMonitor{Snap: monitorSnap(3), Full: true})
	head := func() string { return m.View()[1] }
	if h := head(); !strings.Contains(h, "STATE") || strings.Contains(h, "CHROME") || !strings.Contains(m.View()[m.H-1], "◀0") {
		t.Errorf("at the left: %q / %q", h, m.View()[m.H-1])
	}
	m.Update(term.Key{Type: term.KeyRight})
	if h := head(); strings.Contains(h, "STATE") || !strings.Contains(h, "CPU") || !strings.Contains(h, "WHERE") || !strings.Contains(h, "NAME") {
		t.Errorf("one right: %q", h)
	}
	for range 30 {
		m.Update(term.Key{Type: term.KeyRight})
	}
	if h := head(); !strings.Contains(h, "CHROME") || !strings.Contains(h, "NAME") || !strings.Contains(m.View()[m.H-1], "0▶") {
		t.Errorf("as far right as it goes: %q", h)
	}
	for range 30 {
		m.Update(term.Key{Type: term.KeyLeft})
	}
	if m.left != 0 || !strings.Contains(head(), "STATE") {
		t.Errorf("back at the left: %d %q", m.left, head())
	}
	// Wide enough for every column, there is nothing to scroll.
	m.Update(MsgResize{250, 10})
	m.Update(term.Key{Type: term.KeyRight})
	if m.left != 0 || strings.Contains(m.View()[m.H-1], "◀") {
		t.Errorf("a wide screen scrolled: %d", m.left)
	}
}

// The settings: o opens the list of columns; - and + move the chosen one,
// space hides or shows it, 0 puts the default back, Esc closes. Every
// change asks for the columns to be kept.
func TestMonitorSettings(t *testing.T) {
	m := NewMonitor()
	m.Update(MsgResize{250, 20})
	m.Update(MsgMonitor{Snap: monitorSnap(3), Full: true})
	key := func(r rune) Action { return m.Update(term.Key{Type: term.KeyRune, Rune: r}) }
	key('o')
	if s := strings.Join(m.View(), "\n"); !strings.Contains(s, "[x] STATE") || !strings.Contains(s, "Esc done") {
		t.Fatalf("the settings:\n%s", s)
	}
	m.Update(term.Key{Type: term.KeyDown}) // CPU
	if act := key('+'); act.Kind != ActColumns {
		t.Errorf("+: %+v", act)
	}
	if act := key(' '); act.Kind != ActColumns {
		t.Errorf("space: %+v", act)
	}
	order, hidden := m.Columns()
	if strings.Join(order[:3], " ") != "state mem cpu" || strings.Join(hidden, " ") != "cpu" {
		t.Errorf("order %v, hidden %v", order, hidden)
	}
	// q closes the settings and does not quit.
	if act := key('q'); act.Kind != ActNone || m.settings {
		t.Errorf("q in the settings: %+v", act)
	}
	if h := m.View()[1]; strings.Contains(h, "CPU") || !strings.Contains(h, "MEM/MAX") || strings.Index(h, "STATE") > strings.Index(h, "MEM/MAX") {
		t.Errorf("the heading after: %q", h)
	}
	key('o')
	if act := key('0'); act.Kind != ActColumns {
		t.Errorf("0: %+v", act)
	}
	m.Update(term.Key{Type: term.KeyEsc})
	if order, hidden := m.Columns(); strings.Join(order, " ") != strings.Join(monitor.ColumnIDs(), " ") || len(hidden) != 0 || m.settings {
		t.Errorf("the default: %v %v", order, hidden)
	}
	// A remembered order from another version: unknown columns are left
	// out, and new ones come after, in their place.
	m.SetColumns([]string{"rc", "gone", "cpu", "rc"}, []string{"gone", "mem"})
	if order, hidden := m.Columns(); order[0] != "rc" || order[1] != "cpu" || len(order) != len(monitor.Columns) || strings.Join(hidden, " ") != "mem" {
		t.Errorf("a remembered order: %v %v", order, hidden)
	}
}

// The title of the terminal has the figures; waiting sessions are counted.
func TestMonitorTitle(t *testing.T) {
	m := NewMonitor()
	if m.Title() != "claude monitor" {
		t.Errorf("before a reading: %q", m.Title())
	}
	snap := monitorSnap(3)
	snap.Sessions[1].Status = "waiting"
	pct := 12.4
	snap.Sessions[0].CPUPercent, snap.Sessions[0].MemoryBytes = &pct, 3<<30
	m.Update(MsgMonitor{Snap: snap, Full: true})
	if got, want := m.Title(), "claude monitor: 3 running, 1 busy, 1 waiting, 12% CPU, 3.0G"; got != want {
		t.Errorf("title %q, want %q", got, want)
	}
	// A helper in another session's scope runs, but what it uses is in that
	// session's numbers already.
	snap.Sessions[1].CPUPercent, snap.Sessions[1].MemoryBytes, snap.Sessions[1].Counted = &pct, 1<<30, true
	m.Update(MsgMonitor{Snap: snap, Full: true})
	if got, want := m.Title(), "claude monitor: 3 running, 1 busy, 1 waiting, 12% CPU, 3.0G"; got != want {
		t.Errorf("title with a helper %q, want %q", got, want)
	}
	// A suspended session is counted apart, and is not running.
	snap.Sessions[2].State = sessions.Suspended
	m.Update(MsgMonitor{Snap: snap, Full: true})
	if got, want := m.Title(), "claude monitor: 2 running, 1 busy, 1 waiting, 1 suspended, 12% CPU, 3.0G"; got != want {
		t.Errorf("title %q, want %q", got, want)
	}
	m.Update(MsgResize{140, 10})
	if top := stripSGR(m.View()[0]); !strings.Contains(top, "  2 running,   1 busy") {
		t.Errorf("the title line counts the suspended one as running:\n%s", top)
	}
}

// A new reading leaves the cursor on the same session, wherever that now
// is; on the row now in its place when its session has ended.
func TestMonitorCursorFollowsItsSession(t *testing.T) {
	m := NewMonitor()
	m.Update(MsgResize{140, 40})
	m.Update(MsgMonitor{Snap: monitorSnap(5), Full: true})
	for range 6 {
		m.Update(term.Key{Type: term.KeyDown}) // session-03
	}
	snap := monitorSnap(5)
	snap.Sessions = append(snap.Sessions[:1], snap.Sessions[2:]...) // session-01 has ended
	m.Update(MsgMonitor{Snap: snap, Full: true})
	if r := m.rows()[m.cur]; r.Key != "session:id-03" {
		t.Errorf("the cursor is on %q", r.Key)
	}
	snap.Sessions = snap.Sessions[:2] // so has session-03
	m.Update(MsgMonitor{Snap: snap, Full: true})
	if r := m.rows()[m.cur]; r.Kind != "session" {
		t.Errorf("after its session ended, the cursor is on %+v", r)
	}
}

// A suspended session is drawn in dark grey, apart from a running one
// that is idle (faint) or busy (plain).
func TestMonitorSuspendedIsGrey(t *testing.T) {
	m := NewMonitor()
	m.Colour = true
	m.Update(MsgResize{140, 20})
	snap := monitorSnap(3)
	snap.Sessions[2].State = sessions.Suspended
	snap.Sessions[2].Status = ""
	m.Update(MsgMonitor{Snap: snap, Full: true})
	style := map[string]string{}
	for _, l := range m.View() {
		for _, name := range []string{"session-00", "session-01", "session-02"} {
			if strings.Contains(stripSGR(l), name) {
				i := strings.Index(l, name)
				style[name] = l[strings.LastIndex(l[:i], "\x1b["):i]
			}
		}
	}
	if !strings.Contains(style["session-02"], "90") || strings.Contains(style["session-01"], "90") || strings.Contains(style["session-00"], "90") {
		t.Errorf("styles before the names: %q", style)
	}
}

// Each account has a blank line above it, which the cursor steps over in
// either direction.
func TestMonitorCursorStepsOverBlankLines(t *testing.T) {
	m := NewMonitor()
	m.Update(MsgResize{140, 40})
	snap := monitorSnap(1)
	snap.Profiles = append(snap.Profiles, monitor.Slice{Profile: "home", Account: "h@example.com", Present: true, Sessions: 1})
	snap.Sessions = append(snap.Sessions, monitor.Session{Session: sessions.Session{Profile: "home", ID: "id-h", Label: "home-one", Status: "idle"}})
	m.Update(MsgMonitor{Snap: snap, Full: true})
	keys := func() []string {
		var out []string
		for _, r := range m.rows() {
			out = append(out, r.Kind)
		}
		return out
	}
	if got := strings.Join(keys(), " "); got != "blank account profile tmux session blank account profile tmux session" {
		t.Fatalf("rows: %s", got)
	}
	if m.cur != 1 {
		t.Errorf("the cursor starts on row %d", m.cur)
	}
	for range 4 {
		m.Update(term.Key{Type: term.KeyDown})
	}
	if r := m.rows()[m.cur]; r.Key != "account:h@example.com" {
		t.Errorf("down past the first account's last row: on %q", r.Key)
	}
	m.Update(term.Key{Type: term.KeyUp})
	if r := m.rows()[m.cur]; r.Key != "session:id-00" {
		t.Errorf("back up: on %q", r.Key)
	}
}

func monitorWithSuspended() *Monitor {
	snap := monitorSnap(3)
	snap.Sessions[1].State = sessions.Suspended
	m := NewMonitor()
	m.Update(MsgResize{120, 20})
	m.Update(MsgMonitor{Snap: snap, Full: true})
	return m
}

// rowOf moves the cursor to the row with this key.
func (m *Monitor) rowOf(t *testing.T, key string) {
	t.Helper()
	for i, r := range m.rows() {
		if r.Key == key {
			m.cur = i
			m.clamp()
			return
		}
	}
	t.Fatalf("no row %q", key)
}

func TestMonitorColumnsKeyIsO(t *testing.T) {
	m := monitorWithSuspended()
	key := func(r rune) Action { return m.Update(term.Key{Type: term.KeyRune, Rune: r}) }
	key('o')
	if !m.settings {
		t.Fatal("o does not open the columns")
	}
	// s and c do nothing there; o, Esc, Enter and q close it.
	for _, r := range []rune{'s', 'c'} {
		if act := key(r); act.Kind != ActNone || !m.settings {
			t.Errorf("%c in the columns: %+v, open %v", r, act, m.settings)
		}
	}
	for _, k := range []term.Key{{Type: term.KeyRune, Rune: 'o'}, {Type: term.KeyEsc}, {Type: term.KeyEnter}, {Type: term.KeyRune, Rune: 'q'}} {
		m.settings = true
		if act := m.Update(k); act.Kind != ActNone || m.settings {
			t.Errorf("%+v in the columns: %+v, open %v", k, act, m.settings)
		}
	}
	if s := strings.Join(m.View(), "\n"); !strings.Contains(s, "Enter ? o q") {
		t.Errorf("the footer does not list Enter ? o q:\n%s", s)
	}
}

func TestMonitorOldKeysSayWhere(t *testing.T) {
	m := monitorWithSuspended()
	m.rowOf(t, "session:id-02")
	foot := func() string { return stripSGR(m.View()[m.H-1]) }
	order, _ := m.Columns()
	cur := m.cur
	for _, c := range []struct {
		k    term.Key
		note string
	}{
		{term.Key{Type: term.KeyRune, Rune: 's'}, "Columns: o."},
		{term.Key{Type: term.KeyRune, Rune: 'c'}, "Columns: o."},
		{term.Key{Type: term.KeyRune, Rune: 'r'}, "Read again: Ctrl-R."},
	} {
		act := m.Update(c.k)
		after, _ := m.Columns()
		if act.Kind != ActNone || m.settings || m.cur != cur || strings.Join(after, " ") != strings.Join(order, " ") {
			t.Errorf("%+v changed something: %+v", c.k, act)
		}
		if !strings.Contains(foot(), c.note) {
			t.Errorf("%+v: footer %q, want %q", c.k, foot(), c.note)
		}
		if term.Width(m.View()[m.H-1]) != m.W {
			t.Errorf("the footer is not %d wide", m.W)
		}
		// The next key clears the note.
		m.Update(term.Key{Type: term.KeyRune, Rune: 'x'})
		if strings.Contains(foot(), c.note) {
			t.Errorf("the note stays after a key: %q", foot())
		}
	}
	// A narrow footer cuts the note with an ellipsis rather than wrapping.
	m.Update(MsgResize{50, 20})
	m.Update(term.Key{Type: term.KeyRune, Rune: 'r'})
	if f := m.View()[m.H-1]; term.Width(f) != 50 {
		t.Errorf("narrow footer is %d wide: %q", term.Width(f), f)
	}
	// Ctrl-R still reads again.
	if act := m.Update(term.Key{Type: term.KeyCtrlR}); act.Kind != ActRefresh {
		t.Errorf("Ctrl-R: %+v", act)
	}
	// On a suspended session, r is its menu's resume (which needs no
	// claude-suspend; this one has no tmux pane); on a running one it is the note.
	m.Update(MsgResize{120, 20})
	m.rowOf(t, "session:id-01")
	if act := m.Update(term.Key{Type: term.KeyRune, Rune: 'r'}); act.Kind != ActNone || !strings.Contains(foot(), "no tmux pane") {
		t.Errorf("r on a suspended session: %+v, footer %q", act, foot())
	}
}

func TestMonitorHelp(t *testing.T) {
	m := monitorWithSuspended()
	m.Update(MsgResize{120, 40})
	if act := m.Update(term.Key{Type: term.KeyRune, Rune: '?'}); act.Kind != ActNone {
		t.Errorf("?: %+v", act)
	}
	s := stripSGR(strings.Join(m.View(), "\n"))
	if !strings.Contains(s, "Keys") || !strings.Contains(s, "Symbols") {
		t.Errorf("the help:\n%s", s)
	}
	// Every letter of the session's menu is in the help.
	for _, r := range menuKeys {
		if !slices.ContainsFunc(monitorKeys, func(k helpKey) bool { return slices.Contains(strings.Fields(k.Key), string(r)) }) {
			t.Errorf("the help lacks the menu's %q", r)
		}
	}
	for _, l := range marks.Legend() {
		if !strings.Contains(s, l.Word) || !strings.Contains(s, l.Meaning) {
			t.Errorf("the help lacks %q:\n%s", l.Word, s)
		}
	}
	for _, line := range m.View() {
		if term.Width(stripSGR(line)) != 120 {
			t.Errorf("a help line is %d wide: %q", term.Width(stripSGR(line)), line)
		}
	}
	if len(m.View()) != 40 {
		t.Errorf("%d lines", len(m.View()))
	}
	// q closes it and does not quit; so do Esc and ?.
	for _, k := range []term.Key{{Type: term.KeyRune, Rune: 'q'}, {Type: term.KeyEsc}, {Type: term.KeyRune, Rune: '?'}} {
		m.help = true
		if act := m.Update(k); act.Kind != ActNone || m.help {
			t.Errorf("%+v in help: %+v, open %v", k, act, m.help)
		}
	}
	if s := strings.Join(m.View(), "\n"); strings.Contains(s, "Symbols") {
		t.Errorf("still in help:\n%s", s)
	}
	// Small screens still fill.
	m.Update(MsgResize{45, 6})
	m.Update(term.Key{Type: term.KeyRune, Rune: '?'})
	if v := m.View(); len(v) != 6 || term.Width(v[3]) != 45 {
		t.Errorf("a small help: %q", v)
	}
}

func typeKeys(m *Monitor, keys ...term.Key) Action {
	var act Action
	for _, k := range keys {
		act = m.Update(k)
	}
	return act
}

var (
	kEnter = term.Key{Type: term.KeyEnter}
	kEsc   = term.Key{Type: term.KeyEsc}
	kDown  = term.Key{Type: term.KeyDown}
)

func kRune(r rune) term.Key { return term.Key{Type: term.KeyRune, Rune: r} }

// Review focus 3: Enter opens a menu on a session's row and does nothing on
// an account, profile, tmux or Chrome row.
func TestMonitorEnterOnlyOnSessions(t *testing.T) {
	m := monitorWithSuspended()
	snap := monitorSnap(3)
	snap.Sessions[0].Tmux = &tmux.Pane{Socket: "/s", Session: "main", WindowID: "@1", PaneID: "%1"}
	snap.Chromes = []monitor.Chrome{{Name: "chrome-w", Account: "w@example.com", Running: true}}
	m.Update(MsgMonitor{Snap: snap, Full: true})
	seen := map[string]bool{}
	for i, r := range m.rows() {
		m.cur = i
		m.clamp()
		if m.cur != i {
			continue // the blank line the cursor skips
		}
		seen[r.Kind] = true
		act := m.Update(kEnter)
		if act.Kind != ActNone {
			t.Errorf("Enter on a %s row: %+v", r.Kind, act)
		}
		if opened := m.menu != nil; opened != (r.Kind == "session") {
			t.Errorf("Enter on a %s row: menu open %v", r.Kind, opened)
		}
		m.Update(kEsc)
		if m.menu != nil {
			t.Errorf("Esc leaves the menu open on a %s row", r.Kind)
		}
	}
	if !seen["account"] || !seen["profile"] || !seen["session"] || !seen["tmux"] || !seen["chrome"] {
		t.Errorf("the test saw only %v", seen)
	}
}

func TestMonitorMenuGotoStays(t *testing.T) {
	m := monitorWithSuspended()
	m.rowOf(t, "session:id-02")
	// id-02 has no pane here: w says why.
	typeKeys(m, kEnter)
	if act := typeKeys(m, kRune('w')); act.Kind != ActNone || m.menu != nil || !strings.Contains(stripSGR(m.View()[m.H-1]), "no tmux pane") {
		t.Errorf("w without a pane: %+v, %q", act, m.View()[m.H-1])
	}
	snap := monitorSnap(3)
	snap.Sessions[2].Tmux = &tmux.Pane{Socket: "/s", WindowID: "@1", PaneID: "%1"}
	m.Update(MsgMonitor{Snap: snap, Full: true})
	m.rowOf(t, "session:id-02")
	// Enter, Enter, and w from the closed menu, both go and keep the screen.
	for _, keys := range [][]term.Key{{kEnter, kEnter}, {kRune('w')}} {
		act := typeKeys(m, keys...)
		if act.Kind != ActGoto || act.Session.ID != "id-02" || !act.Stays() {
			t.Errorf("%v: %+v", keys, act)
		}
		if m.menu != nil {
			t.Errorf("%v: the menu stays open", keys)
		}
	}
}

func TestMonitorMenuWhy(t *testing.T) {
	m := monitorWithSuspended()
	m.rowOf(t, "session:id-00")
	foot := func() string { return stripSGR(m.View()[m.H-1]) }
	// Items with a Why take no action, from the menu or by their letter.
	for r, why := range map[rune]string{'z': "needs claude-suspend", 'R': "needs claude-suspend", 'm': "needs claude-suspend"} {
		if act := typeKeys(m, kRune(r)); act.Kind != ActNone || !strings.Contains(foot(), why) {
			t.Errorf("%c: %+v %q", r, act, foot())
		}
		typeKeys(m, kEnter, kRune(r))
		if m.menu != nil || !strings.Contains(foot(), why) {
			t.Errorf("%c in the menu: open %v, %q", r, m.menu != nil, foot())
		}
	}
	// While the menu is open nothing else reaches the screen.
	order, _ := m.Columns()
	cur := m.cur
	typeKeys(m, kEnter, kRune('o'), kRune('?'), kRune('q'), kRune('G'))
	after, _ := m.Columns()
	if m.menu == nil || m.settings || m.help || strings.Join(order, ",") != strings.Join(after, ",") || m.cur != cur {
		t.Errorf("a key got through the open menu: cur %d settings %v help %v", m.cur, m.settings, m.help)
	}
	// ... but Ctrl-C quits.
	if act := m.Update(term.Key{Type: term.KeyCtrlC}); act.Kind != ActQuit {
		t.Errorf("Ctrl-C: %+v", act)
	}
}

// Review focus 4.
func TestMonitorMenuClosesWhenTheSessionGoes(t *testing.T) {
	m := monitorWithSuspended()
	m.rowOf(t, "session:id-02")
	typeKeys(m, kEnter)
	if m.menu == nil {
		t.Fatal("no menu")
	}
	snap := monitorSnap(2)
	snap.Sessions[1].State = sessions.Suspended
	m.Update(MsgMonitor{Snap: snap, Full: true})
	if m.menu != nil || !strings.Contains(stripSGR(m.View()[m.H-1]), "ended") {
		t.Errorf("menu %v, footer %q", m.menu != nil, m.View()[m.H-1])
	}
	if act := typeKeys(m, kEnter); act.Kind != ActNone {
		t.Errorf("Enter after the session went: %+v", act)
	}
}

// The menu is drawn over the table with every line the screen's width,
// under the cursor's row or above it, and the table's rows stay where they
// were.
func TestMonitorMenuIsDrawnInPlace(t *testing.T) {
	for _, size := range [][2]int{{monitor.MinWidth, 14}, {120, 24}, {80, 8}} {
		for _, colour := range []bool{false, true} {
			m := monitorWithSuspended()
			m.Colour = colour
			m.Update(MsgResize{size[0], size[1]})
			m.rowOf(t, "session:id-02")
			before := m.View()
			typeKeys(m, kEnter)
			lines := m.View()
			if len(lines) != size[1] {
				t.Fatalf("%v: %d lines", size, len(lines))
			}
			for i, l := range lines {
				if term.Width(stripSGR(l)) != size[0] {
					t.Errorf("%v colour %v: line %d is %d wide: %q", size, colour, i, term.Width(stripSGR(l)), stripSGR(l))
				}
			}
			s := stripSGR(strings.Join(lines, "\n"))
			if !strings.Contains(s, "go to its window") && size[0] > monitor.MinWidth || !strings.Contains(s, "┌") {
				t.Errorf("%v: no menu drawn:\n%s", size, s)
			}
			if lines[0] != before[0] || lines[len(lines)-1] == before[len(before)-1] {
				t.Errorf("%v: the title moved or the footer is not the menu's", size)
			}
		}
	}
}

func TestMonitorMenuClosesWhenItsSessionChangesState(t *testing.T) {
	m := monitorWithSuspended()
	m.rowOf(t, "session:id-00")
	foot := func() string { return stripSGR(m.View()[m.H-1]) }
	typeKeys(m, kEnter)
	if m.menu == nil {
		t.Fatal("no menu")
	}
	snap := monitorSnap(3)
	snap.Sessions[0].State = sessions.Suspended
	snap.Sessions[1].State = sessions.Suspended
	m.Update(MsgMonitor{Snap: snap, Full: true})
	if m.menu != nil || !strings.Contains(foot(), "That session is now suspended; open its menu again.") {
		t.Fatalf("menu open %v, footer %q", m.menu != nil, foot())
	}
	if act := typeKeys(m, kRune('w')); act.Kind != ActNone {
		t.Errorf("a key after it closed acted: %+v", act)
	}
}

func TestMonitorMenuClosesWhenItsPaneChanges(t *testing.T) {
	m := monitorWithSuspended()
	m.rowOf(t, "session:id-00")
	typeKeys(m, kEnter)
	snap := monitorSnap(3)
	snap.Sessions[1].State = sessions.Suspended
	snap.Sessions[0].TmuxRef = "main:@9.%9"
	m.Update(MsgMonitor{Snap: snap, Full: true})
	if m.menu != nil {
		t.Error("the menu stays open on a session in another pane")
	}
}

// A suspended session has no registry record of its pane: the pane found is
// what tells that its placeholder moved, or can no longer be reached.
func TestMonitorMenuClosesWhenTheFoundPaneChanges(t *testing.T) {
	for name, after := range map[string]*tmux.Pane{
		"moved": {Socket: "/s", PaneID: "%7"},
		"gone":  nil,
	} {
		t.Run(name, func(t *testing.T) {
			snap := monitorSnap(3)
			snap.Sessions[1].State = sessions.Suspended
			snap.Sessions[1].Tmux = &tmux.Pane{Socket: "/s", PaneID: "%3"}
			m := NewMonitor()
			m.Update(MsgResize{120, 20})
			m.Update(MsgMonitor{Snap: snap, Full: true})
			m.rowOf(t, "session:id-01")
			typeKeys(m, kEnter)
			if m.menu == nil {
				t.Fatal("no menu")
			}
			next := monitorSnap(3)
			next.Sessions[1].State = sessions.Suspended
			next.Sessions[1].Tmux = after
			m.Update(MsgMonitor{Snap: next, Full: true})
			if m.menu != nil {
				t.Error("the menu stays open on a session whose pane changed")
			}
		})
	}
}

func TestMonitorCanReachesTheMenu(t *testing.T) {
	m := monitorWithSuspended()
	m.Can = Abilities{Suspend: true}
	m.rowOf(t, "session:id-00")
	typeKeys(m, kRune('z'))
	if got := stripSGR(m.View()[m.H-1]); strings.Contains(got, "needs claude-suspend") {
		t.Errorf("z still needs claude-suspend: %q", got)
	}
}

// The end of an action in the background is said on the footer, which
// keeps it through the readings that follow until a key is pressed, and
// everything is read again.
func TestDoneShowsItsNote(t *testing.T) {
	m := monitorWithSuspended()
	foot := func() string { return stripSGR(m.View()[m.H-1]) }
	if act := m.Update(MsgDone{Session: "id-00", Note: "suspended session-00"}); act.Kind != ActRefresh || !act.Stays() || !act.Quiet {
		t.Errorf("MsgDone: %+v", act)
	}
	m.Update(MsgMonitor{Snap: monitorSnap(3), Full: true})
	if !strings.Contains(foot(), "suspended session-00") {
		t.Errorf("the footer: %q", foot())
	}
	typeKeys(m, kDown)
	if strings.Contains(foot(), "suspended session-00") {
		t.Errorf("a key left the note: %q", foot())
	}

	p := testModel("")
	load(p)
	if act := p.Update(MsgDone{Session: "id-busy", Note: "restart: input box not empty"}); act.Kind != ActRefresh || !act.Quiet {
		t.Errorf("the picker's MsgDone: %+v", act)
	}
	load(p)
	if s := screen(p); !strings.Contains(s, "restart: input box not empty") {
		t.Errorf("the picker does not show the note:\n%s", s)
	}
	checkSize(t, p, "with the note")
}

// On the shortest screens the menu still shows both its borders and the
// cursor's item, which it scrolls to; every line is the screen's width.
func TestMenuFitsTheShortestScreens(t *testing.T) {
	plainBox := func(t *testing.T, lines []string, w int) string {
		t.Helper()
		for i, l := range lines {
			if got := term.Width(stripSGR(l)); got != w {
				t.Errorf("line %d is %d wide, want %d: %q", i, got, w, stripSGR(l))
			}
		}
		return stripSGR(strings.Join(lines, "\n"))
	}
	wantBox := func(t *testing.T, s, cur string) {
		t.Helper()
		if !strings.Contains(s, "┌") || !strings.Contains(s, "└") || !strings.Contains(s, "│>"+cur) {
			t.Errorf("not both borders and the cursor's item %q:\n%s", cur, s)
		}
	}
	for h := minMonitorRows; h <= 8; h++ {
		m := NewMonitor()
		m.Update(MsgResize{monitor.MinWidth, h})
		snap := monitorSnap(1)
		snap.Sessions[0].Tmux = &tmux.Pane{Socket: "/s", WindowID: "@1", PaneID: "%1"}
		m.Update(MsgMonitor{Snap: snap, Full: true})
		m.rowOf(t, "session:id-00")
		typeKeys(m, kEnter)
		if m.menu == nil {
			t.Fatalf("height %d: no menu", h)
		}
		wantBox(t, plainBox(t, m.View(), monitor.MinWidth), "w  go to")
		s := ""
		for range m.menu.Items {
			typeKeys(m, kDown)
			s = plainBox(t, m.View(), monitor.MinWidth)
		}
		wantBox(t, s, "m  move")
		if h < 7 && !strings.Contains(s, "↑") {
			t.Errorf("height %d: the box does not say there is more above:\n%s", h, s)
		}
	}
	p := testModel("")
	load(p)
	p.Colour = false // the cursor's item marked with >, not reversed
	p.Update(MsgResize{minW, minH})
	sessionCursor(t, p, 4)
	press(p, term.KeyEnter)
	wantBox(t, plainBox(t, p.View(), minW), "w  go to")
	for range p.menu.Items {
		press(p, term.KeyDown)
	}
	wantBox(t, plainBox(t, p.View(), minW), "m  move")
}

func TestMonitorZSuspends(t *testing.T) {
	m := monitorWithSuspended()
	m.Can = Abilities{Suspend: true}
	snap := monitorSnap(3)
	snap.Sessions[0].Tmux = &tmux.Pane{PaneID: "%4"}
	m.Update(MsgMonitor{Snap: snap, Full: true})
	m.rowOf(t, "session:id-00")
	if act := typeKeys(m, kRune('z')); act.Kind != ActSuspend || !act.Background() || act.Session.ID != "id-00" {
		t.Errorf("z: %+v", act)
	}
}

// A pasted key is no key: a pasted zq neither suspends nor quits, menu or
// not; typed, the same letters act. The limits form's value takes a paste.
func TestMonitorTakesNoPastedKey(t *testing.T) {
	m := monitorWithSuspended()
	m.Can = Abilities{Suspend: true}
	snap := monitorSnap(3)
	snap.Sessions[0].Tmux = &tmux.Pane{PaneID: "%4"}
	m.Update(MsgMonitor{Snap: snap, Full: true})
	m.rowOf(t, "session:id-00")
	pasted := func(r rune) term.Key { return term.Key{Type: term.KeyRune, Rune: r, Paste: true} }
	for _, keys := range [][]term.Key{{pasted('z'), pasted('q')}, {kEnter, pasted('z'), pasted('q')}} {
		for _, k := range keys {
			if act := m.Update(k); act.Kind != ActNone {
				t.Errorf("%+v: %+v", k, act)
			}
		}
		m.menu = nil
	}
	if act := typeKeys(m, kRune('z')); act.Kind != ActSuspend {
		t.Errorf("typed z: %+v", act)
	}
	m.running = ""
	m.Update(MsgLimitsForm{Session: snap.Sessions[0].Session, Profile: "work", Scope: "run-p1.scope",
		Values: map[string]string{"MemoryHigh": "6G", "MemoryMax": "8G", "MemorySwapMax": "2G", "CPUQuota": "infinity", "TasksMax": "4096"}})
	if m.limits == nil {
		t.Fatal("no form")
	}
	typeKeys(m, term.Key{Type: term.KeyCtrlU}, pasted('4'), pasted('G'))
	if m.limits.text[0] != "4G" {
		t.Errorf("the pasted value: %q", m.limits.text[0])
	}
}

// One session open in two terminals is two rows with one ID. The menu
// opened on the second acts on the second: its PID and its pane, never the
// first entry with that ID.
func TestMonitorMenuActsOnItsOwnProcess(t *testing.T) {
	m := monitorWithSuspended()
	m.Can = Abilities{Suspend: true}
	snap := monitorSnap(2)
	snap.Sessions[0].PID, snap.Sessions[0].Tmux = 500, &tmux.Pane{Socket: "/s", PaneID: "%4"}
	snap.Sessions[1].ID, snap.Sessions[1].PID, snap.Sessions[1].Tmux = "id-00", 600, &tmux.Pane{Socket: "/s", PaneID: "%5"}
	m.Update(MsgMonitor{Snap: snap, Full: true})
	m.rowOf(t, "session:id-00/600")
	act := typeKeys(m, kEnter, kRune('z'))
	if act.Kind != ActSuspend || act.Session.PID != 600 || act.Session.Tmux == nil || act.Session.Tmux.PaneID != "%5" {
		t.Errorf("z from the menu of the second: %+v", act)
	}
	// The second has gone; the first, with its ID, is still there: the menu
	// closes and says so, and acts on nothing.
	m.running = ""
	typeKeys(m, kEnter)
	snap.Sessions = snap.Sessions[:1]
	m.Update(MsgMonitor{Snap: snap, Full: true})
	if m.menu != nil || !strings.Contains(m.note, "open its menu again") {
		t.Errorf("menu %v, note %q", m.menu != nil, m.note)
	}
}

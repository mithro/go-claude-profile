package monitor

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/mithro/go-claude-profile/internal/marks"
	"github.com/mithro/go-claude-profile/internal/profile"
	"github.com/mithro/go-claude-profile/internal/sessions"
	"github.com/mithro/go-claude-profile/internal/term"
)

// Bytes is a size in at most four characters: 512K, 1.2G, 16G, 999M. The
// unit goes up before a fifth is needed (1000M is 1.0G), though each is
// 1024 of the one before.
func Bytes(n int64) string {
	return scaled(float64(n), 1024, []string{"B", "K", "M", "G", "T", "P"})
}

// Count is a number, of tokens say, in at most four characters: 950, 88k,
// 1.2M.
func Count(n int64) string {
	return scaled(float64(n), 1000, []string{"", "k", "M", "G", "T", "P"})
}

func scaled(v, step float64, units []string) string {
	for i, unit := range units {
		switch {
		case i == 0 && v < 999.5:
			return fmt.Sprintf("%.0f%s", v, unit)
		case i > 0 && v < 9.95:
			return fmt.Sprintf("%.1f%s", v, unit)
		case v < 999.5 || i == len(units)-1:
			return fmt.Sprintf("%.0f%s", v, unit)
		}
		v /= step
	}
	return ""
}

// tasks is a number of threads in at most four characters: as it is to
// 9999, then as Count has it.
func tasks(n int64) string {
	if n < 10000 {
		return fmt.Sprintf("%d", n)
	}
	return Count(n)
}

func percent(p *float64) string {
	if p == nil {
		return "·"
	}
	if *p >= 99999.5 {
		return Count(int64(*p)) + "%"
	}
	return fmt.Sprintf("%.0f%%", *p)
}

// of is "used/limit", the limit a dash when there is none.
func of(used string, limit *int64, show func(int64) string) string {
	if limit == nil {
		return used + "/-"
	}
	return used + "/" + show(*limit)
}

// ShortModel is a model's name without the maker's prefix or a date.
func ShortModel(model string) string {
	model = strings.TrimPrefix(model, "claude-")
	if i := strings.LastIndexByte(model, '-'); i > 0 && len(model)-i == 9 && strings.Trim(model[i+1:], "0123456789") == "" {
		model = model[:i]
	}
	return model
}

// Column is one of the table's columns after the frozen part (the mark,
// where the session is and its name), which never scrolls. Every cell is drawn at its column's width
// whatever it holds, so a reading that changes a number moves nothing.
type Column struct {
	ID     string // as remembered in the monitor's state file
	Head   string
	Width  int
	Right  bool // numbers are aligned on the right
	Centre bool // a one-character mark stands in the middle
	About  string
}

// Columns are every column, in the order they come by default.
var Columns = []Column{
	{"state", "STATE", 9, false, false, "Claude Code's word for what the session is doing, or suspended"},
	{"cpu", "CPU", 6, true, false, "CPU now, 100% being one core"},
	{"mem", "MEM/MAX", 9, true, false, "memory now, against its limit (- for none)"},
	{"peak", "PEAK", 5, true, false, "the most memory its scope has used"},
	{"tasks", "TASKS", 5, true, false, "threads"},
	{"model", "MODEL", 11, false, false, "the model of its last reply"},
	{"out", "OUT", 5, true, false, "output tokens"},
	{"ctx", "CTX", 5, true, false, "the context's size at its last reply"},
	{"agents", "AGENTS", 7, true, false, "sub-agents at work now / all"},
	{"version", "VERSION", 8, false, false, "the Claude Code it runs; ▲ before it when not the one installed, ! after it when its file is deleted"},
	{"rc", "RC", 3, false, true, "remote control: ⇄ on, ✗ its login failed, · none"},
	{"chrome", "CHROME", 14, false, false, "the Chrome it may drive; ✓ when it has selected it"},
}

// ColumnIDs are the IDs of Columns, in their default order.
func ColumnIDs() []string {
	ids := make([]string, len(Columns))
	for i, c := range Columns {
		ids[i] = c.ID
	}
	return ids
}

// ColumnByID finds a column.
func ColumnByID(id string) (Column, bool) {
	for _, c := range Columns {
		if c.ID == id {
			return c, true
		}
	}
	return Column{}, false
}

// CleanOrder is order with what is not a column, or is there twice, left
// out: what was saved by another version may name a column there is not.
func CleanOrder(order []string) []string {
	out := []string{}
	for _, id := range order {
		if _, ok := ColumnByID(id); ok && !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out
}

// The frozen part of every row: a space, then a session's indent under
// its account, profile and tmux session, its mark and a space, where it is
// (the tmux window's index:name) and a space, then its name. Where is as
// wide as the widest window's (View.Where), cut only when the terminal is
// too narrow for it. The name has whatever the columns leave of the width,
// between minName and prefName when they do not all fit.
const (
	// The indents: an account's rows (its profiles and Chromes), a
	// profile's tmux sessions, a tmux session's sessions.
	indentProfile = 2
	indentTmux    = 4
	indentSession = 6
	// beforeWhere is a session row's columns before where: the space,
	// the indent, the mark and a space.
	beforeWhere = 1 + indentSession + 2
	minWhere    = 8
	minName     = 12
	prefName    = 28
	// widest is the widest column: however far the table is scrolled,
	// there is room for the column it is scrolled to.
	widest = 14
	// MinWidth is the frozen part and the widest column.
	MinWidth = beforeWhere + minWhere + 1 + minName + 1 + widest
)

// View is how the table is laid out: the terminal's width, the columns
// shown in their order, how far it is scrolled to the right (the index in
// Order of the first column after the name), and how wide where is
// (WhereWidth of the rows; at least minWhere).
type View struct {
	Width int
	Order []string
	Left  int
	Where int
}

// WhereWidth is how wide where must be for every row's to be whole.
func WhereWidth(rows []Row) int {
	w := minWhere
	for _, r := range rows {
		w = max(w, term.Width(r.Where))
	}
	return w
}

// where is how wide where is in v: as asked, less what a terminal too
// narrow for it leaves.
func (v View) where() int {
	width := max(v.Width, MinWidth)
	return max(minWhere, min(max(v.Where, minWhere), width-beforeWhere-1-minName-1-widest))
}

// lead is the frozen part before the name.
func (v View) lead() int { return beforeWhere + v.where() + 1 }

// fits is how wide the name is and which columns are shown.
func (v View) fits() (name int, cols []Column) {
	width := max(v.Width, MinWidth)
	lead := v.lead()
	var all []Column
	total := 0
	for _, id := range v.Order {
		if c, ok := ColumnByID(id); ok {
			all = append(all, c)
			total += 1 + c.Width
		}
	}
	if lead+minName+total <= width && v.Left == 0 {
		// Everything fits: the name has the rest.
		return width - lead - total, all
	}
	// Not everything fits: the name has its preferred width, less what
	// it takes to show one column beside it on a narrow terminal.
	name = max(minName, min(prefName, width-lead-1-widest))
	used := lead + name
	for _, c := range all[min(max(v.Left, 0), len(all)):] {
		if used+1+c.Width > width {
			break
		}
		cols = append(cols, c)
		used += 1 + c.Width
	}
	return name, cols
}

// FullWidth is the width that shows every column of Order with the name
// at its preferred width.
func (v View) FullWidth() int {
	// Where as wide as asked: lead() would cap it by a Width not yet set.
	w := beforeWhere + max(v.Where, minWhere) + 1 + prefName
	for _, id := range v.Order {
		if c, ok := ColumnByID(id); ok {
			w += 1 + c.Width
		}
	}
	return max(w, MinWidth)
}

// MaxLeft is as far right as the table scrolls: the least Left from which
// every column to the last one is shown.
func (v View) MaxLeft() int {
	for left := 0; left < len(v.Order); left++ {
		w := v
		w.Left = left
		if _, cols := w.fits(); len(cols) == len(v.Order)-left {
			return left
		}
	}
	return max(len(v.Order)-1, 0)
}

// Hidden counts the columns of Order left of the shown ones and right of
// them.
func (v View) Hidden() (left, right int) {
	_, cols := v.fits()
	left = min(max(v.Left, 0), len(v.Order))
	if left == 0 {
		if _, all := (View{Width: v.Width, Order: v.Order, Where: v.Where}).fits(); len(all) == len(v.Order) {
			return 0, 0
		}
	}
	return left, max(len(v.Order)-left-len(cols), 0)
}

// Seg is a piece of a line, and how it is to be shown: "" as the rest of
// its row, else an SGR code ("32" green, "31;1" bold red, "33" yellow,
// "2" dim).
type Seg struct {
	Text string
	Code string
}

// cell is one cell's text and code.
type cell struct {
	text, code string
}

// AlertAt is the share of its memory limit at which a session is marked.
const AlertAt = 0.9

// Row is one row of the table and what it is, for whoever colours it.
type Row struct {
	// Kind is "blank", "account", "profile", "chrome", "tmux", "session"
	// or "note"; and "machine", a machine's heading, in MachineRows'.
	Kind string
	// Machine is the machine the row is of, in MachineRows'; "" in Rows'.
	Machine string
	// Key names what the row is about, the same from one reading to the
	// next: a session's ID (and its PID when it runs: one session open in
	// two terminals is two rows), a profile's or a Chrome's name.
	Key     string
	Account string
	// Mark and Name are the frozen part (a profile's and a Chrome's name
	// also run over the mark); Cells, the columns' cells by ID.
	Mark  cell
	Where string
	Name  string
	Cells map[string]cell
	// Busy and Alert are a session's: at work now; and near its memory
	// limit, or with a process killed for memory. Dim is a row of less
	// interest (a Chrome that is not running).
	Busy, Alert, Dim bool
	// Session is the session a "session" row is about, for what is done
	// to it; nil on every other row.
	Session *Session
}

// MarkCell is the row's mark, and the code to show it with (see Seg).
func (r Row) MarkCell() (text, code string) { return r.Mark.text, r.Mark.code }

// Cell is the row's cell of the column id, and the code to show it with;
// both "" for a column the row has nothing in.
func (r Row) Cell(id string) (text, code string) {
	c := r.Cells[id]
	return c.text, c.code
}

// Line lays a row out in v: the pieces of exactly v.Width columns (or
// MinWidth, if that is more).
func (r Row) Line(v View) []Seg {
	width := max(v.Width, MinWidth)
	switch r.Kind {
	case "blank":
		return []Seg{{Text: strings.Repeat(" ", width)}}
	case "account", "note", "machine":
		return []Seg{{Text: term.Fit(" "+r.Name, width)}}
	}
	name, cols := v.fits()
	lead := v.lead()
	var segs []Seg
	// A heading (a profile's, a Chrome's, a tmux session's) runs on over
	// the cells right after the frozen part that it leaves empty.
	over := func(text string) string {
		room := lead + name
		for len(cols) > 0 && term.Width(text) > room && r.Cells[cols[0].ID].text == "" {
			room += 1 + cols[0].Width
			cols = cols[1:]
		}
		return term.Fit(text, room)
	}
	switch r.Kind {
	case "profile", "chrome":
		segs = append(segs, Seg{Text: over(" " + strings.Repeat(" ", indentProfile) + r.Mark.text + r.Name)})
	case "tmux":
		segs = append(segs, Seg{Text: over(" " + strings.Repeat(" ", indentTmux) + r.Name)})
	default:
		segs = append(segs, Seg{Text: " " + strings.Repeat(" ", indentSession)}, Seg{Text: term.Fit(r.Mark.text, 1), Code: r.Mark.code}, Seg{Text: " "},
			Seg{Text: term.Fit(r.Where, v.where()) + " "}, Seg{Text: term.Fit(r.Name, name)})
	}
	used := term.Width(segs[0].Text)
	if r.Kind == "session" {
		used = lead + name
	}
	for _, c := range cols {
		v := r.Cells[c.ID]
		text := term.Fit(v.text, c.Width)
		switch {
		case c.Right:
			text = term.FitRight(v.text, c.Width)
		case c.Centre:
			text = term.Fit(strings.Repeat(" ", max(0, c.Width-term.Width(v.text))/2)+v.text, c.Width)
		}
		segs = append(segs, Seg{Text: " "}, Seg{Text: text, Code: v.code})
		used += 1 + c.Width
	}
	if used < width {
		segs = append(segs, Seg{Text: strings.Repeat(" ", width-used)})
	}
	return segs
}

// Text is the row's line without its colours.
func (r Row) Text(v View) string {
	var b strings.Builder
	for _, s := range r.Line(v) {
		b.WriteString(s.Text)
	}
	return b.String()
}

// Head is the table's heading in v.
func Head(v View) string {
	r := Row{Kind: "session", Where: "WHERE", Name: "NAME", Cells: map[string]cell{}}
	for _, c := range Columns {
		r.Cells[c.ID] = cell{text: c.Head}
	}
	return r.Text(v)
}

// where is a session's tmux window as a person names it, "2:bash", under
// its tmux session's row.
func where(s Session) string {
	if s.Tmux == nil {
		return ""
	}
	return s.Tmux.WindowIndex + ":" + s.Tmux.WindowName
}

// noTmux is the group of a profile's sessions that run in no tmux pane.
const noTmux = "(no tmux)"

// byTmux orders one profile's sessions by tmux session, then window
// index, the ones in no tmux pane last; else as they came.
func byTmux(ss []Session) {
	group := func(s Session) (bool, string, int) {
		if s.Tmux == nil {
			return true, "", 0
		}
		n, err := strconv.Atoi(s.Tmux.WindowIndex)
		if err != nil {
			n = 1 << 30
		}
		return false, s.Tmux.Session, n
	}
	slices.SortStableFunc(ss, func(a, b Session) int {
		an, as, ai := group(a)
		bn, bs, bi := group(b)
		switch {
		case an != bn:
			if an {
				return 1
			}
			return -1
		case as != bs:
			return strings.Compare(as, bs)
		}
		return ai - bi
	})
}

func sessionRow(s Session, account string, now time.Time) Row {
	// The mark is the table's; the STATE word is the status, bold red when
	// waiting for the person (an answer or a permission).
	state := cell{text: s.Status}
	mk := marks.For(marks.Of(s.Status, s.State == sessions.Suspended, false, marks.IdleFor(s.Session, now)))
	mark := cell{text: mk.Text, code: mk.SGR}
	if s.Status == "waiting" {
		state.code = mk.SGR
	}
	label := s.Label
	if label == "" {
		label = s.ID
	}
	peak := Bytes(s.MemoryPeakBytes)
	if s.UsageFrom != FromScope {
		peak = "·" // processes keep no peak
	}
	agents := "-"
	if s.Subagents.Count > 0 {
		agents = Count(int64(s.Subagents.Active)) + "/" + Count(int64(s.Subagents.Count))
	}
	model, out, ctx := ShortModel(s.Model), Count(s.Tokens.Output), Count(s.Tokens.Context)
	if s.Model == "" {
		model, out, ctx = "·", "·", "·"
	}
	alert := s.OOMKills > 0 || (s.Limits.MemoryMaxBytes != nil && float64(s.MemoryBytes) >= AlertAt*float64(*s.Limits.MemoryMaxBytes))
	mem := cell{text: of(Bytes(s.MemoryBytes), s.Limits.MemoryMaxBytes, Bytes)}
	if alert {
		mem.code = "31;1"
	}
	version := cell{text: s.Version}
	if s.Version == "" {
		version = cell{text: "·"}
	}
	switch {
	case s.BinaryDeleted:
		// More than old: its file is gone. Only /restart in it mends that.
		version = cell{text: cmp.Or(s.Version, "?") + "!", code: "31;1"}
	case s.Outdated:
		version = cell{text: marks.Outdated.Text + s.Version, code: marks.Outdated.SGR}
	}
	rc := cell{text: "·"}
	switch s.RemoteControl {
	case RemoteOn:
		rc = cell{text: marks.Remote.Text, code: marks.Remote.SGR}
	case RemoteFailed:
		rc = cell{text: marks.RemoteFailed.Text, code: marks.RemoteFailed.SGR}
	}
	chrome := cell{text: "·"}
	if s.Chrome != nil {
		chrome = cell{text: " " + s.Chrome.Name}
		if s.Chrome.Selected {
			chrome = cell{text: "✓" + s.Chrome.Name, code: "36"}
		}
	}
	key := "session:" + s.ID
	if s.PID > 0 {
		key += "/" + strconv.Itoa(s.PID)
	}
	r := Row{Kind: "session", Session: &s, Key: key, Account: account, Busy: s.Status == "busy", Alert: alert, Mark: mark, Where: term.Clean(where(s)), Name: term.Clean(label),
		Cells: map[string]cell{
			"state": state, "cpu": {text: percent(s.CPUPercent)}, "mem": mem, "peak": {text: peak},
			"tasks": {text: tasks(int64(s.Tasks))}, "model": {text: model}, "out": {text: out}, "ctx": {text: ctx},
			"agents": {text: agents}, "version": version, "rc": rc, "chrome": chrome,
		}}
	if s.State == sessions.Suspended {
		// Held by a claude-resume placeholder: no process, so nothing it
		// uses; what its transcript says is still shown.
		r.Dim, r.Busy, r.Alert = true, false, false
		for _, id := range []string{"cpu", "mem", "peak", "tasks"} {
			r.Cells[id] = cell{text: "·"}
		}
		r.Cells["state"] = cell{text: sessions.Suspended}
	}
	return r
}

// DesktopHeading is the heading of Claude Desktop's section, as the
// picker has it.
const DesktopHeading = profile.DesktopHeading

// OwnMark is put before an account's own profile, named as the account.
const OwnMark = "⌂ "

// Rows lays a snapshot out: Claude Desktop's profile first, under a
// heading of its own, with the account it is logged in to on its row;
// then accounts, each one's profiles with their slices (its own profile,
// named as the account, first), each profile's sessions, then the
// account's Chromes. Profiles with nothing running and no slice are left
// out, and so are Chromes that are not running and that no session may
// drive.
func Rows(snap Snapshot) []Row {
	var rows []Row
	shown := 0
	// profileRows is a profile's row and its sessions' rows, or nothing
	// for a profile with nothing running or suspended and no slice.
	profileRows := func(p Slice, account, mark, also string) []Row {
		if !p.Present && p.Sessions == 0 && p.Suspended == 0 {
			return nil
		}
		what := "slice"
		if !p.Present {
			what = "no slice"
		}
		name := fmt.Sprintf("%s  (%s%s, %d running)", p.Profile, also, what, p.Sessions)
		if p.Suspended > 0 {
			name = fmt.Sprintf("%s  (%s%s, %d running, %d suspended)", p.Profile, also, what, p.Sessions, p.Suspended)
		}
		r := Row{Kind: "profile", Key: "profile:" + p.Profile, Account: account, Mark: cell{text: mark},
			Name: name, Cells: map[string]cell{}}
		if p.Present {
			r.Cells = map[string]cell{"cpu": {text: percent(p.CPUPercent)}, "mem": {text: of(Bytes(p.MemoryBytes), p.Limits.MemoryMaxBytes, Bytes)},
				"peak": {text: Bytes(p.MemoryPeakBytes)}, "tasks": {text: tasks(int64(p.Tasks))}}
		}
		out := []Row{r}
		var mine []Session
		for _, s := range snap.Sessions {
			if s.Profile == p.Profile {
				mine = append(mine, s)
			}
		}
		byTmux(mine)
		group := "\x00" // none yet
		for _, s := range mine {
			g := noTmux
			if s.Tmux != nil {
				g = term.Clean(s.Tmux.Session)
			}
			if g != group {
				group = g
				out = append(out, Row{Kind: "tmux", Key: "tmux:" + p.Profile + ":" + g, Account: account, Name: g, Cells: map[string]cell{}})
			}
			shown++
			out = append(out, sessionRow(s, account, snap.TakenAt))
		}
		return out
	}
	var desktop []Row
	for _, p := range snap.Profiles {
		if p.Reserved {
			desktop = append(desktop, profileRows(p, p.Account, "", cmp.Or(p.Account, "not logged in")+", ")...)
		}
	}
	if len(desktop) > 0 {
		rows = append(rows, Row{Kind: "blank", Key: "blank:desktop"}, Row{Kind: "account", Key: "desktop", Name: DesktopHeading})
		rows = append(rows, desktop...)
	}
	var accounts []string
	seen := map[string]bool{}
	for _, p := range snap.Profiles {
		if !seen[p.Account] {
			seen[p.Account] = true
			accounts = append(accounts, p.Account)
		}
	}
	// A Chrome's account is written in config.json by hand: the same
	// account in another case is the profiles' one.
	chromes := slices.Clone(snap.Chromes)
	for i := range chromes {
		for _, a := range accounts {
			if strings.EqualFold(a, chromes[i].Account) {
				chromes[i].Account = a
			}
		}
		if !seen[chromes[i].Account] {
			seen[chromes[i].Account] = true
			accounts = append(accounts, chromes[i].Account)
		}
	}
	for _, account := range accounts {
		var body []Row
		// The account's own profile first (Own: the picker's rule).
		for _, own := range []bool{true, false} {
			for _, p := range snap.Profiles {
				if p.Account != account || p.Reserved || p.Own != own {
					continue
				}
				mark := ""
				if own {
					mark = OwnMark
				}
				body = append(body, profileRows(p, account, mark, "")...)
			}
		}
		for _, c := range chromes {
			if c.Account != account || (!c.Running && c.Sessions == 0) {
				continue
			}
			r := Row{Kind: "chrome", Key: "chrome:" + c.Name, Account: account, Mark: cell{text: "◇ "}, Dim: !c.Running,
				Name:  fmt.Sprintf("Chrome %s  (%d may drive, %d selected)", c.Name, c.Sessions, c.Selected),
				Cells: map[string]cell{"state": {text: "stopped"}}}
			if c.Running {
				peak := Bytes(c.MemoryPeakBytes)
				if c.UsageFrom != FromScope {
					peak = "·"
				}
				r.Cells = map[string]cell{"state": {text: "running"}, "cpu": {text: percent(c.CPUPercent)},
					"mem": {text: of(Bytes(c.MemoryBytes), nil, Bytes)}, "peak": {text: peak},
					"tasks": {text: tasks(int64(c.Tasks))}}
			}
			body = append(body, r)
		}
		if len(body) == 0 {
			continue
		}
		title := account
		if title == "" {
			title = "not logged in"
		}
		rows = append(rows, Row{Kind: "blank", Key: "blank:" + account, Account: account},
			Row{Kind: "account", Key: "account:" + account, Account: account, Name: title})
		rows = append(rows, body...)
	}
	// A session whose profile is not among the profiles (none has its
	// registry) cannot happen with sessions.Live; say so if it does.
	if shown != len(snap.Sessions) {
		rows = append(rows, Row{Kind: "note", Name: fmt.Sprintf("%d sessions belong to no profile shown", len(snap.Sessions)-shown)})
	}
	if len(snap.Sessions) == 0 {
		rows = append(rows, Row{Kind: "note", Name: "No session is running or suspended."})
	}
	return rows
}

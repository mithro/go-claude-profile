package monitor

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/mithro/go-claude-profile/internal/config"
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
	ID    string // as remembered in the monitor's state file
	Head  string
	Width int
	Right bool // numbers are aligned on the right
	About string
}

// Columns are every column, in the order they come by default.
var Columns = []Column{
	{"state", "STATE", 9, false, "Claude Code's word for what the session is doing, or suspended"},
	{"cpu", "CPU", 6, true, "CPU now, 100% being one core"},
	{"mem", "MEM/MAX", 9, true, "memory now, against its limit (- for none)"},
	{"peak", "PEAK", 5, true, "the most memory its scope has used"},
	{"tasks", "TASKS", 5, true, "threads"},
	{"model", "MODEL", 11, false, "the model of its last reply"},
	{"out", "OUT", 5, true, "output tokens"},
	{"ctx", "CTX", 5, true, "the context's size at its last reply"},
	{"agents", "AGENTS", 7, true, "sub-agents at work now / all"},
	{"version", "VERSION", 8, false, "the Claude Code it runs; * when not the one installed"},
	{"rc", "RC", 2, false, "remote control: ● on, ✗ its login failed, · none"},
	{"chrome", "CHROME", 14, false, "the Chrome it may drive; ✓ when it has selected it"},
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

// The frozen part of every row: a space, the mark and a space, where the
// session is (its tmux session, and window index:name) and a space, then
// its name. The name has whatever the columns leave of the width, between
// minName and prefName when they do not all fit.
const (
	wWhere   = 24
	lead     = 3 + wWhere + 1
	minName  = 12
	prefName = 28
	// widest is the widest column: however far the table is scrolled,
	// there is room for the column it is scrolled to.
	widest = 14
	// MinWidth is the frozen part and the widest column.
	MinWidth = lead + minName + 1 + widest
)

// View is how the table is laid out: the terminal's width, the columns
// shown in their order, and how far it is scrolled to the right (the
// index in Order of the first column after the name).
type View struct {
	Width int
	Order []string
	Left  int
}

// fits is how wide the name is and which columns are shown.
func (v View) fits() (name int, cols []Column) {
	width := max(v.Width, MinWidth)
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
	w := lead + prefName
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
		if _, all := (View{Width: v.Width, Order: v.Order}).fits(); len(all) == len(v.Order) {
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
	Kind string // "account", "profile", "chrome", "session" or "note"
	// Key names what the row is about, the same from one reading to the
	// next: a session's ID, a profile's or a Chrome's name.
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
}

// Line lays a row out in v: the pieces of exactly v.Width columns (or
// MinWidth, if that is more).
func (r Row) Line(v View) []Seg {
	width := max(v.Width, MinWidth)
	if r.Kind == "account" || r.Kind == "note" {
		return []Seg{{Text: term.Fit(" "+r.Name, width)}}
	}
	name, cols := v.fits()
	var segs []Seg
	switch r.Kind {
	case "profile", "chrome":
		segs = append(segs, Seg{Text: term.Fit(" "+r.Mark.text+r.Name, lead+name)})
	default:
		segs = append(segs, Seg{Text: " "}, Seg{Text: term.Fit(r.Mark.text, 1), Code: r.Mark.code}, Seg{Text: " "},
			Seg{Text: term.Fit(r.Where, wWhere) + " "}, Seg{Text: term.Fit(r.Name, name)})
	}
	used := lead + name
	for _, c := range cols {
		v := r.Cells[c.ID]
		text := term.Fit(v.text, c.Width)
		if c.Right {
			text = term.FitRight(v.text, c.Width)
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

// where is a tmux pane as a person names it: "work 2:bash".
func where(s Session) string {
	if s.Tmux == nil {
		return ""
	}
	return s.Tmux.Session + " " + s.Tmux.WindowIndex + ":" + s.Tmux.WindowName
}

func sessionRow(s Session, account string) Row {
	mark, state := cell{text: "◐"}, cell{text: s.Status}
	switch s.Status {
	case "busy":
		mark = cell{text: "●", code: "32"}
	case "waiting":
		// Waiting for the person: for an answer or a permission.
		mark, state = cell{text: "◐", code: "33"}, cell{text: s.Status, code: "33"}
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
	if s.Outdated {
		version = cell{text: s.Version + "*", code: "33"}
	}
	rc := cell{text: "·"}
	switch s.RemoteControl {
	case RemoteOn:
		rc = cell{text: "●", code: "32"}
	case RemoteFailed:
		rc = cell{text: "✗", code: "31;1"}
	}
	chrome := cell{text: "·"}
	if s.Chrome != nil {
		chrome = cell{text: " " + s.Chrome.Name}
		if s.Chrome.Selected {
			chrome = cell{text: "✓" + s.Chrome.Name, code: "36"}
		}
	}
	r := Row{Kind: "session", Key: "session:" + s.ID, Account: account, Busy: s.Status == "busy", Alert: alert, Mark: mark, Where: term.Clean(where(s)), Name: term.Clean(label),
		Cells: map[string]cell{
			"state": state, "cpu": {text: percent(s.CPUPercent)}, "mem": mem, "peak": {text: peak},
			"tasks": {text: tasks(int64(s.Tasks))}, "model": {text: model}, "out": {text: out}, "ctx": {text: ctx},
			"agents": {text: agents}, "version": version, "rc": rc, "chrome": chrome,
		}}
	if s.State == sessions.Suspended {
		// Held by a claude-resume placeholder: no process, so nothing it
		// uses; what its transcript says is still shown.
		r.Dim, r.Busy, r.Alert, r.Mark = true, false, false, cell{text: "○"}
		for _, id := range []string{"cpu", "mem", "peak", "tasks"} {
			r.Cells[id] = cell{text: "·"}
		}
		r.Cells["state"] = cell{text: sessions.Suspended}
	}
	return r
}

// DesktopHeading is the heading of Claude Desktop's section.
const DesktopHeading = "Claude Desktop (~/.claude)"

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
		for _, s := range snap.Sessions {
			if s.Profile == p.Profile {
				shown++
				out = append(out, sessionRow(s, account))
			}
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
		rows = append(rows, Row{Kind: "account", Key: "desktop", Name: DesktopHeading})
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
		// The account's own profile first: the one named as the account,
		// in either spelling of the address (config.SameName).
		for _, own := range []bool{true, false} {
			for _, p := range snap.Profiles {
				if p.Account != account || p.Reserved || (account != "" && config.SameName(p.Profile, account)) != own {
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
		rows = append(rows, Row{Kind: "account", Key: "account:" + account, Account: account, Name: title})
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

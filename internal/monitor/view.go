package monitor

import (
	"fmt"
	"strings"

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

// tasks is a number of threads, or a limit on them, in at most four
// characters: as it is to 9999, then as Count has it (systemd's own
// default limit is in the hundreds of thousands).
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

// Column widths. Every cell is drawn at its width whatever it holds, so a
// reading that changes a number moves nothing.
const (
	wState  = 7
	wCPU    = 6
	wMem    = 9
	wPeak   = 5
	wTasks  = 9
	wModel  = 11
	wTokens = 5
	wAgents = 7
	wWhere  = 8
	minName = 12
)

// The table fits itself to the terminal. Narrower than fullWidth, columns
// are left out one at a time, the least needed first, down to MinWidth:
// where the session is, its peak, its sub-agents, the context size, the
// model with the output tokens, the tasks, and last the word for its state
// (the mark still says busy or not). What is always there is the name, the
// CPU and the memory against its limit. Wider than fullWidth, the name has
// the rest.
const (
	fullWidth = 2 + 2 + wState + 1 + minName + 1 + wCPU + 1 + wMem + 1 + wPeak + 1 + wTasks + 1 + wModel + 1 + wTokens + 1 + wTokens + 1 + wAgents + 1 + wWhere
	MinWidth  = 2 + 2 + minName + 1 + wCPU + 1 + wMem
)

// layout is which columns a width has room for, and how wide the name is.
type layout struct {
	where, peak, agents, ctx, model, tasks, state bool
	name                                          int
}

func layoutFor(width int) layout {
	l := layout{where: true, peak: true, agents: true, ctx: true, model: true, tasks: true, state: true}
	used := fullWidth
	for _, drop := range []struct {
		on   *bool
		cost int
	}{{&l.where, wWhere + 1}, {&l.peak, wPeak + 1}, {&l.agents, wAgents + 1}, {&l.ctx, wTokens + 1},
		{&l.model, wModel + 1 + wTokens + 1}, {&l.tasks, wTasks + 1}, {&l.state, wState + 1}} {
		if width >= used {
			break
		}
		*drop.on, used = false, used-drop.cost
	}
	l.name = max(width-(used-minName), minName)
	return l
}

// AlertAt is the share of its memory limit at which a session is marked.
const AlertAt = 0.9

// Row is one line of the table and what it is, for whoever colours it.
type Row struct {
	Kind    string // "head", "account", "profile", "session" or "note"
	Account string
	Text    string
	// Busy and Alert are a session's: at work now; and near its memory
	// limit, or with a process killed for memory.
	Busy, Alert bool
}

// Rows lays a snapshot out: accounts, each one's profiles with their
// slices, each profile's sessions. Profiles with nothing running and no
// slice are left out. width is the terminal's; every row is exactly as wide
// (or MinWidth, if that is more), with the columns that fit (layoutFor).
func Rows(snap Snapshot, width int) []Row {
	width = max(width, MinWidth)
	l := layoutFor(width)
	cells := func(mark, state, name, cpu, mem, peak, tasks, model, out, ctx, agents, where string) string {
		c := []string{"  " + term.Fit(mark, 1)}
		if l.state {
			c = append(c, term.Fit(state, wState))
		}
		c = append(c, term.Fit(name, l.name), term.FitRight(cpu, wCPU), term.FitRight(mem, wMem))
		if l.peak {
			c = append(c, term.FitRight(peak, wPeak))
		}
		if l.tasks {
			c = append(c, term.FitRight(tasks, wTasks))
		}
		if l.model {
			c = append(c, term.Fit(model, wModel), term.FitRight(out, wTokens))
			if l.ctx {
				c = append(c, term.FitRight(ctx, wTokens))
			}
		}
		if l.agents {
			c = append(c, term.FitRight(agents, wAgents))
		}
		if l.where {
			c = append(c, term.Fit(where, wWhere))
		}
		return term.Fit(strings.Join(c, " "), width)
	}
	// The cells before the CPU: a profile's name is written over them.
	lead := 2 + 1 + 1 + l.name
	if l.state {
		lead += wState + 1
	}
	rows := []Row{{Kind: "head", Text: cells("", "", "", "CPU", "MEM/MAX", "PEAK", "TASKS/MAX", "MODEL", "OUT", "CTX", "AGENTS", "WHERE")}}
	var accounts []string
	seen := map[string]bool{}
	for _, p := range snap.Profiles {
		if !seen[p.Account] {
			seen[p.Account] = true
			accounts = append(accounts, p.Account)
		}
	}
	shown := 0
	for _, account := range accounts {
		var body []Row
		for _, p := range snap.Profiles {
			if p.Account != account || (!p.Present && p.Sessions == 0) {
				continue
			}
			what := "slice"
			if !p.Present {
				what = "no slice"
			}
			name := fmt.Sprintf("%s  (%s, %d running)", p.Profile, what, p.Sessions)
			line := cells("", "", "", "", "", "", "", "", "", "", "", "")
			if p.Present {
				line = cells("", "", "", percent(p.CPUPercent), of(Bytes(p.MemoryBytes), p.Limits.MemoryMaxBytes, Bytes),
					Bytes(p.MemoryPeakBytes), of(tasks(int64(p.Tasks)), p.Limits.TasksMax, tasks), "", "", "", "", "")
			}
			// The profile's name runs from the left edge over the mark,
			// state and name cells.
			head := term.Fit(" "+name, lead)
			body = append(body, Row{Kind: "profile", Account: account, Text: term.Fit(head+line[term.Width(head):], width)})
			for _, s := range snap.Sessions {
				if s.Profile != p.Profile {
					continue
				}
				shown++
				mark := "◐"
				if s.Status == "busy" {
					mark = "●"
				}
				label := s.Label
				if label == "" {
					label = s.ID
				}
				mem, threads, peak := of(Bytes(s.MemoryBytes), s.Limits.MemoryMaxBytes, Bytes), of(tasks(int64(s.Tasks)), s.Limits.TasksMax, tasks), Bytes(s.MemoryPeakBytes)
				if s.UsageFrom != FromScope {
					peak = "·" // processes keep no peak
				}
				where := ""
				switch {
				case !s.Limited:
					where = "no limit"
				case s.Tmux != nil:
					where = "win " + s.Tmux.WindowIndex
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
				body = append(body, Row{Kind: "session", Account: account, Busy: s.Status == "busy", Alert: alert,
					Text: cells(mark, s.Status, term.Clean(label), percent(s.CPUPercent), mem, peak, threads, model, out, ctx, agents, where)})
			}
		}
		if len(body) == 0 {
			continue
		}
		title := account
		if title == "" {
			title = "not logged in"
		}
		rows = append(rows, Row{Kind: "account", Account: account, Text: term.Fit(title, width)})
		rows = append(rows, body...)
	}
	// A session whose profile is not among the profiles (none has its
	// registry) cannot happen with sessions.Live; say so if it does.
	if shown != len(snap.Sessions) {
		rows = append(rows, Row{Kind: "note", Text: term.Fit(fmt.Sprintf("%d sessions belong to no profile shown", len(snap.Sessions)-shown), width)})
	}
	if len(snap.Sessions) == 0 {
		rows = append(rows, Row{Kind: "note", Text: term.Fit("No session is running.", width)})
	}
	return rows
}

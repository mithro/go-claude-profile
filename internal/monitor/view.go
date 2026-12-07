package monitor

import (
	"fmt"
	"strings"

	"github.com/mithro/go-claude-profile/internal/term"
)

// Bytes is a size in three or four characters: 512K, 1.2G, 16G.
func Bytes(n int64) string {
	const k = 1024
	switch {
	case n < k:
		return fmt.Sprintf("%dB", n)
	case n < k*k:
		return short(float64(n)/k, "K")
	case n < k*k*k:
		return short(float64(n)/(k*k), "M")
	default:
		return short(float64(n)/(k*k*k), "G")
	}
}

// Count is a number of tokens in at most four characters: 950, 88k, 1.2M.
func Count(n int64) string {
	switch {
	case n < 1000:
		return fmt.Sprintf("%d", n)
	case n < 1000000:
		return short(float64(n)/1000, "k")
	default:
		return short(float64(n)/1000000, "M")
	}
}

func short(v float64, unit string) string {
	if v < 9.95 {
		return fmt.Sprintf("%.1f%s", v, unit)
	}
	return fmt.Sprintf("%.0f%s", v, unit)
}

func percent(p *float64) string {
	if p == nil {
		return "·"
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

func plain(n int64) string { return fmt.Sprintf("%d", n) }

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
	wAgents = 6
	wWhere  = 8
	minName = 12
)

// fullWidth is the narrowest the whole table fits in. Narrower than that,
// WHERE, then PEAK, then AGENTS are left out, down to MinWidth.
const (
	fullWidth = 2 + 2 + wState + 1 + minName + 1 + wCPU + 1 + wMem + 1 + wPeak + 1 + wTasks + 1 + wModel + 1 + 2*wTokens + 1 + wAgents + 1 + wWhere
	MinWidth  = fullWidth - (wWhere + 1) - (wPeak + 1) - (wAgents + 1)
)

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
// (or MinWidth, if that is more).
func Rows(snap Snapshot, width int) []Row {
	width = max(width, MinWidth)
	used := fullWidth
	withWhere, withPeak, withAgents := true, true, true
	if width < used {
		withWhere, used = false, used-(wWhere+1)
	}
	if width < used {
		withPeak, used = false, used-(wPeak+1)
	}
	if width < used {
		withAgents, used = false, used-(wAgents+1)
	}
	wName := width - (used - minName)
	cells := func(mark, state, name, cpu, mem, peak, tasks, model, out, ctx, agents, where string) string {
		c := []string{"  " + term.Fit(mark, 1), term.Fit(state, wState), term.Fit(name, wName), term.FitRight(cpu, wCPU),
			term.FitRight(mem, wMem)}
		if withPeak {
			c = append(c, term.FitRight(peak, wPeak))
		}
		c = append(c, term.FitRight(tasks, wTasks), term.Fit(model, wModel), term.FitRight(out, wTokens)+term.FitRight(ctx, wTokens))
		if withAgents {
			c = append(c, term.FitRight(agents, wAgents))
		}
		if withWhere {
			c = append(c, term.Fit(where, wWhere))
		}
		return term.Fit(strings.Join(c, " "), width)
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
					Bytes(p.MemoryPeakBytes), of(plain(int64(p.Tasks)), p.Limits.TasksMax, plain), "", "", "", "", "")
			}
			// The profile's name runs from the left edge over the mark,
			// state and name cells.
			head := term.Fit(" "+name, 2+1+1+wState+1+wName)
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
				mem, tasks, peak := of(Bytes(s.MemoryBytes), s.Limits.MemoryMaxBytes, Bytes), of(plain(int64(s.Tasks)), s.Limits.TasksMax, plain), Bytes(s.MemoryPeakBytes)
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
					agents = fmt.Sprintf("%d/%d", s.Subagents.Active, s.Subagents.Count)
				}
				model, out, ctx := ShortModel(s.Model), Count(s.Tokens.Output), Count(s.Tokens.Context)
				if s.Model == "" {
					model, out, ctx = "·", "·", "·"
				}
				alert := s.OOMKills > 0 || (s.Limits.MemoryMaxBytes != nil && float64(s.MemoryBytes) >= AlertAt*float64(*s.Limits.MemoryMaxBytes))
				body = append(body, Row{Kind: "session", Account: account, Busy: s.Status == "busy", Alert: alert,
					Text: cells(mark, s.Status, term.Clean(label), percent(s.CPUPercent), mem, peak, tasks, model, out, ctx, agents, where)})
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

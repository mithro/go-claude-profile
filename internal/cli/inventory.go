package cli

import (
	"cmp"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/mithro/go-claude-profile/internal/configs"
	"github.com/mithro/go-claude-profile/internal/inventory"
	"github.com/mithro/go-claude-profile/internal/profile"
	"github.com/mithro/go-claude-profile/internal/term"
)

func init() {
	register(command{"inventory", "every profile's plugins, MCP servers and skills, against its config [--json] [PROFILE...]", cmdInventory})
}

// What a profile's entry is, against its config: the JSON's "config".
const (
	cfgMatch     = "match"
	cfgMissing   = "missing"
	cfgDiffers   = "differs"
	cfgExtra     = "extra"
	cfgUnchecked = "unchecked"
)

// The marks of the column table.
const (
	markOK    = "✓" // has it, on, as its config wants (or it has no config)
	markBad   = "✗" // its config gives it: lacking, off, or another definition
	markExtra = "+" // has it, on, and its config does not give it
	markOff   = "-" // has it switched off, and its config does not want it on
)

// statePresent is a plugin's state in inventory --json when the config
// gives it and the profile has no trace of it.
const stateAbsent = "absent"

type inventoryOutput struct {
	Profiles []invProfile `json:"profiles"`
}

// invProfile is one profile in inventory --json.
type invProfile struct {
	Profile string `json:"profile"`
	Account string `json:"account"`
	// Config is the config recorded for the profile; "" for none.
	Config     string         `json:"config"`
	Plugins    []invPlugin    `json:"plugins"`
	MCPServers []invMCP       `json:"mcp_servers"`
	Connectors []invConnector `json:"connectors"`
	Skills     []invSkill     `json:"skills"`
	// Notes say what could not be read or checked.
	Notes []string `json:"notes"`

	checked bool
}

type invPlugin struct {
	ID          string `json:"id"`
	Marketplace string `json:"marketplace"`
	Version     string `json:"version"`
	// State is inventory's (enabled, disabled, installed), or absent.
	State     string `json:"state"`
	Installed bool   `json:"installed"`
	Config    string `json:"config"`
	// Skills are the skills the plugin brings (its skills/).
	Skills []string `json:"skills"`
	mark   string
}

type invMCP struct {
	Name   string `json:"name"`
	Scope  string `json:"scope"`
	Type   string `json:"type"`
	Config string `json:"config"`
	mark   string
}

type invConnector struct {
	Name string `json:"name"`
	// State is inventory's (on, denied, off).
	State  string `json:"state"`
	Config string `json:"config"`
	mark   string
}

type invSkill struct {
	Name string `json:"name"`
	// Kind is link when the skill is reached through a link in skills/
	// (Target is where that link leads), dir when it is the profile's own.
	Kind   string `json:"kind"`
	Target string `json:"target"`
	Config string `json:"config"`
	mark   string
}

const inventoryUsage = "inventory [--json] [PROFILE...]"

func cmdInventory(args []string, d Deps) int {
	fs := flag.NewFlagSet("inventory", flag.ContinueOnError)
	fs.SetOutput(d.Stderr)
	asJSON := fs.Bool("json", false, "print JSON")
	if code, ok := parseFlags(fs, args); !ok {
		return code
	}
	w, err := load(d)
	if err != nil {
		return fail(d, err)
	}
	ps := w.profiles
	if fs.NArg() > 0 {
		ps = nil
		for _, name := range fs.Args() {
			p, err := w.lookup(name)
			if err != nil {
				return fail(d, err)
			}
			if !slices.ContainsFunc(ps, func(q profile.Profile) bool { return q.Dir == p.Dir }) {
				ps = append(ps, p)
			}
		}
	}
	out := inventoryOutput{Profiles: []invProfile{}}
	for _, p := range ps {
		out.Profiles = append(out.Profiles, profileInventory(w, p))
	}
	if *asJSON {
		return writeJSON(d, out)
	}
	for _, p := range out.Profiles {
		for _, n := range p.Notes {
			warn(d, "profile %s: %s", p.Profile, n)
		}
	}
	renderInventory(d.Stdout, out.Profiles, inventoryWidth(d), colourOn(d, d.Stdout))
	return exitOK
}

// inventoryWidth is the terminal's width: COLUMNS when it is set, else
// that of standard output when it is a terminal; 0 when it is not known.
func inventoryWidth(d Deps) int {
	if n, err := strconv.Atoi(d.Env["COLUMNS"]); err == nil && n > 0 {
		return n
	}
	if f, ok := d.Stdout.(*os.File); ok && term.IsTerminal(int(f.Fd())) {
		if cols, _, err := term.Size(int(f.Fd())); err == nil && cols > 0 {
			return cols
		}
	}
	return 0
}

// profileInventory is what p has, each thing against its recorded config.
// It reads files only: the config's base is read as it is now, and the
// claude.ai connectors are those Claude Code last recorded. A config that
// cannot be worked out, or is made from p itself, leaves p unchecked, and
// a note says why.
func profileInventory(w *world, p profile.Profile) invProfile {
	inv := inventory.Read(p, w.home)
	out := invProfile{Profile: p.Name, Account: p.Account, Config: w.cfg.ProfileConf(p.Name).Config,
		Plugins: []invPlugin{}, MCPServers: []invMCP{}, Connectors: []invConnector{}, Skills: []invSkill{},
		Notes: slices.Clone(inv.Notes)}
	if out.Notes == nil {
		out.Notes = []string{}
	}
	var e *configs.Expected
	if out.Config != "" {
		var err error
		switch e, err = w.resolveConfig(out.Config); {
		case err != nil:
			out.Notes = append(out.Notes, fmt.Sprintf("config %s cannot be worked out, so nothing is checked: %v", out.Config, err))
			e = nil
		case ownBase(e, p):
			out.Notes = append(out.Notes, fmt.Sprintf("config %s is made from this profile itself, so nothing is checked", out.Config))
			e = nil
		}
	}
	out.checked = e != nil
	out.Plugins = pluginsAgainst(inv, e)
	var have map[string]any
	if e != nil {
		var err error
		if have, err = configs.MCPServers(p.GlobalJSON(w.home)); err != nil {
			out.Notes = append(out.Notes, err.Error())
		}
	}
	out.MCPServers = mcpAgainst(inv, have, e)
	out.Connectors = connectorsAgainst(inv, e)
	out.Skills = skillsAgainst(inv, p.Dir, e)
	return out
}

// pluginsAgainst is each plugin the profile has or e switches on.
func pluginsAgainst(inv inventory.Inventory, e *configs.Expected) []invPlugin {
	// want is what the config sets each plugin to: true on, anything else
	// off.
	var want map[string]any
	if e != nil {
		want, _ = e.Settings["enabledPlugins"].(map[string]any)
	}
	have := map[string]inventory.Plugin{}
	for _, pl := range inv.Plugins {
		have[pl.ID] = pl
	}
	ids := slices.Collect(maps.Keys(have))
	for id, v := range want {
		if _, ok := have[id]; !ok && v == true {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	out := []invPlugin{}
	for _, id := range ids {
		pl, has := have[id]
		_, market, _ := strings.Cut(id, "@")
		o := invPlugin{ID: id, Marketplace: market, Version: pl.Version, State: pl.State, Installed: pl.Installed, Skills: []string{}}
		if !has {
			o.State = stateAbsent
		}
		if pl.Path != "" {
			o.Skills = append(o.Skills, inventory.Skills(filepath.Join(pl.Path, "skills"))...)
		}
		on := has && pl.State == inventory.Enabled
		wanted, given := want[id]
		switch {
		case e == nil:
			o.Config, o.mark = cfgUnchecked, map[bool]string{true: markOK, false: markOff}[on]
		case wanted == true && !has:
			o.Config, o.mark = cfgMissing, markBad
		case wanted == true && on && !pl.Installed:
			o.Config, o.mark = cfgMissing, markBad
		case wanted == true && !on:
			o.Config, o.mark = cfgDiffers, markBad
		case wanted == true:
			o.Config, o.mark = cfgMatch, markOK
		case on:
			o.Config, o.mark = cfgExtra, markExtra
		case given:
			o.Config, o.mark = cfgMatch, markOff
		default:
			o.Config, o.mark = cfgExtra, markOff
		}
		out = append(out, o)
	}
	return out
}

// mcpAgainst is each user-scope MCP server the profile has (have, by
// definition) or e gives.
func mcpAgainst(inv inventory.Inventory, have map[string]any, e *configs.Expected) []invMCP {
	types := map[string]string{}
	for _, s := range inv.MCP {
		types[s.Name] = s.Type
	}
	names := slices.Collect(maps.Keys(types))
	if e != nil {
		for name := range e.MCP {
			if _, ok := types[name]; !ok {
				names = append(names, name)
			}
		}
	}
	slices.Sort(names)
	out := []invMCP{}
	for _, name := range names {
		t, has := types[name]
		o := invMCP{Name: name, Scope: "user", Type: t}
		var given bool
		var want any
		if e != nil {
			want, given = e.MCP[name]
		}
		switch {
		case e == nil:
			o.Config, o.mark = cfgUnchecked, markOK
		case !given:
			o.Config, o.mark = cfgExtra, markExtra
		case !has:
			o.Config, o.mark = cfgMissing, markBad
			def, _ := want.(map[string]any)
			o.Type, _ = def["type"].(string)
			o.Type = cmp.Or(o.Type, "stdio")
		case !configs.Equal(have[name], want):
			o.Config, o.mark = cfgDiffers, markBad
		default:
			o.Config, o.mark = cfgMatch, markOK
		}
		out = append(out, o)
	}
	return out
}

// connectorsAgainst is each claude.ai connector Claude Code has recorded
// for the profile, against the connectors e allows when it names them. A
// connector e allows that the profile has no record of is not listed:
// Claude Code has not connected to it there, and doctor does not count
// that either.
func connectorsAgainst(inv inventory.Inventory, e *configs.Expected) []invConnector {
	out := []invConnector{}
	for _, c := range inv.ClaudeAI.Connectors {
		on := c.State == inventory.ConnectorOn
		o := invConnector{Name: c.Name, State: c.State}
		allowed := e == nil || !e.LimitsConnectors || slices.ContainsFunc(e.ConnectorsAllowed, func(s string) bool { return strings.EqualFold(s, c.Name) })
		switch {
		case e == nil:
			o.Config, o.mark = cfgUnchecked, map[bool]string{true: markOK, false: markOff}[on]
		case allowed && on:
			o.Config, o.mark = cfgMatch, markOK
		case allowed && e.LimitsConnectors:
			o.Config, o.mark = cfgDiffers, markBad
		case allowed:
			o.Config, o.mark = cfgMatch, markOff
		case on:
			o.Config, o.mark = cfgExtra, markExtra
		default:
			o.Config, o.mark = cfgMatch, markOff
		}
		out = append(out, o)
	}
	return out
}

// skillsAgainst is each skill in the profile's skills/ (dir) and each one
// a link e gives there leads to. A skill is the config's when e gives the
// entry of skills/ it is under, or skills/ itself: then that must be the
// link e gives. The skills Claude Code keeps itself for the account
// (skills/synced) are no config's to give.
func skillsAgainst(inv inventory.Inventory, dir string, e *configs.Expected) []invSkill {
	skills := filepath.Join(dir, "skills")
	shared := isLink(skills)
	// wantLinks are the entries of skills/ e gives, by name; wantSkills
	// the skills each leads to, by name below skills/.
	wantLinks, wantSkills := map[string]string{}, map[string]string{}
	// whole is the link e gives for skills/ itself, if it gives one.
	whole, wholeGiven := "", false
	if e != nil {
		if whole, wholeGiven = e.Links["skills"]; wholeGiven {
			for _, s := range inventory.Skills(whole) {
				wantSkills[s] = ""
			}
		}
		for link, target := range e.Links {
			entry, ok := strings.CutPrefix(link, "skills/")
			// A hidden entry (.trash) holds no skill Claude Code reads.
			if !ok || strings.Contains(entry, "/") || strings.HasPrefix(entry, ".") {
				continue
			}
			wantLinks[entry] = target
			if _, err := os.Stat(filepath.Join(target, "SKILL.md")); err == nil {
				wantSkills[entry] = entry
				continue
			}
			for _, s := range inventory.Skills(target) {
				wantSkills[entry+"/"+s] = entry
			}
		}
	}
	has := map[string]bool{}
	for _, s := range inv.Skills {
		has[s] = true
	}
	names := slices.Collect(maps.Keys(has))
	for s := range wantSkills {
		if !has[s] {
			names = append(names, s)
		}
	}
	slices.Sort(names)
	out := []invSkill{}
	for _, name := range names {
		entry, _, _ := strings.Cut(name, "/")
		o := invSkill{Name: name, Kind: "dir"}
		// at is the link e gives that the skill is reached through, and
		// want where it leads.
		at := filepath.Join(skills, entry)
		want, given := wantLinks[entry]
		if wholeGiven {
			at, want, given = skills, whole, true
		}
		if has[name] {
			o.Kind, o.Target = skillLink(skills, name)
		} else {
			o.Kind, o.Target = "link", want
		}
		switch {
		case e == nil:
			o.Config, o.mark = cfgUnchecked, markOK
		case entry == "synced":
			o.Config, o.mark = cfgMatch, markOK
		case !given:
			o.Config, o.mark = cfgExtra, markExtra
		case !has[name]:
			o.Config, o.mark = cfgMissing, markBad
		case shared && !wholeGiven:
			o.Config, o.mark = cfgDiffers, markBad
		default:
			if got, err := os.Readlink(at); err == nil && got == want {
				o.Config, o.mark = cfgMatch, markOK
			} else {
				o.Config, o.mark = cfgDiffers, markBad
			}
		}
		out = append(out, o)
	}
	return out
}

// skillLink is how the skill name (below the directory skills) is
// reached: "link" and where the first link on its path leads, or "dir".
func skillLink(skills, name string) (kind, target string) {
	at := skills
	for _, part := range append([]string{""}, strings.Split(name, "/")...) {
		at = filepath.Join(at, part)
		if t, err := os.Readlink(at); err == nil {
			return "link", t
		}
	}
	return "dir", ""
}

// syncedSkill is the row of a skill Claude Code synced from the account
// (skills/synced/ACCOUNT/NAME), keyed by its name only.
func syncedSkill(name string) (string, bool) {
	if !strings.HasPrefix(name, "synced/") {
		return "", false
	}
	return "synced/" + path.Base(name), true
}

// invCell is one profile's cell of a row: its mark, then the version (a
// plugin's version, an MCP server's transport, a skill's kind).
type invCell struct {
	mark, text string
}

func newCell(mark, version string) invCell {
	if mark == "" {
		return invCell{}
	}
	return invCell{mark: mark, text: strings.TrimSpace(mark + " " + term.Printable(version))}
}

// invLine is one line of the table: a heading (no cells) or a row.
type invLine struct {
	label string // indented
	cells []invCell
}

// inventoryLines lays the profiles' things out in rows, grouped: plugins
// by marketplace, then MCP servers (the profile's own, then claude.ai
// connectors), then skills.
func inventoryLines(ps []invProfile) []invLine {
	var lines []invLine
	type row struct{ key, label string }
	// group adds one heading's rows: every key any profile has, sorted,
	// each profile's cell from cell.
	group := func(heading, indent string, keys []row, cell func(p invProfile, key string) invCell) {
		if len(keys) == 0 {
			return
		}
		if heading != "" {
			lines = append(lines, invLine{label: heading})
		}
		slices.SortFunc(keys, func(a, b row) int { return cmp.Compare(a.label, b.label) })
		keys = slices.CompactFunc(keys, func(a, b row) bool { return a.key == b.key })
		for _, k := range keys {
			l := invLine{label: indent + k.label}
			for _, p := range ps {
				l.cells = append(l.cells, cell(p, k.key))
			}
			lines = append(lines, l)
		}
	}

	markets := map[string][]row{}
	for _, p := range ps {
		for _, pl := range p.Plugins {
			name, _, _ := strings.Cut(pl.ID, "@")
			markets[pl.Marketplace] = append(markets[pl.Marketplace], row{pl.ID, name})
		}
	}
	if len(markets) > 0 {
		lines = append(lines, invLine{label: "Plugins"})
	}
	for _, m := range slices.Sorted(maps.Keys(markets)) {
		group("  "+cmp.Or(m, "(no marketplace)"), "    ", markets[m], func(p invProfile, key string) invCell {
			for _, pl := range p.Plugins {
				if pl.ID == key {
					return newCell(pl.mark, pl.Version)
				}
			}
			return invCell{}
		})
	}

	var servers, connectors []row
	for _, p := range ps {
		for _, s := range p.MCPServers {
			servers = append(servers, row{s.Name, s.Name})
		}
		for _, c := range p.Connectors {
			connectors = append(connectors, row{c.Name, c.Name})
		}
	}
	if len(servers)+len(connectors) > 0 {
		lines = append(lines, invLine{label: "MCP servers"})
	}
	group("  user scope", "    ", servers, func(p invProfile, key string) invCell {
		for _, s := range p.MCPServers {
			if s.Name == key {
				version := s.Type
				if s.Config == cfgMissing {
					version = ""
				}
				return newCell(s.mark, version)
			}
		}
		return invCell{}
	})
	group("  claude.ai connectors", "    ", connectors, func(p invProfile, key string) invCell {
		for _, c := range p.Connectors {
			if c.Name == key {
				version := ""
				if c.State != inventory.ConnectorOn {
					version = c.State
				}
				return newCell(c.mark, version)
			}
		}
		return invCell{}
	})

	// The skills Claude Code syncs from the account are under
	// skills/synced/<account and organisation>/: a row is one skill by its
	// name, whichever account's it is.
	var skills, synced []row
	for _, p := range ps {
		for _, s := range p.Skills {
			if key, ok := syncedSkill(s.Name); ok {
				synced = append(synced, row{key, path.Base(s.Name)})
			} else {
				skills = append(skills, row{s.Name, s.Name})
			}
		}
	}
	if len(skills)+len(synced) > 0 {
		lines = append(lines, invLine{label: "Skills"})
	}
	skillCell := func(p invProfile, key string) invCell {
		for _, s := range p.Skills {
			if k, ok := syncedSkill(s.Name); s.Name == key || ok && k == key {
				version := s.Kind
				if s.Config == cfgMissing {
					version = ""
				}
				return newCell(s.mark, version)
			}
		}
		return invCell{}
	}
	group("  user scope", "    ", skills, skillCell)
	group("  claude.ai synced", "    ", synced, skillCell)
	return lines
}

// inventoryLegend is the line under the table that says what the marks
// mean.
const inventoryLegend = "Legend: ✓ on, as its config wants (or no config)  ✗ its config gives it: missing, off or different  + on, not in its config  - off, not wanted on"

// The colours of the marks.
var markColours = map[string]string{markOK: "\x1b[32m", markBad: "\x1b[31m", markExtra: "\x1b[33m"}

// paintCell is c padded to width columns, its mark coloured when colour is
// set.
func paintCell(c invCell, width int, colour bool) string {
	s := term.Fit(c.text, width)
	if code, ok := markColours[c.mark]; colour && ok {
		s = code + c.mark + "\x1b[0m" + strings.TrimPrefix(s, c.mark)
	}
	return s
}

// renderInventory writes the column table: a header of two lines (each
// profile, and the config it is checked against), the grouped rows, the
// totals of each mark for each profile, and a legend. Each column is as
// wide as its widest cell or header; when the table is wider than width
// (0: not known), the headers are cut, never the cells.
func renderInventory(w io.Writer, ps []invProfile, width int, colour bool) {
	lines := inventoryLines(ps)
	totals := make([]map[string]int, len(ps))
	for i := range totals {
		totals[i] = map[string]int{}
	}
	for _, l := range lines {
		for i, c := range l.cells {
			if c.mark != "" {
				totals[i][c.mark]++
			}
		}
	}
	marks := []string{markOK, markBad, markExtra, markOff}
	// The totals, after a heading.
	lines = append(lines, invLine{label: ""}, invLine{label: "Totals"})
	for _, m := range marks {
		l := invLine{label: m}
		for i := range ps {
			l.cells = append(l.cells, invCell{text: strconv.Itoa(totals[i][m])})
		}
		lines = append(lines, l)
	}

	labelW := 0
	for _, l := range lines {
		labelW = max(labelW, term.Width(term.Printable(l.label)))
	}
	names := make([]string, len(ps))
	configNames := make([]string, len(ps))
	cellW := make([]int, len(ps))
	headW := make([]int, len(ps))
	for i, p := range ps {
		names[i] = term.Printable(p.Profile)
		configNames[i] = "—"
		if p.checked {
			configNames[i] = term.Printable(p.Config)
		} else if p.Config != "" {
			configNames[i] = term.Printable(p.Config) + " (unchecked)"
		}
		headW[i] = max(term.Width(names[i]), term.Width(configNames[i]))
		cellW[i] = 1
		for _, l := range lines {
			if i < len(l.cells) {
				cellW[i] = max(cellW[i], term.Width(l.cells[i].text))
			}
		}
	}
	const gap = 2
	// colW is each column's width when no header is wider than limit.
	colW := func(limit int) ([]int, int) {
		ws := make([]int, len(ps))
		total := labelW
		for i := range ps {
			ws[i] = max(cellW[i], min(headW[i], limit))
			total += gap + ws[i]
		}
		return ws, total
	}
	limit := slices.Max(append(headW, 1))
	ws, total := colW(limit)
	for width > 0 && total > width && limit > 1 {
		limit--
		ws, total = colW(limit)
	}

	var b strings.Builder
	line := func(label string, cells []string) {
		s := term.Fit(label, labelW)
		for _, c := range cells {
			s += strings.Repeat(" ", gap) + c
		}
		b.WriteString(strings.TrimRight(s, " ") + "\n")
	}
	head := func(texts []string) {
		cells := make([]string, len(ps))
		for i, t := range texts {
			cells[i] = term.Fit(t, ws[i])
		}
		line("", cells)
	}
	head(names)
	head(configNames)
	for _, l := range lines {
		if l.cells == nil {
			line(l.label, nil)
			continue
		}
		cells := make([]string, len(ps))
		for i, c := range l.cells {
			cells[i] = paintCell(c, ws[i], colour)
		}
		line(l.label, cells)
	}
	b.WriteString("\n" + inventoryLegend + "\n")
	io.WriteString(w, b.String())
}

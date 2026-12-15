package cli

import (
	"bytes"
	"cmp"
	"encoding/json"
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

// The marks of the column table. The rule: a cell is ✗ exactly when
// doctor reports the thing as a difference (configs.Diff, Mismatch), and
// + only for what doctor notes without failing. The verdicts are taken
// from configs.Diff, never worked out again here, so the two agree.
const (
	markOK    = "✓" // has it, and doctor finds nothing wrong (or no config)
	markBad   = "✗" // doctor reports a difference
	markExtra = "+" // the config does not give it, and doctor only notes it
	markOff   = "-" // installed (or known) and switched off; doctor finds nothing wrong
	markWarn  = "!" // switched on and not installed, which doctor does not count
)

// stateAbsent is a plugin's state in inventory --json when the profile has
// no trace of it, and its config sets it.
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
	// OtherDifferences are the differences doctor reports that are about
	// none of the things above: settings.json's keys, CLAUDE.md, links
	// outside skills/, the first run, a trusted folder.
	OtherDifferences []invDifference `json:"other_differences"`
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
	diffs  []string // the names of doctor's differences behind the mark
	note   string   // shown after the mark in place of the version
}

type invMCP struct {
	Name   string `json:"name"`
	Scope  string `json:"scope"`
	Type   string `json:"type"`
	Config string `json:"config"`
	mark   string
	diffs  []string // the names of doctor's differences behind the mark
}

type invConnector struct {
	Name string `json:"name"`
	// State is inventory's (on, denied, off), or absent for one only the
	// config's settings deny.
	State  string `json:"state"`
	Config string `json:"config"`
	mark   string
	diffs  []string // the names of doctor's differences behind the mark
}

type invSkill struct {
	Name string `json:"name"`
	// Kind is link when the skill is reached through a link in skills/
	// (Target is where that link leads), dir when it is the profile's own.
	Kind   string `json:"kind"`
	Target string `json:"target"`
	Config string `json:"config"`
	mark   string
	diffs  []string // the names of doctor's differences behind the mark
	absent bool     // a skill the config gives that the profile lacks
}

// invDifference is one of doctor's differences that no row above is about.
type invDifference struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
	What string `json:"what"`
}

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

// verdicts are doctor's differences for one profile, each marked once a
// row has taken it.
type verdicts struct {
	diffs []configs.Difference
	used  []bool
}

// take is the difference about the thing match picks out, a mismatch
// before one that is only noted, and the names of the mismatches among
// them; every one it picks is marked taken.
func (v *verdicts) take(match func(configs.Difference) bool) (configs.Difference, bool, []string) {
	var found configs.Difference
	var names []string
	ok := false
	for i, d := range v.diffs {
		if !match(d) {
			continue
		}
		v.used[i] = true
		if d.Mismatch() {
			names = append(names, d.Name())
		}
		if !ok || d.Mismatch() && !found.Mismatch() {
			found, ok = d, true
		}
	}
	return found, ok, names
}

// verdict is the JSON's config and the mark for a difference.
func verdict(d configs.Difference) (config, mark string) {
	if !d.Mismatch() {
		return cfgExtra, markExtra
	}
	return diffConfig(d), markBad
}

// diffConfig is what a difference says of the profile's thing: missing,
// extra (the config does not give it), or differs.
func diffConfig(d configs.Difference) string {
	switch d.Kind {
	case configs.KindPlugin, configs.KindPluginUnreachable, configs.KindFirstRun, configs.KindTrust:
		return cfgMissing
	case configs.KindExtraPlugin, configs.KindExtraMCP:
		return cfgExtra
	case configs.KindSettings, configs.KindMCP, configs.KindClaudeMD:
		switch d.What {
		case "missing":
			return cfgMissing
		case "not in the config", "the config gives none":
			return cfgExtra
		}
	case configs.KindLink:
		switch {
		case strings.HasPrefix(d.What, "missing"):
			return cfgMissing
		case strings.HasPrefix(d.What, "a link the config does not give"):
			return cfgExtra
		}
	}
	return cfgDiffers
}

// profileInventory is what p has, each thing with doctor's verdict on it
// against p's recorded config. It runs nothing: the config is worked out
// from its base as it is now, and the claude.ai connectors are those
// Claude Code last recorded (configs.ForProfile with none reported, as
// doctor does for a profile with no config). A config that cannot be
// checked leaves p unchecked, and a note says why.
func profileInventory(w *world, p profile.Profile) invProfile {
	inv := inventory.Read(p, w.home)
	out := invProfile{Profile: p.Name, Account: p.Account, Config: w.cfg.ProfileConf(p.Name).Config,
		Plugins: []invPlugin{}, MCPServers: []invMCP{}, Connectors: []invConnector{}, Skills: []invSkill{},
		OtherDifferences: []invDifference{}, Notes: slices.Clone(inv.Notes)}
	if out.Notes == nil {
		out.Notes = []string{}
	}
	e, diffs, why := checkAgainst(w, p, out.Config)
	if why != "" {
		out.Notes = append(out.Notes, fmt.Sprintf("not checked against config %s: %s", out.Config, why))
	}
	out.checked = e != nil
	v := &verdicts{diffs: diffs, used: make([]bool, len(diffs))}
	out.Plugins = pluginsAgainst(inv, e, v)
	out.MCPServers = mcpAgainst(inv, e, v)
	out.Connectors = connectorsAgainst(inv, p.Dir, e, v)
	out.Skills = skillsAgainst(inv, p.Dir, e, v)
	for i, d := range v.diffs {
		if !v.used[i] && d.Mismatch() {
			out.OtherDifferences = append(out.OtherDifferences, invDifference{Kind: d.Kind, Name: d.Name(), What: d.What})
		}
	}
	return out
}

// checkAgainst is the config named name, for p, and doctor's differences
// between them; nil and why not when p cannot be checked against it ("",
// nil and "" for no config).
func checkAgainst(w *world, p profile.Profile, name string) (*configs.Expected, []configs.Difference, string) {
	if name == "" {
		return nil, nil, ""
	}
	if p.Reserved() {
		return nil, nil, fmt.Sprintf("the profile is %s, and has no config", profile.ReservedNote)
	}
	e, err := w.resolveConfig(name)
	if err != nil {
		return nil, nil, err.Error()
	}
	if ownBase(e, p) {
		return nil, nil, "the config is made from this profile itself"
	}
	if e, err = e.ForProfile(dirOf(w, p), nil); err != nil {
		return nil, nil, err.Error()
	}
	diffs, err := configs.Diff(e, dirOf(w, p))
	if err != nil {
		return nil, nil, err.Error()
	}
	return e, diffs, ""
}

// presence is the JSON's config for a thing doctor finds nothing wrong
// with.
func presence(e *configs.Expected) string {
	if e == nil {
		return cfgUnchecked
	}
	return cfgMatch
}

// pluginsAgainst is each plugin the profile has, its config sets, or
// doctor has something to say of.
func pluginsAgainst(inv inventory.Inventory, e *configs.Expected, v *verdicts) []invPlugin {
	have := map[string]inventory.Plugin{}
	for _, pl := range inv.Plugins {
		have[pl.ID] = pl
	}
	ids := map[string]bool{}
	for id := range have {
		ids[id] = true
	}
	if e != nil {
		want, _ := e.Settings["enabledPlugins"].(map[string]any)
		for id := range want {
			ids[id] = true
		}
	}
	for _, d := range v.diffs {
		if isPluginDiff(d) {
			ids[cmp.Or(d.Entry, d.Key)] = true
		}
	}
	out := []invPlugin{}
	for _, id := range slices.Sorted(maps.Keys(ids)) {
		pl, has := have[id]
		_, market, _ := strings.Cut(id, "@")
		o := invPlugin{ID: id, Marketplace: market, Version: pl.Version, State: pl.State, Installed: pl.Installed, Skills: []string{}}
		if !has {
			o.State = stateAbsent
		}
		if pl.Path != "" {
			o.Skills = append(o.Skills, inventory.Skills(filepath.Join(pl.Path, "skills"))...)
		}
		d, found, names := v.take(func(d configs.Difference) bool { return isPluginDiff(d) && cmp.Or(d.Entry, d.Key) == id })
		o.diffs = names
		on := has && pl.State == inventory.Enabled
		switch {
		case found:
			o.Config, o.mark = verdict(d)
			if d.Kind == configs.KindPlugin || d.Kind == configs.KindPluginUnreachable {
				o.note = "not installed"
			}
		case !has:
			// Set alike on both sides, and not there: nothing to show.
			continue
		case on && pl.Installed:
			o.Config, o.mark = presence(e), markOK
		case on:
			o.Config, o.mark, o.note = presence(e), markWarn, "not installed"
		case pl.Installed:
			o.Config, o.mark = presence(e), markOff
		default:
			// Off and not installed: an entry with an empty cell.
			o.Config = presence(e)
		}
		out = append(out, o)
	}
	return out
}

// isPluginDiff reports whether d is about one plugin: its enabledPlugins
// entry (Entry), or its install (Key).
func isPluginDiff(d configs.Difference) bool {
	switch d.Kind {
	case configs.KindSettings:
		return d.Key == "enabledPlugins" && d.Entry != ""
	case configs.KindPlugin, configs.KindPluginUnreachable, configs.KindExtraPlugin:
		return true
	}
	return false
}

// mcpAgainst is each user-scope MCP server the profile has or e gives.
func mcpAgainst(inv inventory.Inventory, e *configs.Expected, v *verdicts) []invMCP {
	types := map[string]string{}
	for _, s := range inv.MCP {
		types[s.Name] = s.Type
	}
	names := map[string]bool{}
	for name := range types {
		names[name] = true
	}
	if e != nil {
		for name := range e.MCP {
			names[name] = true
		}
	}
	out := []invMCP{}
	for _, name := range slices.Sorted(maps.Keys(names)) {
		t, has := types[name]
		o := invMCP{Name: name, Scope: "user", Type: t}
		if !has {
			def, _ := e.MCP[name].(map[string]any)
			o.Type, _ = def["type"].(string)
			o.Type = cmp.Or(o.Type, "stdio")
		}
		d, found, names := v.take(func(d configs.Difference) bool {
			return (d.Kind == configs.KindMCP || d.Kind == configs.KindExtraMCP) && d.Key == name
		})
		o.diffs = names
		if found {
			o.Config, o.mark = verdict(d)
		} else {
			o.Config, o.mark = presence(e), markOK
		}
		out = append(out, o)
	}
	return out
}

// connectorsAgainst is each claude.ai connector Claude Code has recorded
// for the profile, and each one its config's settings deny that the
// profile neither has nor denies. A connector is ✗ when doctor fails it
// (on, and neither allowed nor denied), and when the profile's
// deniedMcpServers and its config's deny it differently (compared
// without case): that difference is then the connectors' own, unless the
// entries that are no connector's differ too, which leaves it under
// Settings and files. One a config allows that the profile has no record
// of is not listed: doctor does not count it either.
func connectorsAgainst(inv inventory.Inventory, dir string, e *configs.Expected, v *verdicts) []invConnector {
	var deniedHave, deniedWant []string
	othersAlike := false
	if e != nil {
		have := readSettingsObject(filepath.Join(dir, "settings.json"))
		deniedHave, deniedWant = configs.DeniedConnectors(have), configs.DeniedConnectors(e.Settings)
		othersAlike = configs.Equal(notConnectorEntries(have["deniedMcpServers"]), notConnectorEntries(e.Settings["deniedMcpServers"]))
	}
	differs := func(name string) bool { return containsFold(deniedHave, name) != containsFold(deniedWant, name) }
	rows := slices.Clone(inv.ClaudeAI.Connectors)
	for _, name := range deniedWant {
		if !slices.ContainsFunc(rows, func(c inventory.Connector) bool { return strings.EqualFold(c.Name, name) }) {
			rows = append(rows, inventory.Connector{Name: name, State: stateAbsent})
		}
	}
	slices.SortFunc(rows, func(a, b inventory.Connector) int { return cmp.Compare(a.Name, b.Name) })
	var settingsNames []string
	if othersAlike && slices.ContainsFunc(rows, func(c inventory.Connector) bool { return differs(c.Name) }) {
		_, _, settingsNames = v.take(func(d configs.Difference) bool {
			return d.Kind == configs.KindSettings && d.Key == "deniedMcpServers" && d.Entry == ""
		})
	}
	out := []invConnector{}
	for _, c := range rows {
		o := invConnector{Name: c.Name, State: c.State}
		d, found, names := v.take(func(d configs.Difference) bool {
			return (d.Kind == configs.KindConnector || d.Kind == configs.KindUnknownConnector) && strings.EqualFold(d.Key, c.Name)
		})
		o.diffs = names
		if differs(c.Name) {
			o.diffs = append(o.diffs, settingsNames...)
		}
		switch {
		case found && d.Mismatch():
			o.Config, o.mark = verdict(d)
		case differs(c.Name):
			o.Config, o.mark = cfgDiffers, markBad
		case found:
			o.Config, o.mark = verdict(d)
		case c.State == inventory.ConnectorOn:
			o.Config, o.mark = presence(e), markOK
		default:
			o.Config, o.mark = presence(e), markOff
		}
		out = append(out, o)
	}
	return out
}

// readSettingsObject is the settings.json at path as configs reads it,
// numbers kept as written; nil when it cannot be read.
func readSettingsObject(path string) map[string]any {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var out map[string]any
	if dec.Decode(&out) != nil {
		return nil
	}
	return out
}

// notConnectorEntries is a deniedMcpServers list without the entries that
// name a claude.ai connector.
func notConnectorEntries(list any) []any {
	out := []any{}
	entries, _ := list.([]any)
	for _, entry := range entries {
		m, _ := entry.(map[string]any)
		name, _ := m["serverName"].(string)
		if rest, ok := strings.CutPrefix(name, "claude.ai "); ok && rest != "" {
			continue
		}
		out = append(out, entry)
	}
	return out
}

// containsFold reports whether list holds name, compared without case.
func containsFold(list []string, name string) bool {
	return slices.ContainsFunc(list, func(s string) bool { return strings.EqualFold(s, name) })
}

// skillsAgainst is each skill in the profile's skills/ (dir) and each one
// a link e gives there leads to, with doctor's verdict on the link it is
// reached through: the entry of skills/ it is under, or skills/ itself. A
// skill of the profile's own that e does not give is no difference
// (doctor counts only links), and is ✓ with config extra. The skills
// Claude Code keeps itself for the account (skills/synced) are no
// config's to give. A hidden entry (.trash) holds no skill Claude Code
// reads: what doctor says of its link is an other difference.
func skillsAgainst(inv inventory.Inventory, dir string, e *configs.Expected, v *verdicts) []invSkill {
	skills := filepath.Join(dir, "skills")
	// wantLinks are the entries of skills/ e gives, by name; wantSkills
	// the skills each leads to, by name below skills/.
	wantLinks, wantSkills := map[string]string{}, map[string]bool{}
	// whole is the link e gives for skills/ itself, if it gives one.
	whole, wholeGiven := "", false
	if e != nil {
		if whole, wholeGiven = e.Links["skills"]; wholeGiven {
			for _, s := range inventory.Skills(whole) {
				wantSkills[s] = true
			}
		}
		for link, target := range e.Links {
			entry, ok := strings.CutPrefix(link, "skills/")
			if !ok || strings.Contains(entry, "/") || strings.HasPrefix(entry, ".") {
				continue
			}
			wantLinks[entry] = target
			if _, err := os.Stat(filepath.Join(target, "SKILL.md")); err == nil {
				wantSkills[entry] = true
				continue
			}
			for _, s := range inventory.Skills(target) {
				wantSkills[entry+"/"+s] = true
			}
		}
	}
	has := map[string]bool{}
	for _, s := range inv.Skills {
		has[s] = true
	}
	names := maps.Clone(has)
	maps.Copy(names, wantSkills)
	out := []invSkill{}
	for _, name := range slices.Sorted(maps.Keys(names)) {
		entry, _, _ := strings.Cut(name, "/")
		want, given := wantLinks[entry]
		if wholeGiven {
			want, given = whole, true
		}
		o := invSkill{Name: name, Kind: "link", Target: want}
		if has[name] {
			o.Kind, o.Target = skillLink(skills, name)
		} else {
			o.absent = true
		}
		if entry == "synced" {
			o.Config, o.mark = presence(e), markOK
			out = append(out, o)
			continue
		}
		d, found, names := v.take(func(d configs.Difference) bool {
			return d.Kind == configs.KindLink && (d.Key == "skills/"+entry || d.Key == "skills")
		})
		o.diffs = names
		switch {
		case found:
			o.Config, o.mark = verdict(d)
		case e != nil && !given:
			o.Config, o.mark = cfgExtra, markOK
		default:
			o.Config, o.mark = presence(e), markOK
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
// plugin's version, an MCP server's transport, a skill's kind) or a word.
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
// connectors), then skills, then the other differences.
func inventoryLines(ps []invProfile) []invLine {
	var lines []invLine
	type row struct{ key, label string }
	// group adds one heading's rows: every key any profile has, sorted,
	// the first spelling of a key kept, each profile's cell from cell.
	group := func(heading, indent string, keys []row, cell func(p invProfile, key string) invCell) {
		if len(keys) == 0 {
			return
		}
		if heading != "" {
			lines = append(lines, invLine{label: heading})
		}
		slices.SortStableFunc(keys, func(a, b row) int {
			return cmp.Or(cmp.Compare(strings.ToLower(a.label), strings.ToLower(b.label)), cmp.Compare(a.key, b.key))
		})
		seen := map[string]bool{}
		for _, k := range keys {
			if seen[k.key] {
				continue
			}
			seen[k.key] = true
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
					return newCell(pl.mark, cmp.Or(pl.note, pl.Version))
				}
			}
			return invCell{}
		})
	}

	// Connectors are one row whatever the case of their names: Claude
	// Code's own comparisons ignore it.
	var servers, connectors []row
	for _, p := range ps {
		for _, s := range p.MCPServers {
			servers = append(servers, row{s.Name, s.Name})
		}
		for _, c := range p.Connectors {
			connectors = append(connectors, row{strings.ToLower(c.Name), c.Name})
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
	// The first spelling seen is the label: sorting by label would put
	// another spelling first.
	firstSeen := map[string]string{}
	for _, c := range connectors {
		if _, ok := firstSeen[c.key]; !ok {
			firstSeen[c.key] = c.label
		}
	}
	for i, c := range connectors {
		connectors[i].label = firstSeen[c.key]
	}
	group("  claude.ai connectors", "    ", connectors, func(p invProfile, key string) invCell {
		for _, c := range p.Connectors {
			if strings.ToLower(c.Name) == key {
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
				if s.absent {
					version = ""
				}
				return newCell(s.mark, version)
			}
		}
		return invCell{}
	}
	group("  user scope", "    ", skills, skillCell)
	group("  claude.ai synced", "    ", synced, skillCell)

	var others []row
	for _, p := range ps {
		for _, d := range p.OtherDifferences {
			others = append(others, row{d.Name, d.Name})
		}
	}
	if len(others) > 0 {
		lines = append(lines, invLine{label: "Settings and files"})
	}
	group("", "  ", others, func(p invProfile, key string) invCell {
		for _, d := range p.OtherDifferences {
			if d.Name == key {
				return newCell(markBad, diffConfig(configs.Difference{Kind: d.Kind, What: d.What}))
			}
		}
		return invCell{}
	})
	return dropEmpty(lines)
}

// dropEmpty is lines without the rows whose every cell is empty (things
// only the JSON lists, such as a plugin off and not installed), and
// without the headings left with no row under them.
func dropEmpty(lines []invLine) []invLine {
	indent := func(l invLine) int { return len(l.label) - len(strings.TrimLeft(l.label, " ")) }
	var rows []invLine
	for _, l := range lines {
		if l.cells != nil && !slices.ContainsFunc(l.cells, func(c invCell) bool { return c.text != "" }) {
			continue
		}
		rows = append(rows, l)
	}
	var out []invLine
	for i, l := range rows {
		if l.cells == nil {
			kept := false
			for _, next := range rows[i+1:] {
				if indent(next) <= indent(l) {
					break
				}
				if next.cells != nil {
					kept = true
					break
				}
			}
			if !kept {
				continue
			}
		}
		out = append(out, l)
	}
	return out
}

// inventoryLegend is the line under the table that says what the marks
// mean.
const inventoryLegend = "Legend: ✓ as its config has it (or no config)  ✗ doctor reports a difference  + not in its config, doctor only notes it  - installed or known, and off  ! on, and not installed"

// The colours of the marks.
var markColours = map[string]string{markOK: "\x1b[32m", markBad: "\x1b[31m", markExtra: "\x1b[33m", markWarn: "\x1b[33m"}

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
	// The totals, after a heading.
	lines = append(lines, invLine{label: ""}, invLine{label: "Totals"})
	for _, m := range []string{markOK, markBad, markExtra, markOff, markWarn} {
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

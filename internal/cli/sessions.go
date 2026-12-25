package cli

import (
	"cmp"
	"errors"
	"flag"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"
	"unicode"

	"github.com/mithro/go-claude-profile/internal/colour"
	"github.com/mithro/go-claude-profile/internal/config"
	"github.com/mithro/go-claude-profile/internal/inventory"
	"github.com/mithro/go-claude-profile/internal/layers"
	"github.com/mithro/go-claude-profile/internal/profile"
	"github.com/mithro/go-claude-profile/internal/resume"
	"github.com/mithro/go-claude-profile/internal/sessions"
	"github.com/mithro/go-claude-profile/internal/term"
	"github.com/mithro/go-claude-profile/internal/tmux"
	"github.com/mithro/go-claude-profile/internal/usage"
)

// These commands are the picker's views and actions, for scripts and for
// use without it.
func init() {
	register(command{"sessions", "running, suspended and past sessions: sessions [--profile P] [--state S] [--limit N] [--json]", cmdSessions})
	register(command{"show", "one profile's Chrome, remote control, plugins, skills and MCP servers: show [--json | --expected | --expected-global] PROFILE", cmdShow})
	register(command{"chrome", "show or set a profile's default Chrome: chrome PROFILE [CHROME]", cmdChrome})
	register(command{"settings", "open a profile's settings.json in $EDITOR: settings [--path] PROFILE", cmdSettings})
	register(command{"resume", "resume a session in its profile, from its directory, by ID, name or generated title: resume [--window here|new] SESSION", cmdResume})
	register(command{"goto", "go to the tmux window of a running or suspended session, by ID, name or generated title: goto SESSION|PID", cmdGoto})
}

// generatedMark is put before a label that is a title Claude Code
// generated, not a name the session was given: such a title changes as the
// session goes on. The picker marks them the same way.
const generatedMark = "~ "

type sessionOut struct {
	sessions.Session
	// Fresh: running, and busy or changed status in the last 15 minutes.
	Fresh bool `json:"fresh"`
	// Outdated: running on another Claude Code than the installed one, or
	// on one whose file has been deleted (sessions.OnOldVersion).
	Outdated   bool      `json:"outdated"`
	LastActive time.Time `json:"last_active,omitzero"`
}

type sessionsOutput struct {
	// InstalledVersion is the installed Claude Code's; "" if it could not
	// be asked.
	InstalledVersion string       `json:"installed_version"`
	Sessions         []sessionOut `json:"sessions"`
}

func cmdSessions(args []string, d Deps) int {
	fs := flag.NewFlagSet("sessions", flag.ContinueOnError)
	fs.SetOutput(d.Stderr)
	prof := fs.String("profile", "", "only this profile's sessions")
	state := fs.String("state", "active", "which sessions: active (running and suspended), running, suspended, past or all")
	limit := fs.Int("limit", 10, "how many past sessions per profile, newest first (0 for all)")
	asJSON := fs.Bool("json", false, "print JSON")
	if code, ok := parseFlags(fs, args); !ok {
		return code
	}
	if fs.NArg() != 0 {
		return fail(d, usage.Errorf("sessions takes no arguments"))
	}
	want := map[string][]string{
		"active": {sessions.Running, sessions.Suspended}, "running": {sessions.Running}, "suspended": {sessions.Suspended},
		"past": {sessions.Past}, "all": {sessions.Running, sessions.Suspended, sessions.Past},
	}[*state]
	if want == nil {
		return fail(d, usage.Errorf("--state is %q: it must be active, running, suspended, past or all", *state))
	}
	if *limit < 0 {
		return fail(d, usage.Errorf("--limit must not be negative"))
	}
	w, err := load(d)
	if err != nil {
		return fail(d, err)
	}
	if *prof != "" {
		p, err := w.lookup(*prof)
		if err != nil {
			return fail(d, err)
		}
		*prof = p.Name // either spelling: the name on disk from here on
	}
	installed := installedVersion(d, w, d.Env)
	snap := sessions.Scan(w.profiles, d.ProcRoot, d.panes())
	now := time.Now()
	out := sessionsOutput{InstalledVersion: installed, Sessions: []sessionOut{}}
	add := func(s sessions.Session) {
		if !slices.Contains(want, s.State) {
			return
		}
		sessions.Describe(&s)
		out.Sessions = append(out.Sessions, sessionOut{Session: s, Fresh: s.Fresh(now), LastActive: s.LastActive(),
			Outdated: s.OnOldVersion(installed)})
	}
	for _, p := range w.profiles {
		if *prof != "" && p.Name != *prof {
			continue
		}
		list, err := sessions.List(w.profiles, p.Name, snap)
		if err != nil {
			return fail(d, err)
		}
		past := 0
		for _, s := range list {
			if s.State == sessions.Past {
				if past++; *limit > 0 && past > *limit {
					continue
				}
			}
			add(s)
		}
	}
	// A placeholder for a session no profile holds a transcript of.
	if *prof == "" {
		for _, s := range snap.Suspended {
			if s.Profile == "" {
				add(s)
			}
		}
	}
	if *asJSON {
		return writeJSON(d, out)
	}
	if len(out.Sessions) == 0 {
		fmt.Fprintln(d.Stdout, "no sessions")
		return exitOK
	}
	mine := ""
	if socket, pane, ok := tmux.Current(d.Env); ok {
		mine = tmux.SessionOf(d.tmuxRunner(), socket, pane)
	}
	tw := tabwriter.NewWriter(printableWriter{d.Stdout}, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "PROFILE\tSTATE\tACTIVE\tWINDOW\tVERSION\tREMOTE\tSESSION\tDIRECTORY\tLABEL")
	for _, s := range out.Sessions {
		state := s.State
		if s.State == sessions.Running {
			state = cmp.Or(s.Status, "running")
		}
		win := "-"
		switch {
		case s.Tmux != nil:
			win = s.Tmux.Label(mine)
		case s.State == sessions.Running:
			win = "pid " + strconv.Itoa(s.PID)
		}
		version := cmp.Or(s.Version, "-")
		switch {
		case s.BinaryDeleted && s.Version == installed:
			// The same version installed again over the one it runs.
			version += " (file replaced)"
		case s.BinaryDeleted && installed != "":
			version += " (deleted; installed " + installed + ")"
		case s.BinaryDeleted:
			version += " (deleted)"
		case s.Outdated:
			version += " (installed " + installed + ")"
		}
		remote := "-"
		if s.Remote != "" {
			remote = "attached"
		}
		active := "-"
		if !s.LastActive.IsZero() {
			active = s.LastActive.Local().Format("2006-01-02 15:04")
		}
		// One line of plain text per cell: a tab or a newline in a
		// directory's name would start a column or a row of its own.
		label := dash(printable(s.Label))
		if s.LabelKind == resume.KindGenerated {
			label = generatedMark + label
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n", plainArgs([]any{dash(s.Profile), state, active, win, version, remote,
			s.ID, dash(printable(s.Cwd)), label})...)
	}
	tw.Flush()
	return exitOK
}

type chromeState struct {
	Name    string `json:"name"`
	Default bool   `json:"default"`
	Running bool   `json:"running"`
}

type showOutput struct {
	Profile   string `json:"profile"`
	ConfigDir string `json:"config_dir"`
	Account   string `json:"account"`
	// Reserved: the profile is Claude Desktop's; nothing is started in it.
	Reserved bool `json:"reserved"`
	// Config is the config recorded for the profile; "" for none.
	Config           string         `json:"config"`
	Color            *colour.Colour `json:"color,omitempty"`
	Chromes          []chromeState  `json:"chromes"`
	Running          int            `json:"running"`
	Busy             int            `json:"busy"`
	Suspended        int            `json:"suspended"`
	RemoteAttached   int            `json:"remote_attached"`
	Outdated         int            `json:"outdated"`
	InstalledVersion string         `json:"installed_version"`
	inventory.Inventory
}

func cmdShow(args []string, d Deps) int {
	fs := flag.NewFlagSet("show", flag.ContinueOnError)
	fs.SetOutput(d.Stderr)
	asJSON := fs.Bool("json", false, "print JSON")
	expected := fs.Bool("expected", false, "print the settings.json keys the profile is managed to have, as JSON")
	expectedGlobal := fs.Bool("expected-global", false, "print the .claude.json keys the profile is managed to have, as JSON")
	if code, ok := parseFlags(fs, args); !ok {
		return code
	}
	if fs.NArg() != 1 {
		return fail(d, usage.Errorf("usage: %s show [--json | --expected | --expected-global] PROFILE", toolName))
	}
	if *expected && *expectedGlobal || *asJSON && (*expected || *expectedGlobal) {
		return fail(d, usage.Errorf("--json, --expected and --expected-global do not go together"))
	}
	w, err := load(d)
	if err != nil {
		return fail(d, err)
	}
	p, err := w.lookup(fs.Arg(0))
	if err != nil {
		return fail(d, err)
	}
	switch {
	case *expected:
		return showExpected(d, w, p.Name, layers.Settings)
	case *expectedGlobal:
		return showExpected(d, w, p.Name, layers.Global)
	}
	installed := installedVersion(d, w, d.Env)
	counts := sessions.Scan(w.profiles, d.ProcRoot, d.panes()).Count(p.Name, installed)
	row := w.whichRow(p)
	out := showOutput{Profile: p.Name, ConfigDir: p.Dir, Account: p.Account, Reserved: p.Reserved(), Config: w.cfg.ProfileConf(p.Name).Config, Color: row.Color, Chromes: []chromeState{},
		Running: counts.Running, Busy: counts.Busy, Suspended: counts.Suspended, RemoteAttached: counts.Remote,
		Outdated: counts.Outdated, InstalledVersion: installed, Inventory: inventory.Read(p, w.home)}
	running := runningChromes(d, w)
	for i, n := range w.cfg.ProfileChromes(p.Name) {
		out.Chromes = append(out.Chromes, chromeState{Name: n, Default: i == 0, Running: running[n]})
	}
	if *asJSON {
		return writeJSON(d, out)
	}
	o := printableWriter{d.Stdout}
	// Each value is made one line of plain text before it is put in its
	// place: a newline in a skill's name must not start a line of its own.
	say := func(format string, args ...any) { fmt.Fprintf(o, format, plainArgs(args)...) }
	name := p.Name
	if p.Reserved() {
		name += "  (" + profile.ReservedNote + ": nothing is started or changed in it)"
	}
	say("profile          %s\ndirectory        %s\naccount          %s\n", name, p.Dir, cmp.Or(p.Account, "(not logged in)"))
	say("config           %s\n", cmp.Or(out.Config, "(none)"))
	say("sessions         %d running (%d busy), %d suspended", counts.Running, counts.Busy, counts.Suspended)
	if counts.Outdated > 0 {
		if installed != "" {
			say(", %d not on the installed Claude Code %s", counts.Outdated, installed)
		} else {
			say(", %d not on the installed Claude Code", counts.Outdated)
		}
		if counts.Deleted > 0 {
			say(" (%d on a deleted one)", counts.Deleted)
		}
	}
	say("\n")
	say("remote control   %s at startup; %d of %d running sessions attached\n", out.RemoteControl, counts.Remote, counts.Running)
	if len(out.Chromes) == 0 {
		say("chrome           none set\n")
	}
	for _, c := range out.Chromes {
		state := "stopped"
		if c.Running {
			state = "running"
		}
		label := "chrome"
		if !c.Default {
			label = "may also use"
		}
		say("%-16s %s (%s)\n", label, c.Name, state)
	}
	settings := out.Settings
	switch {
	case out.SettingsTarget != "" && !out.SettingsExists:
		settings += " -> " + out.SettingsTarget + " (missing)"
	case out.SettingsTarget != "":
		settings += " -> " + out.SettingsTarget + " (shared)"
	case !out.SettingsExists:
		settings += " (not created yet)"
	}
	say("settings         %s\n", settings)
	if out.Model != "" {
		say("model            %s\n", out.Model)
	}
	on, off := out.Counts()
	say("\nplugins (%d on, %d off):\n", on, off)
	for _, pl := range out.Plugins {
		state, note := pl.State, pl.Version
		switch {
		case pl.Setting != "":
			state, note = "?", "settings.json says "+pl.Setting+", not true or false"
		case pl.Versions != "":
			note = "settings.json says " + pl.Versions + ": a list of versions leaves it off"
		case pl.State == inventory.Installed:
			note = "installed, not switched on in settings.json"
		case !pl.Installed && pl.State == inventory.Enabled:
			note = "not installed yet"
		}
		say("  %-9s %s  %s\n", state, pl.ID, note)
	}
	say("\nskills in the profile's skills directory (%d):\n", len(out.Skills))
	for _, s := range out.Skills {
		say("  %s\n", s)
	}
	say("\nMCP servers for every project (%d):\n", len(out.MCP))
	for _, s := range out.MCP {
		say("  %s  %s\n", s.Name, s.Type)
	}
	say("\nplugin marketplaces: %s\n", cmp.Or(strings.Join(out.Marketplaces, ", "), "none"))
	synced := out.ClaudeAI.SyncedPlugins
	if synced == "unset" {
		synced = "on (unset: Claude Code's default)"
	}
	say("\nclaude.ai synced plugins: %s\n", synced)
	say("claude.ai connectors connected to in this profile, or denied (%d):\n", len(out.ClaudeAI.Connectors))
	for _, c := range out.ClaudeAI.Connectors {
		say("  %-9s %s\n", c.State, c.Name)
	}
	for _, n := range out.Notes {
		warn(d, "%s", n)
	}
	return exitOK
}

func cmdChrome(args []string, d Deps) int {
	if len(args) < 1 || len(args) > 2 || strings.HasPrefix(args[0], "-") {
		if len(args) == 1 && (args[0] == "-h" || args[0] == "--help") {
			fmt.Fprintf(d.Stdout, "usage: %s chrome PROFILE [CHROME]\n", toolName)
			return exitOK
		}
		return fail(d, usage.Errorf("usage: %s chrome PROFILE [CHROME]", toolName))
	}
	w, err := load(d)
	if err != nil {
		return fail(d, err)
	}
	p, err := w.lookup(args[0])
	if err != nil {
		return fail(d, err)
	}
	if len(args) == 2 {
		if p.Reserved() {
			return fail(d, w.reserved(p, "sets no Chrome"))
		}
		if _, ok := w.cfg.Chromes[args[1]]; !ok {
			return fail(d, usage.Errorf("no Chrome named %q in the configuration (chromes: %s)", args[1], cmp.Or(strings.Join(w.cfg.ChromeNames(), ", "), "none")))
		}
		if has := w.cfg.ProfileChromes(p.Name); len(has) > 0 && has[0] == args[1] {
			fmt.Fprintf(d.Stderr, "%s is already the default Chrome of %s.\n", args[1], p.Name)
			return exitOK
		}
		path := config.Path(d.Env, w.home)
		if err := config.SetDefaultChrome(path, w.home, p.Name, args[1]); err != nil {
			return fail(d, err)
		}
		fmt.Fprintf(d.Stderr, "%s is now the default Chrome of %s, for sessions started from now on (%s).\n", args[1], p.Name, path)
		if c := w.cfg.Chromes[args[1]]; c.Account != "" && p.Account != "" && !strings.EqualFold(c.Account, p.Account) {
			if c.Purpose != "" {
				fmt.Fprintf(d.Stderr, "%s is the %s Chrome of %s: sessions of %s (%s) get that account's own %s Chrome, which "+
					"`claude-chrome start` adds when it is missing.\n", args[1], c.Purpose, c.Account, p.Name, p.Account, c.Purpose)
			} else {
				warn(d, "Chrome %s is logged in as %s, profile %s as %s", args[1], c.Account, p.Name, p.Account)
			}
		}
		return exitOK
	}
	running := runningChromes(d, w)
	chromes := w.cfg.ProfileChromes(p.Name)
	if len(chromes) == 0 {
		fmt.Fprintf(d.Stdout, "%s has no Chrome set (chromes in the configuration: %s)\n", p.Name, cmp.Or(strings.Join(w.cfg.ChromeNames(), ", "), "none"))
		return exitOK
	}
	for i, n := range chromes {
		state, role := "stopped", "may use"
		if running[n] {
			state = "running"
		}
		if i == 0 {
			role = "default"
		}
		fmt.Fprintf(d.Stdout, "%s\t%s\t%s\t%s\n", n, role, state, w.cfg.Chromes[n].Account)
	}
	return exitOK
}

func cmdSettings(args []string, d Deps) int {
	fs := flag.NewFlagSet("settings", flag.ContinueOnError)
	fs.SetOutput(d.Stderr)
	pathOnly := fs.Bool("path", false, "print the file's path instead of opening it")
	if code, ok := parseFlags(fs, args); !ok {
		return code
	}
	if fs.NArg() != 1 {
		return fail(d, usage.Errorf("usage: %s settings [--path] PROFILE", toolName))
	}
	w, err := load(d)
	if err != nil {
		return fail(d, err)
	}
	p, err := w.lookup(fs.Arg(0))
	if err != nil {
		return fail(d, err)
	}
	if *pathOnly {
		fmt.Fprintln(d.Stdout, settingsPath(p))
		return exitOK
	}
	return openSettings(d, w, p.Name)
}

// findActive finds a running or suspended session by ID, by name, or (a
// running one) by PID.
func findActive(snap sessions.Snapshot, arg string) []sessions.Session {
	var out []sessions.Session
	pid, _ := strconv.Atoi(arg)
	for _, s := range slices.Concat(snap.Live, snap.Suspended) {
		if s.ID == arg || (s.Label != "" && s.Label == arg) || (pid > 0 && s.PID == pid) {
			out = append(out, s)
		}
	}
	return out
}

// listedByName says which sessions the list shows under a name that is not
// in their transcript: the running ones whose registry names them. The
// registry file of a process that is gone names nothing.
func listedByName(snap sessions.Snapshot) func(profile, id string) bool {
	named := map[[2]string]bool{}
	for _, s := range snap.Live {
		if s.Label != "" {
			named[[2]string{s.Profile, s.ID}] = true
		}
	}
	return func(profile, id string) bool { return named[[2]string{profile, id}] }
}

// activeUnnamed is the running and suspended sessions that the list shows
// under what their transcript says, by profile and session ID: all but the
// running ones whose registry names them. They are the only sessions goto
// can find by a generated title, so the only ones whose transcripts it
// reads for one.
func activeUnnamed(snap sessions.Snapshot) map[[2]string]sessions.Session {
	named := listedByName(snap)
	out := map[[2]string]sessions.Session{}
	for _, s := range slices.Concat(snap.Suspended, snap.Live) {
		if !named(s.Profile, s.ID) {
			out[[2]string{s.Profile, s.ID}] = s
		}
	}
	return out
}

// matchTitle is the sessions of list that arg names by title
// (resume.MatchTitle). A title copied from a list comes as the list shows
// it: with the mark before it, and from the picker with "…" for its end
// when it was wider than its cell. When arg matches nothing as it is, it is
// tried without the mark, then without the "…", then without both. As it
// is comes first, for a title that itself starts or ends so.
func matchTitle(list []resume.Titled, arg string) []resume.Titled {
	tries := []string{arg}
	if rest, marked := strings.CutPrefix(strings.Join(strings.Fields(arg), " "), generatedMark); marked {
		tries = append(tries, rest)
	}
	for _, t := range slices.Clone(tries) {
		if rest, cut := strings.CutSuffix(strings.TrimSpace(t), "…"); cut {
			tries = append(tries, rest)
		}
	}
	for _, t := range tries {
		if matches := resume.MatchTitle(list, t); len(matches) > 0 {
			return matches
		}
	}
	return nil
}

// ambiguousTitle is the refusal of a NAME that several sessions' generated
// titles match: it lists them, so that one can be given by its ID. The
// titles come from transcripts, and are printed as one line of plain text.
func ambiguousTitle(arg string, matches []resume.Titled) error {
	var b strings.Builder
	fmt.Fprintf(&b, "%q matches the generated titles of %d sessions: give the session ID", arg, len(matches))
	for _, m := range matches {
		fmt.Fprintf(&b, "\n  %s  %s  %s", printable(m.SessionID), dash(printable(m.Profile)), printable(m.Title))
	}
	return usage.Errorf("%s", b.String())
}

func cmdGoto(args []string, d Deps) int {
	if len(args) != 1 || strings.HasPrefix(args[0], "-") {
		if len(args) == 1 && (args[0] == "-h" || args[0] == "--help") {
			fmt.Fprintf(d.Stdout, "usage: %s goto SESSION-UUID|SESSION-NAME|GENERATED-TITLE|PID\n", toolName)
			return exitOK
		}
		return fail(d, usage.Errorf("usage: %s goto SESSION-UUID|SESSION-NAME|GENERATED-TITLE|PID", toolName))
	}
	w, err := load(d)
	if err != nil {
		return fail(d, err)
	}
	s, err := findOneActive(d, w, args[0])
	if err != nil {
		return fail(d, err)
	}
	return gotoSession(d, s)
}

// findOneActive is the one running or suspended session arg names (ID,
// name, generated title or PID), or the error saying why not.
func findOneActive(d Deps, w *world, arg string) (sessions.Session, error) {
	snap := sessions.Scan(w.profiles, d.ProcRoot, d.panes())
	found := findActive(snap, arg)
	if len(found) == 0 {
		// A suspended session has no name in any registry: its name is
		// in its transcript, where resume looks too.
		if hits, err := resume.Lookup(w.profiles, arg); err == nil {
			for _, h := range hits {
				for _, s := range findActive(snap, h.SessionID) {
					if !slices.ContainsFunc(found, func(f sessions.Session) bool { return f.ID == s.ID }) {
						found = append(found, s)
					}
				}
			}
		}
	}
	if len(found) == 0 && !resume.IsUUID(arg) {
		// No session has that name: the title Claude Code generated for
		// one that is running or suspended, whole or its start. A past
		// session's transcript is not read for its title.
		active := activeUnnamed(snap)
		titled, err := resume.Generated(w.profiles, func(profile, id string) bool {
			_, ok := active[[2]string{profile, id}]
			return !ok
		})
		if err != nil {
			return sessions.Session{}, err
		}
		var matches []resume.Titled
		for _, t := range matchTitle(titled, arg) {
			// A session two profiles hold a transcript of is one session.
			if s := active[[2]string{t.Profile, t.SessionID}]; !slices.ContainsFunc(found, func(f sessions.Session) bool { return f.ID == s.ID }) {
				found = append(found, s)
				matches = append(matches, resume.Titled{Hit: resume.Hit{Profile: s.Profile, SessionID: s.ID}, Title: t.Title})
			}
		}
		if len(matches) > 1 {
			return sessions.Session{}, ambiguousTitle(arg, matches)
		}
	}
	switch len(found) {
	case 0:
		return sessions.Session{}, fmt.Errorf("no running or suspended session %q (see %s sessions)", arg, toolName)
	case 1:
		return found[0], nil
	}
	var ids []string
	for _, s := range found {
		ids = append(ids, s.ID)
	}
	return sessions.Session{}, fmt.Errorf("%q names several sessions: %s", arg, strings.Join(ids, ", "))
}

func cmdResume(args []string, d Deps) int {
	fs := flag.NewFlagSet("resume", flag.ContinueOnError)
	fs.SetOutput(d.Stderr)
	window := fs.String("window", "", "where to start: here (the default) or new, a new tmux window")
	if code, ok := parseFlags(fs, args); !ok {
		return code
	}
	if fs.NArg() != 1 || fs.Arg(0) == "" {
		return fail(d, usage.Errorf("usage: %s resume [--window here|new] SESSION-UUID|SESSION-NAME|GENERATED-TITLE", toolName))
	}
	if err := validWindow(*window); err != nil {
		return fail(d, err)
	}
	w, err := load(d)
	if err != nil {
		return fail(d, err)
	}
	arg := fs.Arg(0)
	hits, err := resume.Lookup(w.profiles, arg)
	if err != nil {
		return fail(d, err)
	}
	snap := sessions.Scan(w.profiles, d.ProcRoot, d.panes())
	running := func(id string) (sessions.Session, bool) {
		i := slices.IndexFunc(snap.Live, func(s sessions.Session) bool { return s.ID == id })
		if i < 0 {
			return sessions.Session{}, false
		}
		return snap.Live[i], true
	}
	refuse := func(s sessions.Session) int {
		where := "PID " + strconv.Itoa(s.PID)
		if s.Tmux != nil {
			where = "tmux window " + s.Tmux.Session + ":" + s.Tmux.WindowIndex
		}
		return fail(d, fmt.Errorf("session %s is already running (%s): %s goto %s", s.ID, where, toolName, s.ID))
	}
	// A registry entry without a transcript names nothing that can be
	// resumed: what a session that never wrote anything left, or a session
	// that is running and has written nothing yet, which is said to be
	// running rather than not to exist.
	hits = slices.DeleteFunc(hits, func(h resume.Hit) bool { return h.Transcript == "" })
	// A session that another profile holds too is resumed there, not in
	// the profile reserved for Claude Desktop.
	inReserved := func(h resume.Hit) bool {
		p, _ := profile.Find(w.profiles, h.Profile)
		return p.Reserved()
	}
	if slices.ContainsFunc(hits, func(h resume.Hit) bool { return !inReserved(h) }) {
		hits = slices.DeleteFunc(hits, inReserved)
	}
	// A running session the argument names, by the name in its registry or
	// by its PID: one that has written no transcript yet is among them.
	live := findActive(sessions.Snapshot{Live: snap.Live}, arg)
	if len(hits) == 0 && len(live) == 0 && !resume.IsUUID(arg) {
		// No session has that name, past or running: the title Claude
		// Code generated for one, whole or its start.
		titled, err := resume.Generated(w.profiles, listedByName(snap))
		if err != nil {
			return fail(d, err)
		}
		all := matchTitle(titled, arg)
		// Only the same session in another profile stands in for one in
		// the reserved profile: another session with such a title is a
		// second match.
		var matches []resume.Titled
		for _, t := range all {
			if inReserved(t.Hit) && slices.ContainsFunc(all, func(o resume.Titled) bool { return o.SessionID == t.SessionID && !inReserved(o.Hit) }) {
				continue
			}
			matches = append(matches, t)
		}
		if len(matches) > 1 {
			return fail(d, ambiguousTitle(arg, matches))
		}
		for _, t := range matches {
			hits = append(hits, t.Hit)
		}
	}
	switch owners := hitOwners(hits); {
	case len(hits) == 0:
		if len(live) == 1 && live[0].ID != "" {
			return refuse(live[0])
		}
		return fail(d, fmt.Errorf("no session %q in any profile (see %s sessions --state all)", arg, toolName))
	case len(owners) > 1 || len(hits) > 1:
		var where []string
		for _, h := range hits {
			where = append(where, h.SessionID+" in "+h.Profile)
		}
		return fail(d, fmt.Errorf("%q names several sessions (%s): give the session ID, or use %s run --profile P -- --resume ID",
			arg, strings.Join(where, ", "), toolName))
	}
	hit := hits[0]
	if p, _ := profile.Find(w.profiles, hit.Profile); p.Reserved() {
		return fail(d, w.reservedSession(p, hit.SessionID))
	}
	if s, ok := running(hit.SessionID); ok {
		return refuse(s)
	}
	// A session waiting in a placeholder is resumed there, not started a
	// second time.
	if i := slices.IndexFunc(snap.Suspended, func(s sessions.Session) bool { return s.ID == hit.SessionID }); i >= 0 {
		note, err := resumeSuspended(d, snap.Suspended[i])
		if err != nil {
			return fail(d, errors.New(err.Error()))
		}
		fmt.Fprintln(d.Stdout, note)
		return exitOK
	}
	dir := sessions.LaunchDir(sessions.Session{ID: hit.SessionID, Transcript: hit.Transcript})
	if dir == "" {
		warn(d, "the directory session %s was started in is gone; Claude may not find it from here", hit.SessionID)
	}
	return launchClaude(d, launchOpts{profile: hit.Profile, window: *window, dir: dir,
		args: []string{"--resume", hit.SessionID}})
}

// printable is s as one line of plain text. Titles, prompts and paths come
// from the transcript, and may hold anything: escape sequences would be
// obeyed by the terminal.
func printable(s string) string { return term.Line(s) }

// unprintable reports whether r is something a terminal may act on or
// hide rather than draw: a control character, or anything else that is
// neither a printing character nor white space. That takes in every
// format character, so those that turn the direction of the text after
// them (U+202E and the like) and the zero-width ones. It is the rule of
// term.Line, for a writer that keeps the line breaks.
func unprintable(r rune) bool {
	return unicode.IsControl(r) || !unicode.IsPrint(r) && !unicode.IsSpace(r)
}

// plainArgs is args with every string made one line of plain text.
func plainArgs(args []any) []any {
	out := make([]any, len(args))
	for i, a := range args {
		if s, ok := a.(string); ok {
			a = printable(s)
		}
		out[i] = a
	}
	return out
}

// printableWriter writes text to a terminal with each character that
// printable would not let through, but the newline, replaced by "?": a
// session's ID, name and directory, a tmux session's name, a plugin's and
// a skill's name come from files anyone may have written and from tmux,
// and must not reach the terminal as a control sequence, nor turn the
// direction of the text after them. The JSON outputs need none of this:
// JSON escapes them.
type printableWriter struct{ w io.Writer }

func (p printableWriter) Write(b []byte) (int, error) {
	clean := strings.Map(func(r rune) rune {
		if r != '\n' && unprintable(r) {
			return '?'
		}
		return r
	}, string(b))
	if _, err := io.WriteString(p.w, clean); err != nil {
		return 0, err
	}
	return len(b), nil
}

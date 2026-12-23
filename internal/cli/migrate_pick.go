package cli

import (
	"errors"
	"fmt"
	"maps"
	"strings"

	"github.com/mithro/go-claude-profile/internal/menu"
	"github.com/mithro/go-claude-profile/internal/migrate"
	"github.com/mithro/go-claude-profile/internal/resume"
	"github.com/mithro/go-claude-profile/internal/tui"
	"github.com/mithro/go-claude-profile/internal/usage"
)

// migrateChoice is what a migration needs decided. The flags fill in what
// they can; pickMigration's picker asks for the rest.
type migrateChoice struct {
	// name is the command run: migrate, or move or copy, which the command
	// line an error suggests names in place of migrate --move or --copy.
	name       string
	from, to   string
	move, copy bool
	dryRun     bool
	// allowLimited, like asJSON, is kept for the command line an error
	// suggests.
	allowLimited bool
	asJSON       bool // not a choice: kept for the command line an error suggests
	hit          resume.Hit
}

// pickMigration shows migrate's full-screen picker for whatever c leaves
// open: the source profile, one of its sessions, the destination profile,
// and whether to move or copy. Then, unless it is a dry run, the picker
// asks for a go-ahead. Leaving it is errPickerQuit.
//
// Like the profile picker, it is shown only to someone at a terminal
// (pickerTerminal). Anywhere else nothing is asked: what is left open has to
// be given, and that is the caller's mistake.
func pickMigration(d Deps, w *world, c migrateChoice) (migrateChoice, error) {
	// Before the terminal is looked at: without one, the command line the
	// error suggests would repeat this mistake.
	if c.from != "" && c.from == c.to {
		return c, usage.Errorf("--from and --to are both %s: a session is migrated to another profile", c.from)
	}
	tty, why := pickerTerminal(d)
	if tty == nil {
		return c, migrateMustName(w, c, why)
	}
	defer tty.Close()

	lists := map[string][]resume.Session{}
	for _, p := range w.profiles {
		list, err := resume.List(w.profiles, p.Name)
		if err != nil {
			return c, err
		}
		lists[p.Name] = list
	}
	if c.from != "" && len(lists[c.from]) == 0 {
		return c, fmt.Errorf("profile %s has no sessions", c.from)
	}
	// Before the picker is shown: that there is a session it could end
	// with, and a profile to put it in that is not reserved.
	sessionsToTake, somewhere := false, false
	for _, src := range w.profiles {
		if len(lists[src.Name]) == 0 || (c.from != "" && src.Name != c.from) || src.Name == c.to {
			continue
		}
		sessionsToTake = true
		for _, dst := range usableProfiles(w.profiles) {
			somewhere = somewhere || c.to != "" || dst.Name != src.Name
		}
	}
	switch {
	case !sessionsToTake:
		return c, errors.New("no profile has a session to migrate")
	case !somewhere:
		return c, fmt.Errorf("there is no other profile to migrate to (make one with %s new)", toolName)
	}
	// Running in any profile: one can reach another's transcript through a
	// symlink.
	running := map[string]int{}
	for _, p := range w.profiles {
		maps.Copy(running, migrate.RunningSessions(p.Dir, d.ProcRoot))
	}
	profiles := migrateProfiles(w)
	sessions := map[string][]tui.MigrateSession{}
	for name, list := range lists {
		for _, s := range list {
			row := tui.MigrateSession{ID: s.ID, Project: s.Project, ModTime: s.ModTime, Size: humanBytes(s.Size)}
			if pid, ok := running[s.ID]; ok {
				row.State, row.Blocked = "running", fmt.Sprintf("That session is running (PID %d); exit it first.", pid)
			} else if pid, ok := running[migrate.AnySession]; ok {
				row.Blocked = fmt.Sprintf("A running Claude (PID %d) may have that session open: its registry entry cannot be read. Exit it first.", pid)
			}
			sessions[name] = append(sessions[name], row)
		}
	}
	m := tui.NewMigrate(profiles, sessions, c.from, c.to, c.move, c.copy, c.dryRun)
	m.Home, m.Colour, m.Command = w.home, d.Env["NO_COLOR"] == "", c.name

	// What each transcript says about its session is read while the picker
	// is up, every profile at once and each newest first: a row costs the
	// end of its transcript, and a profile can hold a thousand.
	msgs := make(chan any, 64)
	done := make(chan struct{})
	defer close(done)
	for name, list := range lists {
		if c.from != "" && name != c.from {
			continue
		}
		go func() {
			for _, s := range list {
				info := resume.DescribeDeep(s.Transcript)
				msg := tui.MsgDescribed{Profile: name, ID: s.ID, Cwd: info.Cwd, Kind: info.Kind()}
				if msg.Kind != resume.KindNone {
					msg.Label = info.Label()
				}
				select {
				case msgs <- msg:
				case <-done:
					return
				}
			}
		}()
	}
	act, err := tui.RunMigrate(tty, m, msgs)
	if err != nil {
		return c, fmt.Errorf("the session picker: %w", err)
	}
	switch act.Kind {
	case tui.ActQuit:
		return c, errPickerQuit
	case tui.ActMigrate:
		from, chosen, to, move := m.Chosen()
		for _, s := range lists[from] {
			if s.ID == chosen.ID {
				c.from, c.to, c.move, c.copy = from, to, move, !move
				c.hit = resume.Hit{Profile: from, SessionID: s.ID, Transcript: s.Transcript}
				return c, nil
			}
		}
		return c, fmt.Errorf("the session picker: it chose session %q, which profile %s does not have", chosen.ID, from)
	}
	return c, fmt.Errorf("the session picker: unknown picker action %d", act.Kind)
}

// migrateMustName is the usage error of a migrate that names no session
// where its picker cannot open, for the reason why: what else is missing,
// and the command line that gives it all, with what was given filled in.
func migrateMustName(w *world, c migrateChoice, why string) error {
	var with []string
	mode := "--move|--copy"
	switch {
	case c.move:
		mode = "--move"
	case c.copy:
		mode = "--copy"
	default:
		with = append(with, "--move or --copy")
	}
	cmd := toolName + " migrate " + mode
	if c.name == "move" || c.name == "copy" {
		cmd = toolName + " " + c.name
	}
	use := cmd + " --to PROFILE"
	if c.to != "" {
		use = cmd + " --to " + c.to
	} else {
		with = append(with, "--to PROFILE")
	}
	if c.from != "" {
		use += " --from " + c.from
	}
	if c.allowLimited {
		use += " --allow-limited-retention"
	}
	if c.dryRun {
		use += " --dry-run"
	}
	if c.asJSON {
		use += " --json"
	}
	missing := "a session must be named"
	if len(with) > 0 {
		missing += ", with " + strings.Join(with, " and ")
	}
	names := strings.Join(profileNames(usableProfiles(w.profiles)), ", ")
	if names == "" {
		names = "none yet: make one with " + toolName + " new NAME"
	}
	return usage.Errorf("%s: the session picker cannot open (%s). Use %s SESSION-UUID|SESSION-NAME (profiles: %s; sessions: %s sessions --state all)",
		missing, why, use, names, toolName)
}

// migrateProfiles are the profiles as migrate's picker lists them, which
// the screens' move offers too.
func migrateProfiles(w *world) []tui.MigrateProfile {
	var profiles []tui.MigrateProfile
	for _, g := range menu.Build(w.profiles, w.cfg) {
		for _, e := range g.Entries {
			if e.Item.Kind == menu.KindProfile {
				profiles = append(profiles, tui.MigrateProfile{Name: e.Item.Profile, Account: g.Account, Xterm: w.xterm(g.Account), Reserved: e.Reserved})
			}
		}
	}
	return profiles
}

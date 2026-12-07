package cli

import (
	"bufio"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/mithro/go-claude-profile/internal/menu"
	"github.com/mithro/go-claude-profile/internal/migrate"
	"github.com/mithro/go-claude-profile/internal/profile"
	"github.com/mithro/go-claude-profile/internal/resume"
	"github.com/mithro/go-claude-profile/internal/term"
	"github.com/mithro/go-claude-profile/internal/usage"
)

// migrateChoice is what a migration needs decided. The flags fill in what
// they can; pickMigration asks for the rest.
type migrateChoice struct {
	from, to   string
	move, copy bool
	dryRun     bool
	hit        resume.Hit
}

// pickMigration asks on the terminal for whatever c leaves open: the source
// profile, one of its sessions, the destination profile, and whether to move
// or copy. Then, unless it is a dry run, it asks for a go-ahead.
func pickMigration(d Deps, w *world, c migrateChoice) (migrateChoice, error) {
	tty, err := d.OpenTTY()
	if err != nil {
		return c, usage.Errorf("no session given and no terminal to pick one on (usage: %s %s)", toolName, migrateUsage)
	}
	defer tty.Close()
	br, out := bufio.NewReader(tty), d.Stderr

	sessions := map[string][]resume.Session{}
	for _, p := range w.profiles {
		if sessions[p.Name], err = resume.List(w.profiles, p.Name); err != nil {
			return c, err
		}
	}
	count := func(name string) string {
		if n := len(sessions[name]); n != 1 {
			return fmt.Sprintf("  (%d sessions)", n)
		}
		return "  (1 session)"
	}
	groups := menu.Build(w.profiles, w.cfg)

	if c.from == "" {
		item, err := menu.Choose(menu.OnlyProfiles(groups, "", true, count), br, out, "Migrate a session from which profile?")
		if err != nil {
			return c, err
		}
		c.from = item.Profile
	}
	list := sessions[c.from]
	if len(list) == 0 {
		return c, fmt.Errorf("profile %s has no sessions", c.from)
	}
	src, _ := profile.Find(w.profiles, c.from)
	// In any profile: one can reach another's transcript through a symlink.
	running := migrate.RunningSessions(src.Dir, d.ProcRoot)
	for _, p := range w.profiles {
		for id, pid := range migrate.RunningSessions(p.Dir, d.ProcRoot) {
			running[id] = pid
		}
	}
	// A row's line needs the end of its transcript read, so it is made when
	// first shown: a page costs a page's reads, a filter all of them.
	lines := make([]string, len(list))
	i, err := menu.List{
		Heading: fmt.Sprintf("Sessions in %s, newest first", c.from),
		Count:   len(list),
		Label: func(i int) string {
			if lines[i] == "" {
				lines[i] = sessionLine(list[i], resume.DescribeDeep(list[i].Transcript), w.home, running[list[i].ID])
			}
			return lines[i]
		},
		Disabled: func(i int) string {
			if pid, ok := running[list[i].ID]; ok {
				return fmt.Sprintf("That session is running (PID %d); exit it first.", pid)
			}
			if pid, ok := running[migrate.AnySession]; ok {
				return fmt.Sprintf("A running Claude (PID %d) may have that session open: its registry entry cannot be read. Exit it first.", pid)
			}
			return ""
		},
	}.Choose(br, out)
	if err != nil {
		return c, err
	}
	s := list[i]
	c.hit = resume.Hit{Profile: c.from, SessionID: s.ID, Transcript: s.Transcript}

	if c.to == "" {
		others := menu.OnlyProfiles(groups, c.from, false, count)
		if len(others) == 0 {
			return c, fmt.Errorf("there is no other profile to migrate to (make one with %s new)", toolName)
		}
		item, err := menu.Choose(others, br, out, "Migrate it to which profile?")
		if err != nil {
			return c, err
		}
		c.to = item.Profile
	}
	for !c.move && !c.copy {
		ans, err := menu.Prompt(br, out, "Move it there (m), or copy it as a fork and keep the original (c)? ")
		if err != nil {
			return c, err
		}
		switch strings.ToLower(ans) {
		case "m", "move":
			c.move = true
		case "c", "copy":
			c.copy = true
		case "q":
			return c, menu.ErrCancelled
		}
	}
	if c.dryRun {
		return c, nil
	}
	verb := "Move"
	if c.copy {
		verb = "Copy"
	}
	fmt.Fprintf(out, "%s session %s\n  %s\n  from %s to %s\n", verb, s.ID, strings.TrimSpace(lines[i]), c.from, c.to)
	ans, err := menu.Prompt(br, out, "Proceed? [y/N] ")
	if err != nil {
		return c, err
	}
	if a := strings.ToLower(ans); a != "y" && a != "yes" {
		return c, menu.ErrCancelled
	}
	return c, nil
}

// sessionLine is a session's row in the picker: when it was last written,
// where it worked, what it is called, how big its transcript is, and that it
// is running if pid is not 0.
func sessionLine(s resume.Session, info resume.Info, home string, pid int) string {
	where := info.Cwd
	if where == "" {
		where = s.Project // the directory's path with every separator a dash
	} else if rest, ok := strings.CutPrefix(where, home+"/"); ok {
		where = "~/" + rest
	}
	line := fmt.Sprintf("%s  %-30s  %-44s  %9s", s.ModTime.Local().Format("2006-01-02 15:04"),
		clipStart(printable(where), 30), clipEnd(printable(info.Label()), 44), humanBytes(s.Size))
	if pid != 0 {
		line += fmt.Sprintf("  running (PID %d)", pid)
	}
	return line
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

// clipEnd shortens s to n characters, marking what was cut from its end.
func clipEnd(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n-1]) + "…"
}

// clipStart shortens s to n characters, keeping its end: a path's last
// directories say more than its first.
func clipStart(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return "…" + string(r[len(r)-n+1:])
}

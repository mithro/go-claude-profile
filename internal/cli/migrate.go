package cli

import (
	"flag"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/mithro/go-claude-profile/internal/migrate"
	"github.com/mithro/go-claude-profile/internal/profile"
	"github.com/mithro/go-claude-profile/internal/resume"
	"github.com/mithro/go-claude-profile/internal/usage"
)

const migrateUsage = "migrate (--move | --copy) --to PROFILE [--from PROFILE] [--dry-run] [--json] SESSION-UUID|SESSION-NAME"

func init() {
	register(command{"migrate", "move or fork a session to another profile: migrate (--move | --copy) --to P [--from P] UUID|NAME", cmdMigrate})
}

type migratePath struct {
	From string `json:"from"`
	To   string `json:"to"`
}

type migrateResult struct {
	Action          string        `json:"action"` // move or copy
	DryRun          bool          `json:"dry_run"`
	From            string        `json:"from"`
	To              string        `json:"to"`
	SourceSessionID string        `json:"source_session_id"`
	SessionID       string        `json:"session_id"` // at the destination
	Transcript      string        `json:"transcript"` // at the destination
	Paths           []migratePath `json:"paths"`
}

func cmdMigrate(args []string, d Deps) int {
	fs := flag.NewFlagSet("migrate", flag.ContinueOnError)
	fs.SetOutput(d.Stderr)
	move := fs.Bool("move", false, "move the session: it keeps its ID and leaves the source profile")
	cp := fs.Bool("copy", false, "fork the session: the destination gets a copy with a new ID")
	to := fs.String("to", "", "the profile to migrate to")
	from := fs.String("from", "", "the profile to migrate from, when several have the session")
	dryRun := fs.Bool("dry-run", false, "print what would be transferred and change nothing")
	asJSON := fs.Bool("json", false, "print JSON")
	if code, ok := parseFlags(fs, args); !ok {
		return code
	}
	switch {
	case *move == *cp:
		return fail(d, usage.Errorf("give --move or --copy (usage: %s %s)", toolName, migrateUsage))
	case *to == "":
		return fail(d, usage.Errorf("--to PROFILE is required (usage: %s %s)", toolName, migrateUsage))
	case fs.NArg() != 1:
		return fail(d, usage.Errorf("usage: %s %s", toolName, migrateUsage))
	}
	w, err := load(d)
	if err != nil {
		return fail(d, err)
	}
	dst, ok := profile.Find(w.profiles, *to)
	if !ok {
		return fail(d, usage.Errorf("no profile named %q (see %s list)", *to, toolName))
	}
	if _, ok := profile.Find(w.profiles, *from); *from != "" && !ok {
		return fail(d, usage.Errorf("no profile named %q (see %s list)", *from, toolName))
	}
	hit, err := migrateSource(w, fs.Arg(0), *from)
	if err != nil {
		return fail(d, err)
	}
	src, _ := profile.Find(w.profiles, hit.Profile)
	if src.Name == dst.Name {
		return fail(d, usage.Errorf("session %s is already in profile %s", hit.SessionID, dst.Name))
	}
	if pid, running := migrate.Running(src.Dir, d.ProcRoot, hit.SessionID); running {
		return fail(d, fmt.Errorf("session %s is running (PID %d) in profile %s; exit it first", hit.SessionID, pid, src.Name))
	}
	// The transcript's path is symlink-resolved; resolve the profile's
	// directory too, so every source path is reported the same way.
	srcDir := src.Dir
	if r, err := filepath.EvalSymlinks(srcDir); err == nil {
		srcDir = r
	}
	req := migrate.Request{SrcDir: srcDir, DstDir: dst.Dir, SessionID: hit.SessionID, Transcript: hit.Transcript}
	res := migrateResult{Action: "move", DryRun: *dryRun, From: src.Name, To: dst.Name, SourceSessionID: hit.SessionID}
	if *cp {
		res.Action = "copy"
		if req.NewID, err = migrate.NewID(); err != nil {
			return fail(d, err)
		}
	}
	plan, err := migrate.New(req)
	if err != nil {
		return fail(d, err)
	}
	res.SessionID, res.Transcript = plan.TargetID(), plan.Transcript()
	for _, it := range plan.Items {
		res.Paths = append(res.Paths, migratePath{it.Src, it.Dst})
	}
	if dst.Account == "" {
		warn(d, "profile %s is not logged in", dst.Name)
	}
	if !strings.EqualFold(src.Account, dst.Account) && migrate.Restricted(hit.Transcript) {
		warn(d, "session %s started in an organisation with limited retention; Claude Code may refuse to resume it on %s's sign-in", hit.SessionID, dst.Name)
	}
	if !*dryRun {
		if err := plan.Apply(); err != nil {
			return fail(d, fmt.Errorf("nothing was migrated: %w", err))
		}
		if *move {
			if err := plan.RemoveSource(); err != nil {
				return fail(d, fmt.Errorf("session %s is now in profile %s, but not all of it could be removed from %s: %w", hit.SessionID, dst.Name, src.Name, err))
			}
		}
	}
	if *asJSON {
		return writeJSON(d, res)
	}
	verb := map[string]string{"move": "moved", "copy": "copied"}[res.Action]
	if *dryRun {
		verb = "would " + res.Action
	}
	as := ""
	if res.SessionID != res.SourceSessionID {
		as = " as " + res.SessionID
	}
	fmt.Fprintf(d.Stdout, "%s session %s from %s to %s%s\n", verb, res.SourceSessionID, res.From, res.To, as)
	if *dryRun {
		for _, p := range res.Paths {
			fmt.Fprintf(d.Stdout, "  %s -> %s\n", p.From, p.To)
		}
		return exitOK
	}
	fmt.Fprintf(d.Stdout, "resume it with: %s run -- --resume %s\n", toolName, res.SessionID)
	return exitOK
}

// migrateSource finds the one session value names, in profile from when that
// is given, with its transcript.
func migrateSource(w *world, value, from string) (resume.Hit, error) {
	hits, err := resume.Lookup(w.profiles, value)
	if err != nil {
		return resume.Hit{}, err
	}
	// A name found only in the registry of running sessions has no
	// transcript yet: look it up again by its ID.
	found := map[[2]string]resume.Hit{}
	for _, h := range hits {
		if h.Transcript == "" {
			byID, err := resume.Lookup(w.profiles, h.SessionID)
			if err != nil {
				return resume.Hit{}, err
			}
			for _, b := range byID {
				found[[2]string{b.Profile, b.SessionID}] = b
			}
			continue
		}
		found[[2]string{h.Profile, h.SessionID}] = h
	}
	var matches []resume.Hit
	var where []string
	for _, h := range found {
		if from == "" || h.Profile == from {
			matches = append(matches, h)
			where = append(where, h.SessionID+" in "+h.Profile)
		}
	}
	in := "any profile"
	if from != "" {
		in = "profile " + from
	}
	switch len(matches) {
	case 0:
		return resume.Hit{}, fmt.Errorf("no session %q in %s", value, in)
	case 1:
		return matches[0], nil
	}
	slices.Sort(where)
	return resume.Hit{}, usage.Errorf("%q names several sessions (%s); give its UUID, and --from for the profile", value, strings.Join(where, ", "))
}

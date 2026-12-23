package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/mithro/go-claude-profile/internal/launch"
	"github.com/mithro/go-claude-profile/internal/migrate"
	"github.com/mithro/go-claude-profile/internal/profile"
	"github.com/mithro/go-claude-profile/internal/resume"
	"github.com/mithro/go-claude-profile/internal/usage"
)

// migrateArgs is what migrate, move and copy take after their own name and
// migrate's --move or --copy.
const migrateArgs = "[--to PROFILE] [--from PROFILE] [--allow-limited-retention] [--dry-run] [--json] [SESSION-UUID|SESSION-NAME]"

func init() {
	register(command{"migrate", "move or fork a session to another profile: migrate [--move | --copy] [--to P] [--from P] [--allow-limited-retention] [UUID|NAME]", cmdMigrate})
	register(command{"move", "move a session to another profile, where it keeps its ID: move [--to P] [--from P] [--allow-limited-retention] [UUID|NAME]", cmdMove})
	register(command{"copy", "fork a session into another profile, where the copy has a new ID: copy [--to P] [--from P] [--allow-limited-retention] [UUID|NAME]", cmdCopy})
}

func cmdMigrate(args []string, d Deps) int { return runMigrate("migrate", args, d) }
func cmdMove(args []string, d Deps) int    { return runMigrate("move", args, d) }
func cmdCopy(args []string, d Deps) int    { return runMigrate("copy", args, d) }

// migrateUsage is the usage of the command name: migrate, or move or copy,
// which are migrate with its --move or --copy given and not taking either.
func migrateUsage(name string) string {
	if name == "migrate" {
		return "migrate [--move | --copy] " + migrateArgs
	}
	return name + " " + migrateArgs
}

// verifyPlan is where a migration's copy is checked; tests put what can
// happen during that check in its place.
var verifyPlan = (*migrate.Plan).Verify

// removeSource is where a move's source is removed; tests put what can go
// wrong there in its place.
var removeSource = (*migrate.Plan).RemoveSource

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
	// Owner is what is done about the account the session belongs to.
	Owner migrate.OwnerState `json:"owner"`
	// Retention is what is known of the destination's organisation.
	Retention migrate.Retention `json:"retention"`
	// Verified counts what was read back and found equal to the source,
	// before a move removed it. Absent from a dry run.
	Verified *migrate.Verified `json:"verified,omitempty"`
}

// runMigrate is migrate under its name: as move or copy, the action is
// given, and --move and --copy are not flags.
func runMigrate(name string, args []string, d Deps) int {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(d.Stderr)
	move, cp := new(bool), new(bool)
	switch name {
	case "move":
		*move = true
	case "copy":
		*cp = true
	default:
		fs.BoolVar(move, "move", false, "move the session: it keeps its ID and leaves the source profile")
		fs.BoolVar(cp, "copy", false, "fork the session: the destination gets a copy with a new ID")
	}
	to := fs.String("to", "", "the profile to migrate to")
	from := fs.String("from", "", "the profile to migrate from, when several have the session")
	allowLimited := fs.Bool("allow-limited-retention", false, "migrate to an organisation with limited retention, from which the session may not be able to come back")
	dryRun := fs.Bool("dry-run", false, "print what would be transferred and change nothing")
	asJSON := fs.Bool("json", false, "print JSON")
	if code, ok := parseFlags(fs, args); !ok {
		return code
	}
	// With no session named, the session, and whatever else was not given,
	// is chosen in migrate's full-screen picker; where that cannot open, it
	// is a usage error that says what to give.
	pick := fs.NArg() == 0
	switch {
	case fs.NArg() > 1:
		return fail(d, usage.Errorf("usage: %s %s", toolName, migrateUsage(name)))
	case *move && *cp, !pick && !*move && !*cp:
		return fail(d, usage.Errorf("give --move or --copy (usage: %s %s)", toolName, migrateUsage(name)))
	case !pick && *to == "":
		return fail(d, usage.Errorf("--to PROFILE is required (usage: %s %s)", toolName, migrateUsage(name)))
	}
	w, err := load(d)
	if err != nil {
		return fail(d, err)
	}
	// Either spelling of an address names the profile; it is known by its
	// name on disk from here on.
	for _, given := range []*string{to, from} {
		if *given == "" {
			continue
		}
		p, err := w.lookup(*given)
		if err != nil {
			return fail(d, err)
		}
		*given = p.Name
	}
	// A session may be moved or copied out of the profile reserved for
	// Claude Desktop, never into it.
	if p, _ := profile.Find(w.profiles, *to); *to != "" && p.Reserved() {
		return fail(d, w.reserved(p, "puts no session"))
	}
	var hit resume.Hit
	if pick {
		choice, err := pickMigration(d, w, migrateChoice{name: name, from: *from, to: *to, move: *move, copy: *cp, dryRun: *dryRun, asJSON: *asJSON, allowLimited: *allowLimited})
		if errors.Is(err, errPickerQuit) {
			return exitFail // said by the status alone, as leaving the profile picker is
		}
		if err != nil {
			return fail(d, err)
		}
		hit, *to, *move, *cp = choice.hit, choice.to, choice.move, choice.copy
	} else if hit, err = migrateSource(w, fs.Arg(0), *from); err != nil {
		return fail(d, err)
	}
	dst, _ := profile.Find(w.profiles, *to)
	src, _ := profile.Find(w.profiles, hit.Profile)
	if src.Name == dst.Name {
		return fail(d, usage.Errorf("session %s is already in profile %s", hit.SessionID, dst.Name))
	}
	if pid, in, running := runningAnywhere(d, w, hit.SessionID); running {
		return fail(d, fmt.Errorf("session %s is running (PID %d) in profile %s; exit it first", hit.SessionID, pid, in))
	}
	req := migrateRequest(w, src, dst, hit)
	req.AllowLimitedRetention = *allowLimited
	res := migrateResult{Action: "move", DryRun: *dryRun, From: src.Name, To: dst.Name, SourceSessionID: hit.SessionID}
	if *cp {
		res.Action = "copy"
		if req.NewID, err = migrate.NewID(); err != nil {
			return fail(d, err)
		}
	}
	plan, err := migrate.New(req)
	if why, sign := limitedRetention(dst, err); why != "" {
		return fail(d, fmt.Errorf("%s (%s says so); nothing was migrated. Give --allow-limited-retention to do it all the same", why, sign))
	} else if err != nil {
		return fail(d, err)
	}
	res.SessionID, res.Transcript, res.Owner, res.Retention = plan.TargetID(), plan.Transcript(), plan.Owner, plan.Retention
	for _, it := range plan.Items {
		res.Paths = append(res.Paths, migratePath{it.Src, it.Dst})
	}
	if !loggedIn(d, w, dst) {
		warn(d, "profile %s is not logged in, so Claude Code cannot resume the session there yet (log it in with: CLAUDE_CONFIG_DIR=%s claude auth login)", dst.Name, dst.Dir)
	}
	if plan.Owner == migrate.OwnerRestricted {
		warn(d, "session %s started in an organisation with limited retention; Claude Code may refuse to resume it on %s's sign-in", hit.SessionID, dst.Name)
	}
	if what, why := unknownRetention(dst, plan); what != "" {
		warn(d, "%s: %s", what, why)
	}
	if !*dryRun {
		v, err := applyMigration(d, w, plan, src, dst, *move)
		if err != nil {
			return fail(d, err)
		}
		res.Verified = &v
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
		if *dryRun {
			as += " (an example: the copy gets a new random ID each time)"
		}
	}
	fmt.Fprintf(d.Stdout, "%s session %s from %s to %s%s\n", verb, res.SourceSessionID, res.From, res.To, as)
	if line := ownerLine(plan.Owner, dst.Name, *dryRun); line != "" {
		fmt.Fprintln(d.Stdout, "owner: "+line)
	}
	if *dryRun {
		for _, p := range res.Paths {
			fmt.Fprintf(d.Stdout, "  %s -> %s\n", p.From, p.To)
		}
		return exitOK
	}
	but := ""
	if plan.Owner == migrate.OwnerChanged {
		but = " but for the owner record"
	}
	fmt.Fprintf(d.Stdout, "verified: %d files, %s, identical to the source%s\n", res.Verified.Files, humanBytes(res.Verified.Bytes), but)
	fmt.Fprintf(d.Stdout, "resume it with: %s run -- --resume %s\n", toolName, res.SessionID)
	return exitOK
}

// ownerLine says what a migration into profile to does, or with would set
// would do, about the account the session belongs to; "" when there is
// nothing to say: it is that profile's account's already, or no one's.
func ownerLine(state migrate.OwnerState, to string, would bool) string {
	switch state {
	case migrate.OwnerChanged:
		if would {
			return "would become profile " + to + "'s account"
		}
		return "now profile " + to + "'s account"
	case migrate.OwnerUnknown:
		return "left as it is: profile " + to + " names no account to give the session to"
	case migrate.OwnerRestricted:
		return "left as it is: the session is restricted to its organisation"
	}
	return ""
}

// limitedRetention says why err, migrate.New's, is its refusal of profile
// dst for its organisation's limited retention, and the file that says it
// is limited; "" for any other error.
func limitedRetention(dst profile.Profile, err error) (why, sign string) {
	var refused *migrate.LimitedRetentionError
	if !errors.As(err, &refused) {
		return "", ""
	}
	return fmt.Sprintf("profile %s is used with an organisation that has limited retention: a session resumed there may not be able to come back", dst.Name), refused.Sign
}

// unknownRetention says that plan cannot tell whether profile dst's
// organisation has limited retention, and why: the command's warning, and the
// screens' reason to refuse. "" when it can, and when there is nothing to
// go by at all, neither a policy nor the kind of login: the README says so.
func unknownRetention(dst profile.Profile, plan *migrate.Plan) (what, why string) {
	if plan.Retention != migrate.RetentionUnknown || !plan.PolicyUnused && plan.LoginType == "" {
		return "", ""
	}
	why = "Claude Code has not saved the organisation's policy in the profile"
	if plan.PolicyUnused {
		why = "the policy that Claude Code saved there (" + filepath.Join(dst.Dir, "policy-limits.json") + ") cannot be read, or is not known to be that organisation's"
	}
	return fmt.Sprintf("cannot tell whether profile %s's organisation has limited retention, from which a session may not be able to come back", dst.Name), why
}

// migrateRequest is the request to migrate the session hit from profile src
// to dst.
func migrateRequest(w *world, src, dst profile.Profile, hit resume.Hit) migrate.Request {
	// The transcript's path is symlink-resolved; resolve the profile's
	// directory too, so every source path is reported the same way.
	srcDir := src.Dir
	if r, err := filepath.EvalSymlinks(srcDir); err == nil {
		srcDir = r
	}
	account, organization, kind := profile.ReadAccountIDs(dst.GlobalJSON(w.home))
	return migrate.Request{SrcDir: srcDir, DstDir: dst.Dir, SessionID: hit.SessionID, Transcript: hit.Transcript,
		Login: migrate.Owner{Account: account, Organization: organization}, LoginType: kind,
		// A destination profile may hold links into Claude Desktop's.
		KeepOut: func(path string) bool { return profile.InsideDesktop(w.home, path) }}
}

// migrateError is applyMigration's error, which says what is true of the
// two profiles now. With neither flag the source is untouched and the
// destination as it was: nothing moved.
type migrateError struct {
	err error
	// copyLeft: the source is untouched, but the copy could not all be
	// taken out of the destination again.
	copyLeft bool
	// moved: the session is in the destination, and not all of it could
	// be removed from the source.
	moved bool
	// left are the source's paths still there when moved.
	left []string
}

func (e *migrateError) Error() string { return e.err.Error() }
func (e *migrateError) Unwrap() error { return e.err }

// applyMigration is migrate's work once plan is made, for the command and
// the screens' move alike: the copy (Apply), checked against the source
// (Verify), and for a move, once it is again found not running, the
// source removed. Any failure before the source is removed takes the copy
// away again, so that the session is never left in two profiles under one
// ID. The error is a *migrateError.
func applyMigration(d Deps, w *world, plan *migrate.Plan, src, dst profile.Profile, move bool) (migrate.Verified, error) {
	id := plan.SessionID
	if err := plan.Apply(); err != nil {
		return migrate.Verified{}, &migrateError{err: fmt.Errorf("nothing was migrated, and profile %s is as it was: %w", src.Name, err)}
	}
	left := false
	undone := func() string {
		if err := plan.Undo(); err != nil {
			left = true
			return fmt.Sprintf("the copy in profile %s could not be removed again (%v)", dst.Name, err)
		}
		return fmt.Sprintf("the copy in profile %s was removed again", dst.Name)
	}
	v, err := verifyPlan(plan)
	if err != nil {
		err = fmt.Errorf("session %s is still in profile %s, untouched: its copy did not check out, and %s: %w", id, src.Name, undone(), err)
		return v, &migrateError{err: err, copyLeft: left}
	}
	if !move {
		return v, nil
	}
	// Again, now that the copying is over: it can take a while.
	if pid, in, running := runningAnywhere(d, w, id); running {
		err := fmt.Errorf("session %s is still in profile %s, untouched: it was started (PID %d, in profile %s) while it was being copied, and %s", id, src.Name, pid, in, undone())
		return v, &migrateError{err: err, copyLeft: left}
	}
	if err := removeSource(plan); errors.Is(err, migrate.ErrSourceChanged) {
		err = fmt.Errorf("session %s is still in profile %s, untouched: %w; %s", id, src.Name, err, undone())
		return v, &migrateError{err: err, copyLeft: left}
	} else if err != nil {
		// Left is anything not known to be gone: a path that cannot be
		// looked at may still be there.
		var left []string
		for _, it := range plan.Items {
			if _, lerr := os.Lstat(it.Src); !errors.Is(lerr, fs.ErrNotExist) {
				left = append(left, it.Src)
			}
		}
		return v, &migrateError{err: fmt.Errorf("session %s is now in profile %s, but not all of it could be removed from %s: %w", id, dst.Name, src.Name, err), moved: true, left: left}
	}
	return v, nil
}

// runningAnywhere reports whether a live Claude has session id open, its PID,
// and the profile it registered in. That is any profile, not only the one
// that holds the session: a profile can reach another's transcript through a
// symlink.
func runningAnywhere(d Deps, w *world, id string) (pid int, in string, running bool) {
	for _, p := range w.profiles {
		if pid, ok := migrate.Running(p.Dir, d.ProcRoot, id); ok {
			return pid, p.Name, true
		}
	}
	return 0, "", false
}

// authStatusTimeout is how long claude auth status gets to answer.
var authStatusTimeout = 15 * time.Second

// loggedIn reports whether Claude Code can use profile p's login. The
// account named in .claude.json outlives a login that has expired, so Claude
// Code itself is asked (claude auth status); when it gives no answer, the
// account's presence is all there is to go by.
func loggedIn(d Deps, w *world, p profile.Profile) bool {
	if p.Account == "" {
		return false
	}
	claude, err := launch.ResolveClaude(w.cfg.ClaudePath, d.Env["PATH"], w.home, d.Self)
	if err != nil {
		return true
	}
	// p is a destination, so never the default profile, which alone is
	// used with the variable unset.
	env := maps.Clone(d.Env)
	env["CLAUDE_CONFIG_DIR"] = p.Dir
	// It exits 1 when not logged in, having printed the same JSON. A Claude
	// that does not answer is no answer: this is only for a warning.
	answer := make(chan []byte, 1)
	go func() {
		var out bytes.Buffer
		d.Run([]string{claude, "auth", "status"}, launch.EnvList(env), nil, &out, io.Discard)
		answer <- out.Bytes()
	}()
	var out bytes.Buffer
	select {
	case data := <-answer:
		out.Write(data)
	case <-time.After(authStatusTimeout):
		return true
	}
	var st struct {
		LoggedIn *bool `json:"loggedIn"`
	}
	if json.Unmarshal(out.Bytes(), &st) != nil || st.LoggedIn == nil {
		return true
	}
	return *st.LoggedIn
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

// humanBytes writes a size the way people read one.
func humanBytes(n int64) string {
	units := []string{"B", "KiB", "MiB", "GiB", "TiB"}
	f, u := float64(n), 0
	for f >= 1024 && u < len(units)-1 {
		f, u = f/1024, u+1
	}
	if u == 0 {
		return fmt.Sprintf("%d B", n)
	}
	return fmt.Sprintf("%.1f %s", f, units[u])
}

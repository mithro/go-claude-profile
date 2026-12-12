// Package migrate carries a Claude Code session from one profile (config
// directory) to another: as a move that keeps its session ID, or as a fork
// with a new one.
//
// A session is its transcript and the files Claude Code keeps beside it,
// named after the session ID. Everything is copied before anything is
// removed, and nothing at the destination is overwritten. The copy is the
// source's to the byte, but for a fork's ID and the record of a new owner.
package migrate

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
)

var uuidRE = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// Request names a session and where it goes.
type Request struct {
	SrcDir, DstDir string // the profiles' config directories
	SessionID      string
	Transcript     string // the session's transcript, <project dir>/<SessionID>.jsonl
	NewID          string // the fork's session ID; "" keeps SessionID
	// Login is the account the destination profile is logged in as: the
	// session's owner there. Zero when it names none.
	Login Owner
	// LoginType is Claude Code's name for the kind of organisation that
	// Login is in, such as claude_max; "" when it is not known.
	LoginType string
	// AllowLimitedRetention lets the session go to an organisation with
	// limited retention, which is refused otherwise.
	AllowLimitedRetention bool
	// KeepOut, if set, reports whether a path is somewhere nothing may be
	// written (the profile reserved for Claude Desktop). A destination
	// that leads there through a link is refused.
	KeepOut func(path string) bool
}

// Item is one file or directory of the session.
type Item struct {
	Src, Dst string
	// raw is set for what the user's own files are kept in (uploads, file
	// history): a fork copies those byte for byte.
	raw bool
}

// Plan is what a migration transfers.
type Plan struct {
	Request
	Items []Item // the transcript first
	// Owner is what is done about the account the session belongs to.
	Owner OwnerState
	// Retention is what is known of the destination's organisation.
	Retention Retention
	// PolicyUnused: the destination has an organisation policy saved that
	// could not be used to tell.
	PolicyUnused bool
	owner        []byte // the record added to the destination's transcript, if any
	history      []byte // prompt-history lines for the destination's history.jsonl
	// created is every path Apply made at the destination, in the order made;
	// made is each as Apply left it.
	created []string
	made    map[string]stamp
	// verifyFailed is set while the last Verify found a difference.
	verifyFailed bool
	// verified is each source path Verify read, as it was then.
	verified map[string]stamp
}

// stamp is what tells that a file has been written since it was read.
type stamp struct {
	size  int64
	mtime time.Time
}

func stampOf(fi fs.FileInfo) stamp {
	if fi.IsDir() {
		return stamp{0, fi.ModTime()}
	}
	return stamp{fi.Size(), fi.ModTime()}
}

// TargetID is the session's ID at the destination.
func (p *Plan) TargetID() string {
	if p.NewID != "" {
		return p.NewID
	}
	return p.SessionID
}

// Transcript is the transcript's path at the destination.
func (p *Plan) Transcript() string { return p.Items[0].Dst }

// New lists what session r has in its profile and checks that the
// destination has none of it. It writes nothing.
func New(r Request) (*Plan, error) {
	switch {
	case !uuidRE.MatchString(r.SessionID):
		return nil, fmt.Errorf("%q is not a session ID", r.SessionID)
	case r.NewID != "" && !uuidRE.MatchString(r.NewID):
		return nil, fmt.Errorf("%q is not a session ID", r.NewID)
	case r.NewID == r.SessionID:
		return nil, fmt.Errorf("the fork needs a session ID other than %s", r.SessionID)
	case filepath.Base(r.Transcript) != r.SessionID+".jsonl":
		return nil, fmt.Errorf("%s is not the transcript of session %s", r.Transcript, r.SessionID)
	}
	if fi, err := os.Stat(r.Transcript); err != nil {
		return nil, err
	} else if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", r.Transcript)
	}
	p := &Plan{Request: r}
	id, target := r.SessionID, p.TargetID()

	srcProject := filepath.Dir(r.Transcript)
	dstProject := filepath.Join(r.DstDir, "projects", filepath.Base(srcProject))
	if err := p.staysOut(dstProject); err != nil {
		return nil, err
	}
	projects, err := names(filepath.Join(r.DstDir, "projects"), func(string) bool { return true })
	if err != nil {
		return nil, err
	}
	for _, name := range projects {
		other := filepath.Join(r.DstDir, "projects", name, target+".jsonl")
		if _, err := os.Lstat(other); err == nil {
			return nil, fmt.Errorf("session %s is already in the destination: %s", target, other)
		}
	}
	add := func(srcParent, dstParent, name string, raw bool) {
		src := filepath.Join(srcParent, name)
		if _, err := os.Lstat(src); err == nil {
			p.Items = append(p.Items, Item{src, filepath.Join(dstParent, strings.ReplaceAll(name, id, target)), raw})
		}
	}
	add(srcProject, dstProject, id+".jsonl", false)
	add(srcProject, dstProject, id, false)
	// Older Claude Code versions kept subagent transcripts in the project
	// directory, named after the agent only.
	agents, err := names(srcProject, func(n string) bool { return strings.HasPrefix(n, "agent-") && strings.HasSuffix(n, ".jsonl") })
	if err != nil {
		return nil, err
	}
	for _, a := range agents {
		if firstLineNames(filepath.Join(srcProject, a), id) {
			add(srcProject, dstProject, a, false)
		}
	}
	for _, sub := range []string{"file-history", "session-env", "uploads", "tasks"} {
		add(filepath.Join(r.SrcDir, sub), filepath.Join(r.DstDir, sub), id, sub == "file-history" || sub == "uploads")
	}
	todos, err := names(filepath.Join(r.SrcDir, "todos"), func(n string) bool { return strings.HasPrefix(n, id+"-agent-") && strings.HasSuffix(n, ".json") })
	if err != nil {
		return nil, err
	}
	for _, td := range todos {
		add(filepath.Join(r.SrcDir, "todos"), filepath.Join(r.DstDir, "todos"), td, false)
	}
	add(filepath.Join(r.SrcDir, "debug"), filepath.Join(r.DstDir, "debug"), id+".txt", false)
	add(r.SrcDir, r.DstDir, "security_warnings_state_"+id+".json", false)

	for _, it := range p.Items {
		if err := p.staysOut(filepath.Dir(it.Dst)); err != nil {
			return nil, err
		}
		if err := sameDir(filepath.Dir(it.Src), filepath.Dir(it.Dst)); err != nil {
			return nil, err
		}
		if _, err := os.Lstat(it.Dst); err == nil {
			return nil, fmt.Errorf("%s already exists", it.Dst)
		} else if !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
	}
	// Before anything is copied, and for a dry run too: Apply checks again.
	if err := p.staysOut(filepath.Join(r.DstDir, "history.jsonl")); err != nil {
		return nil, err
	}
	if p.history, err = historyLines(filepath.Join(r.SrcDir, "history.jsonl"), id, target); err != nil {
		return nil, err
	}
	// A session that comes back to a profile it once left finds its lines
	// still there (a move leaves them behind): they are not added again.
	if id == target && len(p.history) > 0 {
		have, err := lineSet(filepath.Join(r.DstDir, "history.jsonl"))
		if err != nil {
			return nil, err
		}
		var keep []byte
		for _, line := range bytes.SplitAfter(p.history, []byte{'\n'}) {
			if !have[string(bytes.TrimSuffix(line, []byte{'\n'}))] {
				keep = append(keep, line...)
			}
		}
		p.history = keep
	}
	if err := p.planRetention(); err != nil {
		return nil, err
	}
	if err := p.planOwner(); err != nil {
		return nil, err
	}
	return p, nil
}

// names lists the entries of dir that keep wants, sorted; none if dir does
// not exist. (Not filepath.Glob: a profile's path may hold its special
// characters.)
func names(dir string, keep func(name string) bool) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range entries {
		if keep(e.Name()) {
			out = append(out, e.Name())
		}
	}
	return out, nil
}

// lineSet is the lines of the file at path; empty if it does not exist.
func lineSet(path string) (map[string]bool, error) {
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	set := map[string]bool{}
	for _, line := range bytes.Split(data, []byte{'\n'}) {
		set[string(line)] = true
	}
	return set, nil
}

// sameDir refuses a destination directory that is the source's own, reached
// another way: both profiles may link a project directory to one shared
// place outside either.
func sameDir(src, dst string) error {
	s, err := os.Stat(src)
	if err != nil {
		return err
	}
	if d, err := os.Stat(dst); err == nil && os.SameFile(s, d) {
		return fmt.Errorf("%s and %s are the same directory: the session would not leave it", dst, src)
	}
	return nil
}

// staysOut refuses a destination directory that is really inside the source
// profile: a profile can hold symlinks into another (Claude Code's project
// directories are sometimes shared that way), and what was copied "to the
// destination" through one would land beside the original.
func (p *Plan) staysOut(dir string) error {
	src, err := filepath.EvalSymlinks(p.SrcDir)
	if err != nil {
		return err
	}
	// The part of dir that exists already; the rest will be made as plain
	// directories.
	at := dir
	for {
		if _, err := os.Lstat(at); err == nil {
			break
		}
		parent := filepath.Dir(at)
		if parent == at {
			return nil
		}
		at = parent
	}
	real, err := filepath.EvalSymlinks(at)
	if err != nil {
		return err
	}
	if rel, err := filepath.Rel(src, real); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return fmt.Errorf("%s is a link into the source profile (%s): the session would not leave it", at, real)
	}
	if p.KeepOut != nil && p.KeepOut(real) {
		return fmt.Errorf("%s leads to %s, where nothing may be written", at, real)
	}
	return nil
}

// Apply copies the session to the destination. If a copy fails it removes
// what it created, and only that; the source is never changed.
func (p *Plan) Apply() (err error) {
	c := p.copier()
	defer func() {
		p.created, p.made = c.created, map[string]stamp{}
		for _, path := range c.created {
			if fi, lerr := os.Lstat(path); lerr == nil && fi.Mode().IsRegular() {
				p.made[path] = stampOf(fi)
			}
		}
		if err != nil {
			if uerr := p.Undo(); uerr != nil {
				err = fmt.Errorf("%w; and the destination could not be cleaned up: %w", err, uerr)
			}
		}
	}()
	for _, it := range p.Items {
		if err := c.mkParents(filepath.Dir(it.Dst)); err != nil {
			return err
		}
		if err := c.copy(it.Src, it.Dst, !it.raw); err != nil {
			return err
		}
	}
	// Last, because an append is not undone: once the files are across, only
	// this can still fail.
	if len(p.history) > 0 {
		// The file itself may be a link, as a project directory may.
		if err := p.staysOut(filepath.Join(p.DstDir, "history.jsonl")); err != nil {
			return err
		}
		if err := appendFile(filepath.Join(p.DstDir, "history.jsonl"), p.history); err != nil {
			return err
		}
	}
	return nil
}

// Undo removes from the destination what Apply created there: the files,
// the directories, and the directories made to hold them unless something
// else has used them since. A file written since Apply made it is left too,
// with its directories, and named in the error: a Claude that resumed the
// session at the destination meanwhile has put a turn in it. Lines added to
// the destination's history.jsonl stay (other sessions append to that file);
// a later move does not add them twice. It returns an error naming what it
// could not or would not remove.
func (p *Plan) Undo() error {
	// A directory copied with a read-only mode must be writable to empty.
	for _, path := range p.created {
		if fi, err := os.Lstat(path); err == nil && fi.IsDir() {
			os.Chmod(path, 0o700)
		}
	}
	var errs []error
	for i := len(p.created) - 1; i >= 0; i-- {
		if was, ok := p.made[p.created[i]]; ok {
			if fi, err := os.Lstat(p.created[i]); err == nil && stampOf(fi) != was {
				errs = append(errs, fmt.Errorf("%s was written after it was copied, and is left in place", p.created[i]))
				continue
			}
		}
		err := os.Remove(p.created[i])
		if err != nil && !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, syscall.ENOTEMPTY) && !errors.Is(err, fs.ErrExist) {
			errs = append(errs, err)
		}
	}
	p.created, p.made = nil, nil
	return errors.Join(errs...)
}

// ErrSourceChanged is RemoveSource's refusal: the source is not what Verify
// compared the destination with.
var ErrSourceChanged = errors.New("the source changed after it was verified")

// RemoveSource deletes the session's files from the source profile, after
// Apply. After Verify, it first checks that nothing in the source was written
// since (a Claude that resumed the session meanwhile would lose what it
// added), and then removes nothing; after a Verify that failed it removes
// nothing either. Its prompt-history lines stay: other sessions append to
// that file.
func (p *Plan) RemoveSource() error {
	if p.verifyFailed {
		return errors.New("the destination did not verify against the source, which is left alone")
	}
	if p.verified != nil {
		seen := 0
		for _, it := range p.Items {
			err := filepath.Walk(it.Src, func(path string, fi fs.FileInfo, err error) error {
				if err != nil {
					return err
				}
				if was, ok := p.verified[path]; !ok || was != stampOf(fi) {
					return fmt.Errorf("%w: %s", ErrSourceChanged, path)
				}
				seen++
				return nil
			})
			if err != nil {
				if errors.Is(err, ErrSourceChanged) {
					return err
				}
				return fmt.Errorf("%w: %w", ErrSourceChanged, err)
			}
		}
		if seen != len(p.verified) {
			return fmt.Errorf("%w: %d of its %d files and directories are gone", ErrSourceChanged, len(p.verified)-seen, len(p.verified))
		}
	}
	var errs []error
	for _, it := range p.Items {
		// A read-only directory must be writable to empty.
		filepath.Walk(it.Src, func(path string, fi fs.FileInfo, err error) error {
			if err == nil && fi.IsDir() && fi.Mode().Perm()&0o700 != 0o700 {
				os.Chmod(path, fi.Mode().Perm()|0o700)
			}
			return nil
		})
		errs = append(errs, os.RemoveAll(it.Src))
	}
	// The project directory, if the session was all it held; Remove leaves a
	// directory that still has anything in it.
	os.Remove(filepath.Dir(p.Request.Transcript))
	return errors.Join(errs...)
}

type copier struct {
	old, new string // session IDs; equal for a move
	// transcript is the session's in the source, and owner what its copy
	// has at its end besides: the new owner's record, or nothing.
	transcript string
	owner      []byte
	// created is each path this copier made, in the order made: only those
	// are its to remove.
	created []string
}

func (p *Plan) copier() copier {
	return copier{old: p.SessionID, new: p.TargetID(), transcript: p.Items[0].Src, owner: p.owner}
}

// mkParents creates dir and its missing parents, private like Claude Code's
// own, and remembers the ones it made.
func (c *copier) mkParents(dir string) error {
	if _, err := os.Stat(dir); err == nil {
		return nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if parent := filepath.Dir(dir); parent != dir {
		if err := c.mkParents(parent); err != nil {
			return err
		}
	}
	if err := os.Mkdir(dir, 0o700); err != nil {
		return err
	}
	c.created = append(c.created, dir)
	return nil
}

// copy copies src to dst, which must not exist. rewrite says whether JSON
// files below get the new session ID; it is off under tool-results, whose
// files are tool output, not Claude Code's records.
func (c *copier) copy(src, dst string, rewrite bool) error {
	fi, err := os.Lstat(src)
	if err != nil {
		return err
	}
	switch {
	case fi.Mode()&fs.ModeSymlink != 0:
		target, err := os.Readlink(src)
		if err != nil {
			return err
		}
		// As it is: one that points into the session's own files by an
		// absolute path still points at the source's.
		if err := os.Symlink(target, dst); err != nil {
			return err
		}
		c.created = append(c.created, dst)
		return nil
	case fi.IsDir():
		// Writable while it is filled; the source's mode is set at the end.
		if err := os.Mkdir(dst, 0o700); err != nil {
			return err
		}
		c.created = append(c.created, dst)
		entries, err := os.ReadDir(src)
		if err != nil {
			return err
		}
		for _, e := range entries {
			if err := c.copy(filepath.Join(src, e.Name()), filepath.Join(dst, e.Name()), rewrite && e.Name() != "tool-results"); err != nil {
				return err
			}
		}
		if err := os.Chmod(dst, fi.Mode().Perm()); err != nil {
			return err
		}
	case fi.Mode().IsRegular():
		if err := c.copyFile(src, dst, fi.Mode().Perm(), c.rewrites(src, rewrite)); err != nil {
			return err
		}
	default:
		return fmt.Errorf("%s: cannot copy a %s", src, fi.Mode().Type())
	}
	return os.Chtimes(dst, fi.ModTime(), fi.ModTime())
}

func (c *copier) copyFile(src, dst string, perm fs.FileMode, rewrite bool) (err error) {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	c.created = append(c.created, dst)
	defer func() {
		if cerr := out.Close(); err == nil {
			err = cerr
		}
	}()
	if err := c.transfer(out, in, rewrite); err != nil {
		return err
	}
	if src == c.transcript {
		if _, err := out.Write(c.owner); err != nil {
			return err
		}
	}
	// Not through OpenFile, whose mode the umask cuts down.
	return out.Chmod(perm)
}

// rewrites reports whether the file at src gets the new session ID: a JSON
// file of a fork, where rewriting is on.
func (c *copier) rewrites(src string, rewrite bool) bool {
	ext := filepath.Ext(src)
	return rewrite && c.old != c.new && (ext == ".jsonl" || ext == ".json")
}

// transfer writes to w what the destination's copy of in holds.
func (c *copier) transfer(w io.Writer, in io.Reader, rewrite bool) error {
	if !rewrite {
		_, err := io.Copy(w, in)
		return err
	}
	// Line by line: a transcript can be far larger than is worth holding.
	br := bufio.NewReaderSize(in, 1<<20)
	for {
		line, rerr := br.ReadBytes('\n')
		if len(line) > 0 {
			if _, err := w.Write(reID(line, c.old, c.new)); err != nil {
				return err
			}
		}
		if rerr == io.EOF {
			return nil
		}
		if rerr != nil {
			return rerr
		}
	}
}

// reID gives the session ID fields in data the new ID: a "sessionId" or
// "session_id" key whose value is old, however the JSON is spaced. With
// their unescaped quotes these only match JSON structure: inside a JSON
// string every quote is escaped, so message text and signed thinking are
// left alone.
func reID(data []byte, old, new string) []byte {
	needle := []byte(`"` + old + `"`)
	if !bytes.Contains(data, needle) {
		return data
	}
	var out []byte
	rest := data
	for {
		i := bytes.Index(rest, needle)
		if i < 0 {
			return append(out, rest...)
		}
		if isIDValue(rest[:i]) {
			out = append(append(append(out, rest[:i+1]...), new...), '"')
		} else {
			out = append(out, rest[:i+len(needle)]...)
		}
		rest = rest[i+len(needle):]
	}
}

// isIDValue reports whether before ends with a session ID key and its colon.
func isIDValue(before []byte) bool {
	b := bytes.TrimRight(before, " \t")
	if len(b) == 0 || b[len(b)-1] != ':' {
		return false
	}
	b = bytes.TrimRight(b[:len(b)-1], " \t")
	for _, key := range []string{`"sessionId"`, `"session_id"`} {
		// Not the end of a longer key that holds an escaped quote.
		if rest, ok := bytes.CutSuffix(b, []byte(key)); ok && !bytes.HasSuffix(rest, []byte{'\\'}) {
			return true
		}
	}
	return false
}

// hasID reports whether line has a session ID field holding id.
func hasID(line []byte, id string) bool {
	needle := []byte(`"` + id + `"`)
	for rest := line; ; {
		i := bytes.Index(rest, needle)
		if i < 0 {
			return false
		}
		if isIDValue(rest[:i]) {
			return true
		}
		rest = rest[i+len(needle):]
	}
}

func firstLineNames(path, id string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	line, _ := bufio.NewReaderSize(f, 1<<16).ReadBytes('\n')
	return hasID(line, id)
}

// historyLines returns the session's lines of a history.jsonl, with the
// target ID.
func historyLines(path, id, target string) ([]byte, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []byte
	for _, line := range bytes.SplitAfter(data, []byte{'\n'}) {
		if !hasID(line, id) {
			continue
		}
		out = append(out, reID(bytes.TrimSuffix(line, []byte{'\n'}), id, target)...)
		out = append(out, '\n')
	}
	return out, nil
}

// appendFile adds data to path in one write, as Claude Code appends its own
// lines, so it does not interleave with a running session's. If the file
// does not end its last line, data starts a new one.
func appendFile(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	if fi, err := f.Stat(); err == nil && fi.Size() > 0 {
		var last [1]byte
		if _, err := f.ReadAt(last[:], fi.Size()-1); err == nil && last[0] != '\n' {
			data = append([]byte{'\n'}, data...)
		}
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// Running reports whether a live process has session id open in the profile
// at dir, and its PID. A live process whose registry entry cannot be read
// may have any session open, id included.
func Running(dir, procRoot, id string) (pid int, ok bool) {
	all := RunningSessions(dir, procRoot)
	if pid, ok = all[id]; !ok {
		pid, ok = all[AnySession]
	}
	return pid, ok
}

// AnySession is the key, in RunningSessions' result, of a live process whose
// registry entry could not be read: which session it has open is not known.
const AnySession = "*"

var uuidAnywhereRE = regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)

// RunningSessions returns the PID of each session a live process has open
// in the profile at dir. Claude Code registers running sessions in
// sessions/<pid>.json; an entry counts when its process is in procRoot with
// the start time the entry recorded, so a reused PID does not.
//
// It errs towards "running", since a move deletes what a running Claude is
// writing: an entry that cannot be read as expected (its fields of another
// type, or not JSON at all) counts for every session ID in it while its
// process, named by the file if need be, is alive; and so does one whose
// start time cannot be compared.
func RunningSessions(dir, procRoot string) map[string]int {
	return RunningSessionsExcept(dir, procRoot, 0)
}

// RunningSessionsExcept is RunningSessions without the process except: what
// else has a session open besides it (0: nothing left out).
func RunningSessionsExcept(dir, procRoot string, except int) map[string]int {
	out := map[string]int{}
	files, _ := names(filepath.Join(dir, "sessions"), func(n string) bool { return strings.HasSuffix(n, ".json") })
	for _, name := range files {
		data, err := os.ReadFile(filepath.Join(dir, "sessions", name))
		if errors.Is(err, fs.ErrNotExist) {
			continue // it exited between the listing and now
		}
		if err != nil {
			if pid, _ := strconv.Atoi(strings.TrimSuffix(name, ".json")); pid > 0 && pid != except {
				if _, alive := startTime(procRoot, pid); alive {
					out[AnySession] = pid
				}
			}
			continue
		}
		var (
			pid       int
			ids       []string
			procStart string
			raw       map[string]json.RawMessage
		)
		if json.Unmarshal(data, &raw) == nil {
			pid, _ = strconv.Atoi(scalar(raw["pid"]))
			procStart = scalar(raw["procStart"])
			if id := scalar(raw["sessionId"]); uuidRE.MatchString(id) {
				ids = []string{id}
			}
		}
		if pid <= 0 || len(ids) == 0 {
			if pid <= 0 {
				pid, _ = strconv.Atoi(strings.TrimSuffix(name, ".json"))
			}
			ids, procStart = uuidAnywhereRE.FindAllString(string(data), -1), ""
		}
		if pid <= 0 || pid == except {
			continue
		}
		start, alive := startTime(procRoot, pid)
		if alive && (procStart == "" || start == "" || start == procStart) {
			for _, id := range ids {
				out[id] = pid
			}
		}
	}
	return out
}

// scalar is a JSON string's text or a number's digits; "" for anything else.
func scalar(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var n json.Number
	if json.Unmarshal(raw, &n) == nil {
		return n.String()
	}
	return ""
}

// startTime is field 22 of /proc/<pid>/stat. The fields are counted from
// after the command name, which may itself hold spaces and parentheses.
func startTime(procRoot string, pid int) (start string, alive bool) {
	data, err := os.ReadFile(filepath.Join(procRoot, strconv.Itoa(pid), "stat"))
	if err != nil {
		return "", false
	}
	i := bytes.LastIndexByte(data, ')')
	fields := bytes.Fields(data[i+1:])
	if i < 0 || len(fields) < 20 {
		return "", true
	}
	return string(fields[19]), true
}

// NewID returns a random (version 4) UUID, the form of a session ID.
func NewID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:]), nil
}

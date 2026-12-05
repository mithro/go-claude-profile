// Package migrate carries a Claude Code session from one profile (config
// directory) to another: as a move that keeps its session ID, or as a fork
// with a new one.
//
// A session is its transcript and the files Claude Code keeps beside it,
// named after the session ID. Everything is copied before anything is
// removed, and nothing at the destination is overwritten.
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
)

var uuidRE = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// Request names a session and where it goes.
type Request struct {
	SrcDir, DstDir string // the profiles' config directories
	SessionID      string
	Transcript     string // the session's transcript, <project dir>/<SessionID>.jsonl
	NewID          string // the fork's session ID; "" keeps SessionID
}

// Item is one file or directory of the session.
type Item struct{ Src, Dst string }

// Plan is what a migration transfers.
type Plan struct {
	Request
	Items   []Item // the transcript first
	history []byte // prompt-history lines for the destination's history.jsonl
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
	if other, err := filepath.Glob(filepath.Join(r.DstDir, "projects", "*", target+".jsonl")); err != nil {
		return nil, err
	} else if len(other) > 0 {
		return nil, fmt.Errorf("session %s is already in the destination: %s", target, other[0])
	}
	add := func(srcParent, dstParent, name string) {
		src := filepath.Join(srcParent, name)
		if _, err := os.Lstat(src); err == nil {
			p.Items = append(p.Items, Item{src, filepath.Join(dstParent, strings.ReplaceAll(name, id, target))})
		}
	}
	add(srcProject, dstProject, id+".jsonl")
	add(srcProject, dstProject, id)
	// Older Claude Code versions kept subagent transcripts in the project
	// directory, named after the agent only.
	agents, err := filepath.Glob(filepath.Join(srcProject, "agent-*.jsonl"))
	if err != nil {
		return nil, err
	}
	for _, a := range agents {
		if firstLineNames(a, id) {
			add(srcProject, dstProject, filepath.Base(a))
		}
	}
	for _, sub := range []string{"file-history", "session-env", "uploads", "tasks"} {
		add(filepath.Join(r.SrcDir, sub), filepath.Join(r.DstDir, sub), id)
	}
	todos, err := filepath.Glob(filepath.Join(r.SrcDir, "todos", id+"-agent-*.json"))
	if err != nil {
		return nil, err
	}
	for _, td := range todos {
		add(filepath.Join(r.SrcDir, "todos"), filepath.Join(r.DstDir, "todos"), filepath.Base(td))
	}
	add(filepath.Join(r.SrcDir, "debug"), filepath.Join(r.DstDir, "debug"), id+".txt")
	add(r.SrcDir, r.DstDir, "security_warnings_state_"+id+".json")

	for _, it := range p.Items {
		if _, err := os.Lstat(it.Dst); err == nil {
			return nil, fmt.Errorf("%s already exists", it.Dst)
		} else if !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
	}
	if p.history, err = historyLines(filepath.Join(r.SrcDir, "history.jsonl"), id, target); err != nil {
		return nil, err
	}
	return p, nil
}

// Apply copies the session to the destination. If a copy fails it removes
// what it created; the source is never changed.
func (p *Plan) Apply() (err error) {
	c := copier{old: p.SessionID, new: p.TargetID()}
	defer func() {
		if err != nil {
			c.undo()
		}
	}()
	for _, it := range p.Items {
		if err := c.mkParents(filepath.Dir(it.Dst)); err != nil {
			return err
		}
		c.items = append(c.items, it.Dst)
		if err := c.copy(it.Src, it.Dst, true); err != nil {
			return err
		}
	}
	// Last, because an append cannot be undone: once the files are across,
	// only this can still fail.
	if len(p.history) > 0 {
		if err := appendFile(filepath.Join(p.DstDir, "history.jsonl"), p.history); err != nil {
			return err
		}
	}
	return nil
}

// RemoveSource deletes the session's files from the source profile, after
// Apply. Its prompt-history lines stay: other sessions append to that file.
func (p *Plan) RemoveSource() error {
	var errs []error
	for _, it := range p.Items {
		errs = append(errs, os.RemoveAll(it.Src))
	}
	// The project directory, if the session was all it held; Remove leaves a
	// directory that still has anything in it.
	os.Remove(filepath.Dir(p.Request.Transcript))
	return errors.Join(errs...)
}

type copier struct {
	old, new string   // session IDs; equal for a move
	items    []string // destinations started, to remove on failure
	parents  []string // directories made to hold them, outermost first
}

func (c *copier) undo() {
	for _, it := range c.items {
		os.RemoveAll(it)
	}
	// Remove fails on a directory something else has since used, which is
	// then left alone.
	for i := len(c.parents) - 1; i >= 0; i-- {
		os.Remove(c.parents[i])
	}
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
	c.parents = append(c.parents, dir)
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
		return os.Symlink(target, dst)
	case fi.IsDir():
		// Writable while it is filled; the source's mode is set at the end.
		if err := os.Mkdir(dst, 0o700); err != nil {
			return err
		}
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
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
	if err != nil {
		return err
	}
	defer func() {
		if cerr := out.Close(); err == nil {
			err = cerr
		}
	}()
	return c.transfer(out, in, rewrite)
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

// reID gives the session ID fields in data the new ID. With their unescaped
// quotes the patterns only match JSON structure: inside a JSON string every
// quote is escaped, so message text and signed thinking are left alone.
func reID(data []byte, old, new string) []byte {
	for _, key := range []string{"sessionId", "session_id"} {
		data = bytes.ReplaceAll(data, []byte(`"`+key+`":"`+old+`"`), []byte(`"`+key+`":"`+new+`"`))
	}
	return data
}

func hasID(line []byte, id string) bool {
	return bytes.Contains(line, []byte(`"sessionId":"`+id+`"`))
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
// lines, so it does not interleave with a running session's.
func appendFile(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// Running reports whether a live process has session id open in the profile
// at dir, and its PID.
func Running(dir, procRoot, id string) (pid int, ok bool) {
	pid, ok = RunningSessions(dir, procRoot)[id]
	return pid, ok
}

// RunningSessions returns the PID of each session a live process has open
// in the profile at dir. Claude Code registers running sessions in
// sessions/<pid>.json; an entry counts when its process is in procRoot with
// the start time the entry recorded, so a reused PID does not.
func RunningSessions(dir, procRoot string) map[string]int {
	out := map[string]int{}
	files, _ := filepath.Glob(filepath.Join(dir, "sessions", "*.json"))
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		var e struct {
			PID       int    `json:"pid"`
			SessionID string `json:"sessionId"`
			ProcStart string `json:"procStart"`
		}
		if json.Unmarshal(data, &e) != nil || e.SessionID == "" || e.PID <= 0 {
			continue
		}
		start, alive := startTime(procRoot, e.PID)
		if alive && (e.ProcStart == "" || start == e.ProcStart) {
			out[e.SessionID] = e.PID
		}
	}
	return out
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

// Restricted reports whether the transcript records an owner that Claude
// Code keeps to its organisation (one with limited retention): it refuses to
// resume such a session on another organisation's sign-in.
func Restricted(transcript string) bool {
	f, err := os.Open(transcript)
	if err != nil {
		return false
	}
	defer f.Close()
	br := bufio.NewReaderSize(f, 1<<20)
	for {
		line, err := br.ReadBytes('\n')
		if bytes.Contains(line, []byte(`"type":"session-owner"`)) && bytes.Contains(line, []byte(`"restricted"`)) {
			var r struct {
				Type       string   `json:"type"`
				Restricted []string `json:"restricted"`
			}
			if json.Unmarshal(line, &r) == nil && r.Type == "session-owner" && len(r.Restricted) > 0 {
				return true
			}
		}
		if err != nil {
			return false
		}
	}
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

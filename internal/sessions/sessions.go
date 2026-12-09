// Package sessions says what state every Claude Code session of every
// profile is in: running (from the registry each Claude keeps of itself),
// suspended (a tmux pane waiting at a claude-resume placeholder) or past
// (only a transcript). It reads and never writes.
//
// It agrees with go-tmux-saver and go-claude-teleport on what the records
// mean: a registry entry counts only while the process that wrote it is
// alive (the same PID with the same start time), and a suspended session is
// a pane whose processes include a placeholder command naming the session
// and no Claude running it.
package sessions

import (
	"bytes"
	"cmp"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/mithro/go-claude-profile/internal/profile"
	"github.com/mithro/go-claude-profile/internal/resume"
	"github.com/mithro/go-claude-profile/internal/tmux"
)

// States.
const (
	Running   = "running"
	Suspended = "suspended"
	Past      = "past"
)

// FreshFor is how long after its last change of status a running session
// still counts as recently active.
const FreshFor = 15 * time.Minute

// Session is one session, in the profile that owns it.
type Session struct {
	Profile string `json:"profile"` // "" when no profile has its transcript
	ID      string `json:"session_id"`
	State   string `json:"state"` // running, suspended or past
	// Label is the session's name, else Claude Code's title for it, else
	// its last prompt; "" until its transcript has been read.
	Label string `json:"label"`
	// LabelKind is what kind of label that is: resume.KindSet for a name
	// (/rename, --name, an agent's name), KindGenerated for Claude Code's
	// title, KindPrompt, or KindNone; "" until Describe has said.
	LabelKind string `json:"label_kind"`
	Cwd       string `json:"cwd"`

	// Running sessions only.
	PID    int    `json:"pid,omitempty"`
	Status string `json:"status,omitempty"` // busy, idle, …: Claude Code's own word
	// Version is the Claude Code that runs it: the version of the file
	// /proc/<pid>/exe names when that is one of the native installer's,
	// else the one its registry entry records.
	Version string `json:"version,omitempty"`
	// BinaryDeleted: that file has been deleted since the session started
	// (an update removed its version). Always present, false when not
	// running.
	BinaryDeleted bool      `json:"binary_deleted"`
	StartedAt     time.Time `json:"started_at,omitzero"`
	StatusAt      time.Time `json:"status_at,omitzero"` // when Status last changed
	Entrypoint    string    `json:"entrypoint,omitempty"`
	// Remote is the remote-control session attached to it; "" for none.
	Remote string `json:"remote_session,omitempty"`

	// Tmux is the pane it runs in (running) or waits in (suspended).
	Tmux *tmux.Pane `json:"tmux,omitempty"`
	// TmuxRef is the registry's own "session:@window.%pane", when it
	// records one: all there is when no server has such a pane any more.
	TmuxRef string `json:"tmux_ref,omitempty"`

	// From the transcript; empty for a running session that has not
	// written one yet.
	Transcript string    `json:"transcript,omitempty"`
	Project    string    `json:"-"`
	ModTime    time.Time `json:"last_written,omitzero"`
	Size       int64     `json:"size,omitempty"`
}

// Fresh reports whether a running session changed status within FreshFor
// of now, or is busy.
func (s Session) Fresh(now time.Time) bool {
	if s.State != Running {
		return false
	}
	return s.Status == "busy" || (!s.StatusAt.IsZero() && now.Sub(s.StatusAt) < FreshFor)
}

// LastActive is when the session last did something: a running session's
// last change of status, else its transcript's last write.
func (s Session) LastActive() time.Time {
	if !s.StatusAt.IsZero() {
		return s.StatusAt
	}
	if !s.ModTime.IsZero() {
		return s.ModTime
	}
	return s.StartedAt
}

// registryEntry is what Claude Code writes in <profile>/sessions/<pid>.json.
type registryEntry struct {
	PID             int             `json:"pid"`
	SessionID       string          `json:"sessionId"`
	Cwd             string          `json:"cwd"`
	StartedAt       int64           `json:"startedAt"`
	ProcStart       json.RawMessage `json:"procStart"`
	Version         string          `json:"version"`
	Entrypoint      string          `json:"entrypoint"`
	Tmux            string          `json:"tmux"`
	Name            string          `json:"name"`
	Status          string          `json:"status"`
	UpdatedAt       int64           `json:"updatedAt"`
	StatusUpdatedAt int64           `json:"statusUpdatedAt"`
	BridgeSessionID string          `json:"bridgeSessionId"`
}

func millis(ms int64) time.Time {
	if ms <= 0 {
		return time.Time{}
	}
	return time.UnixMilli(ms)
}

// scalar is a JSON string's text or a number's digits: procStart has been
// written both ways.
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

// Live lists the running sessions of the profiles, from each one's
// registry. panes are every tmux server's panes (nil when tmux is not
// asked). An entry whose process is gone, or whose PID now belongs to a
// process that started at another time, is not listed.
func Live(profiles []profile.Profile, procRoot string, panes []tmux.Pane) []Session {
	var out []Session
	seen := map[string]bool{}
	// below is the processes below each pane's first one, read once and
	// only when a registry names a pane.
	var below map[int]map[int]bool
	inPane := func(pid int) func(tmux.Pane) bool {
		return func(pane tmux.Pane) bool {
			if below == nil {
				below = map[int]map[int]bool{}
				procs := readProcs(procRoot)
				for _, p := range panes {
					if below[p.PID] == nil && p.PID > 0 {
						below[p.PID] = map[int]bool{}
						for _, c := range procs.subtree(p.PID) {
							below[p.PID][c] = true
						}
					}
				}
			}
			return below[pane.PID][pid]
		}
	}
	for _, p := range profiles {
		files, _ := filepath.Glob(filepath.Join(p.Dir, "sessions", "*.json"))
		for _, f := range files {
			data, err := os.ReadFile(f)
			if err != nil {
				continue
			}
			var e registryEntry
			if json.Unmarshal(data, &e) != nil || e.SessionID == "" {
				continue
			}
			if e.PID <= 0 {
				e.PID, _ = strconv.Atoi(strings.TrimSuffix(filepath.Base(f), ".json"))
			}
			start, alive := startTime(procRoot, e.PID)
			if want := scalar(e.ProcStart); !alive || (want != "" && start != "" && want != start) {
				continue
			}
			// Profiles that share a sessions directory through a symlink
			// list the same process twice.
			key := strconv.Itoa(e.PID) + "/" + e.SessionID
			if seen[key] {
				continue
			}
			seen[key] = true
			s := Session{Profile: p.Name, ID: e.SessionID, State: Running, Label: e.Name, Cwd: e.Cwd, PID: e.PID,
				Status: e.Status, Version: e.Version, StartedAt: millis(e.StartedAt), Entrypoint: e.Entrypoint,
				Remote: e.BridgeSessionID, TmuxRef: e.Tmux}
			if v, deleted := runningBinary(procRoot, e.PID); v != "" || deleted {
				s.Version = cmp.Or(v, s.Version)
				s.BinaryDeleted = deleted
			}
			if e.Name != "" {
				s.LabelKind = resume.KindSet
			}
			s.StatusAt = millis(e.StatusUpdatedAt)
			if s.StatusAt.IsZero() {
				s.StatusAt = millis(e.UpdatedAt)
			}
			if pane, ok := tmux.Find(panes, e.Tmux, inPane(e.PID)); ok {
				s.Tmux = &pane
			}
			out = append(out, s)
		}
	}
	return out
}

// StartTime is the start time of process pid as /proc says it (field 22 of
// its stat), and whether it is alive: a process seen again with the same
// start time is the same process.
func StartTime(procRoot string, pid int) (start string, alive bool) { return startTime(procRoot, pid) }

// startTime is field 22 of /proc/<pid>/stat, counted from after the command
// name, which may itself hold spaces and brackets.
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

const uuidPattern = `[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`

// placeholderREs match the command lines of the programs that hold a pane
// for a session without running it: go-tmux-saver's claude-resume (also
// under that name alone), and claude-teleport's placeholder.
var placeholderREs = []*regexp.Regexp{
	regexp.MustCompile(`(?:^|[\s/])claude-resume\s+(` + uuidPattern + `)(?:\s|$)`),
	regexp.MustCompile(`claude-teleport\s+placeholder\s(?:.*\s)?--resume\s+(` + uuidPattern + `)(?:\s|$)`),
}

// PlaceholderSession is the session a command line holds a pane for.
func PlaceholderSession(cmdline string) (id string, ok bool) {
	for _, re := range placeholderREs {
		if m := re.FindStringSubmatch(cmdline); m != nil {
			return m[1], true
		}
	}
	return "", false
}

// procTable is every process's parent and command line.
type procTable struct {
	children map[int][]int
	cmdline  map[int]string
}

func readProcs(procRoot string) procTable {
	t := procTable{children: map[int][]int{}, cmdline: map[int]string{}}
	entries, _ := os.ReadDir(procRoot)
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid <= 0 {
			continue
		}
		data, err := os.ReadFile(filepath.Join(procRoot, e.Name(), "stat"))
		if err != nil {
			continue
		}
		i := bytes.LastIndexByte(data, ')')
		fields := bytes.Fields(data[i+1:])
		if i < 0 || len(fields) < 2 {
			continue
		}
		ppid, _ := strconv.Atoi(string(fields[1]))
		t.children[ppid] = append(t.children[ppid], pid)
		if raw, err := os.ReadFile(filepath.Join(procRoot, e.Name(), "cmdline")); err == nil {
			t.cmdline[pid] = strings.TrimSpace(strings.ReplaceAll(string(raw), "\x00", " "))
		}
	}
	return t
}

// subtree is pid and everything below it.
func (t procTable) subtree(pid int) []int {
	out, queue, seen := []int{}, []int{pid}, map[int]bool{}
	for len(queue) > 0 {
		p := queue[0]
		queue = queue[1:]
		if seen[p] {
			continue
		}
		seen[p] = true
		out = append(out, p)
		queue = append(queue, t.children[p]...)
	}
	return out
}

// FindSuspended finds the sessions held by a placeholder in a tmux pane. live
// are the running sessions: a session that is running is not suspended,
// wherever a placeholder for it may still wait. The sessions come back
// without a profile, label or transcript (see Scan).
func FindSuspended(panes []tmux.Pane, procRoot string, live []Session) []Session {
	if len(panes) == 0 {
		return nil
	}
	running := map[string]bool{}
	for _, s := range live {
		running[s.ID] = true
	}
	procs := readProcs(procRoot)
	var out []Session
	seen := map[string]bool{}
	for _, pane := range panes {
		for _, pid := range procs.subtree(pane.PID) {
			id, ok := PlaceholderSession(procs.cmdline[pid])
			if !ok || running[id] || seen[id] {
				continue
			}
			seen[id] = true
			out = append(out, Session{ID: id, State: Suspended, PID: pid, Tmux: &pane})
		}
	}
	return out
}

// Snapshot is the sessions that are not past: what is running and what is
// suspended, with the suspended ones given to the profile that holds their
// transcript.
type Snapshot struct {
	Live      []Session
	Suspended []Session
}

// Scan reads the registries, and the panes for placeholders.
func Scan(profiles []profile.Profile, procRoot string, panes []tmux.Pane) Snapshot {
	snap := Snapshot{Live: Live(profiles, procRoot, panes)}
	snap.Suspended = FindSuspended(panes, procRoot, snap.Live)
	for i := range snap.Suspended {
		s := &snap.Suspended[i]
		s.PID = 0
		// The placeholder names no profile: the session belongs to the
		// one whose directory holds its transcript.
		if hits, err := resume.Lookup(profiles, s.ID); err == nil && len(hits) > 0 {
			s.Profile, s.Transcript = hits[0].Profile, hits[0].Transcript
		}
	}
	return snap
}

// Counts is how many sessions of one profile are in each state.
type Counts struct {
	Running, Busy, Waiting, Suspended, Remote int
	// Outdated counts running sessions on another Claude Code than the
	// installed one (Session.OnOldVersion), Deleted those of them whose
	// file has been deleted.
	Outdated, Deleted int
}

// Count counts a profile's sessions in snap. installed is the installed
// Claude Code's version, "" when unknown.
func (snap Snapshot) Count(profileName, installed string) Counts {
	var c Counts
	for _, s := range snap.Live {
		if s.Profile != profileName {
			continue
		}
		c.Running++
		if s.Status == "busy" {
			c.Busy++
		}
		if s.Status == "waiting" {
			c.Waiting++
		}
		if s.Remote != "" {
			c.Remote++
		}
		if s.OnOldVersion(installed) {
			c.Outdated++
		}
		if s.BinaryDeleted {
			c.Deleted++
		}
	}
	for _, s := range snap.Suspended {
		if s.Profile == profileName {
			c.Suspended++
		}
	}
	return c
}

// List is one profile's sessions in the order a person wants them: the
// running ones (busy first, then by last activity), the suspended ones,
// then the past ones, newest first. Labels and working directories that
// only the transcript knows are left empty: Describe fills them in.
func List(profiles []profile.Profile, name string, snap Snapshot) ([]Session, error) {
	past, err := resume.List(profiles, name)
	if err != nil {
		return nil, err
	}
	byID := map[string]resume.Session{}
	for _, t := range past {
		byID[t.ID] = t
	}
	attach := func(s *Session) {
		if t, ok := byID[s.ID]; ok {
			s.Transcript, s.Project, s.ModTime, s.Size = t.Transcript, t.Project, t.ModTime, t.Size
		}
	}
	var out []Session
	taken := map[string]bool{}
	for _, s := range snap.Live {
		if s.Profile == name {
			attach(&s)
			out = append(out, s)
			taken[s.ID] = true
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if bi, bj := out[i].Status == "busy", out[j].Status == "busy"; bi != bj {
			return bi
		}
		return out[i].LastActive().After(out[j].LastActive())
	})
	var susp []Session
	for _, s := range snap.Suspended {
		if s.Profile == name && !taken[s.ID] {
			attach(&s)
			susp = append(susp, s)
			taken[s.ID] = true
		}
	}
	sort.SliceStable(susp, func(i, j int) bool { return susp[i].ModTime.After(susp[j].ModTime) })
	out = append(out, susp...)
	for _, t := range past {
		if taken[t.ID] {
			continue
		}
		out = append(out, Session{Profile: name, ID: t.ID, State: Past, Transcript: t.Transcript, Project: t.Project, ModTime: t.ModTime, Size: t.Size})
	}
	return out, nil
}

// Describe fills in what only the transcript says: the label and its kind
// (unless the registry named the session) and the working directory.
func Describe(s *Session) {
	if s.Label != "" {
		s.LabelKind = resume.KindSet
	}
	if s.Transcript == "" {
		if s.Label == "" {
			s.LabelKind = resume.KindNone
		}
		return
	}
	info := resume.DescribeDeep(s.Transcript)
	if s.Label == "" {
		s.Label, s.LabelKind = info.Label(), info.Kind()
	}
	if s.Cwd == "" {
		s.Cwd = info.Cwd
	}
}

// mungeMax is the longest project directory name Claude Code makes from a
// path alone: past it, it keeps this many characters and adds a hash.
const mungeMax = 200

// Munge is how Claude Code names a project directory after the directory
// the session was started in: every character that is not an ASCII letter
// or digit becomes "-". It counts as JavaScript does, in UTF-16 units, so a
// character outside the basic plane becomes two. A name longer than
// mungeMax is cut and given a hash, which Munge does not make: compare
// with projectIs.
func Munge(dir string) string {
	var b strings.Builder
	for _, r := range dir {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
			b.WriteRune(r)
		case r > 0xFFFF:
			b.WriteString("--")
		default:
			b.WriteByte('-')
		}
	}
	return b.String()
}

// projectIs reports whether project is the project directory name Claude
// Code gives dir. For a long path only the part before the hash is
// compared.
func projectIs(project, dir string) bool {
	m := Munge(dir)
	if len(m) <= mungeMax {
		return m == project
	}
	return strings.HasPrefix(project, m[:mungeMax]+"-")
}

// LaunchDir is the directory to resume the session from: Claude Code finds
// a transcript only from the directory whose munged name is the project
// directory holding it. It tries the last directory the session worked in,
// then the first one its transcript records; "" when neither fits or
// exists (the session cannot be resumed by ID from anywhere known).
func LaunchDir(s Session) string {
	if s.Transcript == "" {
		return ""
	}
	project := filepath.Base(filepath.Dir(s.Transcript))
	fits := func(dir string) bool {
		if dir == "" || !projectIs(project, dir) {
			return false
		}
		fi, err := os.Stat(dir)
		return err == nil && fi.IsDir()
	}
	if fits(s.Cwd) {
		return s.Cwd
	}
	if last := resume.Describe(s.Transcript).Cwd; fits(last) {
		return last
	}
	if first := firstCwd(s.Transcript); fits(first) {
		return first
	}
	return ""
}

// firstCwd is the first cwd in the first 256 KiB of a transcript.
func firstCwd(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	buf := make([]byte, 256<<10)
	n, _ := f.Read(buf)
	for _, line := range bytes.Split(buf[:n], []byte{'\n'}) {
		if !bytes.Contains(line, []byte(`"cwd":"`)) {
			continue
		}
		var r struct {
			Cwd string `json:"cwd"`
		}
		if json.Unmarshal(line, &r) == nil && r.Cwd != "" {
			return r.Cwd
		}
	}
	return ""
}

// HoldsPlaceholder reports whether the process tree from panePID, a pane's
// first process, runs a placeholder for session id: what FindSuspended looks
// for, asked of one pane and one session.
func HoldsPlaceholder(procRoot string, panePID int, id string) bool {
	if panePID <= 0 {
		return false
	}
	procs := readProcs(procRoot)
	for _, pid := range procs.subtree(panePID) {
		if got, ok := PlaceholderSession(procs.cmdline[pid]); ok && got == id {
			return true
		}
	}
	return false
}

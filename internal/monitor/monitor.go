// Package monitor works out what every running session is using: CPU,
// memory and tasks from its scope's cgroup (or from its processes, when it
// has no scope of its own) against the limits on it and on its profile's
// slice, and tokens, model and sub-agents from its transcript; whether it
// runs the Claude Code installed, has remote control, and which Chrome it
// may drive; and what each Chrome config.json names uses. It reads only,
// and runs no program.
package monitor

import (
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mithro/go-claude-profile/internal/chrome/state"
	"github.com/mithro/go-claude-profile/internal/chromeproc"
	"github.com/mithro/go-claude-profile/internal/profile"
	"github.com/mithro/go-claude-profile/internal/sessions"
	"github.com/mithro/go-claude-profile/internal/slice"
)

// Where a session's numbers come from.
const (
	FromScope     = "scope"     // its own scope's cgroup
	FromProcesses = "processes" // its processes, added up from /proc
)

// ActiveFor is how long after its transcript was last written a sub-agent
// counts as at work.
const ActiveFor = 30 * time.Second

// Subagents are a session's sub-agents, from <transcript>/subagents/.
type Subagents struct {
	Count  int   `json:"count"`
	Active int   `json:"active"`
	Output int64 `json:"output_tokens"`
}

// Session is one running session and what it uses.
type Session struct {
	sessions.Session
	Account string `json:"account"`
	// Scope is the systemd scope it runs in, "" for none. Limited says
	// the scope is one of claude-profile's (inside claude.slice), so the
	// session limits and the profile's slice limits hold for it.
	Scope   string `json:"scope"`
	Limited bool   `json:"limited"`
	// SharedWith is how many other sessions run in the same scope (a
	// session started from inside another): the limits are then on them
	// all together, and each one's numbers are its processes', except
	// where the others are only its helpers (Sharers).
	SharedWith int `json:"scope_shared_with"`
	// Sharers is SharedWith without the session's own helpers: a Claude
	// run for it by a hook, a plugin or a tool (helper) is one of its
	// processes. For a helper it is every other session.
	Sharers int `json:"-"`
	// OwnScope: the scope is claude-profile's (Limited), no other session
	// shares it (Sharers), and the session was not started inside it by a
	// process there (a tmux server started from another Claude), so its
	// limits and numbers are this session's alone. Inside is that process,
	// by PID and command name, when there is one. None of them is in the
	// JSON.
	OwnScope bool `json:"-"`
	// Counted: it is a helper in the scope of a session whose numbers are
	// that scope's, so its own are in them already.
	Counted    bool   `json:"-"`
	Inside     int    `json:"-"`
	InsideComm string `json:"-"`
	UsageFrom  string `json:"usage_from"`
	Usage
	Limits    Limits    `json:"limits"`
	Model     string    `json:"model"`
	Tokens    Tokens    `json:"tokens"`
	Subagents Subagents `json:"subagents"`
	// Outdated: it runs another Claude Code than the one installed
	// (Snapshot.Installed), or one whose file has been deleted
	// (BinaryDeleted); false when not known (sessions.OnOldVersion).
	Outdated bool `json:"outdated"`
	// RemoteControl is RemoteOn, RemoteFailed or RemoteOff.
	RemoteControl string `json:"remote_control"`
	// Chrome is the Chrome it may drive; nil for none.
	Chrome *SessionChrome `json:"chrome"`
}

// Slice is one profile and what everything in its slice uses together: its
// sessions and whatever else was started there (its Chromes).
type Slice struct {
	Profile string `json:"profile"`
	Account string `json:"account"`
	Unit    string `json:"unit"`
	// Suspended is how many of its sessions are suspended; Sessions
	// counts the running ones.
	Suspended int `json:"suspended"`
	// Present is false when the slice does not exist now: nothing runs
	// in it.
	Present  bool `json:"present"`
	Sessions int  `json:"sessions"`
	Usage
	Limits Limits `json:"limits"`
	// Reserved: the profile is Claude Desktop's (profile.Reserved), shown
	// in a section of its own. Not in the JSON, whose keys other tools
	// read: its profile is the one "list --json" says is reserved.
	Reserved bool `json:"-"`
	// Own is the account's own profile (profile.Profile.IsOwn), first in
	// its account and marked. Not in the JSON either.
	Own bool `json:"-"`
}

// Snapshot is one reading.
type Snapshot struct {
	TakenAt time.Time `json:"taken_at"`
	// Installed is the installed Claude Code's version; "" when unknown.
	Installed string    `json:"installed_version"`
	Profiles  []Slice   `json:"profiles"`
	Sessions  []Session `json:"sessions"`
	Chromes   []Chrome  `json:"chromes"`
}

// Input is where to read, and what runs.
type Input struct {
	Profiles []profile.Profile
	// Ignores is config.json's ignore_profiles (config.File.Ignores), for
	// which profile is an account's own; nil ignores none.
	Ignores func(string) bool
	Live    []sessions.Session // sessions.Live's
	// Suspended are the sessions a claude-resume placeholder holds in a
	// tmux pane (sessions.Scan's): shown, with no usage, under the
	// profile that holds their transcript. One in no profile is left out.
	Suspended  []sessions.Session
	ProcRoot   string
	CgroupRoot string
	UID        int
	Now        time.Time
	// NoTranscripts leaves the transcripts unread: no tokens, model,
	// sub-agents or labels from them. A first reading of many long
	// sessions takes seconds; this one takes none, for a screen that is
	// to show something at once.
	NoTranscripts bool
	// Home is the home directory, for each profile's .claude.json; ""
	// leaves remote control's failures unread.
	Home string
	// Installed is the installed Claude Code's version, "" when unknown.
	Installed string
	// Grants is where claude-chrome keeps which Chromes each session may
	// drive; nil reads none.
	Grants *state.Paths
	// Chromes are the Chromes config.json names, and ChromeRoots where to
	// look for them running (nil: nowhere).
	Chromes     []KnownChrome
	ChromeRoots *chromeproc.Roots
}

type reading struct {
	usec int64
	at   time.Time
}

type described struct {
	label, kind, cwd string
	at               time.Time
}

// Monitor keeps what one reading needs from the one before: the CPU time
// to work a rate out from, and how far each transcript has been read.
type Monitor struct {
	cpu         map[string]reading
	transcripts map[string]string // session ID to its transcript
	tallies     map[string]*tally // by path
	labels      map[string]described
	remote      map[string]remoteFailure // by .claude.json
	pageSize    int64
	// beforeTranscripts is called, in tests, when everything but the
	// transcripts has been read.
	beforeTranscripts func()
}

func New() *Monitor {
	return &Monitor{cpu: map[string]reading{}, transcripts: map[string]string{}, tallies: map[string]*tally{},
		labels: map[string]described{}, remote: map[string]remoteFailure{}, pageSize: int64(os.Getpagesize())}
}

// rate fills u.CPUPercent from the reading before under key, and keeps
// this one.
func (m *Monitor) rate(key string, u *Usage, now time.Time, seen map[string]bool) {
	seen[key] = true
	if prev, ok := m.cpu[key]; ok {
		// CPU time that went down is another process tree under the same
		// key, or children that have gone: no rate this time.
		if wall := now.Sub(prev.at); wall > 0 && u.CPUUsec >= prev.usec {
			pct := float64(u.CPUUsec-prev.usec) / float64(wall.Microseconds()) * 100
			u.CPUPercent = &pct
		}
	}
	m.cpu[key] = reading{usec: u.CPUUsec, at: now}
}

// readers is how many transcripts are read at once.
const readers = 8

// readAll brings the tally of every path up to date, several at a time:
// the first reading of a long session's transcript is the slow part.
func (m *Monitor) readAll(paths []string) {
	// A path once: a session running in two terminals is two sessions
	// with one transcript, and a tally is read by one reader at a time.
	sort.Strings(paths)
	uniq := paths[:0]
	for i, path := range paths {
		if i == 0 || path != paths[i-1] {
			uniq = append(uniq, path)
		}
	}
	paths = uniq
	work := make(chan func(), len(paths))
	for _, path := range paths {
		t := m.tallies[path]
		if t == nil {
			t = &tally{}
			m.tallies[path] = t
		}
		work <- func() { t.read(path) }
	}
	close(work)
	var wg sync.WaitGroup
	for range min(readers, len(paths)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for read := range work {
				read()
			}
		}()
	}
	wg.Wait()
}

// transcript finds a session's transcript in its profile, once.
func (m *Monitor) transcript(dir, id string) string {
	if path, ok := m.transcripts[id]; ok {
		if _, err := os.Stat(path); err == nil {
			return path
		}
	}
	matches, _ := filepath.Glob(filepath.Join(dir, "projects", "*", id+".jsonl"))
	if len(matches) == 0 {
		return "" // not written yet: looked for again next time
	}
	m.transcripts[id] = matches[0]
	return matches[0]
}

// relabelAfter is how long a label read from a transcript is kept.
const relabelAfter = time.Minute

// helper reports whether s is a Claude run through claude -p or the Agent
// SDK, so by a program: Claude Code registers those with an entrypoint of
// sdk-…. Its parent is no guide: a hook that runs one in
// the background has often ended by the time it is seen.
func helper(s sessions.Session) bool { return strings.HasPrefix(s.Entrypoint, "sdk-") }

// Take makes one reading.
func (m *Monitor) Take(in Input) Snapshot {
	snap := Snapshot{TakenAt: in.Now, Installed: in.Installed, Profiles: []Slice{}, Sessions: []Session{}}
	byName := map[string]profile.Profile{}
	for _, p := range in.Profiles {
		byName[p.Name] = p
	}
	procs := readProcs(in.ProcRoot)
	children := map[int][]int{}
	for _, p := range procs {
		children[p.ppid] = append(children[p.ppid], p.pid)
	}
	mains := map[int]bool{}
	inScope, helpers := map[string]int{}, map[string]int{}
	cgroups := map[int]string{}
	for _, s := range in.Live {
		mains[s.PID] = true
		cg := cgroupOf(in.ProcRoot, s.PID)
		cgroups[s.PID] = cg
		if strings.HasSuffix(cg, ".scope") {
			inScope[cg]++
			if helper(s) {
				helpers[cg]++
			}
		}
	}
	seen := map[string]bool{}
	counts := map[string]int{}
	agents := map[string][]string{}
	var paths []string
	for _, live := range in.Live {
		s := Session{Session: live, Account: byName[live.Profile].Account, UsageFrom: FromProcesses}
		s.Outdated = live.OnOldVersion(in.Installed)
		s.RemoteControl = m.remoteControl(&s, byName[live.Profile], in)
		s.Chrome = sessionChrome(in.Grants, live.ID)
		counts[live.Profile]++
		cg := cgroups[live.PID]
		own := false
		if strings.HasSuffix(cg, ".scope") {
			s.Scope = filepath.Base(cg)
			s.Limited = strings.Contains(cg, "/claude.slice/")
			s.SharedWith = inScope[cg] - 1
			s.Sharers = s.SharedWith
			if !helper(live) {
				s.Sharers -= helpers[cg]
			}
			if s.Limited && s.Sharers == 0 {
				anc, comm, ok := ancestorIn(filepath.Join(in.CgroupRoot, cg), in.ProcRoot, live.PID)
				s.OwnScope, s.Inside, s.InsideComm = ok && anc == 0, anc, comm
			}
			if u, l, ok := readCgroup(filepath.Join(in.CgroupRoot, cg)); ok && s.Limited {
				s.Limits = l
				if s.OwnScope {
					s.Usage, s.UsageFrom, own = u, FromScope, true
					m.rate("cgroup:"+cg, &s.Usage, in.Now, seen)
				} else {
					s.OOMKills = u.OOMKills
				}
			}
		}
		if !own {
			oom := s.OOMKills
			s.Usage = tree(procs, children, live.PID, mains, m.pageSize)
			s.OOMKills = oom
			m.rate("pid:"+strconv.Itoa(live.PID)+":"+procs[live.PID].start, &s.Usage, in.Now, seen)
		}
		if p, ok := byName[live.Profile]; ok && !in.NoTranscripts {
			s.Transcript = m.transcript(p.Dir, live.ID)
		}
		if s.Transcript != "" {
			agents[live.ID], _ = filepath.Glob(filepath.Join(strings.TrimSuffix(s.Transcript, ".jsonl"), "subagents", "agent-*.jsonl"))
			paths = append(append(paths, s.Transcript), agents[live.ID]...)
		}
		snap.Sessions = append(snap.Sessions, s)
	}
	owned := map[string]bool{}
	for _, s := range snap.Sessions {
		if s.OwnScope {
			owned[cgroups[s.PID]] = true
		}
	}
	for i := range snap.Sessions {
		s := &snap.Sessions[i]
		s.Counted = !s.OwnScope && owned[cgroups[s.PID]]
	}
	suspended := map[string]int{}
	for _, held := range in.Suspended {
		p, ok := byName[held.Profile]
		if !ok {
			continue
		}
		s := Session{Session: held, Account: p.Account, RemoteControl: RemoteOff}
		if in.NoTranscripts {
			s.Transcript = ""
		}
		if s.Transcript != "" {
			// Kept with the running ones', and forgotten the same way.
			m.transcripts[held.ID] = s.Transcript
			agents[held.ID], _ = filepath.Glob(filepath.Join(strings.TrimSuffix(s.Transcript, ".jsonl"), "subagents", "agent-*.jsonl"))
			paths = append(append(paths, s.Transcript), agents[held.ID]...)
		}
		suspended[held.Profile]++
		snap.Sessions = append(snap.Sessions, s)
	}
	// Everything a rate is worked out from is read by now, close to
	// in.Now: reading the transcripts, next, can take seconds.
	base := filepath.Join(in.CgroupRoot, "user.slice", "user-"+strconv.Itoa(in.UID)+".slice",
		"user@"+strconv.Itoa(in.UID)+".service", "claude.slice")
	for _, p := range in.Profiles {
		sl := Slice{Profile: p.Name, Account: p.Account, Unit: slice.UnitName(p.Name), Sessions: counts[p.Name], Suspended: suspended[p.Name], Reserved: p.Reserved(), Own: p.IsOwn(in.Ignores)}
		dir := filepath.Join(base, sl.Unit)
		if u, l, ok := readCgroup(dir); ok {
			sl.Present, sl.Usage, sl.Limits = true, u, l
			m.rate("cgroup:"+dir, &sl.Usage, in.Now, seen)
		}
		snap.Profiles = append(snap.Profiles, sl)
	}
	snap.Chromes = m.chromes(in, procs, children, inScope, seen)
	for i := range snap.Chromes {
		c := &snap.Chromes[i]
		for _, s := range snap.Sessions {
			if s.Chrome == nil {
				continue
			}
			for _, g := range s.Chrome.Granted {
				if g == c.Name {
					c.Sessions++
					break
				}
			}
			if s.Chrome.Selected && s.Chrome.Name == c.Name {
				c.Selected++
			}
		}
	}
	if m.beforeTranscripts != nil {
		m.beforeTranscripts()
	}
	m.readAll(paths)
	for i := range snap.Sessions {
		s := &snap.Sessions[i]
		live := s.Session // before anything below changes it
		if s.Transcript == "" {
			// Nothing to read a label from: a name the registry gave is
			// one that was set, and no name is none.
			sessions.Describe(&s.Session)
		}
		if s.Transcript != "" {
			t := m.tallies[s.Transcript]
			s.Model, s.Tokens = t.model, t.tokens
			if fi, err := os.Stat(s.Transcript); err == nil {
				s.ModTime, s.Size = fi.ModTime(), fi.Size()
			}
			for _, a := range agents[live.ID] {
				s.Subagents.Count++
				if fi, err := os.Stat(a); err == nil && in.Now.Sub(fi.ModTime()) < ActiveFor {
					s.Subagents.Active++
				}
				s.Subagents.Output += m.tallies[a].tokens.Output
			}
			// The label is read from the transcript's end, which is not
			// free: once a minute for each session is enough.
			d, ok := m.labels[live.ID]
			if !ok || in.Now.Sub(d.at) >= relabelAfter {
				probe := s.Session
				sessions.Describe(&probe)
				d = described{label: probe.Label, kind: probe.LabelKind, cwd: probe.Cwd, at: in.Now}
				m.labels[live.ID] = d
			}
			if live.Label == "" {
				s.Label, s.LabelKind = d.label, d.kind
			} else {
				s.LabelKind = d.kind
			}
			if s.Cwd == "" {
				s.Cwd = d.cwd
			}
		}
	}
	// What is no longer there is forgotten.
	for key := range m.cpu {
		if !seen[key] {
			delete(m.cpu, key)
		}
	}
	running := map[string]bool{}
	for _, s := range snap.Sessions {
		running[s.ID] = true
	}
	for id, path := range m.transcripts {
		if !running[id] && !in.NoTranscripts {
			delete(m.transcripts, id)
			delete(m.labels, id)
			prefix := strings.TrimSuffix(path, ".jsonl")
			for p := range m.tallies {
				if strings.HasPrefix(p, prefix) {
					delete(m.tallies, p)
				}
			}
		}
	}
	sort.SliceStable(snap.Sessions, func(i, j int) bool {
		a, b := snap.Sessions[i], snap.Sessions[j]
		if a.Profile != b.Profile {
			return a.Profile < b.Profile
		}
		if (a.State == sessions.Suspended) != (b.State == sessions.Suspended) {
			return b.State == sessions.Suspended // the running ones first
		}
		return a.StartedAt.Before(b.StartedAt)
	})
	return snap
}

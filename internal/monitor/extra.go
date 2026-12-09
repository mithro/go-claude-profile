package monitor

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/mithro/go-claude-profile/internal/chrome/state"
	"github.com/mithro/go-claude-profile/internal/chromeproc"
	"github.com/mithro/go-claude-profile/internal/profile"
)

// A session's remote control, as far as it can be told here.
const (
	RemoteOn     = "on"     // it has a remote-control session
	RemoteFailed = "failed" // it has one, and its account's remote-control login is recorded as failed
	RemoteOff    = "off"    // it has none
)

// KnownChrome is a Chrome config.json names: one claude-chrome starts.
type KnownChrome struct {
	Name    string
	Account string
	Dir     string // its user-data-dir
}

// Chrome is one Chrome config.json names, and what it uses while it runs.
type Chrome struct {
	Name    string `json:"name"`
	Account string `json:"account"`
	Dir     string `json:"user_data_dir"`
	Running bool   `json:"running"`
	PID     int    `json:"pid"`
	// Scope is the systemd scope it runs in, "" for none; its numbers
	// are the scope's when it has one of its own, else its processes'.
	Scope     string `json:"scope"`
	UsageFrom string `json:"usage_from"`
	Usage
	// Sessions is how many running sessions may drive it; Selected, how
	// many of them have selected it.
	Sessions int `json:"sessions"`
	Selected int `json:"selected"`
}

// SessionChrome is the Chrome a session may drive: the one it has
// selected, else the one granted last.
type SessionChrome struct {
	Name     string   `json:"name"`
	Selected bool     `json:"selected"`
	Granted  []string `json:"granted"`
}

// remoteFailure is what an account's .claude.json says of its remote
// control's login, kept until the file changes: it is large.
type remoteFailure struct {
	mod   time.Time
	size  int64
	until time.Time
}

// remoteFailedUntil is until when the .claude.json at path records remote
// control's login as failed; zero for not.
func (m *Monitor) remoteFailedUntil(path string) time.Time {
	fi, err := os.Stat(path)
	if err != nil {
		return time.Time{}
	}
	if c, ok := m.remote[path]; ok && c.mod.Equal(fi.ModTime()) && c.size == fi.Size() {
		return c.until
	}
	c := remoteFailure{mod: fi.ModTime(), size: fi.Size()}
	if data, err := os.ReadFile(path); err == nil {
		var keys struct {
			FailCount int64 `json:"bridgeOauthDeadFailCount"`
			ExpiresAt int64 `json:"bridgeOauthDeadExpiresAt"`
		}
		if json.Unmarshal(data, &keys) == nil && keys.FailCount > 0 && keys.ExpiresAt > 0 {
			c.until = time.UnixMilli(keys.ExpiresAt)
		}
	}
	m.remote[path] = c
	return c.until
}

// remoteControl says whether s has remote control and, if so, whether its
// account's login for it is recorded as failed.
func (m *Monitor) remoteControl(s *Session, p profile.Profile, in Input) string {
	if s.Remote == "" {
		return RemoteOff
	}
	if in.Home != "" && p.Dir != "" && in.Now.Before(m.remoteFailedUntil(p.GlobalJSON(in.Home))) {
		return RemoteFailed
	}
	return RemoteOn
}

// sessionChrome reads the session's grant; nil for none.
func sessionChrome(grants *state.Paths, id string) *SessionChrome {
	if grants == nil {
		return nil
	}
	g, err := grants.LoadGrant(id)
	if err != nil || g == nil {
		return nil
	}
	sc := &SessionChrome{Granted: []string{}}
	selected := g.Selection()
	for _, c := range g.All() {
		name := c.Name
		if name == "" {
			name = strings.TrimPrefix(strings.TrimPrefix(filepath.Base(c.Dest), "chrome-nested-"), "chrome-purpose-")
		}
		sc.Granted = append(sc.Granted, name)
		if selected != "" && c.Device == selected && !sc.Selected {
			sc.Name, sc.Selected = name, true
		}
	}
	if sc.Name == "" && len(sc.Granted) > 0 {
		sc.Name = sc.Granted[0]
	}
	return sc
}

// chromes reads every Chrome config.json names: running or not, and what
// each one that runs uses. inScope counts the sessions in each scope, whose
// scopes are theirs and not a Chrome's.
func (m *Monitor) chromes(in Input, procs map[int]proc, children map[int][]int, inScope map[string]int, seen map[string]bool) []Chrome {
	out := []Chrome{}
	if len(in.Chromes) == 0 {
		return out
	}
	var running map[string]chromeproc.Process
	if in.ChromeRoots != nil {
		running = chromeproc.Browsers(*in.ChromeRoots)
	}
	counted := map[int]bool{}
	for _, k := range in.Chromes {
		c := Chrome{Name: k.Name, Account: k.Account, Dir: k.Dir}
		p, ok := running[k.Dir]
		if !ok {
			p, ok = running[chromeproc.Realpath(k.Dir)]
		}
		// Two names for one user-data-dir are one Chrome: its numbers are
		// given to the first.
		if ok && !counted[p.PID] {
			counted[p.PID] = true
			c.Running, c.PID, c.UsageFrom = true, p.PID, FromProcesses
			cg := cgroupOf(in.ProcRoot, p.PID)
			own := false
			if strings.HasSuffix(cg, ".scope") && inScope[cg] == 0 && onlyTree(filepath.Join(in.CgroupRoot, cg), procs, children, p.PID) {
				c.Scope = filepath.Base(cg)
				if u, _, okc := readCgroup(filepath.Join(in.CgroupRoot, cg)); okc {
					c.Usage, c.UsageFrom, own = u, FromScope, true
					m.rate("cgroup:"+cg, &c.Usage, in.Now, seen)
				}
			}
			if !own {
				c.Usage = tree(procs, children, p.PID, nil, m.pageSize)
				m.rate("pid:"+strconv.Itoa(p.PID)+":"+procs[p.PID].start, &c.Usage, in.Now, seen)
			}
		}
		out = append(out, c)
	}
	return out
}

// onlyTree reports whether every process in the cgroup dir is pid or below
// it: a scope that is the Chrome's own, and not one it was started in
// with other things (a terminal's, a login's).
func onlyTree(dir string, procs map[int]proc, children map[int][]int, pid int) bool {
	data, err := os.ReadFile(filepath.Join(dir, "cgroup.procs"))
	if err != nil {
		return false
	}
	mine := map[int]bool{}
	for queue := []int{pid}; len(queue) > 0; queue = queue[1:] {
		if !mine[queue[0]] {
			mine[queue[0]] = true
			queue = append(queue, children[queue[0]]...)
		}
	}
	for _, f := range strings.Fields(string(data)) {
		if n, err := strconv.Atoi(f); err != nil || !mine[n] {
			return false
		}
	}
	return true
}

// ancestorIn is the nearest process above pid (its parent, the parent's
// parent, … up to pid 1) that is in the cgroup dir, with its command name:
// pid was started inside that cgroup by it (a tmux server started from
// another Claude, whose scope its panes are in), so the cgroup is not
// pid's own. 0 for none. The parents are read from procRoot now, not from
// an earlier walk: a process forked since, or one left by pid's tree and
// given to pid 1, is never an ancestor, so neither counts. ok is false
// when the cgroup's processes cannot be read.
func ancestorIn(dir, procRoot string, pid int) (anc int, comm string, ok bool) {
	data, err := os.ReadFile(filepath.Join(dir, "cgroup.procs"))
	if err != nil {
		return 0, "", false
	}
	in := map[int]bool{}
	for _, f := range strings.Fields(string(data)) {
		n, err := strconv.Atoi(f)
		if err != nil {
			return 0, "", false
		}
		in[n] = true
	}
	seen := map[int]bool{pid: true}
	for p := parentOf(procRoot, pid); p > 0 && !seen[p]; p = parentOf(procRoot, p) {
		if in[p] {
			return p, commOf(procRoot, p), true
		}
		seen[p] = true
	}
	return 0, "", true
}

// parentOf is pid's parent as /proc says it now; 0 when it cannot be read.
func parentOf(procRoot string, pid int) int {
	data, err := os.ReadFile(filepath.Join(procRoot, strconv.Itoa(pid), "stat"))
	if err != nil {
		return 0
	}
	i := bytes.LastIndexByte(data, ')')
	if i < 0 {
		return 0
	}
	f := strings.Fields(string(data[i+1:]))
	if len(f) < 2 {
		return 0
	}
	n, _ := strconv.Atoi(f[1])
	return n
}

// commOf is pid's command name, from its stat line; "" when it cannot be
// read.
func commOf(procRoot string, pid int) string {
	data, err := os.ReadFile(filepath.Join(procRoot, strconv.Itoa(pid), "stat"))
	if err != nil {
		return ""
	}
	i, j := bytes.IndexByte(data, '('), bytes.LastIndexByte(data, ')')
	if i < 0 || j < i {
		return ""
	}
	return string(data[i+1 : j])
}

package cli

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/mithro/go-claude-profile/internal/launch"
	"github.com/mithro/go-claude-profile/internal/monitor"
	"github.com/mithro/go-claude-profile/internal/profile"
	"github.com/mithro/go-claude-profile/internal/sessions"
	"github.com/mithro/go-claude-profile/internal/slice"
	"github.com/mithro/go-claude-profile/internal/tui"
	"github.com/mithro/go-claude-profile/internal/usage"
)

const limitsUsage = "usage: %s limits SESSION-UUID|SESSION-NAME|GENERATED-TITLE|PID [PROPERTY=VALUE…]"

func init() {
	register(command{"limits", "show or change a running session's own limits, live, until it ends: limits SESSION [PROPERTY=VALUE…]", cmdLimits})
}

func cmdLimits(args []string, d Deps) int {
	if len(args) == 1 && (args[0] == "-h" || args[0] == "--help") {
		fmt.Fprintf(d.Stdout, limitsUsage+"\nproperties: %s\n", toolName, strings.Join(slice.Props, ", "))
		return exitOK
	}
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		return fail(d, usage.Errorf(limitsUsage, toolName))
	}
	// The pairs are checked before anything is looked up: a mistake in
	// one is the caller's, whatever the session.
	values := map[string]string{}
	for _, pair := range args[1:] {
		k, v, ok := strings.Cut(pair, "=")
		if !ok {
			return fail(d, usage.Errorf("%q is not PROPERTY=VALUE", pair))
		}
		if _, dup := values[k]; dup {
			return fail(d, usage.Errorf("%s is given twice", k))
		}
		norm, err := parseLimit(k, v)
		if err != nil {
			return fail(d, usage.Errorf("%v", err))
		}
		values[k] = norm
	}
	w, err := load(d)
	if err != nil {
		return fail(d, err)
	}
	s, err := findOneActive(d, w, args[0])
	if err != nil {
		return fail(d, err)
	}
	ms, sl, err := limitsOf(d, w, s)
	if err != nil {
		return fail(d, err)
	}
	if len(values) == 0 {
		in, of := ms.Limits.Props(), sl.Limits.Props()
		fmt.Fprintf(d.Stdout, "%-13s  %-10s  %s\n", "", "session", "profile's slice")
		for _, k := range slice.Props {
			fmt.Fprintf(d.Stdout, "%-13s  %-10s  %s\n", k, in[k], of[k])
		}
		return exitOK
	}
	note, err := setLimits(d, ms, values)
	if err != nil {
		return fail(d, err)
	}
	fmt.Fprintln(d.Stdout, note)
	return exitOK
}

// parseLimit is a value typed for a limit, checked and written as
// systemctl set-property takes it, with its unit and at least its floor
// (slice.ParseLiveLimit, which the screens' form checks with too).
func parseLimit(prop, value string) (string, error) { return slice.ParseLiveLimit(prop, value) }

// limitsOf is the running session s as the monitor reads it (its scope and
// the limits in force) and its profile's slice, or why its limits cannot be
// changed: only a session in a scope of its own, inside claude-profile's
// slices, has limits that are its alone. Its own is a scope whose processes
// are all the session's process and those below it (monitor.Session's
// OwnScope), whatever systemd named it: a tmux server started from another
// Claude puts its panes' sessions in that Claude's scope. Found by its ID
// among the running sessions, with no transcript read.
func limitsOf(d Deps, w *world, s sessions.Session) (monitor.Session, monitor.Slice, error) {
	title := s.Label
	if title == "" {
		title = s.ID
	}
	if p, ok := profile.Find(w.profiles, s.Profile); !ok {
		return monitor.Session{}, monitor.Slice{}, errors.New("unknown profile " + s.Profile)
	} else if p.Reserved() {
		return monitor.Session{}, monitor.Slice{}, errors.New(s.Profile + " " + tui.ReservedNote)
	}
	snap := monitor.New().Take(monitor.Input{Profiles: w.profiles, Live: sessions.Live(w.profiles, d.ProcRoot, nil),
		ProcRoot: d.ProcRoot, CgroupRoot: d.CgroupRoot, UID: d.UID, Now: time.Now(), NoTranscripts: true})
	i := slices.IndexFunc(snap.Sessions, func(m monitor.Session) bool { return m.ID == s.ID && m.Profile == s.Profile })
	if i < 0 {
		return monitor.Session{}, monitor.Slice{}, fmt.Errorf("limits: %s is not running", title)
	}
	ms := snap.Sessions[i]
	if ms.Label == "" {
		ms.Label = s.Label
	}
	switch {
	case ms.Scope == "" || !ms.Limited:
		return monitor.Session{}, monitor.Slice{}, fmt.Errorf("limits: %s has no scope of its own in its profile's slice (started outside claude-profile)", title)
	case ms.SharedWith > 0:
		return monitor.Session{}, monitor.Slice{}, fmt.Errorf("limits: %s shares its scope with %d other session(s), whose limits these are too", title, ms.SharedWith)
	case len(ms.Others) > 0:
		pids := make([]string, 0, min(len(ms.Others), 4))
		for _, pid := range ms.Others[:min(len(ms.Others), 3)] {
			pids = append(pids, strconv.Itoa(pid))
		}
		if len(ms.Others) > 3 {
			pids = append(pids, "…")
		}
		return monitor.Session{}, monitor.Slice{}, fmt.Errorf("limits: %s's scope %s also holds processes it did not start (PID %s), whose limits these are too",
			title, ms.Scope, strings.Join(pids, ", "))
	case !ms.OwnScope:
		return monitor.Session{}, monitor.Slice{}, fmt.Errorf("limits: %s's scope %s cannot be told to hold only its processes (its cgroup.procs cannot be read)", title, ms.Scope)
	}
	var sl monitor.Slice
	if j := slices.IndexFunc(snap.Profiles, func(p monitor.Slice) bool { return p.Profile == s.Profile }); j >= 0 {
		sl = snap.Profiles[j]
	}
	return ms, sl, nil
}

// setLimits gives the running session s's scope the values (by property,
// as parseLimit writes them) until it ends: systemctl --user set-property
// --runtime, the properties in sorted order. It says what was done in one
// line.
func setLimits(d Deps, s monitor.Session, values map[string]string) (string, error) {
	if s.Scope == "" {
		return "", errors.New("limits: the session has no scope of its own")
	}
	if len(values) == 0 {
		return "", errors.New("limits: nothing to change")
	}
	argv := []string{"systemctl", "--user", "set-property", "--runtime", s.Scope}
	var said []string
	for _, k := range slices.Sorted(maps.Keys(values)) {
		v, err := parseLimit(k, values[k])
		if err != nil {
			return "", err
		}
		said = append(said, k+"="+v)
		if k == "CPUQuota" && v == slice.Infinity {
			v = "" // systemctl takes no CPUQuota=infinity: empty is none
		}
		argv = append(argv, k+"="+v)
	}
	var out, errb bytes.Buffer
	if err := d.Run(argv, launch.EnvList(d.Env), nil, &out, &errb); err != nil {
		msg := strings.TrimSpace(errb.String())
		if msg == "" {
			msg = err.Error()
		}
		return "", fmt.Errorf("limits: %s", msg)
	}
	title := s.Label
	if title == "" {
		title = s.ID
	}
	return "limits of " + title + ": " + strings.Join(said, " "), nil
}

// limitsForm is what L in a screen opens: the limits form of the session
// with the values in force and its profile's slice's, or, when its limits
// cannot be changed, MsgDone with the reason.
func limitsForm(d Deps, a tui.Action) any {
	w, err := load(d)
	if err == nil {
		var ms monitor.Session
		var sl monitor.Slice
		if ms, sl, err = limitsOf(d, w, a.Session); err == nil {
			return tui.MsgLimitsForm{Session: a.Session, Profile: a.Profile, Scope: ms.Scope, Values: ms.Limits.Props(), Slice: sl.Limits.Props()}
		}
	}
	return tui.MsgDone{Session: a.Session.ID, Note: err.Error()}
}

// applyLimits is the form's Enter: the session is found again, as it may
// have ended, moved or been restarted since the form opened, and its scope
// checked again to be its own and the one the form was filled from.
func applyLimits(d Deps, a tui.Action) (string, error) {
	w, err := load(d)
	if err != nil {
		return "", err
	}
	ms, _, err := limitsOf(d, w, a.Session)
	if err != nil {
		return "", err
	}
	if ms.Scope != a.Scope {
		return "", errors.New("limits: the session restarted; open the form again")
	}
	return setLimits(d, ms, a.Limits)
}

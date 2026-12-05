package state

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
)

// Granted is one Chrome a session may drive.
type Granted struct {
	Name   string `json:"name,omitempty"`
	Dest   string `json:"dest"`
	Device string `json:"device"`
}

// Grant is the record that a session may drive some Chromes. Dest, Device
// and Selected are the Python's format (one Chrome; Selected: this session
// has selected it); claude-chrome adds the Chrome's Name, the other
// Chromes granted to the same session, and which deviceId was selected.
type Grant struct {
	Dest     string `json:"dest"`
	Device   string `json:"device"`
	Selected bool   `json:"selected"`
	Name     string `json:"name,omitempty"`
	// SelectedDevice is the deviceId the session selected last; "" with
	// Selected set means Device (a grant the Python wrote).
	SelectedDevice string    `json:"selected_device,omitempty"`
	Others         []Granted `json:"others,omitempty"`
}

// All lists every Chrome granted, the latest first.
func (g *Grant) All() []Granted {
	out := []Granted{{Name: g.Name, Dest: g.Dest, Device: g.Device}}
	return append(out, g.Others...)
}

// Devices lists the granted deviceIds.
func (g *Grant) Devices() []string {
	var out []string
	for _, c := range g.All() {
		if c.Device != "" && !slices.Contains(out, c.Device) {
			out = append(out, c.Device)
		}
	}
	return out
}

// Selection is the granted deviceId the session has selected, "" when it
// has selected none of them.
func (g *Grant) Selection() string {
	if !g.Selected {
		return ""
	}
	d := g.SelectedDevice
	if d == "" {
		d = g.Device
	}
	if slices.Contains(g.Devices(), d) {
		return d
	}
	return ""
}

var sessionRE = regexp.MustCompile(`^[A-Za-z0-9-]+$`)

// GrantFile is the session's grant file; "" for a session id that cannot
// name one.
func (p Paths) GrantFile(sid string) string {
	if !sessionRE.MatchString(sid) {
		return ""
	}
	return filepath.Join(p.GrantsDir(), sid+".json")
}

// LoadGrant reads a session's grant; nil, nil when it has none. A grant
// that cannot be read is an error, never "no grant".
func (p Paths) LoadGrant(sid string) (*Grant, error) {
	path := p.GrantFile(sid)
	if path == "" {
		return nil, nil
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var g Grant
	if err := json.Unmarshal(data, &g); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return &g, nil
}

// grantsLock is held around every read-modify-write of a grant, by
// claude-chrome and its hook alike, so that one never writes back what
// another removed meanwhile (a stop's Revoke, a select_browser's result).
func (p Paths) grantsLock() (*Lock, error) {
	if err := MkPrivateDir(p.GrantsDir()); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(p.GrantsDir(), ".lock"), os.O_CREATE|os.O_WRONLY|syscall.O_CLOEXEC, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		f.Close()
		return nil, err
	}
	return &Lock{f}, nil
}

// UpdateGrant writes f's answer as session sid's grant (nil deletes it),
// holding the grants lock. f gets the grant as read under the lock, nil for
// none, and may change it in place and return it. Nothing is written when
// both are nil.
func (p Paths) UpdateGrant(sid string, f func(g *Grant) *Grant) error {
	if p.GrantFile(sid) == "" {
		return nil
	}
	lock, err := p.grantsLock()
	if err != nil {
		return err
	}
	defer lock.Release()
	g, err := p.LoadGrant(sid)
	if err != nil {
		return err
	}
	next := f(g)
	if g == nil && next == nil {
		return nil
	}
	return p.saveGrant(sid, next)
}

// SaveGrant writes a session's grant; nil deletes it.
func (p Paths) SaveGrant(sid string, g *Grant) error {
	if _, err := os.Stat(p.GrantsDir()); g == nil && errors.Is(err, fs.ErrNotExist) {
		return nil // nothing to delete; SessionStart makes no directory
	}
	return p.UpdateGrant(sid, func(*Grant) *Grant { return g })
}

func (p Paths) saveGrant(sid string, g *Grant) error {
	path := p.GrantFile(sid)
	if path == "" {
		return nil
	}
	if g == nil {
		err := os.Remove(path)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	if err := MkPrivateDir(p.GrantsDir()); err != nil {
		return err
	}
	return writeJSON(path, g)
}

// GrantChrome records that session sid may drive the Chrome in dest with
// device, keeping the other Chromes it was granted; the session has to
// select a browser again.
func (p Paths) GrantChrome(sid, name, dest, device string) error {
	return p.UpdateGrant(sid, func(g *Grant) *Grant {
		var others []Granted
		if g != nil {
			for _, c := range g.All() {
				if c.Dest != dest && c.Device != device {
					others = append(others, c)
				}
			}
		}
		return &Grant{Dest: dest, Device: device, Name: name, Others: others}
	})
}

// RevokeSession removes the Chrome in dest from session sid's grant (the
// whole grant when it was the only one).
func (p Paths) RevokeSession(sid, dest string) error {
	return p.UpdateGrant(sid, func(g *Grant) *Grant {
		if g == nil {
			return nil
		}
		return without(g, dest)
	})
}

// without is g without the Chrome in dest; nil when nothing is left.
func without(g *Grant, dest string) *Grant {
	var keep []Granted
	for _, c := range g.All() {
		if c.Dest != dest {
			keep = append(keep, c)
		}
	}
	if len(keep) == len(g.All()) {
		return g
	}
	if len(keep) == 0 {
		return nil
	}
	out := &Grant{Dest: keep[0].Dest, Device: keep[0].Device, Name: keep[0].Name, Others: keep[1:]}
	if sel := g.Selection(); sel != "" && slices.Contains(out.Devices(), sel) {
		out.Selected, out.SelectedDevice = true, sel
	}
	return out
}

// Deselect keeps every session's grant of the Chrome in dest but clears
// its selection where it is selected: after a restart a session has to
// select it again before it drives it.
func (p Paths) Deselect(dest string) error {
	return p.eachGrant(func(g *Grant) *Grant {
		sel := g.Selection()
		for _, c := range g.All() {
			if c.Dest == dest && sel != "" && c.Device == sel {
				out := *g
				out.Selected, out.SelectedDevice = false, ""
				return &out
			}
		}
		return g
	})
}

// Revoke removes the Chrome in dest from every session's grant; dest ""
// deletes every grant.
func (p Paths) Revoke(dest string) error {
	return p.eachGrant(func(g *Grant) *Grant {
		if dest == "" {
			return nil
		}
		return without(g, dest)
	})
}

// eachGrant replaces every session's grant with f's answer, under the
// grants lock; an answer that is the same grant writes nothing.
func (p Paths) eachGrant(f func(g *Grant) *Grant) error {
	if _, err := os.Stat(p.GrantsDir()); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	lock, err := p.grantsLock()
	if err != nil {
		return err
	}
	defer lock.Release()
	entries, err := os.ReadDir(p.GrantsDir())
	if err != nil {
		return err
	}
	var errs []error
	for _, e := range entries {
		sid, ok := strings.CutSuffix(e.Name(), ".json")
		if !ok || p.GrantFile(sid) == "" {
			continue
		}
		g, err := p.LoadGrant(sid)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if g == nil {
			continue
		}
		if next := f(g); next != g {
			errs = append(errs, p.saveGrant(sid, next))
		}
	}
	return errors.Join(errs...)
}

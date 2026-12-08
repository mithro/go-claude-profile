// Package menu is the profiles grouped by account, as list prints them
// and the pickers show them, and what the profile picker remembers
// between runs. It asks nothing and reads no terminal.
package menu

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/mithro/go-claude-profile/internal/config"
	"github.com/mithro/go-claude-profile/internal/profile"
	"github.com/mithro/go-claude-profile/internal/xdg"
)

// Kind is what choosing an item does.
type Kind int

const (
	KindProfile Kind = iota // launch in a profile
	KindNew                 // create a profile, then launch in it
)

// Item is one choice.
type Item struct {
	Kind    Kind
	Profile string // KindProfile
	Account string // KindNew: the account to log in as ("" for any)
}

// Key identifies an item across runs, for remembering the last choice.
func (i Item) Key() string {
	switch i.Kind {
	case KindProfile:
		return "profile:" + i.Profile
	default:
		return "new:" + i.Account
	}
}

// Entry is an item with its label.
type Entry struct {
	Label string
	Item  Item
	// Reserved: the entry is shown but cannot be chosen (the profile
	// reserved for Claude Desktop).
	Reserved bool
}

// Group is the entries for one account.
type Group struct {
	Heading string
	// Account is the account the group is for: "" for "not logged in".
	Account string
	Entries []Entry
	// Style, if set, is the escape sequence the heading is printed in
	// (see Colourise).
	Style string
}

// Colourise gives each account's heading its colour: xterm is the
// account's xterm-256 colour. Only for a terminal: the list command prints
// the sequence as it is.
func Colourise(groups []Group, xterm func(account string) int) {
	for i, g := range groups {
		if n := xterm(g.Account); g.Account != "" && n > 0 {
			groups[i].Style = fmt.Sprintf("\x1b[1;38;5;%dm", n)
		}
	}
}

// Title is the heading as printed: in its colour, if it has one.
func (g Group) Title() string {
	if g.Style == "" {
		return g.Heading
	}
	return g.Style + g.Heading + "\x1b[0m"
}

// Build groups the profiles by account: logged-in accounts (sorted), then
// config.json's pinned accounts that have no profile, then "not logged in".
func Build(profiles []profile.Profile, cfg *config.File) []Group {
	byAccount := map[string][]profile.Profile{}
	display := map[string]string{}
	var loggedOut []profile.Profile
	for _, p := range profiles {
		if p.Account == "" {
			loggedOut = append(loggedOut, p)
			continue
		}
		key := strings.ToLower(p.Account)
		byAccount[key] = append(byAccount[key], p)
		if _, ok := display[key]; !ok {
			display[key] = p.Account
		}
	}
	var groups []Group
	for _, key := range slices.Sorted(maps.Keys(byAccount)) {
		g := Group{Heading: display[key], Account: display[key]}
		for _, p := range byAccount[key] {
			g.Entries = append(g.Entries, profileEntry(p))
		}
		g.Entries = append(g.Entries, newEntry(display[key]))
		groups = append(groups, g)
	}
	pinned := map[string]bool{}
	for _, acct := range cfg.AccountEmails() {
		key := strings.ToLower(acct)
		if _, ok := byAccount[key]; ok || pinned[key] {
			continue
		}
		pinned[key] = true
		groups = append(groups, Group{Heading: acct + "  (no profile yet)", Account: acct, Entries: []Entry{newEntry(acct)}})
	}
	g := Group{Heading: "not logged in"}
	for _, p := range loggedOut {
		g.Entries = append(g.Entries, profileEntry(p))
	}
	g.Entries = append(g.Entries, newEntry(""))
	return append(groups, g)
}

func profileEntry(p profile.Profile) Entry {
	label := fmt.Sprintf("%-16s %s", p.Name, p.Dir)
	if p.Mismatch() {
		label += "  !! expected " + p.Expected
	}
	if p.Note != "" {
		label += "  (" + p.Note + ")"
	}
	if p.Reserved() {
		label += "  (" + profile.ReservedNote + ")"
	}
	if p.Twin != "" {
		label += "  !! also on disk as " + p.Twin + ": remove or merge one"
	}
	return Entry{Label: label, Item: Item{Kind: KindProfile, Profile: p.Name}, Reserved: p.Reserved()}
}

func newEntry(account string) Entry {
	label := "+ new profile"
	if account != "" {
		label += " for " + account
	}
	return Entry{Label: label, Item: Item{Kind: KindNew, Account: account}}
}

// StatePath is where the picker's last choice is remembered. A relative
// XDG_STATE_HOME is ignored (xdg.Dir): the file is written after a launch
// has changed directory, and must be the one the picker reads.
func StatePath(env map[string]string, home string) string {
	base := xdg.Dir(env, "XDG_STATE_HOME", filepath.Join(home, ".local", "state"))
	return filepath.Join(base, "claude-profile", "last.json")
}

// State is what is remembered between runs, for the whole machine and for
// each terminal: the last choice, what was done in each choice (a new
// session or a resume), and where sessions were last started (this window
// or a new tmux window). The machine's is Last, Did and Window; each
// terminal's is in Terminals, by Place.Key. Older versions wrote and read
// only the machine's, and ignore the rest (and so drop Terminals when they
// write the file).
type State struct {
	Last      string               `json:"last"`
	Did       map[string]string    `json:"did,omitempty"`
	Window    string               `json:"window,omitempty"`
	Terminals map[string]*Terminal `json:"terminals,omitempty"`
}

// Terminal is what is remembered of one terminal: the same as the
// machine's, with what tells this terminal apart from a later one given
// the same name (Guard, Place.Guard) and when it was last written (Time,
// Unix seconds), which says which records go first when there are too
// many (Prune).
type Terminal struct {
	Guard  string            `json:"guard"`
	Time   int64             `json:"time"`
	Last   string            `json:"last,omitempty"`
	Did    map[string]string `json:"did,omitempty"`
	Window string            `json:"window,omitempty"`
}

// Place is the terminal a launch is typed at. Key names it (a tmux pane,
// or a terminal device); Guard is what changes when the name is given to
// another terminal (the process whose life is the terminal's, with its
// start time): a record whose Guard is not the terminal's now is another
// terminal's, and is not read. The zero Place is no terminal that can be
// told apart: only the machine's record is read and written.
type Place struct {
	Key, Guard string
}

// MaxTerminals is how many terminals' records are kept: past it, the ones
// written longest ago go (Prune).
const MaxTerminals = 64

// Seen is what the picker starts from at one place: the terminal's
// record where it has one, else the machine's, value by value.
type Seen struct {
	Last   string
	Did    map[string]string // row key → what was done there
	Window string
}

// At is what is remembered for the place p: each value from p's own
// record when it has one, else from the machine's. Did is the machine's
// with p's laid over it, so a row p never chose repeats what was last
// done in it anywhere.
func (st State) At(p Place) Seen {
	s := Seen{Last: st.Last, Did: maps.Clone(st.Did), Window: st.Window}
	if s.Did == nil {
		s.Did = map[string]string{}
	}
	t := st.terminal(p)
	if t == nil {
		return s
	}
	s.Last = cmp.Or(t.Last, s.Last)
	s.Window = cmp.Or(t.Window, s.Window)
	maps.Copy(s.Did, t.Did)
	return s
}

// terminal is p's record, nil when it has none (or one that is another
// terminal's: Guard).
func (st State) terminal(p Place) *Terminal {
	if p.Key == "" {
		return nil
	}
	if t := st.Terminals[p.Key]; t != nil && t.Guard == p.Guard {
		return t
	}
	return nil
}

// Remember records a choice for the machine and for the place p, at now:
// last is the row chosen and did what was done in it ("" for neither),
// window where the picker's Tab switch stood ("" when it was not shown).
// A record p's Key holds for another terminal is replaced.
func (st *State) Remember(p Place, now time.Time, last, did, window string) {
	set := func(l *string, d map[string]string, w *string) {
		if last != "" {
			*l = last
			if did != "" {
				d[last] = did
			}
		}
		if window != "" {
			*w = window
		}
	}
	if st.Did == nil {
		st.Did = map[string]string{}
	}
	set(&st.Last, st.Did, &st.Window)
	if p.Key == "" {
		return
	}
	t := st.terminal(p)
	if t == nil {
		t = &Terminal{Guard: p.Guard}
		if st.Terminals == nil {
			st.Terminals = map[string]*Terminal{}
		}
		st.Terminals[p.Key] = t
	}
	if t.Did == nil {
		t.Did = map[string]string{}
	}
	t.Time = now.Unix()
	set(&t.Last, t.Did, &t.Window)
}

// Prune drops the records of terminals that are gone (gone reports it of
// a place), then, past keep, the ones written longest ago.
func (st *State) Prune(gone func(Place) bool, keep int) {
	maps.DeleteFunc(st.Terminals, func(key string, t *Terminal) bool {
		return t == nil || gone(Place{Key: key, Guard: t.Guard})
	})
	if len(st.Terminals) <= keep {
		return
	}
	keys := slices.SortedFunc(maps.Keys(st.Terminals), func(a, b string) int {
		// Newest first; the key breaks a tie, so the same file prunes the same.
		return cmp.Or(cmp.Compare(st.Terminals[b].Time, st.Terminals[a].Time), strings.Compare(a, b))
	})
	for _, key := range keys[keep:] {
		delete(st.Terminals, key)
	}
}

// presetKey is how a file written when there were launch presets names
// one, as the last choice or in Did: such a key is not read.
const presetKey = "config:"

// LoadState returns what is remembered; the zero State if nothing is, or
// if the file does not parse. What an older file says of a launch preset
// (presetKey) is left out, and so is gone at the next update. SaveState never leaves half a file, so one
// that does not parse was written by something else and holds nothing to
// keep: the next update replaces it.
func LoadState(path string) State {
	var st State
	if data, err := os.ReadFile(path); err == nil {
		if json.Unmarshal(data, &st) != nil {
			st = State{}
		}
	}
	if st.Did == nil {
		st.Did = map[string]string{}
	}
	notPreset := func(last *string, did map[string]string) {
		if strings.HasPrefix(*last, presetKey) {
			*last = ""
		}
		maps.DeleteFunc(did, func(key, _ string) bool { return strings.HasPrefix(key, presetKey) })
	}
	notPreset(&st.Last, st.Did)
	for _, t := range st.Terminals {
		if t != nil {
			notPreset(&t.Last, t.Did)
		}
	}
	return st
}

// SaveState remembers st. The file is replaced, not written over (a
// temporary file beside it, renamed into place), so a reader sees the
// state before or the state after and never half of one. A file that
// exists keeps its mode. To change what is remembered, use UpdateState.
func SaveState(path string, st State) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	data, err := json.Marshal(st)
	if err != nil {
		return err
	}
	mode := fs.FileMode(0o600)
	if fi, err := os.Stat(path); err == nil {
		mode = fi.Mode().Perm()
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(append(data, '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// UpdateState changes what is remembered: change gets the state as it is on
// disk and alters it in place. The read, the change and the write are done
// holding a lock (path + ".lock", beside the file), so that programs
// started together each add to what the others wrote and none writes back
// a state from before them. The lock is waited for only for lockWait:
// after that nothing is changed and the error names the lock. change is
// then not called.
func UpdateState(path string, change func(st *State)) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	lock, err := lockState(path + ".lock")
	if err != nil {
		return err
	}
	defer lock.Close() // closing the file releases the lock
	st := LoadState(path)
	change(&st)
	return SaveState(path, st)
}

// lockWait is how long UpdateState waits for another program's update,
// which takes milliseconds: a launch is never held up for longer.
// lockBusy is called each time the lock is found held (for the tests).
var (
	lockWait = time.Second
	lockBusy = func() {}
)

// lockState takes the exclusive lock on the file at path, making it if it
// is not there (it is never removed: removing it would let two hold "the"
// lock on two files). It asks without waiting, again every few
// milliseconds, so that a lock that is not released cannot hang a launch.
func lockState(path string) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|syscall.O_CLOEXEC, 0o600)
	if err != nil {
		return nil, err
	}
	deadline := time.Now().Add(lockWait)
	for {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return f, nil
		}
		if errors.Is(err, syscall.EINTR) {
			continue
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) {
			f.Close()
			return nil, fmt.Errorf("lock %s: %w", path, err)
		}
		lockBusy()
		if !time.Now().Before(deadline) {
			f.Close()
			return nil, fmt.Errorf("%s is held by another claude-profile", path)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

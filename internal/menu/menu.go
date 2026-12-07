// Package menu is the profiles and configs grouped by account, as list
// prints them and the picker shows them; the numbered questions migrate
// asks on the terminal; and what the picker remembers between runs.
package menu

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/mithro/go-claude-profile/internal/config"
	"github.com/mithro/go-claude-profile/internal/profile"
)

// Kind is what choosing an item does.
type Kind int

const (
	KindProfile Kind = iota // launch in a profile
	KindConfig              // launch with a config
	KindNew                 // create a profile, then launch in it
)

// Item is one choice.
type Item struct {
	Kind    Kind
	Profile string // KindProfile, KindConfig
	Config  string // KindConfig
	Account string // KindNew: the account to log in as ("" for any)
}

// Key identifies an item across runs, for remembering the last choice.
func (i Item) Key() string {
	switch i.Kind {
	case KindProfile:
		return "profile:" + i.Profile
	case KindConfig:
		return "config:" + i.Config
	default:
		return "new:" + i.Account
	}
}

// Entry is an item with its label.
type Entry struct {
	Label string
	Item  Item
	// Reserved: the entry is shown but cannot be chosen (the profile
	// reserved for Claude Desktop, and a config that names it).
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

// ErrCancelled is returned when the user quits one of the questions asked
// in lines: migrate's, or the NAME asked after the picker.
var ErrCancelled = errors.New("cancelled")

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
			g.Entries = append(g.Entries, profileEntries(p, cfg)...)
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
		g.Entries = append(g.Entries, profileEntries(p, cfg)...)
	}
	g.Entries = append(g.Entries, newEntry(""))
	return append(groups, g)
}

func profileEntries(p profile.Profile, cfg *config.File) []Entry {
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
	entries := []Entry{{Label: label, Item: Item{Kind: KindProfile, Profile: p.Name}, Reserved: p.Reserved()}}
	for _, name := range cfg.ConfigNames() {
		if cfg.Configs[name].Profile == p.Name {
			entries = append(entries, Entry{Label: "  " + name + "  (config)", Item: Item{Kind: KindConfig, Profile: p.Name, Config: name}, Reserved: p.Reserved()})
		}
	}
	return entries
}

func newEntry(account string) Entry {
	label := "+ new profile"
	if account != "" {
		label += " for " + account
	}
	return Entry{Label: label, Item: Item{Kind: KindNew, Account: account}}
}

// Choose prints the groups to w, each entry with a number, and reads a
// choice from br. note, if any, is printed above them. A reserved entry is
// printed without a number and cannot be chosen.
func Choose(groups []Group, br *bufio.Reader, w io.Writer, note string) (Item, error) {
	if note != "" {
		fmt.Fprintln(w, note)
	}
	var items []Item
	for _, g := range groups {
		fmt.Fprintln(w, g.Title())
		for _, e := range g.Entries {
			if e.Reserved {
				fmt.Fprintf(w, "       %s\n", e.Label)
				continue
			}
			items = append(items, e.Item)
			fmt.Fprintf(w, "  %3d) %s\n", len(items), e.Label)
		}
	}
	for {
		fmt.Fprintf(w, "Choose 1-%d, q to quit: ", len(items))
		line, err := br.ReadString('\n')
		ans := strings.TrimSpace(line)
		if ans == "" || ans == "q" {
			return Item{}, ErrCancelled // EOF or a read error is not a choice either
		}
		if n, convErr := strconv.Atoi(ans); convErr == nil && n >= 1 && n <= len(items) {
			return items[n-1], nil
		}
		fmt.Fprintf(w, "%q is not a choice.\n", ans)
		if err != nil {
			return Item{}, ErrCancelled
		}
	}
}

// Prompt asks a question and returns the trimmed answer; an empty answer
// cancels.
func Prompt(br *bufio.Reader, w io.Writer, question string) (string, error) {
	fmt.Fprint(w, question)
	line, _ := br.ReadString('\n')
	ans := strings.TrimSpace(line)
	if ans == "" {
		return "", ErrCancelled
	}
	return ans, nil
}

// StatePath is where the picker's last choice is remembered. A relative
// XDG_STATE_HOME is ignored, as the XDG Base Directory specification says
// ("If an implementation encounters a relative path in any of these
// variables it should consider the path invalid and ignore it"): the file
// is written after a launch has changed directory, and must be the one
// the picker reads.
func StatePath(env map[string]string, home string) string {
	base := env["XDG_STATE_HOME"]
	if !filepath.IsAbs(base) {
		base = filepath.Join(home, ".local", "state")
	}
	return filepath.Join(base, "claude-profile", "last.json")
}

// State is what is remembered between runs: the last choice, what was done
// in each choice (a new session or a resume), and where sessions were last
// started (this window or a new tmux window). Older versions wrote and read
// only Last, and ignore the rest.
type State struct {
	Last   string            `json:"last"`
	Did    map[string]string `json:"did,omitempty"`
	Window string            `json:"window,omitempty"`
}

// LoadState returns what is remembered; the zero State if nothing is, or
// if the file does not parse. SaveState never leaves half a file, so one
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

// Package menu is the interactive profile chooser: a numbered list on the
// terminal, grouped by account.
package menu

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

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
// account's xterm-256 colour. Only for a terminal: Choose and the list
// command print the sequence as it is.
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

// ErrCancelled is returned when the user quits the menu.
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

// Choose prints the menu to w and reads a choice from br. def is the key of
// the item Enter chooses. note, if any, is printed above the menu. A
// reserved entry is printed without a number and cannot be chosen.
func Choose(groups []Group, br *bufio.Reader, w io.Writer, note, def string) (Item, error) {
	if note != "" {
		fmt.Fprintln(w, note)
	}
	var items []Item
	defNum := 0
	for _, g := range groups {
		fmt.Fprintln(w, g.Title())
		for _, e := range g.Entries {
			if e.Reserved {
				fmt.Fprintf(w, "       %s\n", e.Label)
				continue
			}
			items = append(items, e.Item)
			if e.Item.Key() == def {
				defNum = len(items)
			}
			fmt.Fprintf(w, "  %3d) %s\n", len(items), e.Label)
		}
	}
	for {
		if defNum > 0 {
			fmt.Fprintf(w, "Choose 1-%d [%d], q to quit: ", len(items), defNum)
		} else {
			fmt.Fprintf(w, "Choose 1-%d, q to quit: ", len(items))
		}
		line, err := br.ReadString('\n')
		ans := strings.TrimSpace(line)
		if err != nil && ans == "" {
			return Item{}, ErrCancelled // EOF or a read error is not a choice, not even the default
		}
		switch {
		case ans == "q":
			return Item{}, ErrCancelled
		case ans == "" && defNum > 0:
			return items[defNum-1], nil
		case ans == "":
			return Item{}, ErrCancelled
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

// StatePath is where the last choice is remembered.
func StatePath(env map[string]string, home string) string {
	base := env["XDG_STATE_HOME"]
	if base == "" {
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

// LoadState returns what is remembered; the zero State if nothing is.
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

// SaveState remembers st.
func SaveState(path string, st State) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	data, err := json.Marshal(st)
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(data, '\n'), 0o600)
}

// LoadLast returns the remembered choice's key, or "".
func LoadLast(path string) string { return LoadState(path).Last }

// SaveLast remembers a choice's key, keeping the rest of what is
// remembered.
func SaveLast(path, key string) error {
	st := LoadState(path)
	st.Last = key
	return SaveState(path, st)
}

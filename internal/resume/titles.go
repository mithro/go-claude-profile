package resume

import (
	"path/filepath"
	"strings"
	"unicode"

	"github.com/mithro/go-claude-profile/internal/profile"
	"github.com/mithro/go-claude-profile/internal/term"
)

// The kinds of label a session is listed under.
const (
	KindSet       = "set"       // a name the user gave it: /rename, --name, or an agent's name
	KindGenerated = "generated" // the title Claude Code generated, which changes as the session goes on
	KindPrompt    = "prompt"    // its last prompt
	KindNone      = "none"      // nothing to call it by
)

// Kind is the kind of label Label returns.
func (i Info) Kind() string {
	switch {
	case i.Title != "", i.Agent != "":
		return KindSet
	case i.AITitle != "":
		return KindGenerated
	case i.LastPrompt != "":
		return KindPrompt
	}
	return KindNone
}

// Titled is a session that has no name of its own, with the title Claude
// Code generated for it.
type Titled struct {
	Hit
	Title string
}

// Generated lists the sessions of every profile that are known by a
// generated title: those whose transcript has such a title and no name, read
// as the list reads it (DescribeDeep). skip, when not nil, says which
// sessions of which profiles are not wanted, before their transcripts are
// read: the list shows a running session under the name its registry gives
// it, whatever its transcript says. As in Lookup, a transcript belongs to
// the profile whose directory really holds it, and counts once.
func Generated(profiles []profile.Profile, skip func(profile, sessionID string) bool) ([]Titled, error) {
	l := newLocator(profiles)
	titles := map[[2]string]string{}
	for _, p := range profiles {
		matches, err := filepath.Glob(filepath.Join(p.Dir, "projects", "*", "*.jsonl"))
		if err != nil {
			return nil, err
		}
		for _, m := range matches {
			r, err := filepath.EvalSymlinks(m)
			if err != nil || l.seen[r] {
				continue
			}
			l.seen[r] = true
			id := strings.TrimSuffix(filepath.Base(r), ".jsonl")
			owner := l.ownerOf(r, p.Name)
			if skip != nil && skip(owner, id) {
				continue
			}
			if info := DescribeDeep(r); info.Kind() == KindGenerated {
				h := Hit{Profile: owner, SessionID: id, Transcript: r}
				l.add(h)
				if _, ok := titles[[2]string{h.Profile, id}]; !ok {
					titles[[2]string{h.Profile, id}] = info.AITitle
				}
			}
		}
	}
	var out []Titled
	for _, h := range l.result() {
		out = append(out, Titled{Hit: h, Title: titles[[2]string{h.Profile, h.SessionID}]})
	}
	return out, nil
}

// foldTitle is a title as it is compared: case ignored, and each run of
// white space one space.
func foldTitle(s string) string { return strings.ToLower(strings.Join(strings.Fields(s), " ")) }

// unseen is s without the format characters, which a terminal draws as
// nothing (a zero-width space, a soft hyphen): what is read off the screen
// and typed has none, what is copied from it may have them.
func unseen(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, s)
}

// MatchTitle is the sessions of list that value names by title: the ones
// whose title is value, else the ones whose title starts with it. Case is
// ignored. More than one is for the caller to refuse.
//
// A title is compared as the lists show it, not as the transcript holds it,
// and the two lists differ: the text of sessions is term.Line of it, the
// picker's cell term.Clean and then term.Printable (in term.Fit). Either
// names the session, the cell's also without what cannot be seen in it.
func MatchTitle(list []Titled, value string) []Titled {
	want, wantCell := foldTitle(value), foldTitle(unseen(value))
	if want == "" || wantCell == "" {
		return nil
	}
	var exact, prefix []Titled
	for _, t := range list {
		text := foldTitle(term.Line(t.Title))
		cell := foldTitle(unseen(term.Printable(term.Clean(t.Title))))
		switch {
		case text == want || cell == wantCell:
			exact = append(exact, t)
		case strings.HasPrefix(text, want) || strings.HasPrefix(cell, wantCell):
			prefix = append(prefix, t)
		}
	}
	if len(exact) > 0 {
		return exact
	}
	return prefix
}

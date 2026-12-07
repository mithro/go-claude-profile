package resume

import (
	"sort"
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
// generated title: of the transcripts the list shows (List), those that have
// such a title and no name, read as the list reads them (DescribeDeep).
// skip, when not nil, says which sessions of which profiles are not wanted,
// before their transcripts are read: the list shows a running session under
// the name its registry gives it, whatever its transcript says. A transcript
// counts once, and so does a session one profile holds two transcripts of
// (the newer one's title is its title).
func Generated(profiles []profile.Profile, skip func(profile, sessionID string) bool) ([]Titled, error) {
	var out []Titled
	seen := map[string]bool{}
	have := map[[2]string]bool{}
	for _, p := range profiles {
		list, err := List(profiles, p.Name)
		if err != nil {
			return nil, err
		}
		for _, s := range list {
			key := [2]string{p.Name, s.ID}
			if seen[s.Transcript] || have[key] || (skip != nil && skip(p.Name, s.ID)) {
				continue
			}
			seen[s.Transcript] = true
			if info := DescribeDeep(s.Transcript); info.Kind() == KindGenerated {
				have[key] = true
				out = append(out, Titled{Hit: Hit{Profile: p.Name, SessionID: s.ID, Transcript: s.Transcript}, Title: info.AITitle})
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Profile != out[j].Profile {
			return out[i].Profile < out[j].Profile
		}
		return out[i].SessionID < out[j].SessionID
	})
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

// shown is s as each list shows a title, folded: the text of sessions is
// term.Line of it, the picker's cell term.Clean and then term.Printable (in
// term.Fit), here without what cannot be seen in the cell.
func shown(s string) (text, cell string) {
	return foldTitle(term.Line(s)), foldTitle(unseen(term.Printable(term.Clean(s))))
}

// MatchTitle is the sessions of list that value names by title: the ones
// whose title is value, else the ones whose title starts with it. Case is
// ignored. More than one is for the caller to refuse.
//
// A title is compared as the lists show it, not as the transcript holds it,
// and the two lists differ (shown): either names the session. value is put
// through the same, so that the title as the transcript holds it (the label
// in the JSON of sessions) names it too.
func MatchTitle(list []Titled, value string) []Titled {
	wantText, wantCell := shown(value)
	var exact, prefix []Titled
	for _, t := range list {
		text, cell := shown(t.Title)
		switch {
		case wantText != "" && text == wantText, wantCell != "" && cell == wantCell:
			exact = append(exact, t)
		case wantText != "" && strings.HasPrefix(text, wantText), wantCell != "" && strings.HasPrefix(cell, wantCell):
			prefix = append(prefix, t)
		}
	}
	if len(exact) > 0 {
		return exact
	}
	return prefix
}

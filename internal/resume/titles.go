package resume

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"github.com/mithro/go-claude-profile/internal/profile"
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
// as the list reads it (DescribeDeep), and that have no name in a registry
// of running sessions. As in Lookup, a transcript belongs to the profile whose directory really holds
// it, and counts once.
func Generated(profiles []profile.Profile) ([]Titled, error) {
	l := newLocator(profiles)
	named := map[string]bool{}
	for _, p := range profiles {
		files, _ := filepath.Glob(filepath.Join(p.Dir, "sessions", "*.json"))
		for _, f := range files {
			data, err := os.ReadFile(f)
			if err != nil {
				continue
			}
			var e struct {
				SessionID string `json:"sessionId"`
				Name      string `json:"name"`
			}
			if json.Unmarshal(data, &e) == nil && e.Name != "" {
				named[e.SessionID] = true
			}
		}
	}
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
			if named[id] {
				continue
			}
			if info := DescribeDeep(r); info.Kind() == KindGenerated {
				h := Hit{Profile: l.ownerOf(r, p.Name), SessionID: id, Transcript: r}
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

// MatchTitle is the sessions of list that value names by title: the ones
// whose title is value, else the ones whose title starts with it. Case is
// ignored. More than one is for the caller to refuse.
func MatchTitle(list []Titled, value string) []Titled {
	want := foldTitle(value)
	if want == "" {
		return nil
	}
	var exact, prefix []Titled
	for _, t := range list {
		switch title := foldTitle(t.Title); {
		case title == want:
			exact = append(exact, t)
		case strings.HasPrefix(title, want):
			prefix = append(prefix, t)
		}
	}
	if len(exact) > 0 {
		return exact
	}
	return prefix
}

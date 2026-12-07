package resume

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/mithro/go-claude-profile/internal/profile"
)

// Session is one session's transcript in a profile.
type Session struct {
	ID         string
	Transcript string // symlink-resolved
	Project    string // the name of the project directory holding it
	ModTime    time.Time
	Size       int64
}

// List returns the sessions the named profile owns, newest first. As in
// Lookup, a transcript reached through a symlink belongs to the profile
// whose directory really holds it.
func List(profiles []profile.Profile, name string) ([]Session, error) {
	p, ok := profile.Find(profiles, name)
	if !ok {
		return nil, nil
	}
	l := newLocator(profiles)
	matches, err := filepath.Glob(filepath.Join(p.Dir, "projects", "*", "*.jsonl"))
	if err != nil {
		return nil, err
	}
	var out []Session
	for _, m := range matches {
		id := strings.TrimSuffix(filepath.Base(m), ".jsonl")
		if !IsUUID(id) {
			continue
		}
		r, err := filepath.EvalSymlinks(m)
		if err != nil || l.seen[r] {
			continue
		}
		l.seen[r] = true
		fi, err := os.Stat(r)
		if err != nil || !fi.Mode().IsRegular() || l.ownerOf(r, p.Name) != p.Name {
			continue
		}
		out = append(out, Session{ID: id, Transcript: r, Project: filepath.Base(filepath.Dir(r)), ModTime: fi.ModTime(), Size: fi.Size()})
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].ModTime.Equal(out[j].ModTime) {
			return out[i].ModTime.After(out[j].ModTime)
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

// Info is what the end of a transcript says about its session. Claude Code
// repeats these records with every turn, so the newest of each is in the
// tail; a field is "" when the tail has none.
type Info struct {
	Title      string // the name the user gave it (custom-title)
	Agent      string // its agent name
	AITitle    string // the title Claude Code generated
	LastPrompt string // the last prompt typed
	Cwd        string // the directory it last worked in
}

// Label is the one line that best identifies the session to a person.
func (i Info) Label() string {
	switch {
	case i.Title != "":
		return i.Title
	case i.Agent != "":
		return i.Agent
	case i.AITitle != "":
		return i.AITitle
	case i.LastPrompt != "":
		return `"` + strings.Join(strings.Fields(i.LastPrompt), " ") + `"`
	}
	return "(untitled)"
}

// describeMarks are the byte sequences of the records Describe reads. Inside
// a JSON string the quotes are escaped, so they match records only; testing
// for them keeps the JSON decoder off the long message lines that cannot
// matter.
var describeMarks = [][]byte{
	[]byte(`"type":"custom-title"`), []byte(`"type":"agent-name"`), []byte(`"type":"ai-title"`),
	[]byte(`"type":"last-prompt"`), []byte(`"cwd":"`),
}

// Describe reads the last 256 KiB of a transcript.
func Describe(path string) Info { return describe(path, tailBytes) }

// deepTailBytes is how far back DescribeDeep looks.
const deepTailBytes = 8 << 20

// DescribeDeep is Describe, looking further back (8 MiB) when the last
// 256 KiB names nothing to call the session by: one long turn, a pasted file
// or a large tool result, can fill that much on its own. It is what the lists
// show a session as, and so what a title typed from a list is looked up in
// (Generated); a name is searched for in the last 256 KiB only (Names).
func DescribeDeep(path string) Info {
	info := Describe(path)
	if info.Title+info.Agent+info.AITitle+info.LastPrompt != "" {
		return info
	}
	deep := describe(path, deepTailBytes)
	if deep.Cwd == "" {
		deep.Cwd = info.Cwd
	}
	return deep
}

func describe(path string, tail int64) Info {
	var info Info
	set := func(dst *string, v string) {
		if v != "" {
			*dst = v
		}
	}
	for _, line := range bytes.Split(readTail(path, tail), []byte{'\n'}) {
		if !slices.ContainsFunc(describeMarks, func(m []byte) bool { return bytes.Contains(line, m) }) {
			continue
		}
		var r struct {
			Type        string `json:"type"`
			CustomTitle string `json:"customTitle"`
			AgentName   string `json:"agentName"`
			AITitle     string `json:"aiTitle"`
			LastPrompt  string `json:"lastPrompt"`
			Cwd         string `json:"cwd"`
		}
		if json.Unmarshal(line, &r) != nil {
			continue
		}
		switch r.Type {
		case "custom-title":
			set(&info.Title, r.CustomTitle)
		case "agent-name":
			set(&info.Agent, r.AgentName)
		case "ai-title":
			set(&info.AITitle, r.AITitle)
		case "last-prompt":
			set(&info.LastPrompt, r.LastPrompt)
		}
		set(&info.Cwd, r.Cwd)
	}
	return info
}

// readTail returns the last n bytes of the file at path, nil if it cannot be
// read.
func readTail(path string, n int64) []byte {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil
	}
	off := max(st.Size()-n, 0)
	buf := make([]byte, st.Size()-off)
	if _, err := f.ReadAt(buf, off); err != nil && !errors.Is(err, io.EOF) {
		return nil
	}
	return buf
}

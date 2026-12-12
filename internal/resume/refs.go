package resume

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/mithro/go-claude-profile/internal/profile"
)

// Ref is what a session can be resumed by: its ID and its names, in the
// profile that owns it.
type Ref struct {
	Profile string
	ID      string
	Names   []string
}

// Refs lists the sessions of the profiles by what --resume takes, for tab
// completion: each profile's registry (sessions/*.json, an ID and a name)
// and its transcripts (the ID, and the name and agent name that Lookup
// matches, from the last 256 KiB). It reads no more of a transcript than
// the two records it needs, and parses only them: a Tab must be quick. As
// in Lookup, a transcript reached through a symlink belongs to the profile
// whose directory really holds it, and counts once.
func Refs(profiles []profile.Profile) []Ref {
	l := newLocator(profiles)
	var out []Ref
	buf := make([]byte, tailBytes) // one for every transcript
	for _, p := range profiles {
		files, _ := filepath.Glob(filepath.Join(p.Dir, "sessions", "*.json"))
		for _, f := range files {
			if !regular(f) {
				continue
			}
			data, err := os.ReadFile(f)
			if err != nil {
				continue
			}
			var e struct {
				SessionID string `json:"sessionId"`
				Name      string `json:"name"`
			}
			if json.Unmarshal(data, &e) != nil || e.SessionID == "" {
				continue
			}
			r := Ref{Profile: p.Name, ID: e.SessionID}
			if e.Name != "" {
				r.Names = []string{e.Name}
			}
			out = append(out, r)
		}
	}
	for _, p := range profiles {
		matches, _ := filepath.Glob(filepath.Join(p.Dir, "projects", "*", "*.jsonl"))
		for _, m := range matches {
			id := strings.TrimSuffix(filepath.Base(m), ".jsonl")
			if !IsUUID(id) {
				continue
			}
			real, err := filepath.EvalSymlinks(m)
			if err != nil || l.seen[real] || !regular(real) {
				continue
			}
			l.seen[real] = true
			r := Ref{Profile: l.ownerOf(real, p.Name), ID: id}
			tail := readTailInto(real, buf)
			for _, n := range []string{lastValue(tail, "custom-title", "customTitle"), lastValue(tail, "agent-name", "agentName")} {
				if n != "" {
					r.Names = append(r.Names, n)
				}
			}
			out = append(out, r)
		}
	}
	return out
}

// regular says whether path is a regular file (through symlinks): a FIFO
// or a device under a transcript's name would block the Tab that opens it.
func regular(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && fi.Mode().IsRegular()
}

// lastValue is the field key of the last record of type typ in buf with
// it set, as describe would find it, without splitting buf into lines.
// The records are found with bytes.Index, which is fast where most of buf
// is no record (bytes.LastIndex is not).
func lastValue(buf []byte, typ, key string) string {
	mark := []byte(`"type":"` + typ + `"`)
	var at []int
	for off := 0; ; {
		i := bytes.Index(buf[off:], mark)
		if i < 0 {
			break
		}
		at = append(at, off+i)
		off += i + len(mark)
	}
	for k := len(at) - 1; k >= 0; k-- {
		i := at[k]
		start := bytes.LastIndexByte(buf[:i], '\n') + 1
		stop := bytes.IndexByte(buf[i:], '\n')
		if stop < 0 {
			stop = len(buf)
		} else {
			stop += i
		}
		var r map[string]any
		if json.Unmarshal(buf[start:stop], &r) == nil && r["type"] == typ {
			if v, _ := r[key].(string); v != "" {
				return v
			}
		}
	}
	return ""
}

// readTailInto reads the last len(buf) bytes of the file at path into buf,
// and returns what it read; nil if it cannot be read.
func readTailInto(path string, buf []byte) []byte {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil
	}
	off := max(st.Size()-int64(len(buf)), 0)
	n, err := f.ReadAt(buf[:st.Size()-off], off)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil
	}
	return buf[:n]
}

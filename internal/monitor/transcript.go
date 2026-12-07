package monitor

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
)

// Tokens are what a session's requests have used, from its transcript.
type Tokens struct {
	Input         int64 `json:"input"`
	Output        int64 `json:"output"`
	CacheRead     int64 `json:"cache_read"`
	CacheCreation int64 `json:"cache_creation"`
	// Context is what the last request sent: the size of the conversation
	// as the model last saw it.
	Context int64 `json:"context"`
}

type usage struct {
	Input         int64 `json:"input_tokens"`
	Output        int64 `json:"output_tokens"`
	CacheRead     int64 `json:"cache_read_input_tokens"`
	CacheCreation int64 `json:"cache_creation_input_tokens"`
}

// tally is one transcript, read as far as offset. A message's usage is
// written with every record of that message (one for each block of its
// content), so the records are counted once for each message ID, the last
// one standing.
type tally struct {
	offset int64
	byID   map[string]usage
	tokens Tokens
	model  string
}

// A record that counts holds both of these; nearly all of a transcript's
// bytes (tool results, file contents) are in records that hold neither, and
// those are not parsed.
var (
	usageMark     = []byte(`"usage":{`)
	assistantMark = []byte(`"type":"assistant"`)
)

// chunk is how much of a transcript is read at a time. A line longer than
// that makes the buffer grow to hold it.
const chunk = 1 << 20

// read takes in what has been added to the transcript since the last
// call. A file that has become shorter is read again from the start.
func (t *tally) read(path string) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return
	}
	if fi.Size() < t.offset {
		*t = tally{}
	}
	if fi.Size() == t.offset {
		return
	}
	if t.byID == nil {
		t.byID = map[string]usage{}
	}
	if _, err := f.Seek(t.offset, io.SeekStart); err != nil {
		return
	}
	// The lines are looked at where they are read, with no copy made: buf
	// holds whole lines and then the start of one, which is moved to the
	// front before more is read.
	buf, have := make([]byte, chunk), 0
	for {
		if have == len(buf) {
			buf = append(buf, make([]byte, len(buf))...)
		}
		n, err := f.Read(buf[have:])
		have += n
		start := 0
		for {
			nl := bytes.IndexByte(buf[start:have], '\n')
			if nl < 0 {
				break
			}
			t.line(buf[start : start+nl])
			t.offset += int64(nl + 1)
			start += nl + 1
		}
		have = copy(buf, buf[start:have])
		if err != nil || n == 0 {
			// A last line with no newline is still being written: it is
			// read when it is whole.
			return
		}
	}
}

// line counts one record.
func (t *tally) line(line []byte) {
	if !bytes.Contains(line, usageMark) || !bytes.Contains(line, assistantMark) {
		return
	}
	var rec struct {
		Type    string `json:"type"`
		Message struct {
			ID    string `json:"id"`
			Model string `json:"model"`
			Usage *usage `json:"usage"`
		} `json:"message"`
	}
	if json.Unmarshal(line, &rec) != nil || rec.Type != "assistant" || rec.Message.Usage == nil {
		return
	}
	u, id := *rec.Message.Usage, rec.Message.ID
	if id != "" {
		old := t.byID[id]
		t.tokens.Input -= old.Input
		t.tokens.Output -= old.Output
		t.tokens.CacheRead -= old.CacheRead
		t.tokens.CacheCreation -= old.CacheCreation
		t.byID[id] = u
	}
	t.tokens.Input += u.Input
	t.tokens.Output += u.Output
	t.tokens.CacheRead += u.CacheRead
	t.tokens.CacheCreation += u.CacheCreation
	// Claude Code writes its own notices as messages of a model named
	// "<synthetic>", with no usage to speak of.
	if m := rec.Message.Model; m != "" && m != "<synthetic>" {
		t.model = m
		t.tokens.Context = u.Input + u.CacheRead + u.CacheCreation
	}
}

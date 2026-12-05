package mcp

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/mithro/go-claude-profile/internal/chrome/sys"
)

// fakeBrowsers stands in for Claude Code's browser MCP server. Opening a
// tab writes its ID to the session file of the profile that the selected
// device runs in.
type fakeBrowsers struct {
	devices  []Device
	profiles map[string]string // deviceId -> user-data-dir
	selected string
	tabs     map[string][]int
	log      []string
	next     int
}

func (f *fakeBrowsers) Close() {}

func (f *fakeBrowsers) Call(name string, a map[string]any) (string, error) {
	f.log = append(f.log, name)
	tabs := f.tabs[f.selected]
	switch {
	case name == "list_connected_browsers":
		b, _ := json.Marshal(f.devices)
		return string(b), nil
	case name == "select_browser":
		f.selected = a["deviceId"].(string)
	case name == "tabs_create_mcp" || (name == "tabs_context_mcp" && a["createIfEmpty"] == true && len(tabs) == 0):
		f.next += 7
		f.tabs[f.selected] = append(f.tabs[f.selected], f.next)
		d := filepath.Join(f.profiles[f.selected], "Default", "Sessions")
		os.MkdirAll(d, 0o755)
		fh, _ := os.OpenFile(filepath.Join(d, "Session_1"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
		fh.Write(append(append([]byte("\x00x"), binary.LittleEndian.AppendUint32(nil, uint32(f.next))...), 'y'))
		fh.Close()
	case name == "tabs_close_mcp":
		f.tabs[f.selected] = slices.DeleteFunc(f.tabs[f.selected], func(t int) bool { return t == a["tabId"].(int) })
	}
	var avail []map[string]int
	for _, t := range f.tabs[f.selected] {
		avail = append(avail, map[string]int{"tabId": t})
	}
	b, _ := json.Marshal(map[string]any{"availableTabs": avail})
	return string(b), nil
}

func dev(id string, at float64, inUse bool) Device {
	return Device{ID: id, ConnectedAt: at, InUse: inUse}
}

// fastClock runs real time but short.
var fastClock = RealClock

type validateWorld struct {
	dest, other string
}

func newValidate(t *testing.T) validateWorld {
	root := t.TempDir()
	return validateWorld{dest: filepath.Join(root, "nested"), other: filepath.Join(root, "other")}
}

func (w validateWorld) browsers(devices []Device, profiles map[string]string) *fakeBrowsers {
	f := &fakeBrowsers{devices: devices, profiles: map[string]string{}, tabs: map[string][]int{}, next: 1000}
	for _, d := range devices {
		f.profiles[d.ID] = w.dest
		if p, ok := profiles[d.ID]; ok {
			f.profiles[d.ID] = p
		}
	}
	return f
}

func (w validateWorld) find(b *fakeBrowsers, device string) (string, error) {
	return Find(b, device, w.dest, 200*time.Millisecond, 50*time.Millisecond, 300*time.Millisecond, fastClock)
}

// Ported from test_nested_chrome.py's Validate tests.
func TestFind(t *testing.T) {
	t.Run("returns the new device", func(t *testing.T) {
		w := newValidate(t)
		if got, err := w.find(w.browsers([]Device{dev("old", 1, false), dev("new", 2, false)}, nil), "new"); got != "new" || err != nil {
			t.Errorf("%s %v", got, err)
		}
	})
	t.Run("a profile with a known ID touches only that ID", func(t *testing.T) {
		w := newValidate(t)
		b := w.browsers([]Device{dev("mine", 2, false), dev("users", 3, false)}, map[string]string{"users": w.other})
		if got, _ := w.find(b, "mine"); got != "mine" {
			t.Error(got)
		}
		if _, ok := b.tabs["users"]; ok {
			t.Error("touched the user's browser")
		}
	})
	t.Run("other devices are never touched", func(t *testing.T) {
		w := newValidate(t)
		b := w.browsers([]Device{dev("old", 1, false)}, nil)
		_, err := w.find(b, "new")
		var nc *NotConnected
		if !errors.As(err, &nc) || !strings.Contains(err.Error(), "did not connect") {
			t.Errorf("%v", err)
		}
		for _, l := range b.log {
			if l != "list_connected_browsers" {
				t.Errorf("called %s", l)
			}
		}
	})
	t.Run("a device of another Chrome is refused and its tab closed", func(t *testing.T) {
		w := newValidate(t)
		b := w.browsers([]Device{dev("new", 2, false)}, map[string]string{"new": w.other})
		if _, err := w.find(b, "new"); err == nil || !strings.Contains(err.Error(), "not in this Chrome") {
			t.Errorf("%v", err)
		}
		if len(b.tabs["new"]) != 0 {
			t.Errorf("tab left: %v", b.tabs["new"])
		}
	})
	t.Run("never loads or reads a page", func(t *testing.T) {
		w := newValidate(t)
		b := w.browsers([]Device{dev("new", 2, false)}, nil)
		w.find(b, "new")
		allowed := []string{"list_connected_browsers", "select_browser", "tabs_context_mcp", "tabs_create_mcp", "tabs_close_mcp"}
		for _, l := range b.log {
			if !slices.Contains(allowed, l) {
				t.Errorf("called %s", l)
			}
		}
	})
	t.Run("own tab closed, existing tabs left", func(t *testing.T) {
		w := newValidate(t)
		b := w.browsers([]Device{dev("new", 2, false)}, nil)
		b.tabs["new"] = []int{5}
		w.find(b, "new")
		if !slices.Equal(b.tabs["new"], []int{5}) {
			t.Errorf("%v", b.tabs["new"])
		}
	})
	t.Run("the default is left on the working Chrome", func(t *testing.T) {
		w := newValidate(t)
		b := w.browsers([]Device{dev("old", 1, true), dev("new", 2, false)}, nil)
		w.find(b, "new")
		if b.selected != "new" {
			t.Error(b.selected)
		}
	})
	t.Run("the default is put back if it does not work", func(t *testing.T) {
		w := newValidate(t)
		b := w.browsers([]Device{dev("old", 1, true), dev("new", 2, false)}, map[string]string{"new": w.other})
		if _, err := w.find(b, "new"); err == nil {
			t.Error("found")
		}
		if b.selected != "old" {
			t.Error(b.selected)
		}
	})
}

// seqBrowsers answers list_connected_browsers from a sequence of lists, the
// last one repeating; call n (from 0) fails with fail[n].
type seqBrowsers struct {
	seq  [][]Device
	fail map[int]error
	n    int
}

func (s *seqBrowsers) Close() {}

func (s *seqBrowsers) Call(name string, a map[string]any) (string, error) {
	s.n++
	if err := s.fail[s.n-1]; err != nil {
		return "", err
	}
	cur := s.seq[0]
	if len(s.seq) > 1 {
		s.seq = s.seq[1:]
	}
	b, _ := json.Marshal(cur)
	return string(b), nil
}

// Ported from test_nested_chrome.py's Identify tests.
func TestIdentify(t *testing.T) {
	d := func(pairs ...any) []Device {
		var out []Device
		for i := 0; i < len(pairs); i += 2 {
			out = append(out, dev(pairs[i].(string), float64(pairs[i+1].(int)), false))
		}
		return out
	}
	run := func(known []string, lists ...[]Device) (string, error, []string) {
		var log []string
		r := Restart{Close: func() { log = append(log, "stop") }, Launch: func() error { log = append(log, "launch"); return nil }}
		id, err := Identify(&seqBrowsers{seq: lists}, known, r, 100*time.Millisecond, 300*time.Millisecond, 20*time.Millisecond, fastClock, func(string) {})
		return id, err, log
	}
	t.Run("the ID that goes and returns with the Chrome", func(t *testing.T) {
		id, err, log := run([]string{"user"}, d("me", 1, "user", 2), d("user", 2), d("user", 2, "me", 3))
		if id != "me" || err != nil || !slices.Equal(log, []string{"stop", "launch"}) {
			t.Errorf("%s %v %v", id, err, log)
		}
	})
	t.Run("nothing new leaves the Chrome alone", func(t *testing.T) {
		_, err, log := run([]string{"user"}, d("user", 2))
		if err == nil || len(log) != 0 {
			t.Errorf("%v %v", err, log)
		}
	})
	t.Run("a stranger that connected meanwhile is not taken for ours", func(t *testing.T) {
		_, err, log := run(nil, d("stranger", 1))
		if err == nil {
			t.Error("taken")
		}
		if !slices.Equal(log, []string{"stop", "launch"}) {
			t.Errorf("the Chrome is started again even if unidentified: %v", log)
		}
	})
	t.Run("two that go is ambiguous", func(t *testing.T) {
		if _, err, _ := run(nil, d("me", 1, "user", 2), nil, d("me", 3, "user", 4)); err == nil {
			t.Error("not refused")
		}
	})
	t.Run("one that goes but does not return", func(t *testing.T) {
		if _, err, _ := run(nil, d("me", 1), nil); err == nil {
			t.Error("not refused")
		}
	})
	t.Run("a server error while it is closed is reported", func(t *testing.T) {
		broken := errors.New("server gone")
		var log []string
		r := Restart{Close: func() { log = append(log, "stop") }, Launch: func() error { log = append(log, "launch"); return nil }}
		b := &seqBrowsers{seq: [][]Device{d("me", 1), nil}, fail: map[int]error{1: broken}}
		_, err := Identify(b, nil, r, 100*time.Millisecond, 300*time.Millisecond, 20*time.Millisecond, fastClock, func(string) {})
		if !errors.Is(err, broken) {
			t.Errorf("err = %v, want the server's", err)
		}
		if !slices.Equal(log, []string{"stop", "launch"}) {
			t.Errorf("the Chrome is not started again: %v", log)
		}
	})
	t.Run("known IDs are never candidates", func(t *testing.T) {
		_, _, log := run([]string{"other"}, d("other", 1))
		if len(log) != 0 {
			t.Errorf("%v", log)
		}
	})
}

// pipeExec gives Start a fake server over in-memory pipes.
type pipeExec struct {
	sys.Exec
	serve func(in io.Reader, out io.Writer)
	argv  []string
	env   []string
}

func (p *pipeExec) Pipe(c sys.Cmd) (*sys.Pipe, error) {
	p.argv, p.env = c.Argv, c.Env
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	var once sync.Once
	go func() { p.serve(inR, outW); outW.Close() }()
	return &sys.Pipe{Stdin: inW, Stdout: outR, Stop: func() { once.Do(func() { inW.Close(); outR.Close() }) }}, nil
}

func (p *pipeExec) Signal(int, syscall.Signal) error { return nil }

func TestServerProtocol(t *testing.T) {
	e := &pipeExec{serve: func(in io.Reader, out io.Writer) {
		sc := bufio.NewScanner(in)
		for sc.Scan() {
			var m map[string]any
			json.Unmarshal(sc.Bytes(), &m)
			id, hasID := m["id"]
			if !hasID {
				continue
			}
			// A notification and a stale reply first, which are skipped.
			io.WriteString(out, `{"jsonrpc":"2.0","method":"notifications/x"}`+"\n")
			io.WriteString(out, `{"jsonrpc":"2.0","id":999,"result":{}}`+"\n")
			var res any = map[string]any{}
			if m["method"] == "tools/call" {
				name := m["params"].(map[string]any)["name"]
				if name == "broken" {
					res = map[string]any{"isError": true, "content": []any{map[string]any{"type": "text", "text": "it broke"}}}
				} else {
					res = map[string]any{"content": []any{map[string]any{"type": "text", "text": `[{"deviceId":"A","connectedAt":5}]`}}}
				}
			}
			b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "result": res})
			out.Write(append(b, '\n'))
		}
	}}
	c, err := Start(e, "/usr/bin/claude", []string{"CLAUDE_CONFIG_DIR=/p"})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if !slices.Equal(e.argv, []string{"/usr/bin/claude", "--claude-in-chrome-mcp"}) || !slices.Equal(e.env, []string{"CLAUDE_CONFIG_DIR=/p"}) {
		t.Errorf("%v %v", e.argv, e.env)
	}
	ds, err := ListDevices(c)
	if err != nil || len(ds) != 1 || ds[0].ID != "A" {
		t.Errorf("%v %v", ds, err)
	}
	if _, err := c.Call("broken", nil); err == nil || !strings.Contains(err.Error(), "it broke") {
		t.Errorf("%v", err)
	}
}

func TestSessionHasTab(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "Default", "Sessions_Encrypted"), 0o755)
	os.WriteFile(filepath.Join(dir, "Default", "Sessions_Encrypted", "s"), binary.LittleEndian.AppendUint32([]byte("ab"), 1234567), 0o644)
	if !SessionHasTab(dir, 1234567) || SessionHasTab(dir, 7) {
		t.Error("wrong")
	}
}

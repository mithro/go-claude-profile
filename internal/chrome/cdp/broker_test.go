package cdp

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestReadMsg(t *testing.T) {
	r := bufio.NewReaderSize(strings.NewReader("ab\x00"+strings.Repeat("x", 100)+"\x00cd\x00ef"), 16)
	if m, err := ReadMsg(r, 10); err != nil || string(m) != "ab" {
		t.Fatalf("first: %q %v", m, err)
	}
	if _, err := ReadMsg(r, 10); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("large: %v", err)
	}
	// The next message is intact after an oversized one.
	if m, err := ReadMsg(r, 10); err != nil || string(m) != "cd" {
		t.Fatalf("after: %q %v", m, err)
	}
	if _, err := ReadMsg(r, 10); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("truncated: %v", err)
	}
	if _, err := ReadMsg(r, 10); err != io.EOF {
		t.Fatalf("end: %v", err)
	}
	var b bytes.Buffer
	if err := WriteMsg(&b, []byte(`{}`)); err != nil || b.String() != "{}\x00" {
		t.Fatalf("write: %q %v", b.String(), err)
	}
	if err := WriteMsg(&b, []byte("a\x00b")); err == nil {
		t.Fatal("a NUL inside a message was written")
	}
}

// fakeChrome answers the broker as Chrome would over its pipe.
type fakeChrome struct {
	t    *testing.T
	in   *bufio.Reader  // what the broker sent
	out  *io.PipeWriter // what Chrome sends
	mu   sync.Mutex
	seen []map[string]any
	// answer returns the replies to one message (nil: none).
	answer func(m map[string]any) []string
}

func (f *fakeChrome) run() {
	for {
		raw, err := ReadMsg(f.in, MaxMessage)
		if err != nil {
			return
		}
		var m map[string]any
		if err := json.Unmarshal(raw, &m); err != nil {
			f.t.Errorf("broker sent %q", raw)
			return
		}
		f.mu.Lock()
		f.seen = append(f.seen, m)
		ans := f.answer
		f.mu.Unlock()
		for _, a := range ans(m) {
			WriteMsg(f.out, []byte(a))
		}
	}
}

func (f *fakeChrome) send(s string) { WriteMsg(f.out, []byte(s)) }

func (f *fakeChrome) sent() []map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]map[string]any(nil), f.seen...)
}

func idOf(m map[string]any) int64 { return int64(m["id"].(float64)) }

func reply(m map[string]any, result string) string {
	b, _ := json.Marshal(map[string]any{"id": m["id"], "result": json.RawMessage(result)})
	return string(b)
}

// shortDir makes a directory for a test's socket and returns a path to it
// that is short however deep the temporary directory is: a Unix socket's
// path is limited to 107 bytes, and ./_tmp of a worktree with a long name is
// deeper than that. So the test moves into the directory and names it ".".
func shortDir(t *testing.T) string {
	t.Helper()
	t.Chdir(t.TempDir())
	return "."
}

type rig struct {
	t      *testing.T
	sock   string
	chrome *fakeChrome
	done   chan error
	peer   atomic.Int32
}

func newRig(t *testing.T, answer func(m map[string]any) []string) *rig {
	toR, toW := io.Pipe()
	fromR, fromW := io.Pipe()
	f := &fakeChrome{t: t, in: bufio.NewReader(toR), out: fromW, answer: answer}
	go f.run()
	r := &rig{t: t, sock: filepath.Join(shortDir(t), "s"), chrome: f, done: make(chan error, 1)}
	r.peer.Store(1000)
	ln, err := Listen(r.sock)
	if err != nil {
		t.Fatal(err)
	}
	b := &Broker{ToChrome: toW, FromChrome: fromR, UID: 1000, MaxConn: time.Minute,
		PeerUID: func(*net.UnixConn) (int, error) { return int(r.peer.Load()), nil }, Log: t.Logf}
	go func() { r.done <- b.Serve(ln) }()
	t.Cleanup(func() {
		fromW.Close() // Chrome exits
		select {
		case <-r.done:
		case <-time.After(5 * time.Second):
			t.Error("the broker did not end when Chrome's pipe closed")
		}
		toR.Close()
	})
	return r
}

type tclient struct {
	t *testing.T
	c net.Conn
	r *bufio.Reader
}

func (r *rig) dial() *tclient {
	c, err := net.Dial("unix", r.sock)
	if err != nil {
		r.t.Fatal(err)
	}
	c.SetDeadline(time.Now().Add(5 * time.Second))
	return &tclient{t: r.t, c: c, r: bufio.NewReader(c)}
}

func (c *tclient) send(s string) {
	if err := WriteMsg(c.c, []byte(s)); err != nil {
		c.t.Fatal(err)
	}
}

func (c *tclient) recv() map[string]any {
	c.t.Helper()
	raw, err := ReadMsg(c.r, MaxMessage)
	if err != nil {
		c.t.Fatalf("recv: %v", err)
	}
	var m map[string]any
	json.Unmarshal(raw, &m)
	return m
}

func echo(m map[string]any) []string { return []string{reply(m, `{"ok":true}`)} }

func TestBrokerRenumbers(t *testing.T) {
	r := newRig(t, echo)
	c := r.dial()
	defer c.c.Close()
	c.send(`{"id": 7, "method": "Target.getTargets"}`)
	m := c.recv()
	if m["id"].(float64) != 7 || m["result"] == nil {
		t.Fatalf("answer %v", m)
	}
	c.send(`{"id": 7, "method": "Target.getTargets"}`)
	c.recv()
	s := r.chrome.sent()
	if len(s) != 2 || idOf(s[0]) == idOf(s[1]) {
		t.Fatalf("Chrome got %v: ids must be the broker's own", s)
	}
}

func TestBrokerDropsLateAnswers(t *testing.T) {
	var mu sync.Mutex
	var held []map[string]any
	r := newRig(t, func(m map[string]any) []string {
		if m["params"] != nil {
			mu.Lock()
			held = append(held, m)
			mu.Unlock()
			return nil
		}
		return echo(m)
	})
	a := r.dial()
	a.send(`{"id": 1, "method": "Target.getTargets", "params": {"slow": true}}`)
	waitUntil(t, func() bool { mu.Lock(); defer mu.Unlock(); return len(held) == 1 })
	a.c.Close()
	b := r.dial()
	defer b.c.Close()
	// The answer to the first client's call comes now; the second client,
	// which uses the same id, must not see it.
	mu.Lock()
	r.chrome.send(reply(held[0], `{"late":true}`))
	mu.Unlock()
	b.send(`{"id": 1, "method": "Target.getTargets"}`)
	m := b.recv()
	if res := m["result"].(map[string]any); res["late"] != nil {
		t.Fatalf("got the other client's answer: %v", m)
	}
}

func TestBrokerRefusesOtherUID(t *testing.T) {
	r := newRig(t, echo)
	r.peer.Store(1001)
	c := r.dial()
	defer c.c.Close()
	// The broker may have closed the connection already, and the write
	// then fails (EPIPE): what matters is that nothing comes back.
	WriteMsg(c.c, []byte(`{"id": 1, "method": "Target.getTargets"}`))
	if _, err := ReadMsg(c.r, MaxMessage); err == nil {
		t.Fatal("a peer of another uid was answered")
	}
	if len(r.chrome.sent()) != 0 {
		t.Fatal("a peer of another uid reached Chrome")
	}
}

func TestBrokerRefusesMalformed(t *testing.T) {
	r := newRig(t, echo)
	for _, bad := range []string{`not json`, `{"method": "X"}`, `{"id": "1", "method": "X"}`, `{"id": 1}`, `[1]`} {
		c := r.dial()
		c.send(bad)
		if _, err := ReadMsg(c.r, MaxMessage); err == nil {
			t.Errorf("%s was answered", bad)
		}
		c.c.Close()
	}
	if len(r.chrome.sent()) != 0 {
		t.Fatalf("Chrome got %v", r.chrome.sent())
	}
}

func TestBrokerSessions(t *testing.T) {
	r := newRig(t, func(m map[string]any) []string {
		if m["method"] == "Target.attachToTarget" {
			return []string{reply(m, `{"sessionId":"S1"}`)}
		}
		return echo(m)
	})
	a := r.dial()
	a.send(`{"id": 1, "method": "Target.attachToTarget", "params": {"targetId": "T", "flatten": true}}`)
	if m := a.recv(); m["result"].(map[string]any)["sessionId"] != "S1" {
		t.Fatalf("%v", m)
	}
	// Its own session's events reach it; another session's do not.
	r.chrome.send(`{"method": "Runtime.consoleAPICalled", "sessionId": "S9", "params": {}}`)
	r.chrome.send(`{"method": "Runtime.consoleAPICalled", "sessionId": "S1", "params": {}}`)
	if m := a.recv(); m["sessionId"] != "S1" {
		t.Fatalf("event %v", m)
	}
	a.c.Close()
	// When it leaves, its session is detached.
	waitUntil(t, func() bool {
		for _, m := range r.chrome.sent() {
			if m["method"] == "Target.detachFromTarget" {
				return m["params"].(map[string]any)["sessionId"] == "S1"
			}
		}
		return false
	})
}

func TestBrokerSocket(t *testing.T) {
	r := newRig(t, echo)
	fi, err := os.Lstat(r.sock)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode()&os.ModeSocket == 0 || fi.Mode().Perm() != 0o600 {
		t.Fatalf("socket mode %v", fi.Mode())
	}
}

func TestBrokerEndsWithChrome(t *testing.T) {
	toR, toW := io.Pipe()
	defer toR.Close()
	fromR, fromW := io.Pipe()
	sock := filepath.Join(shortDir(t), "s")
	ln, err := Listen(sock)
	if err != nil {
		t.Fatal(err)
	}
	b := &Broker{ToChrome: toW, FromChrome: fromR, UID: 1, PeerUID: func(*net.UnixConn) (int, error) { return 1, nil },
		MaxConn: time.Minute, Log: t.Logf}
	done := make(chan error, 1)
	go func() { done <- b.Serve(ln) }()
	// A connected client does not keep it alive.
	c, err := net.Dial("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	fromW.Close()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("still serving after Chrome's pipe closed")
	}
	if _, err := os.Lstat(sock); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("socket left behind: %v", err)
	}
}

func TestListenReplacesStaleSocket(t *testing.T) {
	sock := filepath.Join(shortDir(t), "s")
	old, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	old.(*net.UnixListener).SetUnlinkOnClose(false)
	old.Close()
	ln, err := Listen(sock)
	if err != nil {
		t.Fatalf("stale socket: %v", err)
	}
	ln.Close()
	// Something that is not a socket is never removed.
	os.WriteFile(sock, []byte("x"), 0o600)
	if _, err := Listen(sock); err == nil {
		t.Fatal("a regular file was replaced")
	}
}

func waitUntil(t *testing.T, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("timed out")
		}
	}
}

// TestBrokerAllowsOnlyItsMethods: what a client may ask leaves nothing
// behind in Chrome for the next client but what page JavaScript did.
func TestBrokerAllowsOnlyItsMethods(t *testing.T) {
	r := newRig(t, func(m map[string]any) []string {
		if m["method"] == "Target.attachToTarget" {
			return []string{reply(m, `{"sessionId":"S1"}`)}
		}
		return echo(m)
	})
	c := r.dial()
	defer c.c.Close()
	c.send(`{"id": 1, "method": "Target.attachToTarget", "params": {"targetId": "T", "flatten": true}}`)
	c.recv()
	refused := []string{
		`{"id": 10, "method": "Target.setAutoAttach", "params": {"autoAttach": true, "waitForDebuggerOnStart": false, "flatten": true}}`,
		`{"id": 11, "method": "Target.setDiscoverTargets", "params": {"discover": true}}`,
		`{"id": 12, "method": "Target.attachToBrowserTarget"}`,
		`{"id": 13, "method": "Fetch.enable", "sessionId": "S1"}`,
		`{"id": 14, "method": "Browser.close"}`,
		`{"id": 15, "method": "Target.attachToTarget", "params": {"targetId": "T"}}`,
		`{"id": 16, "method": "Runtime.evaluate", "params": {"expression": "1"}}`,
		`{"id": 17, "method": "Runtime.evaluate", "sessionId": "S9", "params": {"expression": "1"}}`,
		`{"id": 18, "method": "Runtime.enable", "sessionId": "S1"}`,
		`{"id": 19, "method": "Target.getTargets", "sessionId": "S1"}`,
	}
	for _, s := range refused {
		c.send(s)
		m := c.recv()
		var want map[string]any
		json.Unmarshal([]byte(s), &want)
		if m["id"] != want["id"] || m["error"] == nil {
			t.Errorf("%s: %v", s, m)
		}
	}
	for _, s := range []string{
		`{"id": 20, "method": "Runtime.evaluate", "sessionId": "S1", "params": {"expression": "1"}}`,
		`{"id": 21, "method": "Runtime.callFunctionOn", "sessionId": "S1", "params": {"objectId": "O", "functionDeclaration": "function(){}"}}`,
		`{"id": 22, "method": "Runtime.releaseObjectGroup", "sessionId": "S1", "params": {"objectGroup": "g"}}`,
		`{"id": 23, "method": "Target.detachFromTarget", "params": {"sessionId": "S1"}}`,
		`{"id": 24, "method": "Target.getTargets"}`,
	} {
		c.send(s)
		if m := c.recv(); m["error"] != nil {
			t.Errorf("%s refused: %v", s, m)
		}
	}
	for _, m := range r.chrome.sent() {
		switch m["method"] {
		case "Target.attachToTarget", "Runtime.evaluate", "Runtime.callFunctionOn", "Runtime.releaseObjectGroup",
			"Target.detachFromTarget", "Target.getTargets":
		default:
			t.Errorf("Chrome got %v", m)
		}
	}
}

// An attach answered after its client left still made a session in
// Chrome: the broker detaches it rather than leave it to the next client.
func TestBrokerDetachesLateAttach(t *testing.T) {
	var mu sync.Mutex
	var held map[string]any
	r := newRig(t, func(m map[string]any) []string {
		if m["method"] == "Target.attachToTarget" {
			mu.Lock()
			held = m
			mu.Unlock()
			return nil
		}
		return echo(m)
	})
	a := r.dial()
	a.send(`{"id": 1, "method": "Target.attachToTarget", "params": {"targetId": "T", "flatten": true}}`)
	waitUntil(t, func() bool { mu.Lock(); defer mu.Unlock(); return held != nil })
	a.c.Close()
	b := r.dial()
	defer b.c.Close()
	// The second client is served (so the first has left) before the
	// attach is answered.
	b.send(`{"id": 1, "method": "Target.getTargets"}`)
	b.recv()
	mu.Lock()
	r.chrome.send(reply(held, `{"sessionId":"S7"}`))
	mu.Unlock()
	waitUntil(t, func() bool {
		for _, m := range r.chrome.sent() {
			if m["method"] == "Target.detachFromTarget" {
				return m["params"].(map[string]any)["sessionId"] == "S7"
			}
		}
		return false
	})
	// The detach's answer is not passed to the second client, nor are
	// the orphaned session's events.
	r.chrome.send(`{"method": "Runtime.consoleAPICalled", "sessionId": "S7", "params": {}}`)
	b.send(`{"id": 2, "method": "Target.getTargets"}`)
	if m := b.recv(); m["id"].(float64) != 2 {
		t.Fatalf("the second client got %v", m)
	}
}

// A method that is not allowed is -32601 (method not found); an allowed
// one asked with params the broker refuses is -32602 (invalid params),
// and a wrongly typed field is named.
func TestBrokerRefusalCodes(t *testing.T) {
	r := newRig(t, echo)
	c := r.dial()
	defer c.c.Close()
	for _, tc := range []struct {
		req  string
		code float64
		says string
	}{
		{`{"id": 1, "method": "Browser.close"}`, -32601, "are allowed"},
		{`{"id": 2, "method": "Target.attachToTarget", "params": {"targetId": "T"}}`, -32602, "flatten: true"},
		{`{"id": 3, "method": "Target.attachToTarget", "params": {"targetId": "T", "flatten": "yes"}}`, -32602, "params.flatten is not a boolean"},
		{`{"id": 4, "method": "Target.detachFromTarget", "params": {"sessionId": 7}}`, -32602, "params.sessionId is not a string"},
		{`{"id": 5, "method": "Target.getTargets", "params": [1]}`, -32602, "params is not an object"},
		{`{"id": 6, "method": "Runtime.evaluate", "sessionId": 7}`, -32602, "sessionId is not a string"},
		{`{"id": 7, "method": "Runtime.evaluate", "sessionId": "S9"}`, -32602, "a tab this client attached"},
		{`{"id": 8, "method": "Target.getTargets", "sessionId": "S9"}`, -32602, "without a sessionId"},
	} {
		c.send(tc.req)
		m := c.recv()
		e, _ := m["error"].(map[string]any)
		if e == nil || e["code"] != tc.code || !strings.Contains(e["message"].(string), tc.says) {
			t.Errorf("%s: %v", tc.req, m)
		}
	}
	if len(r.chrome.sent()) != 0 {
		t.Fatalf("Chrome got %v", r.chrome.sent())
	}
}

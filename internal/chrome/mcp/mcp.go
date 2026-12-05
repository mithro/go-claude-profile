// Package mcp talks to Claude Code's own browser MCP server (`claude
// --claude-in-chrome-mcp`), which holds the login: claude-chrome never sees
// a token. Through it, it proves that a Chrome's Claude extension is
// connected and working, and learns its deviceId.
//
// It is a port of nested_chrome.py's Browsers, find_device and identify.
package mcp

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/mithro/go-claude-profile/internal/chrome/sys"
)

// Error is a failure of the MCP server itself.
type Error struct{ Msg string }

func (e *Error) Error() string { return e.Msg }

// NotConnected is a Chrome whose extension is not connected or not working.
type NotConnected struct{ Msg string }

func (e *NotConnected) Error() string { return e.Msg }

// Client calls the server's tools.
type Client interface {
	// Call calls a tool and returns its text.
	Call(name string, args map[string]any) (string, error)
	Close()
}

// Clock is time, injectable.
type Clock struct {
	Now   func() time.Time
	Sleep func(time.Duration)
}

// RealClock is the real one.
var RealClock = Clock{Now: time.Now, Sleep: time.Sleep}

// server is the real Client: JSON-RPC over the child's standard streams.
type server struct {
	pipe  *sys.Pipe
	lines chan []byte
	done  chan error
	n     int
}

// Start runs `claude --claude-in-chrome-mcp` with env (the caller's, so that
// it follows CLAUDE_CONFIG_DIR) and initialises it.
func Start(e sys.Exec, claude string, env []string) (Client, error) {
	p, err := e.Pipe(sys.Cmd{Argv: []string{claude, "--claude-in-chrome-mcp"}, Env: env})
	if err != nil {
		return nil, &Error{"cannot run claude: " + err.Error()}
	}
	s := &server{pipe: p, lines: make(chan []byte, 16), done: make(chan error, 1)}
	go func() {
		r := bufio.NewReaderSize(p.Stdout, 1<<16)
		for {
			line, err := r.ReadBytes('\n')
			if len(bytes.TrimSpace(line)) > 0 {
				s.lines <- line
			}
			if err != nil {
				s.done <- err
				return
			}
		}
	}()
	if _, err := s.rpc("initialize", map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{},
		"clientInfo": map[string]any{"name": "claude-chrome", "version": "1"}}, 30*time.Second); err != nil {
		s.Close()
		return nil, err
	}
	if err := s.send(map[string]any{"method": "notifications/initialized"}); err != nil {
		s.Close()
		return nil, err
	}
	return s, nil
}

func (s *server) Close() { s.pipe.Stop() }

func (s *server) send(msg map[string]any) error {
	msg["jsonrpc"] = "2.0"
	data, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	if _, err := s.pipe.Stdin.Write(append(data, '\n')); err != nil {
		return &Error{"browser MCP server: " + err.Error()}
	}
	return nil
}

func (s *server) rpc(method string, params map[string]any, timeout time.Duration) (map[string]any, error) {
	s.n++
	if err := s.send(map[string]any{"id": s.n, "method": method, "params": params}); err != nil {
		return nil, err
	}
	deadline := time.After(timeout)
	for {
		select {
		case line := <-s.lines:
			var msg struct {
				ID     *int            `json:"id"`
				Method string          `json:"method"`
				Error  json.RawMessage `json:"error"`
				Result map[string]any  `json:"result"`
			}
			if err := json.Unmarshal(line, &msg); err != nil {
				return nil, &Error{"browser MCP server: " + err.Error()}
			}
			if msg.ID == nil || *msg.ID != s.n || msg.Method != "" {
				continue
			}
			if len(msg.Error) > 0 {
				return nil, &Error{string(msg.Error)}
			}
			return msg.Result, nil
		case <-s.done:
			return nil, &Error{"the browser MCP server exited"}
		case <-deadline:
			return nil, &Error{"no answer from the browser MCP server to " + method}
		}
	}
}

func (s *server) Call(name string, args map[string]any) (string, error) {
	if args == nil {
		args = map[string]any{}
	}
	res, err := s.rpc("tools/call", map[string]any{"name": name, "arguments": args}, 30*time.Second)
	if err != nil {
		return "", err
	}
	text := ""
	content, _ := res["content"].([]any)
	for _, c := range content {
		if co, ok := c.(map[string]any); ok && co["type"] == "text" {
			text, _ = co["text"].(string)
			break
		}
	}
	if isErr, _ := res["isError"].(bool); isErr {
		if len(text) > 300 {
			text = text[:300]
		}
		return "", &Error{text}
	}
	return text, nil
}

// Device is one connected browser.
type Device struct {
	ID          string  `json:"deviceId"`
	ConnectedAt float64 `json:"connectedAt"`
	InUse       bool    `json:"inUse"`
}

// ListDevices lists the connected browsers; none when the server answers
// with a sentence (it does when none is connected).
func ListDevices(c Client) ([]Device, error) {
	text, err := c.Call("list_connected_browsers", nil)
	if err != nil {
		return nil, err
	}
	var ds []Device
	if json.Unmarshal([]byte(text), &ds) != nil {
		return nil, nil
	}
	return ds, nil
}

// SessionHasTab reports whether the Chrome on dest recorded the tab (its
// ID, as int32) in its session files, which it writes every few seconds.
func SessionHasTab(dest string, tab int) bool {
	needle := binary.LittleEndian.AppendUint32(nil, uint32(int32(tab)))
	for _, s := range []string{"Sessions", "Sessions_Encrypted"} {
		dir := filepath.Join(dest, "Default", s)
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			if data, err := os.ReadFile(filepath.Join(dir, e.Name())); err == nil && bytes.Contains(data, needle) {
				return true
			}
		}
	}
	return false
}

var tabRE = regexp.MustCompile(`"?tabId"?:? *(\d+)`)

func tabIDs(c Client, tool string, args map[string]any) (map[int]bool, error) {
	text, err := c.Call(tool, args)
	if err != nil {
		return nil, err
	}
	out := map[int]bool{}
	for _, m := range tabRE.FindAllStringSubmatch(text, -1) {
		if n, err := strconv.Atoi(m[1]); err == nil {
			out[n] = true
		}
	}
	return out, nil
}

func newTabs(now, before map[int]bool) []int {
	var out []int
	for t := range now {
		if !before[t] {
			out = append(out, t)
		}
	}
	sort.Ints(out)
	return out
}

// Probe returns nil when the extension of device drives the Chrome on dest:
// the blank tab it opens must show up in that Chrome's session files. No
// page is loaded, as that would ask the user for permission.
func Probe(c Client, device, dest string, tabTimeout time.Duration, clk Clock) error {
	if _, err := c.Call("select_browser", map[string]any{"deviceId": device}); err != nil {
		return err
	}
	before, err := tabIDs(c, "tabs_context_mcp", map[string]any{"createIfEmpty": false})
	if err != nil {
		return err
	}
	if _, err := c.Call("tabs_context_mcp", map[string]any{"createIfEmpty": true}); err != nil {
		return err
	}
	now, err := tabIDs(c, "tabs_context_mcp", map[string]any{"createIfEmpty": false})
	if err != nil {
		return err
	}
	mine := newTabs(now, before)
	if len(mine) == 0 { // a group was open already
		if _, err := c.Call("tabs_create_mcp", nil); err != nil {
			return err
		}
		if now, err = tabIDs(c, "tabs_context_mcp", map[string]any{"createIfEmpty": false}); err != nil {
			return err
		}
		mine = newTabs(now, before)
	}
	if len(mine) == 0 {
		return &NotConnected{"could not open a tab"}
	}
	tab := mine[len(mine)-1]
	defer c.Call("tabs_close_mcp", map[string]any{"tabId": tab})
	for end := clk.Now().Add(tabTimeout); !SessionHasTab(dest, tab); {
		if !clk.Now().Before(end) {
			return &NotConnected{"the tab it opened is not in this Chrome"}
		}
		clk.Sleep(200 * time.Millisecond)
	}
	return nil
}

// Find returns device once it is proven to drive the Chrome on dest. It
// leaves Claude Code's saved default on it, or as it was if it does not
// work, and opens a tab only in device, whose ID is known to be this
// Chrome's.
func Find(c Client, device, dest string, timeout, poll, tabTimeout time.Duration, clk Clock) (string, error) {
	inUse := ""
	first := true
	tried := map[string]string{}
	var order []string
	for end := clk.Now().Add(timeout); ; {
		devices, err := ListDevices(c)
		if err != nil {
			return "", err
		}
		if first {
			for _, d := range devices {
				if d.InUse {
					inUse = d.ID
					break
				}
			}
			first = false
		}
		var cands []Device
		for _, d := range devices {
			if d.ID == device {
				cands = append(cands, d)
			}
		}
		sort.Slice(cands, func(i, j int) bool { return cands[i].ConnectedAt > cands[j].ConnectedAt })
		for _, d := range cands {
			key := fmt.Sprintf("%s@%v", d.ID, d.ConnectedAt)
			if _, done := tried[key]; done {
				continue
			}
			err := Probe(c, d.ID, dest, tabTimeout, clk)
			if err == nil {
				return d.ID, nil
			}
			var nc *NotConnected
			var me *Error
			if !errors.As(err, &nc) && !errors.As(err, &me) {
				return "", err
			}
			tried[key] = fmt.Sprintf("device %s: %v", d.ID, err)
			order = append(order, key)
			// Where Claude Code moves a session whose browser disconnects.
			if inUse != "" && inUse != d.ID {
				c.Call("select_browser", map[string]any{"deviceId": inUse})
			}
		}
		if !clk.Now().Before(end) {
			break
		}
		clk.Sleep(poll)
	}
	var msgs []string
	for _, k := range order {
		msgs = append(msgs, tried[k])
	}
	if len(msgs) == 0 {
		return "", &NotConnected{"the extension did not connect to Claude Code"}
	}
	return "", &NotConnected{strings.Join(msgs, "; ")}
}

// Restart closes the Chrome being identified and starts it again.
type Restart struct {
	Close  func()
	Launch func() error
}

func ids(ds []Device) map[string]bool {
	out := map[string]bool{}
	for _, d := range ds {
		out[d.ID] = true
	}
	return out
}

// Identify learns the deviceId of a Chrome whose ID is not known yet, so one
// no session can be using: the ID that goes when it is stopped and returns
// when it is started. Nothing is opened in any other browser. known are
// IDs connected before it started and the other Chromes' IDs, never
// candidates. The Chrome is started again even when it cannot be told.
func Identify(c Client, known []string, r Restart, timeout, wait, poll time.Duration, clk Clock, say func(string)) (string, error) {
	until := func(d time.Duration, found func(now map[string]bool) []string) ([]string, error) {
		for end := clk.Now().Add(d); ; {
			ds, err := ListDevices(c)
			if err != nil {
				return nil, err
			}
			if got := found(ids(ds)); len(got) > 0 || !clk.Now().Before(end) {
				return got, nil
			}
			clk.Sleep(poll)
		}
	}
	newIDs, err := until(timeout, func(now map[string]bool) []string {
		var out []string
		for id := range now {
			if !slices.Contains(known, id) {
				out = append(out, id)
			}
		}
		return out
	})
	if err != nil {
		return "", err
	}
	if len(newIDs) == 0 {
		return "", &NotConnected{"the extension did not connect to Claude Code"}
	}
	say("new extension connected; restarting this Chrome once to learn which ID is its own")
	var gone []string
	var listErr error
	func() {
		// The Chrome is started again whatever happens while it is closed.
		defer func() { err = r.Launch() }()
		r.Close()
		gone, listErr = until(wait, func(now map[string]bool) []string {
			var out []string
			for _, id := range newIDs {
				if !now[id] {
					out = append(out, id)
				}
			}
			return out
		})
	}()
	if listErr != nil {
		return "", listErr
	}
	if err != nil {
		return "", err
	}
	if len(gone) != 1 {
		return "", &NotConnected{fmt.Sprintf("cannot tell its ID: %d disconnected with it", len(gone))}
	}
	back, err := until(wait, func(now map[string]bool) []string {
		if now[gone[0]] {
			return gone
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	if len(back) == 0 {
		return "", &NotConnected{"its extension did not reconnect"}
	}
	return back[0], nil
}

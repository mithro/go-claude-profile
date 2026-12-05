package cdp

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Broker serves a Chrome's DevTools pipe on a Unix socket.
//
// It takes one client at a time: the next waits in the listen queue. Each
// request goes to Chrome under an id of the broker's own, and its answer
// back under the client's, so an answer that arrives after its client left
// is dropped rather than read by the next one as the answer to its own
// request of the same id. Target sessions a client attached are detached
// when it leaves, and their events reach only that client; a session
// whose attach is answered only after its client left is detached then.
type Broker struct {
	ToChrome   io.Writer // Chrome's fd 3
	FromChrome io.Reader // Chrome's fd 4
	// UID is the only uid served; PeerUID reads a connection's
	// (SO_PEERCRED).
	UID     int
	PeerUID func(*net.UnixConn) (int, error)
	// MaxConn bounds one client's connection.
	MaxConn time.Duration
	Log     func(format string, args ...any)

	mu       sync.Mutex
	next     int64
	pending  map[int64]pending
	gen      int64 // the current client's; 0 between clients
	conn     *net.UnixConn
	sessions map[string]bool // the current client's target sessions
	cmu      sync.Mutex      // writes to Chrome
	wmu      sync.Mutex      // writes to the client
}

type pending struct {
	gen    int64
	id     json.RawMessage // the client's
	attach bool            // Target.attachToTarget: its answer names a session
}

// Serve accepts clients on ln until Chrome's end of the pipe closes, then
// closes ln, which removes the socket.
func (b *Broker) Serve(ln *net.UnixListener) error {
	b.pending = map[int64]pending{}
	gone := make(chan struct{})
	go func() {
		b.readChrome()
		close(gone)
		ln.Close()
		b.mu.Lock()
		if b.conn != nil {
			b.conn.Close()
		}
		b.mu.Unlock()
	}()
	var gen int64
	for {
		conn, err := ln.AcceptUnix()
		if err != nil {
			select {
			case <-gone:
				return nil
			default:
			}
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				continue
			}
			ln.Close()
			return err
		}
		uid, err := b.PeerUID(conn)
		if err != nil || uid != b.UID {
			b.Log("refused a client of uid %d (%v): only uid %d is served", uid, err, b.UID)
			conn.Close()
			continue
		}
		gen++
		b.serve(conn, gen)
	}
}

// serve relays one client's requests until it leaves, misbehaves or runs
// out of time.
func (b *Broker) serve(conn *net.UnixConn, gen int64) {
	b.mu.Lock()
	b.gen, b.conn, b.sessions = gen, conn, map[string]bool{}
	b.mu.Unlock()
	conn.SetDeadline(time.Now().Add(b.MaxConn))
	r := bufio.NewReader(conn)
	for {
		raw, err := ReadMsg(r, MaxMessage)
		if err != nil {
			if !errors.Is(err, io.EOF) {
				b.Log("client: %v", err)
			}
			break
		}
		if err := b.forward(conn, raw, gen); err != nil {
			b.Log("client: %v", err)
			break
		}
	}
	conn.Close()
	b.mu.Lock()
	sessions := b.sessions
	b.gen, b.conn, b.sessions = 0, nil, nil
	b.mu.Unlock()
	for s := range sessions {
		b.detach(s)
	}
}

// detach asks Chrome to detach session; its answer has no client and is
// dropped.
func (b *Broker) detach(session string) {
	msg, _ := json.Marshal(map[string]any{"method": "Target.detachFromTarget", "params": map[string]string{"sessionId": session}})
	b.toChrome(msg, pending{})
}

// forward sends one client request to Chrome under a new id, or answers a
// method the broker does not allow with an error.
func (b *Broker) forward(conn *net.UnixConn, raw []byte, gen int64) error {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		return fmt.Errorf("not a JSON object: %w", err)
	}
	var id int64
	if err := json.Unmarshal(m["id"], &id); err != nil || m["id"] == nil {
		return errors.New("a request needs a numeric id")
	}
	var method string
	if err := json.Unmarshal(m["method"], &method); err != nil || method == "" {
		return errors.New("a request needs a method")
	}
	if why, code := b.refusal(method, m); why != "" {
		out, _ := json.Marshal(map[string]any{"id": m["id"], "error": map[string]any{"code": code,
			"message": "claude-chrome's CDP broker refuses " + method + ": " + why}})
		return b.toClient(conn, out)
	}
	clientID := m["id"]
	delete(m, "id")
	msg, err := json.Marshal(m)
	if err != nil {
		return err
	}
	return b.toChrome(msg, pending{gen: gen, id: clientID, attach: method == "Target.attachToTarget"})
}

// toChrome sends msg (without its id) to Chrome under a new id, whose
// answer goes to p's client.
func (b *Broker) toChrome(msg []byte, p pending) error {
	if p.id == nil {
		p.id = json.RawMessage("0")
	}
	b.mu.Lock()
	b.next++
	id := b.next
	b.pending[id] = p
	b.mu.Unlock()
	var m map[string]json.RawMessage
	json.Unmarshal(msg, &m)
	m["id"] = json.RawMessage(fmt.Sprint(id))
	out, err := json.Marshal(m)
	if err != nil {
		return err
	}
	b.cmu.Lock()
	defer b.cmu.Unlock()
	return WriteMsg(b.ToChrome, out)
}

type fromChrome struct {
	ID        *int64          `json:"id"`
	Method    string          `json:"method"`
	SessionID string          `json:"sessionId"`
	Result    json.RawMessage `json:"result"`
	Params    json.RawMessage `json:"params"`
}

// readChrome passes Chrome's answers and events on until its pipe ends.
func (b *Broker) readChrome() {
	r := bufio.NewReaderSize(b.FromChrome, 1<<16)
	for {
		raw, err := ReadMsg(r, MaxMessage)
		if errors.Is(err, ErrTooLarge) {
			b.Log("Chrome sent a message over %d bytes; dropped", MaxMessage)
			continue
		}
		if err != nil {
			return
		}
		var f fromChrome
		if json.Unmarshal(raw, &f) != nil {
			continue
		}
		b.mu.Lock()
		conn := b.conn
		var out []byte
		orphan := ""
		switch {
		case f.ID != nil:
			p, ok := b.pending[*f.ID]
			delete(b.pending, *f.ID)
			if !ok || p.gen == 0 {
				break
			}
			var session string
			if p.attach {
				var res struct {
					SessionID string `json:"sessionId"`
				}
				if json.Unmarshal(f.Result, &res) == nil {
					session = res.SessionID
				}
			}
			if p.gen != b.gen {
				// Its client left: the answer is dropped, and a session
				// it made is detached.
				orphan = session
				break
			}
			if session != "" {
				b.sessions[session] = true
			}
			var m map[string]json.RawMessage
			json.Unmarshal(raw, &m)
			m["id"] = p.id
			out, _ = json.Marshal(m)
		case conn != nil:
			if f.Method == "Target.detachedFromTarget" {
				var p struct {
					SessionID string `json:"sessionId"`
				}
				json.Unmarshal(f.Params, &p)
				delete(b.sessions, p.SessionID)
			}
			if f.SessionID == "" || b.sessions[f.SessionID] {
				out = raw
			}
		}
		b.mu.Unlock()
		if orphan != "" {
			b.Log("detaching session %s, attached for a client that has left", orphan)
			// Not from this goroutine: Chrome may be blocked writing to
			// it while the pipe to Chrome is full.
			go b.detach(orphan)
		}
		if out != nil && conn != nil {
			b.toClient(conn, out)
		}
	}
}

// Listen makes the broker's socket at path, mode 0600 (made under that
// umask, so never more open), replacing a stale socket left by a broker
// that died. Anything else there, or a socket something answers on, is
// refused.
func Listen(path string) (*net.UnixListener, error) {
	if fi, err := os.Lstat(path); err == nil {
		if fi.Mode()&os.ModeSocket == 0 {
			return nil, fmt.Errorf("%s exists and is not a socket", path)
		}
		if c, err := net.DialTimeout("unix", path, time.Second); err == nil {
			c.Close()
			return nil, fmt.Errorf("%s is in use", path)
		}
		if err := os.Remove(path); err != nil {
			return nil, err
		}
	}
	old := syscall.Umask(0o177)
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	syscall.Umask(old)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(path, 0o600); err != nil {
		ln.Close()
		return nil, err
	}
	ln.SetUnlinkOnClose(true)
	return ln, nil
}

// PeerUID is the uid of the process at the other end of c (SO_PEERCRED).
func PeerUID(c *net.UnixConn) (int, error) {
	cred, err := peerCred(c)
	if err != nil {
		return -1, err
	}
	return int(cred.Uid), nil
}

func peerCred(c *net.UnixConn) (*syscall.Ucred, error) {
	rc, err := c.SyscallConn()
	if err != nil {
		return nil, err
	}
	var cred *syscall.Ucred
	var cerr error
	if err := rc.Control(func(fd uintptr) {
		cred, cerr = syscall.GetsockoptUcred(int(fd), syscall.SOL_SOCKET, syscall.SO_PEERCRED)
	}); err != nil {
		return nil, err
	}
	return cred, cerr
}

// toClient writes one message to conn; a client that does not read it in
// time is dropped.
func (b *Broker) toClient(conn *net.UnixConn, msg []byte) error {
	b.wmu.Lock()
	defer b.wmu.Unlock()
	conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	err := WriteMsg(conn, msg)
	if err != nil {
		conn.Close()
	}
	return err
}

// Allowed are the only methods a client may call: those cdp tabs and cdp
// eval use. Each leaves nothing in Chrome once its client is gone: the
// sessions it attached are detached then, and Runtime calls go only to
// those sessions. Anything that would change what Chrome does for later
// clients (Target.setAutoAttach, Target.setDiscoverTargets,
// Target.attachToBrowserTarget, Fetch.enable, Runtime.enable, any other
// domain) is refused, so there is nothing to undo.
var Allowed = map[string]bool{
	"Target.getTargets": true, "Target.attachToTarget": true, "Target.detachFromTarget": true,
	"Runtime.evaluate": true, "Runtime.callFunctionOn": true, "Runtime.releaseObjectGroup": true,
}

// JSON-RPC error codes the broker answers a refused request with.
const (
	codeMethodNotFound = -32601 // a method it does not allow
	codeInvalidParams  = -32602 // an allowed method, asked as it does not allow
)

// refusal says why the current client may not call method as m asks, and
// the error code to answer with; "" when it may.
func (b *Broker) refusal(method string, m map[string]json.RawMessage) (string, int) {
	if !Allowed[method] {
		return "only Target.getTargets, Target.attachToTarget, Target.detachFromTarget, Runtime.evaluate, " +
			"Runtime.callFunctionOn and Runtime.releaseObjectGroup are allowed", codeMethodNotFound
	}
	why := func(s string) (string, int) { return s, codeInvalidParams }
	var session string
	if s, ok := m["sessionId"]; ok && json.Unmarshal(s, &session) != nil {
		return why("sessionId is not a string")
	}
	var params map[string]json.RawMessage
	if p, ok := m["params"]; ok && json.Unmarshal(p, &params) != nil {
		return why("params is not an object")
	}
	var flatten bool
	if f, ok := params["flatten"]; ok && json.Unmarshal(f, &flatten) != nil {
		return why("params.flatten is not a boolean")
	}
	var target string
	if s, ok := params["sessionId"]; ok && json.Unmarshal(s, &target) != nil {
		return why("params.sessionId is not a string")
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if strings.HasPrefix(method, "Runtime.") {
		if !b.sessions[session] {
			return why("it needs the sessionId of a tab this client attached")
		}
		return "", 0
	}
	switch {
	case session != "":
		return why("Target methods go to the browser, without a sessionId")
	case method == "Target.attachToTarget" && !flatten:
		return why("it needs flatten: true")
	case method == "Target.detachFromTarget" && !b.sessions[target]:
		return why("it needs the sessionId of a tab this client attached")
	}
	return "", 0
}

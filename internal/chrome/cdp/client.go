package cdp

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"syscall"
	"time"
)

// Client speaks to a broker.
type Client struct {
	conn net.Conn
	r    *bufio.Reader
	next int64
}

// Dial connects to the broker's socket at path, which must be a socket of
// uid with mode 0600, served by a process of uid; everything it does ends
// by deadline.
func Dial(path string, uid int, deadline time.Time) (*Client, error) {
	fi, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if fi.Mode()&os.ModeSocket == 0 || !ok || int(st.Uid) != uid || fi.Mode().Perm() != 0o600 {
		return nil, fmt.Errorf("%s is not a socket of uid %d with mode 0600 (%v)", path, uid, fi.Mode())
	}
	d := net.Dialer{Deadline: deadline}
	nc, err := d.Dial("unix", path)
	if err != nil {
		return nil, err
	}
	conn := nc.(*net.UnixConn)
	if peer, err := PeerUID(conn); err != nil || peer != uid {
		conn.Close()
		return nil, fmt.Errorf("%s is served by uid %d, not %d (%v)", path, peer, uid, err)
	}
	conn.SetDeadline(deadline)
	return NewClient(conn), nil
}

// NewClient speaks over conn, already connected and checked.
func NewClient(conn net.Conn) *Client {
	return &Client{conn: conn, r: bufio.NewReaderSize(conn, 1<<16)}
}

// Close ends the connection; the broker detaches what it attached.
func (c *Client) Close() error { return c.conn.Close() }

// ProtocolError is Chrome's error answer to a call.
type ProtocolError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    string `json:"data"`
}

func (e *ProtocolError) Error() string {
	s := fmt.Sprintf("CDP error %d: %s", e.Code, e.Message)
	if e.Data != "" {
		s += " (" + e.Data + ")"
	}
	return s
}

// Call sends method with params (nil: none), in target session session
// ("" the browser), and returns its result.
func (c *Client) Call(method string, params any, session string) (json.RawMessage, error) {
	c.next++
	id := c.next
	req := map[string]any{"id": id, "method": method}
	if params != nil {
		req["params"] = params
	}
	if session != "" {
		req["sessionId"] = session
	}
	msg, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	if err := WriteMsg(c.conn, msg); err != nil {
		return nil, fmt.Errorf("%s: %w", method, err)
	}
	for {
		raw, err := ReadMsg(c.r, MaxMessage)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", method, err)
		}
		var a struct {
			ID     *int64          `json:"id"`
			Result json.RawMessage `json:"result"`
			Error  *ProtocolError  `json:"error"`
		}
		if err := json.Unmarshal(raw, &a); err != nil {
			return nil, fmt.Errorf("%s: %w", method, err)
		}
		if a.ID == nil || *a.ID != id {
			continue // an event, or a late answer
		}
		if a.Error != nil {
			return nil, a.Error
		}
		return a.Result, nil
	}
}

// Target is one of Chrome's targets.
type Target struct {
	ID    string `json:"targetId"`
	Type  string `json:"type"`
	URL   string `json:"url"`
	Title string `json:"title"`
}

// Pages are Chrome's tabs (targets of type page), in Chrome's order.
func (c *Client) Pages() ([]Target, error) {
	raw, err := c.Call("Target.getTargets", nil, "")
	if err != nil {
		return nil, err
	}
	var r struct {
		TargetInfos []Target `json:"targetInfos"`
	}
	if err := json.Unmarshal(raw, &r); err != nil {
		return nil, err
	}
	out := []Target{}
	for _, t := range r.TargetInfos {
		if t.Type == "page" {
			out = append(out, t)
		}
	}
	return out, nil
}

// ErrPromise is a promise returned without --await: returnByValue would
// give {} for it. The expression has run by then, so the message says a
// rerun with --await does its work (a POST fetch, say) again.
var ErrPromise = errors.New("the expression returned a promise: add --await " +
	"(it already ran, so a rerun repeats its side effects, e.g. a POST fetch)")

// Exception is an exception the expression threw (or the promise it
// returned rejected with).
type Exception struct{ Text string }

func (e *Exception) Error() string { return "exception: " + e.Text }

// EvalGroup is the object group Eval's references are kept in, and
// released from.
const EvalGroup = "claude-chrome-eval"

// Eval evaluates expr once in the page target and returns its value as
// JSON. With await, a promise it returns is waited for (awaitPromise,
// returnByValue). Without, it is evaluated by reference first, because
// returnByValue turns a promise into {} and drops its subtype: a promise
// is ErrPromise, and any other object is then read by value through
// Runtime.callFunctionOn. undefined is null, and a value JSON cannot hold
// (NaN, Infinity, -0, a BigInt) is its text as a JSON string.
func (c *Client) Eval(target, expr string, await bool) (json.RawMessage, error) {
	raw, err := c.Call("Target.attachToTarget", map[string]any{"targetId": target, "flatten": true}, "")
	if err != nil {
		return nil, err
	}
	var at struct {
		SessionID string `json:"sessionId"`
	}
	if err := json.Unmarshal(raw, &at); err != nil || at.SessionID == "" {
		return nil, errors.New("Target.attachToTarget gave no session")
	}
	s := at.SessionID
	defer c.Call("Target.detachFromTarget", map[string]any{"sessionId": s}, "")
	if await {
		obj, err := remote(c.Call("Runtime.evaluate", map[string]any{"expression": expr, "returnByValue": true,
			"awaitPromise": true}, s))
		if err != nil {
			return nil, err
		}
		return obj.value()
	}
	defer c.Call("Runtime.releaseObjectGroup", map[string]any{"objectGroup": EvalGroup}, s)
	obj, err := remote(c.Call("Runtime.evaluate", map[string]any{"expression": expr, "returnByValue": false,
		"awaitPromise": false, "objectGroup": EvalGroup}, s))
	if err != nil {
		return nil, err
	}
	if obj.Subtype == "promise" {
		return nil, ErrPromise
	}
	if obj.ObjectID == "" {
		return obj.value()
	}
	obj, err = remote(c.Call("Runtime.callFunctionOn", map[string]any{"functionDeclaration": "function() { return this; }",
		"objectId": obj.ObjectID, "returnByValue": true, "objectGroup": EvalGroup}, s))
	if err != nil {
		return nil, err
	}
	return obj.value()
}

// remoteObject is a Runtime.RemoteObject.
type remoteObject struct {
	Type         string          `json:"type"`
	Subtype      string          `json:"subtype"`
	Value        json.RawMessage `json:"value"`
	Unserialized string          `json:"unserializableValue"`
	ObjectID     string          `json:"objectId"`
}

// remote reads the answer of Runtime.evaluate or Runtime.callFunctionOn:
// its result, or the exception it threw as an *Exception.
func remote(raw json.RawMessage, err error) (*remoteObject, error) {
	if err != nil {
		return nil, err
	}
	var r struct {
		Result    remoteObject `json:"result"`
		Exception *struct {
			Text      string `json:"text"`
			Exception *struct {
				Description string `json:"description"`
			} `json:"exception"`
		} `json:"exceptionDetails"`
	}
	if err := json.Unmarshal(raw, &r); err != nil {
		return nil, err
	}
	if e := r.Exception; e != nil {
		if e.Exception != nil && e.Exception.Description != "" {
			return nil, &Exception{e.Exception.Description}
		}
		return nil, &Exception{e.Text}
	}
	return &r.Result, nil
}

func (o *remoteObject) value() (json.RawMessage, error) {
	switch {
	case o.Value != nil:
		return o.Value, nil
	case o.Unserialized != "":
		return json.Marshal(o.Unserialized)
	}
	return json.RawMessage("null"), nil
}

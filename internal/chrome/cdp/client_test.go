package cdp

import (
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

// page answers as a Chrome with two pages and a service worker, whose
// Runtime.evaluate gives eval's answer for the expression.
func page(eval func(params map[string]any) string) func(m map[string]any) []string {
	return func(m map[string]any) []string {
		switch m["method"] {
		case "Target.getTargets":
			return []string{reply(m, `{"targetInfos": [
				{"targetId": "T1", "type": "page", "url": "about:blank", "title": "blank"},
				{"targetId": "W1", "type": "service_worker", "url": "https://example.com/sw.js", "title": ""},
				{"targetId": "T2", "type": "page", "url": "https://example.com/a", "title": "A"}]}`)}
		case "Target.attachToTarget":
			return []string{reply(m, `{"sessionId": "S-`+m["params"].(map[string]any)["targetId"].(string)+`"}`)}
		case "Runtime.callFunctionOn":
			p := m["params"].(map[string]any)
			if m["sessionId"] == nil || p["objectId"] != "O1" || p["returnByValue"] != true {
				return []string{`{"id": ` + jsonOf(m["id"]) + `, "error": {"code": -32000, "message": "bad callFunctionOn"}}`}
			}
			return []string{reply(m, `{"result": {"type": "object", "value": {"a": 1}}}`)}
		case "Runtime.evaluate":
			if m["sessionId"] == nil {
				return []string{`{"id": ` + jsonOf(m["id"]) + `, "error": {"code": -32601, "message": "no session"}}`}
			}
			return []string{reply(m, eval(m["params"].(map[string]any)))}
		}
		return []string{reply(m, `{}`)}
	}
}

func jsonOf(v any) string { b, _ := json.Marshal(v); return string(b) }

func (r *rig) client(t *testing.T) *Client {
	c, err := Dial(r.sock, os.Getuid(), time.Now().Add(5*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

func TestPages(t *testing.T) {
	r := newRig(t, page(nil))
	ps, err := r.client(t).Pages()
	if err != nil {
		t.Fatal(err)
	}
	if len(ps) != 2 || ps[0].ID != "T1" || ps[1].URL != "https://example.com/a" || ps[1].Title != "A" {
		t.Fatalf("%+v", ps)
	}
}

func TestEval(t *testing.T) {
	var got map[string]any
	r := newRig(t, page(func(p map[string]any) string {
		got = p
		switch p["expression"] {
		case "1+1":
			return `{"result": {"type": "number", "value": 2, "description": "2"}}`
		case "undefined":
			return `{"result": {"type": "undefined"}}`
		case "promise":
			return `{"result": {"type": "object", "subtype": "promise", "objectId": "P1", "value": {}, "description": "Promise"}}`
		case "big":
			return `{"result": {"type": "bigint", "unserializableValue": "100000000000000000000n", "description": "100000000000000000000n"}}`
		case "inf":
			return `{"result": {"type": "number", "unserializableValue": "-Infinity", "description": "-Infinity"}}`
		case "NaN":
			return `{"result": {"type": "number", "unserializableValue": "NaN", "description": "NaN"}}`
		case "obj":
			return `{"result": {"type": "object", "objectId": "O1"}}`
		case "boom":
			return `{"result": {"type": "object"}, "exceptionDetails": {"text": "Uncaught",
				"exception": {"type": "object", "description": "Error: boom\n    at <anonymous>:1:7"}}}`
		case "bare":
			return `{"result": {"type": "object"}, "exceptionDetails": {"text": "Uncaught SyntaxError"}}`
		}
		return `{"result": {"type": "string", "value": "x"}}`
	}))
	c := r.client(t)
	v, err := c.Eval("T2", "1+1", false)
	if err != nil || string(v) != "2" {
		t.Fatalf("1+1: %s %v", v, err)
	}
	if got["returnByValue"] != false || got["awaitPromise"] != false || got["objectGroup"] != EvalGroup {
		t.Errorf("params %v", got)
	}
	if v, err := c.Eval("T2", "obj", false); err != nil || string(v) != `{"a":1}` {
		t.Errorf("object: %s %v", v, err)
	}
	if _, err := c.Eval("T2", "x", true); err != nil || got["awaitPromise"] != true || got["returnByValue"] != true {
		t.Errorf("await: %v %v", got, err)
	}
	if v, err := c.Eval("T2", "undefined", false); err != nil || string(v) != "null" {
		t.Errorf("undefined: %s %v", v, err)
	}
	if v, err := c.Eval("T2", "NaN", false); err != nil || string(v) != `"NaN"` {
		t.Errorf("NaN: %s %v", v, err)
	}
	if _, err := c.Eval("T2", "promise", false); !errors.Is(err, ErrPromise) || !strings.Contains(err.Error(), "add --await") ||
		!strings.Contains(err.Error(), "already ran") || !strings.Contains(err.Error(), "repeats its side effects") {
		t.Errorf("promise without --await: %v", err)
	}
	if v, err := c.Eval("T2", "big", false); err != nil || string(v) != `"100000000000000000000n"` {
		t.Errorf("BigInt: %s %v", v, err)
	}
	if v, err := c.Eval("T2", "inf", false); err != nil || string(v) != `"-Infinity"` {
		t.Errorf("-Infinity: %s %v", v, err)
	}
	var ex *Exception
	if _, err := c.Eval("T2", "boom", false); !errors.As(err, &ex) || !strings.HasPrefix(ex.Text, "Error: boom") {
		t.Errorf("boom: %v", err)
	}
	if _, err := c.Eval("T2", "bare", false); !errors.As(err, &ex) || ex.Text != "Uncaught SyntaxError" {
		t.Errorf("bare: %v", err)
	}
	// It attached to the asked tab, and detached each time.
	released := 0
	attached, detached := 0, 0
	for _, m := range r.chrome.sent() {
		switch m["method"] {
		case "Target.attachToTarget":
			p := m["params"].(map[string]any)
			if p["targetId"] != "T2" || p["flatten"] != true {
				t.Errorf("attach %v", p)
			}
			attached++
		case "Target.detachFromTarget":
			detached++
		case "Runtime.releaseObjectGroup":
			released++
		}
	}
	if attached != 10 || detached != 10 {
		t.Errorf("attached %d, detached %d", attached, detached)
	}
	// Every evaluation by reference released its group.
	if released != 9 {
		t.Errorf("released %d groups", released)
	}
}

func TestCallProtocolError(t *testing.T) {
	r := newRig(t, func(m map[string]any) []string {
		return []string{`{"method": "Target.targetCreated", "params": {}}`,
			`{"id": ` + jsonOf(m["id"]) + `, "error": {"code": -32000, "message": "nope"}}`}
	})
	_, err := r.client(t).Call("Target.getTargets", nil, "")
	var pe *ProtocolError
	if !errors.As(err, &pe) || pe.Message != "nope" {
		t.Fatalf("%v", err)
	}
}

func TestDialChecksSocket(t *testing.T) {
	r := newRig(t, page(nil))
	if _, err := Dial(r.sock, os.Getuid()+1, time.Now().Add(time.Second)); err == nil {
		t.Error("a socket of another uid was used")
	}
	os.Chmod(r.sock, 0o666)
	if _, err := Dial(r.sock, os.Getuid(), time.Now().Add(time.Second)); err == nil {
		t.Error("a socket of mode 0666 was used")
	}
	os.Chmod(r.sock, 0o600)
	if _, err := Dial(r.sock+"-none", os.Getuid(), time.Now().Add(time.Second)); err == nil {
		t.Error("no socket, no error")
	}
}

func TestDeadline(t *testing.T) {
	r := newRig(t, func(m map[string]any) []string { return nil }) // never answers
	c, err := Dial(r.sock, os.Getuid(), time.Now().Add(200*time.Millisecond))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	start := time.Now()
	if _, err := c.Call("Target.getTargets", nil, ""); err == nil || time.Since(start) > 3*time.Second {
		t.Fatalf("%v after %s", err, time.Since(start))
	}
}

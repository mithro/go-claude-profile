package launcher

import (
	"bufio"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mithro/go-claude-profile/internal/chrome/cdp"
	"github.com/mithro/go-claude-profile/internal/config"
)

// cdpWorld is a world whose Chrome "dev" is a CDP Chrome and whose broker
// is a fake Chrome at the other end of an in-memory connection.
func cdpWorld(t *testing.T) *world {
	w := newWorld(t)
	w.l.Cfg.Chromes["dev"] = config.Chrome{Account: "a@example.com", CDP: true}
	w.l.CDPDial = func(sock string, _ time.Time) (*cdp.Client, error) {
		if sock != w.l.CDPSocket(w.chrome("dev")) {
			return nil, errors.New("no broker there")
		}
		if w.brokerGone {
			return nil, errors.New("connection refused")
		}
		mine, theirs := net.Pipe()
		go fakeBrowser(theirs)
		return cdp.NewClient(mine), nil
	}
	return w
}

// fakeBrowser answers as a Chrome with two tabs whose pages evaluate a
// few expressions.
func fakeBrowser(c net.Conn) {
	defer c.Close()
	r := bufio.NewReader(c)
	for {
		raw, err := cdp.ReadMsg(r, cdp.MaxMessage)
		if err != nil {
			return
		}
		var m struct {
			ID     int64          `json:"id"`
			Method string         `json:"method"`
			Params map[string]any `json:"params"`
		}
		json.Unmarshal(raw, &m)
		res := `{}`
		switch m.Method {
		case "Target.getTargets":
			res = `{"targetInfos": [{"targetId": "T1", "type": "page", "url": "about:blank", "title": "blank"},
				{"targetId": "T2", "type": "page", "url": "data:text/html,two", "title": "two"},
				{"targetId": "X", "type": "iframe", "url": "about:blank", "title": ""}]}`
		case "Target.attachToTarget":
			res = `{"sessionId": "S-` + m.Params["targetId"].(string) + `"}`
		case "Runtime.evaluate":
			switch m.Params["expression"] {
			case "1+1":
				res = `{"result": {"type": "number", "value": 2}}`
			case "Promise.resolve(1)":
				res = `{"result": {"type": "object", "subtype": "promise", "value": {}}}`
			case "location.href":
				res = `{"result": {"type": "string", "value": "data:text/html,two"}}`
			default:
				res = `{"result": {"type": "object"}, "exceptionDetails": {"text": "Uncaught", "exception": {"description": "Error: boom"}}}`
			}
		}
		b, _ := json.Marshal(map[string]any{"id": m.ID, "result": json.RawMessage(res)})
		cdp.WriteMsg(c, b)
	}
}

// running makes the Chrome name run as a granted Chrome would, without
// going through start: a state file naming a stand-in, and the grant.
func (w *world) runGranted(name string, grant bool) {
	w.t.Helper()
	w.loggedIn[name] = true
	if err := w.start(name, CreateOptions{}); err != nil {
		w.t.Fatalf("%v\n%s", err, w.err.String())
	}
	if !grant {
		if err := w.l.Paths.RevokeSession("sess-1", w.chrome(name).Dest); err != nil {
			w.t.Fatal(err)
		}
	}
}

func TestCDPLaunchArgs(t *testing.T) {
	w := cdpWorld(t)
	w.runGranted("dev", true)
	argv := w.chromeSpawns()[0].Cmd.Argv
	joined := strings.Join(argv, " ")
	if !strings.Contains(joined, " scope-exec --bus "+filepath.Join(w.l.Paths.BusDir(), "bus-dev")+" --cdp "+
		w.l.CDPSocket(w.chrome("dev"))+" --upstream ") {
		t.Errorf("no --cdp: %s", joined)
	}
	if !slices.Contains(argv, "--remote-debugging-pipe") || strings.Contains(joined, "--remote-debugging-port") {
		t.Errorf("chrome args: %s", joined)
	}
	// A Chrome without cdp gets neither.
	w.runGranted("work", true)
	for _, s := range w.chromeSpawns() {
		if j := strings.Join(s.Cmd.Argv, " "); strings.Contains(j, "--user-data-dir="+w.chrome("work").Dest) &&
			(strings.Contains(j, "--cdp") || strings.Contains(j, "remote-debugging")) {
			t.Errorf("work: %s", j)
		}
	}
}

func TestCDPCommands(t *testing.T) {
	w := cdpWorld(t)
	w.runGranted("dev", true)
	w.out.Reset()
	if err := w.l.CDPTabs("dev", false, time.Second); err != nil {
		t.Fatal(err)
	}
	if out := w.out.String(); !strings.Contains(out, "T1\tabout:blank\tblank\n") || !strings.Contains(out, "T2\tdata:text/html,two\ttwo\n") || strings.Contains(out, "iframe") {
		t.Errorf("tabs:\n%s", out)
	}
	w.out.Reset()
	if err := w.l.CDPTabs("dev", true, time.Second); err != nil {
		t.Fatal(err)
	}
	var tabs []map[string]string
	if err := json.Unmarshal(w.out.Bytes(), &tabs); err != nil || len(tabs) != 2 || tabs[1]["id"] != "T2" {
		t.Errorf("tabs --json: %s %v", w.out.String(), err)
	}

	eval := func(o EvalOptions) (string, error) {
		w.out.Reset()
		o.Timeout = time.Second
		err := w.l.CDPEval("dev", o)
		return w.out.String(), err
	}
	// Two tabs: which one must be said.
	if _, err := eval(EvalOptions{Expr: "1+1"}); err == nil || !strings.Contains(err.Error(), "--tab") {
		t.Errorf("ambiguous: %v", err)
	}
	if out, err := eval(EvalOptions{Expr: "1+1", Tab: "T1"}); err != nil || out != "2\n" {
		t.Errorf("--tab: %q %v", out, err)
	}
	if out, err := eval(EvalOptions{Expr: "location.href", URLMatch: `^data:.*two$`}); err != nil || out != "\"data:text/html,two\"\n" {
		t.Errorf("--url-match: %q %v", out, err)
	}
	if _, err := eval(EvalOptions{Expr: "1+1", Tab: "nope"}); err == nil {
		t.Error("unknown tab")
	}
	if _, err := eval(EvalOptions{Expr: "1+1", URLMatch: "example"}); err == nil {
		t.Error("no tab matches")
	}
	if _, err := eval(EvalOptions{Expr: "1+1", URLMatch: "("}); err == nil {
		t.Error("bad regexp")
	}
	_, err := eval(EvalOptions{Expr: "boom()", Tab: "T1"})
	if err == nil || ExitCode(err) != 1 || !strings.Contains(err.Error(), "Error: boom") {
		t.Errorf("exception: %v", err)
	}
	if _, err := eval(EvalOptions{Expr: "Promise.resolve(1)", Tab: "T1"}); err == nil || ExitCode(err) != 1 || !strings.Contains(err.Error(), "add --await") {
		t.Errorf("promise: %v", err)
	}
	if _, err := eval(EvalOptions{Expr: strings.Repeat("x", MaxExpr+1), Tab: "T1"}); err == nil {
		t.Error("an expression over the bound")
	}
	w.l.In = strings.NewReader("1+1\n")
	if out, err := eval(EvalOptions{Expr: "-", Tab: "T1"}); err != nil || out != "2\n" {
		t.Errorf("stdin: %q %v", out, err)
	}
}

func TestCDPRefusals(t *testing.T) {
	w := cdpWorld(t)
	tabs := func() error { return w.l.CDPTabs("dev", false, time.Second) }
	// Stopped.
	if err := tabs(); err == nil || !strings.Contains(err.Error(), "not running") {
		t.Errorf("stopped: %v", err)
	}
	w.runGranted("dev", false)
	// Running, but this session holds no grant for it.
	if err := tabs(); err == nil || !strings.Contains(err.Error(), "claude-chrome start dev") {
		t.Errorf("no grant: %v", err)
	}
	// Another session's grant is not this one's.
	other := *w.l
	other.Env = map[string]string{}
	for k, v := range w.l.Env {
		other.Env[k] = v
	}
	other.Env[SessionEnv] = "sess-2"
	if err := other.Paths.GrantChrome("sess-2", "dev", w.chrome("dev").Dest, "dev-dev"); err != nil {
		t.Fatal(err)
	}
	if err := tabs(); err == nil {
		t.Error("sess-1 used sess-2's grant")
	}
	if err := other.CDPTabs("dev", false, time.Second); err != nil {
		t.Errorf("sess-2: %v", err)
	}
	// No session at all.
	delete(other.Env, SessionEnv)
	if err := other.CDPTabs("dev", false, time.Second); err == nil || !strings.Contains(err.Error(), SessionEnv) {
		t.Errorf("no session: %v", err)
	}
	// A Chrome without cdp.
	w.runGranted("work", true)
	if err := w.l.CDPTabs("work", false, time.Second); err == nil || !strings.Contains(err.Error(), `"cdp": true`) {
		t.Errorf("not cdp: %v", err)
	}
	// The broker is gone.
	w.runGranted("dev", true)
	w.brokerGone = true
	if err := tabs(); err == nil || !strings.Contains(err.Error(), "broker") {
		t.Errorf("gone: %v", err)
	}
}

func TestCDPStatusAndReuse(t *testing.T) {
	w := cdpWorld(t)
	w.runGranted("dev", true)
	w.out.Reset()
	w.l.Status("dev")
	if !strings.Contains(w.out.String(), " cdp up") {
		t.Errorf("status: %s", w.out.String())
	}
	w.brokerGone = true
	w.out.Reset()
	w.l.Status("dev")
	if !strings.Contains(w.out.String(), " cdp gone") {
		t.Errorf("status: %s", w.out.String())
	}
	// start does not reuse a CDP Chrome whose broker is gone.
	if err := w.start("dev", CreateOptions{}); err == nil || !strings.Contains(err.Error(), "CDP broker is gone") {
		t.Errorf("start: %v", err)
	}
	// Turning cdp off in config.json while it runs is a wrong setup too.
	w.brokerGone = false
	w.l.Cfg.Chromes["dev"] = config.Chrome{Account: "a@example.com"}
	if err := w.start("dev", CreateOptions{}); err == nil || !strings.Contains(err.Error(), "--remote-debugging-pipe") {
		t.Errorf("start without cdp: %v", err)
	}
}

func TestCDPNeverImplicitDefault(t *testing.T) {
	w := newWorld(t)
	w.l.Cfg.Chromes = map[string]config.Chrome{"a-dev": {Account: "a@example.com", CDP: true},
		"b-plain": {Account: "a@example.com"}}
	c, err := w.l.pick("", "a@example.com")
	if err != nil || c.Name != "b-plain" {
		t.Errorf("default %q %v", c.Name, err)
	}
	// Named in CLAUDE_CHROMES first, it is the default: configured explicitly.
	w.l.Env[ChromesEnv] = "a-dev,b-plain"
	if c, err := w.l.pick("", "a@example.com"); err != nil || c.Name != "a-dev" {
		t.Errorf("explicit %q %v", c.Name, err)
	}
	// Only CDP Chromes: none is picked implicitly.
	delete(w.l.Env, ChromesEnv)
	w.l.Cfg.Chromes = map[string]config.Chrome{"a-dev": {Account: "a@example.com", CDP: true}}
	if _, err := w.l.pick("", "a@example.com"); err == nil {
		t.Error("a CDP Chrome was the implicit default")
	}
}

func TestCDPStopRemovesStaleSocket(t *testing.T) {
	w := cdpWorld(t)
	w.runGranted("dev", true)
	sock := w.l.CDPSocket(w.chrome("dev"))
	os.MkdirAll(filepath.Dir(sock), 0o700)
	// A socket nobody answers on, as a killed broker leaves.
	// Made from its directory: the full path is too long to bind.
	t.Chdir(filepath.Dir(sock))
	ln, err := net.Listen("unix", filepath.Base(sock))
	if err != nil {
		t.Fatal(err)
	}
	ln.(*net.UnixListener).SetUnlinkOnClose(false)
	ln.Close()
	w.brokerGone = true
	if err := w.l.Stop("dev"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(sock); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("socket left: %v", err)
	}
}

package guard

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/mithro/go-claude-profile/internal/chrome/state"
	"github.com/mithro/go-claude-profile/internal/config"
)

// Ported from the dot-claude nested-chrome plugin's test_guard_browser.py.

const (
	sid   = "11111111-2222-3333-4444-555555555555"
	other = "99999999-2222-3333-4444-555555555555"
	how   = "claude-chrome start"
)

type world struct {
	t    *testing.T
	g    *Guard
	dead map[string]bool // user-data-dirs whose Chrome is not running
}

func newWorld(t *testing.T) *world {
	run := t.TempDir()
	env := map[string]string{"HOME": t.TempDir(), state.RuntimeEnv: run}
	w := &world{t: t, dead: map[string]bool{}}
	paths, err := state.NewPaths(env)
	if err != nil {
		t.Fatal(err)
	}
	w.g = &Guard{Paths: paths, Env: env, Alive: func(dest string) bool { return !w.dead[dest] }}
	return w
}

func (w *world) eventAs(id *string, tool string, inp any, hook string, out any) string {
	w.t.Helper()
	ev := Event{HookEventName: hook, SessionID: id, ToolName: Prefix + tool}
	if inp == nil {
		inp = map[string]any{}
	}
	ev.ToolInput, _ = json.Marshal(inp)
	if out != nil {
		ev.ToolResponse, _ = json.Marshal(out)
	}
	d, err := w.g.Handle(ev)
	if err != nil {
		w.t.Fatal(err)
	}
	return d.Reason
}

func (w *world) event(tool string, inp any) string {
	s := sid
	return w.eventAs(&s, tool, inp, "PreToolUse", nil)
}

func (w *world) post(tool string, inp, out any) {
	s := sid
	w.eventAs(&s, tool, inp, "PostToolUse", out)
}

// record grants a Chrome, as start does.
func (w *world) record() {
	if err := w.g.Paths.GrantChrome(sid, "work", "/nested/a", "NEST"); err != nil {
		w.t.Fatal(err)
	}
}

func (w *world) selectAs(out any) {
	if r := w.event("select_browser", map[string]any{"deviceId": "NEST"}); r != "" {
		w.t.Fatal(r)
	}
	w.post("select_browser", map[string]any{"deviceId": "NEST"}, out)
}

func (w *world) ready() {
	w.record()
	w.selectAs([]any{map[string]any{"type": "text", "text": `Selected browser "x".`}})
}

var acting = []string{"navigate", "tabs_context_mcp", "tabs_create_mcp", "computer", "browser_batch", "brand_new_tool"}

func TestNothingSetUpRefusesAndNamesTheCommand(t *testing.T) {
	for _, tool := range append(acting, "select_browser", "list_connected_browsers") {
		w := newWorld(t)
		w.g.Env[ChromesEnv] = "work,chat"
		r := w.event(tool, map[string]any{"deviceId": "NEST", "actions": []any{}})
		if !strings.Contains(r, how) || !strings.Contains(r, "work, chat") {
			t.Errorf("%s: %q", tool, r)
		}
	}
}

// Without CLAUDE_CHROMES, start with no NAME picks the account Chrome of the
// session's account; the refusal says so and names the account Chromes,
// not the purpose ones, which start only when named.
func TestNothingSetUpNamesTheDefaultChrome(t *testing.T) {
	w := newWorld(t)
	w.g.Config = &config.File{Chromes: map[string]config.Chrome{
		"work":     {Account: "a@example.com"},
		"home":     {Account: "b@example.org"},
		"chat":     {Account: "a@example.com", Purpose: "chat"},
		"work-dev": {Account: "a@example.com", CDP: true},
	}}
	r := w.event("navigate", map[string]any{})
	if !strings.Contains(r, "Run `claude-chrome start`") || !strings.Contains(r, "home, work;") || strings.Contains(r, "chat") ||
		strings.Contains(r, "work-dev") || !strings.Contains(r, "CDP Chrome") ||
		!strings.Contains(r, "account") {
		t.Errorf("%q", r)
	}
	w.g.Config = &config.File{}
	if r := w.event("navigate", map[string]any{}); !strings.Contains(r, "No Chrome is configured: add one under chromes in") {
		t.Errorf("%q", r)
	}
}

func TestListingAllowedOnceSetUp(t *testing.T) {
	w := newWorld(t)
	w.record()
	if r := w.event("list_connected_browsers", nil); r != "" {
		t.Error(r)
	}
}

func TestSetUpButNotSelectedRefusesAndNamesTheID(t *testing.T) {
	for _, tool := range acting {
		w := newWorld(t)
		w.record()
		if r := w.event(tool, map[string]any{"actions": []any{}}); !strings.Contains(r, "NEST") {
			t.Errorf("%s: %q", tool, r)
		}
	}
}

func TestSelectedAllows(t *testing.T) {
	for _, tool := range acting {
		w := newWorld(t)
		w.ready()
		if r := w.event(tool, map[string]any{"actions": []any{}}); r != "" {
			t.Errorf("%s: %q", tool, r)
		}
	}
}

func TestSelectingAnotherIDRefused(t *testing.T) {
	w := newWorld(t)
	w.ready()
	if r := w.event("select_browser", map[string]any{"deviceId": "USER"}); !strings.Contains(r, "NEST") {
		t.Error(r)
	}
	if r := w.event("select_browser", nil); !strings.Contains(r, "NEST") {
		t.Error(r)
	}
}

func TestRefusedSelectDoesNotUndoTheSelection(t *testing.T) {
	w := newWorld(t)
	w.ready()
	w.event("select_browser", map[string]any{"deviceId": "USER"})
	if r := w.event("navigate", nil); r != "" {
		t.Error(r)
	}
}

func TestSelectThatNeverAnswersDoesNotCount(t *testing.T) {
	w := newWorld(t)
	w.ready()
	w.event("select_browser", map[string]any{"deviceId": "NEST"})
	if w.event("navigate", nil) == "" {
		t.Error("allowed")
	}
}

func TestSelectThatFailsDoesNotCount(t *testing.T) {
	w := newWorld(t)
	w.record()
	w.selectAs([]any{map[string]any{"type": "text", "text": `No connected browser has deviceId "NEST".`}})
	if w.event("navigate", nil) == "" {
		t.Error("allowed")
	}
}

func TestSelectResultAsPlainString(t *testing.T) {
	w := newWorld(t)
	w.record()
	w.selectAs(`Selected browser "x".`)
	if r := w.event("navigate", nil); r != "" {
		t.Error(r)
	}
}

func TestSelectResultAsContentObject(t *testing.T) {
	w := newWorld(t)
	w.record()
	w.selectAs(map[string]any{"content": []any{map[string]any{"type": "text", "text": `Selected browser "x".`}}})
	if r := w.event("navigate", nil); r != "" {
		t.Error(r)
	}
}

func TestLateResultOfAnotherIDDoesNotCount(t *testing.T) {
	w := newWorld(t)
	w.record()
	w.post("select_browser", map[string]any{"deviceId": "OLD"}, `Selected browser "x".`)
	if w.event("navigate", nil) == "" {
		t.Error("allowed")
	}
}

func TestSwitchBrowserAlwaysRefused(t *testing.T) {
	w := newWorld(t)
	if r := w.event("switch_browser", nil); !strings.Contains(r, how) {
		t.Error(r)
	}
	w.ready()
	if r := w.event("switch_browser", nil); !strings.Contains(r, "NEST") {
		t.Error(r)
	}
}

func TestBatchMayNotChooseTheBrowser(t *testing.T) {
	for _, name := range []string{"switch_browser", "select_browser", Prefix + "switch_browser"} {
		w := newWorld(t)
		w.ready()
		r := w.event("browser_batch", map[string]any{"actions": []any{map[string]any{"name": "navigate"}, map[string]any{"name": name}}})
		if !strings.Contains(r, "NEST") {
			t.Errorf("%s: %q", name, r)
		}
	}
}

func TestBatchThatCannotBeReadRefused(t *testing.T) {
	for _, actions := range []any{"nonsense", []any{"x"}, nil} {
		w := newWorld(t)
		w.ready()
		if w.event("browser_batch", map[string]any{"actions": actions}) == "" {
			t.Errorf("%v allowed", actions)
		}
	}
}

func TestNewStartNeedsANewSelect(t *testing.T) {
	w := newWorld(t)
	w.ready()
	w.record()
	if w.event("navigate", nil) == "" {
		t.Error("allowed")
	}
}

func TestRecordIsForOneSession(t *testing.T) {
	w := newWorld(t)
	w.ready()
	o := other
	if r := w.eventAs(&o, "navigate", nil, "PreToolUse", nil); !strings.Contains(r, how) {
		t.Error(r)
	}
}

func TestOddSessionIDsRefused(t *testing.T) {
	for _, id := range []string{"", "../../x", "a/b", "a\n"} {
		w := newWorld(t)
		w.ready()
		s := id
		if w.eventAs(&s, "navigate", nil, "PreToolUse", nil) == "" {
			t.Errorf("%q allowed", id)
		}
	}
	w := newWorld(t)
	if w.eventAs(nil, "navigate", nil, "PreToolUse", nil) == "" {
		t.Error("no session id allowed")
	}
}

// Unlike the Python hook, a selected Chrome that is no longer running (its
// state file and /proc say so; nothing is started or asked) is refused, so
// that its deviceId cannot reach whatever answers to it now.
func TestDeadSelectedChromeRefused(t *testing.T) {
	w := newWorld(t)
	w.ready()
	w.dead["/nested/a"] = true
	r := w.event("navigate", nil)
	if !strings.Contains(r, "is not running") || !strings.Contains(r, "claude-chrome start work") {
		t.Errorf("%q", r)
	}
	// Choosing among the granted browsers is still allowed.
	if r := w.event("list_connected_browsers", nil); r != "" {
		t.Error(r)
	}
	delete(w.dead, "/nested/a")
	if r := w.event("navigate", nil); r != "" {
		t.Error(r)
	}
}

// ChromeAlive reads the Chrome's state file and /proc only.
func TestChromeAlive(t *testing.T) {
	alive := ChromeAlive(state.Proc{Root: "/proc"})
	dir := t.TempDir()
	if alive(dir) {
		t.Error("no state file, yet alive")
	}
	if err := state.Save(dir, &state.State{Chrome: 999999999, Starts: map[string]uint64{"chrome": 1}}); err != nil {
		t.Fatal(err)
	}
	if alive(dir) {
		t.Error("a pid that does not run, yet alive")
	}
	cmd := exec.Command("sh", "-c", "while :; do sleep 60; done", "google-chrome")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { cmd.Process.Kill(); cmd.Wait() }()
	p := state.Proc{Root: "/proc"}
	if err := p.Record(dir, &state.State{Starts: map[string]uint64{}}, state.KeyChrome, cmd.Process.Pid); err != nil {
		t.Fatal(err)
	}
	if !alive(dir) {
		t.Error("a running Chrome is not alive")
	}
}

func TestSessionStartDeletesOnlyItsOwnRecord(t *testing.T) {
	w := newWorld(t)
	w.ready()
	o, s := other, sid
	w.g.Handle(Event{HookEventName: "SessionStart", SessionID: &o})
	if r := w.event("navigate", nil); r != "" {
		t.Error(r)
	}
	w.g.Handle(Event{HookEventName: "SessionStart", SessionID: &s})
	if r := w.event("navigate", nil); !strings.Contains(r, how) {
		t.Error(r)
	}
}

func TestOtherToolsUntouched(t *testing.T) {
	w := newWorld(t)
	s := sid
	if d, err := w.g.Handle(Event{HookEventName: "PreToolUse", ToolName: "Bash", SessionID: &s}); d.Permission != "" || err != nil {
		t.Error(d, err)
	}
}

// New in claude-chrome: several Chromes granted to one session.
func TestSeveralChromes(t *testing.T) {
	w := newWorld(t)
	w.record()
	w.g.Paths.GrantChrome(sid, "chat", "/nested/b", "CHAT")
	if r := w.event("navigate", nil); !strings.Contains(r, "NEST (work)") || !strings.Contains(r, "CHAT (chat)") {
		t.Error(r)
	}
	if r := w.event("select_browser", map[string]any{"deviceId": "NEST"}); r != "" {
		t.Error(r)
	}
	w.post("select_browser", map[string]any{"deviceId": "NEST"}, `Selected browser "x".`)
	if r := w.event("navigate", nil); r != "" {
		t.Error(r)
	}
	// Starting chat again keeps work, but a select is needed again.
	w.g.Paths.GrantChrome(sid, "chat", "/nested/b", "CHAT")
	if w.event("navigate", nil) == "" {
		t.Error("allowed without a select")
	}
	w.event("select_browser", map[string]any{"deviceId": "NEST"})
	w.post("select_browser", map[string]any{"deviceId": "NEST"}, `Selected browser "x".`)
	if r := w.event("navigate", nil); r != "" {
		t.Error(r)
	}
}

func TestAPythonGrantIsHonoured(t *testing.T) {
	w := newWorld(t)
	os.MkdirAll(w.g.Paths.GrantsDir(), 0o700)
	os.WriteFile(w.g.Paths.GrantFile(sid), []byte(`{"dest": "/nested/a", "device": "NEST", "selected": true}`), 0o600)
	if r := w.event("navigate", nil); r != "" {
		t.Error(r)
	}
}

func run(t *testing.T, g *Guard, stdin string) (string, error) {
	var out bytes.Buffer
	err := g.Run(strings.NewReader(stdin), &out)
	return out.String(), err
}

var call = `{"hook_event_name": "PreToolUse", "session_id": "` + sid + `", "tool_name": "` + Prefix + `navigate", "tool_input": {}}`

func TestRefusalReachesTheModel(t *testing.T) {
	w := newWorld(t)
	out, err := run(t, w.g, call)
	if err != nil {
		t.Fatal(err)
	}
	var v struct {
		H map[string]string `json:"hookSpecificOutput"`
	}
	json.Unmarshal([]byte(out), &v)
	if v.H["permissionDecision"] != "deny" || v.H["hookEventName"] != "PreToolUse" || !strings.Contains(v.H["permissionDecisionReason"], how) {
		t.Errorf("%s", out)
	}
}

func TestBugIsAnError(t *testing.T) {
	w := newWorld(t)
	if _, err := run(t, w.g, "not json"); err == nil {
		t.Error("no error")
	}
}

func TestUnreadableRecordIsAnError(t *testing.T) {
	w := newWorld(t)
	os.MkdirAll(w.g.Paths.GrantsDir(), 0o700)
	os.WriteFile(w.g.Paths.GrantFile(sid), []byte("{"), 0o600)
	if _, err := run(t, w.g, call); err == nil {
		t.Error("no error")
	}
}

func TestPostWritesNothing(t *testing.T) {
	w := newWorld(t)
	w.record()
	out, err := run(t, w.g, `{"hook_event_name": "PostToolUse", "session_id": "`+sid+`", "tool_name": "`+Prefix+
		`select_browser", "tool_input": {"deviceId": "NEST"}, "tool_response": "Selected browser"}`)
	if out != "" || err != nil {
		t.Errorf("%q %v", out, err)
	}
}

// The hook must start no process: Handle is pure apart from the grant file.
// That is checked by running it with a PATH that has nothing on it.
func TestStartsNoProcess(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	if _, err := exec.LookPath("sh"); err == nil {
		t.Skip("PATH not emptied")
	}
	w := newWorld(t)
	w.ready()
	if r := w.event("navigate", nil); r != "" {
		t.Error(r)
	}
}

// stop revokes a Chrome while the hook handles select_browser's result: the
// hook reads the grant again under the grants lock, so it does not write
// the revoked Chrome back.
func TestStopDuringPostToolUse(t *testing.T) {
	w := newWorld(t)
	w.record()
	if r := w.event("select_browser", map[string]any{"deviceId": "NEST"}); r != "" {
		t.Fatal(r)
	}
	afterLoad = func() {
		if err := w.g.Paths.Revoke("/nested/a"); err != nil {
			t.Error(err)
		}
	}
	defer func() { afterLoad = func() {} }()
	w.post("select_browser", map[string]any{"deviceId": "NEST"}, []any{map[string]any{"type": "text", "text": `Selected browser "x".`}})
	if g, err := w.g.Paths.LoadGrant(sid); g != nil || err != nil {
		t.Errorf("the revoked Chrome was granted again: %+v %v", g, err)
	}
}

// With only purpose or CDP Chromes configured, start without NAME has no
// Chrome to pick: the hint says no account Chrome is configured, and
// names the purpose Chromes (never a CDP one).
func TestNothingSetUpNoAccountChrome(t *testing.T) {
	w := newWorld(t)
	w.g.Config = &config.File{Chromes: map[string]config.Chrome{
		"chat":     {Account: "a@example.com", Purpose: "chat"},
		"work-dev": {Account: "a@example.com", CDP: true},
	}}
	r := w.event("navigate", map[string]any{})
	if !strings.Contains(r, "No account Chrome is configured") || !strings.Contains(r, "claude-chrome start chat") ||
		strings.Contains(r, "work-dev") || strings.Contains(r, "No Chrome is configured") {
		t.Errorf("%q", r)
	}
	w.g.Config = &config.File{Chromes: map[string]config.Chrome{"work-dev": {Account: "a@example.com", CDP: true}}}
	r = w.event("navigate", map[string]any{})
	if !strings.Contains(r, "No account Chrome is configured") || strings.Contains(r, "work-dev") ||
		!strings.Contains(r, "under chromes in") {
		t.Errorf("CDP only: %q", r)
	}
}

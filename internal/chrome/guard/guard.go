// Package guard is claude-chrome's hook: Claude in Chrome tools are used
// only with the Chromes `claude-chrome start` granted to the session, and
// Playwright opens nothing on the user's desktop unless the user confirms.
//
// It only compares the call with the grant start wrote: it starts, probes
// and repairs nothing. It is a port of the dot-claude nested-chrome
// plugin's guard_browser.py and guard_playwright.py, with the same
// decisions. It fails closed: on a bug it exits 1 with the error on
// stderr, and its hooks entries set onFailure: block.
package guard

import (
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"

	"github.com/mithro/go-claude-profile/internal/chrome/state"
	"github.com/mithro/go-claude-profile/internal/config"
)

// Prefix starts every Claude in Chrome tool's name.
const Prefix = "mcp__claude-in-chrome__"

// ChromesEnv is the session's allowed Chromes, set by claude-profile run.
const ChromesEnv = "CLAUDE_CHROMES"

// Event is the part of a hook event the guard reads.
type Event struct {
	HookEventName string          `json:"hook_event_name"`
	SessionID     *string         `json:"session_id"`
	ToolName      string          `json:"tool_name"`
	Cwd           string          `json:"cwd"`
	ToolInput     json.RawMessage `json:"tool_input"`
	ToolResponse  json.RawMessage `json:"tool_response"`
}

// Guard holds what the decisions read.
type Guard struct {
	Paths state.Paths
	// Env is the hook's environment (the session's).
	Env map[string]string
	// Playwright judges the Playwright servers; nil skips that rule.
	Playwright *Playwright
	// Alive reports whether the Chrome in a user-data-dir still runs
	// (ChromeAlive); nil skips the check.
	Alive func(dest string) bool
	// Config names the Chromes in refusals when CLAUDE_CHROMES is unset;
	// nil when it could not be read.
	Config *config.File
}

// Decision is a hook's answer; zero when the call goes ahead.
type Decision struct {
	Permission string // "deny" or "ask"
	Reason     string
}

func deny(format string, args ...any) Decision {
	return Decision{Permission: "deny", Reason: fmt.Sprintf(format, args...)}
}

// Run reads one event on in and writes the decision on out. An error is a
// bug in the guard or a grant it cannot read: the caller must exit 1.
func (g *Guard) Run(in io.Reader, out io.Writer) error {
	var ev Event
	if err := json.NewDecoder(in).Decode(&ev); err != nil {
		return fmt.Errorf("guard: cannot read the hook event: %w", err)
	}
	if ev.HookEventName == "" {
		return fmt.Errorf("guard: the hook event has no hook_event_name")
	}
	d, err := g.Handle(ev)
	if err != nil || d.Permission == "" {
		return err
	}
	return json.NewEncoder(out).Encode(map[string]any{"hookSpecificOutput": map[string]string{
		"hookEventName": "PreToolUse", "permissionDecision": d.Permission, "permissionDecisionReason": d.Reason}})
}

func (g *Guard) sid(ev Event) string {
	if ev.SessionID == nil {
		return ""
	}
	return *ev.SessionID
}

// how is what every refusal points to.
func (g *Guard) how() string {
	names := ""
	for _, n := range strings.Split(g.Env[ChromesEnv], ",") {
		if n = strings.TrimSpace(n); n != "" {
			if names != "" {
				names += ", "
			}
			names += n
		}
	}
	then := ", then select_browser the deviceId it prints. Do not use any other browser."
	if names != "" {
		return "Run `claude-chrome start NAME` with one of this session's Chromes (" + names + ")" + then
	}
	// As start without NAME: the account Chrome of the session's account.
	s := "Run `claude-chrome start`: without NAME it starts the account Chrome configured for this session's Claude account"
	if g.Config != nil {
		var accounts, purposes []string
		for _, n := range g.Config.ChromeNames() {
			switch c := g.Config.Chromes[n]; {
			case c.CDP: // never named by the hint
			case c.Purpose != "":
				purposes = append(purposes, n)
			default:
				accounts = append(accounts, n)
			}
		}
		path := config.Path(g.Env, g.Paths.Home)
		switch {
		case len(g.Config.Chromes) == 0:
			return "No Chrome is configured: add one under chromes in " + path + ", then run `claude-chrome start`" + then
		case len(accounts) == 0 && len(purposes) > 0:
			return "No account Chrome is configured, so `claude-chrome start` without NAME has none to start: run " +
				"`claude-chrome start " + purposes[0] + "` with a purpose Chrome (" + strings.Join(purposes, ", ") +
				"), or add an account Chrome under chromes in " + path + " and run `claude-chrome start`" + then
		case len(accounts) == 0:
			return "No account Chrome is configured (a CDP Chrome is for `claude-chrome cdp`, not these tools): " +
				"add one under chromes in " + path + ", then run `claude-chrome start`" + then
		}
		s += " (account Chromes: " + strings.Join(accounts, ", ") + "; a purpose or CDP Chrome starts only when named)"
	}
	return s + then
}

// afterLoad is a test seam: it runs between Handle's first read of the
// grant and any update of it.
var afterLoad = func() {}

// Handle decides on one event.
func (g *Guard) Handle(ev Event) (Decision, error) {
	sid := g.sid(ev)
	if ev.HookEventName == "SessionStart" {
		return Decision{}, g.Paths.SaveGrant(sid, nil)
	}
	if !strings.HasPrefix(ev.ToolName, Prefix) {
		if ev.HookEventName == "PreToolUse" && g.Playwright != nil {
			return g.Playwright.Decide(ev.ToolName, ev.Cwd)
		}
		return Decision{}, nil
	}
	tool := strings.TrimPrefix(ev.ToolName, Prefix)
	grant, err := g.Paths.LoadGrant(sid)
	if err != nil {
		return Decision{}, err
	}
	afterLoad()
	var inp map[string]any
	if len(ev.ToolInput) > 0 && string(ev.ToolInput) != "null" {
		if err := json.Unmarshal(ev.ToolInput, &inp); err != nil {
			return Decision{}, fmt.Errorf("guard: tool_input: %w", err)
		}
	}
	switch ev.HookEventName {
	case "PreToolUse":
		return g.before(tool, inp, sid, grant)
	case "PostToolUse":
		dev, _ := inp["deviceId"].(string)
		if tool == "select_browser" && grant != nil && slices.Contains(grant.Devices(), dev) &&
			strings.HasPrefix(textOf(ev.ToolResponse), "Selected browser") {
			// Read again under the lock: a stop may have revoked it since.
			return Decision{}, g.Paths.UpdateGrant(sid, func(now *state.Grant) *state.Grant {
				if now != nil && slices.Contains(now.Devices(), dev) {
					now.Selected, now.SelectedDevice = true, dev
				}
				return now
			})
		}
	}
	return Decision{}, nil
}

func (g *Guard) before(tool string, inp map[string]any, sid string, grant *state.Grant) (Decision, error) {
	if grant == nil {
		return deny("No Chrome is set up for this session. %s", g.how()), nil
	}
	var ids []string
	for _, c := range grant.All() {
		if c.Device == "" {
			continue
		}
		if c.Name != "" {
			ids = append(ids, fmt.Sprintf("%s (%s)", c.Device, c.Name))
		} else {
			ids = append(ids, c.Device)
		}
	}
	sel := fmt.Sprintf("Call select_browser with deviceId %s. If that fails: %s", strings.Join(ids, " or "), g.how())
	switch {
	case tool == "list_connected_browsers":
		return Decision{}, nil
	case tool == "select_browser":
		dev, _ := inp["deviceId"].(string)
		if !slices.Contains(grant.Devices(), dev) {
			return deny("That is not a browser set up for this session. %s", sel), nil
		}
		// Unselected until it succeeded; read again under the lock.
		return Decision{}, g.Paths.UpdateGrant(sid, func(now *state.Grant) *state.Grant {
			if now != nil {
				now.Selected, now.SelectedDevice = false, ""
			}
			return now
		})
	case tool == "switch_browser" || tool == "browser_batch" && choosesBrowser(inp):
		return deny("%s must not choose the browser. %s", tool, sel), nil
	case grant.Selection() == "":
		return deny("No browser set up for this session is selected. %s", sel), nil
	}
	// The selected Chrome must still run: once it is gone, its deviceId may
	// answer for nothing, or for a Chrome started since. Only its state file
	// and /proc are read, so the hook stays fast and starts nothing.
	if g.Alive != nil {
		for _, c := range grant.All() {
			if c.Device != grant.Selection() || g.Alive(c.Dest) {
				continue
			}
			name := c.Name
			if name == "" { // a grant the Python wrote
				name = strings.TrimPrefix(strings.TrimPrefix(filepath.Base(c.Dest), "chrome-nested-"), "chrome-purpose-")
			}
			return deny("The selected Chrome %s is not running. Run `claude-chrome start %s`, then select_browser the "+
				"deviceId it prints. Do not use any other browser.", name, name), nil
		}
	}
	return Decision{}, nil
}

// ChromeAlive reports whether the Chrome in a user-data-dir runs, from its
// state file and /proc alone.
func ChromeAlive(proc state.Proc) func(dest string) bool {
	return func(dest string) bool {
		st, err := state.Load(dest)
		return err == nil && st != nil && proc.Alive(st, state.KeyChrome)
	}
}

// choosesBrowser: a batch that selects or switches the browser, or one
// whose actions cannot be read.
func choosesBrowser(inp map[string]any) bool {
	actions, ok := inp["actions"].([]any)
	if !ok {
		return true
	}
	for _, a := range actions {
		m, ok := a.(map[string]any)
		if !ok {
			return true
		}
		name := strings.TrimPrefix(fmt.Sprint(m["name"]), Prefix)
		if name == "select_browser" || name == "switch_browser" {
			return true
		}
	}
	return false
}

// textOf is all text of an MCP result, whichever shape it arrives in.
func textOf(raw json.RawMessage) string {
	var v any
	if len(raw) == 0 || json.Unmarshal(raw, &v) != nil {
		return ""
	}
	return text(v)
}

func text(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case map[string]any:
		if c, ok := x["content"]; ok {
			return text(c)
		}
		return text(x["text"])
	case []any:
		parts := make([]string, len(x))
		for i, e := range x {
			parts[i] = text(e)
		}
		return strings.Join(parts, "\n")
	}
	return ""
}

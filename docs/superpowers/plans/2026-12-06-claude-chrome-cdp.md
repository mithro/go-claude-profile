# claude-chrome CDP Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Let a session that holds a grant for a CDP-enabled Chrome list its
tabs and evaluate JavaScript in one of them (`claude-chrome cdp NAME tabs`,
`claude-chrome cdp NAME eval`), replacing the Python plugin's
`nested_chrome.py --cdp/--port` and `cdp_eval.py`, without any TCP
DevTools port.

**Architecture:** A Chrome configured with `"cdp": true` is launched with
`--remote-debugging-pipe`. Inside its scope, `scope-exec` (after starting
the bus proxy) makes two pipes, starts `claude-chrome cdp-broker` holding the
browser-side ends, and execs Chrome through `/bin/bash` so the other ends land
on fds 3 (Chrome reads) and 4 (Chrome writes). The broker serves a 0600
Unix socket in the 0700 `$XDG_RUNTIME_DIR/claude-chrome/`, takes only peers
of its own uid (`SO_PEERCRED`), serves one client at a time, renumbers
message ids so a late answer never reaches the next client, detaches a
client's target sessions when it leaves, and exits (removing the socket)
when Chrome's end of the pipe closes. The `cdp` commands check the calling
session's grant (`CLAUDE_CODE_SESSION_ID`, as `start` does) before dialling.

**Tech Stack:** Go standard library only (no websocket: the pipe protocol is
NUL-delimited JSON).

**Spec:** `docs/superpowers/specs/2026-12-05-claude-chrome-design.md`
(section "CDP", added by this plan).

## Global Constraints

- No TCP DevTools port, ever: `--remote-debugging-port` stays a wrong setup.
- Opt-in per Chrome in config.json only (`chromes.<name>.cdp`); a change
  needs the Chrome restarted, and `start` refuses a running Chrome whose
  setup differs.
- A CDP Chrome is never picked as the default when `CLAUDE_CHROMES` is
  unset; the guard is unchanged.
- Bounded: messages 64 MiB, expressions 1 MiB, one connection at most
  10 minutes, `--timeout` (default 30 s) per command.
- Tests never touch the user's displays, Chromes, grants or clipboard; live
  tests use private displays from :70 and profiles under ./_tmp.
- Public repository: example.com/example.org only.

## Pipe verification (done before this plan)

Google Chrome 158 with `--headless=new --remote-debugging-pipe
--user-data-dir=<non-default>`, started through the `google-chrome` wrapper
and a `/bin/sh -c 'exec 3<&5 4>&6 5<&- 6>&-; exec "$0" "$@"'` remap:
`Browser.getVersion` and `Target.getTargets` answered over fd 3/fd 4 as
NUL-terminated JSON. Closing the write end made Chrome log "Connection
terminated while reading from pipe" and **exit** (status 0). So Chrome itself
keeps a copy of that write end: a broker that dies leaves Chrome running
without CDP rather than closing it.

---

### Task 1: Config key and Chrome arguments

**Files:**
- Modify: `internal/config/chromes.go` (`Chrome.CDP bool \`json:"cdp"\``)
- Modify: `internal/chrome/prep/args.go` (`ChromeArgs(dest, w, h, hosts, cdp bool)`, `WrongSetup(running, dest, hosts, cdp bool)`)
- Modify: `internal/cli/list.go` (`cdp` in `list --json`, omitted when false)
- Test: `internal/config/chromes_test.go`, `internal/chrome/prep/*_test.go`

- [ ] Test: config `{"chromes": {"x": {"account": "a@example.com", "cdp": true}}}` loads with `CDP == true`; `"cdp": "yes"` is an error.
- [ ] Test: `ChromeArgs(..., true)` contains `--remote-debugging-pipe`; `WrongSetup` of a cdp Chrome running without it says `it runs without --remote-debugging-pipe`; of a plain Chrome running with it says `it runs with --remote-debugging-pipe`; `--remote-debugging-port=0` is always wrong.
- [ ] Implement, run `go test ./internal/config/ ./internal/chrome/prep/ ./internal/cli/`, commit.

### Task 2: Framing and broker (`internal/chrome/cdp`)

**Files:**
- Create: `internal/chrome/cdp/wire.go`: `ReadMsg(r *bufio.Reader, max int) ([]byte, error)` (an oversized message is skipped and `ErrTooLarge` returned), `WriteMsg(w io.Writer, b []byte) error`.
- Create: `internal/chrome/cdp/broker.go`: `type Broker struct{ ToChrome io.Writer; FromChrome io.Reader; UID int; PeerUID func(*net.UnixConn) (int, error); MaxConn time.Duration; Log func(string, ...any) }`, `func (b *Broker) Serve(ln *net.UnixListener) error` (returns when FromChrome ends), `func Listen(path string) (*net.UnixListener, error)` (removes a stale socket, binds under umask 077, chmods 0600), `func PeerUID(c *net.UnixConn) (int, error)` (SO_PEERCRED).
- Test: `internal/chrome/cdp/broker_test.go` with a fake Chrome on two `io.Pipe`s.

- [ ] Tests: a request is forwarded with a new id and the answer returns with the client's id; an answer for a client that left is dropped and not seen by the next client; a peer with another uid is closed unanswered; events with a `sessionId` reach only the client that attached it; on disconnect the broker sends `Target.detachFromTarget` for each session the client attached; EOF from Chrome ends `Serve` and removes the socket; the socket is mode 0600; an oversized message is dropped without desynchronising.
- [ ] Implement, `go test -race ./internal/chrome/cdp/`, commit.

### Task 3: Client (`internal/chrome/cdp/client.go`)

- `func Dial(path string, uid int, timeout time.Duration) (*Client, error)`: refuses a path that is not a socket of uid with mode 0600, or a listener of another uid.
- `func (c *Client) Call(method string, params any, session string) (json.RawMessage, error)` (`*ProtocolError` for an `error` answer; events skipped).
- `func (c *Client) Pages() ([]Target, error)`; `type Target struct{ ID, Type, URL, Title string }`.
- `func (c *Client) Eval(targetID, expr string, await bool) (json.RawMessage, error)`; an exception is `*Exception{Text string}`; `undefined` is `null`.
- [ ] Tests against a fake broker+Chrome from Task 2: Pages filters `type == "page"`; Eval attaches with `flatten`, evaluates with `returnByValue` and `awaitPromise` as asked, detaches; exception text comes from `exceptionDetails.exception.description`, else `.text`.
- [ ] Implement, test, commit.

### Task 4: Launch path

**Files:**
- Modify: `internal/chrome/busproxy/busproxy.go`: `Exec(upstream, socket, argv, env, wrap func([]string) ([]string, error))`; the sync fd is moved to a new descriptor of at least 10 (`F_DUPFD`) instead of clearing close-on-exec on the original, so that fds 3 and 4 are free for Chrome.
- Create: `internal/chrome/cdp/pipe.go`: `func Wrap(self, socket string, argv, env []string, ready time.Duration) ([]string, []int, error)` starts `self cdp-broker --socket SOCKET` with the browser ends as its fds 3/4 and returns `/bin/bash -c 'exec 3<&A 4>&B A<&- B>&-; exec "$0" "$@"' argv...` (dash takes only one-digit descriptors, found by TestWrap), keeping a copy of the write end in Chrome.
- Modify: `internal/chromecli/launch.go`: `scope-exec --cdp SOCKET`; internal `cdp-broker --socket SOCKET`; `cdp NAME tabs [--json] [--timeout S]`, `cdp NAME eval [--tab ID | --url-match RE] [--await] [--timeout S] EXPR|-`.
- Modify: `internal/chrome/launcher/create.go` (`--cdp` and `--remote-debugging-pipe` for a cdp Chrome; stale socket removed first), `start.go` (`wrongSetup` adds "its CDP broker is gone"), `launcher.go` (`pick` skips cdp Chromes as an implicit default), `commands.go` (status `cdp up|gone`; stop removes a dead socket), `doctor.go` (`cdp` in the Chrome line).
- Create: `internal/chrome/launcher/cdp.go`: `CDPSocket(c Chrome) string`, `(l *Launcher) CDPTabs(name string, asJSON bool, timeout time.Duration) error`, `(l *Launcher) CDPEval(name string, o EvalOptions) error`, with the grant check (session id required; the grant must list the Chrome's directory; the Chrome must run).
- [ ] Unit tests in `internal/chrome/launcher/cdp_test.go` (world fake): refused without a session, without a grant, for a non-cdp Chrome, for a stopped Chrome; `pick` default skips a cdp Chrome; scope-exec argv carries `--cdp` and Chrome `--remote-debugging-pipe`; status shows `cdp gone` with no socket.
- [ ] Implement, `make test vet fmt-check`, commit.

### Task 5: Live test

**Files:** `internal/chromecli/live_cdp_test.go` (`chromelive` tag).

- [ ] Start a cdp Chrome on a private Xvfb (≥ :70) with a ./_tmp profile; `cdp live tabs` lists `about:blank`; `cdp live eval 1+1` prints `2`; `--await 'new Promise(r => setTimeout(() => r("ok"), 50))'` prints `"ok"`; `eval 'throw new Error("boom")'` exits 1 naming `boom`; another session id without a grant is refused; the socket is 0600 and its directory 0700; no process listens on TCP for Chrome (no `--remote-debugging-port`); killing the broker leaves Chrome running and status says `cdp gone`; after `stop` the broker is gone and the socket removed.
- [ ] `make test-chrome-live`, commit.

### Task 6: Docs

- [ ] README: the `cdp` commands, the `cdp` key, the security model (pipe, socket, uid check, grants, what same-uid code can still do).
- [ ] Spec: a "CDP" section and the decision row; checklist `docs/superpowers/plans/2026-12-06-claude-chrome-cdp-test-checklist.md` mapping the Python's `--cdp/--port` and `cdp_eval.py` behaviour to Go tests.
- [ ] Commit; both packaging scripts; push; PR.

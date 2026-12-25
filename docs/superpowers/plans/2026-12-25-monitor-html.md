# Monitor as an HTML page Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** `claude-profile monitor --html` writes one reading as a self-contained page and opens it; `monitor --serve` serves a page on loopback that shows the reading again every 5 s while looked at.

**Architecture:** `monitor.Rows` stays the one place that decides what a cell says. A new package `internal/monitor/page` paints rows as HTML with `html/template`; `internal/cli/monitorhtml.go` has the one-shot writer and the HTTP handler around it.

**Tech Stack:** Go standard library only (`net/http`, `html/template`, `embed`, `crypto/rand`, `crypto/subtle`).

**Spec:** `docs/superpowers/specs/2026-12-25-monitor-html-design.md`

## Global Constraints

- No dependency outside the standard library.
- The page is self-contained: no `src`, `href` or `url(` that names another origin.
- `monitor --json`'s keys do not change.
- The terminal screen draws exactly what it drew: the tests in `internal/tui` and `internal/cli` are not edited to pass.
- The server answers GET and HEAD only, on loopback only, behind a 128-bit token compared in constant time; the token is never on a command line, in a log or in an error.
- Usage errors exit 2 (`usage.Errorf`, `fail`).
- Tests run with `TMPDIR=$PWD/_tmp GOTMPDIR=$PWD/_tmp` (`make _tmp` first); nothing in `/tmp`.
- Commits are small and named `<area>: <what is now true>`.

## Review Focus

- A session's name, directory or tmux window holding `<`, `&`, quotes or `</script>`: escaped everywhere it is shown, the `<title>` included (Task 2).
- A snapshot with no session at all: the page still renders, with the terminal's note (Task 2).
- An account with no colour, and one whose address is empty ("not logged in"): a heading with no style, no broken CSS (Task 2).
- A request with the right token but a `Host` of another name (DNS rebinding), and one through `ssh -L` on another port (`localhost:8080`): 403 and 200 (Task 4).
- `--html` where the state directory does not exist yet, and where `xdg-open` is missing: the file is written 0600 and the path printed, exit 0 (Task 3).

---

### Task 1: what a painter outside internal/monitor needs

**Files:** Modify `internal/monitor/view.go`, `internal/tui/monitor.go`; create `internal/monitor/totals.go`, `internal/monitor/totals_test.go`.

**Produces:**
- `func (r Row) MarkCell() (text, code string)`
- `func (r Row) Cell(id string) (text, code string)`
- `type Totals struct { Running, Busy, Waiting, Suspended int; CPU float64; Memory int64 }`
- `func (s Snapshot) Totals() Totals` (the body of `tui.Monitor.totals`)
- `func (s Snapshot) Title() string` (the text of `tui.Monitor.Title` for a snapshot: `claude monitor: 12 running, 2 busy, …`)

- [ ] Test `TestTotals`: two running sessions (one busy, one waiting, one of them `Counted`), one suspended: counts as in the terminal, the counted one's CPU and memory left out; `Title()` is `claude monitor: 2 running, 1 busy, 1 waiting, 1 suspended, 50% CPU, 1.0G`. Test `TestRowCells`: `Rows` of a snapshot, a session row's `Cell("mem")` and `MarkCell()` give the text and code `Row.Line` draws.
- [ ] Run: fails (undefined).
- [ ] Implement; `tui.Monitor.totals` and `Title` call them (nil snapshot kept as now).
- [ ] `go test -race ./internal/monitor/ ./internal/tui/`: pass, no test edited.
- [ ] Commit `monitor: a row's cells and a reading's totals can be read from outside`.

### Task 2: the page

**Files:** Create `internal/monitor/page/page.go`, `page.tmpl` (embedded), `page_test.go`.

**Consumes:** Task 1.

**Produces:**
```go
type Page struct {
    Rows     []monitor.Row
    Order    []string          // the columns shown, in order
    Title    string            // the document's <title>
    Totals   monitor.Totals
    Installed string           // "" unknown
    Outdated int               // sessions on an old Claude Code
    Note     string            // Snapshot.RestartNote(), "" for none
    TakenAt  time.Time
    Colours  map[string]string // account -> CSS colour ("#rrggbb"); none for no colour
    Full     bool              // the transcripts are read
    Served   bool              // the page of --serve: it fetches "table" every Period
    Period   time.Duration
}
func Render(w io.Writer, p Page) error       // the whole document
func RenderTable(w io.Writer, p Page) error  // the part that changes: title line and table
func Class(code string) (class string, ok bool) // an SGR code's CSS class
```
- The changing part is one element, `<div id="reading" data-taken="RFC3339">…</div>`; `RenderTable` writes exactly that element and `Render` contains the same bytes.
- Row classes: the row's `Kind`, plus `busy`, `alert`, `dim`. Cell classes from `Class`: `32`→`green`, `33`→`yellow`, `31;1`→`alert`, `36`→`cyan`, `2`→`dim`, `90`→`dim`, `1`→`bold`, `""`→`""`.
- An account row's colour is an inline `style="color:…"` only when `Colours` has a value that matches `^#[0-9a-f]{6}$`.
- Stale after `3*Period` when served, 5 minutes when not; the script is inline, and the served one fetches `table` (a relative URL) while `document.visibilityState == "visible"`.

- [ ] Tests, on a fixture snapshot made with `monitor.Rows`: `TestPageHasEveryRow` (each row's name in order; a session's cell texts equal `Row.Cell`'s; shown columns' heads present, a hidden one absent); `TestPageEscapes` (label `<script>alert(1)</script>`, cwd with `"`, title with `</title>`: no raw `<script>alert` and no raw `</title><` from the data); `TestPageSelfContained` (no `http://`, `https://` or `"//` in the output); `TestEveryCodeHasAClass` (every code in the cells and marks of rows covering busy, waiting, alert, outdated, deleted binary, remote on and failed, Chrome selected, suspended has `ok`); `TestTableIsPartOfPage` (`Render`'s output contains `RenderTable`'s); `TestPageEmpty` (no sessions: renders, says `No session is running or suspended.`); `TestAccountColour` (a good colour is in a style, `red;background:url(x)` is not).
- [ ] Run: fail. Implement. Run: pass.
- [ ] Commit `monitor page: a reading's rows as a self-contained HTML page`.

### Task 3: monitor --html

**Files:** Create `internal/cli/monitorhtml.go`, `internal/cli/monitorhtml_test.go`; modify `internal/cli/monitor.go`.

**Produces:**
- flags `--html`, `--output FILE`, `--no-open` (and `--serve`, `--listen ADDR` declared here, refused until Task 4 wires them).
- `func monitorPage(w *world, snap monitor.Snapshot, order []string, full bool) page.Page`
- `func monitorHTMLPath(env map[string]string, home string) string` (`monitor.html` beside `monitor.json`)
- `func writePrivate(path string, data []byte) error` (0700 directory, temporary file, 0600, rename)
- `func openInBrowser(d Deps, path string) error` (`d.LookPath("xdg-open")`, `d.Run`)

Refusals (exit 2): two of `--html --serve --once --json` (`give one`); `--output` without `--html`; `--listen` without `--serve`; `--no-open` without either; `--sample` with `--serve`.

- [ ] Tests (the fixture of `monitorWorld`): `TestMonitorHTMLWritesAndOpens` (file at the state path, mode 0600, holds a session's name; stdout is the path and a newline; `xdg-open <path>` was run); `TestMonitorHTMLNoOpen` (nothing run); `TestMonitorHTMLOutputStdout` (`--output -`: the page on stdout, nothing run, no file); `TestMonitorHTMLOutputFile`; `TestMonitorHTMLOpenFails` (no `xdg-open`: exit 0, file written, stderr says the page was not opened); `TestMonitorHTMLUsage` (each refusal exits 2).
- [ ] Run: fail. Implement. Run: pass.
- [ ] Commit `monitor --html: one reading as a page, opened in the browser`.

### Task 4: monitor --serve

**Files:** Modify `internal/cli/monitorhtml.go`, `internal/cli/monitor.go`; create `internal/cli/monitorserve_test.go`.

**Produces:**
```go
// monitorServer answers the page and its table behind token.
type monitorServer struct {
    token  string
    period time.Duration
    now    func() time.Time
    read   func(noTranscripts bool) monitor.Snapshot
    page   func(snap monitor.Snapshot, full bool) page.Page
    // … the last reading, a mutex, whether a full reading is being made
}
func (s *monitorServer) ServeHTTP(w http.ResponseWriter, r *http.Request)
func newToken() (string, error)          // 32 hex digits from crypto/rand
func loopbackHost(hostport string) bool  // localhost, 127.0.0.0/8, [::1]; any port or none
func loopbackListen(addr string) error   // usage error unless the host is loopback
```
- Order of checks: `Host` (403), method (405), token (404), then `/<token>/` (page), `/<token>/table` (fragment), else 404. `/<token>` without the slash redirects to it.
- Readings: the first is `read(true)`, answered at once, and a `read(false)` starts in the background; after that a request makes `read(false)` when the last reading is `period` old or more, and gets the last one otherwise. One reading at a time (the mutex); `monitor.Monitor` is not safe for two.
- Headers on every answer, the refusals included: `Cache-Control: no-store`, `Referrer-Policy: no-referrer`, `X-Content-Type-Options: nosniff`, `X-Frame-Options: DENY`, `Content-Security-Policy: default-src 'none'; style-src 'unsafe-inline'; script-src 'unsafe-inline'; connect-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'`.
- `--serve`: `net.Listen("tcp", addr)`, prints `http://<addr>/<token>/` on stdout, writes `monitor-open.html` (0600, state directory: a refresh and a link to the URL) and opens that unless `--no-open`, serves until SIGINT/SIGTERM (`signal.NotifyContext`), `Shutdown`, removes `monitor-open.html`, exit 0. `http.Server` with `ReadHeaderTimeout` and an `ErrorLog` that discards (a log line could carry a path).

- [ ] Tests with `httptest.NewRecorder`: `TestServeNeedsTheToken` (none, wrong, a prefix of it: 404 with an empty body); `TestServeHost` (`evil.example`: 403; `localhost:8080`, `127.0.0.1:9`, `[::1]:9`: 200); `TestServeMethods` (POST 405); `TestServeHeaders` (on 200, 403, 404, 405); `TestServeTableIsThePagesPart`; `TestServeReadsOncePerPeriod` (fake clock: two requests in a period, one full reading; a period later, one more); `TestServeFirstAnswerDoesNotWait` (the first `read` call has `noTranscripts` true and the answer says `reading transcripts`); `TestLoopbackListen` (`0.0.0.0:0`, `192.168.1.2:80`, `:8080` refused, naming `ssh -L`; `127.0.0.1:0`, `localhost:0`, `[::1]:0` allowed); `TestMonitorServeOpensAFileNotTheURL` (through `cmdMonitor` with a seam that ends the server once it listens: stdout has the URL, the argv run is `xdg-open <state>/monitor-open.html` and no argument holds the token, the file is 0600 and gone afterwards).
- [ ] Run: fail. Implement. Run: pass.
- [ ] Try by hand: `make build`, `XDG_STATE_HOME=$PWD/_tmp/state ./claude-profile monitor --serve --no-open`, fetch the URL and the table with `curl`, and a wrong token.
- [ ] Commit `monitor --serve: the page on loopback behind a token, read again while looked at`.

### Task 5: completion and documentation

**Files:** `internal/cli/complete.go` (monitor's flags: `--html`, `--serve`, `--no-open`, `--output` a file, `--listen`), `internal/cli/monitor.go` (the command's summary), `README.md` (command table; "The monitor": the page, its two modes, what keeps it private, `ssh -L`, snap browsers and `--output`; what the monitor writes), `CLAUDE.md` (the monitor's paragraph).

- [ ] Change; `make check`: pass.
- [ ] Commit `README, completion: monitor --html and --serve`.

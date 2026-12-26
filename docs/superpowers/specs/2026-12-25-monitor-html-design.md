# claude-profile monitor as an HTML page

Issue #127. The second of its two uses, a page for several machines, is
`global-monitor` (issue #124), which has a design of its own and is built
on this one.

## Why

The monitor is a terminal screen: reading it needs a terminal on the
machine. A page can be left open in a browser tab beside other work, and
is the form `global-monitor` needs for its own page. The owner asked for
two modes: "a 'one shot' mode where it just writes a single html page and
opens it into a browser and an 'online' mode where it runs a local http
server which continually updates in a similar manner to the console
version".

## Goals

- `claude-profile monitor --html` makes one reading, writes it as one
  self-contained page and opens that page in the browser.
- `claude-profile monitor --serve` runs a local HTTP server whose page
  shows the reading again every 5 s while it is looked at, as the terminal
  screen does.
- The page shows what the terminal screen shows: the same rows, the same
  cells with the same text and marks, the same title figures. One piece of
  code decides what a cell says.
- A page that is no longer current says so: it shows when its reading was
  taken, and the served page says when it has lost its server.

## Not goals

- Doing anything to a session from the page (window, suspend, restart,
  limits, move). The page is read-only: the server answers GET only.
- Reaching the page from another machine directly. The server listens on
  loopback only; from elsewhere it is reached through `ssh -L`, as the
  nested Chrome's VNC socket is.
- Choosing and ordering columns in the page. It shows the columns the
  terminal screen was left with (`monitor.json`), in that order, as
  `--once` does.
- History or graphs. One reading at a time.
- Several machines: `global-monitor`.

## Anti-goals

- A second copy of the format rules (`1.2G`, `96%`, `▲2.1.339`, the
  sharing and slice notes) in JavaScript or in a template. They would
  drift from the terminal.
- A page that another local user, or a web page open in the same browser,
  can read: it carries session names, directories and account addresses.
- A reading made for a page nobody is looking at. Reading transcripts is
  the costly part, and the terminal screen slows to every 15 minutes when
  not looked at for that reason.

## Constraints

- Standard library only: `net/http`, `html/template`, `embed`.
- The page is self-contained: no script, style, font or image from
  anywhere else, in both modes.
- `monitor --json`'s keys do not change (the README lists them as an
  interface).
- A new flag goes into tab completion's table (`profileTable()`), and the
  README's monitor section and command table in the same branch.
- The account-quota work (issue #125, branch `account-quota`) adds an
  accounts block above the table, whose text will come from a function in
  `internal/monitor` beside `Rows` and `Head`. The page is built so that
  such a block is one more thing to paint; whichever branch merges second
  adds it to the page.

## Approaches

1. **One row model, three painters** (chosen). `monitor.Rows` already
   turns a reading into rows of cells, each with its text and a colour
   code, and the terminal screen and `--once` both draw those. The page
   is a third painter of the same rows, made in Go with `html/template`.
   The served page fetches the table again from its server. The cost: the
   rows' cells, now private to `internal/monitor`, get accessors, and the
   title's figures move from `internal/tui` to `internal/monitor` so both
   use them.
2. **The page draws itself from `monitor --json` in JavaScript.** Smoother
   in the browser, and the server is a few lines. Rejected: every format
   rule is written a second time, in another language, with no test that
   holds the two together.
3. **The terminal screen's own lines turned into HTML** (ANSI to
   `<pre>`). The least code. Rejected: it is cut to a terminal's width,
   carries the cursor and the footer, and is not a table a browser can
   lay out, wrap or copy from.

The owner chose 1 (through the remote control session, 25 December 2026).

## The design

### The commands

```
claude-profile monitor --html  [--output FILE] [--no-open] [--sample DURATION]
claude-profile monitor --serve [--listen ADDR] [--no-open]
```

- `--html`, `--serve`, `--once` and `--json` are four ways to show
  readings: two of them together is a usage error (exit 2).
- `--output`, `--listen` and `--no-open` without the mode they belong to
  are usage errors too.
- `--html` makes its reading as `--once` does (CPU rates over
  `--sample`, 1 s), writes the page and opens it.
  - The file is `monitor.html` in claude-profile's state directory
    (beside `monitor.json`), mode 0600, written to a temporary name and
    renamed, so a browser never reads half a page. *(Builder's call: the
    state directory, because `/tmp` is shared and RAM-backed. A browser
    packaged as a snap cannot read hidden directories of the home
    directory, this one included: the README says so and names
    `--output` with a path it can read. The owner's machine opens Google
    Chrome from a Debian package, which can.)*
  - `--output FILE` writes there instead; `--output -` writes to standard
    output and opens nothing.
  - It prints the file's path on standard output, opens it with
    `xdg-open`, and exits 0. Where `xdg-open` is missing or fails, the
    page is still written: it says so on standard error and exits 0 (the
    path was printed). `--no-open` only writes and prints.
- `--serve` listens, prints the page's URL on standard output, opens it
  unless `--no-open`, and serves until SIGINT or SIGTERM, then exits 0.
  - `--listen` is `127.0.0.1:0` by default: a free port. An address that
    is not loopback (`127.0.0.0/8`, `::1`, `localhost`) is a usage error
    that names `ssh -L`. *(Builder's call: no way to listen on every
    interface in this version; adding one is a change to this document
    first.)*
  - A port already in use is an error (exit 1) that says which. So is a
    name that is loopback as written and resolves to an address that is
    not: what is listened on is checked, not only what was asked for.
  - It needs no terminal, so it can run from a unit or under `nohup`.

### What keeps the served page private

Loopback keeps other machines out, but not other users of this machine,
nor a web page that makes the browser ask `127.0.0.1`. So:

- The URL carries a token: `http://127.0.0.1:PORT/<token>/`, 128 random
  bits from `crypto/rand`, new for each run. Every path that does not
  start with it answers 404 with nothing else. The token is compared in
  constant time.
- The `Host` header must name loopback: `localhost`, an address in
  `127.0.0.0/8` or `[::1]`, with any port or none. Anything else answers
  403. That stops DNS rebinding (the attacker's name is not loopback), and
  any port is allowed because `ssh -L 8080:127.0.0.1:PORT` makes the
  browser say `localhost:8080`. *(Builder's call.)*
- Only GET and HEAD are answered (405 otherwise).
- Every answer has `Cache-Control: no-store`, `Referrer-Policy:
  no-referrer`, `X-Content-Type-Options: nosniff`, `X-Frame-Options:
  DENY` and a Content-Security-Policy that allows the page's own inline
  style and script and a connection to its own origin, and nothing else.
- The token is printed with the URL on standard output and nowhere else:
  not in a log line, not in an error, and **not on a command line**
  (`/proc/*/cmdline` is readable by every local user). So the browser is
  not given the URL: `--serve` writes `monitor-open-<pid>.html` in the
  state directory (named for the process, so two servers do not share
  one), mode 0600 and renamed into place, a page that only sends the
  browser on to the URL (a refresh and a link), and `xdg-open` is given
  that file, in a session of its own: a browser it starts is not in the
  server's process group, and the Ctrl-C that ends the server does not
  end it. The file is removed when the server ends; a server that is
  killed leaves it, so one that is about to write its own (not with
  `--no-open`) first removes the regular files of that name whose pid
  is no process in `/proc` (`Deps.ProcRoot`), and nothing else. *(Builder's call, after
  the builder check: the alternative, a one-use path, still puts a
  secret on a command line.)*
- The token is new for each run, and that is firm. A server run from a
  unit gets a fixed port with `--listen 127.0.0.1:PORT`; its URL is on
  its standard output (the journal).

### The page

One HTML document, the same template for both modes.

- A title line with the terminal's figures: `claude-profile monitor`,
  the installed Claude Code, `N running, N busy` (and waiting and
  suspended when there are some), the total CPU and memory, the outdated
  note (`N outdated: /restart`), and when the reading was taken (date,
  time and zone: a page may be read days later). The document's
  `<title>` is the terminal's title (`claude monitor: 12 running, 2
  busy, …`), so a browser tab shows the figures.
- A `<table>`: a heading row (`WHERE`, `NAME`, then the columns) and one
  `<tr>` for each of `monitor.Rows`' rows, in their order. The row's kind
  is a class (`account`, `profile`, `chrome`, `tmux`, `session`,
  `note`), and so are busy, alert and dim. A heading row (account,
  profile, Chrome, tmux session) spans the frozen cells; its cells for
  the columns are as in the terminal. Indents are the terminal's (an
  account's profiles, a profile's tmux sessions, their sessions), as
  padding.
- Every cell's text is exactly the text the terminal would draw before it
  is cut to a width: the page cuts nothing. The first column stays in
  place while a wide table scrolls sideways (CSS `position: sticky`).
- A column's heading has its `About` text as its `title` (a tooltip).
- Colours: each SGR code the rows use maps to a class (`32` green, `33`
  yellow, `31;1` bold red, `36` cyan, `2` and `90` dim, `1` bold). An
  account's heading has the account's colour, from the same source as
  the terminal's (the configuration's `ColourFor`), as a CSS colour. A code with no class
  is drawn plain, and a test fails when `Rows` produces one that has
  none.
- Light and dark by `prefers-color-scheme`. Monospace for the cells so
  numbers line up as in the terminal.
- All text goes through `html/template`'s escaping: a session's name and
  directory are whatever was typed.
- The age: a few lines of inline script turn the reading's time into
  "12 s ago", and mark the page stale (the table faint, a line
  saying so) once the reading is older than five minutes in the one-shot
  page, or once the served page has had no answer for three periods. The
  served page counts its staleness from when it last had an answer, by
  the browser's clock alone: through `ssh -L` the reading's time is
  another machine's, and the two clocks may differ by more than a
  period. Its "ago" is the reading's age all the same: each answer has
  the server's own time beside the reading's (`data-now` beside
  `data-taken`, from `page.Page.Now`; the one-shot page has none), and
  the age is their difference plus how long the browser has had the
  answer, so the two clocks are never compared. Without script the
  absolute time is still there.

### The served page's updates

- `GET /<token>/` is the whole page. `GET /<token>/table` is the part
  that changes (title line and table) as an HTML fragment made by the
  same template.
- The page's script fetches `table` every 5 s **while the document is
  visible** (`document.visibilityState`), and at once when it becomes
  visible again, and swaps the fragment in. That is the terminal's
  "viewed" rule: a hidden tab asks for nothing.
- The server makes a reading only when asked, and about one every 5 s
  at most: a request gets the last reading again unless that one was
  begun 4.5 s ago or more. The time is counted from when a reading was
  begun, not from when it was done, and is a tenth short of the page's
  5 s, because the page asks 5 s after it asked last, on a timer that
  is a little early now and then: counted otherwise, every second
  request would get the reading before it again. A reading made in the
  background that panics is caught there, and ends nothing. Two
  tabs, or two browsers, share readings. So nobody looking means no
  reading, with no timer in the server.
- CPU rates are over the time between two readings, as in the terminal
  screen: the first reading has none (`·`), and one made after nobody
  looked for a while has a rate over that whole gap, as the terminal's
  slow reading has.
- The first page comes at once: the first reading is made without the
  transcripts (`NoTranscripts`), the page says `reading transcripts…`
  where the terminal does, and the full reading follows in the
  background for the next fetch.
- When a fetch fails (the server was stopped, the tunnel dropped), the
  page keeps what it has, says `no answer from claude-profile since
  HH:MM:SS`, goes stale, and keeps trying. When the server is started
  again it has a new token, so the old page stays stale: it says to open
  the new URL.
- Without script, the whole page has a `<noscript>` refresh every 5 s.

### The code

- `internal/monitor`: `Row` gets what a painter outside the package
  needs: the mark's and each cell's text and code (`Row.MarkCell()`,
  `Row.Cell(id)`). The title's figures (`totals`, the title text) move
  here from `internal/tui` as methods of `Snapshot`, and
  `internal/tui/monitor.go` calls them: no change in what the terminal
  draws (its tests stay as they are and pass).
- `internal/monitor/page` (new): the template (embedded), the SGR-to-class
  table, and `Render(w, Page)` / `RenderTable(w, Page)`, where `Page` is
  what is drawn and nothing it is worked out from: the rows
  (`[]monitor.Row`, already made), the title's figures and texts, when
  the reading was taken, the columns' order, the accounts' colours, the
  mode (one-shot or served, with its period) and whether the transcripts
  are read. It reads nothing and knows no HTTP. It takes rows, not a
  snapshot, for `global-monitor`: that will add a machine level as
  further rows (a new kind, `machine`, and keys that carry the machine),
  made in `internal/monitor` from several readings, and this package then
  paints them with one more class. No endpoint here is for
  `global-monitor` to read: it reads readings over ssh, not pages.
- `internal/cli/monitorhtml.go` (new): the one-shot page, and what the
  two modes share (the page of a reading, the private file, opening the
  browser). `internal/cli/monitorserve.go` (new): the server, an
  `http.Handler` made from a function that returns a reading, a clock
  and the token, so tests drive it with `httptest` and no real port;
  the listener, the signal and opening the browser are around it.
  Opening goes through `Deps.LookPath` and `Deps.RunDetached`
  (`xdg-open`, in a session of its own), so tests record it and open
  nothing.
- `internal/cli/monitor.go`: the flags and their refusals.
- `internal/cli/complete.go`: the new flags.
- `README.md`: the command table, "The monitor" (a part on the page and
  its two modes, what keeps it private, how to reach it with `ssh -L`),
  and the note that `monitor` writes `monitor.html`.
- `CLAUDE.md`: the monitor's paragraph says what it now writes and that
  `--serve` listens on loopback behind a token.

### Tests

- The page from a fixture snapshot: every row of `Rows` is there in
  order, a session's cells say what `Row.Text` says for the same view
  with nothing cut, the heading has every shown column, hidden columns
  are absent.
- Escaping: a session named `<script>alert(1)</script>` and a directory
  with quotes come out escaped, in the table and in `<title>`.
- Self-contained: the page has no `http://`, `https://` or `//` URL in
  a `src`, `href` or `url(`.
- Every SGR code `Rows` can produce has a class.
- The server, through `httptest`: no token 404, wrong token 404, wrong
  `Host` 403, POST 405, the headers above on every answer, the fragment
  is the same HTML as that part of the whole page, two requests within
  the period make one reading and two a period apart make two (a fake
  clock), the first answer does not wait for transcripts.
- The command: the refusals (two modes, a flag without its mode, a
  listen address that is not loopback), `--html` writes the file 0600
  and prints its path and runs `xdg-open` on it, `--no-open` runs
  nothing, `--output -` prints the page, a failing `xdg-open` still
  exits 0 and says so.
- The terminal screen's tests are unchanged and pass.

## Left to the builder

- The page's exact look (spacing, the shades of each colour in light and
  dark), within "reads like the terminal screen".
- The names of the accessors and of the package's functions.
- How the served page says `reading transcripts…`.

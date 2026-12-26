# claude-profile global-monitor: the monitor of several machines

Issue #124. Built on the monitor's HTML page
(`2026-12-25-monitor-html-design.md`, issue #127), whose rows and page it
reuses.

## Why

`claude-profile monitor` shows the sessions of the machine it runs on.
With sessions on several machines, seeing all of them means an ssh
connection and a monitor on each in turn. The owner asked for
"`claude-profile global-monitor` which does the same thing but supports
reading the results from multiple machines in parallel", where "the
system should assume that a compatible version of `claude-profile` is
available on the remote machine and that running something 'like' `ssh
<machine name> claude-profile global-monitor --report` will start
reporting all the details needed over the ssh link. The ssh link should
be restart if it disconnects." Both the terminal screen and the HTML page
are to work for it.

## Goals

- One table with every machine's sessions: under a heading for each
  machine, exactly the rows `monitor` shows on that machine.
- Every form `monitor` has: the terminal screen, `--once`, `--json`,
  `--html` and `--serve`.
- Each remote machine is read over one ssh connection that stays open,
  runs `claude-profile global-monitor --report` there, and is started
  again when it ends.
- A machine that cannot be reached, or whose claude-profile cannot
  report, is a row that says so, and stops nothing else from being shown.
- Machines on different versions of claude-profile still read each
  other, as far as their versions allow.

## Not goals

- Acting on a remote session (window, suspend, restart, limits, move).
  From here a remote session is looked at only; the screen says so when
  asked to act on one. Sessions of this machine keep their actions. (The
  owner's ruling for the first version, 25 December 2026.)
- Installing or updating claude-profile on a remote machine.
- Setting ssh up. The machine's name is given to `ssh` as it is: keys,
  users, ports, jump hosts and connection sharing are `~/.ssh/config`'s.
- A daemon. Nothing runs on a remote machine but for the time a
  global-monitor here is connected to it.
- History, graphs, alerts.

## Anti-goals

- A password or passphrase prompt in the middle of the screen, or a
  screen that waits for one machine before showing the others.
- A remote machine that keeps reading transcripts every 5 s for a viewer
  that has gone, or that is not looking.
- A reading that is old shown as if it were current.

## Constraints

- Standard library only; `ssh` is the system's, run as a program.
- `monitor --json`'s keys and behaviour do not change.
- The configuration files (`config.base.json`, `config.host.json`,
  `config.local.json`) get no new key: an older claude-profile refuses
  a key it does not know, and the machines this is for are the ones
  most likely to share `config.base.json` and to be on different
  versions.
- New commands and flags go into tab completion's table and the README.
- The account-quota work (branch `account-quota`, issue #125) adds
  `accounts` to `Snapshot` and `monitor.AccountLines(snap, loc)`. A
  report carries the whole `Snapshot`, so its accounts come with it;
  showing a block per machine is added when both branches are merged.

## Approaches

1. **A stream of readings, laid out here** (chosen). The remote side
   sends each reading (`monitor.Snapshot`, with the few fields the JSON
   leaves out) as one line of JSON; this side makes the rows with
   `monitor.Rows`, as for its own reading, and paints them with the
   viewer's own columns and width. One layout code, and a remote machine
   on an older version still gets this machine's layout.
2. **Rows laid out there and sent.** Rejected: the viewer's columns,
   order and width are the viewer's, and a remote version would decide
   what a cell says here.
3. **`ssh HOST claude-profile monitor --json` run again for each
   reading**, as the issue first suggested. Nothing new on the remote
   side, but a new ssh connection and a new process each time, no CPU
   rate without a second reading and its wait, and every reading reads
   every transcript from the start. Rejected for the cost; the owner
   asked for a link that stays up.
4. **A summary line per machine and no sessions**, as the issue's notes
   suggested. Rejected by the owner's request: it "does the same thing".

## The design

### The commands

```
claude-profile global-monitor [--no-local]
        [--once | --json | --html [--output FILE] | --serve [--listen ADDR]]
        [--no-open] [--sample DURATION] [--timeout DURATION] [MACHINE…]
claude-profile global-monitor --report
```

- `MACHINE` is what `ssh` is given: a host name or an alias of
  `~/.ssh/config`. One that starts with `-` is a usage error (it would
  be an option to ssh). A name given twice is a usage error. The flags
  come before the machines, as for every command here: what starts with
  `-` after a machine is a usage error that says so, not a machine.
- With no `MACHINE`, the machines are those of
  `~/.config/claude-profile/machines.json` (below). With none there
  either, only this machine is shown, which is `monitor` with one
  heading more: no error.
- This machine is shown first, read in this process as `monitor` reads
  it, under its host name. `--no-local` leaves it out; with it and no
  machine at all, it is a usage error.
- A machine that is this machine is not read twice (a `machines.json`
  shared between machines lists the one it is read on). While this
  machine is shown, an entry is this machine when what ssh is given for
  it (`ssh`, not `name`: a name can be given to any machine) is this
  machine's host name or `localhost`: it gets no link. One that ssh
  reaches by another name is found by its hello, whose `host` is this
  machine's: its link is closed for good. Two host names are one
  machine's when they are the same, or, where either has no domain,
  when their first labels are. Each such machine is a row that says so
  (`this machine: not read twice`), with the state `self`, and is
  counted in nothing (an entry named exactly as this machine's own row
  is that row, and gets no second, also when it is reached by another
  name and its hello says it is this machine; should its hello say it
  is another machine, it is shown as `<name> (ssh <ssh>)`, since a name
  is in the table once, and a shared `machines.json` that reaches each
  machine by an address must work on the machine it names): it is not left out without a word, because two
  machines can have one name, and one taken for this machine by mistake
  must be seen. *(After the review: the first version compared first
  labels only, matched on `name` too, and showed nothing.)* With `--no-local` nothing is
  left out: `global-monitor --no-local localhost` reads this machine
  over ssh. *(Builder's call.)*
- The modes are `monitor`'s, with its rules for `--output`, `--listen`
  and `--no-open`. Bare, it is the terminal screen, and where that
  cannot open it is the usage error `monitor` gives, naming `--once`.
- `--timeout` (10 s) is how long `--once`, `--json` and `--html` wait
  for the machines' readings before printing what there is; a machine
  that has not answered by then is shown as not answering. It does not
  go with the screen or `--serve`, which never wait.
- `--sample` (1 s; 0 for none) is `monitor`'s, for the same three
  modes: CPU rates are measured over it. This machine is read as
  `monitor` reads it. A remote machine is asked for a reading, and
  `--sample` after its full one has come, for another, which is the one
  shown: its rates are over that time. A machine whose second reading
  has not come by `--timeout` is shown with its first, whose rates are
  over however long its transcripts took to read. With `--sample 0` the
  first full reading is shown. The protocol has no word for this: the
  viewer asks twice. *(Builder's call.)*
- Exit status: 0 when a reading was shown, whatever the machines
  answered (each one's state is in the table and in the JSON); 2 for a
  usage error; 1 when nothing could be shown (the page not written, the
  port in use).
- `--report` takes no other flag and no argument. It is for
  global-monitor itself to run, and is in help all the same.

### machines.json

`~/.config/claude-profile/machines.json`, beside the configuration
files:

```json
{"machines": ["x1c-work", {"name": "big", "ssh": "big.example.net", "command": "/opt/bin/claude-profile global-monitor --report"}]}
```

- An entry is a string (the name ssh is given, and the name shown), or
  an object: `name` (shown; required), `ssh` (what ssh is given; the
  name when not set), `command` (what is run there; `claude-profile
  global-monitor --report` when not set).
- Unknown keys are an error, as in the configuration files; so is a name twice,
  an empty one, and an `ssh` that starts with `-`.
- A missing file is no machines. The file is only read.
- Machines given on the command line take the file's place; one that
  the file also has by `name` gets the file's `ssh` and `command`.

### The report (the remote side)

`claude-profile global-monitor --report` writes lines of JSON on
standard output and reads lines on standard input. It runs until its
standard input ends (the ssh connection closed) or it cannot write.

- First it writes a hello:
  `{"claude_profile_report": 1, "version": "1.0.post12", "host": "x1c"}`.
  The number is the protocol's; `version` is claude-profile's; `host`
  is the machine's own name for itself.
- Then, for each line it reads that says `read`, it makes a reading and
  writes it: `{"reading": {…}, "full": true, "colours": {…}}`.
  - The first `read` is answered twice: at once with a reading made
    without the transcripts (`"full": false`), then with the full one,
    as the screen does.
  - While a reading is being made, further `read` lines are not queued:
    one more reading is made after it at most.
  - CPU rates are over the time between two readings, as in `monitor`'s
    screen, so the first has none.
- So the viewer sets the pace, and a viewer that is not looking, or has
  gone, costs the remote machine nothing. There is no timer there.
- `reading` is what `monitor --json` prints for `sessions`,
  `profiles`, `chromes`, `taken_at` and `installed_version`, and also
  what that JSON leaves out and the rows need: for a session
  `own_scope`, `counted`, `sharers`, `inside` and `inside_comm`; for a
  profile `reserved` and `own`. `monitor --json` itself does not gain
  them.
- `colours` is each account's colour there (`light`, `dark`, `xterm`),
  for the accounts' headings: an account's colour is its machine's
  config's.
- A line it reads that is not `read` is ignored (a later version may
  say more). Nothing is written to standard error that a reading
  holds; a failure to load the config there is written to standard
  error and ends it with status 1.
- A reader ignores keys it does not know and takes a missing key as its
  zero value. A hello with a protocol number greater than the reader's
  is "a newer claude-profile than this one": shown as such, and its
  readings are still read as far as they go. Lines before the hello
  that are no hello are passed over (a shell there may greet on
  standard output); a program that ends without one is "its
  claude-profile cannot report", with the last line of its standard
  error, else the first line it said. *(Builder's call, while building:
  the first draft refused at the first such line.)*

### The links (this side)

One for each remote machine, each on its own: none waits for another.

- It runs `ssh -T -o BatchMode=yes -o ConnectTimeout=10 -o
  ServerAliveInterval=15 -o ServerAliveCountMax=3 -- <ssh> <command>`.
  `BatchMode` is what keeps a password prompt off the screen: a machine
  that would ask fails, and says so in its row. The options come before
  `--`, so `~/.ssh/config` can still set everything else.
- A link is one of: `connecting`, `connected` (a hello was read),
  `lost` (it ended; it will be started again), with when that began
  and, for `lost`, why: the last line ssh or the remote command wrote
  to standard error, cut to a line, or how it ended.
- When it ends it is started again after 1 s, then 2, 4, … to 60 s at
  most; a reading received puts the wait back to 1 s. It is started
  again for as long as global-monitor runs.
- When a reading is wanted, `read` is written to every connected link.
  For the screen that is every 5 s while the terminal has the focus and
  every 15 minutes while it has not, at once on Ctrl-R and on getting
  the focus back, and once when a link connects: the screen's own
  timer. For `--serve`, when its page asks and the last is a period
  old. For the one-shot modes, once.
- A machine's last reading stays shown while its link is lost, marked
  as old, with since when: where things were is worth more than a blank.
- A link that is up may still not answer (the reporter hangs, a reading
  there takes minutes). A `read` not answered within 15 s makes the
  machine's reading old, as a lost link's is, its link still
  `connected`; one not answered within 60 s ends the link (`lost`: `no
  reading for 1m0s`), and it is started again. Whoever shows the
  machine is told at both moments. *(Builder's call.)*
- A program that has not said hello within 30 s is ended and started
  again, and so is one that writes a line longer than 64 MiB (a reading
  of a busy machine is a few megabytes; a line that only grows is not
  kept). Standard error is read a line's first 4 kB at a time. Ending
  a program is waited for 5 s; one that will not end is left behind.
- After a link is made again, the reading from before it is old until
  the new connection has brought one, and that one takes its place
  whether or not it has what the transcripts say.
- How old a machine's reading is, is counted from when it arrived here,
  by this machine's clock: its `taken_at` is another machine's clock,
  and is used only for what `monitor` uses it for there (how long a
  session has been idle).
- On leaving, every ssh is ended (its standard input closed, then
  SIGTERM to its process group), and that is waited for briefly.

### The table

- `monitor.MachineRows(machines)` makes the rows: for each machine a
  blank row, a `machine` row, then `monitor.Rows` of its reading with
  each row's key carrying the machine (two machines have the same
  profile and session names) and the row knowing its machine.
- The machine row: its name, then in brackets what `monitor`'s title
  line says of one machine: `x1c  (12 running, 2 busy, 38% CPU, 8.1G,
  claude 2.1.358)`; for a machine with no reading, its state:
  `big  (connecting…)`, `big  (no answer since 16:02:11: ssh:
  connect to host big port 22: Connection refused; trying again)`,
  `old  (its claude-profile cannot report: …)`. A lost machine with a
  reading has both: the figures, then `no answer since …`, and its
  rows are dim.
- Its claude-profile's version is shown when it is not this one's:
  `claude-profile 1.0.post9`.
- The title line's figures are those of the machines whose reading is
  current (this machine, and each connected one that answers), with
  how many of all that is: `3 machines, 2 answering`, this machine
  counted in both. A reading that is old is shown dim and counted in
  nothing: the totals say what is known to be so now. *(Builder's
  call.)*
- A machine with no session shows `monitor`'s own note under its
  heading.

### The terminal screen

`tui.Monitor`, the same screen, given machines instead of one reading.

- The cursor, the scrolling, the columns and their settings, the help
  and the keys are `monitor`'s. The columns file is shared with it.
- On a session of this machine, Enter and the letters do what they do
  in `monitor`. On a session of another machine they do nothing but
  say `on <machine>: this screen only looks; act on it there`.
- A machine's reading arriving redraws the screen; the cursor stays on
  what it was on (the rows' keys).
- The terminal's title says `claude global-monitor: …`, with the
  machines' figures. In tmux the window is named `claude monitor`, as
  the monitor's is, and given its name back the same way. *(Builder's
  call, while building: one name to know a monitor's window by.)*

### The page

`--html` and `--serve` are `monitor`'s, through the same code: the page
paints the machines' rows, with a `machine` class for the headings. The
served page's fetch makes this machine's reading and asks the links for
theirs as above; it is answered with what there is, without waiting for
the links, so a machine's reading shows one fetch later.

### --json

`{"taken_at", "machines": [{"name", "ssh", "local", "state", "since",
"error", "host", "version", "full", "old", "received_at", "reading"}]}`,
every key always present: `state` is `local`, `connecting`, `connected`,
`lost` or `self`; `old` is whether its reading is old (above), `received_at`
when it arrived here (`null` with no reading);
`error` is `""` when there is none; `reading` is `null` for a machine
that has not answered, else the report's `reading` (so with the keys
`monitor --json` lacks).

### The code

- `internal/monitor`: `report.go` (the report's JSON: `Report`, with
  `MarshalJSON`/`UnmarshalJSON` that carry the fields `Snapshot`'s JSON
  leaves out), `machines.go` (`Machine`, `MachineRows`, the totals of
  several); the `machine` row kind in `Row.Line`.
- `internal/monitor/page`: the `machine` class.
- `internal/machines` (new): `machines.json`, and the link: it is given
  a function that starts a program with pipes, so tests give it a fake
  remote side (the real reporter, run in the test process) and a clock.
- `internal/cli/globalmonitor.go` (new): the command, its modes and
  `--report`. `Deps` gets what starts a program with pipes
  (`Deps.Pipe`); the real one runs it in a process group of its own.
- `internal/tui/monitor.go`: the screen takes machines; remote
  sessions are look-only.
- `internal/cli/monitor*.go`: what the two commands share is given the
  rows and the title instead of one reading.
- `README.md`, `CLAUDE.md`, completion.

### Tests

- The report's JSON: a `Snapshot` with every left-out field set comes
  back the same through `Report`; `monitor --json` is byte for byte
  what it was; a report with keys unknown and keys missing is read.
- The reporter, over pipes: the hello; one `read` gives a reading
  without transcripts then a full one; later ones give one each; `read`
  lines sent while one is being made give one more, not as many; end of
  input ends it; a line that is not `read` is ignored.
- The link, with a fake remote side and clock: connected after the
  hello; a reading is delivered; when the program ends it is lost with
  its last line of standard error, started again after 1, 2, 4 … 60 s,
  and back to 1 s after a reading; a first line that is no hello; a
  newer protocol; a machine that never answers does not hold up
  another; closing ends the program.
- The ssh command line: the options, `--`, then the name and the
  command, and never a shell on this side.
- `MachineRows`: the headings in each state; two machines with the same
  profile and session names have rows with different keys; a lost
  machine's rows are dim; the totals.
- The screen: a remote session's Enter and letters only say so; a local
  one's work; a machine's reading arriving keeps the cursor on its row;
  widths hold (every line is as wide as the terminal).
- The command: `machines.json` (strings, objects, each refusal), the
  usage errors, `--once` with a machine that answers and one that does
  not within `--timeout`, `--json`'s keys, `--html` and `--serve`
  through the fake remote side.

## Left to the builder

- The exact words of each state on the machine row, within what is said
  above.
- How the machine row is drawn (its colour, a rule), in the terminal and
  in the page.
- The names of functions and messages.

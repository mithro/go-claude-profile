# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## Worktrees and branches

The primary worktree is the repository root, on `main`. It **must always stay
clean and in sync with `origin/main`**, and **all work must be done on a
separate branch in a separate worktree**, one per piece of work. This holds
for every change, a one-line documentation fix included.

- **In the primary worktree, only two things are done:** bringing `main` up
  to date, and adding or removing worktrees. Nothing is edited, committed,
  built or tested there (`make` there leaves `_tmp/` and binaries behind).

  ```
  git fetch origin
  git status --short --branch     # expect exactly: ## main...origin/main
  git merge --ff-only origin/main
  ```

- **If the primary worktree is not as expected, stop and tell the user.**
  That is: it is not on `main`, `git status` shows a changed or untracked
  file, it is ahead of `origin/main`, or the fast-forward fails. Never
  `reset`, `clean`, `stash`, `checkout` or delete there to make it clean:
  what is in the way may be someone's work.
- **Start each piece of work** from the repository root, after the three
  commands above (a stale tree means reading code that has since changed):

  ```
  git worktree add --no-track .worktrees/<branch> -b <branch> origin/main
  ```

  The path is relative to the repository root: from inside another worktree
  it would nest one worktree in the other. `--no-track` leaves the branch
  without an upstream, so the first push names it:
  `git push -u origin <branch>`.
- **Worktrees live in `.worktrees/`.** Claude Code's own worktree tool puts
  them in `.claude/worktrees/` instead; both are ignored by git, so neither
  shows in the primary worktree's status.
- **Work reaches `main` only through a pull request** merged on GitHub.
  Never commit to `main`, and never push it.
- **After the pull request is merged**, bring `main` up to date as above,
  then remove what you made: `git worktree remove .worktrees/<branch>` and
  `git branch -d <branch>`. Leave worktrees and branches you did not create
  alone: another session may be working in them.

## Commands

Linux only (systemd user scopes, cgroup v2, `/proc`). The module has no
dependencies outside the standard library: keep it that way (the X11 client,
the CDP framing and the VNC password format are written here for that reason).

```
make build             # ./claude-profile and ./claude-chrome
make check             # everything CI's test job runs: vet, fmt-check, test, the packaging scripts
make test              # go test -race ./...
make vet fmt-check
make test-live         # tag systemdlive: real systemd user scopes (internal/launch)
make test-chrome-live  # tag chromelive: real Chromes, Xephyr, Xtigervnc on private displays
make test-migrate-live MIGRATE_LIVE_FROM=work MIGRATE_LIVE_TO=other
                       # tag claudelive: a real session moved and forked between
                       # two logged-in profiles and resumed in the real Claude Code
```

One test, or one package:

```
make _tmp
TMPDIR=$PWD/_tmp GOTMPDIR=$PWD/_tmp go test -race -run 'TestChromeCDP' ./internal/config/
```

- The Makefile exports `TMPDIR` and `GOTMPDIR` as `./_tmp` so nothing goes to
  the RAM-backed `/tmp`; set both when calling `go` directly (`go` does not
  create the directory: `make _tmp` does).
- The live tests never run in CI: run `make test-chrome-live` locally after
  touching `internal/x11`, `internal/chrome/display`,
  `internal/chrome/launcher` or `internal/chrome/cdp`, and `make test-live`
  after touching `internal/launch` or `internal/slice`. `make
  test-migrate-live` (after touching `internal/migrate`) makes four small
  requests on the two profiles' accounts, and skips unless both
  `MIGRATE_LIVE_FROM` and `MIGRATE_LIVE_TO` are set.
- **A live test that cannot run skips, and a skip prints `ok`.** They skip
  when a program they need is missing (Xvfb, Xephyr, `systemd-run`,
  `vncpasswd`, …), without a systemd user manager or `XDG_RUNTIME_DIR`. Read
  the `-v` output for `SKIP` before calling a live run a pass. The picker
  tests in `internal/cli` and `internal/tui`, which are not live tests and
  do run in `make test`, skip the same way where `/dev/ptmx` or `/dev/pts`
  cannot be used (a package build may run in such a place). The
  `internal/chromecli` live tests fail, rather than skip, when their
  temporary directory is outside the worktree.
- Every push to `main` publishes Debian packages to the apt repository and a
  `build-<version>` GitHub Release. The version is derived from git
  (`<X.Y>.post<N>` after the last `vX.Y` tag) and put into
  `internal/cli.Version` and `internal/chromecli.Version` with `-ldflags -X`.
  The owner makes the `vX.Y` tags by hand: never create or push one.

## Words for profiles

Two different things were once both called "default". Keep them apart in
the README, the specs, issues, pull requests and whatever the program
prints:

- **An account's default profile** is the profile named after the account
  and logged in to it: `me@example.com` (or `me-example-com`) for
  me@example.com. An account has at most one: it may not be made yet (the
  picker offers to), and a few addresses cannot have one. The rule is
  `profile.Profile.IsOwn`; the code and the picker's texts call it the
  account's *own* profile, which is the same thing. Only the picker and
  the monitor treat it specially (first, marked `⌂`; the picker also has
  the `+ create` row): nothing falls back to it.
- **`~/.claude`** is what Claude Desktop uses, and Claude Code run without
  claude-profile. claude-profile knows it and reports on it, and starts
  and changes nothing in it (`migrate --move` out of it apart). Write
  `~/.claude`, or "Claude Desktop's" where that is the point.
- **Never write "the default profile" for `~/.claude`.** When the owner
  says "default" of a profile or a config, it is the account's, never
  `~/.claude`. Quotes of the owner stay as they were said; in one from
  before 13 December 2026 the word may be the listed name `default`,
  which is `~/.claude`. Older code comments still say "the default
  profile" for `~/.claude`: read them so, and correct them when you
  change that code.
- **The literal `default` is `~/.claude` all the same**: in code
  (`Profile.Default`, the name `"default"`), in `config.json`
  (`"from": "default"`, the built-in config `default`), on the command
  line and in the JSON. It is an interface: do not rename it in passing.
  Where a reader meets it, say that it is `~/.claude`; the README explains
  it once, under "The name `default`", for the rest to link to.
- "Default" for a value, a flag or a Chrome is the ordinary word.

## Architecture

Two binaries from one module, sharing `internal/config` (one
`~/.config/claude-profile/config.json` describes both):

- **`claude-profile`** (`cmd/claude-profile` → `internal/cli`) picks a profile
  (a Claude Code config directory) and replaces itself with Claude: through
  `systemd-run --user --scope … claude …`, or with `claude` directly when it
  already runs inside the profile's slice or `CLAUDE_PROFILE_NO_CGROUP=1`
  (`launch.WantScope`). It is a multi-call binary: `cli.RunMultiCall` looks
  at the base name of `argv[0]`. Under any name that starts
  `claude-profile` (a release's file; `launch.IsToolName`), it is
  the tool, and prints its name as `claude-profile` whatever it was run
  as. Under any other name it is a launcher that passes every argument to
  Claude:
  as `claude-XXX` in the profile XXX (`run --profile XXX` through the same
  `launchIn`, making a missing profile from the config XXX at a terminal),
  under any other name (`claude`, `cc`) in the profile it works out.
  `setup install` makes the `claude-XXX` links. So a test's `argv[0]`
  matters: use `claude` or `cc` for the generic launcher, never a made-up
  `claude-something`. The same holds for a binary built to try by hand:
  build it as `claude-profile` (`make build` in a worktree does, and so
  does `go build -o _tmp/claude-profile ./cmd/claude-profile`), or a name
  that starts with it. Under any other name, a short one like `cp` included, it is the
  launcher, and every argument you give it goes to the real Claude in a
  real profile. `tmp`, and every name that starts with `profile`, names
  nothing, neither a profile nor a config (`config.reservedNames`, exact
  words and prefixes: add the next reserved word there).
- **`claude-chrome`** (`cmd/claude-chrome` → `internal/chromecli`) finds,
  starts, validates and stops the Chromes that Claude Code drives through
  the Claude in Chrome extension, and is the Claude Code hook
  (`claude-chrome guard`) that decides which browser a session may drive.

### The seams the tests go through

The process environment is read in one place per binary, `OSDeps()` in
`internal/cli` and `internal/chromecli`; everything below takes it as a
`map[string]string`, and nothing else calls `os.Getenv`. Paths that tests
replace (`/proc`, the cgroup root, `$HOME`) are parameters too.

- **`cli.Deps`** (claude-profile) holds the environment, the uid, the output
  writers, the `/proc` and cgroup roots, and the functions that exec, run a
  program, look one up and open the terminal. Tests build one over a
  temporary directory with a fake `claude` and a recording `Exec`
  (`internal/cli/helpers_test.go`).
- **`chromecli.Deps`** (claude-chrome) holds only the environment, the
  output writers, the `/proc` root and the host name. Running programs is
  not in it: `newLauncher` gives the launcher the real `sys.OS{}`, and tests
  replace it through `LaunchDeps.Customize` (`l.Exec, l.Disp.Exec = e, e`).
- **`internal/chrome/sys.Exec`** is the interface for claude-chrome's side
  effects (run, spawn, pipe, signal, look up a program). `sys/systest` is
  its fake: programs it "spawns" are real stand-in shell loops, so code that
  checks `/proc` sees them alive. New code that runs a program goes through
  it. The exceptions are the two wrappers that run inside a Chrome's scope
  and must hand file descriptors to a child: `busproxy.Exec` and `cdp.Wrap`.

Subcommands are registered with `register(command{…})` in an `init`.
claude-profile's are each in the file that implements them
(`internal/cli/*.go`). claude-chrome's are nearly all added with
`launcherCommand(…)` in `internal/chromecli/launch.go`, which parses the
flags and calls a method of `internal/chrome/launcher`, where the work is. A
command with an empty `summary` is hidden from help. claude-chrome's are
internal (`scope-exec`, `clipbridge`, `cdp-broker`: run by claude-chrome
itself), and so is `__complete` (tab completion). claude-profile's are
`color`, the other spelling of `colour`, for users (help lists only the
one), `completion` (`completion bash` prints the bash completion script,
`internal/cli/completion.bash`), and the two that script calls,
`__complete` and `__complete-launcher`. A new command or flag goes into
tab completion's table too, `profileTable()` (`internal/cli/complete.go`)
or `chromeTable()` (`internal/chromecli/complete.go`): their tests fail
otherwise. Claude Code's own (`claudeTable()`) is kept by hand.

### claude-profile's pipeline

`config` (load, reject unknown keys) → `profile` (discover `~/.claude` and
`~/.claude-*`, read each one's account from its `.claude.json`) → a choice
(`--profile` or the name `claude-XXX`, `resume` looking a session up by
UUID or name, `CLAUDE_PROFILE`, else the picker, or a usage error where
stdin or the picker's terminal is not a terminal) → `launch` (the exact argv and
environment: the caller's, with the profile's variables and the temp
directory set, and nothing else) → `slice` + `managed` (the systemd slice unit files; a file that
exists is rewritten only when its first line is the "Managed by
claude-profile" marker) → exec. Just before the exec, a launch typed at a
terminal through `claude` or `claude-profile` (never `claude-XXX`, never
a help or version request: `remembers`), and `new`, `apply` and
`settings` once done (`recordProfile`), record what was used last in
`last.json`, for the machine and for this terminal (`terminalPlace`: the
tmux pane, else the tty with its session's leader; `menu.State`), and
the picker reads this terminal's record first. `setup` installs the per-user files;
`tmpdir` checks the temp directory is on disk.

The picker (`internal/tui`) is a pure model (`Update`, `View`) plus `Run`,
which connects it to a terminal. It reads nothing itself:
`internal/cli/picker.go` loads in the background (`sessions`: the
registries, tmux panes and transcripts; `inventory`: a profile's plugins,
skills and MCP servers) and sends messages. Every cell it draws has a
fixed width, so data arriving never moves what is drawn: keep it so (the
tests check widths and positions). Each view and action is also a command
in `internal/cli/sessions.go`. Try it by hand in a private tmux server
with a fake home, never in the real one. `migrate` has a picker of its own
in the same package (`tui.Migrate`, shown by the same loop), held to the
same rules, and to one more because it ends in a move: a question is
answered only by keys typed after it was drawn (`ActAsk` and the discard
of what was typed ahead, `runScreen`'s `guard` argument: `guardAll` for
`RunMigrate`, which also discards at its first question and once more on
leaving; no `y` and no letter that moves the cursor at the go-ahead; a
bracketed paste is no key). The profile picker, the monitor and the list
of colours go through the same loop with `guardAsk` (`RunScreen`): they
discard typed-ahead keys at a question, and only then, so with no
question they discard nothing: keep the tests that say so. A session
action chosen in either screen runs in the background (`stay` starts it
in a goroutine, `internal/cli/background.go`), ends with `MsgDone`, and
only one runs at a time (`busy: …`); meanwhile nothing leaves the screen
(`actionRunning.holds`), since a move cut off would be half done. The tests type each answer
after `asked` has seen the question open for input: keep them so, and
keep the ones that type everything at once and must move nothing.
`term.FlushInput` is built only on the architectures whose `TCFLSH`
number it knows (`internal/term/flush.go`).

Configs are beside the pipeline too. A config is what a new profile
starts with and is checked against: an entry of `configs` in
`config.json`, or one of the two built in. Mind the three names:
`internal/config` reads `config.json` (`config.File`), a config is a
`config.Template` there, and `internal/configs` works out what a
profile made from a config holds (`Resolve`), how a profile differs from
it (`Diff`) and writes the files and links (`ApplyFiles`) and the first
run and folder trust in the profile's `.claude.json` (`ApplyGlobal`: under
Claude Code's own lock, every other byte kept; a launch never writes
there); it runs no program. `internal/cli/configs.go` has `apply`, `doctor`'s check and the
steps `new` shares with them, which ask Claude Code itself for MCP
servers and plugins (`claude mcp add-json NAME -`, the definition on
stdin; `claude plugin …`) with the calling session's variables removed.
The base (`~/.claude` by default) is only ever read: `ApplyFiles` makes
and removes nothing through a directory of the profile that is a link
(`plainParents`), because a hand-made profile may link `skills/` to the
base's. Keep the tests that compare the base before and after.

The monitor is beside the pipeline as well, and reads: it writes only
the order of its columns (`monitor.json` in the state directory), the
pages of `--html` and `--serve` beside it (`monitor.html`,
`monitor-open-<pid>.html`, both 0600) and, in tmux, names its window. `internal/monitor` makes a reading (`Take`):
each running session's CPU, memory and tasks from its scope's cgroup, or
from its processes when it has no scope of its own, its version, remote
control and Chrome grant, each Chrome `config.json` names, and its
tokens from its transcript, read incrementally (a first reading of many long transcripts takes seconds:
keep the reader free of per-line copies and JSON parsing of records that
are not counted). `internal/tui.Monitor` is its screen, on the same
terminal loop as the picker (`tui.RunScreen`), and
`internal/cli/monitor.go` has the timer: every 5 s while the terminal
reports the focus, every 15 minutes while it does not. Its table's left
part (mark, where, name) never scrolls; the other columns do (`View`).
Try it by hand only in a private tmux server with `XDG_STATE_HOME` set to
a scratch directory: its settings write the real columns file otherwise.
`monitor.Rows` is the one place that decides what a cell says, and it
has three painters: the screen, `--once`, and the HTML page
(`internal/monitor/page`, a template that reads nothing and knows no
HTTP; a test fails when a row carries a colour code the page has no
class for). `monitor --serve` (`internal/cli/monitorserve.go`) is the
one TCP listener in claude-profile: loopback only, GET only, behind a
token that is new each run and is printed on standard output and nowhere
else, never on a command line (the browser is opened on a 0600 file that
leads to the address, by an `xdg-open` run through `Deps.RunDetached`,
in a session of its own, so that Ctrl-C at the server does not end a
browser it started). A change that loosens one of these needs the spec
changed first (`docs/superpowers/specs/2026-12-25-monitor-html-design.md`).

`global-monitor` is the monitor of several machines, and adds a row kind
and nothing to the layout: `monitor.MachineRows` puts `monitor.Rows` of
each machine's reading under a `machine` row, every row's key carrying
its machine, and the same three painters draw them. Another machine is
read over a link (`internal/machines`): one `ssh` that runs
`claude-profile global-monitor --report` there, started again when it
ends (1 s, doubling to a minute). The reporter (`report` in
`internal/cli/globalmonitor.go`) writes a hello, then a reading for each
line that says `read`: the viewer sets the pace, and there is no timer
on the remote side. A reading on the wire is `monitor.Report`:
`Snapshot`'s JSON, whatever keys it has, and the fields that JSON leaves
out (`json:"-"`) and `Rows` needs; a field added to `Session` or
`Slice` that the rows are made from goes there too, or gets a JSON key,
and `monitor --json` stays as it is. The protocol is an interface
between versions (`monitor.ReportProtocol`): a reader passes over what
it does not know. ssh is given an argument vector, the machine after
`--` (`machines.SSHArgv`), never a shell's line, and `BatchMode` so that
nothing is asked on the screen. The machines are `machines.json`'s, a
file of its own because the configuration files take no new key. A session of
another machine is looked at only (`tui.Monitor.remote`). Tests run no
ssh: `Deps.Pipe` is the seam, and the tests' one runs the real reporter
over another fixture in the test process (`fakeSSH`).

`remote` is beside the pipeline too, and is for timers: it looks after a
Remote Control server (`claude remote-control`) that a systemd user unit
runs in a profile. `internal/remote` reads `/proc` only (the server's own
established TCP connections to another machine, and which processes it
started); `internal/cli/remote.go` asks systemd for the unit, and is the
only place that restarts one. claude-profile writes neither that unit nor
its timers (rcfiles does): `--unit` names it. Both exit 0 for a profile
that is not logged in, and `watchdog` also for a unit that is not enabled
and while offline, since a timer's failed run is an alarm (`refresh`'s
plugins update does fail offline). The network (`Deps.Dial`)
and the clock (`Deps.Now`) are seams; nil is the real one.

`migrate` is beside the pipeline, not in it: it starts no Claude. It moves or
forks one session's files between two profiles (`internal/migrate`: plan,
apply with rollback, verify against the source, and only then remove the
source of a move), gives the destination's copy to the destination's
account when that is another one (`owner.go`: one `session-owner` record
appended, the only difference `Verify` allows; never for a `restricted`
session), and refuses a session that is running and, without
`--allow-limited-retention`, a destination whose organisation has limited
retention (`retention.go`: the policy Claude Code saves in the profile;
where nothing says, it goes on and says so); the screens'
move (`m`, `moveSession`) suspends a running one first and resumes it in
its new profile, through the same core (`applyMigration`). Named no
session, it asks in its picker, and only where `pickerTerminal` gives a
terminal: anywhere else it is a usage error. Nothing in claude-profile
asks a numbered question.

### claude-chrome's layers

- `chromeproc`: running Chrome processes from `/proc` (also behind
  `claude-profile list`).
- `chrome/discovery`: read-only survey of every user-data-dir (`list`).
- `chrome/state`: the records on disk: each Chrome's state file, the nested
  display's, the per-session grants and the start lock.
- `chrome/prep`: everything done to a user-data-dir while its Chrome is
  stopped (profile copy and scrub, extensions, prefs, host limit).
- `chrome/display` over `x11`: the one nested display per host (Xephyr in a
  checked desktop, or claude-chrome's own Xtigervnc on a Unix socket), the
  clipboard bridge, and window driving (XTEST input, screenshots).
- `chrome/busproxy`, `chrome/theme`, `chrome/mcp` (talks to
  `claude --claude-in-chrome-mcp`, which holds the login), `chrome/cdp` (the
  pipe broker and its client).
- `chrome/launcher` composes all of these into `start`, `status`, `check`,
  `stop`, `adopt`, `doctor` and the driving commands.
- `chrome/guard`: the hook. It starts, probes and repairs nothing: it
  compares the call with the session's grant and the Chrome's state file and
  `/proc`, and records in the grant which browser the session selected.

### Things that are easy to break

- **Exit codes differ between the binaries.** claude-profile: usage errors
  exit 2. claude-chrome: usage errors exit 64 (EX_USAGE), because 2 means
  NEEDS USER. Mark a caller's mistake with `usage.Errorf` and let `fail` pick
  the status.
- **The guard fails closed** (exit 1 with the error on stderr; the hook
  entries use `onFailure: block`), unlike most hooks.
- **Security checks are the design, not decoration.** No TCP port in
  claude-chrome (CDP on `--remote-debugging-pipe` behind a 0600 socket,
  VNC on a 0600 Unix socket), and one in claude-profile, `monitor
  --serve`'s, on loopback behind a token (see the monitor, above); socket owners checked with `SO_PEERCRED`; cookies and passwords
  written to 0600 files and never put on a command line or printed; the
  broker allows only the CDP methods `tabs` and `eval` need. A change that
  loosens one of these needs the spec changed first.
- **The records are shared with the Python it replaces** (the dot-claude
  nested-chrome plugin's `nested_chrome.py`): directory names
  (`chrome-nested-<name>`, `chrome-purpose-<name>`), state files and the
  grant files (`nested-chrome-sessions/` under `$XDG_RUNTIME_DIR`; see
  `state.NewPaths` for the override and the fallback) keep their format, and
  a host limit is compared with the running Chrome's switches as text.
- **The JSON output is an interface** other tools read. The README says
  which keys are always present: "For other tools" for
  `claude-profile list --json`, `which --json`, `sessions --json`,
  `monitor --json` and `show --json`, "claude-chrome" for
  `claude-chrome list --json`. So is the reserved colour of an account
  without a configured one (`colour.Reserved`; the README gives the values,
  and other implementations keep a copy of them).
- **Config keys are a compatibility matter**: unknown keys are an error, so
  an older binary rejects a config that uses a new key.

## Documentation that moves with the code

- `README.md` is the user documentation and is shipped in the package. A
  change in behaviour (a command, flag, exit status, config key, JSON key,
  refusal) updates it in the same branch.
- `docs/superpowers/specs/` holds the design documents (`claude-profile`,
  `claude-chrome`, `claude-profile migrate`, the picker with the
  session commands, configs, names and configs, the monitor's HTML page, and global-monitor); they are kept current as the design changes, not left
  as history.
- `docs/superpowers/plans/*-test-checklist.md` map each behaviour of
  claude-chrome (including each one inherited from the Python) to the test
  that covers it, one checklist per area (`list`, launch, CDP). A new
  claude-chrome behaviour or a review fix adds its row. claude-profile has
  no checklist.
- Commits are small and named `<area>: <what is now true>`, for example
  `cdp broker: only the methods cdp tabs and eval use`.

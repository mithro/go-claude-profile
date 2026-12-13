# Session actions in the monitor and the picker

Status: approved by the owner (8 December 2026). Plans:
`docs/superpowers/plans/2026-12-08-session-actions-{a-tmux-saver,b-screens,c-actions}.md`.

## Why

The monitor shows every session and what it uses, but nothing can be done
from it: to restart a session on a new Claude Code, to stop one that is
using too much, or to move one to another profile, the owner goes to its
window, or to another command. The owner asked for those actions in the
monitor, and for the monitor and the picker (`claude-profile` with no
arguments) to work the same way and look the same: one set of marks and
colours, one set of keys.

## Goals

- From the monitor, on a session's row: **go to its window**, **suspend**
  it, **resume** it, **restart** it, **change its limits** while it runs,
  and **move** it to another profile.
- The same actions, with the same keys, on a session in the picker.
- The same marks and colours in both screens, from one place in the code.
- The same keys for the same things everywhere else they meet
  (reloading, help, settings).

## Non-goals

- Ending a session without keeping it resumable (no "kill").
- Changing a profile's slice limits or `config.json` from the monitor: the
  owner chose live limits on the session alone. The picker's `s`
  (settings) stays the way to change a profile.
- Actions on a session in no tmux pane beyond those that need no pane
  (limits; move once it is not running): there is no pane to put a
  placeholder in.
- Actions on Chromes' rows.

## Anti-goals

- Losing work silently. A session that is busy, waiting, or has a draft
  or a dialog open is not suspended, restarted or moved; a move asks
  first, and a question is answered only by a key typed after it was
  shown.
- An action that leaves the session neither running nor resumable.
- Loosening any security rule of the project (no TCP port, no secret on a
  command line).

## Decided with the owner (8 December 2026)

- **The picker's marks and colours**, in both screens, plus a mark for
  waiting: busy `●` yellow, idle `◐` green (faint after 15 minutes),
  suspended `‖` cyan, past `○` faint, outdated `▲` yellow, remote control
  `⇄` magenta.
- **Suspend puts the `claude-resume <id>` placeholder in the session's
  pane**, as a tmux restore does: Claude stops, and the pane shows the
  conversation and waits for Enter. Resume is that Enter. Restart is
  suspend then resume. Move is suspend, move, resume in the new profile.
- **Suspending is go-tmux-saver's `claude-suspend`**, extended where it
  falls short, not something claude-profile does itself: it ends Claude
  with `/exit` and types the placeholder at the shell Claude returns to,
  so a shell the person typed `claude` at, its jobs and its environment
  survive; and it **keeps the session's flags**, so that the resume (and
  so a restart or a move) starts Claude as it was started. Its
  `claude-resume` and `claude-suspend` learn claude-profile's profiles.
- **Limits are the running session's own scope, live**
  (`systemctl --user set-property --runtime`), gone when it ends. A Claude
  the session runs for itself in that scope (a hook's or a plugin's
  `claude -p`, entrypoint `sdk-…`) does not make the scope shared, unless
  the session is an `sdk-…` one itself.
- **Enter on a row opens a menu** of what can be done to it, each with its
  letter; the same letters work without the menu, in both screens.

## Approaches considered

- *Suspend.* (a) Put the placeholder in the pane (chosen: the session
  stays where it was, resumable with one key, the same state a tmux
  restore leaves). (b) Stop Claude and leave a shell: simpler, but the
  session becomes a past one and the pane forgets it.
- *Who suspends.* (a) go-tmux-saver's `claude-suspend` (chosen by the
  owner: it already exits Claude cleanly, keeps the shell, refuses a
  pane with a draft, a dialog or a turn running, and saves the pane's
  output for the placeholder). (b) claude-profile with `tmux
  respawn-pane -k`: no second program, but it ends the pane's shell and
  its jobs, and loses the session's flags.
- *Choosing an action.* (a) Enter opens a menu, letters as shortcuts
  (chosen: discoverable, and the letters are learnt from the menu).
  (b) Letters only, listed by `?`: fewer keystrokes, nothing to discover.
- *Marks.* The picker's (chosen), the monitor's, or a new set.
- *Running the actions.* (a) In the claude-profile process, through
  `Deps.Run` (tmux, systemctl) and `internal/migrate` (chosen: one place,
  testable with the fakes the tests already have). (b) By running
  `claude-profile` subcommands: a second process for nothing.

## The design

### Marks and colours

One table in a package of its own, `internal/marks` (both
`internal/monitor` and `internal/tui` read it, and `tui` imports
`monitor`), gives each state its mark and colour, and both screens and
both help screens read it:

| state | mark | colour |
|---|---|---|
| busy | `●` | yellow |
| idle | `◐` | green; faint after 15 minutes idle |
| waiting (for an answer or a permission) | `◐` | bold red |
| suspended | `‖` | cyan (the monitor's row text grey) |
| past | `○` | faint |
| outdated version | `▲` | yellow |
| remote control | `⇄` | magenta; `✗` red when its login has failed |

Waiting is new in the picker; bold red is this design's call (yellow and
green are taken, and waiting is the state that needs the person). The
monitor's `RC` column shows `⇄`, `✗` or `·`; its `VERSION` column shows
`▲2.1.337` for an outdated version (was `2.1.337*`); `STATE` keeps the
words (`busy`, `idle`, `waiting`, `suspended`).

### Keys

The same in both screens:

| key | does |
|---|---|
| Enter | opens the action menu of the row (on a profile in the picker, what it does now) |
| `w` | go to the session's tmux window |
| `z` | suspend |
| `r` | resume (a suspended session; in the picker also a past one); on a profile row in the picker, as now, jump to the sessions to resume |
| `R` | restart |
| `L` | change limits |
| `m` | move to another profile |
| Ctrl-R | read / load everything again (the monitor's `r` moves here) |
| `o` | the monitor's column options (were `s` and `c`, which mean settings and Chrome in the picker) |
| `?` | help, with the marks and the keys (new in the monitor) |

The menu lists only the actions the row allows, each with its letter and
a word on why the others are missing ("no tmux pane"). Its first entry is
what Enter did before (go to the window, or resume a past session), so
Enter Enter keeps the old one-step habit at the cost of one key.

### What each action does

All of them go through `Deps.Run`, so the tests record the commands.

- **Go to the window**: as `goto` does now (`tmux switch-client` and
  `select-window`). In the picker it ends the picker, as now; in the
  monitor it leaves the monitor running.
- **Suspend** (a running session in a tmux pane): `claude-suspend --pane
  <pane>` (new; see below). It refuses, and the footer gives its reason,
  when the session is busy, waiting, has a draft in its input box or a
  dialog open: no question is asked, because nothing is ever interrupted.
  Without `claude-suspend` on `PATH`, suspend is refused with that reason.
  Built: `suspendSession` (`internal/cli/actions.go`) runs `claude-suspend
  --pane %N --json [--restart]` and takes any result but `suspended` as the
  error, with its `reason`; a session of a reserved profile is refused
  there, and in the picker's `choose`. The commands `claude-profile
  suspend|restart SESSION` print the note (exit 0), or exit 1 with the
  reason. The screen's copy of the session may be seconds old (the
  picker never reads it again, the monitor every 5 s), so just before
  claude-suspend runs the session is scanned again by its ID
  (`stillRunning`): it must still run as the same process (PID and
  start), and its pane now is the one named; otherwise nothing is done
  and the note says what is true (no longer running, suspended, or
  running as another process). Afterwards each result's `session_id`,
  when not empty, must be the session's: another is said as what was
  suspended (`the pane held another session: suspended <id>, not
  <session>`), and a move stops there, before any file is touched.
  One session can be open in two terminals: two processes, two rows with
  one ID. Every lookup of the session an action is for matches its ID and
  its PID (`sameSession`: the menus, the forms and the move box of both
  screens, `limitsOf`, `stillRunning`), never the first entry with the ID;
  another process with the ID is said, not acted on.
- **Resume** (suspended): `tmux -S <the pane's socket> send-keys -t <pane>
  Enter` to the placeholder, after asking the pane for its process and
  checking it still runs `claude-resume <id>` (else nothing is sent). It
  needs no claude-suspend; `claude-profile resume <id>` does the same.
  (Past, picker only: as now.)
- **Restart** (running, in a pane): `claude-suspend --pane <pane>
  --restart`, which types the placeholder with `--now`, so it resumes
  without waiting for Enter. Refused when suspend would be. Suspended: the
  same as resume (`resumeSuspended`, an Enter to the placeholder, with no
  claude-suspend needed; its note is `restarted <session>`, or resume's
  reason). Picks up the installed Claude Code, the profile's
  current settings and the session's own flags.
- **Limits** (running in a scope of its own: `limited`, and its
  scope's `cgroup.procs` holding none of the session's ancestors (its
  parent, the parent's parent, … up to pid 1, read from `/proc` at the
  check: `monitor.ancestorIn`; a process forked since, or an orphan
  adopted by pid 1, is no ancestor, so neither refuses it or flips its
  usage between readings), checked when the form is asked for and again just before
  set-property, with the same scope the form was filled from, else "the
  session restarted; open the form again"; no rule on the scope's name,
  which older systemd gives differently; a session started inside its
  scope is refused with "its scope is <scope>, which it was started
  inside (by PID <ancestor> <comm>); limits there would apply to that
  too", and its usage is its processes'): a small form with `MemoryHigh`, `MemoryMax`,
  `MemorySwapMax`, `CPUQuota` and `TasksMax`, filled with the values in
  force, applied with `systemctl --user set-property --runtime <scope>
  K=V …` (sorted; `CPUQuota=infinity` is sent as `CPUQuota=`, which
  systemctl takes for none). Values are checked as typed
  (`slice.ParseLiveLimit`: a size with K/M/G/T, `2g` read as `2G`, a
  bare number refused, since it would be bytes; a whole percentage; a
  whole number of tasks; `infinity`, `max` read as it; `2 G` and `150 %`
  refused with the forms expected named; floors `MemoryHigh` and
  `MemoryMax` 64M, `TasksMax` 16, `CPUQuota` 1%, `MemorySwapMax` 0, a
  refusal naming the floor; a value in force left untouched in the form
  is not checked, as it is not set again; the slices' `config.json`
  limits are not read with it). Neither
  screen holds the values in force (the picker has no scope data), so
  `L` asks cli in the background (`ActLimits` with no `Limits`), which
  finds the session's scope by its ID without reading transcripts
  (`monitor.Input.NoTranscripts`) and answers `MsgLimitsForm` with the
  values and the profile slice's, or `MsgDone` with why not; the form's
  Enter is `ActLimits` with only the changed values. The form and what
  it sets are one action (one at a time). Built: `internal/cli/limits.go`
  (`limitsOf`, `setLimits`, the command `claude-profile limits SESSION
  [PROP=VALUE…]`), `internal/tui/limits.go` (`LimitsForm`).
  The form is a box drawn as the menu is (`drawBox`), one line a
  property in fixed cells, `MemoryHigh    6G        (slice infinity)`,
  then a mark: `✗` for a value that does not parse (its reason on the
  footer; Enter waits), `! above the profile's limit` for one above the
  slice's (still set; `infinity` is never marked, the slice's then
  holds); on the monitor's narrowest screen the mark is its sign alone.
  ↑↓ (Tab) move, typing edits the cursor's line (Backspace, Ctrl-U),
  Enter sets, Esc leaves. `L` is on running sessions' menus only.
  The form closes, ending its action, when its session ends or changes
  state or pane (the menu's check and notes); values that arrive after
  the person moved on (a menu on another session, a typing mode) open
  no form (`not opened (you moved on)`); in the monitor `o` and `?` are
  refused while the values are read, and close when they arrive, so the
  form is never hidden while it takes the keys.
- **Move**: choose the profile (the migrate picker's list), then: a
  running session is suspended (refused when suspend would be), moved with
  `internal/migrate` (`--move`), and resumed by Enter to its
  placeholder, which finds it in its new profile; a suspended or past
  one is moved and, if suspended, resumed the same way. Refusals are
  migrate's own (into `~/.claude`, a session running elsewhere). When the
  move fails after the suspend, the session is left suspended in its old
  profile and the footer says so; Enter in its pane resumes it there.
  Built: `moveSession` (`internal/cli/actions.go`) checks, before
  anything is suspended, every refusal it can without acting: the
  destination reserved, unknown, the session's own or not logged in
  (`claude auth status`), the source reserved, what suspend would refuse
  (`canSuspend`: no claude-suspend, no pane, a server it cannot reach),
  a past or suspended session running anywhere, and migrate's plan
  (`migrate.New`, which reads only). A running session is then suspended
  and `sessions.Scan` polled (every 250 ms, at most 30 s) until it is no
  longer running and its placeholder is in a pane; one still running then
  moves nothing, and says so. The files are planned again (Claude may
  have written more as it exited) and moved by `applyMigration`, migrate's
  own core. The note is `moved <label> to <b>`; on a failure after the
  suspend, `moved nothing: <why>; left suspended in <a>` only when the
  source is intact and the copy taken away again, `not moved: …` when the
  copy could not all be removed, and migrate's own words when the session
  is in the new profile with part of it left in the old one; a resume
  that fails once the files have moved says the session moved and how to
  resume it there. The screens' box (`tui.MoveBox`, drawn with
  `drawBox`) lists migrate's destinations (`destinations`: not reserved,
  not its own) that have an account; opening it and its question are
  each an `ActAsk`; the go-ahead is Enter alone, Esc moves nothing; it
  takes every key while open and closes on a stale session
  (`staleNote`). `m` is on past and suspended sessions always (a suspended one is
  resumed by Enter, as `r` does), on running ones with claude-suspend.
  The wait counts the session running while its own process (`s.PID`
  with its start time, `sessions.StartTime`) is alive, not only while it
  is registered; a Claude other than its own with the session open
  (`migrate.RunningSessionsExcept`), or an unreadable registry entry,
  refuses before the suspend; after a failure the session is scanned
  again (`nowNote`) and the note says where it is; a source only partly
  removed is named and the session not resumed. A screen ended by a
  signal or its terminal going away while an action runs waits for it
  (`backgroundActions.end`, no time limit), first saying on stderr what
  it waits for, then printing its note there (when the terminal is still
  there); SIGINT and SIGQUIT do not end a busy screen's process until
  the action has finished; then it ends as the signal would have. The
  ending signals are caught (`backgroundActions.hold`) from before the
  screen comes up until the wait is over, so a second one does not end
  the process mid-move; after a wait, the process ends as the first
  signal would have: the one that ended the screen while it was busy
  (`Action.Signal`, said by `RunScreen` as it returns, so an action that
  finishes before the wait looks still counts), else the first that came
  while it waited. The monitor gives its tmux window its name back and
  says its columns could not be kept before that. The picker lets the
  signals go while `$EDITOR` has the terminal (`backgroundActions.release`:
  no action runs then, as settings are refused while one does), so a
  signal sent then is not swallowed, and catches them again afterwards
  on a new channel, so an editor's Ctrl-C never becomes the signal it
  ends as later; one caught before the editor starts ends the picker as
  it would have. A timeout's note comes from a scan too: its own
  Claude still running (`may yet stop and wait in its pane`), or where
  the session is now. The `migrate` command still refuses
  a running session: only the screens suspend.

After an action the screen stays, says what was done (or why not) on its
footer line, and reads everything again. While one runs, nothing leaves
the screen (`busy: <action> on <session>`): q, Esc, Ctrl-C, and in the
picker a launch, a window gone to, a past session resumed, settings, a
new profile (`actionRunning.holds` on every action `Update` returns that
does not stay). The monitor's go-to-window, which leaves it running,
still works.

### What changes in go-tmux-saver

Its own pull requests, in `mithro/go-tmux-saver`, before the actions here:

1. **Profiles.** The registry is read from every `~/.claude*/sessions/`
   and transcripts found in every `~/.claude*/projects/` (as the rcfiles
   `claude-resume` does now), and the placeholder resumes through
   `claude-profile run -- --resume <id>` when claude-profile is
   installed, so the session starts in the profile that holds it, and
   in its scope.
2. **Flags.** `claude-suspend` reads the Claude process's command line
   from `/proc` and hands its flags to the placeholder (`claude-resume
   <id> --saved-output F -- <flags>`, shell-quoted), which passes them on
   (`claude-profile run -- --resume <id> <flags>`). An old `--resume`,
   `--continue`, `-p`/`--print` or a prompt argument is not passed on.
   Remote control is a session setting Claude Code keeps itself; if a
   trial shows it is not, that is a follow-up.
3. **One pane.** `claude-suspend --pane %N` suspends that pane alone,
   `--json` says what it did or why not, for claude-profile to read, and
   `--restart` makes the placeholder resume at once (`claude-resume
   --now`).
5. **Without claude-profile**, the placeholder resumes with `claude`
   and, for a session outside `~/.claude`, the `CLAUDE_CONFIG_DIR` it
   was found in (a Claude's registry is read from its own
   `CLAUDE_CONFIG_DIR`, from `/proc/<pid>/environ`).
4. **Install** on this machine: `setup install` replaces
   `~/bin/claude-resume` only when it is a known predecessor; the rcfiles
   script has changed since its checksum was recorded, so the link is
   made by hand (or the checksum list updated) as part of this step.

claude-profile recognises the placeholder by its command line as now
(`claude-resume <uuid>`), so nothing changes in `sessions`.

### Where it is built

- `internal/marks`: the table (a package of its own, not a file of `internal/tui`, because `internal/monitor` draws from it too); `internal/tui`: a menu mode shared by `Model`
  and `Monitor`; new `ActionKind`s (`ActSuspend`, `ActResume`,
  `ActRestart`, `ActLimits`, `ActMove`, `ActGoto` reused) that stay
  (`Stays`), carrying the session; the questions use the guarded input
  the migrate picker has (`ActAsk`): the picker's and the monitor's
  loop discard typed-ahead keys when a question comes up, and only then.
- `internal/cli/actions.go`: the actions, one function each, shared by
  the picker and the monitor, each also a subcommand for scripts and
  tests: `claude-profile suspend|restart|limits <session>`
  (`resume` and `migrate` exist). Their output is one line saying what
  was done.
- `internal/monitor`: rows carry what the menu needs (pane, scope,
  state), already in `Session`.

### Testing

- Model tests for the menu, the keys and the questions in both screens
  (including keys typed before a question, which must not answer it).
- CLI tests with the recording `Run`: the exact `claude-suspend`, tmux
  and systemctl commands for each action and each refusal.
- go-tmux-saver: its own tests for profiles and flags, and its
  `claude-integration` CI (a real Claude) for the round trip.
- A trial by hand in a private tmux server with a fake home and a fake
  `claude` (never the real one), then on one real session the owner picks.

## Left to the builder

- The menu's look (a box over the table or a line at the foot), within
  the fixed-width rule.
- The limits form's layout and how a value is typed (settled: see
  Limits above).
- How the footer's message is shown and for how long.

## Calls made in this design (for the owner to check)

1. Waiting is bold red.
2. Enter's menu has the old Enter first (Enter Enter for the old habit).
3. The monitor's `r` (read now) becomes Ctrl-R; its column settings move
   from `s`/`c` to `o`.
4. Letters: `w` window, `z` suspend, `r` resume, `R` restart, `L` limits,
   `m` move.
5. Restart is `claude-suspend --restart`: the placeholder resumes at once.
6. Each action is also a subcommand. Only a move asks first in the
   screens; the subcommand goes ahead: it is the person's own command.
7. The limits form shows the profile's slice limit beside each value and
   warns about a value above it, which would have no effect; it has
   `MemoryHigh`, `MemoryMax`, `MemorySwapMax`, `CPUQuota` and `TasksMax`
   (not `CPUWeight`, a share rather than a limit).
8. A move that fails after the suspend leaves the session suspended where
   it was.

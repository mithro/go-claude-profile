# Session actions, plan C: suspend, resume, restart, limits and move

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** The menu's remaining actions work, in both screens and as subcommands: suspend, resume, restart, live limits and move.

**Architecture:** `internal/cli/actions.go` has one function per action, taking `Deps` and a `sessions.Session`, running programs only through `Deps.Run`; the subcommands and both screens call them. Suspend and restart are go-tmux-saver's `claude-suspend --pane … --json` (plan A); resume is an Enter sent to the placeholder; limits are `systemctl --user set-property --runtime`; move is suspend, `internal/migrate`, then resume. The screens run an action in the background and show its one-line result on the footer, then read everything again.

**Tech Stack:** Go, standard library only.

**Spec:** `docs/superpowers/specs/2026-12-08-session-actions-design.md` ("What each action does").

**Depends on:** plan A merged and installed (the `claude-suspend --pane/--json/--restart` interface), plan B merged (`marks`, `Menu`, `Abilities`).

## Global Constraints

- `claude-suspend` is looked up on PATH (`Deps.LookPath`); without it, `z`, `R`, and `m` on a running session are refused with `needs claude-suspend (go-tmux-saver)`.
- Nothing interrupts Claude: the only way a running session is stopped is `claude-suspend`, which refuses a busy, waiting, drafting or dialog-showing session; its `reason` is shown as is.
- Only move asks first (a question answered only by a key typed after it was drawn: `ActAsk` with the guard of Task 1). The subcommands ask nothing.
- Limits: properties `MemoryHigh`, `MemoryMax`, `MemorySwapMax`, `CPUQuota`, `TasksMax`; values a size with `K`/`M`/`G`/`T`, a percentage for `CPUQuota`, a whole number for `TasksMax`, or `infinity`. Only for a session with `Limited` true and `SharedWith == 0`.
- New subcommands' exit statuses: 0 done; 1 refused or failed (the reason on stderr); 2 usage.
- README ("Commands", the monitor and the picker sections, "For other tools" if JSON is added) and the specs change in the same branch.

## Review Focus

1. Resume sent to a pane that no longer runs the placeholder (the person pressed Ctrl-C there, leaving a shell): no Enter is sent; the note says so. Test in Task 3.
2. Move into `default`, or of a session running outside tmux: refused before anything is suspended. Test in Task 5.
3. Move whose migrate fails after the suspend: the session is left suspended in its old profile, the note says so, and Enter in its pane resumes it there. Test in Task 5.
4. Limits typed as `2g`, `2 G`, `150 %`, `max`: `2g` and `150%` accepted (normalised `2G`, `150%`), `max` read as `infinity`, the others refused with the expected forms named. Test in Task 4.
5. A second action chosen while one is still running (a restart takes seconds): refused with "busy: <action> on <session>", not queued. Test in Task 1.

---

### Task 1: Background actions and the question guard in both screens

**Files:**
- Modify: `internal/tui/run.go` (a guard level), `internal/tui/model.go`, `internal/tui/monitor.go` (`MsgDone`, the one-action-at-a-time rule), `internal/cli/picker.go`, `internal/cli/monitor.go` (the `stay` functions start actions in a goroutine)
- Test: `internal/tui/run_test.go`, `internal/tui/monitor_test.go`, `internal/tui/model_test.go`

**Interfaces:**
- Produces: `type guard int` with `guardNone`, `guardAsk` (pipe and discard only when `ActAsk` is returned; bracketed paste on; nothing discarded at start or leave), `guardAll` (RunMigrate's, unchanged). `RunScreen` uses `guardAsk`. `MsgDone{Session, Note string}` sent on the screen's msgs when an action ends; the screen shows `Note` and returns `ActRefresh`. `Action.Limits map[string]string`, `Action.To string` (move's profile).
- The existing tests that say the picker and the monitor discard nothing stay as they are and pass: without a question, `guardAsk` discards nothing.

- [ ] **Step 1: Write** `TestRunScreenDiscardsOnlyAtAQuestion` (keys typed before an `ActAsk` are not its answer; keys typed with no question are all applied), `TestOneActionAtATime` (Review Focus 5), `TestDoneShowsItsNote`.
- [ ] **Step 2: Run** `TMPDIR=$PWD/_tmp GOTMPDIR=$PWD/_tmp go test -race ./internal/tui/`. Expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `make check`. Expected: PASS (all existing run tests too).
- [ ] **Step 5: Docs.** CLAUDE.md's picker paragraph: the profile picker and the monitor now discard typed-ahead keys at a question (and only then). The picker spec likewise.
- [ ] **Step 6: Commit** `picker, monitor: actions run in the background, and a question takes only keys typed after it`.

### Task 2: Suspend and restart

**Files:**
- Create: `internal/cli/actions.go`
- Modify: `internal/tui/menu.go` (`Abilities.Suspend` from `Deps.LookPath("claude-suspend")`)
- Test: `internal/cli/actions_test.go`

**Interfaces:**
- Produces:
  ```go
  func suspendSession(d Deps, s sessions.Session, restart bool) (note string, err error)
  ```
  Runs `claude-suspend --pane <s.Tmux.Pane> --json [--restart]`, parses the array (plan A's keys), returns `suspended <label>` / `restarted <label>` or an error carrying `reason`. Subcommands `claude-profile suspend <uuid|name>` and `claude-profile restart <uuid|name>` (registered in `actions.go`), looking the session up as `which` does.
- [ ] **Step 1: Write** `TestSuspendRunsClaudeSuspend` (exact argv), `TestRestartAddsRestart`, `TestSuspendReasonIsTheError` (JSON `failed` with `input box not empty` → exit 1, stderr has it), `TestSuspendNeedsClaudeSuspend` (not on PATH → the Global Constraints message), `TestSuspendNotInTmux` (refused: `not in a tmux pane`), and screen tests: `z` on a running session in both screens produces the action.
- [ ] **Step 2: Run** `TMPDIR=$PWD/_tmp GOTMPDIR=$PWD/_tmp go test -race -run 'TestSuspend|TestRestart' ./internal/cli/`. Expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `make check`. Expected: PASS.
- [ ] **Step 5: Docs.** README: commands table rows, the menu's `z` and `R`, that go-tmux-saver is needed for them.
- [ ] **Step 6: Commit** `suspend, restart: through claude-suspend, from the screens and as commands`.

### Task 3: Resume of a suspended session

**Files:**
- Modify: `internal/cli/actions.go`, `internal/cli/sessions.go` (the existing `resume` command: a suspended session is resumed in its pane, not started a second time)
- Test: `internal/cli/actions_test.go`

**Interfaces:**
- Produces: `func resumeSuspended(d Deps, s sessions.Session) (string, error)`: checks the pane still runs `claude-resume <s.ID>` (`tmux display-message -p -t <pane> '#{pane_pid}'` and the process subtree, as `sessions.FindSuspended` does), then `tmux send-keys -t <pane> Enter`.
- [ ] **Step 1: Write** `TestResumeSendsEnter`, `TestResumeRefusesAShell` (Review Focus 1), `TestResumeCommandUsesThePane` (`claude-profile resume <id>` on a suspended session sends Enter to its pane and starts no Claude).
- [ ] **Step 2: Run**, expect FAIL. **Step 3: Implement. Step 4: Run** `make check`, expect PASS.
- [ ] **Step 5: Docs.** README `resume`: a suspended session is resumed where it is suspended.
- [ ] **Step 6: Commit** `resume: a suspended session is resumed in its own pane`.

### Task 4: Live limits

**Files:**
- Create: `internal/cli/limits.go`; `internal/tui/limits.go` (the form)
- Test: `internal/cli/limits_test.go`, `internal/tui/limits_test.go`

**Interfaces:**
- Produces: `func parseLimit(prop, value string) (string, error)` (Review Focus 4); `func setLimits(d Deps, s monitor.Session, values map[string]string) (string, error)` running `systemctl --user set-property --runtime <s.Scope> K=V …` in sorted key order; subcommand `claude-profile limits <uuid|name> [PROP=VALUE…]` (no pairs: print the five values in force and the slice's). Form: five lines `MemoryHigh  <value>  (slice <v>)`, an input per line, Enter applies, Esc leaves; a value above the slice's is shown with ` ! above the profile's limit` and still accepted.
- [ ] **Step 1: Write** `TestParseLimit` (table incl. Review Focus 4), `TestSetLimitsArgv`, `TestLimitsRefusedWithoutOwnScope` (`Limited` false or `SharedWith > 0`), `TestLimitsFormWarnsAboveSlice`, `TestLimitsCommandPrints`.
- [ ] **Step 2–4:** FAIL, implement, `make check` PASS.
- [ ] **Step 5: Docs.** README: `limits` command, the form, and that the values go when the session ends.
- [ ] **Step 6: Commit** `limits: a running session's own limits, live`.

### Task 5: Move

**Files:**
- Modify: `internal/cli/actions.go`, `internal/tui/monitor.go` and `internal/tui/model.go` (the profile list: reuse `tui.Migrate`'s list of destinations), `internal/cli/migrate.go` (a function the action calls, without the picker)
- Test: `internal/cli/actions_test.go`, `internal/tui/monitor_test.go`

**Interfaces:**
- Produces: `func moveSession(d Deps, s sessions.Session, to string) (string, error)`: refusals first (Review Focus 2, and migrate's own); running → `suspendSession(d, s, false)`, then wait until `sessions.Scan` no longer has it running (at most the exit timeout, 30 s); `migrate` plan+apply+verify (`--move`); then, if it was running or suspended, `resumeSuspended`. A failure after the suspend returns `moved nothing: <err>; left suspended in <from>` (Review Focus 3).
- Screen: `m` → the list of profiles (not reserved, not its own) → the question "Move <label> from <a> to <b>?" (`ActAsk`, answered by Enter only, Esc no) → action.
- [ ] **Step 1: Write** `TestMoveRunning` (argv sequence: claude-suspend, then the files moved, then `send-keys … Enter`), `TestMoveSuspended`, `TestMoveRefusals`, `TestMoveFailsLeavesSuspended`, `TestMonitorMoveAsks` (keys typed before the question do not answer it).
- [ ] **Step 2–4:** FAIL, implement, `make check` PASS; then `make test-migrate-live MIGRATE_LIVE_FROM=… MIGRATE_LIVE_TO=…` only with the owner's go-ahead (it makes requests on two accounts).
- [ ] **Step 5: Docs.** README: moving from the screens; the migrate spec: a running session moves through a suspend.
- [ ] **Step 6: Commit** `move: a session moves to another profile from the screens, through a suspend`.

### Task 6: Pull request and the real trial

- [ ] **Step 1:** Trial in a private tmux server with a fake home and a stand-in `claude` (as plan A's trial) for every action from both screens.
- [ ] **Step 2:** Push, pull request, independent review, fixes, CI green, merge, install.
- [ ] **Step 3:** With the owner: one real session they pick, suspended, resumed, restarted and limited from the monitor.

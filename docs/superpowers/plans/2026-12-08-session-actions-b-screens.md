# Session actions, plan B: one set of marks and keys, and the Enter menu

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** The monitor and the picker draw a session's state with the same marks and colours, use the same keys for the same things, and open the same menu on Enter, with the two actions that exist today (go to the window, resume) in it.

**Architecture:** A new package `internal/marks` holds the one table of states, marks and colours; `internal/monitor` (rows) and `internal/tui` (both screens, both help screens) read it. A menu type in `internal/tui` is shared by `Model` and `Monitor`: built from a session, it lists the actions with their letters and, for those not possible, why. Plan C adds the actions that need go-tmux-saver to the same menu.

**Tech Stack:** Go, standard library only.

**Spec:** `docs/superpowers/specs/2026-12-08-session-actions-design.md` ("Marks and colours", "Keys").

## Global Constraints

- Every cell has a fixed width: data arriving never moves what is drawn (CLAUDE.md; the tests check widths and positions).
- The monitor's JSON (`monitor --json`) and `sessions --json` keys do not change: marks are drawing only.
- Colours (SGR): busy yellow `33`; idle green `32`, faint `2` after 15 minutes; waiting bold red `1;31`; suspended cyan `36` (the monitor's row text stays grey `90`); past faint `2`; outdated `▲` yellow `33`; remote control `⇄` magenta `35`, failed `✗` bold red `1;31`.
- Marks: busy `●`, idle `◐`, waiting `◐`, suspended `‖`, past `○`, outdated `▲`, remote `⇄`.
- Keys in both screens: Enter menu; `w` window; `r` resume; Ctrl-R read again; `o` the monitor's columns; `?` help; `q`/Esc quit. `z`, `R`, `L`, `m` are listed in the menu from plan C on.
- README and the picker spec (`2026-12-06-profile-picker-design.md`) change in the same branch as the behaviour.
- Commits `<area>: <what is now true>`, under 400 added lines each.

## Review Focus

1. The old habit of `r` to read again in the monitor: on a suspended session `r` is resume (until plan C, a note saying it needs claude-suspend); on any other row only a footer note pointing at Ctrl-R. Nothing is read again silently. Test in Task 3.
2. `s` and `c` pressed in the monitor (old column keys): a footer note "columns: o", nothing else. Test in Task 3.
3. Enter on an account, profile, tmux or Chrome row in the monitor: no menu (nothing to act on); on a session row: the menu. Test in Task 4.
4. A menu open when a new reading arrives and the session has gone: the menu closes with a note, and no action is taken on another row. Test in Task 4.
5. A narrow terminal (`monitor.MinWidth`, 45 columns): the menu fits, entries cut with `…`, never wrapping. Test in Task 4.

---

### Task 1: The table of marks

**Files:**
- Create: `internal/marks/marks.go`
- Test: `internal/marks/marks_test.go`

**Interfaces:**
- Produces:
  ```go
  type State int // Busy, Idle, IdleLong, Waiting, Suspended, Past
  type Mark struct{ Text, SGR string }
  func For(s State) Mark
  func Of(status string, suspended, past bool, idleFor time.Duration) State
  var Outdated, Remote, RemoteFailed Mark
  const IdleLong = 15 * time.Minute // the picker's existing threshold, moved here
  func Legend() []struct{ Mark Mark; Word, Meaning string } // one line per state, for both help screens
  ```
- [ ] **Step 1: Write** `TestMarks` (each state's Text and SGR as in Global Constraints), `TestOf` (`"waiting"` → Waiting; `"busy"` → Busy; idle 16 min → IdleLong; suspended wins over status; past wins over all), `TestLegendCoversEveryState`.
- [ ] **Step 2: Run** `make _tmp && TMPDIR=$PWD/_tmp GOTMPDIR=$PWD/_tmp go test -race ./internal/marks/`. Expected: FAIL.
- [ ] **Step 3: Implement.** Where the picker decides "idle for over 15 minutes" today (`internal/tui`), it calls `marks.Of`.
- [ ] **Step 4: Run** the same. Expected: PASS.
- [ ] **Step 5: Commit** `marks: one table of a session's marks and colours`.

### Task 2: Both screens draw with the table

**Files:**
- Modify: `internal/monitor/view.go` (`sessionRow`: mark, state, version, rc cells)
- Modify: `internal/tui/view.go` (picker session lines, profile counts, help's "Symbols" and "Beside a profile"), `internal/tui/monitor.go` (`line()`: SGR from the cell)
- Test: `internal/monitor/monitor_test.go`, `internal/monitor/suspended_test.go`, `internal/tui/view_test.go`, `internal/tui/monitor_test.go`, `internal/cli/monitor_test.go`

**Interfaces:**
- Consumes: Task 1.
- Changes: monitor `VERSION` cell `▲2.1.337` (was `2.1.337*`); `RC` cell `⇄` magenta (was `●` green); session mark `●` yellow when busy (was green), `◐` bold red when waiting (was yellow), `‖` cyan when suspended (was `○`); `STATE` words unchanged, waiting's in bold red. Picker: a waiting session's mark `◐` bold red; a profile's count gains waiting (`◐2` in bold red, after busy/idle, before suspended) in the same fixed cell layout.

- [ ] **Step 1: Update the tests first**: expected cells in `TestTheTable`, `TestMonitorSuspended*`, `TestMonitorOnce` (the `--once` text), and a new `TestPickerWaitingMark` and `TestMonitorWaitingIsRed`; keep every width/position assertion as is (widths must not change: `▲` and `*` are both one column).
- [ ] **Step 2: Run** `make test`. Expected: those tests FAIL.
- [ ] **Step 3: Implement** through `marks.For`; delete the picker's own `symBusy…symRemote` constants in favour of the table (keep `symCursor`, `symLoading`, `symGenerated`, `symOwn`, which are not states).
- [ ] **Step 4: Run** `make check`. Expected: PASS.
- [ ] **Step 5: Docs.** README: the monitor's columns (`VERSION`, `RC`) and marks; the picker's symbols table gains waiting; the picker spec likewise.
- [ ] **Step 6: Commit** `monitor, picker: the same marks and colours for a session`.

### Task 3: The monitor's keys match the picker's

**Files:**
- Modify: `internal/tui/monitor.go` (key handling, footer, a help mode), `internal/tui/view.go` (help screen built from shared pieces)
- Test: `internal/tui/monitor_test.go`

**Interfaces:**
- Produces: `func helpLines(width int, keys []helpKey) []string` shared by both help screens, with `marks.Legend()` under "Symbols"; `Monitor.note string` shown on the footer line until the next key.
- Keys: `o` opens/closes the columns (was `s`/`c`); `s`, `c` → note `Columns: o.`; `r` → on a row other than a suspended session, note `Read again: Ctrl-R.` (Ctrl-R refreshes as now); `?` opens help (Esc, `?`, `q` close it). Footer lists `Enter ? o q`.

- [ ] **Step 1: Write** `TestMonitorColumnsKeyIsO`, `TestMonitorOldKeysSayWhere` (s, c, r give the notes and change nothing else: same order, same cursor, no ActRefresh), `TestMonitorHelp` (`?` shows the "Keys" and "Symbols" headings and every `marks.Legend()` word; `q` in help closes help, does not quit). Update the footer assertion in the existing tests.
- [ ] **Step 2: Run** `TMPDIR=$PWD/_tmp GOTMPDIR=$PWD/_tmp go test -race -run TestMonitor ./internal/tui/`. Expected: new tests FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `make check`. Expected: PASS.
- [ ] **Step 5: Docs.** README monitor keys table; picker spec's monitor section.
- [ ] **Step 6: Commit** `monitor: the picker's keys, o for the columns, and ? for help`.

### Task 4: Enter opens the action menu in both screens

**Files:**
- Create: `internal/tui/menu.go`
- Modify: `internal/tui/model.go` (Enter and `w` on a session in the right pane), `internal/tui/monitor.go` (Enter and `w` on a session row; `Row` lookup), `internal/monitor/view.go` (`Row.Session *Session`, set on session rows only)
- Modify: `internal/cli/monitor.go` (`stay` handles `ActGoto` by calling `gotoSession`, notes a failure instead of exiting)
- Test: `internal/tui/menu_test.go`, `internal/tui/model_test.go`, `internal/tui/monitor_test.go`, `internal/cli/monitor_test.go`

**Interfaces:**
- Produces:
  ```go
  type MenuItem struct{ Key rune; Label string; Kind ActionKind; Why string } // Why != "": shown faint, not chosen
  type Menu struct{ Title string; Items []MenuItem; Cur int }
  func SessionMenu(s sessions.Session, inPicker bool, can Abilities) Menu
  type Abilities struct{ Suspend bool } // plan C fills it from claude-suspend on PATH; false here
  func (m *Menu) Key(k term.Key) (chosen *MenuItem, closed bool)
  func (m Menu) Lines(width int) []string
  ```
  Items in this order: the old Enter first (running in tmux: `w` "go to its window"; past, picker only: `r` "resume"), then the rest of `w`, `z` suspend, `r` resume, `R` restart, `L` limits, `m` move; in plan B every item but `w` and (picker, past) `r` has a `Why` ("needs claude-suspend" or "in a later version" — use exactly `needs claude-suspend` for `z`, `R`, `r` on suspended, and `not yet` for `L`, `m`). Enter on an item, or its letter, chooses it; Esc closes. A letter typed with the menu closed does the same as in the menu.
- Monitor: `ActGoto` stays (the monitor goes on); the picker's ends it, as now.

- [ ] **Step 1: Write**
  - `TestSessionMenuOrder` (running in tmux → first `w`; past → first `r`; suspended → `r` with Why `needs claude-suspend`).
  - `TestMenuEnterTwiceIsTheOldEnter` (picker: Enter, Enter on a running session → `ActGoto`; on a past one → `ActResume`).
  - `TestMenuWhyIsNotChosen` (Enter on an item with Why → no action, note shows Why).
  - `TestMonitorEnterOnlyOnSessions` (Review Focus 3).
  - `TestMonitorMenuClosesWhenTheSessionGoes` (Review Focus 4: open the menu, send a reading without that session, Enter → no action, note says it has ended).
  - `TestMenuFitsMinWidth` (Review Focus 5: every line `term.Width == monitor.MinWidth`).
  - `TestMonitorGotoStays` (cli: recording `Run` sees `switch-client`/`select-window`; the screen does not end).
- [ ] **Step 2: Run** `make test`. Expected: new tests FAIL.
- [ ] **Step 3: Implement.** The menu is drawn as a box over the table, its top line under the cursor's row when it fits, else above it (fixed widths; the builder's call within that).
- [ ] **Step 4: Run** `make check`. Expected: PASS.
- [ ] **Step 5: Docs.** README: "Enter on a session" in the picker and the monitor; spec of the picker.
- [ ] **Step 6: Commit** `monitor, picker: Enter on a session opens the action menu`.

### Task 5: Pull request

- [ ] **Step 1:** Trial by hand in a private tmux server with a fake home, a stand-in `claude` and `XDG_STATE_HOME` in a scratch directory: both screens, the marks of every state, the menu, `w` from the monitor.
- [ ] **Step 2:** Push, pull request, independent review, fixes, CI green, merge at the reviewed head, install, tell the owner to restart the monitor.

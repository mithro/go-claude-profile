# claude-profile: the picker, session views and monitor: design

Date: 6 December 2026. Three pieces of work, each its own branch and pull
request. This document is kept current as they land.

| Piece | Status |
|---|---|
| 1. The picker, and its views and actions as commands | built (branch `tui`) |
| 2. A new profile gets the usual dot-claude settings | built: `2026-12-07-profile-configs-design.md` |
| 3. `claude-profile monitor` | built |

## Why

Bare `claude-profile` showed a numbered list of profiles and started a new
session in the one chosen. It said nothing about what each profile was
doing, could not resume a session, and used no colour, although each
account has a colour that the status line and the Chrome themes already
show. Choosing where to work means knowing, for each profile: what is
running and where, what is parked, which browser it will drive, and what
it has switched on. That information was spread over `tmux`, each
profile's directory and three other tools.

## Goals

- One screen that answers "what is each profile doing" and starts or
  resumes a session in two key presses.
- Account colours identical to the status line's and the Chrome themes'.
- The first screen appears at once. Whatever takes time (the session
  registries, tmux, transcripts, `claude --version`) loads in the
  background and fills in **without moving anything already drawn**.
- Enter, Enter repeats the last use: the first Enter enters the profile
  used last, the second does what was done there last (a new session, or
  a resume).
- Arrow keys to move, and a shortcut for every profile and action.
- Everything the picker shows or does is also a command, with `--json`
  where it reports.

## Non-goals

- Changing a profile's plugins, skills or MCP servers from the picker. It
  shows them and opens the settings file; Claude Code's own `/plugin` and
  `claude mcp` change them. (Piece 2 chooses them when a profile is made.)
- Starting, stopping or checking a Chrome: that stays `claude-chrome`'s.
- Suspending a session. go-tmux-saver's `claude-suspend` does that; the
  picker shows the result.
- Other hosts. See "claude-fleet-status" below.

## Anti-goals

- A dependency. The module uses the standard library only, so the terminal
  handling (raw mode, key decoding, column widths) is `internal/term`.
- A picker that must work for a launch to work. Every scripted use (`run
  --profile`, `--resume`, an inherited
  `CLAUDE_PROFILE`) names its profile and never reaches it.
- A picker, or any other question, for a program that is not at a
  terminal. Decided by the owner on 7 December 2026 (issue #27): the
  numbered menu that used to be shown without a real terminal, with
  `TERM=dumb` or with `CLAUDE_PROFILE_MENU=plain` is removed, and "an
  interactive menu should not be opening when stdin is not a terminal".
  The picker opens only when stdin is a terminal, `TERM` is set and not
  `dumb`, and `/dev/tty` is a terminal. Otherwise a launch that has to
  ask which profile is a usage error (exit 2) that says how to name one;
  see "The picker, or an error" in `2026-11-19-claude-profile-design.md`.
- Guessing. A value that is not known yet is drawn as a dim `·`, never as
  a zero or a blank that could be read as an answer.

## Approaches considered

1. **A two-pane picker written here (chosen).** Profiles by account on the
   left, the highlighted profile on the right. Fixed-width cells make "no
   jumping" a property of the layout rather than of careful ordering, and
   the model (state, `Update`, `View`) is tested without a terminal.
2. **A terminal UI library** (bubbletea, tcell). Less code to write, but
   the module has no dependencies and the sibling tools (go-tmux-saver,
   go-claude-teleport) have no interactive UI library either. Rejected.
3. **Keep the numbered menu and add columns to it.** Cheap, but a list
   printed once cannot fill in as data loads, cannot be moved through
   with arrows, and has no room for a profile's sessions. It does not
   meet the goals. (The menu stayed as the fallback at first, and was
   removed on 7 December 2026: see "Anti-goals".)

## What a session's state means

Agreed with go-tmux-saver and go-claude-teleport, which read the same
records. None of them stores a state: it is read from what is there.

- **Project directories.** A transcript is in
  `<profile>/projects/<name>/`, where `<name>` is the session's directory
  with every character that is not an ASCII letter or digit turned into
  `-` (counted in UTF-16 units; past 200 characters it is cut and given a
  hash). Claude Code finds a session to resume only from that directory.
- **Running.** Claude Code writes `<profile>/sessions/<pid>.json` while it
  runs: `sessionId`, `cwd`, `procStart`, `version`, `status` (`busy`,
  `idle`, …), `statusUpdatedAt`, `tmux` (`<session>:@<window>.%<pane>`),
  `name`, `bridgeSessionId`. An entry counts only while `/proc/<pid>/stat`
  field 22 equals its `procStart`: a PID that was reused is not that
  session. An entry without a `procStart`, or whose process's start time
  cannot be read, counts while the PID exists. (claude-fleet-status checks only that the PID exists.)
- **Recently active.** Running, and busy or its status changed in the
  last 15 minutes.
- **Suspended.** A tmux pane whose processes include a placeholder command
  naming the session, and no Claude running it:
  `claude-resume <uuid>` (go-tmux-saver, under either name) or
  `claude-teleport placeholder … --resume <uuid>`. The placeholder names no
  profile, and both tools look only in `~/.claude`; here the session
  belongs to the profile whose directory holds its transcript.
- **Past.** A transcript with neither of the above.
- **Out of date.** Running on another Claude Code than the installed
  one (issue #76; the owner: "Show them only": nothing is restarted, and
  nothing typed into a session).
  - The version a session runs is that of the file `/proc/<pid>/exe`
    names when it is the native installer's `…/versions/<version>`
    (`sessions.VersionOf`), else the registry's `version`. An
    installer's file whose link ends in ` (deleted)` sets
    `BinaryDeleted` (`binary_deleted`): an update removed the file, or
    the same version was installed again over it (shown as `file
    replaced`). Any other deleted file (`/usr/bin/node (deleted)` after
    an upgrade of node) sets nothing. Such a session is out of date
    whatever the versions say (`Session.OnOldVersion`), and the
    picker's count beside a profile has it before the installed version
    is known, as the session's row does.
  - The installed version is that of the `claude` a launch would run
    (`launch.ResolveClaude`), links followed: the name of the
    installer's `versions/<version>` file, read without running
    anything; else the first word of `claude --version`. The tests make
    PATH's `claude` a link into a fake home's `versions/`, so no test
    runs the real one.
  - Each such session keeps a version lock that Claude Code's updater
    checks one by one; `/restart` typed in the session brings it up to
    date and keeps it. That is what every place that shows them says.
- **Remote control.** A profile's `settings.json` says whether it is on at
  startup (`remoteControlAtStartup`); a running session with a
  `bridgeSessionId` has a remote session attached. The second is inferred
  from the records: nothing documents the field.

A registry entry's `tmux` names the session and pane but not the server,
so the panes of every server in tmux's socket directory are listed, the
one this process is in first. Window and pane IDs are small numbers each
server counts for itself, so the pane taken is the one the session's
process runs below, in the named tmux session or one of another name (it
was renamed). A pane the process does not run below is never taken, not
even in a tmux session of the same name: the session's server may be one
that was not listed (a socket somewhere else, a server that did not
answer), and the session then has no pane: `goto` says it is in no tmux
window. The list is asked for with `:` between the
fields and the window's name last: tmux prints a tab as `_` when the
locale is not UTF-8, which made every pane unreadable from a bare
environment.

## Piece 1: the picker

```
 claude-profile                              launch in: this window (Tab: new tmux window)   claude 2.1.337
──────────────────────────────────┬──────────────────────────────────────────────────────────────────────────
 Claude Desktop (~/.claude)       │ work  ~/.claude-work                                 claude@example.com
   default            ○   ‖1      │
   as claude@example.com          │ ▸ n  New session             in this window
 claude@example.com               │   s  Settings                ~/.claude-work/settings.json
  ⌂claude@example.com + create    │   c  Chrome                  claude-example ● running  (+1 more it may use)
▸1 work               ●4  ‖1  ▲1  │   p  Plugins, skills, MCPs   30 on · 2 off · 3 skills · 1 MCP
   + new profile                  │      Remote control          on at startup · ⇄ 1 of 4 running attached
 me@example.org                   │
 2⌂me@example.org     ●1          │     state active window    version       directory          session  (66)
 3 personal           ○       ▲1  │   ● busy      1m 1         2.1.337     ⇄ ~/src/project-1    fix-the-build
   + new profile                  │   ◐ idle      6m 2         2.1.337       ~/src/project-2    write-the-docs
 not logged in                    │   ◐ idle      1d 3         2.1.332   ▲   ~/src/project-3    forgotten-session
   + new profile                  │   ‖ susp     20h 5                       ~/src/project-5    ~ A suspended refactor
                                  │   ○           3h                         ~/src/untitled     "A session with no title…
──────────────────────────────────┴──────────────────────────────────────────────────────────────────────────
 ↑↓ move  Enter open  1-9 profile  n new session  + new profile  Tab window  ? keys and symbols  q quit
```

- **Left.** `~/.claude` first, in a section of its own (see
  "`~/.claude`, the reserved profile"); then accounts as headings in their
  colour; under each its default profile first (see "An account's default
  profile"),
  then its other profiles (numbered, for the digit shortcuts) and "+ new
  profile". (Until launch presets were removed, which
  `2026-12-07-names-and-configs-design.md` decided, a profile's presets
  had rows of their own under it.) Per profile: running sessions (a yellow `●` when any is busy,
  else a green `◐`; `○` for none; a bold red `◐` when any is waiting for an
  answer or a permission, the most urgent state winning), suspended (`‖`), running on another version
  than the installed one or on a deleted file (`▲`). A session's row has
  `▲` (yellow) in its outdated cell, or `!` (red) when its file has been
  deleted, shown even before the installed version is known.
- **Right.** The highlighted profile: four actions, the remote-control
  line, and one list of its sessions: running (busy first, then by last
  activity), suspended, past (newest first). A title Claude Code
  generated has `~ ` before it, inside the label's cell (the cell is as
  wide as it was); a name has nothing, a last prompt its quotes.
- **Symbols** are single-column characters. True emoji are two columns in
  some terminals and one in others, which breaks the columns in tmux.
- **Colours.** An account's is `38;5;<xterm>` with the index
  `list --json` reports (`config.ColourFor`), so the picker cannot
  disagree with the status line, which reads that output. An account
  without a configured colour has the reserved grey, 243. State marks and
  colours are one table, `internal/marks`, which the monitor draws from
  too: yellow `●` busy, green `◐` idle (faint after 15 minutes), bold red
  `◐` waiting, cyan `‖` suspended, faint `○` past; yellow `▲` out of date,
  magenta `⇄` remote control. `NO_COLOR`
  turns colours off; bold, dim and reverse stay.

### `~/.claude`, the reserved profile

`~/.claude`, listed as `default`, is Claude Desktop's (issue #41; the rule is in
`2026-11-19-claude-profile-design.md`). Its row is drawn like any
profile's, without a number, and can be entered: its sessions and its
plugins are information. `n`, `N`, `r`, `s`, `c`, Enter on New session,
Settings or Chrome, and Enter on a past session do nothing but say so in
the note line; Enter, Enter on a running or suspended session still goes to its
tmux window, which starts nothing. Its New session row reads "not here:
reserved for Claude Desktop". With nothing remembered the cursor starts
on the first profile that is not reserved. The row's cells keep their
widths.

**A section of its own** (issue #68). The owner, 8 December 2026: "I
would like to rework the way the "default" profile is displayed. Due to
it's special nature, it should be kept seperate from other items which
are sorted per login. This applies to both the tui and the monitor
output." (Here "default" is the name `~/.claude` is listed under; since
13 December 2026 the owner's word means an account's profile, see "An
account's default profile".) Asked where it goes: "Top, own heading". So the reserved
profiles are the first section, under the heading "Claude Desktop
(~/.claude)", and not under the account they are logged in to; the
account is on a line of its own below the row (`RowInfo`: "as
me@example.com", or "not logged in"), which the cursor passes over.
Everything else stays: its counts, its sessions, the inventory pane, no
number. `list` keeps it under its account (its order and its JSON are
an interface). *(the builder's call)* Every reserved profile is in the
section, `~/.claude` and another name for that directory alike (an
`extra_profiles` entry or a `~/.claude-<name>` link to it), since what
is reserved is the directory; the heading is the same.

**Where the cursor starts.** With nothing remembered, or with a
remembered row it may not start on (a reserved profile, a row that would
make a profile): the first profile that is not reserved, else the first
row that makes nothing (so the reserved profile when it is alone, as
before), else the first row.

### An account's default profile

(The word is the owner's, issue #111; the picker's own texts, the code
and earlier versions of this design call it the account's own profile.)

Issue #68. The owner, 8 December 2026: "There should also be a
different item which is the "default" config / profile for an account.
This is just the config and profile with the same name as the account."
Asked how it is shown: "First, marked, always shown". The profile named
exactly as the account (`me@example.org` under me@example.org), or its
dashed spelling (`me-example-org`: the owner's "Make me@example.org and
me-example-org be the same profile and config", with their own address as
the example; "Whichever exists"), is the
account's default profile; one on disk under both spellings is no
account's, and shows the warning to remove or merge one. The row that creates
it creates the address, as the row shows it *(the builder's choice)*. It is the
first row of its account, marked `⌂` *(the builder's choice of glyph:
one column wide, of neutral width, and used nowhere else in the picker
or the monitor)* between its number and its name, so the name keeps its
cell.

An account with no such profile has the row all the same (`RowMake`):
dim, the name after a dim `⌂`, and `+ create` in the twelve columns
the counts take on a profile's row, so nothing moves when data arrives.
Enter (or →) on it makes the profile and launches in it, as
`claude-me@example.org` does at a terminal: no name and no config is
asked; it is `ActNewProfile` for the name and the account, with the
config the profile starts with when none is chosen (`StartConfig`, from
`config.StartingConfig`: section 2 of `2026-12-07-names-and-configs-design.md`), handled by `createProfile`, the
path `new` and `claude-XXX` take. The right pane says what Enter will do
and the command that does the same, `claude-profile new --account
ADDRESS ADDRESS`. `CheckName` is asked first: a directory in the way is
said in the note line, and nothing is done. The row has no number and
takes none of a profile's keys; `+` from it goes to the account's "+ new
profile". *(the builder's calls)* Which accounts have the row: every
one the picker lists (logged in to some profile, or in `accounts` in
`config.json`), not "not logged in"; not an address that is not a valid
profile name (upper case in it, or a name that starts with `profile`,
which is reserved), not one in `ignore_profiles`, and not one whose
name a profile already has while logged in to another account or to
none (that profile is listed where its login puts it, and making it
again would be refused). The made profile's row is marked only when it
is logged in to its account (compared without case).

The words: the owner, 8 December 2026, "Don't use the words "not made
yet" pick something which fits better." *(the coordinating session's
choice)* The cell says `+ create`, an action in the style of "+ new
profile"; the right pane's title says "ADDRESS: no profile yet", and its
text and the footer say "create" (`Enter create it, log it in and start
a session`).

### Keys

| Key | Does |
|---|---|
| ↑ ↓ (j k), PgUp PgDn, Home End | move in the pane that has the cursor |
| Enter, → (l) on a profile | into the right pane, onto what was done there last |
| Enter on `⌂ … + create` | create the account's default profile, log it in, launch in it; → (l) does nothing there, as on "+ new profile" |
| ← (h), Esc | back to the left pane; Esc there quits |
| 1-9 | that profile, into its right pane |
| n / N | a new session, where the Tab switch says / in a new tmux window |
| r | onto the newest session that can be resumed |
| Enter on a session | opens the session's menu (`SessionMenu`): `w` go to its window, `z` suspend, `r` resume, `R` restart, `L` limits, `m` move. Its first item is what Enter did before, so Enter, Enter is the old one-step action (running or suspended: go to its tmux window; past: resume it). Items that cannot be done have a Why, drawn faint and only noted when chosen; the menu letters act on a session without the menu. After `r` or Enter on a profile that lands on a past session, the next Enter resumes at once |
| s | open the profile's `settings.json` in `$VISUAL`/`$EDITOR`, and come back |
| ? | every key and what each symbol means |
| c | choose the profile's default Chrome (writes `config.json`) |
| p | the profile's plugins, skills, MCP servers and marketplaces |
| + (a) | a new profile under the account the cursor is in; the config chooser starts on the config the profile would get without one: its own name's, else the account's, else the built-in `default` |
| / | filter the sessions by text |
| Tab | start sessions in this window or a new tmux window (remembered) |
| Ctrl-R | load everything again |
| q, Ctrl-C | quit: no session is started, nothing is printed, exit status 1 |

### A line being typed

The new profile's name (after `+`), the filter (after `/`) and
`migrate`'s filter are one line editor (`lineEditor`), with a cursor and
the keys of a shell's line:

| Key | Does |
|---|---|
| ← →, Home End, Ctrl-A Ctrl-E | move a character, to the start, to the end |
| Alt-B Alt-F, Ctrl-← Ctrl-→ | move back to the start of a word, on to its end (a word is letters and digits) |
| Backspace, Delete | delete the character before the cursor, under it |
| Ctrl-U, Ctrl-K | delete to the start, to the end |
| Ctrl-W | delete back to a space |
| Alt-Backspace | delete back to the start of a word |
| a character, typed or pasted | goes in at the cursor (at most 200 characters) |
| Enter, Esc | as before: take the line, or cancel it |

While a line is typed every other key does nothing, and ← and → are
the line's: they do not move between panes or go back. Where no line is
typed (the config chooser, the inventory, the Chrome list) ← is back as
before. A key that only moves the cursor in the filter leaves the session
cursor where it is.

The cursor is drawn where it is: a block after the line's end, and on a
character that character in reverse video. A character is a rune with
the zero-width runes after it (combining marks, the jamo of a Hangul
syllable): the cursor moves over it, Backspace and Delete delete it, and
the cursor is drawn on it, as one (the 200 counts runes). The line has
a fixed room: what the label and the hint leave it, whatever is typed
and wherever the cursor is, so the hint, at the right edge, never moves.
A line longer than its room scrolls in it to keep the cursor in sight,
moving only as far as the cursor makes it. Where the room would be under
12 columns it is 12 (cutting the label's end if it must), and the hint
is cut to what is left, not dropped: how much of it shows depends on the
terminal and the label, never on what is typed, and "not a name that can
be used" shows as long as a column is left for it.

Quitting (`q`, Esc on the left pane, Ctrl-C; also the terminal hanging
up, SIGTERM and SIGHUP) puts the terminal back, prints nothing and exits
1: it is what was asked for, not an error to report, and the status
alone tells a script that no session was started. What was last chosen
is not changed. A non-zero status from the picker means that no Claude
session was started in this window (once Claude is started in this
window it has replaced the process, and the status is its own). It does
not mean that nothing was done: `+` may have made a profile and run its
login, `s` edited a `settings.json`, or `c` changed a default Chrome
before the picker ended. Every other way the picker starts no session
prints its reason. That includes the terminal failing while it
is still there: a hang-up is a read of no bytes (or `EIO` from a read
that meets the hang-up half done, followed at once by a read of no
bytes), and any other error from reading or waiting for the terminal,
`EIO` that stays included, is printed as `the profile picker: …` and
exits 1.

The bottom line lists the keys that do something where the cursor is,
in the longest form that fits; `?` has all of them.

The terminal is in raw mode while the picker is shown, so Ctrl-C and
Ctrl-\ are keys. A signal from another process finds the terminal put
back first: SIGTERM and SIGHUP then end the picker as `q` does, and
SIGINT and SIGQUIT do what they do to a program that does not handle
them (a death by SIGINT; Go's dump of every goroutine and exit status 2).
Should the signal given back not have ended the process after 5 seconds
(it is blocked), the picker ends as `q` does. A SIGINT or SIGHUP that the
process was started ignoring (under `nohup`, by a parent that ignores it,
by a script's `&`) stays ignored and the picker goes on. That holds for
those two only: a Go program handles SIGTERM and SIGQUIT whatever they
were set to when it started.

### Keys as they arrive

A key's escape sequence, or the bytes of one character, can arrive in two
reads over a slow link. The reader keeps an unfinished end back for 50 ms
and takes it for what it is alone (an ESC for Escape) only when nothing
follows; otherwise an arrow would be Escape, which quits, and two
letters. ESC and a key in one read is Alt+key, which the picker ignores,
except Alt-B, Alt-F and Alt-Backspace, which are keys of a line being
typed. Ctrl-← and Ctrl-→ (`ESC [ 1 ; 5 D` and `C`) are ← and → marked
Ctrl (`term.Key.Ctrl`): a line being typed moves a word for them, and
everywhere else they are the arrows.
Every key of a read is acted on, also those after one the picker stays
open for.

The decoder is shared with `migrate`'s picker. Every screen asks the
terminal for bracketed paste (`RunMigrate`, and `RunScreen` for the
profile picker, the monitor and the list of colours), so it knows the two
marks of a paste (`ESC [ 200 ~`, `ESC [ 201 ~`). A terminal that does not
know the mode delivers a paste as typing. Where it is marked, what is
between the marks is no longer typing: its line ends,
control characters and escape sequences are no keys (before, the marks
were two ignored sequences and the rest was typed, so a pasted line end
was Enter, which launches, or in the list of colours chooses one). Its
printing characters are no keys either to the profile picker and the
monitor (`Model.key`, `Monitor.update`), which offer session actions: a
pasted `z` or `q` does nothing there. A text input takes them: the
filter, a new profile's name and the limits form's value
(`TestPickerTakesNoPastedKey`, `TestMonitorTakesNoPastedKey`). The list
of colours, which acts on nothing but a colour, still takes them as keys. A start mark whose end never comes
holds the keys back until the terminal has sent nothing for 1 s
(`pasteWait`). `TestRunProfilePickerTakesNoKeyFromAMarkedPastesLineEnds`
pins this.

### Loads

Ctrl-R and the return from the editor load everything again. Each load
has a number and its own stop: the one before is stopped, and what it
had already sent is dropped by the model, which listens to the latest
number only. The model keeps its own copy of each list it is sent.

### What is drawn

Names, titles, paths and versions come from files and from tmux. Control
characters in them become spaces, and characters that turn the text
direction are dropped, before anything is drawn (`term.Printable`). In
the text of `sessions` and `show` each value is made one line of plain
text before it is put in its place, so a tab or a newline in a name is
not a column or a row, and what is neither a printing character nor
white space becomes a space: control characters, and every format
character, so those that turn the text direction too. A writer below
replaces with `?` anything of that kind that is left, but the newline.
Every error message and warning goes through the same writer, by the same
rule: it may name a session's ID or a tmux session, which come from a
registry file and from tmux, and a direction override in one would show
the command the message tells the user to run backwards. The rule takes
the joiner of an emoji sequence (U+200D) with it; accents, other scripts
and single emoji pass. Widths come from
Unicode's East_Asian_Width (W and F are two columns): a width that is
wrong by one moves every row below it. A frame is as many lines as the
terminal has rows, each exactly the terminal's width by that measure,
which is this program's and not always the terminal's: emoji joined by
U+200D are counted one by one here (only a session's directory, label and
window name have the joiner dropped) and drawn as one character of two
columns by tmux. So a frame is written over the one before with each row
erased first (`ESC [ K` with the cursor on the row's first column), and a
row the terminal draws narrower keeps nothing of the frame before.
Nothing is erased after a line: there the cursor is on the last column
with the wrap pending, where an erase may take that column's character.
A row the terminal draws wider than it is counted (a character newer
than the width table) still wraps, and moves the rows below it.

### Narrow terminals

The left pane is 34 columns from 110 columns up and 28 below. The session
list drops, as the right pane narrows, the version column (the `▲`
stays), the state's word (its symbol stays), then the directory: the
session's name is what tells one from another, so it goes last. The
top line and the action rows have shorter forms too. Below 72×14 the
picker says so and takes no key but those that leave it (`q`, Esc,
Ctrl-C), so that nothing is done blind.
Scroll positions are in the borders (`↑ 3 more`, `↓ 45 more`), where
they move nothing.

### Enter, Enter

`$XDG_STATE_HOME/claude-profile/last.json` holds the machine's record,
`last` (the row), `did` (per row: `new` or `resume`) and `window` (where
the Tab switch stood), and `terminals`: one record per terminal, by its
key, with the same three and `guard` and `time` (below). Older versions
read and write only the machine's, and drop `terminals` when they write. A relative `XDG_STATE_HOME` is
invalid by the XDG Base Directory specification and is ignored
(`menu.StatePath`, through `xdg.Dir`, as every XDG variable is): the file is then `~/.local/state/claude-profile/last.json`,
for reading and writing alike. It is written after the launch has changed
to the session's directory, so a path that depended on the directory
would put the file in a project and out of the picker's sight. The cursor
starts on `last` as this terminal sees it (`lastSeen`, `menu.State.At`):
each value from this terminal's record when it has one, else from the
machine's; `did` is the machine's with the terminal's laid over it. The
Tab switch's start (`window`) and the help or version shortcut
(`profileForHelp`) read the same way.
Enter goes into it and puts the cursor on New session, or, after a resume,
on the newest past session. If the sessions have not loaded when the
second Enter arrives, it is held and acted on when they do; moving the
cursor drops it. It never falls back to starting a new session because
the list was slow. While the cursor is still in the left pane, the mark
in the right pane is already on the row the second Enter will act on.

What is remembered is the last launch typed at a terminal through
`claude` or `claude-profile` (issue #26; section 3 of the names design),
however its profile was chosen. `remembers` in
`internal/cli/launcher.go` is the rule: a launch writes both records
(`recordChoice`: the machine's and this terminal's) when

- it was not run as `claude-XXX` (`launchOpts.named`): the owner, "The
  `claude-XXX` items should not update the last profile used any time,
  only when using `claude-profile` or `claude`";
- it chose a row: the picker's choice, `run --profile`, `resume`, a
  `--resume` that finds its session's profile, and an inherited
  `CLAUDE_PROFILE` (all through `selectNonInteractive`'s `chosen`). It
  writes the same `last` key the picker's row has (`profile:<name>`; a
  `config:<name>` key, which an older version wrote for a launch preset,
  is dropped when the file is read) and `did`: `resume` when the
  arguments name a session (`resume.Value`), else `new`. Only the picker
  writes `window`: `--window` is for that launch, the Tab switch is the
  picker's;
- it reads the profile: not a help or version request
  (`asksHelpOrVersion`), whether the profile came from the shortcut or
  was named (`run --profile P -- --version` writes nothing);
- it was made **from a terminal**: `atTerminal`, the picker's own rule
  (`pickerTerminal`): stdin is a terminal, the controlling terminal opens
  and is a terminal, and `TERM` is set and not `dumb`. So a launch is
  remembered exactly where the picker could have been shown to make the
  same choice. A script, cron, an agent's shell, or a program running
  `claude -p` is not remembered; `claude -p` typed at a terminal is, and
  with stdin piped it is not.

Three commands that start no Claude record the profile they name
(`recordProfile`), at a terminal, under the same two records: `new X`
once X is made and logged in with its whole config (`did` `new`, as the
picker's `+ new`), `apply X` once it ends with status 0 (not
`--dry-run`), and `settings X` just before the editor replaces it (not
`--path`). `apply` and `settings` leave `did` as it was: a missing `did`
is a new session (`enterProfile`), so a `last` without its `did` is
safe, and they change no session. The picker's own `s` records nothing:
the picker goes on, and records its launch. The other commands record
nothing, those that read a profile too (`show`, `chrome`, `migrate`).
This is the coordinating session's call on the owner's "What ever makes
the most sense" (names design, decision 11). Nothing is ever remembered
for the reserved profile: nothing starts there.

**The terminal** (`terminalPlace`, `internal/cli/place.go`) is a key and
a guard (`menu.Place`):

- inside tmux (`TMUX` and `TMUX_PANE` set, and the leader of this
  process's session a child of the tmux server, as a pane's shell is):
  `tmux:<socket>:<pane>`, guarded by the tmux server, `<pid>:<start
  time>` (the pid from `TMUX`, read from the right so a socket path with
  a comma is whole, the start time from `/proc/<pid>/stat`). Pane ids are
  not reused while a server runs; a new server on the same socket numbers
  from `%0` again and has another guard. A terminal started from a pane
  (an xterm, an IDE) inherits both variables, but its shell is not the
  server's child: it takes the next key;
- else the device of stdin, `tty:<readlink /proc/self/fd/0>`, only a
  pseudo-terminal (`/dev/pts/N`) or a virtual console (`/dev/ttyN`), guarded by
  the leader of this process's session (the terminal's shell),
  `<sid>:<start time>`. *(the builder's call)* The names design suggested
  the device node's inode and creation time; on devpts the inode is the
  pty's number, so it is reused with the device, and the node's ctime
  moves on `mesg` and `chmod`. The shell that leads the session changes
  exactly when the device is given to another terminal;
- neither readable: no terminal, and only the machine's record is read
  and written.

A record whose guard is not the terminal's now is another terminal's: it
is not read, and the next write there replaces it. Each write drops the
records whose guard's process is gone (or is another process with the
same pid), then keeps the 64 written last (`menu.MaxTerminals`, by
`time`): a pane closed while its server runs goes that way.

It is written only once nothing is left that can refuse the launch: after
the launch is built, the directory changed, the temp directory made and
the slice units brought up to date, just before the exec. A file that
cannot be written is a warning, never a failed launch.

A launch in a new tmux window (`--window new`, or the picker's Tab switch
on "new window") is two programs. The first builds the launch only to
check it and asks tmux for the window; the directory, the temp directory
and the slice units are checked by the `claude-profile run` that tmux
starts there, which can still refuse. So the first records nothing of the
launch, whether it was typed or chosen in the picker: the `run` in the
window names its profile and is at a terminal, and writes
`last` and `did` (the same keys the picker's row has) just before its own
exec, for the machine and for the new window's pane (its own
`TMUX_PANE`), and not for the pane it was asked for from (the owner, 8
December 2026: "No, only the new window"). The one thing the first program records is the picker's `window`,
just before tmux is started, for the machine and for the picker's
terminal: where the Tab switch stood is a fact about the picker, and the
`run` in the window does not know it. A choice the
new window refuses therefore leaves `last` and `did` as they were, and
the Tab switch remembered.

Several launchers can be started at once (a script, or tmux-resurrect,
opening windows that each run one), so the file has two rules, both in
`internal/menu`:

- `SaveState` replaces the file: a temporary file in the same directory,
  synced, given the mode of the file it replaces (0600 for a new one) and
  renamed into place. A reader sees the state before or the state after,
  never a file cut short.
- `UpdateState` is the only read-change-write, and it holds an exclusive
  `flock` on `last.json.lock` beside the file from before the read until
  after the rename. The lock file is never removed. The lock is asked for
  without blocking, every 5 ms for at most one second: a launch is never
  hung by it. When it is not had by then, nothing is read or written and
  the launch goes on with the same warning as a file that cannot be
  written (`could not remember the choice: … last.json.lock is held by
  another claude-profile`).
- A `last.json` that does not parse is treated as empty and replaced by
  the next update, as before: since the file is only ever renamed into
  place, such a file is not one of ours cut short, and there is nothing
  in it that could be kept. The picker only reads the file, without the
  lock.

### Nothing moves

Every cell is cut or padded to a fixed number of columns before it is
styled, and every line is exactly the terminal's width by this program's
measure (see "What is drawn"). A profile's
sessions arrive as one message, already in order, into a region whose
height is fixed by the terminal; the labels that need each transcript
read arrive later into their own cells. The list is not re-sorted while
it is shown: Ctrl-R loads it again. The cursor is on a session, not on a
place in the list: when a label that arrives brings another session into
a kept filter, or a reload lists a new one, the cursor moves with the
session it was on, so that Enter never resumes another. The tests assert the positions of the
fixed text before and after each kind of data arrives.

### Launching

- **Here.** As `run --profile` does: in the caller's environment, with
  the profile's variables and the temp directory set (`launch.Build`).
- **A new tmux window.** `tmux new-window -n <name> -c <dir> --
  claude-profile run --profile <p> -- <args>`: the window runs this
  program again, from tmux's own environment, so the new session inherits
  nothing from the session the picker was opened in. The launch is built
  once here first, so a launch that cannot work is reported in the
  terminal that asked, not in a window that closes at once.
- **Resuming.** Claude Code finds a transcript only from the directory
  whose munged name is the project directory holding it, so a resume
  starts in that directory: the last directory the session worked in if
  it fits, else the first its transcript records (as go-tmux-saver's
  placeholder does). If neither exists any more it starts where it is,
  with a warning.
- **Going to a session.** In the tmux session the user is in:
  `select-window`. In another session of the same server:
  `switch-client`. From outside tmux, or another server: `attach-session`.

### Commands

| Picker | Command |
|---|---|
| the lists | `sessions [--profile P] [--state active\|running\|suspended\|past\|all] [--limit N] [--json]` |
| the right pane, `p` | `show [--json] PROFILE` |
| `c` | `chrome PROFILE [CHROME]` |
| (none: see "Setting an account's colour") | `colour [ACCOUNT] [VALUE \| --next \| --show \| --clear]` |
| `s` | `settings [--path] PROFILE` |
| Enter on a past session | `resume [--window here\|new] SESSION` (an ID, a name or a generated title) |
| Enter on a running or suspended one | `goto SESSION\|PID` (SESSION as for `resume`) |
| `n`, `N`, Tab | `run [--window here\|new] …` |
| `+` | `new [--account EMAIL] NAME` (existing) |

`sessions --json` and `show --json` are interfaces (README, "For other
tools").

### Generated titles

The list shows a session with no name under the title Claude Code
generated (the transcript's `ai-title` record), and what the list shows
is what a person types (issue #24). So:

- **The kind of label is recorded.** `sessions.Session.LabelKind` is
  `set` (a `custom-title` or `agent-name` record, or the registry's
  `name`), `generated`, `prompt` or `none`. `sessions --json` has it as
  `label_kind`, a new key: `label` is unchanged. The text of `sessions`
  and the picker put `~ ` before a generated title, because such a title
  changes as the session goes on and may stop matching.
- **`resume NAME` and `goto NAME` try names first**, exactly as before:
  any session with that name, in a transcript or in the registry of a
  running session, and titles are not looked at (for `goto`, any
  running or suspended session with that name: a past session's name
  is nothing to go to, and does not keep a title from being tried). For `resume` that
  includes a running session that has no transcript yet (started with
  `--name`, nothing written): it is refused as running, and no other
  session is resumed by a title that starts with its name. A name left
  in the registry file of a process that is gone names nothing, so
  titles are tried. A UUID is never tried as a title.
- **Then titles** (`resume.Generated`, `resume.MatchTitle`): of the
  sessions listed under a generated title, those whose title is NAME,
  else those whose title starts with it. Case is ignored and each run of
  white space is one space. `goto` tries only the running and suspended
  sessions' titles, so a past session with a like title is not in the
  way, and reads only their transcripts for a title (`resume.Generated`
  is told which sessions to leave out before it reads one). The name
  lookup before it still reads the last 256 KiB of every transcript, as
  it always did.
- **The lookup sees what the list shows, no more and no less.** A title
  that is listed and cannot be typed, or a session that is found and not
  listed, is a bug. So the lookup is built from the list's own parts:
  - the transcripts are those of `resume.List`, which the list is made
    from: a file named by a session ID, in the profile whose directory
    really holds it (an `agent-….jsonl` is no session);
  - each is read with `resume.DescribeDeep`, as `sessions.Describe`
    reads it: the last 256 KiB, and the last 8 MiB when those name
    nothing;
  - a session is left out when the list shows it under a name: one in
    its transcript, or the one in the registry of a running session.
    The registry file of a process that is gone names nothing in the
    list, and hides no title here;
  - a title is compared as it is shown, and the two lists show it
    differently: the text of `sessions` is `term.Line` of it (the rule
    `printable` in `internal/cli` always had, moved so that the lookup
    calls the same function), the picker's cell `term.Clean` and then
    `term.Printable`. NAME may match either; for the cell, format
    characters (a zero-width space is drawn as nothing) are left out of
    both sides, so what is read off the screen and what is copied from
    it both match. NAME is put through the same two functions as the
    title, so the title as the transcript holds it, which is `label` in
    `sessions --json`, matches too.
- **The mark and the cut may be typed.** A title copied from a list
  has `~ ` before it, and one wider than the picker's cell ends there
  with `…`. When NAME matches no title as it is, it is tried without
  the mark, then without the `…`, then without both (`matchTitle` in
  `internal/cli`). As it is comes first, so a title that itself starts
  with `~ ` or ends with `…` is found by what the list shows after its
  mark. A name is never tried without them: names are listed without a
  mark, and matched whole.
- **More than one is refused** as a usage error (exit 2) that lists each
  match's ID, profile and title, each made one line of plain text
  (`printable`). Two exact matches are more than one.
- **The reserved profile.** A match only `~/.claude` holds is
  refused as by ID. The same session held by another profile too is
  resumed there. Another session in `~/.claude` with a matching title is a
  second match: it is listed, not passed over.

### Writing config.json

`chrome PROFILE CHROME` and the picker's `c` are the first things that
write `config.json`; `new`, the picker's "+ new" and `apply` (configs)
write it the same way, and so does `colour ACCOUNT` (below), which
replaces one entry of `accounts` and nothing else.
Most of its keys still have no command and are written by hand. The change keeps
every key and the order of the keys at every level, replaces only
`profiles.<p>.chromes` (the chosen Chrome first, the others the profile
may use after it), and is judged by what loading the new text gives (it
must load, with that Chrome first) before the file is replaced. The new
text is written beside the file and renamed over it; when `config.json`
is itself a symlink, over the file it leads to, so the symlink stays. A
key that is there twice in one object is refused (loading would use the
last, an edit would change the first), and a field spelt in another case
(`"Profiles"`, which loading accepts) is the key that is changed. The layout is
normalised (two-space indentation, a list of plain values on one line).
There is no lock: a write replaces the whole file with what it read a
moment before plus its one change. An edit saved by hand between the
read and the rename is lost, and an editor that had the file open and
saves its older text afterwards undoes the command's change; the README
tells the person editing to save before and reload after.

Every write also puts a note first in the file (issue #29): the key
`"_comment"`, with one fixed text (`config.ManagedComment`). The text
says that claude-profile writes the file, and rewrites its layout with
the comment first whenever a command changes a setting; that a setting
with a command is changed with the command; that the other keys are
edited by hand; and that the README says which are which. It names no
key and no command, so it stays true as commands are added, and it does
not say the file must not be edited: most keys have no command (the
first text said so, and a file that holds it gets the present text at
the next write). JSON has no comments, and `//` lines would stop
`jq` and other tools reading the file, so it is a key. A `_comment`
already in the file, in any place, with any text, in any case, is
replaced by that one first key; no other key moves. The exception is a
`_comment` there twice in the same spelling: that is a key there twice
in one object, refused as above with the file untouched, though loading
reads it (the last wins, as for any repeated key). Two spellings
(`"_COMMENT"` and `"_comment"`) are not that, and become the one key.
Loading accepts the
key at the top level only, requires a string and ignores its text, so a
config is the same with it and without it, and it is in no JSON output.
A binary older than the key rejects a file that has it; the owner
decided that needs no staging.

### Setting an account's colour

Issue #40. An account's colour was the last thing every new account needs
that only a hand edit could set (issue #28 gave every account without one
the same reserved grey, so "set a colour" became a step for each).

Owner decisions (8 December 2026): the command is `colour`, with `color`
accepted and not listed in help (the config key stays `color`); a colour
is given as **one value, or picked from a list**.

- `colour ACCOUNT VALUE`: VALUE is a hex value (six hex digits, the `#`
  optional because a shell takes an unquoted one for a comment) or an
  xterm-256 number, 16 to 255; one to three digits are a number. The
  other two of `light`, `dark` and `xterm` are made from it, and
  `--light`, `--dark`, `--xterm` replace any one.
- With no colour, where the picker could open (`pickerTerminal`, the one
  rule for both): a full-screen list. Elsewhere: a usage error that says
  to give a colour, `--show` or `--clear`.
- `--clear` removes the colour and leaves the account in `accounts`.

Decided in the building, not by the owner:

- **`--show`** prints the colour, since no value now means "choose";
  `--json` goes with it and prints the `account_details` entry of `list
  --json` (`{"email", "color", "color_name", "color_source"}`), so there
  is one shape.
- **Without VALUE, the flags edit.** `colour ACCOUNT --dark HEX` changes
  that one value of the colour the account has. For an account without a
  colour the rest is made from `--light`, else `--xterm`; `--dark` alone
  is refused, because a light value cannot be made back from a dark one
  by the rule below.
- **The nearest xterm colour** is the least CIELAB distance (CIE 1976
  ΔE\*ab; sRGB to linear light, to XYZ with a D65 white, to L\*a\*b\*)
  among indices 16 to 255, the lower index of two equally near. It needs
  thirty lines and no dependency, and unlike distance in RGB it does not
  call two dark colours far apart that look alike. ΔE2000 would be closer
  to what is seen still, at several times the code, for a choice among
  240 colours that the user sees a swatch of and can override. The 240
  values are all different, so each is its own nearest (tested for all).
  0 to 15 are never the answer: a terminal's theme sets them, and
  `config.json` refuses them.
- **Dark from light**: each sRGB channel moved 15% of the way to 255,
  rounded. The README's hand-made example (`#eb6834` light, `#f07a4a`
  dark) moves its channels 11% to 25% of the way; 15% gives `#ee7f52`.
  The hue stays, and the darker a channel the more it gains.
- **The reserved colour** is refused in each of the three values, given
  or made, as a usage error that names every value that is reserved (an
  xterm of 243 makes a light of `#767676`, so both are named). A hex
  value whose nearest xterm colour is 243 is refused with that said, and
  `--xterm N` as the way to keep the hex value. The writer
  (`config.SetAccountColour`) checks again, and the file is loaded before
  it replaces the old one, as for every write.
- **A light or dark that looks like the reserved grey** is refused too
  (review, 8 December 2026: `777777 --xterm 100` stored a grey that no
  one could tell from the reserved one, while the xterm value was already
  refused by nearness). "Looks like" is a CIELAB distance under
  `colour.ReservedNear`, 3: above 2, about the least difference that is
  seen and about where the greys beside `#767676` stop having 243 as
  their nearest xterm colour, and under 3.95, the distance of xterm 244's
  own `#808080` (242's `#6c6c6c` is at 4.01). 244 and 242 are allowed
  indices, so the light values they make must be; a threshold of 5 would
  have refused both. The dark value is made, not given, and three
  indices make one inside the threshold (59, 240, 241; and `5e5e5e` makes
  `#767676` itself): those are refused with `--dark HEX` offered as the
  way to keep the rest. Both the command and `config.SetAccountColour`
  apply the rule (`Colour.CheckNotNearReserved`). `config.Load` does not:
  a file that loads today would stop loading, and every command with it,
  over two values that are only hard to tell apart.
- **The email printed** (by `--show`, `--show --json` and every message)
  is the one `list --json` has for the account: a profile's spelling
  before the `accounts` entry's. The file keeps the entry's own spelling.
- **`--`** ends the flags for good: what follows is ACCOUNT and VALUE
  only, though the flags may otherwise come anywhere. VALUE is trimmed as
  ACCOUNT is, and an empty one is not a colour (it does not open the
  list).
- **The reminder** after a change says where the colour shows and when:
  the picker and `list` at once, the status line within half a minute
  (its script caches `list --json` for 30 seconds), a Chrome at its next
  start, with the launcher's own caveat that other sessions may be using
  the one to be stopped.
- **An account that is in no profile and not in `accounts`** is allowed:
  `accounts` exists to show accounts that have no profile. The command
  says that it was added. An ACCOUNT that is not an email address is
  refused (the rule `new --account` has), and one that is a profile's
  name is told the account to give.
- **A colour another account has** is allowed, with a warning naming the
  account and the value they share (`xterm`, `light` or `dark`); the list
  does not offer it.
- **The list's colours** (`colour.Palette`, the one place they are
  defined: twelve xterm numbers, their values made as `colour ACCOUNT N`
  makes them) were picked from the colour cube by taking, one at a time,
  the colour farthest from those already taken, among those with a
  contrast of at least 3:1 with black and with white and at least 30 from
  the reserved grey. They are at least 35 apart. All of that is of their
  light values, the xterm colours' own, which is what they were picked
  by. The dark values, made from those, are at least 35 apart too and at
  least 28 from the grey (tan's is 28.7, under the 30 of the light
  values), and have a contrast of at least 3:1 with black. The tests hold
  both to their floors. When other accounts have all twelve the command
  says so and exits 1.
- **The list is its own model**, `tui.Colours`, beside the profile
  picker's `Model`, with its own action (`ActColour`), drawn by the same
  loop (`RunScreen`, which `Run`, `RunColours` and the monitor call), so
  it has the picker's care of the terminal and of signals. `Update` keeps
  the cursor on the screen, on a key and on a resize; `View` changes
  nothing. Every cell has a fixed width.
  Leaving it (`q`, Esc, Ctrl-C, or the terminal going away) changes
  nothing, prints nothing and exits 1, as leaving the picker does. With
  `NO_COLOR` it has no swatches and says so on its second line. The
  swatch is the terminal's own colour of that number (`48;5;N`), which
  every terminal the picker runs on shows; the command's printed swatches
  of the two hex values need `COLORTERM` to say truecolor.
- **`--clear`** makes the entry the bare email again: an entry holds only
  `email` and `color` (any other key is refused on loading), so nothing
  is lost.
- **Not built: the same action in the profile picker.** The issue says
  the picker "could offer" it. The picker's rows that can be selected are
  profiles, configs and "+ new", not accounts, and the action would be a
  further mode of `Model` with its own pane; it is left until someone
  wants it. `colour ACCOUNT` at a terminal is the list.

Owner decisions (15 and 16 December 2026):

- **VALUE may be a name**: one of the fifteen colours of Chrome's theme
  picker (`colour.Named`, in the picker's order), which gives all three
  values. A name is read in any case, with or without its dash, and a
  two-word name by its first word alone.
- **`--next`** sets the first named colour of which no other account has
  a value. Each named colour has a flag that says whether `--next` gives
  it: five that look too much like another in a terminal are given only
  by name.
- **`--show` names the colour**: a `name` line before the values, and
  `color_name` in the JSON, when the colour is a named one in all three
  values; otherwise no line and `""`.
- **ACCOUNT is optional for `--show`**: without it, every account's
  colour, in the order of `list --json`'s `accounts`; with `--json`, a
  list of the entries. Every other flag needs its ACCOUNT.

Decided in the building of those, not by the owner:

- The names are not the colours of the list `colour ACCOUNT` shows, which
  is unchanged and uses some of the same names for other values.
- `colour` with no argument at all shows every account, as `colour
  --show` does; it was a usage error.
- Setting or clearing a colour prints what it did before, without the
  name.

### migrate's picker

`claude-profile migrate` with no session named chooses what the command
line did not give in a second model of this package, `tui.Migrate`,
decided by the owner on 7 December 2026 ("the numbered questions should no
longer exist, it should use the proper tui or require items provided on
the command line if not running in a terminal"). What it asks and why is
in `2026-12-05-session-migrate-design.md`, "Picking". What it shares with
the picker:

- **One loop.** `Run`, `RunScreen` (the monitor's, and `RunColours`'s)
  and `RunMigrate` all call `runScreen`, which shows any `Screen` (`Update` and `View`). Raw
  mode, the alternate screen, the signals and the hang-up are the same
  code, and so is leaving nothing reading the terminal. `RunMigrate`
  passes the bracketed-paste switches as the `enter` and `leave` strings
  the monitor passes its focus-report switches in, and one more argument,
  `guard`, which is all that differs below: `guardAll` for `RunMigrate`,
  `guardAsk` for `RunScreen` (`guardNone`, no care at all, is no
  screen's now).
- **Not the same for keys that arrive together.** The profile picker
  applies every key of one read, and takes what was typed before it came
  up: Enter, Enter repeats the last choice, also typed ahead. Nothing it
  does takes anything away (it starts or resumes a session, goes to a
  window, opens settings, sets a profile's default Chrome, makes a
  profile), so it is left so. `migrate`'s picker ends in a move, and a
  question of it is answered only by keys typed after it was drawn:
  `Migrate.Update` returns `ActAsk` when the question changes, and
  `runScreen`, guarded, then takes no more of that read, draws, and
  has the reading goroutine discard what it holds and what the terminal
  holds unread (`term.FlushInput`) before a key is read again. The
  request reaches the reader through a pipe it waits on beside the
  terminal; only a guarded loop makes that pipe. `RunMigrate`'s
  `guardAll` also treats its first question so (what was typed before
  the picker came up is discarded) and discards the terminal's unread
  input once more as it leaves. The profile picker and the monitor ask
  questions too (a session action's, such as a move's), and `RunScreen`'s
  `guardAsk` does the same at each of them, and only then: with no
  question, nothing typed is ever discarded, at the start, between
  screens or on leaving (`TestRunScreenDiscardsOnlyAtAQuestion`,
  `TestRunLeavesTheProfilePickersInputAlone`,
  `TestRunProfilePickerLeavesWhatItDidNotReadOnTheTerminal`). Both ask
  for bracketed paste, and `term.Decoder` gives what is pasted as
  characters marked `Paste`, which `Migrate`, the profile picker and the
  monitor take for no key outside a text input. The rule and what it
  leaves open are in the migrate design, "Picking".
- **Actions in the background.** A session action chosen in the
  profile picker or the monitor (suspend, resume of a suspended
  session, restart, limits, move: `Action.Background`) keeps the screen
  (`Keeps`); the `stay` function runs it in a goroutine
  (`internal/cli/background.go`), which sends `MsgDone` with its one
  line when it ends. The screen shows that line on its footer and
  returns `ActRefresh` (`Quiet`: no "Reloaded." over it). Only one runs
  at a time: a second chosen before the first's `MsgDone` is refused
  with `busy: <action> on <session>`, not queued
  (`TestOneActionAtATime`). A resume of a past session in the picker is
  not one of them: it ends the picker and starts Claude, as before.
- **The same rule for the screen.** `View` is exactly H lines of exactly W
  columns; every cell has a fixed width; a value not yet known is a dim
  `·`; nothing drawn moves when a label arrives (`MsgDescribed`, the same
  message); names and paths go through `term.Printable`. Under 72×14 it
  says so and only `q`, Esc and Ctrl-C do anything.
- **The same keys where they mean the same**: arrows and `j`/`k`, PgUp,
  PgDn, Home, End, Enter, `/` to filter the sessions (typed with the
  same line editor, in which `←` edits), `←`/`h` back, `q`
  and Ctrl-C to leave. Esc differs: here it leaves (after clearing a
  filter), because the screen is one question, not two panes. And at the
  go-ahead `j` and `k` do nothing, and there is no `y`: yes is Enter on
  `Yes`, reached with a key that is not a character.
- **The same end.** Leaving returns `ActQuit`, and the command prints
  nothing and exits 1. Choosing everything returns `ActMigrate`, and
  `Migrate.Chosen` says what was chosen.

It is a model of its own and not a mode of `Model` because it shares none
of `Model`'s state: no panes, no snapshot of running sessions, no
actions, no remembered choice. A migration from inside the profile picker
(a key on a session's row) is not built.

### Code

- `internal/term`: raw mode, window size, key decoding, column widths.
- `internal/tmux`: the panes of every server; the commands to open a
  window and to go to one.
- `internal/sessions`: running, suspended and past sessions.
- `internal/inventory`: a profile's plugins, skills, MCP servers,
  marketplaces and remote-control setting.
  A plugin that `settings.json` sets to a list of strings is off, drawn
  and counted so, with the list beside it and no note: Claude Code's
  settings schema takes a boolean or a list of strings there, and says of
  it (2.1.337) "Only true turns on a marketplace plugin: a list of
  versions is accepted but leaves it off". One set to anything else that
  is neither `true` nor `false` is drawn as `?` with that value, and
  counted neither on nor off (in `show --json` its state stays
  `disabled`, with a note: the states are an interface). A
  `settings.json` that is a link to a file
  that is not there is drawn with where it leads, as `missing`.
- `internal/tui`: the picker. `Model` is pure (`Update`, `View`); `Run`
  connects it to a terminal and leaves nothing reading the terminal when
  it returns. `Migrate` and `RunMigrate` are the same for `migrate`'s
  picker.
- `internal/cli/picker.go` loads the data in the background and turns the
  picker's action into a launch; `internal/cli/sessions.go` holds the
  commands.
- `internal/config/edit.go`: the order-keeping edit of `config.json`.
- `internal/colour` (`derive.go`): a whole colour from one value, the
  distance between two colours, and the list's palette;
  `internal/tui/colours.go`: the list; `internal/cli/colour.go`: the
  command.

## Piece 2: a new profile gets the usual settings (built)

Designed in `2026-12-07-profile-configs-design.md`: a new profile is made
from a config (what `~/.claude` has, a clean one, or one written in
`config.json`), `doctor` checks each profile against its config, and
`apply` brings one back. "+ new profile" asks for the config after the
name, with the cursor on the config named after the profile when there
is one, else on the one named after the account it is made under (issue
#68; the owner, 8 December 2026, asked whether the account's config is
the fallback: "Yes, account's config is the fallback"), else on
the built-in `default`.

## Piece 3: `claude-profile monitor`

Every running session with what it uses, and every suspended one, on a screen that is read again
every 5 seconds while it is looked at and every 15 minutes while it is
not; `--once` and `--json` print one reading. It reads, and changes only
its own columns file and, in tmux, its window's name.

### Decided with the owner (7 December 2026)

- **Looked at means the terminal has the focus**, and nothing else: the
  monitor asks the terminal to report it (`ESC [ ? 1004 h`) and takes
  `ESC [ I` and `ESC [ O`. It does not ask tmux which window is current.
  It starts as looked at, so a terminal that never reports (or a tmux
  without `focus-events`) is read every 5 seconds: the failure is too
  many readings, never a stale screen that says it is fresh. Getting the
  focus back reads at once.
- **The 15 minutes are only so the screen is not stale** when it is next
  looked at. Nothing is stored; there is no history. A CPU rate is the
  difference between two readings held in memory.
- **A session with no scope of its own is shown**, with its processes
  added up from `/proc` and a memory limit of `-`. That is every session of
  `~/.claude` (Claude Desktop's) and any started as plain `claude`.
- **Grouped by account, then profile**, as the picker and `list` are.
  Since issue #68 (the owner, 8 December 2026: "Top, own heading", and
  for an account's default profile "First, marked, always shown"),
  `~/.claude` is first, under the heading "Claude Desktop
  (~/.claude)", with its account in its row's name ("default
  (me@example.com, no slice, 1 running)"), and not under its account;
  an account's default profile is first in its account, marked `⌂`. The
  monitor lists only what runs, so a default profile that is not there yet
  has no row, and the heading of an empty section is left out.
  `monitor.Slice.Reserved` says which profile is `~/.claude`; it is
  not in the JSON (`json:"-"`): `monitor --json` keeps its keys, and
  `list --json` says which profile is reserved.

### Decided with the owner (8 December 2026)

- **More per session:** the Claude Code version, marked when it is not
  the one installed; remote control as one character in colour (on,
  failed, none), failed meaning the account's `.claude.json` records
  remote control's login as failed (`bridgeOauthDead…`) until a time
  still to come, since whether a connection is up cannot be read
  locally; the Chrome it may drive, from claude-chrome's grant, marked
  when selected; and a row for each Chrome `config.json` names that runs
  or that a session may drive, with its usage.
- **`WHERE` is the tmux session and `index:name`**, and sits on the left
  with the mark and the name, which never scroll.
- **A cursor row** that the arrow and page keys move, so that they do
  something on a terminal tall enough for every row; it is where Enter opens a session's menu: the same `Menu` as the picker's, drawn over the table under the row (above it when it does not fit), at most the screen's width, entries cut with `…`. `w` goes to the window and the monitor stays (the loop's `Action.Keeps`); a failure is the footer note. A reading that no longer has the menu's session closes it with a note, and nothing is done on another row.
- **The picker's keys.** `?` opens a help screen over the table (the picker's `helpLines`, one source for the key and symbol lines), `o` the columns, Ctrl-R reads again, `q` and Esc quit. `r` means resume, not "read again": on a suspended session it notes `Resume needs claude-suspend.`, elsewhere `Read again: Ctrl-R.`; `s` and `c` note `Columns: o.`. A note shows on the footer line until the next key.
- **`←` `→` scroll the other columns** one at a time instead of the
  narrower terminal dropping them, and **a settings list (`o`)** orders,
  shows and hides them, kept in the state directory.
- **The terminal's title** has the figures, and the tmux window is
  named `claude monitor`, whatever its name was (at first only when tmux
  named it itself; the owner has `automatic-rename` off, so it never
  was), and given its name back on leaving.
- One column of space on the left; no task limit (the threads alone);
  `waiting` in yellow.
- **The rows are a tree** (8 December 2026, later): a blank line above
  each account; profiles indented under it, a row for each tmux session
  under a profile and its sessions under that (`WHERE` is then only the
  window's `index:name`), the sessions in no tmux pane last under `(no
  tmux)`; window names whole.
- **Suspended sessions are shown**, in dark grey (SGR 90: the faint of
  an idle running session looks the same in many terminals), with the
  state `suspended`:
  the ones a `claude-resume` placeholder holds in a tmux pane, under
  their profile after its running ones, counted in the profile's row and
  the title apart from the running ones.

### Approaches

- *Where the numbers come from.* (a) The scope's cgroup files: exact,
  includes children that have exited, has a peak, and is what the limits
  are enforced on. (b) `/proc` for the process tree: works for any
  session, but loses exited children and has no peak. Chosen: (a) where
  the session has a scope to itself, (b) otherwise, with `usage_from`
  saying which.
- *Limits.* From `config.json`, or from the cgroup's own files. Chosen:
  the cgroup's, which are what is in force (a slice file not yet
  reloaded, or a scope started under older limits, differs from the
  config).
- *The screen.* A second model in `internal/tui` on the picker's
  terminal loop (`RunScreen`), or a mode of the picker. Chosen: its own
  model; the loop (raw mode, signals, restore on panic) is shared.

### How it is built

- `internal/monitor` makes a `Snapshot` from the running and the
  suspended sessions (`sessions.Scan`: the panes are listed once for
  both), a `/proc` root and a cgroup root. A suspended session has a
  transcript (the profile is the one whose directory has it, as `Scan`
  finds it; one in no profile is left out) but no process: its usage is
  none (`usage_from` `""`), and its transcript is read and forgotten as a
  running one's is. `Monitor` keeps,
  between readings, each cgroup's (or process tree's) CPU time for the
  rate, and how far each transcript has been read.
- **Scope.** A session's cgroup is `/proc/<pid>/cgroup`. It is `limited`
  when that is a `.scope` under `claude.slice`. Two sessions in one scope
  (one started inside the other, which `launch.WantScope` does not give a
  new scope) are each their own process tree, the other's left out, under
  the scope's limits, with `scope_shared_with` saying so. A Claude run
  through `claude -p` or the Agent SDK (entrypoint `sdk-…`) in a session's
  scope is the session's helper: the scope stays the session's own and its
  numbers the scope's (`usage_from` `scope`, with `scope_shared_with` 1),
  and the title's figures leave the helper's row out. Where the session is
  itself `sdk-…`, nothing tells the two apart, and they share the scope. The
  entrypoint can be inherited: an interactive Claude started with
  `CLAUDE_CODE_ENTRYPOINT=sdk-…` in its environment is taken for a helper.
- **Slice.** `user.slice/user-<uid>.slice/user@<uid>.service/claude.slice/
  claude-<profile>.slice`, the same path `doctor` reads under.
- **Transcripts.** Tokens are `message.usage` of `assistant` records,
  counted once for each `message.id` (the usage is repeated on every
  record of a message; the last stands). `context` is the last request's
  input and cached input. Records are found by two byte marks before any
  JSON is parsed, since nearly all of a transcript is tool results; the
  file is read in place a megabyte at a time, eight files at once, and
  only what was added since the last reading. A file that got shorter is
  read again; a last line with no newline waits. 45 sessions holding
  1.5 GiB took 4 s the first time and 0.1 s after, on the owner's machine.
- **Sub-agents** are `<transcript>/subagents/agent-*.jsonl`: how many,
  how many were written in the last 30 seconds, and their output tokens.
- **The first screen** is a reading without transcripts, which takes a
  quarter of a second; the full one replaces it, and a quick one never
  replaces a full one.
- **The table** (`monitor.Rows`) is rows of cells by column ID
  (`monitor.Columns`); `Row.Line` lays one out in a `View` (the width,
  the columns shown in their order, and how far it is scrolled): the
  frozen part (a space, the row's indent, the mark, `WHERE` and the
  name) and then the whole columns that fit from `Left`, each cell at
  its column's width. `WHERE` is as wide as the widest window's
  (`WhereWidth`, at least 8, given in `View.Where`), less only what a
  terminal too narrow for it cannot give: its width changes only when the
  windows do. When every column fits and nothing is scrolled, the name
  has what is over; otherwise it has 28 columns, less on a narrow
  terminal, with room always left for the widest column (45 columns at
  the least). A blank row is one the cursor steps over, in the way it was
  moving.
  Each piece carries an SGR code where the cell says something (waiting,
  an outdated version, remote control, a selected Chrome, memory near
  its limit); `internal/tui.Monitor` adds the row's own and the cursor's
  reverse, and draws again on every change of size, with the cursor's
  row kept on the screen. The cursor's row drops the row's faint and
  dark grey: reversed, they would leave the text nearly the colour of
  the bar.
- **Versions, remote control and Chromes.** The installed version (see
  "Out of date") is asked for by `internal/cli` at most once a minute.
  `VERSION` is `<version>*` (yellow) for another version, `<version>!`
  (bold red) for a deleted file. The title line has `N outdated:
  /restart` while there are some, as its first part, so it is the first
  to go on a narrow line and moves nothing when it comes or goes;
  `--once` ends with `Snapshot.RestartNote`, and `doctor` has a note for
  each.
  Remote control's failure is read from the profile's `.claude.json`
  (`profile.GlobalJSON`), parsed again only when its size or time
  changes: it is half a megabyte. Grants are `state.Paths.LoadGrant`,
  read only. Chromes are `config.json`'s, found running with
  `chromeproc.Browsers`, their numbers their scope's when every process
  in it is the Chrome's (`onlyTree`), else their process tree's; two
  names for one user-data-dir are one Chrome, counted under the first.
- **The cursor** is kept by the row's `Key` (a session's ID, a
  profile's or a Chrome's name) from one reading to the next, and by its
  place when that row has gone.
- **Columns kept** are `{"columns", "hidden"}` in
  `$XDG_STATE_HOME/claude-profile/monitor.json`, written whole and
  renamed into place when the settings change them; a column it does not
  name comes after the others, and one it names that does not exist is
  ignored, so another version's file is read.
- **The terminal's title** is written by the loop (`RunScreen`) for a
  screen that has a `Title()`, when it changes, between `ESC [ 22 ; 0 t`
  and `ESC [ 23 ; 0 t`, which keep and give back the one before. **The
  tmux window** is renamed whatever its name, and on leaving, only when
  it still has the monitor's name, given back its old name when
  `#{automatic-rename}` was off (rename-window turns it off on the
  window) and its own `automatic-rename` as it was (unset, or set).
- **The timer** is in `internal/cli/monitor.go`: it looks at the wait
  again every second, so losing the focus lengthens it and getting it
  back (or `r`) ends it.

### Found by review

- The slices were read after the transcripts, and their rates were
  worked out against the time before: wrong by the seconds a first
  reading takes. Everything a rate comes from is now read first, and
  `--once`/`--json` make their first reading without transcripts, so the
  rates are over `--sample`.
- A session running in two terminals gave one transcript to two readers
  at once (a crash). Paths are read once each.
- `--once` wrapped on a terminal narrower than 120 columns.
- Sizes of 1000 to 1023 of a unit, large task limits and large counts
  were cut by their cells. The unit now goes up before a fifth character.
- Quitting waited for a reading in hand. It does not.

### Not built

- No history, and so no view of usage over hours.
- Suspended sessions are not listed: they use nothing.
- Nothing can be done to a session from the monitor (go to it, stop it),
  though the cursor is where it would be done.
- Whether a remote-control connection is up now: only a failed login is
  recorded locally.
- A Chrome that `config.json` does not name (one started by hand) has no
  row.
- CPU limits (`CPUQuota`) are in the JSON but not in the table.

## claude-fleet-status

The owner's Python tool of May 2026 reads the same registry over SSH, for
one config directory per host, and has no resource data. `sessions --json`
is shaped so that `ssh <host> claude-profile sessions --json` can replace
its probe on hosts that have claude-profile. Its history (SQLite), HTML
report, summaries and manual marks are not replaced. Whether a fleet view
is wanted is undecided; a note in that repository's README says so.

## Testing

- `internal/tui`: key sequences against the model; every line's width at
  several sizes and in every mode; fixed text does not move as each kind
  of data arrives; colours on and off. The same for `Migrate`: every step,
  every way of leaving, and every line's width at every width from 70 to
  190 columns with wide and combining characters; that no text and no
  paste says yes; and, through `RunMigrate` on a pseudo-terminal, that
  keys typed before a question is drawn do not answer it.
- `internal/sessions`, `tmux`, `inventory`, `config`: fixture trees and a
  fake `/proc`.
- `internal/cli`: each command through `Deps`, with a fake `tmux` and
  `claude`. A launch that chooses in the picker is run through the real
  picker on a pseudo-terminal, with keys typed on its other side
  (`pickerRun`); the launches where it cannot open, each reason apart,
  are checked for the usage error and for a terminal left untouched.
  `migrate` is tested the same two ways, with each answer typed once its
  question is drawn and open for input (`pickerSteps`), and with answers
  typed all at once, which must move nothing. Waiting for a question
  (`asked`, here and in `internal/tui`) fails at once when the picker
  opens another screen for input or leaves, and after 3 s in which the
  terminal was sent nothing when it does neither; the failure prints the
  last frame. So a loop that lets typed-ahead keys through fails in
  seconds and says where the picker went, and a slow machine that is
  still drawing is not failed.
- By hand, and by independent testers, in a private tmux server with a
  fake home and a fake `claude`. Two such testers found, among smaller
  things: unreadable session rows at 80 columns, a refused profile name
  ending the picker, keys acting on the too-small screen, tmux panes
  lost without a UTF-8 locale, and a registry entry with no transcript
  resumable by name. Each has a test now.

# claude-profile migrate: move or fork a session between profiles

Date: 5 December 2026. Checked against Claude Code 2.1.337 (the owner also
against 2.1.346: see The owner).

## Intent

A session belongs to the profile (config directory) it was started in, and so
to that profile's account. `claude-profile migrate` carries a session to
another profile so it can be resumed there with its history and state: either
moved outright, or forked so both profiles have their own copy.

## Command

```
claude-profile migrate [--move | --copy] [--to PROFILE] [--from PROFILE]
                       [--allow-limited-retention] [--dry-run] [--json] [SESSION-UUID|SESSION-NAME]
claude-profile move [--to PROFILE] [--from PROFILE] [--allow-limited-retention] [--dry-run] [--json] [SESSION-UUID|SESSION-NAME]
claude-profile copy [--to PROFILE] [--from PROFILE] [--allow-limited-retention] [--dry-run] [--json] [SESSION-UUID|SESSION-NAME]
```

- `move` is `migrate --move` and `copy` is `migrate --copy` (the owner's
  decision, 23 December 2026): the same code, with the mode given by the
  name. They take neither `--move` nor `--copy` (an unknown flag, exit 2),
  and their usage errors, and the command line one suggests when the
  picker cannot open, name them rather than `migrate`. With no session
  named, the picker opens with the mode already answered.

- With a session named, exactly one of `--move` and `--copy` and `--to` are
  required. There is no default, so the mode that deletes is never chosen by
  omission.
- With no session named, everything not given by a flag is chosen in a
  full-screen picker, or, where that cannot open, the command is a usage
  error that says what to give (see Picking).
- `~/.claude` (the profile `default`) is reserved for Claude Desktop:
  `--to default` is refused and the picker does not offer it as a
  destination. `--from default` works in both modes; a move out is the
  one change this tool makes there (the owner's decision, 7 December 2026, issue #41). A destination whose
  `projects`, other copied-into directory or `history.jsonl` is a link
  into `~/.claude` is refused, as one that links into the source is.
- The session is found the way `which` and `--resume` find it. `--from` is
  needed only when more than one profile (or more than one session) matches.
- `--dry-run` prints what would be transferred and changes nothing.

## Goals

- After `--move`, the session exists only in the destination, under the same
  session ID, and `claude-profile run -- --resume <id>` picks the destination.
- After `--copy`, the source is untouched and the destination holds a fork
  with a new session ID.
- History and state travel: the transcript, subagent transcripts, persisted
  tool results, session memory, rewind checkpoints, todos, uploads, the
  session's name, mode and permission mode, and its prompt history.
- In a profile on another account the session resumes without Claude Code's
  "This session belongs to another account" (the owner, 13 December 2026,
  issue #104).
- File modes and modification times are kept, so `claude --resume` lists the
  session where it was in the order.

## Non-goals

- Migrating a running session from the command line. It is refused in both
  modes: its transcript is still being written. The picker's and the
  monitor's move (`m`, the session-actions design) moves a running session
  through a suspend instead: go-tmux-saver's `claude-suspend` ends its
  Claude and leaves the `claude-resume` placeholder in its pane, the session
  is moved once it is found no longer running (at most 30 s), and Enter to
  the placeholder resumes it, through `claude-profile run -- --resume`, in
  its new profile. The command does not suspend.
- Moving anything that belongs to the project rather than the session
  (`projects/<project>/memory`, `.claude.json` project entries, settings).
- Credentials, plugins, MCP configuration. The destination profile uses its
  own.
- Rewriting paths recorded inside the transcript (see Limits).

## Anti-goals

- Losing a session. Nothing is deleted until everything has been copied, and
  nothing at the destination is ever overwritten.
- Altering what Claude Code signed or wrote beyond the session ID fields a
  fork needs. (The new owner is a record added, not one altered.)
- Lifting an organisation's rule on its conversations.

## What a session is on disk

Relative to the profile directory, for session `<id>` whose transcript is in
project directory `<project>`:

| Path | What |
|---|---|
| `projects/<project>/<id>.jsonl` | the transcript: messages, name, mode, owner, worktree state |
| `projects/<project>/<id>/` | `subagents/`, `tool-results/`, `session-memory/`, `workflows/`, `custom-title.json` |
| `projects/<project>/agent-*.jsonl` | subagent transcripts of older Claude Code versions; those whose first record names `<id>` |
| `file-history/<id>/` | rewind checkpoints |
| `session-env/<id>/`, `uploads/<id>/`, `tasks/<id>/` | per-session state |
| `todos/<id>-agent-*.json` | todo lists |
| `debug/<id>.txt` | debug log |
| `security_warnings_state_<id>.json` | plugin state |
| `history.jsonl` | prompt history; the lines whose `sessionId` is `<id>` |

`sessions/<pid>.json` is the registry of running sessions. It is read to
refuse a running session and never copied.

## Approaches

1. **Copy everything, then delete the source for a move (chosen).** One code
   path for both modes. A failure part-way removes what was created and
   leaves the source whole. Works across filesystems.
2. **Rename for a move.** Faster for large sessions, but a failure part-way
   leaves the session split across two profiles, and it needs a copy fallback
   across filesystems anyway.
3. **Drive Claude Code itself** (`--resume --fork-session` with
   `CLAUDE_CONFIG_DIR` switched). Claude Code only reads sessions from its own
   config directory, so the files have to be carried over first regardless.

For the fork's identity:

1. **New session ID (chosen).** The two sessions never collide: in
   `--resume` lookup, in `which`, and in `claude-chrome`'s grants, which are
   keyed by session ID outside any profile.
2. **Same ID in both profiles.** No rewriting, but every later lookup by ID is
   ambiguous and a Chrome granted to one copy is granted to the other
   account's copy.

## Design

- `internal/migrate` plans and applies; `internal/cli/migrate.go` is the
  command.
- **Plan.** List the paths above that exist (by reading directories, not
  with glob patterns: a profile's path may hold `[`, `*` or `?`). Refuse if
  any destination path exists, or if the destination profile already has a
  transcript with the target ID in any project. Refuse too if the existing
  part of a destination path resolves, through symlinks, into the source
  profile: a fork would land beside its original. A link to anywhere else
  (another disk) is followed.
- **Running check.** A `sessions/*.json` entry naming the session, whose
  `pid` is alive in `/proc` with the same start time as the entry's
  `procStart`, means running. Every profile's registry is read, since a
  Claude of one profile can have another's transcript open through a
  symlink. The check errs towards running, because the mistake the other
  way deletes what a running Claude is writing: an entry whose fields have
  another type, or that is not JSON, counts for every session ID in it
  while its process (named by the file if need be) is alive, and so does a
  start time that cannot be read from `/proc`.
- **Apply.** Copy each path (files created exclusively, symlinks recreated,
  modes set explicitly so the umask does not narrow them, mtimes kept), then
  append the prompt-history lines to the destination's `history.jsonl` in
  one write, starting a new line if the file does not end one. Every path
  created is recorded, and a failure removes those and nothing else: a path
  that something else created meanwhile is not Apply's to remove.
- **Fork rewriting.** The top-level name of each path gets the new ID. In
  `.jsonl` and `.json` files, a `"sessionId"` or `"session_id"` key whose
  value is `"<old>"` gets the new ID, however the JSON is spaced. With their
  unescaped quotes these only occur as JSON structure, never inside a
  string, so message text and signed thinking blocks are unchanged and key
  order is kept. Not rewritten: `tool-results/` (tool output), and
  `uploads/` and `file-history/` (the user's own files).
- **Move.** After a successful apply and verification, check again that the
  session is not running and that no source file has changed since it was
  compared (size, mtime, and the set of files); then remove the source
  paths, and the project directory if that emptied it. The source's
  `history.jsonl` lines stay: other sessions append to that file, and
  rewriting it would race with them. A move does not add lines the
  destination already has, so a session moved back does not duplicate them.
- **Undo.** If verification fails, or a move's second check does, the
  recorded paths are removed from the destination again, so the session is
  never in two profiles under one ID. The appended history lines stay. A
  created file whose size or mtime is no longer what Apply left is not
  removed (something has written to it: a Claude that resumed the session
  there), and the error names it. `RemoveSource` refuses after a Verify
  that failed.
- **Same directory.** A destination directory that is the source's own
  (both profiles linking a project directory to one shared place) is
  refused, as a link into the source profile is.
- **One core.** `applyMigration` (`internal/cli/migrate.go`) is the work
  after the plan: Apply, Verify, for a move the second check and
  `RemoveSource`, with the undo. The command and the screens' move
  (`moveSession`, `internal/cli/actions.go`) both call it. Its error says
  what is true: nothing moved, the source untouched but a copy left at the
  destination (`Undo` failed), or the session in the destination with part
  of it left in the source.
- **The login check** gives `claude auth status` 15 seconds; no answer is
  treated as no information.
- **Warnings.** The destination profile is not logged in: it names no
  account in `.claude.json`, or `claude auth status` run in it says
  `"loggedIn": false` (an expired login leaves the account's name behind, so
  Claude Code is asked; when it gives no answer the name is trusted). Or the
  transcript's
  `session-owner` record is `restricted` (an organisation with limited
  retention), which Claude Code refuses to resume on another organisation's
  sign-in; its owner is then not changed.

## The owner

Asked for on 13 December 2026 (issue #104): "migrate should either (a) fix
the session account information or (b) set what ever is needed so claude
fixes the session account automatically itself."

**How Claude Code decides**, read from the JavaScript in the 2.1.337
release, the last one found to carry it as text. 2.1.346 is compiled: what
is said of it below rests on its strings, and on the 0.3.346 Agent SDK,
whose source reads the same records the same way.

- A transcript holds `session-owner` records: `accountUuid`,
  `organizationUuid`, sometimes `via` (`login` or `console`) and
  `restricted` (a list; `ldr` is the one reason known). Claude Code writes
  the current one again each time it repeats the session's metadata. Nothing
  in it is signed, and none is checked with the server.
- On resume the last record for the session's ID counts, and it is compared
  with the login: the account and the organisation both have to be the
  same, to the letter. The login is the account of the stored token when
  that names its organisation, else `oauthAccount` in `.claude.json`, which
  Claude Code makes agree with the token.
- A transcript with no owner is not asked about: it gets the login as its
  owner.
- The first `restricted` record, whatever ID it names, outweighs a later
  one for another organisation.
- On a login whose organisation has limited retention, Claude Code adds
  `restricted` to the owner of a session that login owns, as it goes on with
  it (`T4a`, `A4a`): see Limited retention.
- The dialog's copy makes a fork that starts with a `session-owner` record
  of the login, without the old ones, and where there is nothing yet to fork
  it appends that record to the transcript there is. Then it sets the
  session's owner, which appends it again.
- `bridge-session` (Remote Control) records have an owner of their own,
  compared only when the link is taken up again. Another account's is
  dropped there (`restored_owner_mismatch`): Claude Code makes a new link
  and records that the earlier history is not to be sent.

**What Claude Code offers to make it do this itself**, and why none is
used:

- `--allow-account-switch` is for `--print` only.
- `CLAUDE_CODE_DISABLE_ACCOUNT_DIALOG=1` turns the question off for every
  session started with it, those no one migrated included, and leaves the
  session with its old owner.
- The dialog's "don't ask again" is `approvedAccountMoves` in `.claude.json`:
  it is for every session between the two accounts, leaves the owner too, and
  that file is written by every running Claude.

**So** the destination's copy gets one `session-owner` record more, at its
end: the destination's `oauthAccount` UUIDs and the session's ID there. The
records before it stay. They are the session's history, and Claude Code
reads them when it decides what Remote Control may upload. The record has
no `via`: how the account signed in is not in `.claude.json`, a wrong one
would bring the question back, and Claude Code adds it when it finds the
owner without.

| State (`owner` in the JSON) | When | What is done |
|---|---|---|
| `changed` | the owner is another account or organisation than the destination's | the record is added |
| `same` | it is the destination's | nothing |
| `none` | the transcript names no owner | nothing: Claude Code asks nothing |
| `unknown` | the destination's `.claude.json` names no `accountUuid` | nothing, and it is said |
| `restricted` | some record is restricted, and the owner is not the destination's | nothing, the warning, and it is said |

- `restricted` is read more widely than Claude Code reads it: a reason it
  does not know, or a value of another type, counts.
- A record that cannot be read whole counts when it is restricted: one with
  no account, with its type written with an escape, after NULs or a byte
  order mark, or not whole JSON. Each leaves the owner alone.
- A transcript that is a symlink is copied as one, so no record can be added:
  a change of owner is refused, before anything is copied.
- What else Claude Code keeps about the organisation is in records of other
  types: `credential_org` (its policy that its conversations are used only
  there, compared apart from the owner), `hybrid-organization` and
  `history-suppression`. They travel as they are, so they hold at the
  destination.
- The command and the screens' move say it in one line from the same place
  (`ownerLine`).
- Not shown by any test here: that the dialog stays away in a real Claude
  Code. `make test-migrate-live` resumes with `-p`, which shows no dialog;
  between two accounts it does show that 2.1.341 and later, where `-p` can
  refuse another account's session, do not.

## Limited retention

Asked for on 13 December 2026: "Make migrate refuse migration into a limited
retention account without an extra override flag." A session put there and
resumed is marked `restricted`, and can then be resumed nowhere else.

**Where it is written down**, from the same JavaScript (2.1.337; the strings
of 2.1.346 have the same names):

- What `T4a` and `A4a` ask (`Y6`) is the list `compliance_taints` in the
  organisation's policy, for the entry `ldr`. `T4a` also wants the policy to
  have been fetched by that process, so a saved one marks nothing by itself.
- The policy comes from the server, at each start and then from time to time,
  for a Team, Enterprise or API key login. For a Pro or Max one it is asked
  for only where the machine's managed settings may pin the sign-in (`zv`,
  `Ae`), and not otherwise (`prosumer_oauth`). `.claude.json` has nothing of
  it.
- It is saved as `policy-limits.json` in the config directory, mode 0600.
  `policy-limits.json.stamp.json` beside it says whose it is: `identity` is
  the SHA-256 of `org:` and the organisation's UUID in lower case (of other
  text for an API key, or a token whose organisation is not known). With no
  stamp Claude Code takes the policy for the login's; with another's, it does
  not use it. Logging out removes the policy.
- The stamp's `sha` is the policy's: `sha256:` and the SHA-256 of its JSON
  with no spaces and sorted keys (`q2`). The stamp is written first, so a
  write that fails leaves the policy from before under the new stamp; Claude
  Code does not use such a pair.
- Its schema wants `restrictions`, each with a true or false `allowed`, and
  refuses a `compliance_taints` that is no list, or that has entries and no
  well-formed name.

**So** the destination is, in this order (`retention.go`):

| State (`retention` in the JSON) | When |
|---|---|
| `limited` | the saved policy has `ldr`, unless a valid stamp whose hash fits it names another organisation |
| `ordinary` | it has not, is the login's organisation's or has no stamp, is whole, and its hash fits; or the login is a Pro or Max one, and no policy is saved, or one that is certainly another organisation's |
| `limited` | a transcript there, or the session's own, has a `restricted` owner record of this organisation |
| `unknown` | anything else, a login that names no account or organisation included |

- `limited` is refused by `migrate.New`, so in a dry run too, and by the
  screens' move before it suspends. `--allow-limited-retention` is for the
  command only: a key in the screens would be too easy to press.
- It is refused for a session of that same organisation as well: the rule is
  about where a session goes.
- A policy with `ldr` is enough under an API key's or a token's stamp too,
  which does not say the organisation, and under a broken one: the profile
  was used with something that has limited retention, and the flag is there
  for when it no longer is.
- Any other policy that cannot be used is `unknown` whatever the login is, never
  `ordinary`: unreadable, not what the schema wants, with any reason that is
  no name, under a stamp that is broken or is not an organisation's, or with
  a hash that does not fit.
- The hash is compared only where Go and JavaScript certainly write the same:
  a number other than a whole one below 2^53, half a surrogate pair, or a key
  that is a number, `__proto__` or not ASCII counts as a hash that does not
  fit. The test's hashes were made with Claude Code's own functions in node.
- `unknown` goes on. The command warns when a policy is saved that could not
  be used, and when the login's type is known, as it then is Team or
  Enterprise; with neither, the README says so.
- The screens' move refuses wherever the command would warn (one condition
  and text, `unknownRetention`), before it suspends, and gives the command,
  which needs no flag. It resumes the session at once, and the resume is
  what marks it: a warning afterwards would be too late.
- The footer's one line would cut the command off, so a refusal with a
  command (`MsgDone.Command`) is drawn over the screen's last lines, whole,
  until the next key (`internal/tui/refusal.go`). It looks like a box, so
  Esc, `q` and Enter only close it: `q` would otherwise leave the screen and
  take the command with it. Every other key acts. While a line is typed the
  three are the line's (a `q` in a filter is a letter, and neither Esc nor
  Enter leaves the screen there). The command is cut only at
  the screen's edge, with nothing put in it, and its rows are written so that
  the terminal wraps them itself (`frame`): copied, it is one line. With a
  line end in it, a shell would run `migrate` without the session. Where
  there is no room for both, the command comes before the reason. The reason
  leaves out the policy's path, which the command gives.
- A `restricted` record shows that the organisation had limited retention
  when it was written. That there is none shows nothing. The transcripts are
  read only when the policy leaves it unknown, as there can be many.
- Not seen on a real limited-retention account: there was none to look at.

## Picking

Asked for on 5 December 2026: no session ID should have to be known or typed.
Decided by the owner on 7 December 2026, after issue #27 took the numbered
menu out of the launcher: "the numbered questions should no longer exist,
it should use the proper tui or require items provided on the command line
if not running in a terminal."

- The steps, each skipped when its flag was given: source profile, session,
  destination profile (the source and a reserved profile are not offered),
  copy or move, then a summary and a yes or no (not for a dry run). A
  destination given with `--to` is not offered as the source. `Copy` is
  the first row of its list, where the cursor starts: Enter alone never
  chooses the one that takes the session out of its profile.
- Each step is a full-screen list in the profile picker's style
  (`tui.Migrate` beside `tui.Model` and the monitor's screen, shown by
  the same loop, `runScreen` in `internal/tui/run.go`: raw mode, the
  alternate screen, the signals and the hang-up are handled once). Arrows or `j`/`k` move, Enter chooses, `←` or `h` goes
  back a step. Nothing is typed as a number or as a line.
- The go-ahead starts on `No`, and **Enter on `Yes` is the only way on**.
  No key is a default for yes, and no key is yes by itself: there is no
  `y`. `Yes` is the row below `No`, and the cursor reaches it only by a
  key that is not a character: `↓`, End or PgDn. `↑`, Home and PgUp are
  such keys too, but from `No` they go nowhere (the list does not wrap),
  and from `Yes` they go back to `No`. `j` and `k`, which move the cursor
  in every list, do nothing here. So yes is always two keys, neither of
  them something text is made of. `n`, Enter on `No` and leaving are no.
- **A destructive go-ahead is answered only by keys typed after it was
  drawn**, and the same holds for every question. Found by an independent
  review on 8 December 2026, which typed `1⏎1⏎1⏎c⏎y⏎` (the old numbered
  answers for a copy) and a line of prose with a `y` in it at the picker,
  at once, and got a move each time: every key of one read was applied
  with no draw in between, most letters did nothing, Enter took the first
  row (then `Move`), and `y` was yes. What is built:
  - One read answers at most one question. The key that brings another
    question up (forwards or back) is the last one taken of its read.
    Keys before it that stay within the question all count, so `↓` `↓`
    Enter arriving together still chooses the third row. A person cannot
    answer a screen that is not drawn yet, so nothing a person types is
    lost by this.
  - After that key the new question is drawn, and then everything typed
    and not yet applied is discarded: the rest of the read, what the
    reading goroutine holds, a half-decoded key, and what the terminal
    holds unread (`tcflush`, `TCIFLUSH`). Only then is a key read again.
    The first question is treated the same way, so what was typed before
    the picker came up is discarded too.
  - The terminal's unread input is discarded once more when the picker
    leaves, whatever ended it, before the terminal is put back. Found by
    the second review: on a terminal that does not mark pastes, a paste
    with a `q` in it left the picker and its remaining lines went to the
    shell. What the terminal delivers after that moment is the shell's:
    nothing here can reach it.
  - `tcflush` is the `TCFLSH` ioctl, whose number package `syscall` does
    not have and which is not the same on every architecture.
    `term.FlushInput` is built only where it is `0x540B` (the kernel's
    generic number: 386, amd64, arm, arm64, riscv64, loong64, s390x, which
    covers the five the packages are built for); on another the build
    stops with a constant named for the reason. Its error cannot be acted
    on where it is called, so a test on a pseudo-terminal checks that it
    discards and returns none.
  - What arrives after the go-ahead is drawn (a slow paste, a few
    milliseconds late) cannot be told from typing by when it arrives.
    That is what "no letter says yes" above is for: such text can hold a
    line end, which is Enter on `No`, and nothing that moves the cursor.
    A settle interval after drawing was considered and not built: any
    length is either too short for a slow link or a go-ahead that ignores
    a person for a noticeable moment, and it guards nothing the key rule
    does not. Requiring Enter in a later read than the move to `Yes` was
    considered and not built either. It would not close the route: a read
    ends where the terminal's piece of the paste ends, or after 256 bytes,
    and that can fall between the two keys. It is not "as likely as any"
    place, as this said before: the two keys are a few bytes next to each
    other, so most often they arrive in one read, and the rule would stop
    most such text. But it would stop it by chance and not by design, and
    it would cost a person on a slow link, whose `↓` and Enter can arrive
    together and who would see `Yes` selected and Enter ignored.
  - The picker asks the terminal for bracketed paste (`ESC [ ? 2004 h`,
    off again when it leaves). What arrives between the marks
    (`ESC [ 200 ~`, `ESC [ 201 ~`) is decoded as characters marked as
    pasted and as nothing else: a line end, an escape sequence or a
    Ctrl-C inside a paste is no key. `Migrate` takes a pasted character
    only into the filter while that is typed, and for nothing anywhere
    else. A paste that never ends (one second with nothing arriving) is
    ended, so that `q` and Ctrl-C cannot be locked out. Inside a paste a
    pause throws nothing away: the first half of the end mark, or of a
    character, is kept for its rest however late that comes (it used to
    be dropped after 50 ms, which left the paste without its end).
  - What is left is one class: text that itself holds the escape sequence
    of a key that moves to `Yes` (`↓`, End, PgDn) followed by a line end,
    delivered so that both are taken for typing after the go-ahead is
    drawn. Plain text cannot do it. Three routes to it are known: the
    first from the first review, the other two confirmed by the second:
    - a terminal that does not mark pastes, and the text's delivery timed
      so that the two keys arrive after the go-ahead is drawn;
    - a terminal that marks pastes but does not strip an end mark
      (`ESC [ 201 ~`) from what is pasted: an end mark forged inside the
      text ends the paste for the decoder, and the cursor key and line
      end after it are then typing;
    - a start mark with no end (forged the same way, or from a terminal
      that stopped mid-paste), then the cursor key and the line end more
      than 1 s later: the rule that ends a paste that never ends has by
      then made what follows typing again.
    Each needs text made for the purpose and the go-ahead on the screen
    when it lands; none is closed here.
  - The model stays pure: `Migrate.Update` returns `ActAsk` when the
    question changes, and `runScreen` (for `RunMigrate` only: its
    `guarded` argument) does the dropping, the drawing and the flush. After the flush it writes `ESC [ ? 25 l` (hide the cursor,
    which is hidden already): the mark by which a test, which reads the
    screen faster than a person, knows that the keys it types from then
    on are the ones that count.
- Leaving (`q`, Esc, Ctrl-C, the terminal hanging up, SIGTERM, SIGHUP, `n`
  or `No` at the go-ahead) changes nothing, prints nothing and exits 1, as
  leaving the profile picker does. Esc first clears a filter that is set.
- The picker is shown only where the profile picker would be: the one test
  is `pickerTerminal` (stdin is a terminal, `TERM` is set and not `dumb`,
  `/dev/tty` opens and is a terminal). Anywhere else nothing is asked and
  `/dev/tty` is not read: it is a usage error (exit 2), before anything is
  listed or changed, in the form of the launcher's. It says a session must
  be named, what else is missing (`--move or --copy`, `--to PROFILE`), the
  reason the picker cannot open, the command line that gives it all with
  the flags that were given filled in (`--dry-run` and `--json` too), the
  profiles a session can be put
  in, and the command that lists sessions.
- Every question has its answer on the command line: `--from`, the session
  argument, `--to`, `--move`/`--copy`. The go-ahead has no flag and needs
  none: it is asked only in the picker, which is reached only with no
  session named, and naming the session requires `--move` or `--copy` and
  `--to` outright. So a destructive confirmation is never assumed: without
  a terminal there is no path to a move that did not say `--move` and name
  its session.
- Checked before the picker is shown, as plain errors: `--from` and `--to`
  naming the same profile (usage; before the terminal is looked for, so
  that without one the command line suggested is not one that is refused
  in its turn), a `--from` profile without sessions, no
  session anywhere that could be taken, and no profile to put one in. In
  the picker, a profile without sessions, or one whose sessions have
  nowhere to go, cannot be chosen, and the bottom line says why.
- A profile can hold a thousand sessions, so the session list is newest
  first, scrolls (the borders say how many rows are out of sight), and `/`
  filters it by substring of the label, directory, project directory, ID
  and state.
  A row is: last written (local time, ISO), working directory (from the
  transcript, `~`-shortened, else the project directory's name; dropped
  under 81 columns), label (custom title, else agent name, else Claude
  Code's title after a `~`, else the last prompt), size, and `running`.
  Every cell has a fixed width. A running session's row cannot be chosen:
  Enter on it says so, with the PID.
- A row's label needs the last 256 KiB of the transcript (the last 8 MiB
  when that much names nothing: one long turn can fill it). They are read
  while the picker is up, one goroutine a profile, newest first, and arrive
  as `tui.MsgDescribed`; until then the cells show `·`, and the cursor
  stays on its session when an arriving label brings another into a filter.
- What the picker chose is checked again by the command as a named session
  is: the same profile refused, the session running in any profile.

## Verification

Asked for on 5 December 2026: show that a migration is complete.

- `Plan.Verify` runs after every apply, before a move removes anything. It
  walks source and destination again and compares the set of entries, every
  file's SHA-256 (the source's taken through the same ID rewrite the copy
  used), mode and mtime, every symlink's target, and that the destination's
  `history.jsonl` holds the session's lines. Any difference fails the
  command with the first ten listed, the source is left alone and the copy
  is removed. The one difference allowed is the new owner's record: the
  destination's transcript must be the source's (through the ID rewrite for
  a fork) and then those bytes, and nothing after them. The record is also
  read back from the end of the file as JSON, and must name the
  destination's account, its organisation and the session, and hold nothing
  else. An mtime may differ by what a coarser filesystem drops (down
  to 2 s).
- The digest shares the rewriting code with the copy, so it cannot catch a
  mistake in it. For a fork, each rewritten file is therefore also parsed as
  JSON, and a `sessionId` or `session_id` field at any depth that still
  holds the old ID is a difference.
- Success prints the count: `verified: N files, SIZE, identical to the
  source`, with `but for the owner record` when one was added; `--json` has `verified: {files, bytes}`.
- Whether the real Claude Code resumes a migrated session cannot be shown by
  comparing files. `make test-migrate-live` shows it, between two logged-in
  profiles named in the environment: Claude is told a random word in a new
  session, the session is moved and resumed in the other profile, forked
  back and the fork resumed, and each time Claude must repeat the word. It
  checks both logins with `claude auth status` before creating anything and
  removes the sessions it made.

## Limits

- Paths recorded inside the transcript (a persisted tool result's location,
  say) still name the source profile's directory and, for a fork, the old
  session ID.
- A Remote Control link recorded in the transcript belongs to the source
  account, and is left so: the destination must not claim another account's
  remote session. Claude Code makes its own there (see The owner).

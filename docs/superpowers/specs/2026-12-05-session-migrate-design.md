# claude-profile migrate: move or fork a session between profiles

Date: 5 December 2026. Checked against Claude Code 2.1.337.

## Intent

A session belongs to the profile (config directory) it was started in, and so
to that profile's account. `claude-profile migrate` carries a session to
another profile so it can be resumed there with its history and state: either
moved outright, or forked so both profiles have their own copy.

## Command

```
claude-profile migrate (--move | --copy) --to PROFILE [--from PROFILE]
                       [--dry-run] [--json] SESSION-UUID|SESSION-NAME
```

- Exactly one of `--move` and `--copy` is required. There is no default, so
  the mode that deletes is never chosen by omission.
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
- File modes and modification times are kept, so `claude --resume` lists the
  session where it was in the order.

## Non-goals

- Migrating a running session. It is refused in both modes: its transcript is
  still being written.
- Moving anything that belongs to the project rather than the session
  (`projects/<project>/memory`, `.claude.json` project entries, settings).
- Credentials, plugins, MCP configuration. The destination profile uses its
  own.
- Rewriting paths recorded inside the transcript (see Limits).

## Anti-goals

- Losing a session. Nothing is deleted until everything has been copied, and
  nothing at the destination is ever overwritten.
- Altering what Claude Code signed or wrote beyond the session ID fields a
  fork needs.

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
- **Plan.** List the paths above that exist. Refuse if any destination path
  exists, or if the destination profile already has a transcript with the
  target ID in any project.
- **Running check.** A `sessions/*.json` entry in the source profile naming
  the session, whose `pid` is alive in `/proc` with the same start time as
  the entry's `procStart`, means running.
- **Apply.** Copy each path (files created exclusively, symlinks recreated,
  modes and mtimes kept), then append the prompt-history lines to the
  destination's `history.jsonl` in one write. On a copy failure, remove what
  was created.
- **Fork rewriting.** The top-level name of each path gets the new ID. In
  `.jsonl` and `.json` files outside `tool-results/`, the byte sequences
  `"sessionId":"<old>"` and `"session_id":"<old>"` get the new ID. Those
  sequences, with unescaped quotes, only occur as JSON structure, never
  inside a string, so message text and signed thinking blocks are unchanged
  and key order is kept.
- **Move.** After a successful apply, remove the source paths, and the project
  directory if that emptied it. The source's
  `history.jsonl` lines stay: other sessions append to that file, and
  rewriting it would race with them.
- **Warnings.** The destination profile is not logged in; or the transcript's
  `session-owner` record is `restricted` (an organisation with limited
  retention), which Claude Code refuses to resume on another organisation's
  sign-in.

## Limits

- Paths recorded inside the transcript (a persisted tool result's location,
  say) still name the source profile's directory and, for a fork, the old
  session ID.
- A Remote Control link recorded in the transcript belongs to the source
  account.

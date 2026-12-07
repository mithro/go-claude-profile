# Setups: what a new profile starts with

Status: built (December 2026). Piece 2 of the work described in
`2026-12-06-profile-picker-design.md`.

## Why

A profile made with `claude-profile new` is an empty directory with a
login. It has no status line, no permissions, no marketplaces and no
plugins, so the owner then rebuilds their normal setup by hand
(`~/.claude-claude-wafer-space` was made that way on 7 December 2026: a
link for `CLAUDE.md`, a copied `settings.json`, plugins installed one by
one). Nothing afterwards says whether a profile still has that setup.

## Goals

- `new` gives a profile the owner's normal setup unless told otherwise.
- The picker and `new` also offer a clean profile, and any setup written
  in `config.json`.
- `doctor` says whether each profile still matches the setup it was made
  from, and fails when it does not.
- One command brings a profile back to its setup.

## Not goals

- Sharing `settings.json` between profiles. Each profile has its own
  copy (decided by the owner, 6 December 2026). Claude Code rewrites the
  file (`/model`, `/config`, plugin toggles); a shared file would make
  one profile's change every profile's.
- Copying credentials, history, transcripts or any other state.
- Keeping profiles in step automatically. Drift is reported by `doctor`
  and repaired by `apply`, both run by a person.
- Knowing anything about the dot-claude repository. The owner's setup is
  "what the `default` profile has", read from `~/.claude` as it is.

## Anti-goals

- A profile that is half set up and looks finished. Every step that
  fails is printed, and `doctor` fails until it is repaired.
- Writing Claude Code's own files behind its back where it has a command
  for the job (`.claude.json`, `plugins/`).

## What a setup is

A setup is a base plus changes:

```json
"setups": {
  "work":        { "from": "default", "settings": { "model": "opus" } },
  "bare-review": { "from": "clean",
                   "plugins": ["code-review@claude-plugins-official"] }
},
"profiles": {
  "review": { "setup": "bare-review" }
}
```

| key | meaning |
|---|---|
| `from` | Required. `clean`, a profile's name (`default` is `~/.claude`), or a directory (absolute, or starting `~/`). A name that is neither `clean` nor a profile is an error when the setup is used, and a failed check in `doctor`. |
| `settings` | Top-level `settings.json` keys laid over the base's. A value replaces the base's value whole (no deep merge), except `enabledPlugins` and `extraKnownMarketplaces`, which are merged entry by entry (a `null` entry removes that entry). `null` removes the key. |
| `plugins` | `name@marketplace` entries set to `true` in `enabledPlugins`, after `settings`. |
| `claude_md` | A file whose content becomes the profile's `CLAUDE.md`, instead of the base's (absolute, or starting `~/`). |
| `links` | Map of a path inside the profile to the path it links to. Added to the links the base gives; an entry replaces the base's for the same path. |

Two setups are built in and cannot be redefined: `default`
(`{"from": "default"}`) and `clean` (`{"from": "clean"}`). `new` uses
`default` when no setup is named.

`profiles.<name>.setup` records which setup a profile has. `new` and
`apply` write it (through `internal/config/edit.go`, which changes
that one key and keeps the rest of the file as it is). A profile without it is not
checked by `doctor`: this is every profile that exists today, until
`apply` or a hand edit gives it one. `doctor` reports each such profile
in a `note` (never a failure, in any mode but `skip`): it compares the
profile with `default`, `clean` and each of the config's setups, in that
order, and names those it matches (with the `apply --setup` that records
the first) or, when there is none, the one with the fewest differences
(with the `apply --dry-run --setup` that shows them). A setup that does
not resolve, or is made from the profile itself, is passed over. With
several matches no one command is given: which setup the profile keeps
to from then on is the user's choice. A profile that is not logged in is
not compared (`apply` would refuse it), and one that cannot be compared
with any setup is reported with the error. Each setup is resolved once
for the whole run. The `default` profile cannot have a
setup (it is the base).

### What a base gives

From a profile or directory `B`:

1. **`settings.json`**: `B/settings.json` read through any symlink, as
   JSON. Missing means `{}`.
2. **`CLAUDE.md`**: a copy of `B/CLAUDE.md`, read through any symlink,
   as a regular file. Handled like `settings.json` (decided by the
   owner, 7 December 2026): each profile has its own, `doctor` compares
   it with the base's byte for byte, and `apply` replaces it. Missing in
   the base means the profile has none.
3. **`skills/`, `agents/`, `commands/`, `output-styles/`**: each direct
   entry is linked to the base's entry (target resolved), except
   `skills/synced`, which Claude Code manages per account. An entry of
   the base that is a link leading nowhere is left out, with a note.
4. **MCP servers**: the top-level `mcpServers` object of
   `B/.claude.json`.

From `clean`: no `CLAUDE.md`, and a `settings.json` holding only the `statusLine` of the
`default` profile's `settings.json` (or `{}` when it has none), and
nothing else.

Nothing else is taken from a base, whatever it holds and whether or not
it is a symlink there. In particular not `.claude.json` apart from
`mcpServers`, not `.credentials.json`, not `plugins/`, not `projects/`.
Any other link a profile should have is named in the setup's `links`,
whose keys must stay inside the profile.

For the `default` profile, `B/.claude.json` is `~/.claude.json` when
that is where Claude Code keeps it (`profile.GlobalJSON`).

**A base that is not there.** When `~/.claude` does not exist, the
`default` base is empty (`{}` settings, nothing else) and `new` says so
in one line: a first profile can still be made. `default` being in
`ignore_profiles` changes nothing here: the base is the directory. Any
other base that does not exist is an error. `from: clean` is always the
built-in, even if a profile is named `clean`.

### Plugins

`enabledPlugins` in the resulting settings says what must be installed;
`settings.json` alone does not install anything. For every entry that is
`true`, after the login:

1. The marketplace is added if the profile does not know it: its source
   comes from `extraKnownMarketplaces` in the resulting settings, else
   from the base's `plugins/known_marketplaces.json`
   (`claude plugin marketplace add <source>`).
2. `claude plugin install <name>@<marketplace> --scope user`, with
   `CLAUDE_CONFIG_DIR` set to the profile.

A plugin whose marketplace has no known source (for example `@synced`,
which follows the account) is skipped with a note and is not a
mismatch. A failed install is printed and the rest carry on; the command
then exits 1 and `doctor` reports the plugin as missing.

Copying the base's `plugins/` directory was rejected: its index files
hold absolute paths into the base.

**Checked on 7 December 2026 with Claude Code 2.1.337**, against scratch
config directories:

- `claude plugin marketplace add`, `claude plugin install` and `claude
  mcp add-json` work with only `CLAUDE_CONFIG_DIR` set, with no terminal
  and before any login. Each is safe to run again (`already installed`,
  `already on disk`, exit 0).
- Listing a marketplace in `extraKnownMarketplaces` is not enough: until
  `marketplace add` has run, `plugin install` fails with "not found in
  marketplace". So every marketplace an enabled plugin needs is added
  first, `claude-plugins-official` included (it is not built in).
- `marketplace add` writes `extraKnownMarketplaces.<name>` into
  `settings.json` (`{"source": {"source": "github", "repo": "…"}}`, or
  `"directory"` with a `path`) when the entry is not there, and
  `plugins/known_marketplaces.json`. `plugin install` sets
  `enabledPlugins.<id>` to `true` and writes the plugin under
  `plugins/installed_plugins.json` (`{"version": 2, "plugins": {"<id>":
  [{…}]}}`): a plugin is installed when that list is not empty. Nothing
  else in `settings.json` changes.
- A `@synced` plugin cannot be installed ("synced from your claude.ai
  account with no marketplace backing"): it has no source and is skipped.
- `mcp add-json` stores the definition exactly as given.
- `mcp add-json NAME -` (stdin) is refused when run from inside a Claude
  Code session. These commands are therefore run with the session's own
  variables removed (`CLAUDECODE` and every `CLAUDE_CODE_*`), as well as
  what `launch.StripInherited` removes.

**The rule that keeps a new profile matching.** The expected
`extraKnownMarketplaces` is the base's, plus one entry `{"source": S}`
for each marketplace an enabled plugin needs that the base's settings do
not list, where S is that marketplace's `source` in the base's
`plugins/known_marketplaces.json`. `doctor` and `apply` compare
`extraKnownMarketplaces`, like `enabledPlugins`, entry by entry.

A profile straight out of `new` must pass `doctor`. What the login
itself writes to `settings.json`, if anything, was not checked (the
trial used no login): if it writes something, the expected state gets a
written rule for it, or the question goes back to the owner; keys are
not quietly ignored.

### MCP servers

Added after the login with `claude mcp add-json --scope user <name>
<json>` (the JSON on stdin with `-`, never on the command line: a server
definition can hold a token in `env` or `headers`).

## Commands

```
claude-profile new [--account EMAIL] [--setup NAME] NAME
claude-profile apply [--setup NAME] [--dry-run] PROFILE
claude-profile doctor [--setups=fail|warn|skip]
```

### `new`

Order, so that a failure leaves the least behind:

1. Check the name (as today) and resolve the setup completely: base
   readable, settings computed, `CLAUDE.md` read, links' targets exist. Any error here
   stops before anything is made (usage error, exit 2, for an unknown
   setup).
2. Create the directory; write `settings.json` and `CLAUDE.md` (0600
   is not needed: 0644, as Claude Code writes its own) and the links.
3. Run the login, as today. If it fails and the directory holds only
   what step 2 wrote, remove that and the directory. If Claude Code has
   put files of its own there, leave everything, the setup's files too,
   and give the two commands that finish the job.
   A login that ends without the profile being logged in stops here
   too, with the directory left, and the message gives the login
   command and the `apply --setup` that finish it.
4. Add MCP servers, then marketplaces and plugins. Progress goes to
   stderr, one line per item.
5. Record `profiles.<name>.setup` in `config.json`. In the code this
   comes before step 4, so that `doctor` reports whatever of step 4
   fails, an error that stops it included. Like every write of the
   file, this puts the `_comment` warning first in it, also in the
   file it makes when there was none.

`--setup` with no value is a usage error; `new --setup clean NAME` and
`new --setup work NAME` pick another.

### `apply`

Brings an existing profile to a setup: the profile's recorded one, or
`--setup NAME` (which is then recorded). It is how a profile made before
this exists gets a setup, and the repair for a failed `doctor`.

- Prints each change it makes. `--dry-run` prints them and changes
  nothing (exit 0 when there is nothing to do, 1 otherwise).
- `settings.json` and `CLAUDE.md` are each replaced by the expected
  content (temp file and rename); the old file is kept beside it as
  `<name>.before-apply` (one generation, overwritten next time). A
  `CLAUDE.md` that is a symlink in the profile is replaced by a regular
  file; the link's target is not touched.
- A link that exists and points elsewhere is replaced. A regular file
  or directory in a link's place is never replaced: it is reported and
  the exit status is 1.
- In `skills/`, `agents/`, `commands/` and `output-styles/`, a symlink
  that is not expected is removed (the base lost the entry, or the setup
  changed). Regular files and directories there are the profile's own
  and are left alone. A `CLAUDE.md` the setup does not give is removed,
  kept as `CLAUDE.md.before-apply`.
- Missing MCP servers are added; ones that differ are removed and added
  again; extra ones in the profile are left and reported by `doctor`
  only as a note.
- Missing plugins are installed. Plugins installed but not enabled are
  left alone.
- Refuses the `default` profile, and a profile that is not logged in.
  With no recorded setup and no `--setup`, a usage error.
- A profile with running sessions is not refused (Claude Code reads
  `settings.json` as it changes).
- A `settings.json` that is a link, or that is not a JSON object, is a
  difference for `doctor` and is replaced by `apply` like one that
  differs.
- After Claude Code's commands have run, the files are compared once
  more and put right if a command wrote anything the setup does not
  expect. That second pass keeps no file: `.before-apply` stays what
  was there before the run.
- **Nothing through a link.** A directory of the profile that is a link
  (to the base's `skills/`, say) is not the profile's own: no link is
  made, replaced or removed through it, stale links are not looked for
  in it, and `apply` exits 1 naming it. One link may not be inside
  another (config validation, and again when a base's entries meet the
  setup's `links`). Found by review: without this, `apply` rewrote and
  removed links inside `~/.claude`.
- A `.claude.json` that is a link is not changed: MCP steps for that
  profile are failures; the same for `.credentials.json`. Where
  `plugins/`, any direct entry of it, `.claude.json` or
  `.credentials.json` is a link, no `claude plugin` command is run for
  the profile either (found by the
  second review: with `plugins/` linked to the base's, `claude` would
  install into the base).
- A name, ID or source that is empty or starts with a dash is not given
  to `claude` (it would be read as an option, or as the `-` that means
  stdin).
- No `settings.json` and an empty one are the same: a setup that gives
  nothing writes none.
- A setup made from the profile it is applied to is a usage error.
- What `claude` prints when an `mcp` command fails is not repeated, and
  the values under `env` in `settings.json` are not shown in any diff.
- Numbers are compared by value (ones over 64 characters, or too large
  or small to hold, only as written); an empty `enabledPlugins` or
  `extraKnownMarketplaces` is the same as none, for `doctor` and `apply`
  alike.
- A marketplace source with a `ref`, or a `path` into a repository, is
  not added (the one argument `marketplace add` takes cannot say it):
  its plugins are left out with a note.

### `doctor`

For each profile with a recorded setup, one check `profile NAME setup
(SETUP)`, with one indented line per difference:

- `settings.json`: the expected content (computed now, from the base as
  it is now) against the profile's, compared as JSON values, key order
  ignored, reported per differing top-level key (per entry inside
  `enabledPlugins`).
- `CLAUDE.md`: missing, extra, a symlink, or different content.
- links: missing, pointing elsewhere, or dangling; and a symlink in
  `skills/`, `agents/`, `commands/` or `output-styles/` that is not
  expected.
- plugins: enabled in the expected settings and installable, but not
  installed.
- MCP servers: missing or different. Extra servers are a `note`.
- the setup's base no longer exists, or the setup is made from the
  profile itself. (A recorded setup that `config.json` no longer defines
  is a config error: the file does not load.)

**The diff is shown when it is short** (asked for by the owner, 7
December 2026). For a settings key the two values are pretty-printed as
JSON, for `CLAUDE.md` the two files are taken as they are, and each
pair is compared line by line into a unified diff (`-` the profile's,
`+` what the setup expects, 3 lines of context). A diff of at most 20
lines is printed under the difference, indented, every line through
`term.Printable`. A longer one is replaced by one line with its counts
(`12 lines removed, 30 lines added`). `apply --dry-run` always prints every
diff whole. The line diff is written here (longest common subsequence;
the inputs are small): no dependency is added.

`--setups=fail` (the default) makes any difference a failed check, so
`doctor` exits 1. `warn` prints the same lines as `warn` and does not
fail. `skip` leaves the checks out. `doctor` took no arguments before;
any other argument stays a usage error.

Because settings are compared whole against the live base, an ordinary
`/model` in either the base or the profile fails `doctor` until `apply`
is run or the difference is written into the setup's `settings`. The
owner chose this (7 December 2026).

### The picker

"+ new profile" asks for the name as today, then shows a chooser of
setups: `default` first and preselected, `clean`, then the config's in
name order, each with a one-line description (`from` and what it
changes). Enter creates; Esc goes back to the name. With only the two
built-in setups the chooser is still shown. The chooser's rows have a
fixed width and scroll like the Chrome chooser. `ActNewProfile` carries
the setup's name; the work itself is `new`'s code, run after the picker
has left the terminal, as the login is today. When a plugin or MCP step
failed, the failures and the `apply` command that retries them are
printed and no session is started (a launch would wipe them off the
screen); with no failures the session starts as today. The shared code
therefore reports "created, with failures" apart from "not created".
The numbered `menu` fallback uses the `default` setup without asking.

The profile's detail pane shows its setup's name beside its settings
line; `show --json` gains `"setup"` (always present, `""` when none).

## Compatibility

`setups` and `profiles.<name>.setup` are new config keys. A binary older
than this change rejects a config that holds either, and `new` always
writes the second. Both binaries come from one package, so they move
together; a machine sharing a config with an older install does not.
The README says so.

## Approaches considered

- **A setup points at a directory to copy from.** Simple, but each
  small variation needs a whole directory, and there is nothing in the
  config for `doctor` to explain a difference with.
- **A setup is written out whole in `config.json`.** Everything in one
  file, but the owner's own setup would be duplicated there and go
  stale against `~/.claude`.
- **A base plus changes (chosen).** The owner's setup stays where it
  is, a variation is a few lines, and the same description drives
  `new`, `apply` and `doctor`. The owner's requirement that `doctor`
  compare a profile with the config decided it.

Running dot-claude's `install.py` against the new profile was also
considered and dropped: it would tie this tool to one person's
repository.

## Where the code goes

- `internal/config`: `Setup`, `Profile.Setup`, validation (names, the
  reserved `default` and `clean`, `from` present).
- `internal/setups` (new): `Resolve(cfg, home, lookup, name)` gives the
  expected state (settings as a JSON object, links, MCP servers, plugins
  with their marketplaces' sources); `Diff(expected, dir)` gives the
  differences; `ApplyFiles` writes the files and links; `Unified` is the
  line diff. No program is run here.
- `internal/cli/setups.go`: `apply`, the steps `new` shares with it
  (running `claude plugin …` and `claude mcp …` through `Deps.Run`),
  and `doctor`'s check.
- `internal/tui`: the chooser.

Tests go through the `cli.Deps` fixture: the fake `claude` records the
`plugin` and `mcp` calls and writes the files the real one would, as the
real one was found to (see Plugins).

## Left to the builder

- Wording of messages, and the chooser's exact layout.
- Whether marketplaces are added one at a time or checked first with
  `claude plugin marketplace list`.
- The shape of the fake `claude`'s plugin files, from what is recorded
  under Plugins.

## A note on this machine

On 7 December 2026 `~/.claude` here is still a symlink to the dot-claude
checkout (the layout `install.py` migrates away from). Read as a base,
it gives a copy of the checkout's own `CLAUDE.md`, not of
`home/CLAUDE.md`, and no links. That is the same thing the `default`
profile itself gets today, so the rule above is right, but new profiles
here get the intended instructions only after `install.py --apply` has
migrated `~/.claude` (and then `apply`, since `doctor` will fail them).

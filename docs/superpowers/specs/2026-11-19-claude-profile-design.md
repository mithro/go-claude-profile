# claude-profile: design

Date: 2026-11-19. Status: approved in conversation, awaiting review of this
document.

## Purpose

Tim runs Claude Code under three accounts (`me@example.com`, `claude@example.com`,
`claude@example.org`) across several isolated Claude config directories, with
dozens of interactive sessions alive at once on one machine. Today:

- nothing maps a session to the config directory (and so the account) it
  belongs to, so `claude --resume <id>` only works from an environment that
  already has the right `CLAUDE_CONFIG_DIR`;
- launch presets are hand-written shell scripts (`claude-ac`,
  `claude-ac-coordinator`, `claude-bl`, `claude-bl-coordinator`);
- every session runs in an unlimited cgroup;
- Claude's temp files land on `/tmp`, an 8 GB RAM-backed tmpfs.

`claude-profile` is a small Go launcher that picks the right config directory,
runs Claude in a resource-limited cgroup and points its temp files at
disk. (It first also applied a named launch preset: see "Launch presets
(removed)" under "Tool config".)

## Vocabulary

- **Profile**: one Claude config directory with its own `/login`. Credentials
  are never copied or shared between profiles.
- **Account**: the email a profile is currently logged into. Detected, never
  stored. A profile can move to another account at any time.
- **Config**: what a new profile starts with and is checked against (a
  base plus changes; `2026-12-07-profile-configs-design.md`). Until
  `2026-12-07-names-and-configs-design.md` the word meant a launch preset
  (target profile, arguments, environment, `PATH` prefix, limit
  overrides), which no longer exists.

## Scope

In scope: the launcher, profile and account discovery, resume lookup, the
interactive choice of a profile, cgroup placement, temp directory, `setup`, the query
interfaces other tools need, the repository, Debian packaging and CI.

Out of scope, each a later spec:

1. Changing `go-tmux-saver`, `claude-sessions-backup.py`, `claude-teleport`
   and the scratch-repo launchers to use this tool.
2. Remote-control sessions bound to a dedicated Chrome profile and extension.
3. Showing usage from `claude-usage` in the picker.
4. A hard block on writing to `/tmp` (needs a privileged component; see
   "Temp directory").
5. Seeding a new profile's plugins and settings (what
   `setup_claude_config.py` does today).

## Repository

- Repo `mithro/go-claude-profile`, public, Apache-2.0. Package and binary
  `claude-profile`. Module `github.com/mithro/go-claude-profile`.
- Modelled on `go-tmux-saver`: Linux only, standard library only, stdlib
  `flag`, `cmd/claude-profile/main.go` calling `cli.RunMultiCall`, logic under
  `internal/`, `var Version = "dev"` set by ldflags, a small `Makefile`.
- Packaging and CI copied from `go-tmux-saver` `origin/main`: `nfpm.yaml`,
  `.github/apt-packaging.toml` (`kind = "B"`), `.github/workflows/deb.yml`,
  `packaging/release-assets.sh` and its test. Suites trixie, forky, sid, plus
  the raspbian suites on armhf; architectures amd64, i386, arm64, armhf,
  riscv64. The apt repository is published at
  `https://mith.ro/go-claude-profile/` by `mithro/apt-repo-action`.
- The package installs `/usr/bin/claude-profile`, the README and the
  copyright file. Nothing else: per-user files are written by
  `claude-profile setup install`.
- GitHub settings match the two existing repos: merge commits only, delete
  branch on merge, the `vX.Y` / `build-*` tag ruleset, Pages built by
  workflow, the `github-pages` environment limited to `main`, secret scanning
  with push protection, one secret `APT_GPG_PRIVATE_KEY` holding a new
  RSA 4096 signing key made for this repo.

## Profiles and accounts

### Discovery

- `~/.claude` is Claude Desktop's directory, and Claude Code's own when it
  runs without claude-profile. It is discovered and reported, under the
  name `default`, and never launched in (see "`~/.claude`, the reserved
  profile").
- Each directory `~/.claude-<name>` containing `.claude.json` or
  `.credentials.json` is the profile `<name>`.
- An account's **default profile** is the one named after the account and
  logged in to it: `me@example.com`, or its dashed spelling
  `me-example-com`, for me@example.com (`profile.Profile.IsOwn`; shown as
  the picker's design says, "An account's default profile"). That is what
  the words mean in every design (the owner, 13 December 2026, issue
  #111), and never `~/.claude`. The name `default` in the interface
  (commands, `config.json`, the JSON, the built-in config) is older than
  the words and stands for `~/.claude`; it is not renamed.
- The tool config can add directories outside this pattern
  (`extra_profiles`: name to path) and hide discovered ones
  (`ignore_profiles`, for example `old`).
- An address and its dashed spelling (`me@example.org`, `me-example-org`)
  are one profile and one config, found under either and known by the
  spelling on disk; both on disk is a `doctor` FAIL and refused by every
  command naming either (exit 2). The owner, 8 December 2026: "Make
  me@example.org and me-example-org be the same profile and config" (the
  owner gave their own address as the example) and, of which spelling is
  real, "Whichever exists". The whole of it is in the
  names design, "Two spellings of an address".
- Profile names match `^[a-z0-9][a-z0-9-]*([.@][a-z0-9-]+)*$`, with one
  `@` at most; a dot needs no `@` (issue #90). `default`, `tmp`
  and every name that starts with `profile` are reserved
  (`config.reservedNames` holds the last two, an exact word and a prefix,
  each with its reason, and is where the next reserved word goes; a
  config's name is refused by the same list). The prefix is the owner's
  instruction of 8 December 2026 (names design, decision 9): the program
  is the tool under every name that starts `claude-profile`. Decided for issue #39 (7 December 2026), so that a profile
  can be named after its account (`me@example.com`):
  - The first character stays a letter or a digit: a name is never a
    hidden file, `.`, `..` or an option, and never starts with `@`.
  - `@` and `.` are each between two other characters. No address has
    them first, last or doubled, and a trailing dot is lost where a name
    is read out of a sentence or copied to a filesystem that drops it.
  - A dot needs no `@` (issue #90, 9 December 2026). The owner: "I
    can't create a profile named platform.wafer.space -- `.` should be
    allowed anywhere apart from the first or last character. `.asb` and
    `asb.` are not allowed but `a.sb` should be." Until then a dot needed
    an `@`, so that copies of a profile's directory (`~/.claude-work.bak`,
    `~/.claude-old.2025`) were not discovered as profiles. The owner
    accepts that they now are (`work.bak`, `old.2025`), as
    `~/.claude-work-bak` and `~/.claude-me@example.com.bak` always were:
    the README says to rename such a copy out of the way, and
    `ignore_profiles` hides it. A dotted name without an `@` is not an
    address, so it has one spelling (names design, "Two spellings of an
    address"); a dot costs one byte in the slice's name, which keeps it
    (`claude-platform.wafer.space.slice`).
  - Still no capitals, `+` or `_`: two names must not differ only in case,
    and nothing has asked for the others.
  - A name is refused when its slice's unit name (below) would pass
    systemd's 255 bytes; the directory's name is then short enough too.
  - Discovery and `new` use the one rule (`config.ValidProfileName`):
    nothing that could not be made is discovered, and nothing discovered
    is refused later.
  - Every name that was valid before is valid, with the same directory,
    slice and records, except one so long that its slice name never
    fitted systemd's limit (it could not be launched in a slice), and
    one that starts with `profile` (reserved later, by the prefix). A
    directory `~/.claude-profile…` is not a profile under that name,
    whatever it holds; `extra_profiles` can make it one under another
    (`{"px": "~/.claude-profile-x"}`). It is not silently missing:
    `doctor` notes each one that holds `.claude.json` or
    `.credentials.json` (`profile.Formers`), unless a profile has it as
    its directory or `ignore_profiles` names it; a lookup of a profile
    by a name `config.ValidProfileName` refuses (`run --profile`,
    `show`, `apply`, `migrate --to`, …) adds its reason to "no profile
    named" (`noProfile`), as does the note on an inherited
    `CLAUDE_PROFILE` for a reserved name; and `doctor`, failing a
    `config.json` that uses such a name as a key, points at Upgrading
    in the README.
  - The name is only a name: it is not compared with the account the
    profile is logged in to.
  - A Chrome and a purpose keep `^[a-z0-9][a-z0-9-]*$`: a
    Chrome's name is in its user-data-dir and in records other programs
    read.
- A config's name follows the profile's rule: the config named after a
  profile is that profile's by default.

### `~/.claude`, the reserved profile

Decided by the owner on 7 December 2026 (issue #41). Claude Desktop
starts its own Claude Code sessions in `~/.claude`; command-line sessions
there overwrote its login and settings. So `~/.claude`, the profile
`default`, is reserved:

- Nothing is started, resumed or continued in it, whatever chose it:
  `run --profile`, `resume`, an inherited `CLAUDE_PROFILE`
  (ignored, so the picker asks) or the picker. The refusal is
  made once, where every launch passes (`launchClaude`), and earlier
  where a clearer message can be given.
- Nothing under `~/.claude`, and not `~/.claude.json`, is written:
  `migrate --to default`, setting its Chrome and opening its settings
  are refused.
- The one exception: `migrate --move --from default` removes the session
  it has copied out and verified. That is how sessions leave the
  profile.
- It is still discovered and reported: `list`, `sessions`, `show`,
  `which`, `doctor` and the picker show its account and its sessions
  (the picker and the monitor in a section of their own, first, since
  issue #68),
  marked as reserved (`"reserved": true` in the JSON of `list`, `which`
  and `show`). It cannot be given a config (`profiles.default.config` is
  rejected when `config.json` is loaded), and `apply` refuses it.
- What is reserved is the directory: a profile whose directory resolves
  to `~/.claude`, to somewhere inside it, or to the home directory
  (whose `.claude.json` is Claude Desktop's) is reserved under that name
  too (`profile.InDesktop`).
- Nothing in `config.json` can point a launch at another directory than
  its profile's: `launch.Build` sets `CLAUDE_CONFIG_DIR` and
  `CLAUDE_PROFILE` last, from the profile.
- `migrate` refuses to write through a link in the destination profile
  that leads into the reserved directory (`migrate.Request.KeepOut`).
- An inherited `CLAUDE_PROFILE=default` is not used, and the message
  that follows says so.
- Not covered: `claude-chrome` runs `claude auth status` and `claude
  --claude-in-chrome-mcp` in its caller's environment; with
  `CLAUDE_CONFIG_DIR` unset those use `~/.claude.json`.
- There is no key to switch this off, and a bare `claude`, which lands in
  `~/.claude` without this tool running, is not intercepted.

### Config directory handed to Claude

- `~/.claude` is never handed to Claude by this tool (see "`~/.claude`,
  the reserved profile"). Claude itself, run with `CLAUDE_CONFIG_DIR` unset, reads
  `~/.claude.json`; with the variable set to `~/.claude` it would read
  `~/.claude/.claude.json`, a different file. That is why the profile's
  account is read from `~/.claude.json`.
- For every other profile, `CLAUDE_CONFIG_DIR` is set to the profile
  directory and Claude reads `<dir>/.claude.json`.

### Account detection

- The account is `oauthAccount.emailAddress` from the profile's
  `.claude.json` (the file chosen by the rule above). The file is read on
  every invocation. A missing file or field means "not logged in".
- A profile may declare an expected account in the tool config. When the
  detected account differs, the picker and `list` mark the profile and every launch
  prints a warning on stderr. The launch still proceeds.

### Creating a profile

`claude-profile new <name> [--account <email>] [--config <config>]`:

0. Without `--config`, the config is the one named `<name>`, else the
   one named after its account (`--account`, else
   `profiles.<name>.account`), else the built-in `default`
   (`config.StartingConfig`;
   the account's config since issue #68, the owner, 8 December 2026:
   "Yes, account's config is the fallback"). The picker's chooser starts
   on the same one, and its row for an account's default profile that
   is not there yet (`+ create`) uses it. `claude-XXX` makes a missing profile only from the
   config XXX (`2026-12-07-names-and-configs-design.md`, section 1).
1. Refuses if the name is invalid, reserved or already exists.
2. Creates `~/.claude-<name>` with mode 0700.
3. Says which account to sign in with (`Logging in profile NAME (DIR)
   as ACCOUNT: sign in with that account.`, or `…: no account is set
   for it; the one you sign in with becomes its account.`; the account
   through `term.Printable`), then runs `claude auth login --claudeai
   [--email <email>]` with `CLAUDE_CONFIG_DIR` set to the new directory,
   its output on the user's terminal. Issue #91, the owner, 9 December
   2026: "the account name you are logging in as should be shown on the
   login to profile", and "the code should be hidden in the same way it
   is in claude profile (uses `*` except for the last 5 characters)".
   Claude Code 2.1.340 names no account itself (only in the URL's
   `login_hint`) and echoes the pasted code in full; it takes the code
   from a pipe, and asks again for one it does not take. So, where
   stdin is a terminal (`loginMasked`, `internal/cli/login.go`):
   - The login's stdin is a pipe from claude-profile. Its stdout and
     stderr are the terminal, as before.
   - The terminal is read key by key (`term.MakeKeys`: no echo, no line
     editing, no signals from keys, but its output processed as before,
     because Claude Code writes to it meanwhile; bracketed paste asked
     for), through `Deps.Keyboard` (`tui.OpenKeyboard`), which writes the
     echo on stdout, else stderr, whichever is a terminal. Neither being
     one, or the terminal not taking the mode, leaves the login reading
     the terminal itself, as before. *(Call: this session's.)*
   - `tui.ReadMasked` reads lines with the line editor of the picker
     (`lineEditor`, here holding 1000 characters, not 200, so that no
     code is cut), echoed as `*` for every character but the last 5,
     after the prompt on the same row: the place the line starts is
     saved (DECSC) when its first key comes. Rows are made below it (IND,
     then back up, then saved again) only when the line may need more of
     them than were made, counting from the row's last column, so a
     short code scrolls the prompt by at most a row. Each drawing goes
     back there, erases to the end of the screen, writes the line, and
     writes again what is before the cursor, which leaves the terminal's
     own cursor where it is in the line however it wrapped. The width
     is read once, when the reading starts: a terminal made narrower
     meanwhile may draw a long line out of place. What arrives in one
     read is drawn once (a paste is not drawn a character at a time). A
     paste is taken whole; control characters are dropped; Esc does
     nothing. *(Call: this session's.)*
   - Enter writes the line and `\n` to the pipe, ends the row, and
     starts a fresh line, for Claude Code asking again. When the reading
     ends with a line drawn and not entered, the row the cursor is on is
     ended where it is (not after the line: Claude Code may have written
     "Login successful" after it since, which going back would draw
     over), so that claude-profile's next words start a row of their own.
   - When the login ends, whatever ends it, the reading stops (within
     the tenth of a second the reader waits at a time) and the terminal
     is put back; also on a panic. The login runs in a process group of
     its own (`Deps.RunCtx`, `runGroup`), so that ending it ends what it
     started too (a wrapper that runs node without exec): Ctrl-C sends
     SIGTERM to the group, and SIGKILL to whatever of it is left 5 s
     later; the group is waited for until it is empty. new then fails
     with "login for profile NAME failed: it was stopped with Ctrl-C",
     exit 1, and takes back what it made as after any failed login.
     SIGTERM, SIGHUP, SIGINT and SIGQUIT (each unless the process started
     ignoring it; `loginSignals`) do the same ("it was stopped by
     SIGTERM"), and a second one, or one after Ctrl-C, sends SIGKILL at
     once. They are asked for before the terminal is changed and given
     back only after it is put back; one that arrived and was not taken
     fails the login too, so new goes no further. *(Call: this
     session's: before, Ctrl-C killed claude-profile and the login
     alike, leaving the directory.)*
   - Nothing of the code but its last 5 characters is shown, and it is
     written to the pipe and nowhere else: not printed, not logged, in
     no error. Typing or deleting a character at a time passes each one
     through the 5 shown, and a code of 5 characters or fewer is shown
     whole.

   Where stdin is not a terminal, it is the login's own, as before.
4. Reads the resulting account. When an account was expected
   (`--account`, the picker's account, else `profiles.<name>.account`,
   else the config's `account`) and it differs, compared without case,
   it is an error, not a warning. The owner, 8 December 2026: "After
   completing a login for a profile, the tool should validate it
   actually logged into the right account." Then:
   - Nothing after the login is done: no `config.json` record, no MCP
     servers or plugins, no launch; exit 1 for `new`, the picker's `+`
     and `claude-XXX` alike.
   - The wrong login is undone with Claude Code's own `claude auth
     logout` (`wrongAccount`), in the same `CLAUDE_CONFIG_DIR`, with the
     calling session's variables removed as for Claude Code's other
     commands that `new` runs (`toolEnv`; the login itself keeps the
     caller's environment, as it always did), no stdin, and its output
     on stderr. *(Call: the coordinating session's, the logout; this
     session's, its environment and output.)*
   - A logout that exits 0 is believed only when `.claude.json` then
     names no account; otherwise, as when it fails, the error says so
     and gives the logout command to run by hand. *(Call: the
     coordinating session's.)*
   - The directory stays, as after any login that wrote Claude's
     files. *(Call: the coordinating session's.)*
   - The error names the profile, the account expected and the one
     logged in, and ends with `howToFinish`: the login, with
     `--claudeai --email ACCOUNT` when there is an account (without
     one the text is as before; call: this session's), then `apply
     --config`.
   - That route checks the account too: `apply` on a profile with no
     config recorded refuses a login into another account than
     `profiles.<name>.account`, else the config's (exit 1, nothing
     changed), and on a match records the config and, as `new` would,
     the config's account. *(Call: the coordinating session's.)*
   - A launcher `claude-XXX` whose profile has no config recorded and is
     logged in to another account than that one (a logout that did not
     work) warns, with the commands that put it right (`howToRelogin`),
     and starts. *(Call: the coordinating session's.)*

   With no account expected, whatever the login gives is taken, and
   named.

## Tool config

`~/.config/claude-profile/config.json` (respects `XDG_CONFIG_HOME`, as
the slice units and the tmpfiles.d rule do). A relative path in an XDG
variable is invalid by the XDG Base Directory specification and is
ignored without a message (`internal/xdg`, the one place they are read
through): the directory is then the one used when the variable is unset.
The launcher changes to a session's directory before it writes the slice
units, so a relative `XDG_CONFIG_HOME` would put unit files in a project.
A missing file means all defaults. Unknown keys are an error. The one key
that configures nothing is `_comment`, at the top level: the note on who
writes the file, which every command that writes the file puts first
(see the picker's design, "Writing config.json"). It must be a string and
its text is ignored.

```json
{
  "accounts": ["me@example.com", "claude@example.com", "claude@example.org"],
  "claude_path": "",
  "tmp_dir": "~/.claude-tmp",
  "link_dir": "~/bin",
  "ignore_profiles": ["old"],
  "extra_profiles": {},
  "session_limits": {
    "MemoryHigh": "6G", "MemoryMax": "8G",
    "MemorySwapMax": "2G", "TasksMax": "4096"
  },
  "profiles": {
    "west-corp": {
      "account": "claude@example.org",
      "slice_limits": {"MemoryMax": "24G"},
      "session_limits": {}
    }
  },
  "configs": {
    "west-corp": {
      "from": "default",
      "account": "claude@example.org",
      "settings": {"model": "opus"}
    }
  }
}
```

- `accounts`: accounts the picker and `list` always show, even with no
  profile logged into them.
- `session_limits`, `slice_limits`: systemd resource-control properties,
  passed through by name. Only names in a fixed allow-list are accepted:
  `MemoryHigh`, `MemoryMax`, `MemorySwapMax`, `TasksMax`, `CPUQuota`,
  `CPUWeight`. Session limits merge in the order top level, profile.
- `configs` and `profiles.<name>.config`: see
  `2026-12-07-profile-configs-design.md`.
- `link_dir`: where `setup install` makes the `claude-XXX` launcher
  links, one per profile and per config, and removes those named after
  nothing (see "Setup").
- **Launch presets (removed).** `configs.<name>` used to be a launch
  preset: `profile`, `args` (placed before the user's arguments), `env`,
  `env_default`, `path_prepend`, `require_env`, `session_limits`, and
  before issue #19 `name_arg`. A symlink named after one launched it, as
  did `run --config`; the picker had a row for each; a session launched
  with one had `CLAUDE_PROFILE_CONFIG` and `CLAUDE_PROFILE_SET`, and a
  launch that chose its own profile took the recorded variables out
  again (`launch.StripInherited`). All of it is gone, decided in
  `2026-12-07-names-and-configs-design.md`, whose table says where each
  thing goes now. The keys are unknown keys with the ordinary error:
  none has a message of its own any more, `name_arg` included.
- A leading `~/` in any path is expanded to the home directory.

## Command line

The binary dispatches on the name it was invoked as.

### Invoked as `claude-profile`: management

With no arguments, it shows the picker (always, even with
`CLAUDE_PROFILE` inherited; see "The picker, or an error") and launches a
session in the choice exactly as `run --profile` would.
Where the picker cannot open it stops with the usage error that says how
to name a profile. Any
other first argument must be a command: an unknown one is a usage error and
is never passed to Claude, so a typo starts nothing. Bare `claude-profile`
or `claude-profile run` launches Claude.

- `list [--json]`: accounts, profiles, config directories, detected and
  expected accounts, and the configs a profile can be made from.
- `new [--account <email>] [--config <name>] <name>`, `apply`: see above
  and `2026-12-07-profile-configs-design.md`.
- `which [--json] <session-uuid | session-name | pid>`: the profile, config
  directory and account that own a session.
- `run [--profile <p>] [--window here | new] [--] <claude
  args>`: launch with an explicit selection; `--window new` in a new tmux
  window.
- `sessions`, `show`, `resume`, `goto`, `chrome`, `settings`: the picker's
  views and actions as commands. See
  `2026-12-06-profile-picker-design.md`.
- `inventory [--json] [PROFILE...]`: every profile's plugins, MCP
  servers, claude.ai connectors and skills against its config, as a
  column table or JSON, `✗` exactly where `doctor` reports a difference
  (every other difference under "Settings and files"); reads files only.
  See
  `2026-12-07-profile-configs-design.md`.
- `plugins update [--dry-run] [-v] [PROFILE...]`: see "Plugins".
- `setup install | status | uninstall`: per-user files, see "Setup".
- `doctor`: checks listed under "Doctor".
- `version`, `--version`, `help`.
- Not listed by `help`: `color` (the other spelling of `colour`);
  `completion bash`, which prints the bash completion script (any other
  shell is a usage error); and the two it calls, `__complete -- WORDS…`
  and `__complete-launcher NAME -- WORDS…`. See "Tab completion".

Exit codes follow `go-tmux-saver`: 2 for usage or configuration errors, 1 for
failures, otherwise Claude's own exit status (the process is replaced by
Claude).

### Invoked under any other name: launcher

`cli.RunMultiCall` goes by the base name of `argv[0]`:

| Run as | Meaning |
|---|---|
| a name starting `claude-profile` | The tool: its own commands and flags (`launch.IsToolName`). |
| `claude-XXX` | The profile XXX. Every argument goes to Claude. |
| anything else (`claude`, `cc`) | The profile is worked out ("Selecting the profile"). Every argument goes to Claude. |

The tool prints its name from a constant (`toolName`), never from
`argv[0]`: under `claude-profile-linux-amd64` its messages and the
commands they suggest still say `claude-profile`. `launch.IsClaudeProfile`
follows the same rule, so a `claude` on `PATH` that leads to a release's
file is not taken for Claude Code.

Every argument is passed to Claude unchanged, with no exception: a launcher
is `claude` with the profile chosen. The arguments Claude gets are
exactly the arguments given, so a positional
argument is Claude's prompt and `--name`, `-n`, `-p`, `--resume` and `--`
are Claude's own (the resume lookup reads `--resume`; it does not change
it). The launcher takes no argument as a session's name and adds none.
A name that does not start with `claude-` allows a
`claude` symlink earlier on `PATH`; `setup` never creates that one.

**`claude-XXX`** (`runLauncher`) is `run --profile XXX -- ARGS` through
the same function (`launchIn`), so the scope, limits, environment, checks
and refusals are the same, with two differences that follow from "the
name says which profile": an inherited `CLAUDE_PROFILE` was never read
when a profile is named, and the resume lookup is not made
(`launchOpts.named`), so a session in another profile is Claude's to
report and not a usage error. Nothing is remembered of it, at a terminal
either (`remembers`; section 3 of the names design: "The `claude-XXX`
items should not update the last profile used any time").

- XXX must pass `config.ValidProfileName`. `claude-tmp`, `claude-` and
  the like are usage errors (exit 2) that say the name names no profile;
  `claude-chrome` and a name starting `claude-chrome-`
  (`setup.IsChromeName`) are ones that say claude-chrome is another
  program. None of them is
  treated as `claude`. The packages ship `claude-chrome` as its own binary
  (`cmd/claude-chrome`), so this is reached only through a link or copy
  made by hand.
- The profile exists: launch. `claude-default` is refused as `run
  --profile default` is (it is `~/.claude`, reserved for Claude Desktop).
- No profile, and XXX is in `ignore_profiles`: usage error, as for `run
  --profile` (which says there is no such profile).
- No profile and a config XXX (`config.ConfigNamed`: the built-in
  `default` and `clean` count): `makeNamedProfile`. What `new` would
  refuse (`checkNewProfile`: `default`, a directory in the way) is a
  usage error first, and so is a help or version request, which makes
  no profile anywhere. Then, where the picker could be shown
  (`pickerTerminal`: stdin a terminal, a controlling terminal, `TERM` set
  and not `dumb`; the same rule as "remembered from a terminal", chosen
  because the login that follows needs the person who would answer the
  picker) and stdout and stderr are terminals too (`Deps.StdoutTTY`,
  `StderrTTY`: the login is done on them, and `$(claude-XXX -p …)` must
  not capture it), one line on stderr says the profile is being made, and
  `createProfile` is called exactly as `new XXX` calls it. An error from
  it is `new`'s error and exit status, and nothing is launched; that
  includes a profile that was made and logged in with part of its config
  failed. Without that terminal: a usage error naming `claude-profile
  new XXX`, and nothing is made.
- Neither: a usage error naming both, with the profiles and the configs
  there are.
- The profile exists, is not logged in, has no `profiles.XXX.config` and
  there is a config XXX (what `createProfile` leaves when the login fails
  after Claude wrote its files, or logged in to the wrong account and
  was logged out): a warning with `howToFinish`'s text, which is what
  `new` printed (its account is `profiles.XXX.account`, else the config
  XXX's: an `--account` given to `new` is not recorded, so it cannot be
  repeated here), and then the launch. A directory
  `~/.claude-XXX` that is not a profile (an interrupted login leaves one
  with only the config's files) is `checkNewProfile`'s refusal, for `new`
  and the launcher alike: it says to remove the directory and run `new`
  again, since nothing takes it over.

### Selecting the profile

First match wins:

1. `run --profile`, or the name of a `claude-XXX` launcher (after which
   2 to 4 are not looked at, and the resume lookup is not made).
2. Resume lookup, when the arguments name a session.
3. `CLAUDE_PROFILE` inherited from the environment (a launch from inside a
   wrapped session).
4. The picker, where it can open; otherwise a usage error (see "The
   picker, or an error").

Bare `claude-profile` gives no flags or arguments for 1 and 2, and
ignores 3 (an inherited `CLAUDE_PROFILE`): it always shows the picker.

If `run --profile` selected a profile and the resume lookup finds the
session only in a different profile, the launch stops with a usage error
naming both profiles. If nothing selects a profile and the picker cannot open, the
launch stops with a usage error that says how to name one and lists the
profiles.

A help or version request (`--help`, `-h`, `--version` or `-v` among the
arguments before any `--`: Claude Code's own spellings, it has no `-V`)
that reaches 4 does not open the picker and needs no terminal
(`profileForHelp`): it runs in the profile used last as the picker reads
it (`lastSeen`: this terminal's record in `last.json`, else the
machine's), when that one can still be started in, else in the first
profile that can. The
names design says "then `default`"; that is `~/.claude`, reserved for
Claude Desktop, and nothing is started there, so it is the first usable profile
instead, and with none the picker's rule applies. `last.json` is read and
not written. A flag given as another option's value
(`--append-system-prompt -v`) is taken for a request too: the scan keeps
no list of Claude's value options, which would go stale.

### Resume lookup

- Triggered by `--resume <v>`, `--resume=<v>` or `-r <v>` where `<v>` does not
  start with `-`. `--resume` with no value and `--continue` do not name a
  session, so they do not trigger it.
- UUID: glob `projects/*/<uuid>.jsonl` in every profile. Each hit is resolved
  with `EvalSymlinks` and attributed to the profile whose real directory
  contains it, so the back-symlinks under `~/.claude/projects` point at their
  true owners. Hits that resolve to the same file count once.
- Name: match against `name` in each profile's `sessions/*.json` registry
  (running sessions), then against the names recorded in transcripts.
  Claude Code writes a session's name into its transcript as
  `{"type":"custom-title","customTitle":"<name>","sessionId":"<uuid>"}` and
  `{"type":"agent-name","agentName":"<name>","sessionId":"<uuid>"}` records,
  repeated with every turn, so the last one in the file is the current name
  (checked 2026-11-19 against `ac-issues`, `bl-coordinator` and a
  `/rename`d session on Claude Code 2.1.327). Only the last 256 KiB of each
  transcript is read, to keep a lookup across thousands of transcripts fast;
  a session whose newest name record is further back than that is not found
  by name, and the launch falls to the picker.
- One owning profile: use it. None, or more than one: fall to the picker,
  which says so in its title. Where the picker cannot open, stop with the
  usage error, which says so first.
- The `resume` and `goto` commands (not `run -- --resume`, `which` or
  `migrate`, where the value goes on to Claude Code or names what is
  moved) also take the title Claude Code generated for a session: see
  "Generated titles" in the picker's design.

### The picker, or an error

Decided by the owner on 7 December 2026 (issue #27): "Drop the numbered
menu functionality. It should error, exit 2 if it would need to open the
TUI because the correct information is not provided", and "An interactive
menu should not be opening when stdin is not a terminal."

When nothing selects a profile, the choice is made in the full-screen
picker, which also shows each profile's sessions and resumes them: its
design is `2026-12-06-profile-picker-design.md`. There is no other
chooser. The numbered menu that used to stand in for the picker (without
a real terminal, with `TERM=dumb`, or with `CLAUDE_PROFILE_MENU=plain`) is
removed, and that variable does nothing.

- The picker opens only when all of these hold, checked in this order
  (`pickerTerminal`): stdin is a terminal (`Deps.StdinTTY`); `TERM` is set
  and is not `dumb`; `/dev/tty` opens (`Deps.OpenTTY`) and is a terminal.
  The first is the owner's rule: `claude-profile </dev/null` and `echo 2 |
  claude-profile` have a controlling terminal, and still must not be
  given a full-screen program.
- Otherwise nothing is asked, nothing is started and nothing is
  remembered. It is a usage error (exit 2):
  `a profile must be named: the profile picker cannot open (<reason>).
  Use claude-profile run --profile NAME, or set CLAUDE_PROFILE=NAME
  (profiles: <names>)`.
  - `<reason>` is `stdin is not a terminal`, `TERM is not set`, `TERM is
    dumb` or `there is no terminal`.
  - For bare `claude-profile`, which ignores an inherited
    `CLAUDE_PROFILE`, the second way is written `CLAUDE_PROFILE=NAME
    claude-profile run`.
  - For arguments that name a session to resume, which an inherited
    `CLAUDE_PROFILE` is not read for either (step 3 of the choice), the
    variable is not offered at all: `Use claude-profile run --profile
    NAME -- --resume <session> (profiles: <names>)`. `<session>` is as
    given, or a quoted Go string when it has anything in it but letters,
    digits, `-`, `.` and `_`.
  - `<names>` never includes `~/.claude` (`default`); with no other
    profile it is `none yet: make one with claude-profile new NAME`.
  - What the launch found on the way is put in front: that no profile has
    the session to resume, that several have it, or that the inherited
    `CLAUDE_PROFILE` is not used, because it is `default` (`~/.claude`) or because it
    names no profile (`The inherited CLAUDE_PROFILE=<value> is not used:
    there is no such profile.`, the value with its control characters
    made spaces, `term.Printable`). The picker, where it opens, shows the
    same sentence.
- A failure of the picker itself, once it has its terminal (the terminal
  cannot be put in raw mode, a write fails), is not the caller's mistake:
  exit 1, `the profile picker: <error>`.
- The groups the picker shows (`internal/menu.Build`): detected accounts,
  then pinned accounts with no profile, then "not logged in". Within a
  group: each profile, and "new profile
  under this account". `list` prints the same groups. The picker lays
  them out differently (issue #68; the owner's decisions of 8 December
  2026 are quoted in `2026-12-06-profile-picker-design.md`):
  `~/.claude` first, under a heading of its own, and not under its
  account; each account's default profile (named as the account) first in
  its account, marked `⌂`, or, where there is none and the address can
  be a profile's name, a row that makes it. `list` and `list --json`
  keep `menu.Build`'s order: their order is an interface.
- The row used last is where the picker starts: this terminal's, else
  the machine's (stored in `$XDG_STATE_HOME/claude-profile/last.json`).
  Both are stored for every launch through `claude` or `claude-profile`
  typed at a terminal that reads the profile, however it was chosen, and
  never for `claude-XXX` (the picker's design, "Enter, Enter", has the
  rule and the terminal's identity), and only once nothing can refuse the
  launch any more, so one that cannot launch (a temp directory that
  cannot be made) is not where it starts next. `new X`, `apply X` and
  `settings X` typed at a terminal store X too, once they have done it.
- Nothing is asked on the terminal once the picker has given it back: a
  launch chosen there is built from the arguments given, as one that does
  not go through the picker is.
- `migrate` with no session named follows the same rule (the owner, 7
  December 2026: "the numbered questions should no longer exist, it should
  use the proper tui or require items provided on the command line if not
  running in a terminal"). Its numbered questions on `/dev/tty` are
  removed. Where `pickerTerminal` gives a terminal it shows a full-screen
  picker of its own (`tui.Migrate`, from `internal/cli/migrate_pick.go`);
  anywhere else it is a usage error (exit 2) that says what to give. Its
  design is in `2026-12-05-session-migrate-design.md`, "Picking".
- So claude-profile asks nothing in a typed line: every question it has
  is a full-screen picker's.

## Launch

0. The starting environment is the caller's, whatever chose the profile.
   Nothing is taken out of it: there is no record of what an outer launch
   set, since a launch sets only what step 2 lists, and sets it again.
   A new profile's login (`new`, or the picker's "new profile") runs in
   the caller's environment with the new profile's `CLAUDE_CONFIG_DIR`;
   the `claude plugin` and `claude mcp` commands of `new` and `apply` run
   without the calling session's own variables (`CLAUDECODE`,
   `CLAUDE_CODE_*`; `toolEnv` in `internal/cli/configs.go`).
1. Resolve the real Claude binary: `claude_path` if set, otherwise the first
   `claude` on `PATH`, then `~/.local/bin/claude`, then `~/.claude/local/claude`
   (`launch.FindClaude`, shared with claude-chrome), passing over any that
   resolves to claude-profile.
2. Build the environment: `CLAUDE_CONFIG_DIR` per the rule above, `CLAUDE_PROFILE=<name>`,
   `CLAUDE_CODE_TMPDIR` and `TMPDIR`, and `CLAUDE_CHROMES` (the profile's
   Chromes; removed when it has none). Nothing else is set or removed.
3. Print the expected-account warning if it applies.
4. Make sure the slice unit files are current (see below).
5. Replace the process with:

   ```
   systemd-run --user --scope --collect --quiet --same-dir
     --slice=<profile slice> --description="Claude <profile>"
     -p <session limits...> -- <claude> <user args>
   ```

   `systemd-run --scope` runs the command as the calling process, so the
   terminal, PID and exit status behave as with a direct launch.

- If the process is already inside a scope under the same profile slice, the
  tool execs Claude directly rather than nesting a second scope.
- `CLAUDE_PROFILE_NO_CGROUP=1` skips the cgroup and execs Claude directly,
  with a warning. Without it, a failure to start the scope is an error.

### cgroup layout

```
user@<uid>.service/claude.slice
  claude-<profile>.slice        one per profile, slice_limits
    run-….scope                 one per session, session_limits
```

- Profile names are escaped as `systemd-escape` does (`slice.Escape`, a
  pure function tested against the real program's output), so a dash in a
  name does not create an extra slice level and an `@` does not make the
  unit a template's instance: `work` is `claude-work.slice`, `my-work` is
  `claude-my\x2dwork.slice`, `me@example.com` is
  `claude-me\x40example.com.slice` (a dot is valid in a unit name and
  stays). The kernel shows the escaped name in `/proc/<pid>/cgroup`, which
  is what a launch compares with to see that it is already inside.
- Slice units are files in `~/.config/systemd/user/`, each starting with a
  "managed by claude-profile" marker line. The tool rewrites a file only if
  it carries the marker, and runs `systemctl --user daemon-reload` after a
  change. A file without the marker is left alone and reported.
- Limits given as percentages are resolved by systemd when the unit is
  loaded; they do not follow later changes in RAM from the balloon driver.

### Temp directory

- `CLAUDE_CODE_TMPDIR` and `TMPDIR` are both set to `tmp_dir`, one directory
  shared by all profiles, created with mode 0700. Claude adds
  `claude-<uid>/<project>/<session>` beneath it.
- The tool refuses a `tmp_dir` that is on tmpfs or where
  `<tmp_dir>/claude-<uid>` is longer than 44 bytes, the limit documented by
  the `hook-block-tmp-creation` plugin. This is why there is no per-profile
  level: `~/.claude-tmp/west-corp/claude-1000` is 45 bytes.
- `setup install` writes a user `tmpfiles.d` rule that removes entries
  untouched for 14 days.
- Programs that hard-code `/tmp` are not stopped. Measured on this machine:
  tmpfs pages are charged to the writing cgroup, so the session's memory
  limit caps such writes, killing the writer at the limit and leaving the
  partial file behind. Every unprivileged way of blocking `/tmp` outright
  (Landlock or seccomp via `no_new_privs`, user namespaces, `PrivateTmp` or
  `BindPaths` in a user service) breaks `sudo` inside the session, so a hard
  block is deferred.

## Setup

`claude-profile setup install` is run once by each user on each host: the
package has no install script, and nothing else runs it. Launches through
claude-profile keep the slice units current afterwards; sessions started
any other way do not. It is idempotent and writes only per-user files:

- `claude.slice` and one `claude-<profile>.slice` per discovered profile;
- `claude-profile-plugins-update.timer` and `.service` in the same
  directory (`setup.PluginsUpdateUnits`; `ExecStart` is the program's
  path with `%` and `$` doubled, quoted when it holds a space, refused
  when it holds a line break), under the same marker rule. The path
  (`pluginsUnits`) is `Self` when its file name starts with
  `claude-profile`, else the path it was run by (`Deps.Argv0`, found on
  `PATH` when it has no slash) when that has such a name and resolves to
  `Self` (a packaged link to a file named otherwise); with neither the
  units are `not written`, exit 1, and doctor's note says why (under any
  other name the program is a launcher, and the service would start
  Claude). The timer is enabled with `systemctl --user enable --now`
  after the `daemon-reload` only when its file was just written (made, or
  changed by a new version): a timer the user disabled stays off, and
  doctor's note then gives the command that enables it; see "Plugins";
- the `tmpfiles.d` rule and the temp directory;
- the launcher symlinks in `link_dir` (`launcherLinks`, `setup.SyncLinks`):
  `claude-XXX`, pointing at this binary, for each discovered profile that
  is not reserved and each config in `config.json`, under both spellings
  of a name that is an address (`claude-me@example.org` and
  `claude-me-example-org`). `link_dir` is made
  when there is a link to make and it is missing. Not linked: the
  reserved profile (`~/.claude`, under any name) and a
  name in `ignore_profiles`, which such a launcher would only refuse; the
  built-in configs `default` and `clean`, which every machine has (a
  profile called `clean` gets its link as a profile); and anything whose
  link would be named `claude-profile…`,
  `claude-chrome`, `claude-chrome-…` or `claude-tmp`
  (`setup.LinkName`; the first and the last are a guard, since no
  profile or config can have such a name): a profile or config that gets
  no link for that reason alone (`chrome`, `chrome-x`) is listed as
  `no link` by `install` and `status`, which is no failure. `claude` itself is never made.
- A path under a link's name that is not a symlink resolving to this
  binary (a file, a link to another program or to another copy of this
  one) is never replaced: it is reported as `not managed`, the rest is
  done, and the exit status is 1, as for a unit file that is not ours.
- It removes the links of its own that are named after nothing: a
  symlink named `claude-<x>` (not one that starts `claude-profile`:
  such a link is the tool under another spelling, is never its own, and
  is left alone and not listed) that resolves to this
  binary, where `<x>` is neither a discovered profile's name nor a
  config's, the built-in `default` and `clean` included. One where `<x>`
  is one of those and that `install` does not make (`claude-clean`,
  `claude-default`) is left as it is and reported as kept. An own link
  named `claude-chrome`, `claude-chrome-…` or `claude-tmp` is removed whatever profiles
  there are, with a note on its line: such a launcher can only fail. `claude`, a
  regular file, a link to another program and a link under any other
  name are left alone.

`setup status` reports what differs and exits 1 for a link that `install`
would make or remove. `setup uninstall` stops and disables the plugins
update timer when its file is ours (a failure there is a warning), then
removes only files that carry the marker, the symlinks `install` makes and the ones it would remove; a kept
link stays. `doctor` has no check for the links (it had none for the
preset links): `setup status` is the check.

`link_dir` is read before anything is written or removed. One that
cannot be read (a file, no permission) is a warning on stderr for all
three, which then leave the links out and do the rest; a link that
cannot be made or removed is an error reported after the rest is done.

Beside each launcher link of its own (`completionLinks`: one `SyncLinks`
made, found already there, or kept; not one reported `not managed`),
`install` writes a bash completion file of
the same name in `setup.CompletionDir` (`$BASH_COMPLETION_USER_DIR/completions`,
the first directory when it lists several, else
`$XDG_DATA_HOME/bash-completion/completions`, else
`~/.local/share/bash-completion/completions`), under the marker rule
(`setup.SyncCompletions`): it sets `_claude_launcher_bin` to the
program's path while that is executable, evals `completion bash` (run by
that path, else by the `claude-profile` on `PATH`) unless the script is
loaded already, and registers the link's name only when the script's
function is there (a Tab never says "function not found"). The path is the one the plugins update service runs
(`toolProgram`); without one no file is written, and the line `not
written` says why (exit 1). Its own files named `claude-*` for any other
name are removed. When `link_dir` cannot be read no completion file is
written or removed. `status` reports them with the links;
`uninstall` removes its own `claude-*` files there.

## Tab completion

`claude-profile completion bash` prints one script (embedded,
`internal/cli/completion.bash`) for `claude-profile`, `claude-chrome`
and the launchers. The package ships it as
`/usr/share/bash-completion/completions/{claude-profile,claude-chrome,claude}`;
setup writes the per-link files above. Each completion function reads
`COMP_LINE` up to the cursor as bash does (`_claude_profile_line`; not
`COMP_WORDS`, which bash splits at `=`, `:` and `@`): the words with
their quotes and backslashes taken out, which it passes to a hidden
command, and what readline will replace in the last one: after its last
`COMP_WORDBREAKS` character, from the `@` itself for `@` (bash keeps it
in the text it replaces), and after an open quote. It turns the answer,
one candidate per line, into `COMPREPLY`: each without the part readline
keeps, then backslash-quoted with `printf %q`, or as it is inside an open
quote, which readline closes. `__file__` and `__dir__` ask for file and
directory names (`compgen`). A redirection (`>`, `>>`, `<`, `<>`, `<<`,
with a descriptor before it, `2>`, and its target attached or not) is
left out of the words, and when the cursor is in its target the
function completes file names itself (`compgen -f` of the whole word,
`-o filenames`) and asks no program: `COMP_LINE` holds the line as typed,
redirections included. `<(…)` and `>(…)` are text of a word, up to their
closing parenthesis, and quoted digits before `>` are a word, not a
descriptor. After `&>`, `&>>`, `>|` and `>&` bash completes the file names
itself and never calls the function, nor for a flag later on such a line
(`2>&1 --mo`): it takes `&` and `|` as the start of a command. The tests
type on a real interactive bash on a pseudo-terminal, with and without
bash-completion (which takes `@` out of `COMP_WORDBREAKS`).

- `claude-profile __complete -- WORDS…` completes against `profileTable()`;
  `claude-chrome __complete -- WORDS…` against `chromeTable()`;
  `claude-profile __complete-launcher NAME -- WORDS…` against
  `claudeTable()`, Claude Code 2.1.346's commands and flags kept by hand
  (also in mithro/rcfiles `bash/include/claude-completion`; nothing reads
  `claude --help`). `run`'s words after `--` or its first positional are
  Claude's too.
- A launcher is never run for a Tab: the script calls `claude-profile`
  (the one on `PATH`, else `/usr/bin/claude-profile`; for a launcher,
  `_claude_launcher_bin` first, set by setup's files, while it is
  executable) with the launcher's name as NAME. NAME
  `claude-XXX` completes the sessions of the profile XXX after
  `--resume`/`-r` (none when XXX names no profile); any other name every
  profile's.
- The names are read when Tab is pressed (`liveSource`): profiles,
  configs and accounts from `load`, Chromes from `config.json`, sessions
  from `resume.Refs` (the registries' IDs and names, each transcript's ID
  and the name and agent name in its last 256 KiB, found without
  splitting it into lines). It writes nothing and starts no Claude. A
  failure (no `HOME`, a `config.json` that does not load) gives no names
  and no error: commands and flags still complete, exit 0, nothing on
  stderr.
- The engine is `internal/completion` (`Complete`): a table of commands
  (flags, positional arguments, subcommands, `Pass` for a command line of
  another table) and a source of names. A command whose flags Go's flag
  package parses takes them only before its first argument (`FlagsFirst`:
  after it every word is an argument, and no flag is offered); `colour`,
  `new`, claude-chrome's commands and Claude's take them anywhere. A flag
  the command does not take ends completion: nothing is offered. Claude's
  table (`claudeTable()`) is the exception: it is kept by hand, so its
  commands are `Lenient` and a flag they do not list (a newer Claude's,
  or short flags run together, `-pc`) is passed over. Tests
  hold `profileTable()` and `chromeTable()` to the registered commands,
  the flags their summaries name, the flags their flag sets take, and
  `FlagsFirst` to where each command takes a flag.

## Doctor

Reports pass or fail for: the real Claude binary is found; `systemd-run
--user` works; `cpu`, `memory` and `pids` are delegated to the user manager;
the temp directory exists, is not tmpfs and is short enough; the slice units
and the `tmpfiles.d` rule are current, saying "not set up" when none of the
files exist and "out of date" (naming each missing or differing file)
otherwise; the cleanup timer is enabled ("not enabled") and active; each
profile's detected account against its expected account; each profile
with a recorded config against that config (`--configs`). The plugins
update timer is `ok` when its two files are current and it is active;
otherwise it is a note, and only when a profile that is not reserved has
a plugin `plugins update` would update (`note  the plugins of profile
work are not updated by the timer: …`): a launch works without it. Each
remembered failed reinstall is a note too (`note  profile work: plugin
ID is not reinstalled until its marketplace's copy changes: …`).

"claude command" says what running `claude` starts (`launch.FindClaude`
without passing over claude-profile). When it is not claude-profile,
sessions started that way get no scope, limits or temp directory: a
warning, or a failure when `config.json` sets `session_limits` or
`slice_limits` (`config.File.ConfiguredLimits`; the default session limits
alone do not count). Missing or stale slice units name the `slice_limits`
that do not take effect. `list` repeats both as warnings on stderr, with its
output and exit status unchanged.

## Plugins

Claude Code's plugin auto-update is off wherever its auto-updater is
(`DISABLE_AUTOUPDATER=1`, which the owner's managed settings set on every
machine because its lock sweep froze sessions on a busy host), and where
it is on it runs inside a session after the first message, so that
message sees different plugins (issue #76). `plugins update` replaces it,
run outside every session by the hourly timer `setup install` writes
(`OnCalendar=hourly`, `Persistent=true`, `RandomizedDelaySec=15min`;
the service `Type=oneshot`, `Nice=10`, `TimeoutStartSec=15min`). The
owner: "Plugins can be updated any time": it does not wait for a
profile's sessions to stop, and a running session gets the new plugins
when it restarts. The service runs in the user manager's environment
(`environment.d`, `systemctl --user import-environment`), which must
give `claude` its `PATH` and, for marketplaces cloned over ssh,
`SSH_AUTH_SOCK`.

- **Which profiles.** Those named (`lookup`; the reserved profile is
  refused as `apply` refuses it), else every profile that can be started
  in (`usableProfiles`: not the reserved one, not a twin). A profile
  whose `.claude.json`, `.credentials.json`, `plugins/` or an entry of
  `plugins/` is a link (`sharedPluginStore`, shared with `apply`) is left,
  with a line on stderr and no failure.
- **Which plugins.** The entries of `plugins/installed_plugins.json` in
  `user` scope (`internal/plugins.Installed`). Skipped, and listed with
  `-v`: `NAME@synced` (Claude Code syncs those from the account itself),
  `project`, `local` or `managed` scope (an entry with `projectPath`:
  `claude plugin update --scope project` has to run in that project), and
  `NotOffered` ones: the marketplace's clone is there and no longer lists
  the plugin, where `claude plugin update` can only fail, which would
  fail every hourly run. A marketplace not in `known_marketplaces.json`
  is not that: Claude Code resolves its plugin directory
  (`…@anthropic-plugin-directory`, whose entries carry
  `directoryRepositoryKey` and `gitCommitSha` and versions like
  `0.7.0-b457032858f4`) without it, so such a plugin is `Unknown`. A profile with none runs nothing.
- **The comparison comes first.** `claude plugin marketplace update` once
  per profile (a failure is reported and the plugins are still looked
  at). Then `plugins.Compare` compares each installed copy
  (`installPath`) with the marketplace's clone as just refreshed:
  - a string source (a directory of the clone, under `metadata.pluginRoot`
    when set, and never outside the clone): every file and link by
    relative path and SHA-256 (or link target), with `.git`,
    `__pycache__`, `.in_use` and `.orphaned_at` left out at any depth.
    On this machine (9 December 2026) that found one real case, a plugin
    at 2.0.23 whose marketplace copy had eight changed and two new files,
    and nothing else once `__pycache__` was left out;
  - an object source with `sha`: that commit against the copy's
    `gitCommitSha`;
  - anything else (`url`, `github` or `git-subdir` followed at a branch,
    `npm`, `command`, an unreadable clone, a marketplace not in
    `known_marketplaces.json`): `Unknown`.

  `Comparison.Offered` names what the marketplace offers: `files
  <sha256 over the tree>` or `commit <sha>`.
- **What runs.** `claude plugin update ID --scope user` only for
  `Unknown`, or where the marketplace's version (the plugin's
  `plugin.json`, else its entry) is not the installed one; a new version
  in `installed_plugins.json` afterwards is the change reported (`work: ID
  OLD -> NEW`), and the same version is compared again. A reinstall for
  `Differs` with the same version. Nothing for `Same`. On this machine
  (a dry run, 9 December 2026) that is 20 `claude` processes a run, 7
  marketplace refreshes and 13 plugins that cannot be compared (11
  `superpowers-marketplace` ones, followed at a branch, and 2 from the
  plugin directory), where it was about 170, one per plugin; so
  `TimeoutStartSec` stays at 15 minutes.
- **The reinstall.** `claude plugin uninstall ID --scope user
  --keep-data`, `claude plugin install ID --scope user` (never `-y`: a
  plugin that needs a command confirmed fails instead). Uninstall drops
  the plugin's `enabledPlugins` entry and install sets it `true`, so
  `restoreEnabled` puts the old entry back only when the entry is `true`
  now and was something else: another value now was set since (by hand,
  by a session) and is left, with a line on stderr. When that entry is
  all that differs, `settings.json` is written back byte for byte as it
  was, in the mode it had; when something else in it changed meanwhile,
  only `enabledPlugins[id]` is set in the file as it is now
  (`setEnabledEntry`: every other key kept in its order, two spaces a
  level as Claude Code writes it), in its mode now. Always a temporary
  file renamed over it, never through a link. A profile whose `settings.json` is a link gets no
  reinstall (the base is only ever read): a line on stderr each run, no
  failure. The copy is compared again: one that still differs is a
  failure. An install that fails after the uninstall says `UNINSTALLED`
  and gives the command.
- **A reinstall cut short.** Before the uninstall, a record (profile
  name and directory, plugin ID, `settings.json`'s bytes, whether it
  existed, its mode, whether the marketplace was in
  `known_marketplaces.json`) is written, 0600, to
  `plugins-update-pending/<hash>.json` in the state directory, and
  removed once the install and the restore are done. A run stopped in
  between (the unit's timeout, Ctrl-C) or whose install failed leaves it;
  each run, before anything else and for any profile, finishes every
  record it finds (`finishPending`): the install if the plugin is not
  installed, then the restore. A record that can never be finished is
  removed, said as a failure once, rather than failing every run: its
  profile is gone, its marketplace's clone no longer lists the plugin
  (`NotOffered`), or the marketplace was known and has left
  `known_marketplaces.json`. `--dry-run` lists them (`would be installed
  again`, or `settings.json would be put back` where the plugin is
  installed) and removes nothing. `doctor` notes each record
  (`doctorPending`).
- **A reinstall that failed is not retried blindly.** A failed uninstall
  or install, or a copy that still differs afterwards, is remembered in
  `plugins-update-failed.json` (profile directory, ID, `Offered`, why,
  when). While the marketplace offers the same, the plugin is not
  reinstalled again: a line on stderr each run and a `doctor` note, no
  failure. A different `Offered`, a new version, or the copy found the
  same as the marketplace's forgets it; so does naming the profile on
  the command line (`retry`: a run by hand tries again). The file is
  written as each entry changes, not at the end, so a run cut short keeps
  it. At the end of a real run, entries whose profile directory is gone,
  or whose plugin is no longer installed in user scope and has no
  reinstall record waiting, are dropped (`prune`). A file that does not
  parse is a warning: it is read as empty and written anew at once;
  `doctor` says the same as a note.
- **Output.** stdout: one line per plugin changed, `PROFILE: ID OLD ->
  NEW` or `PROFILE: ID VERSION reinstalled (same version, new content)`;
  with `-v` also `unchanged`, `content not compared (why)` and the skips.
  stderr: failures, `claude-profile: PROFILE: …`, and what is left
  undone for a reason that is no failure. Exit 1 when any step failed;
  the other plugins and profiles still go on. No `--json`: `apply` and
  `setup`, the other commands that change profiles, have none.
- **`--dry-run`** runs no `claude`, needs none, and takes no lock: it
  compares with the clones as last fetched, reporting `would be updated`
  where the marketplace gives another version, `would be reinstalled`
  where the files differ, and, with `-v`, `would be checked by claude
  plugin update` for `Unknown` (with no version guessed).
- **Environment.** Each `claude` gets `toolEnv`: the caller's
  environment, the profile's `CLAUDE_CONFIG_DIR`, without `CLAUDECODE`
  and `CLAUDE_CODE_*`; stdin is not a terminal.
- **The state directory and the lock.** `~/.local/state/claude-profile/`
  from `HOME` alone (`pluginsStateDir`), not `XDG_STATE_HOME`: the
  timer's environment and a shell's may set that differently, and both
  must find the same lock and records. A real run holds an exclusive
  `flock` on `plugins-update.lock` there; a run typed while the timer's
  runs waits for it, saying so on stderr.

## Interfaces for other tools

- `CLAUDE_PROFILE` in the environment of every wrapped Claude process.
- `claude-profile which <session-uuid | session-name | pid>`. A PID is
  resolved from `CLAUDE_CONFIG_DIR` in `/proc/<pid>/environ`.
- `claude-profile list --json`.
- `claude-profile run --profile <p> -- --resume <id>` as the stable way to
  resume in a known profile.
- `claude-profile sessions --json`, `show --json` and `inventory --json`.

The JSON output of `which` and `list` is documented in the README and
covered by tests, since later work in other repositories depends on it.

## Code layout

- `cmd/claude-profile/main.go`: one line into `cli.RunMultiCall`.
- `internal/cli`: dispatch, flag parsing, the only package that reads the
  process environment and arguments.
- `internal/config`: load and validate `config.json`.
- `internal/profile`: discovery, account detection, creation.
- `internal/resume`: argument scanning and session lookup.
- `internal/menu`: the groups (for `list` and the pickers) and the state
  the profile picker remembers. It asks nothing: `Prompt`, the line asked
  for after the picker, went with `name_arg`.
- `internal/tui`, `internal/term`, `internal/tmux`, `internal/sessions`,
  `internal/inventory`: the picker and what it reads (see its design).
- `internal/launch`: environment, `systemd-run` argument list, exec.
- `internal/slice`: unit naming, escaping, rendering, sync.
- `internal/plugins`: reads `installed_plugins.json`,
  `known_marketplaces.json` and a marketplace's `marketplace.json`, and
  compares an installed copy with the marketplace's; runs nothing.
- `internal/setup`: install, status, uninstall, doctor checks.
- `internal/completion`: tab completion's engine (see "Tab completion").

Each package takes its inputs (home directory, environment, readers,
writers, an exec function) as parameters so it can be tested without
touching the real home directory.

## Error handling

- Errors print as `claude-profile: <message>` on stderr and are wrapped with
  `%w`.
- A broken `config.json` stops every command except `help` and `version`.
- An unreadable or malformed profile `.claude.json` makes that profile "not
  logged in" with a note in `list` and `doctor`; it never stops other
  profiles from working.
- The tool never writes inside a profile directory except to create it in
  `new`. It writes `config.json` only for `chrome PROFILE CHROME` (and the
  picker's Chrome chooser), for `colour ACCOUNT` (an account's colour:
  the picker's design, "Setting an account's colour") and to record a
  profile's config, keeping the rest of the file.

## Testing

- Table tests over fixture trees under `testdata`: profile directories with
  and without logins, the special case of `~/.claude`, back-symlinked project
  directories, session registries, transcripts.
- `internal/launch` tests assert the exact environment and `systemd-run`
  argument list through an injected exec function.
- The picker's choices, and those of `migrate`'s picker, are tested in
  `internal/cli` through the real pickers on a pseudo-terminal
  (`pickerRun`, and `pickerSteps` where each screen is read before it is
  answered); whether stdin is a terminal comes from `Deps.StdinTTY`. The
  runs where a picker cannot open need no pseudo-terminal and do not skip
  with those that do.
- `setup` tests run against a temporary home directory.
- One opt-in test (build tag `systemdlive`) starts a real scope with a fake
  `claude` and reads back its cgroup limits.
- CI: `go vet`, `gofmt` check, `go test -race`, the release-assets test, and
  the per-suite install test asserting `claude-profile version`.

# claude-profile

Launch [Claude Code](https://claude.com/claude-code) in the right **profile**
(a Claude Code config directory with its own login) for the right
**account**, inside a resource-limited systemd user scope, with its temp
files on disk instead of a RAM-backed `/tmp`.

- `claude-work` is Claude in the profile `work`: the name the program is
  run as says which profile, and every argument goes to Claude.
- `claude-profile run -- --resume <id>` finds which profile owns the session
  and launches it there.
- `claude-profile migrate` moves or forks a session into another profile,
  with its history (`claude-profile move` and `claude-profile copy` for
  short).
- With nothing to go on, it shows a picker: the profiles, grouped by the
  account each is logged into and in that account's colour, with what is
  running, suspended and resumable in each. Bare `claude-profile` always
  shows it.
- **Configs** say what a new profile starts with (settings, plugins,
  `CLAUDE.md`, links, the account to log in with). `doctor` says when a
  profile no longer matches its config, and `apply` brings it back.

## Two profiles to know

You can make as many profiles as you like, and call them what you like
(`work`, `personal`). Two have a meaning of their own:

- **An account's default profile** is the one named after the account:
  for the account me@example.com it is the profile `me@example.com`, and
  `claude-me@example.com` is Claude in it (once `setup install` has made
  that command: see [Once per user on each
  host](#once-per-user-on-each-host)). Each account can have its own: the
  picker lists it first under the account and, where it is missing, offers
  to make it (a few addresses cannot have one). See
  [An account's default profile](#an-accounts-default-profile).
- **`~/.claude`** is where Claude Desktop works, and Claude Code when it is
  started without claude-profile. claude-profile shows its account,
  settings, plugins and sessions beside those of your profiles, and starts
  nothing in it. See [What `~/.claude` is for](#what-claude-is-for).

In lists, commands and the configuration, `~/.claude` goes by the name
`default`. That name is never an account's default profile: see
[The name `default`](#the-name-default).

## Install

```
sudo install -d -m0755 /etc/apt/keyrings
curl -fsSL https://mith.ro/go-claude-profile/go-claude-profile.gpg | sudo tee /etc/apt/keyrings/go-claude-profile.gpg > /dev/null
echo "deb [signed-by=/etc/apt/keyrings/go-claude-profile.gpg] https://mith.ro/go-claude-profile/trixie/ ./" \
  | sudo tee /etc/apt/sources.list.d/go-claude-profile.list
sudo apt update
sudo apt install claude-profile
```

The suites are `trixie`, `forky` and `sid`, plus `raspbian-trixie` and
`raspbian-forky`; use the one matching your system in the `deb` line.

The repository's signing key has the fingerprint
`6A47 8172 4FC0 437B 3E27  FD1B 3CB5 E140 AE63 2FE8`.

`claude-profile version` prints the version without the suite suffix.

Every push to `main` is a build: it publishes the packages to the apt
repository and creates a GitHub Release tagged `build-<version>`. The
`vX.Y` tags are made by hand.

### Once per user on each host

The package installs the programs only: it has no install script, and could
not write each user's files if it had. Every user who runs Claude on the
host runs, once:

```
claude-profile setup install
claude-profile doctor
```

`setup install` writes the slice units (which carry `slice_limits`), the
timer and service that update plugins (see [Updating
plugins](#updating-plugins)) and the `tmpfiles.d` rule that cleans the
temp directory, enables `systemd-tmpfiles-clean.timer` and
`claude-profile-plugins-update.timer`, makes the launcher symlinks, and
writes a bash completion file for each of them (see [Tab
completion](#tab-completion)).
Until it has run, `slice_limits` do nothing, the temp directory is never
cleaned and no plugin is updated. Run it again after adding a profile or a config, or changing
`slice_limits`, `tmp_dir` or `link_dir`; `doctor` says which unit files
are not set up and which are out of date, and `setup status` says the same
of the links.

**The launcher symlinks.** In `link_dir` (`~/bin` unless the configuration
says otherwise; it is made if there is a link to put in it) `setup
install` makes one symlink to claude-profile per profile and per config in
the configuration, named `claude-XXX`: run under that name, the program is
Claude in the profile XXX (see [Usage](#usage)). A config's link is
how its profile gets made the first time. `link_dir` must be on `PATH` for
the names to be typed as commands. A profile or config named as an address
gets a link under both [spellings](#two-spellings-of-an-address):
`claude-me@example.org` and `claude-me-example-org`, and either is kept
while the profile or config is there.

- No link is made for [`~/.claude`](#what-claude-is-for) (nothing is
  started there), for a name in `ignore_profiles`, or for the
  built-in config `clean` (unless there is a profile
  called `clean`). None is ever named `claude-chrome` or starts
  `claude-chrome-` (the other program, and its release files), so a
  profile or a config called `chrome` or `chrome-x` has no link:
  `install` and `status` list it as `no link` with the command to use,
  `claude-profile run --profile`, and that is no failure. (None starts
  `claude-profile` either: no profile or config can have such a name.) And `claude` itself is not made: that
  link shadows the real program, and is the deliberate step
  [below](#make-claude-run-claude-profile).
- A file, a link to another program, or a link to another copy of
  claude-profile that is already there under a link's name is never
  replaced: it is listed as `not managed`, the rest is done, and `install`
  and `status` exit 1 until it is moved away.
- A symlink in `link_dir` named `claude-<x>` that leads to this
  claude-profile is taken for one `setup install` made, unless it is
  named `claude-profile…` (anything that starts so): that one is the tool
  under another spelling, and is left alone and not listed.
  A link of its own is removed when `<x>` is no longer a profile's name
  nor a config's.
  A `claude-chrome`, `claude-chrome-…` or `claude-tmp` that leads to
  claude-profile is removed whatever profiles there are (a profile called
  `chrome` too): under those names the program only fails, and the line
  that lists it says so.
  One that someone made for a name `install` gives no link (`claude-clean`
  for the built-in config, `claude-default`) is left and listed as `kept`.
  Nothing else is touched: not `claude`, not a file, and not a link to
  claude-profile under a name that does not start with `claude-`.
- `setup status` lists what `install` would link, remove and keep, changes
  nothing, and exits 1 when a link is missing or would be removed. `setup
  uninstall` removes the links `install` makes and the ones it would
  remove, and leaves the `kept` ones.
- Each launcher link of its own (made, already there, or `kept`; not one
  listed as `not managed`) gets a completion file of the same name (see
  [Tab completion](#tab-completion)), and its file for any other name is
  removed; when `link_dir` cannot be read, none is written or removed.
  `status` lists them as the links, and exits 1 when one is missing, out
  of date or would be removed; `uninstall` removes them.

`link_dir` is looked at before anything is written. If it cannot be read
(it is a file, or a directory you may not read), `install`, `status` and
`uninstall` say so in a warning, leave the links out and do the rest.

### Make `claude` run claude-profile

claude-profile only governs the sessions it starts. A session started with
Claude Code's own `claude` (the native installer puts it in
`~/.local/bin/claude`) gets no scope, no limits and no temp directory. To
make a plain `claude` go through claude-profile, put a symlink named
`claude` to it in a directory that comes before Claude Code's on `PATH`.

`~/bin` does not work as it is on Debian: the default `~/.profile` puts
`~/.local/bin` ahead of it. Use a directory of its own, put first on `PATH`
in `~/.profile` for login shells and in `~/.bashrc` for non-login ones:

```
mkdir -p ~/.local/claude-profile/bin
ln -s /usr/bin/claude-profile ~/.local/claude-profile/bin/claude
echo 'PATH="$HOME/.local/claude-profile/bin:$PATH"' >> ~/.profile
echo 'PATH="$HOME/.local/claude-profile/bin:$PATH"' >> ~/.bashrc
# then, in a new shell:
command -v claude    # must print the symlink
claude-profile doctor
```

The `~/.bashrc` line must come after any line there that puts
`~/.local/bin` first on `PATH`; Claude Code's installer advises adding one.
Appending, as above, does that, unless such a line is added later.

- Leave `~/.local/bin/claude` alone: Claude Code's installer and updater
  rewrite it. claude-profile finds the real Claude past the symlink (see
  `claude_path`).
- A hard link to claude-profile works too; a copy is not recognised as
  claude-profile.
- Without the symlink, start sessions with bare `claude-profile` (the
  profile picker) or `claude-profile run` instead.

`doctor`'s "claude command" line says what `claude` runs. When it is not
claude-profile that is a warning, and a failure if the configuration sets
`session_limits` or `slice_limits`, which then do not take effect.

### Tab completion

bash completes the commands, their flags and the names they take:

- `claude-profile`: its commands and their flags, and the profiles,
  configs, accounts, sessions (IDs and names) and Chromes the arguments
  name, read when Tab is pressed.
- `claude-chrome`: its commands and flags, and the Chromes the configuration
  names.
- The launchers `claude`, `cc` and `claude-XXX`: Claude Code's own
  commands, flags and the values some of them take (`--model`,
  `--permission-mode`, `--effort`, …), and after `--resume` or `-r` the
  sessions of the profile the launcher is for: XXX's for `claude-XXX`,
  every profile's for any other name. The list of Claude Code's commands
  is kept by hand, for Claude Code 2.1.346: nothing runs `claude --help`.

A Tab never runs a launcher: the script asks `claude-profile` itself, by
that name (the one on `PATH`, else `/usr/bin/claude-profile`), and that
reads files only. A Tab that fails offers nothing and prints nothing.

A name completes whole whatever it holds: `show me@ex` gives
`show me@example.com`, `--profile=wo` gives `--profile=work`, and a
session named `fix the build` completes as `fix\ the\ build`, or inside
a quote you opened (`'fix the b` gives `'fix the build'`).

After a redirection, Tab completes file names, on any of these lines:
`claude -p "…" > out<Tab>`, `< pro<Tab>`, `2>er<Tab>`, `>> lo<Tab>`.
The redirection is not an argument, so `claude -p x > out.md --eff<Tab>`
still gives `--effort`. After `&>`, `&>>`, `>|` and `>&` bash completes
the file names itself, but no flag completes later on such a line
(`claude -p x 2>&1 --mo<Tab>`): it reads `&` and `|` as the start of
another command, and does not ask this completion.

The package installs the script for bash-completion as
`/usr/share/bash-completion/completions/claude-profile`, `claude-chrome`
and `claude`: bash-completion loads it on the first Tab after one of those
names. `setup install` writes one file per `claude-XXX` link of its own in
`$XDG_DATA_HOME/bash-completion/completions/` (by default
`~/.local/share/bash-completion/completions/`; `$BASH_COMPLETION_USER_DIR/completions`
when that is set), named like the link: the launcher's Tab asks the
`claude-profile` that ran `setup install`, or the one on `PATH` once that
file is gone. Its first line is the "Managed by
claude-profile" marker: only a file with it is rewritten or removed, and
another file of that name is listed as `not managed`.

`cc` and other launcher names you link by hand get nothing. Add these
lines to `~/.bashrc` (for another name, change the last word): the
script is loaded the first time Tab is pressed after `cc`, from
claude-profile itself, so they work with the package's lazily loaded copy
and without the package alike.

```
_cc_complete() {
    declare -F _claude_launcher_complete >/dev/null ||
        eval "$(claude-profile completion bash)"
    _claude_launcher_complete "$@"
}
complete -F _cc_complete cc
```

Without the package (a release's binary, or a build from source), load
the script for the other names in `~/.bashrc` too:

```
eval "$(claude-profile completion bash)"
```

`claude-profile completion bash` prints the script; bash is the only
shell (any other name is a usage error, exit 2).

### Build from source

```
make build      # ./claude-profile and ./claude-chrome
```

## Usage

| Command | What it does |
|---|---|
| `claude-profile` | Show [the picker](#the-picker), even inside a session (where `CLAUDE_PROFILE` is set): start or resume a session in the choice, as `run --profile` would, or go to one that is running. Where the picker cannot open (stdin is not a terminal, or there is no terminal), a usage error (exit 2) that says how to name a profile and lists them. Any other first word that is not a command is a usage error: it is not passed to Claude. |
| `claude-profile run [--profile P] [--window here \| new] [--] [claude args]` | Launch Claude; with `--window new`, in a new tmux window. When the picker is shown, `--window` is where it starts sessions until Tab says otherwise. |
| `claude-profile sessions [--profile P] [--state S] [--limit N] [--json]` | The sessions of every profile (or one): running, suspended and past. `--state` is `active` (running and suspended, the default), `running`, `suspended`, `past` or `all`; `--limit` is how many past ones per profile (10; 0 for all). In the last column, `~` is before a title Claude Code generated: the session has no name of its own. |
| `claude-profile monitor [--once \| --json \| --html [--output FILE] \| --serve [--listen ADDR]] [--no-open] [--sample DURATION]` | What every running session and Chrome uses, against its limits, with its Claude Code version, remote control, Chrome and tmux window: see [The monitor](#the-monitor). Bare, a screen that is read again every 5 s while its terminal has the focus and every 15 minutes while it has not; `--once` prints one reading as a table, `--json` as JSON and `--html` as a page it opens in the browser, with CPU rates measured over `--sample` (1 s; 0 for none); `--serve` serves that page on this machine, read again every 5 s while it is looked at: see [The monitor as a page](#the-monitor-as-a-page). |
| `claude-profile global-monitor [--no-local] [--once \| --json \| --html [--output FILE] \| --serve [--listen ADDR]] [--no-open] [--sample DURATION] [--timeout DURATION] [MACHINE…]` | The monitor of several machines in one table, each under its heading, the others read over ssh: see [Several machines: global-monitor](#several-machines-global-monitor). The machines are the ones named, else those of `machines.json`; this machine comes first unless `--no-local`. Its forms are the monitor's. `global-monitor --report` is what it runs on each machine. |
| `claude-profile show [--json \| --expected \| --expected-global] PROFILE` | One profile: its account, sessions, Chromes, remote control, settings file, plugins, skills, MCP servers, and its claude.ai connectors (`on` or `denied`) and synced plugins (see [claude.ai connectors and synced plugins](#claudeai-connectors-and-synced-plugins)). With `--expected`, the `settings.json` keys its settings files give, merged, as JSON, and with `--expected-global` the `.claude.json` keys (see [What a profile should have](#what-a-profile-should-have-show---expected)). |
| `claude-profile inventory [--json] [PROFILE...]` | Every profile's plugins, MCP servers, claude.ai connectors and skills (or those of the profiles named), each against the profile's [config](#configs): one row per thing, one column per profile, a mark and the version in each cell; `✗` exactly where `doctor` reports a difference, and every other difference it reports under "Settings and files". It reads files only, and starts no `claude`. Exit 0 even when a profile differs from its config (`doctor` is the check that fails). See [What each profile has](#what-each-profile-has). |
| `claude-profile resume [--window here \| new] <session-uuid \| session-name \| generated-title>` | Resume a session in the profile that owns it, from the directory it was started in. A session that is running is refused, with where it runs. A session that is suspended is resumed where it waits: Enter is sent to its `claude-resume` placeholder in its tmux pane (no claude-suspend needed, no Claude started), after checking the pane still runs the placeholder; it says `resumed NAME`, or on stderr why not (exit 1). A name is one given with `/rename` or `--name`; when no session has that name, it is tried against the titles Claude Code generated (see [below](#names-and-generated-titles)). |
| `claude-profile goto <session-uuid \| session-name \| generated-title \| pid>` | Go to the tmux window a running or suspended session is in. A name is one given with `/rename` or `--name`, else a generated title, as for `resume`; only the running and suspended sessions' titles are tried. |
| `claude-profile suspend <session-uuid \| session-name \| generated-title \| pid>` | Suspend a running session in its tmux pane, through go-tmux-saver's `claude-suspend` (which must be on `PATH`). It prints `suspended <session>`; it exits 1 with claude-suspend's reason on stderr when the session is busy, waiting, has a draft or a dialog open, or is not in a tmux pane, and when its profile is the one reserved for Claude Desktop. Just before claude-suspend runs, the session is found again: if it no longer runs, or runs as another process (it was restarted), nothing is suspended and the reason says so; if claude-suspend reports it suspended another session than this one, it exits 1 with `the pane held another session: suspended <id>, not <session>`. The screens' `z`, `R` and `m` do the same, so a session shown seconds ago that has since ended never has another one in its pane suspended in its place. |
| `claude-profile restart <session-uuid \| session-name \| generated-title \| pid>` | As `suspend`, and the session starts again at once (`claude-suspend --restart`), picking up the installed Claude Code and the profile's current settings. Prints `restarted <session>`. |
| `claude-profile limits <session-uuid \| session-name \| generated-title \| pid> [PROPERTY=VALUE…]` | A running session's own limits, live. Bare, it prints the five it can be given (`MemoryHigh`, `MemoryMax`, `MemorySwapMax`, `CPUQuota`, `TasksMax`) as in force on its scope, beside its profile's slice's. With pairs it sets them on its scope with `systemctl --user set-property --runtime` until the session ends (they are not kept: the next session starts with `session_limits` again), and prints `limits of <session>: K=V …`. A value is a size with `K`, `M`, `G` or `T` (`2g` is `2G`; a bare number is refused, as it would be bytes: `MemoryMax=5` would stop Claude at once), a whole percentage for `CPUQuota` (`150%` is one and a half CPUs), a whole number for `TasksMax`, or `infinity` (`max` is read as `infinity`); nothing with a space in it (`2 G`, `150 %`). Each has a floor: `MemoryHigh` and `MemoryMax` at least `64M`, `TasksMax` at least `16`, `CPUQuota` at least `1%`; `MemorySwapMax` may be `0` (no swap). A refusal names the form expected and the floor. The slices' own limits in the [configuration](#configuration) are read as before. A session with no scope of its own is refused, exit 1, with why: one started outside claude-profile, one started from inside another session (its scope is shared), and one that was started inside a scope by a process still in it (`its scope is <scope>, which it was started inside (by PID <pid> <name>); limits there would apply to that too`: a tmux server started from another Claude puts the sessions in its panes in that Claude's scope). Its own is a scope that none of the processes above it (its parent, the parent's parent, and so on) is in, whatever systemd named it; what it starts itself, and what it leaves running behind it, do not count; a pair that is not `PROPERTY=VALUE`, an unknown property or a value that does not parse is a usage error, exit 2. A value above the slice's is set, and has no effect beyond the slice's, which holds for all of the profile's sessions together. |
| `claude-profile chrome PROFILE [CHROME]` | Show a profile's Chromes, or make CHROME its default (edits `config.local.json`). |
| `claude-profile colour ACCOUNT [VALUE] [--light HEX] [--dark HEX] [--xterm N]`<br>`claude-profile colour ACCOUNT --next`<br>`claude-profile colour [ACCOUNT] --show [--json]`<br>`claude-profile colour`<br>`claude-profile colour ACCOUNT --clear` | Set, show or remove an account's colour (edits `config.local.json`). VALUE is one hex value or one xterm number, from which the other values are made, or a colour's name (`green`), which gives all three; `--next` gives the first named colour no other account has; with none, at a terminal, the colour is chosen from a list. `color` is the same command. See [Setting an account's colour](#setting-an-accounts-colour). |
| `claude-profile settings [--path] PROFILE` | Open the profile's `settings.json` in `$VISUAL` or `$EDITOR` (split into words as a shell would, so a path with a space may be quoted; no shell is run); `--path` prints where it is. |
| `claude-profile list [--json]` | Accounts, profiles and their config directories, then the [configs](#configs) a profile can be made from (the built-in `clean`, then the configuration's), each with what it has besides its settings files. Warns on stderr when limits set in the configuration cannot take effect (the slice units are not set up, or `claude` is not claude-profile); the output and exit status are unchanged. |
| `claude-profile which [--json] <session-uuid \| session-name \| pid>` | The profile, config directory and account that own a session or a running Claude. |
| `claude-profile migrate [--move \| --copy] [--to P] [--from P] [--allow-limited-retention] [--dry-run] [--json] [session-uuid \| session-name]` | Move a session to another profile (never into `~/.claude`), or fork it there; with no session, choose it and whatever else was not given in a full-screen picker, or, where that cannot open, a usage error (exit 2) that says what to give (see [Migrating a session](#migrating-a-session)). |
| `claude-profile move [--to P] [--from P] [--allow-limited-retention] [--dry-run] [--json] [session-uuid \| session-name]`<br>`claude-profile copy [--to P] [--from P] [--allow-limited-retention] [--dry-run] [--json] [session-uuid \| session-name]` | `migrate --move` and `migrate --copy`, under shorter names. They take every other flag of `migrate`, and neither `--move` nor `--copy`. |
| `claude-profile new [--account EMAIL] [--config NAME] NAME` | Create `~/.claude-NAME`, give it a config (the one named NAME when there is one, the built-in `clean` included, else the one named after its account, `--account` or `profiles.NAME.account`, else the one `default_config` names, unless `--config` names another; with none of these a usage error: see [Configs](#configs)) and run Claude's own login in it, for `--account`, else for the account the configuration already gives the profile (`profiles.NAME.account`), else for the config's `account`. If the login ends in another account than that one (compared without case), `new` logs it out again (`claude auth logout`), records nothing, adds no MCP server or plugin and exits 1, naming both accounts and how to finish the profile: see [Configs](#configs). An `--account` that is not an email address, or a config that does not exist, is a usage error. |
| `claude-profile apply [--config NAME] [--dry-run] PROFILE` | Set what a profile's settings files and config give, and change no other setting; with `--config NAME`, those of that config, which is then recorded for it. `--dry-run` prints what would change, with the diffs, and changes nothing (exit 1 when there is something to do). A profile with no config recorded is changed only when it is logged in to the account it is for (exit 1 otherwise). See [Setting the managed keys](#setting-the-managed-keys-apply). |
| `claude-profile import [--file PATH] [--for PROFILE] [--drift] PROFILE [KEY...]` | Copy the values PROFILE has now of the KEYs (`settings:model`, `global:mcpServers.NAME`), or with `--drift` of every managed key it has otherwise than its settings files say, into the last of its settings files, or the listed one `--file` names; with `--for`, into another profile's. Prints the file and the keys, never a value. See [Copying a value into the files](#copying-a-value-into-the-files-import). |
| `claude-profile plugins update [--dry-run] [-v] [PROFILE...]` | Update the plugins of the profiles named, or of every profile but `~/.claude`: refresh the marketplaces, compare each plugin's copy with the marketplace's, update one with a new version, and reinstall one whose files changed without a new version. One line per plugin changed; `-v` also lists the ones left as they are, and why. `--dry-run` compares with the marketplaces as last fetched, and fetches and changes nothing. Exit 1 when anything failed. See [Updating plugins](#updating-plugins). |
| `claude-profile remote status [--json] --unit UNIT PROFILE`<br>`claude-profile remote watchdog --unit UNIT [--strikes N] [--probe HOST:PORT] PROFILE`<br>`claude-profile remote refresh --unit UNIT [--force-after DURATION] PROFILE` | Look after the Remote Control server (`claude remote-control`) that the systemd user unit UNIT runs in PROFILE: say what it is doing, restart it when it holds no connection while the network is up, and bring its profile and its Claude Code up to date. For timers; claude-profile installs neither them nor the unit. See [A Remote Control server](#a-remote-control-server). |
| `claude-profile setup install \| status \| uninstall` | Per-user files: slice units, the plugins update timer, the temp-dir cleanup rule, one `claude-XXX` launcher symlink per profile and per config in `link_dir`, and a bash completion file for each link (see [Once per user on each host](#once-per-user-on-each-host)). |
| `claude-profile completion bash` | Print the bash completion script (see [Tab completion](#tab-completion)). Not listed by `help`. |
| `claude-profile doctor [--configs=fail\|warn\|skip]` | Check that launching will work, that each profile matches its config and settings files (see [Checking](#checking-doctor); `--configs=warn` reports a difference without failing, `skip` leaves the check out), that the configuration loads and no `config.json` of an older version is left, that `setup install`'s files are there and current ("not set up" or "out of date"), that the plugins update timer runs (a note, only when a profile has plugins), the plugins whose reinstall failed (a note), that `claude` runs claude-profile (see [above](#make-claude-run-claude-profile)), and that each account Chrome matches its profiles' accounts (a purpose Chrome of another account is a note: it names the purpose; with a warning for a Chrome whose account is neither in `accounts` nor logged in to any profile); it notes each running session on an old or deleted Claude Code (see [Sessions on an old Claude Code](#sessions-on-an-old-claude-code)). |

**The name the program is run as says what it is.** The package installs
it as `claude-profile`; the other names are symlinks to it.

| Run as | Meaning |
|---|---|
| `claude-profile`, or any name that starts `claude-profile` (`claude-profile-linux-amd64`, `claude-profile.new`) | The tool: the commands and flags above. A release's file works as it was downloaded (`./claude-profile-linux-amd64 list`). Whatever it was run as, it calls itself `claude-profile` in what it prints. |
| `claude-XXX` | Claude in the profile XXX. Every argument goes to Claude. |
| any other name (`claude`, `cc`) | Claude in a profile that is worked out (see [How the profile is chosen](#how-the-profile-is-chosen)). Every argument goes to Claude. |

Under the last two it is a launcher: it passes every argument to Claude,
unchanged and in the order given, and takes none for itself.
`claude-work "fix the bug"` gives Claude the prompt, as `claude "fix the
bug"` does, and `--name`, `-n`, `-p`, `--resume` and `--` are Claude's
own.

**`claude-XXX`** is `claude-profile run --profile XXX -- ARGS` under a
shorter name: the same scope, limits, environment, checks and refusals.
XXX is anything a profile can be called, an address included
(`claude-me@example.com`).

- `CLAUDE_PROFILE` in the environment is not looked at: `claude-work`
  typed inside a session of `home` starts in `work`.
- A session that `--resume` names is not looked for in the profiles: the
  arguments go to Claude as they are, and if the session is in another
  profile it is Claude that says it has none. (`claude --resume ID` and
  `claude-profile resume ID` are the ones that find the profile.)
- **No profile XXX, and a config XXX** (in the configuration, or the built-in
  `clean`): at a terminal it says so in one line, makes the profile as
  `claude-profile new XXX` does (the config XXX, Claude's own login for
  the config's `account`, both recorded in `config.local.json`), and then starts
  Claude in it with the arguments given. If the profile is not made (the
  login fails, is abandoned or ends in another account than the config's,
  or a step of the config fails) nothing is
  started and the exit status is `new`'s. "At a terminal" is the picker's
  rule (stdin is a terminal, there is a controlling terminal, and `TERM`
  is set and not `dumb`), and stdout and stderr are terminals too: the
  login is done on them, so `x=$(claude-XXX -p …)` and
  `claude-XXX -p … | jq` make nothing. Anywhere else nothing is made: it
  is a usage error (exit 2) that says which of these is missing and names
  the command, `claude-profile new XXX`. A help or version request
  (`--help`, `-h`, `--version`, `-v` before any `--`) makes no profile
  either, at a terminal too: the same usage error.
- **A profile XXX that looks unfinished** (nobody is logged in to it, no
  config is recorded for it, and there is a config XXX: what a login that
  failed part-way, or one into the wrong account, leaves) is started all
  the same, after a warning that says how to finish it: log it in (for
  the account `profiles.XXX.account` or the config XXX names, when one
  does: `--claudeai --email ACCOUNT`), then `claude-profile apply --config
  XXX XXX` (`apply` refuses a profile that is not logged in), which
  records `profiles.XXX.config` in `config.local.json`; recording that by hand
  stops the warning too. Only the login recorded in `.claude.json`
  (`oauthAccount`) counts, so a profile that authenticates another way
  is warned of until its config is recorded. A `.claude.json` that
  cannot be read gets no warning (`doctor` says why). One with no
  config recorded that is logged in to another account than that one (a
  logout after a wrong login that did not work) is started too, after a
  warning that names both accounts and says how to put it right: log it
  out, log it in with `--email`, then `apply --config XXX XXX`. If the login was interrupted earlier still (Ctrl-C), what is
  left is `~/.claude-XXX` with only the config's files: not a profile, so
  `claude-XXX` and `claude-profile new XXX` both refuse (exit 2, "already
  exists and is not a profile"). Nothing takes that directory over:
  remove it and run `claude-profile new XXX` (or `claude-XXX`) again.
- **Neither a profile nor a config XXX**: a usage error (exit 2) that
  says so and lists the profiles and the configs. Nothing is made, even
  when the configuration gives XXX an account (`profiles.XXX.account`) that
  has a config of its own: `claude-XXX` makes a profile only from the
  config XXX. `claude-profile new XXX` uses the account's config.
- `claude-default` would be Claude in `~/.claude`, which
  [has the name `default`](#the-name-default): refused, as
  `run --profile default` is. It is not the way to an account's default
  profile: that is `claude-me@example.com`, the account's name. A name in
  `ignore_profiles` is refused too.
- `claude-chrome` is another program and `tmp` is not a profile's name
  (`~/.claude-tmp` is the temp directory): claude-profile run under
  `claude-chrome` or a name that starts `claude-chrome-` (a release's
  file of that program), `claude-tmp`, or any other `claude-…` name that
  could not be a profile's, is a usage error (exit 2). Such a name is
  never taken for `claude`.
- A name that starts `claude-profile` is the tool, and never a launcher.
  That cannot clash with a profile: no profile's or config's name starts
  with `profile` (see [Profiles and accounts](#profiles-and-accounts)).
  The messages name
  commands as `claude-profile …` whatever the file is called: with only
  `./claude-profile-linux-amd64`, type that name in their place.

`setup install` makes the `claude-XXX` symlinks (see
[Once per user on each host](#once-per-user-on-each-host)); one made by
hand works the same.

### How the profile is chosen

1. `run --profile`, or the launcher's own name: `claude-XXX` is the
   profile XXX, and 2 to 4 are not looked at.
2. For `--resume <id>`, `--resume=<id>` or `-r <id>`: the profile that owns
   that session, by UUID or by session name.
3. `CLAUDE_PROFILE` inherited from the environment (a launch from inside a
   wrapped session), used only when no profile was chosen by 1 and the
   arguments do not name a session to resume (2).
4. [The picker](#the-picker), when stdin is a terminal and there is a
   terminal to show it on. Otherwise nothing is asked and nothing is
   started: the launch stops with a usage error (exit 2) that says to name
   the profile (`claude-profile run --profile NAME`, or `CLAUDE_PROFILE`)
   and lists the profiles.

A launch that only prints Claude's help or version (`--help`, `-h`,
`--version` or `-v` among the arguments, before any `--`) and gets as far
as 4 asks nothing: the answer is the same in every profile. It runs in
the profile used last (this terminal's, else the machine's: see below),
else in the first profile by name, and needs no terminal. The picker is
not opened, and what was used last is not changed. (`~/.claude` is never the one: nothing is started there. With
no other profile, 4 applies.) The arguments are scanned without knowing
which of Claude's options take a value, so `-h` or `-v` given as another
option's value (`--append-system-prompt -v`) counts as such a request
too.

If `run --profile` picked a profile but the resumed session belongs to
another one, the launch stops with an error naming both.

Bare `claude-profile` gives no flags or arguments for 1 and 2, and
ignores 3 (an inherited `CLAUDE_PROFILE`): it always shows the picker.
There, a choice becomes the one Enter repeats next time only once its
launch could be built.

### The picker

Bare `claude-profile`, and any launch that has to ask which profile, shows
a full-screen picker:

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

- **Left:** first `~/.claude`, in a section of its own ("Claude Desktop
  (~/.claude)") and under its name, `default`, with the account it is
  logged in to on the line below it (and any other name for the
  directory: see [What `~/.claude` is for](#what-claude-is-for)); then the
  accounts, each in its colour (the one the status line and the Chrome
  themes use), with their profiles and "+ new profile". Beside a
  profile: sessions running (a bold red `◐` when one is waiting for an answer or a
  permission, else a yellow `●` when one is busy, else a green `◐` when all
  are idle), `‖` suspended, `▲` running on another Claude Code
  version than the installed one, or on one whose file has been deleted
  (see [Sessions on an old Claude Code](#sessions-on-an-old-claude-code)).
  A session's row has `▲` (yellow) after the version when it is not the
  installed one, and `!` (red) when its file has been deleted.
- **[An account's default profile](#an-accounts-default-profile)**, the
  one named as the account (`me@example.org` for the account
  me@example.org, or its
  [dashed spelling](#two-spellings-of-an-address), `me-example-org`),
  is the first row of its account, marked `⌂`. (The picker's own texts
  call it "the account's own profile".) The row that creates it creates
  `~/.claude-me@example.org`, the address as the row shows it. An account
  with none has the row all the same, dim, saying `+ create`: Enter there creates it, as
  `claude-profile new --account me@example.org me@example.org` does
  (from the config named after it when there is one, else the one
  `default_config` names, else one you choose: see [Configs](#configs)), logs it in to the account and
  starts a session in it. Every listed account has the row (logged in to some profile, or in
  `accounts` in the configuration), except one whose address cannot be a
  profile's name (one with an upper-case letter, a `+` or a `_`, or one
  that starts with `profile`, which is reserved), one in `ignore_profiles`, and one for
  which a profile of that name exists logged in to another account or to
  none (it is listed there); "not logged in" has none.
- **Right:** the highlighted profile's actions and its sessions: running
  ones (`●` busy, `◐` idle, dim when idle for more than 15 minutes), then
  suspended ones (`‖`: a tmux pane waiting at go-tmux-saver's
  `claude-resume` placeholder, or claude-teleport's), then past ones (`○`),
  newest first. `window` is the tmux window (`session:window` when it is
  in another tmux session), `⇄` a remote-control session attached. A
  narrow terminal drops columns (the version, the state's word, then the
  directory) rather than the session's name; the borders say how many
  rows are out of sight. A session is listed under the name it was given
  (`/rename`, `--name`); one without a name under the title Claude Code
  generated for it, after a `~`; one without either under its last prompt,
  in quotes.
- **Enter, Enter repeats the last use.** The cursor starts on the profile
  used last in this terminal (else on the one used last anywhere); Enter
  goes into it, onto what was done there last (New session, or the newest
  session that can be resumed); Enter again does it. "Used last" is the
  last launch through `claude` or `claude-profile` typed at a terminal,
  however its profile was chosen: see
  [What "used last" is](#what-used-last-is).
- **Nothing waits and nothing jumps.** The screen is drawn at once; what
  takes time (sessions, tmux windows, titles, `claude --version`) fills
  in where a dim `·` held its place.

| Key | Does |
|---|---|
| ↑ ↓ (`j` `k`), PgUp PgDn, Home End | Move. |
| Enter, → on a profile | Into the profile. ← or Esc goes back; Esc on the left quits. |
| Enter on `⌂ … + create` | Create the account's default profile, log it in and start a session in it (see above). → does nothing there, as on "+ new profile". A name that cannot be used (a directory in the way) is refused there, with the reason. |
| `1`-`9` | That profile (`~/.claude`, listed as `default`, has no number, and an account's default profile still to be created has none). |
| `n` / `N` | A new session: where the Tab switch says / in a new tmux window. |
| `r` | On a past session, resumes it at once. On a suspended one it resumes it where it waits, as the menu's resume does (no claude-suspend needed; a session with no tmux pane says `no tmux pane`). On a profile or a running session it moves the cursor onto the newest past session. |
| Enter on a session | Opens the session's menu: `w` go to its tmux window, `z` suspend and `R` restart (through go-tmux-saver's `claude-suspend`, needed for them: without it they say `needs claude-suspend`; `R` on a suspended session resumes it as `r` does, with no claude-suspend, and says `restarted <session>`; a session with no tmux pane says `no tmux pane`; a profile reserved for Claude Desktop refuses them), `r` resume, `L` limits, `m` move (see [Moving a session from the screens](#moving-a-session-from-the-screens)). The first item is what Enter did before the menu, so Enter, Enter goes to a running or suspended session's window, or resumes a past one from the directory it was started in. An item that cannot be done yet is faint, with why (`needs claude-suspend`, `no tmux pane`), and choosing it only says so. On a session the same letters work without the menu. Esc closes it. `L` (running sessions only) opens the limits form over the screen once their values are read: one line a property, as `MemoryHigh    6G        (slice infinity)`, the value in force on the session's own scope and its profile's slice's. ↑↓ move between the lines, typing changes the cursor's value (Backspace, Ctrl-U clears it), Enter sets what was changed as `claude-profile limits` does, until the session ends, and Esc leaves with nothing set. A value that does not parse is marked `✗`, why is on the footer, and Enter waits for it; one above the slice's is marked `! above the profile's limit` (`!` on a narrow screen) and is still set. A session with no scope of its own opens no form: the footer says why. The form and what it sets are one action: no other starts until it is left or done. The form closes, as the menu does and with its notes, when its session ends or changes state or pane; values read after you have moved on (a menu on another session, or typing a name or a filter) open no form, and the footer says `not opened (you moved on)`. Enter on the profile or `r` and then Enter resumes at once, as before. An action chosen from the menu runs in the background: the screen stays, says on its footer what was done or why not, and reads everything again. While one runs, another is refused with what runs and on what (`busy: restart on <session>`), not queued, and nothing leaves the picker (`q`, Ctrl-C, Esc on the left, a launch, going to a window, resuming a past session, a profile's settings): they say the same until it is done. On a short screen the menu shows as many items as fit, the chosen one among them, with `↑` and `↓` in its bottom border where there are more. |
| `s` | Open the profile's `settings.json` in `$VISUAL` or `$EDITOR`; the picker comes back when the editor closes. |
| `c` | Choose the profile's default Chrome. One logged in as another account than the profile is shown in yellow, and choosing it says so. |
| `p` | The profile's plugins (on, off, installed), skills, MCP servers, marketplaces, claude.ai connectors (on or denied) and whether plugins synced from claude.ai are on. |
| `+` | A new profile under the account the cursor is in: type its name, choose its [config](#configs) (the cursor starts on the config named after the profile when there is one, the built-in `clean` included, else on the one named after the account, else on the one `default_config` names, which is what `new --account ACCOUNT NAME` without `--config` takes; with none of them, on `clean`, the first; Esc goes back to the name), and Claude's login runs, for the account. A name that cannot be used is refused there, with the reason. When part of the config fails, the failures are printed and no session is started. A login into another account than the one the profile is for is refused as `new` refuses it (logged out again, nothing recorded or added, no session, exit 1). |
| `?` | Every key, and what each symbol means. |
| `/` | Filter the sessions. |
| Tab | Start sessions in this window, or in a new tmux window (remembered). |
| Ctrl-R | Load everything again. |
| `q`, Ctrl-C | Quit: no session is started, nothing is printed, and the exit status is 1. |

A name after `+` and a filter after `/` are typed with a cursor, which
is drawn where it is, and the keys of a shell's line: ← →, Home End
(Ctrl-A Ctrl-E) move, Alt-B Alt-F (Ctrl-← Ctrl-→) move by a word;
Backspace and Delete delete a character, Ctrl-U and Ctrl-K to the start
and to the end, Ctrl-W back to a space and Alt-Backspace back a word; a
character typed or pasted goes in at the cursor. While one is typed ←
and → only edit it. A line too long for the screen scrolls to keep the
cursor in sight.

The picker needs a terminal of at least 72×14; in a smaller one it says
so and takes no key but `q`, Esc and Ctrl-C, which leave it. `NO_COLOR`
turns the colours off.

Leaving the picker with `q`, Esc or Ctrl-C prints nothing and exits 1,
and what was last chosen stays as it was; so does the picker ending
because the terminal hung up, or on SIGTERM or SIGHUP, with the terminal
put back first. A read of the terminal that fails while the terminal is
still there is an error: it is printed, and the status is 1. A non-zero status from the
picker means that no Claude session was started in this window: a script
can rely on that. It does not mean that nothing was done: `+` may have
made a profile and logged it in, `s` edited a `settings.json`, or `c`
changed a default Chrome before the picker ended. (Once Claude is
started in this window it replaces `claude-profile`, and the status is
Claude's own.)

The picker is for someone at a terminal. It is shown only when stdin is a
terminal, the process has a controlling terminal, and `TERM` is set and
not `dumb`. Anywhere else (`claude-profile </dev/null`, `echo 2 |
claude-profile`, a hook, cron, a script) a launch that has to ask which
profile asks nothing and starts nothing. It is a usage error (exit 2) that
gives the reason, how to name a profile, and the profiles there are
(without `~/.claude`):

```
claude-profile: a profile must be named: the profile picker cannot open (stdin is not a terminal). Use claude-profile run --profile NAME, or set CLAUDE_PROFILE=NAME (profiles: personal, work)
```

- The reason is one of `stdin is not a terminal`, `TERM is not set`,
  `TERM is dumb` and `there is no terminal`.
- For bare `claude-profile`, which an inherited `CLAUDE_PROFILE` does not
  choose for, the second way is `CLAUDE_PROFILE=NAME claude-profile run`.
- For a launch that resumes a session (`claude --resume ID`), which does
  not read `CLAUDE_PROFILE` either, there is one way, with the session in
  its place: `Use claude-profile run --profile NAME -- --resume ID
  (profiles: personal, work)`.
- What the launch found on the way comes first: that no profile has the
  session to resume, that several have it, or that the inherited
  `CLAUDE_PROFILE` is not used: it is `default` (`~/.claude`), or names
  no profile (`The inherited CLAUDE_PROFILE=nosuch is not used: there is no such
  profile.`). With a terminal, the picker shows the same sentence.
- **Upgrading.** There used to be a numbered menu in these places, and
  with `CLAUDE_PROFILE_MENU=plain`. It is gone: the variable does nothing
  now, and a script that answered the menu (`echo 2 | claude-profile`)
  names the profile instead (`claude-profile run --profile work`).
  `migrate`'s numbered questions are gone the same way: see
  [Migrating a session](#migrating-a-session).

#### What "used last" is

`$XDG_STATE_HOME/claude-profile/last.json` (`~/.local/state/…` by
default; see "XDG directories" below) holds two records of what was used
last: one for each terminal, and one for the machine. Each holds the
profile used last, for each profile whether a new session was started or
one was resumed, and where the picker's Tab switch stood. The picker,
Enter, Enter, the Tab switch and the help or version shortcut read this
terminal's record, and the machine's where this terminal has none (or
for what its record does not say). So typing `claude` again in the same
terminal lands in the same profile, and a new terminal starts on the
profile used last anywhere.

A launch writes both records when all of these hold:

- it was run as `claude-profile` (or a release's `claude-profile-…`
  name) or as a name that works the profile out (`claude`, `cc`), and
  never as `claude-XXX`, which names its profile itself;
- it was typed at a terminal (below);
- it reads the profile: a help or version request does not (`--help`,
  `-h`, `--version`, `-v` among Claude's arguments, before any `--`),
  whatever chose its profile;
- it goes ahead: nothing is written for a launch that is refused or fails
  before anything is started (no such profile, the profile reserved for
  Claude Desktop, the temp directory, a directory that cannot be entered,
  `--window new` outside tmux), in this window or in the new one.

How the profile was chosen does not matter: the picker, `run --profile
P`, `claude-profile resume ID`, a `--resume ID` that finds the profile
the session is in, and an inherited `CLAUDE_PROFILE` all count. A launch
whose arguments name a session to resume (`--resume ID`, `-r ID`) counts
as a resume, any other as a new session.

Three commands that start no Claude write both records too, typed at a
terminal, because each makes or changes the profile it names:
`claude-profile new X` once X is made and logged in with its whole config
(as a new session, as the picker's `+ new profile` is), `claude-profile
apply X` once it ends with status 0 (not `--dry-run`), and
`claude-profile settings X` as it opens the editor (not `--path`).
`apply` and `settings` leave what was last done in X (a new session or a
resume) as it was. The other commands (`list`, `show`, `sessions`,
`which`, `doctor`, `chrome`, `migrate`, `colour`, `setup`, …) write
nothing, even when they name a profile.

**A terminal** is the tmux pane when `TMUX` and `TMUX_PANE` are set and
the shell that leads this session is the tmux server's own child, as a
pane's shell is (the server's socket and the pane's id; a tmux server
started again on the same socket is another terminal). A terminal
started from a pane, such as an xterm or an IDE, inherits both
variables but is a terminal of its own. Otherwise it is the terminal
device of standard input, a pseudo-terminal (`/dev/pts/N`) or a virtual
console (`/dev/ttyN`), together with the shell that leads its session: a
terminal opened later that is given the same device has another shell,
and does not inherit the choice. Where neither can be read, only the
machine's record is written and read. The records of terminals that are
gone (the shell, or the tmux server, has ended) are dropped the next time
the file is written, and past 64 records the ones written longest ago
go; a pane closed while its server runs is dropped that way.

**Typed at a terminal** means what the picker needs to open: standard
input is a terminal, the program has a controlling terminal, and `TERM`
is set and is not `dumb`. A script, a cron job, an agent's shell, or a
program that runs `claude -p` has no such terminal, so automation does
not change what Enter, Enter does for you. Two consequences of the one
rule: `claude-profile run --profile work -- -p "…"` typed at a terminal
is remembered, and `echo … | claude-profile run --profile work -- -p` is
not (its stdin is a pipe). A session started with `--window new`, or in
a new window from the picker, is recorded by the `claude-profile run`
that tmux starts in the new window, under that window's pane: so it is
remembered whatever asked for the window, and only once it has passed
the checks made there. It is the new window's choice only, not the
choice of the pane it was asked for from (the owner: "No, only the new
window"): the program that asked for the window records nothing of the
launch (the picker records where its Tab switch stood, for its own
terminal). `--window` on the command line does not move the Tab
switch.

What an older version wrote there about a launch preset (a key that
starts `config:`) is not read, and is gone at the next write.

**Upgrading.** The per-terminal records are a new key, `terminals`, in
the same file; what was there before is the machine's record and is read
as it was. A `claude-profile` from before this keeps the file readable
but drops `terminals` when it writes it. A launcher named `claude-XXX`
and an inherited `CLAUDE_PROFILE` changed sides: the first is no longer
remembered, the second is.

The file is replaced whole each time (a temporary file renamed into
place), and it is read, changed and written holding a lock,
`last.json.lock` beside it: launchers started together, such as a script
opening several tmux windows, each add their own entry and none loses
another's. If the file cannot be written, or the lock is not free within
a second, the launch goes on with a warning (`could not remember the
choice`) and nothing is recorded for it. A `last.json` that does not
parse is treated as empty and replaced by the next launch.

Everything the picker shows and does is a command too:

```
claude-profile sessions                       # running and suspended, every profile
claude-profile sessions --profile work --state past --limit 20
claude-profile show work                      # Chrome, remote control, plugins, skills, MCP servers
claude-profile resume ac-issues               # in its profile, from its directory
claude-profile resume --window new 0b1f…-…    # in a new tmux window
claude-profile resume "fix the login"         # no session has that name: the one whose generated title starts so
claude-profile goto ac-issues                 # go to a running or suspended session's tmux window
claude-profile run --profile work --window new
claude-profile chrome work                    # which Chrome work uses
claude-profile chrome work discord            # make discord its default
claude-profile settings work                  # edit ~/.claude-work/settings.json
```

- `resume` refuses a session that is running (it says where) or that the
  name finds more than once. A name is one given with `/rename` or
  `--name`, as for `claude --resume`.
- <a id="names-and-generated-titles"></a>**Names and generated titles.**
  `sessions` and the picker list a session that has no name under the
  title Claude Code generated for it, marked `~ `. `resume` and `goto`
  take such a title too, when no session has what was typed as its name:
  first the sessions whose title is exactly that, then those whose title
  starts with it; upper and lower case are the same, and so is any run
  of spaces and one space. A title is compared as the lists show it, not
  as the transcript holds it: where `sessions` prints a space for a
  control character, a space is typed, and what the picker leaves out of
  its cell is left out; the `label` of `sessions --json`, which is the
  title as the transcript holds it, names the session too. The `~ ` is
  not part of the title, nor is the `…` the picker ends a title with
  that is wider than its cell, but a title may be given with them, as
  copied from a list: when what was typed matches nothing and starts
  with `~ ` or ends with `…`, it is tried again without. One match is
  used. More than one is a usage error (exit 2) that lists each
  session's ID, profile and title, for the ID to be given instead:

  ```
  $ claude-profile resume fix
  claude-profile: "fix" matches the generated titles of 2 sessions: give the session ID
    0b1f…-…  work  Fix the login bug
    7c2e…-…  work  Fix the login bug again
  ```

  A name always wins, and is matched whole and exactly as before: also
  the name of a session that is running and has written nothing yet,
  which `resume` refuses as running. A session that has a name is not
  found by the title behind it, and a last prompt (the label in quotes)
  is no title. A generated title changes as the session goes on, so what
  matched yesterday may not today: give a session a name to keep one.
  `which`, `migrate` and `run -- --resume` take a name or an ID only.
- `chrome PROFILE CHROME` edits `config.local.json`: it puts the Chrome first in
  `profiles.<profile>.chromes`, keeps every other key in the file's own
  order, and checks that the result loads, and loads with that Chrome
  first, before replacing the file (by a rename, so a crash leaves the
  old file or the new one; a `config.local.json` that is a symlink stays one).
  A file with the same key twice in one object is refused: fix it by
  hand. The layout is normalised (two-space indentation), and the file's
  first key becomes the `_comment` that says who writes the file (see
  [Configuration](#configuration)). Choosing the Chrome that
  is already the default changes nothing, and one logged in as another
  account than the profile gets a warning. Sessions already running
  keep the Chromes they were started with.
- `--window new` needs to be inside tmux. The new window runs
  `claude-profile run …` again from tmux's own environment, so the new
  session inherits nothing from the session it was asked from.

### The monitor

`claude-profile monitor` shows every running session of every profile
with what it is using, and every suspended one: those of `~/.claude`
first, under a heading of its own, then grouped by account and
then by profile (the account's [default
profile](#an-accounts-default-profile) first and marked `⌂`), each account's Chromes after its profiles:

```
 claude-profile monitor              claude 2.1.339    12 running,   2 busy   23:37:09   every 5s (viewed)
         WHERE     NAME                           STATE        CPU   MEM/MAX  PEAK TASKS MODEL         OUT   CTX

 Claude Desktop (~/.claude)
   default  (me@example.com, no slice, 1 running)
     desk
       ◐ 1:bash    desktop-notes                  idle          0%    412M/-     ·    41 opus-5-5      12k   48k

 work@example.com
   ⌂ work@example.com  (no slice, 1 running)
     side
       ◐ 1:bash    triage                         idle          0%    380M/-     ·    40 opus-5-5      20k   61k
   work  (slice, 3 running, 1 suspended)                      212%     15G/-   16G  1501
     notes
       ◐ 1:bash    notes-51                       idle          0% 584M/8.0G  612M    75 opus-5-5      35k  189k
     proj
       ◐ 2:ship    shipments                      waiting       0% 560M/8.0G  2.2G    88 opus-5-5     1.3M  244k
       ● 3:monitor monitor fixes                  busy         96% 2.3G/8.0G  5.5G   367 fable-5-2    234k  145k
       ‖ 5:docs    write the docs                 suspended      ·         ·     ·     · opus-5-5      88k  120k
   ◇ Chrome work  (2 may drive, 1 selected)       running       1%    194M/-  904M   295
 ↑↓ rows  ←→ columns  Ctrl-R read  Enter ? o q   columns ◀0 4▶
```

- **The rows are a tree:** each account (with a blank line above it),
  its profiles, each profile's sessions under a row for each tmux session
  they are in (in the order of the tmux sessions' names, then of the
  windows' indexes; the sessions in no tmux pane last, under `(no
  tmux)`), and the account's Chromes.
- **On the left, and never scrolled:** the mark (the picker's, one table
  for both: `●` yellow busy, `◐` green idle, faint after 15 minutes,
  `◐` bold red waiting for an answer or a permission, `‖` cyan suspended), **`WHERE`** (the
  window's index and name, `3:monitor`, as wide as the longest window
  name so that every one is whole; cut only on a terminal too narrow for
  it) and **`NAME`**.
- **A profile's row** is its systemd slice (`claude-<profile>.slice`):
  everything started in it together, against the slice's limits. A profile with nothing running or suspended and no slice is left out.
  `~/.claude` is first, under the heading "Claude Desktop (~/.claude)";
  its row has its name, `default`, and the account it is logged in to
  ("not logged in" when none); with nothing running or suspended there,
  the heading is left out too. `⌂` marks an account's default profile, as the
  picker has it (named as the account, in either spelling, and not on
  disk under both), which is first in its account.
- **A session's row** is its own scope: CPU as a rate (100% is one whole
  CPU), memory now against `MemoryMax`, the most memory it has held
  (`PEAK`), and its threads (`TASKS`). The limits are read from the
  kernel, so they are the ones in force, not the ones in the configuration.
- **A limit of `-`** is none: on a slice without one, and on a session
  that is not in a scope claude-profile made (one started as plain
  `claude`, or by Claude Desktop: every session of `~/.claude`). Such a
  session's CPU, memory and threads are its processes' added up from
  `/proc`, and it has no peak. The same adding up is done for a session
  started from inside another one, which shares that one's scope, and for
  one started inside a scope by a process still in it (a tmux server
  started from another Claude puts its panes' sessions in that Claude's
  scope): the limit shown is then on them all together. A Claude that a
  session in a scope of its own runs for itself, by a hook, a plugin or a
  tool (`claude -p` or the Agent SDK), does not make that scope shared:
  what it uses is in the session's row as well as its own, and is counted
  once in the title's figures. Where the session has no scope of its own,
  it is in its own row only. This goes by how each of them registers
  itself (`entrypoint` in the JSON, `sdk-…` for these). So a session that
  is itself a `claude -p` or Agent SDK run does share its scope with one it
  runs, and a Claude you start by hand where `CLAUDE_CODE_ENTRYPOINT` is
  already `sdk-…` is taken for a program's.
- **`MODEL`, `OUT`, `CTX`** come from the transcript: the model of the
  last request, the output tokens of the whole session, and the size of
  the conversation as the last request sent it (input and cached input).
- **`AGENTS`** is sub-agents at work (their transcript was written in the
  last 30 seconds) over sub-agents started.
- **`VERSION`** is the Claude Code the session runs, with `▲` before it (in
  yellow) when it is not the one installed now (in the title line), and
  `!` after it (in bold red) when its file has been deleted: the session started
  before an update, and a restart would take it. See
  [Sessions on an old Claude Code](#sessions-on-an-old-claude-code).
- **`RC`** is remote control: `⇄` (magenta) the session has a
  remote-control session; `✗` (bold red) it has one, and its account's
  `.claude.json` records remote control's login as failed, until the time
  recorded there; `·` it has none. Whether the connection is up this
  moment cannot be read from this machine.
- **`CHROME`** is the Chrome the session may drive, from claude-chrome's
  grant: `✓work` when it has selected it, ` work` when it may and has
  not; `·` for none.
- **A Chrome's row** (`◇`) is a Chrome named in the configuration that is
  running, or that a session may drive: whether it runs, its CPU, memory
  and threads (its scope's when nothing else runs in that scope, else its
  processes'), and how many
  sessions may drive it and have selected it.
- **A suspended session** (its row in dark grey, its mark a cyan `‖`, `STATE` `suspended`) is one a
  `claude-resume` placeholder holds in a tmux pane, as `sessions` finds
  them, under the profile whose directory has its transcript. It runs no
  process, so it has no CPU, memory or threads (`·`), no version, remote
  control or Chrome; its model, tokens and sub-agents are its
  transcript's. One whose transcript no profile holds is left out.
- A session at 90% of its memory limit or more, or one in whose scope the
  kernel has killed a process for memory, is shown in red.
- A number too long for its cell is shortened, not cut (`12k` threads).

**The screen fits the terminal**, and fits it again when the terminal is
resized. When every column fits, the name has what is over. When they do
not, `←` and `→` scroll the columns one at a time while the left part
stays; the footer says how many columns are past each edge. The least is
45 columns and 4 rows; smaller than that it says so.

**The cursor** is the reversed row (`>` without colours), drawn at full
brightness even on a dimmed (idle or suspended) row: `↑` `↓` move it,
`PgUp` `PgDn` a screen, `Home` `End` to the ends, and the rows shown
follow it. It steps over the blank lines. A new reading leaves it on the same session (or profile, or
Chrome), wherever that now is.

**Settings** (`o`) list the columns: `↑` `↓` choose one, `-` and `+` (or
`←` `→`) move it left and right, space shows or hides it, `0` puts the
default back, and Esc, Enter, `o` or `q` close the list. `s` and `c`, the
keys of earlier versions, say `Columns: o.` in the footer and do nothing
else. The order and what is hidden are kept in `$XDG_STATE_HOME/claude-profile/monitor.json`
(`~/.local/state/…`) for the next time, and `--once` uses them too, with
as many columns as fit the terminal's width, or every one when its
output is not a terminal.

The screen is read again every 5 seconds while it is being looked at and
every 15 minutes while it is not, and at once when it is looked at again.
"Looked at" is the terminal having the focus, which the terminal reports
(the title line says `viewed` or `not viewed`). A terminal that does not
report its focus counts as looked at all the time; so does a tmux pane
unless tmux passes the reports on (`set -g focus-events on`). No reading
is kept: there is no history.

The first screen comes at once with CPU, memory and tasks; tokens, models
and sub-agents follow when the transcripts have been read (`reading
transcripts…`), which takes some seconds the first time with many long
sessions and is then kept up from what is added.

While it is shown, the terminal's title is `claude monitor: 12 running,
2 busy, 1 waiting, 1 suspended, 212% CPU, 15G` (the title before is put back on
leaving, by terminals that keep one), and in tmux the window is named
`claude monitor`. On leaving the window gets its name back (or tmux names
it again, when its `automatic-rename` is on), unless it has been named
something else meanwhile.

Keys, as in the picker: `?` opens the help (keys and symbols; Esc, `?` or
`q` close it), `o` the columns, `Ctrl-R` reads again, `q` or Esc quits.
`Enter` on a session opens its menu, drawn over the table under its row (above it when there is no room): `w` go to its window (the monitor stays, and a window that cannot be reached is said on the footer), `z` suspend and `R` restart (through go-tmux-saver's `claude-suspend`, needed for them; `R` on a suspended session resumes it as `r` does, with no claude-suspend; the reserved profile's sessions are refused), `r` resume, `L` limits, `m` move (see [Moving a session from the screens](#moving-a-session-from-the-screens)); ↑↓ and Enter choose, a letter chooses its item, Esc closes, and no other key acts while it is open. An item that cannot be done yet is faint with why, and choosing it only says so; the menu closes, with a note, when its session has gone, is in another state or has moved to another tmux pane. Enter on any other row does nothing. The letters also work without the menu on a session. `L` (running sessions only) opens the limits form over the screen once their values are read: one line a property, as `MemoryHigh    6G        (slice infinity)`, the value in force on the session's own scope and its profile's slice's. ↑↓ move between the lines, typing changes the cursor's value (Backspace, Ctrl-U clears it), Enter sets what was changed as `claude-profile limits` does, until the session ends, and Esc leaves with nothing set. A value that does not parse is marked `✗`, why is on the footer, and Enter waits for it; one above the slice's is marked `! above the profile's limit` (`!` on a narrow screen) and is still set. A session with no scope of its own opens no form: the footer says why. The form and what it sets are one action: no other starts until it is left or done. The form closes, as the menu does and with its notes, when its session ends or changes state or pane; values read after you have moved on (a menu on another session, or typing a name or a filter) open no form, and the footer says `not opened (you moved on)`. While the values are read, `o` and `?` say `busy: limits on <session>`. An action chosen from the menu runs in the background: the screen stays, says on its footer what was done or why not, and reads everything again. While one runs, another is refused with what runs and on what (`busy: restart on <session>`), not queued, and the monitor is not left (`q`, Esc, Ctrl-C say the same until it is done; going to a window, which leaves the monitor running, still works). On a short screen the menu shows as many items as fit, the chosen one among them, with `↑` and `↓` in its bottom border where there are more. `r` on a session whose menu has a resume (a suspended one) does what the menu does: sends Enter to its placeholder (no claude-suspend needed); on any
other row it says `Read again: Ctrl-R.`; a note stays on the footer line until
the next key.

Where the screen cannot open (stdin
is not a terminal), `monitor` is a usage error that names `--once` and
`--json`. Besides its columns file, the tmux window's name and the pages
of `--html` and `--serve` (below), the monitor
changes nothing: it starts and stops nothing.

#### The monitor as a page

The same table as an HTML page, for a browser tab left open beside other
work. The page shows what the screen shows: the same rows, with the same
text in every cell and the same marks, the columns the screen was last
left with (`o`) in their order, and all of each one: nothing is cut to a
width, and a table wider than the window scrolls sideways under its
names. A column's heading says what it is when pointed at. The page only
shows: nothing on it starts, stops or changes a session. It is one file
with nothing fetched from anywhere else (no script, style, font or
picture from another place), light or dark as the browser is.

```
claude-profile monitor --html  [--output FILE] [--no-open] [--sample DURATION]
claude-profile monitor --serve [--listen ADDR] [--no-open]
```

- **`--html`** makes one reading (as `--once` does, with CPU rates over
  `--sample`), writes it as a page, prints the page's path and opens it
  with `xdg-open`. The page is `monitor.html` in
  `$XDG_STATE_HOME/claude-profile/` (`~/.local/state/claude-profile/`),
  beside the columns file, readable by you alone (mode 0600), and written
  over each time. `--output FILE` writes it somewhere else, and
  `--output -` prints it on standard output and opens nothing.
  `--no-open` writes and prints only. Where there is no `xdg-open`, or it
  fails, the page is written all the same: standard error says it was
  not opened, and the exit status is 0. The page says when its reading
  was made, with how long ago, and marks itself as old after five
  minutes: a page left open is a picture of then, not of now.
  A browser installed as a snap cannot read hidden directories of your
  home directory, the state directory among them: give it `--output`
  with a path it can read, such as one in `~/Downloads`.
- **`--serve`** serves the page from this machine until it is stopped
  (Ctrl-C, SIGINT or SIGTERM; exit status 0). It prints the page's
  address on standard output and opens it; it needs no terminal, so a
  systemd user unit can run it. The page fetches its table again every
  5 s **while its tab is visible**, and at once when it becomes visible
  again; the server makes a reading only when one is asked for and the
  last was begun about 5 s ago (4.5 s or more). So several tabs share readings, and a page nobody
  looks at costs nothing. The first page comes at once, without what the
  transcripts say (`reading transcripts…`), as on the screen. When the
  server stops answering, the page keeps what it has, says since when it
  has had no answer, and marks itself as old.

What keeps the served page to you: it carries session names, directories
and account addresses.

- It listens on loopback only: `--listen` is `127.0.0.1:0` (a free port)
  by default, and an address that is not `127.0.0.1:PORT`,
  `[::1]:PORT` or `localhost:PORT` is a usage error. There is no way to
  listen on every interface.
- The address has a token, 128 random bits, new each time the server
  starts: `http://127.0.0.1:PORT/<token>/`. Without it nothing of the
  page is answered (404 with no body), so another user of the machine,
  who can reach the port, reads nothing. Treat the address as a
  password: whoever has it and can reach the port reads the page. It is
  printed on standard output and nowhere else by claude-profile: the
  browser is not started with it (a command line can be read by every
  user), but with `monitor-open-<pid>.html`, a file of yours in the
  state directory (mode 0600, removed when the server ends) that leads
  to it. A server that is killed leaves its file: the next one that
  opens a browser removes the files of servers that no longer run. The browser keeps the address in its history.
- A request whose `Host` is not loopback answers 403, with or without
  the token, which stops a web page from reading it through your
  browser (DNS rebinding), and only GET and HEAD are answered (405
  otherwise).
- What is listened on is checked too: a name that resolves to an
  address that is not loopback is an error, and nothing listens.

From another machine, tunnel to it, and open the printed address with
the local port in place of the remote one:

```
remote$ claude-profile monitor --serve --no-open --listen 127.0.0.1:8377
http://127.0.0.1:8377/<token>/
local$  ssh -L 8377:127.0.0.1:8377 remote
```

A server run from a unit gets a fixed port the same way; its address,
with the new token, is the first line of its output. That is the
journal, which members of the groups `adm` and `systemd-journal` can
read as well as you: on a machine where that matters, send the unit's
standard output to a file of your own (`StandardOutput=file:…`).

The served page's "ago" is the reading's age: how old the reading was
by the server's clock when it was sent, and how long the page has had
it. The page is old when it has had no answer for three periods. Neither
compares the browser's clock with the server's, so a clock that differs
between the two ends of a tunnel makes it neither look old nor new. `--output` makes the directories of its path that are not
there (mode 0700). Stopping the server with Ctrl-C does not close a
browser it started.

#### Several machines: global-monitor

`claude-profile global-monitor` is the monitor of several machines in one
table: under a heading for each machine, exactly the rows `monitor` shows
on that machine.

```
 claude-profile global-monitor       claude 2.1.358    2/ 3 machines    15 running,   3 busy   16:33:46   every 5s (viewed)
         WHERE     NAME                           STATE        CPU   MEM/MAX  PEAK TASKS MODEL         OUT   CTX

 x1c  (12 running, 2 busy, 38% CPU, 8.1G, claude 2.1.358)

 work@example.com
   work  (slice, 12 running)                                    38%    8.1G/-  9.6G   604
     proj
       ● 3:monitor monitor fixes                  busy         27% 1.2G/8.0G  2.4G    54 fable-5-2     81k  254k
       …

 big  (3 running, 1 busy, 96% CPU, 2.9G, claude 2.1.356, claude-profile 1.0.post9)

 work@example.com
   work  (slice, 3 running)                                     96%    2.9G/-  3.3G    98
       …

 old  (no answer since 16:02:11: ssh: connect to host old port 22: Connection refused; trying again)
```

```
claude-profile global-monitor [--no-local]
        [--once | --json | --html [--output FILE] | --serve [--listen ADDR]]
        [--no-open] [--sample DURATION] [--timeout DURATION] [MACHINE…]
```

The flags come before the machines: what looks like a flag after a
machine's name is a usage error that says so.

- **Which machines.** This machine comes first, read as `monitor` reads
  it, under its host name (`--no-local` leaves it out). The others are
  the `MACHINE`s named, each as you would name it to `ssh` (a host name,
  or an alias of `~/.ssh/config`); with none named, those of
  `~/.config/claude-profile/machines.json`; with none there either, this
  machine alone. A machine that is this machine is not read twice (a
  `machines.json` shared between machines can list them all): an entry
  that ssh would reach as this machine's host name, or as `localhost`,
  gets no connection, and one that says it is this machine when it
  answers has its connection closed. Each is a row that says so, `alias
  (this machine: not read twice)`, or `alias (this machine, which says
  it is x1c.example.net: not read twice)` for one found by its answer,
  and is counted in nothing, so one taken for this machine by mistake
  can be seen. An entry named exactly as this machine's own row is that
  row, and gets no second one, also when it is reached by another name
  than the host name (an address, an alias) and answers as this
  machine. Should it answer as another machine, two machines have one
  name here: it is shown as `x1c (ssh other.example.net)`. So a name is
  in the table, and in `--json`, once. Two names are one machine's when they are the same, or,
  where either has no domain, when their first labels are (`x1c` and
  `x1c.example.net`; `dev.site-a` and `dev.site-b` are two). Only the
  machine's name is compared, not the user: `other@localhost` is taken
  for this machine too, though it would show another user's sessions.
  With `--no-local` nothing is taken for this machine, so that is how
  to read it.
- **machines.json** is a file of its own, beside the
  [configuration files](#configuration), and is only read:

  ```json
  {"machines": ["x1c-work",
                {"name": "big", "ssh": "tim@big.example.net",
                 "command": "/opt/bin/claude-profile global-monitor --report"}]}
  ```

  An entry is a name, or an object with `name` (what it is shown as) and,
  where they differ, `ssh` (what ssh is given) and `command` (what is
  run there; `claude-profile global-monitor --report` otherwise). An
  unknown key, a name twice, and a name or `ssh` with a space in it or
  starting with `-` are errors that name the file. A machine named on
  the command line that the file has by `name` is reached as the file
  says. It is not a key of the configuration files because an older
  claude-profile refuses a key it does not know, and these machines may
  share `config.base.json` and differ in version.
- **How a machine is read.** One connection each, kept open:
  `ssh -T -o BatchMode=yes -o ConnectTimeout=10 -o ServerAliveInterval=15
  -o ServerAliveCountMax=3 -- MACHINE claude-profile global-monitor
  --report`. So the machine needs a claude-profile that has
  `global-monitor`, on the `PATH` of a non-interactive ssh (or name it
  with `command`), and ssh must reach it without asking anything:
  `BatchMode` makes a machine that would ask for a password fail and say
  so, where a prompt would have been drawn over the screen. Everything
  else about reaching it (user, port, key, jump host, a shared
  connection) is `~/.ssh/config`'s. Nothing is installed or left running
  there: the reporter ends when the connection does.
- **When a connection ends** it is made again: after 1 s, then 2, 4, … to
  a minute at most, and after 1 s again once a reading has come. The
  machine's heading says since when there is no answer and why (the last
  thing ssh, or claude-profile there, said). Its last reading stays
  shown, dim, and is counted in nothing: where things were is worth more
  than a blank, and the totals say what is known to be so now. A machine
  that is connected and does not answer within 15 s is shown the same
  way (`no reading since …`), and after a minute its connection is ended
  and made again. So is one that has not said hello within 30 s, and
  one that writes a line longer than 64 MiB. After a connection is made
  again, the reading from before stays dim until a new one has come. No
  machine waits for another.
- **Who sets the pace.** The viewer: the reporter on a machine makes a
  reading when it is asked for one, and has no timer. The screen asks
  every 5 s while its terminal has the focus and every 15 minutes while
  it has not; the served page, when a visible tab fetches. A viewer that
  is not looking, or has gone, costs the other machines nothing.
- **The forms** are the monitor's. Bare, the screen: its keys, columns
  and columns file are the monitor's, the title line adds how many
  machines answer (`2/ 3 machines`), and its figures are those of the
  machines that answer. `--once`, `--json` and `--html` print one
  reading of every machine: they wait up to `--timeout` (10 s) for the
  machines, and one that has not answered by then is shown as that (`no
  answer within 10s`); one that cannot be reached is not waited for.
  CPU rates are measured over `--sample` (1 s; 0 for none): a machine
  is asked for a second reading that long after its first. `--html`
  writes `global-monitor.html` in the state directory, and `--serve`
  serves the page as `monitor --serve` does, with what keeps it to you
  (see [The monitor as a page](#the-monitor-as-a-page)). The exit status
  is 0 when a reading was shown, whatever the machines answered.
- **Another machine's sessions are looked at only.** On a session of
  this machine, Enter and the letters do what they do in the monitor. On
  one of another machine they say `on <machine>: this screen only looks;
  act on it there`, and do nothing.
- **Versions.** A machine on another claude-profile than this one says
  which in its heading. Readings are read as far as they go: what this
  version does not know is passed over, and what that version does not
  send shows as empty. One whose claude-profile has no `global-monitor`
  says so in its heading (`claude-profile: unknown command …`).

`claude-profile global-monitor --report` is the other end, and what the
above runs: it writes a line of JSON that says hello
(`{"claude_profile_report": 1, "version", "host"}`), then for each line
of standard input that says `read`, a reading
(`{"reading", "full", "colours"}`), until its input ends. The first
`read` is answered twice, at once without what the transcripts say
(`"full": false`) and then with it. `reading` has the keys of
`monitor --json` (see [For other tools](#for-other-tools)) and seven
more that the rows are made from: for a session `own_scope`, `counted`,
`sharers`, `inside` and `inside_comm`, for a profile `reserved` and
`own`. It takes no other flag.

#### Sessions on an old Claude Code

A Claude Code session keeps running the version it started with. After an
update it runs an old one, and when the update has removed that version's
directory, a file that is gone (`/proc/PID/exe` reads
`…/versions/2.1.309 (deleted)`). Each such session keeps a lock on its
version in `~/.local/state/claude/locks/`, and Claude Code's updater checks
those locks one by one, which can freeze every session on a busy machine
for minutes.

claude-profile shows these sessions and restarts none: typing `/restart`
in a session starts it again on the installed Claude Code and keeps its
conversation.

- **The version a session runs** is read from `/proc/PID/exe`: the
  native installer's `~/.local/share/claude/versions/<version>`, or, for a
  Claude Code run otherwise (through `node`), the version its own record
  in the profile's `sessions/` gives.
- **The installed version** is that of the `claude` a launch would run
  (`claude_path`, else `PATH`, else the native installer's
  `~/.local/bin/claude`), its links followed: when that is the installer's
  `versions/<version>`, the version is its name, and nothing is run;
  otherwise it is the first word of `claude --version`.
- **Outdated** is a running session on another version than the
  installed one, or on an installer's file that has been deleted
  (whatever the versions say). That includes the same version installed
  again, which replaces the file: the session runs the old copy until a
  `/restart`, and is shown as `2.1.339 (file replaced)`. Only the
  installer's `versions/` files count: a Claude Code run through `node`
  is not marked when an upgrade of node replaces `node`.
- **Where it is shown:** the monitor's `VERSION` column (`▲` yellow before it, `!`
  bold red after it for a deleted file); the monitor's title line, `2 outdated:
  /restart`, only while there are some (on a narrow terminal it is the
  first part of the line to go); the end of `monitor --once`, a sentence
  saying how many and what to type; the picker's sessions (`▲` yellow,
  `!` red for a deleted file) and the count beside each profile;
  `sessions` (`2.1.309 (deleted; installed 2.1.339)`); `show`'s sessions
  line; and `doctor`, one `note` for each.

### Migrating a session

A session lives in the profile it was started in. `migrate` carries it to
another one, to continue it on that profile's account:

```
claude-profile migrate                                  # choose in a picker
claude-profile migrate --move --to work ac-issues       # by name
claude-profile migrate --copy --to work 0b1f…-…         # by session ID
claude-profile run -- --resume ac-issues                # now launches in work
```

`claude-profile move` is `migrate --move`, and `claude-profile copy` is
`migrate --copy`: `claude-profile move --to work ac-issues` is the second
line above. They take every other flag of `migrate`, and neither `--move`
nor `--copy`; with no session named, the picker opens with the choice
between copying and moving already made. Their errors name them: a
`move` that cannot open its picker suggests `claude-profile move --to …`.

With no session named, `migrate` shows a full-screen picker, one list
after another: the profile to take a session from, which of its sessions,
the profile to put it in, and whether to copy or move (the cursor starts
on `Copy`). Then it shows what it is about to do and asks for a go-ahead,
with the cursor on `No`. `--from`, `--to`, `--move` and `--copy` each
answer their question in advance, and with `--dry-run` no go-ahead is
asked for.

The session list, shortened (the real one fills the terminal):

```
 claude-profile migrate
────────────────────────────────────────────────────────────────────────────────────────────────────
 Which session of default? (newest first)
 from default

   last written     directory                session  (1029)                            size
 ▸ 2026-12-05 20:13 …rc/chrome-rewrite-bitly ~ Chrome extension to fix bit.ly lin…   5.1 MiB running
   2026-12-05 14:42 ~/local                  claude-hook-startup-failure             4.2 MiB
   2026-12-01 19:22 …ested-chrome-scrub-sync "Test of a safety hook on my machine… 447.8 KiB
── ↓ 1026 more ─────────────────────────────────────────────────────────────────────────────────────
 ↑↓ PgUp PgDn move  Enter choose  / filter  ← back  q quit: nothing is changed
```

Each row is when the session was last written, the directory it worked in
(dropped in a narrow terminal), its name (else Claude Code's title for it,
after a `~`, else its last prompt), its transcript's size, and `running`.
The directory and the name are read from the transcripts while the list is
up, and show `·` until they are known.

- `↑` `↓` (or `j` `k`), PgUp, PgDn, Home and End move; Enter chooses; `←`
  (or `h`) goes back to the question before.
- `/` filters the sessions by what their rows, IDs and project directories
  contain; Esc clears the filter. It is typed with the same keys as the
  profile picker's filter (←, → and the rest edit it, and do not go
  back).
- A running session is listed but cannot be chosen, nor a profile without
  sessions: the bottom line says why.
- A profile given with `--to` is not offered as the one to take from.
- `--from X --to X` is a usage error (exit 2), with or without a terminal.
- **Only Enter on `Yes` goes ahead.** At the go-ahead the cursor is on
  `No`, with `Yes` below it: `↓`, End or PgDn moves it to `Yes` (`↑`, Home
  and PgUp leave it on `No`, or take it back there), and Enter agrees.
  There is no `y`, and `j` and `k` do nothing there: no letter says yes or
  moves the cursor to it, so no text can. `n`, Enter on `No`, and leaving
  do not go ahead.
- **A question is answered only by what is typed after it is drawn.** The
  key that answers a question is the last one taken of what arrived with
  it: whatever was typed or pasted ahead (before the picker came up, or
  before the next question was on the screen) is discarded, not kept for
  that question. So answers typed all at once answer one question, and a
  line of text pasted into the picker cannot walk through it. Keys that
  stay within a question (`↓` `↓` Enter) all count, however fast.
- **A paste is not keys.** The picker asks the terminal to mark what is
  pasted (bracketed paste), as the profile picker and the monitor do too
  (where a question is likewise answered only by what is typed after
  it, and nothing else typed ahead is discarded). Marked text chooses nothing and leaves
  nothing, in all three: a pasted `z` suspends nothing and a pasted `q`
  does not leave. Only a text input takes it: while the filter, a new
  profile's name or a value of the limits form is being typed, its
  printing characters go there. A terminal that does not mark pastes delivers them as
  typing, which the two rules above are for.
- **What the picker did not take, nothing else gets.** When it leaves,
  what was typed or pasted into it and not yet read is discarded, as it
  is between questions: a paste the terminal did not mark, with a `q` in
  it, does not leave its remaining lines for the shell to run. (What the
  terminal delivers only after the picker has gone is the shell's, as
  ever.)
- **Leaving changes nothing.** `q`, Esc and Ctrl-C leave at any question,
  as does the terminal hanging up. Like leaving the profile picker, it
  prints nothing and exits 1.
- `~/.claude` is offered (as `default`) as where to take a session from,
  never as where to put one.

The picker is for someone at a terminal, by the same test as
[the profile picker](#the-picker): stdin is a terminal, there is a
controlling terminal, and `TERM` is set and not `dumb`. Anywhere else
(a script, a hook, cron, `echo 1 | claude-profile migrate`) a `migrate`
that names no session asks nothing, reads no terminal and changes nothing.
It is a usage error (exit 2) that gives what is missing, the reason, the
command line that gives it all (with what was given filled in), and the
profiles a session can be put in:

```
claude-profile: a session must be named, with --move or --copy and --to PROFILE: the session picker cannot open (stdin is not a terminal). Use claude-profile migrate --move|--copy --to PROFILE SESSION-UUID|SESSION-NAME (profiles: personal, work; sessions: claude-profile sessions --state all)
claude-profile: a session must be named: the session picker cannot open (stdin is not a terminal). Use claude-profile migrate --copy --to work --from personal SESSION-UUID|SESSION-NAME (profiles: personal, work; sessions: claude-profile sessions --state all)
```

- A `migrate` that names its session with `--move` or `--copy` and `--to`
  asks nothing and needs no terminal: scripts use that form. Nothing stands
  in for the go-ahead there, and nothing is needed: the go-ahead belongs to
  the picker, and a command line that names the session and says `--move`
  has said it.
- **Upgrading.** `migrate` used to ask numbered questions on the
  controlling terminal, also when stdin was not one. They are gone. A
  script that answered them now gives the session and the flags; a person
  at a terminal gets the picker, and chooses with the arrow keys and Enter
  where a number was typed. The old answers typed into the picker
  (`1`, Enter, `1`, Enter, …, `y`, Enter) do nothing: at most they choose
  the first row of the one list that is on the screen.

- **`--move`** keeps the session ID. Everything is copied to the destination
  first and removed from the source only once that succeeded, so a failure
  part-way leaves the session where it was, and takes the partial copy away
  again: the session is never left in two profiles under one ID.
- **`--copy`** forks: the source is untouched and the destination gets the
  session under a new ID, which the command prints. The two then diverge.
- With a session named, one of the two is required; neither is the default.
- `--from` is needed only when the session is found in more than one
  profile. `--dry-run` lists every path that would be transferred (for a
  copy, with an example of the new ID: the real one is picked when it runs).
- **The session becomes the destination's account's.** Claude Code records
  in the transcript which account and organisation a session belongs to, and
  before it goes on with another account's it asks: "This session belongs to
  another account", with the choice to exit, to change login or to continue
  in a copy. When the destination is logged in to another account, or to
  another organisation, than the session's, `migrate` adds one record at the
  end of the destination's transcript that gives the session to that account
  (the one in the destination's `.claude.json`), as Claude Code's own copy
  does. The result says `owner: now profile work's account`, and a dry run
  `owner: would become profile work's account`. A fork's original keeps its
  owner. As with Claude Code's copy, the conversation's history, the files
  Claude read included, is then used under the new account.
  - Nothing is added, and `migrate` says why, when the destination names no
    account (`owner: left as it is: …`), or when the session is restricted
    to its organisation (one with limited retention): see Limits. Nothing is
    said when the session is the destination's account's already, or when
    its transcript names no owner, since Claude Code then asks nothing.
  - `--json` has it as `owner`, always there: `changed`, `same`, `none` (the
    transcript names no owner), `unknown` (the destination names no account)
    or `restricted`.
- **An account with limited retention is refused.** Some organisations keep
  conversations for a limited time only. Claude Code marks a session that is
  resumed on such an organisation's login, and refuses to resume it on any
  other organisation's from then on. `migrate` therefore refuses, for a move,
  a copy and a dry run alike, before anything is written (exit 1).
  `--allow-limited-retention` does it all the same. The flag lifts this
  refusal only: the owner of a session that is already restricted stays as
  it is. With `--copy`, the original at least stays where it can be resumed.
  - **What is caught.** A destination where Claude Code has saved its
    organisation's policy (`policy-limits.json` in the profile) and the
    policy names limited retention. Claude Code saves it when it starts on a
    Team, Enterprise or API key login. A policy that names it counts even
    when it is damaged or it is not known whose it is, as an API key's is
    not; only one that is certainly another organisation's does not. Where
    the policy settles nothing, a transcript that the login's organisation
    has restricted, in the destination or the session's own, counts too.
  - **What is not.** A Team or Enterprise login whose policy is not saved and
    that has restricted no session there: one that Claude Code has not been
    started with yet, or could not fetch the policy for. The migration goes
    on, with the warning `cannot tell whether profile work's organisation has
    limited retention`; start Claude Code once in the profile to settle it.
    The same warning, with the file's path, is given for any login when a
    policy is saved but cannot be used: it is damaged, is not of a form known
    here, or is not known to be that organisation's. An API key login whose
    policy does not name limited retention therefore always gets it. The
    screens' move does not go on there: see [Moving a session from the
    screens](#moving-a-session-from-the-screens). Without a saved policy
    there is no warning when `.claude.json` does not say what kind of
    organisation it is, or names no account. The saved policy can also be
    out of date: an organisation that has changed its retention since Claude
    Code last ran in the profile is judged by the old one. And `migrate` goes
    by the account in `.claude.json` and the policy saved in the profile: it
    does not see a login or an API key that only the environment gives, until
    Claude Code has saved its policy there.
  - A Pro or Max login normally has no such policy, so with none saved
    nothing is said, and `retention` is `ordinary`. Claude Code does fetch
    one for it on a machine whose administrator decides which login is used;
    until it has been saved there, limited retention is not caught.
  - `--json` has it as `retention`, always there: `limited`, `ordinary` or
    `unknown`.
- **A transcript that is itself a symlink** is copied as the link it is, so
  it cannot be given to another account: where its owner would have to
  change, the migration is refused, a dry run too.
- **Verified before it is reported.** After copying, both sides are read
  again and compared: the same files, each one's content (for a fork, the
  source's with the new session ID in its `sessionId` fields), mode and
  time, each symlink's target, and the prompt-history lines. Only then is a
  move's source removed, and the result says what was checked:
  `verified: 128 files, 96.3 MiB, identical to the source` (with `but for
  the owner record` when one was added: that one record, at the end of the
  transcript, is the only difference allowed). If anything else
  differs the command fails, lists the differences, removes nothing from
  the source and removes the copy it made. A fork's records are also read
  as JSON, to see that none still carries the old ID.
- **A move checks the source once more before removing it.** If the session
  was started while it was being copied, or any of its files was written
  after it was compared, the source stays and the copy is removed.
- **The copy is removed only as it was made.** A file of the copy that has
  been written since (a Claude resumed the session at the destination
  meanwhile) is left where it is and named in the error, so that turn is
  not lost; the session is then in both profiles until you remove one.

What travels is everything Claude Code keeps under the session's ID: the
transcript (messages, the session's name, mode and permission mode), its
subagent transcripts, persisted tool results and session memory, rewind
checkpoints (`file-history`), todos and tasks, uploads, the debug log, and
the session's lines of the prompt history. File modes and times are kept,
so `claude --resume` lists it where it was.

It refuses, changing nothing, when:

- the session is running (exit it first, or move it from the picker or the monitor, which suspend it first: see below). The registry of running sessions
  is read in every profile, since one profile can reach another's
  transcript through a symlink; an entry it cannot make sense of counts as
  running while its process is alive.
- the destination already has a session with that ID, or any of its files.
  Nothing at the destination is overwritten, and a failed migration removes
  only what it created itself.
- a directory the session would go into at the destination is a symlink
  into the source profile, or is the very directory the session is in now
  (both profiles linking a project directory to one shared place): the
  session would not leave it.

Limits:

- A moved session's prompt-history lines are added to the destination's
  `history.jsonl` but stay in the source's too: other sessions append to
  that file, so it is not rewritten. For the same reason they stay in the
  destination's when a migration fails after adding them. A session moved
  back finds its lines there and does not add them twice.
- A symlink inside the session's files is recreated as it is, so one with an
  absolute path into the source profile still points there.
- Paths recorded inside the transcript, such as where a large tool result
  was saved, still name the source profile's directory (and, for a fork, the
  old session ID).
- What belongs to the project or the profile does not move: project memory,
  settings, plugins, MCP servers, credentials.
- Claude Code decides whether the destination's account may resume the
  session. It refuses one that started in an organisation with limited
  retention on another organisation's sign-in; `migrate` warns about those,
  and leaves their owner as it is. A session from elsewhere comes under the
  same rule once it is resumed in such an organisation: see "An account with
  limited retention is refused" above. An organisation's policy on where its
  conversations may be used is checked apart from the owner, and holds
  after a migration too.
  It also warns when the destination is not logged in, including a login
  that has expired (it asks `claude auth status`), and says how to log it in.
- A Remote Control link recorded in the transcript still names the account
  it was made with. `migrate` does not claim it for the new one: Claude Code
  makes a new link there, without the history from before.
- A fork's records carry the new ID in their `sessionId` fields; message
  text is copied byte for byte, and so are the user's own files (uploads
  and rewind checkpoints) and persisted tool results.

#### Moving a session from the screens

`m` on a session, in the picker or the monitor, moves it to another
profile as `migrate --move` does, and a running one too, through a
suspend:

1. A box lists the profiles it can go to: not the one reserved for Claude
   Desktop, not its own, and only those logged in. ↑↓ choose, Enter takes
   one, Esc moves nothing.
2. It asks `Move <session> from <a> to <b>?`. Enter alone goes ahead; Esc
   says no, and no other key answers it. Keys typed before the box or the
   question was drawn are dropped, not taken for an answer, and a pasted
   line end is no Enter.
3. A running session is suspended in its tmux pane by go-tmux-saver's
   `claude-suspend` (refused, with its reason, when the session is busy,
   waiting, or has a draft or a dialog open), and claude-profile waits, at
   most 30 s, for its Claude's process to have exited and the
   `claude-resume` placeholder to be in its pane. Its files are moved, verified and removed from the
   old profile as `migrate --move` does them. Enter is then sent to the
   placeholder, which runs `claude-profile run -- --resume <id>`: that
   finds the session in its new profile (the profile that owns a resumed
   session comes before `CLAUDE_PROFILE`), and the session goes on there.
   A suspended session is moved and resumed the same way, with no
   claude-suspend needed (`m` on it is offered without it; on a running
   one it says `needs claude-suspend`); a past one is only moved.

   A placeholder whose `PATH` has no `claude-profile` cannot run it: it
   fixed the profile it resumes in when it was started, before the move,
   so Enter in its pane resumes the session in the old profile, where its
   files no longer are. Resume it with `claude-profile resume <id>`
   instead: claude-profile cannot tell such a placeholder from another.

The footer says `moved <session> to <profile>`, or why not, and after it
what was done about the session's owner when there is something to say:
`(owner now profile <profile>'s account)`, as `migrate` says it. Everything
that would refuse the move (a reserved, unknown, logged-out or own
destination, a running session in no tmux pane or on a tmux server
claude-suspend cannot reach, no claude-suspend, an account with limited
retention, for which the footer gives the `migrate` command with
`--allow-limited-retention`, one where `migrate` would warn that it cannot
tell, for which it gives the plain command, a destination that has
the session already, the session open in another Claude too, or a running
Claude whose registry entry cannot be read) is checked before anything is
suspended. A refusal that gives a command takes as many of the screen's last
lines as it needs, until the next key: the reason, and under it the whole
command. Esc, `q` and Enter only close it, and the screen stays; any other
key does what it always does, and Ctrl-C quits. While a filter or a name is
being typed, those three keys are the line's as usual. A command longer
than the screen is wide goes on in the next row,
and is copied as one line where the terminal joins the rows it wraps, as
tmux does. When the move fails after the suspend, the session is looked
for again and the footer says what is true: `moved nothing: <why>; left
suspended in <profile>; Enter in its pane resumes it` (its files are all
still in the old profile), or that it was started again, and where. A
running session whose Claude has not exited within the 30 s is not moved;
the footer says it is still running and may yet stop and wait in its
pane, or, when it has gone, where the session is now. When
the files have moved but not all could be removed from the old profile,
the footer names what is left there, to be removed before the session is
resumed in the new one, and it is not resumed. When the files have moved
but the Enter cannot be sent, the footer says the session moved and how
to resume it in its new profile. While the move runs, neither screen can
be left (`busy: move on <session>`): cut off half-way, it would leave the
files half moved. A screen ended anyway, by a signal (SIGTERM, SIGHUP,
SIGINT from another process) or by its terminal going away (its tmux
window closed), says `claude-profile: waiting for move of <session> to
finish…` and waits for it before the program ends, as long as that
takes; it then prints what the move did on stderr (when the terminal is
still there). Further signals while it waits (closing a tmux window can
send SIGHUP more than once; Ctrl-C at the terminal given back) do not
end it; once the move has finished, the program ends as the first signal
would have ended it, even when the move finished before the screen was
gone, and after the monitor has given its tmux window its name back.
While the picker has `$EDITOR` open on a profile's settings (no action
runs then), it does not catch these signals: one sent then acts as on
any program.

`migrate` itself still refuses a running session: only the screens
suspend one.

## Profiles and accounts

- `~/.claude` is Claude Desktop's, and Claude Code's own when it runs
  without claude-profile. It is listed, under the name `default`, and
  **never launched in**: see [below](#what-claude-is-for).
- Every `~/.claude-<name>` holding `.claude.json` or `.credentials.json` is
  the profile `<name>`, launched with `CLAUDE_CONFIG_DIR=~/.claude-<name>`.
- The profile named after its account is the account's **default
  profile**: see [below](#an-accounts-default-profile).
- A profile's name is lower-case letters, digits, dashes and dots,
  starting with a letter or digit (`work`, `my-work`,
  `platform.example.com`, `a.sb`), or its account's address
  (`me@example.com`, in `~/.claude-me@example.com`):
  - one `@` at most; a dot may be anywhere but first or last, with or
    without an `@` (`.asb` and `asb.` are not names).
  - neither `@` nor `.` first, last or beside another (`a..b` and `a.@b`
    are not names); no capitals (write `Me@Example.com` as
    `me@example.com`) and no `+` or `_`.
  - **A copy of a profile's folder is a profile.** `~/.claude-work.bak`
    is found as the profile `work.bak`, as `~/.claude-work-bak` and
    `~/.claude-me@example.com.bak` are: it is listed, offered in the
    picker and gets a slice and a `claude-work.bak` link: the first
    `setup install` after upgrading writes that link and slice, and
    `doctor` checks it as any profile. It holds the same sessions as the
    profile it was copied from, so `resume <uuid>` of one of them says the
    session exists in several profiles, rather than starting it. Rename such a
    copy out of the way (outside the home folder, or to a name that does
    not start `.claude-`), or list it in `ignore_profiles`. (Earlier
    versions allowed a dot only in a name with an `@`, and passed such
    copies over: see
    [Upgrading: names with a dot and no `@`](#upgrading-names-with-a-dot).)
  - `default` and `tmp` are reserved, and so is every name that starts
    with `profile` (`profile`, `profile-x`, `profiles`,
    `profile@example.com`): `default` is `~/.claude`, `~/.claude-tmp` is
    the temp directory, and the program is the tool under every name that
    starts `claude-profile`. A directory `~/.claude-tmp` or `~/.claude-profile…`
    is not a profile under that name, whatever it holds: it is not
    listed, not started in, not offered in the picker, and left as it
    is. (`extra_profiles` can make it one under another name: see
    [Upgrading](#upgrading-launch-presets-and-setups).) Looked up by such a name (`run --profile`,
    `show`, `apply`, `migrate --to`, an inherited `CLAUDE_PROFILE`), a
    profile is said to be missing with the reason, and `doctor` notes
    each `~/.claude-profile…` that holds `.claude.json` or
    `.credentials.json`. A name is also
    refused when its slice's
    unit name would be longer than systemd's 255 bytes (242 for a name of
    letters and digits; a dash and an `@` count as four).
  - A directory is a profile under the same rule that `new` holds a name
    to: what `new` refuses is not discovered either. An `extra_profiles`
    name follows it too.
  - The name is only a name: nothing checks that `me@example.com` is
    logged in as that account (`profiles.<name>.account` does that for any
    profile).
  - Such a name needs no quotes in a shell (`claude-profile run --profile
    me@example.com`, `CLAUDE_PROFILE=me@example.com`). Its slice is
    `claude-me\x40example.com.slice`, the `@` escaped as `systemd-escape`
    does, and that one does need quotes in a shell
    (`systemctl --user status 'claude-me\x40example.com.slice'`).
  - An address has a second spelling: see below.

### Two spellings of an address

An address and its dashed spelling (`@` and every `.` turned into `-`) are
one name: `me@example.org` and `me-example-org` are the same profile and
the same config. The profile is on disk under whichever spelling it was
made with (`~/.claude-me@example.org` or `~/.claude-me-example-org`), and
either spelling finds it: `run --profile`, `claude-XXX`, an inherited
`CLAUDE_PROFILE`, `show`, `apply`, `settings`, `chrome`, `migrate --from`
and `--to`, `sessions --profile`, and the keys of `profiles`,
`extra_profiles` and the names in `ignore_profiles` in the configuration.
Shown or recorded (`list`, the JSON, the `CLAUDE_PROFILE` Claude is given,
the slice, what was used last), the name is the one on disk. Configs are
the same: `new --config`, `apply --config`, `profiles.<name>.config`,
and the config named after a profile or its account take
either spelling, and what is recorded is the name the configuration has.

- Only the whole dashed form counts: `me-example.org` is neither.
- A name with dots and no `@` (`platform.example.com`) is not an address:
  it has one spelling, and `platform-example-com` is another name.
- Two addresses whose dashed forms are the same (`a@b.c` and `a.b@c`) are
  two names; `a-b-c` then names neither, and saying so is an error that
  names both.
- **Both directories on disk is an error.** With `~/.claude-me@example.org`
  and `~/.claude-me-example-org` both there, nothing can tell which is
  meant: `doctor` reports a FAIL for each, naming both and saying to
  remove or merge one; every command that names either spelling refuses
  (exit 2) with the same words; `list` and the picker show both with that
  warning, and neither is an account's default profile until one is gone.
- `new` makes the directory in the spelling typed, and refuses a name
  whose other spelling is on disk ("already exists as …").
- In the configuration, one name under both spellings among the keys of
  `profiles`, `configs` or `extra_profiles` is a load error that names
  both keys.
- A profile's account is read from `oauthAccount.emailAddress` in its
  `.claude.json` every time. Nothing stores it, so a profile that gets
  logged into another account simply moves to that account's group.
- Credentials are never copied between profiles: each one does its own
  `/login`.

### An account's default profile

The profile that has an account's name, and is logged in to that account,
is the account's default profile. For me@example.com that is
`me@example.com`, in `~/.claude-me@example.com`; its [dashed
spelling](#two-spellings-of-an-address), `me-example-com`, does as well.
Nothing in the configuration says which profile it is: the name and the login
do.

- **Starting it:** by its name, as any profile: `claude-profile run
  --profile me@example.com`, or `claude-me@example.com`. The second is a
  link that `claude-profile setup install` makes: run that again after
  making a profile (see [Once per user on each
  host](#once-per-user-on-each-host)).
- **Finding it:** the picker and the monitor list it first under its
  account, marked `⌂`. `list` and the JSON output do not mark it: there
  it is the profile whose name is its account.
- **Making it:** Enter on the picker's row `⌂me@example.com + create`, or
  `claude-profile new --account me@example.com me@example.com`. It starts
  with the [config](#configs) named after the account when there is one,
  else with the one `default_config` names.
- **Nothing falls back to it.** A launch that does not say which profile
  asks, or is an error (only a [help or version
  request](#how-the-profile-is-chosen) does neither): it does not take the
  account's default profile. A session is resumed in the profile that
  holds it. Where the default profile is missing, its name is the name of
  a missing profile, as any other would be.
- **An account can be without one.** The profile with its name may be
  logged in to another account or to none, or be on disk under both
  spellings, or be in `ignore_profiles`. And an address that cannot be a
  profile's name never gets one: one with a capital, a `+` or a `_` in it,
  or one that starts with `profile`.

<a id="default-is-claude-desktops"></a>

### What `~/.claude` is for

`~/.claude` (with `~/.claude.json`) is where Claude Desktop starts its own
Claude Code sessions. It is also where Claude Code works when nothing
gives it another directory, as when its own `claude` is run and not
claude-profile. Command-line sessions there can overwrite Claude
Desktop's login and settings, so `claude-profile` keeps the directory
reserved for Claude Desktop: it reports on it, and starts and changes
nothing in it. To work at a terminal with the same account, use that
account's [default profile](#an-accounts-default-profile), or any other
profile of it.

- **Refused** (a usage error, exit 2, naming the profiles that can be
  used; [`default`](#the-name-default) is the name `~/.claude` has in
  commands): `run --profile default`; `resume`, and `run -- --resume`, of a
  session only `~/.claude` holds; `migrate --to default`; `chrome default
  CHROME`; `settings default`; `apply default`; `show --expected default`;
  `import --for default`.
- **Ignored:** an inherited `CLAUDE_PROFILE=default` (a session Claude
  Desktop or a bare `claude` started). The picker asks instead, or,
  where it cannot open, the launch is a usage error that says so.
- **Apart:** the picker and the monitor show it first, in a section of
  its own ("Claude Desktop (~/.claude)"), with the account it is logged
  in to on its row, and not under that account; `list` keeps it under its
  account.
- **Not offered:** the picker shows it without a number, never
  starts with the cursor on it when there is another profile, and on it
  `n`, `N`, `r`, `s`, `c` and Enter on a past session only say that it is
  reserved. Its sessions and its plugins can still be looked at, and
  Enter, Enter on a running one goes to its tmux window.
- **Still reported:** `list`, `sessions`, `show`, `which`, `inventory` and
  `monitor` show its account, its sessions or its plugins; `list` and
  `show` mark it as reserved for Claude Desktop, and `doctor` has only a
  note that says so, with its account. `chrome default` and `settings
  --path default` print what is set. The JSON of `list`, `which` and
  `show` says `"reserved": true`.
- **Not managed:** `doctor` does not compare it with any [settings
  files](#configs), and no config is made from it. `import --for PROFILE
  default KEY` reads a value from it, for another profile's files.
- **The one change made in it:** `migrate --move --from default` (or
  `move --from default`) takes a session out, removing it from `~/.claude`
  once the copy is verified.
  That is how sessions leave it; `--copy` leaves it untouched.

What is reserved is the directory, so other ways to it are closed too:

- A profile whose directory resolves to `~/.claude`, to somewhere inside
  it, or to the home directory itself (whose `.claude.json` is Claude
  Desktop's) is reserved under its own name: an `extra_profiles` entry, or
  a `~/.claude-<name>` that is a link.
- `~/.claude` cannot be given a config or settings files: a configuration
  with `config`, `settings_files`, `global_files` or `claude_md` under
  `profiles.default` is rejected.
- `migrate` refuses a destination profile whose `projects`, another of
  the directories it copies into, or `history.jsonl` is a link into
  `~/.claude`.

`claude-chrome` is outside this rule. It asks Claude Code for the login
(`claude auth status`, `claude --claude-in-chrome-mcp`) in the environment
it is run from; run with `CLAUDE_CONFIG_DIR` unset, those read
`~/.claude.json`, and `claude auth status` creates it when it is missing.

A bare `claude` still lands in `~/.claude`: that is where Claude Code
goes by itself, and `claude-profile` is not run. See
[Make `claude` run claude-profile](#make-claude-run-claude-profile).

#### The name `default`

claude-profile calls everything it lists by a profile's name, and
`~/.claude` has the name `default`. Wherever you read or type that word as
a name, it is `~/.claude`, and **not** an account's [default
profile](#an-accounts-default-profile), which has the account's name:

| Where | What `default` stands for |
|---|---|
| a profile in `list`, `sessions`, `inventory`, the picker and the monitor; in the JSON output, `profile`, and the `name` of a profile | `~/.claude` |
| `--profile default`, `--from default`, `show default`, `claude-default`, `CLAUDE_PROFILE=default` | `~/.claude` |
| `"default": true` on a profile in `list --json` | this profile is `~/.claude` |
| PROFILE in `import --for work default settings:model` | `~/.claude`, which the value is read from |

No config is called `default`: `--config default` is an error, and so is a
config of that name in the configuration.

The name is part of what scripts and configuration files rely on, so it
stays as it is. Used as a plain word on this page, "default" keeps its
ordinary meaning: the value when none is given, or the Chrome a profile
uses first.

## Configs

A config is what a new profile starts with, and what the profile is
checked against afterwards. It is a name (`base`, `work`), a directory of
settings files with that name, and a few keys in the
[configuration](#configuration).

claude-profile **manages** a key of a profile's `settings.json` or
`.claude.json` when one of the profile's settings files names it, and only
then. `doctor` says which managed keys are not as the files have them, and
from which file each value comes; `apply` sets them. What the files do not
name is the profile's own: a `/theme` or an "always allow" answer in a
session stays, and `doctor` does not fail on it.

Everything is in `~/.config/claude-profile/`. The smallest set of files
that manages something is these three, of which the first is part of the
configuration.

`config.base.json`:

```json
{
  "default_config": "base",
  "configs": {
    "base": {}
  }
}
```

`configs/base/settings.base.json`, a `settings.json` with only the keys to
manage:

```json
{
  "model": "opus",
  "cleanupPeriodDays": 365,
  "permissions": { "allow": ["Bash(git status:*)"] }
}
```

`configs/base/claude.base.json`, the same for `.claude.json`:

```json
{
  "mcpServers": {
    "playwright": { "type": "http", "url": "http://127.0.0.1:26271/mcp" }
  }
}
```

With them, this makes `~/.claude-work`, gives it those settings and that
MCP server, and logs it in:

```
claude-profile new --account work@example.com work
```

`claude-profile list` shows the configs there are. One is built in:
**`clean`**, which has no files and manages no setting. (The [first
run](#first-run-and-trusted-folders) is still marked as done, and a profile
can [list files of its own](#the-settings-files) with it.)

**`~/.claude` is not managed**, and is not what any config is made from:
it is [reserved for Claude Desktop](#what-claude-is-for). `doctor` does
not check it and nothing changes it. To take a value from it, see
[`import`](#copying-a-value-into-the-files-import).

### The settings files

Each profile has a list of files for `settings.json`, a list of files for
`.claude.json`, and one file for `CLAUDE.md`. Unless its entry in the
configuration says otherwise they are these, with the name of the
profile's config for CONFIG (`base` when none is recorded for it) and the
profile's own name for PROFILE:

| For | Files, in order |
|---|---|
| `settings.json` | `configs/CONFIG/settings.base.json`<br>`configs/CONFIG/settings.host.json`<br>`configs/CONFIG/settings.local.json`<br>`profiles/PROFILE/settings.base.json`<br>`profiles/PROFILE/settings.host.json`<br>`profiles/PROFILE/settings.local.json` |
| `.claude.json` | the same six with `claude` for `settings`: `configs/CONFIG/claude.base.json` and so on |
| `CLAUDE.md` | `configs/CONFIG/CLAUDE.md` |

The names are a convention: `base` for what is the same on every host,
`host` for this host's, `local` for what is only on this machine and in no
repository. The first two can be links into a dotfiles repository. A value
with a token in it belongs in a `local` file.

- **A file that is not there is skipped.** Most of the six usually are
  not.
- **A link that leads nowhere is an error**, and so is a file that is not
  one JSON object: `doctor` fails for the profile, and `apply` changes
  nothing in it. The message names the file. A directory above a listed
  file that is a link to nothing is the same error, and names the link.
- `profiles/PROFILE` is found under [either spelling of an
  address](#two-spellings-of-an-address): the directory that is there,
  else the spelling the configuration has. **Both directories there is an
  error** (`profiles/me@example.org` and `profiles/me-example-org`):
  `doctor` fails for the profile, naming both and saying to remove or
  merge one, and `apply`, `show --expected` and `import` refuse it.
- **With the config `clean` there is no built-in list**: not the files of
  `profiles/PROFILE` either. To give such a profile files, list them in its
  entry.
- A profile whose config is `work` gets the files of `configs/work`, and
  **not** those of `configs/base` as well. To share a file, link it
  (`configs/work/settings.base.json` → `../base/settings.base.json`), or
  list it.
- **The profile `rc`** (the [Remote Control
  server's](#a-remote-control-server)) with no config recorded gets the files
  of `configs/rc`, not those of `configs/base`.

**A list of your own** goes in the profile's entry, and takes the place of
the whole built-in one:

```json
"profiles": {
  "review": {
    "settings_files": ["configs/base/settings.base.json",
                       "~/src/review/settings.json",
                       "profiles/review/settings.local.json"],
    "global_files": [],
    "claude_md": "~/src/review/CLAUDE.md"
  }
}
```

| Key of `profiles.<name>` | Meaning |
|---|---|
| `settings_files` | The files for `settings.json`, in order. |
| `global_files` | The files for `.claude.json`, in order: see [below](#the-keys-of-claudejson). |
| `claude_md` | The one file for `CLAUDE.md`. `""`: none. |

A path is relative to `~/.config/claude-profile/`, absolute, or starts
with `~/`. It is used as it is written: no name is filled in. `[]` is a
list with no files. A key left out has the built-in value (none with
`clean`), whatever the other two say.

`CLAUDE.md` is managed only when its file is there, and then the profile
has a copy of it. Otherwise the profile's `CLAUDE.md` is its own.

### How the files are merged

The files are read in order, and a later one goes over an earlier one. How
depends on what the key means:

| Rule | Keys | What a later file does |
|---|---|---|
| by entry | `env`, `enabledPlugins`, `extraKnownMarketplaces`, `modelSettings` (by model, then by setting), `sandbox`, `permissions`, `hooks` (by event); `mcpServers` in `.claude.json` | Adds an entry, or changes one. The others stay. |
| set | `permissions.allow`, `.deny`, `.ask` and `.additionalDirectories`, `deniedMcpServers`, `allowedMcpServers`, `enabledMcpjsonServers`, `disabledMcpjsonServers`, and the list of each event of `hooks` | Adds members. It cannot take one out. |
| replace | every other key (`model`, `statusLine`, `permissions.defaultMode`, …), and each entry of `env`, `enabledPlugins`, `extraKnownMarketplaces` and `mcpServers` | Gives the whole value. |

So a profile that differs from its config in one thing has a file with
that one thing in it. This `profiles/work/settings.local.json` changes one
key, adds one variable and one permission, and leaves the rest:

```json
{
  "cleanupPeriodDays": 30,
  "env": { "EDITOR": "vi" },
  "permissions": { "allow": ["Bash(ls:*)"] }
}
```

**A set is "contains at least".** `doctor` fails when the profile lacks a
member the files give. A member the profile has beyond those is its own,
and stays. (The denials of claude.ai connectors are the one exception: see
[claude.ai connectors and synced
plugins](#claudeai-connectors-and-synced-plugins).)

**A key has three states**, and `null` is the third:

| The files say | `doctor` | `apply` |
|---|---|---|
| a value | fails when it is missing or different | sets it |
| nothing | does not look at it | leaves it |
| `null` | fails when the profile has it | removes it |

`null` works wherever a key can be named: `"model": null`, `"env":
{"EDITOR": null}`, `"mcpServers": {"playwright": null}`. A later file can
give a value over a `null`, and a `null` over a value. It cannot make a key
unmanaged again that an earlier file names. A `null` inside a list that is
a set is an error.

**Nothing remembers what an earlier `apply` did.** When the files stop
naming a key, it is the profile's own from then on and keeps its last
value. To have it gone, give it as `null`, or take it out by hand.

### The keys of `.claude.json`

`.claude.json` is Claude Code's own file, with the account and the state in
it. The files for it (`claude.base.json` and the others, `global_files`)
may name:

- `mcpServers`: the MCP servers of every project (user scope), by name.
  Each is a definition as Claude Code writes it, or `null`.
- Any other top-level key whose value is a string, a number, `true`,
  `false` or `null` (`theme`, `editorMode`).

Anything else is an error that names the key: `projects`, `oauthAccount`,
`userID`, the marks of the [first run](#first-run-and-trusted-folders)
(`hasCompletedOnboarding`, `lastOnboardingVersion`), and any other object
or list. For folders to trust, use the config's `trusted_folders`.

**No value of a key these files can name is ever printed**, by any command,
nor the definition of an MCP server, nor a value under `env` in
`settings.json`: each can be a token. The key is named, and where a value would be shown it says
`(not shown)`.

### What a config has besides files

These keys are in `configs.<name>` in the configuration. All can be left
out (`"base": {}`).

```json
"configs": {
  "base": {},
  "work": { "account": "work@example.com",
            "links": { "skills/notes": "~/src/skills/notes" } },
  "bare-review": { "plugins": ["code-review@claude-plugins-official"] }
}
```

| Key | Meaning |
|---|---|
| `plugins` | `name@marketplace` entries switched on. A settings file that names the same plugin in `enabledPlugins` has the last word. |
| `links` | A path inside the profile → the path it links to: absolute, or starting `~/`. The path it links to must be there. |
| `claude_ai` | What the profile's claude.ai account brings into it: see [claude.ai connectors and synced plugins](#claudeai-connectors-and-synced-plugins). Left out, all of it, as Claude Code has it. |
| `exact` | `true`: the config is all its profiles have; `apply` removes MCP servers and user-scope plugins it does not give, and `doctor` fails on them. See [Exact configs](#exact-configs). Left out or `false`: they are left alone. |
| `trusted_folders` | Folders the config's profiles trust without Claude Code asking, for example `["~/local"]`: **such a folder's own hooks, settings and MCP servers are used, and they can run commands as you**. Each absolute, or starting `~/`. Left out: none, and Claude Code asks, as it does by itself. Read [First run and trusted folders](#first-run-and-trusted-folders) before using it. |
| `account` | The address `new` asks Claude's login for when `--account` is not given and the configuration does not already give the new profile an account (`profiles.<name>.account`, which then is the one asked for); it is recorded as `profiles.<name>.account` for the new profile. It is not part of what a profile is compared with: `apply` and `doctor`'s config check ignore it. `doctor`'s account check compares the account a profile is logged in as with `profiles.<name>.account`, as for any profile. |

A config takes none of them from another config. A profile with no config
recorded has those of `configs.base`, when there is one.

A config's name is one a profile can have (`work`, `platform.example.com`,
`me@example.com`, and
neither `tmp` nor a name that starts with `profile`, which are reserved: see
[Profiles and accounts](#profiles-and-accounts)), but not `default`, which
[is `~/.claude`](#the-name-default), nor `clean`.

**Which config a new profile gets**, when `--config NAME` does not say:

1. the config with the profile's name (`clean` too);
2. the config with the address of the account it is made for
   (`--account`, else `profiles.<name>.account`; in the picker, the
   account whose "+ new profile" it was);
3. the one `default_config` names.

With none of the three, `new` is a usage error that lists the configs. The
picker's chooser starts on the same config, and the picker's row of an
account's default profile that is not there yet (`+ create`) uses it; with
none of the three, one is chosen there. `claude-XXX` makes a missing
profile XXX only from the config XXX (see `claude-XXX` under
[Usage](#usage)): never from its account's or `default_config`.
A profile and a config with the same name is the normal case; nothing is
refused for it.

### Making a profile: `new`

`new` works the config out (an error stops it before
anything is made), writes the files and links, runs the login, records the
config as `profiles.<name>.config`, then
marks the first run as done and the config's folders as trusted (see
[First run and trusted folders](#first-run-and-trusted-folders)) and sets
the other managed keys of `.claude.json`, then
asks Claude Code itself to add the MCP servers (`claude mcp add-json`,
the definition on stdin: it can hold a token), the marketplaces and the
plugins (`claude plugin marketplace add`, `claude plugin install`). A step
that fails is printed and the rest carry on; `new` then exits 1 and names
the `apply` command that retries.

**Plugins.** One that the files or the config switch on is installed. The
source of its marketplace comes from `extraKnownMarketplaces` in the
settings files:

```json
{
  "enabledPlugins": { "notes@mine": true },
  "extraKnownMarketplaces": {
    "mine": { "source": { "source": "github", "repo": "me/plugins" } }
  }
}
```

A plugin from Claude
Code's plugin directory (`NAME@anthropic-plugin-directory`) needs
none: it is installed as it is, since Claude Code finds that
marketplace itself. A plugin synced from the account (`NAME@synced`) is
left out, with a note. Any other plugin
whose marketplace has no source there, or has one `claude plugin
marketplace add` cannot be given (one pinned to a branch or a
subdirectory, or of another kind), is not installed: that is a
failed step, which says what mends it (list the marketplace under
`extraKnownMarketplaces` in one of the settings files, or add it to the
profile by hand: a marketplace the profile knows is installed from),
and `doctor` reports the plugin.

**The login.** Before it starts, `new` names the account to sign in
with: `Logging in profile work (~/.claude-work) as work@example.com:
sign in with that account.`, or, when it has none (no `--account`,
nothing in the configuration or the config), `…: no account is set for it;
the one you sign in with becomes its account.` The login is Claude
Code's own (`claude auth login --claudeai [--email ACCOUNT]`), with its
output on the terminal. Where stdin is a terminal, the code it asks for
(`Paste code here if prompted >`) is read by `claude-profile`, not by
Claude Code: it is shown as `*` for every character but the last 5, after
the prompt, with the keys of editing a line (as in the picker: arrows,
Home, End, Backspace, Delete, Ctrl-A, Ctrl-E, Ctrl-U, Ctrl-K, Ctrl-W),
and a paste is taken whole. Enter passes the line to Claude Code through
a pipe; when it asks again (a code it does not take), the next line is
read the same way. Nothing of the code but its last 5 characters is
shown, and `claude-profile` writes it nowhere but to the pipe. Typing or
deleting it a character at a time does pass each character through the
5 that are shown (something that records the terminal would see them),
and a code of 5 characters or fewer is shown whole. When the login ends
(the browser may hand the sign-in back by itself), the reading stops at
once and the terminal is as it was. Ctrl-C, or SIGTERM, SIGHUP, SIGINT
or SIGQUIT, ends the login (SIGTERM to it and to whatever it started,
SIGKILL 5 seconds later, or at once on a second signal), and `new`
fails as for any failed login, with exit status 1: `login for profile
NAME failed: it was stopped with Ctrl-C` (or `by SIGTERM`, …). Where
stdin is not a terminal, Claude Code reads it itself, as before.

If the login fails before Claude Code has written anything, the
directory is removed again. If it ends with nobody logged in, or fails
after Claude Code wrote its own files, the directory is left with the
config's files, and the message gives the two commands that finish the
job (the login, then `apply --config`).

If the login ends in another account than the one asked for (`--account`,
the picker's account, `profiles.<name>.account` or the config's
`account`; compared without case), nothing after the login is done:
nothing is recorded in `config.local.json`, no MCP server, marketplace or
plugin is added, no session starts, and `new` exits 1. The owner's
words: "After completing a login for a profile, the tool should
validate it actually logged into the right account." The wrong login is
undone with Claude Code's own `claude auth logout` in the profile's
directory, and the directory is left with what Claude Code and the
config wrote. For example:

```
claude-profile: profile work logged in as me@example.com, not work@example.com, the account it is for: it is logged out again, nothing is recorded in config.local.json and its config's MCP servers and plugins are not added; ~/.claude-work is left as it is: log it in with CLAUDE_CONFIG_DIR=~/.claude-work claude auth login --claudeai --email work@example.com, then finish its config with claude-profile apply --config work work
```

(The message gives the full path.) If the logout fails, or exits 0 with
the account still in `.claude.json`, the message says so instead of "it
is logged out again", with the command to run by hand
(`CLAUDE_CONFIG_DIR=… claude auth logout`). The logout runs without the
calling session's `CLAUDECODE` and `CLAUDE_CODE_*` variables, as the
`claude plugin` and `claude mcp` commands do. With no account to expect,
whatever account the login gives is the profile's, and `new` says which.

The `apply --config` that finishes such a profile checks the account
too: on a profile with no config recorded, a login into another account
than `profiles.<name>.account`, else the config's `account`, is refused
(exit 1, `--dry-run` too; nothing is changed or recorded), with the
commands that put it right: log it out, log it in with `--email`, then
`apply` again. In the right account it records the config and, as `new`
does, the config's account. A profile whose config is already recorded
is not compared by `apply` (`doctor` and every launch compare it with
`profiles.<name>.account`).

### Checking: `doctor`

`doctor` checks every profile but `~/.claude` and those in
`ignore_profiles`, whether or not a config is recorded for it. The files
are read as they are now. It fails on any
difference: a managed key of `settings.json` (compared as JSON, key order
ignored) or of `.claude.json`,
`CLAUDE.md`, a link, a plugin switched on and not installed, an MCP
server, a claude.ai connector the config does not allow and the profile
does not deny, a first run not marked as done where `~/.claude` has had
it, a folder the config trusts and the profile does not. After a `/model
haiku` in `work`, and with its MCP server gone:

```
$ claude-profile doctor
…
FAIL  profile work config (base): 2 differences; to mend, run claude-profile apply work (…)
      settings.json model: differs (from configs/base/settings.base.json)
        -"haiku"
        +"opus"
      MCP server playwright: missing (from configs/base/claude.base.json)
```

The name in brackets is the file the expected value comes from; for a
plugin or a connector it can be the config itself (`config work:
plugins`). What a difference can be:

| It says | Means |
|---|---|
| `missing` | The files give a value, and the profile has none. |
| `differs` | The profile has another value. |
| `present, and must be absent` | The files give `null`. |
| `lacks a member` | A list that is a set is without this member. |
| `differs from the config's` | An MCP server has another definition. |
| `not in the config`, `installed, and not in the config` | An MCP server, or a plugin, that an [exact](#exact-configs) config does not give. |
| `switched on, and not installed` | A plugin. |
| `not allowed by the config, and not denied: …` | A claude.ai connector the profile gets and should not. |
| `denied, and the config allows it` | A claude.ai connector the profile should get and does not. |
| `missing (a link to …)`, `leads to …, not …`, `leads nowhere: …`, `not a link (…)` | A link of the config. |
| `a link to …, not a copy` | `settings.json` or `CLAUDE.md`. |
| `…: not a JSON object: …; apply does not replace it: mend it, or remove it, by hand` | `settings.json` does not parse. `apply` refuses the profile until it does. |
| `…: a key is there twice: "…"; apply does not replace it: …` | `settings.json` has that key twice at its top. `apply` refuses the profile until one is taken out. |

A difference of at most 20 lines is shown as a diff (`-` the
profile's, `+` the files'); a longer one as its counts. Values that
[are not shown](#the-keys-of-claudejson) have none. Numbers
are compared by value (`1.0` is `1`), and no `settings.json` is the same as
an empty one. A `settings.json` that is a link, or that is not a JSON
object, is a difference of its own when anything in it is managed.

It fails too when the configuration gives a config or a list of files to a
profile that is not there (`the profile does not exist`): make the profile,
or take its entry out.

These are notes, and never fail `doctor`:

- An MCP server the profile has and the files do not name, unless the
  config is [exact](#exact-configs): then it fails, and so does a
  plugin installed at user scope that the config does not switch on.
- A profile with nothing to check: no config is recorded for it, there is
  no `configs.base`, and none of its files is there (`none of its settings
  files exists, so nothing is checked`).
- A profile that is not logged in. It is not checked, because `apply`
  would refuse it.

`--configs=warn` reports differences without failing, and `--configs=skip`
leaves all of this out.

A plugin switched on whose marketplace `apply` cannot add (see
[Making a profile](#making-a-profile-new)) is not sent to `apply`: its line says
what mends it.

```
FAIL  profile work config (code): 1 difference, which apply cannot mend: see below
      plugin tool@market: switched on, and not installed: no source is known for its marketplace market, so apply cannot install it; list market under extraKnownMarketplaces in one of the profile's settings files
```

### Setting the managed keys: `apply`

```
claude-profile apply --dry-run work    # what it would do, with the diffs; changes nothing
claude-profile apply work
```

`apply` does this, and changes nothing else:

- **`settings.json`**: sets the managed keys and removes those given as
  `null`. Every other key keeps its value. When there is something to
  change the file is written anew, with its keys sorted, and the old one
  is kept beside it as `settings.json.before-apply`. What is not changed
  is written in the text it had, but for the spacing: a number as it is
  spelled (`1.0`, `1E2`), a string with its escapes, the keys inside a
  value in their order. That holds for the keys nobody manages, for the
  entries nobody manages of `env`, `permissions` and the other objects
  merged by entry, and for the members a set already had. It keeps its mode,
  unless the files give a value under `env`, which may be a token: the file
  written is then for you alone to read (0600), and so is the old one. A
  link is replaced by a copy. A file that is there and is **not one JSON
  object** (a typo, text after the object, nothing in it at all), or has
  **one key twice** at its top, is never replaced: `apply` refuses the profile, with `--dry-run` too, names the
  file and says to mend it or remove it by hand. Nothing in the profile is
  changed and no copy is kept; `doctor` reports it as a difference `apply`
  cannot mend. A file that is not there, or holds `{}`, is filled.
- **`CLAUDE.md`**, when it is managed: replaced, and the old one kept as
  `CLAUDE.md.before-apply`.
- **Links** of the config that are missing or lead elsewhere. A link the
  configuration no longer gives is left where it is: remove it by hand.
- **`.claude.json`**: marks the first run as done and the config's
  folders as trusted, and sets the managed keys, one by one (see [How
  `.claude.json` is changed](#first-run-and-trusted-folders)).
- **MCP servers**, through Claude Code's own commands: adds a missing one;
  one that differs is removed and added again. One given as `null` is
  removed, after its definition is kept in `mcp-servers.before-apply.json`
  in the profile (mode 0600); the line names the file that gives the `null`.
- **Plugins**: installs the missing ones. One the files do not mention
  stays as it is, unless the config is [exact](#exact-configs).

If a session writes `settings.json` at the same moment, that file is left
as the session wrote it, the other steps are done, and `apply` exits 1 and
says `run apply again`. Running sessions are not restarted: most settings
are read when a session starts.

It never replaces
a regular file or directory where a link belongs (it says so and exits
1). It makes, replaces and removes nothing through a directory of the
profile that is itself a link to somewhere else (a hand-made
`~/.claude-x/skills` → `~/src/skills`): `doctor` and `apply` say that the
directory is not the profile's own. The same holds for `plugins/` (and
anything directly in it), `.claude.json` and `.credentials.json`: where one
is a link, Claude Code is not asked to install plugins or to add or remove
MCP servers there. A hard link is not noticed.

It refuses `~/.claude`, a profile that is not logged in, and a profile
[with nothing to check](#checking-doctor). `apply --config NAME` brings the
profile to another config and records that one; without it, nothing is
recorded.

### What a profile should have: `show --expected`

`show --expected` prints the managed keys of `settings.json` with the
values the files give, all merged, and changes nothing. With the
`profiles/work/settings.local.json` [above](#how-the-files-are-merged):

```
$ claude-profile show --expected work
{
  "cleanupPeriodDays": 30,
  "env": {
    "EDITOR": "(not shown)"
  },
  "model": "opus",
  "permissions": {
    "allow": [
      "Bash(git status:*)",
      "Bash(ls:*)"
    ]
  }
}
```

`show --expected-global` prints those of `.claude.json`: names only, as no
value of it is shown.

```
$ claude-profile show --expected-global work
{
  "mcpServers": {
    "playwright": "(not shown)"
  }
}
```

A key that must be absent is shown as `null`. The denials of claude.ai
connectors that `apply` works out are not in it.

### Copying a value into the files: `import`

`import` goes the other way from `apply`: it copies the value a profile has
now into one of its settings files, so that what was set in a session is
kept.

```
claude-profile import work settings:model
claude-profile import work settings:env.EDITOR global:mcpServers.scratch
claude-profile import --file configs/base/settings.base.json work settings:permissions.allow
claude-profile import --drift work
claude-profile import --for work default settings:model
```

- **A KEY** is `settings:` or `global:` (for `.claude.json`) and the names
  down to the key, with dots between them. A dot that is part of a name is
  written `\.`:

  ```
  claude-profile import work 'global:mcpServers.my\.server'
  ```

- **The file** is the last one of the profile's list
  (`profiles/work/settings.local.json`), made if it is not there. `--file`
  names another one of the list; a file that is not in it is refused.
- **`--drift`** takes, in place of KEYs, every managed key the profile has
  another value of, or has and must not. For what the profile lacks there
  is nothing to copy: it says so, and `apply` puts that back.
- **`--for OTHER`** writes to the files of the profile OTHER. That is the
  way to take a value from `~/.claude` (`default`), which has no files. It
  does not go with `--drift`.

It prints the file and the keys, and never a value:

```
$ claude-profile import work settings:model
profiles/work/settings.local.json: settings:model
```

What it writes:

- **It merges**, by [the same rules](#how-the-files-are-merged): what the
  file has beside the key stays, and a list that is a set gets the members
  it lacks. (To take a member out, edit the file.)
- **Only the keys imported change in the file.** Everything else in it
  keeps its bytes: the order of the keys, the spacing, how the other
  values are written. A file that is a link into a git checkout gets a
  diff of the key and no more. A new key goes after the last one of its
  object, and a new member after the last of its list. A value the file
  has already is not written again. A file that is not there yet, or
  holds `{}`, is written with its keys sorted.
- **A value that is one thing is copied whole.** Asked for a part of one
  (`settings:statusLine.command`), it copies all of `settings:statusLine`
  and says so. A key below a list that is a set is refused: import the
  list.
- **A `null`** in the profile's file is not copied where it would say
  "must be absent" in a settings file. Each one left out is named.
- **A later file wins.** When one after the file written gives another
  value, a warning names it: what was imported has no effect until that is
  changed.
- **Tokens.** For a value under `env`, or anything of `.claude.json`, a new
  file is made with mode 0600, and one that others could read is changed to
  0600, which is said. When the file is reached through a link, to a
  repository say, its mode stays and a warning says to check it before it
  is committed.
- **Never into a profile.** It writes nothing in `~/.claude`, in any
  `~/.claude-<name>` directory or an `extra_profiles` one, nor
  `~/.claude.json`, even when a list names a file there.

### First run and trusted folders

Claude Code keeps two things in each profile's `.claude.json` that a new
profile would otherwise be asked for again. `new` and `apply` set them,
`doctor` and `inventory` report a missing one, and **a launch writes
nothing there**.

**The first run.** Without `hasCompletedOnboarding`, Claude Code's first
launch asks for the theme and shows its security note. With any config,
the built-in one too, the profile is marked as having been through them
when `~/.claude.json` says that you have been through them in `~/.claude`.
When it does not say so, nothing is
marked or reported, and Claude Code shows the screens.

**Trusted folders.** Claude Code asks "Is this a project you created or
one you trust?" before it uses a folder, and remembers the answer per
profile. A config can answer it beforehand:

```json
"configs": {
  "work": { "trusted_folders": ["~/local", "~/src/tool"] }
}
```

**What listing a folder means.** The question is the check between a
folder's files and your account. In a trusted folder Claude Code uses
the folder's own settings, hooks and MCP servers without that question
(the settings alone can name commands to run): whoever can write to the
folder can run commands as you, in every profile made from the config. So list only folders that
nobody else writes to and that you do not unpack or clone other people's
work into. It covers:

- **the folders below it, those added later included**, as far as they
  are in no git repository of their own;
- **for a git repository listed by its top folder, all of it**, with its
  linked worktrees (`git worktree`), wherever they are;
- **not the git repositories inside a listed folder.** With `~/local`
  listed, Claude Code still asks in `~/local/tool` when that is a
  repository: list `~/local/tool` too. (Seen with Claude Code 2.1.346; it
  is Claude Code's rule, and another version may have another.)

A folder is absolute or starts with `~/`, with no `..` in it. `/`, the
home folder and any folder that holds it are refused, under any name: a
link that leads to one is refused when the config is used. (Claude Code
itself never records trust of the home folder, but would go by such an
entry for nearly everything in it.) A link is otherwise followed, and
the folder it leads to now is the one recorded, because that is the path
Claude Code looks up; if the link is changed later, `doctor` reports the
new folder as missing, and the old one stays trusted. A path that is
not there is looked up and recorded like any other, so the folder is
trusted from the moment somebody makes it. A path whose links cannot be
followed (a loop, say) is refused.

Trust the profile has for other folders, from your own answers or from a
list that was longer, is never removed and never reported, by an
[exact](#exact-configs) config either. To take trust away, first remove
the folder from `trusted_folders` in every config that lists it (the
next `apply` would otherwise put the trust back), then set
`hasTrustDialogAccepted` to `false` under that folder in `projects` in
the `.claude.json` of each profile, with no session of it running.

**How `.claude.json` is changed.** It is Claude Code's file and holds
your account, so only those values and the
[managed keys](#the-keys-of-claudejson) are set, and every other byte stays
as it is. It is written as Claude Code writes it, so sessions of the
profile may be running: under Claude Code's own lock
(the directory `.claude.json.lock`), to a file beside it that is renamed
over it, with its mode kept. When the lock is held, or something else
writes the file at the same moment, it is tried again for up to 15
seconds; then the step fails, and `apply` retries it. Where it is a link,
nothing is written and each change is a failure. Its contents are never
printed.

### claude.ai connectors and synced plugins

A profile logged in with a claude.ai account gets that account's
connectors (Gmail, Google Drive, Claude Docs, …) as MCP servers named
`claude.ai <name>`, and the plugins synced from it (`NAME@synced`). A
config's `claude_ai` limits that for its profiles:

```json
"configs": {
  "writing": { "claude_ai": { "connectors": ["Claude Docs", "Google Drive"],
                              "synced_plugins": false } }
}
```

| Key | Meaning |
|---|---|
| `connectors` | The connectors the profiles get, by the name Claude Code shows after `claude.ai ` (`"Gmail"`; `"claude.ai Gmail"` is taken as the same). Every other connector of the account is denied. `[]`: none. Left out: every connector, as today. |
| `synced_plugins` | Written to the profile's `settings.json` as `syncClaudeAiPlugins`. `false` stops Claude Code syncing the account's plugins into the profile. Left out: not written (Claude Code syncs them). |

Any other key in `claude_ai` is an error, as elsewhere in the
configuration. A config that has no `claude_ai` (the built-in `clean`
included) changes nothing about either.

**How a connector is denied.** The account's list of connectors is kept
on claude.ai, not in the configuration, so the allow list is turned into
denials when `apply` (and `new`, after the login) runs. It asks Claude
Code which connectors the account has, with `claude mcp list`:

- with the profile's `CLAUDE_CONFIG_DIR`, and without the calling
  session's `CLAUDECODE` and `CLAUDE_CODE_*` variables or
  `ANTHROPIC_API_KEY` and `ANTHROPIC_AUTH_TOKEN` (with either set, Claude
  Code fetches no claude.ai connectors; the denials are worked out for the
  profile's claude.ai login);
- in an empty directory of its own under the temp directory, so that no
  project's servers or choices come into it. From a directory it does
  not trust, Claude Code 2.1.339 was seen to start none of the profile's
  stdio servers (they are listed as "Not checked"); it does connect to
  the HTTP servers and to each connector, over the network, so it takes
  a few seconds;
- stopped after 60 seconds;
- not at all when the profile's `.claude.json` or `.credentials.json` is
  a link (to another profile's file, which Claude Code could write to);
- not at all when the profile trusts the temp directory or a folder above
  it, by hand or through the config's `trusted_folders`: Claude Code
  would then start the profile's stdio servers. Set `tmp_dir` to a
  directory outside the trusted folders.

Claude Code may update the profile's own `.claude.json` while it runs
(as any `claude` command does). Only a config that names its connectors
runs it. Then `apply` writes a `deniedMcpServers` entry
`{"serverName": "claude.ai Gmail"}` into the profile's `settings.json`
for every connector the list does not name. Names are compared without
case (`gmail` allows `Gmail`), and a denial names the connector as
Claude Code does. A connector denied once stays denied: Claude Code does
not list a denied one, so the denials already in the profile's
`settings.json` count as connectors of the account, and so do those
Claude Code has connected to in the profile before
(`claudeAiMcpEverConnected` in its `.claude.json`).

`deniedMcpServers` is a [set](#how-the-files-are-merged): the profile's
own entries that are not a claude.ai connector's (another server's, a
URL's) stay, and those the settings files give are added. For the
connectors it is exact both ways:

- A connector the list allows and the profile denies is a difference, and
  `apply` takes that denial out.
- **A denial in a settings file wins** over the list: a connector that a
  file denies stays denied when the config allows it.
- `"deniedMcpServers": null` in a settings file together with a config that
  names its connectors is an error: the one says that there must be no
  denials, and the other needs them.

If Claude Code cannot be asked, or its answer cannot be read (it lists
no server and does not say there is none, a `claude.ai` line is not
`claude.ai NAME: URL - STATUS`, or it says claude.ai connectors are
disabled because another auth source is set), nothing is taken for "no
connectors": `apply` denies what it knows, says why, and exits 1.

**What `doctor` says.** For each profile whose config names its
connectors, `doctor` runs `claude mcp list` the same way as `apply`
(network, a few seconds per such profile, at most 60). The denials are
part of `settings.json`, so a profile whose denials are not what the
config gives now fails the check like any other key, with the diff. A
connector of the account that the config does not allow and the profile
does not deny yet, one added on claude.ai since the last `apply`, is a
failure of its own: a session started in the profile gets it, which is
what the list is there to stop. It is said once, as the connector's, and
not a second time as the entry `deniedMcpServers` lacks. `apply` mends it.

```
FAIL  profile writing config (writing): 1 difference; to mend, run claude-profile apply writing (…)
      claude.ai connector Gmail: not allowed by the config, and not denied: a session gets it (new on claude.ai since the last apply?) (from config writing: claude_ai)
```

A connector the config allows that the account does not have (a name
mistyped, or one taken off on claude.ai) is a `note`. If Claude Code
cannot be asked, or its answer cannot be read, `doctor` says why in a
`note` and checks against the connectors it knows.

**What `show` and the picker say.** `show` and the picker's `p` pane list
the connectors Claude Code has connected to in the profile and those its
`settings.json` denies, each `on`, `denied`, or `off` (when
`disableClaudeAiConnectors` turns them all off), and whether synced
plugins are on. They read the profile's files and run no program, so a
connector the account has and no session has connected to yet is not
listed, and one taken off on claude.ai stays listed until it is denied.

### Exact configs

By default a config and its files say what its profiles have, and `apply`
adds what is missing; an MCP server or a plugin a profile has beyond that is left
alone. A config with `"exact": true` is all its profiles have:

```json
"configs": {
  "review": { "exact": true,
              "plugins": ["code-review@claude-plugins-official"] }
}
```

For its profiles, `doctor` fails on an extra, and `apply` removes it
through Claude Code's own commands ("the config gives" means here: the
profile's settings files or the config itself). Keys of `settings.json`
that no file names are left alone, exact or not.

- **An MCP server** in the profile's `.claude.json` (user scope) that
  the config does not give: `claude mcp remove --scope user NAME`.
  First its definition is added to `mcp-servers.before-apply.json` in
  the profile (mode 0600; a server kept there before under the same
  name is replaced), and the line `apply` prints names that file. The
  definition itself is never printed: it can hold a token. If it cannot
  be kept (the file is a link, say), the server is not removed.
- **A plugin installed at user scope** that the config does not give:
  `claude plugin uninstall ID --scope user --keep-data`. The config
  gives the plugins it switches on and every plugin those depend on,
  directly or through another (the `dependencies` and
  `optionalDependencies` of each one's installed `plugin.json`; a bare
  name is in the depending plugin's own marketplace). A plugin it lists
  as `false` is not given. Its data directory is kept, and so is its
  marketplace: the line `apply` prints for it names the marketplace and
  gives the command that puts it back, for example

  ```
    plugin notes@mine: uninstalled, the config does not give it; it came from the marketplace mine, and CLAUDE_CONFIG_DIR=/home/me/.claude-review claude plugin install notes@mine --scope user puts it back
  ```

  When the profile does not list the marketplace (its
  `plugins/known_marketplaces.json`), the line says to add the
  marketplace first instead. A plugin that is installed for a project
  too is uninstalled from user scope only.

Left alone, exact or not:

- claude.ai connectors (`claude_ai.connectors` governs them) and plugins
  synced from claude.ai, `NAME@synced` (`claude_ai.synced_plugins`
  governs them);
- folders the profile trusts beyond the config's `trusted_folders`;
- MCP servers and plugins of a project (project or local scope, a
  project's `.mcp.json`), and the servers a plugin brings;
- plugins installed from the plugin directory (`…@anthropic-plugin-directory`:
  Claude Code keeps records of its own for them, in
  `plugins/plugin-directory-bindings.json`): `doctor` notes such a
  plugin, and `/plugin` in a session removes it;
- marketplaces.

`apply --dry-run` lists each removal with the command it would run.
`apply` prints each one as it is made; one that fails is reported, the
rest carry on, and `apply` exits 1. A dry run keeps nothing in
`mcp-servers.before-apply.json`. A plugin's `plugin.json` that cannot be
read stops `apply` and fails `doctor`'s check: what it depends on cannot
be told from an extra. Nothing is removed
through a link: where `.claude.json` or `.credentials.json` is a link,
no server is removed, and where `plugins/` (or an entry of it) is, no
plugin is uninstalled; each is a failure instead.

Until December 2026 a config was called a
setup (`setups`, `profiles.<name>.setup`, `--setup`, `doctor --setups`),
and `configs` held launch presets: see [Upgrading](#upgrading-launch-presets-and-setups).

### What each profile has

`claude-profile inventory` shows, in one table, what every profile has
and how it stands against its config and settings files: one row per plugin, MCP server,
claude.ai connector or skill, one column per profile.
`inventory PROFILE...` shows only the profiles named, in that order; a
name that is no profile's is a usage error (exit 2).

```
                           work       personal
                           standard   —
Plugins
  claude-plugins-official
    clangd-lsp             - 1.0.0    - 1.0.0
    code-review            ✓ 1.0.1    ✓ 1.0.1
    playground                        ! not installed
    superpowers            ✗ 5.0.7    ✓ 5.0.7
MCP servers
  user scope
    notes                  ✗
    playwright             ✓ http     ✓ http
    scratch                + stdio
  claude.ai connectors
    Gmail                  ✓          ✓
    Google Drive           ✗ denied   - denied
    Slack                  ✗
Skills
  user scope
    my-notes               ✓ dir      ✓ dir
    writing-plans          ✓ link
  claude.ai synced
    brand-guidelines       ✓ dir      ✓ dir
Settings and files
  settings.json model      ✗ differs

Totals
✓                          6          6
✗                          5          0
+                          1          0
-                          1          2
!                          0          1

Legend: ✓ as its config has it (or no config)  ✗ doctor reports a difference  + not in its config, doctor only notes it  - installed or known, and off  ! on, and not installed
```

**A cell is `✗` exactly when `doctor` reports that thing as a
difference, and `+` only for what `doctor` notes without failing, apart
from connectors that only Claude Code can report (`doctor` asks `claude
mcp list`; see below).** The marks are taken from the same comparison
`doctor` makes, so the two agree: a profile `doctor` fails has at least
one `✗`, and one it passes has none. The `✗` total can be more than the
number of differences `doctor` counts: one difference about a link
(`skills/<group>`, or `skills` itself) marks every skill under it.

| Cell | Means |
|---|---|
| `✓ 1.6.0` | It has it, and `doctor` finds nothing wrong with it: what its config gives, or something the config does not govern (a skill directory of the profile's own, a synced skill, a plugin no settings file names); or nothing is managed in the profile. |
| `✗` | `doctor` reports a difference: the config gives it and the profile lacks it, has it set otherwise (a plugin switched off, or on where the config has it off), defines it otherwise, links it elsewhere, or has not installed it; the settings files give it as `null` and the profile has it; a connector that is on and that the config does not allow or a settings file denies, or that is denied and that the config allows; or, under an [exact config](#exact-configs), an extra plugin or MCP server. |
| `+ stdio` | The config does not give it, and `doctor` only notes it: an MCP server under a config that is not exact, or a plugin from the plugin directory under an exact one. |
| `- 1.0.0` | Installed (a plugin) or known (a connector, denied or off) and switched off, and `doctor` finds nothing wrong. |
| `! not installed` | Switched on and not installed, where `doctor` does not count it: no settings file names the plugin, or it is synced from the account (`NAME@synced`). |
| empty | It neither has it nor is given it, or it is off and not installed. A row with no mark in any column is left out (`--json` still lists the thing). |

After the mark: a plugin's installed version (or `not installed`), an
MCP server's transport (`stdio`, `http`, `sse`), a connector's state when
it is not on (`denied`, `off`), a skill's kind: `link` (reached through
a link in `skills`) or `dir` (the profile's own). A thing the profile
lacks has no version.

The rows are grouped: plugins by marketplace, then MCP servers (the
profile's own, set for every project, then claude.ai connectors, one row
whatever the case of the name), then skills (the entries of the
profile's own `skills` directory, then those Claude Code syncs from the
account under `skills/synced`, by name), then **Settings and files**:
every other difference `doctor` reports, by `doctor`'s name for it (a
key of `settings.json` or of `.claude.json`, `deniedMcpServers` only when entries that are no
connector's differ too, `CLAUDE.md`, a link in `agents`, `commands`,
`output-styles` or elsewhere, a hidden entry of `skills` such as
`.trash`, `settings.json` being a link, the first run not marked as done,
a folder the config trusts and the profile does not), with what it is (`missing`,
`differs`, `extra`). That group is there only when some profile shown
has such a difference. A skill that comes with a plugin is not a row:
`--json` gives each plugin's skills.

The header gives each profile's name, and under it the config recorded for
it, or `settings files` when none is recorded and it is checked all the
same: `—` when nothing is managed in it, and the config's name with
`(unchecked)` when it is not checked (it is not logged in, a settings file
cannot be read, or a link of the config leads nowhere; with no config
recorded that is `—` too): a warning says why. A profile that is not checked has no `✗` and no `+`. Under the
rows are the totals of each mark for each profile, and the legend.

Marks are coloured (✓ green, ✗ red, + and ! yellow) when the output is
a terminal and `NO_COLOR` is not set. Each column is as wide as its
widest cell; when the table is wider than the terminal (`COLUMNS`, else
the terminal's own width), the headers are cut to fit with `…`, never
the cells and never wrapped. When the width is not known (the output is
not a terminal and `COLUMNS` is not set), nothing is cut.

Nothing is run to find this out. The settings files are read as they are
now, as `doctor` does. The claude.ai connectors are those Claude
Code last recorded in the profile (the ones it has connected to there,
and the ones its settings deny), where `doctor` also asks Claude Code
(`claude mcp list`): a connector added on claude.ai since Claude Code
last ran in the profile is not a row yet, though `doctor` may already
report it. One the config allows that the profile has no record of is
no row of that profile's. `~/.claude` is included, as `default`:
reading it changes nothing. The exit status is 0 whatever
differs: `doctor` is the check that fails.

`--json` prints the same as `{"profiles": [...]}`: see
[For other tools](#for-other-tools).

### Updating plugins

Claude Code's auto-updater is off where `DISABLE_AUTOUPDATER=1` is set
(for example in `/etc/claude-code/managed-settings.json`), and that turns
off its plugin auto-update too. Where it is on, it updates plugins inside
a session, some minutes after its first message. `claude-profile plugins
update` updates them instead, outside every session, from a timer that
`setup install` installs: `claude-profile-plugins-update.timer`, hourly
with up to 15 minutes' random delay (a run missed while the machine was
off happens when it is next on), starting
`claude-profile-plugins-update.service` (`Nice=10`, stopped after 15
minutes). A running session keeps the plugins it loaded; it gets the new
ones when it is restarted. Updates do not wait for a profile's sessions to
end.

The service runs in the systemd user manager's environment, not a
shell's: put what `claude` needs there (`PATH` to `claude` and `node`,
`SSH_AUTH_SOCK` for a marketplace cloned over ssh) through
`~/.config/environment.d/*.conf` or `systemctl --user import-environment
PATH SSH_AUTH_SOCK`. `setup install` writes the units only when it is run
through a path whose file name starts with `claude-profile` (the program's
own file, or a link of that name to it, which the service then runs):
under any other name the program is a launcher. Otherwise it says so and
exits 1.

`setup install` enables the timer when it writes the timer's file: the
first time, and when a new version changes it. To turn the updates off,
run `systemctl --user disable --now claude-profile-plugins-update.timer`:
it stays off through later `setup install` runs (`doctor` keeps a note
about it). `setup uninstall` removes it altogether.

For each profile (every profile but `~/.claude`, unless profiles are
named; naming it, as `default`, is refused):

1. `claude plugin marketplace update` refreshes every marketplace.
2. Each plugin installed in user scope is compared with the marketplace's
   copy, as just refreshed. How depends on the plugin's source in the
   marketplace:
   - a directory of the marketplace: its files, by name and content
     (`.git`, `__pycache__` and Claude Code's `.in_use` and `.orphaned_at`
     left out);
   - a repository of its own pinned to a commit (`sha`): that commit with
     the one the copy was made from (`gitCommitSha` in
     `plugins/installed_plugins.json`);
   - a repository followed at its branch, a marketplace that is not in
     `known_marketplaces.json` (Claude Code's plugin directory,
     `…@anthropic-plugin-directory`, which it resolves itself), or anything
     else: not compared, since what it would get is not on disk.
3. `claude plugin update NAME@MARKETPLACE --scope user` runs only where
   the copy could not be compared, or where the marketplace gives another
   version: it goes by the version alone.
4. Where the version is the same and the copy differs, which `claude
   plugin update` would never fetch, the plugin is uninstalled (keeping
   its data) and installed again, and its `enabledPlugins` entry in
   `settings.json` is put back on, off or absent as before: the whole
   file as it was when the entry is all that changed, else only the
   entry. Install leaves the entry on; any other value found there was
   set since (by hand, in a session), and is left, with a line on stderr.
   The file is replaced by a rename, in its mode, and never through a
   link.
5. Nothing runs for a plugin that is the marketplace's.

The reinstall is recorded (in `~/.local/state/claude-profile/`) before the
uninstall and the record removed once the plugin is back. A run stopped in
between (the 15 minutes, Ctrl-C) or whose install failed leaves the
record, and every later run first finishes such a reinstall, for any
profile: it installs the plugin and puts `settings.json` back. `doctor`
notes each record left. A record that can never be finished (the profile
is gone, the marketplace no longer lists the plugin, or has left
`known_marketplaces.json`) is removed by the next run, with a failure
that says so. To give one up by hand, delete its file in
`~/.local/state/claude-profile/plugins-update-pending/` (and install the
plugin yourself if you want it).

A reinstall that fails, or after which the copy still differs, is a
failure of that run, and is remembered with what the marketplace offered
(a digest of its files, or its commit): the plugin is not reinstalled
again by the timer, with a line on stderr each run and a note in
`doctor`, until the marketplace offers something else. A run that names
the profile (`claude-profile plugins update work`) tries it again
whatever was remembered. The memory is
`~/.local/state/claude-profile/plugins-update-failed.json`, written as it
changes; deleting it forgets every failure. Entries for a profile or a
plugin that is gone are dropped by each run, and a file that cannot be
read is said, ignored and written anew.

Not updated, and listed with `-v`: plugins synced from the claude.ai
account (`NAME@synced`, which Claude Code syncs itself), plugins installed
in project or local scope (they belong to a project, and are updated from
it), and plugins whose marketplace's clone no longer lists them
(`claude plugin update` can only fail on them). A profile whose `.claude.json`,
`.credentials.json`, `plugins/` or an entry of `plugins/` is a link is
left with a line on stderr, as `apply` leaves it: the plugins are another
profile's. A profile whose `settings.json` is a link gets no reinstall
(that would write through it), with a line on stderr each time; new
versions still come through `claude plugin update`.

Each `claude` runs with the profile's `CLAUDE_CONFIG_DIR` and without the
calling session's `CLAUDECODE` and `CLAUDE_CODE_*` variables. A profile
that fails is said on stderr and the others go on; the status is then 1.
A plugin uninstalled and not installed again is said in capitals, with
the command that installs it. Two runs at once take turns through a lock
file, `~/.local/state/claude-profile/plugins-update.lock`: a run typed
while the timer's runs waits for it to end, and says so. The lock and the
records are found from `HOME` alone, not `XDG_STATE_HOME`, which the
timer's environment and a shell's may set differently. `--dry-run`
compares with the marketplaces as last fetched, runs no `claude` (and
needs none), and takes no lock.

```
$ claude-profile plugins update
work: review@claude-plugins-official 1.0.1 -> 1.1.0
work: my-conventions@mine 1.1.0 reinstalled (same version, new content)
```

### A Remote Control server

`claude remote-control` is Claude Code's server mode: it stays connected
to claude.ai, and sessions are started on the machine from the web, the
desktop app and the phone. On a machine that is always on, a systemd user
unit runs it in a profile of its own. `claude-profile remote` looks after
such a server. It does not write or enable the unit, or the timers that
run `watchdog` and `refresh`: whoever sets the machine up does, and every
command is told the unit with `--unit` (required) and the profile.

A unit that works with it runs Claude Code's own program with the
profile's directory, and stays down until the profile is logged in:

```
[Unit]
ConditionPathExists=%h/.claude-rc/.credentials.json

[Service]
WorkingDirectory=%h/claude-rc
Environment=CLAUDE_CONFIG_DIR=%h/.claude-rc
Environment=CLAUDE_PROFILE=rc
ExecStart=%h/.local/bin/claude remote-control --name %H
Restart=always
RestartSec=30

[Install]
WantedBy=default.target
```

The server is the unit's main process: the unit must start `claude`
itself, not a shell or another program that starts it (the version and
the connections read would be that program's). What is said of it is read from
systemd (`systemctl --user show`) and from `/proc`; no request is made in
the account's name, and the profile's login is never read.

- **Connected** means the server process itself holds at least one TCP
  connection that is established and whose other end is not this machine
  (it waits on a long-lived request for work, so a connected server
  always holds one). The connections of the sessions it started are not
  counted. It is what the kernel says: a connection whose other end went
  away without a word still counts until the kernel gives up on it. A
  server that reaches the internet only through a proxy on this machine
  holds none that counts, and is never seen as connected: the watchdog
  is not for such a machine.
- **Its sessions** are the running sessions that the server started
  (`claude` processes below it), whichever profile's directory holds
  their records. One started by hand in
  the same profile is not counted: a restart of the unit does not end it.
  A session is **idle** when Claude Code's own record says `idle`; busy,
  waiting for an answer, and just started all count as not idle, and so
  does a Claude Code the server started that has written no record yet.
- **Out of date** means it runs another Claude Code than the installed
  one, or one whose file an update has deleted (see [Sessions on an old
  Claude Code](#sessions-on-an-old-claude-code)).

A restart is `systemctl --user restart UNIT`, which ends the server and
everything in the unit's control group with it: its sessions, and any
program one of them left running (a tmux server started from a session
is in that group too). Each restart is one line on standard output that
says why, and how many sessions that were not idle ended with it.

**`remote status`** prints the profile and its account, the unit's state
and whether it is enabled, the server's PID and Claude Code version, its
connection, and its sessions. It changes nothing and exits 0 whatever it
finds. `--json` is for other tools (see [For other tools](#for-other-tools)).

```
$ claude-profile remote status --unit claude-remote-control.service rc
profile      rc (me@example.org)
unit         claude-remote-control.service: active, enabled
server       PID 3993667, Claude Code 2.1.339 (installed: 2.1.346)
connection   connected (2 connections)
sessions     1 running, 0 not idle
```

**`remote watchdog`** makes sure the server is connected while the
network is up. Run it every few minutes.

- A unit that is `inactive` or `failed` is started, when the network is
  up.
- A unit that is `active` and whose server holds no connection, while
  the network is up, gets a strike. At `--strikes` strikes in a row (2)
  the unit is restarted. One strike is not enough: a run can fall just
  after the server's start. Strikes are counted for one server process,
  and a run that finds it connected, or the network down, clears them.
- A restart that does not get the server connected is not made again at
  once. After the watchdog's first restart the next is at least 20
  minutes later, the one after that 40 minutes, doubling up to 6 hours,
  until a run finds the server connected. The runs in between exit 1
  and say so (`still not connected after 2 restarts by the watchdog …`):
  a login that has lapsed looks like this, and no restart puts it right.
- **The network is up** when a TCP connection to `--probe`
  (`api.anthropic.com:443`) is made within 10 seconds, directly: a
  machine that reaches the internet only through a proxy is always
  "down" to it, and its server is never restarted. While it is not,
  nothing is started, restarted or counted: the server reconnects by
  itself when the network is back.
- Left alone, with a line that says so and exit 0: a profile that is not
  logged in, a unit that is not enabled (`systemctl --user disable` it to
  keep it down), and a unit in between states (`activating`, …).
- Exit 1 when systemd cannot be asked or has no unit of that name, a
  start or restart fails, or a restart is being held back as above.
- A run that finds another `watchdog` of the same profile, or a
  `refresh` at its restart step, checks nothing and exits 0.
- Exit 1, with no strike, when the server's connections cannot be read
  from `/proc`.

**`remote refresh`** keeps the profile and the server current. Run it
hourly, after whatever installs a new Claude Code.

1. The profile is brought to its config and [settings
   files](#the-settings-files), as `claude-profile apply PROFILE` does,
   whether or not a config is recorded for it (skipped when nothing is
   managed in it). With none recorded, a profile called `rc` gets the files
   of `configs/rc`, and none of `configs/base`; any other gets those of
   `configs/base`, so record a config of its own for one that is not to have
   them.
2. Its plugins are updated, as `claude-profile plugins update PROFILE`
   does. Sessions started after this get both.
3. A server that is out of date is restarted: at once when all of its
   sessions are idle, and otherwise once it has been out of date for
   `--force-after` (`24h`; `0` never waits), counted from the first run
   that found this server process out of date. Until then each run says
   how long is left. It is restarted once for each installed version: if
   the server is still on another Claude Code afterwards (the unit starts
   a `claude` of its own, not the installed one), the next runs exit 1
   and say so instead of restarting it every hour.

A unit that is not running is not started (that is the watchdog's), and a
profile that is not logged in is left alone (exit 0). Exit 1 when a step
failed (while the network is down the plugins update is one that does),
or systemd has no unit of that name; the later steps are still done.
Unlike the watchdog it does not ask whether the unit is enabled: a server
that is running is brought up to date.

Both keep one small record per profile,
`~/.local/state/claude-profile/remote-PROFILE.json` (the server process
it is about, its strikes, since when it is out of date, the watchdog's
restarts in a row and the version refresh last restarted for), and take
a lock beside it while they look at the server and restart it, so the
two never decide at the same time. (`refresh` applies the config and
updates the plugins before it takes the lock: a watchdog can run
meanwhile.)

## Configuration

The configuration is three files in `~/.config/claude-profile/` (or under
`$XDG_CONFIG_HOME`), read in this order and merged:

| File | For |
|---|---|
| `config.base.json` | What is the same on every host. It can be a link into a dotfiles repository. |
| `config.host.json` | What is this host's. It can be such a link too. |
| `config.local.json` | What is only on this machine. **This is the one the commands write**; they only read the other two. |

Each is optional, and a file that is not there is skipped. A link that
leads nowhere is an error, and so is an unknown key. How a later file goes
over an earlier one:

| Keys | Merged |
|---|---|
| `profiles`, `configs`, `chromes`, `extra_profiles`, `display`, the limits, and a config's `links` | By name, and inside each profile, config and Chrome by key. |
| `ignore_profiles`, and a config's `plugins` and `trusted_folders` | Together: the lists' members, each once. |
| `accounts` | Together, by address: a later file's entry for the same address takes the earlier one's place. |
| every other key, `settings_files`, `global_files`, `claude_ai` and a profile's `chromes` among them | The later value is the whole value. |

`null` in a later file for a key in the table below, `_comment` apart, gives
it its default again (`"session_limits": null`, `"tmp_dir": null`,
`profiles.<name>.config`). It does not take away one entry whose name is
yours: one limit in `session_limits`, one link, one extra profile, one
config or one Chrome. A limit, a link, an extra profile or a Chrome given as
`null` is an error, and a config is left with nothing in it. To take such an
entry away, an extra profile among them, leave it out of every file.

What is wrong with one file's text or keys is an error that names that file; what is
wrong with the three merged names the directory and the files:

```
claude-profile: /home/me/.config/claude-profile: config.base.json and config.local.json together: default_config: no config named "nosuch" (configs: clean, base)
```

`config.json`, the one file there was before, is not read: see [Upgrading:
configs are settings files](#upgrading-configs-are-settings-files).

You, claude-profile and claude-chrome write `config.local.json`. Every
command that
writes it (`chrome PROFILE CHROME`, the picker's `c`, `colour ACCOUNT` with a
colour or `--clear`, `new`, the picker's "+ new", `apply`, and
`claude-chrome start` when it adds a purpose Chrome) makes this
its first key, wherever a `_comment` was before and whatever it said (a
file with an older text gets this one at the next write):

```
{
  "_comment": "claude-profile writes this file: each of its commands that changes a setting rewrites the layout and puts this comment first. Use the command for a setting that has one and edit the other keys by hand; claude-profile's README says which are which.",
  ...
}
```

Every other key (the `...` above) keeps its place and its value. The one
file this does not happen to is one with `_comment` twice in the same
spelling: a key repeated in one object is refused by every write,
`_comment` included, and the file is left as it was (`the key "_comment"
is there twice in one object`); delete one of the two. Reading the file,
`_comment` is accepted at the top level only, must be a string, and its
text is ignored; it is in no command's output.

**Which keys have a command, and which you edit.** Four keys are set
by a command: `profiles.<name>.chromes` (`chrome PROFILE CHROME`, the
picker's `c`), `profiles.<name>.config` (`new`, the picker's "+ new",
`apply`; `new` also writes `profiles.<name>.account` when the config
names an account) and an account's `color` in `accounts` (`colour ACCOUNT`, which
also adds an account that is not in `accounts` yet; it removes none),
and a new purpose Chrome in `chromes` (`claude-chrome start`, which adds
`chromes.<name>` for the session's account and changes or removes none:
see [A purpose Chrome of your own account](#a-purpose-chrome-of-your-own-account)).
Every other key in the table below, `_comment` apart, is set
by editing a file, `config.local.json` or one of the other two, and that is the
normal way to set it (the rest of `chromes` too: issue #10). A key that
gains a command joins the four above. A hand edit is
kept: the commands keep every key they find, and `claude-profile doctor`
names a key or a value that does not load. Nothing locks the file, and a
command replaces it whole from what it read a moment before: save your
edit before you run a command that writes the file, and reload the file
in your editor afterwards, because saving the older text undoes what
the command wrote.

```json
{
  "accounts": ["me@example.com", "claude@example.com", "claude@example.org"],
  "ignore_profiles": ["old"],
  "default_config": "base",
  "profiles": {
    "west-corp": {"account": "claude@example.org", "config": "west-corp",
                  "slice_limits": {"MemoryMax": "24G"}}
  },
  "configs": {
    "base": {},
    "west-corp": {"account": "claude@example.org", "trusted_folders": ["~/west-corp"]}
  }
}
```

| Key | Meaning | Default |
|---|---|---|
| `_comment` | The note on who writes the file. A string; its text is ignored. Top level only. Written first, with the text above, by every command that writes `config.local.json`. | none |
| `accounts` | Accounts the picker and `list` always show, even with no profile. Each entry is an email, or `{"email", "color"}` (see below); `colour ACCOUNT` writes the `color`. | none |
| `claude_path` | The real `claude` binary. | the first `claude` on `PATH`, else `~/.local/bin/claude` or `~/.claude/local/claude` (where Claude Code installs itself), that isn't claude-profile |
| `tmp_dir` | Claude's temp directory (`CLAUDE_CODE_TMPDIR`, `TMPDIR`). Must be on disk, and `<tmp_dir>/claude-<uid>` at most 44 bytes. | `~/.claude-tmp` |
| `link_dir` | Where `setup install` makes the `claude-XXX` launcher symlinks, one per profile and per config. Made if it is not there and there is a link to make. Put it on `PATH`. | `~/bin` |
| `ignore_profiles` | Discovered profiles to hide. | none |
| `extra_profiles` | Profiles outside `~/.claude-*`: name → directory, absolute or starting with `~/` (a relative or an empty one is an error). | none |
| `session_limits` | Limits for every session's scope. | `MemoryHigh=6G`, `MemoryMax=8G`, `MemorySwapMax=2G`, `TasksMax=4096` |
| `profiles.<name>.account` | The account this profile should be logged into; a mismatch is a warning (a launch) or a failure (`doctor`), and `new` refuses a login into another. | none |
| `default_config` | The [config](#configs) a new profile starts with when there is none with its name or its account's address. | none (`new` needs `--config`) |
| `profiles.<name>.config` | The [config](#configs) the profile was made from; `doctor` compares the profile with it. Written by `new` and `apply --config`. Not for `default` (`~/.claude`). | none (the files of `configs/base` are used; for `rc`, those of `configs/rc`) |
| `profiles.<name>.settings_files`<br>`profiles.<name>.global_files` | The profile's [settings files](#the-settings-files) for `settings.json` and for `.claude.json`, in order. Not for `default`. | the six built in |
| `profiles.<name>.claude_md` | The file the profile's `CLAUDE.md` is a copy of; `""` for none. Not for `default`. | `configs/CONFIG/CLAUDE.md` |
| `configs.<name>` | A [config](#configs): `plugins`, `links`, `claude_ai` (`connectors`, `synced_plugins`), `exact`, `trusted_folders`, `account`. The name is one a profile can have. | `clean` is built in |
| `profiles.<name>.slice_limits` | Limits for all of the profile's sessions together. | none |
| `profiles.<name>.session_limits` | Per-session overrides for this profile. | none |
| `profiles.<name>.chromes` | The Chromes this profile's sessions may use, by name; the first is the default. Each must exist in `chromes`; a Chrome may be listed by several profiles. `claude-profile chrome` and the picker's `c` write this key. | none |
| `chromes.<name>.account` | The Claude account the Chrome's extension is signed in to. | required |
| `chromes.<name>.purpose` | Makes it a purpose Chrome (an account has one per purpose; two accounts may each have their own); without it, it is an account Chrome. `claude-chrome start` adds one for the session's account: see [A purpose Chrome of your own account](#a-purpose-chrome-of-your-own-account). | none |
| `chromes.<name>.hosts` | Purpose Chrome only: dotted host names it may reach (plus their subdomains); no single labels such as `localhost`, no IP addresses. | no host limit |
| `chromes.<name>.home` | Purpose Chrome only: its `https://` start page; with `hosts`, on one of them. | none |
| `chromes.<name>.color` | Purpose Chrome only: overrides the account's colour. An account Chrome always has its account's colour. | the account's |
| `chromes.<name>.cdp` | `true` starts the Chrome with the DevTools protocol on a pipe, for `claude-chrome cdp` (see "CDP" below). A change takes effect only when the Chrome is restarted; `start` refuses to reuse a running Chrome whose setting differs. Never the implicit default Chrome. | `false` |
| `display.mode` | Where this host's Chromes appear: `auto`, `xephyr` (nest in the current desktop) or `vnc` (claude-chrome's own VNC server). | `auto` |
| `display.limits` | Limits for each Chrome's scope. | none |
| `display.vnc_display` | Pins the VNC display number (0 to 99). | lowest free from `:50` |

Limits accept `CPUQuota`, `CPUWeight`, `MemoryHigh`, `MemoryMax`,
`MemorySwapMax` and `TasksMax`, with systemd's syntax.

### XDG directories

Both programs read the XDG base-directory variables the same way:

| Variable | Without it | What is there |
|---|---|---|
| `XDG_CONFIG_HOME` | `~/.config` | `claude-profile/` (the three `config.*.json` files, `configs/` and `profiles/`), the slice units (`systemd/user/`), the temp directory's rule (`user-tmpfiles.d/`); where `claude-chrome list` looks, the user's own Chrome (`google-chrome/`) and whether Chrome Remote Desktop is set up (`chrome-remote-desktop/`, only read) |
| `XDG_STATE_HOME` | `~/.local/state` | `claude-profile/last.json` |
| `XDG_DATA_HOME` | `~/.local/share` | claude-chrome's themes (`claude-chrome/themes/`) |
| `XDG_RUNTIME_DIR` | `~/.cache` for claude-chrome's records | claude-chrome's records (`nested-chrome/`, `nested-chrome-sessions/`, `claude-chrome/`); the session bus (`bus`) when `DBUS_SESSION_BUS_ADDRESS` is unset; the display manager's `gdm/Xauthority` (only read) |

A variable that is empty, or that does not hold an absolute path, is
ignored, and the directory is the one in the second column. The XDG Base
Directory specification says so ("If an implementation encounters a
relative path in any of these variables it should consider the path
invalid and ignore it"), and there is no message. A relative path would
name a different directory each time the program changes directory:
claude-profile changes to a session's directory before it writes the
slice units and `last.json`, which would then land in the project the
session is started in. With a relative `XDG_RUNTIME_DIR`, whatever
needs one and has nothing to use instead says what it says without one
(`there is no session bus …`).

One place does not ignore a relative value: when `claude-chrome list`
and `claude-profile list` work out which directory a *running* browser
uses, they read that browser's own `XDG_CONFIG_HOME` as Chrome does,
and Chrome uses a relative one as it is.

`XDG_CACHE_HOME` is not in the table: neither program reads it or puts
anything there. Chrome places its own disk cache.

`CLAUDE_CHROME_RUNTIME_DIR` puts claude-chrome's records somewhere other
than `XDG_RUNTIME_DIR` (the session bus and systemd still use that one).
It is there to keep a caller away from the records of real sessions:
claude-chrome's tests set it, and a sandbox can. So it is not ignored
when it is not an absolute path, which would put the caller on the very
grants and Chromes it meant to stay away from. Every claude-chrome
command that uses the records (all in the table of commands but `list`)
refuses with exit 64:

```
claude-chrome: CLAUDE_CHROME_RUNTIME_DIR="run" is not an absolute path: it must be one, or not set (it keeps the records out of XDG_RUNTIME_DIR, so it is not ignored as a relative XDG variable is)
```

and `claude-chrome guard` exits 1 without a decision, so Claude Code
blocks the call (`onFailure: block`). An empty value is no override.
claude-profile does not read the variable.

### Colours and Chromes

```json
{
  "accounts": [
    "me@example.com",
    {"email": "claude@example.com",
     "color": {"light": "#eb6834", "dark": "#f07a4a", "xterm": 208}}
  ],
  "profiles": {
    "work": {"account": "claude@example.com",
             "chromes": ["claude-example-com", "discord"]}
  },
  "chromes": {
    "claude-example-com": {"account": "claude@example.com"},
    "discord": {"purpose": "discord", "account": "claude@example.com",
                "hosts": ["discord.com", "discordapp.com", "discord.gg"],
                "home": "https://discord.com/channels/@me"}
  },
  "display": {"mode": "auto", "limits": {"CPUQuota": "25%", "MemoryMax": "2G"}}
}
```

- **Colours.** An account's `color` has `light` and `dark` (`#rrggbb`, for
  light and dark backgrounds) and `xterm` (an xterm-256 index, 16 to 255);
  all three are required. `claude-profile colour` writes it: see
  [Setting an account's colour](#setting-an-accounts-colour).
- **Accounts without a colour.** Every account without a `color` has the
  same one, the reserved colour, a neutral grey:

  | xterm | light | dark |
  |---|---|---|
  | 243 | `#767676` | `#767676` |

  - It is the same for every such account: it depends on neither the email
    nor the colours that are configured. Two accounts without a colour look
    alike, and look "not set up yet".
  - `#767676` is xterm index 243's own value. It reads on a black and on a
    white background (contrast 4.6:1 and 4.5:1).
  - No account may be given it. An account's `color` whose `xterm` is 243,
    or whose `light` or `dark` is `#767676`, is an error that names the
    account, for example `accounts[1].color (claude@example.com): xterm:
    243 is reserved for accounts without a configured colour`. Like any
    other error in the configuration, it stops every command of
    `claude-profile` and `claude-chrome` that needs it, until it is
    mended: choose another colour, or remove `color`. `claude-profile
    colour` refuses it before it writes anything.
  - A purpose Chrome's own `color` is not checked against it.
  - Other tools that keep their own copy of the colour, for when
    `claude-profile` cannot be run, should use exactly these three values.
    There is no palette and no hash of the email any more: earlier
    versions chose from six colours (xterm 141, 204, 220, 51, 170, 118) by
    a hash, and a tool that still does so disagrees with `list --json`.
- **Chromes** are agent browsers run by `claude-chrome` (see below). A Chrome's name uses
  lower-case letters, digits and dashes, starting with a letter or digit
  (`tmp` is allowed). Its user-data-dir is derived from the name: `~/.config/chrome-nested-<name>` for an account
  Chrome, `~/.config/chrome-purpose-<name>` for a purpose Chrome.
- **Upgrading.** A `claude-profile` older than a key rejects a file that uses
  it, so install the new package on a host before its files gain it. (One
  from before the three files does not read them at all, only the old
  `config.json`.)
  `claude-profile doctor` names a key it doesn't know: a newer
  claude-profile's key, one an older version had and this one has not
  (see [Upgrading: launch presets and setups](#upgrading-launch-presets-and-setups)),
  or a typo.
- **Upgrading: names with `@`.** A `claude-profile` from before a
  profile's name could be an address does not list
  `~/.claude-me@example.com`, and rejects a file that names such a
  profile (`invalid profile name "me@example.com"`). `new` writes the
  profile's name there
  (`profiles.<name>.config`), so a file shared between hosts needs
  the new package on all of them before the first such profile is made.
- <a id="upgrading-names-with-a-dot"></a>**Upgrading: names with a dot and no `@`.** A `claude-profile` from
  before such names (issue #90) does not list
  `~/.claude-platform.example.com`, and rejects with an invalid-name
  error a file that names such a profile or config (for a
  profile, `a dot is only allowed in an email address`), so a file shared between hosts needs the new package on all of
  them before the first such profile or config is made. The new one finds
  a copy such as `~/.claude-work.bak` as a profile (see
  [Profiles and accounts](#profiles-and-accounts)).
- **Upgrading: `_comment`.** A `claude-profile` or `claude-chrome` older
  than the key rejects a file that has it (`unknown field "_comment"`),
  and every command that writes the file adds it. So a host must not go
  back to an older package once a newer one has written the file, and
  a file shared between hosts (a dotfiles repository) needs the
  new package on all of them first. To go back, delete the `_comment`
  line.

### Setting an account's colour

`claude-profile colour ACCOUNT …` (`color` is the same command) writes the
`color` of one entry of `accounts`. ACCOUNT is the account's email, in any
case. For values that match the colours of Chrome's own theme picker, with
pictures of each in a terminal, see
[Chrome's theme colours as account colours](docs/chrome-theme-colours.md).

| Command | At a terminal | Elsewhere |
|---|---|---|
| `colour ACCOUNT VALUE` | Sets the colour made from VALUE. | The same. |
| `colour ACCOUNT [VALUE] --light HEX --dark HEX --xterm N` (any of the three) | Sets the colour, with those values in place of the ones VALUE gives. | The same. |
| `colour ACCOUNT --next` | Sets the first of the named colours that no other account has. | The same. |
| `colour ACCOUNT` | Shows a list of colours to choose from. | Usage error (exit 2): give a colour, `--next`, `--show` or `--clear`. |
| `colour ACCOUNT --show [--json]` | Prints the colour; changes nothing. | The same. |
| `colour --show [--json]`, or `colour` alone | Prints every account's colour; changes nothing. | The same. |
| `colour ACCOUNT --clear` | Removes the colour. | The same. |

- **VALUE** is one of the three values, and the other two are made from
  it:
  - a hex value, six hex digits: `d75f00`, or `'#d75f00'` in quotes (an
    unquoted `#` starts a comment in a shell, and the command would then
    see no VALUE). It becomes `light`; `dark` is it made a little lighter;
    `xterm` is the xterm-256 colour that looks nearest to it.
  - an xterm-256 number, 16 to 255. `light` is that colour's own value
    and `dark` is it made a little lighter. One to three digits are a
    number and six are a hex value, so `123456` is a hex value.
- **VALUE may also be a name**, which gives all three values, none made
  from another. The names are the fifteen colours of Chrome's own theme
  picker, in its order, each with a terminal colour that looks like it:
  `blue`, `grey`, `navy`, `steel-blue`, `slate`, `teal`, `green`, `sage`,
  `citron`, `orange`, `brown`, `rose`, `mauve`, `pink`, `violet`.
  - [Chrome's theme colours as account colours](docs/chrome-theme-colours.md)
    has a picture and the values of each.
  - A name is read in any case and with or without its dash:
    `steel-blue`, `"Steel Blue"` and `steelblue` are one name, and so is
    its first word alone, `steel`. `gray` is `grey`.
  - `--light`, `--dark` and `--xterm` replace a value of a named colour
    as they do of any other (`colour ACCOUNT green --xterm 34`).
  - These are not the colours of the list `colour ACCOUNT` shows, which
    uses some of the same names (orange, green, teal, blue, violet,
    mauve) for other values. A name given as VALUE is always one of the
    fifteen.
- **`--next`** sets the first named colour, in the order above, of which
  no other account has a value (`light`, `dark` or `xterm`), so that two
  accounts set with it never look alike.
  - Five names are never given by it, because each looks too much like
    another of the fifteen in a terminal: `grey`, `navy`, `steel-blue`,
    `sage` and `mauve`. Each can still be given by name.
  - The account's own colour does not count as taken: `--next` again,
    with nothing else changed, changes nothing.
  - It takes no VALUE and none of `--light`, `--dark`, `--xterm`, `--show`
    and `--clear` (a usage error, exit 2). When other accounts have all
    ten, it is an error (exit 1) that says to give a VALUE.
- **How the values are made.**
  - *Nearest xterm colour:* of the 240 colours 16 to 255, the one at the
    least distance in CIELAB (CIE 1976 ΔE\*ab, from sRGB with a D65
    white), which follows what is seen more closely than distance in
    RGB; of two equally near, the lower number. 0 to 15 are never chosen:
    a terminal's theme sets them. Each of the 240 is its own nearest.
  - *Dark from light:* each of the red, green and blue values is moved
    15% of the way to 255 and rounded to the nearest whole number.

  | Given | `light` | `dark` | `xterm` |
  |---|---|---|---|
  | `d75f00` | `#d75f00` | `#dd7726` | 166 (whose own value is `#d75f00`) |
  | `eb6834` | `#eb6834` | `#ee7f52` | 166 |
  | `93` | `#8700ff` | `#9926ff` | 93 |

- **`--light`, `--dark`, `--xterm`** each replace one value, whatever
  VALUE gives (`colour ACCOUNT eb6834 --xterm 208`). Without VALUE they
  change those values of the colour the account already has and keep the
  others; for an account without a colour, the values not given are made
  from `--light`, else from `--xterm` (`--dark` alone is then an error).
  They may be given before or after ACCOUNT and VALUE. After `--` nothing
  is a flag: every argument is ACCOUNT or VALUE. Space around VALUE is
  dropped, as it is around ACCOUNT.
- **The list** (no colour given, at a terminal: the same rule as for
  [the picker](#the-picker), which is stdin a terminal, `TERM` set and not
  `dumb`, and a terminal to open) is one screen of twelve colours, each
  with a swatch, its name, its three values and the account's email in
  the colour. Up and Down (or `k` and `j`) move, Home, End, PgUp and PgDn
  jump, Enter chooses, and `q`, Esc or Ctrl-C leave: nothing is changed
  or printed then, and the exit status is 1. The cursor starts on the
  colour the account has, when it is one of them.
  - The twelve are xterm colours, each exactly what its number gives:
    196 red, 166 orange, 137 tan, 100 olive, 28 green, 30 teal, 32 blue,
    27 royal blue, 93 violet, 171 orchid, 162 magenta and 132 mauve. Their
    `light` values, which are the xterm colours' own, are at least 35
    apart from each other by the distance above (black to white is 100)
    and 30 from the reserved grey, and each has a contrast of at least
    3:1 with both black and white. Their `dark` values, made from those,
    are at least 35 apart too, and at least 28 from the grey (tan's is
    28.7).
  - A colour another account has (the same `xterm`, `light` or `dark`) is
    left out, and the list says how many were.
  - When other accounts have all twelve, there is no list: the command
    says so and exits 1, and a colour can still be given (`colour ACCOUNT
    VALUE`).
  - With `NO_COLOR` set the list has no swatches and says so; the names
    and values are still there to choose by.
- **`--show`** prints the email, where the colour comes from, and the
  three values, and `--show --json` prints `{"email", "color": {"light",
  "dark", "xterm"}, "color_name", "color_source"}`, the account's entry in
  `list --json`'s `account_details`, all keys always present. An account
  without a colour is shown with the reserved one (`color_source` is
  `fallback`). The email is spelt as `list` spells it, whatever was
  typed: as a profile logged into the account has it, else as its entry
  in `accounts` does.
  - **The colour's name** is shown when the colour is one of the fifteen
    named ones in all three values: a line `name   green` before the
    values, and `"color_name": "green"`. A colour that differs from the
    named one in any value has no name: no line, and `"color_name": ""`.
  - **Without ACCOUNT**, `--show` prints every account's colour, in the
    order of their emails (the order of `list --json`'s `accounts`, not
    of `list`'s headings), with an empty line between two; with `--json`,
    a list of the entries (`[]` when there is no account). The command
    with no argument at all (`claude-profile colour`) does the same.
    Every other flag still needs its ACCOUNT, and `--json` its `--show`.
- **`--clear`** removes the `color`. The account stays in `accounts`, as
  its email alone, and has the reserved colour again. Clearing an account
  that has no colour changes nothing (exit 0).
- **What is written.** Only that account's entry: an entry that was an
  email becomes `{"email", "color"}` with the email as it was spelt, and
  every other key of the file keeps its place, as for `chrome PROFILE
  CHROME` (the layout is normalised, and `_comment` is put first). An
  account that is not in `accounts` is added at the end, and the command
  says so; that includes one that is in no profile at all, which the
  picker and `list` then show. Setting the colour the account already has
  writes nothing. With no `config.local.json` the command makes one.
- **What is printed.** On stdout the email and the three values, each
  with a swatch when stdout is a terminal and `NO_COLOR` is not set (the
  two hex values only where `COLORTERM` is `truecolor` or `24bit`: any
  other swatch would not be the colour itself). On stderr where it was
  written, a warning that names another account with the same `xterm`,
  `light` or `dark` (that is allowed), and a reminder: the picker and
  `list` show the colour at once and the status line within half a
  minute (it caches the answer), and a Chrome takes it at its next
  start, so one that is running keeps its theme until `claude-chrome stop
  NAME` and `claude-chrome start NAME` (other sessions may be using it).
- **Refusals**, all usage errors (exit 2) before anything is written:
  - a VALUE, `--light` or `--dark` that is not six hex digits, or a
    number that is not 16 to 255 (0 to 15 are the terminal's own colours,
    which differ from one terminal to the next);
  - the reserved colour: xterm 243, or `#767676` as `light` or `dark`,
    whether given or made (`colour ACCOUNT 243` makes `light` `#767676`).
    A hex value whose nearest xterm colour is 243 (`777777`) is refused
    too, unless `--xterm` gives another number;
  - a `light` or `dark` that looks like the reserved `#767676`: one less
    than 3 from it by the distance above, which is `#6f6f6f` to `#7d7d7d`
    among the greys (`colour ACCOUNT 777777 --xterm 100`, or `--light
    777777` for an account that has a colour). The message says that the
    value looks like the colour reserved for accounts without one. The
    values of the xterm colours beside it (242 `#6c6c6c`, 244 `#808080`)
    are about 4 away and are allowed. When it is the `dark` the command
    made that is refused (`5e5e5e` makes `#767676`; 59, 240 and 241 make
    one near it), the message says to give one with `--dark`. Only the
    command refuses these: a configuration written by hand is refused the
    reserved values alone;
  - an ACCOUNT that is not an email address (a profile's name gets the
    account to give instead);
  - `--show` or `--clear` with a colour or with each other, and `--json`
    without `--show`;
  - a configuration that does not load.

### Upgrading: configs are settings files

**`config.json` is no longer read**, by any command. The configuration is
now [three files](#configuration), and a config's settings are [files of
their own](#configs). No command converts the old file: write the new ones
by hand, once on each host. Until the old file is gone, `doctor` fails with
one line that says so. While none of the three is there, everything runs on
the defaults, and the commands that read the configuration warn of it on
stderr. An older claude-profile reads only `config.json`, so
upgrade a host first and then change its files over.

| In the old `config.json` | Now |
|---|---|
| the top-level keys, `profiles`, and a config's `plugins`, `links`, `claude_ai`, `exact`, `trusted_folders` and `account` | The same keys, in `config.local.json` (or in `config.base.json` and `config.host.json`). |
| a config's `settings` | `configs/NAME/settings.base.json`. A `null` there now means "must be absent" and not "leave this key out". |
| a config's `claude_md` | `configs/NAME/CLAUDE.md`, or `profiles.<name>.claude_md`. |
| a config's `from` | Gone: no config is made from a profile or from another config. What `~/.claude` gave its configs goes into the files of a config called `base`; a profile that needs the files of two configs [lists them](#the-settings-files). |
| the built-in config `default` | Gone, and no config can have that name. Use `base`, named by `default_config`. |

For example, this was the old file, on a host whose `~/.claude` has a model,
a status line, one MCP server, a `CLAUDE.md` and a skill:

```
{
  "accounts": ["me@example.com"],
  "profiles": {
    "home": { "config": "default" },
    "work": { "config": "work", "account": "work@example.com" }
  },
  "configs": {
    "work": { "from": "default", "account": "work@example.com",
              "settings": { "model": "opus", "env": { "EDITOR": "vi" } } }
  }
}
```

1. What the configs took from `~/.claude` becomes the config `base`. Copy
   from `~/.claude/settings.json` the keys that every profile is to have,
   and no others, into `configs/base/settings.base.json`:

   ```json
   {
     "model": "sonnet",
     "statusLine": { "type": "command", "command": "~/bin/statusline" }
   }
   ```

   Copy the `mcpServers` of `~/.claude.json` into
   `configs/base/claude.base.json` (into `claude.local.json` beside it, with
   mode 0600, when a definition holds a token):

   ```json
   {
     "mcpServers": {
       "playwright": { "type": "http", "url": "http://127.0.0.1:26271/mcp" }
     }
   }
   ```

   Copy `~/.claude/CLAUDE.md` to `configs/base/CLAUDE.md`. Each entry of
   `skills/`, `agents/`, `commands/` and `output-styles/` that the profiles
   are to have becomes one of the config's `links`, below. A marketplace
   that only `~/.claude/plugins/known_marketplaces.json` has goes under
   `extraKnownMarketplaces` in the settings file.

2. The config's own `settings` go into `configs/work/settings.base.json`:

   ```json
   {
     "model": "opus",
     "env": { "EDITOR": "vi" }
   }
   ```

3. The rest goes into `config.local.json`. `home` had the config `default`
   and now has `base`. `work` was `default` and more, so it lists the files
   of `base` first and then its own; `links` are not shared between configs,
   so both have them. Each list ends with a file of the profile's own, which
   is the one `import` writes:

   ```json
   {
     "accounts": ["me@example.com"],
     "default_config": "base",
     "profiles": {
       "home": { "config": "base" },
       "work": {
         "config": "work",
         "account": "work@example.com",
         "settings_files": ["configs/base/settings.base.json",
                            "configs/work/settings.base.json",
                            "profiles/work/settings.local.json"],
         "global_files": ["configs/base/claude.base.json",
                          "configs/base/claude.local.json",
                          "profiles/work/claude.local.json"],
         "claude_md": "configs/base/CLAUDE.md"
       }
     },
     "configs": {
       "base": { "links": { "skills/notes": "~/.claude/skills/notes" } },
       "work": { "links": { "skills/notes": "~/.claude/skills/notes" },
                 "account": "work@example.com" }
     }
   }
   ```

4. Remove `config.json`, then look at what each profile should have, and at
   what would change in it, before anything does:

   ```
   claude-profile show --expected work
   claude-profile doctor
   claude-profile apply --dry-run work
   claude-profile import work settings:cleanupPeriodDays    # keep a value the profile has
   claude-profile apply work
   ```

What behaves differently:

- `apply` no longer replaces `settings.json` whole: it sets the keys the
  files name and leaves the rest. Something an earlier `apply` put there,
  a link included, stays until a file gives it as `null` or you remove it.
- `doctor` checks profiles with no config recorded too, against the files
  of `configs/base` (of `configs/rc` for the profile `rc`).
- `list --json` gives each of `configs` as `{"name"}`; it had `from` too.

### Upgrading: launch presets and setups

This version removes launch presets, and calls a setup a config. Nothing
is converted, and no old name is still read. The old `config.json`, where
they were, is [not read at all](#upgrading-configs-are-settings-files).
**Copied into one of the three files, `setups`, `profiles.<name>.setup` and
`configs` with launch presets in it are refused**, by every
`claude-profile` command that reads the configuration (exit 2; `doctor`
reports it as a failed check) and by every `claude-chrome` command that
reads it (exit 1). The message is the one for any unknown key, naming the first one
found, for example:

```
claude-profile: /home/me/.config/claude-profile/config.local.json: json: unknown field "profile"
```

So change them as you copy them over:

- **Setups.** Rename the key `setups` to `configs`, and each
  `profiles.<name>.setup` to `profiles.<name>.config`. Their content is
  unchanged. On the command line `--setup` is `--config` (`new`, `apply`)
  and `doctor --setups=` is `doctor --configs=`; the old flags are
  unknown flags (exit 2). `show --json` has `config` where it had
  `setup`.
- **Launch presets.** `configs` used to hold named sets of launch
  arguments. Delete each one, and write what it did where it now belongs:

  | A preset's key | Now |
  |---|---|
  | `profile` | Nothing to write. Name the profile when launching: `claude-NAME`, or `claude-profile run --profile NAME`. |
  | `args` (such as `--model opus`) | One of the profile's [settings files](#the-settings-files) (`{"model": "opus"}`), or the profile's own `settings.json`; or give the arguments when launching. |
  | `env` | `env` in one of the profile's settings files, or the `env` of the profile's `settings.json`: Claude Code applies it. |
  | `env_default`, `require_env`, `path_prepend` | Nothing replaces them. `PATH` for Claude's tools can be set in the same `env`; a variable a session needs is set by whoever starts it. |
  | `session_limits` | `profiles.<name>.session_limits`. |
  | `name_arg` (removed earlier) | Nothing: name a session as with `claude`, `--name NAME`. It no longer has a message of its own. |

- **What went with them.** `run --config` (an unknown flag now); the
  preset rows in the picker; `CLAUDE_PROFILE_CONFIG` and
  `CLAUDE_PROFILE_SET`, which no session gets any more, and the removal of
  an outer preset's variables from a new launch (a launch now passes its
  environment on, and sets only what is listed under
  [For other tools](#for-other-tools)); the presets in `list --json`'s
  `configs`, which now lists configs, each `{"name"}` where a
  preset was `{"name", "profile"}`; what `last.json` remembered of a
  preset (ignored). A session that an older version started with a
  preset keeps that preset's variables (`CLAUDE_PROFILE_CONFIG`,
  `CLAUDE_PROFILE_SET`, its `env`, its `PATH` entries) and passes them to
  what it starts, a launch through this version included, until it ends.
- **Launcher symlinks.** `setup install` used to make one symlink per
  preset in `link_dir`, under the preset's name. Run `claude-profile
  setup install` once: it removes those (a symlink named `claude-<x>`
  that leads to claude-profile) unless `<x>` is the name of a profile or
  of a config, and makes `claude-XXX` for each profile and each config. A
  preset's link that points at another copy of the binary than the one
  `setup install` is run from is not removed: remove it by hand. The
  same holds for the new links: each points at the binary that made it,
  so links made by a `setup install` run from a build directory are `not
  managed` to the packaged `claude-profile`. Run `setup uninstall` from
  that build first, then `setup install` from the packaged one.
- **`claude-XXX` now selects the profile XXX.** Until this version a
  launcher under any name chose its profile as `claude` does. Now a
  symlink to claude-profile whose name starts with `claude-` starts Claude
  in the profile named by the rest, even when `CLAUDE_PROFILE` says
  otherwise and whatever session `--resume` names, makes that profile from
  the config of the same name when it is missing (at a terminal), and is a
  usage error (exit 2) when the rest names neither a profile nor a config:
  a link such as `claude-w` or `claude-launch` that used to behave as
  `claude` no longer starts anything. Rename it to a name without the
  prefix (`cw`), or to `claude-` and the profile's name.
- **No name starts with `profile`.** Such names are reserved now, as
  `tmp` is, for a profile and for a config (`profile`, `profile-x`,
  `profiles`): a configuration with one under `profiles`, `configs` or
  `extra_profiles` is refused (exit 2, naming the key and the name), and
  a directory `~/.claude-profile…` is no longer a profile (`doctor`
  notes each one that holds `.claude.json` or `.credentials.json`). For
  one that exists, either:
  - **Keep the directory where it is**, under a name a profile can
    have: `{"extra_profiles": {"px": "~/.claude-profile-x"}}` makes it
    the profile `px`. Nothing in it moves: only the configuration changes
    (`config.local.json`, say).
  - **Rename it**: move the directory (`mv ~/.claude-profile-x
    ~/.claude-NAME`, with no session running in it), then:
    - Claude Code records absolute paths inside the profile
      (`plugins/installed_plugins.json`,
      `plugins/known_marketplaces.json`), so its plugins and
      marketplaces may need adding again.
    - Run `claude-profile setup install` and `claude-profile doctor`.
      The old slice unit file,
      `~/.config/systemd/user/claude-profile\x2dx.slice` (under
      `$XDG_CONFIG_HOME` when it is set; a dash is written `\x2d`),
      stays behind, and is harmless.

  Either way, rename the profile by hand in the [configuration](#configuration) (each of
  the three files that has it) wherever it
  is named: as a key (`profiles`, `configs`, `extra_profiles`) and as a
  value (`profiles.*.config`, `ignore_profiles`), and in the `links` of
  a config that lead into its directory: after a rename, `claude-profile
  apply` on each of the config's profiles brings those to the new place. Scripts that set `CLAUDE_PROFILE` to the
  old name, or `CLAUDE_CONFIG_DIR` to the old directory, need changing
  too.
- **`claude-profile…` is the tool.** A file or link to claude-profile
  whose name starts `claude-profile` runs the commands, as
  `claude-profile` does; it is never a launcher.
- **`claude --version` and `claude --help` no longer open the picker**
  when nothing says which profile: see
  [How the profile is chosen](#how-the-profile-is-chosen).

## How it works

- **cgroups.** A launch replaces itself with
  `systemd-run --user --scope --slice=claude-<profile>.slice -p … -- claude …`,
  so Claude keeps the terminal, PID and exit status. The hierarchy is
  `claude.slice` → `claude-<profile>.slice` → one scope per session.
  `setup install` writes the slice unit files in `~/.config/systemd/user/`,
  and each launch through claude-profile that starts a scope brings them up
  to date. Nothing else writes them: a session started without
  claude-profile neither updates the files nor runs in the slices. Files
  without the "Managed by claude-profile" first line are never touched. A
  launch from inside a session of the same profile does not nest another
  scope.
  `CLAUDE_PROFILE_NO_CGROUP=1` skips the scope, with a warning.
- **Temp files.** `CLAUDE_CODE_TMPDIR` and `TMPDIR` point at `tmp_dir`.
  Programs that hard-code `/tmp` are not stopped, but tmpfs pages count
  against the session's memory limit, so they cannot grow without bound. A
  user `tmpfiles.d` rule removes entries untouched for 14 days.
  `setup install` enables the user `systemd-tmpfiles-clean.timer` that
  applies that rule, and `doctor` checks that the rule is installed and the
  timer is active.
- **Plugins.** `setup install` writes
  `claude-profile-plugins-update.timer` and `.service` beside the slice
  units, with the same "Managed by claude-profile" rule, and enables the
  timer when it writes the timer's file (so a timer you disabled stays
  off); `setup uninstall` stops and disables it and removes both files.
  See [Updating plugins](#updating-plugins).
- **Session names.** Claude Code records a session's name in its transcript
  (`custom-title` and `agent-name` records, repeated every turn). The lookup
  reads the registry of running sessions, then the last 256 KiB of each
  transcript; a session whose newest name record is further back is not
  found by name, and the picker is shown instead. `resume` and `goto` read a
  generated title (the `ai-title` record) as `sessions` and the picker do:
  from the last 256 KiB, and when those name nothing to call the session
  by (no name, title or last prompt: one long turn can fill them), from
  the last 8 MiB. So a title that is listed is found.

## For other tools

- Every wrapped Claude has `CLAUDE_PROFILE=<name>` in its environment, and
  `CLAUDE_CHROMES=<name>,<name>…` (the profile's Chromes, default first)
  when the profile lists any. `run` only passes the names; it starts no
  Chrome.
- A launch sets those two, `CLAUDE_CONFIG_DIR` (the profile's directory)
  and the temp directory (`CLAUDE_CODE_TMPDIR`, `TMPDIR`), and no more:
  every other variable is passed on as the launch found it, whether the
  profile was chosen (the picker, `run --profile`, a resume lookup) or
  inherited (`CLAUDE_PROFILE` from the session the launch was made in).
  Earlier versions also set `CLAUDE_PROFILE_CONFIG` and
  `CLAUDE_PROFILE_SET` for a launch preset, and took an outer preset's
  variables out of a new launch; neither is set or read now. The login
  of a new profile (`new`, or the picker's "+ new profile") runs with the
  caller's environment and the new profile's `CLAUDE_CONFIG_DIR`; the
  `claude plugin` and `claude mcp` commands that `new`, `apply` and
  `plugins update` run have the calling session's own variables (`CLAUDECODE`,
  `CLAUDE_CODE_*`) removed.
- `claude-profile which --json <uuid|name|pid>` prints a list of
  objects. `profile`, `config_dir` and `account` are always present (an empty
  string when unknown), and so are `reserved` (true when the profile is
  [`default`](#the-name-default), which is `~/.claude`, or another name
  for that directory) and `chromes` (the profile's Chromes, possibly
  empty); `color` (`{light, dark, xterm}`) is the colour of the account the
  profile is logged in to, or of its configured `account` when it is not
  logged in, and is absent when neither is known; `session_id`, `transcript` and `pid` are
  omitted when empty. `pid` appears only for a PID lookup, `transcript` only for a
  UUID or name lookup.
- `claude-profile list --json` prints `{"accounts", "account_details",
  "profiles", "configs", "chromes"}`, all always present.
  - `accounts` is a list of emails.
  - `account_details` has one
    `{"email", "color": {"light", "dark", "xterm"}, "color_name",
    "color_source"}` per account, in the same order; `color_source` is
    `config` or `fallback`, and `color_name` is the colour's name when it
    is one of the named colours (see "Setting an account's colour"), else
    `""`.
    `fallback` means the account has no configured colour, and `color` is
    then the reserved colour (see "Colours and Chromes").
  - Each profile has `name`, `dir`, `default` (true for `~/.claude`,
    whose name is `default`; it does not say that a profile is its
    account's default profile), `reserved` (true for `~/.claude` and any
    other name for that directory: nothing is launched in it), `account`, `logged_in` and
    `chromes` always, and `expected_account` and `note` only when
    non-empty.
  - `configs` are the [configs](#configs) a profile can be made from:
    the built-in `clean` first, then the configuration's by
    name, so the list is never empty. Each is `{"name"}`. Before launch
    presets were removed this list held them, each `{"name", "profile"}`.
  - Each Chrome has `name`, `kind` (`account` or `purpose`), `account`,
    `dir` (its user-data-dir), `color` (a purpose Chrome's own colour, else
    its account's), `profile_name` (the Chrome profile name
    `claude-chrome start` gives it) and `running` always; `purpose`, `hosts`,
    `home` and `cdp` when set; and `pid` and `display` while a Chrome browser
    process on this host uses that user-data-dir.
- `claude-profile run --profile <p> -- --resume <id>` resumes in a known
  profile. `claude-profile resume <id>` finds the profile itself and
  starts in the session's directory.
- `claude-profile monitor --json` prints one reading:
  `{"taken_at", "installed_version", "sample_ms", "profiles", "sessions",
  "chromes"}`, all always present (`installed_version` is `""` when
  the installed version cannot be had: see
  [Sessions on an old Claude Code](#sessions-on-an-old-claude-code)). `sample_ms` is how long CPU rates were measured over: a
  first reading of CPU times only, then the reading printed, that far
  apart (`--sample 0` makes one reading, and every `cpu_percent` is then
  `null`). The screen does not use `--sample`: its rates are over the
  time between two of its readings.
  Each of `sessions` has these keys of `sessions --json`, meaning the
  same: `profile`, `session_id`, `state` (`running` or `suspended`: the
  running ones of a profile come first), `label`,
  `label_kind`, `cwd` and `binary_deleted` always; `pid`, `status`, `version`,
  `started_at`, `status_at`, `entrypoint`, `remote_session`, `tmux`,
  `tmux_ref`, `transcript`, `last_written` and `size` when known. It has
  no `fresh` or `last_active`. And always: `account`;
  `scope` (its systemd scope, `""` for none); `limited` (the scope is one
  claude-profile made, inside `claude.slice`); `scope_shared_with` (how
  many other sessions run in that scope, with those run through `claude -p`
  or the Agent SDK, whose numbers are also in those of the session they run
  for when its `usage_from` is `scope`: to add sessions up, leave out a row
  whose `entrypoint` starts with `sdk-` and whose `usage_from` is
  `processes` when another row of the same `scope` has `usage_from`
  `scope`); `usage_from` (`scope` when the
  numbers are the scope's cgroup's, `processes` when they are the
  session's processes added up, `""` for a suspended session, whose
  usage keys are all 0 or `null`); `cpu_usec` (CPU time so far),
  `cpu_percent` (100 is one CPU; `null` when not measured),
  `memory_bytes`, `memory_peak_bytes` and `swap_bytes` (both 0 from
  processes), `tasks` (threads), `procs`, `oom_kills`; `limits`
  (`memory_high_bytes`, `memory_max_bytes`, `swap_max_bytes`, `tasks_max`,
  `cpu_quota_percent`, each `null` for no limit); `model` (`""` until the
  transcript has one); `tokens` (`input`, `output`, `cache_read`,
  `cache_creation`, `context`); `subagents` (`count`, `active`,
  `output_tokens`); `outdated` (it runs another version than
  `installed_version`, `false` when either is unknown; or its
  `binary_deleted` is true);
  `remote_control` (`on`, `failed` or `off`, as `RC` above); `chrome`
  (`null`, or the Chrome it may drive: `name`, `selected`, and `granted`,
  every Chrome it may drive).
  Each of `profiles` has `profile`, `account`, `unit` (the slice),
  `present` (the slice exists now), `sessions` (how many run in the
  profile), `suspended` (how many of its sessions are suspended) and the same usage keys and `limits` for the slice as a whole.
  Each of `chromes` is a Chrome the configuration names: `name`, `account`,
  `user_data_dir`, `running`, `pid` (0 when not running), `scope`,
  `usage_from` (`""` when not running), the same usage keys as a session, `sessions` (how many
  running sessions may drive it) and `selected` (how many of them have
  selected it).
- `claude-profile global-monitor --json` prints `{"taken_at",
  "machines"}`, and each of `machines` has, always: `name`; `ssh` (what
  ssh is given, `""` for this machine); `local`; `state` (`local`,
  `connecting`, `connected`, `lost`, or `self` for one that is this
  machine and is not read twice); `since` (when that began, `null`
  for this machine); `error` (why it is lost, or what there is to say
  of it, `""` for nothing); `host` (its own name for itself); `version`
  (its claude-profile's); `full` (its reading has what the transcripts
  say); `old` (its reading is not current); `received_at` (when its
  reading arrived here, by this machine's clock; `null` with none); and
  `reading`, `null` for a machine that has not answered, else what
  `monitor --json` prints for it without `sample_ms`, and with the seven
  keys of `global-monitor --report`'s readings (see [Several machines:
  global-monitor](#several-machines-global-monitor)).
- `claude-profile sessions --json` prints `{"installed_version",
  "sessions"}`, both always present; `installed_version` is the
  installed Claude Code's version (see
  [Sessions on an old Claude Code](#sessions-on-an-old-claude-code)),
  `""` when it cannot be had. Each session
  has `profile` (`""` for a suspended session whose transcript no profile
  holds), `session_id`, `state` (`running`, `suspended` or `past`),
  `label` (its name, else Claude Code's title, else its last prompt in
  quotes), `label_kind` (what `label` is: `set` for a name given with
  `/rename` or `--name` or an agent's name, `generated` for Claude Code's
  title, `prompt` for the last prompt, `none` when there is nothing to
  call it by; `label` itself never carries the `~ ` mark), `cwd`, `fresh` (running, and busy or its status changed in the
  last 15 minutes), `binary_deleted` (running, and the native
  installer's file of the Claude Code it runs has been deleted or
  replaced: `/proc/PID/exe` names a `versions/<version>` file and ends in
  ` (deleted)`) and `outdated` (running on another version than
  `installed_version`, or `binary_deleted`) always. `version` is the
  version of the file it runs when that is the native installer's,
  else the one its registry entry records. When known it also has: `pid`, `status`
  (Claude Code's own word: `busy`, `idle`, …), `version`, `started_at`,
  `status_at`, `entrypoint` and `remote_session` (the remote-control
  session attached to it) for a running session; `tmux` (`socket`,
  `session`, `window_id`, `window_index`, `window_name`, `pane_id`) for
  one in a tmux pane; `tmux_ref` (the registry's own
  `session:@window.%pane`) whenever the registry records one, which is
  all there is when no tmux server that was found has that pane with the
  session's process in it;
  `transcript`, `last_written`, `size` and `last_active`. Times are
  RFC 3339.
- `claude-profile show --json <profile>` prints one object: `profile`,
  `config_dir`, `account`, `reserved`, `config` (the profile's recorded
  [config](#configs), `""` for none; this key was `setup`), `chromes` (a list of `{"name", "default",
  "running"}`), `running`, `busy`, `suspended`, `remote_attached` and
  `outdated` (counts of its sessions; `outdated` includes those on a
  deleted file), `installed_version`, `settings`,
  `settings_exists`, `remote_control_at_startup` (`on`, `off` or
  `unset`), `plugins` (a list of `{"id", "state", "installed"}` and
  `version` when installed; `state` is `enabled`, `disabled`, or
  `installed` for one in the profile's store that its settings do not
  mention; one the settings set to a list of versions, which Claude Code
  accepts and which leaves the plugin off, is `disabled`, and the text
  and the picker show the list; one they set to anything else that is
  neither `true` nor `false` is `disabled` here too, with a note that
  names it, and is shown as `?` with that value in the text and in the
  picker), `skills` (the
  skills in the profile's own `skills`
  directory), `mcp_servers` (`{"name", "type"}`, the ones set for every
  project), `marketplaces` and `claude_ai` (`{"synced_plugins",
  "connectors"}`: `synced_plugins` is `on`, `off` or `unset`, from
  `syncClaudeAiPlugins`; `connectors` is a list of `{"name", "state"}`,
  the claude.ai connectors Claude Code has connected to in the profile
  and those its settings deny, by name without `claude.ai `, `state`
  being `on`, `denied` or `off`: see [claude.ai connectors and synced
  plugins](#claudeai-connectors-and-synced-plugins)), all always present; and `color`,
  `settings_target` (when `settings.json` is a symlink: settings shared
  with another profile; with `settings_exists` false, a link to a file
  that is not there, and the path is the one that is missing, also at
  the end of several links), `model` and `notes` (what could not be read)
  when there is something to say.
- `claude-profile inventory --json [PROFILE...]` prints `{"profiles"}`,
  a list with one object per profile, in the table's order. Each has
  `profile`, `account` (`""` when not logged in), `config` (the recorded
  config, `""` for none), `plugins`, `mcp_servers`, `connectors`,
  `skills`, `other_differences` and `notes` (what could not be read or
  checked), all always present, the lists possibly empty. Every entry of
  the first four has `config`: `match` (`doctor` finds nothing wrong),
  `missing` (the config gives it and the profile lacks it), `differs`
  (set, defined or linked otherwise, or a connector the config does not
  allow), `extra` (the profile has it and the config does not give it;
  a failure under an exact config and for what the settings files give as
  `null`, a note for an MCP
  server, nothing for a skill directory of the profile's own) or
  `unchecked` (nothing is managed, or it cannot be checked).
  - Each of `plugins` is `{"id", "marketplace", "version", "state",
    "installed", "config", "skills"}`: `state` is `show --json`'s
    (`enabled`, `disabled`, `installed`), or `absent` for one the config
    sets that the profile has no trace of; `version` is `""` when not
    installed; `skills` are the skills the plugin brings (its `skills`
    directory), possibly empty. A plugin off and not installed is listed
    too.
  - Each of `mcp_servers` is `{"name", "scope", "type", "config"}`:
    `scope` is `user` (set for every project); `type` is `stdio`, `http`
    or `sse`, the config's for one that is `missing`.
  - Each of `connectors` is `{"name", "state", "config"}`, a claude.ai
    connector Claude Code has recorded for the profile, or one its
    config's settings deny that the profile neither has nor denies, by
    name without `claude.ai `; `state` is `show --json`'s (`on`,
    `denied`, `off`), or `absent` for the second kind.
  - Each of `skills` is `{"name", "kind", "target", "config"}`: `name`
    is the skill's path below the profile's `skills` directory (the
    synced ones' under `synced/`); `kind` is `link` or `dir`; `target`
    is where the link leads (`""` for a `dir`).
  - Each of `other_differences` is `{"kind", "name", "what"}`, a
    difference `doctor` reports that is about none of the above: `kind`
    is `settings`, `global` (a key of `.claude.json`), `CLAUDE.md`, `link`,
    `first-run` or `trust`, `name` is `doctor`'s name for it
    (`settings.json model`, `agents/helper.md`), and `what` is
    `doctor`'s words for it.
- `claude-profile remote status --json --unit UNIT PROFILE` prints one
  object, every key always present: `profile`, `unit`, `logged_in`,
  `active_state` (systemd's word; `""` when it could not be asked or
  has no such unit),
  `enabled`, `pid` (the server; 0 for none), `version` and
  `installed_version` (`""` when unknown), `outdated`, `binary_deleted`,
  `connections` and `connected`, `connections_error` (`""`, or why the
  connections could not be read: the two before it then say nothing),
  `sessions` and `active_sessions` (those not idle). See [A Remote Control server](#a-remote-control-server).
- `claude-profile migrate --json …` (and `move --json …`, `copy --json …`)
  prints one object: `action` (`move` or
  `copy`), `dry_run`, `from` and `to` (profile names), `source_session_id`,
  `session_id` and `transcript` (both at the destination; `session_id`
  differs from the source's only for a copy), `paths`, a list of
  `{"from", "to"}` for each file or directory transferred, `owner`, what is
  done about the account the session belongs to (`changed`, `same`, `none`,
  `unknown` or `restricted`: see [Migrating a session](#migrating-a-session)),
  `retention`, what is known of limited retention in the destination's
  organisation (`limited`, `ordinary` or `unknown`),
  and, unless it was a dry run, `verified`: `{"files", "bytes"}` read back
  and found identical, but for the owner record when `owner` is `changed`.

## claude-chrome

The package also installs `claude-chrome`, for the Chrome browsers Claude
Code drives through the Claude in Chrome extension. Finding them:

| Command | What it does |
|---|---|
| `claude-chrome list [--json]` | Every Chrome user-data-dir on this host: its profiles, their Google sign-in and sync state, whether the Claude extension is installed and enabled, the running browser (pid, display, debugging port) and the `SingletonLock` state. |

- It looks in `~/.config/*` (which holds claude-chrome's own
  `chrome-nested-<name>` and `chrome-purpose-<name>` directories, shown as
  kind `nested` and `purpose`; everything else is `user`), `~/chrome/*`,
  `~/.local/share`, `~/.local/state`, `~/snap`, `~/.var/app`, and wherever a
  running browser's `--user-data-dir` points.
- It reads only `Local State`, `Preferences`, `Secure Preferences`, the
  `SingletonLock` link, `DevToolsActivePort` and `/proc`. It never reads
  extension storage, cookies, saved passwords or tokens, and never starts,
  signals or attaches to a browser.
- A directory or file it cannot read is listed under the table (`errors` in
  the JSON) and the rest is still reported.
- `--json` prints `{"user_data_dirs": [...], "errors": [...],
  "unmatched_running": [...]}`, all three always present. The JSON holds
  Google account addresses: read it through before pasting it anywhere.
- Differences from the JSON of rcfiles' `chrome-profiles.py`, which `list`
  replaces: `cdp_port` is a number (null when unknown or 0), not a string;
  `unmatched_running` is a list of objects with a `user_data_dir` key, not a
  map keyed by directory; `password_store` is gone, and so are the
  extension's `account_uuid`, `org_uuid`, `signed_in`, `auth_failure`,
  `browser_name`, `device_id`, `account_email` and `email_source`, which came
  from extension storage and site data. Each user-data-dir gains `kind` and
  `chrome`, and each profile `gaia_name`. NaN, infinities and numbers too
  large for a double in Chrome's files are read as null.

### Running Chromes

`claude-chrome` also starts, checks and stops the Chromes named under
`chromes` in the [configuration](#configuration), and guards which browser a session drives. It
replaces the dot-claude nested-chrome plugin's `nested_chrome.py`, and reads
and writes the same records, so it can take over the Python's Chromes (see
"Moving from nested_chrome.py" below). Going back is not as simple.

| Command | What it does |
|---|---|
| `claude-chrome start [NAME]` | Makes NAME (default: the first of `CLAUDE_CHROMES`, else the session's account Chrome) run and work, grants it to the calling session and prints `deviceId=...`. Exit 0 ready, 1 refused (the message names the fix), 2 NEEDS USER. |
| `claude-chrome start --purpose PURPOSE [--hosts HOST,...] [--home URL]` | The same for the purpose Chrome the session's account has for PURPOSE, which is added to config.local.json when the account has none (below). |
| `claude-chrome status [NAME]` | The nested display, and each Chrome's process, scope, `deviceId`, `theme: ok\|missing` (`missing (seed colour)` after `start --seed-colour`), host limit, whether this session holds a grant for it, and `profile="..."`, the Chrome profile name `start` gives it. |
| `claude-chrome check [NAME]` | Validates a running Chrome again and refreshes the grant. |
| `claude-chrome stop NAME` | Closes the Chrome as its X button does (pages run their unload handlers), then stops what is left. The nested display stays. |
| `claude-chrome close-chrome [--dir DIR] NAME PID` | What the logout guard unit runs: closes NAME if it is still PID. With `--dir` (as the guard passes it) it needs no entry in the configuration. |
| `claude-chrome adopt DIR NAME [--device ID]` | Moves an existing user-data-dir in as the purpose Chrome NAME (moved, not copied: a login used by two copies breaks). |
| `claude-chrome setup NAME [--forget]` | Shows a running Chrome's setup pages again; `--forget` relearns its `deviceId` after the extension was reinstalled. |
| `claude-chrome x NAME -- COMMAND...` | Runs COMMAND on the nested display with NAME in front, with the terminal's stdin, stdout and stderr; exits with COMMAND's status. |
| `claude-chrome stop-display` | Closes every Chrome on the nested display, then the display. A changed `display.mode` takes effect only after it: a running display is reused. |
| `claude-chrome screenshot NAME [--window] -o FILE.png` | A PNG (0600) of NAME's nested display, or of its topmost window (at most 4096x4096). NAME's window is raised first; `--window` captures only when no other client's window covers it. FILE is written as a new file renamed into place; a symlink there is refused. |
| `claude-chrome click NAME X Y [--button N] [--window]` | Clicks at X,Y of the nested display (with `--window`, of NAME's topmost window). The point must be on one of NAME's windows, which gets the focus; a click on another client's window is refused. It returns once the display shows the button up again, and fails if the window manager has not passed the click on after 2 seconds. |
| `claude-chrome type NAME TEXT` | Types TEXT (`-`: stdin, without its last newline) into NAME: ASCII and the Latin characters the display's keyboard has. Text with a character it cannot type is refused before any key is pressed. |
| `claude-chrome key NAME COMBO...` | Presses each combination in turn, as xdotool names them: `ctrl+l`, `Return`, `shift+Tab`, `alt+Left`, `F5`; `plus` is `+` (`ctrl+plus`), `caps_lock` is Caps Lock. A single character keeps its case: `A` is Shift+a. |
| `claude-chrome release NAME` | Lets go of every key and pointer button held on NAME's nested display and turns Caps Lock off. Driving refuses while something is held (someone at a viewer, or a key left down); this clears it. |
| `claude-chrome windows NAME [--all]` | NAME's windows on its nested display, topmost first: id, NAME, position, size and title. `--all` lists every client's, with `other` for those not NAME's. |
| `claude-chrome cdp NAME tabs [--json]` | A CDP Chrome's tabs: id, URL and title, tab-separated (or JSON). |
| `claude-chrome cdp NAME eval [--tab ID \| --url-match REGEX] [--await] EXPR\|-` | Evaluates EXPR (`-`: stdin, at most 1 MiB) in one tab of a CDP Chrome and prints its value as JSON; `--await` waits for the promise it returns (without it, a promise exits 1). An exception (or rejection) exits 1 with its text. Both take `--timeout SECONDS` (default 30). |
| `claude-chrome doctor` | This host's checklist (below). Exit 1 when something the display mode needs is missing. |
| `claude-chrome guard` | The Claude Code hook (below). |

Usage errors (an unknown flag, a missing or extra argument, a
`CLAUDE_CHROME_RUNTIME_DIR` that is not an absolute path) exit 64,
EX_USAGE; exit 2 means only NEEDS USER.

`start`:

1. **Name check.** With `CLAUDE_CHROMES` set (by `claude-profile run`),
   NAME must be one of them, and no NAME means the first; otherwise any
   Chrome of the session's account. A purpose Chrome in the list names its
   purpose: the session's account's own Chrome for it is allowed by that,
   under any of its names (step 2).
2. **Account check.** The session's account is `claude auth status`, run
   with the caller's environment (so it follows `CLAUDE_CONFIG_DIR`); it
   must be the Chrome's `account`. An account Chrome of another account is
   refused. A purpose Chrome of another account is never used: NAME then
   stands for the session's own account's Chrome for that purpose, which
   is added when missing (see
   [A purpose Chrome of your own account](#a-purpose-chrome-of-your-own-account)).
3. **Running already?** It is reused, or repaired: a suspended Chrome is
   resumed, a lost window reopened, and one that does not answer on its own
   socket for 30 s restarted. One running with the wrong setup (for a
   purpose Chrome, without its host limit) is refused, never stopped.
4. **Create if missing.** An account Chrome is a copy of the user's Chrome
   profile signed in to its account (scrubbed of the Chrome sign-in and sync
   identity; needs `sqlite3`), or empty with `--fresh` or when there is
   none. `--profile DIR` picks the profile. A purpose Chrome is always
   empty. The user's Chrome may stay open: see "Copying a profile while
   Chrome runs" below.
5. **Prepare**, while Chrome is stopped: purpose prefs, the host limit, the
   profile name (below), the Claude extension and its native host, and the
   theme extension, which it writes and installs in the profile (below).
6. **Launch** on the nested display, in a `systemd-run --user --scope` with
   `display.limits`, on a filtered session bus, with a logout guard unit,
   and never with a remote-debugging port. A CDP Chrome gets
   `--remote-debugging-pipe` and its broker (below).
7. **Validate** through `claude --claude-in-chrome-mcp`: a new Chrome's
   `deviceId` is the one that goes when it is closed and comes back when it
   is started again; then a blank tab it opens must show up in its own
   session files.
8. **Grant** it to the session in
   `$XDG_RUNTIME_DIR/nested-chrome-sessions/<session-id>.json`, beside any
   other Chromes the session was granted.

Grants end with the Chrome: `stop` revokes them in every session, and a
Chrome found crashed or killed has its grants revoked by the next `start`
or `status` (a `status` run while a `start` holds the lock leaves that to
the `start`). A hung Chrome that `start` restarts keeps them but is
deselected everywhere, so each session must select it again. Every change
to a grant file holds a lock on the directory's `.lock`.

- **Display.** One nested display holds every Chrome on the host. In
  `auto` mode (the default) it is a Xephyr nested in a desktop that already
  exists: the caller's `DISPLAY` when it answers and its sockets are this
  user's, else an x11 login session's display, else Chrome Remote
  Desktop's virtual session (below). A display served by Xvfb (an
  `xvfb-run`'s, say), or by a Xephyr or VNC server that is not
  claude-chrome's, is passed over: no one sees it (the server is found by
  `SO_PEERCRED` on its socket, then `/proc`; Chrome Remote Desktop's own
  Xvfb is the exception). With none, it is claude-chrome's own VNC server,
  with a warning; that includes a Wayland laptop with no usable `DISPLAY`
  (no Xwayland, or none answering), where `auto` used to refuse. `xephyr`
  mode refuses instead of using VNC; `vnc` mode always uses VNC. The mode is
  read when the display starts: after changing `display.mode`, run
  `claude-chrome stop-display` for it to take effect. The Xephyr (from `:40` up, skipping any number something
  answers on) runs with `-auth` and a fresh MIT-MAGIC-COOKIE-1 in a 0600
  `Xauthority` file in `$XDG_RUNTIME_DIR/nested-chrome/` (written directly,
  never on a command line), which Chrome, the clipboard bridge and `x` are
  given. Every socket of the display (abstract and file) must belong to
  this user when it starts and each time it is reused, or it is refused.
- **Chrome Remote Desktop.** Its virtual session is not a login session, so
  when `~/.config/chrome-remote-desktop` exists claude-chrome looks in
  `/proc` for this user's Chrome Remote Desktop processes: the Xvfb or Xorg
  its daemon (`/opt/google/chrome-remote-desktop/chrome-remote-desktop`)
  started, with that server's `-auth` file, and the `DISPLAY` and
  `XAUTHORITY` of its host process (`chrome-remote-desktop-host`). That
  display is then checked like any other (this user's sockets, answers with
  one of those cookies) and the Xephyr is nested in it. Run from inside the
  session, the caller's `DISPLAY` is already that display.
- **Own VNC server.** `Xtigervnc :N -rfbport -1 -rfbunixpath vnc.sock
  -rfbunixmode 0600 -nolisten tcp -SecurityTypes VncAuth -PasswordFile
  vncpasswd -auth Xauthority`, in a user scope like the Xephyr, with
  openbox as its window manager when it is installed. It has no TCP port:
  viewers reach its RFB socket, 0600 in the 0700
  `$XDG_RUNTIME_DIR/nested-chrome/`, through `ssh -L` to that socket. The
  socket options were checked with TigerVNC 1.15 (Debian trixie's and
  Ubuntu's version); older versions were not tried. N is `display.vnc_display`, else the lowest
  display from `:50` whose socket and lock files do not exist and on which
  nothing answers. After it starts and each time it is reused, the
  server's own arguments (in `/proc`) must be these, and the socket this
  user's, mode 0600 and held by that Xtigervnc (`SO_PEERCRED`); otherwise
  it is refused. The cookie and a random 8-character password
  (in the obfuscated format `vncpasswd -f` writes) are new each time, in
  0600 files in `$XDG_RUNTIME_DIR/nested-chrome/`; neither is ever printed
  or put on a command line. A missing or empty cookie file is refused, at
  start and on reuse: Xtigervnc would then take every local client. There
  is no desktop, so there is no clipboard bridge. NEEDS USER on a VNC
  display prints how to see it from your own computer:

  ```
  ssh -L 5950:/run/user/UID/nested-chrome/vnc.sock HOST
  vncviewer localhost::5950
  ```

  (5950 is 5900 + N, a suggestion: any free local port will do.) The
  host's ssh server must forward to Unix sockets: OpenSSH does unless its
  `sshd_config` sets `AllowStreamLocalForwarding no` (the default is yes)
  or `DisableForwarding yes`; Dropbear cannot.

  and that the password is in `$XDG_RUNTIME_DIR/nested-chrome/vncpasswd`
  on HOST, never the password itself. Read that file over ssh into one of
  your own and give it to the viewer:

  ```
  (umask 077; ssh HOST cat /run/user/UID/nested-chrome/vncpasswd > vncpasswd-HOST)
  vncviewer -passwd vncpasswd-HOST localhost::5950
  ```
- **Clipboard bridge.** xclip copies text between the nested display and
  the desktop both ways, so the user can paste into a nested Chrome and
  copy out of it. That is an exposure: whatever the user copies on the
  desktop (passwords included) can be read by pages in the nested Chromes
  that read the clipboard, and what a page puts on the clipboard reaches
  the desktop. The bridge only ever talks to a checked desktop: the one
  chosen above, with its Xauthority; when none is usable, `start` refuses
  rather than use an unchecked `$DISPLAY`.
- **Filtered session bus.** Each Chrome talks to the session bus through its
  own `xdg-dbus-proxy --filter`, which lets through only the keyring
  (`org.freedesktop.secrets`) and the portal's Settings interface. File
  dialogs (Load unpacked, uploads, Save as) therefore open inside the
  nested display instead of on the desktop. `start` refuses without it:
  `sudo apt install xdg-dbus-proxy`.
- **Profile name.** Every `start` names the Chrome's profile, which Chrome
  shows in its profile menu and profile picker and `claude-chrome list`
  shows under NAME, after what it is for and its account:
  `Generic · me@example.com` for an account Chrome,
  `Discord · me@example.com` for the purpose Chrome of `discord`
  (`google-docs` becomes `Google Docs`), `CDP · me@example.com` for an
  account Chrome with `cdp` and `Discord CDP · me@example.com` for a
  purpose one. It is set in the profile's `Preferences` and in the
  user-data-dir's `Local State` (marked as not Chrome's default name, so
  Chrome keeps it), so a profile copied from your Chrome, or named
  `Person 1` or `<purpose> (Claude)` by an older claude-chrome, is renamed
  at its next start. It cannot be configured. A purpose is title-cased word
  by word, with no list of special spellings, so `github-pr` becomes
  `Github Pr`. The profile picture stays Chrome's default.
- **Theme.** `start` writes a theme extension in the account's colour
  (the reserved grey for an account without one) to
  `~/.local/share/claude-chrome/themes/<account>/` (a purpose Chrome with
  its own `color`: `purpose-<name>/`) and installs it itself: each time it
  starts a Chrome it registers the extension in the stopped profile's
  `Preferences`, as Chrome's own "Load unpacked" would, so a new, copied
  or adopted Chrome comes up in its colour and reports `theme: ok` with
  nothing done by hand, and a profile made by an older claude-chrome gets
  it at its next start. A changed colour shows at the Chrome's next start
  too (the colours Chrome cached in the theme's directory, `Cached
  Theme.pak`, are removed when the theme is rewritten). A profile has one
  of these themes: when a Chrome's theme directory changes (a purpose
  Chrome gets or loses its own `color`, or the data directory moves), the
  next start takes the old one's registration out. No other unpacked
  extension is touched.
  `theme: missing` is left for a Chrome that is running and was started
  without the theme, or had another theme picked in it (`claude-chrome
  stop NAME`, then start it again: `start` says so, unless the theme's
  files cannot be written, when a restart would not help and it says that
  instead), and for one whose theme files are gone or could not be written
  (`start` warns once, with the reason, and the Chrome runs in Chrome's
  own colours).
  Chrome loads the theme from that directory as an extension at every
  start, so `start` installs it only when the themes directory, the
  theme's directory and its `manifest.json` belong to you and cannot be
  written by their group or by everyone (and the manifest is a regular
  file). Otherwise it warns with the path and what is wrong, takes the
  theme out of the profile, and the Chrome runs in Chrome's own colours
  (`theme: missing`) until that is put right (`chmod go-w PATH` if the
  files are yours and as you left them) and it is started again.
  `start --seed-colour` uses Chrome's own seed colour instead, which Chrome
  turns into a muted palette, for a profile that cannot take the
  extension: the extension is then taken out of the profile (Chrome would
  use it and drop the seed colour; the theme's files are not written, so
  this works when they cannot be), `start` and `status` say
  `theme: missing (seed colour)`, and the next `start` without the flag
  that finds the Chrome stopped installs the extension again. One that
  finds it running leaves it as it is and does not advise a restart.
- **Logout guard.** A user unit per Chrome
  (`claude-chrome-close-<pid>-<hash of its user-data-dir>`) that, at logout
  or shutdown, closes the Chrome gracefully before it and the desktop are
  killed. A Chrome the Python version started keeps its
  `nested-chrome-close-<pid>` unit when that unit's stop command closes
  this Chrome.
- **A Chrome that relaunches itself** (`chrome://restart`, "Relaunch to
  update", or the restart after a settings change) comes back as a new
  process outside its scope and without its filtered session bus or host
  limit. claude-chrome does not take it over: the hook denies its tools
  (the recorded process is gone) and `start` refuses its directory as in
  use until that Chrome is closed. `claude-chrome stop NAME` closes it: the
  browser of this user running with `--user-data-dir` NAME's directory,
  through its windows' close buttons when it is on the nested display, then
  SIGTERM. Then `claude-chrome start NAME`.

#### A purpose Chrome of your own account

A purpose Chrome (a dedicated browser for one job, such as `discord`)
belongs to one Claude account: its Claude extension is signed in to that
account, and only sessions of that account can drive it. So each account
has its own Chrome for a purpose, and any session can make and start the
one of its own account:

```
claude-chrome start discord              # or: claude-chrome start --purpose discord
```

- **Which Chrome it is.** NAME may be the Chrome's own name, the name of
  another account's Chrome for the purpose, or the purpose itself. All
  three mean the Chrome the session's account has for that purpose, and
  `start` says which one that is (`discord: the discord Chrome of
  claude@example.com is discord-claude-example-com`). `check` takes the
  same names. Every other command takes only a Chrome's own name, which
  `start` and `status` print.
- **Another account's Chrome is ignored.** Whether it runs or not, it is
  not used, checked, stopped or changed, and its grants stay as they are.
  (Its recorded deviceId is read, as every other Chrome's is, so that the
  browser list is never matched to the wrong one.)
  Two accounts' Chromes for one purpose are two browsers with two
  user-data-dirs and two logins to the site.
- **Added when missing.** When the session's account has no Chrome for the
  purpose, `start` adds one to `chromes` in config.local.json and says so
  (`added discord-claude-example-com to chromes in …`), then starts it. It
  is empty, like every purpose Chrome, so the first start ends in NEEDS
  USER (exit 2): sign its Claude extension in to the session's account and
  log in to the site in it, then run `start` again.
  - Its `hosts`, `home` and `cdp` are those of another account's Chrome
    for the purpose (the one named, else the first by name), so it has the
    same host limit. `--hosts a.com,b.com` and `--home URL` (only with
    `--purpose`) give its own; they apply only when it is added, and are
    refused for a Chrome that exists, whose settings are the configuration's.
    With no such Chrome and no flags it has no host limit and no home.
  - Its `color` is not copied: it has its account's colour, so the two
    accounts' Chromes can be told apart. Its Chrome profile is named after
    the purpose and its account (`Discord · claude@example.com`).
  - Its name is the purpose when no Chrome has that name, else the
    purpose and the account with dashes
    (`discord-claude-example-com`, in `~/.config/chrome-purpose-<name>`).
    When that name is another Chrome's too, `start` refuses: add the
    Chrome by hand under another name.
  - A directory that is there already is not taken over, since it may
    hold another Chrome's logins: `start` refuses and writes nothing.
    Move it away, or, if it is this Chrome's, add the Chrome to `chromes`
    by hand.
  - A purpose that no Chrome has is made only by `--purpose`: a NAME that
    is neither a Chrome nor a purpose is refused as before.
  - The file is written under the lock every `start` holds, and read
    again under it first, so two sessions that start the same new Chrome
    add it once, and the second is treated as for a Chrome that exists.
    (claude-profile's commands and your editor do not take that lock: see
    [Configuration](#configuration).) A `hosts` or
    `home` that the configuration would not accept is refused and nothing is
    written.
- **`CLAUDE_CHROMES` still decides.** In a session whose profile lists its
  Chromes, the account's own Chrome for a purpose may be started when the
  list names it, or names any account's Chrome for that purpose (a list
  names a purpose by any of its Chromes). Otherwise it is refused, as any
  Chrome outside the list is. `start` and `check` without NAME take the
  list's first, by the same rule. Such a session cannot choose the limits
  of a Chrome it adds: `--hosts` and `--home` are refused, and the new
  Chrome has those of the one listed. `claude-profile doctor` and
  `chrome PROFILE CHROME` note a profile that lists another account's
  purpose Chrome, and fail or warn only for an account Chrome.
- **Upgrading.** A `claude-chrome` or `claude-profile` from before this
  rejects a configuration in which two Chromes have the same `purpose`
  (`purpose "discord" is used by both …; there is one Chrome per
  purpose`), so install the new package on every host that shares the
  file before a second account's Chrome is added.

#### Copying a profile while Chrome runs

The copy never disturbs the user's Chrome. Its profile is only read as
plain files: no database in it is opened and no lock is taken (a SQLite
reader can make Chrome's own writes fail). Instead:

- **Each file is copied until it holds still.** It is looked at (size,
  mtime, ctime, inode) before and after its copy, and copied again if
  either changed, up to 5 copies with waits of 20, 40, 80 and 160 ms
  between. A file written in the last 25 ms is not judged yet and the
  next wait is long enough for it: the kernel's clock for file times is
  coarse. One whose mtime is a whole second (a filesystem that keeps only
  seconds) must be 2 s old, so such a busy file can take up to about 8 s.
  An mtime more than 1 s in the future (a clock that was ahead, or an NFS
  or SMB server ahead of this machine) says nothing about recency: such a
  file is taken only once the same look has held for those 25 ms (2 s),
  timed on this machine's clock. Every file is looked at once before the
  copy starts (the profile, followed if it is a symbolic link, and each
  extension directory copied from the user's Chrome), so however many
  such files there are, the cost is about one wait of 25 ms (2 s) per
  tree copied, plus one more copy of the files the first wait reaches
  early. Not covered: a file server whose clock is
  *behind* this machine by more than 25 ms (2 s) makes a file just
  written there look old, so a same-size rewrite within its timestamp
  tick can go unseen, as on any filesystem whose clock is behind. A SQLite
  database is copied with its `-journal` and `-wal` as one group (its
  `-shm` is never copied: SQLite remakes it). A file still changing after
  the last copy is copied as last read, with a warning.
- **A LevelDB directory** (Local Storage, IndexedDB, …) is one group. One
  whose logs alone (`*.log`, `LOG`, `LOG.old`) still change on the 5th
  copy is taken (LevelDB drops a torn end of its log); one whose tables or
  MANIFEST still change is copied again until 3 s have passed since its
  first copy, then once more after a wait of at most 0.5 s (2 s for
  whole-second mtimes), so about 3.5 to 5 s in all, then left out with a
  warning: that site storage starts empty in the copy (a copy whose
  MANIFEST names tables it lacks would be deleted by Chrome as corrupt
  anyway).
- **Every database is checked in the copy.** A file that starts with
  SQLite's header, whatever its name, must have held still through one of
  its copies, and is opened in the copy (which rolls back a transaction
  the copy caught mid-write) and must pass `pragma quick_check`; an
  essential one (below) that is not empty must have the header. As a
  guard, an empty file beside a non-empty `-wal` is judged as a database,
  and an essential one must hold still whenever any of its files is not
  empty: SQLite itself never leaves an empty main file in WAL mode (and
  deletes an empty one's `-wal` on open), but a live write may show one
  for a moment. One that
  fails is copied again, up to 3 copies. Then `Cookies`,
  `Network/Cookies`, `Login Data`, `Web Data` and `History` (the logins,
  saved passwords, autofill and history the copy is for) stop the start
  with an error and nothing launched; any other database is left out with
  a warning, and Chrome makes it anew. A database can so take up to 15
  copies (3 checks of 5 copies each).
- **Each busy store is bounded, not the whole copy:** a quiet profile is
  copied once over, and the time grows with the number of files, stores
  and databases being written while it is copied.
- `Preferences`, `Secure Preferences` and `Bookmarks` (which Chrome
  replaces whole) must parse, or are copied again, up to 3 copies.

Only then is the copy scrubbed of the Chrome sign-in identity and its
extensions pruned; a failure of either is an error, and the copy is
removed before any Chrome opens it.

#### Driving the window

Agents do their own clicking on the nested display: `screenshot`, `click`,
`type`, `key` and `windows` speak the X protocol from Go (XTEST for input,
GetImage for the picture, the server's keyboard mapping for characters),
so a host needs neither xdotool nor ImageMagick. They act only on the
named Chrome's nested display, after the same checks as `start` (running,
on the nested display, every socket this user's), never on the desktop;
a click must land on that Chrome's own window. Input never goes to
another client: each character of `type`, each combination of `key` and
each click is sent with the X server grabbed, right after checking that
the Chrome still has the focus (or, for a click, that its window is under
the point), and the first time it has not, nothing more is sent. A
modifier held down, Caps Lock on or a pointer button down on the display
(a viewer's, say) is refused, checked before each step as well, and keys
or buttons held when something fails are released; `claude-chrome release
NAME` lets go of whatever is held. A click returns once the display shows
its button up again: a window manager that takes clicks first (openbox,
to focus the window) passes the press and the release on a moment later,
and a command sent before then would be refused for the button. Should
that take over two seconds (a stopped window manager), the click fails
and says so. For example, loading an unpacked
extension in a Chrome on the display (the colour theme needs none of this:
`start` installs it):

```
claude-chrome key work ctrl+l
claude-chrome type work chrome://extensions
claude-chrome key work Return
claude-chrome screenshot work -o shot.png      # find Load unpacked
claude-chrome click work 85 170
claude-chrome windows work                     # the folder chooser
claude-chrome click work --window 57 60        # its "Home", in the sidebar
claude-chrome key work ctrl+l
claude-chrome type work ~/src/my-extension/
claude-chrome key work Return
```

#### CDP

A Chrome with `"cdp": true` under `chromes` can be scripted through the
Chrome DevTools Protocol: `claude-chrome cdp NAME eval` runs JavaScript in
one of its tabs, so `fetch()` there carries the site's cookies and a site's
own JSON endpoints can be read instead of its HTML. It replaces the Python
plugin's `nested_chrome.py --cdp/--port` and `cdp_eval.py`.

```
claude-chrome start work-dev
claude-chrome cdp work-dev tabs
claude-chrome cdp work-dev eval --url-match '^https://portal\.example\.com/' --await \
  'fetch("/api/items").then(r => r.json())' > items.json
claude-chrome cdp work-dev eval --tab 3D51... -- '-1 * 2'   # an expression starting with -
```

- **Opt-in, per Chrome, in the configuration** (`config.local.json`, say)**.** The setting is part of the
  Chrome's setup, like its host limit: every session that uses the Chrome
  sees the same one, and a change needs the Chrome restarted (`stop`, then
  `start`); until then `start` refuses to reuse it. A CDP Chrome is never
  the default Chrome picked when `CLAUDE_CHROMES` is unset, nor named as
  one by the hook's hint; it is the default only when a profile lists it
  first. Give scripting its own Chrome (for example `work-dev` beside
  `work`) rather than turning it on for the one the extension drives.
- **No port.** Chrome is started with `--remote-debugging-pipe`, never
  `--remote-debugging-port`: the protocol runs over two pipes (Chrome reads
  fd 3 and writes fd 4, one NUL-terminated JSON message each), so no TCP
  port exists for other local users, other hosts or web pages to reach.
  This works with Chrome 136 and later, which refuse remote debugging on
  the default user-data-dir: claude-chrome's are never the default one.
- **The broker.** Inside the Chrome's scope, `claude-chrome cdp-broker`
  holds the other ends of the pipes and serves them on
  `$XDG_RUNTIME_DIR/claude-chrome/cdp-NAME`, a socket of mode 0600 in a
  0700 directory, and checks every connection's uid (`SO_PEERCRED`)
  against its own. It allows only the methods `tabs` and `eval` use
  (`Target.getTargets`, `Target.attachToTarget` with `flatten`,
  `Target.detachFromTarget`, and `Runtime.evaluate`,
  `Runtime.callFunctionOn` and `Runtime.releaseObjectGroup` on a tab the
  client attached) and answers anything else with an error, so a client
  cannot leave Chrome set up differently for the next one (no
  auto-attach, target discovery, request interception or enabled
  domains); the tabs it attached are detached when it leaves. What page
  JavaScript itself does (globals, navigation, timers) stays, as it would
  for any script on the page. It bounds messages (64 MiB) and connections
  (10 minutes), and ends, removing its socket, when Chrome does. A broker
  that dies leaves Chrome running without CDP: `status` shows `cdp gone`,
  `start` refuses to reuse it, and `stop` then `start` brings it back.
  `status` and `doctor` show `cdp up` while it answers.
- **One client at a time.** A second `cdp` command waits in the socket's
  queue until the first is done, up to its own `--timeout` (default 30 s);
  a long `--await` holds the Chrome for everyone else meanwhile.
- **Grants.** `cdp` works only for a session that `start` granted the
  Chrome to (`CLAUDE_CODE_SESSION_ID` names the session, as for `start`),
  while it runs. That is a check between cooperating sessions, so one does
  not drive another's Chrome by mistake, not a security boundary. The
  hook's rules for the browser tools are unchanged.
- **What it does not stop.** Any process of the same user can connect to
  the socket directly, or set `CLAUDE_CODE_SESSION_ID` to a session that
  holds a grant, just as it can read the Chrome's profile, cookies
  included. `eval` runs with the page's full authority, on whatever site
  that tab shows. And sites can tell the Chrome is automated:
  `navigator.webdriver` is `true` in a CDP Chrome (checked with Chrome
  158), which some sites refuse or challenge; another reason to keep it
  apart from the Chrome the extension drives.
- **Output.** `eval` prints the value as JSON (`returnByValue`), a string
  in quotes included. For a JSON response, `r.json()` in the page gives
  the object itself instead of its text as one quoted string; for raw
  text, pipe the output through `jq -r .`. `undefined` is `null`; NaN,
  Infinity, -0 and BigInts are their text as a JSON string; DOM nodes and
  functions do not survive the trip. A promise needs `--await`: without it
  `eval` exits 1 ("the expression returned a promise: add --await")
  instead of printing `{}`. By then the expression has already run, so
  rerunning it with `--await` repeats its side effects: a POST `fetch`
  is sent twice. Give `--await` the first time to anything that returns
  a promise.
  An expression starting with `-` must follow `--`, or it is read as a
  flag. With several tabs, `--tab ID` or `--url-match REGEX` (the first
  whose URL matches) says which one; with one, it is used.
- **From the Python.** Its CDP Chrome, `~/.config/chrome-nested-<slug>-cdp`,
  is the account Chrome `<slug>-cdp` with `"cdp": true` (same directory,
  as for every Chrome under "Moving from nested_chrome.py"). While the
  Python's copy runs with `--remote-debugging-port`, `start` refuses it as
  wrongly set up; stop it (`claude-chrome stop <slug>-cdp`) and `start` it
  again, and it comes back on a pipe. `cdp_eval.py --url TEXT` becomes
  `--url-match REGEX`, and its promises need `--await`.

#### doctor and hosts

`claude-chrome doctor` prints, for the host it runs on, which display the
Chromes are (or would be) on, and for each thing that display needs
whether it is there, with the line that installs it; then each configured
Chrome (kind, made, running, theme). On a VNC host it names the display
number and socket a new VNC display would take, and fails (FAIL) when a
pinned `display.vnc_display` is in use; when Chrome Remote Desktop is set up
but no session of it runs, it says so. It installs nothing, and exits 1 when
something required is missing or fails.

| Needs | Package | Required |
|---|---|---|
| `google-chrome` | `google-chrome-stable` (Google's apt repository) | always |
| `xdg-dbus-proxy` | `sudo apt install xdg-dbus-proxy` | always |
| a systemd user manager and session bus | `sudo apt install systemd dbus-user-session` | always |
| `claude` (on PATH, else `~/.local/bin/claude` or `~/.claude/local/claude`, where Claude Code installs itself; `doctor` prints the path found) | Claude Code | always |
| `Xephyr` | `sudo apt install xserver-xephyr` | nested in a desktop |
| `xclip` | `sudo apt install xclip` | nested in a desktop (clipboard bridge) |
| `Xtigervnc` | `sudo apt install tigervnc-standalone-server` | own VNC display |
| linger | `loginctl enable-linger` | own VNC display (else a warning) |
| `openbox` | `sudo apt install openbox` | a warning on a VNC display without it |
| `sqlite3` | `sudo apt install sqlite3` | a warning: copying a profile needs it |

| Host | Desktop to nest in | Chrome profiles there | Mode it ends up in |
|---|---|---|---|
| Laptop with a local desktop | yes | the user's own | Xephyr in the desktop; copies |
| Desktop reached through Chrome Remote Desktop | Chrome Remote Desktop's session | the user's own | Xephyr in that session; copies; needs Xephyr installed |
| Small arm64 router, no GPU | none (another tool's VNC on its own display) | none | own VNC on another display; fresh; tight `display.limits` |
| Headless server | none | stale copies only | own VNC; fresh |
| Cloud VM | none | none | own VNC; fresh |

#### The hook

`claude-chrome guard` reads a hook event on stdin. Claude in Chrome tools
are allowed only with a Chrome that `start` granted to the session, after
the session selected it, and while that Chrome still runs (checked from its
state file and /proc only); Playwright asks the user before it could open a
browser on their desktop. It fails closed: on a bug it exits 1 with the
error on stderr, so the entries need `onFailure: block`.

A Playwright call is let through without a question only when its MCP
server is found and is known to keep its browser off the desktop: it runs
with `--headless`, or on a display that Xvfb, Xephyr, Xvnc or Xtigervnc
serves. Which server a call goes to depends on how it is registered:

- **A server that Claude Code starts** (a plugin's, or one of your own with
  a `command`) is looked for among the processes below the session's Claude
  Code. One of those that has a browser open already was confirmed before,
  and is not asked about again.
- **One of your own that Claude Code reaches at a URL** (`"type": "http"`
  in the `mcpServers` of `.claude.json`: a server shared by every session,
  such as a socket-activated systemd user service) is looked for through
  the port in that URL, and the servers below the session are not looked at
  for such a call. That needs all of this:
  - The server is known to be the session's. Claude Code prefers a server
    of the same name for a project directory in `.claude.json`, and one in
    a `.mcp.json`, to your own. So the guard searches three directories and
    every directory above them: the one the session started in
    (`CLAUDE_PROJECT_DIR`, which Claude Code gives a hook), the one the
    call was made in and the one Claude Code runs in.
    - No server of that name there: your own is the session's.
    - One that Claude Code starts (it has a `command` and no `url`): the
      call goes to a process below the session, and is judged as in the
      first case. Your own at the URL must pass as well, since the other
      may not be in use (a `.mcp.json` server waits for your approval).
    - Anything else asks, because the call may go either way: such a
      server that is itself at a URL, one of that name for any other
      project directory (how Claude Code names a session's project is not
      relied on), two of your own servers whose names make the same tool
      name, a `.mcp.json` that cannot be read, a directory that is
      not known, Claude Code not found above the hook, `--mcp-config` or
      `--strict-mcp-config` on its command line, an existing
      `/etc/claude-code/managed-mcp.json`, and `HTTP_PROXY`, `HTTPS_PROXY`
      or `ALL_PROXY` (in either case) in the environment.
  - The URL is `http` or `https` on this machine's loopback (`127.0.0.1`
    or another `127.x` address, `localhost`, `[::1]`) with a port.
  - Every socket that listens on that port is held by a `playwright-mcp`,
    or by a `systemd-socket-proxyd` in this network namespace that
    forwards to such a loopback port (at most two in a row). The systemd
    that keeps a unit's socket may hold it too, but not alone.

  So these ask as well: another machine, a port nothing listens on, a
  listener of another user, a second program on the port, and a
  socket-activated server whose proxy is not running: before the first
  connection, and again after the proxy's `--exit-idle-time`, until a
  session reconnects. A browser that the shared server has open already
  does not count as confirmed: another session may have opened it.

The entries:

```json
{
  "hooks": {
    "PreToolUse": [
      {"matcher": "mcp__claude-in-chrome__.*",
       "hooks": [{"type": "command", "command": "claude-chrome guard", "timeout": 10, "onFailure": "block"}]},
      {"matcher": "mcp__.*[Pp]laywright.*__browser_.*",
       "hooks": [{"type": "command", "command": "claude-chrome guard", "timeout": 10, "onFailure": "block"}]}
    ],
    "PostToolUse": [
      {"matcher": "mcp__claude-in-chrome__select_browser",
       "hooks": [{"type": "command", "command": "claude-chrome guard", "timeout": 10}]}
    ],
    "SessionStart": [
      {"matcher": "startup|resume|fork",
       "hooks": [{"type": "command", "command": "claude-chrome guard", "timeout": 10}]}
    ]
  }
}
```

#### Moving from nested_chrome.py

claude-chrome finds a Chrome the Python version made by its directory, so
the [configuration](#configuration) (`config.local.json`, say) has to
describe each one exactly:

- **Names equal the directory suffixes.** `~/.config/chrome-nested-<name>`
  is the account Chrome `<name>`, a second instance included
  (`chrome-nested-claude-example-com-2` is the Chrome
  `claude-example-com-2`). `~/.config/chrome-purpose-<purpose>` is a
  purpose Chrome whose name and `purpose` are both `<purpose>`.
- **Hosts identical, in the same order.** The host limit is compared with
  the running Chrome's switches as text; another order reads as a wrong
  setup, and `start` refuses to reuse that Chrome.
- **The filtered bus and the cookie come with a restart.** A Chrome the
  Python started keeps the unfiltered session bus (and its Xephyr takes
  clients without a cookie) until it is stopped and started again with
  claude-chrome.
- **The theme reads `theme: missing`** for a Chrome that was already
  running: `start` installs the theme extension when it starts a Chrome,
  so it comes with the next stop and start. (`theme: missing (seed
  colour)` is a Chrome started with `--seed-colour`, which has no theme
  extension on purpose.)
- **Turn the Python plugin's hooks off.** Its guard knows one Chrome per
  grant; claude-chrome's grants can hold several, so running both guards
  refuses calls one of them should allow.
- **Going back to the Python needs `claude-chrome stop-display` first.**
  Once claude-chrome has started the nested display, it takes only clients
  with its cookie, which the Python does not have: its Chromes, xdotool
  and graceful close cannot connect to it. And when the Python reuses a
  Chrome claude-chrome started, it installs a second logout guard
  (`nested-chrome-close-<pid>`) beside claude-chrome's.
- **`--refresh` is gone.** To copy a profile again, stop the Chrome, move
  its directory aside, and `start` it (with `--profile` to pick the
  profile).

## Development

```
make test        # unit tests; temp files go to ./_tmp, never /tmp
make test-live   # also starts real systemd user scopes
make test-chrome-live  # real Chromes on private displays (see internal/chromecli/live_test.go)
make test-migrate-live MIGRATE_LIVE_FROM=work MIGRATE_LIVE_TO=other
                 # moves and forks a throwaway session between two of your
                 # logged-in profiles and resumes it in the real Claude Code
                 # on each side (four small requests; see
                 # internal/cli/live_migrate_test.go)
make vet fmt-check
```

Licence: Apache-2.0.

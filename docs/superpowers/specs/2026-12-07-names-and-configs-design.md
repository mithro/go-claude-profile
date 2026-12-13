# Names, configs and "used last"

Status: approved by the owner on 7 December 2026. It covers issues #42,
#43, #22 and the change to #26, and is built in the three steps under
"Order of work"; a part that is not built yet says so here until it is.

**Built: steps 1, 2 and 3** (section 2, "Configs": launch presets
are gone, setups are configs, a config has an `account`, and the config
named after a profile is its default; section 1, "The name": `claude-XXX`
is the profile XXX, a missing profile is made from the config XXX, a
help or version request does not open the picker; and `setup install`'s
links; section 3, "used last": a record per terminal and one for the
machine, written by `claude` and `claude-profile` launches only). Where
a step was built differently from the text below, the text says so in a
note marked *(as built)*.

## Why

Three things grew separately and no longer fit together.

- **The name the tool is run as.** `claude-work` does not start Claude in
  the profile `work` unless `config.json` has a launch preset with that
  whole name.
- **Configs.** A "config" in the code is a launch preset (arguments,
  environment and `PATH` added at every start). The owner means something
  else by the word: the template and settings a profile should be using.
  That second thing was built as "setups" (#45). So there are two
  concepts, and the owner's word is on the wrong one.
- **"Used last".** It is one record for the whole machine, and a launcher
  that names its profile (`claude-work`) moves it.

## What the owner decided

Quoted; everything outside the quotes in this section is a reading.

1. Names (#42): "When arg[0] is `claude-XXX` it is equivalent to setting
   XXX as the profile and launching claude with the exact same arguments
   given. When arg[0] is `claude` it figures out what the correct XXX is;
   if it is ambiguous and an interactive session it launches the TUI to
   allow figuring out the right XXX value. After XXX is set it then
   launches claude with the exact same arguments that were given to the
   tool. When arg[0] is `claude-profile` then it uses its own command line
   arguments and such."
2. A missing profile (#43): "It creates a profile using the config with
   the same name", and "it should error out if in a non-interactive
   session and has to create a profile."
3. Configs (#43): "Merge setups and configs together so they match my
   description. configs are the templates/settings that a profile should
   be using. Don't worry about backwards compatibility, just make it work
   and manually fix any broken system."
4. A shared name (#22): "Having a profile named the same as a config
   makes sense."
5. Remembering (#26): "Any command which does not touch/read the profile
   paths should not effect it (IE probably --version and --help),
   anything which does read/change behaviour based on the settings should
   update the session used. The `claude-XXX` items should not update the
   last profile used any time, only when using `claude-profile` or
   `claude`." And: "The basic idea is that if you run a claude command
   after another one it will still land in the same profile even if you
   forget to set the profile."
6. What `claude` does with the last-used profile: "Picker with the last
   choice already selected so it's just one enter to enter to continue."
7. Where "last" is kept: "Per terminal, then global".
8. Release file names (8 December 2026). Asked what the program should
   be when run as `claude-profile-linux-amd64` without renaming: "It is
   the tool". This extends decision 1's "When arg[0] is `claude-profile`".
9. The word `profile` (8 December 2026): "Make `profile` a reserved word
   that no config or profile is allowed to be called". Then, the same
   day, widened: "Reserve the whole `profile.*` -- it clashes with the
   command like tool name of `claude-profileXXXXX` binary names and
   such." *(the coordinating session's reading, with `profile.*` as a
   pattern)* Every name that starts with `profile` is reserved, for
   profiles and for configs (`profile`, `profile-x`, `profiles`,
   `profile2`, `profile@example.com`); every binary name that starts
   with `claude-profile` is the tool (`claude-profileXXXXX`,
   `claude-profile.new`, `claude-profile_1.2`), not only
   `claude-profile-…`; so no launcher name can clash with the tool's.
10. A new tmux window (8 December 2026). Asked whether launching a
    profile from pane A's picker into a new tmux window should also count
    as pane A's choice: "No, only the new window".
11. Commands besides launches (8 December 2026). Asked whether `new`,
    `settings`, `apply`, `show`, `chrome` or `migrate` should record the
    profile they name: "What ever makes the most sense". *(the
    coordinating session's call, with decision 5's "anything which does
    read/change behaviour based on the settings should update the session
    used")* `new X`, `settings X` and `apply X` record X: each creates or
    changes that profile, and `new` logs it in. `show`, `chrome`,
    `migrate`, `list`, `doctor` and the rest do not.

## Goals

- The name says what happens: `claude-XXX` is the profile XXX, `claude`
  works the profile out, `claude-profile` is the tool.
- Every argument given to `claude` or `claude-XXX` reaches Claude
  unchanged, and nothing else is added.
- One concept called a config: what a profile is made from and checked
  against.
- Typing `claude …` again in the same terminal lands in the same profile
  with one Enter.

## Not goals

- Converting an older `config.json`. A file with a key that no longer
  exists is refused with the usual unknown-key error; the machines that
  have one are fixed by hand (decision 3).
- A command for every config key (#10, #40 stay as they are).
- Changing what a template can hold beyond the two additions below.

## Anti-goals

- Starting a session in an account the user did not see. `claude` never
  picks the last-used profile silently: the picker shows it selected.
- Injecting anything at launch. If a setting matters it is in the profile,
  so `claude-XXX`, `claude` and a plain `CLAUDE_CONFIG_DIR=… claude`
  behave the same there.

## Design

### 1. The name

`cli.RunMultiCall` looks at the base name of `argv[0]`:

| Run as | Meaning |
|---|---|
| a name starting `claude-profile` (decisions 8 and 9) | The tool: its own commands and flags. |
| `claude-XXX` | The profile XXX. Every argument goes to Claude. |
| anything else (`claude`, `cc`, …) | Works the profile out. Every argument goes to Claude. |

*(my call)* A name that does not start with `claude-` behaves as
`claude`, so a link called `cc` works. `claude-profile` and
`claude-chrome` are programs, and `tmp` is not a profile name, so those
three are never launchers.

**`claude-XXX`.** XXX must be a valid profile name (after #39 that
includes `me@example.com`).

- The profile exists: launch in it. `CLAUDE_PROFILE` in the environment
  is ignored; a session named by `--resume` that belongs to another
  profile is not looked for (Claude reports that it has no such session).
- The profile does not exist and a config called XXX does: at a terminal,
  say so in one line and make it as `claude-profile new XXX` would (which
  uses the config XXX, see below), then launch. Without a terminal: usage
  error, exit 2, nothing made.
- Neither exists: usage error, exit 2, naming both.

*(as built)* `claude-XXX` goes through the launch `run --profile XXX`
goes through, with the resume lookup left out. Also usage errors, exit 2:
any `claude-…` name where the rest cannot be a profile's name (it is not
taken for `claude`), and a profile in `ignore_profiles`. `claude-default`
is refused as `run --profile default` is: it is `~/.claude`, Claude
Desktop's. What `new` refuses (`default` when there is no `~/.claude`, a
directory in the way) is refused before anything is said or made. "At a
terminal" is the picker's rule (`pickerTerminal`: stdin a terminal, a
controlling terminal, `TERM` set and not `dumb`). When the profile is not
made, or is made with part of its config failed, nothing is launched and
the exit status is `new`'s. Making it also needs stdout and stderr to
be terminals (`Deps.StdoutTTY`, `StderrTTY`): the login is done on them,
and a captured stdout would get its address. A help or version request
under `claude-XXX` with no profile XXX makes none, at a terminal too: it
is the usage error. A name that starts `claude-profile` (a release's
file name) is the tool (decisions 8 and 9), decided before any profile
name is looked at, and calls itself `claude-profile` in what it prints;
a name that starts `claude-chrome-` is refused as `claude-chrome` is.
Every name that starts with `profile` is reserved as `tmp` is (decision
9), for profiles and configs, from one list that holds exact words and
prefixes (`config.reservedNames`); a directory `~/.claude-profile…` is
not a profile under that name and is left as it is (`extra_profiles` can
make it one under another; what is said of one is in the claude-profile
spec). A
profile XXX that is
not logged in and has no config recorded, with a config XXX there (what
a failed login, or one into the wrong account, leaves), is launched
after a warning that says how to finish it (log in, for the account
`profiles.XXX.account` or the config XXX names when one does, then
`apply --config XXX XXX`) and that recording
`profiles.XXX.config` stops it. Logged in to another account than
that one, with no config recorded (a logout after a wrong login that
did not work), it is launched after a warning that names both accounts
and says to log out, log in with `--email`, then `apply --config XXX
XXX`. A `.claude.json` that cannot be read
gets no warning: it says nothing of a login. Only `oauthAccount` is
read, so a profile that authenticates another way (an API key) cannot be
told apart, and is warned of until its config is recorded.

**`claude`.** The profile is, in order: the one profile that holds the
session `--resume`/`-r` names; `CLAUDE_PROFILE`; otherwise the picker,
with this terminal's last choice selected (section 3). Without a terminal
for the picker: usage error, exit 2, as now.

*(my call)* The one exception is a launch that does not read the profile
(`--help`, `-h`, `--version`, `-v`, `-V` before any `--`): with no
profile to go on it uses the terminal's last, then the global last, then
`default`, without asking, since the answer is the same in every profile.
Today it opens the picker to print a version number.

*(as built)* The flags are Claude Code's own: `--help`, `-h`,
`--version`, `-v`. It has no `-V` (checked against 2.1.337), so `-V` is
not a request. `default` (`~/.claude`) cannot be the fallback: it is reserved for
Claude Desktop and nothing is started there, so the order is the last
profile used when it can still be started in, then the first profile
that can; with no such profile the picker's rule applies. `run` with no
`--profile` does the same as `claude`. The "last" is this terminal's,
else the machine's, as the picker reads it (step 3); it is read and not
written. The scan does not know which
of Claude's options take a value, so `-h` or `-v` as another option's
value (`--append-system-prompt -v`) counts as a request and, with
nothing naming a profile, runs in the last-used profile without the
picker: a known limit, pinned by a test, since a list of Claude's value
options would go stale.

**`claude-profile`.** `run --profile NAME` stays. `run --config` goes
with launch presets. `resume`, the picker and the session commands are
unchanged.

### 2. Configs

A config is what #45 built as a setup, under the owner's word.

- `config.json`: the key `setups` becomes `configs`, with the same
  content (`from`, `settings`, `plugins`, `claude_md`, `links`).
  `profiles.<name>.setup` becomes `profiles.<name>.config`.
- Commands: `new [--config NAME] NAME`, `apply [--config NAME] PROFILE`,
  `doctor --configs=fail|warn|skip`. The picker's "+ new" asks for the
  config. `internal/setups` becomes `internal/configs`.
- The built-in configs keep their names, `default` (what `~/.claude` has;
  it is not the config of an account's default profile, which is the one
  named after the account) and `clean`.
- README and specs say "config" throughout; the setups spec is renamed
  and kept current.

**Launch presets go**, with everything that exists only for them:

| Gone | Instead |
|---|---|
| `configs.<name>.profile` | The name: `claude-XXX` is the profile XXX. |
| `args` (such as `--model opus`) | `settings` in the config (`"model": "opus"`), so it is in the profile. |
| `env` | `settings.env` in the config (Claude Code applies it). |
| `env_default`, `require_env`, `path_prepend` | Nothing. They only made sense at launch. `PATH` for Claude's tools can be set in `settings.env`. |
| `configs.<name>.session_limits` | `profiles.<name>.session_limits`, which exists. |
| `run --config`, the config rows in the picker, `CLAUDE_PROFILE_CONFIG`, `CLAUDE_PROFILE_SET` and the stripping of an outer launch's variables | Nothing: a launch sets `CLAUDE_PROFILE`, `CLAUDE_CONFIG_DIR` and the temp directory, and no more. |
| `config:<name>` keys in `last.json` | Only `profile:<name>`. An old key is ignored. |

**Two additions to a config** *(my call, from "account to use" and
decision 2)*:

- `account`: the address to log in with. `new` uses it when `--account`
  is not given and `config.json` does not already give the profile an
  account (`profiles.<name>.account`, which then is used), and records
  it as `profiles.<name>.account`.
- **The config with the profile's name is the default.** `new XXX`
  without `--config` uses the config XXX when there is one (in
  `config.json`, or the built-in `clean`), else the built-in `default`; the picker's
  chooser starts on the same one. This is what `claude-XXX` relies on, and it settles #22: a
  profile and a config sharing a name is the normal case, and nothing is
  refused.

  *(changed by issue #68)* The owner, 8 December 2026, asked whether an
  account's own config should come between: "Yes, account's config is
  the fallback". So the order is the config XXX, then the config named
  after the profile's account, then the built-in `default`. The account is the one
  the profile is made for, as it is known before any config is read:
  `--account`, else `profiles.XXX.account`; in the picker, the account
  whose "+ new profile" it is, or whose default profile (`+ create`) is
  being created. The name is compared exactly (a config's name is a
  profile's, so an address in upper case has none). One function says
  it (`config.StartingConfig`), and `createProfile` and the picker's
  chooser ask it.

  *(the builder's call)* `claude-XXX` does not take the account's config:
  a missing profile XXX with no config XXX is still the usage error of
  section 1, even when `profiles.XXX.account` names an account that has
  a config. Section 1 and decision 2 say the profile is made "using the
  config with the same name", and `setup install` makes a `claude-XXX`
  link for a config XXX, not for an account's, so the stricter rule is
  kept; `new XXX` makes it from the account's config. For an account's
  default profile the two agree: its name is the account's, so the config
  XXX is the account's config.

**Links.** `setup install` makes one `claude-XXX` link per profile and
per config in `link_dir` (a config's link is how a profile that does not
exist yet gets made), and removes links of its own that no longer have
either. It never replaces a file that is not its own link. *(my call)* It
still does not make `claude` itself: that link shadows the real program
and stays a deliberate step in the README.

*(as built)* Step 2 makes the links: one for each profile that can be
started in and each config in `config.json`, making `link_dir` when it is
missing and there is a link to make. None for the reserved profile or a
name in `ignore_profiles` (the launcher would only refuse), none for the
built-in configs `default` and `clean` unless a profile has the name
(every machine has them), and none that would be named `claude-profile`,
`claude-chrome` or `claude-tmp`. A file, another program's link or a link
to another copy of the binary under a link's name is reported as not
managed, left alone, and makes the exit status 1. `status` exits 1 for a
link to make or remove; `uninstall` removes what `install` makes and
would remove. A link of its own that is named after a profile or a
config and is not one it makes (`claude-clean`, `claude-default`) is
kept, by the rule of step 1, which follows. The one exception: an own
link named `claude-chrome`, `claude-chrome-…` or `claude-tmp` is removed
even when a profile has the rest of the name, because under those names
the program only fails; the line that reports it says so. A link named
`claude-profile…` is the tool (decisions 8 and 9): none is made (no
profile or config can have such a name; `setup.LinkName` refuses one all
the same), and one that is there is never taken for setup's own, so it
is left alone and not listed. A profile or config whose link would have
claude-chrome's name is listed as `no link`, which is no failure.

*(as built)* Step 1 made no links and applied the removal rule: a
symlink in `link_dir` named `claude-<x>` (not `claude-profile`) that
resolves to this binary is removed only when `<x>` is neither a
discovered profile's name nor a config's (`default` and `clean` count).
The others are left untouched and reported as kept, by `setup install`,
`status` and `uninstall` alike: until step 2 `uninstall` removed only what `install`
would. A `link_dir` that cannot be read is a warning, found before
anything is written, and does not stop the rest.

**JSON.** `list --json` keeps the key `configs`; each entry becomes
`{name, from}` (it was `{name, profile}`). `which --json` loses `config`.
The README's "For other tools" section says so.

*(as built)* `list --json`'s `configs` lists the two built-in configs
first, then `config.json`'s, so it is never empty; `list` prints the same
in text. `which --json` never had a `config` key, so nothing was removed
there. `show --json` has `config` where it had `setup`. A config's name
may be any name a profile can have (an address included), since it is by
default its profile's name. `new` logs in with `--account`, else with
`profiles.<name>.account` when `config.json` already has one, else with
the config's `account`, and records only the last.

### 3. "Used last"

**What is remembered.** A launch is recorded when all of these hold:

- it was run as `claude-profile` or as a working-it-out name (`claude`),
  never as `claude-XXX`;
- stdin is a terminal (as now);
- it reads the profile: not a help or version request;
- it goes ahead (the save is just before the exec, as now).

How the profile was chosen no longer matters: the picker, `run
--profile`, `resume`, a `--resume` that finds its profile, or an
inherited `CLAUDE_PROFILE` all count. A launch in a new tmux window is
recorded by the run inside the window (it is a `claude-profile run`
there), under that window's terminal.

**Where.** Two records, written together: the terminal's and the global
one. The picker selects the terminal's when there is one, else the
global one. The Enter, Enter repeat (`did`) and the window switch follow
the same lookup.

*(my call, to verify when building)* A terminal is identified by its tmux
pane (`TMUX` socket and `TMUX_PANE`) when inside tmux, else by the
terminal device of stdin together with something that changes when the
device is handed to a new terminal (the device node's inode and creation
time under `/dev/pts`), so a later, unrelated terminal that gets the same
number does not inherit a choice. Records live in one file under
`XDG_STATE_HOME` beside `last.json`, under the same lock; entries whose
terminal is gone are dropped when the file is next written.

*(as built)* Step 3:

- **Who records** (`remembers`): a launch not run as `claude-XXX`, typed
  at a terminal (`atTerminal`, the picker's rule: stdin a terminal, a
  controlling terminal, `TERM` set and not `dumb`), that is not a help
  or version request (`asksHelpOrVersion`, also when its profile was
  named: `run --profile P -- --version` records nothing), just before
  the exec. The picker, `run --profile`, `resume`, a `--resume` that
  finds its profile and an inherited `CLAUDE_PROFILE` all count; before
  step 3 the last did not, and `claude-XXX` did.
- **Commands that start no Claude** (decision 11, `recordProfile`): `new
  X` records X once it is made and logged in with its whole config, with
  `did` `new`, as the picker's "+ new" does; `apply X` once it ends with
  status 0 (not `--dry-run`, not with a step failed); `settings X` just
  before the editor replaces it (not `settings --path`). All only at a
  terminal (`atTerminal`), under this terminal and the machine's record.
  `apply` and `settings` leave `did` as it was: they change no session,
  so Enter, Enter goes on doing what was last done in X (a missing `did`
  is a new session, so a `last` without its `did` is safe). `apply` takes
  one profile; there is no form over several. The picker's own `s`
  (settings) records nothing: the picker goes on, and records its
  launch. `show`, `chrome`, `migrate`, `list`, `doctor`, `which`,
  `sessions` and the rest record nothing.
- **The terminal** (`terminalPlace`): in tmux, the key
  `tmux:<socket>:<pane>` with the server's pid and start time as its
  guard, but only where the leader of this process's session (the pane's
  shell) is the tmux server's child: a terminal started from a pane (an
  xterm, an IDE) inherits `TMUX` and `TMUX_PANE` and is a terminal of its
  own. `TMUX` is read from the right, so a socket path with a comma is
  whole. Else `tty:<device of stdin>`, only a pseudo-terminal
  (`/dev/pts/N`) or a virtual console (`/dev/ttyN`), with the pid and
  start time of the session's leader (the terminal's shell) as its
  guard. *(my call)* Not the device node's inode and ctime: on devpts the
  inode is the pty's number, reused with it, and the ctime moves on
  `mesg`; the session's leader changes exactly when the device goes to
  another terminal. Without either, only the machine's record is used.
- **Where** *(my call)*: in `last.json` itself, a key `terminals` beside
  the machine's `last`, `did` and `window`, so both records are written
  in one rename under the one lock. An older binary reads the machine's
  record and drops `terminals` when it writes. A record whose guard is
  not the terminal's is not read and is replaced by the next write there.
- **Pruning** *(my call)*: each write drops the records whose guard's
  process is gone, then keeps the 64 written last (a pane closed while
  its server runs is only dropped that way).
- **Reading**: each value (`last`, `window`, each row's `did`) from this
  terminal's record when it has it, else from the machine's
  (`menu.State.At`), for the picker, Enter, Enter, the Tab switch and
  `profileForHelp`.
- **A new tmux window** (decision 10, "No, only the new window"): the
  `run` there records under its own pane; the program that asked for it
  records only the Tab switch, under its own terminal, and not the
  launch.

## Approaches considered

1. **Rename setups to configs and delete launch presets (chosen).** One
   concept, the owner's word, and nothing added at launch. Costs a
   breaking change to `config.json` and to `list --json`, accepted in
   decision 3.
2. **Keep both, rename presets to something else.** Nothing breaks, but
   presets contradict "the exact same arguments" and leave two ways to
   set a model.
3. **Fold preset keys into the template and apply them at launch.**
   Keeps `args` and `path_prepend` working, but then a profile behaves
   differently depending on which name started it, which is the thing
   being removed.

For "used last": per directory was offered and not chosen; global only is
what exists; per terminal then global is decision 7.

## Order of work

Each is a branch and a pull request of its own.

1. Rename: `setups` to `configs` (the template), after removing launch
   presets. One branch, since the key `configs` changes meaning.
2. Names: `claude-XXX` is the profile XXX, creation from the config of
   the same name, `setup install`'s links.
3. "Used last": the rule and the per-terminal record.

The branches already open (`name_arg` removed, `@` and `.` in names)
land first; the first of them is then mostly superseded by step 1.

## Left to the builder

- The exact terminal identity, shown to survive tty reuse.
- Whether a help or version flag given as another option's value
  (`--append-system-prompt -h`) is worth telling apart (it is treated as
  a help request here: such a launch is simply not remembered).
- Messages, and the tests, which go through the launcher as today.

## Two spellings of an address

The owner, 8 December 2026: "Make me@example.org and me-example-org be the same
profile and config" (the owner gave their own address as the example,
as in issue #68). Asked which spelling is the real one, they answered
"Whichever exists", choosing: "Either spelling may be on disk; both names
find it. If both directories exist, that is an error `doctor` reports and
the launch refuses until one is removed." The rule, as the question put
it: for any account address, the dashed spelling (`@` and `.` turned into
`-`) names the same profile and the same config, so `claude-me-example-org`
and `claude-me@example.org` both launch it, and `new`/`apply`/`--config`
accept either. (The examples here use example addresses.)

- **One rule, in one place**: `internal/config` (`Dashed`, `SameName`,
  `Lookup`), beside `ValidProfileName`. Two names are the same when equal,
  or when one is the other's dashed form; nothing else. Only a name with
  an `@` has a dashed form: a dotted name without one
  (`platform.example.com`, valid since issue #90) has one spelling, and
  `platform-example-com` is another name. The dashed form
  must itself be a valid name (a dash costs more than a dot in a slice's
  name), and reserved prefixes hold for both spellings.
- **Profiles**: `profile.Find` takes either spelling; the commands go
  through one lookup (`world.lookup` in `internal/cli`) that also refuses
  an ambiguous dashed name and a profile on disk twice. Everything shown
  or recorded uses the name on disk; what `last.json` remembers under the
  other spelling is read as the name on disk.
- **Both on disk** (`profile.Profile.Twin`): `doctor` FAIL for each, exit 2
  for every command naming either, both listed with a warning. *(My
  call: `list` and the picker show both, each saying "also on disk as …:
  remove or merge one"; no JSON key is added; neither is an account's own
  profile while both are there.)*
- **Configs**: `ConfigNamed` takes either spelling, and `ConfigKey` gives
  the spelling `config.json` has, which is what is recorded.
  `config.json` holding one name under both spellings among the keys of
  `profiles`, `configs` or `extra_profiles` is a load error naming both.
- **`new`** makes the spelling typed and refuses a name whose other
  spelling is on disk ("already exists as …"). *(My call: the picker's
  row that creates an account's default profile creates the address, as the
  row shows it.)*
- **`setup install`** links both spellings of a profile or config named as
  an address. *(My call: a dashed name is linked under its address only
  when exactly one address known here, from a profile's account, the
  accounts, or the keys of `profiles` and `configs`, has it as its dashed
  form.)*


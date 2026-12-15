# Configs: what a new profile starts with

Status: built (December 2026). Piece 2 of the work described in
`2026-12-06-profile-picker-design.md`.

A config was first built under the name "setup" (`setups`,
`profiles.<name>.setup`, `--setup`, `doctor --setups`, `internal/setups`).
`2026-12-07-names-and-configs-design.md` renamed it, removed the launch
presets that had the name "config" before, and added two things: a
config's `account`, and the config named after a profile being that
profile's. This document describes configs as they are now. Nothing of
the old names is read: they are unknown keys and unknown flags.

## Why

A profile made with `claude-profile new` is an empty directory with a
login. It has no status line, no permissions, no marketplaces and no
plugins, so the owner then rebuilds their usual settings by hand
(`~/.claude-claude-wafer-space` was made that way on 7 December 2026: a
link for `CLAUDE.md`, a copied `settings.json`, plugins installed one by
one). Nothing afterwards says whether a profile still has them.

## Goals

- `new` gives a profile what the owner usually has unless told otherwise.
- The picker and `new` also offer a clean profile, and any config written
  in `config.json`.
- `doctor` says whether each profile still matches the config it was made
  from, and fails when it does not.
- One command brings a profile back to its config.

## Not goals

- Sharing `settings.json` between profiles. Each profile has its own
  copy (decided by the owner, 6 December 2026). Claude Code rewrites the
  file (`/model`, `/config`, plugin toggles); a shared file would make
  one profile's change every profile's.
- Copying credentials, history, transcripts or any other state.
- Keeping profiles in step automatically. Drift is reported by `doctor`
  and repaired by `apply`, both run by a person.
- Knowing anything about the dot-claude repository. What the owner
  usually has is "what `~/.claude` has", read as it is.

## Anti-goals

- A profile that is half set up and looks finished. Every step that
  fails is printed, and `doctor` fails until it is repaired.
- Writing Claude Code's own files behind its back where it has a command
  for the job (MCP servers in `.claude.json`, `plugins/`). It has none for
  the first run and for trust: see [First run and folder
  trust](#first-run-and-folder-trust).

## What a config is

A config is a base plus changes:

```json
"configs": {
  "work":        { "from": "default", "settings": { "model": "opus" } },
  "bare-review": { "from": "clean",
                   "plugins": ["code-review@claude-plugins-official"] }
},
"profiles": {
  "review": { "config": "bare-review" }
}
```

| key | meaning |
|---|---|
| `from` | Required. `clean`, a profile's name (`default` is `~/.claude`, not an account's default profile), or a directory (absolute, or starting `~/`). A name that is neither `clean` nor a profile is an error when the config is used, and a failed check in `doctor`. |
| `settings` | Top-level `settings.json` keys laid over the base's. A value replaces the base's value whole (no deep merge), except `enabledPlugins` and `extraKnownMarketplaces`, which are merged entry by entry (a `null` entry removes that entry). `null` removes the key. |
| `plugins` | `name@marketplace` entries set to `true` in `enabledPlugins`, after `settings`. |
| `claude_md` | A file whose content becomes the profile's `CLAUDE.md`, instead of the base's (absolute, or starting `~/`). |
| `links` | Map of a path inside the profile to the path it links to. Added to the links the base gives; an entry replaces the base's for the same path. |
| `claude_ai` | What the claude.ai account brings: `connectors` (the connectors the profiles get, an allow list) and `synced_plugins` (`syncClaudeAiPlugins`). See [claude.ai connectors and synced plugins](#claudeai-connectors-and-synced-plugins). |
| `exact` | `true`: the config is all its profiles have at user scope. `apply` removes the MCP servers and plugins it does not give, and `doctor` fails on them. Left out or `false`: they are left alone, as before. See [Exact configs](#exact-configs). |
| `trusted_folders` | Folders the profiles trust without Claude Code asking. Left out: none. See [First run and folder trust](#first-run-and-folder-trust). |
| `account` | The address `new` asks the login for when `--account` is not given. An address as `--account` takes it (one word, one `@` between two parts, no leading dash: it becomes an argument of `claude auth login`). |

Two configs are built in and cannot be redefined: `default`
(`{"from": "default"}`) and `clean` (`{"from": "clean"}`). Neither names
an account.

**Names.** A config's name is one a profile can have
(`config.ValidProfileName`: `work`, `me@example.com`), because **the
config named after a profile is that profile's config**: `new NAME`
without `--config` uses the config NAME when there is one, in
`config.json` or built in (so `new clean` uses `clean`; `default` cannot
be a profile's name), else the config named after the account it is
made for (`--account`, else `profiles.<name>.account`; issue #68, the
owner, 8 December 2026: "Yes, account's config is the fallback"), and
the built-in `default` when there is neither (`config.StartingConfig`). `--config`
names another. A profile and a
config sharing a name is the normal case, and nothing refuses it (this
settles issue #22, which was about a profile and a launch preset). The
picker's chooser starts on the config named after the new profile, by
the same rule: the command line and the picker agree.

**The account.** `new` logs in with `--account` if given, else with the
account `config.json` already gives the profile
(`profiles.<name>.account`), else with the config's `account`. Only in
the last case it records the address as
`profiles.<name>.account`, in the same write as `profiles.<name>.config`
(`config.RecordNewProfile`), and not over an account `config.json`
already gives that profile. The picker's "+ new" is given the account
of the group the cursor is in, which counts as `--account`; under "not
logged in" it gives none, and the config's is used. The config's
`account` is not part of what a profile is compared with: `Resolve`,
`Diff`, `apply` and `doctor`'s config check do not read it, and `apply`
never writes `profiles.<name>.account`. `doctor`'s account check is the
one there was: the account the profile is logged in as against
`profiles.<name>.account` (`profile.Mismatch`). So a login that ended in
another account than the config's is warned of by `new` and then failed
by `doctor`, and changing a config's `account` later changes nothing for
profiles already made.

`profiles.<name>.config` records which config a profile has. `new` and
`apply` write it (through `internal/config/edit.go`, which changes
that one key and keeps the rest of the file as it is). A profile without it is not
checked by `doctor`: this is every profile that exists today, until
`apply` or a hand edit gives it one. `doctor` reports each such profile
in a `note` (never a failure, in any mode but `skip`): it compares the
profile with `default`, `clean` and each of `config.json`'s configs, in that
order, and names those it matches (with the `apply --config` that records
the first) or, when there is none, the one with the fewest differences
(with the `apply --dry-run --config` that shows them). A config that does
not resolve, or is made from the profile itself, is passed over. With
several matches no one command is given: which config the profile keeps
to from then on is the user's choice. A profile that is not logged in is
not compared (`apply` would refuse it), and one that cannot be compared
with any config is reported with the error. Each config is resolved once
for the whole run. `~/.claude` (`profiles.default`) cannot have a
config (it is the base).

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

From `clean`: no `CLAUDE.md`, and a `settings.json` holding only the
`statusLine` of `~/.claude/settings.json` (or `{}` when it has none), and
nothing else.

Nothing else is taken from a base, whatever it holds and whether or not
it is a symlink there. In particular not `.claude.json` apart from
`mcpServers` (and, from `~/.claude.json` only, whether the first
run is done), not `.credentials.json`, not `plugins/`, not `projects/`.
Any other link a profile should have is named in the config's `links`,
whose keys must stay inside the profile.

For `~/.claude`, `B/.claude.json` is `~/.claude.json` when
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

A plugin from Claude Code's plugin directory
(`@anthropic-plugin-directory`, `configs.PluginDirectoryMarketplace`)
needs no marketplace added: `claude plugin install` resolves it itself
(checked with Claude Code 2.1.346 on 15 December 2026, in an empty
config directory), so it is installed with no source unless one is known for
it (the settings' `extraKnownMarketplaces` or the base's
`known_marketplaces.json`), and it is an ordinary difference until it is. A
`@synced` plugin, which follows the account, has no source: it is
skipped with a note and is not a mismatch. Any other plugin whose
marketplace has no source `marketplace add` can be given (none in the
settings' `extraKnownMarketplaces` or the base's
`known_marketplaces.json`, or one of another kind, or with a `ref` or
a `path`) is not installed either, and is a failure that says why and
what mends it (`Plugin.Why`): the entry goes in the config's
`settings`, or, for a built-in config, which has none, in its base's
`settings.json`. A marketplace the profile itself already knows (its
own `known_marketplaces.json`) needs no source: `apply` installs from
it, and `doctor` sends the reader to `apply` for it. `doctor`
reports such a plugin as missing. Found in
an audit on 14 December 2026 (issue #113): a shared `settings.json`
turned a plugin on everywhere, and only the machines where its
marketplace had once been added by hand had its source, so the others
silently went without. A failed install is printed and the rest carry
on; the command then exits 1 and `doctor` reports the plugin as
missing.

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
  variables removed (`CLAUDECODE` and every `CLAUDE_CODE_*`).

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

### First run and folder trust

Issue #103, the owner, 13 December 2026: "When I open a claude profile I
have never opened before I still get the theme choice, security note, and
folder trust prompts." Decided: the first run is done in "New / apply /
doctor / sync / etc."; folder trust is "Probably whatever the config sets
as default for a profile (which for my default profile would probably
atleast include `~/local`)." A launch writes nothing to `.claude.json`.

**What was seen with Claude Code 2.1.346** (13 December 2026), in
throwaway homes and config directories, with no login:

- With no `.claude.json`, or `hasCompletedOnboarding` `false`, it starts
  with the theme choice. With `hasCompletedOnboarding: true` it goes
  straight to the trust question. `lastOnboardingVersion` makes no
  difference, absent or old, and it does not add it: it is not written.
- A yes to the trust question sets
  `projects[PATH].hasTrustDialogAccepted`, PATH being the folder with
  its links followed, or for a folder in a git repository the top of the
  repository. An entry with only that key is enough; Claude Code adds
  the rest.
- An entry is looked up for the folder (links followed) and those above
  it, no higher than the top of the folder's repository. So trust of
  `~/local` covers a plain folder under it, and **not a repository under
  it**: Claude Code still asks there. A repository's trust covers its
  linked worktrees, inside it or elsewhere, and not a repository nested
  in it. An entry under a link's own path, or with a slash at the end,
  is not matched.
- A yes in the home folder is not recorded, as its text says. An entry
  for the home folder written by hand is honoured for the folders under
  it all the same: hence the refusal below.
- It writes `.claude.json` under a lock, the directory
  `.claude.json.lock`: `mkdir`, read the file again, write a file beside
  it, `rename`, `rmdir`. With the lock held by another it waited about
  15 seconds for a new one, and took one last touched 20 seconds ago at
  once. A running session kept what another program had put in the file.
- It rewrites the whole file, and its JSON numbers with it (`1.0`
  becomes `1`, a large integer loses digits). This tool does not.

**What is done.**

- `Resolve`: `Expected.FirstRunDone` is the `hasCompletedOnboarding` of
  `~/.claude.json`, for every config, the
  clean one too: it says what the person has seen, not what the base
  holds. A file that cannot be read counts as not having it, with a
  note.
- `Expected.Trusted` is `trusted_folders` with links followed
  (`realPath`: what of the path is not there is kept as it is written). The load
  refuses what is not absolute or from `~/`, has a `..` or a control
  character, or is or holds the home folder (`/` included); `Resolve`
  refuses it again after following links, the home folder's own
  included, and refuses a path whose links cannot be followed. Whether
  the folder is there makes no difference (the owner, 13 December 2026:
  "The sync/check for things like the trusted paths config into live
  profile config should be just looking if the trust path is in the
  list."). Nor is a listed folder expanded to the repositories in it (the
  owner: "Only what is listed").
- `Diff`: `KindFirstRun` and `KindTrust` are mismatches. A listed folder needs an entry of its own, whatever is
  trusted above it. Trust for a folder that is not listed is never
  mentioned, `exact` included: the list says what is trusted at least.
  `inventory` has both mismatches under Settings and files, as
  `missing`.
- `ApplyGlobal` (`internal/configs/global.go`) sets the values in the
  text of the file, each by its place (`setTrue`), so every other byte
  stays; checks that the result says what was meant; and writes it under
  Claude Code's lock, 0600 kept, through a file beside it. Just before
  the rename the file must still be the one that was read and the lock
  still this program's: Claude Code has a way to write without the lock
  ("saveGlobalConfig fallback"), and two programs can both take over a
  lock a crash left. In either case it is tried again on what is there
  then, for 15 seconds in all. Only a directory is ever removed as a
  lock: a file or a link of its name is a failure. A `.claude.json` that is a link is not changed, and
  one that is not there is not made. No change shows any of the file.
- `applyConfig` (so `new` and `apply`) does it after the files and
  before Claude Code's own commands. A failure is a step that failed:
  the rest carries on.

### claude.ai connectors and synced plugins

Issue #76 (c) and (d), the owner, 8 December 2026: "It would be good
that only certain profiles get access to the more sensitive claude MCP
connectors for gmail, google drive, etc." and "we don't want the web
claude.ai interferring with that". Answers (issue #76, 8 and 9
December 2026): connectors "One by one, per profile", named as an "Allow
list: only these", and a config that says nothing about claude.ai gets
"Everything, as today".

```json
"claude_ai": { "connectors": ["Claude Docs", "Gmail"], "synced_plugins": false }
```

- **`connectors`**: names as `claude mcp list` shows them after
  `claude.ai `. A name given with that prefix is taken without it
  (`config.ConnectorPrefix`; `finish` strips it), and the same name twice
  is an error. `[]` allows none. Left out (or `null`): no limit, and
  nothing about connectors is written or checked.
- **`synced_plugins`**: written as `syncClaudeAiPlugins` (`true` or
  `false`), after the config's `settings`, so it wins over a
  `settings.syncClaudeAiPlugins`. Left out: not written.
- Unknown keys in `claude_ai` are an error (the decoder's
  `DisallowUnknownFields` reaches nested objects).

**How a connector is turned off.** Checked against Claude Code 2.1.339
(issue #76, 8 December 2026): `deniedMcpServers` in the profile's own
`settings.json`, entries `{"serverName": "claude.ai Gmail"}`, removes the
connector from the profile. `allowedMcpServers` was rejected: it would
block every server not listed, user, project and plugin servers too.
The documented per-connector switch (`disabledMcpServers`, the `/mcp`
toggle) is per project, not per profile.

**The account's connectors are an input.** The list lives on claude.ai,
so the allow list is turned into denials per profile, at `apply` time:

- `internal/configs` runs no program. `Resolve` records the allow list
  (`Expected.LimitsConnectors`, `ConnectorsAllowed`);
  `Expected.ForProfile(dir, reported)` gives a copy whose
  `deniedMcpServers` is the config's (base and `settings`) entries, as
  they are; then the profile's own entries that are not a claude.ai
  connector's (another server's, a URL's, anything else), which are not
  lost; then one entry for each connector known for the profile that
  the list does not allow (compared without case: `gmail` allows
  `Gmail`) and the config's entries do not already deny, named as Claude
  Code names it. `reported` nil means Claude Code was not asked; a
  successful answer is never nil.
  Known: those `reported` by Claude Code, those in the profile's
  `.claude.json` `claudeAiMcpEverConnected` (`SeenConnectors`), and
  those the profile's `settings.json` or the config's settings deny
  already (`DeniedConnectors`). Claude Code does not list a denied
  connector, so without the last a denial would be dropped at the next
  `apply`. A denial of a connector taken off on claude.ai therefore
  stays; it does nothing.
- `internal/cli` asks: `claude mcp list` (`accountConnectors`), with
  `connectorsEnv` (the profile's `CLAUDE_CONFIG_DIR`; the session's
  `CLAUDECODE`/`CLAUDE_CODE_*` removed, and `ANTHROPIC_API_KEY` and
  `ANTHROPIC_AUTH_TOKEN`, with either of which Claude Code fetches no
  connectors), run through `Deps.RunIn` in an empty directory made under
  the temp directory and removed after, and stopped after 60 seconds
  (`connectorsTimeout`; `RunIn` takes a context). It is not run when the
  profile's `.claude.json` or `.credentials.json` is a link, as
  `applyConfig` does not run Claude Code's commands through one, nor when
  the profile trusts the temp directory or any folder above it
  (`configs.TrustedAbove`: in its `.claude.json`, whoever put it there,
  or in the config's `trusted_folders`, so that the first `apply` and the
  next do the same): the next point about stdio servers would not hold.
  There no project's `.mcp.json` or per-project choices apply, and
  Claude Code starts no stdio server in a folder that is not trusted
  ("Not checked"); it still connects to the HTTP servers and the
  connectors. Its lines `claude.ai NAME: URL - STATUS` are parsed
  (`configs.ParseMCPList`), after terminal escapes and carriage returns
  are taken off; the name is everything before the `: ` in front of the
  URL, so it may hold `: ` itself. An answer that cannot be read is an
  error, never "no connectors": no line about any server and no "No MCP
  servers configured" (empty, or the heading only), a `claude.ai` line
  of another shape, or "claude.ai connectors are disabled because
  ANTHROPIC_API_KEY or another auth source is set". Only a config that names its connectors
  runs it.
- **Cheaper ways looked at (2.1.339).** `claude mcp list` has no JSON
  form (`--help` shows no option). `claudeAiMcpEverConnected` in the
  profile's `.claude.json` is, as its name says, a record of the
  connectors ever connected to in that profile, not the account's list:
  nothing says one taken off on claude.ai leaves it, profiles of the same
  account here hold different lists, and a profile in which no session
  has run has none. So it is used only to add to what Claude Code
  reports, never instead of it, and by `show` and the picker, which run
  no program.
- When `claude mcp list` fails, takes too long, is not run or gives an
  answer that cannot be read, `apply` and `new` deny what they know
  and fail that step ("Claude Code could not be asked…"); `doctor` says
  so in a `note` and checks against what it knows.

**`doctor`.** The expected `settings.json` holds the denials, so
denials that differ fail the settings comparison with a diff. Beside it,
`Diff` gives `KindConnector` for a connector of the account (reported or
connected to before) that the list does not allow and the profile's
`settings.json` does not deny: a failure, not a note, because a session
started there gets the connector, which is what the list is there to
prevent; `apply` mends it. A connector the list allows that Claude Code
does not report (and the profile does not deny) is `KindUnknownConnector`,
a note: a typing mistake, or one taken off on claude.ai. `doctor`'s
comparison of a profile with no config recorded asks Claude Code
nothing, and uses only what the profile's files say.

**`show` and the picker** (`inventory.ClaudeAI`) list the connectors in
`claudeAiMcpEverConnected` and those `deniedMcpServers` names, each
`on`, `denied`, or `off` when `disableClaudeAiConnectors` is true, and
`syncClaudeAiPlugins` as `on`, `off` or `unset`. They read files only.
`show --json` has them under `claude_ai`.

### Exact configs

Issue #76, the owner, 8 December 2026: extras are removed "Only when
config says exact". A config with `"exact": true` is all its profiles
have at user scope; without it (and in both built-in configs) extras are
left alone, as before.

**What counts as extra.**

- An MCP server in the profile's `.claude.json` `mcpServers` (user
  scope) that the config does not give. A claude.ai connector is not
  among them (it is not in that file; `claude_ai.connectors` governs
  connectors), nor a server a plugin brings, nor a project's server
  (`.claude.json` `projects.*.mcpServers`, a project's `.mcp.json`).
- A plugin with an install at `"scope": "user"` in
  `plugins/installed_plugins.json` that the config does not give. The
  config gives the plugins it switches on (`Expected.Plugins`: on in the
  expected `enabledPlugins`) and, transitively, every plugin those
  depend on: the `dependencies` and `optionalDependencies` of each one's
  `.claude-plugin/plugin.json` under its install's `installPath`, each
  `"name"`, `"name@marketplace"` or an object with a `name`, a bare name
  being in the depending plugin's own marketplace (as Claude Code
  2.1.340 describes the field). A `plugin.json` that is missing declares
  none; one that cannot be read is an error, because its dependencies
  cannot be told from extras. One the config lists as `false` is extra. A plugin installed only for a
  project (`project` or `local` scope) is not counted, and a plugin
  installed at both is uninstalled from user scope only. A
  `NAME@synced` plugin (synced from the claude.ai account) is never
  extra: `claude_ai.synced_plugins` governs those.
- Claude Code 2.1.340 also marks an install it made as a dependency
  ("True when pulled in as a dependency. Eligible for orphan sweep."),
  but the key's name could not be found in it with certainty, and no
  profile here has one; the manifests are read instead. A dependency
  declared only in a marketplace's entry (a plugin with no
  `plugin.json`) is not seen.
- A plugin from the plugin directory (an install with a
  `directoryRepositoryKey`, or an ID that
  `plugins/plugin-directory-bindings.json` binds) is not removed:
  Claude Code keeps records of its own for it (the bindings, which its
  own uninstall and orphan sweep look after), and it is installed again
  from `/plugin`, not with `claude plugin install`. `Diff` gives it as
  `KindExtraPlugin` without `Exact`: a `note`, and `apply` says it
  leaves it alone.
- Entries of `installed_plugins.json` are read leniently: each is kept
  as it is, and only an exact config reads `scope`, `installPath` and
  `directoryRepositoryKey` from it, so an entry of another shape changes
  nothing for other configs.
- Marketplaces are not removed. A marketplace runs nothing by itself,
  Claude Code adds `claude-plugins-official` on its own, and keeping
  the marketplace is what lets the command in `apply`'s message put an
  uninstalled plugin back.

**`apply`** removes them through Claude Code's own commands, after the
additions: `claude mcp remove --scope user NAME`, and `claude plugin
uninstall ID --scope user --keep-data` (the plugin's data directory is
kept, so that installing it again gives it back). Each removal is a line
of its own; a plugin's says which marketplace it came from and gives
the command that puts it back
(`CLAUDE_CONFIG_DIR=DIR claude plugin install ID --scope user`) when
the profile's `known_marketplaces.json` lists the marketplace, and
otherwise says to add the marketplace first. Before any server is
removed, the definitions of all the servers to remove are added to
`mcp-servers.before-apply.json` in the profile (`configs.KeepMCP`:
`{"mcpServers": {NAME: definition}}`, 0600, through a temporary file;
an earlier one's other servers are kept), and each server's line names
that file. A definition is never printed (it can hold a token). If the
file cannot be written, or is a link or not a regular file, no server
is removed (each a failure). `--dry-run` lists every removal with the
command it would run, and writes nothing. A removal that fails
is reported, the rest carry on, and `apply` exits 1. As for additions,
nothing is removed through a link: where `.claude.json` or
`.credentials.json` is a link, each extra MCP server is a failure ("not
removed"); where `plugins/`, an entry of it, `.claude.json` or
`.credentials.json` is a link, each extra plugin is ("not
uninstalled").

**`doctor`.** `Diff` gives an extra server as `KindExtraMCP` (as
before) and, only for an exact config, an extra plugin as
`KindExtraPlugin`; both carry `Exact` (except a plugin from the plugin
directory), which makes them mismatches. So
for an exact config they fail the check, listed with the other
differences; without `exact` a server stays a `note` and a plugin is
not mentioned.

## Commands

```
claude-profile new [--account EMAIL] [--config NAME] NAME
claude-profile apply [--config NAME] [--dry-run] PROFILE
claude-profile doctor [--configs=fail|warn|skip]
```

### `new`

Order, so that a failure leaves the least behind:

1. Check the name (as today), choose the config (`--config`, else the
   one named after the profile, else the built-in `default`) and the account
   (`--account`, else `profiles.<name>.account`, else the config's), and resolve the config completely: base
   readable, settings computed, `CLAUDE.md` read, links' targets exist. Any error here
   stops before anything is made (usage error, exit 2, for an unknown
   config).
2. Create the directory; write `settings.json` and `CLAUDE.md` (0600
   is not needed: 0644, as Claude Code writes its own) and the links.
3. Run the login, as today. If it fails and the directory holds only
   what step 2 wrote, remove that and the directory. If Claude Code has
   put files of its own there, leave everything, the config's files too,
   and give the two commands that finish the job.
   A login that ends without the profile being logged in stops here
   too, with the directory left, and the message gives the login
   command and the `apply --config` that finish it. So does a login
   into another account than the one from step 1 (compared without
   case; the owner, 8 December 2026: "After completing a login for a
   profile, the tool should validate it actually logged into the right
   account."): it is logged out again with `claude auth logout` in the
   same directory, steps 4 and 5 are not done (nothing in
   `config.json`), and `new` exits 1. The login command it gives has
   `--claudeai --email` with the account expected. A logout that fails
   is said, with the command to run by hand. See the claude-profile
   spec, "Creating a profile".
4. For a config that names its claude.ai connectors, ask Claude Code
   which the account has and deny the others (connectors are known only
   once logged in), then mark the first run and the trusted folders in
   `.claude.json` (the login makes it), then add MCP servers, then marketplaces and plugins.
   Progress goes to stderr, one line per item.
5. Record `profiles.<name>.config` in `config.json`, and with it
   `profiles.<name>.account` when the account was the config's. In the code this
   comes before step 4, so that `doctor` reports whatever of step 4
   fails, an error that stops it included. Like every write of the
   file, this puts the `_comment` note first in it, also in the
   file it makes when there was none.

`--config` with no value is a usage error; `new --config clean NAME` and
`new --config work NAME` pick another than the one it would get without.

### `apply`

Brings an existing profile to a config: the profile's recorded one, or
`--config NAME` (which is then recorded). It is how a profile made before
this exists gets a config, and the repair for a failed `doctor`.

- Prints each change it makes. `--dry-run` prints them and changes
  nothing (exit 0 when there is nothing to do, 1 otherwise).
- For a config that names its claude.ai connectors, asks Claude Code
  which the account has first (`--dry-run` too: `claude mcp list` writes
  none of the files `apply` manages), and writes the denials with the
  rest of `settings.json`.
- `settings.json` and `CLAUDE.md` are each replaced by the expected
  content (temp file and rename); the old file is kept beside it as
  `<name>.before-apply` (one generation, overwritten next time). A
  `CLAUDE.md` that is a symlink in the profile is replaced by a regular
  file; the link's target is not touched.
- A link that exists and points elsewhere is replaced. A regular file
  or directory in a link's place is never replaced: it is reported and
  the exit status is 1.
- In `skills/`, `agents/`, `commands/` and `output-styles/`, a symlink
  that is not expected is removed (the base lost the entry, or the config
  changed). Regular files and directories there are the profile's own
  and are left alone. A `CLAUDE.md` the config does not give is removed,
  kept as `CLAUDE.md.before-apply`.
- Missing MCP servers are added; ones that differ are removed and added
  again; extra ones in the profile are left and reported by `doctor`
  only as a note, unless the config is exact (then they are removed:
  see [Exact configs](#exact-configs)).
- Missing plugins are installed. Plugins installed but not enabled are
  left alone, unless the config is exact (then those installed at user
  scope are uninstalled, except what an enabled plugin depends on and
  what came from the plugin directory).
- Refuses `~/.claude` (`default`), and a profile that is not logged in
  (the login it suggests has `--claudeai --email ACCOUNT` when an
  account is expected: `profiles.<name>.account`, else the config's).
  With no recorded config and no `--config`, a usage error.
- A profile with no config recorded (what a `new` that stopped after
  its login leaves) is finished only in the right account: logged in to
  another than `profiles.<name>.account`, else the config's `account`
  (compared without case), it is refused, exit 1, `--dry-run` too, with
  nothing changed or recorded and the commands that put it right (log
  out, log in with `--email`, `apply` again). On a match the config is
  recorded with `RecordNewProfile`, as `new` records it: the config's
  account too, unless the file already gives the profile one. A profile
  whose config is recorded is not compared here (`doctor` and every
  launch compare it with `profiles.<name>.account`).
- A profile with running sessions is not refused (Claude Code reads
  `settings.json` as it changes).
- A `settings.json` that is a link, or that is not a JSON object, is a
  difference for `doctor` and is replaced by `apply` like one that
  differs.
- After Claude Code's commands have run, the files are compared once
  more and put right if a command wrote anything the config does not
  expect. That second pass keeps no file: `.before-apply` stays what
  was there before the run.
- **Nothing through a link.** A directory of the profile that is a link
  (to the base's `skills/`, say) is not the profile's own: no link is
  made, replaced or removed through it, stale links are not looked for
  in it, and `apply` exits 1 naming it. One link may not be inside
  another (config validation, and again when a base's entries meet the
  config's `links`). Found by review: without this, `apply` rewrote and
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
- No `settings.json` and an empty one are the same: a config that gives
  nothing writes none.
- A config made from the profile it is applied to is a usage error.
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

For each profile with a recorded config, one check `profile NAME config
(CONFIG)`, with one indented line per difference:

- `settings.json`: the expected content (computed now, from the base as
  it is now) against the profile's, compared as JSON values, key order
  ignored, reported per differing top-level key (per entry inside
  `enabledPlugins`).
- `CLAUDE.md`: missing, extra, a symlink, or different content.
- links: missing, pointing elsewhere, or dangling; and a symlink in
  `skills/`, `agents/`, `commands/` or `output-styles/` that is not
  expected.
- plugins: enabled in the expected settings and not installed, except
  a `@synced` one. One whose marketplace `apply` cannot add
  (`KindPluginUnreachable`) says why and what mends it, and the check's
  first line does not send the reader to `apply` for it: `1 difference,
  which apply cannot mend: see below`, or, beside differences `apply`
  can mend, `…, which cannot mend 1 of them: see below`.
- MCP servers: missing or different. Extra servers are a `note`; for an
  exact config they fail, and so does a plugin installed at user scope
  that the config does not switch on (see [Exact configs](#exact-configs)).
- the first run not marked as done, where `~/.claude.json` has it done, and a
  trusted folder not recorded (see [First run and folder
  trust](#first-run-and-folder-trust)).
- claude.ai connectors, for a config that names them: one the account
  has that the config does not allow and the profile does not deny; one
  the config allows that the account lacks is a `note` (see [claude.ai
  connectors and synced plugins](#claudeai-connectors-and-synced-plugins)).
- the config's base no longer exists, or the config is made from the
  profile itself. (A recorded config that `config.json` no longer defines
  is a config error: the file does not load.)

**The diff is shown when it is short** (asked for by the owner, 7
December 2026). For a settings key the two values are pretty-printed as
JSON, for `CLAUDE.md` the two files are taken as they are, and each
pair is compared line by line into a unified diff (`-` the profile's,
`+` what the config expects, 3 lines of context). A diff of at most 20
lines is printed under the difference, indented, every line through
`term.Printable`. A longer one is replaced by one line with its counts
(`12 lines removed, 30 lines added`). `apply --dry-run` always prints every
diff whole. The line diff is written here (longest common subsequence;
the inputs are small): no dependency is added.

`--configs=fail` (the default) makes any difference a failed check, so
`doctor` exits 1. `warn` prints the same lines as `warn` and does not
fail. `skip` leaves the checks out. `doctor` took no arguments before;
any other argument stays a usage error.

Because settings are compared whole against the live base, an ordinary
`/model` in either the base or the profile fails `doctor` until `apply`
is run or the difference is written into the config's `settings`. The
owner chose this (7 December 2026).

### `inventory`

`claude-profile inventory [--json] [PROFILE...]` (issue #86, asked for
by the owner, 9 December 2026: "the full view" of what each profile has,
against its config). `doctor` prints only what differs and `show` compares
nothing; this is every plugin, MCP server, claude.ai connector and skill
of every profile (or of those named, in that order), each with how it
stands against the profile's config.

- **The governing rule: a cell is `✗` exactly when `doctor` reports that
  thing as a difference** (`configs.Diff`, `Difference.Mismatch`), and
  `+` only for what `doctor` notes without failing (an extra MCP server
  under a config that is not exact; a plugin-directory plugin under an
  exact one). The verdicts are taken from `configs.Diff`'s differences,
  each matched to its row (an `enabledPlugins` entry or an install to its
  plugin, an MCP server or connector by name, a link in `skills/` to the
  skills under it), never worked out again, so the two cannot drift. A
  test runs both on the same profiles and compares, by name, the
  differences behind each `✗` and the other differences with `doctor`'s
  lines. The exception is connectors only Claude Code reports (`doctor`
  asks `claude mcp list`). One difference can stand behind several `✗`
  (a link over a group of skills), so the totals can be more than
  `doctor`'s count.
- **Connectors carry their own deny list.** A connector the profile's
  `deniedMcpServers` and its config's (after `ForProfile`) deny
  differently, compared without case, is `✗` `differs` on its own row
  (one only the config denies is a row with state `absent`), and those
  rows take `doctor`'s `settings.json deniedMcpServers` difference; it
  stays under Settings and files only when entries that are no
  connector's differ too. `disableClaudeAiConnectors` stays there.
- **Empty rows are left out** of the table (a plugin off and not
  installed in every column shown), and so is a heading left with none;
  the JSON lists them.
- **Settings and files.** Every difference `doctor` reports that no row
  takes (a `settings.json` key, `CLAUDE.md`, a link outside `skills/` or
  to a hidden entry of it, `settings.json` being a link) is a row of a
  fourth group, by `Difference.Name`, with `missing`, `differs` or
  `extra`; in JSON, `other_differences: [{"kind", "name", "what"}]`.
- **What `doctor` finds nothing wrong with:** `✓` when it is there and
  on (a skill directory of the profile's own included, with `config`
  `extra`: `doctor` counts only links); `-` for a plugin installed and
  off, or a connector denied or off; `!` for a plugin on and not
  installed where `doctor` does not count it (no config, or a synced
  plugin); empty for a plugin off and not installed.
- **It reads files only.** It runs no `claude` and changes nothing. The
  config is resolved as `doctor` does, then `ForProfile` with no
  connectors reported (as `doctor` does for a profile with no config):
  the connectors known are those Claude Code recorded and those denied.
  `doctor` asks `claude mcp list` too, so a connector the account gained
  since Claude Code last ran in the profile can fail `doctor` before it
  is a row here. A config that cannot be resolved, is made from the
  profile itself, or belongs to Claude Desktop's profile, leaves the
  profile unchecked, with a note.
- **Rows.** Groups in order: plugins, one subgroup per marketplace; MCP
  servers, the user-scope ones then claude.ai connectors (one row
  whatever the case of the name, the first spelling shown); skills, the
  entries of the profile's own `skills/` then those under
  `skills/synced/` (one row per skill name, whichever account synced
  it); Settings and files. A plugin's skills are no rows (`--json` gives
  them); nor are the skills under a hidden entry of `skills/` (`.trash`).
  A plugin's version and path are those of its user-scope install when
  it has one.
- **Header and footer.** Two header lines: the profile, then the config
  (`—` for none, `NAME (unchecked)` when it cannot be checked). Under the
  rows, the totals of each mark per profile, then a legend line. Each
  column is as wide as its widest cell or header; when the table is wider
  than the terminal (`COLUMNS`, else the terminal's size; unknown means
  no limit), the headers are cut with `…`, never wrapped, never the cells.
  Marks are coloured (green, red, yellow) only where `colourOn` says
  (stdout a terminal, `NO_COLOR` unset, `TERM` not `dumb`); every text
  from a profile's files goes through `term.Printable`.
- **JSON** is `{"profiles": [...]}`, each `{"profile", "account",
  "config", "plugins", "mcp_servers", "connectors", "skills",
  "other_differences", "notes"}`, and each entry's `config` one of
  `match`, `missing`, `differs`, `extra`, `unchecked`; the README's "For
  other tools" lists every key.
- **Exit 0** whatever differs; an unknown profile is a usage error (2).

### The picker

"+ new profile" asks for the name as today, then shows a chooser of
configs: `default` first, `clean`, then `config.json`'s in
name order, each with a one-line description (`from`, what it
changes, and `exact` for an exact config). The cursor starts on the config named after the profile, and
on `default` when there is none. Enter creates; Esc goes back to the name. With only the two
built-in configs the chooser is still shown. The chooser's rows have a
fixed width and scroll like the Chrome chooser. `ActNewProfile` carries
the config's name; the work itself is `new`'s code, run after the picker
has left the terminal, as the login is today. When a plugin or MCP step
failed, the failures and the `apply` command that retries them are
printed and no session is started (a launch would wipe them off the
screen); with no failures the session starts as today. The shared code
therefore reports "created, with failures" apart from "not created".

The profile's detail pane shows its config's name beside its settings
line; `show --json` gains `"config"` (always present, `""` when none).

## Compatibility

`configs` (in this meaning), `configs.<name>.account`,
`configs.<name>.claude_ai`, `configs.<name>.trusted_folders` and
`profiles.<name>.config` are keys an older binary does not know: it
rejects a `config.json` that holds any of them, and `new` always writes
the last. Both binaries come from one package, so they move together; a
machine sharing a `config.json` with an older install does not. In the
other direction, this binary rejects a file with `setups`,
`profiles.<name>.setup` or a launch preset's keys under `configs`, as
unknown keys with the ordinary message: nothing is converted. The
README's "Upgrading: launch presets and setups" says what to write
instead.

`list --json` lists the configs under `configs`, each `{"name",
"from"}`, the two built in first; `list` prints the same after the
profiles.

## Approaches considered

- **A config points at a directory to copy from.** Simple, but each
  small variation needs a whole directory, and there is nothing in the
  config for `doctor` to explain a difference with.
- **A config is written out whole in `config.json`.** Everything in one
  file, but the owner's own settings would be duplicated there and go
  stale against `~/.claude`.
- **A base plus changes (chosen).** The owner's settings stay where they
  are, a variation is a few lines, and the same description drives
  `new`, `apply` and `doctor`. The owner's requirement that `doctor`
  compare a profile with the config decided it.

Running dot-claude's `install.py` against the new profile was also
considered and dropped: it would tie this tool to one person's
repository.

## Where the code goes

- `internal/config`: `Template` (one config; the type is not called
  `Config`, so that it is not taken for the file, which is `File`),
  `File.Configs`, `Profile.Config`, validation (names, the reserved
  `default` and `clean`, `from` present, `account` an address), and
  `SetProfileConfig` and `RecordNewProfile` in `edit.go`.
- `internal/configs`: `Resolve(cfg, home, lookup, name)` gives the
  expected state (settings as a JSON object, links, MCP servers, plugins
  with their marketplaces' sources); `Diff(expected, dir)` gives the
  differences; `ExtraPlugins` the plugins an exact config does not give,
  and `KeepMCP` keeps the definitions of the servers `apply` removes; `ApplyFiles` writes the files and links, `ApplyGlobal`
  the first run and trust in `.claude.json`; `Unified` is the
  line diff. No program is run here.
- `internal/cli/configs.go`: `apply`, the steps `new` shares with it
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
`home/CLAUDE.md`, and no links. That is the same thing a session in
`~/.claude` itself gets today, so the rule above is right, but new profiles
here get the intended instructions only after `install.py --apply` has
migrated `~/.claude` (and then `apply`, since `doctor` will fail them).

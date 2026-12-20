# Config layers: claude-profile owns every setting it is told about

Status: design, not built (20 December 2026). Changes how configs are
stored and resolved, so it replaces the storage and the merging described
in `2026-12-07-profile-configs-design.md`; what that document says about
`new`, plugins, links, `CLAUDE.md`, exact configs and claude.ai connectors
stays, except where this one says otherwise.

## Why

Claude Code's configuration on the five hosts is written by four things:
`dot-claude` (a `settings.json` that `~/.claude/settings.json` links to),
rcfiles' `setup.sh` (which writes MCP servers into every profile's
`.claude.json` itself), rcfiles' `claude-profile-config.py` (which
generates `config.json`), and sessions (`/model`, `/autocompact` and the
like rewrite a profile's `settings.json`).

That has three costs, all seen in December 2026:

- `doctor` cannot check what claude-profile does not own. Two profiles on
  desktop.buddy lack the shared `playwright-stealth` MCP server and
  nothing reports it; twelve sessions on big-storage started private
  Playwright servers after a profile's settings were rewritten.
- `apply` replaces `settings.json` whole. A profile that was changed on
  purpose (evampire's 1M auto-compact window, tcad's `enforce-profile`
  hook) loses the change, so `apply` is not run and `doctor` failures
  are left standing.
- Every config starts from whatever `~/.claude` holds at that moment, and
  `~/.claude` is a live profile: a `/model` typed there changed the base
  on desktop.buddy to `sonnet` for every profile built on it.

## Goals

- A setting is managed if, and only if, the claude-profile configuration
  names it. Anything else in a profile is left alone by `doctor` and by
  `apply`.
- A config can name any key of `settings.json`, any `env` value, and the
  keys of `.claude.json` that are configuration (the user-scope MCP
  servers among them).
- Configuration is layered, and a later layer overrides or extends an
  earlier one by a rule that fits what the key means.
- `doctor` reports every managed key of every profile that differs from
  the configuration, and says which layer the expected value comes from.
- `apply` sets the managed keys back and changes nothing else.
- One command imports a key's current value from a profile into the
  configuration.
- `~/.claude` is a profile like any other: checked, applied to, and a
  place to import from. It is nobody's base.
- rcfiles installs the configuration as files; `setup.sh` no longer
  writes into any profile.

## Non-goals

- Project and local scope: a repository's `.claude/settings.json`,
  `.claude/settings.local.json`, `.mcp.json`. Not read, not written.
- Managed (policy) settings in `/etc/claude-code`.
- Credentials, history, sessions, caches, and every key of
  `.claude.json` that is state (see "What of `.claude.json`").
- Sharing the episodic-memory MCP server between sessions.
- Compatibility with the single `config.json` of today. There is one
  user and five hosts: the old form is converted once, then not read.

## Anti-goals

These make the work a failure even if the rest is right:

- `apply` or `doctor` changing, removing or reformatting a key the
  configuration does not name.
- A write to `.claude.json` that loses what a running session wrote at
  the same moment (the locked, key-by-key writer of `global.go` exists
  for this; no whole-file write is ever made).
- A value under `env`, or an MCP server's definition, printed by any
  command: either can hold a token. They are named, never shown.
- A setting that differs between profiles for no recorded reason. Every
  intentional difference ends up in a layer.

## Constraints

- Claude Code rewrites `settings.json` and `.claude.json` while sessions
  run. A write is atomic and is skipped, with a message, if the file
  changed under it (as `replaceIf` and `writeGlobal` do today).
- User-scope MCP servers are added and removed through Claude Code's own
  commands (`claude mcp add-json`, `claude mcp remove`), as today.
- A setting takes effect in a session only when Claude Code reads it,
  which for most keys is at start. `apply` does not restart sessions.
- Committed tiers are public in rcfiles: no secret may be needed there.
  Anything with a token belongs in the local tier.

## Approaches

Three were considered.

**A. Extend the one `config.json`.** A config's `from` may name another
config; configs gain `global` and `mcp_servers` sections; each profile
gets an override section. Smallest change, but everything for a host
stays in one generated file, so "what differs on this host" and "what
is only on this machine" cannot be told apart, and a generator script
is still needed.

**B. Separate layer files, a profile lists its layers.** Maps onto git
and makes a host layer natural, but an arbitrary list per profile is
more than is needed and more for `doctor` to explain.

**C. Flat configs, merging done in rcfiles.** Dropped: `doctor` could
not say where a value came from, and an import would have nowhere to
write.

**Chosen (the owner's, between A and B):** three fixed tiers, as with
`~/.ssh/config` and `~/.ssh/config_extra`: a **common** tier and a
**host** tier that rcfiles installs, and a **local** tier that is never
committed. Inside a tier, A's model: configs that chain through `from`,
and a per-profile override. `config.json` does not hold settings: it
refers to files that look like the ones Claude Code itself uses, and the
work is merging those files and comparing the result with the files a
profile really has (the owner's).

## Design

### Where configuration lives

```
~/.config/claude-profile/
  common/                -> rcfiles (the same on every host)
  host/                  -> rcfiles, this host's directory
  local/                 a real directory, never committed
```

Each tier has the same shape, and every part is optional:

```
<tier>/
  config.json                      claude-profile's own keys, and the references
  configs/<config>/settings.json   looks like a Claude Code settings.json
  configs/<config>/claude.json     looks like a .claude.json (managed keys only)
  configs/<config>/CLAUDE.md
  profiles/<profile>/settings.json that profile's own overrides
  profiles/<profile>/claude.json
```

A config's entry in a tier's `config.json` refers to its files by path,
relative to that tier's directory:

```json
"configs": {
  "base": {
    "from": "clean",
    "settings": "configs/base/settings.json",
    "global": "configs/base/claude.json",
    "claude_md": "configs/base/CLAUDE.md"
  }
},
"profiles": {
  "evampire": {
    "config": "wafer-space",
    "settings": "profiles/evampire/settings.json"
  }
}
```

`settings`, `global` and `claude_md` are each a path or absent; an
object where a path is expected (today's inline `settings`) is an error
that names `config convert`. A path that does not exist is a `doctor`
failure. The directory names above are where `import` and
`config convert` put new files, not something the reader assumes: a file
that no `config.json` refers to is not a layer. [Author's call: explicit
paths, not directories found by name, from "the config references
files".]

`config.json` keeps what is claude-profile's own and has no Claude Code
counterpart: `accounts`, `session_limits`, `display`, `chromes`,
`tmp_dir`, `link_dir`, `claude_path`, `ignore_profiles`,
`extra_profiles`, `profiles.<name>` (`account`, `config`,
`slice_limits`, `session_limits`, `chromes`) and `configs.<name>`
(`from`, `account`, `exact`, `claude_ai`, `trusted_folders`, `plugins`,
`links`), plus the three file references above on a config and on a
profile.

The three `config.json` files are merged common, then host, then local,
by the same kind of rule as settings: maps (`profiles`, `configs`,
`chromes`) by entry and then by key, lists that are sets (`accounts`,
`ignore_profiles`, a profile's `chromes`) by union, everything else
replaced.

Commands that record something (`new` and `apply` recording a profile's
config, `colour`, `chrome`, the picker) write to `local/config.json`
only. Nothing writes to `common` or `host` except `import` when told to
(below): they are rcfiles' files.

### Layers and their order

A config names its base with `from`: another config, or `clean` (nothing
but what its own layers give). `from` no longer accepts a profile's name
or a directory, and the built-in `default` config is removed: no live
profile is ever a base. A chain ends at a config with `from: "clean"`;
a cycle is an error naming the configs in it.

For profile P whose config C has the chain `base` -> ... -> `C`, the
layers are merged in this order, later over earlier:

1. common: `configs/base`, ..., `configs/C`, then `profiles/P`
2. host: the same
3. local: the same

So a host always wins over common, and local over both, whatever the
depth in the chain ("the host config overrides or extends any setting in
the common one"). A config or profile that a tier's `config.json` gives
no file for contributes nothing there.

A profile with no config recorded is unmanaged, as now: `doctor` notes
it and compares nothing.

### What a base used to give, and what a config inherits

[Author's calls, from the builder check.] With no live base, everything
a base gave is declared in a layer:

- **`CLAUDE.md`**: the `claude_md` file of the last layer that names
  one, in the layer order above; a profile's entry may name one too. No
  layer names one: the profile's `CLAUDE.md` is unmanaged and left as it
  is.
- **Links** for `skills/`, `agents/`, `commands/`, `output-styles/`: the
  `links` of `config.json`, nothing implied. A link the configuration no
  longer gives is left where it is (see "No memory of earlier applies").
- **Marketplace sources**: `extraKnownMarketplaces` in a layer's
  `settings.json`, the only source there is now.

`config convert` snapshots all three from `~/.claude` into the new
`base` config: its `CLAUDE.md` (as a `links` entry when it is a link,
else a copy), one `links` entry per entry of the four directories, and
the sources of `plugins/known_marketplaces.json` as
`extraKnownMarketplaces`.

A config's own keys in `config.json` follow the `from` chain and the
tiers by the same rules: `plugins` and `trusted_folders` are sets,
`links` is by entry (`null` drops one), `exact` and `claude_ai` are
replaced by the later layer that names them. `account` is not
inherited: it is what `new` logs in with for that one config.

**`new` with no config named** uses, in order: the config named after
the profile, the one named after its account, then `default_config`, a
new top-level key of `config.json` (the common tier sets it to `base`).
None of them: an error listing the configs. `clean` stays built in.

### What "managed" means

The result of the merge is a set of key paths with values. Those keys
are managed; no other key is. A key is managed down to the depth the
configuration names it: with the merge rules below, naming
`env.FOO` manages that one variable and leaves the profile's other
variables alone, while naming `model` manages the whole value.

A layer removes a key that an earlier layer gave, making it unmanaged
again, with JSON `null` as its value in that position (as `settings`
does today). To manage a key as *absent* from the profile, see "Left to
the builder".

### No memory of earlier applies

`doctor` and `apply` work from two things only: the merged layer files
and the profile's files as they are now. claude-profile keeps no record
of what it set before. So when the configuration stops naming a key,
that key becomes unmanaged and keeps its last value: `apply` does not
take out what an earlier `apply` put in, and `doctor` is silent about
it. To get rid of such a leftover across the fleet, a layer declares it
absent ("Left to the builder") or it is removed by hand. [Author's
call, following from the owner's "merge, then compare against the
actual files in use" and "any key not in the configuration is
unmanaged".]

### Merge rules

One table in the code, keyed by key path, chosen by what the key means.
Anything not in the table is **replace**: the later layer's value is the
whole value.

| Rule | Meaning | Keys |
|---|---|---|
| replace | Later value is the whole value | Scalars and anything not listed: `model`, `outputStyle`, `effortLevel`, `autoCompactEnabled`, `idleCompaction`, `cleanupPeriodDays`, `permissions.defaultMode`, `statusLine` (one object: a status line is one thing), an MCP server's definition, each plugin's on/off value |
| by entry | A map from a name to a thing: merged name by name; a later layer replaces, adds or (with `null`) drops one entry | `env`, `enabledPlugins`, `extraKnownMarketplaces`, `mcpServers` (in `claude.json`), `modelSettings` (by model, then by setting within the model), `sandbox` and `permissions` (by their own keys, each then by its own rule) |
| set | A list where order carries no meaning and a repeat is noise: union, first occurrence keeps its place | `permissions.allow`, `permissions.deny`, `permissions.ask`, `permissions.additionalDirectories`, `deniedMcpServers`, `allowedMcpServers`, `enabledMcpjsonServers`, `disabledMcpjsonServers` |
| hooks | By event name; within an event the matcher groups are a set (two groups are the same when equal as JSON) | `hooks` |

A set, and the groups of a hook event, are managed as "contains at
least": `doctor` fails when the profile lacks a member the configuration
gives, and `apply` adds it; members the profile has beyond that are
unmanaged. (This is what lets a session's own "always allow" answers
live beside the managed permissions.) Taking a member out that an
earlier layer gave is in "Left to the builder".

The rule for a key is fixed in the table, not written in the layer
files: a layer file stays a plain `settings.json`.

`deniedMcpServers` has two kinds of entry. The claude.ai connector
entries stay exactly owned by the connector logic (`claudeai.go`), which
adds and takes them out as now; the set rule covers the other entries.

`import --drift` copies values, so it handles "the profile has a
different value" and "the profile has a member or key the configuration
does not". For "the profile lacks something the configuration gives" it
imports nothing and says so, naming `apply` as the way to put it back.

### What of `.claude.json`

`claude.json` in a layer names top-level keys of the profile's
`.claude.json`. Allowed:

- `mcpServers`: the user-scope servers, by entry. Applied with
  `claude mcp add-json` and `claude mcp remove`; a server that differs
  is removed and added again, as today. With this, the servers are
  declared in a layer and no longer copied from a base's
  `.claude.json`.
- Any other top-level key whose value is a string, number or boolean
  (`theme`, `editorMode`, `autoUpdates`, `remoteDialogSeen`, ...), by
  replace, written by the locked key-by-key writer.

Refused, with an error naming the key, wherever they are written:
`projects` (trusted folders stay `trusted_folders` in `config.json`,
since a path needs resolving), `oauthAccount`, `userID`, and anything
that is an object or list other than `mcpServers`. The first-run marks
stay as they are (derived, not declared).

### Commands

- **`doctor`**: for each profile with a config, one failure per managed
  key that differs, as now, plus where the expected value comes from
  (`host configs/base`). Values under `env` and MCP definitions are named
  and not shown. A layer file that does not parse, an unknown config in
  `from`, a cycle, or a refused `claude.json` key is a failure of its
  own.
- **`apply [--dry-run] PROFILE`**: reads the profile's `settings.json`,
  sets the managed keys to their expected values, writes it back with
  every other key as it was (same key order where it can), keeping the
  old file as `settings.json.before-apply`. Then the `.claude.json`
  keys, MCP servers, links, plugins, `CLAUDE.md` and trusted folders as
  today. `~/.claude` is no longer refused.
- **`import PROFILE KEY... [--tier local|host|common] [--config NAME]`**:
  copies the profile's current value of each KEY into a layer: by
  default the profile's own override in the local tier; with `--config`
  into that config's layer; with `--tier` into another tier. KEY is a
  path with the file it is in: `settings:model`,
  `settings:modelSettings.claude-opus-5-5.autoCompactWindow`,
  `settings:env.CLAUDE_CODE_IDLE_COMPACT_MIN_TOKENS`,
  `global:mcpServers.playwright`. `import --drift PROFILE` imports every
  key `doctor` reports as different for that profile. It prints the file
  it wrote and the keys, never a value under `env` or an MCP definition.
  Writing to `common` or `host` writes through the link into the rcfiles
  checkout; committing there is the owner's step.
- **`show --expected PROFILE`**: the merged managed settings as one
  `settings.json`-shaped document (and `--expected-global` for the
  other), with `env` values and MCP definitions replaced by a
  placeholder. This is the answer to "what does claude-profile want
  this profile to have".
- **`config convert`**: reads today's `~/.config/claude-profile/config.json`
  and writes the tiered form: every config's `settings` becomes a
  `configs/<name>/settings.json` with a reference to it, all into
  `local/`, to be moved into rcfiles by hand. A config with `from: "default"` is given a new
  config `base` as its base, made from what `~/.claude` has at that
  moment (its `settings.json` and its user-scope MCP servers), which is
  the one time a live profile is read as a source. The old file is
  renamed, not removed.

### rcfiles and dot-claude

- rcfiles gains `claude-profile/common/` and
  `claude-profile/hosts/<hostname>/`, and `setup.sh` links them to
  `~/.config/claude-profile/common` and `host`. `hostname` is
  `hostname -f` without `.mithis.com`.
- The shared Playwright servers (`http://127.0.0.1:26271/mcp`,
  `:26272/mcp`) are declared once, in
  `common/configs/base/claude.json`. A host without the headed server
  (big-storage has no display) declares `playwright-stealth` absent in
  its host tier, so profiles that already have it lose it.
- `setup.sh` loses `claude_mcp_http`, `claude_plugin_disable`,
  `claude_config_dirs` and `claude_in`; `claude-profile-config.py` is
  removed. After installing, `setup.sh` runs `claude-profile doctor`
  and prints its failures; it does not run `apply`.
- dot-claude stops linking `~/.claude/settings.json` to its checkout:
  `~/.claude` gets a real file, managed like every profile's. Its
  `settings.json` content becomes `common/configs/base/settings.json`
  in rcfiles (or stays in dot-claude and is linked from there: the
  builder's choice, one place only).

### Order of work

Three stages, each usable on its own:

1. **go-claude-profile**: tiers, chains, merge rules, managed-keys-only
   `doctor` and `apply`, `claude.json` layers, `import`,
   `show --expected`, `config convert`; a release.
2. **rcfiles and dot-claude**: the tier directories, the `setup.sh`
   changes, the declared MCP servers.
3. **The fleet** (x1c-work, big-storage, ten64.welland, desktop.buddy,
   the Amazon instance): upgrade, convert, give every profile a config
   (those without one today: desktop.buddy `fpgas-online`,
   `wafer-space`, `me-mith-ro`; Amazon `tcad`, `ws180g`; ten64.welland
   `usage-*`), `import --drift` for what was set on purpose (1M
   windows, tcad's hook, each profile's model), `apply` the rest, until
   `doctor` is clean on all five.

## Left to the builder

- How a layer says "this key must be absent" and "take this member out
  of a set an earlier layer gave", given that layer files must stay
  plain `settings.json`. A small `remove` list in the tier's
  `config.json` beside the config or profile entry is the suggestion.
  This is needed, not optional: with no record of earlier applies it is
  the only way to clear a leftover on every host.
- The exact text of `doctor`'s lines and of `import`'s output.
- Whether `settings.json` key order is preserved exactly or
  re-serialised with managed keys in place.
- Go package layout, and how much of `internal/configs` is reshaped
  rather than added to.
- Whether `exact` extends to settings (fail on any key the
  configuration does not name). Not asked for; leave it as it is unless
  it falls out for free.
- Where the base `settings.json` content lives (rcfiles or dot-claude).

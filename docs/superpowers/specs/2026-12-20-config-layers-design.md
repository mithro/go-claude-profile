# Config layers: claude-profile owns every setting it is told about

Status: stage 1 built (go-claude-profile); stages 2 and 3 not started.
Changes how configs are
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
- Configuration is layered (a profile lists its files in order), and a
  later layer overrides or extends an earlier one by a rule that fits what the key means.
- `doctor` reports every managed key of every profile that differs from
  the configuration, and says which layer the expected value comes from.
- `apply` sets the managed keys back and changes nothing else.
- One command imports a key's current value from a profile into the
  configuration.
- `~/.claude` stays reserved for Claude Desktop (the owner's): it is
  unmanaged, never checked and never changed. It is nobody's base. Its
  values can be read by `import`.
- The Remote Control profile `rc` stays a profile with a config of its
  own (the owner's: "specially managed and configured"): its default
  list is `configs/rc/...`, so it gets nothing from `base` unless its
  list or a link says so.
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
  user and five hosts: they are changed over by hand (the owner's), and
  the old file is not read by anything.

## Anti-goals

These make the work a failure even if the rest is right:

- `apply` or `doctor` changing, removing or reformatting a key the
  configuration does not name.
- A write to `.claude.json` that loses what a running session wrote at
  the same moment (the locked, key-by-key writer of `global.go` exists
  for this; no whole-file write is ever made).
- A value under `env`, the value of a `.claude.json` key the files can
  name, or an MCP server's definition, printed by any command: each can hold a token.
  They are named, never shown.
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
- Committed files are public in rcfiles: no secret may be needed there.
  Anything with a token belongs in a `.local.json` file.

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

**Chosen (the owner's, B made plain):** a profile's entry lists the
settings files to load, in order. The files look like the ones Claude
Code itself uses; claude-profile merges them and compares the result
with the files the profile really has. Some of the listed files are
links into rcfiles (shared, or for this host), some are real files that
are never committed, as with `~/.ssh/config` and `~/.ssh/config_extra`.
There are no fixed tiers and no `from` chain: the list is the whole
story, so a profile can leave the usual base out or load another
profile's files.

## Design

### Where configuration lives

Everything is under `~/.config/claude-profile/`:

```
config.base.json     -> rcfiles, the same on every host
config.host.json     -> rcfiles, this host's file
config.local.json    a real file, never committed
configs/<config>/settings.base.json   -> rcfiles
configs/<config>/settings.host.json   -> rcfiles, this host's
configs/<config>/settings.local.json  real file
configs/<config>/claude.base.json     (and .host, .local) .claude.json keys
configs/<config>/CLAUDE.md
profiles/<profile>/settings.base.json (and .host, .local)
profiles/<profile>/claude.base.json   (and .host, .local)
```

The names are a convention that rcfiles and `import` follow.
claude-profile reads only the files a list names.

### The lists (the owner's)

A profile's entry says which files to load, in order:

```json
"profiles": {
  "evampire": {
    "settings_files": [
      "configs/base/settings.base.json",
      "configs/base/settings.host.json",
      "configs/base/settings.local.json",
      "profiles/evampire/settings.base.json",
      "profiles/evampire/settings.host.json",
      "profiles/evampire/settings.local.json"
    ]
  }
}
```

- Each file is a plain Claude Code `settings.json` holding only the keys
  to manage. They are merged in list order, a later file over an
  earlier one, by the merge rules below. Each file is one layer.
- A path is relative to `~/.config/claude-profile/`; `~` and absolute
  paths are allowed.
- A listed file that does not exist is skipped: most of the time the
  `.host` and `.local` files are not there. A listed file that is a
  symbolic link to nothing is an error (a `doctor` failure, and `apply`
  refuses the profile), as is one that does not parse.
- Nothing is loaded that the list does not name. A profile that should
  not have the usual base leaves those lines out; one that should match
  another profile lists that profile's files.

[Author's calls from here to the end of this section.]

`global_files` is the same kind of list for the managed keys of
`.claude.json` (the user-scope MCP servers among them), with files named
`claude.base.json`, `claude.host.json`, `claude.local.json`.

`claude_md` names one file, not a list: `CLAUDE.md` is not merged.

**The default list is built in (the owner's).** A profile whose entry
has no `settings_files` gets these six, with its own name and its
config's name (`base` when it records none) filled in:

```
configs/<config>/settings.base.json
configs/<config>/settings.host.json
configs/<config>/settings.local.json
profiles/<profile>/settings.base.json
profiles/<profile>/settings.host.json
profiles/<profile>/settings.local.json
```

`global_files` defaults the same way with `claude.*.json`, and
`claude_md` to `configs/<config>/CLAUDE.md`. Nothing in `config.*.json`
spells the default out, and a config carries no list. The built-in
default is the only place a name is filled in (the owner's): a list
written in `config.*.json` holds the actual paths, with no placeholder.
A list on the
profile's entry replaces the default whole. Sharing between configs or
profiles is done by listing, or by linking, the same file. [Author's
call: the default uses the profile's config name and not always `base`.]

**`from` is removed**, and with it the built-in `default` config: no
live profile is ever a base. A config's other keys (`account`, `exact`,
`claude_ai`, `trusted_folders`, `plugins`, `links`) are its own and are
not inherited from another config.

**`config.json` is split the same way**: `config.base.json`,
`config.host.json`, `config.local.json`, merged in that order (maps such
as `profiles`, `configs` and `chromes` by entry and then by key; lists
that are sets, such as `accounts`, `ignore_profiles`, `plugins` and
`trusted_folders`, by union; `settings_files` and `global_files`
replaced whole, since their order matters; everything else replaced).
Missing is fine, a broken link is an error. It keeps claude-profile's
own keys: `accounts`, `session_limits`, `display`, `chromes`, `tmp_dir`,
`link_dir`, `claude_path`, `ignore_profiles`, `extra_profiles`,
`default_config`, `profiles.<name>` and `configs.<name>`. Commands that
record something (`new`, `apply` recording a profile's config, `colour`,
`chrome`, the picker) write to `config.local.json` only.

A profile for which none of the listed files exists has nothing
managed: `doctor` notes it and compares nothing.

### What a base used to give

[Author's calls, from the builder check.] With no live base, everything
a base gave is declared:

- **`CLAUDE.md`**: the `claude_md` file. None named: the profile's
  `CLAUDE.md` is unmanaged and left as it is.
- **Links** for `skills/`, `agents/`, `commands/`, `output-styles/`: the
  `links` of the config, nothing implied. A link the configuration no
  longer gives is left where it is (see "No memory of earlier applies").
- **Marketplace sources**: `extraKnownMarketplaces` in a settings file,
  the only source there is now.
- **MCP servers**: `mcpServers` in a `global_files` file.

**`new` with no config named** uses, in order: the config named after
the profile, the one named after its account, then `default_config`
(`config.base.json` sets it to `base`). None of them: an error listing
the configs. `clean` stays built in: no lists, nothing managed.

### What "managed" means

The result of the merge is a set of key paths with values. Those keys
are managed; no other key is. A key is managed down to the depth the
configuration names it: with the merge rules below, naming
`env.FOO` manages that one variable and leaves the profile's other
variables alone, while naming `model` manages the whole value.

**`null` means "must be absent" (the owner's).** A key whose merged
value is JSON `null` is managed as not existing in the profile: `doctor`
fails when the profile has it, and `apply` deletes it. So for any key
the configuration can say one of three things:

| The merged files say | `doctor` | `apply` |
|---|---|---|
| a value | fails if missing or different | sets it |
| nothing | ignores the key | leaves it |
| `null` | fails if present | removes it |

`null` works at any depth a key can be named: `"model": null`,
`"env": {"FOO": null}`, `"mcpServers": {"playwright-stealth": null}`. A
later file may give a value again over an earlier `null`, and the other
way round. There is no way for a later file to make a key *unmanaged*
that an earlier file names: override the value, or leave that file out
of the profile's list. (`null` no longer means "drop this key from the
config", as it does in today's `settings`.)

### No memory of earlier applies

`doctor` and `apply` work from two things only: the merged layer files
and the profile's files as they are now. claude-profile keeps no record
of what it set before. So when the configuration stops naming a key,
that key becomes unmanaged and keeps its last value: `apply` does not
take out what an earlier `apply` put in, and `doctor` is silent about
it. To get rid of such a leftover across the fleet, a file gives it as
`null`, or it is removed by hand. [Author's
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
| by entry | A map from a name to a thing: merged name by name; a later layer replaces or adds one entry, or with `null` requires it absent | `env`, `enabledPlugins`, `extraKnownMarketplaces`, `mcpServers` (in `claude.json`), `modelSettings` (by model, then by setting within the model), `sandbox` and `permissions` (by their own keys, each then by its own rule) |
| set | A list where order carries no meaning and a repeat is noise: union, first occurrence keeps its place | `permissions.allow`, `permissions.deny`, `permissions.ask`, `permissions.additionalDirectories`, `deniedMcpServers`, `allowedMcpServers`, `enabledMcpjsonServers`, `disabledMcpjsonServers` |
| hooks | By event name; within an event the matcher groups are a set (two groups are the same when equal as JSON) | `hooks` |

A set, and the groups of a hook event, are managed as "contains at
least": `doctor` fails when the profile lacks a member the configuration
gives, and `apply` adds it; members the profile has beyond that are
unmanaged. (This is what lets a session's own "always allow" answers
live beside the managed permissions.) A list has no place for `null`,
so a set cannot say "this member must be absent", and a later file
cannot take out a member an earlier one gave; nothing today needs
either. [Author's call.]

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

A `global_files` file names top-level keys of the profile's
`.claude.json`. Allowed:

- `mcpServers`: the user-scope servers, by entry. Applied with
  `claude mcp add-json` and `claude mcp remove`; a server that differs
  is removed and added again, as today. With this, the servers are
  declared in a file and no longer copied from a base's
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

- **`doctor`**: for each profile with lists, one failure per managed
  key that differs, as now, plus the file the expected value comes from
  (`configs/base/settings.host.json`). Values under `env`,
  values of `.claude.json` keys the files can name, and MCP definitions are
  named and not shown. A listed file that is a broken link, that sits under
  a directory that is a broken link, or that does not parse, an unknown
  config, or a refused `.claude.json` key is a failure of its own. So are
  two directories under `profiles/` for the two spellings of one profile's
  name, and a `settings.json` that is not one JSON object or has a
  top-level key twice while a key in it is managed: `apply` cannot mend
  those, and `doctor` says so.
- **`apply [--dry-run] PROFILE`**: reads the profile's `settings.json`,
  sets the managed keys to their expected values, writes it back with
  every other key as it was (top-level keys sorted; a value it does not
  change keeps its exact JSON text), keeping the old file as
  `settings.json.before-apply`. A `settings.json` that is not one JSON
  object, or has a top-level key twice, is not replaced: `apply` refuses
  the whole profile and writes nothing. Then the `.claude.json`
  keys, MCP servers, links, plugins, `CLAUDE.md` and trusted folders as
  today. `apply default` stays refused, and `profiles.default` may still
  record no config and no lists.
- **`import PROFILE KEY... [--file PATH]`**: copies the profile's
  current value of each KEY into one of the files in the profile's
  list: by default the last one (by convention
  `profiles/<profile>/settings.local.json`, created if missing); with
  `--file`, the listed file named. A file not in the list is refused.
  KEY is a path with the file it is in: `settings:model`,
  `settings:modelSettings.claude-opus-5-5.autoCompactWindow`,
  `settings:env.CLAUDE_CODE_IDLE_COMPACT_MIN_TOKENS`,
  `global:mcpServers.playwright`. `import --drift PROFILE` imports every
  key `doctor` reports as different for that profile. With
  `--for OTHER` the value goes into OTHER's files: that is how a value
  is taken from `~/.claude`, which has no files of its own. It prints the file
  it wrote and the keys, never a value under `env` or of a `.claude.json`
  key, nor an MCP definition.
  Writing to a file that is a link writes through it into the rcfiles
  checkout; committing there is the owner's step.
- **`show --expected PROFILE`**: the merged managed settings as one
  `settings.json`-shaped document (and `--expected-global` for the
  other), with `env` values, `.claude.json` values and MCP definitions replaced by
  a placeholder. This is the answer to "what does claude-profile want
  this profile to have".
### rcfiles and dot-claude

- rcfiles gains a `claude-profile/` tree with the same relative paths
  as `~/.config/claude-profile/` (`config.base.json`,
  `configs/base/settings.base.json`, ...), and
  `claude-profile/hosts/<hostname>/` holding that host's
  `config.host.json` and `*.host.json` files. `setup.sh` links each file
  to its place. `hostname` is `hostname -f` without `.mithis.com`. A
  file later removed from rcfiles leaves a broken link, which `doctor`
  reports.
- The shared Playwright servers (`http://127.0.0.1:26271/mcp`,
  `:26272/mcp`) are declared once, in `configs/base/claude.base.json`.
  A host without the headed server (big-storage has no display)
  gives `playwright-stealth` as `null` in its `claude.host.json`, so profiles that
  already have it lose it.
- `setup.sh` loses `claude_mcp_http`, `claude_plugin_disable`,
  `claude_config_dirs` and `claude_in`; `claude-profile-config.py` is
  removed. After installing, `setup.sh` runs `claude-profile doctor`
  and prints its failures; it does not run `apply`.
- `~/.claude` is left to dot-claude exactly as today. What the other
  profiles share becomes `configs/base/settings.base.json`, which is a
  link to dot-claude's `settings.json` or a file in rcfiles (the
  builder's choice, one place only).

### Order of work

Three stages, each usable on its own:

1. **go-claude-profile**: the file lists, merge rules, managed-keys-only
   `doctor` and `apply`, `global_files`, `import`,
   `show --expected`; a release.
2. **rcfiles and dot-claude**: the `claude-profile/` tree, the `setup.sh`
   changes, the declared MCP servers.
3. **The fleet** (x1c-work, big-storage, ten64.welland, desktop.buddy,
   the Amazon instance): upgrade, write the new files by hand, give every profile a config
   (those without one today: desktop.buddy `fpgas-online`,
   `wafer-space`, `me-mith-ro`; Amazon `tcad`, `ws180g`; ten64.welland
   `usage-*`), `import --drift` for what was set on purpose (1M
   windows, tcad's hook, each profile's model), `apply` the rest, until
   `doctor` is clean on all five.

## Left to the builder

- The exact text of `doctor`'s lines and of `import`'s output.
- Whether `settings.json` key order is preserved exactly or
  re-serialised with managed keys in place.
- Go package layout, and how much of `internal/configs` is reshaped
  rather than added to.
- Whether `exact` extends to settings (fail on any key the
  configuration does not name). Not asked for; leave it as it is unless
  it falls out for free.
- Where the base `settings.json` content lives (rcfiles or dot-claude).

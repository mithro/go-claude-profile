# claude-profile remote: looking after a Remote Control server

## Why

The always-on machines each run `claude remote-control` (Claude Code's
server mode) in a profile of its own, from a systemd user unit, so that
sessions can be started on them from claude.ai. Left to itself such a
server has two faults: it can sit running but not connected (seen after
network trouble and after a login lapsed), and it keeps the Claude Code it
was started with for as long as it runs (five days on 2.1.339 with 2.1.346
installed, when this was written). Its profile also drifts from its
config, because nothing applies the config after the day it was made.

## Goals

- A timer can ask "is the server connected, and if the network is up and
  it is not, restart it".
- A timer can bring the profile to its config, update its plugins, and
  move the server to the installed Claude Code: when nothing is using it,
  and after a day whatever is.
- Both are safe to run on a machine that is not set up yet (no login) or
  that is offline: they do nothing and exit 0.

## Not goals

- Writing or enabling the unit and the timers. rcfiles' `setup.sh` does
  that for the owner's machines; another user writes their own.
  claude-profile is told the unit with `--unit`.
- Installing Claude Code. Something else runs `claude update`.
- Asking the service whether the server is registered. That needs the
  account's token; this tool never reads a profile's login.

## Approaches

1. **Scripts in rcfiles** (Python, beside the units). Rejected: the
   knowledge they need is claude-profile's already (which version a
   process runs and which is installed, a profile's running sessions and
   their status, `apply`, `plugins update`), and would be copied.
2. **Units written by `claude-profile setup install`**, as the plugins
   timer is. Rejected for now: which machines run a server, under which
   name and in which profile, is the machine owner's choice, not a
   per-user default.
3. **Commands in claude-profile, units elsewhere** (chosen): `remote
   status`, `remote watchdog`, `remote refresh`, each given `--unit` and
   the profile.

## Design

The server is the unit's main process (`systemctl --user show
--property=ActiveState,MainPID,UnitFileState`).

**Connected** is read from `/proc`: the sockets among the server's own
file descriptors (`/proc/PID/fd`), matched by inode with
`/proc/PID/net/tcp` and `tcp6`, counting those that are established with a
peer that is not a loopback address. A connected server was seen to hold
two such connections to the API at all times; the sessions it starts hold
their own and are not counted. The port is not looked at, so a server
behind a proxy counts too. This is the kernel's view: a dead peer is
noticed only when the kernel notices.

**Its sessions** are the profile's registry entries
(`<profile>/sessions/<pid>.json`, `internal/sessions`) whose process is
below the server. **Idle** is the registry's `status: idle` and nothing
else.

**watchdog**: not logged in, or unit not enabled: nothing. Unit `inactive`
or `failed` and network up: start. Unit `active`, not connected, network
up: a strike; at `--strikes` (2) in a row, restart. Network down: nothing,
and no strike. The network is up when a TCP connection to `--probe`
(`api.anthropic.com:443`) is made.

**refresh**: `apply PROFILE` (when a config is recorded), `plugins update
PROFILE`, then: unit running and out of date (as `doctor`'s old-version
note decides it): restart when idle, or when it has been out of date for
`--force-after` (24h) since the first refresh that found this process so.

**State**: `~/.local/state/claude-profile/remote-PROFILE.json` holds the
PID and start time it is about, the strikes and `outdated_since`; a record
for another process is ignored. A lock file beside it serialises the two
commands for a profile.

**A restart ends the unit's whole control group**: sessions, and anything
a session left running. The line printed for a restart says how many
sessions were not idle.

## Left open

- Whether a lapsed login can be told from "not connected". Today both end
  in a restart every `--strikes` runs while the network is up, which does
  no harm and does not fix a lapsed login.

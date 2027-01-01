# claude-profile remote: looking after a Remote Control server

## Why

The always-on machines each run `claude remote-control` (Claude Code's
server mode) in a profile of its own, from a systemd user unit, so that
sessions can be started on them from claude.ai. Left to itself such a
server has three faults: it can sit running but not connected (seen after
network trouble and after a login lapsed), it can sit connected without
its session (below: "A lost session"), and it keeps the Claude Code it
was started with for as long as it runs (five days on 2.1.339 with 2.1.346
installed, when this was written). Its profile also drifts from its
config, because nothing applies the config after the day it was made.

## Goals

- A timer can ask "is the server connected, and if the network is up and
  it is not, restart it", and the same of a server that has lost its
  session.
- A timer can bring the profile to its config, update its plugins, and
  move the server to the installed Claude Code: when nothing is using it,
  and after a day whatever is.
- Both are safe to run on a machine that is not set up yet (no login):
  they do nothing and exit 0. Offline the watchdog does the same; the
  refresh's plugins update fails, and nothing is restarted for it.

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
behind a proxy on another machine counts too (one on this machine does
not: see Left open). This is the kernel's view: a dead peer is
noticed only when the kernel notices.

**Its sessions** are the profile's registry entries
(`<profile>/sessions/<pid>.json`, `internal/sessions`) whose process is
below the server. **Idle** is the registry's `status: idle` and nothing
else.

**watchdog**: not logged in, or unit not enabled: nothing. Unit `inactive`
or `failed` and network up: start. Unit `active`, not connected, network
up: a strike; at `--strikes` (2) in a row, restart. Network down: nothing,
and no strike. The network is up when a TCP connection to `--probe`
(`api.anthropic.com:443`) is made. Unit `active`, connected, session lost,
network up (asked all the same: "connected" is the kernel's view): a strike
of a second kind, counted apart from the first (a strike of one kind clears
the other's), and a restart at `--strikes` in a row.

**refresh**: `apply PROFILE` (when a config is recorded), `plugins update
PROFILE`, then: unit running and out of date (as `doctor`'s old-version
note decides it): restart when idle, or when it has been out of date for
`--force-after` (24h) since the first refresh that found this process so.

**State**: `~/.local/state/claude-profile/remote-PROFILE.json` holds the
PID and start time it is about, the strikes of both kinds and `outdated_since`; that
part of a record for another process is ignored (the unit's part, below,
is kept). A lock file beside it serialises the two
commands for a profile.

**A restart ends the unit's whole control group**: sessions, and anything
a session left running. The line printed for a restart says how many
sessions were not idle.

## A lost session

Seen on 30 December 2026, on a laptop, with Claude Code 2.1.358. The
machine woke from sleep; in the same second, before the network was back,
the server tried to refresh its session's token, and the name did not
resolve (`Failed to refresh session … token · getaddrinfo EAI_AGAIN`).
The server's own connection came back 15 seconds later, and 4 seconds
after that the session's process ended (`Session failed …: Process exited
with error`). The server said `Ready` and stayed connected for three
days, running no session; the session was offline on claude.ai. A restart
of the unit took the same session up again at once.

What tells this from a server that simply has no session is the server's
own record, `bridge-pointer.json` in the profile's project directory for
the server's working directory (`/proc/PID/cwd`, named as
`sessions.Munge` names it). It holds the session's id and the PID and
start time of the server that took it up, and the server kept it through
the three days (with a modification time of the evening of 1 January: it
was still being rewritten). So: **lost** is a record whose PID and start
time are the running server's, and no session below that server (a Claude
Code it started that has no registry entry yet counts as a session, as
everywhere here). A record of an earlier server process, none, or one
that does not parse, says nothing, and nothing is restarted for it. The
record holds no secret, and the login is still never read.

The restart ends no session (the server runs none), though it does end
whatever the lost session left running in the unit's control group. So
little stands between a wrong reading and a restart: the strikes, which
are there for the moment between a session's process ending and the
server starting another, should a later Claude Code do that.

Not known: whether the record is also kept when a session is ended on
purpose (archived on claude.ai). If it is, the watchdog takes that
session up again some ten minutes later. To be looked at the first time
it happens.

## Restarts that do not help

Two loops are possible and both are closed in the record's part that is
kept across server processes:

- **A server that never connects** (a lapsed login, a proxy on loopback).
  The watchdog counts its own restarts in a row (`watchdog_restarts`,
  cleared by a run that finds the server connected and with nothing
  lost) and leaves at least 20 minutes, then 40, doubling to 6 hours,
  between them. The runs it holds back exit 1. A session that is lost
  again after each restart is held back by the same count.
- **A unit that does not start the installed Claude Code.** refresh
  records the installed version it restarted for (`refreshed_for`) and
  does not restart for that version again; it exits 1 instead.

## Left open

- Whether a lapsed login can be told from "not connected" without reading
  the login. Today it shows as the watchdog's held-back restarts.
- A unit whose main process is not the server (a wrapper), and a server
  behind a local proxy: neither is supported.

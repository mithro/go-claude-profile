# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## Worktrees and branches

- The primary worktree (the repository root, on `main`) **must always stay
  clean and in sync with `origin/main`**: no edits, no commits, no untracked
  files. The only thing done there is `git fetch origin` followed by
  `git merge --ff-only origin/main`.
- **All work must be done on a separate branch in a separate worktree**, one
  per piece of work, under `.worktrees/` (ignored by git), branched from an
  up-to-date `origin/main`:

  ```
  git fetch origin
  git worktree add .worktrees/<branch> -b <branch> origin/main
  git -C .worktrees/<branch> branch --unset-upstream   # so it never pushes to main
  ```

- This holds for every change, a one-line documentation fix included. Work
  reaches `main` only through a pull request merged on GitHub; never commit
  to or push `main` directly.
- Before starting, check that the primary worktree is not behind
  `origin/main`: a stale tree means reading code that has since changed.

## Commands

Linux only (systemd user scopes, cgroup v2, `/proc`). The module has no
dependencies outside the standard library: keep it that way (the X11 client,
the CDP framing and the VNC password format are written here for that reason).

```
make build             # ./claude-profile and ./claude-chrome
make test              # go test -race ./...
make vet fmt-check     # what CI runs besides the tests
make test-live         # tag systemdlive: real systemd user scopes (internal/launch)
make test-chrome-live  # tag chromelive: real Chromes, Xephyr, Xtigervnc on private displays
```

One test, or one package:

```
make _tmp
TMPDIR=$PWD/_tmp GOTMPDIR=$PWD/_tmp go test -race -run 'TestChromeCDP' ./internal/config/
```

- The Makefile exports `TMPDIR` and `GOTMPDIR` as `./_tmp` so nothing goes to
  the RAM-backed `/tmp`; set both when calling `go` directly. The live tests
  fail when `t.TempDir()` is not under `./_tmp`.
- `make vet` in a fresh checkout fails with "creating work dir: stat …/_tmp"
  until `_tmp` exists (`make _tmp`, or any of `test`/`build` first).
- CI (`.github/workflows/deb.yml`) runs `gofmt -l`, `go vet`, `go test -race`
  and `sh packaging/release-assets-test.sh` (plus its own
  `release-assets-test-test.sh`). The live tests never run in CI: run
  `make test-chrome-live` locally after touching `internal/x11`,
  `internal/chrome/display`, `internal/chrome/launcher` or
  `internal/chrome/cdp`.
- Every push to `main` publishes Debian packages to the apt repository and a
  `build-<version>` GitHub Release. The version is derived from git
  (`<X.Y>.post<N>` after the last hand-made `vX.Y` tag) and put into
  `internal/cli.Version` and `internal/chromecli.Version` with `-ldflags -X`.
  Never create a `vX.Y` tag.

## Architecture

Two binaries from one module, sharing `internal/config` (one
`~/.config/claude-profile/config.json` describes both):

- **`claude-profile`** (`cmd/claude-profile` → `internal/cli`) picks a profile
  (a Claude Code config directory) and replaces itself with
  `systemd-run --user --scope … claude …`. It is a multi-call binary:
  `cli.RunMultiCall` looks at `argv[0]`, and under any name other than
  `claude-profile` it is a launcher that passes every argument to Claude and
  takes the name as a config's name.
- **`claude-chrome`** (`cmd/claude-chrome` → `internal/chromecli`) finds,
  starts, validates and stops the Chromes that Claude Code drives through
  the Claude in Chrome extension, and is the Claude Code hook
  (`claude-chrome guard`) that decides which browser a session may drive.

### The seam everything is tested through

`internal/cli` and `internal/chromecli` are the only packages that read the
process environment, arguments, terminal or host. Each has a `Deps` struct
(`OSDeps()` for the real one) holding the environment as a map, the output
writers, `/proc` and cgroup roots, and the functions that exec or run
programs; every other package takes what it needs as parameters. Tests build
a `Deps` over a temporary directory with a fake `claude`, a fake `/proc` and
a recording `Exec`.

`internal/chrome/sys.Exec` is the same idea for claude-chrome's side effects
(run, spawn, pipe, signal, look up a program). `sys/systest` is its fake:
programs it "spawns" are real stand-in shell loops, so code that checks
`/proc` sees them alive. New code that runs a program goes through these and
never reads `os.Getenv`. The exceptions are the two wrappers that run inside
a Chrome's scope and must hand file descriptors to a child: `busproxy.Exec`
and `cdp.Wrap`.

Subcommands register themselves (`register(command{…})` in an `init`) in the
file that implements them; a command with an empty `summary` is internal
(`scope-exec`, `clipbridge`, `cdp-broker`: run by claude-chrome itself) and
hidden from help.

### claude-profile's pipeline

`config` (load, reject unknown keys) → `profile` (discover `~/.claude` and
`~/.claude-*`, read each one's account from its `.claude.json`) → a choice
(`--profile`/`--config`, the symlink's name, `resume` looking a session up by
UUID or name, `CLAUDE_PROFILE`, else `menu`) → `launch` (the exact argv and
environment) → `slice` + `managed` (the systemd slice unit files, written
only when they carry the "Managed by claude-profile" first line) → exec.
`setup` installs the per-user files; `tmpdir` checks the temp directory is on
disk.

### claude-chrome's layers

- `chromeproc`: running Chrome processes from `/proc` (also used by
  claude-profile's `list` and `doctor`).
- `chrome/discovery`: read-only survey of every user-data-dir (`list`).
- `chrome/state`: the records on disk: each Chrome's state file, the nested
  display's, the per-session grants and the start lock.
- `chrome/prep`: everything done to a user-data-dir while its Chrome is
  stopped (profile copy and scrub, extensions, prefs, host limit).
- `chrome/display` over `x11`: the one nested display per host (Xephyr in a
  checked desktop, or claude-chrome's own Xtigervnc on a Unix socket), the
  clipboard bridge, and window driving (XTEST input, screenshots).
- `chrome/busproxy`, `chrome/theme`, `chrome/mcp` (talks to
  `claude --claude-in-chrome-mcp`, which holds the login), `chrome/cdp` (the
  pipe broker and its client).
- `chrome/launcher` composes all of these into `start`, `status`, `check`,
  `stop`, `adopt`, `doctor` and the driving commands.
- `chrome/guard`: the hook. It reads only state files and `/proc`.

### Things that are easy to break

- **Exit codes differ between the binaries.** claude-profile: usage errors
  exit 2. claude-chrome: usage errors exit 64 (EX_USAGE), because 2 means
  NEEDS USER. Mark a caller's mistake with `usage.Errorf` and let `fail` pick
  the status.
- **The guard fails closed** (exit 1 with the error on stderr; the hook
  entries use `onFailure: block`), unlike most hooks.
- **Security checks are the design, not decoration.** No TCP port anywhere
  (CDP on `--remote-debugging-pipe` behind a 0600 socket, VNC on a 0600 Unix
  socket); socket owners checked with `SO_PEERCRED`; cookies and passwords
  written to 0600 files and never put on a command line or printed; the
  broker allows only the CDP methods `tabs` and `eval` need. A change that
  loosens one of these needs the spec changed first.
- **The records are shared with the Python it replaces** (the dot-claude
  nested-chrome plugin's `nested_chrome.py`): directory names
  (`chrome-nested-<name>`, `chrome-purpose-<name>`), state files and the
  grant files in `$XDG_RUNTIME_DIR/nested-chrome-sessions/` keep their
  format, and a host limit is compared with the running Chrome's switches as
  text.
- **The JSON of `list --json` and `which --json` is an interface** other
  tools read; the README's "For other tools" section says which keys are
  always present. So is the fallback colour palette (the README gives
  expected values other implementations check against).
- **Config keys are a compatibility matter**: unknown keys are an error, so
  an older binary rejects a config that uses a new key.

## Documentation that moves with the code

- `README.md` is the user documentation and is shipped in the package. A
  change in behaviour (a command, flag, exit status, config key, JSON key,
  refusal) updates it in the same branch.
- `docs/superpowers/specs/` holds the two design documents
  (`claude-profile`, `claude-chrome`); they are kept current as the design
  changes, not left as history.
- `docs/superpowers/plans/*-test-checklist.md` map each behaviour (including
  each one inherited from the Python) to the test that covers it. A new
  behaviour or a review fix adds its row.
- Commits are small and named `<area>: <what is now true>`, for example
  `cdp broker: only the methods cdp tabs and eval use`.

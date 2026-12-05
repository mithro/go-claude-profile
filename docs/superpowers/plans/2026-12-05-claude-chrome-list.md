# claude-chrome list Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A second binary, `claude-chrome`, whose first command `list [--json]`
reports every Chrome user-data-dir on the host, packaged and released next to
`claude-profile`.

**Architecture:** `internal/chrome/discovery` ports the read-only discovery of
rcfiles' `chrome-profiles.py` (search roots, `/proc` scan, `Local State` and
`Preferences`, `SingletonLock`) with every filesystem and `/proc` root
injectable. `internal/chromecli` is the command line, shaped like
`internal/cli` (Deps, command table, exit codes 0/1/2, `usage` errors,
`--json`). `cmd/claude-chrome` is a one-line `main`.

**Tech Stack:** Go standard library only; nfpm; GitHub Actions.

**Spec:** `docs/superpowers/specs/2026-12-05-claude-chrome-design.md`
(the `claude-chrome` command table, `list` row; Testing; Order of work step 3).

## Global Constraints

- `list` "Never reads extension storage, cookies or credentials": no LevelDB,
  IndexedDB, `Cookies`, `Login Data`, `Web Data` or `~/.claude.json`. The
  Python's password-store column and Claude-account lookup are dropped.
- "Discovery that meets an unreadable or locked directory reports it and
  carries on": every problem is an entry in `errors`; exit status stays 0.
- Read only: never start, signal or attach to a browser; never change a lock.
- Tests build fake trees under `t.TempDir()` (the Makefile sets `TMPDIR=./_tmp`);
  fixtures are written by the tests, with example.com/example.org addresses.
- No personal details (emails, host names, `/home/<user>`) anywhere in the repo.
- `make test vet fmt-check` and `sh packaging/release-assets-test.sh` pass.

## File structure

| File | Responsibility |
|---|---|
| `internal/chrome/discovery/discovery.go` | `Roots`, `Report` and its types, `Collect`, `Kind` |
| `internal/chrome/discovery/cmdline.go` | `ParseCmdline`, `DefaultUserDataDir` |
| `internal/chrome/discovery/proc.go` | `RunningBrowsers`, process helpers (`startTime`, `exited`, `openFiles`, `namespacedHolder`) |
| `internal/chrome/discovery/search.go` | `walk`, `userDataDirs` (search roots) |
| `internal/chrome/discovery/describe.go` | one user-data-dir: profiles, sign-in, sync, Claude extension |
| `internal/chrome/discovery/lock.go` | `SingletonLock` judgement |
| `internal/chromecli/cli.go` | Deps, `Run`, help, version, errors |
| `internal/chromecli/list.go` | `list [--json]`: table and JSON |
| `cmd/claude-chrome/main.go` | `os.Exit(chromecli.Run(os.Args[1:], chromecli.OSDeps()))` |
| `Makefile`, `nfpm.yaml`, `.github/workflows/deb.yml`, `packaging/release-assets*.sh`, `README.md` | build, package, release, document |

---

### Task 1: Command line parsing and default directories

**Files:** Create `internal/chrome/discovery/cmdline.go`, `cmdline_test.go`.

**Interfaces — produces:**
- `func ParseCmdline(raw, cwd string) (isBrowser bool, opts map[string]string)`
- `func DefaultUserDataDir(exe string, env map[string]string, r Roots) string` ("" when unknown)
- `type Roots struct { Home, ConfigHome, ProcRoot, Hostname string; Owner func(path string) (uid int, ok bool) }`

Table-driven cases, ported from `test_parse_cmdline`:

- NUL separated browser: `"/opt/x/chrome\0--user-data-dir=/a/b\0--remote-debugging-port=0\0about:blank\0"` → `true, {--user-data-dir: /a/b, --remote-debugging-port: 0}`.
- Space separated, a path with spaces and a trailing URL → the dir that exists
  (`<tmp>/my dir`), port `9222`.
- `--type=renderer` → not a browser.
- No options → `true, {}`.
- Relative `--user-data-dir=rel/p` with cwd `/base` → `/base/rel/p`.
- Defaults: `/opt/google/chrome/chrome` → `<ConfigHome>/google-chrome`
  (environment `XDG_CONFIG_HOME` wins, then `HOME/.config`, then `Roots`);
  snap → `SNAP_USER_COMMON/chromium` or `SNAP_REAL_HOME/snap/chromium/common/chromium`;
  unknown executable → "".

- [ ] Write the table test; run `go test ./internal/chrome/discovery/` — FAIL (undefined).
- [ ] Implement: split on `" +(?=--)"` (Go has no lookahead: split on spaces, rejoin
      words that do not start with `--`) when no NUL; option map from `--k=v`;
      port cut to leading digits; user-data-dir: longest word prefix that is a
      directory, else the whole value; joined to cwd when relative.
- [ ] Run — PASS. Commit "discovery: parse Chrome command lines".

### Task 2: Running browsers from /proc

**Files:** Create `proc.go`, `proc_test.go`; a shared `fakeproc_test.go` helper:
`process(t, proc, pid, exe, cmdline, status string, fds bool, state string)` that
writes `exe`/`cwd` links, `cmdline`, `environ`, `status`, `stat` (name `(a) b)`).

**Interfaces — produces:**
`type Browser struct { PID int; Exe string; Display *string; CDPPort *int }`;
`func RunningBrowsers(r Roots) map[string]Browser` keyed by real path.

Cases: browsers keyed by dir; renderers and non-browser executables skipped;
the oldest browser (stat field 22) claims a directory; a later one on the same
dir is ignored; `DevToolsActivePort` overrides a `--remote-debugging-port=0`;
`DISPLAY`/`WAYLAND_DISPLAY` from `environ`; a browser with no
`--user-data-dir` gets its default dir; `" (deleted)"` stripped from exe.

- [ ] Test, FAIL, implement, PASS, commit "discovery: find running browsers in /proc".

### Task 3: Searching for user-data-dirs and describing one

**Files:** `search.go`, `describe.go`, `discovery.go` and their tests.

**Interfaces — produces:**
```go
type Report struct {
    UserDataDirs     []UserDataDir    `json:"user_data_dirs"`
    Errors           []Problem        `json:"errors"`
    UnmatchedRunning []RunningOnly    `json:"unmatched_running"`
}
type UserDataDir struct {
    Path, Kind string; Chrome string // the <name> of chrome-nested-/chrome-purpose-
    Running *Browser; Lock Lock; Profiles []Profile
}
type Profile struct {
    Dir string; Name, ChromeSignin, GaiaName *string; Exists bool
    Sync *bool; WebAccounts []string; WindowsOpen bool; ClaudeExtension Extension
}
type Extension struct { Installed bool; Version *string; Enabled *bool; DisableReasons any }
func Collect(r Roots) Report
```

Search roots (as the Python): `ConfigHome` depth 1; under `Home`:
`chrome` 1, `.local/share` 4, `.local/state` 2, `snap` 4, `.var/app` 4;
prune `node_modules .git Trash Steam`; a symlink or other-filesystem
directory is looked at, not entered; plus every running browser's dir.

Kind: base name `chrome-nested-<n>` → `nested`, `chrome-purpose-<n>` →
`purpose`, otherwise `user`.

Cases (from `test_report` and `test_hostile`, minus secrets): sign-in from
`info_cache.user_name`, `gaia_name`; sync on only with
`google.services.consented_to_sync` and `sync.has_setup_completed`, falling
back to `is_consented_primary_account` with no Preferences, null when not
signed in; windows open from `last_active_profiles` only with a browser;
Electron dir (Local State, no profiles) left out; headless dir (no
`info_cache`, `Default/Preferences`) kept; a profile whose dir is gone has
`exists: false`; extension enabled / disabled with reasons / legacy
`state: 0` / missing, from `Preferences` then `Secure Preferences`; version
from manifest, else from `path`; broken `Local State` JSON, a profile name
with `/`, a non-object entry each become one error and the rest is kept; a
running dir with no readable Local State goes to `unmatched_running`; no file
under `Local Extension Settings` or `IndexedDB` is ever opened (a fixture puts
a canary there and the test asserts it is absent from the output).

- [ ] Test, FAIL, implement, PASS, commit "discovery: user-data-dirs and their profiles".

### Task 4: SingletonLock

**Files:** `lock.go`, `lock_test.go`.

**Interfaces — produces:**
`type Lock struct { State string; Target *string; Hostname *string; PID *int; PIDAlive *bool; Detail *string }`;
`func SingletonLock(udd string, b *Browser, r Roots) Lock`.

All states and cases of `test_singleton_lock`: none, live, stale (dead pid,
reused by a non-browser, zombie, another user's pid via `Roots.Owner`), other
host (split at the last `-`), missing (not for `chrome-headless-shell` /
`headless_shell`), mismatch (incl. a child of the browser, and a known browser
plus another holder), held (files open in the dir; uninspectable own process;
inner pid of a namespace; first thread exited), malformed (regular file;
`garbage`, `-100`, `host-`, `host-abc`, `host-0`), unreadable (dir without
search permission; skipped as root).

- [ ] Test, FAIL, implement, PASS, wire into `Collect`, commit "discovery: judge SingletonLock".

### Task 5: chromecli and cmd/claude-chrome

**Files:** `internal/chromecli/cli.go`, `list.go`, tests; `cmd/claude-chrome/main.go`.

**Interfaces — consumes:** `discovery.Collect`, `discovery.Roots`.
**Produces:** `var Version = "dev"`; `type Deps struct { Env map[string]string; Stdout, Stderr io.Writer; ProcRoot, Hostname string }`;
`func Run(args []string, d Deps) int`; `func OSDeps() Deps`.

Cases: `--version`/`version`/`-v` → `claude-chrome dev`; no args → usage,
exit 2; unknown command → exit 2; `list extra` → exit 2; `list --json` has
keys `user_data_dirs errors unmatched_running` (always lists, never null);
the table has one line per existing profile with kind, `~`-shortened dir,
profile, name, account, sync, running (`pid N`, `cdp P`, lock flag), Claude
extension; notes under it for errors, abnormal locks, unmatched running
browsers, and profiles missing on disk; control characters in names become
spaces; `HOME` unset → exit 1.

- [ ] Test, FAIL, implement, PASS, commit "claude-chrome: new binary with list".

### Task 6: Packaging, CI, docs

- `Makefile` `build`: also `-o claude-chrome ./cmd/claude-chrome`.
- `deb.yml`: build `dist/claude-chrome` with
  `-X ${GO_MODULE}/internal/chromecli.Version=${BINARY_VERSION}`; copy to
  `dist/claude-chrome-linux-$ARCH`; upload both binaries; install test checks
  `claude-chrome --version`; release step passes both binary globs.
- `nfpm.yaml`: `/usr/bin/claude-chrome`; description mentions it.
- `packaging/release-assets-test.sh`: two binaries per arch as extra files;
  `release-assets.sh` comment names them.
- `README.md`: a `claude-chrome` section.

- [ ] `sh packaging/release-assets-test.sh` with the new expectations — FAIL
      before the change? (The script takes any extra files, so the test is
      extended and passes; it guards against a name clash.) Commit
      "packaging: ship claude-chrome".

Later (not this PR): rcfiles' `chrome-profiles.py` points to `claude-chrome list`.

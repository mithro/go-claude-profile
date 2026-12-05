# claude-chrome launcher and guard (Xephyr mode) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Port the dot-claude `nested-chrome` launcher (`nested_chrome.py`,
`grants.py`) and its two hooks (`guard_browser.py`, `guard_playwright.py`) to
`claude-chrome` commands: `start`, `status`, `check`, `stop`, `close-chrome`,
`adopt` and `guard`, in Xephyr display mode, with a filtered session bus per
Chrome and a generated theme extension per account.

**Architecture:** one package per responsibility under `internal/chrome/`,
each taking its outside world (exec, `/proc`, files, X, MCP) as injected
interfaces so unit tests run on fakes; `internal/chromecli` wires them to
the real host. Integration tests behind the `chromelive` build tag run real
Xvfb, Xephyr, Chrome, xdg-dbus-proxy and systemd user units, all private.

**Tech Stack:** Go standard library only (the X11 client is a small
hand-written one: the binaries are static, `CGO_ENABLED=0`); `sqlite3`,
`xclip`, `Xephyr`, `xdg-dbus-proxy`, `systemd-run` run as external programs.

**Spec:** `docs/superpowers/specs/2026-12-05-claude-chrome-design.md`
(`claude-chrome`: `start`, Display choice, Filtered session bus, Guard;
Colours; Error handling; Testing; Order of work step 4).

## Global constraints

- Exit codes: 0 ready, 1 refused (the message names the fix), 2 NEEDS USER.
- Compatibility with the running Python version: the same user-data-dirs, the
  same per-Chrome state file (`nested-chrome.json`) and metadata file
  (`nested-chrome-source.json`), the same display state
  (`$XDG_RUNTIME_DIR/nested-chrome/nested-chrome.json`) and the same grants
  directory and format (`$XDG_RUNTIME_DIR/nested-chrome-sessions/<sid>.json`
  with `dest`, `device`, `selected`). A Chrome or Xephyr the Python started
  is recognised and reused.
- Every safety rule of the Python stays: no remote-debugging port, ever (the
  Python's `--cdp`/`--port` are dropped); settings change only while a Chrome
  is stopped; a purpose Chrome running without its host limit is refused; a
  running Chrome is never closed except by `stop`/`close-chrome` or the
  proven-hung restart; the copy's sign-in identity is scrubbed before Chrome
  first opens it, and a failed scrub leaves no copy; adopt refuses the user's
  own Chrome, non-profiles, symlinks, a profile in use and an existing target.
- `CLAUDE_CHROME_RUNTIME_DIR` overrides `$XDG_RUNTIME_DIR` for claude-chrome's
  own state, grants and proxy sockets only (systemd keeps the real one), so
  tests never see real grants or displays.
- Tests: table-driven, fakes for exec, `/proc`, files, X and MCP; temporary
  files under `./_tmp` (the Makefile's `TMPDIR`); integration tests use only
  private displays from `:70` up, a private D-Bus, throwaway fresh profiles
  under `./_tmp` and units named after their own test processes, and clean up
  all of them.
- No personal details in the repository: example.com/example.org only.

## File structure

| File | Responsibility |
|---|---|
| `internal/chromeproc/` | the one `/proc` scanner for `claude-profile list`, `claude-chrome list` and the launcher (Task 0) |
| `internal/x11/` | minimal X11 client: connect (unix socket, Xauthority cookie), `SO_PEERCRED` owner check, InternAtom, QueryTree, GetProperty, GetWindowAttributes, SendEvent, ConfigureWindow, SetInputFocus |
| `internal/chrome/runtime/` | paths (runtime dir, display dir, grants dir, themes dir), JSON state files, grants, the start lock |
| `internal/chrome/prep/` | profile preparation: copy, identity scrub (via `sqlite3`), extension prune and install, hardened and purpose prefs, native host, host-limit arguments, seed-colour fallback |
| `internal/chrome/theme/` | theme manifest from a colour, unpacked-extension ID, `Preferences` detection |
| `internal/chrome/display/` | display choice (`auto`/`xephyr`/`vnc`), Xephyr start/reuse, clipboard bridge |
| `internal/chrome/mcp/` | `claude --claude-in-chrome-mcp` client; validate, probe, identify |
| `internal/chrome/launcher/` | `start`, `check`, `status`, `stop`, `close-chrome`, `adopt`, `setup`, `x`, `stop-display`; scope, D-Bus proxy, logout guard, graceful close, repair |
| `internal/chrome/guard/` | the PreToolUse/PostToolUse/SessionStart hook: Claude in Chrome rule and Playwright rule |
| `internal/chromecli/` | the commands, real dependencies, flags |

---

### Task 0: one `/proc` scanner

**Files:** `internal/chromeproc/chromeproc.go` (rewrite), `cmdline.go`,
`files.go`, tests; `internal/chrome/discovery/proc.go`, `cmdline.go`,
`files.go` become thin users; `internal/cli/list.go` uses the new API.

- [x] Move `ParseCmdline`, `ResolveUserDataDir`, `DefaultUserDataDir`,
      `OpenForRead`/`ReadRegular`, `StatFields`, `StartTime`, `Exited`,
      `NSPids`, `OpenFiles` into `chromeproc`.
- [x] `chromeproc.Scan(Roots) []Process`: own uid only; a browser is a
      process whose exe or argv[0] base name is a Chrome/Chromium/headless
      shell name (google-chrome* included) with no `--type`; `-switch=` and
      `--switch=` both read; nothing after a bare `--`; spaced command lines
      repaired; reads with `O_NONBLOCK` and only regular files.
- [x] `chromeproc.Browsers(Roots) map[string]Process`: the oldest browser per
      real user-data-dir, `DevToolsActivePort` read for port 0, keys
      `?relative:` / `?unknown-default-for:` as before.
- [x] `ByUserDataDir` picks the oldest match.
- [x] Both callers' existing tests pass unchanged in what they assert.

### Task 1: X11 client

- [x] Connection setup over `/tmp/.X11-unix/X<n>` (abstract socket first,
      as Xlib does), MIT-MAGIC-COOKIE-1 from `XAUTHORITY` or `~/.Xauthority`.
- [x] `Owner(n)`: the uid of the server behind both sockets via `SO_PEERCRED`.
- [x] Requests listed above; `FindWindows(pid, class, visibleOnly)`;
      `CloseWindow` (WM_DELETE_WINDOW); `Raise`; root size.
- [x] Tests against a fake server on a socket pair (byte-exact requests),
      plus Xvfb in the integration tests.

### Task 2: runtime state

- [x] Paths; `State` (per Chrome and per display) with the Python's
      fields; `Alive` (cmdline mark, boot id, start time); grants with the
      Python's format plus `name` and a `chromes` list for several granted
      Chromes; `Revoke(dest)`; the `flock` start lock.

### Task 3: profile preparation

- [x] Port `copy_profile`, `scrub_identity` (sqlite through `sqlite3`
      with `secure_delete` and `vacuum`), `prune_extensions`,
      `ensure_claude_ext`, `harden_prefs`, `install_native_host`,
      `drop_session`, `matching_profiles`/`pick_profile`, host limit and home
      arguments from the config's `hosts`/`home`.

### Task 4: theme

- [x] `Manifest(colour)` with contrast-checked text; `Write(dir)`;
      `ExtensionID(path)` = first 32 hex digits of SHA-256 of the real
      absolute path's bytes, mapped `0-f` → `a-p` (Chromium
      `crx_file::id_util::GenerateIdForPath`, after
      `base::MakeAbsoluteFilePath` in the unpacked installer); `Installed`
      from `Preferences` `extensions.theme.id`; seed-colour prefs only on
      `start --seed-colour`.

### Task 5: display

- [x] `Choose(mode, env, sessions, ownXephyr)`: usable `DISPLAY` (answers,
      ours by `SO_PEERCRED`, not our Xephyr), else a `loginctl` x11 session's
      display, else refuse ("not yet supported in this version"); `vnc`
      refuses the same way.
- [x] `Ensure`: reuse a live Xephyr from the display state (Python's too),
      else start one in a scope on a free display (`DisplayBase` up), then
      the clipboard bridge (`claude-chrome clipbridge HOST NESTED`, xclip).

### Task 6: MCP

- [x] Port `Browsers` (JSON-RPC over the child's stdio), `list_devices`,
      `probe_device`, `find_device`, `identify`; `claude` run with the
      caller's environment.

### Task 7: launcher

- [x] `start [NAME]`: name check (`CLAUDE_CHROMES`, else the session
      account's Chromes), account check (`claude auth status`), reuse,
      wrong-setup refusal, repair, create (copy or fresh), prepare, theme,
      launch in a `systemd-run --user --scope` with `display.limits` through
      `claude-chrome scope-exec` (starts `xdg-dbus-proxy --fd` then execs
      Chrome with the proxy's bus), logout guard unit, validate, grant.
- [x] `status`, `check`, `stop`, `close-chrome`, `adopt`, `setup`, `x`,
      `stop-display`.

### Task 8: guard

- [x] Port `guard_browser.py` (deny reasons name `claude-chrome start` and
      the `CLAUDE_CHROMES` names) and `guard_playwright.py`; a bug prints the
      error to stderr and exits 1; no process start, no network.

### Task 9: integration (`chromelive` tag)

- [x] Private Xvfb (desktop, `:70`+), private D-Bus with the GTK portal on
      that desktop, the launcher's Xephyr inside it, Chrome on a fresh
      profile under `./_tmp`: window appears, theme detection after Load
      unpacked (xdotool on the private displays), the file chooser stays in
      the Xephyr, graceful close, logout-guard unit created and removed,
      clipboard bridge with dummy strings; everything cleaned up.

### Task 10: documents

- [x] README commands; the test checklist
      `docs/superpowers/plans/2026-12-05-claude-chrome-launch-test-checklist.md`
      mapping all Python tests.

## As built

- The live test needs its sockets (Chrome's `SingletonSocket` under
  `TMPDIR`, the filtered bus, the private session bus) in a short directory
  of its own under `$XDG_RUNTIME_DIR` (`ccl-<random>`): Unix socket paths
  are limited to 107 bytes and `./_tmp` in a worktree is too deep. Profiles,
  home and logs stay under `./_tmp`.
- In the GTK chooser, Return after typing the directory closes it without
  choosing anything; clicking Open works, so the README and the theme
  warning say "click Open".
- Chrome overwrites its `/proc/<pid>/environ` with its process title, so the
  filtered bus is checked through the proxy, which `scope-exec` leaves as
  Chrome's child.
- With Settings allowed, the chooser still falls back to GTK inside the
  nested display (Chrome's `Properties.Get` on the portal is denied), so
  the Settings rules stay.

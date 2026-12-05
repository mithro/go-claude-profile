# claude-chrome: VNC and Chrome Remote Desktop modes, doctor, window driving — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Finish step 5 of the claude-chrome design's order of work in code:
claude-chrome's own VNC display (`display.mode: vnc`, and `auto` without a
desktop), Chrome Remote Desktop's session as a desktop to nest in,
`claude-chrome doctor`, and screenshots, clicks, typing, keys and a window
list done in Go over the X protocol.

**Architecture:** the display package learns a second kind of nested
display (Xtigervnc plus an optional openbox, recorded in the same display
state file as Xephyr) and a third place to look for a desktop (Chrome
Remote Desktop's Xvfb/Xorg, found in `/proc`). `internal/x11` gains the
XTEST extension, GetImage, GetKeyboardMapping, GetGeometry,
TranslateCoordinates and GetInputFocus; `display/drive.go` uses them on one
Chrome's windows only; `launcher` gets the `screenshot`, `click`, `type`,
`key`, `windows` and `doctor` commands, all behind the existing
`ours()`/on-nested-display checks.

**Tech Stack:** Go standard library only (`crypto/des` for the VNC password
file, `image/png` for screenshots); Xtigervnc, openbox, xdg-dbus-proxy,
google-chrome, systemd-run as external programs.

**Spec:** `docs/superpowers/specs/2026-12-05-claude-chrome-design.md`
(Display choice, Own VNC server, Driving the window without host tools,
Hosts, the `doctor` row, Error handling, Testing).

## Global constraints

- Exit codes: 0 ready, 1 refused (the message names the fix), 2 NEEDS USER.
- A missing or empty `-auth` file is a hard error: Xtigervnc then accepts
  every local client.
- Every socket of a nested display (abstract and file) must be this user's
  (SO_PEERCRED), after start and on every reuse.
- The VNC password is random, kept only in the 0600 obfuscated file, never
  printed, logged or put on a command line; the NEEDS USER text says where
  the file is (`cat` over ssh), never what is in it.
- X cookies are never on a command line or in a log.
- Window driving acts only on the Chrome's own nested display, after the
  ownership check, and only on that Chrome's windows (a click whose point is
  on another client's window is refused).
- Tests: unit tests table-driven with fakes (systest Exec, /proc fakes in
  `t.TempDir()`, a fake X server); live tests under the `chromelive` tag on
  private displays from :70 up only, ./_tmp profiles, test-unique unit
  names; everything they start is stopped and every file removed by name.
- No personal details in the repository; example.com / example.org only.

## File structure

| File | Responsibility |
|---|---|
| `internal/chrome/state/state.go` | `KeyVNC`, `KeyWM`; `Mode`, `Port`, `VNC`, `WM` fields of the display state |
| `internal/chrome/display/vnc.go` | VNC password file (TigerVNC d3des obfuscation), free VNC display, starting/reusing Xtigervnc and openbox, the access line |
| `internal/chrome/display/crd.go` | Chrome Remote Desktop session displays from /proc |
| `internal/chrome/display/display.go` | `Choose` order (DISPLAY, loginctl, Chrome Remote Desktop), `Ensure` picking Xephyr or VNC, no bridge on VNC |
| `internal/chrome/display/drive.go` | screenshot, click, type, key, windows on one Chrome's windows |
| `internal/x11/input.go`, `image.go`, `keys.go` | XTEST FakeInput, GetImage (in strips, bounded), keyboard mapping and keysyms, geometry |
| `internal/chrome/launcher/drive.go` | the driving commands (running Chrome, on the nested display, ours) |
| `internal/chrome/launcher/doctor.go` | the per-host checklist |
| `internal/chromecli/launch.go` | wiring: `VNCBase`, `PortFree`, the new commands |
| `internal/chromecli/live_test.go`, `live_vnc_test.go` | the live tests |
| `README.md`, the test checklist | the new modes, commands and host table; relaunch and GTK chooser notes |

---

### Task 1: VNC password file

**Files:** create `internal/chrome/display/vnc.go`, `vnc_test.go`.

**Produces:** `ObfuscatePassword(pw []byte) [8]byte`,
`DeobfuscatePassword(b []byte) []byte` (tests only need it, and the live
test to feed `vncpasswd -f`), `writePasswordFile(path string) error`.

- [ ] Test: a fixed vector produced by `vncpasswd -f` (stdin `dummy-pw`,
      truncated to 8 bytes) equals `ObfuscatePassword`; round trip; the
      file is 0600, 8 bytes, its plaintext 8 characters from the printable
      alphabet; two files differ.
- [ ] Implement: DES-ECB of the zero-padded 8-byte password with the
      d3des fixed key `{23,82,107,6,35,78,88,7}`, each byte bit-reversed
      for the standard DES bit order (`e8 4a d6 60 c4 72 1a e0`).
- [ ] Commit.

### Task 2: own VNC display

**Files:** `state/state.go`, `display/vnc.go`, `display/display.go`,
`display/display_test.go`, `display/vnc_test.go`.

**Produces:** `Host.VNCBase int`, `Host.PortFree func(port int) bool`,
`Host.VNCDisplay *int`, `Host.Ensure(mode, w, h)` starting VNC in `vnc`
mode or in `auto` without a desktop; `Host.ServerDisplay()` for either
kind; `Host.Ours(n) string`; `Host.Access(st) string` (the access line,
"" for Xephyr); `Host.PasswordFile() string`; `StopKeys` for stop-display.

- [ ] Tests (fake world): vnc mode starts `Xtigervnc :50 -localhost=1
      -rfbport 5950 -nolisten tcp -SecurityTypes VncAuth -PasswordFile F
      -auth A -noreset ...` in a scope, F and A 0600 and non-empty, no
      cookie/password bytes in any argv or env; openbox started on it when
      installed, not when missing; no clipboard bridge; auto without
      desktop falls back to VNC; xephyr mode without desktop still refuses;
      display numbers skip a socket file, a lock, an abstract-socket
      answer and a busy port; `vnc_display` pinned is used, and refused
      when busy; a reused VNC display is checked for ownership again and
      for its cookie file (empty -> refusal); missing Xtigervnc names
      `tigervnc-standalone-server`; another user's server on the new
      number is refused and stopped; StopRecorded removes the password
      and cookie files.
- [ ] Implement; commit.

### Task 3: Chrome Remote Desktop session

**Files:** `display/crd.go`, `display/crd_test.go`, `display/display.go`.

**Produces:** `Host.crdSessions() ([]Candidate, string)`.

- [ ] Tests with a fake /proc: the CRD daemon's Xvfb/Xorg child gives
      `:20` with its `-auth` file; the host process's environ gives
      DISPLAY/XAUTHORITY; another uid's processes are ignored; nothing is
      looked for without `~/.config/chrome-remote-desktop`; Choose tries it
      after DISPLAY and loginctl and nests in it; its display still has to
      pass `usable`.
- [ ] Implement; commit.

### Task 4: launcher in VNC mode

**Files:** `launcher/start.go`, `launcher/commands.go`, `launcher/create.go`,
`launcher/launcher_test.go`.

- [ ] Tests: NEEDS USER on a VNC display prints `ssh -L 5950:localhost:5950
      HOST` and `vncviewer localhost::5950` and the password file path, not
      the password; status names the display kind and port; stop-display
      stops VNC and openbox; the logout guard is ordered after the VNC
      unit.
- [ ] Implement; commit.

### Task 5: x11 input, image, keyboard

**Files:** `internal/x11/input.go`, `image.go`, `keys.go`, tests against
the fake server; `internal/x11/live_test.go`.

**Produces:** `(*Conn).QueryExtension(name) (major byte, ok bool, err)`,
`FakeKey(code byte, down bool)`, `FakeButton(n byte, down bool)`,
`FakeMotion(x, y int)`, `Capture(x, y, w, h int) (*image.RGBA, error)`
(strips, ≤ 4096×4096), `Keymap() (*Keymap, error)` with
`Keymap.Lookup(keysym) (code byte, shift bool, ok bool)`,
`KeysymFor(r rune) (uint32, bool)`, `KeysymNamed(name) (uint32, bool)`,
`Geometry(w) (x, y, width, height int, err)` (absolute),
`Focus() (uint32, error)`, `Parent(w) (uint32, error)`, `Title(w) string`.

- [ ] Fake-server tests for each request's bytes and reply parsing, the
      image size cap, 32 bpp BGRX conversion; live on Xvfb: XTEST motion
      moves the pointer (QueryPointer), Capture of the root has the
      screen's size, `a`/`A`/`Return` resolve in its keymap.
- [ ] Implement; commit.

### Task 6: driving commands

**Files:** `display/drive.go`, `display/drive_test.go`,
`launcher/drive.go`, `launcher/launcher_test.go`, `chromecli/launch.go`.

- [ ] Tests: each command refuses a Chrome that is not running, not on the
      nested display, or whose display is not ours; `type` refuses text
      with a character the keymap lacks before sending anything; key combo
      parsing; screenshot writes a PNG bounded in size.
- [ ] Implement `screenshot NAME [--window] -o FILE.png`, `click NAME X Y
      [--button N] [--window]`, `type NAME TEXT|-`, `key NAME COMBO...`,
      `windows NAME`; commit.

### Task 7: doctor

**Files:** `launcher/doctor.go`, `launcher/doctor_test.go`,
`chromecli/launch.go`.

- [ ] Tests: per mode which programs are required (exit 1 when one is
      missing) and which only warn; the apt line for each; the config error
      reported; linger and user manager; each Chrome's line.
- [ ] Implement; commit.

### Task 8: live tests, docs

**Files:** `internal/chromecli/live_test.go` (desktop optional),
`live_vnc_test.go`, README, the test checklist.

- [ ] `TestLiveVNC`: VNC on a free display ≥ :70 with a free port; RFB on
      127.0.0.1 offers only VncAuth and accepts the file's password; X
      refuses a client without the cookie; sockets are ours; the password
      file equals `vncpasswd -f` of its plaintext; a throwaway Chrome
      (./_tmp profile) starts there; `windows`, `key ctrl+l`, `type` a
      `data:` URL with a random title, `key Return`, read the title back
      with `windows`; `click`; `screenshot` (screen and `--window`); an
      emptied cookie file makes `start` refuse; stop, stop-display; nothing
      left.
- [ ] README and checklist; `make test vet fmt-check`, both packaging
      scripts, `make test-chrome-live`; push; PR.

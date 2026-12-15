# claude-chrome: design

Date: 2026-12-05. Status: approved section by section in conversation,
awaiting review of this document.

## Purpose

Claude Code drives a browser through the Claude in Chrome extension. Each
browser the extension connects is a *device* with its own `deviceId`. The
browser list is per Claude account: `claude --claude-in-chrome-mcp` only shows
browsers whose extension is signed in to the same account as the session.

Today a Python tool, `nested_chrome.py`, in the dot-claude `nested-chrome`
plugin, runs agent-only Chromes in a nested Xephyr display on one laptop. It:

- copies the user's Chrome profile for an account, or creates a fresh
  single-purpose profile limited to a few hosts;
- validates the extension and records the `deviceId` for the session that
  started it;
- uses two PreToolUse hooks so a session only drives the browser recorded
  for it;
- closes Chrome gracefully, including at logout.

A separate read-only script, `chrome-profiles.py`, reports every Chrome
user-data-dir on a host, which browser runs on each, and the sign-in state.

Three problems are left:

- **One host.** It only works where there is a local desktop to nest Xephyr
  in. The other machines are a desktop reached through Chrome Remote Desktop,
  an arm64 router, a headless server and a future cloud VM.
- **claude-profile knows nothing about browsers.** A profile cannot say which
  Chrome it uses, and a session started under one account cannot use a
  browser validated under another.
- **No shared colour per account.** The terminal status line, the usage
  page and the Chrome themes each pick colours their own way, and two of
  them disagree.

This design moves the browser tooling into this repository as a second binary,
`claude-chrome`, and extends claude-profile's config to carry, per account, a
colour and, per profile, the Chromes it may use.

## Vocabulary

Profile, account and config keep their meaning from the claude-profile design.
New terms:

- **Chrome** (capitalised, as a noun): one named agent browser, meaning one
  user-data-dir run by `claude-chrome`. It is one of two kinds.
  - **Account Chrome**: belongs to one Claude account. Its Claude extension is
    signed in to that account. It may start as a copy of the user's own
    Chrome profile for that account.
  - **Purpose Chrome**: made for one job (for example `discord`). Always
    fresh, never a copy. Exactly one per purpose and account: its extension
    is signed in to one account, so each account has its own (the owner,
    13 December 2026: any session may "launch/setup a dedicated chrome
    browser+profile (like the discord profile) under it's own account",
    ignoring one "currently running on a different account"). It may be
    limited to a list of hosts.
- **Display**: the X display a Chrome's window appears on.
- **Grant**: the record that a session may drive a given Chrome, with that
  Chrome's `deviceId`.

## Scope

In scope:

- the config schema;
- the `claude-profile` changes;
- the `claude-chrome` binary (discovery, launcher, guard, theme);
- the per-host display rule;
- per-account colours and their consumers;
- the switch of the dot-claude plugin to the binary.

Out of scope:

- automating logins: magic links, passwords and 2FA stay with the user;
- syncing configuration between hosts;
- the cloud VM's provisioning.

## Decisions taken

| Question | Decision |
|---|---|
| Where per-account settings live | claude-profile's `config.json`, exposed by `claude-profile list --json` |
| Where the code lives | This repository: Python discovery and launcher are ported to Go. The merged Python version stays in use until the Go one passes its test checklist |
| Binary layout | A second binary, `claude-chrome`, built from this repository and shipped in the same `.deb` |
| What `claude-profile run` does with Chromes | Binds only: passes the allowed Chrome names to the session. Nothing starts until the session needs a browser |
| Profile ↔ Chrome mapping | Many-to-many. A profile lists its Chromes, and the first is its default. A Chrome may be listed by several profiles |
| Display, in order of preference | 1. nested in a desktop session that already exists, locally or through Chrome Remote Desktop; 2. (same mechanism) Chrome Remote Desktop's session; 3. a dedicated VNC server started for the purpose |
| Copy or fresh | Detected per host: copy the user's signed-in Chrome profile for the account if one exists there, else start fresh |
| Colour in Chrome | Exact. A generated theme extension per account, which `start` registers in the profile while its Chrome is stopped (changed 2026-12-07, issue #30; before, it was loaded by hand with "Load unpacked"); not Chrome's seed colour (`user_color2`), which Chrome turns into a muted Material palette |
| Scripting a Chrome (the Python's `--cdp`/`cdp_eval.py`) | Opt-in per Chrome with `chromes.<name>.cdp` (added 2026-12-06). The DevTools protocol runs over `--remote-debugging-pipe` to a broker in the Chrome's scope, which serves it on a 0600 Unix socket to its own uid; `claude-chrome cdp` needs the session's grant. Never a TCP port |

## Config

`~/.config/claude-profile/config.json` gains three things. The file is per host,
so `display` is a host setting.

```json
{
  "accounts": [
    "me@example.com",
    {"email": "claude@example.com",
     "color": {"light": "#eb6834", "dark": "#f07a4a", "xterm": 208}},
    {"email": "claude@example.org",
     "color": {"light": "#2a78d6", "dark": "#3987e5", "xterm": 39}}
  ],
  "profiles": {
    "default": {"account": "claude@example.com",
                "chromes": ["claude-example-com", "discord"]},
    "work":    {"account": "claude@example.com",
                "chromes": ["claude-example-com"]}
  },
  "chromes": {
    "claude-example-com": {"account": "claude@example.com"},
    "discord": {"purpose": "discord", "account": "claude@example.com",
                "hosts": ["discord.com", "discordapp.com", "discord.gg"],
                "home": "https://discord.com/channels/@me"}
  },
  "display": {"mode": "auto", "limits": {"CPUQuota": "25%", "MemoryMax": "2G"}}
}
```

### `accounts`

- Each entry is either an email string, as today, or an object.
- `color.light` and `color.dark` are `#rrggbb`.
- `color.xterm` is an xterm-256 index from 16 to 255.
- All three are required when `color` is present.
- Every account without a colour has the same reserved colour: xterm 243,
  `#767676` as both `light` and `dark` (`colour.Reserved`). It is a neutral
  grey that reads on black and on white (4.6:1 and 4.5:1), so such accounts
  look alike and "not set up yet", and two of them cannot be mistaken for
  two configured ones. Nothing is derived from the email.
- No account may be given the reserved colour: a `color` whose `xterm` is
  243, or whose `light` or `dark` is `#767676`, is an error naming the
  account (index and email), for `claude-profile` and `claude-chrome`
  alike. A purpose Chrome's own `color` is not checked against it.
- Before this (issue #28), the fallback was one of six colours chosen by a
  hash of the email, stepping past configured ones: an unconfigured account
  looked configured, and adding a colour could move another account's.

### Profile names

- Every start names the Chrome's profile after its usage and account,
  joined by ` · ` (a space, U+00B7 MIDDLE DOT, a space):
  `Generic · me@example.com` for an account Chrome,
  `Discord · me@example.com` for a purpose Chrome, `CDP · me@example.com`
  for an account Chrome with `cdp`, and `Discord CDP · me@example.com` for
  a purpose Chrome with `cdp`.
- The usage is the purpose with each dash-separated word capitalised and
  the dashes turned into spaces (`google-docs`: `Google Docs`), else
  `Generic`. The account is as configured. A Chrome without an account
  gets the usage only.
- It is written to `profile.name` in `Default/Preferences` and to
  `profile.info_cache.Default` in `Local State` (`name`, and
  `is_using_default_name: false`, so Chrome keeps it). Nothing else in
  those files changes, and neither the extension's storage (`deviceId`) nor
  the session files are touched.
- There is no config key to override it: an older binary rejects a config
  with a key it does not know.
- A custom picture is not set: with Chrome sign-in turned off, Chrome 158
  deletes a `Google Profile Picture.png` and clears
  `gaia_picture_file_name` when it starts, so only the built-in avatars are
  left.

### `profiles.<name>.chromes`

- A list of Chrome names, each of which must exist in `chromes`.
- The first is the profile's default.
- The same Chrome name may appear under several profiles.

### `chromes.<name>`

- The name is lower-case letters, digits and dashes, starting with a
  letter or digit (`^[a-z0-9][a-z0-9-]*$`). It is not the profile-name
  rule: a Chrome's name cannot be an address.
- Exactly one of two shapes:
  - an account Chrome: `account` only;
  - a purpose Chrome: `purpose`, plus optional `hosts` and `home`.
- A purpose Chrome also names the `account` its extension signs in to,
  because the browser list is per account. Two Chromes may have the same
  `purpose` when their accounts differ (compared ignoring case); two of
  one account are an error.
- `hosts` turns on the host limit. Chrome may then reach only those hosts,
  their subdomains, and the fixed base hosts Claude and the extension need.
- `color` is optional. It overrides the account's colour for a purpose Chrome.
- `cdp` is optional (`false`). `true` makes it a CDP Chrome, for either
  kind (see CDP).
- User-data-dirs are derived from the name, not configured:
  - account Chrome: `~/.config/chrome-nested-<name>`;
  - purpose Chrome: `~/.config/chrome-purpose-<name>`.

  These are the directories the Python version already uses, so running
  Chromes carry over unchanged.

### `display`

- `mode` is one of:
  - `auto` (the default);
  - `xephyr`: always nest in the current desktop, and fail if there is none;
  - `vnc`: always use claude-chrome's own VNC server.
- `limits` holds systemd properties for each Chrome's scope, from the same
  allowed list as `session_limits`.
- `vnc_display` optionally pins the VNC display number. Otherwise the lowest
  free display from `:50` up is used.

### Compatibility

- The loader rejects unknown fields (`DisallowUnknownFields`). An older
  `claude-profile` therefore refuses a config that uses these keys.
- So the new package goes on a host before that host's config gains the keys.
  `claude-profile doctor` reports a config newer than the binary.

### Directories

`state.NewPaths` derives every directory from the environment:
`XDG_CONFIG_HOME` (else `~/.config`), `XDG_DATA_HOME` (else
`~/.local/share`), and for the records `CLAUDE_CHROME_RUNTIME_DIR` (the
override), else `XDG_RUNTIME_DIR`, else `~/.cache`. `XDG_CACHE_HOME` is
not read: claude-chrome puts nothing there, and Chrome places its own
disk cache. (All of these, the cache home included, are handed as they
are to the unit that closes a Chrome at logout, which is claude-chrome
again and reads them by the same rules.)

Each XDG variable is read through `internal/xdg`: a value that is not
an absolute path is invalid by the XDG Base Directory specification and
is ignored without a message, so the next in the list is used.

The override is not read that way. It exists for isolation (the tests,
a sandbox): a caller that sets it means to stay away from the real
sessions' grants and Chromes, and ignoring a bad value would put it on
exactly those. A `CLAUDE_CHROME_RUNTIME_DIR` that is set and not an
absolute path is therefore a caller's mistake: `state.NewPaths` returns
a usage error that names the variable and its value, and no `Paths`.
Nothing else takes a directory from the variable and nothing else
outside the tests makes a `Paths`, so no command can work on records
without the check: every launcher command exits 64 (including
`close-chrome --dir` and `doctor`, which otherwise go on without a
loadable `config.json`), and the guard fails closed (exit 1, the error
on stderr, no decision on stdout), before it reads the event. `list`
makes no `Paths` and reads no records in the runtime directory, so it is
not affected; nor is claude-profile, which does not read the variable.
An empty value is no override.

The records must be the same files whatever directory the
command, the hook (run in the session's directory) and the unit that
closes a Chrome at logout (run by systemd) are in. This is the one
difference from the Python in where the records are: it used a relative
value as it was. `list` reads `XDG_CONFIG_HOME` the same way, and the
session bus (`$XDG_RUNTIME_DIR/bus`) and the display manager's
`Xauthority` (`$XDG_RUNTIME_DIR/gdm/Xauthority`) are looked for only
under an absolute `XDG_RUNTIME_DIR`.

Not so for a *running* browser's default user-data-dir
(`chromeproc.DefaultUserDataDir`): that is the browser's view, read from
its own environment, and Chrome uses a relative `XDG_CONFIG_HOME` as it
is (`base/nix/xdg_util.cc`, `GetXDGDirectory`).

## `claude-profile` changes

### `list --json`

- `accounts` stays a list of strings, because existing readers depend on it.
- A new `account_details` list holds
  `{email, color: {light, dark, xterm}, color_name, color_source: "config" | "fallback"}`
  for every account; with `fallback`, `color` is the reserved colour.
  `color_name` is the colour's name when it is one of the named colours
  of `colour` in all three values, else `""`.
- Each profile gains `chromes`.
- A new top-level `chromes` lists each Chrome with:
  - kind;
  - account;
  - hosts;
  - user-data-dir;
  - whether it is running on this host, with its pid and display.

### `which --json`

The profile's `chromes` and its account's colour are added.

### `run`

- Exports `CLAUDE_CHROMES=<comma-separated names>` from the profile's list,
  default first.
- An empty list exports nothing.
- Nothing is started.

### `doctor`

Adds checks:

- the config uses keys this binary doesn't know;
- a profile names an unknown Chrome;
- a Chrome's `account` differs from that of a profile that lists it;
- a colour is malformed.

## `claude-chrome`

| Command | Does |
|---|---|
| `list [--json]` | Discovery: every user-data-dir on the host, its profiles, sign-in and sync state, running browser (pid, display, debugging port), lock state, and whether it is a `claude-chrome` Chrome. Replaces `chrome-profiles.py`. Never reads extension storage, cookies or credentials |
| `start [NAME]` | Makes NAME (default: first of `CLAUDE_CHROMES`) run and be validated, then grants it to the calling session |
| `start --purpose PURPOSE [--hosts H,...] [--home URL]` | The same for the session account's Chrome for PURPOSE, added to config.json when the account has none |
| `status [NAME]` | Process, display, scope, grant and `deviceId` state |
| `check [NAME]` | Re-validates the extension and refreshes the grant |
| `stop NAME` / `close-chrome NAME PID` | Graceful close (WM_DELETE_WINDOW, then SIGTERM); the second form is the logout guard's. A Chrome that relaunched itself (a new process outside its scope) is stopped too: `stop` finds the browser of our uid whose own `--user-data-dir` is NAME's directory, checks it again before signalling, and closes it the same way |
| `screenshot`, `click`, `type`, `key`, `windows` NAME | Drive the Chrome's window on its nested display over X from Go (XTEST, GetImage). Input goes only to that Chrome: each character, combination or click is sent under a server grab right after checking the focus (or the window under the point) and that no modifier, Caps Lock or button is held; the first mismatch stops it. A click then waits, outside the grab, until QueryPointer shows its button up (an error after 2 s): openbox grabs clicks synchronously, so the pointer is frozen at the press, with the release queued behind it, until openbox answers, which it can only do after the server grab; without the wait the next command, a few milliseconds later, met its own predecessor's button and was refused |
| `release NAME` | Lets go of every key and button held on that Chrome's nested display (QueryKeymap, QueryPointer) and turns Caps Lock off: what clears the held-key refusal. Same display checks; not itself refused for held keys |
| `adopt DIR NAME` | Moves an existing single-purpose user-data-dir in as a purpose Chrome |
| `guard` | Hook entry point: reads the PreToolUse JSON on stdin, writes the decision |
| `cdp NAME tabs` / `cdp NAME eval` | A CDP Chrome's tabs, or JavaScript evaluated in one of them (Runtime.evaluate, returnByValue, awaitPromise with `--await`), through its broker; needs the session's grant |
| `doctor` | Per-host checklist of what each display mode needs, with the install line |
| `__complete -- WORDS…` | Hidden: tab completion's answer for the last word, one candidate per line, from `chromeTable()` and the Chromes `config.json` names (the only names the commands take). Reads config.json only; a failure prints nothing and exits 0. See the claude-profile design's "Tab completion" |

### `start`

1. **Name check.** If `CLAUDE_CHROMES` is set, NAME must be in it. If it is
   unset (a session not started through claude-profile), any configured
   Chrome whose `account` is the session's account is allowed.
2. **Account check.** The session's account comes from `claude auth status`,
   run with the caller's environment so it follows `CLAUDE_CONFIG_DIR`. It
   must equal the Chrome's `account`. Otherwise refuse and name both accounts.
   This fixes today's failure mode, where validation runs against the wrong
   account and times out.
   - That refusal is for account Chromes. A purpose Chrome is always the
     session account's own (`Launcher.own`): a NAME that is another
     account's purpose Chrome, or a purpose some Chrome has, or
     `--purpose`, stands for the Chrome the session's account has for that
     purpose. The other account's Chrome is not used, validated, stopped or
     changed, running or not. `check` resolves the same way and adds
     nothing. No NAME, with `CLAUDE_CHROMES` set, is the list's first and
     resolves the same way; the account's own purpose Chrome is allowed
     when the list names it or any account's Chrome of the purpose.
   - When the account has none, `start` adds it (under the start lock:
     config.json is read again and the Chrome resolved again, then
     `config.AddChrome`). A session with a `CLAUDE_CHROMES` list may not
     give `--hosts` or `--home`, and a user-data-dir that exists already
     is refused, not taken over. It gets `purpose` and
     `account`, with `hosts`, `home` and `cdp` of the other account's
     Chrome (the named one, else the first by name) unless `--hosts` or
     `--home` give them. `color` is not copied, so it has its account's
     colour. It is named `<purpose>` when that name is free, else
     `<purpose>-<account, dashed>`; if that is taken too, refuse.
   - `CLAUDE_CHROMES` allows it when it lists the Chrome, or any account's
     Chrome for the same purpose.
3. **Running already?** Reuse it. A purpose Chrome running without its host
   limit is refused as wrongly set up.
4. **Create if missing.**
   - Account Chrome: if `list` finds a user profile on this host signed in to
     the account's Google identity, copy it, whether or not the user's
     Chrome is running on it: the user's Chrome is never disturbed. The
     live profile is only read as plain files (no SQLite opened, no lock
     taken). Each group of files that must agree (a SQLite database with
     its `-journal` and `-wal`; a LevelDB directory) is looked at (size,
     mtime, ctime, inode) before and after its copy and copied again if it
     changed, up to 5 copies (a file with a whole-second mtime must be 2 s
     old to be judged; one more than 1 s in the future, whose mtime cannot
     tell, only once the same look has held that long on this machine's
     clock, every file being looked at once before the copy so that this
     costs one wait in all; a file server whose clock is behind is not
     covered); `-shm` is never copied. A LevelDB directory whose
     tables or MANIFEST still change is copied again until 3 s after its
     first copy, then once more (about 3.5 to 5 s), then left out with a
     warning (its store starts empty); a change to its logs only (`*.log`,
     `LOG`, `LOG.old`) is taken.
     Each SQLite database in the copy (by its header) must have held still
     through its copy, is opened there, which rolls back a hot journal, and
     must pass `quick_check`, else it is copied again, up to 3 copies; then
     `Cookies`, `Network/Cookies`, `Login Data`, `Web Data` and `History`
     are an error (as is one of them that is not empty but has no header)
     and others are left out with a warning.
     `Preferences`, `Secure Preferences` and `Bookmarks` must parse. The
     copy is then scrubbed of sync state as today; a failed scrub is fatal.
   - Purpose Chrome, or no such profile: create it fresh. The first use will
     need a login (NEEDS USER).
5. **Prepare** (only while Chrome is stopped):
   - write the purpose prefs and the host limit;
   - name the Chrome profile (see Profile names);
   - write the theme extension and register it in the profile (see
     Colours).
6. **Pick the display** (see below), then launch Chrome:
   - in a `systemd-run --user --scope` with `display.limits`;
   - with the logout guard unit, as today;
   - with no remote-debugging port.
   - a CDP Chrome (`chromes.<name>.cdp`) gets `--remote-debugging-pipe`
     and its broker; see CDP.
7. **Validate.** Compare `list_connected_browsers` before and after the
   extension connects, through `claude --claude-in-chrome-mcp` with the
   caller's environment. That gives the `deviceId`.
8. **Grant.** Write `$XDG_RUNTIME_DIR/nested-chrome-sessions/<session-id>.json`
   with `{name, deviceId}`. This is the Python version's directory and format,
   so grants survive the switch.

Exit codes:

- 0: ready;
- 1: refused, with the fix in the message;
- 2: NEEDS USER.

### Display choice (`auto`)

1. The calling environment has a usable `DISPLAY`: it answers, it is ours
   (checked with SO_PEERCRED), and it is not one of claude-chrome's own
   Xephyr or VNC displays. Its server must be a desktop's: the process
   SO_PEERCRED names on its sockets (the socket file and the abstract socket
   must agree) is looked up in `/proc`, and an Xvfb (`xvfb-run`'s, say), or a
   Xephyr or VNC server that is not ours, is passed over for the next
   candidate. The Xvfb or Xorg that Chrome Remote Desktop's daemon starts is
   the exception. That means a desktop session exists, either a
   local one or Chrome Remote Desktop's virtual session. Start, or reuse, a
   Xephyr on it, as today.
2. Otherwise, look for an existing graphical session of this user:
   - a `loginctl` session of type x11 with its display;
   - Chrome Remote Desktop's session display, read from its process
     environment.

   Use it the same way.
3. Otherwise, start claude-chrome's own Xtigervnc (below).

One display hosts every Chrome on the host. Chromes on that display reuse the
display's existing Xephyr or VNC server.

### Own VNC server

- `Xtigervnc :N -rfbport -1 -rfbunixpath <display dir>/vnc.sock
  -rfbunixmode 0600 -nolisten tcp -SecurityTypes VncAuth`, with a password
  file (mode 0600) and an `-auth` file holding a fresh MIT-MAGIC-COOKIE-1,
  all in the 0700 display directory. There is no TCP port, so no port can
  collide or be reached by other local users; only the display number is
  chosen.
- After it starts and each time it is reused, the server's own arguments
  (from `/proc`) must be these, and the socket must be ours, mode 0600, and
  held by that Xtigervnc (SO_PEERCRED).
- A missing or empty auth file is a hard error. Xtigervnc otherwise accepts
  every local client.
- Before connecting, every client checks with SO_PEERCRED that the display's
  sockets (abstract and filesystem) belong to our uid.
- It runs as a user unit, with a window manager, like Xephyr today.
- On NEEDS USER, `start` prints the exact line for the user:
  `ssh -L 59NN:<display dir>/vnc.sock <host>` (59NN a suggested local port;
  any free one will do) plus `vncviewer localhost::59NN`. That needs an
  OpenSSH server that allows stream-local forwarding. The password stays in
  the file, which the user reads over ssh into a 0600 file of their own and
  gives the viewer with `-passwd`.

### Filtered session bus

- **The problem.** A nested Chrome shares the user's D-Bus session bus, so
  its file dialogs (Load unpacked, uploads, Save as) are drawn by
  `xdg-desktop-portal` on the user's real desktop.
- **The fix.** Every Chrome gets its own `xdg-dbus-proxy` of the session
  bus, run with `--filter`, which allows:
  - `org.freedesktop.secrets`, for the keyring copied profiles need to
    decrypt their cookies;
  - only the portal's `org.freedesktop.portal.Settings` calls and signals,
    for the light/dark preference.

  FileChooser is not reachable, so Chrome falls back to its own GTK dialog
  inside the nested display.
- **Lifetime.** The proxy runs in the same scope as Chrome and stops with it.
- **If the proxy is missing** (it isn't installed everywhere), `start` refuses
  and gives the install line.
- **To check.** The integration test confirms that, with Settings allowed,
  Chrome still falls back to the GTK dialog. If it does not, Settings is
  dropped too, and Chrome then follows its own light/dark setting.

### Driving the window without host tools

- Screenshots, clicks and key presses on the nested display are done in Go
  over the X protocol: XTEST for input, GetImage for capture.
- So hosts need no `xdotool` or `import`.
- Agents still do their own clicking. Only login secrets, 2FA, CAPTCHAs,
  permission prompts and a yes for account access go to the user.

### Guard

`claude-chrome guard` replaces both Python hooks. For each browser tool call:

- **No grant for the session:** deny. The reason names the command, for
  example ``run `claude-chrome start` (default claude-example-com; also
  allowed: discord)``.
- **Grant exists:** allow only calls aimed at a granted `deviceId`.
  `select_browser`/`switch_browser` to any other device is denied.
- Playwright tools keep the existing rule.

The hook never starts Chrome: it must stay fast.

On a bug, the guard prints a traceback to stderr and exits 1 (a non-blocking
error, shown to the user), never a silent allow.

### CDP

Added 2026-12-06, before the dot-claude plugin switches to the binary,
to replace `nested_chrome.py --cdp/--port` and `cdp_eval.py`.

- **Config, not a flag.** `chromes.<name>.cdp: true`. The pipe is part of
  the Chrome's command line, so it is part of its setup, compared like the
  host limit: a running Chrome without the switch (or with it once the
  key is gone) is a wrong setup, and `start` refuses to reuse it until it
  is restarted. A `start --cdp` flag would let one session's start
  disagree with another's about a Chrome they share. A CDP Chrome is never
  the implicit default (no `CLAUDE_CHROMES`), nor named as one in the
  hook's hint; a profile may list it first.
- **The pipe.** Chrome reads the protocol on fd 3 and writes it on fd 4,
  one NUL-terminated JSON message each. Checked on Google Chrome 158, run
  through the `google-chrome` wrapper with a user-data-dir that is not the
  default (Chrome 136 and later refuse remote debugging on the default):
  `Browser.getVersion` and `Target.getTargets` answer, and Chrome exits
  (status 0) when its input pipe closes.
- **Launch.** `scope-exec --cdp SOCKET` starts the bus proxy, then
  `claude-chrome cdp-broker --socket SOCKET` with its ends of the two pipes
  as its fds 3 and 4, waits until the broker writes `ready` on its
  `--ready-fd` pipe (or fails with what the broker wrote there instead,
  e.g. a socket in use, or when it exits first), and execs Chrome through
  `/bin/bash -c 'exec 3<&A 4>&B A<&- B>&-; exec "$0" "$@"'` (dash takes
  only one-digit descriptors). The bus proxy's descriptor is moved above 9
  so that 3 and 4 are free. Chrome also inherits a copy of the broker's end
  of its input, so a broker that dies does not close Chrome; the broker
  ends when Chrome's output closes. Chrome's pid is still the recorded one,
  as scope-exec and bash exec.
- **Broker.** A 0600 socket (made under umask 077) at
  `$XDG_RUNTIME_DIR/claude-chrome/cdp-<name>`, in the 0700 directory of the
  filtered buses; every connection's `SO_PEERCRED` uid must be its own.
  One client at a time (the next waits in the listen queue, up to its
  own timeout); requests renumbered so a late answer is dropped, not read
  by the next client; 64 MiB messages, 10-minute connections.
- **Nothing left between clients.** Rather than track and undo what a
  client set up (any domain's enable, auto-attach, target discovery, a
  browser-target session, Fetch interception, emulation, download
  behaviour: a list that is never complete), the broker allows only the
  methods the two commands use and answers every other with an error
  (-32601; -32602 for an allowed method asked with params it refuses):
  Target.getTargets, Target.attachToTarget (flatten: true),
  Target.detachFromTarget (of a session the client attached), and
  Runtime.evaluate, Runtime.callFunctionOn and Runtime.releaseObjectGroup
  (only in a session the client attached). Target methods take no
  sessionId. The sessions a client attached are detached when it leaves,
  and only their events reach it. An attach still in flight when its
  client leaves is detached when Chrome answers it (the answer itself is
  dropped, and so is the detach's): such a session outlives its client
  only until Chrome answers the attach. Events sent in that session reach
  no one, but browser-level events about it (without a sessionId, such
  as Target.detachedFromTarget when it is detached) reach whichever
  client is connected then. Apart from that, the only state that
  outlives a client is what JavaScript did in the page (globals,
  navigation, timers, storage), as for any script there. A stale socket is replaced at launch and removed by `stop`;
  anything else at that path is refused.
- **Client.** `cdp NAME tabs` (Target.getTargets, pages only) and `cdp
  NAME eval [--tab ID | --url-match RE] [--await] EXPR|-`
  (Target.attachToTarget with flatten; with `--await`, Runtime.evaluate
  with returnByValue and awaitPromise; without, Runtime.evaluate by
  reference in an object group, because returnByValue turns a promise into
  `{}` and drops its subtype: a promise then exits 1 with "add --await",
  saying the expression already ran so a rerun repeats its side effects,
  and an object is read by value with Runtime.callFunctionOn; the group is
  released; then Target.detachFromTarget). The expression is evaluated
  once either way. It refuses unless the session
  (`CLAUDE_CODE_SESSION_ID`) holds a grant listing the Chrome, the Chrome
  runs, and the socket is this uid's, mode 0600, served by this uid.
  `--timeout` (default 30 s) bounds the whole command, 1 MiB the
  expression. An exception exits 1 with its description.
- **Not done.** A raw `cdp NAME send METHOD JSON`: it would hand out the
  whole browser (cookies of every site, new targets, `Browser.close`) for
  little the two commands cannot do.
- **Limits of the model.** Programs of the same uid can reach the socket,
  or set `CLAUDE_CODE_SESSION_ID` to a granted session, as they can read
  the profile; the grant is a check between cooperating sessions, not a
  security boundary.
- **Sites see automation.** `navigator.webdriver` is `true` in a CDP
  Chrome (TestLiveCDP, Chrome 158). Some sites refuse or challenge such a
  browser, so scripting gets a Chrome of its own.

## Colours

- One source: `claude-profile list --json` → `account_details[].color`.
- Consumers, each with a built-in fallback when claude-profile is missing or
  fails; for an account without a configured colour that fallback must be
  the reserved colour (xterm 243, `#767676`), the answer `list --json`
  gives:
  - the terminal status line (`statusline-email.py`), using `xterm`;
  - the usage page, using `light`/`dark`;
  - the usage tracker's own Chromes;
  - every `claude-chrome` Chrome, through the theme extension.
- **Theme extension.**
  - Generated per account (and per purpose Chrome with its own colour) into
    `~/.local/share/claude-chrome/themes/<name>/`.
  - It is a `manifest.json` theme with `frame`, `frame_inactive`, `toolbar`,
    `tab_text` and `ntp_background`.
  - Values are derived from `light` and `dark`, with contrast-checked text
    colours.
- **Routes tried (spikes 2026-12-05, Google Chrome 156, and 2026-12-07, Chrome 158).**
  - `--load-extension` is ignored, with or without
    `--disable-features=DisableLoadExtensionCommandLineSwitch`.
  - "Load unpacked" works and gives the exact colour, and persists across
    restarts, also when the page is in dark mode. Until 2026-12-07 the
    agent did this once per profile with screenshots and clicks, which was
    fragile (the GTK chooser, held keys) and cost many tool calls.
  - A packed `.crx` through `<user-data-dir>/External Extensions/<id>.json`
    was not installed (2026-12-07, Chrome 158).
- **Installing it (spike 2026-12-07, Google Chrome 158; issue #30).**
  `start` installs the theme itself, in Prepare, while the Chrome is
  stopped, at every start:
  - It writes, in `Default/Preferences` only:
    `extensions.settings.<id> = {"location": 4, "path": <dir>}` (location 4
    is "unpacked"; `<dir>` is the theme directory, absolute, with symbolic
    links resolved; `<id>` follows from it, see Detecting it), and
    `extensions.theme.id = <id>`, removing `extensions.theme.pack` when the
    ID was another theme's. Chrome loads the extension at its next start
    and fills in the rest of the entry and `pack` itself.
  - No integrity hash is computed: the entry's old ones under
    `protection.macs` are removed, and on Linux Chrome takes the entry and
    signs it, as it does for the Claude extension's. `Secure Preferences`
    is not touched, and Developer mode is not needed.
  - An entry Chrome has taken (the same location and path, not turned off)
    is left exactly as it is, so a start changes nothing in a profile that
    has the theme. An entry of another path, or one turned off (picking
    another theme in Chrome turns it off), is written anew: the colour is
    what tells the account's Chromes apart.
  - A profile has one of claude-chrome's themes registered, never two. A
    Chrome's theme directory changes when a purpose Chrome gets or loses a
    `color` of its own, and when the data directory moves (`XDG_DATA_HOME`,
    or a symbolic link on the way); the old directory's entry would stay
    loadable beside the new one. So every start (and `--seed-colour`, see
    Fallback) also removes, with its hashes, every other entry that is one
    of claude-chrome's themes. That is an entry with location 4 whose path:
    - is directly in the themes directory, compared both as written and
      with symbolic links resolved, against the themes directory both as
      configured and resolved (so a theme directory that is gone still
      counts); or
    - is a `…/claude-chrome/themes/<name>` anywhere else (a data directory
      of before), or what a symbolic link directly in the themes directory
      leads to, **and** still holds a manifest claude-chrome wrote (a theme
      named `claude-chrome …` with no key but the ones it writes).
    Nothing else is removed: an unpacked extension the user is developing
    is location 4 too. An old data directory's theme whose directory is
    gone is left registered (its path alone does not say whose it was);
    Chrome cannot load it.
  - This covers the ways a profile comes to be: a copy (whose
    `extensions.theme` may name a Web Store theme the copy no longer has),
    `--fresh`, a purpose Chrome, one moved in with `adopt` (at its first
    `start`), and a profile made before this, at its next `start`. It does
    not cover a theme the user installs or picks in the running Chrome
    afterwards: that one is in use until the next `start` (see Detecting
    it).
  - `adopt` itself writes nothing to the profile; `status` says
    `theme: missing` between `adopt` and the first `start`.
- **Security: who may write the theme.** Chrome reads an unpacked
  extension's manifest from its directory at every start, and `start`
  registers that directory in every profile of the account with nobody
  asked. Whoever can write `<themes>/<name>/manifest.json`, or replace it
  or its directory, could therefore turn the "theme" into an extension
  with code in each of those Chromes: a manifest that names a script. So
  before it registers, at every start, `start` checks (`theme.Check`) that:
  - the themes directory and the theme's own directory, each with symbolic
    links resolved (Chrome resolves them too), are directories that belong
    to the calling user and cannot be written by their group or by everyone;
  - `manifest.json` in it is a regular file (not a link) that belongs to
    the user and cannot be written by its group or by everyone.
  The directories are checked before anything is written into them, and
  all three again after the manifest is written. If one fails, `start`
  does not register the theme, removes a registration left from before
  (with `--seed-colour` or without), warns with the path and what is wrong
  with it, and starts the Chrome in Chrome's own colours: `theme: missing`,
  as when the theme's files cannot be written. Nothing is repaired: a
  directory someone else could write may already hold what they wanted.
  - The manifest that is registered is always the one `start` wrote: one
    with other content is replaced (by renaming a new file over it) before
    the check, and nobody else can write it afterwards.
  - Other files in the directory are not part of the extension: Chrome
    runs or loads a file of an extension only when the manifest names it,
    and the manifest has `manifest_version`, `name`, `version`,
    `description` and `theme.colors`, nothing else (theme `TestManifestKeys`).
    A stray `background.js` does nothing. This was confirmed from the
    manifest's content, not by an experiment with Chrome.
  - Not checked: the directories above the themes directory (the user's
    home and data directories, which hold the Chrome profiles themselves),
    and `Cached Theme.pak`, which Chrome writes there itself.
  - A running Chrome is not affected until its next `start`; `status` does
    not make this check.
- **A changed colour.** Chrome writes the colours it built from the
  manifest to `Cached Theme.pak` in the theme directory and reuses that
  file without reading the manifest again. So when `start` rewrites a
  manifest with other content it removes the file, and also when the file
  is older than the manifest (an older claude-chrome rewrote manifests and
  left it). The directory is shared by all Chromes of the account: one
  that is running keeps the colours it loaded until it is next started,
  and whichever starts first builds the file anew. A cache that cannot be
  removed is a warning of its own (the Chrome may show the old colours);
  the manifest is written and the theme registered all the same.
  - Known limit: a sibling Chrome that is running may write a
    `Cached Theme.pak` of the old colours in the seconds after the
    manifest was rewritten. It is then newer than the manifest and stays
    until the colour next changes or the file is removed by hand.
- **Detecting it.**
  - An unpacked extension's ID is derived from its absolute path: the first
    32 hex digits of the path's SHA-256, mapped `0-f` → `a-p`.
  - `start`, `status` and `doctor` report `theme: ok` when the theme's
    `manifest.json` exists and the profile's `Preferences` has both
    `extensions.settings.<id>` and `extensions.theme.id` equal to that ID,
    else `theme: missing`. All three are needed: Chrome shows its default
    colours when the directory is gone, while the profile still names the
    theme, and for a theme that is only named.
  - A profile without the theme whose `extensions.theme.id` is
    `user_color_theme_id` has Chrome's seed colour, as `start
    --seed-colour` leaves it: the three commands say
    `theme: missing (seed colour)`, and `start` gives no advice to restart
    it, with or without the flag (the flag is per invocation; the
    Preferences say what the Chrome was started with).
  - A missing theme is a warning, not a failure. `start` warns for a
    running Chrome that it reuses without its theme (started by an older
    claude-chrome, or with another theme picked in it): the theme comes
    with a stop and start. It also warns when the theme's files cannot be
    written; the Chrome then runs in Chrome's own colours.
  - The advice to stop and start is given only when that would help: for a
    Chrome that was running before this `start` and that this `start` did
    not itself launch or restart, and only when the theme's files can be
    written (`start` writes them to find out; otherwise it says the theme
    cannot be installed, and why). A Chrome this `start` launched gets the
    one warning that says why it has no theme: stopping it would end a
    working Chrome and give the same result.
- **Fallback:** `start --seed-colour`, for a profile that can't take the
  extension, writes the seed-colour prefs (`browser.theme.user_color2`)
  instead, giving muted colours. The extension's registration is then
  removed from the profile, because Chrome uses a registered theme
  extension and drops the seed colour (every one of claude-chrome's
  themes, see Installing it). With the flag the theme's files are neither
  written nor checked, so the registration goes whether or not they could
  be. The flag holds for that start: the next `start` without it installs
  the extension again. No such profile is known.

## Hosts

| Host kind | Desktop to nest in | Chrome profiles there | Expected mode |
|---|---|---|---|
| Laptop with a local desktop | yes | user's own | Xephyr in the desktop; copies |
| Desktop reached through Chrome Remote Desktop | Chrome Remote Desktop session | user's own | Xephyr in that session; copies; needs Xephyr installed |
| arm64 router, no GPU | none (another tool's VNC on `:42`) | none | own VNC on another display; fresh; tight limits |
| Headless server | none | stale copies only | own VNC; fresh |
| Cloud VM (later) | none | none | own VNC; fresh |

`claude-chrome doctor` reports, per host, what the chosen mode is missing.

## Error handling

- Every refusal names its fix. No retries hidden inside commands.
- A Chrome that is wrongly set up is refused, not repaired, while it runs.
  Settings change only while it is stopped.
- Validation that times out leaves Chrome running and exits 2, with the
  display access line.
- Discovery that meets an unreadable or locked directory reports it and
  carries on.

## Testing

- **Checklist.** The 136 Python tests are the port checklist. Each maps to a
  Go test or is marked obsolete, with the reason.
- **Unit tests,** table-driven:
  - config parsing, including old string-only `accounts` and unknown keys;
  - colour handling: hex parsing, xterm range, the reserved colour and its
    refusal in `accounts`, the theme manifest;
  - display choice, with faked environment, sessions and sockets;
  - guard decisions, from recorded hook JSON fixtures;
  - copy scrubbing, purpose rules, `adopt` refusals, host-limit arguments.
- **Integration on the laptop:**
  - real Xephyr and Chrome with a throwaway fresh profile in a test
    directory: launch, graceful close, logout guard;
  - own-VNC mode on a test display, including the refusal with an empty
    auth file.
- **Real extension validation** only against the already signed-in Chromes,
  with the user's agreement.
- **Per host:** `doctor`, then start and close a throwaway fresh Chrome
  (amd64 and arm64).
- **Parity:** Python and Go `status` side by side on the laptop before the
  plugin switches.

## Order of work

Each step is its own pull request.

0. **Spike (throwaway, done 2026-12-05):** the theme-extension install routes on the current
   Chrome.
1. **claude-profile:** config schema; `list`/`which --json`; `run` exporting
   `CLAUDE_CHROMES`; `doctor` checks.
2. **Colour consumers:** the status line, then the usage tracker. The latter
   is done by the session that owns it.
3. **`claude-chrome list`;** `chrome-profiles.py` then points to it.
4. **The `claude-chrome` launcher and guard** in Xephyr mode on the laptop.
   The dot-claude plugin's hooks call it, and the Python launcher is removed.
5. **Chrome Remote Desktop and own-VNC modes,** then installation host by
   host:
   - Xephyr on the Chrome Remote Desktop host;
   - an apt proxy remap for this repository on the router, before the
     package;
   - the headless server;
   - the second router when it is back online;
   - the cloud VM later.

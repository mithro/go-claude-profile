# Chromes config Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Pull request A of the claude-chrome design: claude-profile's config gains per-account colours, named Chromes per profile and a host `display` setting; `list`/`which --json`, `run` and `doctor` expose them.

**Architecture:** Two new small packages that the later `claude-chrome` binary will reuse: `internal/colour` (hex/xterm colours, the fallback palette, Chrome's `user_color2` value) and `internal/chromeproc` (finding running Chrome browser processes under an injectable `/proc`). `internal/config` parses and validates the new keys; `internal/cli` and `internal/launch` only read them.

**Tech Stack:** Go standard library only (`encoding/json`, `hash/fnv`, `net/url`).

**Spec:** `docs/superpowers/specs/2026-12-05-claude-chrome-design.md`, sections "Config" and "`claude-profile` changes". Background: `docs/superpowers/specs/2026-11-19-claude-profile-design.md`.

## Global Constraints

- Module `github.com/mithro/go-claude-profile`; no third-party dependencies.
- The loader keeps `DisallowUnknownFields`, including inside account objects.
- `accounts` entries: an email string, or `{"email", "color": {"light": "#rrggbb", "dark": "#rrggbb", "xterm": 16..255}}`; all three colour fields required when `color` is present.
- Chrome names follow the profile-name rule (`ValidProfileName`).
- User-data-dirs: account Chrome `~/.config/chrome-nested-<name>`, purpose Chrome `~/.config/chrome-purpose-<name>`.
- `display.mode` is `auto` (default), `xephyr` or `vnc`; `display.limits` uses the `session_limits` allowed list.
- `list --json` keeps `accounts` as a list of strings.
- Fallback palette xterm values: 141, 204, 220, 51, 170, 118 (the status line's existing list).
- `run` exports `CLAUDE_CHROMES` only; it starts nothing.
- Tests run only through `make test` (TMPDIR=./_tmp); never `/tmp`. `gofmt -w` every changed file.
- Public repository: example emails only (`me@example.com`, `claude@example.com`, `claude@example.org`), no real host names or home paths.
- Every commit message ends with a blank line then:

  ```
  Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>
  Claude-Session: https://claude.ai/code/session_01T8XQLwbu7e6kQ6Ha93F8K5
  ```

## File Structure

```
internal/colour/colour.go          Colour, ParseHex, Validate, ChromeUserColor, Palette, Fallback
internal/colour/colour_test.go
internal/chromeproc/chromeproc.go  Process, Scan(procRoot), ByUserDataDir
internal/chromeproc/chromeproc_test.go
internal/config/config.go          Account (string or object), Profile.Chromes
internal/config/chromes.go         Chrome, Display, their validation, UserDataDir, ColourFor
internal/config/chromes_test.go
internal/menu/menu.go              uses AccountEmails()
internal/launch/launch.go          Request.Chromes -> CLAUDE_CHROMES
internal/cli/list.go               account_details, profiles[].chromes, chromes
internal/cli/which.go              chromes, color
internal/cli/doctor.go             config load failure, unknown keys, Chrome account checks
README.md
```

---

### Task 1: `internal/colour`

**Files:** Create `internal/colour/colour.go`, `internal/colour/colour_test.go`.

**Interfaces — Produces:**

```go
type Colour struct {
	Light string `json:"light"`
	Dark  string `json:"dark"`
	Xterm int    `json:"xterm"`
}
func ParseHex(s string) (uint32, error)          // "#rrggbb" -> 0xrrggbb
func (c Colour) Validate() error                  // both hex valid, xterm 16..255; names the field
func ChromeUserColor(hex string) (int32, error)   // int32(0xFF000000 | rgb)
var Palette []Colour                              // xterm 141, 204, 220, 51, 170, 118
func Fallback(email string, taken []Colour) Colour
```

Palette (dark = the xterm index's own RGB, for dark backgrounds; light = a
darker shade of the same hue that reads on white):

| xterm | light | dark |
|---|---|---|
| 141 | `#7a52cc` | `#af87ff` |
| 204 | `#d6336c` | `#ff5f87` |
| 220 | `#a68a00` | `#ffd700` |
| 51  | `#008b8b` | `#00ffff` |
| 170 | `#a63ca6` | `#d75fd7` |
| 118 | `#4c9900` | `#87ff00` |

`Fallback` drops every palette entry that clashes with a `taken` colour
(same xterm, or a light/dark hex equal, ignoring case, to either of the
taken colour's), then picks `free[fnv1a32(lower(trim(email))) % len(free)]`.
If every entry clashes, it picks from the whole palette.

- [ ] **Step 1: Write the failing tests** — table-driven:
  - `TestParseHex`: `#2a78d6` -> `0x2a78d6`; `#ABCDEF` ok; rejects `2a78d6`, `#2a78d`, `#2a78d6f`, `#gggggg`, `""`.
  - `TestValidate`: ok case; `light` missing -> contains `light`; bad dark -> contains `dark`; xterm 15 and 256 and 0 -> contains `xterm`.
  - `TestChromeUserColor`: `#2a78d6` -> `-13993770`; `#000000` -> `-16777216`; `#ffffff` -> `-1`; bad hex -> error.
  - `TestPalette`: six entries, xterms `141 204 220 51 170 118` in order, each `Validate()`s.
  - `TestFallbackStable`: same email twice, and differently cased, give the same colour; result is a palette entry.
  - `TestFallbackDisjoint`: for each palette entry P, with `taken = [P]` the result for 50 emails never has P's xterm; with `taken = [{Light: strings.ToUpper(P.Dark), Dark: "#010101", Xterm: 17}]` never P.
  - `TestFallbackAllTaken`: `taken = Palette` still returns a palette entry.
- [ ] **Step 2:** `make test` — FAIL (package does not exist).
- [ ] **Step 3: Implement**

```go
var hexRE = regexp.MustCompile(`^#[0-9A-Fa-f]{6}$`)

func ParseHex(s string) (uint32, error) {
	if !hexRE.MatchString(s) {
		return 0, fmt.Errorf("%q is not a #rrggbb colour", s)
	}
	v, err := strconv.ParseUint(s[1:], 16, 32)
	return uint32(v), err
}

func (c Colour) Validate() error {
	if c.Light == "" { return errors.New("light is required") }
	if _, err := ParseHex(c.Light); err != nil { return fmt.Errorf("light: %w", err) }
	if c.Dark == "" { return errors.New("dark is required") }
	if _, err := ParseHex(c.Dark); err != nil { return fmt.Errorf("dark: %w", err) }
	if c.Xterm < 16 || c.Xterm > 255 {
		return fmt.Errorf("xterm: %d is not an xterm-256 colour from 16 to 255 (it is required)", c.Xterm)
	}
	return nil
}

func ChromeUserColor(hex string) (int32, error) {
	rgb, err := ParseHex(hex)
	if err != nil { return 0, err }
	return int32(0xFF000000 | rgb), nil
}

func Fallback(email string, taken []Colour) Colour {
	var free []Colour
	for _, p := range Palette {
		if !slices.ContainsFunc(taken, func(t Colour) bool { return clash(p, t) }) {
			free = append(free, p)
		}
	}
	if len(free) == 0 { free = Palette }
	h := fnv.New32a()
	h.Write([]byte(strings.ToLower(strings.TrimSpace(email))))
	return free[h.Sum32()%uint32(len(free))]
}

func clash(a, b Colour) bool {
	if a.Xterm == b.Xterm { return true }
	for _, x := range []string{a.Light, a.Dark} {
		for _, y := range []string{b.Light, b.Dark} {
			if y != "" && strings.EqualFold(x, y) { return true }
		}
	}
	return false
}
```

- [ ] **Step 4:** `make test` — PASS. **Step 5:** commit `colour: account colours, fallback palette, Chrome's user_color2`.

### Task 2: `accounts` entries may be objects with a colour

**Files:** Modify `internal/config/config.go`, `internal/config/config_test.go`, `internal/menu/menu.go`, `internal/menu/menu_test.go`, `internal/cli/list.go`.

**Interfaces — Produces:**

```go
type Account struct {
	Email string
	Color *colour.Colour // nil: no configured colour
}
func (a *Account) UnmarshalJSON(data []byte) error // string, or strict object
func (f *File) AccountEmails() []string
// File.Accounts becomes []Account
func IsUnknownField(err error) bool // err's message is the loader rejecting a key
```

- [ ] **Step 1: Failing tests** in `config_test.go`:
  - `TestLoadAccounts`: `["me@example.com", {"email": "claude@example.com", "color": {"light": "#eb6834", "dark": "#f07a4a", "xterm": 208}}]` gives two accounts, the first with `Color == nil`, the second with that colour; `AccountEmails()` is both emails.
  - `TestLoadRejects` gains: `"account unknown key"` `{"accounts": [{"email": "a@example.com", "colour": {}}]}` -> `unknown field "colour"`; `"color unknown key"` (`"shade"` inside color) -> `unknown field "shade"`; `"account no email"` `[{}]` -> `accounts[0]: email is required`; `"color missing xterm"` -> `accounts[0].color: xterm`; `"color bad hex"` light `"#12345"` -> `accounts[0].color: light`; `"account number"` `[5]` -> `cannot unmarshal`.
  - `TestIsUnknownField`: true for a load error of `{"x": 1}`, false for a limit error and nil.
  - `menu_test.go`: the `File` literal uses `[]config.Account{{Email: ...}}`.
- [ ] **Step 2:** `make test` — FAIL to compile.
- [ ] **Step 3: Implement**

```go
func (a *Account) UnmarshalJSON(data []byte) error {
	if t := bytes.TrimSpace(data); len(t) > 0 && t[0] == '"' {
		*a = Account{}
		return json.Unmarshal(t, &a.Email)
	}
	var raw struct {
		Email string         `json:"email"`
		Color *colour.Colour `json:"color"`
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&raw); err != nil {
		return fmt.Errorf("accounts: %w", err)
	}
	*a = Account{Email: raw.Email, Color: raw.Color}
	return nil
}
```

In `validate()`: for each `i, a`: empty email -> `accounts[%d]: email is required`; `a.Color != nil` -> `accounts[%d].color: %w` of `Validate()`. Menu and list iterate `AccountEmails()`.

- [ ] **Step 4:** PASS. **Step 5:** commit `config: accounts may carry a colour`.

### Task 3: `chromes`, `profiles.<name>.chromes`, `display`

**Files:** Create `internal/config/chromes.go`, `internal/config/chromes_test.go`; modify `config.go` (fields, validate, finish).

**Interfaces — Produces:**

```go
const (ChromeAccount = "account"; ChromePurpose = "purpose")
type Chrome struct {
	Account string         `json:"account"`
	Purpose string         `json:"purpose"`
	Hosts   []string       `json:"hosts"`
	Home    string         `json:"home"`
	Color   *colour.Colour `json:"color"`
}
func (c Chrome) Kind() string
func (c Chrome) UserDataDir(home, name string) string
type Display struct {
	Mode       string `json:"mode"`        // "auto" after Load
	Limits     Limits `json:"limits"`
	VNCDisplay *int   `json:"vnc_display"`
}
// File gains Chromes map[string]Chrome `json:"chromes"`, Display Display `json:"display"`.
// Profile gains Chromes []string `json:"chromes"`.
func (f *File) ChromeNames() []string                       // sorted
func (f *File) ProfileChromes(name string) []string         // never nil
func (f *File) ConfiguredColours() []colour.Colour          // accounts' then Chromes' (by name)
func (f *File) ColourFor(email string) (colour.Colour, string) // source "config" | "fallback"
```

Validation messages (each a `TestLoadRejects`-style case in `chromes_test.go`):

| Config | Error contains |
|---|---|
| `"chromes": {"Bad": {"account": "a@example.com"}}` | `chromes: invalid profile name "Bad"` |
| `"chromes": {"x": {}}` | `chromes.x: account is required` |
| `"chromes": {"x": {"account": "a@example.com", "hosts": ["a.com"]}}` | `chromes.x: hosts and home need purpose` |
| `... "home": "https://a.com/"` without purpose | `chromes.x: hosts and home need purpose` |
| purpose `"Discord"` | `chromes.x: invalid purpose "Discord"` |
| two Chromes with purpose `"d"` | `purpose "d" is used by both a and b` |
| hosts `[]` | `chromes.x: hosts is empty` |
| hosts each of `https://a.com`, `a.com:443`, `a.com/x`, `*.a.com`, `A.com`, `""`, `-a.com` | `is not a bare host name` |
| home `http://a.com/`, `a.com`, `https:///x`, `https://u@a.com/` | `is not an https URL` |
| color `{"light": "#fff", ...}` | `chromes.x.color: light` |
| chrome key `"colour"` | `unknown field "colour"` |
| `"profiles": {"w": {"chromes": ["nope"]}}` | `profiles.w.chromes: no Chrome named "nope"` |
| profile chromes `["a", "a"]` | `profiles.w.chromes: "a" is listed twice` |
| display mode `"x11"` | `display.mode: "x11" is not one of auto, xephyr, vnc` |
| display limits `{"Nice": "1"}` | `display.limits: "Nice" is not one of` |
| `vnc_display` -1 and 100 | `display.vnc_display: -1 is not from 0 to 99` |
| display key `"modes"` | `unknown field "modes"` |

Accepting tests:
- `TestLoadChromesExample`: the spec's example config loads; `Kind()`s, `ProfileChromes("default") == [claude-example-com discord]`, `ProfileChromes("nobody")` is `[]string{}`, `Display.Mode == "auto"`, `Display.Limits["CPUQuota"] == "25%"`, `VNCDisplay == nil`; with `"vnc_display": 51` it is 51.
- `TestUserDataDir`: `/home/u/.config/chrome-nested-claude-example-com` and `/home/u/.config/chrome-purpose-discord`.
- `TestColourFor`: configured account -> its colour, `"config"`, case-insensitive email; unconfigured -> `"fallback"`, equal to `colour.Fallback(email, f.ConfiguredColours())`, sharing no xterm with any configured colour (accounts' or a purpose Chrome's) when every palette xterm but one is configured.

Hosts regexp: `^(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)*[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`, at most 253 bytes. Home: `url.Parse` ok, `Scheme == "https"`, `Host != ""`, `User == nil`. Purpose names use the profile-name regexp.

- [ ] Steps: failing tests, `make test` FAIL, implement, PASS, commit `config: chromes, profiles' chromes and display`.

### Task 4: `internal/chromeproc`

**Files:** Create `internal/chromeproc/chromeproc.go`, `chromeproc_test.go`.

**Interfaces — Produces:**

```go
type Process struct {
	PID         int
	UserDataDir string // "" when not given
	DebugPort   int    // 0 when not given
	Display     string // DISPLAY from environ; "" when unreadable or unset
}
func Scan(procRoot string) ([]Process, error) // sorted by PID; error only if procRoot is unreadable
func ByUserDataDir(ps []Process, dir string) (Process, bool) // filepath.Clean comparison
```

A browser process: `/proc/<pid>/cmdline` (NUL-separated) whose argv[0] base name is one of `chrome`, `google-chrome`, `google-chrome-stable`, `google-chrome-beta`, `google-chrome-unstable`, `chromium`, `chromium-browser`, and which has no `--type=` argument. `--user-data-dir=` and `--remote-debugging-port=` are read in their `=` form only (Chrome's own parser accepts only that form).

- [ ] **Step 1: Failing test** `TestScan` with a fake tree under `t.TempDir()`:
  - `100`: `/opt/google/chrome/chrome --user-data-dir=/h/.config/chrome-nested-a --remote-debugging-port=9222`, environ `DISPLAY=:2`;
  - `101`: same binary with `--type=renderer` (excluded);
  - `102`: `/usr/lib/chromium/chromium --user-data-dir=/h/.config/chrome-purpose-d/` and no environ file (Display "");
  - `103`: `/usr/bin/bash`; `104`: empty cmdline (kernel thread); `self` and `abc` (non-numeric) ignored.
  Expect exactly 100 and 102. `ByUserDataDir(ps, "/h/.config/chrome-purpose-d")` finds 102 (trailing slash cleaned). `Scan` of a missing root errors.
- [ ] Steps: FAIL, implement, PASS, commit `chromeproc: find running Chrome browser processes`.

### Task 5: `list --json`

**Files:** Modify `internal/cli/list.go`, `internal/cli/list_test.go`.

```go
type accountOut struct {
	Email       string        `json:"email"`
	Color       colour.Colour `json:"color"`
	ColorSource string        `json:"color_source"`
}
type chromeOut struct {
	Name    string   `json:"name"`
	Kind    string   `json:"kind"`
	Account string   `json:"account"`
	Purpose string   `json:"purpose,omitempty"`
	Hosts   []string `json:"hosts,omitempty"`
	Home    string   `json:"home,omitempty"`
	Dir     string   `json:"dir"`
	Running bool     `json:"running"`
	PID     int      `json:"pid,omitempty"`
	Display string   `json:"display,omitempty"`
}
// listOutput gains AccountDetails []accountOut `json:"account_details"` and Chromes []chromeOut `json:"chromes"`.
// profileOut gains Chromes []string `json:"chromes"` (always present).
func buildList(w *world, procs []chromeproc.Process) listOutput
```

`cmdList` scans `d.ProcRoot` only when Chromes are configured, and warns (`cannot scan running Chromes: …`) on error.

- [ ] **Step 1: Failing tests:**
  - `TestListJSONKeys`: top-level keys now `account_details accounts chromes configs profiles`; profile keys gain `chromes`.
  - `TestListJSONChromes`: config with a coloured `claude@example.com`, plain `me@example.com`, the spec's two Chromes, profile `default` listing both; fake `proc/500` running `chrome --user-data-dir=<home>/.config/chrome-purpose-discord` with `DISPLAY=:3`. Check `accounts` is still `[]string`; `account_details` has `config` for claude@ and `fallback` for me@ (colour equals `cfg.ColourFor`); `profiles[default].chromes`; `chromes` golden: account Chrome `{name, kind: account, account, dir, running: false}` with exactly keys `account dir kind name running`, and discord `{…, purpose, hosts, home, running: true, pid: 500, display: ":3"}`.
- [ ] Steps: FAIL, implement, PASS, commit `list --json: account colours and Chromes`.

### Task 6: `which --json`

**Files:** Modify `internal/cli/which.go`, `which_test.go`.

`whichRow` gains `Chromes []string json:"chromes"` (always present, `[]` when none) and `Color *colour.Colour json:"color,omitempty"` (present when the account is known; `ColourFor(account)`).

- [ ] **Step 1: Failing tests:** `TestWhichJSONKeys` expectations gain `chromes` everywhere and `color` where `account` is non-empty; `TestWhichChromes`: profile `work` with `"chromes": ["c"]` and a coloured account gives `chromes == ["c"]` and that colour.
- [ ] Steps: FAIL, implement (a `w.row(p, …)` helper that fills both), PASS, commit `which --json: the profile's Chromes and its account's colour`.

### Task 7: `run` exports `CLAUDE_CHROMES`

**Files:** Modify `internal/launch/launch.go`, `launch_test.go`, `internal/cli/launcher.go`, `launcher_test.go`.

`launch.Request` gains `Chromes []string`. `Build` sets `CLAUDE_CHROMES=strings.Join(Chromes, ",")` when non-empty; when empty it removes an inherited `CLAUDE_CHROMES` (a session of another profile must not pass its list on). A config's `env` is applied afterwards, as for every other variable. `launchClaude` passes `w.cfg.ProfileChromes(p.Name)`.

- [ ] **Step 1: Failing tests:** `launch_test.go` table: `[a b]` -> `CLAUDE_CHROMES=a,b`; `nil` with inherited `CLAUDE_CHROMES=x` -> unset. `launcher_test.go`: `run --profile work` with `"profiles": {"work": {"chromes": ["discord", "claude-example-com"]}}` exec env has `CLAUDE_CHROMES=discord,claude-example-com`.
- [ ] Steps: FAIL, implement, PASS, commit `run: export CLAUDE_CHROMES`.

### Task 8: `doctor`

**Files:** Modify `internal/cli/doctor.go`, `setup_test.go` (doctor tests).

- A config load failure prints `FAIL  config: <error>` and exits 1, instead of stopping as a usage error. If `config.IsUnknownField(err)` it adds `      the config uses keys this claude-profile (<version>) doesn't know; upgrade the claude-profile package`.
  This covers an unknown Chrome in a profile and a malformed colour, which are load errors.
- After the config checks, one line per Chrome: `ok    chrome NAME (ACCOUNT)` or `FAIL  chrome NAME (ACCOUNT): its account is A, but profile P is B`. A profile's account is its configured `account`, else the one it is logged in to; profiles with neither are skipped. Comparison ignores case.

- [ ] **Step 1: Failing tests** (`TestDoctorConfig`, table-driven over config bodies): unknown key -> `FAIL  config:` + `upgrade the claude-profile package`; unknown Chrome -> `no Chrome named "nope"` and no upgrade line; bad colour -> `accounts[0].color: light`; Chrome account mismatch -> `FAIL  chrome discord (claude@example.org): its account is claude@example.org, but profile work is claude@example.com`; matching -> `ok    chrome discord`.
- [ ] Steps: FAIL, implement, PASS, commit `doctor: config newer than the binary, Chrome accounts`.

### Task 9: README

Document under Configuration: the account object form, `profiles.<name>.chromes`, `chromes.<name>.*`, `display.*`, the fallback palette; under "For other tools": `account_details`, profiles' `chromes`, the top-level `chromes`, `which --json`'s `chromes`/`color`, and `CLAUDE_CHROMES`. Commit `README: account colours, Chromes, display`.

### Finish

`make test vet fmt-check`; push; open the pull request; watch CI.

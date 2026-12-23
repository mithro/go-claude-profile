# Config Layers (stage 1: go-claude-profile) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A profile's managed settings come from an ordered list of
settings-shaped files; `doctor` reports and `apply` sets only the keys
those files name; `import`, `show --expected` and `config convert` exist.

**Architecture:** A new package `internal/layers` loads the listed files,
merges them by a rule per key, and compares or applies the result to a
decoded JSON object; it knows nothing of profiles. `internal/config`
reads three files (`config.base.json`, `config.host.json`,
`config.local.json`) in place of one and gives each profile its lists.
`internal/configs` keeps its job (what a profile should hold, how it
differs, making it right) and gets the settings and `.claude.json` parts
from `layers` in place of a live base directory.

**Tech Stack:** Go (the module's version), standard library only, as now.

**Spec:** `docs/superpowers/specs/2026-12-20-config-layers-design.md`.
Read it first; this plan does not repeat its reasons.

## Global Constraints

- CI is `test -z "$(gofmt -l .)"`, `go vet ./...`, `go test -race ./...`:
  all three pass at the end of every task, with one stated exception:
  after Task 5 and after Task 6 only the packages those tasks name
  compile, and the whole module is green again at the end of Task 7.
  Tasks 5, 6 and 7 are therefore done one after another with nothing
  between them.
- No new module dependency.
- `apply` and `doctor` never change, remove or reformat a key the
  configuration does not name.
- `.claude.json` is only ever written by the locked, key-by-key writer
  of `internal/configs/global.go` or by Claude Code's own commands. No
  whole-file write.
- No command prints a value under `env` or an MCP server's definition:
  `"(not shown)"` stands for it wherever one would appear.
- `~/.claude` (profile `default`, and any profile for which
  `profile.Profile.Reserved()` is true) is never checked and never
  written. `config convert` and `import` may read it.
- A listed file that does not exist is skipped; one that is a symbolic
  link to nothing, or does not parse, is an error.
- JSON `null` as a merged value means "must be absent from the profile".
- Commands that record something write `config.local.json` only.
- Never create files in `/tmp` in tests or scripts: use `t.TempDir()`.
- No American-style dates in text or comments.
- Small commits, one per step that says "Commit". Messages in the
  repository's style (`area: what changed`, see `git log --oneline -20`).

## Review Focus

1. A layer file gives the wrong shape for a merged key (`"env": "x"`,
   `"permissions": []`, `"hooks": {"Stop": {}}`): an error that names the
   file and the key, never a panic, and the profile is not applied.
   (Task 1.)
2. The profile's own `settings.json` has the wrong shape at a managed
   path (`"permissions": "x"`, `"permissions": {"allow": {}}`, `"env":
   []`): `doctor` reports it as differing and `apply` replaces that node
   only. (Task 2.)
3. A session rewrites `settings.json` between `apply`'s read and its
   write: nothing is written, the step is a failure that says to run
   `apply` again, and the session's change is not lost. (Task 6.)
4. A key whose name has a dot in it (an MCP server `my.server`, an env
   name is never one, a plugin `a.b@market`): `import` and `doctor` name
   it so that the name read back is the same key. (Task 3.)
5. `import` into a listed file that is a link into another checkout, and
   into one whose directory does not exist yet: the link stays a link
   and what it leads to is rewritten; the directory is made. (Task 10.)

---

## File structure

| File | Responsibility |
|---|---|
| `internal/layers/load.go` (new) | Read the listed files into layers |
| `internal/layers/rules.go` (new) | The merge-rule table |
| `internal/layers/merge.go` (new) | Merge layers into managed keys with their source |
| `internal/layers/compare.go` (new) | Drift between managed keys and an object; apply them to it |
| `internal/layers/path.go` (new) | `settings:a.b` key paths; get and set by path |
| `internal/layers/global.go` (new) | Which `.claude.json` keys a file may name |
| `internal/config/files.go` (new) | The three config files: paths, merging, the old form |
| `internal/config/lists.go` (new) | A profile's file lists and their built-in default |
| `internal/config/config.go`, `edit.go`, `spelling.go` | Schema changes; writes go to the local file |
| `internal/configs/configs.go`, `global.go`, `claudeai.go` | `Resolve` from layers; managed-only `Diff` and `ApplyFiles`; `.claude.json` scalars; MCP `null` |
| `internal/cli/configs.go`, `launcher.go`, `list.go`, `inventory.go`, `picker.go` | Callers of the above |
| `internal/cli/expected.go` (new) | `show --expected`, `--expected-global` |
| `internal/cli/importcmd.go` (new) | `import` |
| `internal/cli/convert.go` (new) | `config convert` |
| `internal/cli/helpers_test.go` | Fixture helpers that write the new files |

Decisions the spec left to the builder, made here:

- `settings.json` is re-serialised as today (`pretty`: two-space indent,
  keys sorted). Key order is not preserved.
- `exact` does not extend to settings.
- A key path is written with dots; a dot inside a name is `\.`, a
  backslash `\\`.

---

### Task 1: layers: load and merge

**Files:**
- Create: `internal/layers/load.go`, `rules.go`, `merge.go`
- Test: `internal/layers/load_test.go`, `merge_test.go`

**Interfaces:**
- Produces:

```go
package layers

// Kind says which of a profile's two files a layer is for.
type Kind int
const (
    Settings Kind = iota // settings.json
    Global               // .claude.json
)

// Layer is one listed file that exists. Name is the path as the list has it.
type Layer struct {
    Name   string
    Path   string         // absolute
    Values map[string]any // decoded with json.Number; null kept as nil
}

// ErrBrokenLink is in the error for a listed file that is a link to nothing.
var ErrBrokenLink = errors.New("a link that leads nowhere")

// Load reads the files of list, in order. A path is relative to root
// unless absolute or starting with ~/ (home). Missing: skipped.
func Load(root, home string, list []string) ([]Layer, error)

// Managed is the merged result. Values holds nil where a file says null.
type Managed struct {
    Kind   Kind
    Values map[string]any
    source map[string]string // Key(path) -> Layer.Name
}

// Source is the Name of the layer the value at path came from: the last
// layer that set that key, or for a member of a set the first that gave it.
func (m *Managed) Source(path []string) string

// Empty reports whether nothing is managed.
func (m *Managed) Empty() bool

// Merge merges layers in order by the rule of each key.
func Merge(kind Kind, ls []Layer) (*Managed, error)
```

- The rule table (`rules.go`), keyed by path pattern where `*` is any one
  name. Anything else, and everything of kind `Global` but `mcpServers`,
  is `replace`:

| Rule | Settings paths |
|---|---|
| by entry | `env`, `enabledPlugins`, `extraKnownMarketplaces`, `modelSettings`, `modelSettings.*`, `sandbox`, `permissions`, `hooks` |
| set | `permissions.allow`, `permissions.deny`, `permissions.ask`, `permissions.additionalDirectories`, `deniedMcpServers`, `allowedMcpServers`, `enabledMcpjsonServers`, `disabledMcpjsonServers`, `hooks.*` |
| by entry | Global: `mcpServers` |

`hooks.*` as a set is the spec's hooks rule: an event's matcher groups,
two the same when `Equal` as JSON. `func ruleFor(kind Kind, path []string) rule`
is unexported; `IsSet(kind, path) bool` and `IsByEntry(kind, path) bool`
are exported for the later tasks.

- `func Equal(a, b any) bool`: moved here from `internal/configs`
  (numbers by value); `configs.Equal` becomes a one-line wrapper.

- [ ] **Step 1: Write the failing tests for `Load`**

`load_test.go`, each in `t.TempDir()`:

```go
func TestLoadSkipsMissingKeepsOrder(t *testing.T)   // list a.json, gone.json, b.json -> Names [a.json b.json]
func TestLoadBrokenLinkIsAnError(t *testing.T)      // os.Symlink("nowhere", "x.json") -> errors.Is(err, ErrBrokenLink), message has "x.json"
func TestLoadFollowsALink(t *testing.T)             // link to a real file -> its values, Name is the listed path
func TestLoadNotAnObject(t *testing.T)              // file `[1]` and file `{` -> error naming the file
func TestLoadTildeAndAbsolute(t *testing.T)         // "~/x.json" read from home, "/abs/y.json" as is
func TestLoadKeepsNullAndNumbers(t *testing.T)      // {"a":null,"n":1.0} -> Values["a"]==nil present, Values["n"]==json.Number("1.0")
func TestLoadADirectoryIsAnError(t *testing.T)      // a listed path that is a directory -> error naming it
```

- [ ] **Step 2: Run them; they fail to compile**

Run: `go test ./internal/layers/`
Expected: FAIL, `undefined: Load`

- [ ] **Step 3: Implement `load.go`**

`os.Lstat` first: not there -> skip; a symlink whose `os.Stat` fails ->
`fmt.Errorf("%s: %w", name, ErrBrokenLink)`. Decode with `UseNumber` into
`map[string]any`; trailing data after the object is an error.

- [ ] **Step 4: Run them; they pass**

Run: `go test ./internal/layers/ -run TestLoad`
Expected: PASS

- [ ] **Step 5: Write the failing tests for `Merge`**

`merge_test.go`, with a helper `layer(name, json string) Layer`:

```go
func TestMergeReplace(t *testing.T) {
    // a: {"model":"opus","statusLine":{"type":"command","command":"x"}}
    // b: {"model":"sonnet","statusLine":{"type":"command"}}
    // Values["model"]=="sonnet"; statusLine is b's whole object (no "command"); Source(["model"])=="b"
}
func TestMergeByEntry(t *testing.T) {
    // a: {"env":{"A":"1","B":"2"}}  b: {"env":{"B":"3","C":null}}
    // env == {"A":"1","B":"3","C":nil}; Source(["env","A"])=="a", (["env","B"])=="b", (["env","C"])=="b"
}
func TestMergeNested(t *testing.T) {
    // a: {"modelSettings":{"m":{"x":1,"y":2}}}  b: {"modelSettings":{"m":{"y":3}}}
    // m == {"x":1,"y":3}
    // a: {"permissions":{"defaultMode":"plan","allow":["A"]}}  b: {"permissions":{"allow":["B","A"]}}
    // defaultMode "plan"; allow ["A","B"] (first occurrence keeps its place)
}
func TestMergeHooks(t *testing.T) {
    // a: {"hooks":{"Stop":[G1]}}  b: {"hooks":{"Stop":[G1,G2],"PreToolUse":[G3]}}
    // Stop == [G1,G2]; PreToolUse == [G3]; Source(["hooks","Stop"]) == "a"
}
func TestMergeNullOverValueAndBack(t *testing.T) {
    // a model "x", b model null -> Values["model"]==nil and present
    // a null, b "y" -> "y"
    // a {"env":{"A":"1"}}, b {"env":null} -> Values["env"]==nil (the whole key must be absent)
}
func TestMergeGlobal(t *testing.T) {
    // kind Global: a {"mcpServers":{"p":{"type":"http","url":"u"}},"theme":"dark"}
    //              b {"mcpServers":{"q":null,"p":{"type":"http","url":"v"}}}
    // p is b's whole definition; q nil; theme "dark"
}
func TestMergeWrongShape(t *testing.T) {
    // each is an error whose text has the layer's Name and the key:
    // {"env":"x"}  {"permissions":[]}  {"permissions":{"allow":{}}}  {"hooks":{"Stop":{}}}  Global {"mcpServers":[]}
}
func TestMergeEmpty(t *testing.T) // no layers -> Empty() is true, Values non-nil
```

- [ ] **Step 6: Run them; they fail**

Run: `go test ./internal/layers/ -run TestMerge`
Expected: FAIL, `undefined: Merge`

- [ ] **Step 7: Implement `rules.go` and `merge.go`**

Recursive: at each path, by the rule, replace, merge maps (recursing into
entries whose own path has a rule), or union lists by `Equal`. Record the
source at every leaf set and at every set as a whole. A `null` at a
by-entry key replaces the whole key with nil.

- [ ] **Step 8: Run the package's tests; they pass**

Run: `go test -race ./internal/layers/`
Expected: PASS

- [ ] **Step 9: Move `Equal` and commit**

Move `Equal` and `isZero` (with their tests) from
`internal/configs/configs.go` to `internal/layers/equal.go`; leave
`func Equal(a, b any) bool { return layers.Equal(a, b) }` in `configs`.

Run: `gofmt -l . ; go vet ./... ; go test -race ./...`
Expected: no output from gofmt, PASS

```bash
git add internal/layers internal/configs
git commit -m "layers: load the listed files and merge them by a rule per key"
```

---

### Task 2: layers: drift and apply

**Files:**
- Create: `internal/layers/compare.go`
- Test: `internal/layers/compare_test.go`

**Interfaces:**
- Consumes: `Managed`, `IsSet`, `IsByEntry`, `Equal` (Task 1).
- Produces:

```go
// What a drift is.
const (
    Missing = "missing"                       // managed with a value, not in the object
    Differs = "differs"
    Present = "present, and must be absent"   // managed as null
    Lacks   = "lacks a member"                // a set without one of its managed members
)

// Drift is one managed key that an object does not have as managed.
type Drift struct {
    Path   []string
    What   string
    Source string // Managed.Source of the key (of the member, for Lacks)
    // Have and Want are the two values (Want the missing member, for
    // Lacks); both nil for a Secret one.
    Have, Want any
    Secret bool
}

// Secret reports whether a value at path may hold a token: anything
// under env (Settings), and anything under mcpServers.<name> (Global).
func Secret(kind Kind, path []string) bool

// Diff lists where have is not as m manages it, in key order. A nil have
// is an empty object.
func Diff(m *Managed, have map[string]any) []Drift

// Apply returns a copy of have with every managed key as m has it, and
// the drifts it mended. Keys m does not name are the same values.
func Apply(m *Managed, have map[string]any) (map[string]any, []Drift)
```

Comparison descends exactly as far as the rule table does: a by-entry
key is compared entry by entry, a set member by member, everything else
whole with `Equal`. An empty object at a by-entry key in `have` with
nothing managed under it is no drift.

- [ ] **Step 1: Write the failing tests**

```go
func TestDiffNothingManagedIsNoDrift(t *testing.T) // m empty, have {"model":"x","env":{"A":"1"}} -> none
func TestDiffScalar(t *testing.T) {
    // m model "opus" from layer "b":
    //   have {}              -> {Path [model], What Missing, Source "b", Want "opus"}
    //   have {"model":"x"}   -> Differs, Have "x", Want "opus"
    //   have {"model":"opus","other":1} -> none
}
func TestDiffNull(t *testing.T) {
    // m model nil: have {"model":"x"} -> Present, Have "x"; have {} -> none
    // m env.A nil: have {"env":{"A":"1","B":"2"}} -> one drift, Path [env A], Secret true, Have nil
}
func TestDiffByEntryLeavesOthersAlone(t *testing.T) {
    // m env.A "1": have {"env":{"A":"1","MINE":"x"}} -> none
    // have {"env":{"MINE":"x"}} -> Missing at [env A], Secret, Want nil
}
func TestDiffSetContainsAtLeast(t *testing.T) {
    // m permissions.allow ["A","B"]: have allow ["B","Z"] -> one Lacks, Path [permissions allow], Want "A"
    // have allow ["Z","B","A"] -> none (order and extras are the profile's)
}
func TestDiffHooks(t *testing.T) // m hooks.Stop [G1]: have Stop [G2] -> Lacks G1; have Stop [G2,G1] -> none
func TestDiffWrongShapeInProfile(t *testing.T) {
    // m env.A "1": have {"env":[]}                  -> Differs at [env]
    // m permissions.allow ["A"]: have {"permissions":"x"}        -> Differs at [permissions]
    // m permissions.allow ["A"]: have {"permissions":{"allow":{}}} -> Differs at [permissions allow]
    // none of them panics
}
func TestDiffGlobal(t *testing.T) {
    // m mcpServers.p def, mcpServers.q nil, theme "dark"
    // have {"mcpServers":{"q":{...},"mine":{...}},"theme":"light","userID":"u"}
    // -> Missing [mcpServers p] Secret; Present [mcpServers q] Secret; Differs [theme] Have "light" Want "dark"
}
func TestApply(t *testing.T) {
    // m: model "opus", env.A "1", env.GONE nil, permissions.allow ["A"], hooks.Stop [G1], cleanupPeriodDays nil
    // have: {"model":"x","env":{"GONE":"1","MINE":"2"},"permissions":{"allow":["Z"],"defaultMode":"plan"},
    //        "hooks":{"Stop":[G2]},"cleanupPeriodDays":30,"theme":"dark"}
    // out: {"model":"opus","env":{"A":"1","MINE":"2"},"permissions":{"allow":["Z","A"],"defaultMode":"plan"},
    //       "hooks":{"Stop":[G2,G1]},"theme":"dark"}
    // len(Diff(m, out)) == 0; have itself is unchanged (deep); the returned drifts equal Diff(m, have)
}
func TestApplyRemovesAnEmptiedMap(t *testing.T) // m env.A nil, have {"env":{"A":"1"}} -> out has no "env" key
func TestApplyWrongShape(t *testing.T)          // the three wrong shapes of TestDiffWrongShapeInProfile -> out is as managed, Diff(m,out) empty
```

- [ ] **Step 2: Run them; they fail**

Run: `go test ./internal/layers/ -run 'TestDiff|TestApply'`
Expected: FAIL, `undefined: Diff`

- [ ] **Step 3: Implement `compare.go`**

One recursive walk shared by `Diff` and `Apply` (`Apply` builds the copy
as it goes). A set member is appended at the end. A map that `Apply`
empties by removing managed-absent entries is itself removed.

- [ ] **Step 4: Run the package's tests; they pass**

Run: `go test -race ./internal/layers/`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add internal/layers
git commit -m "layers: the drift between managed keys and an object, and applying them"
```

---

### Task 3: layers: key paths and the `.claude.json` rules

**Files:**
- Create: `internal/layers/path.go`, `internal/layers/global.go`
- Test: `internal/layers/path_test.go`, `global_test.go`

**Interfaces:**
- Produces:

```go
// ParseKey reads "settings:env.FOO" or "global:mcpServers.my\.server".
// The part before the colon is "settings" or "global".
func ParseKey(s string) (Kind, []string, error)

// Key writes a path as ParseKey reads it, without the "kind:" part.
func Key(path []string) string

// KindName is "settings" or "global".
func (k Kind) String() string

// Get is the value at path in obj; ok is false when it is not there.
func Get(obj map[string]any, path []string) (v any, ok bool)

// Set puts v at path in obj, making the objects on the way. It is an
// error when something on the way is not an object.
func Set(obj map[string]any, path []string, v any) error

// CheckGlobal says whether a .claude.json layer may hold what it does:
// mcpServers (an object of objects or nulls), and any other top-level
// key whose value is a string, a number, a boolean or null. The error
// names the first key refused, and why.
func CheckGlobal(values map[string]any) error
```

`CheckGlobal` always refuses `projects`, `oauthAccount`, `userID`,
`hasCompletedOnboarding` and `lastOnboardingVersion` (the first-run marks
are derived, not declared), by name, whatever their value.

- [ ] **Step 1: Write the failing tests**

```go
func TestParseKey(t *testing.T) {
    // "settings:model"                      -> Settings, [model]
    // "settings:modelSettings.claude-opus-5-5.autoCompactWindow" -> 3 parts
    // "global:mcpServers.my\\.server"       -> Global, [mcpServers my.server]
    // "settings:a\\\\b"                     -> [a\b]
    // errors: "model" (no kind), "other:x", "settings:", "settings:a..b", "settings:a.", "settings:a\\"
}
func TestKeyRoundTrip(t *testing.T) // for [[env FOO] [mcpServers my.server] [a\b c]]: ParseKey("settings:"+Key(p)) gives p back
func TestGetSet(t *testing.T) {
    // Get on {"env":{"A":"1"}} [env A] -> "1", true; [env B] -> false; [model x] with model a string -> false
    // Set on {} [env A] "1" -> {"env":{"A":"1"}}
    // Set on {"env":"x"} [env A] -> error naming env
}
func TestCheckGlobal(t *testing.T) {
    // ok: {"mcpServers":{"p":{"type":"http"},"q":null},"theme":"dark","autoUpdates":false,"n":1,"gone":null}
    // refused, error has the key: {"projects":{}} {"oauthAccount":{}} {"userID":"u"} {"hasCompletedOnboarding":true}
    //                             {"tipsHistory":{}} {"list":[]} {"mcpServers":{"p":"x"}} {"mcpServers":[]}
}
```

- [ ] **Step 2: Run them; they fail**

Run: `go test ./internal/layers/ -run 'TestParseKey|TestKey|TestGetSet|TestCheckGlobal'`
Expected: FAIL

- [ ] **Step 3: Implement `path.go` and `global.go`**

- [ ] **Step 4: Run them; they pass. Then make `Merge` call `CheckGlobal`**

`Merge(Global, ls)` returns `CheckGlobal`'s error with the layer's Name
before it, for the first layer that fails. Add to `merge_test.go`:

```go
func TestMergeGlobalRefusesState(t *testing.T) // layer "h" {"projects":{}} -> error containing "h" and "projects"
```

Run: `go test -race ./internal/layers/`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add internal/layers
git commit -m "layers: key paths, and which .claude.json keys a file may name"
```

---

### Task 4: config: three files, and the old one still launches

**Files:**
- Create: `internal/config/files.go`
- Modify: `internal/config/config.go` (`Path`, `Load`, `File`),
  `internal/config/edit.go` (`edit`)
- Test: `internal/config/files_test.go`; adjust `edit_test.go`

**Interfaces:**
- Produces:

```go
// The three files, in the order they are merged, and the old single one.
const (
    BaseFile   = "config.base.json"
    HostFile   = "config.host.json"
    LocalFile  = "config.local.json"
    LegacyFile = "config.json"
)

// Dir is ~/.config/claude-profile (XDG_CONFIG_HOME honoured as now).
func Dir(env map[string]string, home string) string

// Path is the file commands write: Dir/config.local.json.
func Path(env map[string]string, home string) string

// Load reads the three files beside path (path names the local one) and
// merges them. None of them there and a config.json there: that file is
// read in its old form and File.Legacy is set.
func Load(path, home string) (*File, error)

// On File:
Dir    string `json:"-"` // the directory the files are in
Legacy bool   `json:"-"` // read from config.json: configs are not usable
```

Merging is done on the decoded JSON of the three files, before the one
strict decode into `File`:

| Keys | Rule |
|---|---|
| `profiles`, `configs`, `chromes`, `extra_profiles`, `session_limits`, `display`; and inside one profile or config, `slice_limits`, `session_limits`, `links` | by entry, then by key |
| `ignore_profiles`, `configs.*.plugins`, `configs.*.trusted_folders` | union, first occurrence keeps its place |
| `accounts` | by address, without case: a later entry replaces the earlier in its place |
| everything else (`settings_files`, `global_files`, `profiles.*.chromes` among them) | the later file's value |

`_comment` is dropped from each file before merging. An error from a
file names that file. A file that is a link to nothing is an error
(`errors.Is(err, layers.ErrBrokenLink)`).

- [ ] **Step 1: Write the failing tests** (`files_test.go`)

```go
func TestPathIsTheLocalFile(t *testing.T)   // Path(env, home) ends "/claude-profile/config.local.json"
func TestLoadNoFilesIsDefaults(t *testing.T) // as today's missing config.json
func TestLoadMergesBaseHostLocal(t *testing.T) {
    // base:  {"session_limits":{"MemoryMax":"8G","TasksMax":"100"},"ignore_profiles":["a"],
    //         "profiles":{"work":{"account":"w@example.com"}},"accounts":["a@example.com",{"email":"b@example.com","color":"red"}]}
    // host:  {"session_limits":{"MemoryMax":"32G"},"ignore_profiles":["b","a"]}
    // local: {"profiles":{"work":{"chromes":["x"]}},"chromes":{"x":{...a valid one...}},"accounts":[{"email":"B@example.com","color":"blue"}]}
    // MemoryMax 32G, TasksMax 100; ignore [a b]; work has account and chromes; accounts [a@…, b@… blue] in that order
}
func TestLoadErrorNamesTheFile(t *testing.T)      // host file `{"nope":1}` -> error contains "config.host.json"
func TestLoadBrokenLinkIsAnError(t *testing.T)    // config.host.json -> nowhere
func TestLoadLegacy(t *testing.T) {
    // only config.json: {"accounts":["a@example.com"],"profiles":{"work":{"config":"mine"}},
    //   "configs":{"mine":{"from":"default","settings":{"model":"x"},"claude_md":"~/x.md","plugins":["p@m"]}}}
    // loads; Legacy true; Accounts as given; ProfileConf("work").Config == "mine"
}
func TestLegacyIgnoredOnceANewFileExists(t *testing.T) // config.json and config.local.json `{}` -> Legacy false, no accounts
func TestNewFilesRefuseOldKeys(t *testing.T)           // config.local.json with configs.mine.from -> error naming configs.mine.from and "config convert"
```

- [ ] **Step 2: Run them; they fail**

Run: `go test ./internal/config/ -run 'TestPath|TestLoad|TestLegacy|TestNewFiles'`
Expected: FAIL

- [ ] **Step 3: Implement `files.go`; change `Path` and `Load`**

For the old form, `Template` keeps three fields that only `config.json`
may use: `From string`, `Settings map[string]json.RawMessage`,
`ClaudeMD string` (their tags unchanged). `validateTemplate` refuses a
non-empty one unless the file is the legacy one, with
`"%s.from: no longer a key; run claude-profile config convert"` (and the
same for `settings`; `claude_md` moves to the profile in Task 5).

- [ ] **Step 4: Make `edit` write the local file**

`edit(path, …)` reads and rewrites `path` alone (the local file) in its
ordered form, and judges the result by `Load` of the three with the new
text in the local one's place. When `File.Legacy` is set it rewrites
`config.json` as it does today (Task 7 turns that into a refusal).
A key the change sets that only the base or host file has is created in
the local file. Add to `edit_test.go`:

```go
func TestEditWritesOnlyTheLocalFile(t *testing.T) {
    // base has profiles.work.account; SetProfileConfig(local, home, "work", "mine") with configs.mine in base
    // -> base's bytes unchanged; local is {"_comment":…,"profiles":{"work":{"config":"mine"}}}; Load gives both
}
func TestEditLegacyStillWritesConfigJSON(t *testing.T) // only config.json there: it is the file rewritten, no local file is made
```

- [ ] **Step 5: Run everything; mend the tests that wrote `config.json`**

The fixtures of `internal/config`, `internal/cli` (`fixture.config`),
`internal/chromecli` and `internal/chrome/...` write the configuration
to `config.Path(...)`: they now write the local file with no other
change. Tests whose configs use `from` or `settings` keep passing in
this task only because their fixture writes `config.json` by name: make
`fixture.config` in `internal/cli/helpers_test.go` write `config.json`
when the body has `"from"` and the local file otherwise, with a comment
that Task 7 removes the first case.

Run: `gofmt -l . ; go vet ./... ; go test -race ./...`
Expected: no output from gofmt, PASS

- [ ] **Step 6: Commit**

```bash
git add internal
git commit -m "config: three files merged base, host, local; commands write the local one"
```

---

### Task 5: config: a profile's file lists; `from` and `default` go

**Files:**
- Create: `internal/config/lists.go`
- Modify: `internal/config/config.go`, `spelling.go`
- Test: `internal/config/lists_test.go`; port `config_test.go`

**Interfaces:**
- Produces:

```go
// On Profile:
SettingsFiles []string `json:"settings_files"`
GlobalFiles   []string `json:"global_files"`
ClaudeMD      *string  `json:"claude_md"` // a file; "" for none; nil for the default

// On File:
DefaultConfig string `json:"default_config"`

// DefaultConfigName is the config whose files a profile with no config
// recorded gets.
const DefaultConfigName = "base"

// Lists is what a profile's managed files are read from.
type Lists struct {
    Config   string   // the config whose own keys apply: "" for none
    Settings []string // as written; relative ones are to File.Dir
    Global   []string
    ClaudeMD string   // "" for none
}

// ListsFor is the lists of profile, were its config configName ("" for
// the one recorded). The profile's own lists if its entry has them, else
// the six built-in ones.
func (f *File) ListsFor(profile, configName string) Lists

// StartingConfig is as now, but ends with DefaultConfig and then ""
// (no config can be chosen) in place of "default".
func (f *File) StartingConfig(name, account string) string
```

The built-in default for a profile `P` whose config is `C` (recorded or
given, else `DefaultConfigName`); `Global` the same with `claude.` for
`settings.`; `ClaudeMD` `configs/C/CLAUDE.md`:

```
configs/C/settings.base.json   configs/C/settings.host.json   configs/C/settings.local.json
profiles/P/settings.base.json  profiles/P/settings.host.json  profiles/P/settings.local.json
```

With config `clean` all three are empty. `Lists.Config` is `C` only when
`ConfigNamed(C)` is true (a profile with nothing recorded and no config
called `base` has files and no config).

Removed: `ConfigDefault`; the built-in `default` config (`ConfigNamed`,
`ConfigNames`, `validateTemplate`, `spelling.go`); `Template.FromDir`.
`ConfigNames()` is `clean`, then the file's by name. A profile's
`config` may not be `"default"` any more than any other unknown name,
and `default` stays refused as a config's own name (message:
`configs: "default" names ~/.claude and cannot be a config`), so that
an old command line fails loudly and does not find a new config.

Validation added: every entry of `settings_files` and `global_files` is
a non-empty path with no control character; `profiles.default` may have
none of `config`, `settings_files`, `global_files`, `claude_md` (message:
`profiles.default: ~/.claude is Claude Desktop's and is not managed`);
`default_config` names a config (`clean` too).

- [ ] **Step 1: Write the failing tests** (`lists_test.go`)

```go
func TestListsDefault(t *testing.T) {
    // profiles.evampire.config "wafer-space", configs.wafer-space {}:
    // ListsFor("evampire","") == Lists{Config:"wafer-space",
    //   Settings: [configs/wafer-space/settings.base.json … profiles/evampire/settings.local.json] (the six, in order),
    //   Global: the six with claude., ClaudeMD: "configs/wafer-space/CLAUDE.md"}
}
func TestListsNoConfigRecorded(t *testing.T)  // no entry for "x", no config base -> Config "", Settings start configs/base/…
func TestListsGivenConfigWins(t *testing.T)   // recorded "a"; ListsFor(p, "b") uses b
func TestListsOwnListReplacesWhole(t *testing.T) {
    // profiles.p {"config":"a","settings_files":["shared/x.json"]} -> Settings ["shared/x.json"]; Global still the default six of a
}
func TestListsClean(t *testing.T)             // config clean -> no files, ClaudeMD ""
func TestListsClaudeMD(t *testing.T)          // "claude_md":"" -> ""; "claude_md":"~/x.md" -> home-expanded
func TestStartingConfig(t *testing.T) {
    // config named as the profile -> it; as the account -> it; else default_config "base"; none set -> ""
}
func TestValidateLists(t *testing.T) {
    // errors: settings_files [""], global_files ["a\nb"], profiles.default.config, profiles.default.settings_files,
    //         default_config "nope", profiles.p.config "default", configs.default {}
}
```

- [ ] **Step 2: Run them; they fail**

Run: `go test ./internal/config/ -run 'TestLists|TestStartingConfig|TestValidateLists'`
Expected: FAIL

- [ ] **Step 3: Implement**

- [ ] **Step 4: Port `config_test.go`, `spelling_test.go`, `edit_test.go`**

Every test config that has `"from"` loses that key; a test that was
about `from`, `settings` or the built-in `default` config is deleted or
rewritten for the legacy file (`TestLoadLegacy` covers reading it).

Run: `go test -race ./internal/config/`
Expected: PASS. (`internal/configs` and `internal/cli` do not compile
until Tasks 6 and 7: run only this package here.)

- [ ] **Step 5: Commit**

```bash
git add internal/config
git commit -m "config: a profile lists its settings files; from and the default config are gone"
```

---

### Task 6: configs: what a profile should hold comes from its lists

**Files:**
- Modify: `internal/configs/configs.go`, `claudeai.go`, `exact.go`
- Test: `internal/configs/*_test.go` (ported), new `internal/configs/layers_test.go`

**Interfaces:**
- Consumes: `layers.Load`, `Merge`, `Diff`, `Apply`, `Managed`, `Drift`,
  `Key`, `Secret`; `config.File.ListsFor`, `Lists`.
- Produces:

```go
// Resolve works out what profile should hold now, were its config
// configName ("" for the one recorded).
func Resolve(cfg *config.File, home, profile, configName string) (*Expected, error)

// On Expected: Settings changes type; Base and Lookup go.
Settings *layers.Managed // the managed keys of settings.json
Global   *layers.Managed // the managed keys of .claude.json, mcpServers among them
MCP      map[string]any  // Global's mcpServers: a definition, or nil for "must be absent"
Lists    config.Lists
// Unmanaged is set when none of the listed files exists and the profile
// has no config: nothing is compared.
Unmanaged bool

// On Difference:
Source string // the listed file the expected value comes from; "" when it is not from one
```

What `Resolve` does, in order:

1. `lists := cfg.ListsFor(profile, configName)`; load and merge both
   lists (`root` is `cfg.Dir`). An error is returned with the profile's
   name before it.
2. The config's own keys, when `lists.Config != ""`: each of `plugins`
   is added as `enabledPlugins.<id> = true` unless a listed file names
   that entry (source `"config <name>: plugins"`); `claude_ai`
   (`claudeAI`), `exact`, `links`, `trusted_folders` as today.
3. `CLAUDE.md`: `lists.ClaudeMD` read if it exists (`HasClaudeMD`); a
   link to nothing is an error. When it does not exist the profile's
   `CLAUDE.md` is not managed: add `ClaudeMDManaged bool` to `Expected`,
   and `Diff` and `ApplyFiles` leave `CLAUDE.md` alone when it is false.
4. Plugins (`e.plugins`): from the merged `enabledPlugins` entries that
   are `true`, sources from the merged `extraKnownMarketplaces` only.
   The lookup in a base's `plugins/known_marketplaces.json` is removed;
   `where` in `whyNoSource` is `"one of the profile's settings files"`.
5. `firstRun` as today (read from `~/.claude.json`).

`Diff`'s settings part becomes: one `Difference{Kind: KindSettings}` per
`layers.Diff(e.Settings, have)` drift, with `Key: layers.Key(d.Path)`,
`What: d.What`, `Source: d.Source`, and `Have`/`Want` `pretty` of the
two values unless `d.Secret`. `Difference.Name()` for `KindSettings` is
`"settings.json " + Key`; `Entry` is no longer set. The "not a JSON
object" and "a link, not a copy" differences stay. The `KindExtraMCP`
and MCP comparisons read `e.MCP` as before, plus: a server managed as
`nil` that the profile has is
`Difference{Kind: KindMCP, What: "present, and must be absent"}`.

`applyFiles`' settings part becomes: `out, mended := layers.Apply(e.Settings, have)`;
when `mended` is non-empty (or the file is a link or not an object) the
file is replaced by `pretty(out)`, keeping the old one as
`settings.json.before-apply` on the first pass as today, through
`replaceIf` with a check that the file's size and modification time are
what they were when it was read: if not, nothing is written and the
error is `ErrChangedUnder` (new, exported:
`errors.New("settings.json was changed while it was being applied: run apply again")`).
The `Change` has `Have: pretty(shownObject(have))` and
`Want: pretty(shownObject(out))`, where `shownObject` hides `env` values
as `shown` does now.

`ForProfile` (connectors): the entries it works out are added to a copy
of `e.Settings` as members of the `deniedMcpServers` set (source
`"config <name>: claude_ai"`). `connectorDiffs` also reports a connector
the config allows that `have` denies
(`What: "denied, and the config allows it"`), and `applyFiles` takes
such an entry out of `out` before writing: the connector entries are the
one part of a set that is managed exactly.

- [ ] **Step 1: Add the fixture helper and the new tests** (`layers_test.go`)

```go
// tree makes a config directory in t.TempDir(): files maps a path under
// it to its content. It returns the *config.File that Load gives.
func tree(t *testing.T, home string, files map[string]string) *config.File

func TestResolveDefaultLists(t *testing.T) {
    // config.local.json: {"profiles":{"work":{"config":"base"}},"configs":{"base":{"plugins":["p@m"]}}}
    // configs/base/settings.base.json: {"model":"opus","env":{"A":"1"}}
    // configs/base/settings.host.json: {"env":{"A":"2"}}
    // profiles/work/settings.local.json: {"model":"sonnet"}
    // configs/base/claude.base.json: {"mcpServers":{"playwright":{"type":"http","url":"http://127.0.0.1:26271/mcp"},"gone":null}}
    // e.Settings.Values: model "sonnet", env.A "2", enabledPlugins {"p@m":true}
    // e.Settings.Source([model]) == "profiles/work/settings.local.json"
    // e.MCP == {"playwright":{…},"gone":nil}
}
func TestResolveBrokenLink(t *testing.T)      // configs/base/settings.host.json -> nowhere: errors.Is(err, layers.ErrBrokenLink), message has "work"
func TestResolveUnmanaged(t *testing.T)       // profile with no entry, no files -> Unmanaged true, Diff gives none
func TestResolveClaudeMDOnlyWhenThere(t *testing.T) // no configs/base/CLAUDE.md -> ClaudeMDManaged false; Diff says nothing of the profile's CLAUDE.md; ApplyFiles leaves it
func TestDiffNamesTheSource(t *testing.T) {
    // profile settings.json {"model":"x","mine":1}: one difference, Name() "settings.json model", Source "profiles/work/settings.local.json"
    // nothing about "mine"
}
func TestDiffHidesEnv(t *testing.T)           // env.A differs -> Have and Want nil
func TestApplyFilesKeepsUnmanagedKeys(t *testing.T) {
    // profile settings.json {"model":"x","mine":1,"env":{"OWN":"y"}} -> after: model "sonnet", mine 1, env {"A":"2","OWN":"y"}
    // settings.json.before-apply holds the old text; a second ApplyFiles returns no change
}
func TestApplyFilesNull(t *testing.T)         // a listed file {"cleanupPeriodDays":null}; profile has 30 -> removed; "mine" stays
func TestApplyFilesChangedUnder(t *testing.T) {
    // a hook var beforeSettingsRename (as beforeGlobalRename) rewrites settings.json with another key:
    // err is ErrChangedUnder; the file holds what the hook wrote; no .before-apply was made
}
func TestDiffMCPMustBeAbsent(t *testing.T)    // .claude.json has "gone" -> KindMCP, What "present, and must be absent"
func TestConnectorAllowedButDenied(t *testing.T) // config allows Gmail, settings deny "claude.ai Gmail" -> a difference; ApplyFiles removes that entry and keeps a non-connector entry
```

- [ ] **Step 2: Run them; they fail to compile**

Run: `go test ./internal/configs/`
Expected: FAIL (compile)

- [ ] **Step 3: Rework `Resolve`, `Expected`, `Diff`, `applyFiles`, `ForProfile`**

Delete `fromBase`, `finish`'s settings loop, `sameSettings`, `valueDiff`,
`Lookup`, and `Expected.Base`. `SettingsJSON` goes (callers use
`pretty`).

- [ ] **Step 4: Port the existing tests of the package**

Each test that made a base directory and a config with `from` and
`settings` is rewritten on `tree`: the base's `settings.json` content
becomes `configs/<name>/settings.base.json`, its `mcpServers` become
`configs/<name>/claude.base.json`, the config's `settings` become
`configs/<name>/settings.local.json`. Tests of behaviour that no longer
exists are deleted, with the reason in the commit message: a base read
live, a profile as a base (`ownBase`), `"not in the config"` for a
settings key, marketplaces taken from `known_marketplaces.json`, a
`null` that drops a key from a config, `CLAUDE.md` removed because "the
config gives none".

Run: `go test -race ./internal/configs/`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add internal/configs
git commit -m "configs: what a profile should hold comes from its listed files, and only named keys are compared and set"
```

---

### Task 7: cli: apply, doctor, new, list, picker and inventory on the new model

**Files:**
- Modify: `internal/cli/configs.go`, `launcher.go`, `list.go`,
  `inventory.go`, `picker.go`, `helpers_test.go`
- Test: the package's tests, ported; new cases in `configs_test.go`,
  `doctor_test.go`

**Interfaces:**
- Consumes: `configs.Resolve(cfg, home, profile, configName)`,
  `Expected.Unmanaged`, `Difference.Source`, `configs.ErrChangedUnder`,
  `config.File.Legacy`, `StartingConfig`.
- Produces: `func (w *world) resolveFor(profile, configName string) (*configs.Expected, error)`
  in place of `resolveConfig(name)`; fixture helper
  `func (f *fixture) layer(path, body string)` writing a file under the
  config directory.

Behaviour:

- **apply**: `resolveFor(p.Name, name)`. `ownBase` and its message go.
  A profile with no config recorded and none given may still be applied
  when its lists give files (nothing is recorded); the "has no config
  recorded" refusal is kept only when `Expected.Unmanaged`. The headline
  says `to its settings files` in place of `to config NAME` when there
  is no config. `ErrChangedUnder` is a failure line, not a fatal error.
  `File.Legacy` refuses with the `config convert` message, exit 2.
- **doctor** (`doctorConfigs`): every profile that is not reserved and
  not ignored is checked, not only those with a config recorded.
  `Unmanaged`: `note  profile X: none of its settings files exists, so
  nothing is checked`. An error from `resolveFor` (a broken link, a file
  that does not parse, a refused `.claude.json` key, an unknown config)
  is that profile's FAIL line with the error. Each difference line ends
  with ` (from SOURCE)` when `Source` is set. `File.Legacy` is one FAIL:
  `config.json is in the old form: run claude-profile config convert`,
  and no profile is checked. `doctorNoConfig` is removed.
- **every command that records something** (`config.edit`): with
  `File.Legacy` it changes nothing and returns
  `errors.New("config.json is in the old form: run claude-profile config convert")`.
  Launching, `list`, `sessions`, `monitor` and the picker's reading
  still work on the old file.
- **new**: `StartingConfig` giving `""` is a usage error:
  `no config for profile NAME: name one with --config (configs: …), or set default_config`.
- **list**: the `configs` section prints each config's name and what it
  carries (`pickerConfigs`' text without `from …`); `clean` is
  `nothing managed`.
- **picker**: `pickerConfigs` starts with `clean`; no `default` row.
- **inventory**: `checkAgainst` uses `resolveFor`; where it read
  `e.Settings[...]` it reads `e.Settings.Values[...]`.

- [ ] **Step 1: Write the new failing tests**

```go
// configs_test.go
func TestApplySetsOnlyManagedKeys(t *testing.T) {
    // f.layer("configs/base/settings.base.json", `{"model":"opus"}`); profile work with config base and
    // settings.json {"model":"x","autoCompactWindow":1000000}
    // apply work -> exit 0; settings.json has model opus and autoCompactWindow 1000000
}
func TestApplyDryRunHidesEnv(t *testing.T)   // a layer sets env.TOKEN "s3cret": stderr of apply --dry-run has "(not shown)" and not "s3cret"
func TestApplyDefaultStillRefused(t *testing.T) // apply default -> exit 2, ~/.claude/settings.json untouched even with configs/base files present
func TestApplyLegacyRefused(t *testing.T)    // only config.json -> exit 2, stderr names config convert
// doctor_test.go
func TestDoctorNamesTheSource(t *testing.T)  // stdout has "settings.json model: differs (from configs/base/settings.base.json)"
func TestDoctorBrokenLink(t *testing.T)      // configs/base/settings.host.json -> nowhere: "FAIL  profile work" with the path; exit 1
func TestDoctorChecksAProfileWithNoConfig(t *testing.T) // no profiles entry, configs/base/settings.base.json exists -> it is checked
func TestDoctorUnmanagedIsANote(t *testing.T)
func TestDoctorLeavesDefaultAlone(t *testing.T) // ~/.claude/settings.json differs from base: only the existing reserved note
func TestDoctorLegacy(t *testing.T)
func TestLegacyStillLaunches(t *testing.T)   // only config.json (with a config that has from): run --profile work execs claude as before
func TestLegacyRefusesToRecord(t *testing.T) // colour ACCOUNT --next -> exit 1 with the config convert message; config.json's bytes unchanged
// launcher / new
func TestNewWithNoConfigToStartFrom(t *testing.T) // no default_config, no config named as the profile -> exit 2 with the message above
func TestNewUsesDefaultConfig(t *testing.T)       // default_config "base" -> the profile is recorded with config base in config.local.json
```

- [ ] **Step 2: Run them; the package does not compile**

Run: `go test ./internal/cli/`
Expected: FAIL (compile)

- [ ] **Step 3: Make the changes above**

- [ ] **Step 4: Port the package's tests**

`fixture.config` always writes the local file (the `"from"` case of
Task 4 goes). Each test config loses `from`; `"settings": {…}` in a
config becomes `f.layer("configs/NAME/settings.base.json", …)`; a test
that gave a base in `~/.claude` puts that content in
`configs/base/settings.base.json` and `claude.base.json` and records
`"config": "base"`. Tests of removed behaviour are deleted as in Task 6.

Run: `gofmt -l . ; go vet ./... ; go test -race ./...`
Expected: no output from gofmt, PASS

- [ ] **Step 5: Commit**

```bash
git add internal
git commit -m "apply, doctor, new, list: profiles are checked against their settings files"
```

---

### Task 8: `.claude.json`: plain keys, and servers that must be absent

**Files:**
- Modify: `internal/configs/global.go`, `internal/cli/configs.go`
- Test: `internal/configs/global_test.go`, `internal/cli/configs_test.go`

**Interfaces:**
- Consumes: `Expected.Global`, `Expected.MCP`.
- Produces:
  - `const KindGlobal = "global"`: a top-level key of `.claude.json`
    other than `mcpServers` that is not as managed.
    `Difference.Name()` is `".claude.json " + Key`.
  - unexported `setValue(obj []byte, key string, value []byte) ([]byte, error)`
    and `removeKey(obj []byte, key string) ([]byte, error)` beside
    `setTrue`: they change one top-level member of the object's text and
    no other byte.

`globalDiffs` adds one `KindGlobal` difference per `layers.Diff(e.Global, global)`
drift whose path does not start with `mcpServers` (source and values as
in Task 6). `ApplyGlobal` and `writeGlobal` mend them with `setValue`
(`value` is the JSON of the managed scalar) and `removeKey` (managed
`nil`), under the same lock and the same checks as the first-run marks.

In `applyConfig`, a server with `e.MCP[name] == nil` that the profile
has is removed with `claude mcp remove --scope user NAME`, after its
definition is kept with `configs.KeepMCP` (as for an exact config's
extras; the same message), and is a failure with the shared-file text
when `.claude.json` is a link. The loop that adds servers skips nil
entries. An exact config's "extra" servers are those with no entry in
`e.MCP` at all.

- [ ] **Step 1: Write the failing tests**

```go
// global_test.go
func TestSetValueTouchesNothingElse(t *testing.T) {
    // obj: "{\n  \"userID\": \"u\",\n  \"theme\": \"light\",\n  \"n\": 1.0\n}\n"
    // setValue(obj,"theme",`"dark"`) == the same text with "light" -> "dark" and nothing else changed
    // setValue(obj,"autoUpdates",`false`) adds one member; every earlier byte up to the last member is the same
    // removeKey(obj,"theme") parses to {"userID":"u","n":1.0} and keeps "1.0" as written
    // removeKey(obj,"absent") == obj
}
func TestApplyGlobalScalars(t *testing.T) {
    // claude.base.json {"theme":"dark","autoUpdates":null}; .claude.json {"theme":"light","autoUpdates":true,"oauthAccount":{…}}
    // Diff: two KindGlobal differences; ApplyGlobal mends both; oauthAccount's bytes are unchanged; Diff then gives none
}
func TestApplyGlobalSharedFile(t *testing.T) // .claude.json a link -> ErrSharedFile, nothing written
// internal/cli/configs_test.go
func TestApplyRemovesAServerThatMustBeAbsent(t *testing.T) {
    // claude.host.json {"mcpServers":{"playwright-stealth":null}}; the profile has it
    // apply runs `claude mcp remove --scope user playwright-stealth`; mcp-servers.before-apply.json holds its definition; no add-json for it
}
func TestApplyAddsADeclaredServer(t *testing.T) // claude.base.json gives playwright; the profile lacks it -> add-json with the definition on stdin, never in argv
```

- [ ] **Step 2: Run them; they fail**

Run: `go test ./internal/configs/ ./internal/cli/ -run 'TestSetValue|TestApplyGlobal|TestApplyRemovesAServer|TestApplyAddsADeclared'`
Expected: FAIL

- [ ] **Step 3: Implement**

- [ ] **Step 4: Run everything**

Run: `gofmt -l . ; go vet ./... ; go test -race ./...`
Expected: no output from gofmt, PASS

- [ ] **Step 5: Commit**

```bash
git add internal
git commit -m "apply, doctor: plain .claude.json keys, and MCP servers that must be absent"
```

---

### Task 9: `show --expected`

**Files:**
- Create: `internal/cli/expected.go`
- Modify: `internal/cli/sessions.go` (`cmdShow`: the two flags)
- Test: `internal/cli/expected_test.go`

**Interfaces:**
- Consumes: `w.resolveFor`, `Expected.Settings`, `Expected.Global`,
  `layers.Secret`.
- Produces: `show --expected PROFILE` prints the managed settings as one
  JSON object (`pretty`), `show --expected-global PROFILE` the managed
  `.claude.json` keys. Every value for which `layers.Secret` is true is
  the string `"(not shown)"` (a `null` stays `null`). Both together, or
  either with `--json`, is a usage error. Exit 0; an error from
  `resolveFor` is exit 1 with the error.

- [ ] **Step 1: Write the failing tests**

```go
func TestShowExpected(t *testing.T) {
    // layers give model "opus", env {"TOKEN":"s3cret","GONE":null}, permissions.allow ["A"]
    // stdout parses to {"model":"opus","env":{"TOKEN":"(not shown)","GONE":null},"permissions":{"allow":["A"]}}
    // "s3cret" is nowhere in stdout or stderr
}
func TestShowExpectedGlobal(t *testing.T) // mcpServers.p def, q null, theme "dark" -> {"mcpServers":{"p":"(not shown)","q":null},"theme":"dark"}
func TestShowExpectedUsage(t *testing.T)  // both flags; --expected --json -> exit 2
func TestShowExpectedDefault(t *testing.T) // show --expected default -> exit 2: ~/.claude is not managed
```

- [ ] **Step 2: Run; fail. Step 3: Implement. Step 4: Run all; pass.**

Run: `go test -race ./internal/cli/ -run TestShowExpected` then `go test -race ./...`
Expected: FAIL before, PASS after

- [ ] **Step 5: Commit**

```bash
git add internal/cli
git commit -m "show: --expected and --expected-global print what a profile is managed to have"
```

---

### Task 10: `import`

**Files:**
- Create: `internal/cli/importcmd.go`
- Modify: `internal/cli/complete.go` (the command's name and flags)
- Test: `internal/cli/import_test.go`

**Interfaces:**
- Consumes: `layers.ParseKey`, `Key`, `Get`, `Set`, `CheckGlobal`,
  `layers.Load`, `config.File.ListsFor`, `configs.Diff`,
  `configs.MCPServers`.
- Produces: `claude-profile import [--file PATH] [--for PROFILE] [--drift] PROFILE [KEY...]`,
  registered as
  `"copy a profile's value of a key into its settings files: import [--file PATH] [--for PROFILE] [--drift] PROFILE [KEY...]"`.

Behaviour:

- KEY is `settings:PATH` or `global:PATH`. The value is read from the
  profile's `settings.json` or `.claude.json`. A key the profile does
  not have is an error for that key (`PROFILE has no settings:PATH`);
  nothing is written for any key when one fails.
- The file written is, for each kind, the last entry of that kind's list
  (`ListsFor(profile, "")`), or `--file PATH`, which must be one of the
  entries of the list of the kind of every KEY given (compared as
  written, and as cleaned absolute paths); otherwise
  `PATH is not one of PROFILE's settings files (they are: …)`, exit 2.
- The file is read if it exists (`{}` if not), the values are `Set` at
  their paths, a `global` file must then pass `CheckGlobal`, and it is
  written as `pretty` JSON through a temporary file beside the file it
  leads to: a link stays a link. Missing directories are made (0755); a
  new file is 0600 when any value written is `layers.Secret`, else 0644;
  an existing file keeps its mode.
- `--drift` takes no KEY: for every `KindSettings`, `KindGlobal` and
  `KindMCP` difference of the profile whose drift is `Differs` or
  `Present` (and, for a set, nothing: `Lacks` is never imported), the
  profile's value is imported at that key (`Present` imports the value
  the profile has, so the `null` is overridden for this profile). For
  each `Missing` and `Lacks` it prints
  `not imported: KEY is missing from the profile; apply puts it back`.
- Output on stdout, one line per key: `FILE: KIND:KEY` and nothing of
  the value.
- `--for OTHER` writes into OTHER's files in place of PROFILE's: the
  default file and the list `--file` is checked against are OTHER's.
  That is how a value is taken from one profile for another. `~/.claude`
  (`default`) may be read this way and has no files of its own, so
  importing from it without `--for` is a usage error, and `--for
  default` is refused. Not with `--drift`.

- [ ] **Step 1: Write the failing tests**

```go
func TestImportIntoTheLastFile(t *testing.T) {
    // profile work (config base), settings.json {"model":"sonnet","env":{"TOKEN":"s3cret"}}
    // import work settings:model settings:env.TOKEN -> exit 0
    // profiles/work/settings.local.json == {"env":{"TOKEN":"s3cret"},"model":"sonnet"}, mode 0600
    // stdout has "profiles/work/settings.local.json: settings:model" and not "s3cret"; doctor then reports no difference for either
}
func TestImportFile(t *testing.T)           // --file configs/base/settings.base.json -> written there; a key already in it is replaced, others kept
func TestImportFileNotListed(t *testing.T)  // --file elsewhere.json -> exit 2, nothing written
func TestImportThroughALink(t *testing.T) {
    // configs/base/settings.base.json is a link to <tmp>/checkout/settings.base.json
    // after import --file …: it is still a link; the checkout's file has the key
}
func TestImportMakesTheDirectory(t *testing.T) // profiles/work/ does not exist -> made
func TestImportGlobal(t *testing.T)         // global:mcpServers.my\.server -> claude.local.json {"mcpServers":{"my.server":{…}}}, mode 0600
func TestImportGlobalRefused(t *testing.T)  // global:oauthAccount -> exit 1, error names oauthAccount, nothing written
func TestImportMissingKey(t *testing.T)     // settings:nope with settings:model -> exit 1, the file is not written at all
func TestImportDrift(t *testing.T) {
    // base gives model "opus", env.A "1", permissions.allow ["A"]; profile has model "sonnet", no env.A, allow ["Z"]
    // import --drift work: local file gets {"model":"sonnet"} only; stdout has the two "not imported" lines
    // doctor then reports env.A and the allow member, not model
}
func TestImportFromDefault(t *testing.T)    // import --for work --file profiles/work/settings.local.json default settings:model -> written; ~/.claude untouched (mtime and bytes)
func TestImportDefaultNeedsFor(t *testing.T) // import default settings:model -> exit 2
```

- [ ] **Step 2: Run; fail. Step 3: Implement. Step 4: Run all; pass.**

Run: `go test -race ./internal/cli/ -run TestImport` then `gofmt -l . ; go vet ./... ; go test -race ./...`
Expected: FAIL before, PASS after

- [ ] **Step 5: Commit**

```bash
git add internal/cli
git commit -m "import: copy a profile's value of a key into one of its settings files"
```

---

### Task 11: `config convert`

**Files:**
- Create: `internal/cli/convert.go`, `internal/config/legacy.go`
- Test: `internal/cli/convert_test.go`

**Interfaces:**
- Consumes: `config.Load` (`File.Legacy`), `config.LegacyFile`,
  `layers.CheckGlobal`, `configs.MCPServers`, `configs.LinkDirs`.
- Produces:
  - `config.ReadLegacy(dir, home string) (*File, []byte, error)`: the
    old file's `File` (with `Template.From`, `Settings`, `ClaudeMD`
    filled) and its bytes.
  - `claude-profile config convert [--dry-run]`, registered as
    `"config"` with the one sub-command `convert`:
    `"turn an old config.json into settings files: config convert [--dry-run]"`.

What it writes, all as real files under `config.Dir`, refusing (exit 1,
nothing written) if any of `config.base.json`, `config.host.json`,
`config.local.json`, `configs/` or `profiles/` is already there:

1. `configs/base/settings.local.json`: `~/.claude/settings.json` as it
   is now, plus `extraKnownMarketplaces` entries for every marketplace
   in `~/.claude/plugins/known_marketplaces.json` that it does not list.
   `configs/base/claude.local.json`: `{"mcpServers": …}` from
   `~/.claude.json` (0600). `configs/base/CLAUDE.md`: a copy of
   `~/.claude/CLAUDE.md` if there is one.
2. For each old config `N`:
   `configs/N/settings.local.json` holding its `settings` (a `null`
   stays `null`; an `enabledPlugins` or `extraKnownMarketplaces` entry
   that is `null` stays `null`); its `claude_md` file copied to
   `configs/N/CLAUDE.md`.
3. `config.local.json`: the old file without each config's `from`,
   `settings` and `claude_md`, with `"default_config": "base"`, a
   `configs.base` entry whose `links` has one entry per entry of
   `~/.claude`'s four link directories (target: the real path;
   `skills/synced` left out), and, for every profile whose old config
   had `from` `default` (the built-in `default` config too), explicit
   lists: `base`'s three files, then `N`'s three, then the profile's
   three (and the same for `global_files`), with `"config": "N"`
   (`"base"` for one that had the built-in `default`). A profile whose
   config had `from: "clean"` gets no lists (the default six of `N`). A
   config made from another profile or a directory is not converted:
   one line says so and names it, and its profiles keep `"config": "N"`
   with the default lists.
4. `config.json` is renamed `config.json.before-convert`.

It prints each file written, then
`run claude-profile doctor, then move what should be shared into rcfiles`.
`--dry-run` prints the same list and writes nothing.

- [ ] **Step 1: Write the failing tests**

```go
func TestConvert(t *testing.T) {
    // ~/.claude/settings.json {"model":"opus","enabledPlugins":{"a@m":true}}; ~/.claude.json mcpServers {"playwright":{…}};
    // ~/.claude/CLAUDE.md "hello"; ~/.claude/skills/x -> /real/x; known_marketplaces.json {"m":{"source":{"source":"github","repo":"o/r"}}}
    // config.json: accounts […], session_limits {…},
    //   configs {"ws":{"from":"default","settings":{"model":"sonnet","cleanupPeriodDays":null},"plugins":["p@m"],"trusted_folders":["~/w"]},
    //            "bare":{"from":"clean"}},
    //   profiles {"work":{"config":"ws"},"old":{"config":"default"},"b":{"config":"bare"},"none":{}}
    // after: exit 0; config.json gone, config.json.before-convert has its bytes;
    // configs/base/settings.local.json has model opus, the plugin, extraKnownMarketplaces.m;
    // configs/base/claude.local.json has playwright, mode 0600; configs/base/CLAUDE.md "hello";
    // configs/ws/settings.local.json == {"cleanupPeriodDays":null,"model":"sonnet"};
    // Load: no error, Legacy false, default_config "base", configs.base.links {"skills/x":"/real/x"},
    //   ListsFor("work","").Settings == base's three, ws's three, work's three; ListsFor("old","").Config == "base";
    //   ListsFor("b","").Settings == the default six of bare; session_limits and accounts as before
    // `doctor` afterwards: the profile "work", whose settings.json is what the old apply would have written, has no difference
}
func TestConvertDryRun(t *testing.T)        // nothing on disk changes; stdout lists the files
func TestConvertRefusesTwice(t *testing.T)  // config.local.json there -> exit 1, nothing changed
func TestConvertNoOldFile(t *testing.T)     // exit 1: there is no config.json to convert
func TestConvertFromAProfile(t *testing.T)  // configs.x.from "work": a line naming x; the rest is converted
func TestConvertLeavesClaudeAlone(t *testing.T) // every file under ~/.claude and ~/.claude.json: same bytes and mtime after
```

- [ ] **Step 2: Run; fail. Step 3: Implement. Step 4: Run all; pass.**

Run: `go test -race ./internal/cli/ -run TestConvert` then `gofmt -l . ; go vet ./... ; go test -race ./...`
Expected: FAIL before, PASS after

- [ ] **Step 5: Commit**

```bash
git add internal
git commit -m "config convert: an old config.json becomes settings files, once"
```

---

### Task 12: README, completion, and the spec's status

**Files:**
- Modify: `README.md` (`## Configs` and its sub-sections, `## Configuration`,
  the table under "The name `default`", "What `~/.claude` is for"),
  `internal/cli/complete.go` and its tests, `internal/cli/cli.go`
  (help text if it lists commands by hand),
  `docs/superpowers/specs/2026-12-20-config-layers-design.md` (status line)

**Interfaces:**
- Consumes: every command of Tasks 7 to 11, as built.

- [ ] **Step 1: Rewrite `## Configs` in the README**

It must cover, each with a short example: the three config files and
which one commands write; the file lists and the built-in default of
six; missing against broken link; the merge rules (the spec's table);
the three states of a key (`value`, nothing, `null`); `global_files` and
which `.claude.json` keys are allowed; `doctor`'s source; `apply`;
`import` (`--file`, `--drift`, `--for`); `show --expected`;
`config convert` and what to do after it; that `~/.claude` is not
managed. Remove every mention of `from`, of the built-in `default`
config and of `"settings"` inside a config. Add an "Upgrading" entry:
after the upgrade, launching works as before, `doctor` fails with the
`config convert` line until it is run.

- [ ] **Step 2: Completion**

`import`, `config` and `convert`, and the flags `--file`, `--drift`,
`--for`, `--expected`, `--expected-global`, complete as the other
commands and flags do. Extend the existing completion tests with one
case each.

- [ ] **Step 3: Check the README against the program**

Run every command the new README text shows, in a scratch home made as
the CLI tests make one (a test `TestReadmeConfigsExamples` in
`internal/cli` that runs them through `fixture.run` and checks exit
codes is the way), and correct whichever is wrong.

Run: `gofmt -l . ; go vet ./... ; go test -race ./...`
Expected: no output from gofmt, PASS

- [ ] **Step 4: Spec status and commit**

Change the spec's status line to
`Status: stage 1 built (go-claude-profile); stages 2 and 3 not started.`

```bash
git add README.md internal docs
git commit -m "README: configs are settings files a profile lists"
```

---

## After the last task

Not part of any task: push the branch, open the pull request, have it
reviewed by an independent reviewer with the checkout, the diff, the
pull request and a shell (the repository owner's rule), wait for CI, and
merge only then. The release (a tag, which CI turns into packages) and
stages 2 and 3 of the spec are separate pieces of work, each with its own
plan.

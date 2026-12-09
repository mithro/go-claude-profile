# Session actions, plan A: go-tmux-saver learns profiles and flags

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** `claude-suspend` and `claude-resume` (go-tmux-saver) handle sessions in any Claude config directory, keep a session's flags across a suspend, can suspend one pane and report in JSON, and can resume at once (for a restart).

**Architecture:** The process table learns each `claude` process's `CLAUDE_CONFIG_DIR`, so the registry is read where that Claude writes it. A new package `internal/claudeargs` works out which of a Claude command line's arguments are worth starting it with again. The placeholder carries them after `--` and resumes through `claude-profile run` when that is installed, else through `claude` with the session's config directory.

**Tech Stack:** Go, standard library only; tmux control mode through `tmuxctl.Transport`; tests with `tmuxctl.Fake` and fixture `/proc` trees.

**Spec:** `go-claude-profile/docs/superpowers/specs/2026-12-08-session-actions-design.md` ("What changes in go-tmux-saver").

**Repository:** `mithro/go-tmux-saver`, cloned at `~/github/mithro/go-tmux-saver`. It has no CLAUDE.md: work on a branch in `.worktrees/<branch>` (add `.worktrees/` to `.git/info/exclude`, not to a tracked file), one pull request for this plan, merged after CI and an independent review. Run tests with `make test-sandboxed` (this host has a live tmux server).

## Global Constraints

- Standard library only (as now).
- Command lines typed into a pane are shell-quoted with `shellArgQuote` and start with a space (kept out of history).
- `claude-resume <uuid>` stays the first two words of the placeholder's command line: `procs.resumeRe` and claude-profile's `sessions.FindSuspended` find suspended sessions by it.
- A pane is never typed into unless `promptBlocker` says it is safe, and Claude is never killed: unchanged.
- A Claude that is not started from `~/.claude` (`CLAUDE_CONFIG_DIR` set) is resumed with the same `CLAUDE_CONFIG_DIR`; one started from `~/.claude` is resumed without it (Claude Code reads `~/.claude.json` only when the variable is absent).
- No secret is written to a command line: flags are copied from Claude's own command line, which is already visible in `/proc`.

## Review Focus

1. A session started with a prompt (`claude "fix the bug"`): the prompt must not be sent again on resume. Test in Task 2.
2. A session started with `--resume X` or `-c`: neither is passed on (the new `--resume <id>` names it). Test in Task 2.
3. A flag with a quote or a space in its value (`--append-system-prompt "it's"`): the typed command line re-parses to the same argv. Test in Task 3.
4. A Claude in `~/.claude-work` whose registry is `~/.claude-work/sessions`: found, and resumed in that directory. Test in Task 1 and Task 4.
5. `--pane` naming a pane with no Claude, or a placeholder already: reported as skipped in JSON, exit 0. Test in Task 3.

---

### Task 1: The process table knows each Claude's config directory

**Files:**
- Modify: `internal/procs/procs.go` (`Proc`, `Scan`)
- Modify: `internal/procs/claude.go` (`ClaudeRegistry`)
- Modify: `internal/cli/claude_suspend.go:405`, `internal/cli/save.go:323` (registry construction)
- Test: `internal/procs/procs_test.go`, `internal/procs/resolve_test.go`

**Interfaces:**
- Produces: `Proc.ConfigDir string` (the `CLAUDE_CONFIG_DIR` of a process whose comm is `claude`, "" when unset or not Claude); `ClaudeRegistry{Home string}` replacing `{Dir string}`, with `SessionFor(p Proc)` reading `<p.ConfigDir or Home/.claude>/sessions/<pid>.json`; `func ConfigDirs(home string) []string` (`home/.claude` and every `home/.claude-*` directory, sorted).

- [ ] **Step 1: Write the failing tests**
  - `TestScanReadsClaudeConfigDir`: a fixture `/proc` with a `claude` process whose `environ` holds `CLAUDE_CONFIG_DIR=/h/.claude-work\0` and a `bash` with the same; `Scan` gives the Claude `ConfigDir == "/h/.claude-work"` and the bash `""`.
  - `TestRegistryFollowsConfigDir`: registry files under `home/.claude-work/sessions/<pid>.json` and none under `home/.claude`; a `Proc{Comm:"claude", ConfigDir: home+"/.claude-work"}` resolves; the same pid with `ConfigDir ""` does not.
  - `TestConfigDirs`: `home/.claude`, `home/.claude-a`, `home/.claude-b`, a file `home/.claude.json`: returns the three directories only.
- [ ] **Step 2: Run** `make test-sandboxed GOTESTFLAGS='-run "TestScanReadsClaudeConfigDir|TestRegistryFollowsConfigDir|TestConfigDirs" ./internal/procs'`. Expected: FAIL (fields and function undefined).
- [ ] **Step 3: Implement.** `Scan` reads `environ` only for comm `claude` (cheap); an unreadable `environ` leaves `ConfigDir` "". Update both registry constructions to `procs.ClaudeRegistry{Home: home}`.
- [ ] **Step 4: Run** `make test-sandboxed GOTESTFLAGS='./internal/procs ./internal/cli'`. Expected: PASS.
- [ ] **Step 5: Commit** `procs: a Claude's registry is read in its own config directory`.

### Task 2: Which of Claude's arguments to start it with again

**Files:**
- Create: `internal/claudeargs/claudeargs.go`
- Test: `internal/claudeargs/claudeargs_test.go`

**Interfaces:**
- Produces: `func Replay(args []string) []string`: from a Claude command line's arguments (without argv[0]), the ones to pass again after `--resume <id>`.

Rules, in order, parsing as Claude's own option parser does:
- Dropped with their value: `--resume`/`-r`, `--session-id`, `--from-pr`; dropped alone: `--continue`/`-c`, `--fork-session`, `--print`/`-p`, `--version`/`-v`, `--help`/`-h`. `--resume=X` forms likewise.
- Value-taking flags keep their value: `--model`, `--fallback-model`, `--permission-mode`, `--settings`, `--setting-sources`, `--append-system-prompt`, `--system-prompt`, `--agent`, `--agents`, `--output-format`, `--input-format`, `--name`/`-n`, `--debug-file`, `--max-turns`. Variadic (take every following argument not starting with `-`): `--add-dir`, `--mcp-config`, `--allowed-tools`, `--allowedTools`, `--disallowed-tools`, `--disallowedTools`, `--plugin-dir`, `--betas`.
- Any other `-x`/`--x` (unknown, or a switch such as `--dangerously-skip-permissions`, `--verbose`, `--ide`) is kept alone; an `--x=v` is kept whole.
- A positional argument (the prompt), and everything after `--`, is dropped.

- [ ] **Step 1: Write the failing table test** `TestReplay` with at least:
  - `["--model","opus","--dangerously-skip-permissions","fix it"]` → `["--model","opus","--dangerously-skip-permissions"]`
  - `["-r","0b6f…uuid","--add-dir","/a","/b","-c"]` → `["--add-dir","/a","/b"]`
  - `["--resume=x","--settings=/s.json","-p","q"]` → `["--settings=/s.json"]`
  - `["--verbose","--","--model","x"]` → `["--verbose"]`
  - `["--append-system-prompt","it's \"q\"","--name","n"]` → unchanged
  - `[]` → `[]` (not nil, so callers can append)
- [ ] **Step 2: Run** `make test-sandboxed GOTESTFLAGS='./internal/claudeargs'`. Expected: FAIL (package missing).
- [ ] **Step 3: Implement** `Replay` with the two flag tables as package variables.
- [ ] **Step 4: Run** the same. Expected: PASS.
- [ ] **Step 5: Commit** `claudeargs: the arguments a resumed Claude is started with again`.

### Task 3: claude-suspend keeps the flags, suspends one pane, reports in JSON, restarts

**Files:**
- Modify: `internal/cli/claude_suspend.go`
- Modify: `README.md`, `docs/claude-integration.md` (claude-suspend section)
- Test: `internal/cli/claude_suspend_test.go`

**Interfaces:**
- Consumes: `claudeargs.Replay`, `Proc.ConfigDir`, `Proc.Cmdline`.
- Produces (command line, read by claude-profile in plan C):
  `claude-suspend --pane <%id> [--json] [--restart] [--exit-timeout D]`.
  With `--json`, stdout is one JSON array, one object per Claude pane considered:
  `{"pane":"%5","target":"main:4 %5","session_id":"<uuid>","result":"suspended"|"skipped"|"failed"|"would suspend","reason":"…"}`
  (`reason` omitted when empty; `session_id` "" when the pane has no Claude). The summary line is not printed with `--json`. Exit status unchanged (1 when any failed).
  The placeholder typed is
  ` '<exe>' 'claude-resume' '<sid>' '--saved-output' '<file>' ['--now'] '--' <replayed flags…>`
  (`--now` only with `--restart`; the `'--'` is always written, so an empty flag list is visible).

- [ ] **Step 1: Write the failing tests**
  - `TestSuspendTypesTheFlags`: fixture Claude with `Cmdline ["claude","--model","opus","hello"]`; the last `send-keys` holds `'--' '--model' 'opus'` and not `hello`.
  - `TestSuspendQuotesAwkwardFlags`: a value `it's "q"`; parse the typed command with a minimal POSIX single-quote splitter in the test and compare with the expected argv.
  - `TestSuspendOnePane`: two Claude panes in a window, `--pane` names the second; only it gets `/exit`.
  - `TestSuspendPaneJSON`: `--pane` on (a) a shell pane → `[{"pane":"%3","session_id":"","result":"skipped","reason":"no Claude in the pane"}]`, exit 0; (b) a pane with a draft → `result "failed"`, reason contains `input box not empty`, exit 1; (c) a good pane → `result "suspended"`.
  - `TestSuspendRestartAddsNow`: `--restart` → typed command contains `'--now'` before `'--'`.
- [ ] **Step 2: Run** `make test-sandboxed GOTESTFLAGS='-run TestSuspend -count=1 ./internal/cli'`. Expected: the new tests FAIL.
- [ ] **Step 3: Implement.** `suspendPane` takes the Claude `Proc` (not only its pid) and builds the placeholder from `claudeargs.Replay(p.Cmdline[1:])`. `--pane` resolves with `display-message -p -t <pane> "#{session_name}\t#{window_index}\t#{pane_pid}"` and runs the same per-pane path as `suspendWindow` (factor the loop body into `suspendOne(ctx, d, tb, target, paneID string, panePID int) result`). Results are collected in a `[]result` and printed as text lines (as now) or as the JSON array. `--pane` with a positional argument or `--all` is a usage error (exit 2).
- [ ] **Step 4: Run** `make test-sandboxed GOTESTFLAGS='./internal/cli'`. Expected: PASS.
- [ ] **Step 5: Docs.** README usage line and `docs/claude-integration.md`: `--pane`, `--json` (its keys), `--restart`, and that the flags are kept (with the dropped ones listed).
- [ ] **Step 6: Commit** `claude-suspend: one pane, JSON, restart, and the session's flags kept`.

### Task 4: claude-resume finds the session in any config directory and starts it as it was

**Files:**
- Modify: `internal/resume/resume.go` (`FindTranscript`, `Decide`, `Decision`)
- Modify: `internal/cli/claude_resume.go`
- Modify: `internal/cli/claude_suspend.go` (`lastTurn` uses the new finder)
- Test: `internal/resume/resume_test.go`, `internal/cli/claude_resume_test.go`

**Interfaces:**
- Consumes: `procs.ConfigDirs(home)`.
- Produces: `func FindTranscriptIn(configDirs []string, sid string) (transcript, configDir string)`; `Decide(w, home string, configDirs []string, sid string, extra []string, haveProfile bool, stdoutTTY, stdinTTY, now bool, readLine func() (string, error)) Decision`; `Decision.Env map[string]string` (set on exec).
  Argv chosen:
  - `haveProfile` (`claude-profile` on PATH): `["claude-profile","run","--","--resume",sid, extra…]`. claude-profile finds the profile that owns the session and starts it in its scope.
  - else: `["claude","--resume",sid, extra…]`, and `Env["CLAUDE_CONFIG_DIR"] = configDir` when `configDir != home/.claude`.
  - `now`: no wait for Enter (the banner and the "resuming" line still print).

- [ ] **Step 1: Write the failing tests**
  - `TestFindTranscriptInProfiles`: transcript under `home/.claude-work/projects/-x/<sid>.jsonl` only → found, configDir `home/.claude-work`.
  - `TestDecideThroughClaudeProfile`: `haveProfile` → argv as above with `extra ["--model","opus"]` appended; no Env.
  - `TestDecideWithoutClaudeProfile`: configDir `home/.claude-work` → `Env{"CLAUDE_CONFIG_DIR": home+"/.claude-work"}`; configDir `home/.claude` → no Env.
  - `TestDecideNowDoesNotWait`: `stdinTTY` true, `now` true, `readLine` fails the test if called.
  - `TestClaudeResumeParsesFlagsAfterDashes`: `claude-resume <sid> --saved-output f --now -- --model opus` → extra `["--model","opus"]`, now true (drive through `execveFn`/`lookPathFn` fakes, asserting the exec'd argv and env).
- [ ] **Step 2: Run** `make test-sandboxed GOTESTFLAGS='-count=1 ./internal/resume ./internal/cli'`. Expected: the new tests FAIL.
- [ ] **Step 3: Implement.** `claude-resume` gains `--now`; arguments after `--` are `extra`; `haveProfile` is `lookPathFn("claude-profile") == nil`. The exec's environment is `os.Environ()` with `Decision.Env` set over it. The idle filter (`lastTurn`) looks through `ConfigDirs` too.
- [ ] **Step 4: Run** `make test-sandboxed`. Expected: PASS, whole suite.
- [ ] **Step 5: Docs.** `docs/claude-integration.md` "The claude-resume placeholder": profiles, claude-profile, `--now`, flags after `--`.
- [ ] **Step 6: Commit** `claude-resume: any config directory, through claude-profile, with the session's flags`.

### Task 5: Pull request, CI, the real round trip, and the install here

- [ ] **Step 1:** Push the branch, open the pull request (body ends with the attribution lines), get an independent code review (fresh subagent, given the diff and this plan, not my conclusions), fix what it finds, wait for CI including `claude-integration`.
- [ ] **Step 2: Trial by hand** in a private tmux server (`tmux -L trial`) with the branch's binary as `_tmp/bin/go-tmux-saver` and links `claude-suspend`/`claude-resume` beside it: a stand-in `claude` script (prints its argv and `CLAUDE_CONFIG_DIR`, then shows an empty `❯` box between rules) started as `claude --model opus "hi"` with `CLAUDE_CONFIG_DIR` set to a scratch `.claude-trial`; `claude-suspend --pane` then Enter: the stand-in prints `--resume <sid> --model opus` and the scratch directory. Never against the real tmux server or the real `~/.claude*`.
- [ ] **Step 3:** Merge after CI is green at the reviewed head (`gh pr merge --merge --match-head-commit <sha>`).
- [ ] **Step 4: Install here — ask the owner first** (it changes their machine): add the go-tmux-saver apt source and install the package; do **not** run `go-tmux-saver setup install` (it enables the save timers) unless the owner says so. Replace `~/bin/claude-resume` (a link to the rcfiles script) with a link to `/usr/bin/go-tmux-saver` and add `~/bin/claude-suspend` the same way, only with the owner's go-ahead: the rcfiles script is theirs.

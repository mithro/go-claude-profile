# Bash tab completion Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** bash completes `claude-profile`, `claude-chrome`, `claude` and every `claude-XXX`: subcommands, flags, fixed values and live names.

**Architecture:** a pure package `internal/completion` turns (the words on the line, the index of the word being completed, a table of commands, a source of live names) into candidates. Each binary gains a hidden `__complete` command over it, and `claude-profile completion bash` prints one bash script that registers functions calling those commands. The .deb ships the script under three names; `setup install` writes a small per-user file per `claude-XXX` link.

**Tech Stack:** Go standard library only; bash and bash-completion's lazy loader.

**Spec:** `docs/superpowers/specs/2026-12-12-bash-completion-design.md`

## Global Constraints

- No dependency outside the Go standard library.
- No completion path runs the binary under a launcher name, starts Claude, or writes a file. `__complete` reads only.
- `__complete` and `completion` are hidden from help (empty `summary`); `completion bash` is documented in the README. Any shell but `bash` is a usage error (exit 2).
- `__complete` errors print nothing on stdout or stderr and exit 0.
- Claude's own list is fixed in the code (from the owner's rcfiles `bash/include/claude-completion`, updated to Claude Code 2.1.346); nothing reads `claude --help`.
- Per-user files start with `managed.Marker`; only marked files are rewritten or removed.
- README and the claude-profile spec change in the same branch; commits are `<area>: <what is now true>`.
- Never `/tmp`: tests use `t.TempDir()` under the Makefile's `TMPDIR=./_tmp`.

## Review Focus

1. A name with a dot or an `@` (`platform.example.com`, `me@example.com`): `COMP_WORDBREAKS` contains `@` and `:` by default, so bash splits `me@ex` into three words. Expected: `me@example.com` still completes. The script must rebuild the current word with `_get_comp_words_by_ref -n =:@` (or join on its own when bash-completion is not loaded). Task 2 adds a bash test that completes `claude-profile show me@ex`.
2. `--flag=value` forms (`--profile=wo`). Expected: values complete after the `=`. Task 1 has the test.
3. A slow Tab. `sessions` reads every transcript. Expected: session candidates come from the registries and the transcripts' names and IDs only, with no token counting. Task 4 has a test with 200 fake sessions that fails over 300 ms (a generous bound for CI).
4. A broken or missing `config.json`, or a `HOME` with no profiles. Expected: subcommands and flags still complete and the names are simply empty, with no output on stderr. Tasks 1 and 2 have tests.
5. A `claude-XXX` whose name the binary does not know (a link to a removed profile). Expected: Claude's flags still complete, and `--resume` offers nothing. Task 4 has the test.

---

### Task 1: the completion engine and claude-profile's table

**Files:**
- Create: `internal/completion/completion.go`, `internal/completion/completion_test.go`
- Create: `internal/cli/complete.go` (the table and the hidden commands), `internal/cli/complete_test.go`

**Interfaces:**
- Produces, in `internal/completion`:
  - `type Kind int` with the constants `None, Profile, Config, Account, Session, Chrome, File, Dir, Words`.
  - `type Arg struct { Kind Kind; Words []string }`. `Words` is used when Kind is Words.
  - `type Flag struct { Names []string; Value *Arg }`. A nil `Value` means a boolean flag.
  - `type Cmd struct { Name string; Flags []Flag; Args []Arg; Rest *Arg; Subs []Cmd }`. `Args` are positional, `Rest` repeats, and `Subs` are subcommands.
  - `type Source interface { Names(k Kind) []string }`.
  - `func Complete(root Cmd, words []string, cword int, src Source) []string`. `words[0]` is the program. The result is the sorted, deduplicated candidates that start with the current word.
- Produces, in `internal/cli`:
  - `func profileTable() completion.Cmd`.
  - The hidden command `__complete` (`__complete -- WORDS…`, where the last word is the one being completed) prints one candidate per line.
  - The hidden command `completion` (`completion bash`).
  - A `liveSource` whose `Names` returns profiles, configs and accounts from `load(d)` (Task 4 adds sessions and Chromes). A load error gives empty lists.

- [ ] **Step 1: Write the engine's tests** (`TestCompleteSubcommands`, `TestCompleteFlags`, `TestCompleteFlagValue`, `TestCompleteFlagEquals`, `TestCompleteAfterDoubleDash`, `TestCompletePositionals`) over a small table: subcommands complete at position 1. A word starting `-` completes the current command's flags. After `--profile` the value completes. `--profile=wo` gives `--profile=work`. After `--`, only `Rest` completes. The second positional uses `Args[1]`.
- [ ] **Step 2: Run** `make _tmp && TMPDIR=$PWD/_tmp GOTMPDIR=$PWD/_tmp go test ./internal/completion/`. Expected: FAIL (the package is empty).
- [ ] **Step 3: Implement `Complete`.** File and Dir kinds return the marker words `__file__` and `__dir__`, which the script (Task 2) turns into `compgen -f`/`-d`.
- [ ] **Step 4: Run the tests.** Expected: PASS.
- [ ] **Step 5: Write `TestProfileTableCoversHelp`.** Every command `printHelp` lists has an entry in `profileTable()`. Every `--flag` token in each command's summary is in that entry's flags, and every flag in the entry is accepted by the command: run it with `--flag --help`-style input through the test `Deps` and expect no "flag provided but not defined". Also write `TestCompleteCommandOutput`: `__complete -- show wo` with a fake home that has profiles `work` and `work2` prints `work\nwork2\n`. With a `config.json` that does not parse, it prints `run\nnew\n…` for `__complete -- ""` and nothing on stderr.
- [ ] **Step 6: Write `profileTable()`** from the 21 visible commands and their real flags (read each command's FlagSet). `setup` has the Subs `install|status|uninstall`, and `plugins` has `update`. `colour`/`color` take Account and then the Words `--show --clear`. `run` takes `--profile` with Profile, then `--`, then Rest using `claudeTable()` (Task 3; until then, None).
- [ ] **Step 7: Run** `make check`. Expected: PASS.
- [ ] **Step 8: Commit.** `completion: claude-profile completes its subcommands, flags and names`

### Task 2: the bash script

**Files:**
- Create: `internal/cli/completion.bash`, loaded with `//go:embed`
- Modify: `internal/cli/complete.go`
- Test: `internal/cli/completion_bash_test.go`

**Interfaces:**
- Consumes `__complete` from Task 1.
- Produces from `completion bash` a script that defines:
  - `_claude_profile_complete`, which calls `"${_claude_profile_bin:-claude-profile}" __complete -- "${words[@]}"`;
  - `_claude_chrome_complete`, which calls `claude-chrome __complete`;
  - `_claude_launcher_complete`, which calls `claude-profile __complete-launcher "$cmd" -- …` (Task 3).
  It runs `complete -F` for `claude-profile`, `claude-chrome` and `claude`. `_claude_profile_bin` is the absolute path of the `claude-profile` that printed the script, falling back to PATH.

- [ ] **Step 1: Write `TestBashScript`**, which skips when `bash` is not on PATH. It writes the script and a stub `claude-profile` (a shell script that echoes fixed candidates per argument list) into `t.TempDir()`. It sources the script in `bash --norc --noprofile`, sets `COMP_WORDS`/`COMP_CWORD`/`COMP_LINE`/`COMP_POINT`, calls the function and prints `COMPREPLY`. Cases:
  - `claude-profile sh` gives `show`;
  - `claude-profile show me@ex` gives `me@example.com`, both with and without bash-completion's `_get_comp_words_by_ref` defined;
  - `__file__` from the stub turns into file names in the directory;
  - the stub exiting 1 gives an empty `COMPREPLY` and no stderr.
- [ ] **Step 2: Run it.** Expected: FAIL.
- [ ] **Step 3: Write the script.** It must work without bash-completion (fall back to `COMP_WORDS` and rejoin words split at `@`, `:` and `=`). Use `compopt -o filenames` only for file candidates, and quote candidates that hold a space.
- [ ] **Step 4: Run the tests and `make check`.** Expected: PASS.
- [ ] **Step 5: Commit.** `completion: completion bash prints the script that calls back into __complete`

### Task 3: Claude Code's own table and the launchers

**Files:**
- Create: `internal/cli/claude_table.go`, `internal/cli/claude_table_test.go`
- Modify: `internal/cli/complete.go`

**Interfaces:**
- Produces:
  - `func claudeTable() completion.Cmd`: Claude Code 2.1.346's subcommands, flags and fixed values.
  - The hidden command `__complete-launcher NAME -- WORDS…`. NAME is the launcher's base name (`claude`, `cc`, `claude-XXX`). It completes `claudeTable()`. The Session kind after `--resume`/`-r` covers the sessions of profile XXX for `claude-XXX`, or of every profile for any other name.

- [ ] **Step 1: Write `claudeTable()`** starting from `~/github/mithro/rcfiles/bash/include/claude-completion` (copy its lists). Then bring it to 2.1.346 by hand against that version's `--help` and each subcommand's `--help`. Save those help outputs in the scratchpad as the record, not in the repository. Add the subcommands `accept-program`, `attach`, `auto-mode`, `gateway`, `import`, `logs` and `purge`, and their sub-subcommands. Add every flag 2.1.346 lists and drop the ones it no longer has. The `--model` values are the aliases `sonnet opus haiku fable` plus the current model IDs `claude-fable-5-2 claude-opus-5-5 claude-sonnet-5-5 claude-haiku-5-5`. Check `--permission-mode` and `--effort` against the help. Note the version in a comment at the top: `// Claude Code 2.1.346's commands and flags, kept by hand; also in mithro/rcfiles bash/include/claude-completion.`
- [ ] **Step 2: Write `TestLauncherComplete`.** `__complete-launcher claude-work -- --res` gives `--resume`. `__complete-launcher claude-work -- --resume ""` gives work's sessions only. `claude -- --resume ""` gives all profiles' sessions. `claude-gone -- --resume ""` gives nothing, and `claude-gone -- --mo` still gives `--model`. `claude -- mcp ""` gives mcp's subcommands.
- [ ] **Step 3: Implement it, and run** `make check`. Expected: PASS.
- [ ] **Step 4: Commit.** `completion: the launchers complete Claude Code 2.1.346's commands and flags`

### Task 4: live sessions and Chromes, and claude-chrome

**Files:**
- Modify: `internal/cli/complete.go` (the Session and Chrome kinds in `liveSource`)
- Create: `internal/chromecli/complete.go`, `internal/chromecli/complete_test.go`

**Interfaces:**
- Produces:
  - `liveSource.Names(Session)`: session IDs and names, from the registries and each transcript's name or custom title. It never counts tokens. Find the cheapest reader in `internal/sessions` and `internal/resume`; if none reads only names, add one with a test.
  - `liveSource.Names(Chrome)`: the Chrome names in `config.json`.
  - claude-chrome's hidden `__complete -- WORDS…` over `chromeTable()`: every visible command, with NAME arguments of the Chrome kind (from `config.json` and the state directory's records).

- [ ] **Step 1: Write the tests.**
  - `TestSessionNamesFast`: 200 fake transcripts of 2 MB each, with names, over the test `Deps`. Every ID and name is returned, in under 300 ms.
  - `TestChromeComplete`: `__complete -- stop ""` lists the configured Chromes. `__complete -- ""` lists the visible commands but not `clipbridge`, `scope-exec` or `cdp-broker`.
  - `TestChromeTableCoversHelp`: the same check as Task 1, Step 5.
- [ ] **Step 2: Implement, and run** `make check`. Expected: PASS.
- [ ] **Step 3: Commit,** one commit per binary. `completion: sessions and Chromes complete from what is on disk` and `claude-chrome: __complete completes its commands and Chrome names`

### Task 5: setup's per-user files

**Files:**
- Modify: `internal/cli/setup.go`, `internal/setup/setup.go`
- Test: `internal/cli/setup_test.go`

**Interfaces:**
- Produces:
  - `func setup.CompletionDir(env map[string]string, home string) string` gives `$BASH_COMPLETION_USER_DIR/completions`, else `$XDG_DATA_HOME/bash-completion/completions`, else `~/.local/share/bash-completion/completions`.
  - `func setup.CompletionFiles(program string, links []string) map[string]string` gives one file per link name, with this content:
    ```
    <Marker>
    eval "$('<program>' completion bash)"
    complete -F _claude_launcher_complete <link>
    ```
    The program path is shell-quoted. It is the same path `pluginsUnits` works out, and no file is written when that refuses.

- [ ] **Step 1: Write the tests.**
  - `TestSetupInstallWritesCompletion`: files exist for each `claude-XXX` link and are reported as `wrote`. `status` afterwards reports `ok`. A link that goes away removes its file.
  - `TestSetupUninstallRemovesCompletion`: only marked files are removed.
  - `TestSetupCompletionForeign`: an unmarked file of the same name is reported `not managed` and left alone.
- [ ] **Step 2: Implement it, through `managed.Sync(setup.CompletionDir(...), files, dryRun)`, and `managed.Remove(dir, "claude-*")` in uninstall.** Run `make check`. Expected: PASS.
- [ ] **Step 3: Commit.** `setup: install writes a completion file per launcher link`

### Task 6: the package, README and spec

**Files:**
- Modify: `.github/workflows/deb.yml` (the Build step: after building, `dist/claude-profile completion bash > dist/completion.bash`), `nfpm.yaml` (three entries from `./dist/completion.bash` to `/usr/share/bash-completion/completions/{claude-profile,claude-chrome,claude}`, mode 0644), `packaging/release-assets*.sh` if they list the package's files
- Modify: `README.md` (a "Tab completion" section: what completes, the package's files, setup's files, `eval "$(claude-profile completion bash)"` without the package, and how to add `cc` by hand: `complete -F _claude_launcher_complete cc`)
- Modify: `docs/superpowers/specs/2026-11-19-claude-profile-design.md` (`completion`, `__complete`, `__complete-launcher`, setup's new files)

- [ ] **Step 1: Find whether the workflow's install test checks the package's file list. If it does, add the three files.** In a cross-built arm job the binary cannot run on the runner, so build a host binary to print the script. It is the same text for every architecture.
- [ ] **Step 2: Write the docs, run `make check`, and run the packaging scripts' tests.** Expected: PASS.
- [ ] **Step 3: Commit.** `package: ships bash completion for claude-profile, claude-chrome and claude` and `docs: tab completion`

### After the branch: rcfiles

Bring the changed lists from `claudeTable()` back into `mithro/rcfiles`'s `bash/include/claude-completion`: the subcommands, flags, models and values. Use that repository's own branch and PR conventions (read its CLAUDE.md first).

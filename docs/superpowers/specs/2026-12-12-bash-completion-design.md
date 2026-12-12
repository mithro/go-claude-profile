# Bash tab completion

## Intent

Tab completion in bash for every name the package puts on PATH, so that
subcommands, flags and the names they take (profiles, configs, accounts,
sessions, Chromes) complete as they do for other tools.

## Goals

- `claude-profile`: every subcommand a user sees (help's list, so not the
  hidden `color`), their subcommands (`setup install|status|uninstall`,
  `plugins update`) and flags, and the names their arguments take,
  read when Tab is pressed: profile names, config names, accounts,
  sessions (UUIDs and names), Chrome names.
- `claude-chrome`: its subcommands a user sees (not `clipbridge`,
  `scope-exec`, `cdp-broker`), their flags, and Chrome names.
- The launchers `claude`, `cc` and every `claude-XXX`: Claude Code's own
  subcommands, flags and fixed flag values, and after `--resume`/`-r` the
  sessions of the profile the launcher would use.

## Non-goals

- zsh and fish (the command is `completion bash`, so another shell can be
  added beside it later).
- Reading `claude --help` when Tab is pressed, or at build time: Claude's
  list is kept by hand in this repository.

## Anti-goals

- A Tab that starts Claude. Under any name but `claude-profile…` the binary
  is a launcher and passes its arguments to the real Claude; completion must
  never run it under such a name.
- A Tab that writes anything, or is slow: the callback reads, as `list` and
  `sessions` do, and starts no Claude.

## Approaches

1. **Script plus callback (chosen).** `claude-profile completion bash`
   prints a bash script. The script calls a hidden
   `claude-profile __complete …` with the words on the line, and it
   answers with one candidate per line from the command tables and the
   live data. One source for the command tree (the Go registrations), and
   names are always current.
2. **A fixed script.** Everything written into the script at build time.
   Cannot complete profiles, sessions or Chromes made since.
3. **`complete -C`.** Bash runs the program itself with `COMP_LINE` set,
   with no script. It needs completion detected inside the multi-call
   entry point before the launcher runs, and bash runs the program by the
   name that is being completed, a launcher name included. Dropped: the
   anti-goal above.

## Decided by the owner

- All three: claude-profile, claude-chrome and the launchers, Claude's
  flags included.
- Claude's list comes from the owner's rcfiles
  (`mithro/rcfiles`, `bash/include/claude-completion`), imported once and
  brought up to date by hand to Claude Code 2.1.346 (it lacks `attach`,
  `logs`, `purge`, `import`, `accept-program`, `auto-mode`, `gateway`, and
  its models stop at the 4.6 ones). The changes to the list also go back
  to rcfiles, which keeps its copy.
- Installed two ways: the .deb ships
  `/usr/share/bash-completion/completions/{claude-profile,claude-chrome,claude}`
  (bash-completion loads a file by the command's name on first Tab), and
  `setup install` writes one file per `claude-XXX` link of its own in
  `$XDG_DATA_HOME/bash-completion/completions/` (default
  `~/.local/share/…`); `setup status` reports them and `setup uninstall`
  removes them. `claude-profile completion bash` also prints the script
  for use without the package (`eval "$(claude-profile completion bash)"`).

## Left to the builder (calls I made)

- The callback is called by the script as `claude-profile` (by the path of
  the `claude-profile` found on PATH, else the package's
  `/usr/bin/claude-profile`), never by the launcher's own name. The
  callback for claude-chrome is `claude-chrome __complete`.
- A per-user file is a few lines that load the shared script and register
  the link's name; files it writes carry the "Managed by claude-profile"
  marker, and only marked files are rewritten or removed, as the slice
  units are.
- `cc` is the user's own link (setup makes none), so setup writes no
  file for it; the README gives the one line that adds it.
- Errors in the callback print nothing and exit 0: a Tab shows no error.
- Tests: the callback's answers for each position (Go unit tests), and the
  script itself in a real bash with `COMP_WORDS`/`COMP_CWORD` set and the
  script sourced, where bash is available.
- README: a "Tab completion" section; the spec for claude-profile names
  the hidden command.
- The script reads the words from `COMP_LINE` itself, as bash does, and
  works out what readline replaces (after the last `COMP_WORDBREAKS`
  character, from an `@`, after an open quote), with or without
  bash-completion: `COMP_WORDS` is split at `=`, `:` and `@`, and its
  last word is not always what readline replaces.
- claude-chrome's NAME completes from `config.json`'s Chromes only, not
  from the state directory's records: the commands take no other name.
- `limits SESSION` completes the properties as `PROPERTY=`, with no space
  after.

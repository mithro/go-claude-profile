# claude-chrome list: Python test checklist

The spec's Testing section makes the Python tests the port checklist. This
maps every check in rcfiles' `bin/test_chrome_profiles.py` to the Go test
that covers it (`d/` is `internal/chrome/discovery`, `c/` is
`internal/chromecli`), or marks it obsolete with the reason.

Reasons a check is obsolete:

- **storage**: reads extension storage (LevelDB), claude.ai site data
  (IndexedDB) or `~/.claude.json`. The spec: `list` "never reads extension
  storage, cookies or credentials".
- **pw**: the password-store column, which reads Cookies, Login Data and
  Web Data. Dropped for the same reason.
- **flags**: `--format markdown`, `--cache`, `--scan` and `--web-logins` are
  not part of `list [--json]` in the spec.

## test_hostile

| Python check | Go |
|---|---|
| varint: an endless run of continuation bytes is refused | obsolete (storage) |
| hostile: no shape of ~/.claude.json or of a profile stops any format | `d/TestDiscoveryErrors` (profiles); ~/.claude.json obsolete (storage) |
| hostile: wrong-typed sign-in, web login and version are dropped | `d/TestDiscoveryErrors` |
| hostile: one bad profile does not cost its directory's other profiles | `d/TestDiscoveryErrors` |
| hostile: each file that could not be read is named in errors | `d/TestDiscoveryErrors`, `d/TestFIFOsAreNotRead` |
| hostile: a value nested 3000 deep is cut down, and every format still prints | `d/TestDeeplyNestedValue` |
| plain: scalars stay, strings and lists are cut, containers inside are '?' | `d/TestPlain` |
| hostile: a JSON file far larger than Chrome writes is not read | `d/TestJSONSizeLimit` |
| hostile: a store with an unreadable file still gives what the others hold | obsolete (storage) |
| hostile: an unreadable LevelDB file is noted under the table too | obsolete (storage) |
| hostile: a corrupt Local State still shows its profile directories | `d/TestDiscoveryErrors` (`broken`) |
| table: control characters in a name cannot break a line | `c/TestListTable`, `c/TestWidthAndClean` |
| markdown: a name cannot add a row, a column or a code span | obsolete (flags) |
| notes: text from a file cannot add a line or reach the terminal raw | `c/TestNotesAreCleaned` |
| errors: a --scan directory that is not there is said so | obsolete (flags) |
| json: no NaN or Infinity, which a strict parser refuses | `d/TestDecodeJSON`, `d/TestNonFiniteInPreferences` |
| running: a browser on an unreadable directory is still reported | `d/TestRunningOnUnreadableDirectory`, `d/TestDiscoveryErrors` |
| running: oldest browser is the root whatever its pid; relative dir with no cwd unknown; odd DevToolsActivePort ignored; default dir under $XDG_CONFIG_HOME | `d/TestRunningBrowserKeys` (Go reports `cdp_port: null` for port 0, Python `"0"`) |
| leveldb: a table listing one block again and again is read once, then refused | obsolete (storage) |
| leveldb: a table whose blocks overlap is read up to the first that does | obsolete (storage) |
| snappy: a block that unpacks past its declared or any sane length is refused | obsolete (storage) |
| leveldb: a file that cannot be opened is a problem naming it, without its path | obsolete (storage) |
| leveldb: a file with more entries than the limit is cut there and reported | obsolete (storage) |
| leveldb: no file is started once the report's time is used up | obsolete (storage) |
| snappy: a block shorter than it declares is refused | obsolete (storage) |
| leveldb: a directory that cannot be listed is a problem, not an exception | obsolete (storage) |
| email: the length byte before an address is not taken for its first character | obsolete (storage) |
| width: joiners and variation selectors take no column | `c/TestWidthAndClean` |

## test_parse_cmdline

| Python check | Go |
|---|---|
| cmdline: NUL separated browser | `d/TestParseCmdline` |
| cmdline: space separated, path with spaces, trailing URL | `d/TestParseCmdline`, `d/TestResolveUserDataDir` |
| cmdline: child process | `d/TestParseCmdline` |
| cmdline: no options | `d/TestParseCmdline` |
| cmdline: space separated, URL straight after --user-data-dir | `d/TestResolveUserDataDir` |
| cmdline: NUL separated, URL straight after --user-data-dir | `d/TestParseCmdline` |
| cmdline: relative --user-data-dir is taken from the browser's cwd | `d/TestResolveUserDataDir` |
| default dir: snap's private $HOME is not used | `d/TestDefaultUserDataDir` |
| (new) a 128 KiB command line is parsed in linear time | `d/TestResolveUserDataDirBounded` |

## test_leveldb

| Python check | Go |
|---|---|
| snappy: literal + overlapping copy | obsolete (storage) |
| leveldb: newest value wins, deletions drop the key | obsolete (storage) |
| leveldb: table (snappy/uncompressed) beats older log, ... | obsolete (storage) |

## test_report

| Python check | Go |
|---|---|
| running: browsers by user-data-dir, children and non-browsers skipped | `d/TestRunningBrowsers` |
| discovery: default roots, depth limited | `d/TestDiscoverySearch` |
| discovery: --cache | obsolete (flags) |
| discovery: --scan | obsolete (flags) |
| discovery: --scan of a user-data-dir itself | obsolete (flags) |
| json: main() prints the same report | `c/TestListJSON` (the JSON is `discovery.Report` itself) |
| markdown: a header, a rule and one line per existing profile | obsolete (flags); the table's rows: `c/TestListTable` |
| errors: an unreadable profile is reported, not fatal | `d/TestDiscoveryErrors` |
| errors: wrong-typed name, account and org are dropped | `d/TestDiscoveryErrors`; org obsolete (storage) |
| report: Electron app left out, headless dir kept, running-only dir has no profile list | `d/TestDiscoverySearch`, `d/TestRunningOnUnreadableDirectory` |
| report: sign-in, sync, windows, web logins | `d/TestDiscoveryProfiles` |
| report: a dir with no browser has no open windows | `d/TestDiscoveryNoBrowserNoWindows` |
| extension: enabled, disabled (reasons), disabled (legacy state), missing | `d/TestDiscoveryProfiles` |
| extension: account, sign-in state, email from ~/.claude.json and from site data | obsolete (storage) |
| extension: installed but never opened has no account | obsolete (storage) |
| table: an email matched from site data is marked as a guess, one from ~/.claude.json is not | obsolete (storage) |
| table: every line the same width | `c/TestTableAlignsWideText` (columns align by display width; no box, no trailing spaces) |
| table: stale profile left out and counted | `c/TestListTable`, `c/TestStaleLockNotes` |
| secrets: nothing from the extension's token storage in any output | `d/TestReadsOnlyChromeFiles` (every file opened is recorded) |

## test_password_store, test_password_store_hostile

All 22 checks (flags, value counts, WAL files, corrupt and hostile
databases, time limits): obsolete (pw).

## test_singleton_lock

| Python check | Go |
|---|---|
| lock: none | `d/TestSingletonLock` |
| lock: live, names the browser found on the directory | `d/TestSingletonLock` |
| lock: stale, pid dead | `d/TestSingletonLock` |
| lock: stale, pid reused by something that is not a browser here | `d/TestSingletonLock` |
| lock: another host's pid is not judged | `d/TestSingletonLock` |
| lock: hostname with hyphens splits at the last one | `d/TestSingletonLock` |
| lock: browser running with no lock | `d/TestSingletonLock` |
| lock: browser running, lock names a different pid | `d/TestSingletonLock` |
| lock: live through the browser's pid namespace | `d/TestSingletonLock` |
| lock: held by a running process with files open in the directory | `d/TestSingletonLock` |
| lock: pid reused by a child of the browser on the directory | `d/TestSingletonLock` |
| lock: a running pid that cannot be inspected is not called stale | `d/TestSingletonLock` |
| lock: a pid that now belongs to another user is stale | `d/TestSingletonLock` (via `Roots.Owner`) |
| lock: a zombie holds nothing | `d/TestSingletonLock` |
| lock: a pid that is the holder's inside its own namespace is held, not stale | `d/TestSingletonLock` |
| lock: another sandbox's process with the same inner pid is not the holder | `d/TestSingletonLock` |
| lock: a process whose first thread exited while others run is not a zombie | `d/TestSingletonLock`, `d/TestStartTimeAndExited` |
| lock: the process state is read past a name with brackets and spaces | `d/TestStartTimeAndExited` |
| lock: a known browser plus another holder is a mismatch naming both | `d/TestSingletonLock` |
| lock: regular file is malformed | `d/TestSingletonLock` |
| lock: link that is not <hostname>-<pid> is malformed | `d/TestSingletonLock` |
| lock: undecodable link target | `d/TestSingletonLock` |
| lock: unreadable | `d/TestSingletonLock` |
| lock: hostname defaults to this machine's | `c/TestOSDepsHostname` |
| lock: every lock is still there, unchanged, after all three outputs | `c/TestListLeavesLocksAlone` (two outputs: table and JSON) |
| lock: json has a singleton_lock per user-data-dir | `c/TestListJSON`, `d/TestCollectHasLocks` |
| lock: table/markdown flags it in the running column, and only when abnormal | `c/TestLockFlags`, `c/TestListTable`; markdown obsolete (flags) |
| lock: table/markdown has one note per abnormal lock, none for a normal or stale one | `c/TestStaleLockNotes` |
| lock: table/markdown counts the stale locks in one line, after the others | `c/TestStaleLockNotes` |
| lock: table/markdown stale line gives the number and names no directory | `c/TestStaleLockNotes` |
| lock: table/markdown does not offer to clean anything | `c/TestLockFlags` |
| lock: link text cannot add a line or reach the terminal raw | `c/TestLockFlags` |
| lock: table lines still all the same width | `c/TestTableAlignsWideText` |
| lock: a stale lock with no row in the table is named, not counted | `c/TestStaleLockNotes` |
| lock: the count is of the stale locks the table shows, and comes last | `c/TestStaleLockNotes` |
| lock: a lone stale lock keeps its own note, saying what it names and why | `c/TestStaleLockNotes` |
| lock: json still says what each stale lock names | `d/TestSingletonLock` (target, hostname, pid) |
| (new) a pid too large for any process is stale | `d/TestSingletonLock` |
| (new) an owner that cannot be told is not another user | `d/TestSingletonLock` |

## The config home

| Check | Go |
|---|---|
| (new) a relative `XDG_CONFIG_HOME` is ignored: `list` searches `~/.config`, not below the current directory | `c/TestListIgnoresARelativeXDGConfigHome` |
| A running browser's own `XDG_CONFIG_HOME` (its environment, another process's view) is used as it is, relative or not: Chrome does not ignore a relative one | `internal/chromeproc` `TestDefaultUserDataDir` (the absolute case; a relative one is not pinned) |

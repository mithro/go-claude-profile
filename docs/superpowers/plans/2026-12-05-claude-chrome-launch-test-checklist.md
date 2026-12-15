# claude-chrome launcher and guard: test checklist

Every test of the dot-claude nested-chrome plugin (`test_nested_chrome.py`,
`hooks/test_guard_browser.py`, `hooks/test_guard_playwright.py`, as on its
main branch), and where its case is covered in Go. Unit tests use fakes
(`internal/chrome/sys/systest`, a fake MCP server, stand-in processes);
`TestLive` (build tag `chromelive`, `make test-chrome-live`) runs the real
programs on private displays.

Abbreviations: `launcher` is `internal/chrome/launcher`, `prep`
`internal/chrome/prep`, `mcp` `internal/chrome/mcp`, `display`
`internal/chrome/display`, `state` `internal/chrome/state`, `guard`
`internal/chrome/guard`, `live` `internal/chromecli/live_test.go`.

## test_nested_chrome.py

### Pick (which user profile a copy is made from)

| Python | Go |
|---|---|
| signed_in_profile_wins_over_name | prep `TestPick` |
| name_used_when_nothing_signed_in | prep `TestPick` |
| name_of_profile_signed_in_as_someone_else_is_refused | prep `TestPick` |
| account_read_from_preferences | prep `TestPick/account from Preferences is reported` |
| secondary_google_account_is_not_the_profile_account | prep `TestPick` |
| ambiguous | prep `TestPick`; the refusal names `--profile DIR`/`--fresh` (launcher `source`) |
| no_preferences_file | prep `TestPick/no Preferences file` |

### Extension, InstallExtension, Whitelist

| Python | Go |
|---|---|
| enabled, disabled_by_user | prep `TestClaudeExtState` |
| user_disabled_is_enabled | prep `TestInstallExtension/user-disabled is enabled` |
| copy_does_not_take_the_extensions_device_id_and_login | prep `TestPruneExtensions/the copy does not take the extension's device ID and login` |
| integrity_hash_of_changed_entry_dropped_others_kept | prep `TestInstallExtension/integrity hash of the changed entry dropped, others kept` |
| chromes_own_disable_reasons_kept_and_reported | prep `TestInstallExtension/Chrome's own disable reasons kept and reported`; launcher `extDisabled` reports them |
| missing_is_installed_enabled_from_donor | prep `TestInstallExtension/missing is installed, enabled, from the donor` |
| donor_login_and_runtime_state_not_copied | prep `TestInstallExtension/donor's login and runtime state not copied` |
| donor_disabled_by_user_still_serves | prep `TestInstallExtension/donor disabled by the user still serves` |
| donor_disabled_by_chrome_is_not_used | prep `TestInstallExtension/donor disabled by Chrome is not used` |
| path_outside_the_extension_dir_is_not_copied | prep `TestInstallExtension/a path outside the extension dir is not copied` |
| start_enables_it_in_an_existing_nested_profile | prep `TestInstallExtension` (EnsureClaudeExt runs on every start, launcher `prepare`) |
| no_chrome_profiles_at_all | prep `TestInstallExtension/no Chrome profiles at all`; `live` (a fresh profile without a donor warns and goes on) |
| only_whitelisted_and_component_extensions_kept | prep `TestPruneExtensions/only whitelisted and component extensions kept` |

### CleanStart, Harden, Scrub

| Python | Go |
|---|---|
| every_start_drops_tabs_and_crash_state | prep `TestHardenPrefs/every start drops tabs and crash state` |
| flags | prep `TestChromeArgs` |
| no_restore_bubble_from_the_running_source_profile | prep `TestChromeArgs` (`--hide-crash-restore-bubble`), `TestHardenPrefs` (exit_type) |
| no_identity_bytes_left_anywhere | prep `TestScrub/no identity bytes left anywhere` (real sqlite3) |
| site_data_kept | prep `TestScrub/site data kept` |
| source_untouched | prep `TestScrub/source untouched` |
| unreadable_database_aborts | prep `TestScrub/unreadable database aborts` |
| corrupt_preferences_aborts | prep `TestScrub/corrupt Preferences aborts` |
| start_aborts_before_launch_and_leaves_no_copy | launcher `TestStartChecklist/a scrub failure leaves no copy and launches nothing` (sqlite3 fails: no profile, no `.partial`, no Chrome started); `TestStartRefusals/a copy is taken while the user's Chrome runs` |
| launch_flags_disable_sync_and_signin | prep `TestChromeArgs` |

### Cdp

| Python | Go |
|---|---|
| off_by_default, opt_in, fixed_port_opts_in, status_lists_cdp_off | Not ported as a port: claude-chrome never opens a debugging port (spec). prep `TestChromeArgs`, launcher `TestStartCommandLine` and `live` check that none is passed; prep `TestWrongSetup` refuses a Chrome running with one. Opting in is `chromes.<name>.cdp` (off by default), over a pipe: see `2026-12-06-claude-chrome-cdp-test-checklist.md` |

### Validate, Identify, Check

| Python | Go |
|---|---|
| returns_the_new_device | mcp `TestFind/returns the new device` |
| profile_with_a_known_id_touches_only_that_id | mcp `TestFind/a profile with a known ID touches only that ID` |
| other_devices_are_never_touched | mcp `TestFind/other devices are never touched` |
| device_of_another_chrome_is_refused_and_its_tab_closed | mcp `TestFind/a device of another Chrome is refused and its tab closed` |
| never_loads_or_reads_a_page | mcp `TestFind/never loads or reads a page` |
| own_tab_closed_and_existing_tabs_left | mcp `TestFind/own tab closed, existing tabs left` |
| default_left_on_the_working_chrome | mcp `TestFind/the default is left on the working Chrome` |
| default_put_back_if_it_does_not_work | mcp `TestFind/the default is put back if it does not work` |
| id_that_goes_and_returns_with_the_chrome | mcp `TestIdentify/the ID that goes and returns with the Chrome`; `live` (a real close and relaunch) |
| nothing_new_leaves_the_chrome_alone | mcp `TestIdentify/nothing new leaves the Chrome alone` |
| stranger_that_connected_meanwhile_is_not_taken_for_ours | mcp `TestIdentify/a stranger that connected meanwhile is not taken for ours` |
| two_that_go_is_ambiguous | mcp `TestIdentify/two that go is ambiguous` |
| chrome_is_started_again_even_if_unidentified | mcp `TestIdentify/a stranger that connected meanwhile…` (checks the relaunch) |
| one_that_goes_but_does_not_return | mcp `TestIdentify/one that goes but does not return` |
| known_ids_are_never_candidates | mcp `TestIdentify/known IDs are never candidates` |
| identified_once_then_remembered | launcher `TestStartIdentifiesValidatesAndGrants` (second start: no restart); `live` |
| id_that_turns_out_not_to_be_ours_is_not_kept | launcher `TestIdentity/an ID that turns out not to be ours is not kept` |

### Isolation

| Python | Go |
|---|---|
| tests_cannot_touch_the_grants_of_real_sessions | state `TestRuntimeOverride`: `CLAUDE_CHROME_RUNTIME_DIR` moves every record; all tests set it to a temporary directory |
| (new) a `CLAUDE_CHROME_RUNTIME_DIR` that is not an absolute path is refused, not ignored (ignored, the caller would be on the real sessions' records in `XDG_RUNTIME_DIR`): a usage error that names the variable and the value, exit 64 from every launcher command (with and without a loadable `config.json`, `close-chrome --dir` and `doctor` included) and nothing made in `XDG_RUNTIME_DIR`; the guard exits 1 with no decision; an absolute and an empty value are as before | state `TestRelativeRuntimeOverrideIsAnError`; chromecli `TestRelativeRuntimeOverrideIsRefused`, `TestGuardRefusesARelativeRuntimeOverride`, `TestAbsoluteAndEmptyRuntimeOverride` |
| (new) a relative path in `XDG_CONFIG_HOME`, `XDG_DATA_HOME` or `XDG_RUNTIME_DIR` is ignored: the directory is the one used when the variable is unset (the Python used it as it was) | state `TestRelativeXDGPathsAreIgnored` |
| (new) with a relative `XDG_RUNTIME_DIR` the session bus is not looked for below the current directory: refused as with an unset one | launcher `TestSessionBusIgnoresARelativeXDGRuntimeDir` |
| (new) with a relative `XDG_RUNTIME_DIR` the display manager's `Xauthority` is not looked for below the current directory | display `TestXauthoritiesIgnoreARelativeXDGRuntimeDir` |

### PurposeProfile

| Python | Go |
|---|---|
| keeps_session_cookies_and_saved_passwords | prep `TestHardenPrefs/purpose keeps session cookies and saved passwords` |
| autofill_translate_and_suggestions_off | prep `TestHardenPrefs/purpose: autofill, translate and suggestions off` |
| theme_colour | prep `TestHardenPrefs/seed colour only when asked` (`start --seed-colour`); the colour itself is now the theme extension: theme `TestManifest`, installed by `start` (see "The theme is installed by `start`") |
| no_colour_leaves_the_theme_alone | prep `TestHardenPrefs/seed colour only when asked` |
| (new) a Chrome whose account has no configured colour has the reserved colour (xterm 243, `#767676`): its theme extension, and the seed colour with `--seed-colour` | launcher `TestThemeOfAnAccountWithoutAColour`; theme `TestManifest` (the reserved colour's text contrast); `internal/config` `TestColourFor`; `internal/colour` `TestReserved` |
| (new) a `config.json` that gives an account the reserved colour stops claude-chrome, naming the account | `internal/chromecli` `TestReservedColourInConfig`; `internal/config` `TestLoadRefusesTheReservedColour` |
| general_profiles_unchanged | prep `TestHardenPrefs/account Chromes keep the defaults` |
| (new) the profile name is the usage and the account | `internal/config` `TestChromeProfileName` |
| (new) config.json's `_comment` (the note claude-profile writes first) is accepted at the top level, and is still an unknown key inside a Chrome | chromecli `TestConfigWithTheManagedComment`; `internal/config` `TestLoadIgnoresTheComment`, `TestLoadRejects/comment_*` |
| (new) every start names the profile in Preferences and Local State | prep `TestSetProfileName`; launcher `TestStartNamesTheProfile`, `TestStartRenamesAnExistingProfile` (an older name is replaced; the `deviceId` stays) |
| (new) Preferences and Local State are replaced atomically, keeping their mode; an empty one reads as `{}` | prep `TestWriteJSONIsAtomic`, `TestReadJSONEmptyFile`, `TestSetProfileName` (missing `Default/`, empty Local State, entries that are not objects) |
| (new) status and `claude-profile list --json` show the name | launcher `TestStatusShowsTheProfileName`; `internal/cli` `TestListJSONChromes` (`profile_name`) |
| settings_survive_and_are_checked | Settings live in config.json now (claude-profile's config tests); launcher `TestStartCommandLine` (hosts reach the command line) |
| limited_to_its_hosts | prep `TestChromeArgs`; launcher `TestStartCommandLine` |
| hosts_are_checked, home_must_be_allowed | config validation of `chromes` (PR B, internal/config) |
| home_is_opened_on_launch_only_if_set | launcher `TestIdentity/the home page is opened on launch only if set` |

### LogoutGuard

| Python | Go |
|---|---|
| stops_before_the_unit_chrome_really_runs_in_and_the_display | launcher `TestLogoutGuard` (After= the Chrome's scope, the Xephyr's and graphical-session.target, BindsTo= the Chrome's, read from a faked /proc/PID/cgroup); `live` |
| installed_once_per_chrome | launcher `TestLogoutGuard` (an active guard, the Python's included, is never reinstalled) |
| names_the_chrome_by_pid_so_that_it_never_closes_the_next_one | launcher `TestLogoutGuard` (unit named by pid and a hash of the directory; ExecStop carries the pid and `--dir`), `TestCloseChromeByDir` |
| close_chrome_only_if_it_is_still_that_one | launcher `TestStopAndCloseChrome`; `live` (`systemctl --user stop` of the guard closes Chrome through close-chrome) |
| runs_a_copy_that_a_plugin_update_cannot_remove | Not ported: the guard runs the installed claude-chrome binary, which a package upgrade replaces in place |
| spawned_programs_outlive_the_terminal | display `TestEnsure/without systemd, no scope` (scope command line); `live` (real scopes) |
| without_systemd_no_scope | display `TestEnsure/without systemd, no scope` |
| without_systemd_start_still_works | launcher `ensureLogoutGuard` warns instead of failing (no unit test of its own) |

### InNested

| Python | Go |
|---|---|
| x_runs_on_the_nested_display_with_that_chrome_raised | launcher `Launcher.X` (no unit test of its own; `live` drives the nested display the same way) |

### Server (the nested display)

| Python | Go |
|---|---|
| started_once_and_reused | display `TestEnsure/started once and reused` |
| dead_bridge_restarted_without_a_new_window | display `TestEnsure/a dead bridge is restarted without a new window` |
| stopping_a_browser_leaves_the_server | display `TestEnsure/stopping a browser leaves the server`; launcher `TestStopAndCloseChrome` |
| window_searched_by_this_chromes_pid | x11 `TestFindAndClose` (windows by pid and class) |

### Slots (start's choices)

Account Chromes have one fixed user-data-dir now (`chrome-nested-<name>`),
so the Python's numbered instances (`-2`, `-3`, ...) and CDP instances are
gone: a Chrome that cannot be reused is refused, never routed around.

| Python | Go |
|---|---|
| running_is_returned | launcher `TestStartIdentifiesValidatesAndGrants` (reuse) |
| none_exists_creates_first | launcher `TestStartNewChromeNeedsUser` |
| stopped_profile_started_before_a_new_one_is_made | launcher `TestStartChecklist/a stopped Chrome is started again, not made anew` |
| wrong_setup_left_running_and_a_new_profile_made | Changed: left running and refused (one dir per Chrome): launcher `TestWrongSetupIsLeftAlone` |
| wrong_one_skipped_right_one_returned | Not applicable (one dir per Chrome) |
| cdp_gets_its_own_profile, cdp_instance_not_used_without_cdp, cdp_instance_reused_with_cdp | A CDP Chrome is its own configured Chrome (its own name and directory), not an instance; launcher `TestCDPNeverImplicitDefault`, `TestCDPStatusAndReuse` (2026-12-06-claude-chrome-cdp-test-checklist.md) |
| not_responding_is_not_routed_around | launcher `TestRepair/an answering Chrome is never restarted` |
| recovers_by_itself_on_second_look | launcher `TestRepair/it recovers by itself on the second look` |
| suspended_process_is_resumed | launcher `TestRepair/a suspended process is resumed` |
| lost_window_is_reopened | launcher `TestRepair/a lost window is reopened` |
| hung_chrome_is_restarted_on_its_own_profile | launcher `TestHungChromeIsRestarted` |
| answering_chrome_is_never_restarted | launcher `TestRepair/an answering Chrome is never restarted` |
| hung_chrome_with_the_wrong_setup_is_left_alone | launcher `TestWrongSetupIsLeftAlone` (refused before any repair) |
| logged_out_raises_the_window_and_opens_the_login | launcher `TestStartChecklist/a logged-out Chrome is raised with its pages` |
| new_profile_opens_claude_ai_then_the_extension_in_front | launcher `TestStartNewChromeNeedsUser` |
| asking_again_does_not_open_the_pages_again | launcher `TestStartNewChromeNeedsUser`, `TestRepair/a logged-out Chrome is raised with its settings page, once` |
| setup_opens_the_pages_again | launcher `TestRepair/setup opens the pages again` |
| working_second_chrome_returned_when_first_needs_a_login | Not applicable (one dir per Chrome; every Chrome is started by name) |
| working_chrome_gets_no_pages_and_is_not_raised | launcher `TestStartChecklist/a working Chrome gets no pages and is not raised` |
| start_grants_the_browser_to_the_calling_session | launcher `TestStartIdentifiesValidatesAndGrants`; `live` |
| failed_start_revokes_the_grant | launcher `TestGrantRecords/a failed start revokes only that Chrome's grant` |
| stop_deletes_the_records_of_that_chrome_only | launcher `TestGrantRecords/stop deletes the records of that Chrome only` |
| stop_display_deletes_all_records | launcher `TestGrantRecords/stop-display closes every Chrome and deletes all records` |
| forget_deletes_the_records | launcher `TestGrantRecords/forget refuses while connected, then deletes the records` |
| refresh_deletes_the_records | Not ported: no `--refresh`; a Chrome is remade by stopping it and deleting its dir |
| restarting_a_hung_chrome_keeps_other_sessions_records | launcher `TestGrantRecords/restarting a hung Chrome keeps other sessions' records` |
| purpose_gets_its_own_chrome, general_start_never_gets_a_purpose_chrome | launcher `TestStartChecklist/without CLAUDE_CHROMES the default is the account Chrome, never a purpose one`, `TestStartRefusals/the default is the first of CLAUDE_CHROMES` |
| stopped_purpose_profile_is_started | launcher `TestStartCommandLine` |
| unknown_purpose_is_not_created_by_accident, purpose_created_when_asked | Changed: a purpose Chrome exists when it is in config.json; launcher `TestStartRefusals/unknown name` |
| purpose_with_wrong_setup_gets_no_second_profile | launcher `TestWrongSetupIsLeftAlone` |
| purpose_is_never_a_copy_refreshed_or_debugged | launcher `TestStartRefusals/a purpose Chrome is never a copy` |
| chrome_running_without_its_host_limit_is_refused | prep `TestWrongSetup`; launcher `TestWrongSetupIsLeftAlone` |
| settings_are_not_silently_ignored_while_it_runs | prep `TestWrongSetup` (changed hosts make a running Chrome wrongly set up) |
| settings_need_a_purpose | config validation (PR B) |
| status_shows_the_host_limit | launcher `TestStatus` |
| odd_purpose_names_refused | config `ValidChromeName` (PR B) |
| hung_purpose_chrome_restarted_on_its_own_profile | launcher `TestHungChromeIsRestarted` (same code for both kinds) |
| purpose_login_missing_asks_the_user | launcher `TestStartNewChromeNeedsUser` (same code) |
| purpose_ids_are_never_taken_for_a_general_profile | launcher `others` passes every other Chrome's ID as known; mcp `TestIdentify/known IDs are never candidates` |
| status_and_stop_know_purpose_chromes | launcher `TestStatus` |
| stop_closes_windows_before_signalling | `live` (graceful close keeps the theme) and display `CloseWindows`; x11 `TestFindAndClose` (WM_DELETE_WINDOW) |
| stop_display_closes_every_chrome_first | launcher `TestStopAndCloseChrome`, `TestGrantRecords/stop-display…` |
| a_reused_chrome_gets_its_guard | launcher `report` installs it on every success; `TestLogoutGuard` |
| adopt_moves_the_profile_and_keeps_its_id | launcher `TestAdopt` |
| adopt_refuses_a_profile_in_use | launcher `TestAdopt` |
| adopt_refuses_to_overwrite | launcher `TestAdopt` |
| adopt_refuses_the_users_own_chrome_and_non_profiles | launcher `TestAdopt` |
| device_id_kept_with_the_profile | launcher `TestStartIdentifiesValidatesAndGrants` (meta) |
| never_logged_in_asks_the_user_instead_of_piling_up_profiles | launcher `TestStartNewChromeNeedsUser` (second start reuses it) |
| new_one_not_logged_in_exits_2_and_stays_running | launcher `TestStartNewChromeNeedsUser` |
| asked_source_must_match | launcher `sourceMatches` |
| refresh_of_a_running_profile_refused | Not ported: no `--refresh` |
| mcp_server_failure_starts_nothing | launcher `TestIdentity/the browser MCP server failing starts no Chrome` |
| second_start_waits_for_the_first | state `TestLockSerialises` |
| stop_needs_a_name_when_several_run | chromecli `TestLauncherUsage` (stop always needs NAME) |
| other_accounts_instances_ignored | launcher `TestStartRefusals/another account's Chrome` (an account Chrome: refused), `TestStartOwnPurposeChrome` (a purpose Chrome: the session account's own is added and started, the other's is left running and unchanged) |
| (new) start --purpose adds a purpose nobody has; the next account's is made like it | launcher `TestStartNewPurpose`; config `TestPurposePerAccount` |
| review fix: under a `CLAUDE_CHROMES` list that names another account's purpose Chrome, start and check reach the account's own by the listed name, its own name and no name; `--hosts`/`--home` are refused there | launcher `TestOwnPurposeChromeUnderList`, `TestOwnPurposeRefusals/a session with a list…` |
| review fix: a Chrome another session added after config.json was read is seen under the start lock; an existing user-data-dir is not taken over | launcher `TestOwnPurposeChromeAddedMeanwhile`, `TestOwnPurposeRefusals/a directory that is there already…` |
| review fix: doctor fails an account Chrome listed by another account's profile and only notes a purpose Chrome; an empty `--purpose`, `--hosts` or `--home` is a usage error | cli `TestDoctorConfig`; chromecli `TestLauncherUsage` |
| (new) a home changed in config.json while the Chrome runs is reported by start and status, and the Chrome is kept; the home it was started with is found in the command line as Chrome rewrites it (one string, spaces between the arguments) | launcher `TestHomeChangedWhileRunning`; prep `TestHomeChanged` (both forms of command line; a home with a space, an upper-case scheme or a URL inside it; switches after it) |
| (new) what adding refuses: outside CLAUDE_CHROMES, bad hosts or home, a taken name; check adds nothing | launcher `TestOwnPurposeRefusals`; chromecli `TestLauncherUsage` |

## test_guard_browser.py → guard `guard_test.go`

| Python | Go |
|---|---|
| nothing_set_up_refuses_and_names_the_skill | `TestNothingSetUpRefusesAndNamesTheCommand` (names `claude-chrome start` and CLAUDE_CHROMES) |
| listing_allowed_once_set_up | `TestListingAllowedOnceSetUp` |
| set_up_but_not_selected_refuses_and_names_the_id | `TestSetUpButNotSelectedRefusesAndNamesTheID` |
| selected_allows | `TestSelectedAllows` |
| selecting_another_id_refused | `TestSelectingAnotherIDRefused` |
| refused_select_does_not_undo_the_selection | `TestRefusedSelectDoesNotUndoTheSelection` |
| select_that_never_answers_does_not_count | `TestSelectThatNeverAnswersDoesNotCount` |
| select_that_fails_does_not_count | `TestSelectThatFailsDoesNotCount` |
| select_result_as_plain_string | `TestSelectResultAsPlainString` (+ `TestSelectResultAsContentObject`) |
| late_result_of_another_id_does_not_count | `TestLateResultOfAnotherIDDoesNotCount` |
| switch_browser_always_refused | `TestSwitchBrowserAlwaysRefused` |
| batch_may_not_choose_the_browser | `TestBatchMayNotChooseTheBrowser` |
| batch_that_cannot_be_read_refused | `TestBatchThatCannotBeReadRefused` |
| new_start_needs_a_new_select | `TestNewStartNeedsANewSelect` |
| record_is_for_one_session | `TestRecordIsForOneSession` |
| odd_session_ids_refused | `TestOddSessionIDsRefused` |
| chrome_being_dead_is_not_the_hooks_business | **Changed on purpose:** a selected Chrome that no longer runs is refused, from its state file and /proc only (`TestDeadSelectedChromeRefused`, `TestChromeAlive`) |
| session_start_deletes_only_its_own_record | `TestSessionStartDeletesOnlyItsOwnRecord` |
| other_tools_untouched | `TestOtherToolsUntouched` |
| refusal_reaches_the_model | `TestRefusalReachesTheModel`; chromecli `TestGuardCommand` |
| bug_blocks | `TestBugIsAnError`; chromecli `TestGuardCommandFailsClosed` (exit 1, not 2: see the PR) |
| unreadable_record_blocks | `TestUnreadableRecordIsAnError` |
| missing_or_broken_grants_module_blocks | Not applicable: one binary, no module to lose |
| hook_does_not_load_the_launcher | `TestStartsNoProcess`; `guard` starts nothing, and reads config.json only to name the Chromes in a refusal (`TestNothingSetUpNamesTheDefaultChrome`) |
| hooks_json | Not in this repo (hooks wiring is PR D); README shows the entries |
| (new) | `TestSeveralChromes`, `TestAPythonGrantIsHonoured`, `TestPostWritesNothing` |

## test_guard_playwright.py → guard `playwright_test.go`

| Python | Go |
|---|---|
| virtual_displays_allowed | `TestVirtualDisplaysAllowed` |
| desktop_or_unknown_display_asks | `TestDesktopOrUnknownDisplayAsks` |
| no_display_at_all_asks | `TestNoDisplayAtAllAsks` |
| wayland_socket_asks_even_with_a_virtual_display | `TestWaylandSocketAsksEvenWithAVirtualDisplay` |
| wayland_session_asks_as_chrome_tries_the_default_socket | `TestWaylandSessionAsks` |
| empty_wayland_variable_is_no_wayland | `TestEmptyWaylandVariableIsNoWayland` |
| headless_allowed | `TestHeadlessAllowed` |
| attaching_to_a_running_browser_asks | `TestAttachingToARunningBrowserAsks` |
| confirmed_browser_already_open_does_not_ask_again | `TestConfirmedBrowserAlreadyOpenDoesNotAskAgain` |
| each_server_judged_on_its_own | `TestEachServerJudgedOnItsOwn` |
| server_not_found_asks | `TestServerNotFoundAsks` |
| any_of_several_candidates_on_the_desktop_asks | `TestAnyOfSeveralCandidatesOnTheDesktopAsks` |
| closing_never_asks | `TestClosingNeverAsks` |
| ask_reaches_the_user, other_tools_untouched | `TestPlaywrightThroughRun` |
| bug_blocks | `TestBrokenClaudeJSONIsAnError`; chromecli `TestGuardCommandFailsClosed` |
| real_process_tree | `TestRealProcessTree` |
| hooks_json_fails_closed | Not in this repo (PR D) |

## The theme is installed by `start` (issue #30)

No Python equivalent: there the theme was Chrome's seed colour.

| Behaviour | Test |
|---|---|
| a new account Chrome made with `--fresh` has the theme registered and named, and `start` says `theme: ok` with no hint | launcher `TestStartInstallsTheTheme/an account Chrome made empty`, `TestStartIdentifiesValidatesAndGrants` |
| a copy of the user's profile, which named another theme, has ours, without the other's `pack` | launcher `TestStartInstallsTheTheme/an account Chrome copied…`; prep `TestEnsureTheme/a copy that names a theme it no longer has` |
| a purpose Chrome has its account's theme, or its own with `color` | launcher `TestStartInstallsTheTheme/a purpose Chrome…` (both), `TestStatus` |
| a Chrome moved in with `adopt` gets it at its first start, its preferences kept | launcher `TestStartInstallsTheTheme/a Chrome moved in with adopt…` |
| a profile made before this gets it at its next start; a further start changes nothing in Preferences | launcher `TestStartInstallsTheTheme/a profile made before…`; prep `TestEnsureTheme/what Chrome made of the entry is left as it is, with its hash` |
| the registration is location 4 and the resolved path; a new or changed one has its integrity hashes removed, other extensions' kept | prep `TestEnsureTheme` (`a profile Chrome never started`, `an entry … is replaced, and its hashes dropped`); theme `TestExtensionIDResolvesLinks` (`Resolve`) |
| an entry of another directory, not unpacked, or turned off is replaced | prep `TestEnsureTheme/an entry …` (four cases), `…/empty disable reasons are not turned off` |
| review fix: a profile has one of claude-chrome's themes registered: a start (and `--seed-colour`) removes, with its hashes, every other location-4 entry directly in the themes directory (as written or resolved, its directory gone or not), and one in another `…/claude-chrome/themes/` or behind a link in the themes directory that still holds a manifest claude-chrome wrote; never another unpacked extension, a deeper or sibling path, an entry of another location, or an old data directory's whose manifest is gone or not ours | prep `TestOtherThemesAreRemoved` (four cases); theme `TestMade`; launcher `TestThemeOfAnotherDirectoryIsRemoved` (a purpose Chrome given and losing its own colour; `--seed-colour`) |
| Preferences that do not parse are an error and are not rewritten | prep `TestEnsureTheme/Preferences that do not parse…` |
| a changed colour removes Chrome's `Cached Theme.pak`; the same colour keeps it; one older than the manifest goes | theme `TestWriteDropsChromesCacheOfOldColours`; launcher `TestThemeColourChange` |
| `theme: ok` needs the registration and the name; a theme only named is missing | theme `TestWriteAndStatus` |
| `status` says `theme: missing` when the theme's manifest or directory is gone | launcher `TestThemeStatus/the theme's files are gone` |
| a running Chrome without its theme is told to stop and start, not to Load unpacked | launcher `TestThemeStatus/a running Chrome that was started without it…` |
| theme files that cannot be written are a warning; the Chrome starts | launcher `TestThemeStatus/theme files that cannot be written…` |
| review fix: the advice to stop and start is given only when it would help: not for a Chrome this `start` launched or restarted (it has the one warning that says why), and not when the theme's files cannot be written (it says the theme cannot be installed) | launcher `TestThemeStatus/theme files that cannot be written…` (no stop advice), `…/a running Chrome without it is not told to restart when the theme cannot be written`, `…/a Chrome that start had to restart is not told to restart` |
| review fix (security): a theme is registered only when the themes directory and the theme's directory (links resolved) and `manifest.json` (a regular file, not a link) belong to the user and cannot be written by group or everyone; otherwise nothing is written into the directory, the theme is not registered, a registration of before is removed, `start` warns with the path and what is wrong, and the Chrome starts with `theme: missing` and no advice to restart | theme `TestInstallChecksWhoCanWrite` (owner, the three modes on each of the three, a linked manifest, a file for a directory, links resolved, nothing written); launcher `TestThemeDirectoryIsOnlyTheUsers` (six refusals, a new Chrome) |
| review fix (security): the registered manifest is the one `start` wrote, whatever was there, and has no key that names a file to run; another file in the directory is left and is not part of the theme | launcher `TestThemeDirectoryIsOnlyTheUsers/a link to a directory of the user's own…`; theme `TestManifestKeys`, `TestMade` |
| `--seed-colour` writes the seed colour and takes the extension out; the next start without it puts it back | launcher `TestSeedColourInsteadOfTheTheme`; prep `TestRemoveTheme`, `TestHardenPrefs/seed colour only when asked` |
| review fix: `--seed-colour` takes the extension out whether or not the theme's files can be written (it writes none, and warns of none) | launcher `TestSeedColourWhenTheThemeCannotBeWritten` |
| review fix: Chrome's cached colours that cannot be removed are a warning of their own; the manifest is written and the theme registered, `theme: ok` | theme `TestStalePack`; launcher `TestCachedColoursThatCannotBeRemoved` |
| review fix: a Chrome started with `--seed-colour` reads `theme: missing (seed colour)` in `start` and `status`, and a later `start` without the flag that finds it running gives no advice to restart; a theme missing for another reason still reads `theme: missing` with the advice | launcher `TestSeedColourChromeIsNotToldToRestart`; theme `TestWriteAndStatus` (`Seeded`) |
| a real Chrome draws its frame in the theme's colour after a first start, takes the registration as its own (fills it in, writes `pack` and the cache), and shows a changed colour at the next start | `live`: `TestLive/Chrome shows the account's colour`, `…/Chrome took the theme as its own`, `…/a changed colour shows at the next start` |
| review fix: a real Chrome whose profile also had another of claude-chrome's themes registered (another directory, another colour) comes up with only its own registered and in its own colour | `live`: `TestLive/a theme of another directory is no longer registered` |

## Live (`make test-chrome-live`)

`internal/x11` `TestLiveXvfb` and `internal/chromecli` `TestLive`: private
Xvfb from :70 up with a cookie, a private dbus-daemon with
xdg-desktop-portal and its GTK backend, a fresh profile under ./_tmp, real
Xephyr, clipboard bridge (dummy strings), xdg-dbus-proxy, Chrome, scopes and
logout guard unit. Checked: filtered bus and scope, no debugging port, the
grant, the bridge both ways, the theme installed by `start` (the frame's
colour read off a screenshot at the first start, with nothing done in
chrome://extensions; what Chrome then wrote to Preferences, so the derived
extension ID matches Chrome's; a colour changed while stopped; an old
theme's registration removed), Load
unpacked's chooser inside the nested display and not on the desktop,
`theme: ok` after a graceful close, the guard unit
removed with its Chrome and closing Chrome when stopped, and stop-display.
Only Claude Code is faked.

## VNC and Chrome Remote Desktop modes, doctor, window driving

New in `docs/superpowers/plans/2026-12-06-claude-chrome-remote.md`; no
Python counterpart except where named. `x11` is `internal/x11`.

| Case | Go |
|---|---|
| VNC password file is `vncpasswd -f`'s format | display `TestObfuscatePassword` (vector from `vncpasswd -f`); `TestPasswordFile` (0600, 8 random characters, replaced whole); live `TestLiveVNC/the password file is vncpasswd's format`, `.../RFB offers only VncAuth, which takes the file's password` |
| Xtigervnc command line (no TCP port: `-rfbport -1`, the 0600 `-rfbunixpath` socket; VncAuth, password file, `-auth`, `-noreset`), in a scope, no secret on any command line or environment | display `TestVNCDisplay/vnc mode starts Xtigervnc with a password, a cookie and openbox`; live `TestLiveVNC/Xtigervnc listens on a 0600 socket only...` (socket owner, mode and SO_PEERCRED pid; no TCP listener in /proc/net/tcp{,6}) |
| openbox when installed, none when missing; no clipboard bridge on VNC | display `TestVNCDisplay` (same, and `without openbox, no window manager`); launcher `TestVNCMode` |
| `auto` without a desktop uses VNC (with a warning); with one still nests Xephyr; `xephyr` mode still refuses | display `TestVNCDisplay/auto without a desktop...`, `.../auto with a desktop still nests Xephyr`, `.../xephyr mode without a desktop refuses` |
| VNC display number: socket file, lock and abstract-socket answer skipped; `vnc_display` pinned, and refused when in use; none free; a socket path too long refused before starting | display `TestVNCDisplay/used numbers are skipped`, `.../a socket path too long for a Unix socket is refused before starting`, `.../a pinned display is used, and refused when in use`, `.../no free display`; live (pinned to a free display from :70) |
| Missing Xtigervnc names the package | display `TestVNCDisplay/missing Xtigervnc names the package` |
| SO_PEERCRED: another user's server on the new number refused and stopped; a reused display checked again | display `TestVNCDisplay/another user's server...`, `.../a reused display is checked again: owner and cookie`; live (`len(PeerUIDs) == 2`, all ours) |
| Missing or empty cookie file is a hard error (start and reuse); a cookie file that cannot be written stops startVNC before Xtigervnc runs | display `TestVNCDisplay/a cookie file that cannot be made stops it before Xtigervnc starts`, `.../a cookie file that cannot be made is a hard error`, `.../a reused display is checked again: owner and cookie`; live (emptied cookie: `start` exits 1) |
| X refuses a client without the cookie | live `TestLiveVNC/the X display takes only clients with its cookie, and is ours` |
| NEEDS USER prints the ssh tunnel, `vncviewer localhost::59NN` and where the password file is, never the password | display `TestAccess`; launcher `TestVNCMode` |
| status, stop-display (VNC, openbox, password and cookie files), logout guard after the VNC unit | launcher `TestVNCMode`; live (stop-display: X socket, VNC socket, files and openbox gone; guard unit active) |
| Chrome Remote Desktop: daemon's Xvfb or Xorg with its `-auth`, host process environment, not another Xvfb, not without `~/.config/chrome-remote-desktop`, not another uid's, still checked by `usable`, after the caller's DISPLAY | display `TestChromeRemoteDesktop` (fake /proc) |
| XTEST FakeInput bytes, no XTEST | x11 `TestFakeInput`, `TestNoXTEST`; live `TestLiveXvfb` (motion moves the pointer) |
| GetImage in strips, masks, clipping, size cap | x11 `TestCapture`, `TestCaptureLimit`; live `TestLiveXvfb`, `TestLiveVNC/click and screenshot` |
| Keyboard mapping, Shift level, lower-case-only letters; keysyms for characters and names | x11 `TestKeymap`, `TestKeysyms`; live `TestLiveXvfb` (a, A, <, Return, Shift, Control in Xvfb's map) |
| GetGeometry + TranslateCoordinates | x11 `TestGeometry` |
| windows: viewable top-levels, topmost first, client inside a frame | display `TestWindowsList`; live `windows` |
| click: lands only on the Chrome's window, focuses it, refuses another client's window, no window, off-screen, bad button; `--window` relative | display `TestClick`; launcher `TestDriving`; live `click` |
| type: Shift where needed, focus moved to the Chrome unless one of its windows has it, untypeable text refused before any key, length cap | display `TestType`; launcher `TestDriving` (stdin); live (a typed `data:` page's random title read back with `windows`; `\a` refused) |
| key: combos, all checked before the first is pressed | display `TestKeys`; live `key ctrl+l`, `key Return` |
| screenshot: screen and `--window`, PNG 0600 | display `TestScreenshot`; launcher `TestDriving`; live (decoded, 1280x900, not blank) |
| driving refuses a Chrome not running, or whose display is not ours, before connecting | launcher `TestDriving` |
| doctor: per mode required/optional programs with apt lines, linger, user manager, config error, Chromes, exit 1 | launcher `TestDoctor`; chromecli `TestDoctorCommand`; live `TestLiveVNC/doctor on a VNC host` |
| New commands in help, usage errors exit 64 | chromecli `TestHelpHidesInternalCommands`, `TestLauncherUsage` |
| Reused VNC server: its /proc arguments (`-auth`, `-SecurityTypes VncAuth`, `-PasswordFile`, the socket, no TCP port) and its socket (this user's, 0600, held by that Xtigervnc) checked; a new server's socket checked too | display `TestVNCDisplay/a reused server is checked again: its arguments and its socket`, `.../a socket of a new server that others can use stops it` |
| Access: `ssh -L 59NN:<socket> HOST`, viewer and password-file recipe | display `TestAccess`; launcher `TestVNCMode` |
| A desktop served by Xvfb, or by a Xephyr or VNC server not ours, is passed over (SO_PEERCRED, /proc); Chrome Remote Desktop's Xvfb is used | display `TestDesktopServerKind` |
| type/key/click: focus (or the window under the point) checked under a server grab before every character, combination or click; focus moving mid-run stops all further input | display `TestInputStopsWhenFocusMoves` |
| Keys or buttons held when something fails are released on a new connection; a held modifier, Caps Lock or button refused up front (Num Lock fine) | display `TestStuckKeysReleased`, `TestHeldModifiersRefused` |
| screenshot raises the Chrome's window; `--window` waits until no other client's window covers it | display `TestScreenshot`, `TestScreenshotWindowCovered` |
| `windows NAME` lists only NAME's windows, `--all` every client's | launcher `TestDriving` |
| `screenshot -o`: new 0600 file renamed into place, a symlink refused | launcher `TestScreenshotOutput` |
| `x` checks the display's owner | launcher `TestXChecksTheDisplayOwner` |
| `key A` is Shift+a; `plus` names `+` | x11 `TestKeysyms`; display `TestKeys` |
| `stop` closes the browser a Chrome relaunched itself as (its uid and --user-data-dir), gracefully then SIGTERM | launcher `TestStopRelaunched` |
| doctor: the VNC display and socket it would take; a pinned `vnc_display` in use FAILs; Chrome Remote Desktop set up but no session | launcher `TestDoctor/vnc mode names...`, `.../a pinned vnc_display in use fails`, `.../Chrome Remote Desktop set up, but no session` |
| A held modifier, Caps Lock or button appearing mid-run stops type/key/click at the next step (checked inside each grab) | display `TestHeldModifierMidRun` |
| click returns only once the display shows its button up (a window manager's synchronous grab queues the release), so the next command is not refused for it; a button still down after 2 s is an error | display `TestClick/returns only once the display shows the button up`, `TestClick/a button the window manager never lets up is an error`; live `TestLiveVNC/click and screenshot` (two clicks back to back) |
| `release`: every key and button QueryKeymap/QueryPointer report down released, Caps Lock toggled off, nothing sent when nothing is held; same display checks as driving; not refused for held keys | x11 `TestKeysDown`; display `TestRelease`; launcher `TestRelease`; chromecli `TestLauncherUsage`; live `TestLiveVNC/windows, key, type...` (`release live`) |
| `caps_lock` names Caps Lock | x11 `TestKeysyms` |
| ServerPID: the socket file and the abstract socket must name the same pid (either alone will do); disagreeing sockets refuse the desktop | x11 `TestServerPIDAgrees`, live `TestLiveXvfb`; display `TestDesktopServerKind` (`:6`) |

## Copying a profile while the user's Chrome runs

No Python counterpart: the Python refused to copy while Chrome ran.

| Case | Go |
|---|---|
| A running Chrome is copied from, not refused, and said so | launcher `TestStartRefusals/a copy is taken while the user's Chrome runs` (its fake Chrome writes nothing: the copy under writes is proven in prep) |
| A file changed (or replaced by a rename) after its first look is copied again | prep `TestHotCopyFiles/a file changed while it is copied is copied again`, `.../a file replaced by a rename is copied again` |
| A file changing on every try: 5 copies, then the last kept and reported | prep `TestHotCopyFiles/a file that changes on every try is given up on and reported` |
| A file written in the last 25 ms waits; a whole-second mtime waits 2 s | prep `TestHotCopyFiles/a file written just now waits until it is quiet` (measured from the file's own mtime); `TestCoarseTimestamps` (synthetic stat, and a real file given a whole-second mtime) |
| An mtime an hour in the future (fine or whole-second) on an essential database and a LevelDB file: settled, nothing dropped, one fresh window in all | prep `TestFutureMtimes` (real sqlite3) |
| Many future-mtime files cost about one fresh window in all, not one each (200 fine: 5.2 s before, 0.08 s after; 50 whole-second: 15 s before, 0.31 s after) | prep `TestManyFutureMtimes` |
| The one wait holds for a profile that is a symbolic link and for an extension directory (`copyTreeInto`); a profile path with a trailing slash keeps the survey's top-level exclusions | prep `TestFutureMtimesOneWait` (each 15 s before, 0.32 s after), `TestSurveyUncleanPath` |
| A future-stamped file whose look changes waits again: the time an earlier look held does not count | prep `TestFutureClockWriterLookChanges` (fails when a changed look does not reset its first sighting) |
| A writer whose clock is ahead rewrites a file, same size, within its own timestamp tick (ctime faked to its mtime): not taken as settled on that try, the copy holds the rewrite | prep `TestFutureClockWriter` (fails without the held-look rule) |
| A source deleted mid-copy is left out; a destination that cannot be written is an error; a missing extension directory is an error; `-shm` never copied | prep `TestHotCopyFiles/a file deleted before it is copied is left out`, `TestHotCopyDestinationErrors`, `TestCopyTreeIntoMissingSource`, `TestHotCopyFiles/the shared-memory index is never copied` |
| A goroutine rewriting a file in place while it is copied, stopped by the first try's after-copy hook after one more whole version: the copy retries, and the settled copy is one whole version | prep `TestHotCopyFiles/a writer goroutine never leaves a torn copy` (600 runs, 30 processes on one CPU each, no failure) |
| A database, `-journal` and `-wal` copied and retried as one group: a sidecar changing or appearing, a commit (database written, journal deleted) between the database's copy and the journal's | prep `TestHotCopySQLiteGroup` |
| A WAL-mode database with a live writer committing during the copy: retried, the rows only in its `-wal` reach the copy, the copy checks out | prep `TestHotCopyWALDatabase` (real sqlite3; fails when `-wal` is not copied) |
| A LevelDB directory is one group: a compaction mid-copy copies it again; a log-only change is taken after 5 copies; tables changing past the budget leave the directory out, reported in `DroppedStores` | prep `TestHotCopyLevelDB` |
| A change to LevelDB's text log only (`LOG`, `LOG.old`) is a log-only change | prep `TestLevelDBInfoLog` |
| JSON files must parse: recopied, then an error | prep `TestHotCopyJSON` |
| Databases told by header; quick_check in the copy; a hot journal rolled back; a torn copy recopied; unimportant ones dropped and essential ones an error after 3 copies; missing sqlite3 named | prep `TestHotCopyChecksDatabases` (real sqlite3) |
| A database that never held still fails its check even when quick_check passes: essential an error, others dropped, one that settles on a later copy kept; an essential one without a header fails | prep `TestHotCopyUnsettledDatabases` (real sqlite3) |
| Guard for a state SQLite never leaves but a live write may show (an empty main file beside a non-empty sidecar): an essential one whose `-wal` or `-journal` keeps changing is an error; another that is only a `-wal` and never settles is left out | prep `TestEmptyMainWithSidecar` (the `-journal` case fails without the any-file check, the non-essential `-wal` case without the empty-main-with-`-wal` case) |
| A scrub failure after a copy that checks out still leaves no copy | launcher `TestStartChecklist/a scrub failure leaves no copy and launches nothing` |

## Tab completion (issue #99)

New in Go: the Python had none. `cli` is `internal/chromecli`.

| Check | Go |
|---|---|
| `__complete` offers every command help lists and their flags, and no internal one (`clipbridge`, `scope-exec`, `cdp-broker`) | chromecli `TestChromeTableCoversHelp`, `TestChromeComplete` |
| A NAME completes from config.json's Chromes; a config.json that does not load gives no names, no error, and commands still complete | chromecli `TestChromeComplete` |
| Flags are offered after a NAME too (the commands take them anywhere); a flag the command does not take ends completion (review of PR #100) | chromecli `TestChromeComplete` |

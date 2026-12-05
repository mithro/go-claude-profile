# claude-chrome CDP: test checklist

What the dot-claude nested-chrome plugin's CDP did (`nested_chrome.py
--cdp/--port`, `cdp_eval.py` and their tests in `test_nested_chrome.py`, as
on its main branch), what the pipe design adds, and where each is covered.
`cdp` is `internal/chrome/cdp`, `launcher` `internal/chrome/launcher`,
`prep` `internal/chrome/prep`, `config` `internal/config`, `cli`
`internal/chromecli/cli_test.go`, `live` `internal/chromecli/live_cdp_test.go`
(`TestLiveCDP`, build tag `chromelive`, `make test-chrome-live`).

## From the Python

| Python | Go |
|---|---|
| off_by_default | config `TestChromeCDP`; launcher `TestCDPLaunchArgs` (a Chrome without `cdp` gets no `--cdp` and no remote-debugging switch) |
| opt_in (`--cdp`) | config `chromes.<name>.cdp` instead of a flag (spec, CDP); config `TestChromeCDP` |
| fixed_port_opts_in (`--port`) | Not ported: there is no port. prep `TestWrongSetupCDP` refuses `--remote-debugging-port` even on a CDP Chrome; live checks no `DevToolsActivePort` is written |
| status_lists_cdp_off | launcher `TestCDPStatusAndReuse` (`cdp up`, `cdp gone`); live `status shows cdp up` |
| cdp_gets_its_own_profile, cdp_instance_not_used_without_cdp, cdp_instance_reused_with_cdp | A CDP Chrome is a configured Chrome of its own; launcher `TestCDPNeverImplicitDefault` (never the implicit default), `TestCDPStatusAndReuse` (a running Chrome whose `cdp` differs from config.json is not reused) |
| purpose_is_never_a_copy_refreshed_or_debugged | Purpose Chromes may be CDP Chromes now (config `TestChromeCDP`); their host limit still applies to pages' `fetch()` |
| `cdp_up` checks the port is our Chrome's (`DevToolsActivePort`) | cdp `TestDialChecksSocket` (socket of this uid, mode 0600, served by this uid) |
| `cdp_eval.py --url` (first tab whose URL contains it) | `--url-match REGEX` (first tab whose URL matches); launcher `TestCDPCommands`; live `eval` |
| `cdp_eval.py` awaits promises, prints strings raw | `--await` opts in; values always JSON; cdp `TestEval`; live `eval` |
| `cdp_eval.py` exits non-zero with the exception | cdp `TestEval`; launcher `TestCDPCommands`; live `eval` (thrown error, rejected promise) |
| `cdp_eval.py --file` | `EXPR` `-` reads stdin (1 MiB bound); launcher `TestCDPCommands` |

## New with the pipe

| Behaviour | Test |
|---|---|
| Chrome speaks CDP on fd 3/fd 4 with `--remote-debugging-pipe`, through the `google-chrome` wrapper, on a non-default user-data-dir | spike in the plan; live |
| NUL framing: bounded, an oversized message skipped without losing the next, truncation an error | cdp `TestReadMsg` |
| Broker: ids renumbered; a late answer for a client that left is dropped | cdp `TestBrokerRenumbers`, `TestBrokerDropsLateAnswers` |
| Broker: a peer of another uid is closed unanswered and never reaches Chrome | cdp `TestBrokerRefusesOtherUID` |
| Broker: malformed requests close the connection | cdp `TestBrokerRefusesMalformed` |
| Broker: a client's sessions detached when it leaves; other sessions' events not sent to it | cdp `TestBrokerSessions` |
| Broker: socket 0600; a stale socket replaced, anything else refused | cdp `TestBrokerSocket`, `TestListenReplacesStaleSocket`; live |
| Broker ends with Chrome and removes its socket | cdp `TestBrokerEndsWithChrome`, `TestWrap`; live `stop ends the broker and removes its socket` |
| Launch: bash moves Chrome's ends to 3 and 4; the broker's input end stays in Chrome; nothing leaks when the broker fails | cdp `TestWrap`, `TestWrapBrokerFails` |
| A broker that dies leaves Chrome running; status `cdp gone`; start refuses to reuse it; stop removes the socket | launcher `TestCDPStatusAndReuse`, `TestCDPStopRemovesStaleSocket`; live |
| scope-exec gets `--cdp SOCKET`, Chrome `--remote-debugging-pipe` | launcher `TestCDPLaunchArgs`; live |
| `cdp` refused: no session id, no grant, another session's grant, not a CDP Chrome, stopped, broker gone | launcher `TestCDPRefusals`; live `a session without a grant is refused` |
| `tabs` lists pages only, tab-separated or JSON | cdp `TestPages`; launcher `TestCDPCommands`; live `tabs` |
| `eval` target choice: `--tab`, `--url-match`, the only tab, refused when ambiguous or unmatched | launcher `TestCDPCommands` |
| `eval` values: undefined null, NaN as a string | cdp `TestEval` |
| `--timeout` bounds a call that is never answered | cdp `TestDeadline` |
| Usage errors exit 64 | cli `TestUsageErrors` |

## After review

| Behaviour | Test |
|---|---|
| A promise without `--await` exits 1 ("add --await"), not `{}`; objects read by value through Runtime.callFunctionOn; the object group released | cdp `TestEval`; launcher `TestCDPCommands`; live `eval` |
| BigInt and -Infinity as JSON strings | cdp `TestEval`; live `eval` (`10n ** 20n`, `-1/0`) |
| `navigator.webdriver` is `true` in a CDP Chrome (README and spec say so) | live `eval` (`WebdriverSeen`) |
| The broker answers every method but its six with an error, and Runtime calls only in the client's own sessions | cdp `TestBrokerAllowsOnlyItsMethods` |
| The broker reports readiness, or why not, on `--ready-fd`; a socket in use fails the launch | cdp `TestWrapSocketInUse`, `TestWrapBrokerFails` |
| An expression starting with `-` needs `--` | cli `TestCDPExpressionAfterDashes`; live `eval` |
| The hook's hint never names a CDP Chrome as what `start` starts | guard `TestNothingSetUpNamesTheDefaultChrome` |

# Measured: the repeated rules for what a gate runs

```yaml
date: 2026-12-28
commit: e60ad5019
by: cuts-gate-scopes, darn writer on claude-opus-5-6
status: open
outcome: >-
  open; nothing has yet acted on the study.
```

| Cut | Before, after | Tests | Test processes | Git calls | Gate CPU s | Gate wall s | Binary KB | Command CPU | Command memory | Command processes | Load | Effect or other reason |
|---|---|---|---|---|---|---|---|---|---|---|---|---|
| cut:cuts-gate-scopes | e60ad5019, 41e40778d | 40,279 → 40,217 | 57,633 → 57,632 | 55,411 → 55,415 | 839.4 → 883.8 | 129.0 → 192.8 | 104,510 → 104,492 | none over the limit | `version` 41.3 → 44.8 MB, not shown to come from the cut, see Spread | none | 6.3 to 24.4 | Tests fell by 62, each named below. No other figure passed its limit in the cut's favour. The other reason: one marker scan, one scope flow, one checkout for red-first and one reader of JSON with comments in place of copies, and the farm rules stand where they are used. |

## Tests that are gone

71 names are gone and 9 are new.
All that are gone tested functions of `lymnet/farmcore` that had one caller and are now part of it, in `internal/gatecli`.

- `TestRunBar` with its 22 cases.
  `TestFarmBar` holds a row for each bar and for the runs that go; its row for a call outside a hub is new.
- `TestAttemptEndOf` with its 10 cases.
  `TestRunFarmAttemptJudgesOnTheCallersSide` covers the ends with a result and the fallback;
  its rows for a refused run and for low free space ahead of every other cause are new.
  The tests in `farmattempt_integration_linux_test.go` cover the passed deadline, the cancelled call and the run with no result.
  Two orders had no test at `41e40778d`: a result ahead of whatever ended the run after it, and a deadline ahead of a cancel.
  Each got a row after the measured run, so neither row is in the figures here.
- `TestMayStartListener` with its 5 cases.
  Four new rows of `TestListener` cover it.
  A call outside a hub counts there as one whose hub holds no farm token.
- `TestListenRefusal` with its 6 cases.
  `TestFarmListenAuthenticatesTheFarm` runs `lym gate farm listen` into each refusal;
  the refusals for an empty config file and for a token that cannot be read are new there.
  The rows `AHubWithTheFarmOnServes`, `AnEmptyConfigFileRefusesToListen`, `TheFarmOffRefusesToListen`,
  `ATokenThatCannotBeReadRefusesToListen` and `AFileThatHoldsNoTokenRefusesToListen` of `TestListener`
  cover `listenerToken` in `tier0`.
  They came after the measured run, so they are not in the figures here.
  The case outside a hub moved from `tier0` to `tier1`, where `TestFarmListenAuthenticatesTheFarm` holds it.
- `TestReplaceListener` with its 10 cases.
  The replacing starts in `TestAConnectedFarmThatTakesNoRun` cover each, over a real listener record.
  They are one loop without subtests, so they add no names.
- `TestListenerDrain` with its 12 cases.
  `TestListener` covers each; its rows for the same live peer and for the live peers in another order are new.

The chosen tests of a change stayed the same in each language.
`TestComputeScope_JudgesAChangePerLanguageInAHubOfEveryRow` and the `TestDeriveDiff` and `TestDeriveCards` tests
hold the expected choice as fixed values, the cut changes none of them, and they pass on both sides.

## Spread

Gate calls, one on each side, both green:

| Call | Side | CPU s | Wall s | Processes | Git calls | Tests |
|---|---|---|---|---|---|---|
| 1798470550316523013-1530177 | before | 839.4 | 129.0 | 57,633 | 55,411 | 40,279 |
| 1798471401747107483-1867511 | after | 883.8 | 192.8 | 57,632 | 55,415 | 40,217 |

- CPU time rose by 5.3 %, under the limit of 10 %, so neither side was run again.
- On the after side `internal/gatecli` took 104.6 s, over its budget of 60 s, and the gate ran it once more alone, in 54.5 s.
  Its names stand twice in that log, so the names were compared without repeats.
  The difference of 62 between new and gone names equals the difference in the count of tests.

Commands, 15 timed runs of each build in turn, each cell the median with the lowest and highest in parentheses:

| Command | CPU s before | CPU s after | Peak memory MB before | Peak memory MB after |
|---|---|---|---|---|
| `version` | 0.034 (0.023–0.053) | 0.030 (0.025–0.049) | 41.3 (39.4–42.3) | 44.8 (44.1–46.1) |
| `--help` | 0.028 (0.024–0.048) | 0.028 (0.025–0.042) | 40.7 (39.2–42.2) | 44.0 (42.8–45.7) |
| `board list` | 0.191 (0.169–0.280) | 0.194 (0.169–0.281) | 47.1 (45.5–48.3) | 50.8 (50.1–54.0) |
| `config gate --resolved` | 0.049 (0.044–0.072) | 0.046 (0.038–0.065) | 43.7 (42.8–45.2) | 46.9 (46.4–48.9) |
| `quarry toc internal/gatecli` | 0.909 (0.867–1.021) | 0.899 (0.862–0.969) | 79.4 (76.0–84.7) | 83.0 (78.3–87.7) |
| `loom peers` | 0.763 (0.662–1.359) | 0.785 (0.581–1.404) | 104.6 (101.1–109.1) | 106.4 (104.4–112.9) |
| `loom lint-limits` | 1.241 (1.001–1.700) | 1.188 (1.053–1.413) | 267.8 (206.3–307.0) | 254.1 (220.9–320.6) |
| `fabric status` | 0.103 (0.096–0.124) | 0.103 (0.089–0.118) | 43.0 (41.9–44.4) | 46.6 (45.9–48.2) |

- Every command exited 0 and started as many processes with either build.
- Peak memory rose by about 3.5 MB for the small commands, past the limit of 5 % for five of them.
  `version` and `--help` rose with the rest, and they run none of the changed code.
  [cuts-gate-reports](cuts-gate-reports.md) saw the same rise and did not see it outside the sandbox.
  It was not looked into again here, and its cause is not known.

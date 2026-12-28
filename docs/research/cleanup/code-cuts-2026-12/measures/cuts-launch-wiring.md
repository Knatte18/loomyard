# Measured: the repeated steps to build an engine, a model and a prompt

```yaml
date: 2026-12-28
commit: 8f917b86b
by: cuts-launch-wiring, darn writer on claude-opus-5-6
status: open
outcome: >-
  open; nothing has yet acted on the study.
```

| Cut | Before, after | Tests | Test processes | Git calls | Gate CPU s | Gate wall s | Binary KB | Command CPU | Command memory | Command processes | Load | Effect or other reason |
|---|---|---|---|---|---|---|---|---|---|---|---|---|
| cut:cuts-launch-wiring | 8f917b86b, b912f9e7e | 40,280 → 40,269 | 57,967 → 57,953 | 55,757 → 55,737 | 785.1 → 774.2 | 62.2 → 121.6 | 104,445 → 104,390 | none over the limit | `version` 41.8 → 44.6 MB, not from the cut, see Spread | none | 9.2 to 15.9 | 11 fewer tests, those of the removed comparison; see Tests that are gone. No other figure moved because of the cut. The other reason: a session's model, terminal engine, runner and prompt are each put together in one place, so a new rule for any of them misses no caller. |

## Tests that are gone

11 names are gone and none is new.
All belong to `TestWait_LogsSessionStateBesideItsClassification`: the test itself and its ten cases.
The test covered the removed comparison of the wait loop's own reading with the session's state,
which logged `session state disagrees`,
and also the state history on the run's result and that reading it changes no result.
The row in `internal/shuttleengine/wait_test.go` on a session that stalled on an API error and then died
asserts the name and cause of every state in the history, in order, beside the death cause and the API error.
The session's state is still logged, and no test asserts the log line.

## Spread

Gate calls:

| Call | Side | Commit | CPU s | Wall s | Processes | Git calls | Tests | Result |
|---|---|---|---|---|---|---|---|---|
| 1798458245844963974-1971284 | before | 8f917b86b | 785.1 | 62.2 | 57,967 | 55,757 | 40,280 | green |
| 1798459112773883748-2418432 | after | b912f9e7e | 774.2 | 121.6 | 57,953 | 55,737 | 40,269 | green |

- The after call ran the packages `beamcli` and `tendercli` a second time alone,
  since they stood over their cost baseline and the cut touches them.
  That lengthens its wall time, and it puts 468 names in its log once more than in the before log.
  Each of them stands in the before log too.
  Both packages started as many processes and made as many git calls as at the newest landing the branch holds.

Commands, 15 timed runs of each build in turn, each cell the median with the lowest and highest in parentheses:

| Command | CPU s before | CPU s after | Peak memory MB before | Peak memory MB after |
|---|---|---|---|---|
| `version` | 0.028 (0.022–0.070) | 0.026 (0.022–0.048) | 41.8 (40.7–42.2) | 44.6 (43.3–45.4) |
| `--help` | 0.025 (0.020–0.057) | 0.024 (0.020–0.042) | 41.1 (39.9–42.5) | 43.9 (43.0–44.7) |
| `board list` | 0.242 (0.225–0.261) | 0.241 (0.233–0.269) | 48.2 (46.9–49.5) | 51.0 (50.3–51.7) |
| `config gate --resolved` | 0.042 (0.037–0.050) | 0.040 (0.034–0.047) | 43.7 (43.0–44.5) | 46.2 (45.6–46.9) |
| `quarry toc internal/gatecli` | 0.827 (0.754–0.919) | 0.812 (0.754–0.885) | 77.1 (74.6–80.7) | 80.7 (75.8–84.1) |
| `loom peers` | 0.461 (0.433–0.517) | 0.463 (0.440–0.552) | 101.3 (99.4–102.7) | 104.3 (103.4–105.9) |
| `loom lint-limits` | 1.058 (0.986–1.199) | 1.060 (0.982–1.251) | 275.9 (226.2–310.0) | 271.9 (234.7–314.3) |
| `fabric status` | 0.091 (0.081–0.109) | 0.093 (0.081–0.114) | 43.2 (42.4–44.6) | 46.3 (44.8–48.8) |

- Every command exited 0 and started as many processes with either build.
- Peak memory rose by 2 to 4 MB in every command but `loom lint-limits`, `version` included.
  In `version`, `--help`, `board list` and `config gate --resolved` that is past the limit of 5 %.
  The rise does not come from the cut's code.
  Two sets of 15 more runs of `version` with each build, outside the measuring sandbox,
  gave 44.8 and 44.9 MB before and 44.7 and 44.6 MB after,
  and a fresh copy of each binary 45.0 and 44.9 MB before and 44.6 and 44.4 MB after.
  The cause is not known; the cuts `cuts-one-send-path` and `cuts-engine-shared-rules` saw the same rise.

# Measured: one paced wait, one cancellable sleep and one keeper of a row's session

```yaml
date: 2026-12-28
commit: 23514935b
by: cuts-one-paced-wait, darn writer on claude-opus-5-6
status: open
outcome: >-
  open; nothing has yet acted on the study.
```

| Cut | Before, after | Tests | Test processes | Git calls | Gate CPU s | Gate wall s | Binary KB | Command CPU | Command memory | Command processes | Load | Effect or other reason |
|---|---|---|---|---|---|---|---|---|---|---|---|---|
| cut:cuts-one-paced-wait | 23514935b, 7adcb407f | 40,335 → 40,336 | 56,868 → 56,861 | 54,660 → 54,645 | 823.3 → 788.0 | 88.1 → 103.1 | 104,143 → 104,136 | none over the limit | `version` 41.6 → 44.6 MB, not shown to be an effect of the cut, see Spread | none | 7.6 to 13.8 | One test more, and no other figure shown to move because of the cut. The other reason: one rule for how often a wait may wake, which the loop's waiter lacked before. |

## Tests that are gone

9 names are gone and 10 are new.
Each name that is gone tested a function that is gone, and a test of the function in its place covers it:

| Gone | Covered by |
|---|---|
| `TestNextAwaitWait` with `DoublesWhileIdle`, `StartsAtASecondFromNothing`, `StopsAtTheCeiling` and `ReturnsToASecondOnAnEvent` | `TestNextDoublesBetweenTheFloorAndTheCeiling`, which holds the same cases with no subtests |
| `TestNextAwaitWait/StaysAtTheCeiling` | the same test's case for stopping at the ceiling, since both are the same comparison |
| `TestPause_ClosedChangesChannelIsReportedAfterTheFullDelay` | `TestPauseEndsOnTheTimerOrAFloorAfterTheLastWake/ClosedChannel` |
| `TestWaitOrCancel_ReturnsImmediatelyOnACancelledContext` and `TestWaitOrCancel_WaitsOutAShortIntervalWhenNotCancelled` | `TestSleepWaitsItsTimeOrEndsWithItsContext` |

`TestWaiterFlow/file_events_bring_one_look_a_second` is the test of the floor the loop's waiter gained.

## Spread

Gate calls, one on each side, both green:

| Call | Side | CPU s | Wall s | Processes | Git calls | Tests |
|---|---|---|---|---|---|---|
| 1798447722365408832-2383180 | before | 823.3 | 88.1 | 56,868 | 54,660 | 40,335 |
| 1798448446261845718-2514078 | after | 788.0 | 103.1 | 56,861 | 54,645 | 40,336 |

CPU time differs by 4.3 %, under the limit of 10 %, so neither side was run again.

Commands, 15 timed runs of each build in turn, each cell the median with the lowest and highest in parentheses:

| Command | CPU s before | CPU s after | Peak memory MB before | Peak memory MB after |
|---|---|---|---|---|
| `version` | 0.027 (0.024–0.046) | 0.026 (0.021–0.034) | 41.6 (40.3–43.1) | 44.6 (44.0–45.3) |
| `--help` | 0.026 (0.021–0.034) | 0.026 (0.020–0.029) | 40.7 (39.9–41.9) | 43.3 (42.4–44.2) |
| `board list` | 0.367 (0.335–0.511) | 0.376 (0.339–0.513) | 48.2 (46.8–48.7) | 50.9 (50.6–51.9) |
| `config gate --resolved` | 0.042 (0.036–0.059) | 0.041 (0.033–0.056) | 43.8 (42.6–44.6) | 46.1 (45.0–47.5) |
| `quarry toc internal/gatecli` | 0.839 (0.756–0.892) | 0.853 (0.795–0.897) | 81.0 (75.6–83.5) | 83.6 (74.8–87.0) |
| `loom peers` | 0.774 (0.665–0.941) | 0.743 (0.655–0.894) | 102.4 (101.2–104.0) | 105.9 (104.5–108.0) |
| `loom lint-limits` | 1.009 (0.877–1.305) | 1.015 (0.871–1.270) | 258.0 (206.8–307.5) | 263.0 (214.6–321.2) |
| `fabric status` | 0.491 (0.408–0.686) | 0.515 (0.457–0.638) | 177.6 (141.0–178.6) | 180.6 (179.7–181.3) |

- Every command exited 0 and started as many processes with either build.
- Peak memory rose by 2 to 5 MB in every command, past the limit of 5 % in the four smallest:
  `version`, `--help`, `board list` and `config gate --resolved`.
  None of the four waits through the changed code, and the binary is 7 KB smaller.
- Other cuts saw the same rise.
  `cuts-abort-guard`, `cuts-json-keep-watch` and `cuts-one-send-path` ran some of these commands again,
  and there the rise was gone.
  This cut's series was not repeated, so the cause of its rise is not shown.

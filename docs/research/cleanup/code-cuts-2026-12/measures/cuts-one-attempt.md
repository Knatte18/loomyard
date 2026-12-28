# Measured: the arbiter's copy of the tackler's attempt

```yaml
date: 2026-12-28
commit: 051037cde
by: cuts-one-attempt, darn writer on claude-opus-5-6
status: open
outcome: >-
  open; nothing has yet acted on the study.
```

| Cut | Before, after | Tests | Test processes | Git calls | Gate CPU s | Gate wall s | Binary KB | Command CPU | Command memory | Command processes | Load | Effect or other reason |
|---|---|---|---|---|---|---|---|---|---|---|---|---|
| cut:cuts-one-attempt | 051037cde, 2c01d5bf9 | 40,480 → 40,444 | 55,995 → 55,984 | 53,779 → 53,779 | 771.9 → 802.3 | 54.7 → 93.0 | 103,952 → 103,998 | none over the limit | none over the limit | none | 4.7 to 9.9 | Tests fell by 36, each named below; no other figure passed its limit. The reason is one place to fix: four faults came from a fix that reached one copy alone, and the attempt, its records and its re-launch now stand once. |

The after side ran on `78912822a`, which adds only reports to `2c01d5bf9`.

## Tests that are gone

52 names are gone and 16 are new.
The records and the re-launch check of both roles are one, so one role's tests prove them:

- `TestTacklerRecords` with its two cases is renamed `TestAttemptRecords`, which keeps both under their names.
- `TestListTacklerAttempts_FailedAttemptWriteListsNoAttempt` is renamed `TestListAttempts_FailedAttemptWriteListsNoAttempt`.
- `TestArbiterJSONRecords` with `envelope` and `marker`, and eight cases of `TestArbiterRecords`:
  the two on `WriteArbiterAttempt`, the three on `ListArbiterAttempts`, the one on `ArbiterApplied`,
  the one on `RemoveArbiterMarker` and `the four files of an attempt directory`.
  They tested functions that are gone, and `TestAttemptRecords` covers the ones that replaced them.
  Its new case `the records of a run in flight still read` reads files in the form both roles wrote before the cut.
- 18 of the 19 cases of `TestConsumeAttempt`, and `TestConsumeAttempt_FailedStatusWriteLeavesTheAttemptUnapplied`.
  `TestConsumeTacklerAttempt` has a case for each, nine of them new there.
  `TestConsumeAttempt` itself stays, and proves that the arbiter's call reaches the shared check.
- `TestConsumeAttempt/a plain pause written after the call survives`, the 19th:
  it wrote the pause itself after the call had returned, so it read back its own write.
- `TestArbiterInFlightFrom/TacklerMarkerWithItsLiveStrandRow` and `TacklerMarkerWithoutItsStrandRow`
  tested the conversion of a tackler marker to an arbiter marker, which is gone, as there is one marker type.
  The cases `LiveStrandRow` and `StrandRowMissing` cover both.

The wait of both roles is one, so these cases of the arbiter's call go:

| Gone | Covered by |
|---|---|
| `TestCall_RenderFailureSpendsNoSpawn` | `TestTacklerCall_RenderFailureSpendsNoSpawn` |
| `TestCall_Rerun/a live attempt is attached without starting`, `an attempt with no marker whose strand is live attaches and waits` | `TestTacklerCall_Rerun/live attempt within its deadline is attached for the remaining time` |
| `TestCall_Rerun/a live attempt is attached under the codex engine` | `TestTacklerCall_SpawnPath/a codex run timing out over a paused window re-attaches for codex with the deadline moved out` |
| `TestCall_Rerun/a marker past its deadline stops the strand without attaching` | `TestTacklerCall_Rerun/marker past its deadline is stopped and reads hand-back timeout` |
| `TestCall_Rerun/a marker past its deadline whose run waited at a usage limit attaches for the extended remainder` | `TestTacklerCall_Rerun/marker past its deadline over a long usage-limit wait is attached for the extended remainder` |
| `TestCall_Rerun/a marker past its deadline whose run a pause covered attaches for the extended remainder`, `an attempt with no marker past its deadline whose run waited at a usage limit attaches for the extended remainder` | the case above, and `TestTacklerCall_Rerun/attempt past its deadline with no marker over paused time extends the attempt record only` |
| `TestCall_Rerun/a finished unapplied verdict returns without starting` | `TestTacklerCall_Rerun/verdict on disk is returned with no start and its strand ended` |
| `TestCall_Rerun/a finished verdict stops the strand its marker names over the one its attempt records` | `TestTacklerCall_Rerun/verdict on disk with an owned marker ends the marker's strand` |
| `TestCall_Rerun/an attempt handed to the parent does not settle a later stop at the same key` | `TestTacklerCall_Rerun/attempt already handed to the parent is skipped for a fresh one` |
| `TestCall_VerdictOutcomes/a timeout stops the run and reads hand-on` | `TestTacklerCall_SpawnPath/timeout with no paused time stops the strand` |
| `TestCall_VerdictOutcomes/a timeout after a usage-limit wait attaches again for the remainder and concludes from that attach` | `TestTacklerCall_SpawnPath/timeout over a usage-limit wait re-attaches with the deadline moved out` |
| `TestCall_VerdictOutcomes/a timeout whose usage-limit wait cannot be read stops the run and reads timeout` | `TestTacklerCall_SpawnPath/timeout with an unreadable usage-limit wait counts it as none and stops the strand` |
| `TestCall_VerdictOutcomes/a run ended on an API error stops and reads hand-on naming the error` | `TestTacklerCall_SpawnPath/a run ended on an API error stops the strand and reads hand-back` |

Every case that rests on an answer of the arbiter's own stays in its tests.

## Spread

Gate calls, one on each side, both green:

| Call | Side | CPU s | Wall s | Processes | Git calls | Tests |
|---|---|---|---|---|---|---|
| 1798438506457676012-991656 | before | 771.9 | 54.7 | 55,995 | 53,779 | 40,480 |
| 1798439549679906034-1164233 | after | 802.3 | 93.0 | 55,984 | 53,779 | 40,444 |

The before side is the call `cuts-ownership-check` made on the same commit;
its processes and git calls are taken from that cut's own record.
CPU time rose by 3.9 %, under the limit of 10 %, so neither side was run again.

Commands, 15 timed runs of each build in turn, each cell the median with the lowest and highest in parentheses:

| Command | CPU s before | CPU s after | Peak memory MB before | Peak memory MB after |
|---|---|---|---|---|
| `version` | 0.034 (0.026–0.056) | 0.031 (0.027–0.055) | 41.6 (39.8–42.2) | 41.3 (40.2–42.2) |
| `--help` | 0.029 (0.025–0.036) | 0.028 (0.022–0.034) | 40.9 (39.7–41.5) | 40.4 (38.9–42.0) |
| `board list` | 0.567 (0.510–0.635) | 0.548 (0.515–0.654) | 48.5 (47.0–49.3) | 48.1 (47.4–49.1) |
| `config gate --resolved` | 0.043 (0.038–0.055) | 0.044 (0.038–0.059) | 43.0 (42.3–44.0) | 42.7 (42.0–43.9) |
| `quarry toc internal/gatecli` | 0.797 (0.754–0.874) | 0.824 (0.756–0.867) | 77.2 (73.3–80.7) | 77.0 (73.5–84.9) |
| `loom peers` | 0.712 (0.673–0.832) | 0.727 (0.672–0.902) | 102.3 (101.1–103.6) | 102.2 (101.2–103.2) |
| `loom lint-limits` | 1.091 (0.980–1.353) | 1.104 (1.002–1.222) | 269.4 (208.1–322.0) | 267.2 (221.6–308.7) |
| `fabric status` | 0.472 (0.451–0.587) | 0.472 (0.378–0.596) | 177.7 (176.8–178.2) | 177.0 (140.4–178.3) |

Every command exited 0, and each build started the same number of processes for each command.
None of these commands settles a stop, so they show only that the rest of the program did not change.

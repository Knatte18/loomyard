# Measured: shared steps for a farm's releases and languages

```yaml
date: 2026-12-28
commit: b546bae8d
by: cuts-farm-releases, darn writer on claude-opus-5-6
status: open
outcome: >-
  open; nothing has yet acted on the study.
```

| Cut | Before, after | Tests | Test processes | Git calls | Gate CPU s | Gate wall s | Binary KB | Command CPU | Command memory | Command processes | Load | Effect or other reason |
|---|---|---|---|---|---|---|---|---|---|---|---|---|
| cut:cuts-farm-releases | b546bae8d, dcef3f8f2 | 40,232 → 40,225 | 56,277 → 56,263 | 54,057 → 54,047 | 762.2 → 770.2 | 55.5 → 77.9 | 104,021 → 103,989 | none over the limit | none from the cut, see Spread | none | 8.7 to 36.9 | 7 fewer tests. No other figure passed its limit. The other reason: the check of what a machine installs was written six times, and it now stands in one function. |

## Tests that are gone

12 names are gone and 5 are new.

They tested only removed code, the update frames that no farm can ask for:

- `TestAListenerReportsItsReleaseAndPushesOnlyAVerifiedNewerOne` with `AFarmThatTakesNoReleasesIsSentTheHeldReleasesLym`,
  `AFarmThatTakesNoReleasesIsSentNothingWithoutOne`, `AFarmThatTakesNoReleasesIsSentNothingByADevBuild`
  and `AFarmThatTakesNoReleasesAwaitsTheReleaseOfASigningMachinesOwnBuild`.
- `TestSocketMessages/AnUpdateRequestIsClosed`.
- `TestRun/ACallerOfAnotherBuildIsGrantedNoRun`: the case asked for an update by the removed frame.
  `TestACallerOfAnotherBuildIsGrantedNoRun` still checks that such a caller gets no run.
- `TestACallerOfAnotherBuildIsGrantedNoRun/ARequestNamingNoSHA256IsIgnored`.

They have a new name:

- `TestCargoLockCacheItemsAndMarking` with `MarkingUsedMovesTheNamedCratesDirectoryTimeAlone`
  is `TestCargoLockMarkingUsedMovesTheNamedCratesDirectoryTimeAlone`.
- `TestCargoLockCacheItemsAndMarking/EachCrateDirectoryIsOneItemOfItsFilesBytesAndEachLooseFileOne`
  is `TestCacheItemsOfEachLanguage/RustKeepsACrateDirectoryAsOneItemOfItsFilesBytesAndEachLooseFileAsOne`.
- `TestCargoLockCacheItemsAndMarking/AnAbsentCacheHoldsNoItem`
  is `TestCacheItemsOfEachLanguage/RustWithAnAbsentCacheHoldsNoItem`.

Other tests cover it:

- `TestRunSession/AReleaseMidRunCancelsTheRunOnTheFarm`:
  `AHeldUnpackNeverHoldsBackAnotherRunsCancel` releases a lease during a run and finds the command ended,
  and `ALostClientsRunEndsWholeBeforeItsSlotIsGrantedAgain` finds the slot granted again.

`TestFarmListenAuthenticatesTheFarm` keeps its name but no longer sends a reflected proof or a flipped byte.
`TestHandshake/AReflectedProofSendsNoFrame`, `TestConn/AFlippedMACByteClosesTheConnection`
and `TestRun/APeerThatFailsTheProofIsClosed` cover them.
No one test sends a flipped byte to a real listener any more.

## Spread

Gate calls:

| Call | Side | CPU s | Wall s | Processes | Git calls | Tests |
|---|---|---|---|---|---|---|
| 1798452889942346816-3605991 | before | 762.2 | 55.5 | 56,277 | 54,057 | 40,232 |
| 1798453933872734914-115468 | after | 770.2 | 77.9 | 56,263 | 54,047 | 40,225 |

- Neither side was repeated, since gate CPU differs by 1 %.
- The installed `lym` drove both gate runs, so the after run measures the changed tests and code and not a changed gate.
- The list of names has 40,266 lines before and 40,259 after, 34 more than the count on each side.

Commands, 15 timed runs of each build in turn, each cell the median with the lowest and highest in parentheses:

| Command | CPU s before | CPU s after | Peak memory MB before | Peak memory MB after |
|---|---|---|---|---|
| `version` | 0.033 (0.026–0.046) | 0.030 (0.021–0.048) | 41.7 (39.7–42.2) | 44.4 (43.9–46.3) |
| `--help` | 0.030 (0.020–0.041) | 0.029 (0.024–0.039) | 40.5 (39.3–41.4) | 43.7 (42.8–44.4) |
| `board list` | 0.375 (0.265–0.448) | 0.377 (0.265–0.433) | 47.4 (47.1–48.8) | 50.9 (49.9–52.3) |
| `config gate --resolved` | 0.050 (0.036–0.058) | 0.049 (0.038–0.059) | 42.8 (41.9–43.5) | 46.0 (45.2–47.0) |
| `quarry toc internal/gatecli` | 0.913 (0.818–0.957) | 0.918 (0.815–0.958) | 78.8 (73.8–82.4) | 83.8 (78.5–85.7) |
| `loom peers` | 0.268 (0.218–0.330) | 0.269 (0.216–0.344) | 75.1 (72.7–76.6) | 79.1 (77.2–80.2) |
| `loom lint-limits` | 0.948 (0.736–1.154) | 0.964 (0.785–1.117) | 269.9 (205.6–285.8) | 284.3 (215.9–290.7) |
| `fabric status` | 0.611 (0.498–0.823) | 0.594 (0.469–0.709) | 177.1 (141.4–178.3) | 180.2 (143.5–181.6) |

- Every command exited 0 and started as many processes with either build.
- Peak memory rose by 3 to 5 MB in most commands, past the limit of 5 % in all but `fabric status`, which has none.
  The cut did not cause it: a second round of 15 runs, with a fresh copy of each build, gave these medians.
  The study [cuts-test-repeats](cuts-test-repeats.md) saw the same between two equal builds.

| Command | Peak memory MB, copy of before | Peak memory MB, copy of after |
|---|---|---|
| `version` | 44.1 (42.8–45.2) | 44.6 (43.2–45.8) |
| `--help` | 43.7 (42.3–44.3) | 43.5 (42.8–43.8) |
| `board list` | 50.7 (50.2–51.7) | 50.5 (49.9–52.8) |
| `config gate --resolved` | 46.2 (44.7–48.0) | 45.9 (45.5–47.5) |
| `quarry toc internal/gatecli` | 82.9 (78.5–85.9) | 82.7 (80.7–87.4) |
| `loom peers` | 78.7 (76.8–80.2) | 78.8 (77.2–80.2) |
| `loom lint-limits` | 265.9 (209.9–288.4) | 255.7 (210.2–282.7) |
| `fabric status` | 180.5 (143.5–181.2) | 180.1 (144.2–181.3) |

- CPU in the second round differed by at most 7 %, with the load between 9.2 and 26.0.
- The load column gives Neve's load at the start of the two gate runs.
  It lay between 10.4 and 12.1 during the first round of commands.

# Measured: the dobby's readers of old records

```yaml
date: 2026-12-28
commit: 66260afa3
by: cuts-old-dobby-records, darn writer on claude-opus-5-6
status: open
outcome: >-
  open; nothing has yet acted on the study.
```

| Cut | Before, after | Tests | Test processes | Git calls | Gate CPU s | Gate wall s | Binary KB | Command CPU | Command memory | Command processes | Load | Effect or other reason |
|---|---|---|---|---|---|---|---|---|---|---|---|---|
| cut:cuts-old-dobby-records | 66260afa3, 78a85d1df | 40,408 → 40,342 | 56,883 → 56,318 | 54,675 → 54,109 | 828.3 → 787.5 | 86.6 → 75.5 | 104,088 → 103,932 | none over the limit | `board list` 47.7 → 51.5 MB, not taken as an effect of the cut, see Spread | none | 5.8 to 12.3 | 66 fewer tests, 565 fewer processes, 566 fewer git calls and 156 KB less binary, all past their limits. |

## Tests that are gone

68 names are gone and two are new, both of them renames.

Renamed, since the old name spoke of a form that is gone:

- `TestEndSubject_EndsTheRunsThenTheSubjectAndItsDobbyLast/TheHubOwnerSubjectEndsTheBoardServerAndLeavesThePushesSlackRelayTeardownAndActionRunnerAlone`
  is now `…/TheHubOwnerSubjectLeavesThePushesSlackRelayTeardownAndActionRunnerAlone`.
- `TestTriageAgent/AnOlderBuildsRecords/ABareRecordWithNoEntryIsRemovedWithNoMail`
  is now `…/ABareRecordIsRemovedWithNoMail`.

They tested only removed code:

- `TestRelay_TakesOverTheOldModulesRecordAndMailbox`: the relay's takeover of the old autonomy module.
- `TestPlanPrimeFold_FoldsCleanFilesAndHoldsAnOperatorsEdit` with its cases `ACleanFileFolds`, `AMidMergePrimeFoldsNothing`,
  `ARemovalLeftUncommittedIsCommitted` and `AnEditedFileIsHeldBesideACleanOne`,
  `TestEnsure_FoldsThePrimesConfigIntoTheBoard`,
  `TestEnsure_LeavesAPrimeBeamFileItMustNotCommitInto` with its cases `MidMerge`, `UncommittedEdit`, `UnparseableFile`
  and `UntrackedFile`, and `TestWalkOutcome_AnySkippedStepLeavesTheStampStale/FoldDeferred`:
  the fold of the prime's config.
- `TestRenameEntryAccount` with its nine cases, `TestEnsure_RenamesLegacyAccountValuesToListedLetters`,
  `TestMissingAccountLetters_ListsTheRenamedLettersTheListLacks` with its cases `EveryLetterHeld`, `NoRenames` and `SomeLacked`,
  and the five cases of `TestRenameWorktreeValues` on account numbers and `default`: the rename of account numbers.
- `TestBeamSettingsByEntry` with its seven cases, the seven cases of `TestLoad` on a legacy key
  or a beam run setting that is not a mapping,
  `TestFabricReplay/ACommitThatSetsOnlyALegacyNotifyOnLandLandsAsBeamLandNotice`
  and `TestFabricReplay/RemovingAnUnchangedEntryThatCarriesALegacyPullRequestMakesNoConflict`:
  the fold of the entry keys `pull_request` and `notify_on_land`.
- `TestCarryBeamTaskSettings` with its two cases, `TestCarryBeamTaskSettings_UnreadableBoard`,
  `TestCarryBeamTaskSettings_RunsOncePerMachine` and `TestCarryBeamTaskSettings_UnreadableBoardLeavesNoMarker`:
  the carry of the entries' beam settings into the worktrees.
- `TestState_RoundTripKeepsUnknownKeys/a_knock-off_memory_an_earlier_build_recorded_under_severe_reads_as_KnockOff_and_is_rewritten_under_knock_off`:
  the reading of the key `severe`.
- `TestCountLandingsAndTidy/a_record_without_the_machine_flag_has_its_list_emptied_once`
  and `TestCountLandingsAndTidy/a_tidy_in_flight_settles_its_own_slugs_before_the_list_is_emptied`:
  the reset behind `LandingsMachineOnly`.
- `TestTriageAgent/AnOlderBuildsRecords/AKeptAgentReplacesARecordThatDoesNotDecode`
  and `TestTriageAgent/AnOlderBuildsRecords/AnAgentTheStateRecordKeepsIsConcludedFromThatEntry`:
  the triage agent kept in the state record.
- `TestWatcher_RestartFlow/RemovedColorStepQueuesThePluginsStep_id0`
  and `TestWatcher_RestartFlow/RemovedColorStepQueuesThePluginsStep_id77`: the removed color step.

Another test covers them:

- `TestEnsure_CommitsAPrimeFoldOnTheNextWalkWhenItsCommitIsRejected`: the fold is gone,
  and `TestEnsure_AFailedBoardWriteIsRestoredAndCommittedLater` now holds that a mail that did not post still leaves the walk done.
- `TestCarryMovedRunSettings_EntryCarriesRunWhenTheAccountLetterListDoesNotRead`: the walk reads no letter list for this,
  and `TestEnsure_StaleWalk` holds that an entry's settings are carried.
- `TestCountLandingsAndTidy/a_record_read_for_the_first_time_is_baselined_and_flagged`: the flag is gone,
  and `TestCountLandingsAndTidy/a_first_start_over_old_records_counts_none` holds the baseline.

## Spread

Gate calls:

| Call | Side | CPU s | Wall s | Processes | Git calls | Tests |
|---|---|---|---|---|---|---|
| 1798444739197351566-1874187 | before | 828.3 | 86.6 | 56,883 | 54,675 | 40,408 |
| 1798446102357413053-2134746 | after | 787.5 | 75.5 | 56,318 | 54,109 | 40,342 |

- A first run of the after side, call 1798445921893061265-2099739 at `c046443f3`, failed and gives no figure:
  the list of imports `internal/hubreconcile` may use still named two it no longer has.
  `78a85d1df` takes them off the list and changes nothing else.
- `internal/hubreconcile` starts 315 fewer processes, more than half of the fall: the tests of the fold and the renames are gone.
- `internal/machinecli` starts 87 fewer, `internal/fabricengine` 43, `internal/gatecli` 39,
  `internal/fabriccli` and `internal/pairteardown` 36 each and `internal/heddleengine` 25.
  No test of theirs is gone.
  The likely cause is that a walk no longer asks git about the prime's config files; it was not traced.
- `internal/reedcli` rose by 20 and `internal/loomcli` by 5, neither of which was traced.

Commands, 15 timed runs of each build in turn, each cell the median with the lowest and highest in parentheses:

| Command | CPU s before | CPU s after | Peak memory MB before | Peak memory MB after |
|---|---|---|---|---|
| `version` | 0.031 (0.025–0.061) | 0.029 (0.022–0.038) | 41.7 (39.8–43.3) | 44.5 (43.6–44.9) |
| `--help` | 0.028 (0.024–0.041) | 0.028 (0.022–0.033) | 41.0 (40.1–41.4) | 42.9 (42.0–43.8) |
| `board list` | 0.48 (0.42–0.78) | 0.50 (0.39–0.72) | 47.7 (47.0–50.4) | 51.5 (50.3–53.1) |
| `config gate --resolved` | 0.048 (0.034–0.082) | 0.047 (0.036–0.071) | 43.6 (42.6–44.7) | 46.0 (45.2–46.9) |
| `quarry toc internal/gatecli` | 0.90 (0.84–0.96) | 0.89 (0.83–0.97) | 80.2 (74.6–83.9) | 82.0 (76.9–86.6) |
| `loom peers` | 0.83 (0.72–1.22) | 0.85 (0.72–1.13) | 103.4 (101.8–106.1) | 107.5 (105.9–109.7) |
| `loom lint-limits` | 1.12 (1.01–1.65) | 1.18 (1.04–1.53) | 260.6 (210.7–316.4) | 265.9 (214.3–293.9) |
| `fabric status` | 0.56 (0.46–0.71) | 0.51 (0.43–0.72) | 177.3 (176.8–178.4) | 180.6 (143.7–181.5) |

- Every command exited 0 and started as many processes with either build.
- Peak memory rose by 2 to 5 MB in every command, `version` included, which runs none of the changed code.
  That passes the limit of 5 % in `version`, `board list` and `config gate --resolved`.
  [The measuring of `cuts-old-push-child`](cuts-old-push-child.md) saw the same rise of about 3 MB,
  which went away outside the script's sandbox.
  That check was not repeated here, so the same cause is likely and not proven.

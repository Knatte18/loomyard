# Measured: loom paths that can no longer occur

```yaml
date: 2026-12-28
commit: 66260afa3
by: cuts-loom-dead-paths, darn writer on claude-opus-5-6
status: open
outcome: >-
  open; nothing has yet acted on the study.
```

| Cut | Before, after | Tests | Test processes | Git calls | Gate CPU s | Gate wall s | Binary KB | Command CPU | Command memory | Command processes | Load | Effect or other reason |
|---|---|---|---|---|---|---|---|---|---|---|---|---|
| cut:cuts-loom-dead-paths | 66260afa3, 699eefe62 | 40,408 → 40,327 | 56,902 → 56,899 | 54,687 → 54,681 | 787.9 → 791.4 | 77.2 → 79.0 | 104,088 → 104,008 | none over the limit | `loom lint-limits` 262.4 → 284.8 MB, not shown to be an effect of the cut, see Spread | none | 8.1 to 14.3 | 81 fewer tests, each named below. The other reason: agents stop reading instructions for a case that cannot occur, such as the rework rules in every plan review. |

## Tests that are gone

88 names are gone and 7 are new.

Nothing can produce what these checked, so nothing covers them now:

- **Rounds of a rework after a rejected pull request:**
  - `TestArchivedRunRecordDirs` and `TestLiveRound`;
  - `TestPlanReviewSkippable` with its 11 cases, `TestPlanReviewSkippable_UncommittedPlanErrors`,
    `TestPlanReviewSkippable_UndecodableRecordErrors` and `TestPlanReviewSkippable_UnreadableAmendmentPathErrors`;
  - `TestReviewExempt` with its 16 cases;
  - `TestBouncerEntry_SkipSeam` cases `ReworkExemptWithNilEnvClosureFails` and `UnknownValueFails`;
  - `TestShippedRecipe_SeamsWiredOnPlanBouncerOnly/skip_seam`;
  - `TestWiring_SeamsReadConfigAndRecordsOverAPairHub/PlanReviewSkipFollowsTheGenerationClass`.
- **Stored copies of the plan:**
  - `TestStorePlanBaseline_ContentAddressed` and `TestStorePlanBaseline_RefusesBytesNotMatchingTheirHash`;
  - `TestNewPlanGate` cases `FrameFromTheBaselineCopyAllowsACardIndexEdit`,
    `FrameFromTheBaselineCopyFailsOnAnEditOutsideTheCardIndex`, `MissingBaselineCopyFailsOnACardIndexEdit`,
    `MissingBaselineCopyFailsOnAnyOverviewEdit` and `MissingBaselineCopyWithAnUneditedOverviewReportsNothing`.
- **A `friction` status other than `skipped`:**
  - `TestDriveHandBack/friction-failed_done_writes_the_report_with_its_send_line_and_parks_nothing`;
  - `TestGoDriver_Settle/done_with_friction_failed_writes_its_report,_notifies,_commits_the_report_and_parks_nothing`;
  - `TestLoomAfterStep/UnwritableFrictionDirectory_StillReturnsAStatus`;
  - `TestStepCmd_ShortEnvelopeOnStdoutFullEnvelopeInRecord/RefusalWithFriction`.
- **Raddle's interactive mode:**
  - `TestDeclaredWait` cases `AProposalOfAnEarlierSessionDeclaresNone`, `ARaddleStateCountsOnlyAtRaddleWrite`,
    `ARecordedApprovalEndsTheWait`, `AnApprovalFileEndsTheWait`, `AnInteractiveStateWithNoSessionDeclaresNone`
    and `AnInteractiveProposalOfTheCurrentSessionWithNoApprovalDeclaresAWait`;
  - `TestRaddleApproveVerb/ProposeWhoseNoticeWasNotPostedIsRefusedNamingPropose`;
  - `TestRaddleProposeVerb/AFailedNoticeIsPostedOnTheNextPass`,
    and `TheNoteNamesTheApproverAndOnlyTheOperatorsApprovalPostsANotice` of the same test with its case `Interactive`;
  - `TestRaddleWrite/AFreshEntryStartsANewSessionOncePerHistoryPosition/ReturnInInteractiveMode`
    and `TestRaddleWrite/RecordsTheModeAtTheFirstCallOnlyAndRaisesTheSessionAtEveryCall/Interactive`;
  - `TestRaddleWriteEnvStoreCold/InteractiveModeSkips`;
  - `TestSeatTables/raddle/interactive,_return_reason_""`
    and `TestSeatTables/raddle/interactive,_return_reason_"the_board_moved:_the_entry_other_was_revised"`.

Another check covers these:

| Gone | Covered by |
|---|---|
| `TestDarnWrite_Call/unwired_Commit_seam_is_named`, `TestWriteRows/Discussion-Write_no_commit_seam`, `TestWriteRows/Plan-Write_no_commit_seam` | `TestEveryEntry_Construction`, which has a case for each of the three commit functions |
| `TestNewBouncer_ValidationRules` cases `EmptyArtifactPaths`, `EmptyRubricStencil`, `RelativeStencilsDir` and `NilShuttle` | `TestBouncerEntry_ConstructionFailures` and `TestEveryEntry_Construction`: the recipe row refuses them |
| `TestNewBouncer_ValidationRules` cases `RelativeRunDir`, `RelativeArtifactPathsEntry` and `CarryOverWithRelativeAnchorPath` | the recipe row joins both paths under an absolute root, and refuses a missing root and anchor path in `TestEveryEntry_Construction` |
| `TestNewBouncer_ValidationRules/CarryOverWithEmptySegment` | nothing: the recipe row sets the carry-over only for a row with a segment |
| `TestNewBouncer_ValidationRules/EmptyName` | nothing: the run's own validation refuses a row without a name |
| `TestNewBouncer_ValidationRules/NilReportName` | nothing: the field is gone |
| `TestRaddleApproveVerb/AParentModeProposeNeedsNoNotice` | `TestRaddleApproveVerb/SuccessRecordsTheApprovalAndNamesLandedEntries`, since no approval needs a notice now |
| `TestRaddleFile/AFailureAtFilingSendsTheProposalBackAndDeletesItsOutputs/AParentModeProposalWithNoApproval` | `AProposalWithNoApproval` of the same test, which now runs in parent mode |
| `TestRaddleProposeVerb/TheNoteNamesTheApproverAndOnlyTheOperatorsApprovalPostsANotice/Parent` | `TestRaddleProposeVerb/PassesStoreTheColdProposalOnceAndRecordTheSession`, which checks the note to the parent |

These are renamed:

| Gone | New |
|---|---|
| `TestBouncerEntry_SkipSeam` with `NonBooleanZeroRoundsFails` and `ZeroRoundsApprovesAtOnce` | `TestBouncerEntry_ZeroRounds` with the same two cases |
| `TestRaddleProposeVerb/PassesStoreTheColdProposalOnceAndNotifyOncePerSession` | `TestRaddleProposeVerb/PassesStoreTheColdProposalOnceAndRecordTheSession` |
| `TestStepCmd_AfterStep/PreStepAndBuildShedRefusals_NeverCalledAndFrictionEmpty` | `TestStepCmd_AfterStep/PreStepAndBuildShedRefusals_NeverCalled` |
| `TestStepCmd_AfterStep/ProducerError_ReceivesErrorAndReportsFriction` | `TestStepCmd_AfterStep/ProducerError_ReceivesError` |
| `TestStepCmd_ShortEnvelopeOnStdoutFullEnvelopeInRecord/SuccessWithFrictionAndParentNotice` | `TestStepCmd_ShortEnvelopeOnStdoutFullEnvelopeInRecord/SuccessWithParentNotice` |
| `TestShippedRecipe_SeamsWiredOnPlanBouncerOnly/approve_seam` | `TestShippedRecipe_SeamsWiredOnPlanBouncerOnly` itself, which has one key left to check |

## Spread

Gate calls, one on each side, both green:

| Call | Side | CPU s | Wall s | Processes | Git calls | Tests |
|---|---|---|---|---|---|---|
| 1798444657209984432-1859492 | before | 787.9 | 77.2 | 56,902 | 54,687 | 40,408 |
| 1798446214469061084-2157776 | after | 791.4 | 79.0 | 56,899 | 54,681 | 40,327 |

CPU time differs by 0.4 %, so neither side was run again.

Commands, 15 timed runs of each build in turn, each cell the median with the lowest and highest in parentheses:

| Command | CPU s before | CPU s after | Peak memory MB before | Peak memory MB after |
|---|---|---|---|---|
| `version` | 0.029 (0.024–0.051) | 0.026 (0.022–0.035) | 41.8 (40.4–42.7) | 43.1 (41.8–44.0) |
| `--help` | 0.025 (0.021–0.034) | 0.026 (0.022–0.034) | 40.8 (39.8–41.4) | 42.2 (41.4–42.7) |
| `board list` | 0.453 (0.403–0.621) | 0.471 (0.415–0.542) | 47.7 (46.7–48.4) | 49.5 (48.2–50.5) |
| `config gate --resolved` | 0.046 (0.039–0.057) | 0.044 (0.037–0.052) | 43.3 (42.7–44.2) | 44.5 (43.5–45.5) |
| `quarry toc internal/gatecli` | 0.866 (0.824–0.958) | 0.865 (0.846–0.910) | 81.1 (72.0–83.1) | 79.9 (77.4–84.3) |
| `loom peers` | 0.702 (0.619–1.040) | 0.691 (0.632–1.054) | 103.9 (102.0–105.4) | 105.3 (103.4–107.3) |
| `loom lint-limits` | 1.281 (1.172–1.700) | 1.312 (1.158–1.624) | 262.4 (244.1–313.8) | 284.8 (209.2–322.8) |
| `fabric status` | 0.481 (0.376–0.624) | 0.497 (0.448–0.581) | 177.5 (140.9–181.5) | 179.3 (178.6–180.6) |

- Every command exited 0 and started as many processes with either build.
- The median peak of `loom lint-limits` rose by 8.5 %, past the limit of 5 %.
  Its runs spread over 114 MB with the new build and 70 MB with the old, and the two ranges overlap.
  In the baseline they spread over 12 MB, so the limit does not fit this command as it ran here.
  The cause was not looked into, and the series was not repeated.

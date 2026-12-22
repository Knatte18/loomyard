# Test cut of the landing and fabric packages

Figures for the packages whose landing and fabric rules move into table tests.

## Before

Measured on 2026-12-19 on the unchanged tree, host `septim`.
Test lines are `wc -l` over the package's `*_test.go` files, and top-level tests are their `func Test` lines other than `TestMain`.
The git calls are the package's latest tier1 `git_calls` in `lym gate report` after one whole-package `lym gate test --no-carry --tier 1` call.
Tests run and start time are that call's.

| Package | Test lines | Top-level tests | Tier1 git calls | Tests run | Call start |
|---|---|---|---|---|---|
| `internal/landingshed` | 16244 | 135 | 1131 | 1166 | 20:33:08+01:00 |
| `internal/fabriccore` | 13154 | 148 | none | 2052 | 20:33:47+01:00 |
| `internal/fabricengine` | 6773 | 33 | 5084 | 97 | 20:34:00+01:00 |
| `internal/fabriccli` | 7667 | 37 | 2825 | 309 | 20:34:45+01:00 |
| `internal/pairteardown` | 6614 | 45 | 1980 | 344 | 20:35:43+01:00 |
| `internal/gitrepo` | 9448 | 78 | 3615 | 420 | 20:36:03+01:00 |

`internal/fabriccore`'s tests are tier0, so it has no tier1 git calls.
Every package passed on its first call.
The `internal/pairteardown` run count includes 3 tier2 tests that the tier1 call skips.
In the `internal/fabricengine` call, 3 tests needing the Landlock ABI that the test host lacks ran on a second machine.

## Redundancy runs

One `go run ./cmd/testtiming -redundancy` run per package, one after another, on 2026-12-20.
The tags are `tier0,tier1`, with `tier2` added for `internal/pairteardown`.
A test the tool could not cover alone, such as one that runs git, is never a candidate.
Every candidate is in the removable set unless its line says otherwise.

`redundancy: internal/landingshed (136 tests)`, candidates:
`TestConfig_BatchSize`, `TestLoadConfig_OptionalStringKeys`, `TestDescribeSpec_ComposesSpec`,
`TestDescribeSpec_SkillsAndParentDirective`, `TestDescribeSpec_DriftVerdict`,
`TestFinalize_WaitsForItsBatchOnAFirstPassOnly`, `TestFinalize_FlakyGateFailureLands`,
`TestFinalize_LandingTextsListFlakyFailuresOnce`,
`TestLeaderTakesRun_LeavesTheRunToAHoldersGateThatJudgesOrCanStillTakeIt`,
`TestQueueUpkeepOrder_BackstopsBeforeItPrunes`, `TestMayBuildChain_GivesTheBatchUpAfterItsRebuilds`,
`TestDecideHandOff_SkipsTheLedgerWhenPushesAreSkipped`, `TestFinalize_MergeInRequiredRetry`,
`TestFinalize_ReconcileProceedsOrErrors` (not removable), `TestFinalize_MergesWithNoLockAndGatesUnderTheLock`,
`TestFixerAttempts`, `TestGuardedRows_PausedLockWaitHalts`, `TestGuardedRows_LockLifecycle`, `TestHandsBack`,
`TestMergeRecord_RoundTripAndUndecodable`, `TestParentGuard_ReleaseFreesOwnRecordAndLeavesAnotherProcessAlone`,
`TestVerifyGate_Cancellation`, `TestParentMergeTip`.

`redundancy: internal/fabriccore (153 tests)`, candidates:
`TestRefusal_Error`, `TestEffectiveDays`, `TestPlanBoltSquash`, `TestMergeRecord`, `TestRefuseUnsupplied`,
`TestFirstUnreached`, `TestBlankMarker`, `TestAnchorJoin`, `TestWarpURLTransportIdentity`.

`redundancy: internal/fabricengine (33 tests)`, candidates:
`TestEngineTests_StayWithinTheBuilderCallCap`,
`TestRemoteRefsLock_FabricengineFetchesWritingTrackingRefsGoThroughGitrepo`.

`redundancy: internal/fabriccli (37 tests)`, candidates: `TestCloneDestination`.

`redundancy: internal/pairteardown (47 tests)`, candidates:
`TestSettleClaim_DraftEntryOfFinalizeLessRun`, `TestRemovePair_DropsTheRemovedPairsAccountRow`.

`redundancy: internal/gitrepo (85 tests)`, candidates:
`TestGoGit_NonRepoPath_ErrorsWithoutRetargetingParent`, `TestGoGit_FailedOpen_NotCached` (not removable).

## Deleted tests

### landingshed

No test file is deleted.

- `TestVerifyGate_Cancellation` (`verifygate_test.go`): the `cancel` row of `TestVerifyGate_WaitMark` holds it,
  and now also asserts that the error wraps `context.Canceled`.

Kept candidates of the redundancy report:

- `TestConfig_BatchSize`: no row holds the floor of one on the batch size.
- `TestLoadConfig_OptionalStringKeys`: no row or other test asserts the values the optional keys load as.
- `TestDescribeSpec_ComposesSpec`: no row holds the model, timeout and prompt inputs of the description session.
- `TestDescribeSpec_SkillsAndParentDirective`: no row holds that the prompt renders the parent and edit directives.
- `TestDescribeSpec_DriftVerdict`: no row holds which regression check the prompt shows.
- `TestFinalize_WaitsForItsBatchOnAFirstPassOnly`: batch wait wiring no flow reaches.
- `TestFinalize_FlakyGateFailureLands`: gate pass wiring no flow reaches.
- `TestFinalize_LandingTextsListFlakyFailuresOnce`: no row holds that a repeated flaky failure is listed once.
- `TestLeaderTakesRun_LeavesTheRunToAHoldersGateThatJudgesOrCanStillTakeIt`: it is the table of that pure function.
- `TestQueueUpkeepOrder_BackstopsBeforeItPrunes`: it is the table of that pure function.
- `TestMayBuildChain_GivesTheBatchUpAfterItsRebuilds`: it is the table of that pure function.
- `TestDecideHandOff_SkipsTheLedgerWhenPushesAreSkipped`: it is the table of the ledger hand-off's pure function.
- `TestFinalize_MergeInRequiredRetry`: no row holds the retry's call order and its unchanged message.
- `TestFinalize_ReconcileProceedsOrErrors`: no row holds that a reconcile error is returned with nothing merged.
- `TestFinalize_MergesWithNoLockAndGatesUnderTheLock`: no row holds where the lock is held across the merges and the gate.
- `TestFixerAttempts`: no row holds the attempt record's file contract.
- `TestGuardedRows_PausedLockWaitHalts`: no row holds that the halt spends the pause and merges nothing.
- `TestGuardedRows_LockLifecycle`: no row or flow holds the lock's release after a Stuck or an error.
- `TestHandsBack`: no row holds which halts the orchestrator takes over.
- `TestMergeRecord_RoundTripAndUndecodable`: no row holds the merge record's file contract.
- `TestParentGuard_ReleaseFreesOwnRecordAndLeavesAnotherProcessAlone`: no row holds whose lock record a release frees.
- `TestParentMergeTip`: no row holds that the lock is held for the local tip read alone.

Kept beside the candidates, where a row holds a test's choices but not all it asserts:

- `TestFinalize_LandCheck`: no `TestLandHalt` row names two blockers, and none asserts that nothing is merged.
- `TestFinalize_StuckReasons`: no row holds the parent opener, records commit and sandbox reap refusals.
- `TestFinalize_OwnerChecks`: no row holds the hand-over calls, the transient errors and the checks of a resume.
- `TestFinalize_ConfigChangeNotice`: no row holds how the config files are read and compared key by key.
- `TestFinalize_LockRecheckAndLanding`, `TestFinalize_LockFirstAndFastForward`, `TestFinalize_LockFreePassStops`,
  `TestFinalize_LockFreePassMergesTheUpstreamTipOfAnAheadParent` and
  `TestFinalize_AGitHubLandingWaitsForTheParentsPushBeforeTheLock`:
  no row holds where the lock is taken and what merges before the stop.
- `TestPreMerge_ClearsOwnParkedMergeIn`: no row holds the stop and abort calls, their errors and the log line.
- `TestJoinQueue_WritesTheEntryALandingTakes`: no row holds the queue entry's fields.
- `TestVerifyGate_CheckMapsVerifyResult`: no row holds what the verify receives and which failure record it removes.
- `TestHeadAheadWording`: no row holds how the refusal groups the commits.
- `TestFinalize_AutorunFiles`: no row or flow holds which autorun changes halt and which approval lets them land.
- `TestFinalize_LymDirsOutsideTheAnchor`: no row or flow holds the halt on a lym directory at a root outside the anchor.
- `TestFinalize_LandingRecordAndIndexRow`: no row or flow holds what the index row records of a landing.

### pairteardown

No test file is deleted.

- `TestSettleClaim_DraftEntryOfFinalizeLessRun` (`claim_test.go`): the `TestTeardownRules` rows `ClaimDraftKeptOverDoneBatten`
  and `ClaimDraftKeptOverUnseededBatten` hold it.
- `TestRemovalsOfAReviewPair` (`leftover_integration_test.go`): the `TestTeardown_EndedPairFlow` step
  `AReviewPairsRemovalsLeaveOriginAsItWas` holds it.
- `TestRemoveOrphanPair` (`leftover_integration_test.go`), steps `AnOrphanPairIsArchivedAndRemoved`
  and `ABattenRunDirectoryNamingThePairRefusesTheRemoval`: the flow step `AnOrphanPairIsRemovedOnceNothingNamesIt` holds both.

Kept, since no row or flow step holds all they check:

- `TestRemoveOrphanPair`, remaining steps: the board entry, live process and refused tag push refusals.
- `TestRemoveBenchPairs`: the pause holding the archive's pushes, the archive tag's content and a refused tag push.
- `TestHandOverOwnedElsewhere`: the code tip, archive tags, process end, notices and failed pushes.
- `TestPushRun_StopsShortOfAHeldRecordsCommit`: the records hold and the beam's code ceiling.
- `TestPushRun_HandsOverOnATakeover`: the process end, the pair kept or left, the parent branch reset and the prime pushes.
- `TestReadRunPulled`: the dirty board refusal, the pulled hold and the unreachable origin.
- `TestReadRun_ListingAndCache`: the listing's one board reading and a read without the caches.
- `TestReadRun`: the board, owner, hold, push debt and code tip inputs and the read errors.
- `TestReadRun_RowNamesMatchTheBattenRecipe`: the row names against the batten recipe.
- `TestTeardown_OriginSeams`: the owner reading and the seams' wiring of holds, lifts and busy reports.
- `TestRemoveThrough_HandsTheRequestToTheOriginRemoval`: which origin removal a request reaches.
- `TestEndBeforeSessionDown`: the refusal of a running unpaused run and the spared dobby.
- `TestRemovePair_ClearStray`: when a stray directory is deleted.
- `TestRemovePair_DropsTheRemovedPairsAccountRow`: that no other pair's account row is dropped.
- `TestSettleBoardClaim_RunningBattenRecordWayForward`: which verb the kept claim's warning names.
- `TestRegisteredBattenAlive_ReadsADobbyDrivenRun`: a dobby under the parent or the hub, and none.
- `TestTeardown_CallSequence` and `TestEndForCancel`: the call order, the pull request close included.

### fabriccli

No test file is deleted.

- `TestChangeAnchor` (`anchor_test.go`), the print subtest: the `TestCommand_Anchor` step that prints and moves a pair holds it.
- `TestChangeAnchor`, the unknown slug subtest: the same step now asserts that refusal.
- `TestChangeAnchor`, the foreign owner, driver lock and unfinished run refusals and the subtest that lets a foreign owner's move through:
  the `TestAnchorOwnerRefusal` rows in `internal/fabriccore` hold them.
- `TestRemover` (`remove_test.go`), the rows of the verdicts and the gone worktree:
  the `TestRemoveVerdict` rows in `internal/fabriccore` hold them.

Kept, since no row or flow step holds all they check:

- `TestCommand_CloneFlow`: the seam warnings, the reconciles' binding, board push and config failures and the failing pull.
- `TestCommand_AddAndReconcileOverOneHub`: `--parent`, `--adopt-local`, the leftover branch refusal and the merge-in reconcile.
- `TestCommand_PushAndSyncFlow`: the sync field, failed pushes, the bypass and prime pushes, the teardown lock and the push spawns.
- `TestCommand_RemoveScenario`: the pending teardown record, the owed, dropped and pushes-off landings.
- `TestCommand_CleanupRemoveScenario`: the envelope and exit code of each cleanup and prune case.
- `TestAcquireBranchLock_WritesTheLandingsAStandingMarkOwes`: the parent shapes the anchor flow does not reach.
- `TestRemover`, remaining rows: the gate exemption around the call order, the settling's wiring
  and that a refused read stops the removal before the teardown.
- `TestReconcileForRemove_FailsWhenTheRecordsRepositoryIsMissing`: a records-side error refuses a destructive verb.
- `TestChangeAnchor`, remaining rows: the reed, batten, dobby, hibernation, relay and gate answers.
- `TestCloneDestination`, the redundancy report's candidate: no row holds the destination it derives.

### gitrepo

Deleted test files:

- `ancestry_integration_test.go` (`TestAheadBehind`): the `TestReadsFlow` step `Ancestry` holds the two counts,
  their order and the unknown revision.
- `pull_test.go` (`TestPull`): the `TestPushAndFetchFlow` step `FetchAndPull` holds the fast-forward
  and the refused diverged pull. Its checks of the message wording are dropped.

Deleted tests of files that stay:

- `TestCurrentSHA`: `TestParity` and `TestParity_UnbornHEAD` hold the committed and the unborn HEAD.
- `TestMergeResolveSHA`: the `TestReadsFlow` step `Ancestry`.
- `TestRemoteFetchRefspecs`: the `TestReadsFlow` step `ConfigAndRemotes`
  and the `TestPushAndFetchFlow` step `TheSettingsAndNamespacePickWhereAPushLands`.
- `TestRemoteURL`: the `TestReadsFlow` step `ConfigAndRemotes`.
- `TestFetch_RemoteAdvanced_UpdatesTrackingRefWithoutMovingHEAD`
  and `TestFetch_BranchDeletedOnRemote_DropsItsTrackingRef`: the `TestPushAndFetchFlow` step `FetchAndPull`.
- `TestPushBranch`: the `TestPushAndFetchFlow` step `QueuedBranchPushesShareOneRoundAndADeclinedRefHoldsBackNoOther`
  holds the landed branch and its tracking ref,
  and the `ANonFastForwardRefHoldsBackNoOther` row of `TestPushRound_SendsTheQueuedBranchesOfARepositoryInOnePush`
  holds the diverged branch.
- `TestPushRebaseFree_ADefaultPushGoesToTheRemoteTheSettingsPick`: the destination rows of `TestPushRules`
  hold the order of the settings, and the step `TheSettingsAndNamespacePickWhereAPushLands` holds the push itself.
- `TestPushCoalesced`: the `TestRemoteRefsLockFlow` steps `CoalescedPushesShareOneLockAcrossGoroutinesAndProcesses`
  and `ADeadLockHolderDoesNotWedgeThePush`.
- `TestHoldRemoteRefs_OneLockServesEveryWorktreeOfARepository`:
  the `TestRemoteRefsLockFlow` step `OneLockServesEveryWorktreeAndFetchWaitsOnIt`.
- `TestRemoteRefsLock_ATrackingRefAFetchMovedPastThePushedCommitStaysThere`:
  the `TestRemoteRefsLockFlow` step `APushTransfersUnderTheHeldLockAndKeepsAFetchedLaterTip`.
- `TestRemoteRefsLock_ConcurrentFetchesAndPushesOfOneRepositoryAllSucceed`:
  the `TestRemoteRefsLockFlow` step `ConcurrentFetchesAndPushesAllSucceed`.

Kept:

- `gogit_test.go`, with both of the redundancy report's candidates, and `parity_test.go` stay whole.
- `TestPush`, `TestPush_AFailedRecordAfterALandedTransferStillSucceeds` and `TestOwnBranchPlumbing` stay unfolded.
- Every other test stays, since no row or flow step holds all it checks.

## After

Measured on 2026-12-20 on the cut tree, host `neve`, by the rules of the before figures.

| Package | Test lines | Top-level tests | Tier1 git calls | Tests run | Call start |
|---|---|---|---|---|---|
| `internal/landingshed` | 16413 | 136 | 1177 | 1169 | 11:40:36+01:00 |
| `internal/fabriccore` | 13855 | 153 | none | 2208 | 11:40:45+01:00 |
| `internal/fabricengine` | 6773 | 33 | 5490 | 130 | 11:40:51+01:00 |
| `internal/fabriccli` | 7681 | 38 | 3156 | 284 | 11:41:19+01:00 |
| `internal/pairteardown` | 7085 | 46 | 2671 | 454 | 11:41:52+01:00 |
| `internal/gitrepo` | 10012 | 72 | 3638 | 446 | 11:42:03+01:00 |
| `internal/landingcore` | 1701 | 35 | none | — | — |

`internal/landingcore` is new, so it has after figures alone; its tests are tier0, as `internal/fabriccore`'s are.
Every package passed on its first call, and the gate reported none past its cost baseline.
The `internal/pairteardown` run count includes 3 tier2 tests that the tier1 call skips.
The `internal/fabricengine` run count and git calls rose while its test lines did not; the cause is not established.

## Baseline rises

- `internal/landingcore`, test count from 0: the new package's tier0 tests `TestNextPassStep`, `TestParentSync`, `TestDirtyParentReason`, `TestReconcileStop`, `TestConfigChangeNotice`, `TestLandHalt`, `TestParentMergeOutcome` and `TestLeafInvariant_StandardLibraryOnly`.
- `internal/landingshed`, test count: the tier1 flow `TestFinalize_LandsALocalLandingAlone` and its subtests `the task commits a change` and `Finalize lands it alone`.
- `internal/fabriccore`, test count: the tier0 tables `TestPathOwnership` and `TestBranchOwnership` and their rows.
- `internal/fabriccore`, test count: the tier0 table `TestHostGitChoices` and its rows.
- `internal/fabriccore`, test count: the tier0 tables `TestRescueChoice` and `TestEngineReadRules`,
  and the `TestOwnerArchiveRules` subtests `ATagIsCreatedUnlessItStands` and `TheTagNamespaceFollowsTheStores`.
- `internal/fabriccore`, test count: the tier0 tables `TestAnchorOwnerRefusal`, `TestAnchorFailChoice` and `TestRemoveVerdict` and their rows.
- `internal/fabriccli`, test count: the tier1 flow `TestCommand_PairLifeFlow` and its subtests,
  and the `TestCommand_Anchor` subtest `A move is refused while its cause stands and writes the landings a standing queue mark owes`.
- `internal/pairteardown`, test count: the tier0 table `TestTeardownRules` and its rows.
- `internal/pairteardown`, test count: the tier1 flow `TestTeardown_EndedPairFlow` and its subtests.
- `internal/gitrepo`, test count: the tier0 tables `TestPushRules` and `TestPushErrorMapping` and their rows.
- `internal/gitrepo`, test count: the tier1 flows `TestReadsFlow`, `TestLocalWritesFlow`, `TestPushAndFetchFlow`,
  `TestRemoteRefsLockFlow` and `TestTreeStreamFlow` and their subtests.

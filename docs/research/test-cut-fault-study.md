# What the test cuts of the shed, webster and loom packages stopped catching

```yaml
date: 2026-12-23
commit: dd1c69214
by: test-cut-fault-study, darn writer on claude-opus-5-6
status: acted-on
outcome: >-
  the test cut of `internal/pairteardown` judged its tests by the keep rule with both additions,
  a fifth risk and refusals judged once per verb (`cut-teardown-tests`);
  the test cuts of `internal/landingshed`'s Finalize, gate, queue, lock, pull-request, description and config tests
  were made under the same rule;
  the `tier0` and `tier1` test cuts of `internal/fabriccli` were made under the keep rule with the study's two additions;
  the live flows of `internal/gatecli` were folded and their fixtures shared under the same rule;
  the two rows that close W10 in `internal/websterengine` are still to be added.
```

Three landings cut the tests of the shed, webster and loom packages.
This study puts small faults into the production code of those packages, one at a time,
and counts how many the tests catch before each cut and after it.

## Result

The tests caught 50 of the 60 faults before the cuts and 48 after them.
No fault went from missed to caught.

| Group | Critical before | Critical after | Ordinary before | Ordinary after | All before | All after |
|---|---|---|---|---|---|---|
| shed | 10 of 10 | 10 of 10 | 9 of 10 | 9 of 10 | 19 of 20 | 19 of 20 |
| webster | 9 of 10 | 8 of 10 | 8 of 10 | 7 of 10 | 17 of 20 | 15 of 20 |
| loom | 7 of 10 | 7 of 10 | 7 of 10 | 7 of 10 | 14 of 20 | 14 of 20 |
| all | 26 of 30 | 25 of 30 | 24 of 30 | 23 of 30 | 50 of 60 | 48 of 60 |

- The counts show no difference: one or two faults in a group of 20 is no finding.
- One lost fault, W10, still shows a real gap, because reading the tests explains it.
- Of the 12 faults missed after the cuts, 10 were missed before them too.

### Caught before and missed after

| Id | Kind | Fault | Caught before by | What became of the test |
|---|---|---|---|---|
| W10 | C | `RecordBatch` no longer refuses during a merge | `TestRecordBatch_MergeInProgressRefusedThenSucceeds` | deleted, while its file `recordbatch_test.go` was trimmed |
| W19 | O | `accept-audit` gives `next` in the wrong case | `TestAcceptAuditCmd_AbsentContractFilesCarryNext`, `TestAcceptAuditCmd_AcceptsPendingThenIsIdempotent` | deleted with the whole of `acceptaudit_test.go` |

**W10.**
The packages that import `websterengine` were run with the fault too, and no test there failed.
With the fault, a batch is recorded as done while a merge is unfinished in the worktree.

- The refusal's text moved to the pure function `MidMergeRefusal`, whose table test stayed.
  No test holds that `RecordBatch` asks it.
- The fake git lost the field that let a test put a merge in progress; it now always answers that there is none.
- The cut's commit message lists the assertions it dropped, and this one is not among them.
  It says the refusal rests on `TestResetFlow` and on the re-check step of `TestBracketFlow`.
  Those two cover `reset` and the re-check, and neither calls `RecordBatch`.
- `recover-batch` has the same refusal, and lost its row in `TestRecoverBatch_SecondCall` with the same field.
  That comes from reading; no fault was run there.

To close the gap, give the fake git in `internal/websterengine/gitfake_test.go` its merge-in-progress answer back, and add:

- a row to `TestRecordBatch_ParentMovedHead`: a merge in progress is refused, the batch stays open,
  and the same call records once the merge is gone;
- a row to `TestRecoverBatch_SecondCall`: a merge in progress is refused.

**W19.**
The cut's commit message names `accept-audit`'s `next` field among the assertions it dropped, so this loss was accepted knowingly.

### Critical faults missed on both sides

These gaps are older than the cuts.

| Id | Fault | Why no test sees it |
|---|---|---|
| W6 | `RestorePlan` writes back a kept copy with the wrong hash | `TestRestorePlan` has a missing copy, and no corrupt one |
| L2 | one dirty path in the parent checkout no longer refuses the goto | every dirty row of `TestFinalizeDirtGuard` has two paths |
| L5 | parent locks of other processes count as this one's | `Store.Release` compares the owner again, so no foreign lock is released |
| L13 | an unreadable answer passes as an empty one | `TestLaterDeleteReferences` has no unreadable answer; other readers have such a test |

L5 was ranked too high: what is left of it is that the idle wait can start counting from another process's lock.
L2 is softer than its rank as well, since Finalize refuses the same dirt itself.

The ordinary faults missed on both sides are S20, W16, W18, L7, L12 and L14.

## Verdict on the standard for the next cut

The next cut covers the landing, fabric and git packages.
Its keep rule, D2 in the plan for it, is that a narrow test stays only when it alone guards one of four risks:
work is lost, a change lands without its gate or review, a push hits the wrong place, or a pair in use is removed.

**Keep the rule, with two additions.**

1. **Add a fifth risk: a record or a run state is written wrong.**
   W10 is such a break, and none of the four risks names it.
   A writer who follows the rule to the letter may delete the test that caught it.
2. **Judge a refusal once per verb that must make it, not once per rule.**
   A table over the pure rule does not hold that a verb asks the rule.
   Before a test is deleted, name the kept test that drives the same refusal through the same verb.
   When a fake loses a field, do so for every test that set the field.

The plan does apply the four risks to the letter:
it drops one test because its break "is none of W, G, P or U", its short names for them.
The second addition is cheap: in this study it asks for two rows.

The evidence for keeping the rest of the rule is that 25 of the 26 critical faults caught before are still caught,
seven of them only by other tests than before: S7, W1, W3, W5, W8, W17 and L11.

## What the study cannot show

- 20 faults per group cannot tell a small loss from none.
  With 1 of 26 critical catches lost, a true loss of up to about 20 % is still possible (exact 95 % interval).
  That figure treats the faults as a random sample, and they were picked by hand.
- The three cuts were not made under the keep rule.
  They show how that style of cut fares, not what the rule's own wording lets through.
- The next cut covers other packages.
  How well their broad flows over real git catch faults is not measured here.
- A caught fault says that some test failed, not that its message leads to the cause.
- tier2 was left out.
  In these packages it holds one test in `webstercli` and four in `loomcli`, and the cuts changed none of their files.
  A text search of them finds nothing on the behaviour of W10, W19 or the other missed faults.
  Only L5 sits on a path they run, the loop's exit, and none of them names the parent lock.

## Method

"After" is the cut's own commit and "before" is its first parent.

| Group | After | Before | Packages under `internal/` |
|---|---|---|---|
| shed | `1c56e8f40` | `6f9bb4e7f` | `shedadapters`, `loomshed`, `shedrecipe`, `shedengine`, `shedverbs`, `sheddriver` |
| webster | `302bda682` | `6f505cdba` | `websterengine`, `webstercli`, and on the after side `webstercore` |
| loom | `04c5428c0` | `0627d2509` | `loomcli`, `planparser`, `planglyph`, `loomrecipe`, `loomengine`, `burlerengine` |

- Each group has 20 faults, 10 critical and 10 ordinary.
  A critical fault could lose work, land a change without its gate or review, push to the wrong place,
  remove something in use, or corrupt a record or a run state.
- The faults were chosen from production code alone and written down here before any test of the groups was opened
  and before any run.
  They are spread over the packages roughly by production size.
- A fault is one small change that compiles and changes behaviour.
  Where the cut moved a rule to another file, the same fault goes into the rule's place on each side.
- Each fault runs once per side, at tier0 and tier1 together, over the group's packages that can reach the faulty code.
  tier2 is left out.
- A run without a fault, once per group and side, shows which tests fail already.
  A fault counts as caught only when a named test fails that passes without it.
- A critical fault caught before and missed after got one more run on the after side,
  over the packages that import the faulty one.
  Only W10 needed it.
- The tests and the cuts' commit messages were read only after the last run.

What the runs were like:

- The study made 127 test calls: 6 without a fault, 120 with one, and the extra one for W10.
  Two of them, S9 before the cut and webster's calls without a fault, found no free slot at first and were asked again.
- No test failed in the 6 runs without a fault.

  | Group | Passed before | Passed after |
  |---|---|---|
  | shed | 4116 | 3178 |
  | webster | 1651 | 1312 |
  | loom | 5456 | 4866 |

- The calls ran on the test farm's machine `septim`,
  except S9 and W7 on both sides and L18 before the cut, which ran on the machine the study was driven from.
- That machine's one-minute load was between 1.8 and 27.7 when the calls started.
- S18 re-steps without limit, so its test binaries ran with a 180-second timeout.
- Before the cut, the rule S10 breaks stood in three reads of `redfirstgate.go`:
  `verify`, `holdsForCommitOrRecord` and `redFirstFailure`.
  The fault went into all three.
- Some calls of the before side exited non-zero with no failed test, because a package passed its cost baseline.
  Those faults count as missed.

## The faults

`C` marks a critical fault and `O` an ordinary one.
"Before" names the file on the before side where it differs.

### shed

| Id | Kind | Package | Place | Fault |
|---|---|---|---|---|
| S1 | C | `shedadapters` | `decideUndecided`; before `settleUndecided` in `bouncer.go` | an open BLOCKING finding in an open soft-cap window no longer escalates |
| S2 | C | `shedadapters` | `decideSoftCap`; before `softCapRule` in `bouncer.go` | a red live gate no longer stops the automatic accept |
| S3 | C | `shedadapters` | `Subject.Unchanged` | commits other than merge-ins since the settle are ignored |
| S4 | C | `shedadapters` | `liveSettleRecord` | a settle record of an earlier generation counts as live |
| S5 | O | `shedadapters` | `GrantedHardCap` | the granted extra round is not added |
| S6 | O | `shedadapters` | `decideWebster`; before `WebsterProducer.Call` | a batch dead end fails the row and no longer halts it |
| S7 | C | `loomshed` | `NewVerifyGate` | the check for uncommitted paths ahead of the lints is skipped |
| S8 | C | `loomshed` | `PlanReviewSkippable` | the working-tree plan is not judged, so an edited plan skips review |
| S9 | C | `loomshed` | `decideAwait`; before `dependencyawait.go` | one pending dependency no longer parks the run |
| S10 | O | `loomshed` | `decideRedFirstRun`; before `redFirstFailure` | an unjudged run is read by its exit code |
| S11 | O | `loomshed` | `liveRound`; before `PlanReviewSkippable` | the first matching round wins, not the latest |
| S12 | C | `shedrecipe` | `bouncerEntry` | an absent `blocking_escalates` reads as false |
| S13 | O | `shedrecipe` | `configInt` | a fractional number is cut to an integer and accepted |
| S14 | O | `shedrecipe` | `resolveRowGateSpec` | a repeated gate name is accepted |
| S15 | C | `shedengine` | `persistMarked` | the entered row is never cleared |
| S16 | O | `shedengine` | `decideOutcome`; before `run.go` | the bounce budget allows one bounce too many |
| S17 | C | `shedverbs` | `loopStartRefusal` | a dead loop's record no longer bars a new loop |
| S18 | O | `shedverbs` | `decideChildStop`; before `loop.go` | a transient failure is re-stepped without limit |
| S19 | O | `sheddriver` | `CountAtRow` | repeats folded into one history entry are not counted |
| S20 | O | `sheddriver` | `wakeRestarts`; before `drive.go` | a wake exactly at the gap no longer restarts the repair count |

### webster

| Id | Kind | Package | Place | Fault |
|---|---|---|---|---|
| W1 | C | `webstercore` | `ForeignDirt`; before `PlanReset` in `websterengine` | one foreign changed path no longer refuses a reset |
| W2 | C | `webstercore` | `JudgeParentMerge`; before `parentMergeRejection` in `websterengine` | a merge whose tree differs from the clean merge is accepted |
| W3 | C | `webstercore` | `JudgeAuditAcceptance`; before `AcceptPendingAudit` in `websterengine` | a path that cannot be checked no longer blocks the accept |
| W4 | O | `webstercore` | `RouteFailure`; before `newVerifyGate` in `websterengine` | the cold fixer comes one failure late |
| W5 | C | `webstercore` | `RefuseResetRecordedTarget`; before `refuseBatchStart` in `websterengine` | one later begun batch no longer refuses `--to batch-start` |
| W6 | C | `websterengine` | `RestorePlan` | a kept copy with the wrong hash is written back |
| W7 | C | `websterengine` | `refuseRecoveringDoneReport` | a finished batch's report is archived and the batch re-run |
| W8 | C | `websterengine` | `BeginBatch` | a batch begun again loses its first start commit |
| W9 | C | `websterengine` | `failOnSecretPaths` | the added paths are read from the head to the head |
| W10 | C | `websterengine` | `RecordBatch` | a merge in progress no longer refuses the record |
| W11 | O | `websterengine` | `RecoverSpawnOrAttach` | one recovery more than the limit is allowed |
| W12 | O | `websterengine` | `recoverSpawn` | a recovery for an amended card counts against the limit |
| W13 | O | `websterengine` | `Classify` | a dead strand is reported as asking |
| W14 | O | `websterengine` | `deriveEdges` | an `After:` entry gives no order between batches |
| W15 | O | `websterengine` | `parseOutcome` | a stuck outcome without a reason is accepted |
| W16 | O | `websterengine` | `classifyHang` | exit code 128 no longer counts as a hang |
| W17 | C | `webstercli` | `reset` | the fixed head survives a reset of the branch |
| W18 | O | `webstercli` | `ownerlessRunWarnings` | the warning comes when a run is live and not when none is |
| W19 | O | `webstercli` | `acceptAuditCmd` | `next` is given when no contract file is absent, and only then |
| W20 | O | `webstercli` | `reset` | `--to batch-start` keeps the batch's recovery count |

### loom

| Id | Kind | Package | Place | Fault |
|---|---|---|---|---|
| L1 | C | `loomcli` | `amendmentAdmits` | an amendment that is already settled opens a settled review |
| L2 | C | `loomcli` | `finalizeDirtGuard` | one dirty path in the parent checkout no longer refuses the goto |
| L3 | C | `loomcli` | `refuseOwnedElsewhere` | a failed owner read lets the resume go on |
| L4 | C | `loomcli` | `rollBackAppend` | the decision record is not restored after a failed append |
| L5 | C | `loomcli` | `ownedLockBranches` | parent locks of other processes count as this one's |
| L6 | O | `loomcli` | `pushRidingOutBusyLock` | the push stops at the first retry that finds the lock busy |
| L7 | O | `loomcli` | `rulingID` | the finding is left out of the id |
| L8 | O | `loomcli` | `decisionNoticeReceiver` | the caller is sent its own notice |
| L9 | O | `loomcli` | `awaitingResumability` | an awaiting review with no decision can be resumed |
| L10 | C | `planparser` | `ReviewExempt` | only the first target group of a card is judged |
| L11 | C | `planparser` | `applyRenumber` | the removed card is left out of the journal, so a reversal loses it |
| L12 | O | `planparser` | `checkUsesLaterTarget` | a card that uses its own target is reported |
| L13 | C | `planglyph` | `answerSymbols` | an answer that cannot be read passes as an empty one |
| L14 | O | `planglyph` | `laterImportFindings` | an import in the last line of an edited region is not seen |
| L15 | O | `planglyph` | `ScopeGuard` | a rename is covered when either side is covered |
| L16 | O | `loomrecipe` | `InClosedScope` | the scope stays closed at the finalize row |
| L17 | C | `loomengine` | `VerifySeedOwnership` | a status file of another task is accepted |
| L18 | O | `loomengine` | `bounceCount` | a negative bounce count is accepted |
| L19 | C | `burlerengine` | `ParseReview` | an APPROVED review with one BLOCKING finding is accepted |
| L20 | O | `burlerengine` | `carriedFinding` | a carried finding may not keep its severity |

## The tests that caught each fault

Where many tests failed, the table names some of them.
"same" means the tests named under "Before".

| Id | Before | After |
|---|---|---|
| S1 | `TestBouncer_FixVerification` | same |
| S2 | `TestBouncer_SoftCapRule` | same, `TestDecideSoftCap` |
| S3 | `TestSubject_Unchanged` | same |
| S4 | `TestSettleLive` | same |
| S5 | `TestBouncer_Escalation_RecordedDecision`, `TestRecordHardCapGrant` | same |
| S6 | `TestWebsterProducer_OtherEngineErrors` | same, `TestDecideWebster` |
| S7 | `TestVerifyGate_RoundScenario` | `TestVerifyGate_Flow` |
| S8 | `TestPlanReviewSkippable` | same |
| S9 | `TestDependencyAwait_Call_ParksOnAPendingDependency` | same, `TestDependencyAwait_Flow` |
| S10 | `TestRedFirstGate_VerdictPerLabelRecordAndExitCode` | `TestDecideRedFirstRun`, `TestRedFirstGate_GitCases` |
| S11 | `TestPlanReviewSkippable` | same |
| S12 | `TestBouncerEntry_BlockingEscalatesAndColorSegment` | same |
| S13 | `TestConfigInt`, `TestBurlerHalfEntries_EnvFallback` | same |
| S14 | `TestResolveGateSpec_Rejections` | `TestResolveGateSpec` |
| S15 | `TestStep_EntryGate` | same |
| S16 | more than 25 tests of `shedengine` | `TestDecideOutcome`, `TestRunFlow` |
| S17 | `TestLoop_EndWithoutAnEnvelopeIsMarkedInTheLoopLog`, `TestUntilStop_DeadLoopStopsLoopExited` | the first |
| S18 | `TestLoop_ClassLeftToTheDriverIsNotRestepped`, `TestLoop_TransientRestepOnce` | the first, `TestDecideChildStop` |
| S19 | `TestCountAtRow`, `TestGoDriver_LandingRerun` | same |
| S20 | missed | missed |
| W1 | `TestResetCmd`, `TestPlanReset` | `TestResetRules`, `TestResetFlow` |
| W2 | `TestReconcileReportHead_UncleanParentMergesRefused` | same, `TestMergeRules` |
| W3 | `TestAcceptPendingAudit_RecordsSidePath`, `TestAcceptPendingAudit_RefusesUnverifiablePath` | `TestAuditRules`, `TestBracketFlow` |
| W4 | `TestVerifyGate_RoutesFailuresToFixer` | `TestVerifyGateRules` |
| W5 | `TestPlanReset_Resolution` | `TestResetRules` |
| W6 | missed | missed |
| W7 | `TestRecoverBatch_DoneReportGuard` | same |
| W8 | `TestBeginBatch_Record` | `TestBracketFlow` |
| W9 | `TestRecordBatch_SecretFileFailsBatch`, `TestRecordBatchCmd_SecretPaths` | same |
| W10 | `TestRecordBatch_MergeInProgressRefusedThenSucceeds` | missed |
| W11 | `TestRecoverSpawnOrAttach`, `TestRecoverBatchCmd_RunningThenTerminal` | same |
| W12 | `TestRecoverBatch_AmendedCards`, `TestRecoverSpawnOrAttach` | same |
| W13 | `TestClassify` | same |
| W14 | `TestCheckBatchOrder` | same |
| W15 | `TestParseOutcome_AcceptReject` | same |
| W16 | missed | missed |
| W17 | `TestResetCmd` | `TestResetVerbFlow` |
| W18 | missed | missed |
| W19 | `TestAcceptAuditCmd_AbsentContractFilesCarryNext`, `TestAcceptAuditCmd_AcceptsPendingThenIsIdempotent` | missed |
| W20 | `TestResetCmd` | `TestResetVerbFlow` |
| L1 | `TestSettledSegmentGuard` | same |
| L2 | missed | missed |
| L3 | `TestStartAndResume_RefuseARunOwnedElsewhere` | same |
| L4 | `TestDecisionVerb_AmendsPlan` | same |
| L5 | missed | missed |
| L6 | `TestPushRidingOutBusyLock` | same |
| L7 | missed | missed |
| L8 | `TestDecisionVerb_NotifiesLiveAgents` | same |
| L9 | `TestResumeVerb` | same |
| L10 | `TestReviewExempt` | same |
| L11 | `TestRenumber_IOFailureReversed`, `TestRestoreRenumber` | `TestPlanRewrites` |
| L12 | missed | missed |
| L13 | missed | missed |
| L14 | missed | missed |
| L15 | `TestScopeGuard_SymbolCoverage` | same |
| L16 | `TestInClosedScope` | same |
| L17 | `TestVerifySeedOwnership` | same |
| L18 | `TestApplyCodeProfile` | same |
| L19 | `TestParseReview` | same |
| L20 | `TestCheckReviewRound` | same |

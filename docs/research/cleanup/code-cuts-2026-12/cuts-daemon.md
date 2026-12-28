# Code cuts: the dobby, batten, beams and orch

```yaml
date: 2026-12-27
commit: 30636220d
by: cuts-daemon, darn writer on claude-opus-5-6
status: acted-on
outcome: >-
  `cuts-batten-decisions` made findings 1 and 4 and the first of 11;
  `cuts-run-wiring` made finding 2;
  `cuts-ownership-check` made finding 8;
  `cuts-process-and-locks` made finding 9;
  `cuts-dobby-orch` made findings 3, 5, 6 and 7 and the second of 11;
  `cuts-old-dobby-records` made findings 12 and 13, the account half of 14 and the old state forms of 11;
  `cuts-orch-instructions` made A of the operator's choices.
```

What can go from the packages that run a hub's daemon, its runs, its beams and its orch, with the same behaviour left.
The area is `dobbyengine`, `battencli`, `battenshed`, `battenrecipe`, `beamcli`, `beamsetting`, `pawlengine`,
`adoptcli`, `tendercli`, `tenderengine`, `pauserecord`, `orchcli`, `orchengine`, `orchroute`, `relayengine`,
`autonomyengine`, `hubreconcile`, `hubregistry` and `cleanupcli`, all under `internal/`.
It holds about 58,800 lines of production code and 82,200 of test code, counted without blank lines and comments.

## Result

| | Production | Tests |
| --- | --- | --- |
| Cuts that keep behaviour (1 to 11) | about 730 | about 360 |
| Finished migrations, once other machines are checked (12 to 14) | about 800 | about 540 |
| For the operator (A to D) | about 335 | about 100 |

**The best cut is the first: close to a third of the first row, all of it code production can never run.**
The rest is small.
The area has few true copies, and nearly every function in it is reached.

## Method

Eight readers split the area and read its production source, one part each.
The author then checked the numbered findings and item A in the code, and dropped or corrected what did not hold.
Items B, C and D rest on a reader's account: only that the named code exists was checked.
Four mechanical checks ran beside the readers:

- a linter for unused code, parameters and results over all 19 packages, which found no unused production function;
- a search for functions with the same body anywhere in `internal`, `cmd` and `tools`,
  which gave 11 groups that touch the area, of 4 to 13 lines each;
- a check of 537 function-typed struct fields for ones that are set and never read.
  It goes by name alone, so a field that shares its name with another can slip past;
- a search for wired functions that always return the same answer, which led to finding 1.

"Counted" means the lines of the named code were counted.
"Estimated" means the net effect was judged from reading.
No cut was tried, built or tested.

## Cuts that keep behaviour

### 1. Resuming a waiting child on an operator's decision

- **What it is:** when a run waits for a person, `battenshed` asks `InnerRunDeps.ReadDecision`
  for an approval or a rejection.
  With one, it starts the run's driver again, remembers the decision,
  and retries when the driver is busy or not parked.
- **Why it is dead:** the one production wiring, in `battencli/wire.go`, always answers that there is no decision.
  Its comment says that no verb writes such a record.
- **How known:** a search for `ReadDecision`, `ChildDecision` and `DecisionApprove` over the repository.
  Outside `battenshed` there is only that wiring, the nil check in `shedrecipe/entries_batten.go`
  and the fake in `testkit/envkit`, which gives the same answer.
  A search for an approve or reject verb of batten or loom found none.
  No worktree of a hub on this machine holds a `-decision-acted` marker.
- **What goes, in `battenshed`:**
  - in `innerrun.go`, `resumeAwaitingChild` (65), 39 of the 47 lines of `awaitingStep`, and `decisionIdentity`,
    `decisionActedContent`, `parseDecisionActed` and `decisionActedFile` with its suffix (22);
  - in `innerrun_rules.go`, `awaitingFacts`, `awaitingAction`, `awaitingActionOf`, `resumeFailure`
    and `resumeFailureEnd` (42);
  - in `notice.go`, `noticeDriverBusy` and its text (18), `undecided` (9) and `failNoticeDecision`;
  - in `childWait`, `innerRunProducer` and `innerRunMemory`, the fields for a refused resume
    and the code that copies them (21);
  - in `deps.go`, `ChildDecision`, its two kinds and `ReadDecision` (10), with the wiring (3) and the nil check (3).
- **What stays:** `awaitingStep` still revives a dead driver and reports the hand-off.
  `stateChangeReady` returns true where it called `undecided`.
  `ErrChildNotParked` and `ErrChildDriverBusy` stay, since `resumeRestep` and `binaryRestep` read them.
- **Saved:** about 230 production lines, nearly all counted.
  About 260 test lines, estimated, most of them in `approvalacted_test.go` and `innerrun_awaiting_test.go`,
  the rest in `innerrun_rules_test.go`, `notice_test.go` and `innerrunflow_test.go`.
- **Tests to sort by hand:** the harness of `innerrun_owner_test.go` can hand the child a decision.
  The case "an awaiting child whose resume spawn is refused as owned elsewhere spawns no more" goes.
  A case that uses a decision only to cause a spawn needs another trigger.
  In `innerrun_failures_test.go` two cases set `ReadDecision` and go.
- **Risk:** low.
  `TestInnerRunFlow_SpawnsRunsHaltsAwaitsAndEnds` and the notice tests would show a break.
  Old keys in the memory record are ignored.

### 2. Batten and loom wire the Go driver twice

- **Where:** `driverDepsFor` and `tacklerDepsFor` in `battencli/drive.go`,
  and `goDriverDepsFor` in `loomcli/drivewiring.go`.
  Both build `OpenAttempts` (`newestAttemptsFor` in loom), `Pause`, `PauseHold`, `PausedWithin`, `SaveEnvelope`,
  `NewReportPath` with its random suffix, `RecordHalt`, and the load of the push timing with its warnings.
- **Replacement:** move `newestAttemptsFor` to `loomengine`, which already imports `sheddriver`.
  Add to `sheddriver` one function that returns the three pause functions for a pause geometry and a slug,
  and one that names and saves the envelope and names the report.
- **Differences:** batten passes its own slug and loom the one of the pause geometry.
  The prefix of the push timing warning differs.
  Batten keeps the last report path for its hand-back notice, which loom does not.
- **Saved:** about 50 production lines net, estimated.
- **Risk:** low to medium.
  `battencli/driverdeps_test.go` and loom's drive wiring tests cover both.

### 3. Two daily jobs of the prime's dobby

- **Where:** `boltSquashDue`, `squashBoard` and `finishBoltSquash` in `dobbyengine/boltsquash.go` (87, counted),
  and `archiveTagExpiryDue`, `expireArchiveTags` and `finishArchiveTagExpiry` in `archivetagexpiry.go` (88, counted).
  The state records of the two have the same four fields under the same JSON names.
- **The same in both:** when the job is due, the order of its checks, the stamp of the attempt,
  the goroutine and its channel, and the finish that records the day and reports a change.
- **Replacement:** one state type and one function that runs a daily job.
  A job gives its state field, its switch, its work, which outcomes end the day, its event kind and its texts.
- **Keep apart:** the expiry asks before each delete whether it may go on.
  An empty outcome of the squash reads as failed.
  The event texts differ.
- **Saved:** about 60 production lines net, estimated.
- **Risk:** low.
  `TestSquashBoardDaily` and `TestExpireArchiveTagsDaily` cover them, and the state file keeps its form.

### 4. Every watch state in `battenshed` has two types

- **Where:** `innerrun_memory.go` declares `memoryEpisode`, `memoryDelivery`, `memoryRestep` and `memoryResumeRestep`.
  They hold the same fields as `noticeEpisode`, `noticeDelivery`, `restepWatch` and `resumeRestepWatch`.
  `applyMemory` and `saveMemory` copy each field across by hand, in 65 lines, counted.
- **Replacement:** give the four working types exported fields and the JSON names, and store them as they are.
  Let the producer hold the record, so that the plain fields need no copy either.
- **Why it is worth it:** a new field that one of the two copies misses is silently forgotten between passes.
- **Keep:** the conversion of `parentlock.IdleWatch`, and an empty map of deliveries in place of nil.
- **Saved:** about 70 production lines net, estimated, after finding 1.
- **Risk:** low to medium, since many lines change a field's name.
  `innerrunflow_test.go` and the cases on the memory record in `innerrun_owner_test.go` cover it.

### 5. A phase that belongs to another orch strand

- **Where:** in `orchengine/watcher.go`, `resetForOtherStrand` (36, counted), `errResetPending` with its check in `Tick`,
  and the case of `initCursor` that calls the reset.
  `State.PhaseStrand` goes too, with its writes.
- **Why it cannot happen:** production sets `State.Strand` only in `ResetForFreshLaunch`,
  which makes the phase idle in the same write.
  The two places that start a phase write the current strand beside it.
  A save by the watcher refuses a record that names another strand.
- **How known:** searches for `PhaseStrand`, for writes of `Strand` and for callers of `SaveState`.
  All seven orch state files on this machine are idle, where the field has no effect.
- **Saved:** about 45 production lines, estimated,
  and 91 test lines, counted: `TestWatcher_PhaseForDifferentStrandIsReset`.
- **Risk:** low.
  Only a state file edited by hand could need it.

### 6. The overview's cache of the orch state

- **Where:** `orchStatePoll` and `orchStateCache` in `battencli/overvieworch.go`,
  a copy of `StatusPoll` and `StatusCache` in `statuspane/cache.go`.
- **Replacement:** make the cache in `statuspane` generic over what it decodes, with the reader passed in.
  The orch's reader is `orchengine.PeekState`.
- **Differences:** the orch copy logs each failure at Debug, which its reader can do.
  It also calls the reader when the file is absent.
- **Saved:** about 40 production lines net, estimated.
- **Risk:** low.
  `statuspane/cache_test.go` covers the logic.

### 7. The writer of forward files

- **Where:** `writeForward`, `quote` and `pruneForwards` in `autonomyengine/forward.go` (74, counted),
  and the same names in `relayengine/forward.go` and `prune.go`, with the same markers and seven-day limit.
- **Replacement:** one small package that fills the instruction frame, quotes the message and removes old files.
- **Keep apart:** the relay adds a closing rule, cuts a stamp from the line and may add a note from an answerer.
  File names differ.
  The relay's clean-up spares files its record still names.
- **Saved:** about 60 production lines net, estimated.
- **Risk:** low.
  The list of allowed imports in `autonomyengine/imports_test.go` needs the new package.

### 8. The walk over the hub's pairs in a hub stop

- **Where:** `hubStopWorktrees` in `beamcli/hubstop.go` (42, counted)
  calls `HubOrchs` in `orchcli/live.go` (38, counted) for the beams.
  It then does the same walk again to find the task pairs.
- **Replacement:** one walk in `orchcli` that returns the beams, the task pairs and the pairs it could not read.
  `HubOrchs` returns the first of the three.
- **Why it matters:** a pair that changes between the two walks can land in neither list or in both,
  and one unreadable pair is warned about twice.
- **Keep:** the hub stop returns an unreadable pair as an error, and the other callers only log it.
- **Saved:** about 35 production lines net, estimated.
- **Risk:** low.
  `hubstop_integration_test.go` and `orchcli/beam_integration_test.go` cover it.

### 9. The question whether a lock is held

- **Where:** `lockHeld` in `battencli/dobbyreads.go`, `runpusher/parentseams.go` and `fabriccli/anchordeps.go`,
  `landLockHeld` in `hibernatecli/deps.go` and `runLockFree` in `pairteardown/teardown.go`: 62 lines, counted.
- **Replacement:** one function in `internal/lock`.
  A missing directory means not held; otherwise it tries the lock and releases it.
  `runLockFree` gives the opposite answer.
- **Keep apart:** `runLockHeld` in `battencli/wire.go` creates the directory.
  `driverLockFree` in `sheddriver` and `teardownLockHeld` in `fabricengine` take a shared lock.
  `loopLockFree` in `shedverbs` hides errors.
- **Saved:** about 45 production lines net, estimated.
- **Risk:** low.

### 10. Finding the hub's prime worktree

- **Where:** `fabricengine.PrimeName` followed by `lymcwd.ResolveWorktree` stands in ten places:
  - `orchroute/walk.go` (`Prime`), `beamcli/target.go`, `beamcli/cli.go` and `tendercli/runintents.go`;
  - `hibernatecli/deps.go`, `loomcli/ownercheck.go`, `reedcli/up.go` and `fabriccli/roleguard.go`;
  - `fabricengine/originreconcileended.go` (`resolvePrime`) and `fabricengine/replay.go`.
- **Replacement:** export `resolvePrime` from `fabricengine`.
- **Keep apart:** about as many places use `lymcwd.NamedWorktree` instead,
  which also accepts a prime whose records checkout is missing.
- **Saved:** about 40 production lines net, estimated, most of them outside this area.
- **Risk:** low.
  Error texts change in some callers.

### 11. Small and sure

- `RowNoticeDeps.BattenHistoryLen` in `battenshed` is set and never read.
  It goes with `battenHistoryLen` in `battencli/wire.go`: about 10 lines.
- No production code reads `Geometry.TriageAgentDir`, `PrimeRunsDir` and `IntakeReports`
  or `TickInput.ProbeDue` and `OwesAll` in `dobbyengine`, or `Paths.PrimeRoot` in `orchengine`: about 12 lines.
- Three old forms of the dobby's state record have code of their own, about 35 lines, estimated:
  - knock-offs under the key `severe` (`adoptLegacyKnockOffs` and `knockOffEmpty`);
  - the triage agent kept in the state (the first half of `standingTriageAgent`);
  - the one-time reset behind `LandingsMachineOnly`.

  All eight dobby state files on this machine are in the new form; check other machines, as for 12 to 14.

## Finished migrations: check other machines first

Each of these has nothing left to do in the hubs on this machine, except where the finding says so.
The machine `osl46` was not seen.
A hub there must have run a current build before the cut reaches it.
The one-time config changes of `dobbyengine` are in finding 1 of [the base packages](cuts-base.md),
and are not counted here.

### 12. The relay's takeover from the old autonomy module

- **What it is:** on 2026-12-18 `32da8fcb7` moved the run relay out of the autonomy module.
  The relay takes over the old module's record and mailbox.
- **What goes:** `relayengine/takeover.go` (177), `TakeOverOffers` and `isUnread` in `autonomyengine/release.go` (28),
  and `readTakenOverMailbox`, `mailboxLists`, `holdsTakenOver`, `holder` and `TakeOverPathsAt` (51).
  With them go the parameter, the fields and the branches that tell the old mailbox apart.
- **How known:** no worktree here holds the old module's `relay.json` or `tick.json`.
  Every `relay.json` of the relay says `took_over: true`, and none owes an escalation.
- **One leftover:** the prime of the hub `loomyard` still lists message 8555 as sent by the old module,
  so it reads the old mailbox on every tick.
  The entry looks stale, most likely through a bug named below.
  See that nothing real waits there before the cut.
- **Saved:** about 300 production lines, 256 of them counted, and about 160 test lines,
  97 of them counted: `TestRelay_TakesOverTheOldModulesRecordAndMailbox`.
- **Risk:** low here.
  A hub that has not run since that day would lose the forwards and questions the old module held.

### 13. The fold of the prime's config into the hub's

- **What it is:** since `5f89d4a37` of 2026-12-11 the hub's board holds the prime's config.
  Each walk still looks for config files in the prime and merges them in.
- **What goes:** `hubreconcile/primefold.go` (204, counted), `planPrimeFold` and its types in `decide.go` (about 28),
  and the snapshot, fold, restore and commit steps in `reconcileHubWide` and `configAwaitsWalk` (about 30, estimated).
  Keep `perWorktreeModules`, which `configAwaitsWalk` also uses for the board.
- **How known:** no prime on this machine holds a config file.
- **Saved:** about 260 production lines and 233 test lines, the tests counted:
  `TestPlanPrimeFold_FoldsCleanFilesAndHoldsAnOperatorsEdit` and the three `TestEnsure_` tests on the prime's config.
- **Risk:** medium.
  A config file that comes back in the prime, from an old build's commit or an old clone, would no longer be folded.
  What the config loader then does with it was not checked.
  Keep a warning for that, a few lines, if the cut is made soon.

### 14. Account numbers and autonomy names of older builds

- **Accounts:** the rename of a numbered account to a letter.
  It is the rename functions in `dobbyengine/accountrename.go` (54, counted),
  `hubreconcile/accountletters.go` (74, counted), and the paths in `walk.go` that hold a rename back.
  No config file and no board of a hub here holds an account number.
  The value `AccountLegacyDefault` stays, since `claudeengine` still returns it.
- **Autonomy cells:** `planCellFold` and what only it uses in `dobbyengine/autonomyfold.go`,
  the lists of removed and narrowed rows, and `hubreconcile/cellnames.go`.
  No config on this machine sets `beam.autonomy_cells`.
- **Not yet for the cells:** `oddments`, `tenter-legacy` and `toolbox` have not run the change `beam-autonomy-off-on`.
  The study of the base packages keeps this fold, since every walk calls it.
- **Do not cut:** the reading of the old level name `halts`.
  The dobby state of `oddments`, `scribe` and `tenter-legacy` holds it today,
  and so does the config of `scribe`, `tenter-legacy` and `toolbox`.
- **Saved:** about 240 production and 150 test lines, estimated, and the least certain figure here.
- **Risk:** medium.
  An old name typed later is refused, where it is renamed today.

## For the operator: takes something away

| | What you lose | Production | Tests | Advice |
| --- | --- | --- | --- | --- |
| A | The orch's role text names the instructions for a request mail only when that mail can reach it. It would always name all four. | about 200 | about 100 | Take it: the cost is a few more lines for each orch to read. |
| B | When the pause record cannot be written right after a "resume" line was withdrawn, the orch retries, so that the line is sent again. It would only log the failure. | about 45 | not counted | Leave it, unless the watcher is being rebuilt. |
| C | `lym batten run` refuses a task whose pair an interrupted promote of an older build marked as a beam. | about 30 | not counted | Take it once it is sure that no current verb can leave that state. |
| D | `lym adopt` stops at a beam held by its own landing and says what to do. It would start the orch without the dobby. | about 60 | not counted | Leave it: the early answer is clearer. |

- **A** is `orchcli/rolerequests.go` (169, counted), `Paths.Requests`, `requestsOf` in `orchengine/prompt.go`,
  and the condition `request_unpointed` in `contracts/orchrole/orch-role.md`.
- **B** is `State.ResumeLineWithdrawn` in `orchengine` and the code that carries it.
- **C** is `startGuard.Promoted` in `battencli/startguard.go`.
- **D** is `LandingHeld` and `heldBeamWayForward` in `adoptcli`, against `beamUpRefusal` in `orchcli`.

## Looked at and left

- **The other marker files of `battenshed`**, such as `-halt-warned` and `-revived`, could be fields of its memory record.
  They are written at once and the record at the end of a pass,
  so a killed pass would repeat a notice or a revive.
- **The nil defaults of `NewInnerRun`**, about 55 lines that production never needs.
  The test fixtures would have to fill them instead.
- **The empty start time in the dobby's state** looks like an old form,
  but a start time that cannot be read is also empty.
- **The three reads of "the parent holds this work"** look at different branches on purpose.
- **The waits for the prime's lock** in `battenshed` differ in pace, in how a pause ends them and in their errors.
- **Keeping a status strand on the current build** stands in `orchcli` and `loomcli`, about 30 lines,
  and handles failures differently.
- **`entryErr` and `cancelErr`** and the model spec steps are covered by
  [the landing and review packages](cuts-landing-review.md),
  and the atomic file write by [the base packages](cuts-base.md).
- **`battenrecipe`, `beamsetting`, `pawlengine`, `hubregistry`, `cleanupcli`, `tenderengine` and `pauserecord`**
  gave no finding of their own.

## Bugs met on the way

Three are filed as bugs.
They were found by reading, not by running:

- `lym shed run` and `lym shed step` resume a batten run without the check against origin that `lym batten run` makes
  (`ArmAt` in `battencli/arm.go`).
- An open overview keeps the first seed of a run that was removed and started again
  (`DobbyRunCells.poll` in `battencli/overview.go`).
- The relay can keep the id of a sent message for ever (`readMailbox` in `relayengine/mailbox.go`).

Two are not filed:

- `clearResumeNoticed` in `orchcli/start.go` may clear the mark for the wrong strand when a relaunch gives a new one,
  so that a withdrawn resume line is not sent again.
  A reader reported it, and it was not confirmed.
- A refusal of `lym tender resume` or `revive` can begin with `pause:`,
  since the three verbs share `refuseCaller` in `tendercli/cli.go`.

## What was not read

- **Tests:** by name, size and search, and whole only where a finding needed it.
  This study did not look for cases that are tested twice.
- **Package docs and most comments** in the area.
- **Neighbour packages**, such as `loomcli`, `fabricengine`, `creelengine` and `pairteardown`:
  only the functions compared above.
- **Other machines:** their hubs, state files and running sessions.
- **Changes in flight** on the same day.

# Code cuts: the task run, loom and shed

```yaml
date: 2026-12-27
commit: 30636220d
by: cuts-loom-shed, darn writer on claude-opus-5-6
status: open
outcome: >-
  open; cut 1, the tackler and the arbiter as one attempt, is made (`cuts-one-attempt`),
  after the differences in its table were fixed (`tackler-arbiter-fix-each-lacks`, `arbiter-lacks-tackler-fixes`);
  cuts 2 to 6 are made (`cuts-loom-dead-paths`), the drift rows of cut 3 among them (`cuts-drift-wiring`);
  of cut 7, "not initialized" is no longer found by its text (`cuts-config-loading`),
  and the other copies are made one (`cuts-run-wiring`), while the unused field named under them stands;
  of the operator's choices, C, D and F are made, but for the `Stub` row, which stays (`cuts-run-verbs-and-rows`);
  the language-model driver of A and the verbs of B are gone too (`cuts-llm-driver`),
  while the detached step loop of A stays, since every `lym batten run` goes through it;
  the missing event of a goto through `lym shed`, met on the way, is fixed (`shed-goto-records-no-event`),
  and the other cuts stand as written.
```

What can go from the packages that carry a task's run, with the same behaviour left.
The area is `loomcli`, `loomengine`, `loomshed`, `loomcore`, `loomrecipe`, `darnengine`, `hardenshed`, `hardencli`,
`samplerengine`, `runfsm`, `runplan`, `runprofile`, `shedarbiter`, `shedbuild`, `shedcli`, `sheddriver`, `shedengine`,
`shedrecipe`, `shedrun`, `shedtransient`, `shedverbs` and `shedworktree`, all under `internal/`.
It holds about 51,000 lines of production code and 85,000 of test code, counted without blank lines and comments.

## Result

| # | Cut | Production | Tests | Size | Sure |
| --- | --- | --- | --- | --- | --- |
| 1 | Tackler and arbiter as one attempt | about 250 | few | large | that they are copies: yes; the figure: less |
| 2 | Readers of the removed PR-Rework rounds | about 200 | about 400 | medium | yes |
| 3 | Wiring checked twice | about 180 | about 20 | small | yes |
| 4 | The stored copies of each plan version | about 75 | about 80 | small | yes |
| 5 | The `friction` status, which has one value | about 60 | about 40 | medium | yes |
| 6 | Raddle's interactive mode | about 55 | about 40 | small | yes here; other machines not seen |
| 7 | Small copies | about 130 | few | small, separate steps | yes |

Together that is about 950 production and 580 test lines, all of it estimated.
**The first cut is worth the most, and not for its lines:** the two copies differ in four ways that look like faults.
The large savings, in the section for the operator, each take something away.

## Method

Six readers split the area and read its production source, one part each.
The author then read the code behind each numbered finding, and dropped or corrected what did not hold.
A claim that rests on a reader alone is marked so.
A linter for unused code, constant parameters and repeated blocks ran over the 22 packages,
and each exported function was searched for a use outside its declaration.
Together they found one unused field and no unused production function.

"Counted" means the lines of the named code were counted, without blank lines and comments.
"Estimated" means the net effect was judged from reading.
No cut was tried, built or tested.
"This machine" means the hubs that lay beside this repository on the day.

## Cuts that keep behaviour

### 1. Tackler and arbiter are two copies of one attempt

- **Where:** a cold agent is started for one stop, waited on and read. Both copies hold every step:
  - `sheddriver/tackler.go` (404, counted) and `shedarbiter/call.go` (487):
    `Settle`, `settleExisting`, `attachAndConclude`, `attach`, `settleFresh`, `recordStarted…`, `concludeWait`,
    `extendDeadline`, the stop with its hand-back, `conclude` and `finish`;
  - `sheddriver/tacklerrecords.go` (205) and `loomengine/arbiter.go` (302):
    the attempt, marker, envelope and applied mark, the attempt list, and `recordjson.go` written again as
    `writeArbiterJSON` and `readArbiterJSON`;
  - `ConsumeTacklerAttempt` (`sheddriver/tacklerconsume.go`) and `ConsumeAttempt` (`shedarbiter/consume.go`).
- **Replacement:** one attempt in `sheddriver`, which `loomengine` and `shedarbiter` already import.
  Each role gives its prompt, session spec, verdict reader, check of a resume, and texts.
- **What the copies disagree on today:**

| Case | Tackler | Arbiter |
| --- | --- | --- |
| The status write fails after the applied mark is written | the mark stays, so a retry is refused | the mark is removed |
| An attempt directory without `attempt.json` | skipped | every listing fails |
| The verdict is read | the session is ended | the session is left open |
| A pause covered the attempt | the recorded deadline moves by the pause | it does not |

The first two are filed as `tackler-arbiter-fix-each-lacks`, the last two as `arbiter-lacks-tackler-fixes`.
Fix them first, or as part of this cut, so that the shared code has one answer.

- **Keep apart:**
  - the arbiter's overridden mark, its verdict gate, budget, rulings, commits and edits, and its marker written before the start;
  - the cause the arbiter gives when no agent is live, which depends on the path;
  - a failed start, which is an error for the arbiter and a hand-back for the tackler;
  - the file formats, since attempts of a run in flight and of old runs are read again.
- **Saved:** about 250 production lines net, estimated from the shared parts of the files above.
  Few test lines go at first; many cases of `tackler_test.go` and `call_test.go` could then be tested once.
- **Risk:** medium to high, since this code decides whether a halted run goes on.
  `tackler_test.go`, `tacklerrecords_test.go`, `shedarbiter/call_test.go`, `loomengine/arbiter_test.go` and both consume tests cover it.
  Take the records first and the wait after, as two changes.

### 2. Readers of the removed PR-Rework rounds

- **What it is:** a rejected pull request once led to a round under `_lym/loom/rework/round-<N>/`,
  with a `record.json` and the archived earlier plan.
  `cb3cc8a39` of 2026-10-24 removed `NewPRRework`, the only writer. The readers stayed.
- **What they do now:** find no round, so Plan-Review is never skipped and the description lists no earlier record.
- **What goes:**
  - `loomshed/generation.go` (110, counted) and `reworkrules.go` (12);
  - in `prrework.go` (55), the round constants, `roundRecord` and most fields of `PRReworkDeps`.
    `ArchiveRunRecord` stays, and so does the constant `reworkPriorRunRecord`, which `planwrite.go` uses;
  - `ReviewExempt` and `isSourceTarget` in `planparser/reviewclass.go` (33, counted); `IsTestFile` stays;
  - `Env.SkipPlanReview`, its wiring in `loomcli/wiring.go`, and the `skip_seam` key in `shedrecipe/entries_bouncer.go`.
    `Bouncer.Skip` stays, since `zero_rounds` uses it;
  - `DescribeInputs.PriorRunRecordPaths` in `landingshed/describe.go`, with its reads in `loomcli/describewiring.go`;
  - `LoomReworkDir` and `LoomReworkDirRel` in `loomengine/config.go`.
- **Texts that go too:** `skip_seam` and the rework sentences in `contracts/recipes/arras-recipe.yaml`,
  the rework paragraphs in `contracts/stencils/loom/loom-rubric-plan-review.md`, and `skip_seam` in `contracts/specs/shed-recipe-spec.md`.
  Reviewers read those instructions at every plan review today, for a case that cannot occur.
- **How known:** searches for `NewPRRework`, `roundRecord`, `LoomReworkDir`, `loom/rework`, `skip_seam` and `SkipPlanReview`
  over `internal`, `cmd`, `contracts`, `docs/overview.md`, `pattern` and `tools`.
  No worktree of a hub on this machine holds a `loom/rework` directory.
- **Saved:** about 200 production lines, estimated, most of them counted above.
  About 400 test lines, estimated: `generation_test.go` (183), `reworkrules_test.go` (29), most of `prrework_test.go` (111) and
  `reviewclass_test.go` (75), counted, and the cases on `skip_seam` in `entries_bouncer_test.go`, `approveseam_test.go`
  and `wiringfamily_pairbudget_test.go`.
- **Risk:** low.
  A run from before 2026-10-24 that still has a rework round would be reviewed instead of skipped.
  `lym loom validate-plan --rework` belongs to the same removed feature; see item D.

### 3. Wiring checked twice

- **Where:** a recipe row's constructor in `shedrecipe` refuses a missing function or path when the run is built.
  The producer it builds then checks the same list again:
  - `darnWrite.checkSeams` (24, counted) and `samplerSession.checkWiring` (27) in `loomshed`, with their calls,
    and the nil checks of the commit function in `runAndCommit` and `planWrite.Call`;
  - the `requireSeams` call at the start of `Call` in `DriftBaseline`, `DriftExpect`, `DriftAwait` and `DriftVerify`
    in `driftengine`, about 60 lines with the two checks for a missing gate;
  - for the pawl rows the other way round: `requirePawl` (47, counted) and its field lists in `shedrecipe/entries_pawl.go`
    repeat what `NewBeamUp`, `NewBeamAwait` and `NewBeamDown` check in the same step.
- **Replacement:** nothing. The remaining check runs when the run is built, so a miss is still refused before any row.
- **How known:** a search for each constructor's callers: outside tests, only `shedrecipe` calls them.
  The lists were compared by eye. `shedrecipe` checks `Drift.Compare` as well, so keep its lists for drift.
  For pawl the constructors check more, so keep those.
- **Keep:** `requireSeams` in `driftengine`, which `seal.go` and the expectation check also use,
  and `PRReview.checkWiring` in `landingshed`, which was not compared.
- **Saved:** about 180 production lines, mostly counted.
  About 20 test lines: the "no Commit seam" rows in `darnwrite_test.go` and `discussionwrite_test.go`.
- **Risk:** low. The texts for a missing pawl field change from `Pawl.X` to `Deps.X`, which `conformance_test.go` reads.

### 4. The stored copies of each plan version

- **What it is:** each time a run records its plan, it copies every changed plan file to `_lym/weaver/plan-baseline/`, named by content.
  The one reader is a fallback in `RecordedOverviewFrame`, for a state without `planOverviewFrameHash`.
- **Why nothing needs it:** `RestampBaseline` writes that hash together with the copies, and has done so since `68a27bc2f` of 2026-10-08.
  Without an overview file the hash is empty, and then no overview was recorded either, so the answer is the same.
  All ten Weaver state files on this machine hold the hash.
- **What goes:** in `runplan/fingerprint.go`, `StorePlanBaseline` (31, counted), `PlanBaselinePath` (3), `PlanBaselineDirName`,
  the three `OverviewFrameCause` constants and the body of `RecordedOverviewFrame` (22) but its first test;
  in `loomshed/gates.go`, `unframedOverviewFindings` (17).
  `RestampBaseline` and `RestampFingerprint` lose their run directory.
  `WriteFileAtomic` stays.
- **How known:** a search for `plan-baseline`, `PlanBaseline`, `RecordedOverviewFrame` and `OverviewFrameCause`
  over the repository's code, contracts, patterns and tools.
- **It also saves files:** the copies are committed with the run's records and never read.
- **Saved:** about 75 production lines, mostly counted.
  About 80 test lines: `planbaseline_test.go` (68, counted), and rows in `planfiles_test.go` and `gates_test.go`.
- **Risk:** low.
  The comment at the top of `fingerprint.go` says the plan can be restored from the copies; no code does it, but a person could.

### 5. The `friction` status, which has one value

- **What it is:** a step's envelope carries `friction`, and a run that is done with `friction: failed` is reported to its parent.
  Since `712e51340` and `12af0938e` of 2026-12-11 no run reflects its notes, so the value is always `skipped`.
- **What goes:**
  - the return values of `reflectHalt`, `loomAfterStep`, `loomPostRun` and `loomAfterInterrupt` in `loomcli`;
    the hooks stay, since they write the halt note;
  - the `friction` key in `shedverbs/step.go`, `loop.go`, `loopwait.go` and `run.go`;
  - `Stop.Friction`, `DoneFrictionFailed` and its notice, and the second half of `finishDone` in `sheddriver`;
  - `frictionengine/status.go`, whose `StatusFailed` and `StatusReflected` nothing uses.
- **Texts that go too:** the sentences on `friction: failed` in `shed-template-driver.md`, `shed-template-driver-notify.md`
  and `shed-template-driver-notify-watched.md`, and the note on the key in `docs/overview.md`.
- **How known:** searches for the three constants, for `DoneFrictionFailed`, for assignments of the three hooks
  and for `"friction"` in the code, and for `friction: failed` in contracts and docs.
- **Saved:** about 60 production and 40 test lines, estimated.
- **Risk:** low. The step envelope loses a key that always says the same.
  `halt_test.go`, `drivehandback_test.go` and the envelope tests of `shedverbs` name it.

### 6. Raddle's interactive mode

- **What it is:** a split of a Sketch could be approved by an operator in the agent's pane.
  `RaddleModeAt` has answered only auto or parent since `35994d3c9` of 2026-12-18.
- **What goes:** `RaddleModeInteractive`, its rules and its wording in `loomengine/raddletable.go`;
  the notice to the parent in `raddleProposeVerb`, the check for it in `raddleApproveVerb`, and `NoticeSession`;
  and the end of `DeclaredWait` in `battencli/dobbynotice.go`, from the test for the Raddle-Write row (about 18 lines).
- **Take care:** `raddle-propose` posts that notice in every mode but parent.
  An agent in auto mode is not told to run the verb, but would trigger the notice if it did.
- **How known:** a search for the constant, `RaddleModeAt` and `AwaitsApproval`: outside tests nothing sets the interactive mode.
  A reader found no saved Raddle state on this machine.
- **Saved:** about 55 production and 40 test lines, estimated.
- **Risk:** low.
  A split started before 2026-12-18 on another machine and still open would lose its mode, so check there first.
  `contracts/specs/raddle-proposal-spec.md` names the mode.

### 7. Small copies, each a step of its own

- **A missing file handled as an error.**
  `state.ReadJSON` has answered "not found" with no error for a missing directory since `8eb0b8334`.
  `currentRunRow` in `rowverbs.go`, `samplerdone.go`, `raddlewiring.go` and `samplerwiring.go` still test for the old error,
  and their comments say it occurs.
  `ClassifyStatusRead` in `loomcore/wiringseams.go`, with its enum and test, exists for that case alone. About 25 lines.
- **"Not initialized" found by its text.**
  `samplerengine`, `darnengine`, `loomengine/arras.go`, `landingshed`, `fabricengine` and `driftengine` search an error's text,
  and any other error with those words loses its cause.
  `configengine.ErrNotInitialized` says not to do that, and `boardengine` does it right.
  One helper in `configengine` saves about 20 lines; two wordings of the way forward exist.
- **`sampler-done`** repeats `currentRunRow`, `rowVerbFailure` and `refuseAwayFrom` from `rowverbs.go`. About 25 lines.
- **`childrecipe.go` and `reviewrecord.go`** in `shedrun` are the same file but for names:
  one line of text in the run's directory. About 20 lines.
- **`resolvePartGates`** in `shedrecipe/entries_parts.go` parses a gate element as `resolveGateEntry` does,
  and keeps a list and a set of names where only one name is allowed. About 25 lines.
- **The status writers of `shedengine/persist.go`:** `persistMarked` takes 15 parameters in a row,
  `persist` always gets `consumePause` false and `persistTransient` always an empty class.
  A struct for the transition removes the two wrappers' constant arguments. About 15 lines, and fewer ways to swap two of them.

One unused field, `verifySource.publishCommand` in `loomcli/landingdeps.go`, can go with any of these.

## For the operator: takes something away

| | What goes | What you lose | Production | Tests |
| --- | --- | --- | --- | --- |
| A | The detached step loop | the LLM driver, and `--until-stop` typed by hand | about 650 | about 1,500 |
| B | `run`, `step`, `status`, `pause` and `goto` under `lym shed` | a second name for verbs of `lym loom` and `lym batten` | about 260 | about 850 |
| C | `lym loom run` and `lym shed run` | stepping a run in the foreground with no driver | about 170 | about 200 |
| D | `lym loom validate-plan --rework` | the plan check of the removed PR-Rework | about 85 | not counted |
| E | The hardener recipe | hardening runs | about 2,400 | about 2,450 |
| F | Recipe keys no recipe sets | switches for future recipes | about 150 | not counted |
| G | The rollback of `decision add --amends-plan` | a clean working copy after a failed commit | about 90 | about 100 |

All figures are estimates; those for A, C, D and F are a reader's.

### A. The detached step loop

A run is stepped by one of two ways.
On Linux `lym loom drive`, the Go driver, runs the loop in its own process.
`lym batten run` never sets `LoopSpec.InProcess`, so its loop runs detached: a keeper process starts a loop process, which starts each step.
`lym loom drive` on Windows and the LLM driver do the same.

If every driver ran the loop in process, the keeper, the wait on another process's loop and the envelope file would go:
`loopkeeper.go` (58, counted), about 400 of the 703 lines of `loopwait.go`, and parts of `looppid.go`, `step.go` and `loopenvelope.go` in `shedverbs`.
The watchdog, the stop of a dead loop and the process record stay, since a killed driver still leaves a step behind.

**This is a design change, not a cut to hand out:**

- The LLM driver goes. It is chosen with `driver_kind: llm` or `--driver llm`; no hub config on this machine sets the key.
- A pass of batten can run inside the dobby's process, so the loop's signal handling and the cancel of a run need another way.
- On Windows the loop's job object ends the process that holds it.

**Question:** is the LLM driver still wanted? If not, removing it is the first step, and the loop can follow for loom alone.

### B. The generic verbs of `lym shed`

`shedcli/table.go` sends batten runs to `battencli.ArmAt` and every other recipe to `loomcli.ArmAt`.
So the five verbs do what `lym loom` and `lym batten` do, with less: `lym shed goto` records no event, and `lym shed run` takes no driver lock.
Only `lym shed seed` is its own.
Used by: the LLM driver's stencil and guides, `contracts/orchrole/role-run-calls.md`, the relaunch line in `shedarbiter/call.go`,
and ways forward in `shedengine`, `shedverbs` and `loomcli`, which would have to name the right module.
Best taken together with A.

### C. The foreground `run`

`shedverbs/run.go` (62, counted) calls `Shed.Run`, with no stop rules.
`lym batten run` replaces its body, and no stencil, script or code calls `lym loom run`.
Two texts mention it: `loom-status-spec.md` and the friction stencil.
Before the cut, ask whether anyone types it.

### D. The rework check

`lym loom validate-plan --rework` compares a new plan with the committed one for a rework round, which no longer exists.
Only its help, `docs/overview.md` and `PATTERN-gate-slot` name it.
With it go `ValidateReworkPlan`, `NextReworkCardNumber`, `ParseCommittedPlan`, `ValidateRework` of the plan index and `planparser/firstcard.go`.
**Advice:** remove it with cut 2.

### E. The hardener recipe

It works and is documented, so this is a price, not advice.
`hardenshed` (1,352 production and 1,484 test lines), `hardencli` (276 and 227), `loomcli/hardenwiring.go` (363),
`shedrecipe/entries_harden.go` (75) and `pairteardown/sandboxclear.go` (40) are counted; branches in about ten other packages are not.
Two hubs on this machine have run it: 9 archive commits in `loomyard`, 8 in `tenter-legacy`, the last on 2026-12-14.
No entry on a board here asks for it now.

### F. Recipe keys no recipe sets

No shipped recipe sets `cluster-fan`, `fix-fan`, an inline `rubric`, `timeout_s`, `gate_key` or `pass_on_cap`.
`blocking_escalates` is only ever set to true, which is the default.
Recipes are read only from the binary, so nobody outside can set them.
The `Stub` row, which only tests build, is about 24 lines more; `coverage_guard_test.go` keeps it on purpose.
`cluster_excludes` and `color_segment` are item E of [the landing and review study](cuts-landing-review.md), and `MultiLLM` its item B.

### G. The rollback of `decision add --amends-plan`

`amendmentCall` in `loomcli/decision.go` and its functions (about 95, counted) put two files back when the write or the commit fails.
A plain `decision add` leaves the entry and says to run `lym fabric commit`.
Doing the same here would leave a plan title without its decision when the second write fails,
which costs at most one more plan review, by a reader's account.
**Advice:** leave it, unless the file is being rebuilt.

## Looked at and left

- **`loomcore` and its fact types** copy fields from `loomcli` on purpose: `PATTERN-loom-core` asks for it.
- **`runfsm`, `shedtransient` and `shedworktree`** gave nothing.
- **All checks of `Env` in `shedrecipe`** are about 780 lines by a reader's estimate.
  For most rows they are the only check, and they turn a crash in a long run into a refusal at its start.
- **`shedbuild/loomcontract.go`** (161, counted) checks at run time what only shipped recipes can break.
  A test could do it, but that moves code.
- **Old forms still inside their time:** `legacyRecordsDir` for gate fixers of builds before 2026-12-02,
  and `--parent` on `lym loom start` and `step`, which repairs a pair with no origin record.
  Each is under 35 lines and was not traced to its last user.
- **Weaver's state** holds a start time under two names and fallbacks for records without cards, about 50 lines by a reader's account.
  [The plan and language study](cuts-plan-languages.md), cut 3, changes the same records: do them together.
- **Two readers of the end of a log**, in `loomshed` and `runplan`, and four `copyFile` functions:
  each saves under 40 lines and they differ in what they keep.
- **The sleep that a file change cuts short** stands a third time in `pawlengine/beamawait.go`.
  It belongs in finding 4 of the landing and review study.
- **The config loading, prompts and session specs** of loom, darn, sampler and hardener share only the "not initialized" text of cut 7.
- **Every config key** of the loom, darn, sampler and hardener templates has a reader, by a reader's account.
  `sampler.land` is answered in code, as its template says.

## Bugs met on the way

Both were found by reading the code, not by running it, and stand on the board as notes:

- `arbiter-lacks-tackler-fixes`: an arbiter's session stays open after its verdict,
  and a pause during an attempt can make it time out when the driver restarts.
- `shed-goto-records-no-event`: `lym shed goto` moves a run without recording it.

Not filed:

- `runLymChild` in `loomcli/raddlewiring.go` sets no limit on the wait for its child's output.
  `beamcli/lymchild.go` sets one. Whether a child here can leave a process that holds the pipe was not established.
- `docs/overview.md` says `lym shed` serves three recipes; `shedcli/table.go` lists more.

## What was not read

- **Tests:** by name, size and search, and whole only where a finding needed it.
  At 85,000 lines they are the larger part of the area, and this study says nothing about cases tested twice.
- **Package docs and most comments:** three readers read the source with comments removed.
- **Neighbour packages**, such as `battencli`, `beamcli`, `landingshed`, `driftengine` and `runpusher`:
  only the parts compared above. Copies between `loomcli` and `fabriccli` or `runpusher` were looked for the least.
- **Other machines:** their hubs, run records and sessions.
- **Changes in flight** on the same day.
  The study of jobs done in several places had not reported, and may hold cut 1 as well.

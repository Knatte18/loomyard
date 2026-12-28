# Code cuts: landing and review

```yaml
date: 2026-12-27
commit: 30636220d
by: cuts-landing-review, darn writer on claude-opus-5-6
status: open
outcome: >-
  open; finding 1, one function that turns a model spec into a model choice, is made (`cuts-launch-wiring`),
  the conflict-marker scan that failed on a line over 1 MiB is fixed,
  the landed commit handed on after a merge on GitHub is now the one the landing record settles on,
  finding 2, the shared atomic file write, is made (`cuts-one-atomic-write`),
  as is finding 4, the session code of the PR review and the sampler (`cuts-one-paced-wait`),
  and finding 5, the Bouncer's second check and its report name (`cuts-loom-dead-paths`),
  findings 3 and 6, Drift's second wiring and the seats of two removed agents, are made (`cuts-drift-wiring`),
  of the operator's choices, B, D and E are made (`cuts-run-verbs-and-rows`),
  as is C, the two finished config changes in Drift (`cuts-old-config-rewrites`),
  and the other findings stand as written.
```

What can go from the landing and review packages with the same behaviour left.
The area is `landingshed`, `landingqueue`, `landingwait`, `parentlock`, `pullrequest`, `mergeresolve`, `shedadapters`,
`burlerengine`, `burlercli`, `driftengine`, `driftcli`, `lenses`, `lensreport`, `twilldirective`, `reviewbudget`,
`reviewcli`, `reviewtask` and `summaryparser`, all under `internal/`.
It holds about 33,800 lines of production code and 42,200 of test code, counted without blank lines and comments.

**The area holds little that can go.**
Six cuts keep behaviour and save about 365 production lines and 165 test lines together.
Five more, for the operator, save up to about 1,550 production and 3,160 test lines.
Most of that is one debug verb, `lym burler`.

## Method

Six readers split the area and read its production source, one part each.
Each finding here was then checked again in the code by the author of this report.
A linter for unused code, parameters and results ran over the 18 packages,
and each exported name was searched for a use outside its own declaration.
Neither gave a finding of its own: a repository test already guards functions that nothing reaches.

Line figures leave out blank lines and comments.
"Counted" means the lines of the named code were counted; "estimated" means the net effect was judged from reading.
No cut was tried, built or tested.

## Cuts that keep behaviour

### 1. One function that turns a model spec into a model choice

- **Where:** the same steps, `modelspec.Parse`, `Registry.Resolve` and `shuttleengine.NewModelChoice`, stand in 17 places:
  - `resolveModelChoice` in `landingshed/fixer.go` and in `loomengine/discussiontable.go`, the same body twice;
  - `resolveModel` in `boardcli/intakestart.go` and its twin in `beamcli/dobbyagents.go`, `resolveModelSpec` in `shuttlecli/open.go`
    and `agentChoice` in `rewritecli/cli.go`, which also load the registry between the two steps;
  - `resolveModel` in `driftengine/seats.go`, `resolveKeyedModelChoice` and `resolveModelEntry` in `loomengine/review.go`,
    `ResolveDriver` in `loomengine/driver.go`, `resolveSeatModel` in `shedrecipe/entries_multillm.go`
    and `resolveHardenModel` in `loomcli/hardenwiring.go`, which wrap both errors in one text;
  - inline in `ResolveTackler` and `ResolveArbiter` in `sheddriver/config.go`, `SessionSpec` in `samplerengine/spec.go`,
    `DarnTable` in `darnengine/spec.go` and `buildConflictSpec` in `mergeresolve/spec.go`.
- **Replacement:** `ResolveModelChoice(spec, registry)` in `shuttleengine`, which already takes `modelspec` types,
  and a second function that takes the config directories and loads the registry.
  Each caller keeps its own error text as one wrap in place of two.
- **How known:** a search for `modelspec.Parse(` over the repository, then a read of each body.
- **Keep apart:** `rewritecli` checks effort and version afterwards; `shuttlecli` alone adds text to a registry load error.
  `gatecli/cardfixer.go`, `battencli/accountpick.go` and `hardenshed/campaign.go` do other work between the steps or word the errors apart.
- **Saved:** about 95 production lines net, estimated; no test lines.
- **Risk:** low. A changed error text shows in each package's error tests. Many files, one mechanical edit in each.

### 2. Use the shared atomic file write

- **Where:** `writeBytesAtomic` in `landingshed/mergerecord.go` (25 lines), `writeJSONAtomic` in `parentlock/store.go` (21),
  `writeAtomically` in `pauserecord/hold.go` (18) and `writeFileAtomically` in `shedverbs/looppid.go` (21);
  the end of `markLedgerResolved` in `shedadapters/bouncerverify.go` does the same by hand.
- **Replacement:** `fsx.AtomicWriteBytes`, with the JSON encoding left in `parentlock`.
- **How known:** a search for `os.CreateTemp(` in production code, then a read of each function against `fsx/fsx.go`.
- **Differences:** the names of the temporary files and the error texts change.
  `parentlock` and `pauserecord` fail today when the directory is missing, and `fsx` creates it.
  The writer of `pauserecord` should keep failing if a missing directory means the pair is gone; check that first.
- **Leave alone:** `createCirclingDecision` in `shedadapters` refuses to replace a file, `replaceFile` in `discussionparser` checks for a second writer,
  and `runplan` and `fabricengine/gitexclude.go` set the file mode.
- **Saved:** about 65 production lines net, estimated from the counts above, about 40 of them in this area.
- **Risk:** low. The import allowlists of `landingshed` and `parentlock` need `fsx`.
  A study of the shared base packages may hold the same finding.

### 3. Drift's wiring stands twice

- **Where:** `driftcli/wiring.go` (`gitFacts`, `captureRequest`, `compareRequest`, `checkDeps`) and `loomcli/driftwiring.go`
  (`driftDeps`, `driftCaptureRequest`, `driftCompareRequest`), with the same four time limits declared in both packages.
  The check before the main capture is put together three times:
  `checkMainCapture` in `driftcli/cli.go`, `checkMain` in `driftDeps`, and `checkMainCaptureFacts` in `driftengine/baseline.go`.
- **Replacement:** export `checkMainCaptureFacts` so that it also returns the head it checked, and call it from both.
  Export the request builders and records functions from `driftcli` and use them in `loomcli`, which already imports other `*cli` packages.
- **Why it matters more than its size:** the copies have already moved apart.
  `loomcli` measures a review pair's branch point from origin's default branch, through `parentMergeBase` in `loomcli/darnwiring.go`.
  `driftcli` always uses the recorded parent branch.
  Whether Drift can run in a review pair was not established, so this is no confirmed fault.
- **Keep apart:** `loomcli` passes the inherited gate slot on every capture, and `driftcli` only on the current one.
  The error for a missing run status or origin record differs.
- **Saved:** about 55 production lines net, estimated; no test lines.
- **Risk:** medium. `driftcli`'s wiring and integration tests and `loomcli/driftwiring_test.go` would show a break.

### 4. The PR review and the sampler keep a session with the same code

- **Where:** `landingshed/prsession.go` and `prreview.go` against `loomshed/samplersession.go`:
  `ensureSession`, `endCutOffSessions`, the stop of a live session, the wait that doubles from a second to a minute,
  and `pause`, which a change of the record cuts short.
- **Replacement:** one package that holds the session's identity, with ensure and stop functions that take a function to save the record,
  and one paced wait.
- **Why:** finding, resuming and ending a session no record names is easy to get wrong, and a fix must now be made twice.
- **Keep apart:** the PR review commits its record after the save and the sampler does not.
  A failed spec build is an error in one and a halt with a way forward in the other.
  The sampler also takes no watch, and reports whether the watch woke it.
- **Saved:** about 60 production lines net, estimated, and the least certain figure of this section.
- **Risk:** medium. The PR review and sampler session tests cover both sides.
  Do it for the single place to fix, not for the lines.

### 5. The Bouncer checks its config twice, and takes a name that can only have one value

- **Where:** the first 49 lines of `NewBouncer` in `shedadapters/bouncer.go`, and `BouncerConfig.ReportName`.
- **Checks:** `bouncerEntry` in `shedrecipe/entries_bouncer.go` is the one production caller,
  and has already refused an empty or relative root, a missing shuttle and a checkpoint under 1.
  Keep the reads that probe the stencils, the default for the clock, and the refusal of a negative hard cap,
  since where that is refused earlier was not traced.
- **Name:** production always gives `round-<n>-review.md`, and the comment at the call says any other name breaks the segment.
  `circling.go` and `escalationfacts.go` build the same name through `roundReviewPath`, whatever the field says.
  Use `roundReviewPath` in the Bouncer too, and drop the field.
- **How known:** searches for `NewBouncer(`, `BouncerConfig{`, `ReportName` and `roundReviewPath` over the repository.
  The other uses are tests, one of them in `shuttleparity`.
- **Saved:** about 45 production and 90 test lines, estimated.
  `bouncer_config_test.go` (108 lines, counted) mostly goes, since it tests wrong use by a caller.
- **Risk:** low, but the test fixture uses `round-<n>-report.md`, so many Bouncer tests change a file name.
  The fix for a judge that drops a blocking finding changes the same files: wait for it.

### 6. Ending the seats of two agents that no longer exist

- **Where:** `baselineRole` and `verifyRole` in `driftengine/seats.go`, `Deps.EndRoles` and its two calls in `baseline.go` and `verify.go`,
  `strandRoleStopper` in `loomcli/driftwiring.go` (24 lines, counted) with its wiring, and the checks in `shedrecipe/entries_drift.go`.
- **Replacement:** nothing. `3882070d4` removed the `drift-baseline` and `drift-verify` agents on 2026-11-05.
- **How known:** a search for both role names and for `EndRoles`: nothing starts a session of either role.
  No `reed.json` in a worktree of a hub on this machine names one.
- **Saved:** about 45 production and 75 test lines, estimated.
- **Risk:** low. Only a session of those roles alive since before that day would be left running.
  `TestStrandRoleStopper_StopsOnlyTheToldRoles` goes with the function; the drift row tests lose one assertion each.

## For the operator: removes a feature, a verb or a setting

### A. `lym burler`, and the standalone mode only it uses

- **What it is:** `lym burler run` runs one review and one fix from a profile file, in a hub or in any directory.
  The docs call it a debug tool. `lym burler validate-review` checks a review file.
- **Who uses it:** no stencil, spec, script, launcher or hub config names either verb.
  The review rows of a run call the engine in process.
  Research reports used `run` by hand for benches in October, and one used `validate-review` in November.
  An earlier study found no transcript that ran `burler run` in three weeks.
- **What goes with it:** `internal/cliwire` (189 production, 719 test lines, counted) and `internal/standalonegeom` (71 and 287),
  `shuttleengine.NewDetachedRunner`, and the standalone lookup in `shuttlecli/hookpython.go`.
  `burlercli/wiring.go` is the only production caller that starts a standalone run.

| Cut | Production | Tests |
| --- | --- | --- |
| Standalone mode alone | about 350 | about 1,000 |
| `run` and standalone mode | about 710 | about 1,900 |
| All of `burlercli` (567 and 1,281, counted) and standalone mode | about 875 | about 2,300 |

- **What to change with it:** `PATTERN-cli-cobra`, `PATTERN-cwd-resolution` and, for the last row, `PATTERN-gate-slot`,
  which asks for a verb behind each mechanical check.
- **Question:** does anyone still bench reviews with `lym burler run`? If not, take the last row.

### B. The `MultiLLM` recipe row

- **Where:** `multiLLMEntry`, `multiLLMSeat`, `resolveSeatPaths` and `resolveSeatModel` in `shedrecipe/entries_multillm.go` (161 lines, counted),
  `configStringMap` in `shedrecipe/config.go` (28), and `NewMultiLLMProducer` with the fixed `table` field in `shedadapters/multillm.go`.
- **Who uses it:** no shipped recipe has such a row, and recipes are read only from the binary.
  Every real row uses `NewMultiLLMProducerSourced`, which stays, as do `colorSegmentKey` and `parseSegment` in the same file.
- **Why it is here:** `shedrecipe/coverage_guard_test.go` lists the row as kept on purpose, and `shed-recipe-spec.md` documents it.
- **Saved:** about 205 production and 310 test lines
  (`entries_multillm_test.go` 153 and `multillm_fixture_test.go` 125, counted; the rest estimated).
- **Risk:** low. The registry, conformance and coverage tests name the row, and five calls in `multillm_test.go` move to the other constructor.

### C. Two finished config changes in Drift

- **Where:** `driftengine/askparentcarry.go` (164 lines, counted) and `reinterpret.go` (97),
  with their entries for `drift` and `profiles` in `configreg/configreg.go`.
- **Why it can go:** each change runs once per hub and leaves a marker.
  All nine hubs on this machine hold the three markers in `_bolt/_lym/config`, and the machine's own marker in `_bolt/.lym/config`.
  With the markers there, the code never runs again.
- **Question:** has every other machine, and every hub not on this one, started a build from after these changes?
  A place that has not would keep an old `judge_ask_parent: false` and be read as having chosen it.
  `3d3b48127` removed the earlier changes of this kind on the operator's same word.
- **Saved:** about 265 production and 390 test lines (`reinterpret_test.go` 347, counted).
- **Overlap:** other config modules hold changes of the same kind, so a study of the base packages may list these too.
- **Two further steps, each its own choice:**
  - The refusal of a command that still holds `{skip_file}`: `refuseSkipFilePlaceholder`, `CheckRetiredPlaceholders`
    and the preflight check that only calls it, about 55 production and 90 test lines, estimated.
    No hub config holds the word. A command that did would then run with it as plain text.
  - `CarryEntrySettings` and `CarryLocal` in `configreg` and `hubreconcile`, which only these changes use, about 50 production lines, estimated.
    The next change of a setting's meaning may want them back, so keeping them is reasonable.

### D. The overlap block of the merge record

- **Where:** `Overlap`, `computeOverlap` and `sortedUnique` in `landingshed/mergerecord.go` (41 lines, counted),
  most of `judgeParentMerge` in `finalize.go`, and `InTree` in `internal/pattern`, which nothing else calls.
- **Why:** Go writes the block and never reads it.
  The landing fixer is handed the record's file, and its stencil names the file but says nothing of an overlap.
- **Why it is here:** `cb4231167` kept the block on purpose for the fixer, so its removal changes what an agent can see.
- **Saved:** about 70 production and 70 test lines (`mergerecord_test.go` 62, counted; the rest estimated).
- **Risk:** low. Finalize also makes two git reads fewer, so a failure of those reads no longer ends the call.
  The fix that makes a landing take only the gated tree changes `finalize.go`: wait for it.

### E. Recipe keys of the Bouncer that no recipe sets

`cluster_excludes`, `blocking_escalates` and, on Bouncer rows, `color_segment` stand at their default in every shipped recipe.
Removing them saves about 25 production lines, estimated.
It is under the size asked for, and is listed only so that it is not found again.

## Looked at and left

- **The two fixer report readers**, in `landingshed` and `burlerengine`, read two different formats.
- **The copies of `entryErr` and `cancelErr`** in seven packages differ only in the text's prefix.
  Sharing them needs a wrapper in each package to keep the texts, which leaves about 25 lines saved.
- **The "first free archive name" loop** stands four times, in `shedadapters`, `weaverengine` and twice in `loomshed`, 15 lines each.
  Sharing it saves about 45 lines. It is worth doing when one of them is changed anyway.
- **The parent ask of the review and of the Drift judge** share about 30 lines and differ in how they cap the deadline and what they return.
- **The shell word reader of the fork audit** has no equal in the repository or in `go.mod`:
  the other shell readers refuse what it must read, or do not split words.
- **The frontmatter splitters** in `shedadapters` and `burlerengine` would save about 25 lines.
- **The token and time fields of a round's usage record** are read by no code, but research reports read the files.
- **`parentlock.Store.HandOff`** has no production caller, and is about 16 lines.
- **`lenses`, `lensreport`, `twilldirective`, `reviewbudget`, `reviewcli`, `reviewtask`, `landingwait` and `summaryparser`** gave nothing.

## Bugs met on the way

Five are confirmed by reading the code, not by running it, and stand on the board as their own notes:

- A conflicted file with a line over 1 MiB makes the scan for conflict markers fail after the session has done its work
  (`fileHasLineStartMarker` in `mergeresolve/markers.go`).
- The fork audit misses the tag that `git tag -am <message> <name>` writes (`writtenRefWords` in `burlerengine/forkcommands.go`).
- A landing queue entry with a failed or conflict outcome outlives a cancelled run, and a later run of the same slug takes it over
  (`Join` and `Prune` in `landingqueue/queue.go`).
- A resumed reviewer that ran the wrong number of forks loses its audit warnings (`probeLiveReview` in `shedadapters/burlerreview.go`).
- The Drift template and `board-policy-benches-spec.md` offer the scope `partial`, which `checkScope` refuses.

Three smaller points have no note:

- The package doc of `burlerengine` names `AnswerParentAskOrUnreached`, which does not exist.
- `lym burler validate-review` makes paths relative to the worktree root, and the gate to the anchor.
  Whether that changes an answer in a hub anchored below its root was not tested. Cut A would remove it.
- After a merge on GitHub, `landingshed` hands on the parent's head as the landed commit and records GitHub's merge commit.
  The two differ when another commit lands in between; the comment on `Deps.RecordLanding` says "parent head", so it may be meant.

## What was not read

- **Tests:** mostly by name and shape, and whole only where a finding needed it.
  Cases tested twice were looked for in the Bouncer and Drift tests by name alone, so more may be there.
- **Neighbour packages**, such as `loomcli`, `loomengine`, `hardenshed`, `gatefixer`, `pairteardown`, `verifytree` and `weaverengine`:
  only the functions compared above.
- **`driftengine/judgesnapshot.go`** was not compared with the snapshot files of `shedadapters`.
- **Other machines:** their hubs, configs and running sessions were not seen.
- **Changes in flight:** the runs that were changing `landingshed` and `shedadapters` on the same day were not read.

# What makes a run and its landing hard to change

```yaml
date: 2026-12-29
commit: 1509aa268
by: deepen-loom
status: acted-on
outcome: >-
  Proposals 1 and 2 were built (`landing-closing-sequence`, `one-cause-for-unjudged-gates`);
  the rest were dropped as small or uncertain gain.
```

**Answer: build proposals 1 and 2, build 3 when someone next works on that gate, and treat 4 as optional.**
None of them changes what LoomYard does.

**Since the study:** proposal 1 is built, by `2616c840f` (task `landing-closing-sequence`).
What this report says of the last steps of a landing describes the code before that landing.
The three likely faults listed near the end are fixed, by `f9db3f3c6` (task `gate-and-ruling-call-gaps`).
Proposal 2 is built too, by `d317f5284` (task `one-cause-for-unjudged-gates`),
as one `Cause` in `verifytree.Result` and its `Verdict` method.
Some readers in `loomshed` and `weaverengine` still ask `BudgetOnly` directly.
What this report says of how a failed test run is read describes the code before that landing.

- **What is hard today.**
  A finished run can reach the parent branch in three ways:
  alone, in a batch, or because the parent already holds its work.
  Each way has its own copy of the last steps.
  A step added or mended in one copy has been missed in another, and that has let one dead run block all other landings.
  Likewise, when a test run fails, each place that reads the result works out for itself
  whether the code is to blame, the machine is, or only a test budget is.
- **What would change.**
  The last steps of a landing would stand in one place that all three ways use.
  The reading of a failed test run would be done once, and every place would get the finished answer.
- **What it would save.**
  Mostly faults of the kind "fixed here, forgotten there", and the reading needed to rule them out.
  It saves few lines of code.
  Five landed changes in under a month show the first problem, and seven the second.

| # | Proposal | How sure | Rough size (estimate) |
| --- | --- | --- | --- |
| 1 | One closing sequence for every landing | strong | 3 small tasks, 200 to 400 changed lines |
| 2 | One answer from a gate result | strong for the need, worth trying for the exact shape | 4 small tasks, 400 to 700 changed lines, about half in tests |
| 3 | Named settings for the row verify gate | worth trying: clear evidence, small gain | 1 task, about 150 changed lines |
| 4 | One way to open and close a write to the decision record | a guess | 2 tasks, 150 to 300 changed lines |

The area is `internal/loomcli`, `loomshed`, `loomengine`, `landingshed` and `shedadapters`, read at commit `1509aa268`.
Of the 1,468 commits since 2026-11-29, 367 touch it.
Paths below are under `internal/` unless they say otherwise.

## Can it be built, and what that rests on

Yes, all four.
They move code inside packages that exist, need no new dependency and add no Go interface.

This rests on reading the code and the landed commits.
Nothing was built, run or tried, as the study forbade it.
Three kinds of claim depend on that:

- **"Needed with the proposal"** in the evidence tables is judged from each commit's diff, not from a trial.
- **That behaviour stays the same** is a plan, not a proven result.
  Each proposal lists the known differences it must preserve.
- **The sizes** are estimates.

## Proposal 1: one closing sequence for every landing

**Built** by `2616c840f`, as `finishLanding` and `moveParent`.

**How sure: strong.**

### The problem

Files: `landingshed/finalize_batch.go` (`landPrefix`),
`finalize_gated.go` (`landGated`, `moveParentToGated`, `markMove`),
`finalize_queue.go` (`landHeld`), `finalize_record.go` and `landingrecord.go`.

After the gate passes, a landing has these steps to do:
mark the move, move the parent branch, settle which commit landed the run, record it, hand it to the pusher
and remove the mark.
`landPrefix` does so for a batch, and `landGated` for a run alone.
`landHeld` does the later steps for work the parent already holds.
The single steps are shared functions, but their order and the arguments they need are written out in each path.

Example, `bc4765339` (2026-12-29).
A batch wrote a mark before it moved the parent, so that the next run could finish the records of one that died.
A run landing alone wrote none.
When it died after the move, "every other landing onto that parent halted until someone resumed the dead run".
The fix gave the lone path the step "as the leader of a batch already did".

### The change

```text
before                                      after

landPrefix  mark > move > ledger > settle   landPrefix --+
            > record > push                              +-> moveParent    mark > move > refusals
landGated   mark > move > settle            landGated  --+
            > record > push > unmark
landHeld    settle > record > push          all three ----> finishLanding  settle > record > push
```

- `moveParent` takes the base, the new tip and the members, of which a lone run is the only one.
- `finishLanding` takes the commit the path made (if any), the parent commit the gate judged and the batch's runs.
  It works out the commit and the start of the landed diff itself.
  Today each path works those out in its own way.

Everything before the move stays where it is: who may land, the lock, the holds and the bisection.

### Evidence

| Commit | What it had to change in the paths | Needed with the proposal |
| --- | --- | --- |
| `dd4433edc` keep landed runs' records | the same settle step added in `finalize.go`, `finalize_batch.go` and `finalize_queue.go`, and one in `finalize_pr.go` | `finishLanding` and `finalize_pr.go` |
| `c37a9c365` cost baseline from the landed tree | the record call in `finalize.go`, `finalize_batch.go` and `finalize_queue.go`, and `finalize_record.go` | `finalize_record.go` and the batch's tip |
| `b02ffb2d6` land only what the gate passed on | a new lone move in `finalize_gated.go`, made "as a batch does" | a call to the shared move, and the comparison with the gated commits |
| `75aa874db` right commit in the landing notice | the settle and record calls in `finalize_gated.go` and `finalize_queue.go`, and a signature edit in `finalize_batch.go` | `finishLanding` and `landingrecord.go` |
| `bc4765339` a killed lone landing | the mark in `finalize_gated.go`, and its removal in `finalize_batch.go` | nothing for the mark: the lone path would have had it |

Little or no help:
`a1be032b1` changed what counts as an empty landing, which already stands in one place.
`6c1d6be77` added a stop before the move, at three points that differ on purpose.

### What speaks against it

- The paths differ in ways that must survive, so the shared steps need a few inputs a reader has to understand.
- Part of the work is done: `bc4765339`, `b02ffb2d6` and `75aa874db` already brought the paths closer.
  The known faults are fixed, so the gain is in the next change.
- An earlier rework of landing decisions, `77ef2fb2f`, was reverted the same day by `f760f6bab`,
  as it added about 6,100 net production lines.
  This proposal adds no package and should not raise the line count; if a step does, stop there.

### Risk and guards

A mistake here can put a wrong commit on the parent or record the wrong one.
These differences are deliberate or unexplained, and a step must keep each one:

- A batch removes the mark when the move is refused; a lone run leaves it, since it then counts for nothing.
- A batch writes every member's ledger entry before it removes the mark.
  A lone run writes its entry in the push step and removes the mark after it.
- A batch marks also when pushes are off; a lone run does not.
- When the records commit cannot be read, a batch logs it and uses the queue entry's; a lone run fails.
- A refused move of a parent that is not dirty is worded differently in the two paths.

Tests that guard it today:
`TestFinalize_OverRealHub`, `TestLeadBatch_GatesTheChainAndActsOnItsVerdict`,
`TestLandPrefix_MovesTheParentOnlyFromItsBaseWhileTheLockIsHeld`, `TestFinalize_LandingRecordAndIndexRow`
and `TestFinalize_LockRecheckAndLanding` in `landingshed`;
`TestFinalizeQueue_RunsLandOverOneHub`, `TestLocalLanding_FlowOverOneHub`
and `TestParentPush_HeldLandingsSettleWithTheirDoneWrites` in `loomcli`.

### Steps

1. Put settle, record and push into `finishLanding`, and call it from `landHeld` and `landPrefix`.
   First add rows to `TestFinalize_LandingRecordAndIndexRow`,
   one for each way the commit and the diff's start are found today.
   Paths: `landingshed/finalize_record.go`, `finalize_queue.go`, `finalize_batch.go`, `finalize_landingrecord_test.go`.
2. Call it from `landGated`, with the case of a merge made on GitHub.
   Paths: `landingshed/finalize_gated.go`, `finalize_record.go`.
3. Put mark, move and refusal into `moveParent`, and call it from `landPrefix` and `moveParentToGated`.
   Paths: `landingshed/finalize_gated.go`, `finalize_batch.go`.

`finalize.go` is at its recorded length limit and `finalize_batch.go` is 27 lines below the general one,
so the shared steps belong in `finalize_record.go` and `finalize_gated.go`.

## Proposal 2: one answer from a gate result

**Built** by `d317f5284`.

**How sure: strong that it is needed, worth trying for the exact shape.**

### The problem

Files: `verifytree/verify.go` (`Result`), read by
`landingshed/verifygate.go`, `finalize_batchgate.go`, `finalize_parentfault.go`,
`loomshed/verifygate.go`, `redfirstrules.go`, and `weaverengine/verify.go`, `strand.go` and `failedstep.go`.

`verifytree.Result` tells why a verify failed through seven separate booleans, an exit code and two budget fields.
Its methods `Unjudged` and `BudgetOnly` gather some of that.
Every reader still combines them to answer the question it has: may a fixer work on this?
The same chain of four or five conditions stands in five places, with small differences,
such as `ExitCode < 0` in one and `ExitCode <= 0` in another.

Example, `856e0c1d1` (2026-12-02), which made "only over a test budget" a kind of failure of its own.
It had to change 14 files outside `gateslot` and `verifytree`, not counting tests and `doc.go`,
since each reader had to learn the new kind.
Two of them belong to Webster, which is removed since, and one is test support.

A gate call can end on its own error before any test ran.
The landing gates again (`6f9bb4e7f`), and Weaver's verify at the end of a plan halts (`d7b5a4c8e`).
Since `f9db3f3c6`, the row gate in `loomshed` and Weaver's batch gate also stop on such a call.

### The change

```text
before                                       after

Result{TimedOut, RunnerCrash,                Result{Cause, ...}
  MemoryPressure, ConfigRefused, ...}          |
  |                                          Result.Verdict()
  +- landingshed: 5 condition chains           = passed | dirty | tests failed | timed out |
  +- loomshed:    its own order                  not started | judged nothing | budget only
  +- weaverengine: its own order               |
                                             each reader: one switch over the verdict
```

- One `Cause` value replaces the seven booleans, so two causes can no longer be set at once.
- One `Verdict` method holds the order in which the facts are weighed.
- Each reader keeps its own reaction and its own wording.
- Comments that list every cause name the verdict instead.

The cleanup study of December 2026 names the first point as an open further step
(`docs/research/cleanup/code-cuts-2026-12/cuts-gate.md`, finding 8).
It waited for a landing change that is now in (`b02ffb2d6`).

### Evidence

"Comments only" counts files in `landingshed`, `loomshed` and `weaverengine`, without `doc.go`,
where the commit did nothing but extend a list of causes in a comment.

| Commit | Files of readers it had to touch | Needed with the proposal |
| --- | --- | --- |
| `856e0c1d1` budget-only halts | 14, all with code | the verdict, the batch's own reaction, Weaver's rerun and the wording: about half |
| `de87d0865` config refused | `landingshed/verifygate.go`, and 5 with comments only | the cause and its halt kind |
| `2f8928ff5` prebuilt binary lost | `landingshed/verifygate.go` and `handback.go` for this cause, and 4 with comments only | the cause, its halt kind and the new rerun |
| `2952f3fa8` farm faults | `landingshed/verifygate.go`, `finalize_batchgate.go`, and 3 with comments only | the cause, its halt kind and the landing's wait |
| `b2a225a6f` missing program | `landingshed/verifygate.go`, `handback.go`, and 2 with comments only | the cause and its halt kind |
| `a5749f134` cost baselines | 6 with comments only, for the wording of a budget halt | none of the 6 |
| `ee8554667` test counts | 7 with comments only, for the same wording | none of the 7 |

### What speaks against it

- Since `856e0c1d1`, a new cause costs readers little code: a halt kind and some comments.
  Shorter comments alone would remove much of the cost in the last six rows.
- The full gain comes only with another new kind of failure, as in the first row.
- Many tests build a `Result` by hand and set these booleans, so the first step edits many test lines.

### Risk and guards

A failure judged wrongly either sends a fixer after a fault of the machine,
or halts a run that a fixer could have mended.

- A result can hold both a cause and budget findings.
  Most readers let the cause win; `loomshed` tests only for the budget before it merges the parent.
  Write that down as a test row before changing it.
- A shell that could not start never carries a cause, by `runAndRecord`, so the order of those two does not matter.

Tests that guard it today:
`TestVerify_ReadsTheRunnerCrashAndTimeoutLines` in `verifytree`;
`TestGateHaltKind`, `TestJudgeBatchGate_VerdictPerResult`, `TestVerifyGate_PassesOnlyATreeTheVerifyPassed`,
`TestFinalize_GateAndFixer` and `TestPRReview_Wait` in `landingshed`;
`TestVerifyGate_TerminalOnlyWhenNoTestJudgedTheCode` and `TestVerifyFailureFindings` in `loomshed`;
`TestRunVerify_OverARealHub` in `weaverengine`.

### Steps

1. Replace the seven booleans by `Cause`, with no change in any reader's logic.
   Paths: `verifytree/verify.go`, the readers listed above, `landingshed/finalize_outage.go`, `fixerrun.go`,
   `loomshed/redfirstgate.go`, and the tests that set the booleans.
2. Add `Verdict` in a file of its own, with a table test, and use it in `landingshed`.
   Paths: `verifytree/`, `landingshed/verifygate.go`, `finalize_batchgate.go`, `finalize_parentfault.go`.
3. Use it in `loomshed` and `weaverengine`.
   Paths: `loomshed/verifygate.go`, `redfirstrules.go`, `weaverengine/verify.go`, `strand.go`, `failedstep.go`.
4. Shorten the comments that list the causes.
   Paths: `landingshed/prreview.go`, `finalize.go`, `verifygate.go`, `handback.go`,
   `loomshed/verifygate.go`, `weaverengine/verify.go`, `strand.go`.

## Proposal 3: named settings for the row verify gate

**How sure: worth trying. The evidence is clear, and the gain per change is small.**

### The problem

Files: `loomshed/verifygate.go` (`NewVerifyGate`), `shedrecipe/entries_gate.go` and `entries_gatefixer.go`.

`NewVerifyGate` takes 14 arguments told apart by position alone; it took 8 before `32eb35a4b` (2026-12-06).
Several switch a behaviour off when they are nil, so a call reads:

```go
loomshed.NewVerifyGate(env.WorktreeRoot, env.AnchorPath, env.VerifyDir, row+" guards gate", command,
	nil, nil, env.VerifyHold, env.GateConfig, nil, nil, loomshed.VerifyBudget{}, nil, false)
```

Example, `78580f595` (2026-12-26), which let the gate wait for a farm.
The guard gate waits for no farm, but its call and four test files had to change to say so.

### The change

```text
before                                       after

NewVerifyGate(a, b, c, d, e, nil, nil,       NewVerifyGate(VerifyGateSettings{
              f, g, nil, nil, {}, nil,         Site: ..., Command: ..., GateConfig: ...,
              false)                         })   // what is left out is off
```

### Evidence

Every one of these commits also changed the four integration test files that call the constructor.

| Commit | Callers in `shedrecipe` it changed | Needed with the proposal |
| --- | --- | --- |
| `32eb35a4b` comment lint per language | `entries_gate.go` | that caller, and the test of the new behaviour |
| `73bfd911b` changed tests left unrun | both | `entries_gate.go`, and its test |
| `35725bebf` merge the parent for a baseline | both | `entries_gate.go`, and its test |
| `78580f595` wait for the farm | both | `entries_gate.go`, and its test |
| `ad0fd93a1` gate config | both | both callers, and its test |
| `f64ffd1a7` anchor path | both | hardly helped: every caller needs the value |

### What speaks against it

A positional argument makes each caller decide.
A field that is left out is off without a word, and `GateConfig` or `VerifyHold` left out would be a fault.
`cmd/lym/verifiedtree_test.go` checks that the gate passes both on, but not that each caller sets them.
Keep those two and the paths as plain arguments if that worries the reviewer.

### Risk and guards

Low: the compiler finds every caller.
`TestVerifyGate_Flow`, `TestVerifyGate_DarnFormRunsTheFailedTestsAloneFirst`,
`TestVerifyGate_NoticesTheParentOnceItsBudgetIsSpent` and the tests of `shedrecipe`'s gate entries guard it.

### Steps

1. Introduce the settings and change every caller.
   Keep the function's name, which `pattern/PATTERN-gate-slot.md` cites.
   Paths: `loomshed/verifygate.go`, its four integration test files and `verifygate_test.go` where needed,
   `shedrecipe/entries_gate.go`, `entries_gatefixer.go`.

`NewRedFirstGate` has the same form with ten arguments.
Leave it until a change needs an eleventh.

## Proposal 4: one way to open and close a write to the decision record

**How sure: a guess. One landed change is clearly helped and two are partly helped.**

### The problem

Files: `loomcli/decision.go` (`decisionVerb`, `decisionReplaceVerb`) and `ruling.go` (`decisionRuleVerb`).

`lym loom decision add`, `replace` and `rule` all check the caller, take the lock, read where the run stands,
write and commit.
Afterwards they may record an event, copy the record to the board and tell the live agents.
Each verb writes this out for itself; `add` and `replace` repeat most of it nearly line for line.
Nothing shows which closing steps a verb leaves out on purpose.

Example, `59fcc9cf1` (2026-12-14).
`rule` had been added without telling the live agents, so "nothing told the next review round or the fixer".

### The change

```text
before                                       after

add      caller > lock > guards > write      openRecord   caller > lock > status > shared guards
         > commit > event > copy > notice      each verb: its own guards and its write
replace  the same, written again             closeRecord  event, board copy, notice:
rule     a shorter copy                                   each verb states yes or no
```

All of it stays in `loomcli`, where `pattern/PATTERN-decision-cores.md` puts reads, locks and effects.

### Evidence

| Commit | What it changed in `loomcli`, without tests and `doc.go` | Needed with the proposal |
| --- | --- | --- |
| `59fcc9cf1` notice for a ruling | `ruling.go` | the missing notice would have been a stated choice from the start |
| `4cbbdb61b` events for settling calls | among others `decision.go`, once in `add` and once in `replace` | one event step for both |
| `a35c0681c` rulings in the record | among others `decision.go`, and `ruling.go` with its own sequence | partly: the new verb would reuse the opening and closing |

Not helped: `aec7a71c2`, `8baf374e7`, `ede59689a` and, barely, `8452222a7`.

### What speaks against it

The checks differ on purpose, and their order and wording are fixed by many tests.
Most changes to these files are about one verb's rule, which the proposal does not touch.

### Risk and guards

A check run in another order gives another refusal.
`TestDecisionVerb_Refusals`, `TestDecisionReplaceVerb_Refusals`, `TestDecisionLock_SerializesRecordWriters`,
`TestDecisionCalls_BoardCopy`, `TestDecisionCalls_RefusedOnceTheScopeCloses` and `TestDecisionRuleVerb` guard it.

### Steps

1. Share the closing steps, each verb stating which it takes.
   Paths: `loomcli/decision.go`, `ruling.go`.
2. Share the opening between `add` and `replace`.
   Path: `loomcli/decision.go`.
   Stop after step 1 if the shared opening needs more than one or two switches.

## What the work needs

- **Order.** The four are independent.
  Do 1 first, then 2.
  Proposals 1 and 2 share `finalize_batch.go` only slightly, but avoid having both in flight.
- **In place first.** Nothing has to be built.
  Read the parallel study of `lym gate test` before starting proposal 2,
  since it may also propose changes to `verifytree`.
- **Runs in flight.** When this was written, no running task had changed a file named here.

## Largest risks, and what shows each early

| Risk | What shows it early |
| --- | --- |
| Two landing paths are merged although a difference was needed | Step 1 of proposal 1 writes today's answers as test rows first; a row that must change means the paths should stay apart |
| A shared step grows switches until it is as hard as the copies | More than two inputs that only one path uses: stop and keep the copies |
| A failure changes kind | The table test of `Verdict` has a row for each cause, alone and with budget findings, taken from today's readers |
| The code grows, as in the reverted `77ef2fb2f` | Net production lines after each step; a clear rise means stop |

## Does it suit a goal project

No.
Runnable checks exist, but they cannot tell whether the goal is met:

- `lym gate test` on the changed packages, and on `loomcli` for the landing flows, shows that tested behaviour holds.
- A search can show the form.
  `landingshed` would call `MoveCodeTo` in one place, and no file outside `verifytree` would read a cause boolean.

Both can pass on code that is harder to read than today's, and proposal 2 has to edit the tests that are its own check.
The steps are few and small, and each wants a reviewer's judgement, so ordinary tasks fit better.

## Likely faults seen on the way

**All fixed** by `f9db3f3c6`:
a gate call that ends before any test going to the writer,
`lym loom circling continue` accepting a round the review then refuses,
and `lym loom decision rule` recording no event and no board copy.

## Looked at and dropped

- **Replacing the many functions in `landingshed.Deps` by the task pair itself:**
  `a834dea69`, `54a7eba4d` and `fe5e34db6` each paid only some ten lines of wiring for a new one,
  and many tests put stand-ins there.
- **One bundle for the gate settings in `landingshed.Deps`:** only `ad0fd93a1` would clearly have been helped.
- **A typed result for each pass of `Finalize` in place of its flags:** no three landed faults were traced to the flags.
- **Merging the verify gates of `loomshed` and `landingshed`:** they rerun and judge differently on purpose.
- **One value per review stage in `loomengine` and `loomcli/wiring.go`:**
  `0a6c84702` was partly helped, and no commit since 2026-11-29 was found that added such a setting.
- **Fewer fields in `shedrecipe.Env`:** grouping them removes no place that a new row must edit.
- **One reader of where a review round stands, in `shedadapters`:** only `4b4e69462` was clearly helped.
- **One round loop for review and fix sessions:**
  two commits repeated an edit, `af5924631` and `0472fd8c7`, and no third was found.
- **Fewer fields in `BouncerConfig`:** the layers between are how a row gets its settings.
- **One answer to "who is calling" for the `loom` commands:**
  only `207f5df1b` was clearly helped, it is fixed, and the wordings differ on purpose.
- **Splitting `wire` in `loomcli/wiring.go`:**
  no landed fault from its order was found, though not every commit was searched.
- **Moving logic out of `loomcli`:** only `cmd/lym` and `internal/hardencli` import it, for three functions.
- **The pusher and the check before a push:** `3da2d33cb`, `77e79210a` and `abefe035a` would have been no smaller.
- **What the cleanup study cut, kept or left to the operator:**
  not proposed again, such as the step loop, the hardener and the checks of `Env`.

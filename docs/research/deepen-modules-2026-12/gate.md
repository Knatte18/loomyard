# What makes `lym gate test` hard to change

```yaml
date: 2026-12-29
commit: 1509aa268
by: deepen-gate
status: acted-on
outcome: >-
  Proposal 1 was built (`one-cause-for-unjudged-gates`);
  the rest were dropped as small or uncertain gain.
```

Area: `internal/gatecli`, `internal/gateslot` and their use of `lymnet/farmcaller`.
The study changed no code.

## Conclusion

Build the first proposal.
Build the second and third when the farm code is next opened for a change of its own.
The last two are smaller and can wait.

**Since the study:** proposal 1 is built, by `d317f5284` (task `one-cause-for-unjudged-gates`),
with the list of reasons in `internal/gateslot/unjudged.go`.
What this report says of how a reason for judging no code is written and read describes the code before that landing.

The gate is easy to call and hard to change.
Other packages use about a dozen functions of `internal/gatecli`, so its outside is not the problem.
The cost lies inside: one decision is written out in many places, and whoever changes it has to find them all.

- **"This run says nothing about the code."**
  A gate can fail because a farm is down, a program is missing or memory ran out.
  Each such reason is spelled out in seven files in four packages, and four reasons were added in the month to 2026-12-28.
  One list of reasons would leave two or three of those files to change.
- **"May this run stay on this machine?"**
  The answer is put together from eight small rules, asked in 35 places.
  On 2026-12-20 a landing stopped finalize gates from falling back to this machine, and on 2026-12-26 another undid it.
  Each edited eight or more places for one decision.
  One table of answers would make most of that one edit.
- **"What must be sent to the farm?"**
  The gate knows in which order to ask, when to restore packages and what makes an old answer out of date.
  The package that reads the lock files should know that instead.
- **The opening of a call** is one function of 300 lines whose steps work only in the order they stand in.
- **"Run it here"** is written out three times.

None of the five changes what a command does, prints or reads from config.
They save reading and missed places more than they save lines.

## Whether it can be built

Yes, all five, as moves inside existing packages.
No new dependency, config key or file format is needed.

This rests on three things that were read in the code at `1509aa268`:

- `internal/gateslot` already owns the text of every "judged no code" line, and every reader already imports it.
- The host rules are functions of four values that are fixed once a call has started, plus the run's language.
- `farmcaller.DependencySource` already holds every value that the other dependency functions take as arguments.

**Not tested:** nothing was compiled, run or tried out.
The line counts for the new code are estimates.
The claims "it would have needed only these files" come from reading the landed diffs, not from redoing those changes.
If a hidden use turns up, the size of a proposal changes, and so may its rank, but not whether it can be built.

## What the work needs

| # | Proposal | Parts changed | Rough size, tests included | Must land first | How sure |
|---|---|---|---|---|---|
| 1 | One value for why a run judged no code | `gateslot`, `gatecli`, `verifytree`, `landingshed`, log lines in `loomshed` | 300 to 400 changed lines, 3 steps | nothing | strong |
| 2 | One answer to where a run may go | the farm files of `gatecli` | 200 to 300 changed lines, 2 steps | nothing, but the farm changes in flight touch nearby files | worth trying |
| 3 | One entry for what the farm must be sent | `farmcaller`, `gatecli` | 300 to 400 changed lines, 3 steps | nothing | worth trying |
| 4 | One planning step | `gatecli` | 200 to 300 changed lines, 2 steps | nothing | worth trying |
| 5 | One "run it here" | `gatecli` | about 100 changed lines, 1 step | proposal 2, since both edit `farmroute.go` | worth trying, small gain |

`farm-restore-packages-path` has landed (commit `2b135dee7`).
`farm-sends-data-directories` has landed (commit `6804d40bb`).
`farm-nuget-losin-followup-045cfb` has landed (commit `73267708a`).

## The proposals

### 1. One value for why a run judged no code

**Built** by `d317f5284`.
The two orders for a log with several reasons are kept, and the reasons a reader leaves out are named as exceptions.

**Files:** `internal/gateslot/{runlog,prebuiltlost,farmfault,missingtoolchain}.go`,
`internal/gatecli/{closing,detachfixer,redfirstdotnet}.go`, `internal/verifytree/verify.go`,
`internal/landingshed/{handback,verifygate}.go`.

**Problem.**
A gate that fails without judging the code closes with a line that says why.
There are six reasons: runner crash, memory pressure, refused config, lost prebuilt binary, farm fault and missing toolchain.
Each has its own pair of functions to write and find the line, and its own boolean in `verifytree.Result`.
Every reader must then list the reasons itself.

`b2a225a6f` added the missing toolchain.
Besides finding the fault, it had to add the reason to:

- `gateslot/missingtoolchain.go`: the line and its finder;
- `gatecli/closing.go`: a list, a case that fills it, a case that prints it, and a test in `stopsCall`;
- `gatecli/detachfixer.go`: one more finder, so that no fixer is sent after it;
- `gatecli/redfirstdotnet.go`: one more finder;
- `verifytree/verify.go`: a field, a term in `Unjudged`, two texts and a row in `logCauses`;
- `landingshed/handback.go` and `landingshed/verifygate.go`: a halt kind and the case that picks it.

A forgotten place gives no compile error.
`2f8928ff5` added the lost binary to `detachfixer.go` and not to the same list in `redfirstdotnet.go`, where it is still missing.
No case was found where that omission does harm, but nothing in the code says whether it was meant.

**Change.**

```text
before                                      after
gateslot   6 x (XLine + FindX)              gateslot   type Unjudged {Cause, Runs}
gatecli    unjudgedRuns: 5 lists                       one row per cause:
           detachfixer: 5 finders                        line, detail, what stopped it, advice
           redfirstdotnet: 5 finders                   Line(), FindUnjudged(log)
verifytree 6 booleans, 2 switches,          gatecli    one list of Unjudged, one finder
           1 table                          verifytree Result.Unjudged holds the cause
landing    6 halt kinds, 1 switch           landing    6 halt kinds, 1 map from cause
```

A timeout stays apart, as it does today: it is a failure of its own kind and is not among the unjudged results.
`landingshed` keeps its halt kinds and its rule for which of them pass on a second try, since those are its own decisions.

If the shared piece were removed, the list of reasons would come back at each of the four readers.
That is the state today, so the piece earns its place.

**Evidence.**

| Commit | Files that had to name the new reason | With the proposal |
|---|---|---|
| `2f8928ff5` lost prebuilt binary | `gateslot/prebuiltlost.go`, `gatecli/closing.go`, `gatecli/detachfixer.go`, `verifytree/verify.go`, `landingshed/handback.go`, `landingshed/verifygate.go` | the row, `handback.go`, and `verifygate.go` for its extra rerun |
| `2952f3fa8` farm fault | `gateslot/farmfault.go`, `gatecli/closing.go`, `gatecli/detachfixer.go`, `gatecli/redfirstdotnet.go`, `verifytree/verify.go`, `landingshed/verifygate.go`, `landingshed/finalize_batchgate.go` | the row, the halt map, and `finalize_batchgate.go`, which acts on this reason alone |
| `b2a225a6f` missing toolchain | the seven files above | the row and `handback.go` |

Each commit also changed the code that detects its fault, and would still have to.
`3f83bb888` (memory pressure) paid the most, with changes in nine packages.
It also introduced `Unjudged()`, which is why `weaverengine` and most of `loomshed` no longer list the reasons.
This proposal finishes that step.

The cut study of 2026-12 named the same change as the "Further step" of its cut 8 and left it to wait for a landing change.
That change appears to have landed as `b02ffb2d6`; its title was not matched word for word.

**Against it.**
`690f0af86` already put the reading in `verify.go` into one table, so part of the gain is taken.
`gateslot` is imported by 120 packages, directly or not, so each edit there selects more tests than an edit in `verifytree`.

**Risk:** low.

- Two orders exist for a log that holds several reasons: `closingLine` in `closing.go` and `logCauses` in `verify.go`.
  They differ, and both must be kept.
  They serve different cases: one call prints one such line, and only a command of several calls can log two.
- `detachfixer.go` leaves out the refused config, and `redfirstdotnet.go` leaves out that and the lost binary.
  The first steps should keep both as they are, by naming the exception, and the operator can drop the exceptions later.
- The strings of `HaltKind`, and `runner_crash` and `memory_pressure` in the run record, are stored on disk and must stay.

**Tests that guard it:** `TestWatchdogLine` (`gateslot`), `TestCallFailures_NameTheFailedRunsAndKeepTheFirstFailuresCode`
and `TestHaltedAndStoppedCalls_ExitAndSayWhatDidNotRun`, `TestRunWithFixer`,
`TestJudgeDotnetRedFirst_ReadsTheRunsExitCodeFailureReportAndCompileErrors` (`gatecli`),
`TestVerify_ReadsTheRunnerCrashAndTimeoutLines` (`verifytree`), `TestGateHaltKind` (`landingshed`).

**Steps:**

1. Add the type, its rows and `FindUnjudged` in a new `internal/gateslot/unjudged.go`, and let the existing functions use the rows.
   Paths: `internal/gateslot`.
2. Let `gatecli` hold and find one value.
   Paths: `internal/gatecli/{closing,run,build,detachfixer,redfirstdotnet}.go` and their tests.
3. Replace the six booleans of `verifytree.Result` by the value, move the readers over, and delete the old pairs of functions.
   Paths: `internal/verifytree`, `internal/landingshed`, `internal/loomshed`, `internal/gateslot`,
   and the tests that build a `Result` or a line, some of them in `internal/weaverengine`.

### 2. One answer to where a run may go

**Files:** `internal/gatecli/{farmroute,farmchoice,farmfallback,farmfault,farmbeside,farmpeer,closing}.go`.

**Problem.**
Whether a run may use this machine depends on the gate key, `--host`, `beam.gate_host` and the languages this machine keeps off.
Eight functions each answer a part of it:
`farmPinned`, `noLocalCandidate`, `farmFirst`, `finalizePrefersFarm`, `asksForFarm`, `upkeepOnFarm`, `keepOffsOf` and `localRerunBar`.
They are called in 35 places in six files, some of those by each other, and often joined by `&&` and `||`.
To change one rule, one must know which joins depend on it.

`6f9bb4e7f` decided that a finalize gate never falls back to this machine.
It changed `farmFirst`, `farmPinned`, `asksForFarm`, `localRerunBar` and `failPlacement`,
and conditions in `placeRun`, `runFarm` and `rerunOnFarm`.
Six days later `9c90aafd9` reversed the decision and went through nearly the same list again.

**Change.**

```text
before                                       after
gate, --host, gate_host, keptOff             gate, --host, gate_host, keptOff
   |      |       |        |                          |
8 functions, joined at 35 places             hostRule(run) -> {
   |                                             MayRunHere, WhyNotHere
placeRun, placeTier, handOver, runFarm,          PrefersFarm, TriesPeersFirst
rerunOnPeer, rerunOnFarm, failPlacement,         SharesWait, SaysWhyItStays
awaitPeers, needsPeer ...                    }
                                                      |
                                             the same functions read named fields
```

One `switch` fills the answer, with one case per kind of call: local, auto, farm-first, farm, upkeep, finalize, kept-off language.
`placeRun` and `rerunOnPeer` stay two functions, since the cut study left them apart on purpose.
The answer stays in `gatecli` and is no fact struct for `farmcore`, which that study removed.
The removed `RunBar` had one caller; this rule has many readers.

Without the shared answer, the joins come back at every reader, so the piece earns its place.

**Evidence.**

| Commit | What it had to change | With the proposal |
|---|---|---|
| `6f9bb4e7f` finalize never runs here | eight functions in `farmchoice.go` and `farmroute.go` | the finalize case and one message |
| `9c90aafd9` finalize may run here again | the same rules, `handOver`, and new `farmfallback.go` | the finalize case; the new shared wait and the rerun here remain real work |
| `f1b57e31a` keep a language off this machine | added `noLocalCandidate` and `farmPinned`, and separate `keptOff` tests in `placeRun`, `runFarm` and `rerunOnFarm` | the kept-off case, beside its large real work on several peers |
| `ca3938339` upkeep prefers the farm | `farmBar`, `gateHost` and `runFarm` in `farmroute.go` | the same file, fewer places |

**Against it.**

- `2ac5ac4ff`, `120dc8ecb` and `81f3798b9` changed waits, handovers and restores.
  The proposal would have saved them little or nothing.
- The rules look alike and differ in small ways.
  An upkeep call is sent to the farm but is not "pinned", so it still runs here when no farm is up.
  A table that merges two such cases would change behaviour.

**Risk:** medium.
A wrong answer sends a run to the wrong machine, or halts a landing while the farm is down.

**Tests that guard it:** `TestFarmBar`, `TestPlacement`, `TestAwaitPeers`, `TestGateHost_AnUpkeepCallWithNoHostGoesToTheFarm`
and `TestAConnectedFarmThatTakesNoRun` at tier0, and `TestFallbacksOverAScriptedFarm` over a scripted farm.
No single test lists every kind of call against every answer.

**Steps:**

1. Add `hostRule` and a table test with one row per kind of call, holding today's answers.
   Let the eight functions read from it, so no caller changes.
   Paths: a new `internal/gatecli/hostrule.go` and its test, `farmchoice.go`, `farmroute.go`, `farmfallback.go`, `farmpeer.go`.
2. Move the callers to the named fields and delete the functions.
   Paths: the same, with `farmfault.go`, `farmbeside.go` and `closing.go`.

### 3. One entry for what the farm must be sent

**Files:** `lymnet/farmcaller/{dependencies,language,nugetrestore}.go` and the lock file readers,
`internal/gatecli/{farmlanguage,farmtree,farmroute}.go`.

**Problem.**
To learn which packages a farm run needs, `gatecli` must:

1. call `LocalCause`, and remember the answer itself;
2. call `WorktreeDependencies` with the same five arguments;
3. on an `*UnrestoredError`, build a `DependencySource`, call `RestoreProjects`, and tell `ErrRestoreElsewhere` apart;
4. call `WorktreeDependencies` again;
5. later build another `DependencySource` and call `Archive`.

The remembered answer shows the leak best.
`68de38368` made `farmcaller` read the words of a command, not only its directory.
`gatecli` therefore had to change the key it remembers the answer under, or it would have reused a wrong answer.

**Change.**

```text
before                                       after
gatecli                                      gatecli
  LocalCause(5 arguments) + own memory         deps := farmcaller.NewDependencies(source)
  WorktreeDependencies(5 arguments)            deps.Cause()
  UnrestoredError -> RestoreProjects           deps.Named(ctx)     restores when it must
  WorktreeDependencies again                   deps.Archive(ctx, missing)
  DependencySource.Archive                   farmcaller
                                               order, restore, second read and memory
```

`DependencySource` already has the fields for all of it.
`gatecli` still decides which commands count, which languages join, and what to print, through one callback before a restore.
Without this piece the five steps come back at the caller, as today.

**Evidence.**

| Commit | What it had to change in `gatecli` | With the proposal |
|---|---|---|
| `81f3798b9` restore .NET projects first | the restore, the second read, the error cases and a field on the call, in `farmchoice.go` and `run.go` | the printed line and the refusal text |
| `cd773dcbb` name packages by a run's commands | a new argument at each call in `farmlanguage.go`, beside the new `farmCommands` | `farmCommands`, set in one place |
| `b2308dc95` lock file of the tier's folder | the argument again, a new memory in `farmlanguage.go`, a new field in `farmattempt.go` and `farmroute.go` | the choice of commands |
| `68de38368` read uv's command words | the memory's key in `farmlanguage.go` | nothing for this part |

`cd773dcbb` and `b2308dc95` each also changed the signature of a function in every dependency reader of `farmcaller`.
Handing those readers the source, as `Archive` already does, avoids that too.

**Against it.**
There is one caller, so the gain is a shorter list of things to know, not less repetition.
`1509aa268`, a late landing, changed production code in `farmcaller` alone, so much of that package is already well hidden.

**Risk:** medium.
A restore must still run at most once per call and language, and a cancelled call must not count as a failed restore.

**Tests that guard it:** `TestWorktreeDependencies` (`farmcaller`), `TestFarmDependencies` (`gatecli`),
and `TestFarmRunOfADotnetFixtureGetsOnlyThePackagesItLacks` with a real restore.

**Steps:**

1. Let the lock file readers take the source in place of three arguments.
   Paths: `lymnet/farmcaller`.
2. Add the value with `Cause`, `Named` and `Archive`, holding the restore and the memory, with the tests of both.
   Paths: `lymnet/farmcaller`.
3. Move `gatecli` over, and stop exporting what nothing outside uses.
   Paths: `internal/gatecli/{farmlanguage,farmtree,farmroute,farmchoice}.go`, `lymnet/farmcaller`.

### 4. One planning step

**Files:** `internal/gatecli/{run,scope,tiers,nocode,targetlanguage}.go`.

**Problem.**
`runTest` in `run.go` is 300 lines.
About 60 of them turn the request into a list of runs through eleven calls that must stand in this order:
dot-slash targets, touched tiers, only-tests, nested modules, scope, other languages, no code, no packages, guard scan, plan, rerooted targets.
Comments explain some of the order, such as why nested modules come before the scope.
The time limit check is repeated after four of the calls.

`7d9b7742d` had to skip `./...` where it matches no package.
It wrapped `withoutCode` in a new `withoutPackages`, added a time limit check in `runTest`,
a field to `scope` and a reader of that field in `planTierRuns`.

**Change.**

```text
before                                       after
runTest                                      runTest
  load, refuse                                 load, refuse
  11 ordered steps, 4 limit checks             plan, refusal := planCall(ctx, facts, request)
  place, run, close                            place, run, close
```

A second step gathers the three fields that say why a tier is left out, `noCodeTiers`, `otherLanguageTiers` and `packagelessDirs`,
into one per-tier value that `planTierRuns` reads once.

**Evidence.**
`04f1541fb`, `7d9b7742d`, `8645634b0`, `b2a225a6f` and `0f6e709bd` each added one step to this order, and each edited `run.go` for it.

| Commit | Files for the new step | With the proposal |
|---|---|---|
| `04f1541fb` no code yet | `nocode.go`, `run.go`, `scope.go`, `tiers.go` | `nocode.go`, the planning file |
| `7d9b7742d` no package | `nocode.go`, `run.go`, `scope.go`, `tiers.go` | `nocode.go`, the planning file, `tiers.go` |
| `b2a225a6f` other languages | `targetlanguage.go`, `run.go`, `scope.go`, `tiers.go` | `targetlanguage.go`, the planning file |

Tests gain as well.
`TestPlanTierRuns` builds its scope by hand and skips every step before it,
so the full order is tested only through the whole command, as in `TestGateTest_ScopeFlows`.
A `planCall` can be tested without running a tier.

`run.go` stands at 995 lines of the 1000 that `PATTERN-file-length` allows, so the next change there has to move something anyway.

**Against it.**
The order does not go away; it moves to a place of its own.
A change to one step still means reading its neighbours, so this saves less than the first three.

**Risk:** low for the move, medium for the second step.
The refusals and the lines on stderr must keep their order, and a refused call must still print its refusal alone.

**Tests that guard it:** `TestPlanTierRuns`, `TestComputeScope_JudgesAChangePerLanguageInAHubOfEveryRow`,
`TestGateTest_ScopeFlows`, `TestGateLoadRefusal_NamesTheStepAndTheWayForward`.

**Steps:**

1. Move the ordered steps into `planCall` in a new file.
   Paths: `internal/gatecli/run.go`, a new `internal/gatecli/plancall.go`.
2. Join the three "left out" fields into one.
   Paths: `internal/gatecli/{scope,nocode,targetlanguage,tiers}.go` and their tests.

### 5. One "run it here"

**Files:** `internal/gatecli/{run,farmroute,budget}.go`.

**Problem.**
Running a tier on this machine means: take slots, report the phase, build once, list untracked files, run, check.
`runGreenAware`, `rerunAfterFarm` and `rerunOnLocalSlots` each write this out, the last with help from `rerunInSlots`.
In `5dfac8240` the listing of untracked files gained a warning, and the same line changed in `run.go`, `farmroute.go` and `budget.go`.

**Change.**

```text
before                                       after
runGreenAware      slots build list run      runGreenAware      \
rerunAfterFarm     slots build list run      rerunAfterFarm      > runHere(run, held) -> result
rerunOnLocalSlots  slots build list run      rerunOnLocalSlots  /
```

Each caller keeps what differs: the retry, the farm's skipped tests and the wording of a refusal.

**Evidence.**

| Commit | Copies edited | With the proposal |
|---|---|---|
| `a127d1b64` build before a farm tier | `runGreenAware`, `rerunAfterFarm` | one |
| `5dfac8240` warn on a failed listing | `runGreenAware`, `rerunAfterFarm`, `rerunInSlots` | one |
| `0d5342253` a build step per tier | `rerunAfterFarm`, `rerunOnLocalSlots`, each with the same new condition | one |

**Against it.**
The copies are 15 to 30 lines each, and other landings that touched these functions changed only one of them.
This differs from merging `gaterun.RunAttempt` with the tier run, which the cut study left apart.

**Risk:** low.
The untracked files must still be listed only once the slots are held.

**Tests that guard it:** `TestFallbacksOverAScriptedFarm`, and the budget and build cases in `internal/gatecli`.

**Step:** add `runHere` and move the three callers.
Paths: `internal/gatecli/{run,farmroute,budget}.go`.

## Largest risks, and what shows each early

- **A run ends up on the wrong machine (proposal 2).**
  Write the table test of today's answers first, and run it against the old functions before any caller moves.
- **A landing halts, or sends a fixer, for the wrong reason (proposal 1).**
  `TestGateHaltKind` and `TestRunWithFixer` fail at once.
  Keep one test that feeds every reason's line to every reader.
- **A dependency is missing on the farm (proposal 3).**
  `TestFarmRunOfADotnetFixtureGetsOnlyThePackagesItLacks` shows it for .NET.
  For the other languages only the tests of the lock file readers do.
- **Conflicts with landings in progress.**
  These are the most changed files in the hub.
  Each step is kept small enough to land alone, and nothing is lost by stopping after any of them.

## Whether it suits a goal project

Partly.
Proposals 1 and 3 suit one, because a finished state can be checked by running something:

- the tests named under each proposal pass, with no expected value changed in them;
- a search finds no `FindRunnerCrash`, `FindMemoryPressureStop`, `FindPrebuiltLost`, `FindFarmFault` or `FindMissingToolchain`
  outside `internal/gateslot`;
- a search finds no `WorktreeDependencies`, `LocalCause` or `RestoreProjects` in `internal/gatecli`.

`FindPrebuiltLostNotice` is another line, about one run, and stays.

Proposal 2 suits one only once its table test of today's answers exists and has been read by a person.
Proposals 4 and 5 have the tests as a check that nothing broke, but no check that says the result is easier to change.
That is a matter of judgement for all five.

## Looked at and dropped

- **Farm facts in the command package** (`FarmToken`, `FarmPaired`, `FarmMachines`, `FarmBarLine`):
  each is one call with nothing to know, so moving them changes an import and no caller's work.
- **`RunAgentCallJudge` and `OneTestCall` in the command package:** the same, and they need the command's own flag parsing.
- **Splitting `gateslot` by subject:** it mixes slots, config, records and log lines, but a split only renames imports.
- **All farm state in a type of its own:** the farm code reads the request, config and context of the call almost everywhere,
  so the type would carry the whole call with it.
- **One builder for the call request:** `cli.go`, `rungate.go` and `redfirst.go` repeat the default values.
  Only two landed changes were found that set a new field in more than one of them, and three were needed.
  They are `73232202b` and `c4a339413`.
  The second set `hostLoad` in the first two files and not in `redfirst.go`,
  so a budget re-run there would treat the machine as idle; whether red-first reaches one was not checked.
- **One start for local and farm attempts:** `b2a225a6f` had to add the quiet watch to both,
  but the two read their output from different sources and would need hooks.
- **The fields of `tierResult` and `runEnd`:** many landings add one, but each is a new fact, and only the "judged no code" ones repeat.
- **Rules repeated in `doc.go`, help and `template.yaml`:** they change together often, but they are text for different readers.
- **Config views per language** (`LanguageOf`, `ViewOf`, `ExtrasView`): `PATTERN-language-table` sets when to use each, and tests hold it.
- **`placeRun` with `rerunOnPeer`, `gaterun.RunAttempt` with the tier run, and the types `gatecore` mirrors:**
  the cut study left them on purpose.
- **Detached runs, counters, baselines and the green record:** only their outlines, or parts of them, were read.
  No case for a proposal showed there, but this study cannot say that none exists.

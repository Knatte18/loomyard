# Code cuts: the gate

```yaml
date: 2026-12-27
commit: 30636220d
by: cuts-gate, darn writer on claude-opus-5-6
status: open
outcome: >-
  open; the gate and `impactset` share one `//go:embed` reader, which reads a quoted pattern that holds a space,
  and a cold fixer's stray edit is named before the gate runs again (`verified-tree-skips-gate-config`);
  cut 4, one builder for reed and runner access over a worktree, is made (`cuts-launch-wiring`);
  cuts 3, 5 and 8, one reading each of the test counters, the failure report and the verify log, are made,
  and so is cut 10 but for the peer record and the start of the watcher (`cuts-gate-reports`);
  cuts 1, 2, 6, 7 and 9 are made too: the farm decisions with one caller, the scan for the `//lym:` markers,
  the JSONC stripper, the card-and-diff flow and the shared parts of the red-first runners (`cuts-gate-scopes`);
  of the operator's choices, the farm machine records are gone, with the farm files of earlier builds
  but for the retired fetch directory,
  and the read of an earlier `machine.json` that tells whose throttle a record with no key is
  (`cuts-farm-machine-records`);
  under "Faults seen", the fault of a quote in an f-string's format is fixed (`python-fstring-quote-fill`),
  the two `testtiming` faults are fixed (`testtiming-retired-tags`),
  the fault of a cancelled start through `proc.StartTied` is fixed (`tied-start-cancel-kills-caller`),
  and the other findings stand as written.
```

What can go from the gate's packages with the same behaviour left.
The area is `gatecli`, `gateslot`, `gaterun`, `gatecore`, `gatefixer`, `verifyrun`, `verifytree`, `testcost`, `testcover`,
`testreach`, `impactset`, the five `*impact` packages, `buildcache` and `gocmdenv`, all under `internal/`,
and `cmd/testtiming`.
It holds about 37,700 lines of production code and 40,800 of test code, counted without blank lines and comments.

**The area holds little that can go: under three percent of its production code.**
Ten cuts keep behaviour and save about 1,000 production lines and 200 test lines together.
The largest folds a layer of farm decisions back into its one caller.
A few more, for the operator, save up to about 1,000 production lines;
over half of that is one measuring mode of `cmd/testtiming`.

## Method

Six readers split the area and read its production source, one part each.
Each finding here was then checked again in the code by the author of this report.
A linter for unused code, parameters and results ran over the packages and found no unused code.

Line figures leave out blank lines and comments.
"Counted" means the lines of the named code were counted; "estimated" means the net effect was judged from reading.
No cut was tried, built or tested.

## Summary

Every saving in this table is an estimate.

| # | Cut | Production | Test | Risk |
| --- | --- | --- | --- | --- |
| 1 | Fold the farm decisions with one caller back into it | 220 | 170 | low |
| 2 | One scanner for the four `//lym:` test markers | 150 | 0 | low |
| 3 | Gate test counters return one result | 100 | 0 | medium |
| 4 | One builder for reed and runner access over a worktree | 90 | 0 | low |
| 5 | One parser for the gate's failure report | 85 | 0 | medium |
| 6 | One JSONC stripper | 60 | 0 | low |
| 7 | One card-and-diff flow for the scopers | 60 | 0 | low to medium |
| 8 | One read of the verify log for its verdict | 55 | 0 | low |
| 9 | Shared parts of the three red-first runners | 50 | 0 | low |
| 10 | Small copies that can drift apart | 140 | 35 | low |

## Cuts that keep behaviour

### 1. Fold the farm decisions with one caller back into it

- **Where:** three files of `lymnet/farmcore`, each deciding something for one function in `internal/gatecli`:
  - `placement.go`, `RunBar`, for `farmBar` in `farmroute.go`;
  - `attempt.go`, `AttemptEndOf`, for `runFarmAttempt` in `farmattempt.go`;
  - `listener.go`, for four callers: `MayStartListener` in `run.go`,
    and `ListenRefusal`, `ListenerDrain` and `ReplaceListener` in `farm.go`.
- **Replacement:** one `switch` in each caller.
  Today the caller fills a struct of facts, gets an enum back and switches over that enum to choose a text.
  `farmBar` alone names each of its bars three times: as a fact, as a constant and as a case.
  The `Replace` enum stays, moved to `gatecli`, since `farm.go` acts on it in two places.
- **How known:** a search for every exported name of the three files over `internal`, `cmd`, `lymnet` and `tools`.
  Only `farmroute.go`, `farmattempt.go`, `farm.go` and `run.go` use them outside tests.
  `peers.go` and `route.go` stay: `peercli`, `gateslot` and `farmserve` also use the package, and its routing is real logic.
- **Keep:** the order of the cases, since the first match names the cause;
  in `AttemptEndOf` the cases of a finished run come before deadline, cancel and failure.
- **Saved:** 241 production and 246 test lines counted in the three files and their tests.
  About 220 and 170 net, since a few rows move to the tests of `gatecli`.
- **Risk:** low, but it undoes part of `84d4f84c1`, which moved these rules out so that their tests need no git.
  That reason is gone for the largest: `TestFarmBar` in `gatecli` is itself a `tier0` test and repeats most rows of `TestRunBar`.
  Before the listener rules move, check that their rows also run at `tier0` there.
  `TestFarmBar`, `TestRunFarmAttemptJudgesOnTheCallersSide`, `TestListener` and `TestFarmListenerLifeCycle` show a break.
  The `farmcore` line in `docs/overview.md` changes with it.

### 2. One scanner for the four `//lym:` test markers

- **Where:** `internal/impactset`: `FindGuardTests` with `guardNamesInFile`, `FindWatchedTests` with `watchedTestsInFile`,
  `FindOnlyTests` with `onlyTestsInFile`, and `FindSeamTests` with `seamTestsInFile`.
  Each pair walks the same directories, parses the same test files
  and ties a marker comment to the function under it.
  `isWatchLine`, `isOnlyLine` and `isSeamLine` are the same function but for the marker.
- **Replacement:** one directory walk, and one function that finds a marker and its test and calls back for the arguments.
  The four exported functions stay, so no caller changes.
- **How known:** the four files read side by side; about 315 lines counted.
- **Differences to keep:**
  - the guard marker must be the whole comment, while the others take arguments after a space or a tab;
  - only guards check for a wrong tier, after the check for a misplaced marker;
  - a malformed marker is reported before a misplaced one, and the wording differs per marker;
  - `FindOnlyTests` leaves out a directory with no marked test, where the others keep an empty entry.
- **Saved:** about 150 production lines, estimated.
- **Risk:** low. The tests for guards, watches and only-markers, and the guard scan's integration test, cover the messages.

### 3. Gate test counters return one result

- **Where:** `internal/gatecli/counters.go` and `junitcounter.go`.
  The `counter` interface has a getter for each part of the result.
  `finishTierRun` in `tierrun.go` reads nearly all of them once, after the run.
  `vstestCounter` and `junitCounter` return nothing from most of them.
  `goJSONCounter` keeps thirteen maps, nine of them by package, which it makes and clears in step with each other.
- **Replacement:** one `result()` that returns a struct, whose zero fields say "not reported",
  and one state struct per package and one per test in place of the maps.
  `Counts` and `RunMessages` stay methods, since they are also read apart from the rest.
- **How known:** a search for each getter over `internal/gatecli`, and a read of the three counters.
- **Differences to keep:**
  - launch times start anew with each `start` event, while counts, times and package lines carry over between commands;
  - a package with no test files also counts as one that ran no binary;
  - `PackageTimes` is nil when no package event came;
  - a test with output but no `run` event is not unfinished.
- **Saved:** about 100 production lines, estimated, half from the interface and half from the maps.
- **Risk:** medium: these counts judge every gate run.
  `TestCounters` and `TestBudgetJudgment` cover them, and both need edits.

### 4. One builder for reed and runner access over a worktree

- **Where:** six functions load the shuttle and reed configs, read the reed geometry and call `shuttleengines.Access`:
  `newStrandRig` in `gatecli/cardfixer.go`, `pairShuttleRunner` in `loomcli/looparm.go`, `primeAccess` in `battencli/cancelcmd.go`,
  `resetDepsFor` in `weavercli/wiring.go`, `wireHub` in `burlercli/wiring.go` and the pre-run of `shuttlecli/cli.go`.
  Four of the paths then also read the pause geometry and set it on the runner.
- **Replacement:** one function that takes the location and returns the access and the two configs,
  and a second that adds the pause.
- **How known:** a search for `shuttleengines.Access(` outside tests gives these six and no other.
- **Differences to keep:**
  - `pairShuttleRunner` and `resetDepsFor` pass no `Worktree`, and the other four do;
  - only some callers set a pause, a notifier or a reply probe;
  - `pairShuttleRunner` and `primeAccess` load the reed config first, so with both configs broken another error shows first.
- **Saved:** about 90 production lines, estimated, most of them outside the gate's packages.
- **Risk:** low. The wiring tests of each command package cover it.

### 5. One parser for the gate's failure report

- **Where:** `internal/gateslot/failurereport.go`.
  `failedTargets`, `NamedFailedTests`, `ReportedFailures`, `TierRunFailures`, `TierFailureNames`
  and `PackagesFailedOutsideTests` each walk the same text by line, 208 lines counted.
- **Replacement:** one parse into runs, each with its header, tier and failures, and a flag for a report that was cut.
  The exported functions become filters over it.
- **How known:** the six read side by side.
  Their callers are in `loomshed`, `landingshed`, `runplan` and the red-first files of `gatecli`.
- **Differences to keep:**
  - `failedTargets` refuses a report with a run that is no tier's, or a line it does not know, and passes over budget lines;
  - `NamedFailedTests` takes any run and stops at the cut;
  - `ReportedFailures` takes tier runs only and says it is incomplete after a cut or an empty tier run;
  - `TierRunFailures` lists an empty run by its header;
  - `TierFailureNames` and `PackagesFailedOutsideTests` leave out repeats.
- **Saved:** about 85 production lines, estimated.
- **Risk:** medium, since these differences decide what a verify runs again.
  Write them down as rows over one shared report before the change.
  The report tests in `gateslot`, `runplan/verifyparse_test.go` and the verify gate tests in `landingshed` cover it today.

### 6. One JSONC stripper

- **Where:** `dropComments`, `dropTrailingCommas` and `stringEnd` in `typescriptimpact/tsconfig.go`, 60 lines counted,
  and `stripJSONC` and `trailingComma` in `vscode/workspace.go`, 61.
- **Replacement:** one small package with no imports from this repository.
- **How known:** a search for both functions' callers, and a look through `go.mod`: no dependency reads JSONC.
- **Differences:** the TypeScript copy puts a space where a block comment stood and the other puts nothing,
  so `1/* */2` reads as `12` in the second.
  The space is right, and no valid file reads otherwise with it.
- **Saved:** about 60 production lines, estimated.
- **Risk:** low. The tests of both packages cover comments and trailing commas.

### 7. One card-and-diff flow for the scopers

- **Where:** in `gatecli`, `deriveDotnetScope` with `dotnetScope`, `deriveRustScope`,
  and `deriveImportScope` with `importScope` and `importDiffShare`, about 80 lines.
  Each joins the share of a call's cards with the share of its diff.
  `DeriveDiff` in `dotnetimpact`, `importimpact` and `rustimpact` also opens with the same steps:
  the empty base, the ancestor base, the changed paths and the fallback.
- **Replacement:** `scopeKind` gets a function for the card share beside the one it has for the diff share, and one flow joins them.
  The opening of `DeriveDiff` becomes one function in `impactset`.
- **How known:** the scope files and the three `DeriveDiff` functions read side by side.
- **Differences to keep:** the noun in the card error; Rust takes the whole path rules where the others take the skips;
  .NET needs the resolved base and takes no language row.
  `deriveTargetSet` in `impactset` looks alike but is not a copy.
- **Saved:** about 60 production lines, estimated.
- **Risk:** low to medium: a wrong share leaves tests out.
  `scopes_integration_test.go`, `scopekind_test.go` and the derive tests of each package cover it.

### 8. One read of the verify log for its verdict

- **Where:** `internal/verifytree/verify.go`: `tierTimeoutDetail`, `runnerCrashDetail`, `memoryPressureDetail`,
  `configRefusalDetail`, `prebuiltLostDetail`, `farmFaultDetail` and `budgetLine`, 84 lines counted,
  and the chain of conditions in `runAndRecord` that calls them.
  Five are the same eleven lines, and each reads the same log file again.
- **Replacement:** one read, then a table of cause, finder and text in today's order:
  timeout, runner crash, memory pressure, config refusal, lost prebuilt binary, farm fault.
- **How known:** a search for the seven names; only `runAndRecord` calls them.
- **Keep:** an unreadable log sets nothing, a run that timed out sets no other cause, and the detail stays empty with no match.
- **Further step:** the causes exclude each other, but `Result` holds each as a boolean of its own.
  One cause value would make the wrong combinations impossible in `UnjudgedStop`, `UnjudgedAdvice`
  and the readers in `loomshed` and `landingshed`.
  The change titled "A single landing can put a tree on the parent that no gate ran on" is rewriting files in `landingshed`,
  so this step waits for it.
- **Saved:** about 55 production lines, estimated.
- **Risk:** low. `verify_crash_integration_test.go` covers the causes.

### 9. Shared parts of the three red-first runners

- **Where:** `redFirstCall` in `gatecli/redfirst.go`, `dotnetRedFirstCall` in `redfirstdotnet.go`
  and `checkoutRedFirstCall` in `redfirstcheckout.go`.
  Each copies the fields of `redFirstDiff` one by one and makes the same step for a missing stderr.
  Two of them also repeat the temporary directory with the exported base,
  and the loop that keeps files of the worktree in it, `keepHeadProjectFiles` and `keepHeadTestSide`.
- **Replacement:** each call holds the `redFirstDiff` it came from, and the two checkouts share one function each for the rest.
- **How known:** the three files read side by side.
- **Saved:** about 50 production lines, estimated.
- **Risk:** low. The red-first tests build these structs by hand, so their literals change.

### 10. Small copies that can drift apart

Each is below 50 lines, and each keeps one rule in two places.

- **Farm and local tier runs, about 45 lines.** `retryTier` in `gatecli/tierrun.go` ends with the body of `markRerun` from `farmroute.go`.
  The step that fails a run for stray files stands in both `tierrun.go` and `farmattempt.go`.
  `farmRunRequest` repeats `narrowedSteps`, which gives the same answer when it is passed no cached tiers.
  `farmattempt.go` turns the farm's guard kills into records twice.
  `resolvePeer` in `farmpeer.go` and `keptOffStays` in `peercli/list.go` convert the same peer record,
  so a field added to one alone would make `lym peer list` disagree with the gate.
- **The turn-end reading, about 30 lines.** `newestTurnEnd` and `TurnEndedAfter` in `gatefixer/strand.go`
  read the same events file, and `Await` calls both at each poll.
  Only `newestTurnEnd` counts a turn that ended in an API error; keep that.
- **`verifytree`'s own git reads, about 25 production and 35 test lines.**
  `parsePorcelainZ`, `HeadTree` and `headCommit` repeat `Status`, `HeadTree` and `CurrentSHA` of `gitrepo.Repo`.
  `pattern/PATTERN-gitrepo-client-boundary.md` has git's output parsed in `gitrepo` alone, so this copy also breaks a rule.
  `DirtyPaths` stays as a thin function for its callers.
- **The `//go:embed` reader, about 20 lines.** `embedPatterns` and `embedPatternMatches` in `gatecli/redfirst.go`
  and `embedLinePatterns` and `embedPatternsMatch` in `impactset/assets.go` read the same directive.
  The second splits a quoted pattern that holds a space. Keep the first.
- **The watch over a signal and a passed lease, about 20 lines.** `runRequest` in `gatecli/detachrun.go`
  and `watchPhase` in `detachfixer.go` start the same watcher,
  and `watchPhase` writes out again the exit rule that `gatecore.CallExit` holds.

## For the operator

Each of these takes something away, or needs a rule changed first.

- **`testtiming -resources`: about 540 production and 200 test lines.**
  What goes is `cmd/testtiming/resources.go`, but for `withGateSlot` and `takeGateSlot`, with `census.go` and `rusage_*.go`.
  Each gate run already records CPU, processes and git calls per package, which `lym gate report` prints,
  and `internal/testkit/testmain` fails a package that leaves a process behind.
  Lost: peak memory, git calls split between fixture and code under test, and measuring outside a hub.
  Only `docs/benchmarks/running-tests.md` and `test-suite-weight.md` name the mode,
  and the second still gives commands with tags that no longer exist.
  Advice: remove it, unless peak memory per package is wanted.
- **The default timing table of `testtiming`: about 135 production lines.**
  `lym gate report` lists the slowest tests.
  Lost: the counts of tests and of serial tests per package, and timing outside a hub.
  `-redundancy` stays: `pattern/PATTERN-test-speed.md` builds on it.
  Advice: decide it together with the one above.
- **The farm machine records: about 150 production lines.**
  `farm-machines/<name>/machine.json` repeats the SSH destination of the peer record and lists the hubs that use the machine.
  `gatecli/farmmachine.go` keeps it in step at each gate call,
  and `farmthrottle.go` matches it back to a peer by destination.
  The peer record could name the machines, with only the throttle file kept per machine.
  Changed: an unlinked machine leaves `lym gate farm throttle status` and the hub view,
  a hub counts as paired before its first gate call,
  and the refresh of the status bars after a throttle change needs its hubs from the hub registry.
  Advice: worth doing, as it ends a copy that has to be repaired.
- **The types `gatecore` mirrors: about 80 production lines.**
  `GuardTest`, `OnlyTest`, `StatusHolder`, `StatusWait` and `Holder` repeat types of `impactset` and `gateslot`,
  and `gatecli` converts between them.
  `pattern/PATTERN-leaf-packages.md` lets `gatecore` import the standard library only, so that rule would have to change.
  Advice: leave it.
- **Reading retired settings: about 65 production lines.**
  `retiredFarmSlots` and `refuseRetiredGateLists` in `gateslot/config.go`, `retiredScopeCoverage`,
  and the retired count in `peercli/link.go` and `join.go`.
  Lost: the warning about `gate.farm.slots`, its use when a machine first joins, and two refusals that name the new shape.
  No hub config on this machine holds any of them; other machines were not checked.
  Advice: remove them once every machine is checked.
- **Farm files of earlier builds: about 55 production and 30 test lines.**
  `adoptFarmMachineDir`, `moveUnheldFarmMachineDir`, `farmHostDirName` and the fallback in `reachedAt`,
  and the removal of the retired fetch directory in `farmattempt.go`.
  The adopting step also carries a throttle over when a peer is renamed, which would be lost.
  Most of it goes with the farm machine records anyway, so it is not to be added to them.

## Looked at and left

- Tree-sitter in place of the three hand-written lexers: a repository test limits which binaries may link it,
  it is slower, and little code would go.
- One lexer for the three languages: their string and comment rules differ too much.
- `gaterun.RunAttempt` against the tier run in `gatecli`: the second adds narrowing, counting and refusals, so a merge needs hooks.
- `keyFixerStore` against the other fixer stores: the files on disk differ.
- Wait records against queue tickets in `gateslot`: farm waits have no ticket, and `lym gate status` shows what only the records hold.
- VSTest console parsing: tiers of the sandbox hub run without a results file.
- `placeRun` against `rerunOnPeer` in the farm code: they fall back and halt by different rules.
- Copies of about 10 to 30 lines with no sign of drift: glob matching, the rule for a Go test name,
  the start of `go list`, the wait loops for a fixer, and `gaterun.FileSHA256` against the one in `lymrelease`.
- Sure removals too small to count: `MarkerStateWaiting` in `verifytree`, which nothing writes any more,
  its reader in `loomcli/reviewstatus.go`, and the `niceness` setting that only a test sets.
  Take them when the files are open anyway.
- `buildcache`, `gocmdenv` and `verifyrun`: nothing found.

## Faults seen

Six were filed as bug notes:

- A cancelled start through `proc.StartTied` can kill the caller's own process group.
- A cold fixer's stray edit goes unnamed when the call is abandoned during the re-run.
- The Python lexer reads a quote in an f-string's format as the start of a string.
- A quoted `//go:embed` pattern that holds a space selects no test.
- `testtiming -redundancy` tells its caller to run again under tags that no longer exist.
- `testtiming -resources` does not accept a space after a comma in `-pkg`.

## What was not read

- Test files were listed by name, searched and sampled.
  This study therefore says nothing on whether two test groups prove the same.
- `gateslot/reinterpret.go`, which `cuts-base.md` covers, `gateslot/template.yaml`, the end of `gateslot/languagelist.go`,
  and most `doc.go` files.
- Doc comments in the farm files of `gatecli` and in several files of `gateslot`.
- The rest of `lymnet`: `farmwire`, `farmlisten` and `farmserve` were searched for copies, not read.
- The state and config of other machines.

# Test-speed changes measured again, before and after side by side, 2026-12-07

```yaml
date: 2026-12-07
commit: 741be8244
by: ts-remeasure, darn writer on claude-opus-5-5
status: open
outcome: >-
  open; `internal/gatecli`'s shared farm flows now run on two farms side by side,
  and its bound on heavy process trees serves tests in order and weighs a tree by whether it builds
  (`gatecli-speed-rest`); `internal/loomcli`'s tier1 waits were cut and its longest flows split
  (`83b144d63`, `loomcli-tier1-speed`), still above its target, as measured in loomcli-tier1-remeasure-2026-12-07.
```

What the test-speed changes that followed [test-time-remeasure-2026-12-06](../test-time-remeasure-2026-12-06/report.md) gained,
package by package, with each package's before and after runs made back to back so both sides meet the same load.
Each of those changes measured its own before and after while six to eight other runs shared the machine,
and the spread between two runs of one side was wider than the difference between the sides.
Commit `81f3798b9` last held this study's table of calls, under `docs/research/speed/test-speed-remeasure-2026-12-07/`.

## Findings

- The machine was quiet: the 1-minute load was 2.9 to 14.0 over all 80 calls, against 3 to 60 in the 2026-12-06 study.
  The two calls of a pair met loads at most 3.5 apart.
- Of the 19 package and tier rows, 15 show a cut wider than the spread within each side.
  The other four are `internal/loomcli` at tier1, `internal/reedcli` at tier1 (see below),
  `internal/runpusher`, which did not change, and `internal/pairteardown` at tier1, whose 0.3 s cut equals its spread.
  `internal/configsync`, `internal/hubreconcile`, `internal/boardcli`, `internal/reedengine` (tier2), `internal/reedcli` (tier2)
  and `internal/pairteardown` (tier2) lost 61 to 92 percent of their test time;
  `internal/boardengine`, `internal/beamcli` and `internal/fabriccli` 45 to 54 percent;
  `internal/battencli` 33 percent and `internal/gatecli` 23 and 26 percent;
  `internal/reedengine` at tier1 24 percent, `internal/loomcli` at tier2 16 percent and `internal/landingshed` 11 percent.
- `internal/loomcli`'s tier1 time did not fall: 25.1 and 25.0 s before, 25.9 and 28.7 s after.
  Its tier2 time fell from 34.7 and 34.3 s to 29.8 and 28.2 s.
- Three packages still miss a target:
  `internal/gatecli` at tier1 (34.1 and 35.0 s against 20 s) and tier2 (38.1 and 51.4 s against 30 s),
  and `internal/loomcli` at tier1 (25.9 and 28.7 s against 15 s).
  Every other package with a target meets it, at this load.
- `internal/reedcli`'s tier1 time rose from 2.2 to 4.4 s
  because `TestSmokeSwitchDeclinesStencilSeedPass` (2.7 to 2.8 s) moved from tier2 to tier1; its tier2 time fell by 64 percent.

## Method

- **Before** is `2e995d350`, the `main` commit just before the first test-speed landing, `12bd72102`.
  **After** is `741be8244`, `main` when these calls started.
  The before side ran in a second worktree checked out at `2e995d350`, the after side in this one.
- The after side holds every commit between the two, including the ones that are not test-speed changes
  and touched some of these packages, such as `985b02190` and `3faabea7f` (Python on the farm) and `035f9901d` (autonomy mail).
  The changes measured here are therefore the packages' whole change between the two commits.
- The test-speed changes in the window, by package:

  | Packages | Commit |
  |---|---|
  | `internal/fabriccli` | `12bd72102` |
  | `internal/beamcli` | `b7fffd259` |
  | `internal/battencli` | `4c02f204a` |
  | `internal/boardengine` | `b1feb707a` |
  | `internal/configsync` | `bb218d079` |
  | `internal/hubreconcile` | `2f804cb62` |
  | `internal/pairteardown`, `internal/boardcli` | `2aa18c23a` |
  | `internal/loomcli`, `internal/loomcore`, `internal/landingshed`, `internal/runpusher` | `7a25dac71` |
  | `internal/reedengine`, `internal/reedcli` | `7e2b7b888` |
  | `lym gate test`'s own fixed cost | `066ab848e` |
  | `internal/gatecli` | `84d4f84c1`, `e7e532502`, `741be8244` |

- Every call: `lym gate test --wait --no-carry --host local --tier <n> ./internal/<pkg> -- -count=1`,
  one at a time in the foreground, from the worktree of its side.
  Both sides ran under the same installed `lym`, so the gate's own steps were the same for both.
- A pair is one before call and one after call back to back.
  The first pair ran before then after, the second after then before, so a drift in load during a package's calls falls on both sides.
- Two pairs per package at tier1.
  Two more at tier2 for the packages whose change measured tier2:
  `internal/gatecli`, `internal/loomcli`, `internal/reedengine`, `internal/reedcli` and `internal/pairteardown`.
- `internal/configsync` holds only tier0 tests, and its change measured tier0, so its two pairs ran at tier0.
- `internal/loomcore` is new in the window, so it has no before side; it got no calls.
- The calls ran without `--gate`, so tests that only an `upkeep` gate runs ran too,
  among them `internal/gatecli`'s `TestFarmRunOfADotnetFixtureGetsOnlyThePackagesItLacks`.
- **Load** is the 1-minute load average read from `/proc/loadavg` just before the call.
  **Test** is the time on go's `ok` line.
  **Wall** is the gate's wall time of the tier run, from the start of its command to its end.
  No call waited for a gate slot.
- **Change** is the after side's mean less the before side's.
  **Spread** is the larger run less the smaller within one side.
  A change is **beyond the spread** when it is larger than the spread of either side.
  Two runs per side give a narrow estimate of the spread; a change only just beyond it says little.
- Four calls failed and four spare calls ran in their place, marked pair `1r`;
  the failed calls stay in the table and are left out of the means.
  - `internal/gatecli` tier1, pair 1, both sides:
    before, `TestGateRedFirst_Dotnet` met a .NET test run that ended with exit 134 before any test ran;
    after, `TestFarmRunOfADotnetFixtureGetsOnlyThePackagesItLacks` found its first farm run had sent no package.
    The whole pair ran again.
  - `internal/gatecli` tier2, pair 1, before: `TestFarmRunOfADotnetFixtureGetsOnlyThePackagesItLacks` found its second run had gone to no farm.
    That call ran again.
  - `internal/reedcli` tier2, pair 1, after: `TestSmokeDebugLog` failed its temporary directory's cleanup, a directory not empty.
    That call ran again.
- AMD Ryzen AI 7 445, 12 threads, Go 1.26.8, 08:23 to 08:46 local time.

## Every call

Seconds, in the order the calls ran.

| Package | Side | Tier | Pair | Test | Wall | Load |
|---|---|---|---|---|---|---|
| `internal/runpusher` | before | 1 | 1 | 1.5 | 3.1 | 2.9 |
| `internal/runpusher` | after | 1 | 1 | 1.5 | 2.2 | 3.4 |
| `internal/runpusher` | after | 1 | 2 | 1.5 | 2.3 | 3.5 |
| `internal/runpusher` | before | 1 | 2 | 1.5 | 2.2 | 3.5 |
| `internal/landingshed` | before | 1 | 1 | 3.9 | 7.2 | 3.6 |
| `internal/landingshed` | after | 1 | 1 | 3.5 | 4.3 | 4.1 |
| `internal/landingshed` | after | 1 | 2 | 3.5 | 4.4 | 4.1 |
| `internal/landingshed` | before | 1 | 2 | 4.1 | 4.9 | 3.9 |
| `internal/boardcli` | before | 1 | 1 | 7.6 | 12.3 | 4.2 |
| `internal/boardcli` | after | 1 | 1 | 2.2 | 6.1 | 3.8 |
| `internal/boardcli` | after | 1 | 2 | 2.4 | 3.4 | 3.7 |
| `internal/boardcli` | before | 1 | 2 | 7.7 | 8.7 | 3.5 |
| `internal/hubreconcile` | before | 1 | 1 | 9.1 | 10.3 | 3.2 |
| `internal/hubreconcile` | after | 1 | 1 | 1.7 | 2.3 | 3.7 |
| `internal/hubreconcile` | after | 1 | 2 | 1.8 | 2.5 | 3.7 |
| `internal/hubreconcile` | before | 1 | 2 | 8.5 | 9.1 | 4.0 |
| `internal/configsync` | before | 0 | 1 | 7.9 | 8.5 | 4.3 |
| `internal/configsync` | after | 0 | 1 | 0.7 | 1.2 | 4.3 |
| `internal/configsync` | after | 0 | 2 | 0.7 | 1.1 | 4.2 |
| `internal/configsync` | before | 0 | 2 | 8.8 | 9.2 | 4.2 |
| `internal/reedengine` | before | 1 | 1 | 0.4 | 0.7 | 4.6 |
| `internal/reedengine` | after | 1 | 1 | 0.3 | 0.6 | 4.6 |
| `internal/reedengine` | after | 1 | 2 | 0.3 | 0.6 | 4.6 |
| `internal/reedengine` | before | 1 | 2 | 0.4 | 0.7 | 4.6 |
| `internal/reedcli` | before | 1 | 1 | 2.2 | 3.2 | 4.5 |
| `internal/reedcli` | after | 1 | 1 | 4.3 | 5.2 | 4.6 |
| `internal/reedcli` | after | 1 | 2 | 4.4 | 5.3 | 4.4 |
| `internal/reedcli` | before | 1 | 2 | 2.3 | 3.2 | 4.3 |
| `internal/boardengine` | before | 1 | 1 | 6.1 | 9.3 | 4.1 |
| `internal/boardengine` | after | 1 | 1 | 2.7 | 3.5 | 4.4 |
| `internal/boardengine` | after | 1 | 2 | 2.8 | 3.5 | 4.1 |
| `internal/boardengine` | before | 1 | 2 | 5.8 | 6.6 | 4.1 |
| `internal/beamcli` | before | 1 | 1 | 9.0 | 10.5 | 4.3 |
| `internal/beamcli` | after | 1 | 1 | 4.8 | 6.0 | 3.9 |
| `internal/beamcli` | after | 1 | 2 | 4.1 | 5.1 | 5.1 |
| `internal/beamcli` | before | 1 | 2 | 9.4 | 10.5 | 6.1 |
| `internal/battencli` | before | 1 | 1 | 10.9 | 13.9 | 5.6 |
| `internal/battencli` | after | 1 | 1 | 7.7 | 8.7 | 5.3 |
| `internal/battencli` | after | 1 | 2 | 7.2 | 8.2 | 5.8 |
| `internal/battencli` | before | 1 | 2 | 11.4 | 12.3 | 5.2 |
| `internal/fabriccli` | before | 1 | 1 | 20.5 | 22.1 | 5.5 |
| `internal/fabriccli` | after | 1 | 1 | 11.1 | 11.9 | 5.3 |
| `internal/fabriccli` | after | 1 | 2 | 11.0 | 11.8 | 5.1 |
| `internal/fabriccli` | before | 1 | 2 | 20.0 | 20.8 | 4.5 |
| `internal/pairteardown` | before | 1 | 1 | 3.3 | 4.7 | 3.8 |
| `internal/pairteardown` | after | 1 | 1 | 2.9 | 3.6 | 3.8 |
| `internal/pairteardown` | after | 1 | 2 | 2.9 | 3.6 | 3.8 |
| `internal/pairteardown` | before | 1 | 2 | 3.0 | 3.8 | 3.7 |
| `internal/loomcli` | before | 1 | 1 | 25.1 | 30.3 | 3.9 |
| `internal/loomcli` | after | 1 | 1 | 25.9 | 27.4 | 5.9 |
| `internal/loomcli` | after | 1 | 2 | 28.7 | 30.4 | 4.9 |
| `internal/loomcli` | before | 1 | 2 | 25.0 | 26.5 | 4.9 |
| `internal/gatecli` | before | 1 | 1 | failed | 47.8 | 7.3 |
| `internal/gatecli` | after | 1 | 1 | failed | 37.0 | 7.4 |
| `internal/gatecli` | after | 1 | 2 | 34.1 | 35.2 | 11.2 |
| `internal/gatecli` | before | 1 | 2 | 45.1 | 46.2 | 11.0 |
| `internal/gatecli` | before | 1 | 1r | 44.3 | 45.4 | 9.3 |
| `internal/gatecli` | after | 1 | 1r | 35.0 | 36.2 | 7.8 |
| `internal/pairteardown` | before | 2 | 1 | 7.8 | 8.6 | 11.7 |
| `internal/pairteardown` | after | 2 | 1 | 3.1 | 3.9 | 10.2 |
| `internal/pairteardown` | after | 2 | 2 | 2.9 | 3.6 | 10.9 |
| `internal/pairteardown` | before | 2 | 2 | 7.9 | 8.6 | 10.3 |
| `internal/reedengine` | before | 2 | 1 | 19.4 | 19.9 | 9.7 |
| `internal/reedengine` | after | 2 | 1 | 5.8 | 6.2 | 8.9 |
| `internal/reedengine` | after | 2 | 2 | 5.9 | 6.3 | 9.6 |
| `internal/reedengine` | before | 2 | 2 | 17.8 | 18.1 | 10.7 |
| `internal/reedcli` | before | 2 | 1 | 18.7 | 19.7 | 9.3 |
| `internal/reedcli` | after | 2 | 1 | failed | 9.5 | 8.0 |
| `internal/reedcli` | after | 2 | 2 | 6.8 | 7.7 | 8.4 |
| `internal/reedcli` | before | 2 | 2 | 18.9 | 19.8 | 9.7 |
| `internal/reedcli` | after | 2 | 1r | 6.6 | 7.5 | 6.5 |
| `internal/loomcli` | before | 2 | 1 | 34.7 | 36.2 | 7.9 |
| `internal/loomcli` | after | 2 | 1 | 29.8 | 31.2 | 11.3 |
| `internal/loomcli` | after | 2 | 2 | 28.2 | 29.7 | 9.9 |
| `internal/loomcli` | before | 2 | 2 | 34.3 | 35.7 | 10.0 |
| `internal/gatecli` | before | 2 | 1 | failed | 55.1 | 12.3 |
| `internal/gatecli` | after | 2 | 1 | 38.1 | 39.3 | 8.8 |
| `internal/gatecli` | after | 2 | 2 | 51.4 | 52.9 | 10.9 |
| `internal/gatecli` | before | 2 | 2 | 63.7 | 64.9 | 14.0 |
| `internal/gatecli` | before | 2 | 1r | 57.6 | 58.8 | 9.8 |

## Per package

Seconds of test time.
**Target** is the package's target at that tier from the 2026-12-06 study's rewrite list; a dash marks a package that list gave none.

| Package | Tier | Before | After | Change | Spread before | Spread after | Beyond spread | Target | After meets it |
|---|---|---|---|---|---|---|---|---|---|
| `internal/gatecli` | 1 | 45.1, 44.3 | 34.1, 35.0 | −10.1 (−23%) | 0.8 | 1.0 | yes | 20 | no |
| `internal/gatecli` | 2 | 63.7, 57.6 | 38.1, 51.4 | −15.9 (−26%) | 6.1 | 13.3 | yes, by 2.6 | 30 | no |
| `internal/loomcli` | 1 | 25.1, 25.0 | 25.9, 28.7 | +2.3 (+9%) | 0.1 | 2.8 | no | 15 | no |
| `internal/loomcli` | 2 | 34.7, 34.3 | 29.8, 28.2 | −5.5 (−16%) | 0.4 | 1.6 | yes | 30 | yes |
| `internal/fabriccli` | 1 | 20.5, 20.0 | 11.1, 11.0 | −9.2 (−45%) | 0.5 | 0.1 | yes | 15 | yes |
| `internal/battencli` | 1 | 10.9, 11.4 | 7.7, 7.2 | −3.7 (−33%) | 0.5 | 0.5 | yes | 10 | yes |
| `internal/beamcli` | 1 | 9.0, 9.4 | 4.8, 4.1 | −4.8 (−52%) | 0.4 | 0.8 | yes | 10 | yes |
| `internal/boardengine` | 1 | 6.1, 5.8 | 2.7, 2.8 | −3.2 (−54%) | 0.3 | 0.1 | yes | 8 | yes |
| `internal/reedengine` | 2 | 19.4, 17.8 | 5.8, 5.9 | −12.7 (−68%) | 1.6 | 0.1 | yes | 15 | yes |
| `internal/reedcli` | 2 | 18.7, 18.9 | 6.6, 6.8 | −12.1 (−64%) | 0.2 | 0.2 | yes | 15 | yes |
| `internal/hubreconcile` | 1 | 9.1, 8.5 | 1.7, 1.8 | −7.0 (−80%) | 0.6 | 0.1 | yes | 5 | yes |
| `internal/configsync` | 0 | 7.9, 8.8 | 0.7, 0.7 | −7.7 (−92%) | 0.8 | 0.0 | yes | 2 | yes |
| `internal/pairteardown` | 1 | 3.3, 3.0 | 2.9, 2.9 | −0.3 (−10%) | 0.3 | 0.1 | at its edge | – | – |
| `internal/pairteardown` | 2 | 7.8, 7.9 | 3.1, 2.9 | −4.8 (−61%) | 0.1 | 0.2 | yes | – | – |
| `internal/boardcli` | 1 | 7.6, 7.7 | 2.2, 2.4 | −5.4 (−70%) | 0.1 | 0.2 | yes | – | – |
| `internal/landingshed` | 1 | 3.9, 4.1 | 3.5, 3.5 | −0.4 (−11%) | 0.2 | 0.0 | yes | – | – |
| `internal/runpusher` | 1 | 1.5, 1.5 | 1.5, 1.5 | 0.0 | 0.0 | 0.0 | no | – | – |
| `internal/reedengine` | 1 | 0.4, 0.4 | 0.3, 0.3 | −0.1 | 0.0 | 0.0 | yes, below 0.1 s | – | – |
| `internal/reedcli` | 1 | 2.2, 2.3 | 4.3, 4.4 | +2.1 (+94%) | 0.1 | 0.1 | yes | – | – |

- The targets are judged at the load these calls met, 2.9 to 14.0.
  The 2026-12-06 study ran the same packages at loads up to 60,
  and its before figures were up to twice these: `internal/fabriccli` 40.5 to 54.4 s at tier1 there, 20.0 and 20.5 s here.
  A package that meets its target here by less than half may miss it under such load:
  `internal/fabriccli` (11 s against 15), `internal/battencli` (7.5 against 10) and `internal/loomcli` at tier2 (29 against 30).
- `internal/gatecli`'s tier2 change is beyond the spread by 2.6 s only:
  its after side ran 38.1 s and 51.4 s, the widest spread of any package.

## The packages that still miss their target

### internal/gatecli, tier1 and tier2

Its longest top-level tests on the after side, seconds in each of the two passing after calls of that tier:

| Test | tier1 | tier2 |
|---|---|---|
| `TestFarmFlowsOnOneLiveFarm` | 29.2, 32.9 | 37.0, 50.6 |
| `TestFarmRunOfADotnetFixtureGetsOnlyThePackagesItLacks` | 30.8, 26.4 | 30.2, 45.0 |
| `TestFarmRunOfADotnetFixtureUnderUmask077PassesItsTests` | skipped at tier1 | 34.3, 24.2 |
| `TestGateTest_LiveFlowsOverOneHub` | 14.2, 15.7 | 32.1, 29.1 |
| `TestGateTest_ScopeFlows` | 12.5, 14.8 | 9.2, 16.5 |
| `TestGateTest_DetachedRun_FrontLifeCycle` | 11.3, 13.0 | 28.8, 10.0 |
| `TestFarmListenerLifeCycle` | 9.7, 12.2 | 22.6, 10.1 |

- The tests run in parallel, so their times overlap; the package's time is set by its longest test and what runs beside it.
- `TestFarmFlowsOnOneLiveFarm` alone runs longer than either target, and it grew:
  on the before side it ran 18.5 and 25.2 s at tier1 and 30.0 and 42.9 s at tier2.
  It now holds flows that other farm tests ran on farms of their own, one after another on one farm.
- `TestFarmRunOfADotnetFixtureGetsOnlyThePackagesItLacks` runs only under the `upkeep` gate key,
  so a task's own gate does not pay it; with these calls' `--gate` left off it ran on both sides.
- The farm tests set the floor: at tier2 the four farm tests above run 10 to 51 s each, three of them over 30 s in at least one call.
  A follow-up would split `TestFarmFlowsOnOneLiveFarm` into flows that run side by side on more than one farm,
  or move more of its checks to rows that need no farm.
- All three of this package's failed calls failed in a .NET test, on both sides of the change:
  a test run that ended with exit 134 before any test ran, a farm run that sent no package, and a run that reached no farm.

### internal/loomcli, tier1

Its longest top-level tests on the after side at tier1, seconds over both calls:

| Test | Seconds |
|---|---|
| `TestParentPush_PlainRunsOnThePrime` | 20.3 to 21.4 |
| `TestFinalizeQueue_SingleRunFlow` | 10.7 |
| `TestFinalizeQueue_LandsABatch` | 9.3 to 10.3 |
| `TestFinalizeQueue_BisectsAFailedBatch` | 8.8 to 9.4 |
| `TestFinalizeQueue_BatchMeetsAMovingParent` | 7.4 to 8.1 |
| `TestFinalize_IndexRowOverRealParents` | 6.6 to 6.8 |

- `TestParentPush_PlainRunsOnThePrime` is new in the window and alone takes longer than the 15 s target.
  It runs 12 steps one after another over one hub.
  Two of them take 7.2 to 7.5 s each, and every other step 0.6 s or less:
  `ALandingOnOriginWithItsDoneWriteFailedIsNotPushedBehindOrigin` and `ADoneWriteThatFailsOtherThanForAMissingEntryReturnsTheError`,
  the step that makes the board's origin refuse pushes and the step after it.
  What the 7 s goes to inside those steps was not measured.
- On the before side the longest test was `TestLoomFailedReedUpRefuses` at 10.5 s.
  The rewrite cut the package's other tests, but `TestParentPush_PlainRunsOnThePrime` now sets its time.
- A follow-up would find what those two steps wait on and cut or shorten that wait,
  then split the test so its steps run side by side over hubs of their own.

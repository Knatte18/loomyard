# Fabric's test time before and after the core restructure, 2026-12-01

```yaml
date: 2026-12-01
commit: 67f6a9c60
by: fabric-core-records-guards, weaver on claude-sonnet-5-5
status: acted-on
outcome: >-
  the missed target led to further cuts of the engine's tests
  (`1031baff2`, `fabric-engine-tests-collapse`; `42172d7c2`, `fabric-tests-flows`),
  and the engine's time was measured again in
  [fabric-engine-redesign-2026-12.md](fabric-engine-redesign-2026-12.md).
```

A measurement report on neve of the restructure that moved fabric's rules into `internal/fabriccore`.
It records one session and is not meant to stay true.
The method follows [fabric-test-speed-survey-2026-11-03.md](fabric-test-speed-survey-2026-11-03.md).

Before is `d87a9ce24`, the commit before the foundation commit `3fbf277ca`.
After is `67f6a9c60` for every figure but the test lines.
It is not the final tree of the restructure, and the later commits below are left out of those figures.
The range between them also holds commits unrelated to the restructure,
so no difference below is the restructure's alone.

The commits after `67f6a9c60` that change fabric's code or tests:

- `26fecb91e`, the rules of the records reads;
- `868a680d5`, fabric's test imports of modules above it;
- `427e6ebf9`, the cut of the cross-verb tests, which runs the live-state matrix at one anchor instead of two;
- `955e50286`, the import guards;
- `e8a4a47df` through `1814691fc`, review fixes, among them the anchor content move's rules and a further cut of redundant tests.

The times, the fixture counts and the gate scope were not measured again,
since the checkout of `d87a9ce24` was gone and a before side from another session would not compare.
The 35 percent below therefore describes `67f6a9c60`, not the final tree.
The test lines are counted from git, at `d87a9ce24` and at `1814691fc`.

## Answer in brief

The target was a cut of at least half in the `tier1` time of `internal/fabricengine` and `internal/fabriccore` together,
with the whole `tier1` run shorter by at least the time fabric saved less the time the receiving packages gained.

- **The half was not reached.** Fabric's two packages went from 238.4 s to 155.4 s, a cut of 83.0 s or 35 percent; half would have been 119.2 s.
- **The whole run condition held.** The whole `tier1` run went from 336.1 s to 252.4 s, 83.7 s shorter,
  against a floor of 57.1 s: the 83.0 s fabric saved less the 25.9 s the receiving packages gained.
- **The load was high and uneven**, and the before runs alone differ among themselves by 68 s.
  Read the seconds as rough; the counts of fixtures, test lines and packages do not depend on load.
- **Fabric's test lines grew** by 986, or 1.5 percent, while those of `internal/fabricengine` fell by 10,004.
- No measure of the rule tests' share of the old time exists, so nothing says beforehand how large a cut moving them could give.

## Time

Every figure is the median of three whole runs of `lym gate test --wait --tier 1 --all --no-carry` on each side.
A package time is its `ok` or `FAIL` line; packages overlap in a run, so package times do not add up to the whole.

| Time | Before | After | Difference |
|---|---|---|---|
| `internal/fabricengine` | 238.4 s | 155.3 s | −83.1 s |
| `internal/fabriccore` | absent | 0.13 s | +0.13 s |
| Both together | 238.4 s | 155.4 s | −83.0 s |
| Whole `tier1` run | 336.1 s | 252.4 s | −83.7 s |

### The runs

In the order they ran:

| Run | Start | Load at start | Gate slots held at start | Whole run | `fabricengine` | Failed tests |
|---|---|---|---|---|---|---|
| before 1 | 08:52:24 | 5.43 | 0 of 2 | 336.1 s | 194.7 s | 0 |
| after 1 | 08:58:05 | 46.91 | 2 of 2 | 252.4 s | 144.0 s | 1 |
| before 2 | 09:02:37 | 27.58 | 1 of 2 | 299.5 s | 238.4 s | 0 |
| after 2 | 09:07:37 | 49.67 | 2 of 2 | 291.2 s | 173.7 s | 2 |
| after 3 | 09:13:47 | 54.76 | 1 of 2 | 247.5 s | 155.3 s | 1 |
| before 3 | 09:17:55 | 38.18 | 1 of 2 | 367.3 s | 308.3 s | 0 |

- The load is the one-minute figure of `/proc/loadavg`; it includes the tail of the run that ended just before.
- The before checkout stood outside the hub, so its runs held no gate slot and ran on top of whatever the slots held.
  An after run held one of the two slots itself, after waiting for it: 2.0 s in after 1 and 72.3 s in after 2, outside the wall shown.
- Each before run passed 36,025 tests and skipped 118; each after run discovered 39,557 and skipped 131.
- Every after run failed `TestTestOnlyCode_EveryProductionFunctionIsReachableFromAMain`:
  `internal/gateslot.WithTestCacheOff`, which `c8da29a65` brought in apart from the restructure, is reached by no main package.
  After 2 also failed `TestStartScriptInstallsAndStartsTheServer` of `internal/gatecli`, whose port was already in use.
  Neither is a fabric test, and a failed test stops no other package.

### Packages that received tests

Tests that drove a module above fabric moved to that module's package.
The median package times of the packages the moves added tests to:

| Package | Before | After | Difference |
|---|---|---|---|
| `internal/ideengine` | 5.4 s | 21.3 s | +15.9 s |
| `internal/fabriccli` | 24.5 s | 33.6 s | +9.1 s |
| `internal/shedengine` | 0.4 s | 4.8 s | +4.3 s |
| `internal/heddleengine` | 2.8 s | 5.5 s | +2.8 s |
| `internal/stencilsource` | no tests | 0.6 s | +0.6 s |
| `cmd/lym` | 32.7 s | 30.7 s | −2.1 s |
| `internal/boardengine` | 24.6 s | 19.9 s | −4.8 s |
| Together | | | +25.9 s |

These are whole package times, so they hold every other change to those packages and the noise of the load:
`internal/ideengine` alone read between 2.5 s and 14.8 s before and between 9.1 s and 21.5 s after.

## Fixtures

Counted from git's trace2 files of one traced run on each side,
`GIT_TRACE2_EVENT=<dir>` with `GIT_TRACE2_ENV_VARS=LYM_FIXTURE_GIT`,
over `lym gate test --wait --tier 1 --no-carry` of `internal/fabricengine`, with `internal/fabriccore` added after.
The tests of `internal/fabriccore` start no git, so every figure is `internal/fabricengine`'s.
Only processes carrying the fixture marker are counted.

| Fixture | How a trace shows it | Before | After |
|---|---|---|---|
| Hub copies | the relocating `commit --amend` of `.lym-warp` | 1,105 | 831 |
| Pairs | `worktree add --no-checkout -b` of a records sibling | 541 | 467 |
| Fresh clones | a hub clone of the template code bare, `clone <url> warp-bare` | 120 | 127 |
| Second clones | every other `clone`, bar the shallow probes and the records store of a fresh clone | 419 | 278 |
| Git processes, fixture | | 76,749 | 64,528 |
| Git processes in all | | 82,970 | 69,692 |

The traced runs are one sample each and carry the cost of tracing, so they stay out of the medians above.
They read 187.9 s before and 78.7 s after for `internal/fabricengine` run without the other packages,
at loads of 43.36 and 49.28 at the start, with one and two gate slots held.

## Gate scope

A package is in `internal/fabricengine`'s gate scope when the dependency closure of its tests holds that package,
read from the `Deps` field of `go list -tags tier1 -test ./...` on each side.

The scope went from 106 packages to 85.
23 packages left it and two joined, `internal/shedengine` and `internal/stencilsource`, which received tests.

## Test lines

All lines of the test files of each package, and of every Go file of the testkit.

| Package | Before | After |
|---|---|---|
| `internal/fabricengine` | 58,594 | 48,590 |
| `internal/fabriccore` | absent | 9,321 |
| `internal/fabriclayout` | absent | 624 |
| `internal/fabriccli` | 6,774 | 7,531 |
| `internal/testkit/fabrickit` | absent | 288 |
| Together | 65,368 | 66,354 |

## Machine

```yaml
machine: AMD Ryzen AI 7 445 w/ Radeon 840M, 12 threads, 30 GB, neve
os: Linux 7.0.0-31-generic (Ubuntu)
go: go1.26.8 linux/amd64
git: 2.53.0
gate: slots 2, tier1 parallel 4, -parallel=12
date: 2026-12-01, 08:52 to 09:33
```

Other worktrees' gate runs held slots through most of the session.
Both sides ran under the same tier commands and environment.

# Farm run time before and after the shared test-farm caches

```yaml
date: 2026-12-05
commit: e9aa47b9b
by: farm-build-store-timing, darn writer on claude-opus-5-5
status: declined
outcome: >-
  declined; nothing proposed to build: the shared caches of `3bef79e21` stay, with no speed-up shown,
  and the test that the trim leaves them alone landed with the study (`c8858dca6`).
```

`3bef79e21` lets the farm servers that one `internal/gatecli` test binary starts share one directory per language's caches,
through links in each server's RAM root.
It landed with no timing and no check that the farm's cache trim leaves the linked caches alone.
This study takes both.

## Method

The timing compares `85bfd4c7d`, the commit before the change, with `3bef79e21` itself,
so no later commit enters either side.
Each commit sat in a worktree of its own, reset to it, and the call was
`lym gate test --tier 2 --host farm ./internal/gatecli`, run twice from each worktree, one call at a time.
The darn writer of this study ran all four calls from its own pane.
Each run's record names the worktree it ran in:
`fbst-before` for the two runs of `85bfd4c7d` and `fbst-after` for the two of `3bef79e21`.
Each worktree's head was that commit with no local change.
The figures come from the gate's run records under `_bolt/.lym/gate/runs`:
`host`, `placement`, `wall_seconds`, the slot wait, the package's own `elapsed_seconds`,
and the farm's queue at placement, which lists the other runs holding Septim's slots when the call was placed.
A run counts only when its record's `host` is `septim`; all four were.

## Timing

Every run discovered 1197 tests, passed 1189, skipped 7 and failed one,
`TestFarmRunOfADotnetFixtureOnARootModeFarmUnderUmask077PassesItsTests`,
which fails on both commits because `newuidmap` may not write `uid_map` on Septim.

| Commit | Run record | Slot wait | Wall | Package elapsed | Other runs on Septim at placement |
|---|---|---|---|---|---|
| `85bfd4c7d` | `20261205T145343Z-tier2-181405` | 1.5 s | 63.5 s | 47.9 s | one tier2, one tier1 |
| `85bfd4c7d` | `20261205T145603Z-tier2-200625` | 5.1 s | 128.2 s | 113.5 s | one tier2, and a cache trim pending on the farm |
| `3bef79e21` | `20261205T145812Z-tier2-232427` | 29.6 s | 96.1 s | 66.6 s | two tier2, one tier1 |
| `3bef79e21` | `20261205T145928Z-tier2-258181` | 0.9 s | 73.0 s | 68.4 s | none |

The mean wall is 95.83 s before and 84.57 s after; the mean package elapsed is 80.7 s before and 67.5 s after.
The two runs of `85bfd4c7d` differ by 64.7 s of wall, far more than the 11.3 s between the means.
Other runs shared Septim during three of the four calls, and the queue shows them only at placement,
so how long each overlapped is not known.
The second run of `85bfd4c7d` was placed while Septim's farm held new runs for a trim of its caches over their bound,
so it may have started on caches the trim had just emptied; this is one more load the study did not control.
The four runs therefore show no speed-up or slow-down that stands above the spread of one commit's repeats.

The top-level tests that start farm servers, in seconds, from the runs' logs:

| Test | Before 1 | Before 2 | After 1 | After 2 |
|---|---|---|---|---|
| `TestFarmFlowsOnOneLiveFarm` | 15.31 | 37.21 | 14.03 | 38.08 |
| `TestFarmListenAuthenticatesTheFarm` | 14.52 | 7.00 | 10.95 | 43.49 |
| `TestFarmListenerLifeCycle` | 18.14 | 25.81 | 8.60 | 8.18 |
| `TestFarmPair` | 1.06 | 1.31 | 1.22 | 2.15 |
| `TestFarmRunOfADotnetFixtureGetsOnlyThePackagesItLacks` | 33.13 | 96.84 | 28.36 | 53.51 |
| `TestFarmRunOfADotnetFixtureOnARootModeFarmUnderUmask077PassesItsTests` | 3.59 | 2.95 | 11.09 | 2.97 |
| `TestFarmRunOfADotnetFixtureUnderUmask077PassesItsTests` | 10.44 | 9.66 | 22.28 | 11.07 |
| `TestFarmRunSurvivesAStalledClientACutServerAndALostListener` | 4.48 | 7.66 | 12.07 | 11.94 |
| `TestFarmStatusShowsAWaitThatMovesToThisMachineAndTheDownReason` | 2.93 | 9.99 | 2.72 | 3.97 |

These tests run in parallel, so their times overlap and do not add up to the wall.
`TestFarmRunOfADotnetFixtureGetsOnlyThePackagesItLacks` keeps its caches unshared after the change,
and the root-mode test's servers share none either, so neither row can show the change.
`TestFarmListenerLifeCycle` ran faster in both after runs (8.60 s and 8.18 s)
than in either before run (18.14 s and 25.81 s),
and `TestFarmRunSurvivesAStalledClientACutServerAndALostListener` slower
(12.07 s and 11.94 s against 4.48 s and 7.66 s);
the other rows move in both directions between repeats of one commit by as much as between the commits.
Two repeats under uncontrolled load cannot tell whether those two moves come from the change.

A comparison that could show the change needs Septim free of other runs for every call,
or more repeats than this study's cap of two per commit.

## The trim and linked caches

The trim lists each language's cache by walking its directory in the RAM root with `filepath.WalkDir`.
`filepath.WalkDir` takes `os.Lstat` of the directory it starts at,
so a cache directory that is a link reads as one entry that is no directory and no regular file:
it yields no item, and the trim removes nothing behind it.
Making the link removes only what the root held at the cache's name before the link, never the shared directory.

`TestTrimLeavesTheCachesBehindSharedCacheLinks` in `internal/farmserve/trim_test.go` pins this.
It links every language's cache in a root to a shared directory holding files older than the root's log,
forces a trim over a 1 MB bound, and checks that the trim ran, emptying the log,
while every shared file and every link stayed.
It passed on `e9aa47b9b` with the test added.

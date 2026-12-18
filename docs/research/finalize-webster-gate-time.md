# Where finalize and webster gate time goes, and how to cut it

```yaml
date: 2026-12-17
commit: bb0b3edff
by: finalize-webster-gate-time, darn writer on claude-opus-5-5
status: open
outcome: >-
  open; section 5's third step is acted on, as every test binary's entry point now links no `lymdirs`;
  of its open points, the coverage gap is closed (`farm-skipped-tests-run-local`):
  a passing farm call already ran most of the skipped tests on the local machine,
  and the memory-cap, Python toolchain and name-resolution skips now go there too.
  Placement, the split call and Neve's parallelism are not acted on.
```

A measurement report: it records one reading of the gate's run records on 2026-12-17 and is not kept current.
Dates are 2026 and times are seconds.
A "call" is one `lym gate test --gate <key>` invocation, which writes one record per tier.
No gate, tier or trial was run for it.

## Sources

- `lym gate report --since 2026-12-15`, for the per-key, per-host rows the question quotes.
- The run records under the hub's `.lym/gate/runs`, kept 14 days, and their logs, kept 3 days.
  From each record: `gate_key`, `host`, `tier`, `scope_form`, `wall_seconds`, `outcome`, `placement`, `command`,
  and the per-package `launches` entries with their `elapsed_seconds`.
  From each log: the `-p` the run built with and the top-level `--- PASS`, `--- FAIL` and `--- SKIP` lines.
- The hub's gate config, for the tiers and gate keys.
- `go list` over the module at `bb0b3edff`, for the import graph, test imports included.
- `git log` of the main branch since 2026-12-01: 698 landing commits and the files each changed.
- The landing descriptions of `fea0f1f83`, `5199821a0` and `0e2c54489`,
  and the studies [run-time-savings-study](run-time-savings-study.md),
  [farm-tier2-after-throttle](farm-tier2-after-throttle.md)
  and [gate-test-parallel-2026-11-30](speed/gate-test-parallel-2026-11-30.md).

## Result

- **The per-tier averages hide the cost.**
  The finalize key runs `tier2`, which covers `tier0` and `tier1`, over the whole tree, then `tier4` over the diff.
  `tier4` takes a median of about 5 s, so the report's 92 s and 106 s average a long `tier2` with a short `tier4`.
  Per call, `tier2` took a median of **272 s on Neve** (p90 439, 33 calls) and **101 s on Septim** (p90 149, 56 calls).
- **Neve is slower because it runs at `-p=4`, Septim at `-p=16`.**
  Both run the same 269 to 274 packages, 44,500 to 45,100 tests, and about 800 to 880 package-seconds of test time.
  Neve's tier env sets `-p=4` and `GOMAXPROCS=4`;
  a farm run replaces both with the farm's thread count, 16 on Septim.
  Neve also runs about 195 package-seconds of tests that Septim skips.
  Its slowest package is `internal/creelcli`, at a median of 149 s.
- **Every Neve run since 2026-12-15 was a fallback.**
  Each names, as its placement cause, a farm that was not connected or a machine that approved no peer.
  With the farm up, the hub sent 37 of 39 finalize `tier2` runs on 2026-12-15 to Septim.
- **Webster is slower on Neve for the same reason, over the whole tree.**
  Its 6 Neve runs took a median of 172 s and its 10 Septim runs 66 s, all at the same `-p` split.
  24 of the 25 webster runs since 2026-12-14 reached 262 to 271 packages, although its key's scope is the diff.
- **Running only the packages a change reaches saves little on Septim and carries a declined risk.**
  The narrowed finalize runs of 2026-12-03 to 2026-12-11 took a median of 82 s on Septim and 136 s on Neve.
  Applied to the 698 landings since 2026-12-01, the import graph reaches a median of 84 % of the test time.
  On 2026-12-11 this narrowing landed and was reverted the same day:
  a break the import graph cannot see must stop the landing.
- **Splitting one call across Neve and Septim saves at most about 25 s on Septim's 101 s**, and needs both machines up.
- **Recommendation:** of the two, split one call across both machines;
  before either, keep finalize and webster on Septim.
  Section 4 gives the reasons and section 5 the further steps for webster.

## 1. Finalize, per host and tier

Finalize runs of 2026-12-15 to 2026-12-16, carried and build records excluded:

| Host | Tier | Runs | Median wall | p90 wall | Packages | `-p` |
|---|---|---|---|---|---|---|
| Neve | `tier2` | 33 | 272 | 439 | 269–272 | 4 |
| Neve | `tier4` | 79 | 5 | 20 | 1–3 | 1 |
| Septim | `tier2` | 56 | 101 | 149 | 269–274 | 16 |

The 90 calls belong to 63 runs; 45 ran one call, 9 two and 9 three.
28 of the 89 `tier2` runs failed and 2 judged no code.
A failed call is followed by a fixer's change and a second whole-tree call.
Slot waits added 1,738 s over Neve's 112 finalize tier runs, about 15 s a run.

Whole-tree `tier2` passes per day, median wall and the median sum and maximum of the per-package elapsed times:

| Day | Host | Runs | Wall | Package-seconds | Longest package |
|---|---|---|---|---|---|
| 12-07 | Neve | 3 | 206 | 630 | 80 |
| 12-07 | Septim | 28 | 104 | 763 | 56 |
| 12-14 | Neve | 6 | 283 | 693 | 163 |
| 12-14 | Septim | 26 | 92 | 620 | 42 |
| 12-15 | Septim | 29 | 102 | 680 | 44 |
| 12-16 | Neve | 18 | 290 | 826 | 152 |
| 12-16 | Septim | 11 | 101 | 698 | 49 |

On Septim, wall is about the longest package plus 50 s;
at `-p=16` the package-seconds spread over 16 processes come to about 40 to 45 s,
so build, vet and the tail make up the rest.
On Neve, package-seconds over 4 is already 200 s, which sets most of its wall.

### The packages that take the time

Mean `elapsed_seconds` per package over the whole-tree finalize `tier2` runs of 2026-12-15 to 2026-12-16,
30 on Neve and 53 on Septim:

| Package | Neve | Septim |
|---|---|---|
| `internal/creelcli` | 172 | 44 |
| `internal/fabricengine` | 91 | 22 |
| `internal/gatecli` | 53 | 49 |
| `internal/loomcli` | 49 | 50 |
| `internal/farmserve` | 34 | 48 |
| `internal/fabriccli` | 27 | 32 |
| `internal/battencli` | 24 | 34 |
| `internal/viewcli` | 18 | 17 |
| All packages | 879 | 812 |

The ten slowest packages hold 57 % of Neve's package time and 40 % of Septim's.

### Tests Neve runs and Septim skips

In the newest Neve and Septim logs, 32 top-level tests that passed on Neve were skipped on Septim.
They took 195 s of Neve's package time.
They need the Landlock ABI that Septim's WSL2 kernel lacks, map subordinate ids that a farm run may not map,
or use a toolchain the farm run lacks.
The largest are `TestSmokeTentedCallerReachesTheHostOnlyThroughTheBroker` (56 s, `internal/creelcli`),
`TestHostMerge_StepsActOnTheOwnBranchOnly` (31 s, `internal/fabricengine`)
and `TestAnOwnUserRunnerTakesRunsOverThePeerLink` (30 s, `internal/gatecli`).
Over the last eight logs of each host, the tented smoke tests in `internal/creelcli` took 65 to 104 s each on Neve.
So `internal/creelcli` and `internal/fabricengine` are Neve's two slowest packages for a reason Septim does not share:
they run tests there that Septim skips.
A finalize call on Septim never runs these tests.

## 2. Why calls run on Neve

| Day | Finalize on Septim | Finalize on Neve | Cause on Neve |
|---|---|---|---|
| 12-11 | 124 | 82 | farm not connected, listener draining, or `--host local` |
| 12-13 | 42 | 4 | farm not connected |
| 12-14 | 48 | 9 | farm not connected, lease refused, listener draining |
| 12-15 | 37 | 2 | farm not connected |
| 12-16 | 19 | 31 | this machine approves no peer, or farm not connected |

Every Neve run of 2026-12-15 to 2026-12-16 names a farm it could not reach as its placement cause.
None was weighed against a reachable farm and kept here.
From about 08:00 to 17:00 UTC on 2026-12-16, every finalize `tier2` run was on Neve;
from 09:00 UTC its cause names a machine that approves no peer, so no tier run leaves it.
Septim took the runs again from 17:00 UTC.

## 3. Webster

The webster key runs `tier1`, which covers `tier0`, over the diff scope: the packages the change reaches from its base.

| Host | Runs | Median | Mean | Range |
|---|---|---|---|---|
| Neve | 6 | 172 | 189 | 138–301 |
| Septim | 10 | 66 | 75 | 61–109 |

All 16 are from two runs, `peer-link-core` with 14 calls (13 failed) and `peer-ssh-entry-link` with 2.
Every Neve run names an unreachable farm as its placement cause, as in section 2;
it ran at `-p=4` against Septim's `-p=16`, over the same 271 packages.
Nothing in the webster key itself makes Neve slower.

The diff scope reached the whole tree.
Of the 40 webster `tier1` records with a computed scope since 2026-12-04, 24 reached 250 packages or more;
24 of the 25 since 2026-12-14 reached 262 to 271.
The cause is in the import graph.
273 of the 274 tested packages import `internal/testkit/tmuxkit` from their tests.
Its production closure holds 12 more packages under `internal/`:
`agentname`, `dotgit`, `fswatch`, `fsx`, `lock`, `logger`, `lymcwd`, `lymdirs`, `lymtemp`, `proc`, `weftname`
and `testkit/tiergate`.
A change to any of these 13 packages, or to `go.mod` or `go.sum`, reaches every tested package.
110 of the 698 landings since 2026-12-01 did so, 69 of them touching `internal/lymdirs`.
`peer-link-core` changed `go.mod`;
`peer-ssh-entry-link`, `release-sign-install` and `farm-release-swap` changed `internal/lymdirs`.

## 4. The two ways to cut finalize

### A. Run only the packages the change reaches

This was built and taken back.
`5199821a0` narrowed every finalize tier to the merge-base diff on 2026-12-11.
`0e2c54489` restored the whole-tree `tier1` and `tier2` the same day, keeping `tier0`'s narrowing:
a failure the reach analysis misses must stop the landing, not surface later on the main branch.
[run-time-savings-study](run-time-savings-study.md) records that decline in its outcome.

Time: the narrowed `tier2` runs of 2026-12-03 to 2026-12-11 took a median of 82 s on Septim, over 13 runs,
and 136 s on Neve, over 17.
Set against the whole-tree medians of 101 s and 272 s, that is about 19 s a call on Septim and 136 s on Neve.
The runs differ in tree and day, so the figures are rough.
An estimate over the 698 landings since 2026-12-01
applies the module's current import graph to each landing's changed files.
It reaches a median of 84 % of Neve's package time and 80 % of Septim's, and a mean of 70 % and 68 %.
16 % of landings reach every package and 14 % reach a tenth of the time or less.
The build and vet steps stay whole-tree work in either case.

Risk: a change can break a test that the import graph does not link to it.
Examples are a binary-driving test reaching a change through a subcommand its own package does not import,
or a repository-scanning test away from the change.
`internal/impactset` names both gaps in its package doc.
The periodic whole-tree run would catch such a break only after it reached the main branch.

### B. Split one call across Neve and Septim

Time: no record holds a split call, so this is an estimate.
Septim spends 812 package-seconds in about 101 s, and Neve 879 in about 272 s.
A split balanced by these rates could move about a quarter of the package time to Neve.
Septim's longest package, about 49 s, and its share of the build stay on its path.
That puts a split call near 75 to 85 s on Septim's figures, a saving of about 15 to 25 s a call.
With the farm down there is no split, and the call runs on Neve at 272 s as now.

Risk: none to coverage, since every package still runs.
The 32 tests Septim skips would go to Neve's share, so a split call runs tests a Septim-only call leaves out.
The costs are in building it:
two tree transfers and two builds a call, a merge of two hosts' results into one verdict,
a call that fails when either machine fails,
and Neve's gate slots taken from the agents' own calls on that machine.
The farm layer is being moved and reworked by changes in flight,
so the split would land on a layer still moving.

### Recommendation

Of the two, take **B**.
A trades a correctness check the hub chose to keep for about 19 s a call on Septim;
B saves about as much on Septim, keeps the whole tree, and brings back the Landlock tests that farm calls now skip.

Neither is the largest step.
Placement is: a call on Septim takes 101 s, one on Neve 272 s.
Since 2026-12-15 every Neve call was one the farm could not take.
Keeping the farm connected and its peer approved is worth about 170 s on each call that now falls back,
such as the 31 Neve runs of 2026-12-16.
So the order is placement first, then B.

## 5. Further steps for webster

1. **Placement**, as for finalize: webster's Neve calls are farm fallbacks, at 172 s against 66 s.
2. **Neve's fallback parallelism.**
   Neve has 12 threads and two gate slots, and each run is held to `-p=4` and `GOMAXPROCS=4`.
   No record holds a Neve run at a higher `-p`, so the gain is unmeasured;
   the cost is CPU taken from the agent sessions on the same machine.
3. **The `tmuxkit` closure.**
   While every test imports `internal/testkit/tmuxkit`,
   a change to one of its 13 packages runs the whole tree under any diff scope.
   Cutting what `tmuxkit` imports would let such a change reach fewer packages.
   The risk is the one in 4.A:
   a package whose `TestMain` uses `tmuxkit` can still break on a change the cut graph no longer links to it.
4. **Repeated whole-tree calls.**
   `peer-link-core` made 14 webster calls, 13 of them failed, each over 271 packages.
   This study did not look at what those failures were, so it proposes no change here.

## Open points

- The coverage gap: a finalize call on Septim skips the 32 tests in section 1,
  and nothing runs them before a landing unless the call falls back to Neve.
- The estimates in 4.B and the gain in 5.2 are unmeasured;
  each needs runs that this study did not make.

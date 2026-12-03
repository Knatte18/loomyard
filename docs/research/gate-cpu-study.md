# What uses the CPU in gate runs, and how to cut test time

```yaml
date: 2026-11-30
commit: 5d2c08d60
by: gate-cpu-study, darn writer on claude-sonnet-5-5
status: acted-on
outcome: >-
  `-parallel=12` (`4c3419960`, `gate-test-parallel-12`),
  a tier0 result cache (`c8da29a65`, `tier-result-cache-back`),
  a narrower Finalize tier0 (`4dc99a25d`, `finalize-tier0-merged-scope`)
  and test and service cuts landed;
  one link per call is still open.
```

A measurement report: it records one analysis on 2026-11-30 and is not kept current.
Dates are 2026, times are seconds unless a column says otherwise, and clock times are local (UTC+1).
It follows [darn-slowdown-study](darn-slowdown-study.md).

## Result

- **CPU.** Gate runs are the largest user: 68 % of the busy CPU in a sampled five minutes.
  The hub's long-lived services took 12 % and agent sessions 10 %.
  A third of all CPU time is kernel time, with about 1 200 processes and threads created per second.
- **The W44 to W45 jump** has several causes.
  Three commits of 11-01 to 11-03 account for much of it:
  tiers 0 and 2 lost their test result cache, a failed verify pass began to hold a fixer agent and a rerun,
  and fewer verify passes could reuse a green run.
  Longer waiting outside the tier runs is the rest.
- **A run now costs more CPU** mainly because no test result is cached since 11-08,
  so every run links and executes every package in its scope, and the module has a third more tests and packages.
- **Build cache sharing already works.**
  A worktree that had never built compiled nothing: all 654 build and 647 vet actions came from the shared cache.
- **The cheapest cut found** is to let more tests of one package run at once.
  `-parallel=12` took a five-package tier1 run from 116 to 86 s, in two pairs of runs on a loaded machine.

## What uses the CPU

The machine has 12 CPUs.

### By the number of tier runs

505 ten-minute `sysstat` samples from 11-21 to 11-30, against the tier runs holding a slot during each.
Gate run records name tier runs only, so other slot holders count as no run.

| Tier runs at once, mean | Samples | CPU busy | of which kernel | Load, 1 min | Processes and threads per second |
| --- | --- | --- | --- | --- | --- |
| none | 35 | 29 % | 8 % | 17.1 | 57 |
| under 1 | 140 | 42 % | 10 % | 10.7 | 682 |
| 1 to 2 | 176 | 79 % | 20 % | 23.9 | 1 284 |
| 2 to 3 | 104 | 92 % | 25 % | 35.6 | 1 491 |
| 3 or more | 50 | 98 % | 26 % | 53.8 | 1 566 |

Two tier runs at once fill the machine.
The load of the "none" row is high for its busy share; it was not traced.

### By control group

One sample of every control group's CPU counter, 278 s from 18:05, with one or two slots held.
It holds 2 539 CPU-seconds, 9.1 CPUs on average, with 830 of them in the kernel.
The mean run queue was 18.

| Control group | CPU-seconds | Share |
| --- | --- | --- |
| Gate tier and build shells (transient scopes) | 1 736 | 68 % |
| The hub's tmux server and the services under it | 293 | 12 % |
| Agent panes (agents and their tool calls) | 261 | 10 % |
| Other terminals | 84 | 3 % |
| Desktop session and apps | 26 | 1 % |
| Other, kernel threads included | 139 | 5 % |

One tier1 run, a `go vet ./... && go test` call, took 527 CPU-seconds in the 86 s it was seen: about 6 CPUs.

### By process

One `pidstat` sample every 10 s, 280 s from 17:59.
The machine was 50 % busy, 1 683 CPU-seconds.
`pidstat` saw 620 of them; the other 63 % went to processes that started and ended between two samples,
which is where `git`, the compiler, the linker and short test binaries run.

| Processes seen | CPU-seconds | Largest within |
| --- | --- | --- |
| `lym` outside test binaries | 210 | `loom step` 77, `beam dobby` 40, `batten overview` 34, `creel daemon` 16 |
| Test binaries | 147 | `fabricengine` 65, `loomcli` 34 |
| Agent sessions | 147 | |
| Desktop | 41 | |
| `tmux` | 25 | |

One `lym loom step` process ran at 100 to 126 % of a CPU for about 50 s.

### Build and test cache per worktree

- Every worktree uses one `GOCACHE`, `~/.cache/go-build`, and one module cache.
  The tiers' `-trimpath` makes the entries match across worktrees.
- The build cache held 221 GB on 11-30. Commit `d6bf845b0` (11-29) added a one-day trim to `lym cleanup`.
- No tier run keeps or reads a test result since `89b5434fc` (11-08).
- A test binary is never cached, so each tier run links every package in its scope again.
  The five binaries measured cost 0.8 to 2.0 CPU-seconds each to link, 5.3 to 6.7 per run.

## The W44 to W45 jump

The earlier study measured a mean `Darn-Write` verify pass of 2.3 minutes in W44 and 7.0 in W45.
Gate run records start on 11-16.
This reading uses the trace logs and verify logs in the Bolt log archive, which start on 10-31,
and the verify spans in each run's status history, which start on 10-27.

### The mean pass

`Darn-Write` verify spans under an hour.
A pass under 20 s reused a green run.

| Week | Passes | Under 20 s | Mean, all | Mean of 20 s or more |
| --- | --- | --- | --- | --- |
| W44 | 230 | 42 % | 129 | 220 |
| W45 | 302 | 20 % | 350 | 438 |

Passes of 20 s or more whose tier runs are in the logs, split by whether a tier run failed.
"Outside" is the span less its tier runs.

| Week | Passes | Count | Mean span | Tier runs | Outside |
| --- | --- | --- | --- | --- | --- |
| W44 (10-31 and 11-01) | no failure | 48 | 220 | 187 | 33 |
| W44 (10-31 and 11-01) | with a failure | 4 | 133 | 100 | 33 |
| W45 | no failure | 123 | 326 | 233 | 92 |
| W45 | with a failure | 32 | 934 | 458 | 476 |

So the mean rose for three reasons.

1. **Fewer reused passes**, 42 % to 20 %.
   At W44's share, W45's mean would have been about 255 s rather than 350.
   `5abbc19f9` (11-03) told the darn writer to run no gate call,
   so the verify gate no longer finds the writer's green run.
   This is the weakest of the three: 10-27 alone had 75 % short passes, W44 without that day had 32 %,
   and the daily share moves between 8 and 40 % afterwards.
2. **Failed passes got long**, and became more common (8 % to 21 % of the logged passes; W44 has only four).
   Since `a9536680b` (11-02) a failed `verify` gate spawns a fixer agent and reruns inside the same span.
   Before it, the writer fixed the failure in its own session, outside any span.
   With `5abbc19f9`, failures the writer used to find itself also land here.
3. **Passing passes got slower**, 220 to 326 s: 46 s in the tier runs and 59 s outside them.
   The tier part is the lost result cache, below.
   The outside part is most likely waiting for a slot, as the runs in flight rose from 2.1 to 3.3;
   no record of that time exists before 11-16.

### Commit `6c5727df0`: one test binary per package

**Found: it explains part of the tier time, not the whole jump.**

Before it, a build tag chose each test's tier, so the tiers built different binaries.
Since it (11-01 19:17, with the `gate.yaml` edit at 19:31), the tiers share one binary and `LYM_TEST_TIER` chooses.
Verify-log runs with at least 40 package results:

| Day | tier0 median wall | tier0 cached of results | tier1 cached | tier2 cached | tier2 median wall |
| --- | --- | --- | --- | --- | --- |
| 10-31 | 10 | 88 of 123 | 93 of 119 | 109 of 119 | 57 |
| 11-01 (mixed) | 20 | 70 of 123 | 72 of 123 | 91 of 123 | 63 |
| 11-02 | 38 | 28 of 122 | 71 of 120 | 16 of 121 | 78 |
| 11-03 | 44 | 23 of 124 | 80 of 124 | 22 of 124 | 73 |
| 11-05 | 39 | 18 of 129 | 82 of 129 | 16 of 130 | 63 |
| 11-07 | 37 | 18 of 126 | 78 of 123 | 17 of 129 | 66 |
| 11-08 (`-count=1` lands) | 25 | 3 of 137 | 1 of 59 | | |

Why tier0 and tier2 lost the cache and tier1 mostly kept it:
Go stores the list of files and environment variables a test read under the binary and its arguments alone
(`tryCacheWithID` in `cmd/go/internal/test`).
tier0 and tier2 pass the same arguments, so each overwrites the other's list and the next lookup misses.
tier1's command sets its own `-timeout=20m`, which gives it its own entry.
The data match this reading; no run was made to prove it.

A lost result also costs the link: Go skips linking a binary whose cached result still holds.

**Ruled out as large causes:**

- The `TestMain` files that now run in every tier.
  Over 185 packages seen on both sides, the median uncached package times of tier0 sum to 35 s before and 47 s after,
  which is about 3 s of wall at `-p=4`, skipped tests and larger binaries included.
- The hand edit of `gate.yaml` after landing.
  It removed `-tags` and replaced four per-tag `go vet` calls with one, which is less work.
- The Go toolchain.
  Go went from 1.26.0 to 1.26.8 on 10-16, before W44, and `go.mod` changed no `go` or `toolchain` line afterwards.

**Not decidable from the records:** how much of the larger binaries' link time shows in the tier walls,
since no action graph of that time exists.

**Other gate, testkit and config changes of 11-01 to 11-03:**

| Commit or edit | Change | Part in the jump |
| --- | --- | --- |
| `3a8b8612f` (11-01) | One failure report lists every failure | none seen |
| `2ce33ae80` (11-01) | A long gate call answers before the agent's cache lifetime | none on verify spans seen |
| `6c5727df0` (11-01), `gate.yaml` 11-01 18:24 and 19:31 | One binary per package, `LYM_TEST_TIER`; the only `testkit` change | above |
| `70956a7cc` (11-02) | A tier's `go test` timeout comes from config | none seen |
| `gate.yaml` 11-02 16:33 | Keys moved under `gate` | none seen |
| `a9536680b` (11-02) | A cold fixer inside the writer's gate | cause 2 |
| `5abbc19f9` (11-03) | The darn writer runs no gate | causes 1 and 2 |
| `db24f2643` (11-03) | A tier ends when its shell exits | none seen |

## Why a run costs more CPU now

1. **No test result cache.**
   On 10-31, 72 to 92 % of the package results in a tier were cached; since 11-08 none is.
   `89b5434fc` turned the cache off because the logs of hub-building tests grew it to about 750 GB.
   Its message says no cached result was ever reused; the verify logs of 11-02 to 11-07 show 10 to 65 % reused.
   Tier walls show no clear step on 11-08, as scope and load changed in the same days.
2. **More tests.** Main held these:

   | Date | Test functions | Packages with tests | Lines of test files |
   | --- | --- | --- | --- |
   | 10-26 | 4 836 | 176 | 419 000 |
   | 11-02 | 5 164 | 188 | 465 000 |
   | 11-09 | 5 544 | 199 | 527 000 |
   | 11-16 | 5 731 | 204 | 547 000 |
   | 11-23 | 6 190 | 220 | 601 000 |
   | 11-30 | 6 493 | 235 | 637 000 |

3. **One package linked once per tier.** From 11-26 to 11-30, 218 000 packages were launched,
   24 % of them repeats of a package another tier of the same call had launched.
4. **More tier runs per run**, 19.4 to 25.7 from W47 to W48 (earlier study).

Compiling is not among them on an unchanged package, and neither is `go vet`, both being cached.

## Why a run alone got slower

Tier1 runs of at least 40 packages with under a quarter of another tier run beside them, by day:

| Days | Runs | Median wall | CPU busy | Load |
| --- | --- | --- | --- | --- |
| 11-21 to 11-22 | 58 | 86 to 90 | 52 % | 11 to 12 |
| 11-23 | 31 | 99 | 67 % | 21 |
| 11-26 to 11-27 | 60 | 97 to 99 | 54 to 55 % | 11 to 12 |
| 11-28 to 11-30 | 24 | 115 to 133 | 69 to 79 % | 16 to 18 |

"Alone" in the gate is not alone on the machine: agents, services and other slot holders kept it over half busy.

- **`internal/fabricengine` is the wall.** It is 80 % of the wall of the median tier1 run that holds it.
  Alone, its median went from 41 to 48 s (11-17, 11-18) to 65 to 68 s (11-23 to 11-27) and 81 to 93 s (11-28 to 11-30).
  Its tier1 tests went from 411 to 464 between 11-17 and 11-26; `57015a52c` (11-21) and `2722a66ef` (11-23) added some.
  It is sensitive to load, and one earlier day, 11-19, already read 91 s.
- **`GOMAXPROCS`** was set to 6 on 11-28 and 4 on 11-29, which also caps how many tests of a package run at once.
  The measured runs below show the cap matters.
- **Low priority.** Gate shells run at nice 10 since `30f084dd9` (11-29)
  and in scopes with CPU weight 1, against 100 for agent panes, since `60b6d2996` (11-30).
  Both make a run yield to other work. Their effect was not measured.

## Measured gate runs

Six tier1 runs of one set: `fabricengine`, `loomcli`, `reedcli`, `webstercli` and `pairteardown`,
one at a time from 18:11, each with `-- -debug-actiongraph=<file>` and the flag shown.
The hub had 2 slots, `-p=4` and `GOMAXPROCS=4`.
No call added a guard-test step, and all passed with 2 081 tests passed and 565 skipped.

| Call | Flag | Slot wait | Run time | `fabricengine` | `loomcli` | Other tier runs beside it | Load after |
| --- | --- | --- | --- | --- | --- | --- | --- |
| 1 | none | 2 | 121 | 115 | 50 | tier1 120 s | 22 |
| 2 | `-parallel=12` | 24 | 74 | 67 | 23 | tier2 58 s, tier0 8 s, tier1 5 s | 20 |
| 3 | none | 2 | 112 | 105 | 45 | tier1 56 s, tier0 52 s | 16 |
| 4 | `-parallel=12` | 60 | 98 | 92 | 43 | tier1 70 s, tier0 26 s | 22 |
| 5 | `-p=1` | 8 | 152 | 92 | 36 | tier1 110 s, tier0 39 s | 17 |
| 6 | `-vet=off` | 84 | 104 | 100 | 48 | tier0 85 s | 19 |

"Other tier runs" gives each other holder's seconds of overlap; each call had about one slot held beside it.

- **Cache:** no call compiled or vetted anything, from the first one on.
  At `-p=4` the test binaries started 1 to 6 s into `go test`, the links included.
- **`-parallel=12`:** both of its runs beat both runs without it. The spread within each pair is large.
- **`-p=1`:** slower, since the packages queue behind `fabricengine`.
- **`-vet=off`:** no saving shown. The call ran 8 to 17 s under the two plain runs, which differ by 9 s,
  but no call ran a vet action at all, all being cached.
  The tier's own `go vet` and the build checks took the 4 to 7 s of run time outside `go test`'s actions.

## What to do

Ranked by the time or CPU saved against the work.
Slot-hours are of 11-26 to 11-30, when all tier runs held 112 slot-hours:
tier0 31, tier1 62, tier2 18; `Finalize` 31, other verify keys 52, Webster 17, agents' own calls 11.
Each row is a proposal for a note; none is filed.
The slot count and skipping `Finalize`'s gate on an already verified tree are separate work under way,
and this list leaves them out.

| Rank | Proposed note | Saves | Work |
| --- | --- | --- | --- |
| 1 | Run more tests of a package at once in tier1 and tier2 | up to about 14 slot-hours | config |
| 2 | Cut `fabricengine`'s slowest tests | part of 54 slot-hours | small to medium |
| 3 | Give tier0 its result cache back | part of 31 slot-hours, and links | medium |
| 4 | Narrow `Finalize`'s tier0 | part of 7.7 slot-hours | small to medium |
| 5 | Profile the CPU of the hub's services | up to 12 % of busy CPU | small to look, unknown to fix |
| 6 | Link each test binary once per call | 24 % of launches | large |
| 7 | Replace waits in the slow tmux tests | wall of tier2 | medium |

1. **Test parallelism.**
   Add `-parallel=12` to the tier1 and tier2 commands, a hub config edit.
   The 26 % cut on the measured set, applied to the 54 slot-hours of tier1 runs holding `fabricengine`,
   gives about 14 slot-hours; other package sets will gain less.
   Check first: flaky tests, tier2, and the effect on runs beside it, since total CPU per run was not measured.
2. **`fabricengine`.**
   `TestAnchorChange` alone took 44 s in call 1 and 22 s in call 2, against 9 s for the next test.
   Split it into parallel rows and cut git spawns in the serial tests.
   Splitting the slow packages is already proposed; this figure adds to that proposal.
   The other much-launched packages are not tier1's wall: beside `fabricengine`, `loomcli` took 23 to 50 s
   and `reedcli`, `webstercli` and `pairteardown` under 12 s each.
   `loomcli` is tier2's wall, at 81 s at the median from 11-26.
3. **tier0 result cache.**
   Let a tier opt out of `-count=1` and give each tier its own arguments, so tiers stop overwriting each other.
   tier0 tests build few hubs, so their logs should stay small; measure the cache growth before keeping it.
   On 10-31 a tier0 run of about 120 packages took 10 s at the median.
   One of 214 packages with no run beside it now takes 43 s,
   of which the packages' own times, 4 at a time, explain about 16 s.
4. **`Finalize` tier0.**
   It runs all 217 packages, 104 s at the median.
   Run only the packages the merged diff reaches, and keep the whole set for upkeep.
   This trades a check for time and needs the operator's call.
5. **Hub services.**
   Find what `lym loom step` computes at a full CPU, and what `beam dobby`, `batten overview` and `creel daemon`
   spend while idle.
   The figures come from single five-minute windows.
6. **One link per call.**
   Run a call's tiers in one `go test` (`LYM_TEST_TIER` accepts a range) or build the binaries once.
   At 0.2 to 1.2 CPU-seconds a link, the 52 000 repeated launches cost 3 to 18 CPU-hours in five days, an estimate.
   It changes how tiers are timed, capped and reported.
7. **Waiting tests.**
   `TestSmokeStatusStrandAcrossDriverSeeds` took 35 s and `TestSmokeTeardown` 31 s on average in six recent tier2 runs.
   The records hold no CPU time per test, so the share spent waiting is not measured.

Not worth doing:

- Sharing the build cache across worktrees: it is already shared.
- `-p=1` or `-vet=off`: measured above, no gain.
- Fewer agent gate calls: 11 of 112 slot-hours, with a 16 s median tier1 call.

## Method

- Tier runs before 11-16: the `spawning tier command` and `tier command ended` trace lines
  under `_bolt/.lym/log-archive/` and `_bolt/.lym/logs/`.
- Package results and caching: the `ok` lines of the archived `verify-*.log` files,
  assigned to the tier whose summary line follows them.
- Verify spans: `gate_spans` in `status.json` at the archive tags.
- Tier runs from 11-16: the records in `_bolt/.lym/gate/runs/`.
- Machine: `/var/log/sysstat`, one control-group sample and one `pidstat` sample.
- Config history: `git log` of `_bolt/_lym/config/gate.yaml`.
- Weeks are ISO weeks; W44 starts on 10-26.
- The only tests run were the six calls above.

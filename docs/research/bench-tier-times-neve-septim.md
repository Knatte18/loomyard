# Whole-tree gate tier times on Neve and Septim

```yaml
date: 2026-12-19
commit: 0ff86b5f2
by: bench-tier-times-neve-septim, darn writer on claude-sonnet-5-5
status: open
outcome: >-
  open; what is left is that neither `lym gate report` nor `lym gate status` shows Septim's load for an ordinary farm run:
  a busy share is measured only when a run is repeated for its time budget.
  The other findings are done or overtaken by later test cuts.
```

How long each gate tier takes over the whole tree, on Neve alone and on Septim's farm,
and whether that is lower than before the gate-speed work.
Septim figures are farm runs started from Neve.

## Answer

Tier 0 and tier 1 were timed on both hosts.
Tier 2 has a figure for Neve only, from an earlier study's call; `lym gate report` shows none for Septim.
Whether the tiers are lower than before is mostly unanswered:
`lym gate report` does not hold what that needs, as [What the report lacks](#what-the-report-lacks) lists.
The one comparison it allows, tier 1 on Neve, is higher now: 217.9 s against 167.2 s.

## Method

Tier 0 and tier 1 were each called once per host, one call at a time, on a machine that was not quiet:

```
lym gate test --tier <0|1> --all --no-carry --host <local|farm>
```

`--all` is needed: without it a tier call runs only the diff scope.
All four calls passed with no failed test.
Neither farm call fell back to Neve or ran throttled.
Tier 2 was not called, since a whole-tree tier 2 call is refused to an agent.

The four calls, all on 2026-12-19:

| Tier | Host | Call |
|---|---|---|
| 0 | Neve | `1797670999586037081-1273646` |
| 1 | Neve | `1797671088970312750-1295305` |
| 0 | Septim | `1797671313115889560-1481411` |
| 1 | Septim | `1797671498105130922-1532627` |

The figures come from `lym gate report`, the run record of each call, which the report reads,
the output of the four calls, and `uptime` and `lym gate status` run beside them.
The tier 2 figures on Neve come from a run record
and from the study `neve-gate-parallelism-bench`.

## Figures

Wall seconds are the tier run's own, without the wait before it.
Tests run are passed plus failed.
CPU seconds of tier 0 and tier 1 are the user plus system time of `package_costs`, summed over packages.
Neve's come from each call's run record, and Septim's from `package_costs` in the report,
whose sums equal those of the two farm run records.

| Tier | Host | Wall s | Tests run | CPU s |
|---|---|---|---|---|
| 0 | Neve | 84.9 | 41206 | 159.5 |
| 0 | Septim | 96.8 | 41206 | 139.6 |
| 1 | Neve | 217.9 | 45751 | 1144.2 |
| 1 | Septim | 160.9 | 45696 | 826.9 |
| 2 | Neve | 559.3 | 44527 | 1275.9 |
| 2 | Septim | not available | not available | not available |

Septim's tier 1 call discovered 54 tests fewer and ran 55 fewer than Neve's over the same tree.
Its counts include the tests run again on Neve,
and the cause of the gap is not established, since the run records hold no test count per package.

The tier 2 row on Neve is call `1797577544435432428-1782551` of 2026-12-18, at commit `b9ef024ac`,
run with `-p=4 -cpu=4`, Neve's default parallelism.
It ran beside seven other runs at a load average of 37.7 to 66.8, and one of its tests failed.
Its wall time comes from the run record,
since the report's `neve-gate-parallelism-bench` row sums that study's calls (3 tier runs, 1518.9 s).
Its CPU time is that study's figure, summed from the cost lines the test binaries print,
and leaves out `go vet` and the compiles.

Septim's tier 2 is not available from the report:
a `finalize` row names no tier, so a Septim row with one tier run cannot be told apart by tier.
Run records do name the tier, and they hold whole-tree tier 2 times of `finalize` runs on Septim.
Those runs skip some tests by name, and this study did not read them into the table.

### Load during the calls

For the tier 0 and tier 1 calls,
the other runs are those `lym gate status` showed as holding a slot on the host just before the call.
A run that started or ended during such a call is not counted.
The tier 2 row gives the runs in flight and the load sampled during the call.

| Tier | Host | Other runs | Load average |
|---|---|---|---|
| 0 | Neve | one tier 0 run | 11.08, 13.43, 13.03 before; 19.29, 15.99, 13.99 after |
| 1 | Neve | none | 18.06, 15.79, 13.94 before; 15.66, 18.09, 15.40 after |
| 0 | Septim | one tier 2 run and one tier 0 run, of 8 slots | not available |
| 1 | Septim | one tier 1 run and one tier 0 run, of 8 slots | not available |
| 2 | Neve | seven runs | 37.7 to 66.8 during the call |

The load averages before and after a call are over 1, 5 and 15 minutes, and those during it over 1 minute.

### Time beyond the tier run

- The Septim tier 0 call waited 84.6 s while the farm listener was replaced after a new `lym` binary.
  The farm's release changed during that call, so its run may have started colder than usual; this was not measured.
- Both farm calls ran the tests the farm skipped again on Neve, outside the wall time above:
  30 tests at tier 0 and 139 at tier 1.
- Farm runs built with `-p=16` and local runs with `-p=4`.

## Comparison with whole-tree calls before 2026-12-16

The earlier calls that time one tier over the whole tree are the report's rows of gate key `tiers <n> all`.
Before 2026-12-16 there is one:

| Tier | Host | Record | Wall s | Tests discovered |
|---|---|---|---|---|
| 1 | Neve | call `1796715560950226260-2490917`, 2026-12-08 | 167.2 | 42456 |
| 1 | Neve | call `1797671088970312750-1295305`, 2026-12-19 | 217.9 | 45912 |

The comparison is weak:

- Each side is one run.
- The load during the earlier call is unknown, and the new one ran at a load average of 16 to 18 on 12 threads.
- The tree grew by about 8 % in discovered tests.
- The new call vets and tests the `lymnet` module in a second `go` command, as the two run records' commands show.
  The earlier call had one command,
  which tested part of that code in packages of the main module, such as `farmlisten` and `farmwire`.

## What the report lacks

- **A single `finalize` run.**
  A `finalize` row totals every tier run of one slug and host, so no tier's wall time can be read from it.
  This leaves out Septim's tier 2 figure and every earlier `finalize` record.
- **CPU seconds per run.**
  The report's `package_costs` keeps only the newest cost of each package and tier,
  so the later farm runs replaced the CPU times of the Neve runs there.
  Each run record still holds its own.
- **Load.** It holds no load average and no list of the runs beside a run.

## Findings that ask for a decision

1. **The report cannot answer the question.**
   Comparing tier times across a change needs each run's tier, host, wall and CPU seconds listed by `lym gate report`.
2. **Tier 1 on Neve took 30 % longer than on 2026-12-08**, on one run each, with 8 % more tests.
   A repeat on a quiet machine would show whether this is load.
   The new call also runs the `lymnet` module in a second command;
   how much of that command's time is new work was not measured.
3. **The tier 1 call on Neve reported packages over their limits.**
   `internal/farmlive` took 78.8 s and `internal/gatecli` 77.0 s against a 60 s budget,
   and `cmd/lym` used 67.4 CPU seconds against a baseline of 17.2.
4. **Septim's load average cannot be read through `lym`**, so a farm timing cannot state the load it ran under.

# What stops or slows a run in a C# repository

```yaml
date: 2026-12-25
commit: 357105926
by: csharp-run-trial, darn writer on claude-sonnet-5-6
status: acted-on
outcome: >-
  every report over landed runs now reads the runs of a hub anchored in a subdirectory (`report-subdirectory-anchor`);
  a gate call naming several .NET test projects now runs each of them,
  and a tier run that fails before any test runs names its log's last error line (`dotnet-gate-several-projects`).
```

No run stopped.
All five runs landed on the sandbox hub `cs`, each in 5 to 6 minutes, with no resume, no retried step and no halt.
The run path works for C#.
The faults are around it: no cost, timing or landed-runs report can read a `cs` run,
and a gate call naming two .NET test projects fails without saying why.

## Setup

- `cs` is a C# hub whose solution and anchor are in `dotnet/`, at `a751c9b` when the trial began.
- The installed `lym` was built from `eee484f0c`; the code places named below were read at `357105926`.
- Every run used the `darn` recipe with its default profile, `light`, and the default models.
- The first run ran alone.
  The other four were released in one call, at 19:33:19.
- `cs` allows 3 runs at once (`beam.max_runs`), so it was raised to 4 for the trial and unset afterwards.
- Times are local (CET).

The tasks:

| run | task | lines added, deleted | landed as |
| --- | --- | --- | --- |
| A | `scrub-sentence-end`: a bug in one class, with a test that fails first | 3, 1 | `ff0ed4f` |
| B | `quantity-value-in`: a new `Quantity.ValueIn`, used from the hydraulics project | 20, 6 | `85ec39c` |
| C | `rename-pipe-flow-result`: a public record renamed across projects | 6, 6 | `6dcfba7` |
| D | `slow-units-test-project`: a new NUnit test project for the slow test | 53, 15 | `dd08107` |
| E | `add-cubic-metre-per-hour`: a new unit, which breaks a test that counts the units | 8, 6 | `0e68914` |

Run D reads "a NuGet package the hub already has" as the NUnit packages the other test projects reference.
Run E was meant to fail an existing test in its first version, and it did not:
the writer read the counting test and raised its count in the same step.
So the trial says nothing about how a C# run recovers from a failing test.

## Time per row

Seconds, from each run's status history.

| row | A | B | C | D | E |
| --- | --- | --- | --- | --- | --- |
| Preflight, Record-Write, Drift-Baseline | 1 | 0 | 0 | 0 | 0 |
| Drift-Await | 8 | 8 | 3 | 3 | 3 |
| Drift-Expect | 15 | 17 | 14 | 13 | 15 |
| Darn-Write | 55 | 53 | 63 | 75 | 63 |
| Drift-Verify | 54 | 48 | 54 | 52 | 50 |
| Code-Review, its four rows together | 150 | 133 | 129 | 140 | 131 |
| Drift-Recheck | 1 | 0 | 0 | 0 | 0 |
| Describe | 44 | 36 | 31 | 33 | 24 |
| PR-Review | 0 | 1 | 0 | 0 | 1 |
| Finalize | 21 | 17 | 15 | 40 | 44 |
| whole run | 352 | 315 | 314 | 363 | 336 |
| release to first row | 24 | 37 | 128 | 83 | 112 |

The Code-Review row is its bouncer, review and fix steps; no run had a second review round.
Finalize was longer in D and E because they waited for the landing batch:
C, D and E landed together on one landing gate, started at 19:40:34;
their Finalize rows ended at 19:40:41, 19:40:45 and 19:40:47.

## Cost per row

US dollars, from the session usage records, read from each run's archive tag.

| row | A | B | C | D | E |
| --- | --- | --- | --- | --- | --- |
| Drift-Expect, sonnet | 0.08 | 0.08 | 0.07 | 0.07 | 0.09 |
| Darn-Write, opus | 0.36 | 0.39 | 0.38 | 0.59 | 0.41 |
| Drift-Verify, opus | 0.20 | 0.19 | 0.20 | 0.23 | 0.23 |
| Code-Review bouncer, sonnet | 0.13 | 0.11 | 0.11 | 0.12 | 0.13 |
| Code-Review review, opus | 0.97 | 0.86 | 0.87 | 1.02 | 0.81 |
| Describe and its review, sonnet | 0.19 | 0.17 | 0.14 | 0.17 | 0.13 |
| whole run | 1.93 | 1.80 | 1.78 | 2.19 | 1.80 |

The review is close to half of each run.

## Gate calls

Every gate call ran on `neve`, the local machine, as `lym gate report` on `cs` records it.
None ran on the farm.
`lym gate status` on `cs` answered that no farm was connected,
while the same farm machine, `septim`, was connected to the LoomYard hub.
`cs` has `gate.farm.peers: []` and the LoomYard hub has `["septim"]`.
That is the likely cause; it was not tested.

| run | call | tests | start |
| --- | --- | --- | --- |
| A | `darn-write` | 31 | 19:27:12 |
| A | tier0 over named targets, one failure as the test-first check expects | 14 | 19:27:16 |
| A | tier0 over named targets | 31 | 19:29:50 |
| A | `code-burler-fix` | 31 | 19:30:30 |
| A | `finalize` | 151 | 19:31:43 |
| B | `darn-write` | 90 | 19:35:06 |
| B | tier0, computed scope | 90 | 19:37:16 |
| B | `code-burler-fix` | 90 | 19:37:58 |
| B | `finalize` | 151 | 19:39:01 |
| C | `darn-write` | 52 | 19:36:42 |
| C | `code-burler-fix` | 52 | 19:39:36 |
| C | `finalize`, for the batch of C, D and E | 152 | 19:40:34 |
| D | `darn-write` | 148 | 19:36:09 |
| D | tiers 0 and 1 over two test projects: failed, fault 2 | 0 | 19:38:47 |
| D | tiers 0 and 1, whole | 151 | 19:38:55 |
| D | `code-burler-fix`, computed scope, ran no test | 0 | 19:39:13 |
| E | `darn-write` | 91 | 19:36:26 |
| E | tier0 over one test project | 39 | 19:38:37 |
| E | `code-burler-fix` | 91 | 19:39:18 |

No tier run took more than 8 seconds of wall time, and none waited more than a second for a slot.

## Stops and what the writer had to do

There was no stop, so there is no stop text.
The writer filed and released the tasks, raised `beam.max_runs` for the four parallel runs and unset it again.
It never acted on a run.
`cs` ends with no run and no draft.

The `cs` orch had to act once in every run:
Drift-Verify sends its proposed rulings to the run's parent and waits, which took 22 to 29 seconds each time.
All five answers were "satisfied" with no finding.
A run whose parent does not answer waits up to 30 minutes there.

## Compared with a Go run

The largest `cs` run changed 68 lines, and the records hold Go runs of that size.
These are from `lym report timing` on the LoomYard hub, all with the `darn` recipe and profile `light`:

| run | lines changed | whole run | write | review | publish and finalize |
| --- | --- | --- | --- | --- | --- |
| `burler-fix-halt-no-cause`, Go | 30 | 9m45s | 3m53s | 2m37s | 3m02s |
| `burler-fix-no-review-on-resume`, Go | 68 | 23m30s, 11m39s of it active | 6m57s | 3m28s | 12m35s |
| `rewrite-worker-points`, Go | 81 | 14m29s | 3m25s | 6m15s | 4m36s |
| `beam-starts-pr-off`, Go | 135 | 21m14s | 5m35s | 12m04s | 3m21s |
| `cs` runs A to E | 4 to 68 | 5m14s to 6m03s | about 1m | about 2m15s | under 1m |

`lym report cost` gives no cost per run.
For `darn` runs with profile `light` since 2026-12-20 it gives a mean of $7.59 over 64 runs,
and a fit of $4.69 plus $0.64 per 100 changed lines.
The `cs` runs cost $1.78 to $2.19.
The repositories differ in size far more than the changes do, so none of this compares the two languages.

## Faults that need a fix, worst first

### 1. The cost, timing and landed-runs reports read no run of a hub anchored in a subdirectory

On `cs`, after five landed runs:

- `lym report cost` leaves the run out, with "the usage directory holds no run record".
- `lym report timing` reads 0 runs.
- `lym report landed` marks every run "not landed", with "the tag holds no seed" and no kept records, so `--extract` writes nothing.

The records are there: the archive tag holds `dotnet/_lym/usage/run.json` and `dotnet/_lym/shed/<slug>/seed.json`.
The readers look for them at `_lym/…` from the tree's root.
`TreeRunRels` (`internal/shedrun/paths.go:558`) and `UsageDirRel` (`internal/shedrun/usage.go:34`) return paths relative to the anchor,
and `internal/reportengine` reads them as paths relative to the tree (`runs.go:269`, `cost.go:265`).
The fault is not about C#: any hub whose anchor is below its root has it.
Everything that reads landed runs through these reports gets nothing from such a hub.

### 2. A gate call naming two .NET test projects fails and does not say why

In run D the reviewer called `lym gate test --tier 0 --tier 1` with the two test projects the change touched.
tier1 exited 1 with "no failing test or error line was read from its output".
The log held `MSB1008: Only one project can be specified`, since `dotnet test` takes one project.
The reviewer worked it out and ran the tiers over the whole solution.

Two places decide it:

- Explicit targets go into one invocation for every language (`internal/gatecli/tiers.go:376`),
  while the computed scopes of a .NET hub make one invocation per project.
- The MSBuild line never reaches the failure report:
  the .NET counter hands on no output that belongs to no test,
  since `vstestCounter.Unparsed` returns nil (`internal/gatecli/counters.go:813`),
  and `tierFailedRun` falls back to the log's last error line only for a run on the farm
  (`internal/gatecli/failurereport.go:117-122`, the condition `failed.host != ""`).

## Seen, and not traced to a fault

- The farm was not connected to `cs`, as above.
  It cost nothing here, with tiers of a few seconds, but the trial shows nothing about C# gates on the farm.
- The four runs released together started one after another, the last 128 seconds after the release, against 24 for the run alone.
- Every `lym` call on `cs` prints a warning that the hub's `shuttle.yaml` holds `shuttle.tenting`, which no loader reads.

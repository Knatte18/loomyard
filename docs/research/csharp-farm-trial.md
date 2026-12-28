# C# gates on the farm, with NuGet packages a run adds

```yaml
date: 2026-12-25
commit: 120dc8ecb
by: csharp-farm-trial, darn writer on claude-opus-5-6
status: acted-on
outcome: >-
  all five faults are acted on.
  Fault 1: a landing batch's gate now has its changes to tracked files discarded after each run.
  Faults 2 to 5 (`farm-gate-unrestored-local`):
  a gate restores an unrestored .NET project before it places the run, and a call pinned to the farm is refused when that fails;
  every gate run turns the workload update check off; a restore on the farm makes no audit;
  and a run that fails before any test lists each distinct error line.
  The effect of the audit switch is not measured.
  Decided on 2026-12-26 (`swappable-params-lens-ca1502`):
  `beam.gate_host` is `auto` for a small solution and `farm` for a large one, as `docs/languages/dotnet-hub.md` says;
  the farm's cache bound stays as it is until two hubs meet it;
  no verb reports the sending time for now;
  and a trial that needs a worktree in a sandbox hub has the orch make it.
```

Yes, the gates of real C# runs work on the farm, also when the run adds or changes NuGet packages.
Every kind of package tried restored, built and ran its tests on Septim, offline.
All four runs landed.
Three things stand in the way of relying on it:

- A landing gate that rewrites `packages.lock.json` halts the run (fault 1).
- A gate told to use the farm runs on Neve, and passes, when a project of the worktree is not restored (fault 2).
- A tier that takes 2 s on Neve took 14 to 41 s on Septim, after a wait for a slot of up to 218 s.

## Setup

- `cs` is the C# sandbox hub, at `dd08107` when the trial began.
  Its solution of eight projects lies in `dotnet/`, and tier0 and tier1 share one build, `dotnet build LymCsharp.sln -m`.
- The installed `lym` was built from `eee484f0c`; the code places below were read at `120dc8ecb`.
- The farm is Septim, with 6 slots, shared with the LoomYard hub.
- Neve's SDK is 10.0.116.
- Times are local (CET), and loads are Neve's 1-minute load average on 12 threads.
- `beam.gate_host` was `farm` and `beam.max_runs` was 4 in `cs` during the runs; both were unset afterwards.

Two things differ from the plan:

- A task session may not run `lym fabric add` or `lym fabric remove` in another hub,
  so the orch made and removed the throwaway worktree.
- Two figures are missing for every gate call: the time spent sending, and the packages sent.
  No `lym` verb reports them; they stand only in the gate's run records, which a run may not read.

## Direct gate calls

Five of the six allowed calls were made, all with `--host farm --all --no-carry`.
The fifth repeats the fourth after a restore, since the refusal's way forward ends in running the command again.

| call | tree | tier | ran on | found | passed | slot wait | wall | exit |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| 1 | unchanged | tier0 | Neve | 149 | 149 | 0 s | 1.8 s, after a 7.1 s build | 0 |
| 1 | unchanged | tier1 | Septim | 3 | 3 | 0.5 s | 18.2 s | 0 |
| 2 | a failing test | tier0 | Septim | 150 | 149 | 0.5 s | 13.5 s | 1 |
| 3 | a compile error | tier0 | Septim | 0 | 0 | 0.2 s | 14.1 s | 1 |
| 4 | a package this machine lacks | tier0 | nowhere, refused | — | — | — | — | 1 |
| 5 | the same, restored | tier0 | Septim | 149 | 149 | 90.1 s | 18.8 s | 0 |

A wall time on Septim holds the restore and the build.

| call | start | load | on the farm for the LoomYard hub, at the start |
| --- | --- | --- | --- |
| 1 | 20:56:10 | 3.2 | tier2, tier1 and tier0 of three runs |
| 2 | 20:59:12 | 6.0 | tier2 and tier1 of two runs |
| 3 | 20:59:37 | 5.0 | tier2 of one run |
| 4 | 21:00:09 | 6.4 | tier2 of two runs |
| 5 | 21:00:20 | 7.8 | tier2 of one run |

From call 2 on, the four runs in `cs` were going too.

**Call 1** started the farm listener, and Septim connected within 14 s.
tier0 still ran on Neve: `LymCsharp.Units.SlowTests` had no restore result as new as its project file.
The build on Neve restored it, so tier1 went to the farm.

**Call 2** shows the cause as well as a call on Neve would:
the report names the test and prints the assertion with its expected and actual value.

**Call 3** shows the cause:
the report prints the file, the line, the column and `error CS0029`.
The path is the farm's own, `/srv/lf/…/tree/dotnet/…`, and the report names only one error (fault 5).

**Call 4** used a package folder of the trial's own, with `Humanizer.Core` 2.14.1 restored into it and then removed.
The refusal names the package, the folder and `dotnet restore` in the worktree.
That works: the restore fetched the package, and call 5 passed on the farm.

## The runs

All four were released at 20:58:02, each with the recipe `darn` and the default profile and models.

| run | task | package | landing commit, made at | stops |
| --- | --- | --- | --- | --- |
| A | `bounded-friction-cache` | `Microsoft.Extensions.Caching.Memory` 10.0.16 | `6f35481`, 21:14:05 | none |
| B | `sqlite-solution-store` | `Microsoft.Data.Sqlite` 10.0.16 | `61fad2c`, 21:14:05 | none |
| C | `quantity-record-mapper` | `Riok.Mapperly` 4.3.1 | `a7ce81c`, 21:14:05 | none |
| D | `central-package-versions` | `NUnit` 4.3.2 to 4.6.1, central versions, lock files | `0e611b6`, 21:17:56 | one halt |

This machine's package folder lacked every one of these versions before the runs.
A uses that package in place of `MathNet.Numerics`, which has no dependencies on .NET 6 or later.

### Gate calls per run

| run | call | ran on | tests | slot wait | wall |
| --- | --- | --- | --- | --- | --- |
| A | `darn-write` | Septim | 150 | 1.4 s | 33.1 s |
| A | tier0, computed scope | Septim | 150 | 69.6 s | 34.2 s |
| A | tier0, computed scope | Septim | 150 | 110.8 s | 24.6 s |
| A | `code-burler-fix` | Neve, two invocations | 53 | 0 s | 2.3 s, after a 3.3 s build |
| B | `darn-write` | Neve, not restored | 150 | 0 s | 2.1 s, after a 4.6 s build |
| B | tier0, one test project | Septim | 80 | 11.4 s | 41.3 s |
| B | tier0, computed scope | Septim | 150 | 180.2 s | 22.0 s |
| B | `code-burler-fix` | Septim | 1 | 8.7 s | 37.8 s |
| C | `darn-write` | Neve, not restored | 152 | 0 s | crashed, then 2.0 s, after a 6.4 s build |
| C | tier0, one test project | Septim | 42 | 217.7 s | 25.0 s |
| D | `darn-write` | Septim | 149 | 8.6 s | 18.7 s |
| D | tier1 | Septim | 3 | 70.6 s | 21.0 s |
| D | tier0, computed scope | Septim | 149 | 62.8 s | 34.7 s |
| D | `code-burler-fix` | Septim | 149 | 11.9 s | 15.7 s |
| A, B, C, D | `finalize` of the four together | Septim | 0, failed | not kept | 14.8 s and 10.8 s |
| A, B, C | `finalize` of the three | tier0 on Neve, tier1 on Septim | 157 | 0.2 s | 1.8 s and 14.8 s, after a 3.9 s build |
| D | `finalize`, on the merge | Septim | 0, failed | 1.8 s | 12.6 s and 12.7 s |
| D | the check of its landing fix | Septim | 157 | not kept | 13.7 s and 2.1 s |
| D | `finalize`, after the fix | Septim | 157 | 4.1 s | 18.0 s and 2.0 s |

Two walls are tier0 and tier1.
Left out are one call per run that reused an earlier pass, and C's `code-burler-fix`, whose change reached no test.

The runs took 16 minutes from release to landing, and D 20.
Four runs released together on Neve took 5 to 6 minutes each ([the earlier trial](csharp-run-trial.md)).
The tasks differ, so the farm does not explain all of that, but each run waited 3 to 4 minutes for farm slots.

### How D met the others

The landing gate took all four runs in one batch.
Git merged them with no conflict, but the solution no longer restored:
A, B and C name a version in a project file, which central package management refuses with `NU1008`.

1. The batch gate failed on Septim at 21:14:02, and D halted.
   The run's stop text, shortened to its first and last part:

   ```text
   the task worktree could not be put back on its branch from the chain commit 9212a55…:
   … has uncommitted changes, so nothing is checked out: dotnet/src/LymCsharp.Hydraulics/packages.lock.json, …;
   way forward: clean them in the task worktree, then `lym loom resume`
   ```

2. A, B and C passed a gate of their own and landed.
3. The orch in `cs` restored the five lock files and resumed D, 30 s after the halt.
4. D merged the three in, and its gate failed on `NU1008`.
5. The landing fixer moved the three versions into `Directory.Packages.props` and wrote the lock files again (`e7ce6df`).
   The gate passed 157 of 157, and D landed.

So the conflict was found and solved, and the only help needed was for the halt.

## Which packages work on the farm

| kind | tried with | on the farm |
| --- | --- | --- |
| an ordinary package with dependencies | `Microsoft.Extensions.Caching.Memory` | works |
| a native Linux library | `Microsoft.Data.Sqlite`, whose tests open a real database | works |
| code generated at build time | `Riok.Mapperly`, with tests of the generated method | works |
| central versions and lock files, a raised test package | `NUnit` 4.6.1 | works |
| a package this machine's folder lacks | `Humanizer.Core` | refused, works after `dotnet restore` |

No kind tried fails there.
Not tried: a private feed, a package with a build tool of its own, a floating version, and a restore in locked mode.

## Faults that need a fix, worst first

### 1. A landing gate that rewrites a lock file halts the run

With `RestorePackagesWithLockFile`, a restore writes `packages.lock.json` anew when the packages have changed.
The batch gate checks out a merged commit nobody has restored, so its restore rewrites tracked files.
The farm copies them back into the worktree.
`gateChainCommit` then cannot put the worktree back on its branch, and halts
(`internal/landingshed/finalize_batch.go:636`).
The gate's own writes are not the run's work, so it could discard them.
Every hub with lock files can meet this whenever two landings that change packages share a batch.
A gate on Neve restores in the worktree itself, so the fault should not need the farm; that was not tried.

### 2. A gate told to use the farm runs on this machine when a project is not restored

It happened in call 1, in B, in C, and in the joint landing gate of A, B and C, whose tier0 also ran on Neve.
For the last, the cause is read from its pattern, not from a kept message.
A fresh worktree is never restored, and a writer that builds only some projects leaves the others so.
`worktreePackages` finds no lock file and no fresh restore result (`lymnet/farmcaller/dependencies.go:274`).
`placeTier` then places the run here, without asking whether the call is pinned to the farm
(`internal/gatecli/farmchoice.go:144`).
The gate prints the reason and exits 0.
A lacking package refuses the call, and a lacking restore result does not.
A `dotnet restore` before the placement would cure both.

### 3. A `dotnet` crash hit a gate on Neve

In C's first gate, `dotnet test` ended with `Internal CLR error. (0x80131506)`, exit 134.
The gate ran the tier once more after 10 s, and it passed, so no agent had to act.
[An earlier study](dotnet-clr-crash-cause.md) names the SDK's background check for workload updates as the likely cause.
The farm turns that check off (`internal/langtable/languages.yaml:141`).
A gate on the hub's own machine does not:
`BuildServerOffEnv` holds only the two build server switches (`internal/proc/buildserver.go:14`).
That the check caused this crash is not shown, since a gate on Neve writes no crash report.

### 4. Every restore on the farm spends about 6 s on an audit it cannot make

NuGet asks nuget.org for known vulnerabilities, which the farm's network does not reach.
Each project with packages then gets two `NU1900` warnings, and its restore takes 5.7 to 6.9 s.
In the same restore, projects without packages took under 1 s, and on Neve those with packages took 0.2 to 0.4 s.
The audit is the likely cause; no run was made with it off.
A solution that treats warnings as errors would probably fail on the farm for this alone.
The farm's settings for .NET do not turn it off (`internal/langtable/languages.yaml:132`).

### 5. A failed restore or build on the farm reports only its last error

D's landing gate had three `NU1008` errors, one per project.
Its report named one for tier0 and another for tier1, and the third only stood in the log.
`tierFailedRun` keeps the last error line alone (`internal/gatecli/failurereport.go:119`).
On Neve the build is a step of its own, whose report keeps its last lines.
Here the fixer found all three.

## Seen, and not filed as a fault

- **Slot waits.** Septim holds new runs while its caches exceed 8192 MB, until a trim.
  The gate's log names that hold for call 5, and the farm's status showed it again at 21:13.
  The other long waits were not traced.
  The caches are shared by both hubs, and `beam.gate_host: farm` forbids the 2 s run on Neve; `auto` would weigh the two.
- **Two test projects in one scope.** Such a scope makes two invocations, whose output the farm cannot tell apart.
  So the tier runs on Neve, also when pinned to the farm.

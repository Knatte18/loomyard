# A .NET hub's gate tier on Septim's farm, against the same tier run locally

```yaml
date: 2026-12-03
commit: 3e7c123d1
by: farm-dotnet-live-trial, darn writer on claude-opus-5-5
status: open
outcome: >-
  open; the gate now prints why a tier run that --host farm or beam.gate_host asks the farm for stays on this machine,
  naming the rule, such as a set shared_build (farm-host-silent-local);
  dotnet not starting on the farm was traced to the farm server's umask 077, which left the kept toolchain closed to the run user, and the server now opens every kept toolchain to every user;
  a second timing after that fix reached dotnet on the farm, which then failed to load libcoreclr.so for want of libunwind-x86_64.so.8, missing on Septim, so still no farm run ran a test;
  the farm now installs libunwind8 and libicu-dev for a .NET caller,
  and the gate's report now names a silent farm run's last error line;
  a shared_build tier now runs on the farm, which runs the hub's build before the tier's commands (farm-shared-build-tier);
  the timed farm runs are still open.
```

The first gate tier of a real .NET hub sent to the farm.
The hub is `lym-csharp` on Neve, at its commit `93bbb45`:
a solution of four projects and three NUnit test projects on .NET 10 (SDK 10.0.115),
whose fast tests, `Category!=Slow`, number 138.
The farm is Septim, paired with that hub's listener and offering 2 slots.
Every call was `lym gate test --wait --all --no-carry` from the hub's `dotnet` directory, one at a time,
with `--tier 0` or `--tier 2` for the Tier in the table below and `--host local` or `--host farm` for its Host asked.
The figures come from the gate's run records under the hub's `.lym/gate/runs`.

## Result

No farm run ran a test, so the farm's results cannot be compared with the local ones.
Two separate faults kept the tier off the farm or stopped it there:

1. **A tier with `shared_build: true` never reaches the farm, and the gate does not say so.**
   `farmRoute` in `internal/gatecli/farmroute.go` refuses the farm to any tier with the shared build,
   whatever `--host` says.
   Both of the hub's own tiers use the shared build, so a call with `--host farm` ran on Neve.
   Its output and run records hold nothing that tells it from a local run but the missing `host` field.
2. **On the farm, `dotnet` does not start.**
   A self-building copy of the tier, sent to Septim, ended at once with exit 127:
   `sh: 1: dotnet: Permission denied`.
   It failed the same way cold and warm.
   The tree and the NuGet packages reached the farm; the failure is in starting the .NET host there.
   Its cause was not traced.
   The toolchain's tar stream carries each file's mode,
   and the farm's unpack creates each file with that mode, under its umask;
   whether the sent host arrived executable, and what a run on Septim may execute, were not read.

Whether to keep a warm .NET tree on the farm (`farm-dotnet-warm-tree`) is not decided by this trial.
Both faults come first: no .NET tier can yet run on the farm, warm tree or not.

## Runs

| Run | Tier | Host asked | Ran on | Transfer | Packages sent | Build | Tests | Tier wall | Exit | Result |
|---|---|---|---|---|---|---|---|---|---|---|
| L1 | tier0 | local | Neve | — | — | 17.9 s | 2.7 s | 2.7 s | 0 | 138 of 138 passed |
| L2 | tier0 | local | Neve | — | — | 2.4 s | 1.8 s | 1.8 s | 0 | 138 of 138 passed |
| A | tier0 | farm | Neve | — | — | 11.5 s | 6.3 s | 6.3 s | 0 | 138 of 138 passed |
| F1 | tier2 | farm, cold | Septim | 2.14 s | 13 | — | — | 3.96 s | 127 | no test ran |
| F2 | tier2 | farm, warm | Septim | 0.0009 s | 0 | — | — | 0.22 s | 127 | no test ran |
| L3 | tier2 | local | Neve | — | — | in the tier | in the tier | 18.7 s | 0 | 138 of 138 passed |

- tier0 is the hub's fast tier: `dotnet test --no-build` after the hub's shared `dotnet build LymCsharp.sln -m`.
  The Build column is that shared build's time.
- tier2 is a manual tier added to the hub for this trial:
  tier0's filter, with `shared_build: false` and no `--no-build`.
  Each of its runs restores and builds inside its own command, and the Tier wall holds all three.
- L3's restore, build and test times were not separated:
  its log gives no restore or build time, only each test assembly's own duration.
- L1 was the day's first build of the tree and restored every project, each restore taking 0.18 to 0.67 s.
  Every later run found the projects up to date for restore.
- A's build and tests took longer than L2's on the same tree; what else Neve ran meanwhile was not recorded.
- F1 sent the test projects' packages to the farm's cache:
  NUnit 4.3.2, NUnit3TestAdapter 5.0.0, Newtonsoft.Json 13.0.3, Microsoft.NET.Test.Sdk 17.14.1,
  Microsoft.CodeCoverage 17.14.1, Microsoft.ApplicationInsights 2.22.0,
  Microsoft.TestPlatform.ObjectModel and Microsoft.TestPlatform.TestHost 17.14.1,
  and five Microsoft.Testing packages at 1.5.3.
  F2 sent none and almost no tree, so the farm kept both the packages and the tree between runs.

Restore and build times on the farm are not known, since `dotnet` never started there.
The trial's run cap was spent:
three local runs, one call that asked for the farm and ran locally, and two runs on the farm.

## Other observations

- Every .NET tier run printed the Go notice `<tier> builds with GOFLAGS=...` about `-trimpath`,
  which says nothing true of a `dotnet test` run.
- A failed farm run's report reads "no failing test or error line was read from its output; its log holds the cause".
  The log holds the one shell line.
  The record's `host` and `transfer_seconds` are the only places that show the run reached Septim.

## Second timing, after the permission fix

Run on the same hub and tier2 as above, after the farm server's kept toolchains were opened to the run user.
Every call was `lym gate test --wait --all --no-carry --tier 2` from the hub's `dotnet` directory, one at a time.

| Run | Host asked | Ran on | Transfer | Packages sent | Tier wall | Exit | Result |
|---|---|---|---|---|---|---|---|
| F3 | farm, cold | Septim | 2.06 s | 13 | 3.29 s | 137 | no test ran |
| F4 | farm, warm | Septim | 0.0001 s | 0 | 0.32 s | 137 | no test ran |
| L4 | local | Neve | — | — | 14.1 s | 0 | 138 of 138 passed |

- `dotnet` now starts on the farm and fails one step later:
  `Failed to load /var/lib/lymfarm-dotnet/10.0.115/shared/Microsoft.NETCore.App/10.0.15/libcoreclr.so, error: libunwind-x86_64.so.8: cannot open shared object file`.
  Septim lacks the system library the .NET runtime loads, so the farm gives no build, restore or test time yet.
- The farm's exit code is 137 and the gate's report reads "no failing test or error line was read from its output";
  the log holds the cause.
- A first cold call made before Septim was connected to the hub's listener stayed on Neve, with the notice
  "tier2 runs on this machine, not the farm: no farm is connected to the farm listener";
  it ran 138 of 138 tests in 11.1 s and is not a farm figure.
- Whether the build dominates a farm run, the question that decides `farm-dotnet-warm-tree`, is still open.
  The transfer of the cold run, 2.06 s with 13 packages, is the only farm cost measured.

## What would let the trial run

- Install the library `libunwind-x86_64.so.8` on Septim, or make the farm's .NET toolchain not need it,
  then repeat F3, F4 and L4 to compare restore, build and test results.
- Let a `shared_build` tier run its build on the farm.

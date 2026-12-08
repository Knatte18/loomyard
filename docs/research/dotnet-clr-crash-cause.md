# Why `dotnet` crashes with an internal CLR error in the .NET fixture tests

```yaml
date: 2026-12-08
commit: abfb7a05d
by: dotnet-clr-crash-cause, darn writer on claude-opus-5-5
status: acted-on
outcome: >-
  the farm's .NET row already set `DOTNET_CLI_WORKLOAD_UPDATE_NOTIFY_DISABLE=1`, which the SDK ignores,
  since it reads the switch as `true` or `false`;
  the row now sets it to `true`, and the local .NET fixture tests hand `dotnet` the same
  (`dotnet-workload-notify-off`).
```

Since 2026-12-06 the SDK's `dotnet` process has aborted with `Internal CLR error. (0x80131506)`, exit 134,
in the repository's own .NET fixture tests.
This study gathers every occurrence from Neve's gate run logs,
compares them with what changed around 2026-12-06,
and names the strongest candidate cause and the change it would take.

## Result in short

- The crash did not reproduce in this study: 0 crashes in 15 runs (see [Reproduction](#reproduction)).
- The logs hold 27 real crashes from 2026-12-06 to 2026-12-08.
  25 come from a `dotnet` run on the test farm that `internal/gatecli`'s farm .NET tests start.
  2 come from a `dotnet` run on Neve itself.
- All three crashes that left a crash report had the SDK's background check for workload updates still running,
  `WorkloadManifestUpdater.BackgroundUpdateAdvertisingManifestsAsync`, while the JIT compiled on another or the same thread.
  The thread the report marks as crashed has no managed frames,
  so the reports do not show which code faulted.
- Strongest candidate: a farm run always triggers that check, and the check always fails there.
  Each farm run gets a fresh `HOME`, so the SDK finds no update-check sentinel and runs the check on every command.
  The run's network is loopback only, so every NuGet lookup throws.
  The check's concurrent work, its failing lookups above all, may set off a runtime fault in .NET 10.0.15.
- Change it would take: set `DOTNET_CLI_WORKLOAD_UPDATE_NOTIFY_DISABLE=1` in the environment of every farm .NET run,
  in `dotnetSDKToolchain.settings` in `internal/farmserve/dotnet.go`.
  The two crashes on Neve have no crash report,
  so whether the candidate explains them is unknown (see [Open points](#open-points)).
- "Since 2026-12-06" is when `dotnet` began running on the farm often, not when anything in `dotnet` changed.
  Before `60e98a509` (2026-12-06), the farm .NET test skipped whenever `dotnet` failed
  on the farm's shared-memory directory.

## Occurrences

Sources: `_bolt/.lym/gate/runs/*.log` and `.lym/gate/detach/*/*/stdout` of the hub, searched for `0x80131506`.
Times are the UTC stamps of the tier run logs.
"Farm" means the `dotnet` that crashed ran inside a farm server that the test started on Neve;
the tier run around it ran on Neve in every case.
Every farm crash is in `dotnet test 'Library.Tests/Library.Tests.csproj'` with its implicit restore.
Both crashes on Neve are in the fixture's shared build, `dotnet build Fixture.sln -m --source <packages folder>`,
which runs before tier0; the 08:31 one ended with exit 134 after 0.6 s.
The command comes from the fixture's `gate.yaml` (`dotnetFixtureFiles`), since the build logs are gone.
The crash reports show `TestCommand.Run` → `RestoringCommand.Execute` → MSBuild on the main thread.
Neither the logs nor the run records hold the memory limit or the machine load at the time of a crash.

| UTC | Test | Where `dotnet` ran | Crash report |
|---|---|---|---|
| 12-06 09:06 | `TestFarmRunOfADotnetFixtureGetsOnlyThePackagesItLacks`, run 2 | farm | none |
| 12-06 17:43 | same, run 1 | farm | none |
| 12-06 17:48 | same, run 2 | farm | none |
| 12-06 17:51 | same, run 1 | farm | none |
| 12-06 17:55 | same, run 1 | farm | none |
| 12-06 17:58 | `TestFarmRunOfADotnetFixtureUnderUmask077PassesItsTests` | farm | none |
| 12-06 19:09 | same | farm | none |
| 12-06 19:59 | `TestFarmRunOfADotnetFixtureGetsOnlyThePackagesItLacks`, run 2 | farm | none |
| 12-06 20:03 | same, run 2 | farm | none |
| 12-06 20:10 | same, run 2, twice | farm | none |
| 12-06 20:14 | same, run 2 | farm | none |
| 12-06 20:15 | same, run 2 | farm | none |
| 12-06 20:17 | same, run 1 once and run 2 twice | farm | none |
| 12-07 07:08 | same, run 1 | farm | none |
| 12-07 07:12 | same, run 1 | farm | none |
| 12-07 07:13 | same, run 1 | farm | none |
| 12-07 07:33 | same, run 1 | farm | none |
| 12-07 07:41 | same, run 2 | farm | none |
| 12-07 08:31 | `TestGateTest_DotnetFixture` | Neve | none |
| 12-07 08:35 | `TestFarmRunOfADotnetFixtureGetsOnlyThePackagesItLacks`, run 2 | farm | none |
| 12-07 15:29 | `TestGateRedFirst_Dotnet/OnlyTheTestThatFailsOnTheBaseIsNamedRed`, the base build | Neve | none |
| 12-07 17:55 | `TestFarmRunOfADotnetFixtureGetsOnlyThePackagesItLacks`, run 2 | farm | yes |
| 12-08 07:38 | same, run 2 | farm | yes |
| 12-08 09:57 | same, run 1 | farm | yes |

"Run 1" and "run 2" are the test's two `dotnet test` starts.
The 12-06 20:10 and 20:17 tier runs repeated the test (`-count`), and each failing repeat crashed on its own.
So those two rows hold two and three crashes, and the table holds 27.
Two more log lines are left out because no `dotnet` crashed in them.
The 12-07 16:30 tier run logged the text from stand-in tests on a branch that print the crash line on purpose,
and the archived session traces only quote the rows above.

The farm .NET packages test's results per day of tier run logs show how often `dotnet` ran on the farm:

| Day | Passed | Skipped | Failed | Tier runs with a crash |
|---|---|---|---|---|
| 12-05 | 8 | 14 | 0 | 0 |
| 12-06 | 61 | 25 | 18 | 13 |
| 12-07 | 66 | 13 | 8 | 9 |
| 12-08 | 10 | 2 | 2 | 2 |

Since `00c04d2fe`, a crash on the farm reruns the tier on Neve and the test judges the farm attempt,
so some crashes after that commit show as passes.

## The crash reports

The farm sets `DOTNET_EnableCrashReport=1` for its runs (`9ad177766`, 2026-12-07),
so the last three farm crashes carry the runtime's JSON crash report.
What the three share:

- Runtime `10.0.1526.53008`, commit `8e0f8ed2`, amd64; process `dotnet.dll`, pid 21 in the run's PID namespace.
- The thread marked `crashed` (`0x2f`) carries `System.ExecutionEngineException`, HRESULT `0x80131506`.
  It has only native frames, in `wait4` under `libcoreclr.so`, and no managed frame.
- A thread is running `WorkloadManifestUpdater.BackgroundUpdateAdvertisingManifestsWhenRequiredAsync`,
  under `BackgroundUpdateAdvertisingManifestsAsync`.
  This is the SDK's background check for newer workload manifests.
  Every `build`, `test` and `restore` command starts it.
- The JIT (`libclrjit.so`) is compiling on at least one thread.
- The main thread is inside MSBuild's restore.

Where they differ:

| Report | The workload check's thread | The JIT is compiling | `NuGetPackageDownloader` frames |
|---|---|---|---|
| 12-07 17:55 | in the JIT, inside `UpdatedAdManifestPackagesExistAsync`, before any NuGet call | that method, and MSBuild's `BuildManager.PerformSchedulingActions` on a second thread | none |
| 12-08 07:38 | blocked in `Task.Wait` | MSBuild evaluation (`EvaluationContext..ctor`) | none |
| 12-08 09:57 | blocked in `Task.Wait` | a `GetLatestPackageVersions` continuation, on a thread-pool thread carrying `NuGetPackageNotFoundException` | several more thread-pool threads in the same state machine, waiting on `pthread_mutex_lock` |

## What changed around 2026-12-06

The .NET runtime 10.0.15 and SDK 10.0.115 on Neve were installed on 2026-11-12 (`/var/log/dpkg.log`),
and they have not changed since.
Neve runs kernel `7.3.0-1007-oem`.

Each setting the task names, set against the crashes:

| Setting | Change near 2026-12-06 | Bearing on the crash |
|---|---|---|
| Memory caps and cgroups | `b0f0b3fdc` (2026-12-04) added a data-segment limit, but only inside a closed area, which no hub runs. No other commit from 2026-12-01 to 2026-12-06 changes how a gate run or a farm run is capped. | None found; the crash reports show no allocation failure. |
| Seccomp filter | Farm runs have had a filter since `18ba50b15` (2026-12-01). It refuses `AF_VSOCK` sockets, `io_uring_setup` and non-native ABIs. | None found; the two crashes on Neve ran with no filter. |
| RAM-backed temp folders | A farm run's `HOME` and `TMPDIR` lie in the farm's RAM root and are emptied for every run (`internal/farmserve/language.go`, `homeSettings`). This predates 2026-12-06. | A fresh `HOME` holds no `~/.dotnet/.workloadAdvertisingManifestSentinel10.0.100`, so the SDK runs the workload update check on every farm command. |
| Environment cleared or set | The farm sets `DOTNET_ROOT`, `NUGET_PACKAGES` and the crash report settings. The tests add `DOTNET_CLI_TELEMETRY_OPTOUT`, `DOTNET_NOLOGO` and `DOTNET_SKIP_FIRST_TIME_EXPERIENCE`. | Nothing in the repository sets `DOTNET_CLI_WORKLOAD_UPDATE_NOTIFY_DISABLE`, so the check stays on. |
| Core-dump limit | Gate shells lower only the soft core limit (`f653c2ddb`, 2026-12-04; `03fd19805`, 2026-12-07). | The limit applies after the fault; it does not cause one. |
| Test parallelism | The farm tests of one `internal/gatecli` binary share one live farm and its caches (`3bef79e21`, `efed314ed`, 2026-12-04 and 12-05). | More farm `dotnet` commands run at once, but no crash report shows a second process involved. |
| Test parallelism, during the window | `84d4f84c1` (2026-12-06 18:34 UTC) moved more of the other farm tests onto the shared farm. The .NET farm tests still start a farm each. | None found; the crashes start before it. |
| User namespace and core limit | `653960392` (2026-12-05 20:30 UTC), a day before the first crash: each farm run's namespaces come from a user namespace made without root, and the farm server no longer raises its core-file limit past its hard limit. | None found; the two crashes on Neve ran outside any farm. |
| Mounts | `bf54a3bdd` (2026-12-06 16:35 UTC) gave each farm run its own copy of `/etc/ssh/ssh_config.d`. | None found; it touches only ssh's config. |
| Network | A farm run gets new network, PID and mount namespaces with loopback only (`internal/farmserve/namespace_linux.go`). The loopback-only network predates 2026-12-06. | Every NuGet lookup of the workload check fails in a farm run, so its exception path runs every time. |
| How often `dotnet` reaches the build on the farm | `60e98a509` (2026-12-06 09:06 UTC, the minute the first crashing run started): the farm creates the runtime's shared-memory directory, and the farm .NET test stops skipping when `dotnet` fails. | Before it, most farm `dotnet` commands failed early or the test skipped; after it, the farm runs `dotnet test` dozens of times a day, and the crashes start. |

## The candidate cause

The SDK runs the workload update check when the sentinel in `$DOTNET_CLI_HOME/.dotnet`, or `$HOME/.dotnet`, is missing,
or older than `DOTNET_CLI_WORKLOAD_UPDATE_NOTIFY_INTERVAL_HOURS`, 24 by default.
On Neve's own home the sentinel's modify time is 2026-10-22 and its access time was 2026-12-07 11:07 UTC.
The home filesystem is mounted `relatime` (`findmnt -no OPTIONS -T $HOME`),
where any read of a file whose access time is over 24 hours old updates it.
So an access time that moves about once a day fits any daily reader,
and does not show that the SDK keys its interval on it.
A farm run's home is new every run, so the check runs on every farm command.

In a farm run the check's lookups cannot reach a feed, so each throws.
The lookups run in parallel on thread-pool threads,
and their failures rethrow through the same async state machines at the same time.
In the 12-08 09:57 report the JIT was compiling code on that exception path while other threads waited in it.
The other two reports show no lookup.
The candidate is a fault in .NET 10.0.15 that the check's concurrent work, its failing lookups above all, sets off.
The repository cannot fix such a fault, but it can keep the check from running.

The evidence for the candidate:

- the workload check was running in all three crashes with a report;
- 25 of the 27 crashes ran under the conditions that force the check and make it fail, a fresh home and no network;
- the crash start matches the day `dotnet test` began running often on the farm, with no change to `dotnet` itself.

The evidence against it, or missing:

- No report shows the faulting code, and two of the three show the check before or outside its lookups' exception path.
- No run in this study reproduced the crash, with or without the check.
- `strings` over `/usr/lib/dotnet/sdk/10.0.115/*.dll` finds `DOTNET_CLI_WORKLOAD_UPDATE_NOTIFY_DISABLE`
  and `DOTNET_CLI_WORKLOAD_UPDATE_NOTIFY_INTERVAL_HOURS` in the SDK's own assemblies.
  This study did not show that the setting stops the crash, since no run crashed without it.

## The change it would take

Add `DOTNET_CLI_WORKLOAD_UPDATE_NOTIFY_DISABLE=1` to the entries `dotnetSDKToolchain.settings` returns,
in `internal/farmserve/dotnet.go`.
Every farm .NET run then skips the workload update check.
The check cannot succeed in a run with no network, and a gate run needs no workload update.
The same entry belongs in `dotnetEnv` in `internal/gatecli/dotnetfixture_integration_test.go`,
and in the matching list in `cmd/lym/csharpfixtures_integration_test.go`,
so local fixture runs skip the check as well.

The proposal rests on the check being present in all three reported crashes, not on its frames being the crashing ones.

The farm crash count gives the before figure:
23 crashes against 160 passed or failed runs of the farm .NET packages test from 2026-12-06 to 2026-12-08.
One run of the test starts `dotnet test` twice and stops at its first crash.
The count leaves out the umask test, and the five runs of this study's [Reproduction](#reproduction).
After the change, the same count over a like number of upkeep runs shows whether the candidate holds.
`00c04d2fe` keeps the gate green across a crash,
so the count has to come from the logs, not from test results.
Search them for `0x80131506` and count each failing repeat of the packages test that holds it once,
leaving out other tests' crashes and stand-in tests that print the line on purpose.

## Reproduction

All runs on Neve on 2026-12-08 against `abfb7a05d`, one at a time in the foreground.

| Runs | Command | Crashes |
|---|---|---|
| 5 | `lym gate test --tier 1 ./internal/gatecli -- -run '^TestFarmRunOfADotnetFixtureGetsOnlyThePackagesItLacks$'` (the last four with `--no-carry`) | 0 |
| 5 | `lym gate test --no-carry --tier 1 ./internal/gatecli -- -run '^TestGateRedFirst_Dotnet$'` | 0 |
| 3 | `unshare -rn dotnet build -nodeReuse:false` of a one-project class library, fresh `HOME` and `DOTNET_CLI_HOME`, `nuget.config` naming one absent folder feed | 0 |
| 2 | the same with `DOTNET_CLI_WORKLOAD_UPDATE_NOTIFY_DISABLE=1` | 0 |

The writing session ran the direct builds from its own pane, with the fixture in its session scratch directory.
It removed the fixture afterwards.
In the first build without the setting, the SDK wrote `.workloadAdvertisingManifestSentinel10.0.100` into the fresh home,
so the check ran.
The other two builds without the setting wrote none.
They finished before the background check did, so it may not have reached its lookups.
The builds with the setting wrote none, as expected.

At the logged rate of about one crash in seven test runs, 0 in 5 has a probability of about 0.5.
So this result does not count against the candidate.
The logged crashes include runs of the packages test alone (12-06 20:10 and 20:17),
so a crash does not need another test of the same tier run beside it.

## Open points

- The two crashes on Neve itself left no crash report:
  12-07 08:31 UTC in `TestGateTest_DotnetFixture`, and 12-07 15:29 UTC in `TestGateRedFirst_Dotnet`.
  Local runs set no crash report settings.
  Whether the workload check was due on Neve's home at either time is unknown,
  so the candidate neither explains these crashes nor is ruled out by them.
  Setting `DOTNET_EnableCrashReport=1` and `DOTNET_EnableCrashReportOnly=1` in the local fixture tests' `dotnetEnv`
  would capture the stack the next time it happens.
- The fault in the runtime itself is not traced here.
  If crashes go on after the change, the next study is a report to the .NET runtime with the three crash reports.
  Those reports are in the hub's gate detach logs and the tier run logs of 12-07 17:55, 12-08 07:38 and 12-08 09:57.

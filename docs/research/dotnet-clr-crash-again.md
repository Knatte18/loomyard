# Why `dotnet` still aborts with an internal CLR error

```yaml
date: 2026-12-30
commit: 93d6f4105
by: dotnet-clr-crash-again, darn writer on claude-opus-5-6
status: open
outcome: >-
  open; the fixed libunwind8 is not installed on Neve or Septim.
  A test host that crashes so is now rerun once (proposal 3).
```

`dotnet` still aborts now and then with `Internal CLR error. (0x80131506)` after `407ceda71`,
which turned off the SDK's workload update check.
This study finds the cause, how often it strikes and what a gate does with it.
The first study is `git show f7f1b6378:docs/research/dotnet-clr-crash-cause.md`; its candidate was wrong.

## Result in short

- **Cause, shown: a race in Ubuntu's `libunwind8` 1.8.3.**
  Ubuntu's .NET unwinds its stacks with that library.
  When two threads of a fresh process unwind for the first time at once, one of them can fail,
  and the runtime then aborts the process.
- It reproduces.
  On the farm 22 of 400 fresh processes aborted when their first exceptions came from several threads at once.
  None of 200 did when one thread had thrown an exception first.
- Neither the farm's sandbox, the memory limit, the JIT nor the workload manifests cause it.
  It also happens on Neve with no farm.
- A real C# project meets it: two gate runs of the sandbox hub's project crashed, one on each machine.
- A crash of the `dotnet` command itself exits 134, and the gate reruns it once and passes.
  A crash of a test host makes `dotnet test` exit 1, which the gate took for a failure of the code at this commit.
- The cure is a fixed `libunwind8` on both machines, or Microsoft's own build of .NET.
  Ubuntu had not published the fix for 26.04 on 2026-12-30.

## The crashes

Seven crashes, this study's own left out, stand in the logs that still exist.
Six left a crash report, all on runtime `10.0.1626.57010` and with the same stack on the crashed thread.
The report of 12-28 is cut at its size limit and lacks the last frames.

| UTC | Where | What ran | What crashed |
|---|---|---|---|
| 12-25 11:38 | farm | upkeep gate | `TestGateRedFirst_Dotnet`, row `ATestThatReadsAMemberTheChangeAddsIsRedSinceItDoesNotBuildOnTheBase` (likely) |
| 12-27 14:48 | Neve | sandbox hub's C# project, a test tier | the tier's `dotnet` command; no crash report |
| 12-28 14:22 | farm | sandbox hub's C# project, a test tier | the tier's `dotnet` command, in its restore |
| 12-29 00:27 | farm | tier1 with explicit targets | `TestGateRedFirst_Dotnet`, row `OnlyTheTestThatFailsOnTheBaseIsNamedRed` (likely) |
| 12-30 00:19 | farm | upkeep gate | `TestGateTest_DotnetFixture` (likely) |
| 12-30 01:18 | farm | tier1 with explicit targets | `TestGateRedFirst_Dotnet` (shown: `TestGateTest_DotnetFixture` did not run) |
| 12-30 01:42 | farm | upkeep gate | `TestGateRedFirst_Dotnet` (likely) |

In the fixture tests the crashed command is the shared build, `dotnet build Fixture.sln -m`.
The main thread is in the implicit restore that a build runs,
and MSBuild is starting worker nodes, which a single-node build does not do.
The other `dotnet` commands of those tests either restore nothing or fail the test when they crash.

The tests named "likely" are read from times.
`gate red-first` waits 10 s before it reruns a crashed build,
and the inner gate of `TestGateTest_DotnetFixture` does not wait.
On 12-25 and 12-29 one red-first row took about 10 s longer than the other:
14.05 s against 4.58 s, and 14.94 s against 3.77 s.
On 12-30 01:42 the two rows that started first differ in the same way.
On 12-30 00:19 no row shows the wait.

A crash inside the farm that `TestFarmRunOfADotnetFixtureGetsOnlyThePackagesItLacks` starts would not show:
its report goes to the inner run's output, which a passing test does not print.

## How often

| Source | Host | Runs | Crashes |
|---|---|---|---|
| The prime's detached gate runs that ran these fixture tests, 12-15 to 12-30 | farm | 129 | 3 |
| Same | Neve | 39 | 0 |
| Tier logs of this hub that hold `TestGateTest_DotnetFixture` or `TestGateRedFirst_Dotnet`, 12-28 15:29 to 12-30 01:48 | both, mostly farm | 76 | 4 |
| Tier logs of the sandbox hub that name `dotnet`, 12-27 to 12-30 | both | 203 | 2 |

The sources overlap: two of the three upkeep crashes are in the tier logs too.
So about one fixture run in 40 crashed over the whole period, and one in 20 over the last two days,
when the red-first test grew from two rows to five.

No log counts `dotnet` starts.
Read from the tests, an upkeep run starts about 20, which makes the farm's rate about one crash in 900 starts.
Few of those starts can crash this way, so the rate per solution build is higher.
`TestCSharpFixtures_CompileWithDotnet`, which builds with one node, passed in all 561 logged runs.
It has no rerun, so a crash there would have failed it.

Neve's 0 of 39 does not clear Neve: the sandbox project crashed there, and so did the reproduction below.

## The cause

### What the crashed thread was doing

The `wait4` frame is not the fault.
It is the runtime waiting for the crash dumper it started after it had already given up.

Microsoft's symbol server has no symbols for this file, since Ubuntu built it.
Ubuntu's `debuginfod` answered 404 for its build id, and `dotnet-runtime-dbg-10.0` holds symbols for managed code alone.
So the offsets were resolved by hand:
every offset is a return address in Neve's own copy of `libcoreclr.so`,
and the disassembly around each was matched to the public source of .NET 10.

| Offset in `libcoreclr.so` | Function |
|---|---|
| `0x65bb61`, `0x65ccad`, `0x65a8e1`, `0x65a80d` | abort: start the crash dumper and wait for it |
| `0x49e09b` | the fatal error handler |
| `0x392d68` | `SoftwareExceptionFrame::Init` |
| `0x392e26` | `SoftwareExceptionFrame::InitAndLink` |
| `0x4c5c2c` | `IL_Throw`, the entry of a managed `throw` |

`SoftwareExceptionFrame::Init` unwinds one frame with `PAL_VirtualUnwind`.
When that returns false, it raises error `0x80131506`.
`PAL_VirtualUnwind` returns false when `unw_init_local` or `unw_step` of libunwind fails.
So managed code threw an ordinary exception, and libunwind could not take the first step from it.

### Why the step fails

Before it reads an address, libunwind 1.8.3 checks it by writing a byte from it to a pipe that all threads share.
The first check opens the pipe.
A flag is set before the pipe is open, so a second thread can use the pipe too early,
find it unusable, close it and open another while the first thread uses it.
The check then calls a good address bad, and the step fails.
Each process can hit this only around its first unwinds, which is why it strikes while MSBuild starts.
There several threads throw and catch exceptions at once.

The same is described and confirmed upstream:

- [dotnet/runtime#130577](https://github.com/dotnet/runtime/issues/130577) has the same symbolized stack, in MSBuild on Ubuntu's .NET.
  A maintainer names the race and says Microsoft's copy of libunwind has a fix.
  The reporter saw 8 crashes in 25 builds with Ubuntu's build and 0 in 200 with Microsoft's.
  It is closed as a problem outside .NET.
- [dotnet/runtime#134044](https://github.com/dotnet/runtime/issues/134044) is the same race reached from a hot loop:
  40 of 100 runs with Ubuntu's build and 0 of 100 with Microsoft's.
- [libunwind#715](https://github.com/libunwind/libunwind/issues/715) is the defect, fixed on the main branch on 2026-04-24.
- [Launchpad 2175640](https://bugs.launchpad.net/bugs/2175640) tracks the fix in Ubuntu.
  27.04 has it; for 26.04 it is in progress, planned as `1.8.3-0ubuntu1.26.04.1`.

Neve and Septim both have `libunwind8` `1.8.3-0ubuntu1`.
The farm gets its .NET SDK from the machine that asks, so Septim runs Neve's Ubuntu build,
but it loads Septim's own `libunwind8`.

### Reproduction

A temporary test built a small program and started it afresh 200 times per case.
In the program a number of threads wait for each other, and each then throws and catches 20 exceptions.
In the last case the main thread throws and catches one exception before the others start.
The test ran once per machine through `lym gate test`, for 16 s on the farm and 22 s on Neve.

| Case | Farm (Septim) | Neve |
|---|---|---|
| 2 threads | 9 of 200 aborted | 0 of 200 |
| 16 threads | 13 of 200 | 70 of 200 |
| 16 threads, after one exception on one thread | 0 of 200 | 0 of 200 |

Every abort was `0x80131506`, and no run failed otherwise.
The last case differs from the second only in that the pipe is already open, which is what the race predicts.
The MSBuild crash itself was not rerun: at one in 40 a fair series would hold farm slots for too long.
Which exception MSBuild threw is unknown, and does not matter for the cause.

### What else was considered

| Candidate | Finding |
|---|---|
| Node start and named pipes | The occasion, not the cause: it makes several threads throw early. |
| Workload manifests | Also only an occasion. |
| Workload update check | Refuted as the cause: it is in none of the new reports. It could have been an occasion before `407ceda71`. |
| JIT | It compiles during any start, and the probe crashed with no MSBuild. |
| Memory limit | No sign of it; the last reproduction case ran under the same limit without a crash. |
| The farm's sandbox | Ruled out as needed: the probe and the sandbox hub's project crashed on Neve too. |

The first study's three reports, on runtime 10.0.15, were not resolved again.
The same error, the same shape of the crashed thread and the same library make this race the likely cause of those too.

## What a gate does with it

| What crashes | Exit code | What the gate does |
|---|---|---|
| The `dotnet` command, in a tier or the shared build | 134 | It reruns once and says that the crash judges no code. The rerun's result stands. |
| The same, twice in a row | 134 | It fails, and the closing line says that the code was not judged. |
| A test host under `dotnet test` | 1 | At this commit it read a failed run with no failing test: red, with no rerun. Now it reruns once, as for the first row. |
| An MSBuild worker node | 1 | It fails with `error MSB4166` and no rerun: nothing the node printed reaches the output. |

Both crashes of the sandbox hub's project were of the first kind, and both reruns passed.
One ran again on Neve after 10 s, and the farm's ran again on Neve.
The cost was a rerun and a notice.

The third row was measured on Neve.
`dotnet test` of an NUnit project whose one test throws on 16 threads at once ran 80 times:
11 runs aborted with `Test host process crashed`, and each of them exited 1.
At this commit `runnerCrash` in `internal/gatecli/tierrun.go` knew a crash by an exit code of 128 plus a signal alone,
so the rerun rule never saw this one; that part was read from the code.
`gate red-first` does recognise the text of an aborted test run.
No such crash of a real project stands in the logs.
A project whose tests run in parallel and throw is the one at risk.

A later run on the farm, under the .NET SDK 10.0.116, filled in what was not tried.
With a TRX logger and `--blame`, the crash prints the same text on the console and in the TRX file, which lists no test.
The worker node was ended by a build task that called `Environment.FailFast`, not by the race:
neither its error output nor the text of the abort reached the build's output.
The farm's crash report of any aborted .NET process holds `0x80131506`, a `FailFast` in the code under test included,
so only the whole text `Internal CLR error. (0x80131506)` tells the two apart.

## What to change

1. **Install the fixed `libunwind8` on Neve and Septim once Ubuntu publishes it for 26.04.**
   This removes the cause, on the farm and off it.
   Both machines need it, since each loads its own copy.
   `apt-cache policy libunwind8` shows whether a version above `1.8.3-0ubuntu1` is there.
2. **Until then, do nothing, or install Microsoft's build of .NET on Neve.**
   Microsoft's build carries its own libunwind, and the farm would get it from Neve with no step on Septim.
   It must then be kept up to date by hand.
   This is worth it only if .NET gates begin to fail without a failing test.
3. **Rerun a test run whose test host died of `0x80131506`, as a crashed `dotnet` command is rerun.**
   This was a fault of the gate, and is done.
   The text of an aborted test run is not enough to go by, since a stack overflow in the code under test prints it too.

Not advised:

- `-m:1` in the build commands: it makes every build slower and does not protect a test host.
- More changes to the .NET run settings: none of them opens the pipe in time.
- A report to the .NET project: it has the case and has closed it as Ubuntu's.

`DOTNET_CLI_WORKLOAD_UPDATE_NOTIFY_DISABLE=true` can stay.
It did not end the crashes, but the check it turns off cannot succeed without a network.

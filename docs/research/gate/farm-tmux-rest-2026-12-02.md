# What the farm shell and locale fix leaves open, 2026-12-02

```yaml
date: 2026-12-02
commit: 1dc2db879
by: farm-tmux-rest-diagnose, darn writer on claude-sonnet-5-5
status: acted-on
outcome: >-
  farm runs use `/bin/bash`, and the `loomcli` account and memory-cap failures were fixed
  (`ee7f5e353`, `farm-tier2-green`);
  `TestRunnerMode` failing nested and tracing the failed exec are still open.
```

`septim-farm-tmux-tier-2026-12-02.md` found two missing variables behind the bulk tmux failures
and the fix gave every farm run `SHELL=/bin/sh` and `LANG=C.UTF-8`.
It left four points open.
This report measures them on Septim after the fix, names each cause that was found, and proposes a fix for each.
It changes no code.

## Result in short

| Open point | Finding |
|---|---|
| Whole packages on the farm | `internal/reedengine` fails 1 test, `internal/loomcli` fails 5; the one in reed is caused by `SHELL=/bin/sh` itself |
| `TestRunnerMode` | fails 11 of its subtests on the farm for a reason the two variables do not touch |
| `TestSmokeStatusStrandAcrossDriverSeeds` | passes on the farm |
| The idle `reedengine.test` | not reproduced; the missing shell explains it as a sum of boot waits |
| Signal 11 of `lymfarm` | the process is not `lymfarm`'s code but a glibc child whose `execve` failed; not traced further |

## Method

Septim ran the farm build `8e6af5b4a0ae` for the two tier2 calls and `e10fcd40fd9a` for the tier1 call.
Each call named one package and ran on the farm, which each call's report shows through the farm's run paths.
Three single tests ran over `ssh -p 2222 root@septim.lan` as `lymfarm-run` with no namespace or mask,
from a test binary built on Neve and copied to `/opt/ftt`, which was removed afterwards.
The farm's own tmux session and `lymfarm serve` were not touched.

| Run | What ran | Result |
|---|---|---|
| 1 | tier2 whole `./internal/reedengine` | 1307 passed, 1 failed, 1 skipped |
| 2 | tier2 whole `./internal/loomcli` | 2355 passed, 5 failed |
| 3 | tier1 `TestRunnerMode` of `./internal/farmserve` | 11 subtests failed, 4 passed |
| 4 | `TestStatus_ReportsOwnWindowStrandsFromTheSessionListing`, `SHELL=/bin/sh` | fails after 10 s |
| 5 | the same test, `SHELL=/bin/bash` | passes in 0.06 s |
| 6 | a throwaway test that types the failing test's keys and prints the pane's processes, `SHELL=/bin/sh` | see below |

## `internal/reedengine`: `SHELL=/bin/sh` breaks pane command detection

The failing test is `TestStatus_ReportsOwnWindowStrandsFromTheSessionListing`:
`pane %35 never showed sleep in the foreground` after 10 s.
It passes with `SHELL=/bin/bash` (run 5), so the cause is the shell the fix chose.

Reed's config names its shell as `bash`, and a pane with no command runs it through tmux's `default-shell`.
With `SHELL=/bin/sh` that is `sh -c bash`.
Run 6 listed the pane after `exec sleep 300`:

```text
 1376994 1376987 1376994 1376994 Ss+  sh     sh -c bash
 1376995 1376994 1376994 1376994 S+   sleep  sleep 300
```

Dash runs the last command of `-c` as a child instead of replacing itself, so the pane's process is `sh`
and tmux's `#{pane_current_command}` stays `sh` while the child runs `sleep`.
Bash replaces itself, which is why the test passes on Neve and with `SHELL=/bin/bash`.
Every test that waits on a pane's command after an `exec` is exposed in the same way.

The one skip is `TestAddStrand_ThePaneRunsInAScopeHeldToTheTemplatesMemoryCap`:
a farm run has no user bus, so the pane has no cgroup scope and the test skips.

## `internal/loomcli`: two causes outside tmux

The five failures are `TestSmokeDriverStrand_ReentrantAcrossThreeBootstraps`,
`TestIntegrationDriverBootstrap_ReturnsWithoutWaitingOnTheDriver`,
and `TestRecordSeedStuck_ResumeRunsDiscussion` with its subtests `Tapestry` and `ReseededJacquard`.

- The first two stop at `worktree ... runs on auto, but no account the hub's letters map to holds a login on this machine`.
  The farm run has no registered Claude account, and the tests start a launch that needs one.
- `Tapestry` fails on `reed: the pane runs with no memory cap`, a warning that a run with no user bus writes beside the JSON,
  so the test's parse of one JSON envelope reads `invalid character 'i'`.
  `ReseededJacquard` fails as `a Go driver was spawned; want the run is already running`;
  it follows the same hub and was not isolated further.

`TestSmokeStatusStrandAcrossDriverSeeds` and its subtests pass.

## `TestRunnerMode`: the runner runs inside a farm run

Eleven subtests fail and four pass.
Every failing subtest shows the runner's command output as expected and then `runner: exit status 1`
with `the run's commands ended on killed` in the runner's log.
The environment dump of `ACommandGetsTheRunsEnvironmentOverTheSentOne` holds `SHELL=/bin/sh` and `LANG=C.UTF-8`,
so the fix's two values reach a command; the subtest fails on the runner's exit code alone.
The test starts a runner, which is itself a sandbox of namespaces and a seccomp filter, inside a farm run that already is one.
Why the nested runner exits 1 after its commands ended was not traced.
The subtests that exercise only the runner's refusals pass.

## The idle `reedengine.test`

It was not reproduced: after the fix no `reedengine.test` or tmux process was left on Septim after any run above,
and the whole package ran in 21 s.
Without a shell a session never starts, and reed's boot loop gives up only after `bootOverallTimeout` (90 s) plus an attempt.
`internal/reedengine`'s tests call `Up` in dozens of places, and a run holds 12 in parallel,
so a package of failing boots holds its binary for the sum of waves of up to 100 s each.
That fits 16 minutes, and it is an inference, not a measurement.

## The signal 11 of `lymfarm`

Septim's kernel log holds `lymfarm: potentially unexpected fatal signal 11` in bursts of one to three lines
at 18:22, 18:33 to 18:34 and 19:02, each shortly after the `dash` lines of tests that kill their own shell.
Every such line has the same shape:

- `ORIG_RAX 000000000000003b`, the `execve` system call, and `RAX fffffffffffffff2`, which is `EFAULT`;
- `RIP` on the instruction after the `syscall` in glibc's `execve`
  (`execve` is at offset `0xf7ec0` in Septim's libc and the page offset of `RIP` is `0xecb`), and `Unable to access opcode bytes`.

The installed `lymfarm` is a statically linked Go binary, so the faulting process is a glibc program
that still carries the name `lymfarm` from the process that started it.
An `execve` that fails after the old image is gone ends in `SIGSEGV`, and the kernel logs it as a fatal signal.
So the lines mean a child of `lymfarm` whose exec failed late, not a crash of `lymfarm`.
Run 3 added no `lymfarm` line, so the cause was not reproduced and the exec that fails is not named.

## Proposed fixes

1. **A shell that replaces itself.**
   In `internal/farmserve/runner.go`, set `SHELL=/bin/bash` instead of `/bin/sh`, and change the pin in
   `TestRunnerMode`'s subtest `ACommandGetsTheRunsEnvironmentOverTheSentOne` to match.
   Ubuntu's base distribution has bash, and Septim has it.
   Tests that depend on a pane's process then behave as on Neve.
2. **Keep `internal/farmserve`'s runner tests off the farm.**
   `TestRunnerMode` starts runners itself and fails nested; it needs a farm that does not run it, or a tier that stays local.
3. **`internal/loomcli` on the farm.**
   Either the two driver tests seed a registered account of their own, which they do not today,
   or the packages that need a Claude account stay off the farm.
   The memory-cap warning on a run with no user bus should not reach the output a test parses as JSON.
4. **Trace the failing exec.**
   Run `perf trace -e execve` or `strace -f -e execve` as root on Septim around one run of `internal/gatecli`'s signal tests,
   to name the program and the late failure; it needs no code change.
5. **Idle binary.**
   Nothing to fix once the shell is right; the 90 s boot loop stays the bound of a failing boot.

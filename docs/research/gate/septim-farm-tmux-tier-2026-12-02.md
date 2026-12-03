# Why tmux-tier tests fail on Septim's farm, 2026-12-02

```yaml
date: 2026-12-02
commit: 232ef963c
by: farm-tmux-tier-fails, darn writer on claude-opus-5-5
status: acted-on
outcome: >-
  every farm run got `SHELL` and a UTF-8 `LANG` (`ff14cb361`, `farm-run-shell-locale`),
  and `SHELL` later became `/bin/bash` (`ee7f5e353`, `farm-tier2-green`).
```

The Septim farm trial (`septim-farm-trial-2026-12-02.md`, section "tmux-tier tests on the farm")
saw tier2 fail in bulk:
341 failed of 39 282 in one run and 253 of 39 041 in another, all real-tmux tests,
with `no server running`, `error connecting` and `server exited unexpectedly`.
The same tests pass on Neve.
This report names the cause and proposes the fix.
It changes no code.

## Result in short

Two variables missing from a farm run's environment cause the failures; the runner's sandbox does not.

| Cause | What tmux does | What fails |
|---|---|---|
| No `SHELL` | starts each session's first pane with the run user's login shell, `/usr/sbin/nologin`, which exits at once | the session ends, and a server without `exit-empty off` exits with it |
| No UTF-8 locale (`LANG`, `LC_ALL`, `LC_CTYPE` all unset) | writes a tab in `-F` output as `_` | reed's tab-separated pane listings misparse |

The namespaces, the masks, the seccomp filter and the drop to `lymfarm-run` play no part in the tests that were run:
`TestEnsureShellWindow_RealTmux` and `TestRepairNames_OnRealPanes` fail as `lymfarm-run` with none of them
(runs 3 and 9),
and each of the three failing tests passes under the full runner once the variables it needs are set
(runs 4, 10 and 11).

## Method

Septim was reached over `ssh -p 2222 root@septim.lan` alone.
The tree at `232ef963c` was copied to `/root/ftt` on Septim.
The test binaries of `internal/reedengine` and `internal/testkit/tmuxkit` were built there with the farm's Go 1.26.8.
Each run started one test of one binary through a script in one of two modes:

- **runner**: the installed `/var/lib/lymfarm/lymfarm` in its `run` mode, as root,
  under `unshare --net --pid --mount --fork --propagation private`,
  with the default masks (`/run`, `/mnt/wsl`, `/mnt/wslg`, `/tmp`, `/var/tmp`, `/dev/shm`)
  and the drop to `lymfarm-run`.
  The run directory under `/srv/lf` held `tree`, `pool`, `home` and `tmp`, owned by `lymfarm-run`.
  The request was written on the runner's standard input, which stayed open until the runner ended.
  The runner then mounts its `/proc`, remounts read-only, installs the seccomp filter
  and runs the command as `lymfarm-run`, as a farm run does.
- **plain**: the same command as `lymfarm-run` through `setpriv`, with the run's `PATH`, `HOME` and `TMPDIR`,
  and no namespace, mask or filter.

Every run set `LYM_TEST_TIER=2`; the fourth column names what else its environment held.
The farm's own tmux session (`/tmp/tmux-0/default`) and the `lymfarm serve` process were not touched.
`/root/ftt` and every run directory were removed afterwards.

| Run | Mode | Test | Added to the environment | Result |
|---|---|---|---|---|
| 1 | runner | `TestSocket_LandsUnderMainDirectory` (tmuxkit) | nothing | pass |
| 2 | runner | `TestEnsureShellWindow_RealTmux` | nothing | 8 of 8 subtests fail |
| 3 | plain | `TestEnsureShellWindow_RealTmux` | nothing | 8 of 8 fail; two wait 100 s each |
| 4 | runner | `TestEnsureShellWindow_RealTmux` | `SHELL=/bin/sh` | 8 of 8 pass |
| 5 | runner | `TestRepairNames_OnRealPanes` | nothing | fail |
| 6, 7 | runner | `TestRepairNames_OnRealPanes` | `SHELL=/bin/sh` | 9 of 10 fail, both runs |
| 8 | runner | `TestRepairNames_OnRealPanes` | `SHELL=/bin/bash` | 9 of 10 fail |
| 9 | plain | `TestRepairNames_OnRealPanes` | `SHELL=/bin/bash` | 9 of 10 fail |
| 10 | runner | `TestRepairNames_OnRealPanes` | `SHELL=/bin/bash LANG=C.UTF-8` | 10 of 10 pass |
| 11 | runner | `TestStrandWindowTarget_RealTmux` | `SHELL=/bin/bash LANG=C.UTF-8` | 11 of 11 pass |
| 12 | runner | `TestStrandWindowTarget_RealTmux` | nothing | fails: `can't find session`, `no current target` |

No run added a line to the kernel log.

## Cause 1: no `SHELL`, and the run user's shell is `nologin`

A run's command environment is `PATH` plus the entries the caller sends, then the run's settings
(`runRequest` and `runSettings` in `internal/farmserve/runner.go`).
The caller sends no entry its own session holds unchanged (`farmEnv` in `internal/gatecli/farmattempt.go`),
so `SHELL` never reaches the run, and the runner sets none.
The run user is created with `--shell /usr/sbin/nologin` (`createRunUser` in `internal/farmserve/launch_linux.go`);
on Septim, `getent passwd lymfarm-run` gives `lymfarm-run:x:999:987::/nonexistent:/usr/sbin/nologin`.

tmux takes a new pane's shell from `default-shell`, which is `SHELL` when set and the user's login shell otherwise.
Reed pins `default-shell` and `default-command` to its configured shell per session,
after `new-session` has already started the session's first pane.
That first pane runs `nologin`, which exits, and the session ends with it.
Reed then reports `session "worktree" ended while the tmux config "" ... was sourced`,
and later calls meet `no current target`, `can't find session` or a server that is gone.

A manual check as `lymfarm-run` on Septim ran `tmux -f /dev/null -S <socket> new-session -d`,
then `list-sessions` half a second later:

- with no `SHELL`, the server was gone (`no server running`);
- with `SHELL=/bin/sh`, the session was listed and `default-shell` read `/bin/sh`.

On Neve the tests inherit the operator's `SHELL` (`/usr/bin/bash`), which is why they pass there.

## Cause 2: no UTF-8 locale, so tmux writes a tab as `_`

The runner sets no `LANG` or `LC_*`, and none is sent.
Without a UTF-8 locale, tmux writes a tab inside `-F` output as `_`.
A manual check as `lymfarm-run` on Septim listed `#{pane_id}<tab>#{pane_current_command}` through `od -c`:

| Locale | Output |
|---|---|
| none | `%0_sh` |
| `LANG=C.UTF-8` | `%0\tsh` |
| `LC_ALL=C.UTF-8` | `%0\tsh` |

Reed's pane listings (`serverPaneFormat`, `windowPaneFormat` and `paneListFormat` in `internal/reedengine`)
end in `#{pane_title}\t#{pane_current_command}\t#{pane_start_command}`.
With the tabs written as `_`, the parsed title of a pane titled `tc:s:worker` is `tc:s:worker_sh_/bin/sh`.
Name repair then sees every title as drifted, which is what `TestRepairNames_OnRealPanes` reports:
`repairNames repaired = true, want false` and `select-pane calls = 1, want 0`.
`SHELL` alone does not fix this test (runs 6 to 9); `SHELL` and `LANG` together do (run 10).

Neve and Septim run tmux 3.6a, packages `3.6a-2ubuntu0.1` and `3.6a-2ubuntu0.2`,
whose only change is a client notification patch.
The output differs because of the locale; the tmux version plays no part.

## The kernel's fatal-signal lines

The trial read `potentially unexpected fatal signal 6` and `11` for `sh`, and `11` for `lymfarm`,
as a sign that the sandbox kills tmux servers.
Septim has `kernel.print-fatal-signals = 1`,
so the kernel logs every process a fatal signal ends, deliberate ones included.
Tests send such signals on purpose:
`internal/gaterun` runs `kill -ABRT $$` and `internal/gatecli` runs `kill -SEGV $$`.
An `internal/gatecli` integration test runs a test binary that keeps cores busy until the CPU watchdog quits it,
which fits the `busy.test` lines with signal 3.
None of the twelve runs added a kernel line, and none of them ended a tmux server by a signal.
What ends `lymfarm` with signal 11 was not traced; it is not on the tmux tests' path.

## The test binary that held its slot for 16 minutes

Without a shell, reed waits up to 90 s for a session that never starts:
two subtests of run 3 failed after 100 s each with `tmux session did not start within 1m30s`.
Under the runner the same subtests failed at once (run 2), because the session's end was seen first.
A farm run uses the runner, where run 2 showed no such wait,
so these waits do not explain the `reedengine.test` that idled for over 16 minutes; what held it was not found.
That run was not reproduced, so this stays an explanation, not a measurement.

## What was not covered

- `TestRunnerMode` and `TestSmokeStatusStrandAcrossDriverSeeds`, both in the trial's failure list, were not run.
  `TestRunnerMode` is a tier1 test that builds the farm binary from source and starts runners itself,
  so its failures on the farm may have another cause.
- No whole package ran, so whether the two variables clear every failure of the trial is not measured.

## Proposed fix

Give every farm run a shell and a UTF-8 locale in the runner, beside its other run settings:

- In `internal/farmserve/runner.go`, add `SHELL=/bin/sh` and `LANG=C.UTF-8` to the runner's base environment,
  so a sent entry can still override them.
  `/bin/sh` and the `C.utf8` locale are in Ubuntu's base distribution, and Septim has both.
- Pin both in `TestRunnerMode`'s subtest `ACommandGetsTheRunsEnvironmentOverTheSentOne`,
  which already checks each entry the runner sets.
- Keep tier2 off the farm until the fix lands, and prove it with one tier2 run of `./internal/reedengine` on the farm.

Two weaker options were left aside:

- A login shell other than `nologin` for `lymfarm-run` fixes only cause 1,
  and a run would still depend on the machine's account database.
- Making reed's formats robust to a non-UTF-8 client fixes only cause 2,
  and leaves other tools in a run without a locale.

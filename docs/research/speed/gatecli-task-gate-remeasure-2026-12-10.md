# gatecli's task-gate tier1 re-measured at a quieter load, 2026-12-10

```yaml
date: 2026-12-10
commit: 3e7486a84
by: ts-gatecli-task-followup-10b2e5, darn writer on claude-opus-5-5
status: open
outcome: >-
  open; nothing has yet acted on the study.
```

Whether `internal/gatecli`'s tier1 time in a task's own gate meets its 20 s target
now that its four farm-rig tests run at landing only and its detached-run join waits a cap computed from the lease
(`2aebe620f`, ranks 1 and 4 in part of [test-speed-deep-analysis-2026-12-10](test-speed-deep-analysis-2026-12-10/report.md)).
That change's own after calls read 23.8 s alone and 26.6 s beside another worktree's tier2 run, at loads of 28 to 31.
The study changes no code and no test.

## Findings

- **The package meets its 20 s target in a task's gate.**
  Two calls read 10.9 and 10.7 s of test time, at loads of 10.3 and 12.3 on 12 threads.
- **The earlier after figures were load.**
  The same tests read 23.8 and 26.6 s at loads of 28 to 31, and 10.7 to 10.9 s here.
  No commit has changed `internal/gatecli` since `2aebe620f`.
  The deep analysis estimated about 12 s and measured 11.5 s for the same tests at a load of 23.
- **No further cut is needed for the task gate.**
  The rest of rank 4 would take up to 3 s more and rank 6 saves nothing in a task's gate;
  rank 6 is the one left for the landing gate, which still runs the four rig tests.

## Method

- Each call: `lym gate test --wait --no-carry --host local --gate darn-write ./internal/gatecli -- -count=1 -v`,
  from this worktree at `3e7486a84`, one at a time in the foreground, with bash's `time` in front.
  `darn-write` runs tiers 0 and 1 over the package; tier0 is covered by tier1 and was not run on its own.
- `lym gate status` and `/proc/loadavg` were read right before each call.
  **Load** is the 1-minute load average read then.
- **Test** is the time on go's `ok` line; **Wall** is the gate's wall time of the tier1 run.
- **Other gate runs** are read from the hub's gate run records, by start and end time.
- `TestVitestJUnitContract` skipped in both calls, since this machine has no `node`.

## The calls

Seconds.

| Call | Test | Wall | `time` real | Load | Other gate runs |
|---|---|---|---|---|---|
| 1 | 10.9 | 15.3 | 17.4 | 10.3 | another worktree's `internal/loomcli` tier1 run, over the whole tier1 run |
| 2 | 10.7 | 11.9 | 13.7 | 12.3 | none |

- The gate status read before call 1 showed no slot held;
  the other worktree's tier1 run took the second slot 1.4 s before call 1's tier1 run started, and ended 3.5 s after it.
  Call 1's wall of 15.3 s against call 2's 11.9 s is the visible cost; its test time moved by 0.2 s.
- Call 2 logged three waits for heavy-tree units, of 1.3 to 1.8 s; call 1 logged none of 1 s or more.

The longest top-level tests:

| Test | Call 1 | Call 2 |
|---|---|---|
| `TestGateTest_LiveFlowsOverOneHub` | 10.3 | 9.9 |
| `TestGateTest_DetachedRun_FrontLifeCycle` | 9.1 | 8.9 |
| `TestGateTest_ScopeFlows` | 8.1 | 7.3 |
| `TestGateTest_FailureAndObserverFlows` | 4.0 | 4.3 |
| `TestGateTest_PackageBudget` | 3.5 | 4.2 |
| `TestFarmPair` | 3.5 | 3.9 |
| `TestFarmListenAuthenticatesTheFarm` | 2.9 | 3.6 |
| `TestGateRedFirst` | 2.7 | 3.5 |

- The package's time is that of its longest test, `TestGateTest_LiveFlowsOverOneHub`, and the binary's start and end.
  No farm-rig test is in the call, and no light test waited behind one.

## Limits

- Two calls, at loads of 10 to 12 on 12 threads; the machine was not idle.
- Call 1 ran beside another gate run, so only call 2 is a call alone.
- The landing gate's time, which still holds the four rig tests, was not measured.

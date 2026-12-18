# Whole-tree tier2 on Neve at -p=4, 6 and 8

```yaml
date: 2026-12-18
commit: b9ef024ac
by: neve-gate-parallelism-bench, darn writer on claude-opus-5-5
status: open
outcome: >-
  open; the broker smoke test's caller calls that end on the host's answer now run under the 30 s loaded cap,
  so the 3 s answer window that failed at `-p=8` is widened; raising Neve's fallback to `-p=8` is not decided.
```

A measurement report: it records three gate calls on Neve on 2026-12-18 and is not kept current.
Times are seconds.

## Question

Neve runs each gate tier at `-p=4` and `GOMAXPROCS=4` on 12 threads when the farm is not reachable.
Does a higher value shorten a whole-tree `tier2` call on Neve without slowing the agents' work beside it?

## Method

The operator ran three calls from this task's worktree, one at a time, at commit `b9ef024ac`:

```sh
lym gate test --tier 2 --all --host local --no-carry -- -p=4 -cpu=4
lym gate test --tier 2 --all --host local --no-carry -- -p=6 -cpu=6
lym gate test --tier 2 --all --host local --no-carry -- -p=8 -cpu=8
```

The gate's config and code were not changed.
The words after `--` reach `go test` and set each value:

- `-p=N` on the command line overrides the `-p` in the tier's `GOFLAGS`, so `go test` builds and runs N packages at once.
- `-cpu=N` sets `GOMAXPROCS` to N inside every test binary.
- `go vet` and the `go` command's own compiles keep `GOMAXPROCS=4` from the tier's env.
  The `-p=6` and `-p=8` settings are therefore only partly what the question names.

`-cpu` also keeps the gate's cost ratchet from judging packages and re-running any it finds past their baseline,
so no call ran a package twice.
The `-p=4` call passed `-cpu=4` as well, so that all three calls ran under the same rules.

The "at most two other runs" condition was dropped:
the hub never fell that low, so the operator had the calls run under the load the hub had.
Each call ran with seven other runs in flight, the same seven throughout.
No call was repeated.

Sources:

- Wall time, slot wait and test counts: `lym gate report --slug neve-gate-parallelism-bench` and each call's run record.
- CPU time and processes: the cost lines each test binary prints into the call's log, summed over the call's binaries.
  This CPU time is the test binaries' and the children they waited for;
  it leaves out `go vet` and the compiles.
- Load: `/proc/loadavg`'s one-minute value and the count of running entries, sampled about once a minute.
  The load average counts the call's own processes too.

## Results

| Setting | Wall | Slot wait | Package seconds | Package seconds / wall | CPU user + system | Processes | git calls | tmux servers | Failed |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| `-p=4` | 559.3 | 0.0 | 1,809.7 | 3.2 | 846.3 + 429.5 = 1,275.9 | 131,255 | 130,709 | 97 | 1 |
| `-p=6` | 518.7 | 46.5 | 2,576.6 | 5.0 | 952.4 + 472.8 = 1,425.2 | 131,365 | 130,819 | 97 | 1 |
| `-p=8` | 440.9 | 0.0 | 2,843.4 | 6.4 | 967.6 + 480.1 = 1,447.7 | 131,375 | 130,828 | 97 | 2 |

Every call discovered 44,580 tests over 269 test binaries and skipped 53.
Wall time is the run's own and leaves out the slot wait.

| Setting | Call | Start–end | Other runs | Load average, min–max (mean) |
| --- | --- | --- | --- | --- |
| `-p=4` | `1797577544435432428-1782551` | 08:05:44–08:15:04 | 7 | 37.7–66.8 (48.9) over 5 samples; 23.5 two minutes before the start |
| `-p=6` | `1797578105267471370-2142538` | 08:15:52–08:24:31 | 7 | 43.5–78.7 (63.1) over 7 samples |
| `-p=8` | `1797578671308282790-2661356` | 08:24:31–08:31:52 | 7 | 47.8–83.1 (63.1) over 6 samples |

The other runs were `farm-skipped-tests-run-local`, `tenting-dotnet-nuget-denied`, `farm-release-swap-back`,
`tmuxkit-closure-cut`, `hubforge-pair-templates`, `git-lookups-in-process` and `costkit-kernel-counts`.

## Findings

1. **Wall time falls with `-p`.**
   Against `-p=4`, `-p=6` took 40.5 s less (7.2 %), and `-p=8` took 118.4 s less (21.2 %).
   The `-p=4` call ran under the lowest load of the three and was still the slowest,
   so load does not explain the drop.
   Each setting ran once, so the size of the `-p=6` gain is within what load alone could move.
2. **CPU time rises less than wall time falls.**
   Test-binary CPU rose by 149.3 s (11.7 %) at `-p=6` and by 171.8 s (13.5 %) at `-p=8`.
   Averaged over its wall time, the call held 2.3 cores at `-p=4`, 2.7 at `-p=6` and 3.3 at `-p=8`.
   Processes, git calls and tmux servers stayed the same, so the extra CPU is contention, not extra work.
3. **Each package runs slower as more run at once.**
   Summed package time rose from 1,810 s to 2,577 s and 2,843 s.
   The ratio of package time to wall time, 3.2, 5.0 and 6.4, shows `-p` took effect as set.
4. **At `-p=8` a load-bound test failed.**
   `internal/creelcli`'s `TestSmokeTentedCallerReachesTheHostOnlyThroughTheBroker` failed after 125 s:
   a `reed remove` through the broker got no answer on the creel socket within its 3 s window.
   It passed at `-p=4` in 65.5 s and at `-p=6` in 170.3 s.
   The load average reached 83.1 during that call, its highest sample.
   A failed call costs a re-run, which would take more than the 118 s that `-p=8` saved.
5. **`TestTypingLag` failed in all three calls.**
   It asserts that the reed server's status-format lines hold a `#()` job and found none.
   It fails at every setting, so it has no bearing on the comparison; the finalize key skips it.
6. **The effect on the agents beside the call is not measured.**
   The only signal is the hub's load average, which counts the call itself.
   The `-p=6` and `-p=8` calls ran under the same mean load of 63.1, against 48.9 for `-p=4`,
   and other runs' load moved during the calls, so the difference cannot be put down to the setting.
   The setting adds about one core of average use at `-p=8` on a 12-thread machine
   whose load average stayed above 37 during every call.

## Recommendation

None yet: keep `-p=4`.
`-p=8` is the only setting with a gain larger than load could explain,
but its one call failed a test on a 3 s answer window under load,
and a failed call costs more than the time it saved.
Two ways forward need a decision:

- Repeat the `-p=8` call, as the study allowed but did not do, to see whether the `creelcli` broker failure recurs.
- Widen the 3 s answer window that failed, then raise Neve's fallback to `-p=8`.

`-p=6` saved 7 % on a single call and is not worth a change alone.

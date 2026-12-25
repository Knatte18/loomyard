# Landing gate times on Septim before and after its new CPU

```yaml
date: 2026-12-25
commit: 4efd326e5
by: farm-new-cpu-gate-times, darn writer on claude-opus-5-6
status: open
outcome: >-
  open; nothing has yet acted on the study.
```

The runs do not use the whole new CPU: WSL2 on Septim gives the farm 16 of its 32 hardware threads,
through `processors=16` in `.wslconfig`.
The old CPU also gave 16, so this study compares the two at the same thread count.

At 16 threads a landing gate's `tier2` takes 22 % less wall time on one commit and 35 % less on the other, and 23 % less CPU time on both.
That is outside the old CPU's noise:
every measured run took 57 to 58 s, and the fastest passed run on the old CPU took 67.9 s.
The CPU time is the firmer figure, since each old wall time is a single run.

On 2026-12-25 Septim's Ryzen 7 9800X3D (8 cores, 16 threads) was replaced with a Ryzen 9 9950X3D (16 cores, 32 threads).

## Results

Each call was `lym gate test --gate finalize --no-carry --host farm` in a checkout of the commit.
Only `tier2` is compared; it covers `tier0` and `tier1`.
New figures are medians of three measured runs.

| Commit | CPU | Wall s | CPU s | Passed | Skipped | Failed |
|---|---|---|---|---|---|---|
| `07eeb1630` | old, 1 run | 73.8 | 535 | 39,734 | 59 | 0 |
| `07eeb1630` | new | 57.9 | 412 | 39,741 | 56 | 0 |
| `1087ffa43` | old, 1 run | 89.4 | 529 | 39,764 | 57 | 0 |
| `1087ffa43` | new | 57.7 | 410 | 39,764 | 57 | 0 |

CPU seconds are those `lym gate report` sums over the test packages, so they leave out builds and vet.

**The old CPU's noise.**
From 2026-12-24 to the swap, 22 `finalize` runs on Septim passed `tier2`:
median 95.7 s, middle half 78.0 to 110.6 s, range 67.9 to 163.5 s.
They ran on different trees, and some shared the farm with other runs, so this spread is wider than that of one commit on an idle farm.

**Every new run**, in the order they ran, all on 2026-12-25.
The farm's queue and slots were empty before each of the first eight calls and before the last pair.
The load is Neve's one-minute average as the call started; Septim's own load was not read.

| Start (+01:00) | Commit | Use | Wall s | CPU s | Neve load |
|---|---|---|---|---|---|
| 11:36:03 | `07eeb1630` | warm-up | 98.0 | 422 | 0.71 |
| 11:37:59 | `07eeb1630` | measured | 57.7 | 412 | 0.90 |
| 11:39:10 | `07eeb1630` | measured | 58.4 | 416 | 1.48 |
| 11:40:21 | `07eeb1630` | measured | 57.9 | 410 | 1.61 |
| 11:41:33 | `1087ffa43` | warm-up | 78.0 | 410 | 2.36 |
| 11:43:05 | `1087ffa43` | measured | 57.9 | 412 | 1.21 |
| 11:44:16 | `1087ffa43` | measured | 57.7 | 403 | 1.01 |
| 11:45:26 | `1087ffa43` | measured | 57.4 | 410 | 1.59 |
| 11:46:38 | `07eeb1630` | extra, alone | 58.0 | 407 | 1.31 |
| 11:47:47 | `1087ffa43` | extra, alone | 58.0 | 416 | 0.97 |
| 11:51:10 | `07eeb1630` | pair | 93.0 | 434 | 0.77 |
| 11:51:10 | `1087ffa43` | pair | 92.7 | 439 | 0.77 |

The two extra runs were meant as the pair but ran one after the other, so the pair was run again.
They are left out of the medians.

**Two at once.**
The pair held both slots from the same second.
Two gates together took 93 s, against about 116 s one after the other: 20 % less for both, while each one waits 60 % longer.
No pair on the old CPU was measured.

**The farm** offered two run slots and a RAM root of 23,904 MB, of which 20,173 to 23,904 MB was free before the calls.
Go built with `-p=16` in the old runs and the new ones.

## The longest packages

Seconds of wall time per package on Septim; the new figure is the median of the six measured runs.

| Package | Old, `07eeb1630` | Old, `1087ffa43` | New |
|---|---|---|---|
| `internal/gatecli` | 52.6 | 47.7 | 39.2 |
| `internal/loomcli` | 32.4 | 33.3 | 25.6 |
| `internal/viewcli` | 17.3 | 16.9 | 16.7 |
| `internal/battencli` | 19.5 | 18.4 | 14.6 |
| `internal/boardengine` | 14.7 | 14.4 | 13.3 |
| `internal/shuttleengine/claudeengine` | 10.6 | 10.1 | 9.9 |
| `internal/reedcli` | 11.7 | 12.7 | 9.7 |
| `internal/reedengine` | 11.7 | 11.3 | 9.2 |
| `cmd/lym` | 13.9 | 14.3 | 8.9 |
| `internal/fabriccli` | 10.1 | 9.9 | 8.4 |

`internal/gatecli` probably holds a lone gate up more than CPU does.
It alone runs for 39 of the 58 s, so the gate cannot end sooner than that plus the package's own build.
The tests used 410 CPU seconds in 58 s, about 7 of 16 threads on average, though builds and vet add to that by an amount not recorded.
With two gates at once CPU does count: `internal/gatecli` then took 68 and 70 s.
When each package started was not read, so the share of the other 19 s that goes to vet, build and transfer is unknown.

`internal/viewcli` and `internal/shuttleengine/claudeengine` hardly gained, which suggests that they mostly wait rather than compute.

## Failures and crashes

No `tier2` test failed and no compiler crashed in the twelve calls.
That is about 15 minutes of load and no proof that the machine is stable.

`tier4` failed in all twelve, with the same two tests:
`TestRepo_ReadsRealGitHub` in `internal/hubissues` and `TestHead_RealGitHub` in `internal/reviewtask`.
They ran on Septim, where a run could not look up `api.github.com`.
The cause is the forced `--host farm`, not the CPU: in both old landing gates `tier4` ran on Neve.

## Are the trees the same

The gate records of the two old runs hold no commit or tree, so the trees cannot be confirmed from them.
The tests agree:

- **`1087ffa43`:** the old and new runs passed and skipped exactly the same tests by name.
- **`07eeb1630`:** the only difference is three tests skipped in the old run that now run,
  `TestDeriveDiff_ReadsTheWorkspaceFromCargo`, `TestNextestJUnitContract` and one Rust row of `TestFormat`.
  With their subtests they are the 7 extra passes.

The old gate of `07eeb1630` was alone on Septim when it was placed, but two short `tier0` runs, of 18 and 6 s, started there while it ran.
No other run is recorded on Septim during the old gate of `1087ffa43`, although that was the slower of the two.

## Next steps

1. Raise `processors` in Septim's `.wslconfig` to 32 and run the same calls again.
   It is the only way to see what the other 16 threads give, and it restarts WSL.
2. Find what `internal/gatecli` waits for in its 39 s, since more threads alone may not shorten a lone gate.
3. Keep two run slots on Septim until step 1 is measured: two gates at once already finish sooner than two in a row.

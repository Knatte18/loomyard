# Kernel count spread across ten runs of one package

```yaml
date: 2026-12-18
commit: b98aee88a
by: costkit-kernel-counts, darn writer on claude-opus-5-5
status: open
outcome: >-
  open; no call is judged against the kernel counts yet:
  the same ten runs of a git-heavy package, and on Septim, are to be made first.
```

The cost line now carries counts the kernel keeps, with no root:
`rchar`, `wchar`, `syscr` and `syscw` from `/proc/self/io`,
and the reaped children's page faults and context switches from `getrusage(RUSAGE_CHILDREN)`.
The test binary is a child subreaper, so a daemon such as a tmux server is reaped and counted.
This study asks how far each count moves between runs of the same tests on the same machine,
set beside CPU time, which rises with the machine's load.
A count whose spread is small enough can hold a package to a baseline across loads and machines.

## Method

`internal/reedengine`'s tier2 ran ten times on Neve, one call after another,
each `lym gate test --no-carry --tier 2 --host local ./internal/reedengine` on commit `b98aee88a`.
`--no-carry` makes each call run the tests, which an unchanged tree would otherwise carry from the call before.
The package was chosen because it starts 44 tmux servers, daemons that only the subreaper counts, and no git process.
All ten calls passed, each running all 1,377 of the package's tier2 tests.
Each call's figures are the `lym test cost:` line its test binary printed, read from the call's run log.
Other runs used the machine at the same time, so the load differed from call to call:
the package's wall time ranged from 7.3 to 33.3 seconds.

Two earlier calls measured an older build of the kit, whose reaper let an orphan stay a zombie while a test polled it;
one of them failed on that.
Neither is among the ten.

## Results

One row per call; CPU time is user plus system seconds.

| run start (UTC) | CPU s | sleep s | read bytes | write bytes | read calls | write calls | minor faults | major faults | voluntary switches | involuntary switches |
|---|---|---|---|---|---|---|---|---|---|---|
| 08:13:22 | 32.62 | 6 | 294023630 | 5014909 | 427385 | 15363 | 3337086 | 443 | 42097 | 36351 |
| 08:13:31 | 32.74 | 7 | 291831009 | 4825394 | 429431 | 15307 | 3327288 | 451 | 42213 | 37949 |
| 08:13:42 | 34.68 | 9 | 294154386 | 4658730 | 436186 | 15337 | 3331603 | 387 | 43344 | 49428 |
| 08:14:19 | 41.93 | 7 | 298376144 | 4663414 | 449996 | 15453 | 3321531 | 214 | 43250 | 96720 |
| 08:15:43 | 39.92 | 5 | 298539483 | 4832254 | 450694 | 15423 | 3320564 | 202 | 44084 | 90538 |
| 08:15:57 | 36.46 | 3 | 295110335 | 4821208 | 438983 | 15381 | 3329999 | 286 | 43618 | 65630 |
| 08:16:18 | 39.77 | 7 | 296843538 | 4645999 | 451108 | 15372 | 3329008 | 236 | 44428 | 84398 |
| 08:16:32 | 35.42 | 6 | 294479919 | 4639284 | 440247 | 15390 | 3326912 | 366 | 43415 | 57379 |
| 08:16:43 | 35.60 | 7 | 292154183 | 4627168 | 439341 | 15302 | 3325995 | 363 | 43094 | 66442 |
| 08:16:55 | 36.46 | 6 | 293566263 | 4795552 | 447213 | 15334 | 3322518 | 415 | 43536 | 75140 |

The spread of each count over the ten calls:
the coefficient of variation is the sample standard deviation over the mean,
and the ratio is the largest value over the smallest.

| count | mean | coefficient of variation | largest over smallest |
|---|---|---|---|
| CPU seconds | 36.56 | 8.5 % | 1.285 |
| sleep seconds | 6.3 | 24.9 % | 3.0 |
| read bytes | 294907889 | 0.8 % | 1.023 |
| write bytes | 4752391 | 2.7 % | 1.084 |
| read calls | 441058 | 1.9 % | 1.056 |
| write calls | 15366 | 0.3 % | 1.010 |
| minor faults | 3327250 | 0.2 % | 1.005 |
| major faults | 336 | 28.1 % | 2.233 |
| voluntary switches | 43308 | 1.7 % | 1.055 |
| involuntary switches | 65998 | 31.9 % | 2.661 |

Processes (130), tmux servers (44) and git calls (0) were the same in every call.

## Reading

Six of the eight kernel counts moved far less than CPU time did.
Minor faults, write calls and read bytes stayed within 2.3 % of their least value;
read calls, voluntary switches and write bytes within 8.4 %.
CPU time moved by 28.5 % between its least and largest value on one machine.

Two counts move with load as CPU time does, or more:
involuntary context switches, which count the times the scheduler took a child off the CPU,
rose with the busier calls, from 36,351 to 96,720;
major faults, which depend on what the page cache already holds, ran from 202 to 451.
Neither can hold a package to a baseline any better than CPU time.

The read and write calls and their bytes are no count of work alone:
they include the test binary's own reads of `/proc` and the tmux servers' reads of their sockets,
which a busier machine spreads over more calls.
That is the likely cause of read calls' 5.6 % ratio against read bytes' 2.3 %.

## What this suggests for gating

- Minor faults, write calls and read bytes could hold a package to its baseline with a margin of a few percent.
- Read calls, voluntary switches and write bytes would need a margin near 10 %.
- Major faults and involuntary switches should stay recorded and unjudged.

This is one package on one machine.
Before any count is gated, the same measurement on a package dominated by git processes,
and on a second machine such as Septim, would show whether the spread holds where the work differs.

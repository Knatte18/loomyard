# What uses the CPU in the hub's services

```yaml
date: 2026-11-30
commit: 4dc99a25d
by: hub-services-cpu-profile, darn writer on claude-sonnet-5-5
status: acted-on
outcome: >-
  fixes 1 to 6 landed,
  among them the dropped-entry check through git (`73d4e0898`, `record-history-check-cpu`)
  and a dobby tick that reads only changed runs (`81ad917b3`, `dobby-tick-judges-all-runs`);
  the pprof hook is still open.
```

A measurement report: it records one analysis on 2026-11-30 and is not kept current.
Clock times are local (UTC+1), and the machine has 12 CPUs.
It follows [gate-cpu-study](gate-cpu-study.md).

**No CPU profiles were taken.**
`perf` was refused to the user (`kernel.perf_event_paranoid=4`), and `lym` has no pprof hook.
The figures are `/proc` counters, `pidstat` samples, `lym`'s trace and daemon logs, and two read verbs run under `time`.
Where a cause comes from reading the code rather than from a measurement, the text says so.

## Result

- **`lym loom step` at a full CPU.**
  The check that a decision record dropped no entry reads the records branch's history in-process.
  `lym loom validate-discussion`, which runs that check, took 37.6 s of wall and 44.6 CPU-seconds and started no `git`.
- **A second, shorter full-CPU stretch** is Webster binding plan handles after a batch, a few seconds each time.
- **`beam dobby`** works in bursts of about 1.2 CPU-seconds, one every 7 s on a busy hub.
- **`batten overview`** used 10 to 12 % of a CPU under both loads, to redraw one pane.
  It reads the runs the way the dobby does, a second time over.
- **`creel daemon`** used about 10 % of a CPU in the busy hub, two thirds of it in processes it started.
- **`reed watchdog`** was not asked about, and reads an orch's whole 194 MB transcript several times in ten minutes.
- **A defect:** the dobby logged `pair removed` 333 times in under eight hours for one pair that is still on disk.

Together the long-lived services used 0.57 and 0.67 of a CPU in the two windows.

## The two windows

| Window | Start | Length | `pidstat` interval | Machine busy | Processes and threads per second |
| --- | --- | --- | --- | --- | --- |
| 1 | 19:49:30 | 570 s | 5 s | 1 949 of 6 784 CPU-s (29 %) | 333 |
| 2 | 20:00:49 | 571 s | 1 s | 3 862 of 6 779 CPU-s (57 %) | 1 118 |

Per process, from the difference of `/proc/<pid>/stat` and `/proc/<pid>/io` across each window.
"Own" is the process's CPU, and "reaped" is that of the children it waited on.
The rows are the processes of the `loomyard` hub, in CPU-seconds.

| Process | Window 1 own | reaped | read | Window 2 own | reaped | read |
| --- | --- | --- | --- | --- | --- | --- |
| `batten overview` | 47.7 | 11.5 | 1.06 GB | 55.8 | 14.1 | 1.20 GB |
| `beam dobby` | 31.7 | 42.0 | 0.89 GB | 42.7 | 49.7 | 1.14 GB |
| `creel daemon` | 19.2 | 39.2 | 0.37 GB | 20.0 | 39.9 | 0.29 GB |
| tmux server | 25.3 | 46.3 | 0.04 GB | 30.1 | 55.3 | 0.05 GB |
| `reed watchdog` | 13.2 | 1.2 | 1.19 GB | 23.4 | 1.4 | 1.79 GB |
| `orch watch` | 7.2 | 4.1 | 0.38 GB | 8.3 | 4.8 | 0.42 GB |

The machine held two more hubs.
Over all three, the rows above came to 322 CPU-seconds in window 1 (17 % of busy CPU) and 383 in window 2 (10 %).
The dobby's reaped time includes the batten passes it starts, and the tmux server's includes what ran in its panes.

Over their lifetimes the figures agree: the dobby had used 10.1 % of a CPU over seven days and read 6.2 TB,
and the overview 7.8 % over seven and a half hours.

## `lym loom step` at a full CPU

### The dropped-entry check

The check holds a decision record to its committed versions (`recordHistory`, `internal/loomcli/projectrecord.go`).
By reading the code, it does two walks through go-git:

1. `TrailerCommits` walks the whole first-parent history of the records branch.
2. `CommittedAnchoredFileHistory` then lists every commit that touched the record,
   through go-git's log with a file name filter (`PathRevisions`, `internal/gitrepo/blobread.go`).

The records branch held 13 156 commits,
in a repository of 502 986 packed and 145 578 loose objects (925 MB loose).

| Measured | Wall | CPU | Peak memory | `git` processes |
| --- | --- | --- | --- | --- |
| `lym loom validate-discussion -vv` | 37.6 s | 37.6 user, 7.0 kernel | 256 MB | none |
| `git log --first-parent` of the same record path | 0.14 s | 0.07 user | 43 MB | itself |

The two rows are not the same work, since the verb checks more and walks twice.
They show the size of the gap, not its split: which walk costs what was not measured.

`lym loom step` runs the same check in the discussion rows and in `Darn-Write`'s guard,
and `lym loom decision add` runs it too.
One `decision add` in window 1 used 18.7 CPU-seconds at up to 126 % of a CPU.
The earlier study saw one `loom step` at 100 to 126 % for about 50 s.
This check would fit that, but the process was not identified.
The cost grows with the records branch, which every run commits to.

### Handle binding

One `loom step` of a Webster run went above 40 % of a CPU in two stretches of window 2, at 20:02:00 to 20:02:03
(peak 101 %) and 20:08:59 to 20:09:01 (peak 84 %).
Its trace log shows the `planglyph` delta and the `webster: handle bind` lines in those seconds.

The `loom step --until-stop` drivers used 2 to 5 CPU-seconds a window.

## `beam dobby`

In window 2, 90 of its 92 CPU-seconds fell into 77 bursts, 1.17 CPU-seconds each on average.

`lym beam status -vv`, which lists the runs the way a dobby tick does, took 1.8 s of wall and 1.84 CPU-seconds
with four runs in flight and two landed pairs left on disk.
It started 31 `git` processes: 10 `rev-list`, 8 `merge-base`, 6 `cat-file`, 4 `log`, 2 `merge-tree` and a version probe.

From the code:

- The loop wakes on every change in the directories it watches, at most once a second (`internal/dobbyengine/loop.go`),
  and a tick judges every run again, whatever changed.
- A tick loads `board.json` (120 KB) several times.
- `gitrepo.New` is called per read, so each read opens a new go-git handle and indexes the packs again.

The share of each in the CPU was not measured.

### `pair removed` for a pair that stays

`dobby.log` held `teardown <slug>: pair removed` 333 times for `darn-asks-parent-deferred-428132`
(11:30 to 19:13 UTC) and 238 times for `plan-ahead-plan-inputs`, about once a minute each.
Both pairs were still on disk and in `git worktree list`.

From the code: `tearDownLeftover` (`internal/beamcli/dobbydeps.go`) returns no error when `landedPairStays` keeps the pair.
The dobby reads no error as removed, so it logs the removal, retries after one probe interval with no backoff,
and regenerates the hub workspace file each time.
No test confirmed this.

## `batten overview`

It used 59 and 70 CPU-seconds in the two windows, nearly the same while the machine's load doubled.

From the code, each poll of the pane (every 1 to 8 s, `internal/statuspane/pane.go`):

- builds the dobby's view (`DobbyViewReader.Read`), which lists and judges every run as the dobby does;
- reads and judges each run once more for what it owes (`DobbyRunCells.Of`);
- counts the other dobbies' runs, reads the released tasks and lists the hub's orchs.

The view's run listing also settles code tips and starts pushers (`runpusher.StartIfAhead`),
so a display pane acts on runs, and its trace log shows it starting pushers.
The help of `lym beam status`, which builds the same view, says it starts nothing.

## `creel daemon`

The `loomyard` daemon used 19 to 20 CPU-seconds of its own and 39 to 40 in children in each window.
The two quieter hubs' daemons used about 7 each.
The figure did not fall in the quieter window.

From the code, listing the hub's strands asks each worktree that has strands for its tmux status.
Delivery does that every 1 to 8 s while mail pends, and a sweep every 30 to 50 s.
Which of the two started the processes was not measured.

## `reed watchdog`

It read 1.19 and 1.79 GB in the two windows, and in window 2 spent 19 one-second samples at 60 % of a CPU or more,
up to 141 %.

From the code, the name repair of each live strand reads the session's whole transcript to find its latest name line
(`internal/shuttleengine/claudeengine/sessionname.go`), every 10 to 60 s.
The prime orch's transcript was 194 MB, so the bytes read are about 6 and 9 whole reads of it.

## What to do

Ranked by what each would save.
Each is filed as a note.

| Rank | Fix | Saves |
| --- | --- | --- |
| 1 | Bound the dropped-entry check: stop the walk at the run's first commit, or ask `git` | about 40 CPU-s per check |
| 2 | Draw the overview from what the dobby already read, and act on nothing from a pane | up to 12 % of a CPU |
| 3 | Judge again only the runs whose files changed, and reuse one repository handle per tick | part of 16 % of a CPU |
| 4 | List strands for `creel daemon` without a tmux status per worktree | part of 10 % of a CPU |
| 5 | Read a transcript from where the last name check ended | up to 4 % of a CPU |
| 6 | Report a kept landed pair as kept, and back off its retries | a false log line and a retry a minute |
| 7 | Add a pprof hook to `lym` | nothing by itself; it splits the figures above |

**The pprof hook.**
The dobby, the overview and the dropped-entry check are worth profiling.
An environment variable naming a directory, under which a `lym` process writes its CPU profile on exit or on a signal,
needs no kernel setting.
It would split the in-process time between history walks, repository opens and board decoding,
which these counters cannot.

## Method

- `/proc/<pid>/stat`, `io` and `status` of every `lym` and tmux process before and after each window, and `/proc/stat`.
- `pidstat -T ALL -u -h -l` for the length of each window.
- Trace logs under each worktree's `.lym/logs/`, and `dobby.log`.
- `lym beam status -vv` and `lym loom validate-discussion -vv`, once each, under `/usr/bin/time`.
- A process that started and ended inside a window appears only in its parent's reaped time.
- The services ran the binary installed at the time; one older `loom step` ran a replaced binary.

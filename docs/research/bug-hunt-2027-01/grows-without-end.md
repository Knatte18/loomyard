# Bug hunt: what grows without end in a hub

```yaml
date: 2026-12-31
commit: c65337f8f
by: hunt-grows-without-end, darn writer on claude-opus-5-6 with claude-sonnet-5-6 readers
status: open
outcome: >-
  open; `reports-reread-whole-history`, `view-decodes-all-gate-records`, `cleanup-lists-emptied-runs`,
  `launch-manifests-never-removed` and `helper-reports-never-removed` are fixed;
  the other two filed faults are not yet acted on.
```

A hub does not fill its disk: every store measured in gigabytes has a bound, and the bound is applied.
What gets worse with age is the time of some calls, which read all of the history to answer about the newest part of it.
Four smaller stores and lists only grow.
No clean-up was shown to remove something still in use.

Six readers each took one part of the code and of one live hub, with commands that only read.
The writer then checked each fault below itself.
One was shown by a temporary test, which is not kept, and the others by commands on the hub.
The hub is nine weeks old and busy: about 500 commits a week land on its `main`.
The yearly figures are for 100 landings a week, scaled from what the hub holds now.
CPU times say more than wall times, since a dozen other runs shared the machine.

## Filed faults

Each is a board note labelled `bug` in the project `harness-checkup`, most harmful first.

| Slug | Fault | Now | After another year |
| --- | --- | --- | --- |
| `merge-base-reads-all-history` | Finding a branch point reads the whole history of the parent once the parent has moved, and `lym loom peers` does it for every run in flight. | 4 to 5 s a call with 12 peers; `git merge-base` takes 5 ms | 2.5 times as long |
| `reports-reread-whole-history` | The reports decode the board at every commit of the window and read every archived run again. | `lym report convergence` stopped at 15 minutes with its default window, and takes 61 s of CPU for 8 runs; `lym report landed` takes 124 s of CPU | 4 minutes of CPU more for each `landed` |
| `view-decodes-all-gate-records` | The hub view decodes every gate run record at each refresh, every 5 s, though the header uses none. | 35,936 records, 577 MB | the same, since records go after 14 days |
| `cleanup-lists-emptied-runs` | `lym cleanup` lists every run ever made as one to empty. | 2512 names, none with a file to remove | 5,200 names more |
| `detached-gate-output-stays` | The 14 days a detached gate call's output is kept count only when the same call is made again. | 14 of 18 calls past the bound, 20 MB; another holds 162 MB | about 85 calls more |
| `launch-manifests-never-removed` | Nothing removes the kept copy of a launch manifest. | 1581 copies, 11 MB with their locks | 10,000 files, 35 MB |
| `helper-reports-never-removed` | Nothing removes the reports of the triage, tidy, intake and piecer agents. | about 1,100 files, 6 MB | 10,000 files, 70 MB |

The first was seen to depend on the parent:
`lym loom peers` took 0.6 to 1.0 s while no commit had landed since the runs forked, and 4 to 5 s once 11 had.

The hub view's cost was shown by allocations, 300 beside 10 old records and 21,123 beside 1000.
No view was running, so its CPU was not measured.

## Not filed

- Origin's archive tags of the records repository stay for ever by default: 3249 now, some 5,200 more a year.
  That is the documented default of `fabric.origin_archive_tag_retention_days`, because the deletion cannot be undone.
  While it stands, `lym report landed` has no bound.
- Lock files named for a run stay on purpose, since removing one that a process may still open is unsafe.
  The hub's cache holds 4,666 for teardowns, 3,092 for pushers, 1,914 for the push ledger
  and 1,687 for the landing queue, all nearly empty.
  A year adds a few times 10,000 files and a few megabytes.
- Handoffs of the orch go only when somebody runs `lym cleanup --apply`: 261 files since 2026-12-02.
- `relay.log` of the Slack relay, `listener.log` of the farm listener and the orch's `watch.log` have no bound;
  each grows by a few kilobytes a day.
- The log archive has an age bound of 30 days but none on its size.
  It holds 26 GB, nearly all of it verify logs of some 3 MB each, and follows the landing rate.
- Every write of a gate record looks at every file of the run log, 43,000 of them; a plain `find` over them takes 0.2 s.
- Every line added to the hub's event record parses the whole record, 4.2 MB for its 14 days.
- Empty socket directories of stopped creel daemons stay under the temporary root until a reboot: 4,072 in eight days.
  By their names most are from tests.
- About 500 small directories from October and November stand in the user state directory;
  only three have been changed since.
- `testcover` in the hub's cache holds 56 MB that nothing has written since 2026-11-16.

## Tried without a fault

Shown by the age of the oldest file or by the last run of the clean-up:

- Log archive: oldest entry 30 days old.
- Gate run records: oldest 14 days old; their outputs stand at the cap of 4 GiB.
- Prebuilt test binaries: all from the same day.
- Event record and web log: oldest line 15 days old, which is the bound and its day of slack.
- Creel's journal and the forwards: 7 days.
- Trace logs: 3 days, but for processes still running.
- Usage samples of the status line: one day.
- Local archive tags: 30 days, but for one that origin does not hold, which is kept on purpose.
- Both repositories: compacted in full on the day of the hunt, with unreachable objects pruned.
- The board branch: folded by the daily squash, up to 2026-12-22.

Long-lived processes, by their figures under `/proc` and by reading:

- A dobby with a process eight days old went between 92 and 300 MB of its own memory within four minutes,
  so it is a peak and no growth.
  Its file handles and threads stood still.
- The creel daemons, farm listeners and peer links held 25 to 48 MB and at most 24 handles.
- The maps kept per run or per message in the dobby, creel, the peer service and the Slack relay
  lose their entries, or gain only bytes.

Clean-up that could remove what is in use, by reading:

- The sweep of temporary directories asks for the owner's lock,
  and the removal of session directories asks whether a process uses them.
- Store compaction prunes nothing while another pair is live.
- The sweep of shuttle run directories keeps runs that can be resumed.
- The farm's disk clean-up asks again for the oldest running grant as it removes.

Calls that answered within a third of a second on this hub: `lym version`, `lym creel hubs`, `lym board get`,
`lym board list` and `lym loom output-paths`.

## Not settled

- One dobby read 1.3 GB in over a million calls within a minute, with 14 runs in flight, and used almost half a core.
  Its open files gave no cause, and no tracer was attached to a live daemon.
  Whether that follows the number of runs or the hub's age is not known.
- The farm empties its RAM root after it has seen that no run is there, and does not ask again as it removes.
  A run granted in that moment could lose files it was told the farm holds. This was read and not shown.
- The temporary directories of agent sessions held 4.6 GB in memory.
  Those of a removed worktree go with it; which sessions the largest belong to was not found.

## Not tried

- The farm's stores on a machine that serves runs; only their code was read.
- A heap or goroutine profile of a live process, the hub view server and the farm server among them.
- The time of `lym creel post`, `lym loom step`, the pusher and the session hooks.
- `lym retro`, which another run was changing.
- The transcripts Claude Code keeps, and how much of them lym reads at a time.
- A hub on Windows, and one whose board and records share one repository.

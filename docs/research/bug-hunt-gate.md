# Bug hunt: the gate and the farm

```yaml
date: 2026-12-11
commit: 76d2af5ab
by: bug-hunt-gate, darn writer on claude-opus-5-5 with claude-sonnet-5-5 readers
status: acted-on
outcome: >-
  the eleven filed faults are fixed.
  `gate-old-faults` and `farm-old-faults` settled the unfiled ones, each fixed or left on purpose, as the report lists them.
```

A read-only hunt for faults no test caught in the packages that run gate tiers, hold gate slots, drive cold fixers, send tier runs to a farm and run drift.
It looked for faults that break a run or lose data:
races and missed locks, dropped errors, non-atomic state writes, stale reads, unbounded waits, unchecked paths, and docs the code contradicts.
Every filed fault was confirmed by reading the code at the commit above.
No test, bench or writing verb was run.

## Packages read

`internal/gatecli`, `internal/gaterun`, `internal/gatecore`, `internal/gatefixer`, `internal/gateslot`,
`internal/farmlisten`, `internal/farmserve`, `internal/farmwire`, `internal/farmcore`, `internal/cardverify`, `internal/verifyrun` and `internal/driftengine`,
with callees in `internal/proc`, `internal/state`, `internal/lock`, `internal/fsx` and `internal/loomcli` where a verdict needed them.

Coverage was uneven.
- `internal/gatecli`: the detach, farm, pair, green, closing, copies and card files, and `run.go`, `tierrun.go`, `build.go`, `cli.go`, `budget.go`, `report.go`, `status.go` and `only.go` read in full;
  `redfirst*.go`, `counters.go`, `tiers.go`, `scope.go`, `failurereport.go`, `junit.go`, `emptytier.go` and `gomodule.go` in part;
  `counterkinds.go`, `dotnetscope.go`, `importscope.go`, `junitcounter.go`, `redfirstpython.go`, `redfirsttypescript.go`, `scopekind.go`, `targetlist.go` and `tenting.go` only grepped for file, process, lock and sleep calls;
  `doc.go` read only where it covers the files above.
- `internal/gaterun`, `internal/gatecore`, `internal/verifyrun` and `internal/cardverify` read in full; `internal/gatefixer` in full but for `roles.go`.
- `internal/gateslot`: the pool, queue, wait, farm lease, run log, chooser and record files read in full; `config.go` in part; `tiers.go`, `language.go` and `configtemplate.go` only grepped.
- `internal/farmwire` and `internal/farmcore` read in full; `internal/farmlisten` in full but for `language.go`, `node.go`, `uvlock.go` and `npmlock.go`, read in part, and `pymarker.go`, not read.
- `internal/farmserve`: every file read in full but `probe.go`, the sandbox setup files and the files built for other platforms.
- `internal/driftengine`: the capture, compare, check, baseline, await, records, seal, amend, verbs, verdict, judge, step-run and verify files read in full;
  `spawn.go`, `expect.go`, `judgement.go`, `diff.go` and `loosened.go` in part; `seats.go`, `expectation.go` and `config.go` only grepped.

## Filed faults

Ranked by harm, most harmful first.
Each is a board note labelled `bug`.

| Slug | Fault |
| --- | --- |
| `card-line-kill-reused-pgid` | A card-verify run's `line.json` outlives its line, and superseding the finished run SIGKILLs any process group that later reuses that group id. |
| `farm-junit-fifo-hangs-run` | The farm opens a run's results file before checking its mode, so a FIFO there blocks the run forever and its slots are never freed. |
| `gatefixer-await-error-kills` | Any read error while a cold fixer is polled stops it as died, which also spends one of the visit's fixer attempts. |
| `gate-slot-inherit-any-holder` | An inherited `LYM_GATE_SLOT` is accepted when anyone holds that slot, so a process that outlived its tier lets later gate calls run outside the pool. |
| `drift-active-skips-slot-wait` | `driftengine.Active` misses a capture queued for a gate slot, so a Drift step waiting on a busy pool reads as idle. |
| `farm-dep-fetch-no-deadline` | Dependency fetches for a farm run use a client with no timeout while the farm lease is held, so a stalled registry blocks the call and the farm. |
| `farm-tree-store-wipe-sibling` | A failed farm checkout deletes the tree store while a granted sibling run counts on a tree the store was said to hold. |
| `farm-results-over-relay-buffer` | A results file the farm may send is larger than the listener's per-run buffer, so a lagging client loses a finished run's verdict. |
| `gate-run-record-name-collision` | Red-first's per-package runs in one process can share a run record name within one second, and the second replaces the first. |
| `gate-slot-hold-bound-doc` | The `gatecli` doc bounds a slot hold by one tier timeout, while retries, budget re-runs and the build all run inside one hold. |
| `card-verify-plan-edit-doc` | `runCard`'s comment says an edited plan is refused; only a plan that lost the card is. |

## Faults left unfiled

These were read in the code but not filed; unlike the filed faults, not every one was read a second time.
Each is narrow, documented as intended, or ranked below the eleven filed.
A twelfth candidate, that the farm listener's accept loops claim to spawn nothing, did not hold:
the phrase there means no child process, as in the package's other waits.

### Fixed

- `lymnet/farmserve/update.go`: an update renamed the installed server away before it renamed the new one into place,
  so a kill between the two left no binary to start the farm from.
  The old binary is now copied aside, and the new one takes its path in one rename.
- `internal/gatecli/detachfixer.go`: a fixer record that failed to read was logged and the gate ran as if no fixer were live.
  The call now ends with exit 1 and the way forward, and the gate does not run over a tree a fixer may still edit.
- `internal/gatefixer/await.go`: a reply that failed to read returned done with an empty reply.
  The reply now says that it could not be read, and why.
- `internal/cardverify/runner.go`: a deadline of the caller's context read as the line's own timeout, `timed out after 0s` for a gate call.
  It now reads `stopped at the caller's deadline`.
- `internal/driftengine/recordsguard.go`: `WriteRecords` read, wrote and committed the records with no lock across the three.
  Eight writes at once lost two of the eight changes; one lock now covers a write from its read to its commit, and a restore.
- `internal/gateslot/doc.go` said only three joins derive a directory, and now names the queue and run-log directories too.
- `internal/driftengine/doc.go` said the await commits on every way out; it had been corrected before `gate-old-faults`.

### Left on purpose

- `internal/gatecli/detachfront.go`: the run id read from `current.json` is joined into a path with no check.
  A process that can write that file can already write the run files the path would reach.
- `internal/gatecli/green.go`: a green record that fails to decode is removed outside its lock, so a concurrent writer's entry can be lost.
  The cost is a re-run, which the code documents.
- `internal/gateslot/wait.go`: a crashed waiter's wait record is skipped but never removed.
  It is a small file that no reader shows.
- `internal/gateslot/pool.go`: `Lease.Release` called twice removes the record of the slot's next holder.
  No caller releases twice.
- `internal/gatefixer/spawn.go`: the live-record check and the save of a new fixer are not under one lock, so two drivers of one visit could both spawn.
  No path runs two at once, and a lock would be held through an agent's start.
- `internal/gaterun/command.go`: a zero sample period with watching set makes the CPU watchdog poll in a tight loop.
  Every caller sets the period, the one that sends it to a farm included.
- `internal/driftengine/steprun.go`: after a kill that fails, the step waits on its child with no bound while it holds the slot and capture lock.
  Nothing a test can reach makes the kill of an own child fail, so the fault is not shown, and a bound would free the slot and the lock under a command that still runs.
- `internal/driftengine/expect.go`, `haltfindings.go`, `copyfile.go`: the listing, findings and snapshot copies are written in place.
  Nothing durable depends on them, and the next pass writes them again.
- `internal/gatecli/farmlistenerstart.go`: the wait for a replaced farm listener to drain has no deadline and holds the listener start lock.
  The wait is deliberate, so that no run in flight is cut, and it says on stderr what it waits for.
  It ends with the listener's process, and the listener ends once its last run and release install have.
- `internal/gatecli/counters.go`: the line reader's pending buffer has no bound on output with no newline.
  The gate keeps the whole output of a tier in memory for its log, so a bound there would save nothing,
  and it would cut a long `go test -json` event in two.
- `lymnet/farmserve/update.go`: an update record that fails to read is replaced by an empty one.
  This could not be shown: with the record or its lock file unreadable, the write fails too, and the refused builds stay.
  Only a record that is no valid JSON is replaced, and the atomic write leaves none.
- `lymnet/farmserve/update.go`, `provision.go`: a stalled update or provision holds every grant until its connection drops.
  The package documents that grants wait while the farm takes an update.
  A caller that goes silent loses its connection within a minute, and its update is then given up.
- `lymnet/farmserve/spool.go`, `unpack.go`: a received tree has no size cap, and the free-space watch starts only with the runner.
  The sender is a paired machine whose runs may write as much, and a cap would refuse large but honest trees.
- `lymnet/farmserve/runsession.go`: a build directory the run's own commands planted is kept for later runs of the same key.
  A caller draws a key for each gate call, so only that call's own later runs, of the same tree, start from it.
- `lymnet/farmlisten/accept.go`: state records are written on the farm connection's reader goroutine under the hub lock.
  Each holder of the record's lock reads or writes one small file, so the reader waits for moments.
- `lymnet/farmcaller/uvlock.go`, `npmlock.go`: a cached wheel or tarball is sent without its digest being checked again.
  A file enters the cache only once its digest matched, by a rename, so only a process of the same user could change it.
- `lymnet/farmlisten/socket.go`: the gate socket has default permissions between its listen and its chmod.
  The listener makes the socket's directory with mode 0700, so no other user reaches the socket meanwhile.

## Places read and found sound

- `internal/gatecli`: the detached run's request, tree, phase, exit, line and wait files written atomically;
  lease and current-run writes under their locks, and the key directory's choice of run under its lock;
  the runner's exclusive-create claim with a bounded re-read; runner liveness checked by pid and start time;
  the farm placement and expected-farm waits bounded; the pairing token written with owner-only mode under a lock;
  `withTimeoutMin` and `retryTier` bounded; tier command placeholders expanded in one pass; package paths guarded with `filepath.IsLocal`.
- `internal/gateslot`: a slot taken once through its OS lock, the context checked on every wait pass and the drain lock released on every path;
  a slot whose record write fails released; stale queue tickets removed only under the probe's lock;
  holder, ticket, waiter, wait and run records written atomically; the run log pruned newest-first.
- `internal/gatefixer`: the records file updated under one lock with an atomic write; the replacement loop for interrupted fixers bounded;
  a spawn that cannot be recorded stopped again; the poll loop bounded by its deadline and the usage-limit hold by its reset.
- `internal/gaterun`: the prebuilt store's shared and exclusive locks, its staging file and rename, and its index names checked as plain file names;
  the tied child's environment marker matched exactly; every guard loop ending on its context.
- `internal/verifyrun` and `internal/cardverify`: the line's process group ended and awaited on cancel; the slot released by `defer`; a confinement error failing the line before any slot.
- `internal/gatecore`: verdicts fail closed on a failed or absent result; no off-by-one found in the run, reply, claim and lock steps.
- `internal/farmwire`: handshake reads and writes bounded by the silence bound; frame bodies capped before allocation; MAC and sequence checked; close once.
- `internal/farmlisten`: a lost farm ending every relay with no result, never a pass; output ordered before the end signal; the state record written atomically under a lock;
  the bootstrap digest checked before it names a file; fetched dependency files written by temp file, digest check and rename.
- `internal/farmserve`: tree unpack names cleaned and checked local, `.git` refused, files created with no-follow and exclusive create;
  dependency installs through `os.Root` with exact lengths; build keys single names; the update binary capped, offset-checked and hashed;
  the PATTERN-gate-farm invariants of loopback only, `/run` masked, vsock refused and no root held in the code read.
- `internal/driftengine`: records written through `internal/state`; the capture's slot, lock and record order; the baseline backup's rollback;
  capture starts, record waits and queue reads bounded; the judge's parent ask bounded by its deadline; judge snapshot paths taken only from a committed halt's text.

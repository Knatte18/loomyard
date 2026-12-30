# Bug hunt: the run engine

```yaml
date: 2026-12-11
commit: 61479d0b2
by: bug-hunt-runs, darn writer on claude-opus-5-5
status: open
outcome: >-
  open; the twelve filed faults are fixed.
  Of the unfiled faults, `runs-old-faults` fixed those a test could show and that do real harm.
  These were left, among others, and the report gives the reason for each:
  a failed settle append that is only logged;
  a parent lock granted to any process of the same run; one misnamed file that fails every listing of the landing queue;
  a child `loom start` with no deadline; a batch of rulings that can fail midway;
  and a `pause_after` read under one lock and acted on later.
```

A read-only hunt for faults that break a run or lose data, in the packages that drive a run.
It looked for races and missed locks, errors swallowed or logged and dropped, state files written without an atomic replace,
a stale record read as current, a retry or wait with no bound, a path built from session-writable input without a check,
and doc comments that say what the code does not do.
Every fault below was confirmed by reading the code at the commit above;
no test, benchmark or model session was run, and nothing was written but the board notes and this report.

## Packages read

`internal/battencli`, `battenshed`, `loomengine`, `loomcli`, `loomshed`, `landingshed`, `landingqueue`, `runfsm`, `parentlock`, `tenderengine`,
and the `shed*` packages: `shedadapters`, `shedarbiter`, `shedbuild`, `shedcli`, `sheddriver`, `shedengine`, `shedrecipe`, `shedrun`, `shedtransient`, `shedverbs`, `shedworktree`.
Callers were followed where a fault's effect depended on them, chiefly into `internal/proc`, `internal/state`, `internal/fsx` and `internal/fabriccli`.

Large files were read in the spans that write, lock, wait or decide, and grepped for the rest;
the section "Not read in full" names them.

## The dominant pattern

Most confirmed faults share one shape: a record that later passes act on is written with a truncating `os.WriteFile`,
while the reader treats a torn file as a hard error or as absent.
The repository has the atomic helpers (`fsx.AtomicWriteBytes`, `state.WriteJSON`, and per-package temp-and-rename writers),
and the sound records in the same packages use them; the faulty ones are the exceptions.
A kill, a full disk or an OOM between the truncate and the write is enough to trigger each one.

## Filed notes

Ranked by harm, most harmful first.

- `circling-decision-torn-wedge` — the circling decision file is created with `O_EXCL` and then written, so a torn one refuses every retry and wedges the review round.
- `arbiter-attempt-torn-record` — arbiter `attempt.json` is rewritten in place, and one torn file fails every arbiter listing of the run.
- `tackler-attempt-torn-record` — the tackler's attempt records are written in place, and one torn file fails the driver at every tackler stop.
- `aligntip-drops-task-base` — any merge-record read error, not only a decode failure, replaces the record and drops its task base, forcing a plan rewrite.
- `step-envelope-torn-finished` — a torn step envelope record exists, so the step reads as finished and the interrupted record is never written.
- `decision-record-inplace-write` — the decision replace verb writes, and rolls back, the decision record with truncating writes.
- `arbiter-applied-before-goto` — the arbiter's applied mark is written before the relaunch's status write, so a failed write consumes the verdict.
- `parentlock-zombie-holder` — `ProcessAlive` counts an unreaped zombie holder as live, and on Windows a recycled pid too.
- `tender-resume-hold-unlocked` — tender resume reads the adopt hold outside the pause record's lock and can lift fresh adopt-hold entries.
- `seedchild-override-record-torn` — a torn Seed-Child override record reads as empty and leaves stale run settings in force.
- `shedengine-doc-states-yield` — the shed package doc omits the persisted `cancelled` state and misstates what a yield leaves.
- `loop-failed-stop-dropped` — a loop that fails to write the failed stop logs it and leaves the status `running` with nothing on disk naming the failure.

## Faults left unfiled

Each was confirmed in the code but ranked below the cap, or its harm is small or by design.
Each ends with what became of it when `runs-old-faults` read it again:
fixed, once a test had shown it, or left, with the reason.
The two in `internal/landingshed` were settled apart from the rest, on the date each gives.

- Settle-record append failure is logged and dropped (`internal/sheddriver/settle.go:104-108`), so restep caps counted from the records can be lost while the file is unwritable.
  Left: `appendSettle` documents that a failed append never stops the driver, and it needs a run directory where every other record fails too.
- A torn settle line without its newline swallows the next appended record (`sheddriver/settle.go:75-80`, `123-136`).
  Fixed: an append after a cut-off line starts a line of its own.
- Escalation and parent notice are two separate non-atomic writes (`internal/shedadapters/escalation.go:84-94`), so a crash between them leaves an escalation the parent never hears of.
  Other per-round records there (`bouncerdecision.go:388`, `roundusage.go:180`, `bouncerfacts.go:483`, `bouncerfiles.go:373`, `acceptance.go:35`) are also written in place.
  Fixed: all are written through an atomic replace, and the notice goes before the escalation, so a standing escalation has its notice.
- `seed.json`, `landed-commit` and the child-recipe record in `internal/shedrun` (`seed.go:239`, `landed.go:402`, `childrecipe.go:419`) are written in place, and `RecordLandedCommit` is an unlocked read-modify-write.
  Fixed: the records, the review record among them, are written through an atomic replace.
  Left: the missing lock, since only a run's own landing writes its landed commit.
- The park marker is written in place (`internal/battencli/drive.go:333`, `internal/loomcli/commitrecords.go:58`), so a poll mid-write posts a ready notice naming a blank report path.
  Fixed: both writers replace the marker atomically.
- `restoreDoneRunRecords` rewrites `status.json` in place (`battencli/cleanup.go:286`), on a path reached only after a failed removal.
  Fixed: the status is written back through an atomic replace.
- `runWaitsOnOperator` returns false on a status read error (`internal/loomcli/looparm.go:208-224`), so a transient read error can let the idle timeout count a run waiting on the operator as idle.
  Left: `watchIdle` in `shedverbs` counts idle time from the last wake that read activity, and every readable wake of such a wait reads as activity now.
  Only a status file unreadable for the whole idle window ends the step, and the code documents that reading.
- `parentlock.tryAcquire` grants the lock to any owner of the same run whatever its process (`internal/parentlock/store.go:275`), and the fabric verbs build their owner as worktree plus verb.
  Left: the grant to the same run is documented, since a loop hands its lock to its steps,
  and two concurrent runs of one fabric verb in one worktree were not shown to happen.
- One undecodable or misnamed `*.json` file in a landing queue directory fails `Entries` and `Prune`, blocking every landing on that parent until removed by hand (`internal/landingqueue/queue.go`).
  Left: `PATTERN-landing` wants an unreadable queue to end in an error, the error names the file,
  and since writes are atomic it needs outside corruption or a version mismatch.
- The landing gate mark carries the loop's pid, not the gate's (`internal/landingshed/finalize_join.go:100-121`), so a mark left by a killed step reads as live while the loop lives.
  Left as it is on 2026-12-30: a stale mark only makes a waiting run skip its gate ahead of the lock,
  and that run then gates under the lock, so no ungated tree lands.
- `DobbyParents.known` caches a slug's parent for the process's life (`internal/battencli/dobbyparents.go:33-58`), and a remove-and-recreate under another beam changes it.
  Fixed: a dobby outlives the recreate, so each of its passes drops a parent whose pair's origin record has changed or gone.
  The overview pane does the same on each draw.
- The child `loom start` spawn ignores its context and has no deadline (`battencli/wire.go:1470-1480`).
  Left: no way for `loom start --no-wait` to hang there was found by reading.
- `writeRulings` writes an arbiter batch's rulings one at a time and commits once (`loomcli/ruling.go:621-631`), so a failure mid-batch leaves earlier rulings written and says none was recorded.
  Left: a ruling's id is fixed by its finding, so the arbiter's retry rewrites the same blocks,
  and only `decision rule`, which writes one ruling, says that none was recorded.
- The relaunch's `pause_after` is read under one lock and acted on under another (`internal/shedengine/run.go:865-874`).
  Left: a millisecond window that no test could show, since nothing can be placed between the two locks.
- `DraftBeamDescription` was a stat-then-write with a plain `os.WriteFile` (`landingshed/beamdescribe.go`).
  Fixed on 2026-12-30: it creates the file exclusively, so a description written meanwhile stands.
- Smaller items, each low harm or documented as intended:
  - an unvalidated run-id on the arm-failure report path (`loomcli/cli.go:335-348`).
    Left: a test with the run-id `../outside` and a running status file there found that file unchanged.
    The report finds no loop directory there, reads the run as busy and writes nothing.
  - fail-open owner, act-rule and Finalize guards (`loomcli/ownercheck.go:743-745`, `808`; `loomcli/finalizeguard.go:28-31`; `battencli/owner.go:332-341`).
    Left: each documents why it lets the run go on.
  - the notice-dedup record written unlocked (`loomcli/prepush.go:369-385`).
    Left: it costs at most a repeated notice.
  - a push-lock-wait record with no start time on Windows (`loomcli/pushlockwait.go:44-50`).
    Left: it can be neither shown nor tried on this Linux machine.
  - the handoff voucher removed without a lock (`loomcli/entryobservation.go:80-91`).
    Left: `consumeHandoffVoucher` documents the most it costs, one further crash observation suppressed.
  - the tamper snapshot ignoring untracked files (`internal/shedworktree/shedworktree.go:78-93`).
    Left: `Snapshot` documents that it covers tracked paths.
  - the unbounded network re-step (`sheddriver/driverules.go:333-334`).
    Left: the package doc of `sheddriver` states it as intended.
  - the land-lock wait bounded only by pause and cancel, against the package doc's "Every wait is bounded" (`battenshed/land.go`, `battenshed/doc.go:71`).
    Gone: the package doc no longer says so, and the wait is meant to last until the lock is free.
  - `copyOverlay` failing when a concurrent writer placed the same content-addressed snapshot (`shedadapters/targetsnapshot.go:134-168`).
    Left: a run takes its snapshots one at a time, and a failed one is only warned of, the round then recording no target id.
  - the duplicated doc paragraph on `SettleRoundStart` (`shedadapters/settlerecord.go:240-248`).
    Gone: the paragraph stands once.
  - `parentlock.Acquire` able to return an empty record with no error (`parentlock/acquire.go:118-122`).
    Left: the record must vanish between the grant and the read, and nothing lets a test place that.
  - the awaiting-child resume marker written after the spawn (`battenshed/innerrun.go:1052-1061`).
    Gone: `InnerRun` never resumes an awaiting child, and the marker is removed.
  - `SyncBoltHold` replacing a moved hold with a lift then a pause (`tenderengine/bolthold.go:110-121`).
    Gone: `moveBoltHold` moves the hold in place.

## Read and found sound

- `runfsm`: pure and free of I/O; the precedence order matches its doc.
- `parentlock`: records, tickets and wait records use temp-and-rename; branch and slug are hex-encoded into file names, so no path traversal.
- `landingqueue`: entries and marks go through `state.WriteJSON` and `UpdateJSON` under a lock.
- `landingshed`: every backstop, prune, mark write and code move runs under the parent lock; merge records and fixer attempts use an atomic writer.
- `shedengine`: lock order is run lock then status lock; every `UpdateJSON` re-checks presence; status writes are atomic and keep unknown keys.
- `shedverbs`: pid and envelope files are written atomically; loop ids are validated before any path is built; the watchdog and child retries are bounded.
- `shedrecipe`: run subdirectories are validated by `resolveUnderRoot` before any path is built.
- `shedrun`: usage, usage history, landing and wake records go through `internal/state`; run and session ids are validated.
- `sheddriver`: pause, wait and tackler deadline loops are bounded by the context or a deadline; the stop cache is safe under the driver lock.
- `shedarbiter`: the call's wait loop extends its deadline strictly forward, so it is bounded.
- `shedadapters`: settle, generation and cap-grant records use locked or atomic writes; seed reads validate the run id.
- `shedbuild` and `shedcli`: pure construction and argument handling; run-id validation and missing-seed refusals hold.
- `loomshed`: seed existence is checked under the lock; record and raddle files are written atomically with the hash last; part slugs and snapshot names are validated.
- `loomengine`: path helpers join only validated slugs or names read back from disk; the files other than `arbiter.go` write nothing.
- `loomcli`: the decision verbs take the decision lock before reading status or the record; `awaitRunLock`, parked-driver resume, park waits and the parent-review await are bounded;
  `fmtverb.go` refuses symlink escapes; `peers` checks a slug against the board before building a path; `renumber` takes the state-mutation lease first.
- `battencli`: cancel's judge, lock, intent, commit, end and clear order is idempotent and re-runnable; the cancel marker re-reads its intent under the lock;
  the watched marker is written atomically; the dobby reads are lock-free or try-lock probes with a bounded judge loop.
- `battenshed`: prime-lock, landed-on-origin and clean-prime waits are bounded; binary re-steps are capped; the memory record is locked and atomic.
- `tenderengine`: the pause grace loop is bounded and claims sessions under the record lock; reap and process reports match their doc.

## Not read in full

The hunt read these in their writing, locking and waiting spans only, and grepped the rest for in-place writes, sleeps, goroutines and swallowed errors:
`shedadapters/bouncer.go` and the burler, multi-LLM and session-usage adapters; `loomcli/wiring.go`, `checklist.go`, `decision.go`, `landingdeps.go`, `validate.go`, `subjects.go`, `pawlwiring.go`, the `raddle*` files and `overlay.go`;
`landingshed/finalize.go`, `finalize_batch.go`, `prreview.go`, `prsession.go`, the describe and fixer files, `verifygate.go`, `aheadalign.go` and `stuck.go`;
`loomshed/verifygate.go`, `redfirstgate.go`, `plancontext.go`, `citations.go`, `testtier.go` and `dependencyawait.go`; `sheddriver/arbitrate.go` and `config.go`;
the `shedrecipe/entries_*.go` files other than gate, burler, ahead-check, record-seed, record-write and dependency-await;
`shedarbiter`'s budget, consume, rulings, edits, prompt and seam files beyond the consume hook; and `battencli`'s overview files.
A second hunt over the run engine would start in `bouncer.go`, `finalize.go` and `wiring.go`.

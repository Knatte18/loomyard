# Bug hunt: two things at once

```yaml
date: 2026-12-28
commit: fb6988314
by: weak-two-at-once, darn writer on claude-opus-5-6 with claude-sonnet-5-6 readers
status: open
outcome: >-
  open; the fifteen filed faults are fixed,
  and a sandbox hub that a clear has removed by the time it is listed is no longer reported as made (`guards-old-faults`).
  These unfiled faults stand:
  a run's seed and its decision record are checked and then written without a lock;
  a fixer's record is saved only after the fixer starts;
  and stencils and the verify record are rewritten in place while others may read them.
```

A hunt through lym's code for one kind of fault: two processes, runs or machines that read and write the same thing.
That is a value read before a lock and written after it, a file one writer does not lock,
a check that no longer holds when it is acted on, or two locks taken in opposite orders.

Sixteen faults were shown by a temporary test that failed for the stated reason; fifteen of them are filed.
Most of lym's shared state is sound: it is changed through one locked read and write.
Two of the faults can drop landed or committed work, and one can put conflict markers into the code.
No pair of locks taken in opposite orders was found.

Ten readers searched the code by area and listed suspects, and the writer judged each one and wrote the tests.
The tests ran against real git, real boards and real files where the fault touches them.
They were removed again, and each note holds its test in full with the output of its failure.

## The pattern

Nearly every fault has the same shape: the state has a lock and the write takes it,
but the decision was made on a copy read before the lock.
The time between is long where a network call, a sweep of the hubs or the start of a process lies in it.
The repair is the same too: read again under the lock and decide there.
Often a neighbour of the faulty code already does so.

## Filed

Most harmful first. All are in the project `fault-hunt-2026-12`.

| Note | Fault |
|---|---|
| `handover-reset-drops-landing` | A run handed to another machine resets its parent branch without the parent lock, and a run that lands meanwhile is lost. |
| `pull-reset-drops-commit` | A pull resets the code checkout hard without checking that HEAD is still the commit it judged. |
| `commit-resolves-merge-conflict` | `lym fabric commit` checks for a merge before it waits for the write lock, and can mark a new merge's conflicts as resolved. |
| `config-preset-drops-language` | Two `lym config preset` calls at once leave the hub with one language, so the other has no gate tier. |
| `bolt-hold-sync-lifts-hold` | A hold set on a run while an adopt hold clears is lifted. |
| `review-task-overwrites-entry` | Filing a review task overwrites and releases a board entry that took the slug a moment before. |
| `hub-pause-joined-then-lifted` | The operator's hub pause joins a hibernate request's pause and is lifted with it. |
| `drift-await-skips-queued` | Drift-Await halts the run while a new capture waits for its gate slot. |
| `peer-start-retry-lost` | `lym peer start` during a failing start reports ok, and the farm stays down. |
| `forget-former-overwrites-set` | `lym machine name --forget-former` undoes a name set or forgotten while it sweeps the hubs. |
| `config-local-sets-overwrite` | Two `lym config` writes to a worktree or local file undo each other. |
| `intake-concludes-newer-agent` | The dobby stops an intake agent started while it wound up the one before. |
| `arbiter-withdraws-parent-ruling` | A timed-out arbiter withdraws the decision the parent recorded after its deadline. |
| `account-switch-drops-pin` | A switch of account at a usage limit overwrites a pin set meanwhile. |
| `weaver-reset-delivery-race` | A Weaver reset archives the run state without the lease that a recorded delivery saves under. |

Three tests stand on something the shipped code lacks or that only the test has.
The pull's test needs a hook right before the reset,
and the commit's test needs a signal that the commit waits for its lock.
The arbiter's test withdraws the decision through the package's fixture, not in a real file.

## Shown and not filed

- **A sandbox hub can be removed while it is made.**
  `NewSandbox` in `internal/hardenshed` lists a hub only after it built the `.dev-bin` lym,
  and `Reap` removes everything under the root that is not listed.
  With a reap inside that build, `NewSandbox` returned a hub with no error, and the hub's directory was gone.
  It is the least harmful of the sixteen: the hub is a throwaway, and making another one repairs it.
  Fixed by `guards-old-faults`: `NewSandbox` now fails when the hub is gone as it is about to list it,
  and says to make it again.
  A clear that runs after that check, or is partway through then, can still remove a hub that is returned;
  that is left, because another hub repairs it.
  A clear still removes a hub that is being made, since it empties the whole root,
  and a lock held over the build would make the clear at a halted run wait for it.

## Not shown

None of these has a note. All were found by reading alone, and no test was written for them unless the entry says so.

### Could lose work or stop a run

- A landing batch, in `landingshed/finalize_batch.go`,
  brings the parent level with origin before its gate and not again after it.
  A run landing alone does so again.
  A push to origin by someone else during the gate leaves the parent diverged.
  A test needs a batch of two runs on a real hub.
- Two processes can paste into one Codex pane at once, in `shuttleengine`:
  the check for an idle pane and the paste are not one step.
  Both lines would then stand in the box unsent.
- A line from outside can reach a writer as its gate starts, since the pane is checked before the hold is written.
- `lym fabric remove` deletes the records branch with no check that its tip is the one it archived.
- A push request left by a killed process is sent by the next push of that repository, in `gitrepo/pushround.go`,
  though a hold may have been set since.
- The Plan row's commit can remove a plan amendment added in the same instant, in `loomcli/wiring.go`:
  it does not take the decision lock.
- Seeding the decision record from the board, in `loomcli/discussionrecord.go`, does not take the decision lock either.
- A restore after a failed board write runs once the board's lock is free,
  in `boardengine/recordupsert.go`, `boardengine/raddlefile.go` and `hubreconcile/walk.go`.
- `lym fabric` anchor changes check that no run is live, wait, and do not check again.
- `gatefixer` saves a cold fixer's record only after its start, so a new run of the same key may miss it.
- `WriteSeed` in `shedrun` checks for a seed and then writes one.
- The reconcile of origin checks the prime's parent lock once and then moves the branch without it.
  A landing beside it sees the moved head in most orders.

### Costs a retry, a wait or a setting

- Runs that hit a usage limit together can all move to the same account, since a switch reserves nothing.
- The pusher can remove a fresh "push now" mark, so a push waits for its normal age.
- `hostwait` can clear a wait another process has just written.
- A farm listener can be ended just after it granted a lease.
- `lym peer forget` and `lym peer join` of the same machine can together remove the host key that the join wrote.
- A word from an old peer link is recorded by the machine's name and not by its key.
- A peer key's lock file is removed while it is held.
- The farm's update record and the CPU report are written from an earlier read.
- The probe of whether the peer service runs takes its lock for a moment, which can end a service that is starting.
- The Slack relay can stop just as another switch turns it on.
- `lym tender resume` can fall between a pause's entry and the pause intent of its run.
- `lym beam` can turn autonomy on for a goal whose level was moved off meanwhile,
  and the dobby can turn it off from an old task list.
- The permission check of a board entry's run settings reads the entry before the lock.
- `writeSetFile` in `machinecli` writes a machine file it could not decode from its earlier read.
- `heddleengine` merges `.claude/settings.local.json` with no lock Claude Code knows of.

### Read while it is written

- `discussionparser` rewrites the decision record in place, in `append.go` and `rulings.go`.
  Writers hold one lock, but a reader without it could see half a file.
- `stencilstore` refreshes a stencil in place, and `verifytree` its record of a checked tree.

### Accepted by the code's own documentation

- Several dobbies can together start more runs than `beam.hub_max_runs`.
  The package comment of `dobbyengine` says so and gives the bound.

## Found sound

- **Board:** the board's file, its views and its sync, the owner, hold and foreign-wait records,
  and writes to the hub's config by `--set` or the editor.
- **Git:** the push ledger, the remote-refs lock, the squash push, the order of the push, teardown and write locks,
  the replay of an interrupted push, and the expiry of archive tags.
- **Landing:** the parent lock with its take, release and hand-off, the landing queue,
  and a landing of one run between its gate and its move.
  An outside review had found that a parent moved between test and merge lets untested code land,
  as F1 in [its report](../outside-review-2026-12-27.md).
  Both heads are now compared after the gate.
- **Anchor move:** two processes share an owner name on the branch lock, but the move lock is taken first.
- **Runs:** the shed status file, the pause record, process records, hibernate request phases,
  decision verbs and rulings, and harden and sampler records.
- **Gate:** slots, holder records, queue tickets, green records, the detached run's lease,
  fixer rows and the prebuilt store.
- **Sessions:** `run.json`, `reed.json`, the session ledger, the account registry, the shared tmux server,
  the Codex home and launcher files.
- **Daemons:** the dobby's state, the orch's state, creel's single instance, and Slack's away and forwarding maps.
- **Peers and farm:** the peer record and its policy, release installs, farm leases and stores, and the hub view server.
- **Machine:** the hub registry and the machine's id.

"Sound" means that a reader followed the writers named and found the decision and the write under one lock.
It is no proof for writers nobody read.

## Read and not read

The readers covered the board and config, the daemons and mail, fabric in two parts, pushes and landing,
the gate and drift, loom and review records, the run engine and pauses, sessions and accounts,
and `lymnet` with the machine and view packages.
They read the spans that lock, write or decide, and searched the rest.
The writer read every place that is filed.

These parts were not read, or only searched:

- **Board and config:** `yamlengine`, `languageconfig`, `runprofile`, `configreg`;
  in `boardengine` the goal, action, recurrence, registry, dependency, merge, rename, queue and prune files.
- **Daemons:** `stretchengine`, most of `creelcli`, `autonomyengine` and the dobby wiring in `beamcli`;
  in `creelengine` the send, receive, forward and machine mail files;
  in `slackengine` the inbound, outbound and bridge files.
- **Fabric:** `fabriclayout`;
  in `fabricengine` most of the add, clone, anchor, archive, prune, reconcile and takeover files;
  in `pairteardown` the archive, removal and record-reading files; in `adoptcli` all but the hold check and the takeover.
- **Pushes and landing:** `gitexec`, `dotgit`, `gitmark`, `fslink`, `pusherspawn`;
  in `landingshed` the hold, pull request, fixer, align and describe files.
- **Gate and drift:** `proc`, `batcher`, `testcost`, `verifyrun`, most of `gatecore`,
  the farm and red-first files of `gatecli`, and drift's judge files.
- **Loom and review:** most of `loomshed`, `burlerengine`, `shedadapters`, `loomcore`, `loomengine`, `runplan`,
  `rewriteengine` and `frictionengine`.
- **Run engine:** `shedrecipe`, `runfsm`, most of `battenshed`, `sheddriver`, `battencli` and `shedverbs`.
- **Sessions:** `shuttlecli`, `shuttleengines`, `claudecli`,
  and most of `reedengine`, `codexengine`, `seatengine`, `kwinplace`, `heddleengine` and `stencilstore`.
- **Peers, farm and view:** most of `lymnet/peerservice`, `lymnet/farmcaller`, `lymnet/farmlisten`,
  the sandbox and unit files of `lymnet/farmserve`, `viewcli`, `hubview` and the self-report packages.

# PATTERN-owner-machine

## Owner machine

Rule: Run start, resume, driverless loom step, push or landing, a Finalize past its merge included:
only if no other machine owns its entry, read through Bolt's machine registry;
a loom pusher reconciles run-scope origin first;
owners only on roots and beams, set only by `boardengine`'s setter;
others read their `hubgeom.ParentOf` owner;
a dobby continue is no resume;
after an absence, a catch-up from origin first.

The same holds for a claim and for acting on an entry after a wake.
A Finalize past its parent-side merge counts as a landing,
and its rest finishes on the run's owner, so a landing in flight is never stranded.

- Outside `boardengine`, a verdict on the owner a slug reads through its parent
  comes from `boardengine`'s `Owners.OwnershipOf`, where the empty slug is the prime.
  The one exception is batten's resume judged on the local board alone (`refuseOwnedElsewhereOnLocalBoard`):
  it reads the owner, the verdict and what `lym adopt` takes apart, since it names the slug when the last does not read.
  A read with no verdict takes `Owners.Effective` or `Owners.AdoptSubject`.
- Every other comparison of a recorded machine name with this machine goes through `boardengine.OwnedElsewhere`
  over the registry, so a former name of a registered machine reads as that machine.
- This machine's name comes only from `internal/machinename`.
- An owner is recorded for a beam project as `owner_machine` and for the root as `prime_owner`,
  by `boardengine`'s owner setter alone.
  `Board.EndBeam` alone also clears one: the owner of a beam whose life ends with no landing.
  The setter takes a project or the prime another machine owns only when `lym adopt` asks for it,
  or when `lym machine name`'s sweep names that recorded owner among this machine's former names.
  A task and a grouping project record none, and a load drops the key an older machine recorded on one.
- Every other slug, a beam project with no owner recorded and one the board does not hold included,
  reads its parent's owner,
  whatever its run status, so adopting a beam moves the beam only.
  A root with no prime owner recorded reads as owned by no other machine.
  The parent comes through `hubgeom.ParentOf` alone, the one resolver every owner reader is handed:
  the entry's origin record and, with none, the local board's beam chain.
- The verdict that gates a resume, a wake, a push or a landing is judged against origin inside `ReconcileOrigin`.
  A start reads it from the Bolt it just pulled, the re-read after an owner write's push from the Bolt it just pushed,
  and the landing's parent-owner read from the Bolt its reconcile left.
  A resume with origin unreachable reads the local Bolt.

### Before a push

- A pair's pusher runs the run-scope origin reconcile before each push, also under a pause of the run alone,
  which stops its agents and not its push; of the pauses only a Bolt hold of the run stops the push.
  The commit runs no check, except the pull request record's (`pullRequestRecordCommitter`).
  A run with git or pushes off, a run in the prime, and Finalize, which judges itself, run none.
- The pusher's check stops no push but an owned-elsewhere one; the catch-up hands such an entry over,
  naming `lym adopt`.
  The push also goes when the check itself fails:
  an unreachable origin, a failed reconcile, or a failed read of whether it applies
  or whether the parent holds the run's work.
  An ended entry whose parent holds the run's work goes on too, as after its own landing.
  A run origin ended while its parent lacks its work, and what origin did to its branches,
  send their tips to rescue branches (`PATTERN-pair-remote`);
  any other stop of this check pauses the run and lets the push go.
- The other checks stop their push on an ended run or a moved own branch without pausing the run, naming what moved,
  and pause the run on any other branch stop.
- The parent target's pusher reads the parent's owner and the owner of each run its push carries
  before each parent push, and a run's owner again before that run's `done` write.
  The landing target reads them from a Bolt it pulls from origin first.
  An owner read that cannot reach origin leaves the push owed.

### Catch-up after an absence

Acting on a run or a hub after an absence starts with a catch-up from origin, so the verdicts read what origin holds:
a sleep the dobby sees, a dobby start and a hand pass each run it before any act rule answer.
A resume at Worktree-Teardown with the task worktree gone runs no origin reconcile
and judges the owner on the local board alone;
one at Worktree-Create with no task worktree runs none either and is checked as a start.

### Passes

A run is driven in passes, one `lym batten run` each, and a pass is either full or a continue pass.

- A continue pass, which the dobby schedules into a run it already drives, is no resume and needs no origin verdict.
- The first pass of a run after a dobby start or a machine wake is a resume,
  as is every pass while a full pass is owed and every hand pass.
  A resume gets the origin reconcile, which every full pass keeps first, with the exception above.
- A continue pass is refused unless batten's status reads `running` at Run-Shed, the task worktree is present,
  and the parent worktree's dobby state names the run as one it drives with no full pass owed.
  The refusal reads to the dobby as a full pass owed.

### Enforcement

- `TestSoleSource_NoOtherProductionFileReadsTheHostname` in `internal/machinename` bars a hostname read elsewhere.
- The reconcile, batten, loom, `InnerRun` and Finalize tests reach each check:
  `ReconcileOrigin`'s owned-elsewhere outcome, batten's start, resume and claim refusals,
  loom's `owned_elsewhere` start refusal and its refusal of a step with no driver, the pusher's pre-push stops,
  `InnerRun`'s owner hold and Finalize's `owner check:` halts.
- `TestReadsAsHere` and `TestRegistryCheck` cover the registry comparison,
  and `TestCatchUp` and `TestRun_CatchUp` the catch-up.
- Review covers the rest: who writes an owner, and which Bolt each verdict reads.

## Pair parent

Rule: Picking a new pair's parent for a board entry or reading an entry's owner through its parent:
only `ParentBeam` and hubgeom's one `ParentOf`, never the acting worktree.

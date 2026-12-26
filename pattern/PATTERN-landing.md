# PATTERN-landing

Landing on a local parent branch or deciding on a pull request:
only in a run's Finalize under `internal/parentlock`'s lock, alone or in a queue batch,
and never for a task an open action holds;
landingshed's one resolver decides it;
a pull request's review ends only on the operator's word, whatever the run's autonomy.

## Parent lock

Rule: Moving, merging into or landing on a local parent branch, or merging a run's pull request:
only in a run's Finalize, under `internal/parentlock`'s lock for that parent.

- Only the push of a local merge leaves the run:
  Finalize records the landing, and the parent target's pusher pushes it.
- A GitHub landing waits while its parent owes a landing push, so GitHub never merges onto a stale base.
- A beam whose work the parent's upstream already holds lands by a fast-forward of the local parent under that lock,
  with no merge-in and no gate:
  its recorded pull request is merged into the parent branch with every beam commit,
  and the local parent then has that merge,
  or none is recorded and its tree equals the upstream tip's.

## Held landings

Rule: No landing lands a task that an action not yet done names in its `holds`.

- Finalize waits for the hold before its lock-free merge, with no lock held and no entry a batch can take.
  A run whose work the parent already holds has nothing left to land and does not wait.
- Finalize reads the holds again under the parent lock, right before it moves the parent or merges the pull request.
  A hold found there takes the run's queue entry out, frees the lock and sends the run back to the wait.
  A hold written after that read does not stop the landing.
- A batch leader leaves a held run out as it takes its batch and again right before the move,
  and the gather waits for no held run.
- A failed read of the board holds the landing and is tried again.
- landingshed reads no board: the holds reach it through `HoldDeps`, which loomcli wires.
- A held run takes no run place, and the stall chain reads its wait as declared.

## Landing queue

A run at Finalize writes an entry in its parent branch's landing queue and waits for the parent lock.

- **Pre-verify.** While another live run holds the parent lock,
  a run gates its lock-free merge with the parent's tip before it waits,
  with no lock held, and runs its own fixer on a failure then.
  A gate that failed with no failed run is dropped instead: it halts nothing, runs no fixer and keeps no pass.
  A pre-verify moves nothing on the parent.
  Under the lock, a run whose task head and parent head are those its pre-verify passed
  leads a batch only while another live run with no outcome waits,
  and otherwise lands alone on that pass;
  any other run merges and gates as below.
  A run whose lock holder's gate mark names it, or can still take a run that joins, does not pre-verify.

- **Moved parent.** A landing gate that fails while the parent has moved since the gated merge starts no fixer turn:
  the run merges the parent and gates again first, at most `movedMergesBeforeFixer` times in a row.
  It holds with the lock and without, and it spends no fixer attempt.
- **Gather.** Before the lock, a first pass with no outcome waits up to `landing.batch_wait_min`
  for running runs on its parent that have no entry, are past their recipe's last review row
  and are estimated to reach Finalize within that time.
  A run at a review row or earlier is never waited for, whatever its estimate.
  A run already at Finalize counts as arriving now.
  A run that entered its current row longer ago than that row's median plus that time is overdue and not waited for.
  The wait never holds the parent lock, and 0 waits for none.
- **Leader.** The run that takes the lock with no outcome, and whose work the parent does not hold, leads.
  So does a run with outcome failed, whose work the parent does not hold,
  whose fixer change its pre-verify passed at its task head;
  its outcome is cleared.
- **Batch.** The leader takes its own entry, then live entries with no outcome in join order, up to `landing.batch_max`.
  It skips a paused or moved member.
  A run whose current Finalize entry holds a fixer change no gate pass has judged
  neither leads a batch nor lands in one;
  once a pass judged it, the run may lead a batch,
  and a failing batch is bisected with that run as first suspect.
  An entry with no outcome gets `failed` before its run's own fixer or fix review runs.
  The batch is a chain of landing commits that fabric writes with no worktree.
- **Gate.** A batch that passes is gated once, in the leader's task worktree detached at the chain commit.
  What a gate run changes in tracked files is discarded right after it, since the worktree is clean before the first run.
  The worktree is restored on every way out.
- **Late arrival.** A leader marks in the queue the first gate it runs after each take of its batch,
  a batch of itself alone included.
  While the batch is not full and the gate is younger than `landing.batch_restart_min`,
  a live run that joins with no outcome stops the gate,
  and the leader takes its batch again with that run and gates once more.
  The reruns of a chain gate that failed with no failed run are marked too.
- **Bisection.** A failure is bisected over prefixes of the chain under the same lock.
  Each prefix first runs the chain's failed tests alone, and a prefix where they fail again fails.
  One where they pass passes without its whole gate when they are every failure of the chain's gate.
  Otherwise the prefix runs its whole gate.
  A leader holding a fixer change is the first suspect: its own commit is gated alone first.
  The culprit gets the outcome `failed` and is fixed by its own fixer.
- **No failed run.** A gate whose call failed with no failed run is not bisected and sets no outcome.
  The run keeps the parent lock and gates the same tree again until a call judges code,
  so an outage of the farm sends no queued run to merge and gate again.
  That holds for a chain gate, a bisection prefix and the gate of a run gating alone, each with no fixer.
  The wait before each call doubles to `outagePauseCeiling`, and the orch gets one notice at the first.
  A pre-verify's gate, which runs with no lock, is the exception: it is dropped and not run again.
  The run's queue entry is held meanwhile, so the entry outlasts the run's process.
- **Landing.** A prefix lands by one guarded fast-forward of the parent,
  after each member's own checks, which run as reads.
- **Ledger.** The leader writes one ledger landing per member, each with the member's own landing commit,
  right after the move and under the lock.
  When a leader dies, the next lock taker's backstop writes the landings its move still owes.
- **Alone.** These land alone: a pull-request landing, a batch of one, a run with a fixer change no gate pass judged,
  and a run with outcome `failed` or `conflict` that does not lead.
- **Behind the queue.** A landing that merges or drops a pull request, or a run with a fixer change no gate pass judged,
  first frees the lock and waits, with no lock held, for the runs then queued to land.
  It does so once per process and once more after each fixer session, and not for a run that joins later.
  A wait that a pause covering the run ended does not count towards that.
  Its queue entry has the outcome `failed` meanwhile, and a pull-request landing gets an entry for that wait.
  A landing queue that cannot be read ends the call in an error;
  no run lands alone for want of that read.

## Pull request mode

Rule: Deciding if a landing uses a pull request: only landingshed's one resolver,
from the landing's `beam.pull_request` as the per-task lookup reads it from the landing run's worktree up,
a beam's pull-request record, the parent's GitHub rules, origin and task commits;
a yes merges on GitHub.
A beam whose work the parent's upstream already holds, as `## Parent lock` defines it, has nothing left to merge,
so it lands with no pull request and the resolver is not asked.
A task whose `beam.pull_request` is `merge-in` is a no under every rule.
Its parent-side merge never squashes.
The parent holds its work only once it has the task's head as an ancestor, never by an equal tree.

Rule: Ending a pull request's review: only on the operator's word, whatever the run's autonomy:
an approval or a merge on GitHub, `lym loom pr-continue`, or a beam's `lym beam land`,
which the operator runs or an orch runs when the operator says so,
and the run's PR-Review session may run `lym loom pr-continue`;
each verb refuses every other lym agent session.
Under `beam.pull_request: review` PR-Review waits for that ending
with one interactive PR-Review session in the task's window, which never approves, merges or pushes;
`trail` merges the pull request at once with no review.
A merge on GitHub of a beam's recorded pull request into its parent branch, with every beam commit,
is that word for the whole landing:
the beam's dobby flags the beam ready and asks for its landing with no `lym beam ready`.

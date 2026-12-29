# PATTERN-landing

How Finalize, its batches and PR-Review work is in the docs of `internal/landingshed`, `parentlock` and `landingqueue`.
Review holds these rules.

## Parent lock

Rule: Moving, merging into or landing on a local parent branch, or merging a run's pull request:
only in a run's Finalize, under `internal/parentlock`'s lock for that parent.

- Only the push of a local merge leaves the run:
  Finalize records the landing, and the parent target's pusher pushes it.
- A GitHub landing waits while its parent owes a landing push, so GitHub never merges onto a stale base.
- A beam whose work the parent's upstream already holds, as `landingshed`'s doc defines it,
  lands by a fast-forward of the local parent under the lock, with no merge-in and no gate.
- A reset that drops commits from a parent branch runs outside Finalize, under the same lock and without waiting for it.
  It leaves the branch alone while another run holds the lock, or when the branch moved since its tip was judged.
- No code takes the land lock while it holds a parent lock.
  An action's runner takes the land lock and then the parent lock, so the two waits never block each other.

## Gated pair

Rule: A run landing alone puts on the parent only the parent commit and the task commit its gate passed on together:
a move of either sends it to merge and gate again, and never lands.

- The parent moves by one guarded fast-forward from the gated parent commit, as it does for a batch.
- A merge on GitHub is made only after the parent is fetched again and both commits are compared.
- Bound: GitHub takes no expected parent commit, so a push between that fetch and the merge is not gated.

## Held landings

Rule: No landing lands a task that an action not yet done names in its `holds`.

- The holds reach `landingshed` through `HoldDeps`, which loomcli wires; it reads no board itself.
- A failed read of the board holds the landing and is tried again.
- A held run takes no run place, and the stall chain reads its wait as declared.
- Bound: a hold written after Finalize's last read under the parent lock does not stop that landing.

## Landing queue

A run at Finalize queues in its parent branch's landing queue for the parent lock.
A failed gate or a batch must keep these:

- A pre-verify holds no lock, moves nothing on the parent and runs the run's own fixer on a failure.
  When it fails with no failed run it is dropped: it halts nothing, runs no fixer and keeps no pass.
  A run whose lock holder's batch gates it, or can still take it, does not pre-verify.
- A gate that fails while the parent has moved since the gated merge starts no fixer turn:
  the run merges and gates again first, at most `movedMergesBeforeFixer` times in a row,
  with the lock or without, spending no fixer attempt.
- The batch wait never holds the parent lock, `landing.batch_wait_min` 0 waits for none,
  a run at its recipe's last review row or earlier is never waited for, and nor is an overdue one.
- A batch leaves out a held, paused or moved run, and takes at most `landing.batch_max` runs.
  A failing one is bisected under the same lock, and the culprit gets the outcome `failed`.
  A passing one moves the parent by one guarded fast-forward, after each member's own checks, which run as reads.
- A run whose failed tests all fail on the gated parent commit alone is not blamed:
  it gets no outcome and no fixer, and its row halts with `HaltParentFails`.
- A run with a fixer change no gate pass judged neither leads a batch nor lands in one.
- An entry with no outcome gets `failed` before its run's own fixer or fix review runs.
- A run with the outcome `failed` still leads when the parent does not hold its work
  and its pre-verify passed its fixer change at its task head; its outcome is then cleared.
- What a batch gate changes in tracked files is discarded, and the worktree is restored on every way out.
- A chain gate, a bisection prefix or the gate of a run gating alone, each with no fixer,
  that failed with no failed run judged no code:
  no bisection, outcome or fixer, and the run keeps the lock and gates the same tree again until a call judges code
  or a pause that covers the run halts it.
- A landing that merges or drops a pull request, or a run with a fixer change no gate pass judged,
  lands alone and only after the runs then queued, waiting with no lock held.
  It waits so once per process and once more after each fixer session,
  and a wait ended by a pause that covers the run does not count.
- A run with the outcome `failed` or `conflict` that does not lead lands alone.
- A landing queue that cannot be read ends the call in an error; no run lands alone for want of that read.
- The leader writes each member's ledger landing under the lock, right after the move;
  the next lock taker writes those a dead leader, or a dead run that landed alone, still owes.
  Both mark their move in the queue before they make it.

## Pull request mode

Rule: Deciding if a landing uses a pull request: only landingshed's one resolver,
from the landing's `beam.pull_request` as the per-task lookup reads it from the landing run's worktree up,
a beam's pull-request record, the parent's GitHub rules, origin and task commits;
a yes merges on GitHub.

- A beam whose work the parent's upstream already holds has nothing left to merge,
  so it lands with no pull request and the resolver is not asked.
- A task whose `beam.pull_request` is `merge-in` is a no under every rule.
  Its parent-side merge never squashes,
  and the parent holds its work only once it has the task's head as an ancestor, never by an equal tree.

Rule: Ending a pull request's review: only on the operator's word, whatever the run's autonomy:
an approval or a merge on GitHub, `lym loom pr-continue`, or a beam's `lym beam land`.
The operator runs those verbs, or an orch does when the operator says so,
and the run's PR-Review session may run `lym loom pr-continue`;
each verb refuses every other lym agent session.

- Under `beam.pull_request: review` PR-Review waits for that ending with one interactive session in the task's window,
  which never approves, merges or pushes.
  It acts only on comments of the operator and of accounts the hub trusts, which `lym loom pr-comments` sorts from the rest.
  `trail` merges the pull request at once with no review.
- A merge on GitHub of a beam's recorded pull request into its parent branch, with every beam commit,
  is that word for the whole landing:
  the beam's dobby flags the beam ready and asks for its landing with no `lym beam ready`.

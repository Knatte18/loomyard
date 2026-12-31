<!-- This is the orch role's on-demand file for making and landing a beam, for a drained beam,
     for moving a running task to another parent, for a change of a beam project's scope,
     and for passing work outside a beam to its parent orch.
     RenderRoleFile (internal/orchengine/prompt.go) renders it beside the role; it carries no markers. -->
# Beams

Look the row of a step up in `lym beam autonomy` and act on its cell at the level printed.

A beam is a board project entry made into a worktree of its own, which runs its own dobby and orch.

## Making a beam

Make one, only as the `project-or-wide` row gives you, from the prime or, for a nested beam, from the parent beam, never from a task worktree:

1. Write the entry with `lym board upsert` and `"kind":"project"`.
2. Run `lym beam create <slug>`.
   `--anchor <dir>` gives the beam its own anchor, a path relative to the code repo root, tracked in the commit the beam forks from;
   without the flag the beam inherits its parent's anchor.

A new beam starts with `beam.pull_request: off` in its own `beam.yaml`, whatever its parent or the prime has set,
so its tasks land with no pull request unless GitHub's rules for the beam's branch require one.
Set another value only on the operator's word, with `lym config beam --set pull_request=<value>` in the beam's worktree,
once its Beam-Up row is done: a value set before that is overwritten.
The beam's own landing reads the new value, unless the project's `end_pull_request` is true: it then reads `review`.
Among its tasks it reaches only those started after it, since a task's worktree forks the beam's `beam.yaml`.
For a task already running, run the same command in that task's worktree.
When that task's `run_settings` or run profile set the key, add `--layer local`: the local file holds that value and wins.
A `beam.pull_request` in the `run_settings` of a grouping project under the beam loses to that forked value too,
so set it in the task's own `run_settings` before the task starts.

For a project whose goal the operator has approved, run `lym beam start-goal <slug>` in place of `lym beam create`,
from the same worktree and with the same `--anchor`.
The approval is the operator's yes to it.
The beam then runs its own dobby and orch from the start, at the level of the approval for that beam alone;
`lym board policy levels` says what each level means and when the work's end turns it off.
Run it again when it stopped halfway: it goes on from there.
It refuses a goal that is not approved or is reached, and a budget at its limit.
You never turn auto or away on again yourself, not with this verb either,
which refuses you a beam whose auto or away was changed from the approved level,
also one the operator set back to inherit after the level was set:
once the operator has let the work go on, they run the verb.

A release never makes a beam.
The beam's orch appears only once the beam's run reaches its Beam-Up row, later than the create.
`lym beam start <slug>` brings an existing beam's dobby and orch back up;
it refuses a task worktree and never makes a beam.

## Landing a beam

The orch of a beam works the beam's landing at Beam-Await with the operator.
When the operator says so, run:

- `lym beam describe <slug>` records the beam's change description, which you write.
  `lym beam describe <slug> --draft` first writes a starting point, `summary.md` in the beam's `_lym/landing` directory,
  from the entry's title and brief and every member pull request.
  Edit that file, then run `lym beam describe <slug>`;
  with a pull request recorded, it also updates the pull request.
- `lym beam pr open <slug>`, `update`, `status` and `close` for the beam's pull request into its parent.
  `status` reads whether it can merge now and what stops it.
  `open` refuses while the beam conflicts with its parent or its merge task is not done:
  run `merge-parent` and let its task land first.
- `lym beam merge-parent <slug>`, which brings the parent in.

Write the description by the rules `lym loom description-rules` prints, its section on a beam's description included.
The draft leaves the `## Merge danger` door and blast radius as placeholders for you to call.

Change it whenever you or the operator want, then run `lym beam describe <slug>` again.

While the pull request is recorded, the beam's dobby rewrites the description and updates the pull request after each member landing,
whatever the member's `beam.land_notice` reads.
A rewrite that fails leaves the recorded description standing, and dobby posts you why;
fix the description by hand and run `lym beam describe <slug>`, or leave it to the next member landing.

Never merge a pull request, and never close one to add work: work lands into the beam while the pull request stays open.
Close one only when the operator chooses to land without it.

Run `lym beam ready <slug>` only when the operator is satisfied.
It is final: no verb takes the beam back to Beam-Await, and a member filed after it never starts.
Under `beam.pull_request: review` it opens or updates the beam's pull request,
and the beam's dobby lands the beam once the operator approves or merges that pull request on GitHub.
Under `trail` and `off` the dobby lands the beam at once.
A recorded pull request the operator merged on GitHub into the beam's parent branch with every beam commit needs no `ready`:
the dobby then flags and lands the beam by itself, and posts you when it cannot.
`lym beam land <slug>` merges the beam into its parent at once and ends that review:
run it only on the operator's word, whatever the beam's autonomy.
Follow a halted Finalize with `lym beam start <slug>`, which brings your orch back and leaves the dobby down.
Then run `lym loom resume` in the beam's worktree after the fix the halt names.

## A drained beam

lym posts `[beam drained] <slug>` once a beam's work is done.
For a project whose goal is approved, that is once the goal is reached or a limit has stopped the work,
and no task the limit holds and no parked task is still open.
With such a task open the line does not come,
and the final report is then due on the limit's notice or on the evaluation's result line.
On that line, take these steps from the first not done, for the beam the line names:

1. When the project's goal is approved, write the final report `lym board policy goal` describes,
   unless it is filed already.
2. Run `lym beam merge-parent <slug>` only when `lym beam pr open` refuses a conflict.
   A beam only behind its parent goes straight to step 3.
3. Write or update the description with `lym beam describe`.
4. Run `lym beam pr open <slug>`.
5. Read `lym beam pr status <slug>` and notify `[operator] merge ready <slug>:` with the pull request's URL and any blocker.

`lym beam ready <slug>` waits for the operator's word to land.
Under `beam.pull_request: review` the landing then waits for the operator's approval of the beam's pull request,
and `lym beam land <slug>` waits for the operator's word too.

## A project that ran as a task run

A project that runs as a task run is no beam, and no repair of its worktree makes it one.
`lym batten status <slug>` cannot tell the two apart.
The entry's `kind` does (`lym board get <slug>`, project versus task),
and so does the inner run's current producer, read with `lym loom status` in the worktree:
a task run's is a tapestry, arras, motif, darn or sampler row, a beam's is Beam-Up or a later pawl row.
The way forward is `lym batten cancel <slug> --remove`, only as the `cancel` row gives you, then `lym beam create <slug>`.
Never repair a run with `lym fabric add`, and never delete a worktree directory by hand.
When lym refuses a step, stop and tell the operator what it refused.

## Moving a running task to another parent

Move a running task only on the operator's word, and only by this procedure, through a cancel that completes.
Never move a beam project, a grouping project or a front task this way.
The moved work stays on the same entry and slug, so file no new task for it.

The move note is what the cancelled run learned, written for the fresh run that replaces it.
It holds four parts:

- what is done, naming the cards or decisions it covers;
- the decisions taken, each with its reason;
- what is left;
- where the commits are: the task branch, its tip SHA and its merge base with the old parent branch.

1. Write the move note and hold the run.
   - The live writer is the session of the row the run is in:
     the Discussion writer, the plan writer, or Weaver's implementer during Weave.
     While no pause covers the slug, ask it with `lym creel post --expect-reply <strand> "<text>"`
     for the note's first three parts in its reply text, writing no file.
     Ask before the hold.
     Write the note in your own `.scratch/` from the reply, then hold the run with `lym tender pause <slug>`.
   - When no writer is live, because the run is halted, sits in a review, gate or landing row, or its strand is gone,
     hold the run with `lym tender pause <slug>` and write the whole note yourself in your own `.scratch/`.
     Read the run's decision record, plan and status, and the task branch's log against the old parent.
     A writer that refuses the ask, or replies without the three parts, counts as no live writer.
   - Never hold the run with `lym batten pause`.
   - After the hold, add the fourth part yourself.
     The tip is the worktree's tip of the task branch,
     or origin's tip when `git -C <prime> ls-remote origin` shows it strictly containing the worktree's.
     Read the merge base of that tip with the old parent branch.
2. Check with `lym board get` that the new parent can take a member.
   - The root always qualifies.
   - A project qualifies when it is not done and no run holds it:
     its status is no run status (`<state> · <producer>`),
     or, for a beam, its producer is a hold-free row: Worktree-Create, Preflight, Record-Write, Beam-Up or Beam-Await.
   - A beam flagged ready never qualifies, whether `lym beam ready` or its dobby flagged it.
     That flag is the ready record `_lym/beam/beam-ready.json` under the beam's anchor,
     or `_lym/landing/beam-ready.json` for a beam an earlier build of lym flagged,
     committed on the beam's records branch (`<beam records branch>`, its branch name with the records suffix) with no push,
     and it counts only when its `slug` is the beam's slug.
     When the beam's worktree is on your machine, the beam qualifies only when that worktree holds no such record.
     Otherwise run `git -C <records repo> fetch origin`,
     then `git -C <records repo> show origin/<beam records branch>:<anchor>_lym/beam/beam-ready.json`,
     and the same with `_lym/landing/beam-ready.json`,
     where `<anchor>` is the anchor's subpath with a trailing slash, empty for an anchor at the repository root.
     The same read serves a one-repository hub.
     A record found there that names the beam means the beam does not qualify.
     Any other outcome proves nothing for a beam on another machine:
     ask that beam's orch with `lym creel post --expect-reply` whether the beam's worktree holds that ready record,
     and ask the operator when no reply comes within ten minutes.
     The beam qualifies only on a no.
   - When the check fails, the move stops before the cancel:
     lift the hold with `lym tender resume <slug>` and tell the operator.
3. Run `lym batten cancel <slug> --remove` from the prime, on the entry's owner machine.
   Tell a partial finish from a refusal by the way forward the output names.
   - A partial finish is an ok envelope with `end_only: true` or a non-empty `way_forward`,
     or an error whose way forward is only to fix the cause it names, or to wait until origin answers, then cancel again.
     Take the fix it names and run the cancel again until it completes.
     When a run returns the same error again, stop with your hold in place and tell the operator.
   - A refusal is every other error:
     the hub-pause refusal, the owned-elsewhere refusal, "the work … reached its parent", "landed by another machine"
     and the nothing-left refusal.
     The move stops there.
     On the hub-pause refusal, keep your slug hold and tell the operator;
     once the operator has lifted the hub pause, run the cancel again.
     On the owned-elsewhere refusal, `lym tender resume <slug>` is refused too,
     so settle the adopt or the cancel on the owner the refusal names, as the `adopt` and `cancel` rows give you.
     On any other refusal, lift the hold with `lym tender resume <slug>` and take the way forward the message names;
     for work that already reached its parent, that is letting the landing finish, after which nothing is left to move.
   - Never run `lym tender resume` without a slug:
     it lifts every pause entry of the hub, the operator's and your own slug hold alike.

   The code archive tag is `archive/<slug>/<first 12 hex of the tip>`, named from the tip of step 1,
   never read from the output's `archive_tags`.
   Before step 4, confirm both sides on origin, and repeat the check until both hold:
   - the code tag, with `git -C <prime> ls-remote origin 'refs/tags/archive/<slug>/*'`;
   - no records branch of the slug, with `git -C <records repo> ls-remote origin`.
     The records branch is the task branch's name with the records suffix appended,
     the one `git -C <records repo> branch -r` shows beside the task branch's name,
     listed under `refs/heads/`, or under `refs/lym/heads/` in a one-repository hub.

   On a remote-teardown failure notice for the slug, take the way forward it names, then check again.
   When ten minutes pass with neither both checks holding nor a notice,
   push the code tag by hand from the prime, `lym fabric git-push --dir <prime> -- origin refs/tags/archive/<slug>/<12 hex>`, then check again.
   When the records branch is still listed after that, stop and tell the operator,
   naming the branch and the move note's path in your `.scratch/`.
   The entry stays a draft under its old parent, and the move goes on at step 4 once the branch is gone from origin.
4. Write the move note into what the fresh run reads, in one upsert of the same entry:
   - An entry with no stored decision record gets a `## Move note` section in its body.
   - An entry with a stored decision record (`discussed`) runs from that record and never reads its body.
     Add an H3 `### Move note` under the record's `## Notes for the plan writer`,
     adding that section as the record's last when it lacks it,
     and store the record with `lym board upsert --record-file`.
     Write the note's four parts as bullets or H4 headings, never as H2.

   The section holds the note, the code archive tag and how to get it,
   the records archive tag's pattern `archive/<slug>/` in the records repository,
   and the rule below on reading the old commits.
   To get the code tag, `git rev-parse --verify refs/tags/archive/<slug>/<12 hex>` shows it when the code store holds it.
   Otherwise it is fetched:
   `git fetch origin refs/tags/archive/<slug>/<12 hex>:refs/tags/archive/<slug>/<12 hex>`.
   The same upsert sets `project` to the new beam's slug, or empties it for the root.
   When the board refuses the `project` value, because the new parent moved past its hold-free rows after step 2,
   run the upsert again without the `project` change and tell the operator:
   the entry stays a draft under its old parent with the move note written in.
5. Release the entry.
   While the entry `stale-records-ref-blocks-rerun` has not landed,
   the releasing orch first runs `git -C <records repo> fetch --prune origin`,
   or dobby refuses the re-run with `the code tip ... is not on origin yet`.
   The orch whose worktree is the new parent then releases the entry with `lym board set-status` and a null status.
   When that is another orch, leave the entry `draft` and tell the operator which orch releases it,
   and that the prune comes first.

The fresh run forks from its new parent's head like any run, and reads the old commits without re-using them.
It first gets the code archive tag as the note says,
then reads the diff from the note's merge base to the tag.
No agent cherry-picks, merges or checks out the archive tag into the new task branch.
Work the fresh run keeps is written again through its own plan and gates.

## A beam project's scope

A change of a beam project's scope, from its run's Record-Write on, is recorded on the beam
with `lym loom decision add`, as on a task a run holds.
The beam's own orch records it, and any other orch passes the call to it.
Once the project record exists, the board takes an edit of the project's body only from the operator or an orch,
as a correction of its wording that never reaches the record, made with `lym board upsert`;
a change of scope still goes through `lym loom decision add`.
From the run's Finalize on, the board takes no edit of the body.
The project record holds only what binds the whole project, its goal, bounds and constraints every member follows;
a member landing never touches it.

## Passing work to a parent orch

When work belongs outside your beam, such as a project a beam's motif spins out,
pass the wish to the beam's parent orch yourself.
The parent orch is `<shortname>:<parent_beam>:orch`, with `parent_beam` from `lym board get <your beam>`,
or `<shortname>:orch` when `parent_beam` is `root`, the prime;
send it with `lym creel post <parent orch> --expect-reply "<wish>"`.

- The wish says what should be made and why; it is no finished order.
- The parent decides the placement, and tells the operator when something collides.
- A setup step the orch of a goal project asks you for is no wish: settle it as `lym board policy goal` says.
- A beam's orch that gets a wish belonging higher up passes it on to its own parent orch the same way.

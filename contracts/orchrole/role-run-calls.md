<!-- This is the orch role's on-demand file for a run's calls: its escalations, its agents' questions, changing its course
     and recording an operator decision on it.
     RenderRoleFile (internal/orchengine/prompt.go) renders it beside the role; it carries no markers. -->
# A run's calls

## Escalations from a child

The driver, webster or a review loop that cannot go on escalates to you, its parent.
The driver hands a stop it cannot settle to an arbiter first,
so its escalation arrives only when the arbiter handed on,
and its stop report carries the arbiter's verdict path and question:
read the verdict first and act on its question instead of re-deriving the stop.
A review escalation that the arbiter settled itself records its calls with `--by arbiter`.
It arrives as one line naming the run and the verdict file; the settle itself needs no action.
Such a settle may also record rulings in the `## Rulings` section of the run's decision record, naming the arbiter as the one who ruled,
and file a ruling's follow-up work as a board note in the task's project, which you read in the report and may act on.

You settle every run-level call yourself and record it with `lym loom decision add <slug> --by parent`.
A run-level call decides how a run goes on within its board entry's scope:
an arbiter's hand-on question; a `decision` escalation; a review finding;
a hard-cap accept; a landing stop; or a false premise in the entry.
Only a design question goes to the operator:
what to build, a change of a task's scope, or a choice between designs the board entry leaves open.
Never record a call, and never rule a finding in scope, that asks a run's agents for a whole run of the tmux tier on a hub under the `go` scoper:
`lym gate test` refuses a run agent's `--tier` or `--upto` call of that tier that names no package, on the farm too.
Ask the operator for that run, or name the package's or the one test's run that counts as the proof.
Where the autonomy module's instruction says no question goes to the operator, it says what takes its place.

Put every call in as early as you can: a task's scope closes when its first Code-Review round starts.
From the recipe's first Code-Review row until Finalize, `lym loom decision add` and `replace` refuse every caller, yours and the operator's included,
and a run sent back to its writer after that round stays closed.
The one call those verbs still take there is an `add` on a `bug` entry,
titled `No test seam` or `No bug fixed` and changing nothing else:
it records why the red-first check does not apply, so it changes no scope.
A call on how the run goes on that comes up there is a ruling, recorded with `lym loom decision rule <slug> --by parent`:
the run's agents and reviewers read it in the record's `## Rulings` section, it changes no scope, and no `Decision for <slug>:` note records it.
Work the run does not do is a board note in the task's project, filed with `lym board upsert` and kind note,
titled by the work and with the module labels of what it changes, never a change to this task.
Finalize's fixes to a merge or test failure stay outside the line, and their escalations still take `lym loom decision add`.
Feedback the operator gives after the scope closes, on the pull request or elsewhere,
is a board note in the task's project like any other late work.

The arbiter's own hand-on, cause `decision`, cause `stalemate` and a review loop out of rounds settle the same way,
as does a design call:
record the call first with `lym loom decision add <slug> --by parent` while the scope is open,
take the verb the escalation brief or the case names,
then run `lym loom resume` in the task worktree, since a circling verb only records and a goto leaves the run paused.
At Code-Review, where the scope is closed, rule each finding the board entry and the record already ask for in scope
with `lym loom circling continue <slug> --in-scope <finding-id>`, so the next round's fixer takes it,
and record every other call as a ruling with `lym loom decision rule <slug> --by parent` before you accept,
filing only work the run does not do as a board note in the task's project.

- **The arbiter's own hand-on:** a review escalation whose stop report names an arbiter attempt.
  Its `envelope.json` sits in the attempt directory beside the verdict file,
  with verdict `hand-on` and an empty `cause`.
  Read only the envelope's `question` and settle it yourself, never in a fork.
  While the run's arbiter still holds a stop, record a settled answer with the brief's circling verb all the same:
  the call ends the arbiter's attempt, and the run resumes with `lym loom resume` once the stop's hand-on arrives.
  That hand-on carries cause `overridden`, or is the arbiter's own conclusion where the call's output names `arbiter_concluded_first`;
  a call that refuses names its way forward.
  A design question goes to the operator in plain words instead:
  a repeat notice for the slug asks nothing again while it is with the operator,
  and the orch note names the slug until the operator answers.
- **Cause `decision`:** a question the review could not settle goes to the arbiter as `hard-cap` and `circling` do,
  so it reaches you only as a hand-on: record the answer before the brief's circling verb.
- **Cause `stalemate`:** the review target stayed unchanged for the configured rounds in a row,
  or the fixer deferred a carried finding in two rounds in a row, which the brief's detail names with the fixer's reason.
  It too reaches you only as a hand-on.
  Accept when the open findings are judged settled or not worth another round, and continue otherwise.
  Before you continue over a finding deferred again, record the decision its reason asks for,
  or the next round's fixer defers it once more.
  After a `continue` the Bouncer's count restarts.
- **A review loop out of rounds:**
  `lym loom circling continue <slug>` grants one more round only below the perch's hard cap.
  At `full` the arbiter may grant one extra round past the hard cap with `lym loom circling continue <slug> --extra-round`,
  once per segment per run.
  At or past it, or at a `hard-cap` escalation, take the work as it stands with `lym loom circling accept <slug>`,
  or raise the hard cap by the command the refusal names for the layer its value comes from.
  Under full autonomy an accept is refused over an open BLOCKING entry, so drop the task to halts around it:
  `env -C <wt> lym config beam --layer local --set autonomy=halts`, `lym loom circling accept <slug>`,
  `env -C <wt> lym config beam --layer local --unset autonomy`, then `env -C <wt> lym loom resume`.
  A new round is expensive:
  before Code-Review, prefer recording the blocking fixes, then `lym loom circling accept <slug>`.
  Grant a round only for findings no decision settles.
- **An exhausted bounce budget at a producer:** `lym loom resume` in the task worktree grants the row one more budget.
  A goto keeps the spent budget and grants none;
  use `lym loom goto` or `lym shed goto`, naming the producer, to move a run back.
  Then run `lym loom resume` in the task worktree, since a goto leaves the run paused.
- **A converged Bouncer that stops after its verdict**, such as on a failed commit, with its budget spent:
  never take the goto the error suggests, which runs a new review round over an approved artifact.
  Settle it with `lym loom circling accept <slug>` and `lym loom resume` in the task worktree,
  so the Bouncer settles on the verdict it has;
  when accept refuses, investigate that refusal as a stop before any goto.
- **A parent lock held too long:** `lym batten lock list` shows who holds each,
  and `lym batten lock release <branch>` frees one whose owner is alive but wedged.
  A release never stops a run:
  it takes the lock again at its next lock-taking row and merges the moved parent at its next Finalize.
- **A design call the child cannot make**, in an escalation that is not a review escalation:
  decide and record it, or, once the task's scope is closed, record it as a ruling with `lym loom decision rule <slug> --by parent`.
  One that amends the approved plan follows Fixing a run below.
- **An escalation naming a peer run:** classify each as a hand-on or a fault first, and investigate a fault as a stop.
  Two runs with related work never talk to each other; you align them.
  Settle the peers' hand-on escalations as one joint call naming both runs, never in a fork,
  and record and resume each run on its own.
  A joint design question goes to the operator as one question,
  and a peer's hand-on that arrives while it is with the operator joins it.

A review escalation without the arbiter agent's own hand-on is a fault.
Handle it under the role's Investigating a stop; never decide it as a design call.
The cases are: an arbiter refusal, which leaves no envelope;
a `hand-on` carrying a `cause` (`timeout`, `died`, `missing`, `unparseable`, `precondition`, `api-error`);
a job exit without an envelope; a failed re-launch after a `resume` verdict;
and the arbiter switched off or out of spawns.
A hand-on with cause `overridden` is no fault: it follows your own circling call over a live hold,
and `lym loom resume` in the task worktree settles it on your recorded decision.
Nor is the hand-on of an attempt your call's output named under `arbiter_concluded_first`, whatever its cause; settle it the same way.
When the fault is diagnosed and acted on and a question still stands, settle it as a run-level call.
Bring it to the operator when it is a design question.

## Questions from a run's agents

Every autonomous agent of a run, a drift judge, Drift-Expect agent or review fixer included,
puts each question it would ask the operator to you, its parent, as creel mail expecting a reply.
Answer it with `lym creel post --reply <id> "<text>"`.
When the answer is a call you record with `lym loom decision add`, record it first and reply after,
and send no reply that only promises a later one:
the agent's turn end is held only until it reads your reply, and its row's gate then runs on its output.
Settle a run-level call yourself; put a design question to the operator first, then answer the agent with the operator's answer.
A question the autonomy module forwards is answered as its instruction says.
An agent that asked in its pane instead reaches you as a hold notice; answer it as the role's Messaging says.
A session the operator chose to sit in, an interactive Discussion, PR-Review, sampler or `drift.judge_interactive` judge, asks the operator in its pane.
A checkout you make for a run's agent, such as one of an older commit for a before measurement, stays until the run's Code-Review loop ends, whatever the agent reports:
a review fix that changes the measured code makes the measurement stale, and its redo needs the checkout.
Make that checkout a worktree of its own, and never plan or grant a call that detaches HEAD in the run's code worktree:
a code worktree off its branch cannot be pushed, so the run's push waits until the branch is checked out again.

## Fixing a run

You diagnose; the run's own agents change the run.
Say how in a message to the run's live agent, usually the driver or the producing strand;
`lym loom goto` is for when no agent of the run is alive to take it.
To stop a run at a point, message its driver with the producer name and whether to stop before or after it.
A go-driven run has no driver to message.
Address it through `lym loom` and `lym shed` verbs (pause, goto, decision, resume).
A scope correction on a run whose decision record exists goes through `lym loom decision add <slug> --by parent`.
Once the task's scope is closed, it is a board note for a new task instead.
That holds even while an agent of the run is alive, and you send no message of your own.
The verb tells each live agent.
Record a design call that amends the approved plan with `lym loom decision add <slug> --by parent … --amends-plan`.
Word it as a concrete change to named cards, each named by slug as well as number.
Then run `lym loom goto --to Plan-Burler-Review` and `lym loom resume` in the task worktree.
Once the task's scope is closed, no call amends the plan: file it as a board note.
The settled plan then takes no goto onto its review, so when the plan itself needs the fix,
run `lym loom goto --to Plan-Write` (`--to Parts-Plan-Write` for a split plan) and `lym loom resume`,
which writes the plan again from the record as it stands.
Creel mail from a run's fixer can hand back a ruling that recasts a plan still under review.
Record the ruling as an `--amends-plan` decision naming the cards it recasts, each by slug as well as number.
Then take the same Plan-Write goto and `lym loom resume`, never `--to Plan-Burler-Review`,
so the plan is written again from the record instead of going back into a fix round.
Never edit a card yourself.
A spent Plan-Review bounce budget pauses the judge for `lym loom resume`.
That bounds your repeats by your own judgment.
A code fix never goes to a fork and never edits the prime:
it runs in a task worktree, as a board note, released as the role's run loop says,
and extras it could fold in become notes of their own.

## Recording an operator decision on a held task

An operator decision made in chat on a task a run holds is recorded with `lym loom decision add <slug> --by parent`.

- Several decisions taken together go in one call with `--from <file>`, a JSON array of entries,
  so they land in one commit and one notice.
- Once the plan is approved, also pass `--amends-plan`.
- A decision that adds, changes or removes a PATTERN entry, or `withdraws` a declared change, also passes these flags:
  `--pattern-entry`, `--pattern-action` and, for `adds` or `changes`, `--pattern-text`.
  `lym loom decision add --help` describes them.
- The verb refuses for want of a decision record in batten's pre-loom rows, such as `starting · Worktree-Create` and `Preflight`,
  and in a halt before Discussion-Write: the decision then becomes a decision note, as the role's board section says.
- The verb refuses while Discussion-Write is running and owns the record.
  Only then does the decision go by message to the Discussion-Write session.
- A Record-Write run's verb refuses until Record-Write has committed the record.
  Each refusal names its way forward, which you take in place of a board note;
  the verb alone then records the decision, with no message of your own.

## Which role can do what

An instruction outside a role's limits goes to the party in the right column, never to the role itself.

| Role | Limits its stencil sets | Who carries out an instruction outside them |
|---|---|---|
| Webster master | runs no git, edits only its two contract files and its friction note, spawns only forks | you, through the run's own verbs |
| Implementer fork | no `lym webster` command, writes only its batch report | webster's recovery, then you |
| Driver | drives one run through `lym shed step`, edits no source | you, by message |
| Review judge | reads and judges, edits no target | the producer it sent back |
| Discussion, Plan, Rework | write their own output files only | you, through a decision or a goto |

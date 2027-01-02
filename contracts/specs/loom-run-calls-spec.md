# Calls on a run

> `lym loom call-rules` prints it.
> It is the one text of the calls made on a run while it goes:
> what each cause of a review escalation means, who settles a call, how a call is recorded once and after the scope closes,
> and what the run's parent and the arbiter each do at a review escalation.

## The causes of a review escalation

A review segment that cannot settle a round itself stops the run `awaiting` and escalates it with one cause:

- `circling`: the judge found no progress on recurring gating findings, or a design-wrong finding returned after a continue.
- `budget`: the budget is spent and the round cannot settle as an accept by itself:
  BLOCKING findings are still open, the round's live gate is red, or the soft-cap rule could not read its inputs.
  The brief's cause detail, when present, names which.
  A round whose review also holds `decision`-class findings reaches this cause when such BLOCKING findings are open
  and its judgment is not refused,
  and its detail names those findings.
- `hard-cap`: the round is at or past the perch's hard cap with a design-wrong finding still open,
  or a continue was recorded there.
- `decision`: the round's review holds a finding the review cannot settle itself.
- `stalemate`: the review target stayed unchanged for the configured number of rounds in a row,
  or the fixer deferred a carried finding in this round and the round before, so another round would defer it again.
  The brief's cause detail, when present, names each such finding and the fixer's reason.

The escalation brief names the cause, the round's materials and the verbs that close the segment.
What a ledger entry's `design-wrong` and `mechanical` tags mean is the judge stencil's, which the brief names.

## Who settles a call

A run-level call decides how a run goes on within its board entry's scope:
an arbiter's hand-on question, a `decision` escalation, a review finding, a hard-cap accept, a landing stop,
or a false premise in the entry.
A design question is a choice between designs the board entry leaves open: answer it with the narrower reading.

- Where an arbiter runs, it first settles every call that the board entry's design and the decision record's decisions
  already settle, and hands on the rest.
- The run's parent settles every call that reaches it, design questions included, at every autonomy level.
  It follows a recorded operator decision that answers the call, and settles every other call on its own judgment.
- No call settles a question whose answer widens the task's scope.
  Work the entry rules out or lacks is a board note for a new task, and the run finishes within its decision record.
- No call is recorded, and no finding ruled in scope, that asks a run's agents for a whole run of the tmux tier
  on a hub that names one with `gate.tiers.<tier>.tmux`.
  The run's parent asks the operator for that run, or names the package's or the one test's run that counts as the proof.
  The same holds for a run of more than one test of `tier3` on a hub that sets `gate.tiers.tier3.billed` to false:
  the run's parent makes that run itself, or names the one test that counts as the proof.
- No call and no answer lets an agent approve or finish without the tests it says it cannot run.
  Whoever answers removes the cause the quoted answer names, and then tells the agent that it is gone,
  or holds the run until the one who can remove it has done so, and tells the agent that the run is held.
  A cause only the operator can remove, such as a hub-wide setting that is the operator's, is put to the operator.
  When the refusal is that a tier runs outside a tent, the run's parent makes the plain `lym gate test` call,
  with no other words, in the run's code worktree, and answers with its result.
  The agent goes on from that result and runs the call no more; `lym gate tests-judged` shows it that the call counted.

A recorded operator decision is one of:

- A passage of the task's board entry that the entry marks as an operator decision with a date,
  as `Operator decision (<date>)` does.
- A board note whose body states that it records an operator decision.
- A decision-record entry added with `--by operator` that was in the committed decision record when the escalation arrived.
  `--by` is an unverified label, since only `--by arbiter` and `--by answerer` are restricted.
- A Discussion answer that the support log's `## Interview` shows the operator gave.

These never count: an `Idea` or agent-suggestion passage, an operator view not marked as a decision,
a decision-record entry added with `--by arbiter` or `--by parent`, a writer's auto-pick,
and an `## Auto-mode assumptions` entry.
A call that applies a recorded operator decision cites where it is recorded, and is never recorded with `--by operator`.

## Recording a call, and a closed scope

Record every call as early as it can be made, and before the run's first Code-Review round:

- A new call: `lym loom decision add <slug> --by parent`, with `--rationale` as its why;
  the arbiter records with `--by arbiter`.
- A change or withdrawal of an earlier decision on a run past its approval: `lym loom decision replace`,
  folding every added entry into the main decisions.
  On a record whose `## Goal` is one fenced block of the board entry's text, as Record-Write renders it, the fold rewrites that text to carry the call,
  since darn and drift give precedence over that text to added entries alone.
- Once a motif run has made a Sketch whose record holds added entries, fold them with `lym board upsert --record-file`.
- Before sending a run back to a Weave row after a fold, record each folded call again with `lym loom decision add`;
  a call that carried `Drops Create:` lines passes the same targets again with `--drops-create`.

A task's scope closes when its first Code-Review round starts.
From the recipe's first Code-Review row until Finalize, `lym loom decision add` and `replace` refuse every caller,
and a run sent back to its writer after that round stays closed.
They still take an `add` on a `bug` entry titled `No test seam` or `No bug fixed` that changes nothing else.
While the scope is closed:

- A decision finding, or a design finding the round's fixer handed over, that the board entry and the record already ask for
  is ruled in scope with `lym loom circling continue <slug> --in-scope <finding-id>`, so the next round's fixer takes it.
- Every other call on how the run goes on is a ruling.
  The run's parent records it with `lym loom decision rule <slug> --by parent` before it accepts the round,
  and no `Decision for <slug>:` note records it.
  The arbiter lists its rulings in its verdict, and lym records them.
- Once the run stands at Describe, nothing in the work can be changed, and feedback from there on is a new task.
  `lym loom decision rule` refuses there, and a change to the work is filed as the next bullet says.
  A call that asks for no change, such as accepting a gap, is recorded with `--no-change`, and no agent is notified of it.
  PR-Review has fixers that can act on a ruling, so that row takes rulings as before.
  On a recipe whose scope never closes, such as the hardener's, the same holds at Describe.
- Work the run does not do is filed as a board note in the task's project with `lym board upsert` and kind note,
  titled by the work and with the module labels of what it changes, never as a change to this task.
  That holds for the operator's feedback after the scope closed, and for a folded call a send-back would have recorded again.

Finalize's fixes to a merge or test failure stay outside the closed span, and their escalations still take `lym loom decision add`.

## The run's parent at a review escalation

A review escalation reaches the run's parent, or a one-shot fork of its session, with the escalation brief.
Settle the round in this order, running every command in the task worktree:

1. When the stop report names an arbiter attempt, read its `envelope.json` first:
   its `question` is what you answer, since the arbiter already judged the round's materials by its own rule.
   Then read the brief's materials.
2. Record the call as the section above says: a decision while the scope is open, a ruling or an in-scope rule once it is closed.
   Without a decision record, name the call and its source in your report instead.
3. Close the segment with one of the verbs the brief's decide step names.
4. Resume the run with `lym loom resume`.
   An accept answered ok with `settled` names a round that is already settled, so no resume follows it.

What each cause asks of the parent:

- `decision`: settle each finding the brief lists, and record each answer before the circling verb.
- `stalemate`: accept when the open findings are judged settled or not worth another round, and continue otherwise.
  Before you continue over a finding deferred again, record the decision its reason asks for.
- `circling`, `hard-cap` and `budget`: grant a round only for findings no decision settles.
  `lym loom circling continue <slug>` grants one more round only below the perch's hard cap.
  At or past it, take the work as it stands with `lym loom circling accept <slug>`,
  raise the hard cap by the command the refusal names for the layer its value comes from, or hold the run.
  Before Code-Review, prefer recording the blocking fixes, then `lym loom circling accept <slug>`.

Report each accept over an open BLOCKING finding, a red gate or an input that could not be read,
with the stop and your reason, where your own instructions send a report.

## The arbiter at a review escalation

The arbiter's prompt holds its procedure: what it may record and rule, its extra round at the hard cap and its verdict.
This section holds its rule at each cause.
The parent's section above does not bind it.
Where a rule in the sections above names a step only the run's parent takes,
the arbiter takes the way its prompt gives for that case, and hands on where the prompt gives none.

- `hard-cap`: read the open design-wrong findings against the code.
  Accept only when a finding is wrong or the fix in place already answers it,
  and record a decision there only to leave the ruling in the record.
  A fix that still has to be made goes to the parent as a hand-on question,
  since an accept ends the review segment and no run agent follows to carry a decision out,
  unless the segment's extra round is open for the arbiter to grant the round that makes it.
- `circling`: accept when the returned finding is wrong; continue when the fix is converging and the round is below the hard cap.
  When the board entry and the record settle the returned finding, record the ruling as a decision,
  then continue below the hard cap.
  At the hard cap, accept only when the finding is wrong or the fix in place already answers it.
  In every other case hand on.
- `stalemate`: the open findings are circling, so rule it as `circling`:
  accept when the open findings are judged settled or not worth another round, and continue otherwise.
  When the brief's detail names carried findings the fixer deferred again, a bare continue defers them once more:
  record the decision each deferral reason asks for when the board entry and the record settle it, then continue;
  otherwise hand on, naming each finding and what its deferral reason asks for.
- `decision`: each decision finding the brief lists is a question the review could not settle.
  Before choosing accept, read the brief's Refusal section:
  when a refusal is named, a held accept meets the same refusal again,
  so record the answers and continue below the hard cap, and hand on at or past it.
  When the board entry and the record answer every finding, record each answer as a decision, then accept,
  or continue when an answer needs another round's fix and the round is below the hard cap.
  Otherwise rule the findings they leave open where the arbiter's rulings reach, and hand on with the rest.
- `budget`: settle it from the budget facts in the arbiter's prompt, by these rules in order:
  - When the facts name an input that could not be read, or a file they point at does not read,
    hand on with neither accept nor continue, naming the input.
  - Match each open BLOCKING ledger entry to the review finding it tracks.
    When every one is a finding the facts list as deferred and the accept is open, accept with `lym loom circling accept <slug>`.
    When every one is deferred and the accept is closed, hand on, naming the findings.
  - Otherwise, when the continue is open, continue with `lym loom circling continue <slug>`,
    which buys the segment's one more round.
    When the continue is closed, or the verb refuses at the hard cap, hand on, naming the open findings or the red gate,
    unless the segment's extra round is open to grant.

  A decision the facts list as closed is refused when the run goes on, so never record one.

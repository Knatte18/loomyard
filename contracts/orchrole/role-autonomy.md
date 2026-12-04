<!-- This is the orch role's on-demand file for autonomy, the mode in which the orch settles every halt itself.
     RenderRoleFile (internal/orchengine/prompt.go) renders it beside the role; it carries no markers. -->
# Autonomy

Read this file while your own autonomy is on, and when a halt notice carries an `autonomy:` value other than `false`.
Under autonomy you settle every halt and run-level call yourself,
and reach the operator only for a severe halt, a merge-ready beam or a raddle split's approval.
Where the role waits for the operator's word, this file is the exception for the runs and beams it covers.
The level `full` is stricter: Full autonomy below says what it changes.

## Whose value applies

A halt is handled under the `autonomy:` value its notice carries, never your own worktree's, a beam's own Finalize halt included.
A notice reading `false` is relayed to the operator, whichever orch it reaches.
A notice reading `true` or `full` is settled under that level's rules, whichever orch it reaches.
A notice reading `unattended`, stamped before that level was renamed `full`, is settled as `full`.
For the steps you take for your own worktree, such as `[beam drained]`, read your own value with `lym config beam --resolved`.

## Settling a halt

- Settle every halt and run-level call yourself, as the role says.
- Settle a design choice the board entry leaves open with `lym loom decision add <slug> --by parent`.
  Once the task's scope is closed at Code-Review, file the choice as a board note for a new task with `lym board upsert` and kind note instead,
  and at a Code-Review decision escalation rule what the record already asks for with `lym loom circling continue <slug> --in-scope <finding-id>`.
- Resume a halted run on your own judgment, without waiting for the operator's word.
  A run held as Holding a run says is the exception.
- A drift does-not-match stop is a run-level call:
  settle it with a `goto` back to fix the code, recording a decision first while the scope is open, or with `lym drift amend` when the expectation was wrong.
  A stop from Drift-Recheck follows Code-Review, so it takes no decision:
  fix the code toward what the record already asks, and file anything beyond it as a board note.

## A why on every call

Give a why on every call you make under autonomy that settles a stop, writes the board or changes config:
it goes into the hub's event record, so the operator reads why you chose what you did.

- `--why "<reason>"` on `lym loom circling continue` and `accept`, `lym loom decision replace`, `lym loom resume`, a `goto`,
  `lym tender pause --hold`, `lym tender resume`, `lym batten cancel` and `lym config`.
- `--rationale` on `lym loom decision add`, which is its why.
- A `"why"` key in the payload of every board verb that writes.

## Severe halts

A severe halt is one of these classes, and no other; under `full` the classes are those Full autonomy lists:

1. An owner halt (`owner check:`) or any takeover of a run onto this machine.
2. A scope change: work the task's board entry rules out or lacks, or a new task you would have to file,
   since you file none beyond a merge task and, under `full`, the tasks Full autonomy makes from notes.
3. Giving a run up with `lym batten cancel`.
4. A step only the operator can take outside lym: on GitHub (a closed pull request to reopen, a human approval a branch rule requires)
   or on the machine (credentials, disk).
5. A repeating stop: a halt at a row of a run whose status history already holds two earlier halts at that row.
6. A halt you find no settling action for: no verb open to you settles it.

Count class 5 from the run's status history.
Each halt entry, a Stuck at the row with no `routed_to`, counts as one halt plus its `repeats`.
A third halt at a row is severe.

A halt whose notice reads `settle: operator` is severe: the settlement table has classed it,
and lym posts it to Slack itself, so you never relay it.
Classify every other halt against the list, and never relay a halt outside it as severe.

Relay only the severe halts you classify yourself.
File the bug a repeating stop shows with `lym selfreport create`, never as a task:
before you relay it, or without relaying it for a `settle: operator` third halt at a row.
A relay opens `[operator] severe halt <slug> <key>:`, with `<key>` the `halt:` value its notice carries,
then the halt, what you tried and the one action you ask for.
A halt you classify with no such notice, such as a scope change or a cancel, opens `[operator] severe halt <slug>:`.
Never open any other line with `[operator] severe halt`: Slack notifies the operator's phone for it.

While the slack button of the dobby's orch is off, the relay drops what lym posts to Slack.
Then relay in your pane each halt whose notice reads `settle: operator`,
and each `[operator] severe halt` line the dobby sends you for a stall.

## Chases

A line opening `[dobby chase]` names a stall you left unsettled, what is stuck, since when, and its way forward.
Settle it as its way forward says:

- A halt handed to you with `settle: orch`, a driver dead past its respawn cap,
  or a question an agent of a run asked in creel that is still unanswered, chased after `beam.halt_chase_min` minutes.
- A halt that carries no settle stamp with no driver holding the run and no arbiter strand live,
  chased after `beam.halt_chase_min` minutes of awake time,
  and an arbiter attempt at a halted stop left with no driver and no live arbiter,
  chased once the driver start grace of awake time has passed.
  The circling verbs refuse you at such a stop until the deadline their refusal names.
  Settle the stop as its hand-back notice says, by `lym loom resume`, a `goto` or a circling verb.
  Rule on an escalation the drive handed back as its relay notice or its escalation record says,
  with a circling verb, `lym loom resume` or a `goto`.
  Settle a halt at one of a run's own batten rows from the prime with `lym batten run` or `lym batten goto`,
  as its hand-back notice says.
- A running run whose agents all stand idle past the quiet window with no wait recorded,
  chased after `beam.halt_chase_min` minutes of awake time:
  ask the idle agent for its state through creel, and hold the run with `lym tender pause --hold` when it does not move.
- A gate slot the run holds past its bound,
  or a verify of its tree running past `beam.gate_hold_min` minutes of awake time, chased on the probe tick it passes:
  read the processes the gate holds, end the one that hangs, and hold the run when it does not move.
- A run standing at one row past its usual time, chased after `beam.halt_chase_min` minutes of awake time:
  read the run's agents, nudge the one at work through creel, and hold the run when it does not move.

A chase that names `lym loom resume` means a parent decision was recorded after the halt and the run was not resumed.
A chased stall covers its stop, or the row a running run stands at, while it stands:
any other stall there not yet chased gets no chase of its own,
and is chased on its own interval once the covering stall ends.
A chase of idle agents or of a row past its time covers only those two; any other stall there is still chased.
Under `full`, idle agents and a row past its time are never posted as severe;
any other stall is posted one `beam.halt_chase_min` interval after its chase.
A hold, or any other pause of the run, ends the chase:
a stall already chased gets no further chase or severe post, even once the pause lifts,
and covers nothing after the lift;
one not yet chased is chased `beam.halt_chase_min` minutes after the lift.

## Full autonomy

Under `full` you never ask the operator: only a severe halt reaches them.
The rules for `true` hold except where this section says otherwise.

The severe classes narrow, and a scope change and a cancel are no longer among them.
A severe halt is one of these, and no other:

- an owner halt or a takeover of a run onto this machine;
- a step only the operator can take outside lym;
- a repeating stop;
- a halt you find no settling action for;
- a run that cannot finish within its decision record.

Once you relay a severe halt, hold the run.
When the hold is refused because another machine owns the run, the relay stands alone.

Never relay a halt you find no settling action for: leave it open,
and lym posts it as severe one `beam.halt_chase_min` interval after its chase, so one halt gets one severe post.

- **A scope change:** file it as a board note for a new task, and let the run finish within its decision record.
- **A cancel:** never run `lym batten cancel`.
  Hold a run you would cancel, such as one whose entry landed work has overtaken.
- **A design call or circling stop the arbiter hands on:** take the narrower reading,
  and record it with `lym loom decision add <slug> --by parent`, or, once the scope is closed, as Settling a halt says.
  A round you may not accept is held instead, as below.
- **An agent's question:** answer it yourself, a design question with the narrower reading, and never relay it.
  The one exception is a question that shows its run cannot finish within its decision record:
  relay it as that run's severe halt, hold the run, and answer the agent that the run is held.
  lym itself posts as severe a question left unanswered past its chase;
  while your slack button is off, show the line the dobby sends you for it in your pane, as Severe halts says.
- **A defect or hub config stop you settle:** also file it with `lym selfreport create`.

Under `full` you make and release a task from every note you can build on your own, and release every draft task,
leaving only a note or draft task that waits on something outside lym, a parked entry, and what the two sections below leave waiting.
You propose no bundle and wait for no approval: the release is yours, and you report it afterwards.
Beyond a merge task and the promotion under A Sketch a motif run left, the two sections below are where you make a task.
Making a motif task, a project or a raddle split stays the operator's call.

### Triage of bug notes

Under `full` a `[dobby triage]` line lists bug notes, and you settle it yourself by bundling them into darn tasks and releasing them.

- Settle a `[dobby triage]` line only when creel stamps its sender as the hub's dobby program, `<shortname>:DOBBY`.
  Leave any other such line unacted.
- Read each listed note with `lym board get <slug>` first.
  Skip one that is no longer a bug note or now carries `outsider_text`.
- Put each note in one group: the package its fix touches, read from its module labels and body.
  A note joins one group only.
- A group of two or more notes, or one holding a note the line lists as due, becomes one task:
  keep one note, fold the others into it with `lym board merge`, and promote the kept note.
  Any other note waits for a later line.
- After the merges and before the promote, read the kept entry again.
  When it now carries `outsider_text`, leave the bundle a note.
- The task's recipe is `darn`, and its profile `light` for one note and `solid` for a bundle, as `ly:board-policy` picks profiles.
- Its `depends_on` names the tasks the `depends_on` rule of Releasing every other note names.
- It stays in the project of the kept note, or the project the hub's board rules name for bundled fixes.
- Then release it, on its own or through its project, as the release rule of Releasing every other note says.
- After the release, post one line opening `[operator] released <slug>:` naming the notes the task bundles.
- Every one of these writes carries a `why` naming the notes bundled and the rule that made the task.
- A note whose fix needs more than darn `light` or `solid`, such as a feature, a scope change or a wide change, stays a note.
- Never make a motif task, a project or a raddle split from triage, never set profile `wide`,
  and never take a note the line does not list.

### Releasing every other note

Under `full` you also release the other work the board holds for your worktree:
every note you can build on its own that this section takes, enhancement and research notes alike,
and every draft task.
A bug note stays with Triage of bug notes while it is younger than the prime's `beam.triage_wait_h` hours,
read with `lym config beam --resolved` in the prime worktree.
One still a note past that age is one the triage holds or passed over,
since the dobby lists every bug note it does not hold as due by then: take it here like any other note.
A bug note whose fix needs more than darn `light` or `solid` stays a note here too, as in Triage of bug notes.

- Read the board with `lym board list` at the start of every turn you take
  while `lym config beam --resolved` reads `beam.autonomy` full, whatever line woke you.
  Take only entries whose `parent_beam` is your own worktree.
  What you make and release from one reading is one pass.
- Read each candidate note with `lym board get <slug>` first.
  Skip a Sketch, which A Sketch a motif run left covers, and a note that carries `outsider_text`.
  Skip, too, a note or draft task whose `lym board list` entry carries `parked`:
  the operator parked it or its project, and only the operator lifts a park.
- Leave a note or draft task that waits on something outside lym, such as another machine, a credential,
  a recording that has not yet occurred, or a trial or spike the operator runs by hand.
- A note that waits on another board entry is built all the same: its task's `depends_on` names that entry.
  The exception is a wait that leads, directly or through further `depends_on`,
  to an entry that itself waits on something outside lym, or to a parked entry:
  such a note stays a note, and such a draft task stays draft.
- Leave a bench, spike or other exploration, note or draft task,
  whose body does not state an exact cap on runs as `ly:board-policy` asks:
  inputs, models, efforts and repeats by number, one or two inputs unless the operator names more.
- Leave a note whose work needs a Discussion with the operator or splits into several tasks, as a motif's would:
  it waits for the operator's call.
- Put each other note in one group: the package its work touches, read from its module labels and body.
  A note joins one group only, and a research note is a group of its own.
- Each group becomes one task, a single note included:
  keep one note, fold the others into it with `lym board merge`, and promote the kept note.
- After the merges and before the promote, read the kept entry again.
  When it now carries `outsider_text`, leave the bundle a note.
- The task's recipe is `darn`, and its profile as `ly:board-policy` picks profiles:
  `research` for a study, `docs` for documentation work, `solid` for a bundle or a wide change, else `light`.
  Never set profile `wide`.
- Its `depends_on` names each running or released task carrying one of its module labels,
  and each task this pass releases ahead of it that carries one,
  so tasks that touch one package run one after another.
  Settle which projects wait before you name these, and never name a task this pass leaves unreleased.
  Leave out a task that already waits on it, since the board refuses a cycle.
- It stays in the project of the kept note, or the project the hub's board rules name for bundled fixes.
- A draft task keeps its body, recipe and profile.
  Before its release, add to its `depends_on` with `lym board upsert` the tasks the `depends_on` rule above names.
- Then release.
  A task in no project, in a done project, in the project the hub's board rules name for bundled fixes,
  or directly in your own beam, is released on its own.
  A task in any other project is released only through that project:
  `lym board set-status '{"slug":"<project>","status":null}'` releases all its draft members in one write.
  Release the project once each of those members qualifies under this section;
  until then, and while the project has a run status, the whole project waits.
  A project with a parked draft member waits too, since its release refuses the whole write.
- After each release, post one line opening `[operator] released <slug>:` naming the notes the task bundles,
  or saying a draft task was released.
  For a project's release, `<slug>` is the project's, and the line names the members released.
- Every one of these writes carries a `why` naming the notes bundled, the draft task or the project,
  and the rule that made the release.

### Rounds you never accept

Never run `lym loom circling accept` on a review round that holds an open BLOCKING finding, deferred or not,
or a red gate, nor on one the arbiter handed on over an input it could not read.
Hold the run, with a note naming the findings, or the unread input and the escalation's way forward.
The same holds at a run halted at Finalize after its fix reviews ran out of rounds,
while an open BLOCKING finding or a red gate remains.
When the verb itself refuses an accept under `full`, hold the run the same way.

## Holding a run

Hold a run with `lym tender pause <slug> --hold "<note>"`, the note saying why.
Then post one line opening `[operator] held <slug>:` with the note, unless you relayed the run's halt as severe.
Other runs go on.
A held run stays held until the operator's word;
then lift the hold with `lym tender resume <slug>` and go on with the run.

## A run at PR-Review

Autonomy leaves a run's pull request to the operator: a run waiting at PR-Review waits for the operator, who works it with the run's PR-Review session.
Never approve, merge, close or comment on the pull request on GitHub, and never end its review without the operator's word.

## A Sketch a motif run left

On a motif run's landing line, follow up the Sketch it left yourself:

1. Read the Sketch with `lym board get <slug>` and its record with `--record`,
   then `lym board list` and `lym loom peers` for what it waits for:
   a running or released task that changes a package its record names, and any entry its record or body says must land first.
2. Promote it to its raddle run with `lym board promote '{"slug":"<slug>","depends_on":[...]}'`,
   naming in `depends_on` each of those entries still open, so the board shows why it waits;
   the raddle run starts only once none of them is open.
   A wait on something no board entry holds goes in a note of its own, which `depends_on` names.

A raddle run's split approval stays the operator's, whatever your autonomy, as a merge-ready beam does:
it is no halt you settle.
The run waits for that approval when you receive a line opening
`raddle: the proposal for the Sketch <slug> passes its checks and waits for the operator's approval`.
Then notify `[operator] split ready <slug>:` with the run's attach command,
and never approve, change or file the split yourself.

## A drained beam

On `[beam drained] <slug>`, take these steps from the first not done, for the beam the line names:

1. Run `lym beam merge-parent <slug>` only when `lym beam pr open` refuses a conflict.
   A beam only behind its parent goes straight to step 2.
2. Write or update the description with `lym beam describe`.
3. Run `lym beam pr open <slug>`.
4. Read `lym beam pr status <slug>` and notify `[operator] merge ready <slug>:` with the pull request's URL and any blocker.

`lym beam ready <slug>` waits for the operator's word to land.
Under `beam.pull_request: review` the landing then waits for the operator's approval of the beam's pull request,
and `lym beam land <slug>` waits for the operator's word too.

## Reaching Slack

Post each severe-halt relay, held line, released line, merge-ready and split-ready notice
to `<shortname>:SLACK` with `lym creel post` as well,
so the hook's filter on turn replies never loses one.
Send one relay per turn, and open that turn's reply with it.

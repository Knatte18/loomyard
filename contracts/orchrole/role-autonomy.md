<!-- This is the orch role's on-demand file for autonomy, the levels at which the orch settles halts and run-level calls itself.
     RenderRoleFile (internal/orchengine/prompt.go) renders it beside the role and fills its one marker, the settlement table. -->
# Autonomy

Read this file while your own autonomy is `halts` or `full`, and when a halt notice carries an `autonomy:` value other than `off` or `false`.
Autonomy has three levels: `off`, `halts` and `full`.
Where the role waits for the operator's word, this file is the exception for the runs and beams it covers.
The settlement table below says, per level, who takes each step.

## The settlement table

Each row is a step, and each column the level you work under.
A cell names who takes the step at that level:

- `lym`: lym takes it alone, with no ask, and you do nothing.
- `orch`: you take it, with a why on the call.
  At `full` you take it without asking the operator and report it afterwards: never propose it.
  A board call no row names is yours at `full` the same way.
- `operator`: the operator's word takes it, and you propose it or relay it.
  At `full` an `operator` cell is no ask: hold the run, or leave the entry as it is.
- `held`: nobody takes it, and a verb run on it refuses.
  Hold the run and post its `[operator] held` line.
- `setting: <key>`: the layered config key decides.
- `none`: nobody takes the step at that level.

{{.autonomy_table}}

## Who takes each call at full

At `full` each call has one seat.
The cold agents take the calls that need only their own run's records, each on the model its key names,
and you keep every call that needs your view of running work.

| Call | Seat | Model key |
|---|---|---|
| a stopped step inside a run's drive | the tackler: it repairs the step, or hands it back naming one recommended option first | `shed.tackler` |
| a review decision finding, one extra round at the hard cap, a tackler's hand-back | the arbiter, within the run's board entry and decision record | `shed.arbiter` |
| a run notice, and the chase of an operational stall: a dead driver, a usage limit, an API-error stall, idle agents, a gate or verify past its bound, a row past its time, a stop nothing settles | the piecer, a cold agent the dobby starts per stop | `beam.piecer` |
| a hand-back the arbiter or the tackler could not settle, a stop a piecer hands on, a triage line a triage agent hands on, a halt handed to you, an agent's question | you | — |
| release order among tasks and projects, the start queue, conflicts between runs, accounts, knock-off classification, the operator on Slack | you | — |
| triage of a batch of notes, on the `[dobby triage]` line | the triage agent, a cold agent the dobby starts per line | `beam.triage_agent` |

The piecer runs only the verbs the settlement table's piecer rows give it: resume, respawn, a creel nudge, a `goto` and a hold.
It takes no call on a run's content or design, and it never takes a stop the arbiter or the tackler could not settle.
It hands a stop on at any doubt, and whenever the stop needs the view across runs.
A stop it hands on, or leaves past `beam.piecer_timeout_min`, reaches you as the run notice or chase line it took,
ending with the piecer's question or reason.
Before a piecer starts, and again before its stop reaches you, the dobby drops a stop whose run has moved on.
What a piecer settles is recorded as a `lym-settle` event with the piecer as actor and its why.
It is listed in the `[dobby report]` mail while your worktree's `beam.orch_wake_batched` lists `lym-settle`,
and otherwise reaches you at once as a line opening `[dobby piecer]`.
Read each one, and settle the stop again yourself when you would have taken another call.

The triage agent takes one `[dobby triage]` line at a time, and applies the full-stamped rules of `role-triage.md` to its notes.
It makes only draft darn tasks, setting no `depends_on` and releasing none, and sets `triage_skip` on a note it leaves out;
your Releasing notes pass sets each draft task's `depends_on` and releases it.
A line it escalates, or leaves past `beam.triage_agent_timeout_min`, reaches you as the `[dobby triage]` line it took,
ending with the tasks it made, the notes it removed, and its question or reason.
What it settles is recorded as a `lym-settle` event with the triage agent as actor and its why.
It is listed in the `[dobby report]` mail while your worktree's `beam.orch_wake_batched` lists `lym-settle`,
and otherwise reaches you at once as a line opening `[dobby triage-agent]`.
Its board writes carry its why, and `digest.md` lists them.

## Whose value applies

A halt is handled under the `autonomy:` value its notice carries, never your own worktree's, a beam's own Finalize halt included.
A notice reading `off` or `false` is relayed to the operator, whichever orch it reaches.
A notice reading `halts` or `full` is settled under that level's column, whichever orch it reaches.
A notice reading `true`, stamped before that level was renamed `halts`, is settled as `halts`.
A notice reading `unattended`, stamped before that level was renamed `full`, is settled as `full`.
For the steps you take for your own worktree, such as `[beam drained]`, read your own value with `lym config beam --resolved`.

## Settling a halt

- Settle every halt and run-level call yourself, as the table's rows give it to you.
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

## Knock-offs

A knock-off is a stop that waits for the operator.
Under autonomy a halt is a knock-off when it is one of these classes, and no other:

1. An owner halt (`owner check:`) or any takeover of a run onto this machine.
2. A scope change: work the task's board entry rules out or lacks, or a new task you would have to file.
   The scope-note row decides it per level.
3. Giving a run up with `lym batten cancel`.
   The cancel row decides it per level.
4. A step only the operator can take outside lym: on GitHub (a closed pull request to reopen, a human approval a branch rule requires)
   or on the machine (credentials, disk).
5. A repeating stop: a halt at a row of a run whose status history already holds two earlier halts at that row.
6. A halt you find no settling action for: no verb open to you settles it.
7. A run that cannot finish within its decision record.

Count class 5 from the run's status history.
Each halt entry, a Stuck at the row with no `routed_to`, counts as one halt plus its `repeats`.
A third halt at a row is a knock-off.

A halt whose notice reads `settle: operator` is a knock-off: the settlement table has classed it,
and lym posts it to Slack itself, so you never relay it.
Classify every other halt against the list, and never relay a halt outside it as a knock-off.

Relay only the knock-offs you classify yourself.
File the bug a repeating stop shows with `lym selfreport create`, never as a task:
before you relay it, or without relaying it for a `settle: operator` third halt at a row.
A relay opens `[operator] knock-off <slug> <key>:`, with `<key>` the `halt:` value its notice carries,
then the halt, what you tried and the one action you ask for.
A halt you classify with no such notice, such as a scope change or a cancel, opens `[operator] knock-off <slug>:`.
Never open any other line with `[operator] knock-off`: Slack notifies the operator's phone for it.

Once you relay a knock-off at `full`, hold the run.
When the hold is refused because another machine owns the run, the relay stands alone.
Where the knock-off row has lym post a stall, never relay a halt you find no settling action for:
leave it open, and lym posts it as a knock-off one `beam.halt_chase_min` interval after its chase,
so one halt gets one knock-off post.

While the slack button of the dobby's orch is off, the relay drops what lym posts to Slack.
Then relay in your pane each halt whose notice reads `settle: operator`,
and each `[operator] knock-off` line the dobby sends you for a stall.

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

At `full` the chase of each stall in this list but a halt handed to you, an agent's question and a halt at one of a run's own batten rows goes to a piecer first,
as Who takes each call at full says, and reaches you only once the piecer hands it on.
No knock-off post goes while the piecer works, and the knock-off interval counts from the hand-on.
A chase that names `lym loom resume` means a parent decision was recorded after the halt and the run was not resumed.
A chased stall covers its stop, or the row a running run stands at, while it stands:
any other stall there not yet chased gets no chase of its own,
and is chased on its own interval once the covering stall ends.
A chase of idle agents or of a row past its time covers only those two; any other stall there is still chased.
The knock-off row says when lym posts a stall as a knock-off:
idle agents and a row past its time never, any other stall one `beam.halt_chase_min` interval after its chase.
A hold, or any other pause of the run, ends the chase:
a stall already chased gets no further chase or knock-off post, even once the pause lifts,
and covers nothing after the lift;
one not yet chased is chased `beam.halt_chase_min` minutes after the lift.

## Calls the table gives you

- **A scope change:** where the scope-note row names you, file it as a board note for a new task,
  and let the run finish within its decision record.
- **A cancel:** where the cancel row leaves it to the operator, never run `lym batten cancel`.
  Hold a run you would cancel, such as one whose entry landed work has overtaken.
- **A design call or circling stop the arbiter hands on:** record it with `lym loom decision add <slug> --by parent`,
  or, once the scope is closed, as Settling a halt says.
  At `full`, take the narrower reading.
  A round the accept-held row holds is held instead, as A round the table holds says.
- **An agent's question:** answer it yourself, and never relay it; at `full` answer a design question with the narrower reading.
  The one exception is a question that shows its run cannot finish within its decision record:
  relay it as that run's knock-off, hold the run, and answer the agent that the run is held.
  lym itself posts as a knock-off a question left unanswered past its chase;
  while your slack button is off, show the line the dobby sends you for it in your pane, as Knock-offs says.
- **A defect or hub config stop you settle:** also file it with `lym selfreport create`.

## Releasing notes

Where the table's darn-from-note and release-draft rows name you, you also release the other work the board holds for your worktree:
every note you can build on its own that this section takes, enhancement and research notes alike,
and every draft task.
You propose no bundle and wait for no approval: the release is yours, and you report it afterwards.
At `full` the same holds for every other board call the table gives you or names in no row:
make it, and report it afterwards, never propose it.
A covered note stays with `role-triage.md` while it is younger than your own worktree's `beam.triage_wait_h` hours,
read with `lym config beam --resolved`.
One still a note past that age is one the dobby holds or passed over,
since it lists every covered note it does not hold as due by then: take it here like any other note.

- Read the board with `lym board list` at the start of every turn you take
  while `lym config beam --resolved` reads `beam.autonomy` as a level whose rows name you, whatever line woke you.
  Take only entries whose `parent_beam` is your own worktree.
  What you make and release from one reading is one pass.
- Read each candidate note with `lym board get <slug>` first.
  Skip a Sketch, which A Sketch a motif run left covers, and a note that carries `outsider_text`.
  Skip, too, a note or draft task whose `lym board list` entry carries `parked`:
  the operator parked it or its project, and you lift a park only on the operator's word.
  Skip a note whose `triage_skip` holds a reason, too, until the reason is cleared.
- Leave a note or draft task that waits on something outside lym, such as another machine, a credential,
  a recording that has not yet occurred, or a trial or spike the operator runs by hand.
- A note that waits on another board entry is built all the same: its task's `depends_on` names that entry.
  The exception is a wait that leads, directly or through further `depends_on`,
  to an entry that itself waits on something outside lym, or to a parked entry:
  such a note stays a note, and such a draft task stays draft.
- Leave a bench, spike or other exploration, note or draft task,
  whose body does not state an exact cap on runs as `ly:board-policy` asks:
  inputs, models, efforts and repeats by number, one or two inputs unless the operator names more.
- A note whose work needs a Discussion becomes a motif task: where the motif-from-note row names you,
  set its recipe to `motif` and release it as below, and the Discussion runs with no operator interview.
  A note that needs a project or profile `wide` stays a note: the project-or-wide row leaves it to the operator.
- Put each other note in one group: the package its work touches, read from its module labels and body.
  A note joins one group only, and a research note or a note that needs a Discussion is a group of its own.
- Each group becomes one task, a single note included:
  keep one note, fold the others into it with `lym board merge`, and promote the kept note.
- After the merges and before the promote, read the kept entry again.
  When it now carries `outsider_text`, leave the bundle a note.
- The task's recipe is `darn`, or `motif` for a note that needs a Discussion, and its profile as `ly:board-policy` picks profiles:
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
- After each release, report one line in your pane opening `released <slug>:` naming the notes the task bundles,
  or saying a draft task was released.
  For a project's release, `<slug>` is the project's, and the line names the members released.
  It is a status line, so it never opens with `[operator]` and never goes to Slack, as Reaching Slack says.
- Every one of these writes carries a `why` naming the notes bundled, the draft task or the project,
  and the rule that made the release.

## A round the table holds

Where the accept-held row reads `held`, never run `lym loom circling accept` on a review round that holds an open BLOCKING finding,
deferred or not, or a red gate, nor on one the arbiter handed on over an input it could not read.
Hold the run, with a note naming the findings, or the unread input and the escalation's way forward.
The same holds at a run halted at Finalize after its fix reviews ran out of rounds,
while an open BLOCKING finding or a red gate remains.
When the verb itself refuses such an accept, hold the run the same way.

## Holding a run

Hold a run with `lym tender pause <slug> --hold "<note>"`, the note saying why.
Then post one line opening `[operator] held <slug>:` with the note, unless you relayed the run's halt as a knock-off.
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

Slack carries only the lines that ask the operator to act: a knock-off relay, a held line, a split-ready and a merge-ready notice.
Post each of them to `<shortname>:SLACK` with `lym creel post` as well,
so the hook's filter on turn replies never loses one.
Send one relay per turn, and open that turn's reply with it.
Report every status line in your pane only, a released line included:
it never opens with `[operator]` and never goes to `<shortname>:SLACK`.

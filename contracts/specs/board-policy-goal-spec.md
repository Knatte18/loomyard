# Board policy — a project's goal

> **Status: Contract — pinned.** This doc is the one statement of how a project states a goal, its checks and its budget, and of who may change them.
> `lym board policy goal` prints it. Every other text points here and restates none of it.

A project with no goal needs nothing of this.

## The form

The project's body holds these two headings, each once, beside whatever else the body says:

```markdown
## Goal

A player finishes the first level with keyboard or gamepad.

## Checks

- M1 must
  - run: `make check`
  - expect: exit code 0
- M2 must
  - do: start the game, choose New Game and walk to the exit
  - see: the level-complete screen with the time used
- S1 should
  - run: `go run ./cmd/bench`
  - expect: at least 60 frames per second
```

- The goal is free text under its heading.
- A check opens with its id and `must` or `should`.
  An id starts with a letter, holds letters, digits and hyphens, and is never used twice.
- A check holds either `run` with `expect`, a command and its result, or `do` with `see`,
  something to do in the program and what then shows.
- At least one check is a must.
- A line that continues the one above it is indented.
- A subheading under `## Goal` is `###` or lower.
  `## Checks` holds its checks alone: no subheading and no other text.

`lym board goal <slug>` reads the body back, and refuses a form it cannot read with what is wrong.

## The budget

The project's `budget` field holds its limits, each a whole number above zero:
`lym board upsert '{"slug":"<slug>","budget":{"hours":24,"runs":30,"evaluations":5,"evaluations_without_progress":2}}'`.

The decision record of a goal interview holds the same limits, each once, under a heading of their own:

```markdown
## Budget

- hours: 24
- runs: 30
- evaluations: 5
- evaluations_without_progress: 2
```

- `hours` counts from the approval the time in which the project could work.
  It leaves out the time the machine sleeps, the time every agent of the project waits for a usage limit to reset,
  and the time the project is on hold for the operator.
  The count ends when the project is done.
- `runs` counts each start of a task's run in the project, evaluations included.
- `evaluations` counts the starts of tasks that carry `"evaluation":true`, which lym sets on those it files.
  Set it on no other task.
- `evaluations_without_progress` is how many evaluations in a row without progress stop the work.
  It may be left out, and is then 2.

lym counts, and `lym board goal <slug>` shows what is used.
Make as many tasks as the goal needs between two evaluations.
Once a limit is reached, the running tasks land and no new one starts, whoever starts it.
A front task is the exception: it still starts and is not counted, since a running task may need it to land.
A done project's budget still holds the tasks left in it.
The orch and the operator are told which limit it was.

## The level

The operator chooses with the approval which level the project is worked at.
`lym board policy levels` says what each level means.

The decision record of a goal interview names it on one line, under a heading after the budget's:

```markdown
## Level

- level: full auto
```

## What the project may touch

- The project changes only its own: none of its checks, tasks or notes asks for a change outside it, setup steps aside.
- It never gives itself new access, never changes its goal and never lands on its parent without the operator.
- What the operator wants done after the landing is an entry of its own outside the project, a task or an action,
  that names the project in `depends_on`.
  It is made only on their yes: the project's orch passes it to the orch above, which makes it.
- Every finding about the project is filed in the project.

## Setup steps

A setup step is what an orch does before the work can go on, such as a config only the prime can write.
It is a note in the project, marked `needed`, whose body holds this section:

```markdown
## Setup step

- do: add `snake/` to the packages the hub's gate tests
- who: the orch above, since the config is written from the prime
- check: `lym gate status` lists `snake/`
```

- Each task that needs the step names its note in `depends_on`, and starts once the note is closed done.
- lym tells the project's orch of each open step as soon as its beam runs, and nobody makes a task of one.
- On that line, take the step at once.
  Where only the orch above may take it, ask that orch by name, as `role-beams.md` says for a parent orch.
  Close the note done once its check passes.
- The orch above takes the step it is asked for, whatever its own level:
  the approved goal covers it, so it asks the operator for no further approval.
  Where a rule keeps the step for the operator, it says so, and the step is one of the next section's.

## Steps only the operator can take

A login, an access, equipment, or a choice the table of `lym beam autonomy` leaves to the operator holds the project.

- First make sure that you cannot settle it yourself: try it, and look up its row.
  A choice you may take is never such a step.
- Then file a `user` note in the project that says exactly what is needed, where, and how it shows that it is done.
  Mark a step the goal is reached without `can_wait`: it holds nothing.
- lym tells the operator of the note once, on Slack too while the slack button is on, also for a step at the machine.
  Send them nothing of your own about it.
- While the note is open, the running tasks finish and no new one starts.
  Write no final report then.
  The work goes on by itself once the note is closed done.
- lym files such a note itself for a run that halts with a stop only the operator settles.

## A standstill

While the goal is not reached, something runs or the project is on hold for the operator.
Where neither holds with auto on, lym wakes the project's orch, then starts it anew, and at last tells the operator.
On such a line, see what stopped and set the work going in the same turn.

## The evaluations

lym files and releases a task that evaluates the goal, and nobody writes or edits one.
It does so once nothing in the project waits to be done, and something is new since the last evaluation:
a task of the project has run, a check is new or reworded,
a step the goal needed when that evaluation answered is closed,
or the polish round has begun.
Nothing waits while no task, no Sketch and no note marked as needed is open, but for one that is parked or abandoned.
A project on hold for the operator is due no evaluation.
A task whose run has not ended, a halted one too, always holds the evaluation back, parked or not.
The task runs on the profile `evaluation`, by the instruction `lym board policy evaluation` prints.

lym settles these from the answers, and `lym board goal <slug>` shows them:

- Every check is met when every must has passed, and every should has passed or is accepted as good enough.
- The goal is reached when every check is met, the polish round is over and the parent branch is in the project's own branch.
  Where the parent has moved since the evaluation that met them, it is brought in once and the musts are tried again:
  the goal is then reached, also when the parent has moved once more.
- An answer holds only while its check reads as it did when it was tried.
- A check that failed after passing is listed first: put the work on it ahead of the rest of the round.
- An evaluation after the first in which no check went from failed to passed shows no progress.
  The one that ends the polish round is the exception, since every check had passed or was accepted before it.
  As many of them in a row as the budget allows stop the work, as a spent budget does.
  Only a new approval or a higher limit lets it go on.

lym tells the orch the result of each evaluation once. On that line:

- While the goal is not reached, see that each failed check has an open note or task, and file the note where none does.
  With no new work in the project, no further evaluation comes.
- Where the line says that the polish round has begun, see that its notes become tasks, and leave the parent branch alone.
- Where the line asks for the parent branch, run `lym beam merge-parent <slug>` at once, and start no other work.
  The evaluation that follows the merge comes by itself.
- Where the line says that one more evaluation without progress stops the work,
  have a clearly different solution to what fails tried before the next one, never a further round of the same.
- A check not tried for want of a step only the operator can take has a `user` note for that step, which holds the project.
  Closing the note done brings a new evaluation.
  Where something else stopped the check, file a note marked as needed that says what removes it.
- An evaluation lands empty. Its notes and answers are on the board, so its landing line asks for no filing.
- For a must marked `stuck`, which failed twice in a row, judge whether the project can reach it.
  Where it cannot, only the operator can change the check:
  file that as a step of theirs, naming the check, what was tried and the change you propose.

## The polish round

The bugs and enhancements found on the way belong in the finished result, so they are settled before the goal is reached.

- The round starts when an evaluation first meets every check, once for each approval, and no setting turns it off.
- lym then marks as `needed` each open `bug` and `enhancement` note of the project marked `can_wait`.
  It takes no note of another type, and none that holds a `triage_skip` reason or carries `outsider_text`.
  It takes none parked on its own or by a project under the goal's project;
  a park of the goal's project, or of one above it, leaves no note out.
  It takes none whose `depends_on` names an open note that is neither taken nor both marked `needed` and unparked.
  With no such note open, there is no round, and none comes later.
- Triage makes tasks of the notes, and once nothing waits to be done, the goal is evaluated again with every check.
  A check that then fails is work the goal needs, as before the round.
- The parent branch is brought in after the round, never in it.
- A bug or enhancement found after the round started is marked `can_wait` where the goal is reached without it.
  It stays a note and goes into the final report, which is what makes the work end.
- The budget holds in the round too.

## Notes under an approved goal

- A note's `goal_need` says `needed`, the goal is not reached without it, or `can_wait`:
  `lym board upsert '{"slug":"<slug>","goal_need":"can_wait"}'`.
- With auto on, lym hands each note to triage within five minutes, whatever its type, and at once when nothing runs.
- A note marked `needed` becomes a task as any other note does,
  except a setup step and a note `lym beam triage-rules` says to leave a note.
- A note marked `can_wait` stays a note unless the polish round takes it: triage leaves it out,
  and until the goal is reached the board takes a task made of it from the operator alone.
- Where the mark is wrong, change it, with a `"why"`.

## How the program is tried

`.claude/skills/verify/SKILL.md` in the project's own repository says how to build the program,
start it, steer it, read what it shows and stop it.
The evaluations follow it.

- The first task that makes the program runnable writes it.
- A task that changes how the program starts or is steered updates it.

Whoever makes such a task, a split of a Sketch included, writes that into the task's body.

## How the work ends

The project's `end_pull_request` field says whether its beam lands through a pull request:
`lym board upsert '{"slug":"<slug>","end_pull_request":true}'`.
Ask the operator which they want before they approve the goal.

- With `true`, the beam's own landing reads `beam.pull_request` as `review`,
  so it waits until the operator approves or merges the beam's pull request on GitHub.
- Without it, the beam's own `beam.pull_request` decides, which a new beam starts with as `off`.
- Either way the beam lands only on the operator's word, and the field never reaches the beam's tasks.

Once the goal is reached, or a limit has stopped the work, the orch writes the operator a final report.
It files the report as a `user` note in the project, titled `Final report: <slug>`, from what `lym board goal <slug>` prints.
It reads the open tasks and the notes marked `needed` with `lym board list --project <slug>`,
once for the project and once for each project nested under it, since that flag keeps only one project's members.
The work stopped in the polish round when `polish_round` names notes
and `lym board get <slug>` shows no entry of `goal_evaluations` whose `filed` is after the round's `at`.
The report says:

- whether the goal is reached, and what stopped the work when it is not;
- where a limit stopped the work in the polish round, that every check was met before it,
  and what is left: each task and each note marked as needed that is still open in the project;
- each check with its latest answer and evidence;
- each should accepted as good enough, with its reason and who agreed;
- the notes that can wait, and, for a reached goal, each note named in `polish_round` that is still open;
- the hours, runs and evaluations used.

The work then waits for the operator's approval: start nothing more in the project,
and close the note once they have answered.

## The approval

- Only the operator approves a goal, in one of two ways:
  with `lym board approve-goal <slug>` in a shell outside any lym session,
  or by typing `approve goal` in the pane of a goal interview's Goal-Approval session,
  which also writes the interview's goal, checks, budget and level to the project.
- While the approval stands, it is the operator's yes to each `feature` task and note in the project,
  and the `feature-note` row of `lym beam autonomy` gives those to the orch.
  It says nothing about an entry outside the project.
- After the approval, `lym beam start-goal <slug>` makes the project a self-driven beam;
  `lym board policy levels` says at which level, what the approval lets an agent set and when the work's end turns it off.
- After the approval, only the operator changes the goal, a check, the budget or `end_pull_request`.
  Propose such a change to them; the rest of the body stays open to edits.
- Once the project's beam has its project record,
  the beam's orch also records the operator's change of the goal or a check there with `lym loom decision add <beam-slug>`,
  since the runs in the beam read the record and not the board.
- The approval ends when the operator withdraws it or the project is done.
  Two things outlive a done project whose approval was not withdrawn.
  Its budget still holds the tasks left in it.
  And still only the operator changes its goal, a check, the budget or `end_pull_request`,
  since the project may be reopened.

## Good enough

The orch may accept a should that is not met in full, never a must.
Have an independent agent judge it first: one that did none of the work, told the check and what was measured,
and not your view of it.
Where it agrees, record it with `lym board accept-check`, its reason saying how far the check is met.
Where it does not agree, the check stands as failed.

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
- A subheading under either heading is `###` or lower.

`lym board goal <slug>` reads the body back, and refuses a form it cannot read with what is wrong.

## The budget

The project's `budget` field holds three limits, each a whole number above zero:
`lym board upsert '{"slug":"<slug>","budget":{"hours":24,"runs":30,"evaluations":5}}'`.

The decision record of a goal interview holds the same three limits, each once, under a heading of their own:

```markdown
## Budget

- hours: 24
- runs: 30
- evaluations: 5
```

- `hours` counts from the approval.
- `runs` counts each start of a task's run in the project, evaluations included.
- `evaluations` counts the starts of tasks that carry `"evaluation":true`, which lym sets on those it files.
  Set it on no other task.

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

## The evaluations

lym files and releases a task that evaluates the goal, and nobody writes or edits one.
It does so once nothing in the project waits to be done, and something is new since the last evaluation:
a task of the project has run, a check is new or reworded,
or the operator has closed a step the goal needed when that evaluation answered.
Nothing waits while no task, no Sketch and no note marked as needed is open,
but for a step of the operator's and for one that is parked or waits on such a step.
A task whose run has not ended, a halted one too, always holds the evaluation back, parked or not.
The task runs on the profile `evaluation`, by the instruction `lym board policy evaluation` prints.

lym settles these from the answers, and `lym board goal <slug>` shows them:

- The goal is reached when every must has passed, and every should has passed or is accepted as good enough.
- An answer holds only while its check reads as it did when it was tried.
- A check that failed after passing is listed first: put the work on it ahead of the rest of the round.
- Two evaluations in a row, after the first, in which no check went from failed to passed stop the work,
  as a spent budget does.
  Only a new approval lets it go on.

lym tells the orch the result of each evaluation once. On that line:

- While the goal is not reached, see that each failed check has an open note or task, and file the note where none does.
  With no new work in the project, no further evaluation comes.
- A check not tried for want of a step only the operator can take has a `user` note for that step:
  see that the operator hears of it, and start no work for the check.
  Closing the note done brings a new evaluation.
  Where something else stopped the check, file a note marked as needed that says what removes it.
- An evaluation lands empty. Its notes and answers are on the board, so its landing line asks for no filing.
- For a must marked `stuck`, which failed twice in a row, judge whether the project can reach it.
  Where it cannot, put it to the operator as a knock-off naming the check, what was tried and the change you propose.
  Park only the entries that work towards that check until they answer; all other work goes on.

## Notes under an approved goal

- A note's `goal_need` says `needed`, the goal is not reached without it, or `can_wait`:
  `lym board upsert '{"slug":"<slug>","goal_need":"can_wait"}'`.
- A note marked `needed` becomes a task as any other note does.
- A note marked `can_wait` stays a note: triage leaves it out,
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
It files the report as a `user` note in the project, titled `Final report: <slug>`, from what `lym board goal <slug>` prints:

- whether the goal is reached, and what stopped the work when it is not;
- each check with its latest answer and evidence;
- each should accepted as good enough, with its reason and who agreed;
- the notes that can wait;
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
  Only its budget outlives a done project.

## Good enough

The orch may accept a should that is not met in full, never a must.
Have an independent agent judge it first: one that did none of the work, told the check and what was measured,
and not your view of it.
Where it agrees, record it with `lym board accept-check`, its reason saying how far the check is met.
Where it does not agree, the check stands as failed.

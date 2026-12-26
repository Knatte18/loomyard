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

- `hours` counts from the approval.
- `runs` counts each start of a task's run in the project, evaluations included.
- `evaluations` counts the starts of tasks that carry `"evaluation":true`.
  Set it on each task that evaluates the goal, and on no other.

lym counts, and `lym board goal <slug>` shows what is used.
Make as many tasks as the goal needs between two evaluations.
Once a limit is reached, the running tasks land and no new one starts, whoever starts it.
A front task is the exception: it still starts and is not counted, since a running task may need it to land.
A done project's budget still holds the tasks left in it.
The orch and the operator are told which limit it was.

## The approval

- Only the operator approves a goal, with `lym board approve-goal <slug>` in a shell outside any lym session.
- While the approval stands, it is the operator's yes to each `feature` task and note in the project,
  and the `feature-note` row of `lym beam autonomy` gives those to the orch.
  It says nothing about an entry outside the project.
- After it, only the operator changes the goal, a check or the budget.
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

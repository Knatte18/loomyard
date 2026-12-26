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
- `evaluations` counts the starts of tasks that carry `"evaluation":true`.
  Set it on each task that evaluates the goal, and on no other.

lym counts, and `lym board goal <slug>` shows what is used.
Make as many tasks as the goal needs between two evaluations.
Once a limit is reached, the running tasks land and no new one starts, whoever starts it.
A front task is the exception: it still starts and is not counted, since a running task may need it to land.
A done project's budget still holds the tasks left in it.
The orch and the operator are told which limit it was.

## How the work ends

The project's `end_pull_request` field says whether its beam lands through a pull request:
`lym board upsert '{"slug":"<slug>","end_pull_request":true}'`.
Ask the operator which they want before they approve the goal.

- With `true`, the beam's own landing reads `beam.pull_request` as `review`,
  so it waits until the operator approves or merges the beam's pull request on GitHub.
- Without it, the beam's own `beam.pull_request` decides, which a new beam starts with as `off`.
- Either way the beam lands only on the operator's word, and the field never reaches the beam's tasks.

## The approval

- Only the operator approves a goal, in one of two ways:
  with `lym board approve-goal <slug>` in a shell outside any lym session,
  or by typing `approve goal` in the pane of a goal interview's Goal-Approval session,
  which also writes the interview's goal, checks and budget to the project.
- While the approval stands, it is the operator's yes to each `feature` task and note in the project,
  and the `feature-note` row of `lym beam autonomy` gives those to the orch.
  It says nothing about an entry outside the project.
- After it, `lym beam start-goal <slug>` makes the project a beam that runs by itself:
  its own dobby and orch, with auto on for that beam alone.
  The approval is the operator's yes to that, and nothing else lets an agent turn auto on.
- The beam's dobby turns auto off when a limit is reached or the approval is withdrawn.
  Only the operator turns it on again, with the same command once the limit is raised.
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

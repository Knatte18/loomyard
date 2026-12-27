## What it covers

What a session keeping the board for the operator writes, and when; the `ly:board` skill holds the board commands.
A rule under "This repository's instructions" at the end of this skill is this hub's own and wins over one above it.

## Autonomy

`lym beam autonomy` prints the worktree's autonomy level and the table of what each level lets the orch decide.
Look the row of a step up in it and act on its cell at the level printed.
A rule that waits for the operator names its row.
For the hub's orch, the cell gives the steps the table gives it, reported where the table says so.
Any other session follows the rules at every level.

## The rules of each step

Each step's rules stand in one text that other sessions and agents read too.
Print it with its command before you take the step, and follow it:

- Filing, writing or curating a note, or writing the labels, waits or body of any entry: `lym board policy notes`.
- Making, promoting, bundling or releasing a task: `lym board policy tasks`,
  and `lym board entry-types` for its recipe, its profile and the tasks it waits on over shared paths.
- Filing a bench, spike, trial or measurement: `lym board policy benches`.
- Acting on the operator's word, or writing down a decision made in chat: `lym board policy operator-word`.
- Writing or working under a project's goal, its checks or its budget: `lym board policy goal`.
- Telling the operator what the levels manual, auto and full auto mean, or taking their choice of one for a goal:
  `lym board policy levels`.
- Evaluating an approved goal, as the run of a task lym filed for it: `lym board policy evaluation`.
- Taking in the hub repository's issues: `lym board intake rules`.
- Serving a session the prime's `board` status-bar button opened: `lym board policy session`.

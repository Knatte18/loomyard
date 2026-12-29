# The architecture of LoomYard

These figures show how LoomYard works, from the whole down to its parts.
The same thing looks the same in all of them:

- you are yellow with a small person;
- an agent is purple and rounded;
- `lym`, the program, is green with sharp corners;
- a machine is blue with a small screen;
- everything else, such as the board, is grey.

A figure marked “Example” shows an invented task or project, not something LoomYard has.

[overview.md](overview.md) holds the details, and [glossary.md](glossary.md) the weaving words behind the names.

## The whole

![You say what to do to the orch, the agent you mostly talk to.
The orch puts it on the board, the list of tasks, and lym, the program, starts a run per task.
Three runs, Task 1, Task 2 and Task 3, go side by side, each in a checkout, a copy of the code, of its own.
Agents write in each, and in Task 1 and Task 2 other agents review.
You can talk to a run's agent too:
in Task 1 an agent asks you first, and in Task 3 you write together with one.
The runs can send their tests to the gate farm, other machines of yours.
A task lands on main, your project, once its tests pass and any review is done.
You choose whether it goes through a pull request, which you comment on and approve, or straight in.](figures/the-whole.svg)

`lym` starts the runs, keeps them apart and lands their work.
The agents do what needs judgment.

## Two repositories that move as one

![The records repository rides piggyback on your project.
Your project's repository holds the code or the text, on the branches main, task-1 and task-2.
The records repository holds decisions, plans, reviews and each run's state,
on a twin of main, a twin of task-1 and a twin of task-2.
Each branch LoomYard works on has a twin there, and the two are checked out side by side.
The records can also lie inside your project's repository,
out of sight of its branches and tags.](figures/repositories.svg)

[Getting started](../guides/getting-started.md#build-and-make-a-hub) tells how to set up either.

## Whom you talk to

![Mostly you talk to the orch, which is there across all runs:
it takes your tasks and questions, and brings you what needs you.
Sometimes you talk to an agent of a single run.
The interview agent asks you what the task should be, before any code; ask the orch for a task that interviews you.
The sampler agent makes the change together with you; ask the orch for a sampler task.
The pull request agent answers your comments and mends the work before it lands;
it comes when a task's pull request waits for you.](figures/who-you-talk-to.svg)

[How a task runs](../guides/how-a-task-runs.md#whom-you-talk-to) tells how each is turned on.

## One task from start to landing

![An example with an invented task, “Add export to CSV”, step by step.
You ask the orch, and an entry on the board says: let people save the report table as a CSV file.
An agent settles what to do, or asks you, and writes a decision record:
an Export button above the table, commas between fields, no Excel files now.
An agent plans three cards: write the table as CSV, add the button, test a field that holds a comma.
Agents write the code and its tests, one commit for each card.
Fresh agents review: a quote mark inside a field breaks the row, which is mended with a test.
lym lands the change on main once the tests pass with main, with a text that says what changed and why.
It lands through a pull request you approve, or straight into main.
Between the steps lym checks what came out.](figures/one-task.svg)

- Each step leaves something written that the next step reads.
- This is the longest way a task can go, the `tapestry` recipe.
- By default a task takes a [shorter recipe](../guides/how-a-task-runs.md#recipes),
  where one agent makes the change without a plan.
- The orch does not choose `tapestry` itself: it takes a big task in several runs instead.

## lymnet, your machines together

![A laptop and a desktop, each let in by you with lym peer join, where you also choose its role.
The laptop sends its test runs out, and the desktop runs tests for the others.
The link between them carries test runs and their results, mail between the orchs, your main agents,
and signed new versions of lym.
A work machine, which you let in too, has no way to the laptop of its own:
it reaches the desktop over SSH and the laptop through the desktop, which cannot read what passes.
Machines reach each other over the tailnet, a private network between your devices, over the local network, over SSH,
or through another of your machines once you allow it there.
Test runs stay on their own machine until you say otherwise:
they take a project's code to your other machines only when you turn that on for the project.](figures/lymnet.svg)

- lymnet is the part of LoomYard that links your machines.
- [Peers](../guides/gate-farm.md#peers) tells how to link them.

## One test run on the farm

![On the machine you work on, lym picks the machine expected to finish the tests first, this one or a farm machine.
It sends the farm machine the code, without its git history, and the tools it lacks.
The tests run there, and the result comes back: passed, or what failed.
When the farm is down, the tests run on your own machine.
The farm is off until you turn it on for the project.](figures/gate-farm.svg)

The figure shows the default setting, `beam.gate_host` at `auto`.
The tests of a landing go to the farm first, whenever it has room.
[Setting up a gate farm](../guides/gate-farm.md) has the setup and the exceptions.

## Slack

![An example with an invented task, in two parts.
When you are away from the desk, you write in Slack to the orch, the agent you mostly talk to:
let old reports get the Export button too.
The orch answers there that it has made a task of it, and the work goes on.
Once Slack is set up, each orch gets a channel of its own when you turn on its slack button.
What you write there counts as if typed at the machine, and tells the orch that you are away.
Between two of your machines, mail between the orchs goes first over the link between the machines.
Slack carries it when there is no link, or when the link has not delivered it in two minutes,
and only once you have approved each machine for the other in Slack and both orchs have their slack button on.](figures/slack.svg)

Slack is optional.
[The Slack app](../guides/slack-app.md) tells how to set it up and how to pair two machines.

## The review rounds

![A loop of three agents, none of whom wrote the work.
The decisions, the plan and the code each go through it.
A fresh reviewer looks for faults, a fresh fixer mends what was found, and a judge decides whether another round is needed.
If yes, a new round starts with a new reviewer and fixer; if no, the task goes to its next step.
You set how many rounds there may be.
When they are spent, the task goes on, gets one more round,
or stops and asks the orch, the agent you mostly talk to.](figures/review-rounds.svg)

- The judge reads the review and the earlier rounds, never the work itself.
- A review that finds nothing needs no fixer.
- The fixes of the last round get no new review; by default the fixer checks them itself.
- A review can stop and ask the orch before its rounds are spent, when it goes in circles or needs a decision.
- By default the three are Claude sessions like the writer, so a review can share the writer's blind spots.

## A project with a goal

![An example with an invented game.
You approve a goal and a budget: a player can finish the first level;
walk to the exit, and “Level complete” shows; 24 hours, 30 runs, and the result tried 5 times.
The project's orch leads the work, other agents do the tasks,
and lym has the result tried against each check of the goal.
While the goal is not reached, new tasks are made for what is missing.
Once it is reached, you decide when it lands on main.
The project also stops for you when a limit of the budget is reached, with a report,
and when a step needs you, such as a login: it goes on once you have taken it and closed its note on the board.](figures/project-goal.svg)

- A project here is several tasks on the board that belong together.
- With a goal you have approved, it works on a branch of its own, and by itself unless you choose a lower level.
- `lym board policy goal` prints how a goal, its checks and its budget are written.

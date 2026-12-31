# The architecture of LoomYard

These figures show how LoomYard works, first as a whole and then part by part.
The colors mean the same in all of them:

- **Yellow, with a small person:** you
- **Purple and rounded:** an agent
- **Green with sharp corners:** `lym`, the program
- **Blue, with a small screen:** a machine
- **Grey:** everything else, such as the board

Figures marked “Example” show an invented task or project.

[overview.md](overview.md) names the parts on one page, with the principles and where things are stored.
The weaving words behind the names are in [glossary.md](glossary.md).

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

`lym` starts the runs, keeps them apart and lands the results.
The agents do the work that needs judgment.

## Two repositories that move as one

![The records repository rides piggyback on your project.
Your project's repository holds the code or the text, on the branches main, task-1 and task-2.
The records repository holds decisions, plans, reviews and each run's state,
on a twin of main, a twin of task-1 and a twin of task-2.
Each branch LoomYard works on has a twin there, and the two are checked out side by side.
The records can also lie inside your project's repository,
out of sight of its branches and tags.](figures/repositories.svg)

LoomYard keeps its decisions, plans, reviews and the state of each run in the **records repository**.
It can be a repository of its own or live inside your project's.
[Getting started](../guides/getting-started.md#build-and-make-a-hub) shows how to set up both.

## Who you talk to

![Mostly you talk to the orch, which is there across all runs:
it takes your tasks and questions, and brings you what needs you.
Sometimes you talk to an agent of a single run.
The interview agent asks you what the task should be, before any code; ask the orch for a task that interviews you.
The sampler agent makes the change together with you; ask the orch for a sampler task.
The pull request agent answers your comments and mends the work before it lands;
it comes when a task's pull request waits for you.](figures/who-you-talk-to.svg)

[How a task runs](../guides/how-a-task-runs.md#who-you-talk-to) shows how to get each of these agents.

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

- Each step writes something down for the next step to read.
- The figure shows `tapestry`, the longest [recipe](../guides/how-a-task-runs.md#recipes).
- The default recipe is shorter: one agent makes the change, without a plan.
- The orch never picks `tapestry` itself. For a big task, it uses several runs.

## The review rounds

![A loop of three agents, none of whom wrote the work.
The decisions, the plan and the code each go through it.
A fresh reviewer looks for faults, a fresh fixer mends what was found, and a judge decides whether another round is needed.
If yes, a new round starts with a new reviewer and fixer; if no, the task goes to its next step.
You set how many rounds there may be.
When they are spent, the task goes on, gets one more round,
or stops and asks the orch, the agent you mostly talk to.](figures/review-rounds.svg)

- The judge reads the reviews, never the work itself.
- If the reviewer finds nothing and `lym`'s own checks pass, there is no fixer.
- The fixes from the last round get no full review. By default, the fixer checks its own fixes.
  If the faults were serious, another agent checks those fixes too.
- If the review goes in circles or needs a decision, it can stop early and ask the orch.
- By default, all three are Claude sessions, just like the writer. They can miss the same things the writer missed.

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

- Here, a project is a group of tasks on the board that belong together.
- Once you approve its goal, the project works on its own branch.
  Your approval also lets it work by itself, even if autonomy is off elsewhere.
  You can choose a lower level of autonomy for it; `lym board policy levels` explains the levels.
- Run `lym board policy goal` to see how to write a goal, its checks and its budget.

## Quarry, the code reader

[Quarry](https://github.com/Knatte18/quarry) is built into `lym` and knows what is in the code.
The planning agent looks up names in it.
`lym` uses it to check the decisions and the plan, and to see what each batch of cards changed.
The README [shows each step](../../README.md#code-lookup-with-quarry).

## Scribe, the writing rules

[Scribe](https://github.com/Knatte18/scribe) is a Claude Code plugin with rules for text, code and tests.
Nearly every agent loads the rules that fit its job, so writers and reviewers follow the same ones.
The README [says what the rules cover](../../README.md#writing-rules-from-scribe).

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

lymnet is the part of LoomYard that links your machines.
[Peers](../guides/gate-farm.md#peers) shows how to set it up.

## One test run on the farm

![On the machine you work on, lym picks the machine expected to finish the tests first, this one or a farm machine.
It sends the farm machine the code, without its git history, and the language tools it lacks.
The tests run there, and the result comes back: passed, or what failed.
When the farm is down, the tests run on your own machine.
The farm is off until you turn it on for the project.](figures/gate-farm.svg)

The figure shows what happens by default, when `beam.gate_host` is `auto`.
Tests for a landing are different: they go to the farm,
and wait for room there unless this machine is expected to finish them first.
[Setting up a gate farm](../guides/gate-farm.md) covers the setup and the exceptions.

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
[The Slack app](../guides/slack-app.md) shows how to set it up and how to pair two machines.

# The architecture of LoomYard

Seven figures show how LoomYard works, from the whole down to its parts.
The same thing looks the same in all of them:
you are yellow with a small person, an agent is purple and rounded, `lym` is green with sharp corners,
a machine is blue with a small screen, and everything else, such as the board or what comes out of a step, is white.

The documents beside this page hold the details:

- [overview.md](overview.md): principles, vocabulary, where files lie, every module and the package map.
- [shared-libs/](shared-libs/README.md): the small packages the modules share.
- [weaving-glossary.md](weaving-glossary.md): the weaving terms behind the names.

## The whole

![You say what to do to the orch, the agent you talk to.
The orch puts it on the board, the list of tasks, and lym, the program, starts a run per task.
Many runs go side by side, each in a checkout, a copy of the code, of its own, where agents plan, write and review.
The runs can send their tests to the gate farm, other machines of yours.
Each task lands on main, your project, once it is reviewed and its tests pass.
On GitHub you approve each landing first, unless you turn that off.](figures/the-whole.svg)

You talk to one agent, the orch.
`lym` starts the runs, keeps them apart and lands their work; the agents do what needs judgment.
The [README](../../README.md) introduces the parts, and [Getting started](../guides/getting-started.md) sets one up.

## One task from start to landing

![The task “Add export to CSV”, step by step.
You ask, and an entry on the board says: let people save the report table as a CSV file.
An agent settles what to do in a decision record: an Export button above the table, commas between fields, no Excel files now.
An agent plans three cards: write the table as CSV, add the button, test a field that holds a comma.
Agents write the code and its tests, one commit for each.
Fresh agents review: a quote mark inside a field breaks the row, which is mended with a test.
lym lands the change on main once the tests pass with main; on GitHub you approve it first, unless you turn that off.
The change lands with a text that says what changed and why.
Between the steps lym checks what came out.](figures/one-task.svg)

Each step leaves something written that the next step reads.
This is the longest way a task can go, the `tapestry` recipe.
Most tasks take a [shorter recipe](../../README.md#recipes), where one agent writes the change without a plan.

## lymnet, your machines together

![A laptop and a desktop, each let in by you with lym peer join.
The laptop sends its test runs out, and the desktop runs tests for the others.
The link between them carries test runs and their results, mail between the orchs, and signed new versions of lym.
A work machine, which you let in too, has no way to the laptop of its own:
it reaches the desktop over SSH and the laptop through the desktop, which cannot read what passes.
Machines reach each other over the tailnet, a private network between your devices, over the local network, over SSH,
or through another of your machines once you allow it there.
A project's code stays on its machine until you set that hub, the project's folder there, to send it.](figures/lymnet.svg)

lymnet is the part of LoomYard that links your machines.
A machine takes part only after you have run `lym peer join` on it.
[Peers](../guides/gate-farm.md#peers) tells how to link them, and the [threat model](../security.md) what a link defends against.

## One test run on the farm

![On the machine you work on, lym picks the machine expected to finish the tests first, this one or a farm machine.
It sends the farm machine the code, without its git history, and the tools it lacks.
The tests run there, and the result comes back: passed, or what failed.
When the farm is down, the tests run on your own machine.
The farm is off until you turn it on for the project.](figures/gate-farm.svg)

A run's tests can go to any linked machine that runs tests for this one.
The figure shows the default setting, `beam.gate_host` at `auto`.
[Setting up a gate farm](../guides/gate-farm.md) has the setup and the exceptions.

## Slack

![Two parts.
When you are away from the desk, the orch asks you in Slack: shall old reports get the Export button too?
You answer on your phone, yes, all of them, and the work goes on.
Each orch gets a channel of its own once you turn on its slack button.
What you write in the channel reaches the orch as if you sat at the machine.
Between two of your machines, mail between the orchs goes first over the link between the machines.
Slack carries it when there is no link, or when the link has not delivered it in two minutes,
and only once you have approved each machine for the other in Slack.](figures/slack.svg)

Slack is optional, and each machine has a Slack app of its own.
[The Slack app](../guides/slack-app.md) tells how to make it and how to pair two machines.

## The review rounds

![A loop of three agents, none of whom wrote the work.
They go over the decisions, the plan and the code.
A fresh reviewer looks for faults, a fresh fixer mends what was found, and a judge decides whether another round is needed.
If yes, a new round starts with a new reviewer and fixer; if no, the task goes to its next step.
You set how many rounds there may be.
When they are spent, the task goes on, gets one more round, or stops and asks the orch.](figures/review-rounds.svg)

The decision record, the plan and the code each go through this loop.
The judge reads the review and the earlier rounds, never the work itself.
A review that finds nothing needs no fixer.

## A project with a goal

![You approve a goal and a budget, such as: a player can finish the first level;
walk to the exit, and “Level complete” shows; 24 hours, 30 runs, and the result tried 5 times.
The project's orch makes the tasks, other agents do them, and lym has the result tried against each check of the goal.
While the goal is not reached, the orch makes new tasks for what is missing.
Once it is reached, you decide when it lands on main.
The project also stops for you when a limit of the budget is reached, with a report,
and when a step needs you, such as a login: it goes on once you have taken it.](figures/project-goal.svg)

The board can hold a project: several tasks that belong together.
With a goal you have approved, it works by itself, on a branch of its own.
`lym board policy goal` prints how a goal, its checks and its budget are written.

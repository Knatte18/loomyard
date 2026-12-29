# LoomYard

LoomYard is a multi-agent orchestration system for projects kept in git, software or text.
You say what you want done, and it takes the task from there to a finished change merged into your project.

You mostly talk to one agent, the orch, which oversees many others.
Each task gets agents of its own, which discuss, plan, write and review the change as the task needs,
and many tasks are worked on at once.

The agents are [Claude Code](https://claude.ai/code) sessions.
Some of them, though not the orch, can run on OpenAI Codex instead.
They work on code in any language, and on text with no code at all.
Go, .NET, Python, TypeScript and Rust [get more checks](docs/languages/README.md#another-language-or-no-code),
such as whether the functions a plan names exist.

![You say what to do to the orch, the agent you mostly talk to.
The orch puts it on the board, the list of tasks, and lym, the program, starts a run per task.
Three runs, Task 1, Task 2 and Task 3, go side by side, each in a checkout, a copy of the code, of its own.
Agents write in each, and in Task 1 and Task 2 other agents review.
You can talk to a run's agent too:
in Task 1 an agent asks you first, and in Task 3 you write together with one.
The runs can send their tests to the gate farm, other machines of yours.
A task lands on main, your project, once its tests pass and any review is done.
You choose whether it goes through a pull request, which you comment on and approve, or straight in.](docs/architecture/figures/the-whole.svg)

## How it works

LoomYard keeps the workflow in a program around the agents, not in their prompts.
That program is **`lym`**.
It decides what happens next, keeps the state, lands the changes and checks what each agent hands back.

Agents do only the work that needs judgment, such as writing a plan or reviewing a change, and each gets a narrow job.

- **Written plans.** A big task gets a plan of small cards that later steps read.
  Once your project is set up for one of the five languages above,
  `lym` rejects a card that names a function that is neither in the code nor made by the plan.
- **Fresh reviewers.** Each review round starts a fresh session, never the one that wrote the work.
- **Separate checkouts.** Each task works in its own copy of the code.
  A task that overlaps a running one can wait for it: the orch sets that on the board.
- **Runs that survive a crash.** The steps are fixed and recorded, so a stopped run goes on where it was.
- **Tests spread over your machines.** The [gate farm](#your-machines-together) can run them on other machines of yours.
- **Mail between your machines.** The orch on one machine can write to the orch on another.
- **State in git.** `lym` keeps each run's state in git, and the board shows where each task stands.

## Two repositories that move as one

LoomYard writes a lot down: the decisions, the plans, the reviews and where each run stands.
None of it goes into your project's branches.
It goes into a second repository, the **records repository**, which rides piggyback on your project.

![The records repository rides piggyback on your project.
Your project's repository holds the code or the text, on the branches main, task-1 and task-2.
The records repository holds decisions, plans, reviews and each run's state,
on a twin of main, a twin of task-1 and a twin of task-2.
Each branch LoomYard works on has a twin there, and the two are checked out side by side.
The records can also lie inside your project's repository,
out of sight of its branches and tags.](docs/architecture/figures/repositories.svg)

- **A twin for each branch LoomYard works on.** The branch `task-1` in your project has a twin among the records.
- **Side by side.** The two are checked out beside each other, and `lym` handles them as one repository.
- **No second repository to spare?** The records can lie inside your project's own, under `refs/lym/`.
  GitHub's branch and tag lists do not show them there.

[Getting started](docs/guides/getting-started.md#build-and-make-a-hub) tells how to set up either.

## Whom you talk to

![Mostly you talk to the orch, which is there across all runs:
it takes your tasks and questions, and brings you what needs you.
Sometimes you talk to an agent of a single run.
The interview agent asks you what the task should be, before any code; ask the orch for a task that interviews you.
The sampler agent makes the change together with you; ask the orch for a sampler task.
The pull request agent answers your comments and mends the work before it lands;
it comes when a task's pull request waits for you.](docs/architecture/figures/who-you-talk-to.svg)

[How a task runs](docs/guides/how-a-task-runs.md#whom-you-talk-to) tells how each is turned on.

Your project has one orch on its main branch.
A long-lived branch that several tasks land into, a **beam**, can get an orch of its own.

## From a task to a landed change

You describe a task to the orch, which files it on the **board**, the project's list of tasks.
When you tell the orch to start it, `lym` starts a **run**, which takes the task through fixed steps.
The run works on its own until it lands, stops or waits for you.

![An example with an invented task, “Add export to CSV”, step by step.
You ask the orch, and an entry on the board says: let people save the report table as a CSV file.
An agent settles what to do, or asks you, and writes a decision record:
an Export button above the table, commas between fields, no Excel files now.
An agent plans three cards: write the table as CSV, add the button, test a field that holds a comma.
Agents write the code and its tests, one commit for each card.
Fresh agents review: a quote mark inside a field breaks the row, which is mended with a test.
lym lands the change on main once the tests pass with main, with a text that says what changed and why.
It lands through a pull request you approve, or straight into main.
Between the steps lym checks what came out.](docs/architecture/figures/one-task.svg)

The figure shows only the review of the code.
By default the decisions and the plan of such a run are reviewed too, all of them in **review rounds**:

- A fresh reviewer looks for faults, and a fresh fixer mends what was found.
- A **judge**, who reads the reviews but never the work itself, says whether another round is needed.
- You set how many rounds there may be; the code of such a run gets one unless you change it.
  [A figure](docs/architecture/README.md#the-review-rounds) shows the loop.

A task usually lands in one of two ways, once its tests pass and any review is done:

- **Through a pull request** on GitHub, which waits for you to comment on it and approve it.
  This is the default there, except for tasks in a beam.
- **Straight into main**, or into the branch the task started from.
  You can choose this unless GitHub's rules require a pull request.

The CSV example shows every step in one run.
By default a task takes a shorter way, where a single agent makes the change without a plan.
The orch takes a big task in several runs instead:
one settles the design, one splits it into smaller tasks, and each of those gets a run of its own.
[Recipes](docs/guides/how-a-task-runs.md#recipes) are the lists of steps a run can take.

## How much it does without you

- **When a run stops,** `lym` and the orch settle what they can, and the rest comes to you.
- **You choose how much it does by itself.** [Autonomy](docs/architecture/overview.md#autonomy) is off at first.
  With it on, bugs and improvements noted on the board are made into tasks and started without you.
  A new feature still waits for your yes.
- **A group of tasks can work towards a goal.** The board calls such a group a project, inside your own project.
  You approve the goal, the checks that tell when it is reached, and a budget.

![An example with an invented game.
You approve a goal and a budget: a player can finish the first level;
walk to the exit, and “Level complete” shows; 24 hours, 30 runs, and the result tried 5 times.
The project's orch leads the work, other agents do the tasks,
and lym has the result tried against each check of the goal.
While the goal is not reached, new tasks are made for what is missing.
Once it is reached, you decide when it lands on main.
The project also stops for you when a limit of the budget is reached, with a report,
and when a step needs you, such as a login: it goes on once you have taken it and closed its note on the board.](docs/architecture/figures/project-goal.svg)

## Your machines together

![A laptop and a desktop, each let in by you with lym peer join, where you also choose its role.
The laptop sends its test runs out, and the desktop runs tests for the others.
The link between them carries test runs and their results, mail between the orchs, your main agents,
and signed new versions of lym.
A work machine, which you let in too, has no way to the laptop of its own:
it reaches the desktop over SSH and the laptop through the desktop, which cannot read what passes.
Machines reach each other over the tailnet, a private network between your devices, over the local network, over SSH,
or through another of your machines once you allow it there.
Test runs stay on their own machine until you say otherwise:
they take a project's code to your other machines only when you turn that on for the project.](docs/architecture/figures/lymnet.svg)

- **The gate farm** can run your tests on other machines you choose, usually where they should finish first.
  It is off until you [set it up](docs/guides/gate-farm.md).
- **Mail between machines** goes over [the link](docs/guides/gate-farm.md#peers),
  or over [Slack](docs/guides/slack-app.md#pairing-two-machines) when there is none or it is slow to deliver.

You can also reach the orch from your phone, through Slack:

![An example with an invented task, in two parts.
When you are away from the desk, you write in Slack to the orch, the agent you mostly talk to:
let old reports get the Export button too.
The orch answers there that it has made a task of it, and the work goes on.
Once Slack is set up, each orch gets a channel of its own when you turn on its slack button.
What you write there counts as if typed at the machine, and tells the orch that you are away.
Between two of your machines, mail between the orchs goes first over the link between the machines.
Slack carries it when there is no link, or when the link has not delivered it in two minutes,
and only once you have approved each machine for the other in Slack and both orchs have their slack button on.](docs/architecture/figures/slack.svg)

## More of what it does

- **The hub view.** A [local web page](docs/guides/hub-view.md) shows what waits for you, the runs and the board.
  You can act from it, such as resume a run or release a task.
- **Tests that fit the change.** In Go, .NET, Python, TypeScript and Rust,
  most test runs can cover only the code a change reaches.
  A limit on how many run at once keeps the machine usable.
- **Regression checks.** A command you choose can record how the program behaves before a change and after it,
  and each difference is judged against what the task was meant to change.
- **Beams.** Tasks that belong together can land in a beam first, and the beam lands as one unit, usually on main.
- **Moving between machines.** Another of your machines can take over the work, runs included.
- **Sessions you can open.** Every agent runs in an ordinary terminal session, so you can look in and write to it.
- **An orch that keeps going.** `lym` clears or shortens the orch's context before it fills up.

## Start

1. Follow [Getting started](docs/guides/getting-started.md) to build `lym` and set it up for your project.
2. Run `lym s` in `<hub>/<project>`, the checkout of your project that step 1 makes inside a new folder, the hub.
   It starts the orch and shows it in your terminal.
3. Ask the orch to set up your project's [language and tests](docs/languages/README.md).
   Until that is done, `lym` runs no tests before a task lands.
4. Tell the orch what you want done. It takes it from there.

## Read more

- [How a task runs](docs/guides/how-a-task-runs.md): the steps, the recipes and what needs you.
- [The architecture in figures](docs/architecture/README.md), and [in full](docs/architecture/overview.md).
- [The hub view](docs/guides/hub-view.md): your runs and tasks in the browser.
- [Languages](docs/languages/README.md): what Go, .NET, Python, TypeScript and Rust get, and any other project.
- [Research](docs/research/README.md) and [benchmarks](docs/benchmarks/): what has been measured.
- [PATTERN.md](PATTERN.md) and [contracts/](contracts/): the rules of the code, the formats and the prompts.

## Lineage

LoomYard is developed with LoomYard.
It grew out of [Millhouse](https://github.com/Knatte18/millhouse),
a set of Claude Code skills and Python tools, which drew on:

- [claude-code-plugins](https://github.com/motlin/claude-code-plugins) (Craig Motlin)
- Autoboard (Willie Tran), the largest inspiration; its repository has since been removed
- [skills](https://github.com/mattpocock/skills) (Matt Pocock)

LoomYard has since taken ideas from others too:

- **Matt Pocock's skills**, again: in most languages it knows,
  `lym` checks that a bug fix comes with a test that fails without the fix.
- **[energy-state-analyzer](https://github.com/cardamomcode/energy-state-analyzer)** (Dag Brattli):
  C# reviews look for parameters a caller could swap by mistake.
- **Boris Cherny**, who created Claude Code: regular jobs on LoomYard's own board fix flaky tests and check old docs.
- **[Published experiments](docs/research/goal-driven-research.md)** with agents that work alone for hours,
  among them Anthropic's and Cursor's: they were studied before projects could work towards a goal.
- **[Tools with a similar view](docs/research/gui-contents-research.md#what-comparable-tools-show)**,
  such as GitHub Actions, GitLab, LangSmith and Temporal: they shaped the hub view.

The [survey reports](docs/research/README.md#survey--ideas-from-outside-projects) tell more,
also of what was turned down.

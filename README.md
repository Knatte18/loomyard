# LoomYard

LoomYard is a multi-agent orchestration system for software and writing projects kept in git.
You say what you want done, and it takes the task from there to a finished change merged into your project.

You mostly talk to one agent, the orch, which oversees many others.
Each task gets agents of its own, which discuss, plan, write and review the change as the task needs,
and many tasks are worked on at once.

The agents are [Claude Code](https://claude.ai/code) sessions.
Some of them can run on OpenAI Codex instead, but not the orch.
The agents can work in any programming language, and on plain text.
Go, .NET, Python, TypeScript and Rust [get extra checks](docs/languages/README.md#another-language-or-no-code).

In those five languages, LoomYard uses the code reader [Quarry](https://github.com/Knatte18/quarry)
to look up which functions and types your code has.

When the agents write code or text, they follow the rules in [Scribe](https://github.com/Knatte18/scribe),
a plugin for Claude Code.

![You say what to do to the orch, the agent you mostly talk to.
The orch puts it on the board, the list of tasks, and lym, the program, starts a run per task.
Three runs, Task 1, Task 2 and Task 3, go side by side, each in a checkout, a copy of the code, of its own.
Agents write in each, and in Task 1 and Task 2 other agents review.
You can talk to a run's agent too:
in Task 1 an agent asks you first, and in Task 3 you write together with one.
The runs can send their tests to the gate farm, other machines of yours.
A task lands on main, your project, once its tests pass and any review is done.
You choose whether it goes through a pull request, which you comment on and approve, or straight in.](docs/architecture/figures/the-whole.svg)

## Start

- It runs on Linux only.
- There is no release: you build `lym` from a checkout.
- A task uses several times what one plain Claude Code session does, as [a study](docs/research/one-shot-comparison.md) measured.

You need Claude Code, Go, a C toolchain, git and tmux.

1. Follow [Getting started](docs/guides/getting-started.md) to build `lym` and set it up for your project.
   You then have a new folder, the hub, with a checkout of your project in it.
2. Run `lym s` in that checkout, `<hub>/<project>`. The orch starts in your terminal.
3. Ask the orch to set up your project's [language and tests](docs/languages/README.md).
   Until you do, tasks land without being tested by `lym`.
4. Tell the orch what you want done.

## How it works

The agents do not run the workflow themselves.
A program called **`lym`** does.
It decides what happens next, keeps track of every run, checks what the agents hand back and lands the changes.

The agents do the work that needs judgment, such as writing a plan or reviewing a change.
Each of them gets one narrow job.

- **Written plans.** A big task gets a plan, split into **cards**: small pieces of work for the agents to do.
  `lym` [checks the plan against your code](#code-lookup-with-quarry) before anyone starts writing.
- **Shared rules for writing.** The agents that write and the agents that review follow
  [the same rules](#writing-rules-from-scribe).
- **Fresh reviewers.** Each review round is done by new sessions, never by the one that did the work.
- **Separate checkouts.** Each task works in its own copy of the code.
  If two tasks touch the same code, the orch can make one wait for the other.
- **Runs that survive a crash.** Every step is recorded in git, so a stopped run continues where it was.
- **Tests on several machines.** The [gate farm](#your-machines-together) can run tests on your other machines.
- **Mail between machines.** The orch on one machine can write to the orch on another.

## Code lookup with Quarry

An agent that plans from memory can easily get a function name wrong.
[Quarry](https://github.com/Knatte18/quarry) reads the source code itself
and gives every function, type and method one exact name, such as `internal/shop#Cart.Add`.
It reads Go, C#, Python, TypeScript and Rust.

Quarry is built into `lym`. Once your project is set up for one of these languages, it is used in these steps:

- **Decisions.** Before the planning, an agent writes down what was decided.
  `lym` checks that the files it mentions exist and, in most of these languages, that the functions do too.
- **Planning.** The agent looks up names in Quarry and copies them into the plan.
- **Checking the plan.** `lym` rejects a card with a name that Quarry cannot find and the plan does not create.
- **Writing.** After each batch of cards, Quarry shows what was added, removed and renamed.
  If something was renamed, `lym` can update the cards that are left.
- **Landing.** If the tests fail in a Go project, `lym` tries to trace the failure back to the cards behind it.

Quarry is also a command-line tool and a Go library that you can use without LoomYard.

## Writing rules from Scribe

[Scribe](https://github.com/Knatte18/scribe) is a set of skills for Claude Code: rules the agents load before they start.
Nearly every agent in LoomYard uses it, from the orch to the one that describes the finished change:

- **Text.** Plans, reviews, change descriptions and replies to you should be short and clear.
- **Code.** There are rules for names, functions, errors and comments.
- **Tests.** Test what matters, with a few broad tests instead of many narrow ones.
- **Your language.** Go, C#, Python, TypeScript and Rust have their own rules for code and tests.
  The agents use them once your project is set up for the language.

Scribe is a plugin of its own, so you can use the same rules in any Claude Code session.

## Two repositories that move as one

LoomYard writes a lot down: decisions, plans, reviews and the state of each run.
None of this ends up in your project's branches.
It goes into a second repository, the **records repository**, which rides piggyback on your project.

![The records repository rides piggyback on your project.
Your project's repository holds the code or the text, on the branches main, task-1 and task-2.
The records repository holds decisions, plans, reviews and each run's state,
on a twin of main, a twin of task-1 and a twin of task-2.
Each branch LoomYard works on has a twin there, and the two are checked out side by side.
The records can also lie inside your project's repository,
out of sight of its branches and tags.](docs/architecture/figures/repositories.svg)

- **Every branch has a twin.** When LoomYard works on `task-1` in your project, the records have a matching branch.
- **Side by side.** The two are checked out next to each other, and `lym` treats them as one repository.
- **Prefer a single repository?** The records can live inside your project's own repository, under `refs/lym/`.
  They do not show up in GitHub's lists of branches and tags.

[Getting started](docs/guides/getting-started.md#3-make-a-hub) shows how to set up each of these.

## Who you talk to

You mostly talk to the orch, but some runs have an agent that talks to you directly.

![Mostly you talk to the orch, which is there across all runs:
it takes your tasks and questions, and brings you what needs you.
Sometimes you talk to an agent of a single run.
The interview agent asks you what the task should be, before any code; ask the orch for a task that interviews you.
The sampler agent makes the change together with you; ask the orch for a sampler task.
The pull request agent answers your comments and mends the work before it lands;
it comes when a task's pull request waits for you.](docs/architecture/figures/who-you-talk-to.svg)

[How a task runs](docs/guides/how-a-task-runs.md#who-you-talk-to) shows how to get each of these agents.

Your project's main branch has one orch.
A **beam**, a long-lived branch where several tasks land, can have its own.

## From a task to a landed change

You describe a task to the orch, and the orch puts it on the **board**, the project's task list.
When you say go, `lym` starts a **run**, which takes the task through fixed steps.
The run works on its own until it lands, stops or needs you.

By default, a single agent makes the change, without a plan, and fresh agents review it.
The example below shows the longest kind of run, where the decisions and a plan are written down first:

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
In a run like this, the decisions and the plan are reviewed by default too.
Each review goes in **review rounds**:

- A fresh reviewer looks for faults, and a fresh fixer corrects them.
- A **judge** says whether another round is needed. It reads the reviews, never the work itself.
- You set how many rounds there can be. By default, the code gets one round.
  If serious faults are left after the last round, `lym` asks the orch, which can order another.

[This figure](docs/architecture/README.md#the-review-rounds) shows how the rounds work.

When the tests pass and any review is done, the task lands, usually in one of two ways:

- **Through a pull request** on GitHub that you comment on and approve.
  This is the default on GitHub, except for tasks in a beam.
- **Straight into main**, or into the branch the task started from.
  You can choose this unless GitHub's rules require a pull request.

The orch never picks the longest kind of run itself.
For a big task, it uses several runs instead:
one settles the design, one splits the work into smaller tasks, and each of those gets its own run.
The different kinds of run are called [recipes](docs/guides/how-a-task-runs.md#recipes).

## How much it does without you

- **When a run stops,** `lym` and the orch sort out what they can. You get the rest.
- **You decide how much it does on its own.** Autonomy is off to begin with.
  `lym board policy levels` explains the levels.
  When you turn it on, bugs and improvements noted on the board become tasks and start without you.
  New features still need your yes.
- **You can set a goal.** You approve the goal, the checks that show when it is reached, and a budget.
  A group of tasks then works towards it.
  The board calls such a group a **project**, which is not the same as your project in git.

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

If you have more than one machine, you can link them and let them share the work.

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

- **The gate farm** can run your tests on other machines you choose.
  `lym` usually picks the machine it expects to finish first.
  It is off until you [set it up](docs/guides/gate-farm.md).
- **Mail between machines** goes over [the link between them](docs/guides/gate-farm.md#peers).
  If there is no link, or it is slow, the mail can go over [Slack](docs/guides/slack-app.md#pairing-two-machines).

You can also write to the orch from your phone, through Slack:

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

- **The hub view.** A [local web page](docs/guides/hub-view.md) shows the runs, the board and what is waiting for you.
  You can also use it to resume a run or start a task.
- **Only the tests you need.** In Go, .NET, Python, TypeScript and Rust,
  most test runs can skip the tests that a change does not affect.
  `lym` also limits how many test runs go at once, so the machine stays usable.
- **Regression checks.** Give `lym` a command that records what your program does, and turn the check on.
  It then compares before and after a change, and checks that only what should change has changed.
- **Beams.** Related tasks can land in a beam first, and then land together, usually on main.
- **Moving between machines.** Another of your machines can take over the work, including runs in progress.
- **Open sessions.** Every agent runs in a normal terminal session, so you can look in and write to it.
- **An orch that keeps going.** `lym` clears or shortens the orch's context before it fills up.

## Read more

- [How a task runs](docs/guides/how-a-task-runs.md): the steps, the recipes and what needs you.
- [The architecture in figures](docs/architecture/README.md), and [on one page](docs/architecture/overview.md):
  the parts, the principles and where things are stored.
- [The hub view](docs/guides/hub-view.md): your runs and tasks in the browser.
- [Moving a hub](docs/guides/moving-a-hub.md): giving a hub another place on your machine.
- [Languages](docs/languages/README.md): what LoomYard does for Go, .NET, Python, TypeScript and Rust, and for any other project.
- [Research](docs/research/README.md): studies with something left to do, and what was decided against.
- [contracts/](contracts/): the formats and the prompts.

## Lineage

LoomYard is built with LoomYard.
It grew out of [Millhouse](https://github.com/Knatte18/millhouse), a set of Claude Code skills and Python tools.
Millhouse was inspired by:

- [claude-code-plugins](https://github.com/motlin/claude-code-plugins) (Craig Motlin)
- Autoboard (Willie Tran), the largest inspiration; its repository has since been removed
- [Skills For Real Engineers](https://github.com/mattpocock/skills) (Matt Pocock)

LoomYard has since picked up more ideas:

- **A C# review rule**, from [energy-state-analyzer](https://github.com/cardamomcode/energy-state-analyzer) (Dag Brattli):
  look for arguments that are easy to swap by mistake.
- **The hub view**, from GitHub Actions, GitLab, LangSmith and Temporal.
- **Working towards a goal**, after reading about experiments at Anthropic, Cursor and others.

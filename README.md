# LoomYard

LoomYard is a multi-agent orchestration system for projects kept in git, software or text.
You say what you want done, and it takes the task from there to a finished change merged into your project.

You mostly talk to one agent, the orch, which oversees many others.
Each task gets agents of its own, which discuss, plan, write and review the change as the task needs,
and many tasks are worked on at once.

The agents are [Claude Code](https://claude.ai/code) sessions, and some of them can run on OpenAI Codex instead.
They work on code in any language, and on text with no code at all.
Go, .NET, Python, TypeScript and Rust [get more checks](docs/languages/README.md#another-language-or-no-code),
such as a plan's symbols looked up in the code.

![You say what to do to the orch, the agent you mostly talk to.
The orch puts it on the board, the list of tasks, and lym, the program, starts a run per task.
Three runs, Task 1, Task 2 and Task 3, go side by side, each in a checkout, a copy of the code, of its own.
Agents write in each, and in Task 1 and Task 2 other agents review.
You can talk to a run's agent too, when you choose it for the task:
in Task 1 an agent asks you first, and in Task 3 you write together with one.
The runs can send their tests to the gate farm, other machines of yours.
A task lands on main, your project, once its tests pass and any review is done.
You choose whether it goes through a pull request, which you comment on and approve, or straight in.](docs/architecture/figures/the-whole.svg)

## What you get

- **Many tasks at once.** Each task has its own copy of the code, so they do not disturb each other.
- **Reviews by fresh agents.** No agent reviews its own work.
- **A program in charge.** `lym` runs the steps and the tests; agents do what needs judgment.
- **Work that survives a crash.** A stopped run goes on from the step it had reached.
- **Tests spread over your machines.** The [gate farm](#your-machines-together) runs them where they finish first.
- **Mail between your machines.** The orchs, your main agents, write to each other over a direct link or Slack.

## Whom you talk to

![Mostly you talk to the orch, which is always there: it takes your tasks and questions, and brings you what needs you.
Sometimes you talk to an agent of a single run.
The interview agent asks you what the task should be, before any code; ask the orch for a task that interviews you.
The sampler agent makes the change together with you; ask the orch for a sampler task.
The pull request agent answers your comments and mends the work before it lands;
it comes when a task's pull request waits for you.](docs/architecture/figures/who-you-talk-to.svg)

[How a task runs](docs/guides/how-a-task-runs.md#whom-you-talk-to) tells how each is turned on.

## From a task to a landed change

![An example with an invented task, “Add export to CSV”, step by step.
You ask the orch, and an entry on the board says: let people save the report table as a CSV file.
An agent settles what to do, or asks you, and writes a decision record:
an Export button above the table, commas between fields, no Excel files now.
An agent plans three cards: write the table as CSV, add the button, test a field that holds a comma.
Agents write the code and its tests, one commit for each.
Fresh agents review: a quote mark inside a field breaks the row, which is mended with a test.
lym lands the change on main once the tests pass with main, with a text that says what changed and why.
It lands through a pull request you approve, or straight into main.
Between the steps lym checks what came out.](docs/architecture/figures/one-task.svg)

A task lands in one of two ways:

- **Through a pull request** on GitHub, which you comment on and approve. This is the default there.
- **Straight into its parent branch**, once its tests pass and any review is done.

Most tasks take a shorter way than the figure: [the recipes](docs/guides/how-a-task-runs.md#recipes).

## Your machines together

![A laptop and a desktop, each let in by you with lym peer join.
The laptop sends its test runs out, and the desktop runs tests for the others.
The link between them carries test runs and their results, mail between the orchs, your main agents,
and signed new versions of lym.
A work machine, which you let in too, has no way to the laptop of its own:
it reaches the desktop over SSH and the laptop through the desktop, which cannot read what passes.
Machines reach each other over the tailnet, a private network between your devices, over the local network, over SSH,
or through another of your machines once you allow it there.
A project's code stays on its machine until you set that hub, the project's folder there, to send it.](docs/architecture/figures/lymnet.svg)

- **The gate farm** runs your tests on whichever of your machines should finish first.
  It is off until you [set it up](docs/guides/gate-farm.md).
- **Mail between machines** goes over [the link](docs/guides/gate-farm.md#peers),
  or over [Slack](docs/guides/slack-app.md#pairing-two-machines) when there is none.

Slack also reaches you on your phone:

![An example with an invented task, in two parts.
When you are away from the desk, the orch, the agent you mostly talk to, asks you in Slack:
shall old reports get the Export button too?
You answer on your phone, yes, all of them, and the work goes on.
Each orch gets a channel of its own once you turn on its slack button.
What you write in the channel reaches the orch as if you sat at the machine.
Between two of your machines, mail between the orchs goes first over the link between the machines.
Slack carries it when there is no link, or when the link has not delivered it in two minutes,
and only once you have approved each machine for the other in Slack.](docs/architecture/figures/slack.svg)

## Start

1. Follow [Getting started](docs/guides/getting-started.md) to build `lym` and set it up for your project.
2. Run `lym s` in the project's folder. It starts the orch and opens its window.
3. Tell the orch what you want done. It takes it from there.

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

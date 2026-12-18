# LoomYard

LoomYard is a multi-agent orchestration system for software development.
It takes a task from a written request to a reviewed change merged into the project.
You talk to one agent, the orch, which oversees many others:
each task's run brings in agents of its own to discuss, plan, implement and review the change,
and many runs go at once.
The agents are Claude Code sessions by default.
A role's model setting can run it on OpenAI Codex instead, though some roles, the orch among them, need Claude Code.

LoomYard keeps the workflow in a program around the agents, not in their prompts.
At its core is **`lym`**, one Go binary.
It decides what happens next, keeps the state, manages the worktrees, lands the changes
and checks each agent's output files against fixed rules.
Agents do only the work that needs judgment, such as writing a plan or reviewing a diff, and each gets a narrow job.

- **Written plans.** A plan is a list of small cards that later steps read.
  `lym` rejects a card that names a function the code does not have, without saying it creates it.
- **Fresh reviewers.** Reviews run in fresh sessions, never in the session that wrote the work.
- **Resumable runs.** The steps of a run are fixed and recorded, so a crashed run resumes where it stopped.
- **Separate checkouts.** Each task works in its own git checkout.
  A task whose code overlaps a running one waits for it, through a dependency the orch sets on the board,
  and one that needs no discussion can write its plan while it waits.
- **Tracked state.** `lym` keeps each run's state in git, and the board shows where each task stands.

Since late September 2026, LoomYard has been developed with LoomYard, and many runs have landed.
The records of every one are public in [loomyard-weft](https://github.com/Knatte18/loomyard-weft).

## From a task to a landed commit

You describe a task to the **orch**, the Claude session you talk to.
The orch files it on the **board**, the project's task list, and you release it by telling the orch.
**Dobby**, a background program, then starts a **run**: one walk through the fixed steps of the task's **recipe**.
A released run works on its own until it lands, halts or waits for your approval of its pull request.

![You describe a task to the orch, which files it on the board; when you release it, dobby starts a run. The run goes through discussion, plan, implementation, code review, landing and cleanup, with lym checking the output between steps. The decision record, the plan and the diff each pass review rounds: a fresh reviewer, a fresh fixer, then a judge who decides whether another round is needed; a spent budget lets the run go on, grants one more round or halts it for the orch to decide.](docs/loomyard-run.svg)

The `tapestry` recipe, for a task big enough to need a discussion and a plan:

| Step | What happens |
|---|---|
| Start | Dobby makes the task's **worktree pair**: a git checkout of the project, and beside it a checkout of the **records repository** that holds LoomYard's files. |
| Discussion | An agent turns the board entry into a **decision record**, also called a sketch: scope, decisions taken, what is left out. An entry that already has an approved record skips this step. |
| Plan | An agent writes cards that name the code they touch by symbol. `lym` looks each symbol up in a syntax index of the real tree, so a plan naming a function that does not exist fails before any code is written. |
| Implementation | `lym` groups the cards into batches and gives each to a fresh agent, which moves to a stronger model when an attempt fails. `lym` runs each batch's tests, records its commits and tests the whole plan after the last one. The `arras.implementer` setting can pick `webster` instead, one session that forks an implementer per batch. |
| Code review | The run merges the parent branch into the task, so the review sees the change as it will land. A project with a regression check takes a baseline before implementation and checks the change against it. |
| Landing | An agent writes the change description, which becomes the landing commit's message. The task goes through a GitHub pull request or straight into its parent branch. Runs landing on one branch queue for its lock, and several can be tested together. |
| Cleanup | The worktree pair is torn down. The run's notes on what was hard or broken in LoomYard's own tooling go to dobby, which reflects over several runs' notes at once and files issues against LoomYard. |

The decision record, the plan and the final diff each pass **review rounds** before the run moves on.
A fresh reviewer reviews the artifact and a fresh fixer fixes what it found.
A **judge**, who reads the review and the earlier rounds but never the artifact,
decides whether another round is needed.
The reviewer, the fixer and the judge are never the session that wrote the artifact.
By default they are Claude sessions like the writer, though, so a review can share the writer's blind spots.

In the reviews of the decision record and of the code,
a finding that calls for a design decision goes to the run's orch,
and the run waits for its ruling.
Either review can also be set to ask the orch for findings of its own, with a deadline.
Each review has a budget of rounds, set by the task's run profile:
by default a `tapestry` task gets 2 for the decision record, 2 for the plan and 1 for the code.
When the budget is spent, the judge's tags on the open findings decide whether the run goes on,
takes one more round or halts.
A code review by default goes on with its open findings unless one of them is blocking.

At the end of each writing turn, `lym` checks the files the agent handed back.
A failed check goes back to be fixed, and the run does not move on until it passes.
After a set number of failed attempts the run halts.

A halt goes to the orch, which settles what it can and brings you the rest.
The `beam.autonomy` setting says how far it goes without you.
At `off`, the default, it brings you every halt it is not allowed to settle.
At `halts` it settles halts and run-level calls itself, and at `full` lym also turns notes into tasks.
What a level does not hand over, such as a run that keeps stopping at the same step, still comes to you.
`lym beam autonomy` prints what each level allows, and `beam.autonomy_cells` overrides single entries.

Each dobby also tells its orch of new notes to triage.
Below `full` the orch proposes tasks from them to you;
at `full` a triage agent makes tasks from them and releases them where the autonomy table and its rules allow;
a `feature` task stays yours.
At `full` each group of notes on one package becomes one task as soon as a line lists it, a lone note included,
and below `full` one proposal.
The triage agent leaves only a note that waits on another note out of these groups,
and a note waiting on a task becomes a task that carries that wait.
These settings decide which notes and when:
`beam.triage_cadence` is `immediate`, `batch` (the default) or `off`,
`beam.triage_types` names the type labels triage covers, `bug` by default, with enhancement added at `full`,
`beam.triage_quiet_min` is the minutes with no new note after which a batch goes,
`beam.triage_batch_min` is the most minutes a note waits before a batch lists it,
and `beam.triage_batch_count` is how many fresh notes send a batch at once.
Under every cadence but `off`, a note a run of profile `driver` files waits until that run lands, halts, pauses or is cancelled,
and a note the intake agent files waits until that agent concludes.
`beam.triage_batch_min` bounds both waits, and the filer's notes then reach triage together, at once.
At `full`, a later sweep also takes up notes these settings left out, so park a note to keep it unbuilt.
A feature note waits for you at every level.

By default a landing on a GitHub repository goes through a pull request,
and the run waits until you approve or merge it, whatever the autonomy.
An agent session in the task's window answers your comments meanwhile.
The `beam.pull_request` setting can instead be `off`, with no pull request unless GitHub's branch rules require one,
or `trail`, which squash-merges one at once with no review.

### Recipes

| Recipe | For |
|---|---|
| `tapestry` | A task big enough to need a discussion and a plan. |
| `darn` | A change one writer can make, test and commit; it replaces discussion, plan and implementation with one writer. |
| `arras` | A task whose decision record is already approved: the steps of `tapestry` after the discussion. |
| `motif` | Settling a design in a decision record, with no code. The entry is then a **Sketch**. |
| `raddle` | Splitting a Sketch into tasks, which are released to run. You approve the proposed split, or the orch does at `halts` and `full`. |
| `sampler` | A change you work out live with an agent, or a review of someone else's branch. |
| `hardener` | Running a module against throwaway hubs, or a project's own live tests or test command, round after round and fixing what breaks. |

A task with no recipe runs the hub's `board.default_recipe`, `darn` unless the hub changed it.
The recipe files are data, in [`contracts/recipes/`](contracts/recipes/).

## Main commands

You can ask the orch for most things, and these are the commands for doing them yourself.

| Command | What it does |
|---|---|
| `lym s` | Start the dobby and orch of the prime or beam worktree you are in and attach to the session, first taking over from another machine if one owns it. |
| `lym a` | Attach to this worktree's agent sessions. |
| `lym beam stop` | Take down a dobby and its orch; `--all` stops the whole hub on this machine. |
| `lym machine start` | After a reboot, bring back what this machine owns in its hubs. |
| `lym board open` | Open the board as a page in your browser. |
| `lym board list`, `upsert`, `set-status` | Read the board, file or change an entry, and release a task. |
| `lym beam status` | Show each dobby, the runs it drives and its orch. |
| `lym loom status`, `resume` | See where a task's run stands, and wake a halted one. |
| `lym loom circling accept`, `continue` | Settle a review that halted. |
| `lym loom pr-continue` | End a pull request's review, so the run merges it. |
| `lym loom autorun-approve` | From a host shell, let a run land the editor or direnv files that run on open, such as `.vscode/tasks.json` or `.envrc`, as they stand. |
| `lym review` | Review a branch or a pull request with an agent, in a worktree and a session of its own. |
| `lym p`, `lym r` | Pause the hub's agent and network work, and resume it. |
| `lym config` | Show and change settings. |
| `lym report` | Report on landed runs, such as their `cost`, `timing` and gate `fixers`. |

[`docs/getting-started.md`](docs/getting-started.md) walks through the first task,
and `lym help index` lists every command meant for you.

## Beyond the run

- **Mechanical gates.** Tests run in tiers the project declares, and a pool of slots limits how many run at once.
  With `gate.scoper` set, most test runs cover only the code a change reaches,
  in Go, .NET, Python and TypeScript projects.
  A [gate farm](docs/gate-farm.md) can run tiers on a second machine over SSH.
  A project can add a regression check: a baseline is captured before the change,
  an agent writes down which values the task may change, and the result is checked against both.
- **Lens reviews in forks.** The discussion and plan writers, first-round reviewers and review fixers hand each lens,
  a focus such as missing tests, to a forked subagent.
  A fork inherits its parent's context and prompt cache, so it starts without re-reading what the parent read,
  and a lens costs far less than a new review.
- **Parallel tasks, beams and machines.** Tasks run in parallel.
  A project on the board can become a **beam**, a long-lived branch its tasks land into and that lands as one unit.
  A new beam is root-driven: the prime's orch and dobby drive its tasks.
  `lym adopt <beam>` makes it self-driven, with an orch and a dobby of its own,
  and `lym beam root-drive <beam>` hands it back to the orch and dobby above it.
  A run's state is pushed with the records repository.
  Each board entry has one owner machine, and `lym adopt` takes a beam, or the prime's work,
  and its runs over from another of your machines.
  A task's `account` field picks the Claude account its sessions run under:
  `auto`, or a letter that each machine maps to one of its registered accounts.
  A task without one inherits the setting up its project chain.
- **Interactive sessions.** Every agent runs in an interactive terminal session, in
  [Claude Code](https://claude.ai/code) or Codex; attach with `lym reed attach`, or open a worktree with `lym ide`.
- **Messaging through hooks.** `creel`, the hub's message service,
  delivers messages from the orch, other agents and `lym` into running sessions through their hooks.
- **A long-lived orch.** A watcher clears or compacts the orch's context before the window fills.
- **Away from the desk.** A [Slack relay](docs/slack-app.md) carries messages between you and the orchs.
  On Linux, `lym hibernate request` suspends the machine to disk once every session is safely paused.

### Permissions and confinement

Every Claude Code session `lym` starts runs with bypass permissions.
A Codex session asks for no approval either, and its writes are bounded only where Codex's own sandbox can start.
`lym` belongs on a machine you will hand to its agents.

One confinement is under construction.
The `shuttle.tenting` setting runs each agent session, and the code `lym` runs in a worktree, inside tenter,
under a policy you install in the hub and approve with `lym tenter approve`.
It is off by default, is for Linux, and is applied by tenter, a module of its own that lym is built with.

It is not supported yet, and tenter has not been proven on a live hub.
Leave `shuttle.tenting` off until this section says otherwise.

On a Linux that restricts user namespaces through AppArmor,
boot such a hub from a Konsole window, not a VS Code terminal,
whose AppArmor label grants agents user namespaces.
Codex's sandbox then cannot start there.

## Open data

[loomyard-weft](https://github.com/Knatte18/loomyard-weft), LoomYard's own records repository, is public.
Every run since late September 2026 can be read artifact by artifact:

- **The board.** The `main` branch is the task board, and its
  [README](https://github.com/Knatte18/loomyard-weft/blob/main/README.md) shows where each run stands.
- **Finished runs.** A [tag](https://github.com/Knatte18/loomyard-weft/tags) named for the task keeps the whole run:
  the decision record, the plan's cards, each review round and the change description.
  [`archive/driver-arbiter`](https://github.com/Knatte18/loomyard-weft/tree/archive/driver-arbiter/c1dbcb49a0f5) is one.
  A cancelled or removed run is tagged too.
- **Runs in flight.** Each running task has its own [records branch](https://github.com/Knatte18/loomyard-weft/branches).

## One repository or two

A hub's records can live in a second repository, as above, or in the project's own repository.
In that one-repository layout, the records and the board sit under origin's `refs/lym/`,
which GitHub's branch and tag lists do not show.
[`docs/getting-started.md`](docs/getting-started.md) tells how to make one and lists its hazards.

## Names at a glance

| Name | Meaning |
|---|---|
| hub | the directory that holds one project's worktrees and records |
| worktree | a separate git checkout; each task gets its own |
| prime | the worktree on the project's main branch |
| records repository | where LoomYard's files for each worktree live: a second git repository, or `refs/lym/` in the project's own |
| worktree pair | a worktree and its sibling in the records repository |
| board | the hub's list of tasks, notes and projects |
| recipe | the list of steps a task's run walks |
| run | one task's walk from its board entry to a landed commit |
| decision record | what a task is to do: scope, decisions taken, what is left out; also called a sketch |
| plan cards | the units of a plan, each naming the code it touches |
| review round | a fresh reviewer and a fresh fixer on a written artifact, then the judge |
| judge | the session that decides whether another review round is needed |
| lens | one focus a reviewer hands a forked subagent |
| beam | a long-lived branch that tasks fork from and land into |
| dobby | the background program that starts and drives runs; one for the prime and one per self-driven beam |
| orch | the Claude session you talk to, which runs the hub with you; one for the prime and one per self-driven beam |
| creel | the hub's message service between sessions |
| lym | the one binary behind all of it |

Command groups such as `lym batten` and `lym reed` take their names from weaving.
Everything is driven through `lym`, whose [Cobra](https://github.com/spf13/cobra) command tree lists itself through `--help`.

## Where to read more

- [`docs/getting-started.md`](docs/getting-started.md): build `lym`, make a hub and start working.
- [`docs/overview.md`](docs/overview.md): the architecture, the full vocabulary,
  hub and worktree geometry, the board and the package map.
- [`docs/benchmarks/`](docs/benchmarks/): measurements of LoomYard's test suite, daemons and models.
- [`docs/research/`](docs/research/README.md): studies of LoomYard's own runs and of other projects, indexed by topic.
- [`PATTERN.md`](PATTERN.md): the structural rules of the code, most of them enforced by tests.
- [`contracts/`](contracts/): the recipes, the on-disk format specs and the prompts every agent reads.
- Setting up a hub by language: [.NET](docs/dotnet-hub.md), [Python](docs/python-hub.md), [TypeScript](docs/typescript-hub.md), [Rust](docs/rust-hub.md).
- [`plugins/ly/skills/`](plugins/ly/skills/INDEX.md): the Claude Code plugin's skills, such as the one for the board.
- [scribe](https://github.com/Knatte18/scribe): the plugin with the shared writing and code conventions the agents follow.
- Each package's `doc.go`: the durable detail of that package.

## Lineage

LoomYard grew out of [Millhouse](https://github.com/Knatte18/millhouse),
a set of Claude Code skills and Python tools for running parallel Claude Code sessions,
and it has since grown well beyond it.
Millhouse drew on:

- [claude-code-plugins](https://github.com/motlin/claude-code-plugins) (Craig Motlin)
- Autoboard (Willie Tran), the largest inspiration; its repository has since been removed
- [skills](https://github.com/mattpocock/skills) (Matt Pocock)

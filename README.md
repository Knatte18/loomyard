# LoomYard

LoomYard is a multi-agent orchestration system for projects kept in git, software or text.
It takes a task from a written request to a reviewed change merged into the project.
It works on code in any language, and on text with no code at all.
Go, .NET, Python, TypeScript and Rust [get more checks](docs/languages/README.md#another-language-or-no-code),
such as a plan's symbols looked up in the code.
You talk to one agent, the orch, which oversees many others.
Each task's run brings in agents of its own to discuss, plan, implement and review the change,
and many runs go at once.
The agents are Claude Code sessions by default.
A role's model setting can run it on OpenAI Codex instead, though some roles, the orch among them, need Claude Code.

![You say what to do to the orch, the agent you talk to.
The orch puts it on the board, the list of tasks, and lym, the program, starts a run per task.
Many runs go side by side, each in a checkout, a copy of the code, of its own, where agents plan, write and review.
The runs can send their tests to the gate farm, other machines of yours.
Each task lands on main, your project, once it is reviewed and its tests pass.
On GitHub you approve each landing first, unless you turn that off.](docs/architecture/figures/the-whole.svg)

[The architecture of LoomYard](docs/architecture/README.md) shows the rest in figures.

LoomYard keeps the workflow in a program around the agents, not in their prompts.
That program is **`lym`**, one Go binary.
It decides what happens next, keeps the state, manages the worktrees, lands the changes
and checks each agent's output files against fixed rules.
Agents do only the work that needs judgment, such as writing a plan or reviewing a diff, and each gets a narrow job.

- **Written plans.** A plan is a list of small cards that later steps read.
  In the languages `lym` can index, it rejects a card that names a function the code does not have,
  without saying it creates it.
- **Fresh reviewers.** Reviews run in fresh sessions, never in the session that wrote the work.
- **Resumable runs.** The steps of a run are fixed and recorded, so a crashed run resumes where it stopped.
- **Separate checkouts.** Each task works in its own git checkout.
  A task whose code overlaps a running one waits for it, through a dependency the orch sets on the board.
- **A distributed gate farm.** A run's test tiers can go to your other machines,
  and each usually goes where it is expected to finish first.
- **Mail across machines.** The orchs on your machines can write to each other, over a peer link or through Slack.
- **Tracked state.** `lym` keeps each run's state in git, and the board shows where each task stands.

LoomYard is developed with LoomYard.

## From a task to a landed commit

You describe a task to the **orch**, the Claude session you talk to.
The orch files it on the **board**, the project's task list, and you release it by telling the orch.
**Dobby**, a background program, then starts a **run**: one walk through the fixed steps of the task's **recipe**.
A released run works on its own until it lands, halts or waits for your approval of its pull request.

A figure follows [one task from start to landing](docs/architecture/README.md#one-task-from-start-to-landing),
with what comes out of each step.

The `tapestry` recipe shows every step in one run.
The orch files most work under shorter [recipes](#recipes).

| Step | What happens |
|---|---|
| Start | Dobby makes the task's **worktree pair**: a git checkout of the project, and beside it a checkout of the **records repository** that holds LoomYard's files. |
| Discussion | An agent turns the board entry into a **decision record**: scope, decisions taken, what is left out. An entry that already has an approved record skips this step. |
| Plan | An agent writes cards that name the code they touch by symbol. `lym` looks each symbol up in a syntax index of the real tree, so a wrong name fails before any code is written. |
| Implementation | `lym` groups the cards into batches and gives each to a fresh agent, which moves to a stronger model when an attempt fails. `lym` runs each batch's tests, records its commits and tests the whole plan after the last one. |
| Code review | The task's diff is reviewed. A project with a regression check takes a baseline before implementation and checks the change against it. |
| Landing | An agent writes the change description, which becomes the landing commit's message. The parent branch is merged in and the result tested. The task goes through a GitHub pull request or straight into its parent branch, and runs landing on one branch queue for its lock. |
| Cleanup | The worktree pair is torn down. The run's notes on what was hard or broken in LoomYard's own tooling stay in its records, unless you let agents [report them to LoomYard](#reports-to-loomyard). |

The decision record, the plan and the final diff each pass **review rounds** before the run moves on.
A fresh reviewer reviews the artifact and a fresh fixer fixes what it found.
A **judge**, who reads the review and the earlier rounds but never the artifact,
decides whether another round is needed.
The reviewer, the fixer and the judge are never the session that wrote the artifact.
By default all three are Claude sessions like the writer, so a review can share the writer's blind spots.

In the reviews of the decision record and of the code,
a finding that calls for a design decision goes to the run's orch,
and the run waits for its ruling.
The task's run profile sets each review's budget of rounds.
When the budget is spent, the judge's tags on the open findings decide whether the run goes on,
takes one more round or halts.

At the end of each writing turn, `lym` checks the files the agent handed back.
A failed check goes back to be fixed, and after a set number of failed attempts the run halts.

### How much it does without you

A halt goes to the orch, which settles what it can and brings you the rest.
With the `beam.autonomy` setting off, the default, it settles halts and run-level calls itself,
and with it on, `lym` also turns notes into tasks.
What a level does not hand over, such as ending a pull request's review or a step only you can take, still comes to you.
`lym beam autonomy` prints what each level allows,
and [Autonomy](docs/architecture/overview.md#autonomy) tells how to change it and which notes are triaged when.
A feature note waits for you, unless it belongs to a project whose goal you have approved.

By default a landing on a GitHub repository goes through a pull request,
and the run waits until you approve or merge it, whatever the autonomy.
An agent session in the task's window answers your comments meanwhile.
The `beam.pull_request` setting changes this, and a new beam starts with it off.

A project can also state a **goal**, with checks that tell when it is reached and a budget of work.
Once you approve it with `lym board approve-goal`,
`lym beam start-goal` lets the project work by itself towards the goal, at the level you chose.
`lym board policy goal` prints the rules.

An **action** is a board entry that runs a script of the hub's, such as a deploy,
once the entries it waits on are done.
A script can require your release first, and `lym action stop` ends a running one.

### Reports to LoomYard

Agents notice bugs in `lym` itself.
The hub's `selfreport.agent_issues` setting decides what becomes of them:

| Value | What is sent, and where |
|---|---|
| `off` | The default. No agent files an issue, and nothing is sent. |
| `ask` | Each report becomes a note for you on the hub's own board, with the exact title and text and the command that files it. The note is pushed with the board to the hub's records repository, which in a one-repository hub is the project's own repository. Nothing goes to LoomYard before you run that command. |
| `send` | Agents file issues at once on LoomYard's public GitHub repository, with your GitHub token and no approval. An issue can quote `lym`'s output. |

A report that holds a known form of secret, a home path, your login name or a name of your repository or board is refused.
Private content in plain words is kept out only by the rule agents are told to follow, which `lym selfreport content-rule` prints.

With `ask` or `send`, dobby also starts an agent now and then that reads the notes of several finished runs and reports what they show.
Change the value from the hub's prime worktree, such as with `lym config selfreport --set agent_issues=ask`.

### Recipes

| Recipe | For |
|---|---|
| `tapestry` | A task big enough to need a discussion and a plan. |
| `darn` | A change one writer can make, test and commit; it replaces discussion, plan and implementation with one writer. With the profile `groundwork` it studies whether something can and should be built instead: it lands no code, and its report becomes the entry, a **dossier**. |
| `arras` | A task whose decision record is already approved: the steps of `tapestry` after the discussion. |
| `motif` | Settling a design in a decision record, with no code. The entry is then a **Sketch**. |
| `raddle` | Splitting a Sketch into tasks, which are released to run. The run's parent approves the proposed split, unless `loom.raddle.auto_approve` is on. |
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
| `lym view open` | Open the [hub view](docs/guides/hub-view.md) in your browser; `lym board open` opens it on the board. |
| `lym board list`, `upsert`, `set-status` | Read the board, file or change an entry, and release a task. |
| `lym beam status` | Show each dobby, the runs it drives and its orch. |
| `lym loom status`, `resume` | See where a task's run stands, and wake a halted one. |
| `lym loom circling accept`, `continue` | Settle a review that halted. |
| `lym loom pr-continue` | End a pull request's review, so the run merges it. |
| `lym loom autorun-approve` | From a host shell, let a run land the editor or direnv files that run on open, such as `.vscode/tasks.json` or `.envrc`, as they stand. |
| `lym review` | Review a branch or a pull request with an agent, in a worktree and a session of its own. |
| `lym rewrite new` | File a draft task that rewrites the repository's comments and docs with you. |
| `lym p`, `lym r` | Pause the hub's agent and network work, and resume it. |
| `lym peer join` | Opt this machine in to share work with your other machines, or link it with one. |
| `lym config` | Show and change settings. |
| `lym report` | Report on landed runs, such as their `cost`, `timing` and gate `fixers`. |

[`docs/guides/getting-started.md`](docs/guides/getting-started.md) walks through the first task.
`lym help index` lists the operator commands,
and `--audience role` lists the commands agents run, a few of which you may run too.

## Across your machines

Machines you opt in with `lym peer join` become [peers](docs/guides/gate-farm.md#peers),
linked on your tailnet, over your local network, over SSH or through another peer.
They also pass on [signed releases](docs/guides/gate-farm.md#releases-over-the-peer-links) of `lym`.
A figure shows [your machines together](docs/architecture/README.md#lymnet-your-machines-together).

### The gate farm

A hub can spread its test runs over several machines.
Each run of a test tier goes to this machine or to a peer that runs tests for it,
usually the one expected to finish it first, and by default it stays here when no such peer is connected.
`lym` sends the code, without its git history, and the language toolchains the peer lacks.

Run `lym peer join --farm-for all` on each Linux or WSL2 machine that is to run tests,
and `lym peer join --send` on the hub's machine.
Then `lym config gate --set farm.enabled=true` lets one hub's code leave the machine; it is off by default.
[`docs/guides/gate-farm.md`](docs/guides/gate-farm.md) has the whole setup.

### Mail between machines

An orch can write to the orchs of another machine in two ways:

- **A peer link** needs no Slack.
  The mail counts as untrusted data until the receiving machine names the sender with `lym peer join --trust-orch`.
- **The Slack relay** needs no peer link. Each machine has its own Slack app,
  and you [pair two machines](docs/guides/slack-app.md#pairing-two-machines) by typing `%lym approve` in a channel of each.
  Mail from an approved machine's orch is trusted.

With both in place the link goes first, and the relay takes what the link has not delivered after two minutes.
A figure shows [what Slack carries](docs/architecture/README.md#slack), to your phone and between machines.

## Beyond the run

- **Mechanical gates.** Tests run in tiers the project declares, and a pool of slots limits how many run at once.
  With the project's languages listed in `gate.languages`, most test runs cover only the code a change reaches.
  A project can add a regression check: a baseline is captured before the change,
  an agent writes down which values the task may change, and the result is checked against both.
- **The hub view.** A local web page shows every hub on the machine: what waits for you, the runs and the board.
  You can act from it, such as resume a run or release a task.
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
  Each board entry has one owner machine,
  and `lym adopt` takes a beam, or the prime's work, and its runs over from another of your machines.
  A task can also pick the Claude account its sessions run under.
- **Interactive sessions.** Every agent runs in an interactive terminal session,
  in [Claude Code](https://claude.ai/code) or Codex.
  Attach with `lym reed attach`, or open a worktree with `lym ide`.
- **Messaging through hooks.** `creel`, the hub's message service,
  delivers messages from the orch, other agents and `lym` into running sessions through their hooks.
- **A long-lived orch.** A watcher clears or compacts the orch's context before the window fills.
- **Away from the desk.** A [Slack relay](docs/guides/slack-app.md) carries messages between you and the orchs.
  On Linux, `lym hibernate request` suspends the machine to disk once every session is safely paused.

### Permissions and confinement

Every Claude Code session `lym` starts runs with bypass permissions.
A Codex session asks for no approval either,
and its writes are bounded only where Codex's own sandbox can start.
`lym` belongs on a machine you will hand to its agents.
The [threat model](docs/security.md) says what it defends against and what it does not.

On a Linux that restricts user namespaces through AppArmor,
boot a hub from a Konsole window, not a VS Code terminal,
whose AppArmor label grants agents user namespaces.
Codex's sandbox then cannot start there, and by default its sessions run without one.

## One repository or two

A hub's records can live in a second repository or in the project's own repository.
In that one-repository layout, the records and the board sit under origin's `refs/lym/`,
which GitHub's branch and tag lists do not show.
[`docs/guides/getting-started.md`](docs/guides/getting-started.md) tells how to make one and lists its hazards.

## Names at a glance

| Name | Meaning |
|---|---|
| hub | the directory that holds one project's worktrees and records |
| worktree | a separate git checkout; each task gets its own |
| prime | the worktree on the project's main branch |
| records repository | where LoomYard's files for each worktree live: a second git repository, or `refs/lym/` in the project's own |
| worktree pair | a worktree and its sibling in the records repository |
| board | the hub's list of tasks, notes, projects and actions |
| recipe | the list of steps a task's run walks |
| run | one task's walk from its board entry to its end, usually a landed commit |
| decision record | what a task is to do: scope, decisions taken, what is left out |
| plan cards | the units of a plan, each naming the code it touches |
| review round | a fresh reviewer and a fresh fixer on a written artifact, then the judge |
| judge | the session that decides whether another review round is needed |
| lens | one focus a reviewer hands a forked subagent |
| beam | a long-lived branch that tasks fork from and land into |
| dobby | the background program that starts and drives runs; one for the prime and one per self-driven beam |
| orch | the Claude session you talk to, which runs the hub with you; one for the prime and one per self-driven beam |
| creel | the hub's message service between sessions |
| peer | another machine linked with this one |
| gate farm | the peers that run a hub's test tiers |
| lym | the one binary behind all of it |

Command groups such as `lym batten` and `lym reed` take their names from weaving.
The [Cobra](https://github.com/spf13/cobra) command tree of `lym` lists itself through `--help`.

## Where to read more

- [`docs/guides/getting-started.md`](docs/guides/getting-started.md): build `lym`, make a hub and start working.
- [`docs/architecture/README.md`](docs/architecture/README.md): the architecture in figures.
- [`docs/architecture/overview.md`](docs/architecture/overview.md): the principles, the full vocabulary,
  hub and worktree geometry, the board and the package map.
- [`docs/guides/hub-view.md`](docs/guides/hub-view.md), [`docs/guides/gate-farm.md`](docs/guides/gate-farm.md)
  and [`docs/security.md`](docs/security.md): the hub view, linked machines and the threat model.
- [`docs/benchmarks/`](docs/benchmarks/): measurements of LoomYard's test suite, daemons and models.
- [`docs/research/`](docs/research/README.md): studies of LoomYard's own runs and of other projects, indexed by topic.
- [`PATTERN.md`](PATTERN.md): the structural rules of the code, most of them enforced by tests.
- [`contracts/`](contracts/): the recipes, the on-disk format specs and the prompts every agent reads.
- [`docs/languages/README.md`](docs/languages/README.md): what `lym` adds for Go, .NET, Python, TypeScript and Rust,
  and [what a project in another language or with no code gets](docs/languages/README.md#another-language-or-no-code).
  Four of the five have a guide of their own to setting up a hub:
  [.NET](docs/languages/dotnet-hub.md), [Python](docs/languages/python-hub.md),
  [TypeScript](docs/languages/typescript-hub.md) and [Rust](docs/languages/rust-hub.md).
- [`plugins/ly/skills/`](plugins/ly/skills/INDEX.md): the Claude Code plugin's skills, such as the one for the board.
- [scribe](https://github.com/Knatte18/scribe): the plugin with the shared writing and code conventions the agents follow.
- Each package's `doc.go`: the durable detail of that package.

## Lineage

LoomYard grew out of [Millhouse](https://github.com/Knatte18/millhouse),
a set of Claude Code skills and Python tools for running parallel Claude Code sessions.
Millhouse drew on:

- [claude-code-plugins](https://github.com/motlin/claude-code-plugins) (Craig Motlin)
- Autoboard (Willie Tran), the largest inspiration; its repository has since been removed
- [skills](https://github.com/mattpocock/skills) (Matt Pocock)

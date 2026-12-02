# LoomYard

LoomYard is a multi-agent orchestration system for software development.
It takes a task from a written request to a reviewed change merged into the project.
You talk to one agent, the orch, which oversees many others:
each task's run brings in agents of its own to discuss, plan, implement and review the change,
and many runs go at once.
The agents are Claude Code sessions by default, and a role's model setting can run it on OpenAI Codex instead.

LoomYard keeps the workflow in a program around the agents, not in their prompts.
At its core is **`lym`**, one Go binary.
It decides what happens next, keeps the state, runs git and checks each agent's output files against fixed rules.
Agents do only the work that needs judgment, such as writing a plan or reviewing a diff, and each gets a narrow job.

- **Written plans.** A plan is a list of small cards that later steps read.
  `lym` rejects a card that names a function the code does not have, without saying it creates it.
- **Fresh reviewers.** Reviews run in fresh sessions, never in the session that wrote the work.
- **Resumable runs.** The steps of a run are fixed and recorded, so a crashed run resumes where it stopped.
- **Separate checkouts.** Each task works in its own git checkout.
  A task whose code overlaps a running one waits for it, through a dependency the orch sets on the board.
- **Tracked state.** `lym` keeps each run's state in git, and the board shows where each task stands.

Since late September 2026, LoomYard has been developed with LoomYard, and many runs have landed.
The records of every one are public in [loomyard-weft](https://github.com/Knatte18/loomyard-weft).

## From a task to a landed commit

You describe a task to the **orch**, the Claude session you talk to.
The orch files it on the **board**, the project's task list, and you release it by telling the orch.
**Dobby**, a background program, then starts a **run**: one walk through the fixed steps of the task's **recipe**.
A released run works on its own until it lands, halts or waits for your approval of its pull request.

![You describe a task to the orch, which files it on the board; when you release it, dobby starts a run. The run goes through discussion, plan, implementation, code review, landing and cleanup, with lym checking the output between steps. The decision record, the plan and the diff each pass review rounds: a fresh reviewer, a fresh fixer, then a judge who decides whether another round is needed; a spent budget either lets the run go on or halts it for the orch to decide.](docs/loomyard-run.svg)

The `tapestry` recipe, for a task big enough to need a discussion and a plan:

| Step | What happens |
|---|---|
| Start | Dobby makes the task's **worktree pair**: a git checkout of the project, and beside it a checkout of the **records repository** that holds LoomYard's files. |
| Discussion | An agent turns the board entry into a **decision record**, also called a sketch: scope, decisions taken, what is left out. |
| Plan | An agent writes cards that name the code they touch by symbol. `lym` looks each symbol up in a syntax index of the real tree, so a plan naming a function that does not exist fails before any code is written. |
| Implementation | `lym` groups the cards into batches. One agent reads the plan once and forks an implementer per batch; `lym` runs each batch's tests and records its commits. |
| Code review | The run merges the parent branch into the task, so the review sees the change as it will land. A project with a regression check compares the change against its baseline here. |
| Landing | An agent writes the change description, which becomes the landing commit's message. The task goes through a GitHub pull request or straight into its parent branch, and a lock on that branch keeps landings apart. |
| Cleanup | An agent files what was hard or broken in LoomYard's own tooling as issues against LoomYard. The worktree pair is torn down. |

The decision record, the plan and the final diff each pass **review rounds** before the run moves on.
A fresh reviewer reviews the artifact and a fresh fixer fixes what it found.
A **judge**, who reads the review and the earlier rounds but never the artifact, decides whether another round is needed.
The review of a decision record or of code can be set to ask the run's orch for findings too, with a deadline.
The reviewer, the fixer and the judge are never the session that wrote the artifact.
By default they are Claude sessions like the writer, though, so a review can share the writer's blind spots.
Each review has a budget of rounds, by default 2 for the decision record, 3 for the plan and 1 for the code.
When the budget is spent, the judge's tags on the open findings decide whether the run goes on or halts.
A code review by default goes on with its open findings unless one of them is blocking.

At the end of each writing turn, `lym` checks the files the agent handed back.
A failed check goes back to be fixed, and the run does not move on until it passes.
After a set number of failed attempts the run halts.

A halt goes to the orch, which settles what it can and brings you the rest.
The `beam.autonomy` setting says how far it settles halts without you.

By default a landing on a GitHub repository goes through a pull request,
and the run waits until you approve or merge it, whatever the autonomy.
An agent session in the task's window answers your comments meanwhile.
The `beam.pull_request` setting turns the pull request off or merges it at once,
though GitHub's own branch rules still apply.

### Recipes

| Recipe | For |
|---|---|
| `tapestry` | A task big enough to need a discussion and a plan. |
| `darn` | A change one writer can make, test and commit; it replaces discussion, plan and implementation with one writer. |
| `jacquard` | A task whose decision record is already approved: the steps of `tapestry` after the discussion. |
| `motif` | Settling a design in a decision record, with no code. The entry is then a **Sketch**. |
| `raddle` | Splitting a Sketch into tasks on the board, after you approve the proposed split. |
| `sampler` | A change you work out live with an agent. |
| `hardener` | Running a module against throwaway hubs round after round and fixing what breaks. |

A task with no recipe runs the hub's default, `darn` unless the hub changed it.
The recipe files are data, in [`contracts/recipes/`](contracts/recipes/).

## Main commands

You can ask the orch for most things, and these are the commands for doing them yourself.

| Command | What it does |
|---|---|
| `lym s` | Start the prime's dobby and orch and attach to the session, first taking over from another machine if one owns it. |
| `lym a` | Attach to this worktree's agent sessions. |
| `lym board open` | Open the board as a page in your browser. |
| `lym board list`, `upsert`, `set-status` | Read the board, file or change an entry, and release a task. |
| `lym beam status` | Show each dobby, the runs it drives and its orch. |
| `lym loom status`, `resume` | See where a task's run stands, and wake a halted one. |
| `lym loom circling accept`, `continue` | Settle a review that halted. |
| `lym loom pr-continue` | End a pull request's review, so the run merges it. |
| `lym p`, `lym r` | Pause the hub's agent and network work, and resume it. |
| `lym config` | Show and change settings. |
| `lym report cost`, `timing`, `fixers` | See what landed runs cost, where their time went and how their gate fixers fared. |

[`docs/getting-started.md`](docs/getting-started.md) walks through the first task,
and `lym help index` lists every command meant for you.

## Beyond the run

- **Mechanical gates.** Tests run in tiers the project declares, mostly over only the code a change reaches,
  and a pool of slots limits how many run at once.
  A project can add a regression check: a baseline is captured before the change,
  an agent writes down which values the task may change, and the result is checked against both.
  Selecting tests by what a change reaches works for Go and .NET projects today.
- **Lens reviews in forks.** Writers and reviewers alike hand each lens, a focus such as missing tests, to a forked subagent.
  A fork inherits its parent's context and prompt cache, so it starts without re-reading what the parent read,
  and a lens costs far less than a new review.
- **Parallel tasks, beams and machines.** Tasks run in parallel.
  A project on the board can become a **beam**, a long-lived branch its tasks land into and that lands as one unit.
  A run's state is pushed with the records repository.
  Each board entry has one owner machine, and `lym adopt` takes a beam, or the prime's work,
  and its runs over from another of your machines.
  An entry's `account` field holds the Claude account its sessions run under: `auto` or a hub letter.
  An older build's `default` reads as `auto`, and its account number 1 to 26 as the letter at that position.
  An entry without one inherits it up its project chain.
- **Interactive sessions.** Every agent runs in an interactive terminal session, in
  [Claude Code](https://claude.ai/code) or Codex; attach with `lym reed attach`, or open a worktree with `lym ide`.
- **Messaging through hooks.** `creel`, the hub's message service, delivers messages from the orch, other agents and `lym`
  into running sessions through their hooks.
- **A long-lived orch.** A watcher clears or compacts the orch's context before the window fills.
- **Away from the desk.** A [Slack relay](docs/slack-app.md) carries messages between you and the orchs.
  On Linux, `lym hibernate request` suspends the machine to disk once every session is safely paused.

## Measurements from its own runs

Every run leaves its transcripts, review rounds and token usage behind,
and changes to LoomYard's settings are proposed from measurements of them.
[`docs/research/`](docs/research/) holds those measurements, each made by an agent as a task of its own.
A person, not an agent, decides which recommendations to adopt.

The samples are small, often under ten runs per arm, and mostly from LoomYard itself.
In the review studies the writing agent grades each finding as real or noise, so the grades are an agent's judgment.
A gating finding below is a blocking or medium one of the kind the judge acts on.

| Question | Sample | Finding | Recommendation | Status |
|---|---|---|---|---|
| [What do later review rounds find?](docs/research/burler/review-setup-audit-2026-10-28/report.md) | 8 landed runs with discussion and plan reviews | In later discussion rounds, 92 of the 94 findings that could be traced concerned text the previous fixer had changed; 37 more could not be traced. Gating findings per round fell from 8.4 to 2.3 between discussion rounds 1 and 3, and from 5.9 to 2.1 between plan rounds 1 and 2. | Review later rounds only as the delta the fixer changed | Not yet decided |
| [Can the fixers run on Sonnet instead of Opus?](docs/research/burler/fixers-on-sonnet-2026-11-03/report.md) | 2 runs per model on one plan and one decision record | Every run, on either model, fixed all 9 plan findings. Over two runs on the decision record, Opus fixed 28 of 30 findings and Sonnet 25 of 30, a gap within noise at two runs. | Plan fixer on Sonnet; decision-record fixer stays on Opus until a larger test | Not yet decided |
| [Do larger implementation batches cost more?](docs/research/webster/batch-budget/batch-budget-trial-2026-11-01/report.md) | Runs with wider batches against earlier runs, not randomized | No sign of a higher cost: the median cost per card was $1.13 over 9 runs with wider batches against $1.15 over 51 earlier runs, and $1.13 against $1.50 on runs of 10 cards or more (6 runs against 18). Every batch finished. | Make wider batches the default | Adopted |
| [Can a coverage map select the gate's tests and find redundant ones?](docs/research/speed/coverage-map-pilot-2026-11-12/report.md) | 1 package of 34 tests; 2 landed commits | A map built in 34.3 s, and the full set was estimated at 45 to 165 minutes on one gate slot; the hub's own pass took 44. The selector never left out a test that covers the change: it chose no test for one commit and the whole package for the other, where 6 of 34 sufficed. Of 30 judged tests, 2 were redundancy candidates, and neither was redundant on a read, since coverage cannot see assertions. | Use the map to scope the gate; read each redundancy candidate by hand before cutting | Declined; the maps were removed |
| [Is a twill plan worth its cost against a solo plan writer?](docs/research/loom/plan-writer-bench-2026-11-12/report.md) | 1 reference task; 1 plan per arm, 3 arms | The twill plan phase, with lens forks and two review rounds, cost $12.41. A solo Opus plan cost $2.87 and a solo Fable plan about $6.73, estimated. Graded on 9 findings from the twill plan's own review, which favour twill, solo Opus repeated 2 and partly repeated 2; solo Fable repeated 3 and partly 2, including both blocking ones. | None; a solo Opus plan followed by the same review rounds was not run | Not yet decided |
| [Can a Sonnet darn writer with an Opus advisor replace an Opus writer?](docs/research/loom/advisor-model-bench-2026-11-12/report.md) | 3 landed darn tasks, 1 rerun each, no tests run | No: the writer cost 35%, 19% and 10% less than the recorded Opus writer, a saving that shrank as the task grew. Its diffs drew a blocking or medium finding on each task and fared worse than the Opus diffs under the same reviewer on every task. | Add no advisor config key yet | Not yet decided |
| [Do reviewers need a rule to write concrete findings?](docs/research/burler/concrete-review-findings-2026-11-03/report.md) | 374 findings in 44 review files | Every finding names its place and a fix; in 4 of them the fix is a choice between options. | Add no rule, and skip the planned eight-run test | Adopted |

[`docs/research/README.md`](docs/research/README.md) indexes every study by topic.

### Open data

[loomyard-weft](https://github.com/Knatte18/loomyard-weft), LoomYard's own records repository, is public.
Every run since late September 2026 can be read artifact by artifact:

- **The board.** The `main` branch is the task board, and its
  [README](https://github.com/Knatte18/loomyard-weft/blob/main/README.md) shows where each run stands.
- **Landed runs.** A [tag](https://github.com/Knatte18/loomyard-weft/tags) named for the task keeps the whole run:
  the decision record, the plan's cards, each review round and the change description.
  [`archive/driver-arbiter`](https://github.com/Knatte18/loomyard-weft/tree/archive/driver-arbiter/c1dbcb49a0f5) is one.
- **Runs in flight.** A [records branch](https://github.com/Knatte18/loomyard-weft/branches) per running task.

### One repository or two

A hub's records can live in a second repository, as above, or in the project's own repository.
In that one-repository layout, the records and the board sit under origin's `refs/lym/`, which GitHub's branch and tag lists do not show.
[`docs/getting-started.md`](docs/getting-started.md) tells how to make one and lists its hazards.

## Names at a glance

| Name | Meaning |
|---|---|
| hub | the directory that holds one project's worktrees and records |
| worktree | a separate git checkout; each task gets its own |
| prime | the worktree on the project's main branch |
| records repository | the second git repository, holding LoomYard's files for each worktree |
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
| dobby | the background program that starts and drives runs; one for the prime and one per beam |
| orch | the Claude session you talk to, which runs the hub with you; one for the prime and one per beam |
| creel | the hub's message service between sessions |
| lym | the one binary behind all of it |

Command groups such as `lym batten` and `lym reed` take their names from weaving.
Everything is driven through `lym`, whose [Cobra](https://github.com/spf13/cobra) command tree lists itself through `--help`.

## Where to read more

- [`docs/getting-started.md`](docs/getting-started.md): build `lym`, make a hub and start working.
- [`docs/overview.md`](docs/overview.md): the architecture, the full vocabulary, hub and worktree geometry, the board and the map of every package.
- [`docs/benchmarks/`](docs/benchmarks/): measurements of LoomYard's own test suite and daemons.
- [`PATTERN.md`](PATTERN.md): the structural rules of the code, most of them enforced by tests.
- [`contracts/`](contracts/): the recipes, the on-disk format specs and the prompts every agent reads.
- [`docs/dotnet-hub.md`](docs/dotnet-hub.md): setting up a hub for a .NET project.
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

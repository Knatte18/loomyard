# LoomYard on one page

LoomYard takes a task from a written request to a reviewed change in your project.

- **`lym`** is one Go program.
  It decides what happens next, keeps the state, runs git and checks what the agents hand back.
- **Agents** do the work that needs judgment, such as writing a plan or reviewing a change.
- **The orch** is the agent you mostly talk to.

[The figures](README.md) show how it works, [How a task runs](../guides/how-a-task-runs.md) tells the steps,
and [the glossary](glossary.md) explains the weaving names.

## How the parts fit together

```
you
 └─ orch            talks with you, and keeps the board
     └─ dobby       starts the tasks that are ready, and keeps their runs going
         └─ batten  one task's worktree: make it, run the task in it, remove it
             └─ loom           one run, row by row through its recipe, landing included
                 ├─ weaver     writes the code of a plan
                 └─ burler     one review and one fix

shuttle            runs one agent for any of these, from its prompt to its output files
 └─ reed           the tmux pane the agent runs in
```

- **shed** is the engine under batten and loom. It walks a recipe's rows in order and resumes where a run stopped.
- **A recipe** is a data file that lists the rows of a run, such as write, review and land.
- **fabric** does the git work for all of them, and **gate** runs the tests.
- **creel** carries the messages between the agents.
- **lymnet** links your machines. It is a Go module of its own and knows nothing of the rest of `lym`.

## Principles

1. **Go where it can be, an agent only for judgment.** Order, state, parsing and git are Go code.
2. **State lives on disk.** A command does its work, writes the result and exits.
   A background process is only for work that outlives a command. Any process can die, and the run resumes.
3. **The right way is the easiest way.** A command does the whole step correctly, and mistakes can be detected.
   Nobody has to remember a rule.
4. **Agents hand over files.** A step's result is the files the agent was asked to write, not what it says in its chat.
5. **Agents are open sessions.** Each runs in a terminal pane you can look into and write to.
6. **Fresh reviewers.** Each review round is done by new sessions, never by the one that did the work.
7. **Small parts, built on each other.** What modules share lies in small packages below them.
8. **Your project stays clean.** What `lym` writes for itself never ends up in your project's branches.

The rules that keep the code this way are the PATTERN entries, which `heddle` keeps outside this repository.
Each worktree of the hub gets them in `PATTERN.local.md`, with the background of each in `pattern.local/`, and `lym heddle list` names them.

## Modules

Most modules are a pair of packages under `internal/`: `<module>cli` for the commands and `<module>engine` for the work.
The comments at the top of a package's files tell the rest.

### Tasks and runs

- `board`: the list of tasks and notes
- `orch`: the agent you mostly talk to
- `dobby`: the background program that starts tasks and drives their runs
- `beam`: long-lived branches where several tasks land
- `batten`: a task's worktree, from its creation to its removal
- `loom`: one task's run
- `shed`: the engine that walks a recipe
- `weaver`: the writing of a plan's code, with a new agent for each batch
- `burler`: one review and one fix
- `action`: scripts that run as entries on the board
- `review`: a review of someone else's branch

### Agents

- `shuttle`: one agent, from its prompt to its output files
- `reed`: the tmux windows and panes the agents run in
- `creel`: messages between the agents
- `heddle`: the standing instructions each agent gets
- `stencil`: the prompts
- `claude`: the Claude accounts on this machine
- `tent`: the tents that confine gates, and are to confine agents, with the door through which an agent's `lym` commands leave

### Code and tests

- `fabric`: the code and its records, kept together as one pair
- `gate`: the test runs
- `drift`: a comparison of what the program does before and after a change
- `quarry`: lookup of names in the code
- `harden`: throwaway hubs for trying a module for real
- `rewrite`: tools for rewriting comments and documents

### Machines

- `lymnet`: the links between your machines, and the gate farm
- `peer`: which machines are linked, and what each does
- `machine`: this machine's name and setup
- `hub`: moving a hub's folder to another place on this machine
- `adopt`: moving work to another machine
- `tender`: pausing and resuming everything
- `hibernate`: hibernating the machine once all is paused

### Around the work

- `view`: the page in your browser
- `slack`: the orch in Slack
- `ide`: opening a worktree in VS Code
- `config`: the settings
- `report`: numbers about past runs
- `retro`: a look back at finished runs
- `hindsight`: a look back at a stretch of time
- `selfreport`: reports of faults in LoomYard itself
- `cleanup`: removal of leftovers
- `sandbox`: commands on a hub made for trying things
- `help`, `version`: help, and which build this is

## Where things are stored

A **hub** is a folder with your project's worktrees and their records side by side.
[A figure](README.md#two-repositories-that-move-as-one) shows how the two repositories follow each other.

```
<hub>/
  ├── <project>/             your project's main branch
  ├── <project>-<records>/   its records
  ├── <task>/                a task's worktree, on a branch of its own
  ├── <task>-<records>/      its records, on a matching branch
  └── _bolt/                 the board, and what the whole hub shares
```

- **`_lym/`** holds what must survive and move between machines: decisions, plans, reviews, settings and run state.
  It is kept in git, in the records.
- **`.lym/`** holds what means something only on this machine, such as pane numbers and caches. It is never in git.
- Both are links from the code worktree into its records, and git ignores them there.
- **The records** are a repository of their own, or live inside your project's under `refs/lym/`.
- **Outside the hub**, a folder in your home directory holds what belongs to the machine, such as keys and peers.

## Documentation lifecycle

- **A module's facts go in its package doc comment, never on this page.** That covers what it does, how and why.
  This page changes only when the architecture does, or when a module comes, goes or changes its purpose.
- **A design for something not yet built** lives in its board entry. The task that builds it moves it to the doc comment.
- **A rule across packages** goes in a PATTERN entry, and a format several modules read goes in `contracts/specs/`.
  Both stay after the work has landed.
- **Every document has a folder.** The root of `docs/` holds only the threat model, `security.md`.
- **A figure is part of the change.** A change that makes one wrong corrects it and its alt text in the same commit.

# How a task runs

A task starts as an entry on the board and usually ends as a landed change.
What happens in between is called a **run**.
[This figure](../architecture/README.md#one-task-from-start-to-landing) shows an example.

## Who you talk to

You mostly talk to the **orch**.
It creates tasks, starts them when you say so, and tells you when something needs you.

Some runs also have an agent that talks to you directly, in the run's own window:

| Agent | What it does | How you get it |
|---|---|---|
| Interview agent | Asks you what the task should be, before any code is written. | Ask the orch for a task that interviews you. The orch makes a [`motif`](#recipes) task, which only settles what to do, with `motif.discussion.interactive` set to `true`. The code comes in later runs. |
| Sampler agent | Makes the change together with you. | Ask the orch for a `sampler` task. Tell the agent when you are done. |
| Pull request agent | Reads and answers your comments, and fixes the change. | It comes with every task whose pull request waits for you, but not with the pull request that lands a whole [beam](#how-the-work-lands). Tell it in its window when you have commented. |

The interview is off by default. Without it, the agent that settles the task answers its own questions.

If the interview is about a goal for [a group of tasks](#what-needs-you), one more agent takes over at the end.
It goes through the remaining questions with you, and then asks you to approve the goal.

## The steps

The longest recipe, `tapestry`, has all the steps:

1. **Start.** The run gets its own checkout of the project, and one next to it for its records.
2. **Discussion.** An agent writes a decision record: what to do, what was decided and what is left out.
3. **Plan.** An agent splits the work into small cards.
   It looks up the names of functions and types in [Quarry](https://github.com/Knatte18/quarry), the code reader in `lym`.
   `lym` rejects a card if it mentions code that neither exists nor is created by the plan.
   This works when the project is set up for [a language `lym` can index](../languages/README.md).
4. **Writing.** Fresh agents do the cards in batches, and `lym` runs the tests for each batch.
5. **Code review.** Fresh agents review the whole change and fix what they find.
6. **Landing.** The parent branch is merged in, the tests run again, and the change lands.
7. **Cleanup.** The checkouts are removed.

By default, the decision record, the plan and the change are each reviewed in
[review rounds](../architecture/README.md#the-review-rounds).

The agents that write and the agents that review follow the same rules for text, code and tests.
The rules come from [Scribe](https://github.com/Knatte18/scribe).
`agents.yaml` lists the rules each agent loads, and `language.yaml` adds the ones for your language.

## Recipes

A recipe is the list of steps in a run.
The orch picks one for each task.
A task without a recipe gets the one in `board.default_recipe`, which is `darn` unless you change it.

For a big task, the orch uses several runs.
A `motif` run settles the design, a `raddle` run splits it into parts, and each part then runs as `darn` or `arras`.

| Recipe | What it is for |
|---|---|
| `darn` | A change that one agent can make, test and commit, without a plan. |
| `tapestry` | Discussion, plan and code in one run. The orch never picks it. You can choose it yourself with `lym board upsert`. |
| `motif` | Only a discussion. It ends with a decision record on the board, called a **Sketch**, and no code. |
| `raddle` | Splitting a Sketch into tasks. The orch approves the split, unless `loom.raddle.auto_approve` is on. |
| `arras` | A part from `raddle` that needs a plan. It is `tapestry` without the discussion, since the decisions are already made. |
| `sampler` | A change you make together with an agent, or a review of someone else's branch. Fresh agents review it only when `sampler.code_review` is on. |
| `hardener` | Running a part of the program for real, round after round, and fixing what breaks. |

A `darn` run with the profile `groundwork` studies whether something should be built.
It lands no code. Its report stays on the board as a **dossier**.

The recipe files are in [`contracts/recipes/`](../../contracts/recipes/).

## How the work lands

A **beam** is a long-lived branch where several tasks land.
You set `beam.pull_request` for one task, for one beam or for the whole [hub](#words-you-will-meet):

| Value | How it lands |
|---|---|
| `review` | Through a GitHub pull request. It waits until you approve or merge it, or tell the agent in its window that you are satisfied. This is the default. |
| `off` | Straight into the parent branch. If GitHub's rules require a pull request, the task gets one that waits for you, as with `review`. |
| `trail` | Through a pull request that is merged at once, so that GitHub has a record of it. |

For tasks in a beam, the default is `off`.

A project that is not on GitHub has no pull requests.
There, `review` lands the task straight in, and `trail` stops the landing.

## What needs you

- **Stopped runs.** `lym` tries to sort out the stop first. If it cannot, the orch tries.
  You get what only you can settle.
- **Starting tasks.** By default, new tasks start only when you say so, because `beam.autonomy` is off.
  A big task needs your word only once: the orch then starts the split, and the parts start by themselves.
  When `beam.autonomy` is on, `lym` and the orch turn bug and enhancement notes into tasks and start them without asking.
  A note about a new feature still waits for you, unless it belongs to a goal you have approved.
  `lym board policy levels` explains the levels, and `lym beam autonomy` shows who decides what.
- **Pull requests.** With `review`, a pull request always waits for you, whatever the level.
- **Goals.** On the board, a project is a group of tasks that belong together.
  It can [work towards a goal](../architecture/README.md#a-project-with-a-goal) once you have approved it.

## Words you will meet

| Word | Meaning |
|---|---|
| hub | the folder with a project's checkouts, board and records |
| records repository | where LoomYard keeps decisions, plans, reviews and the state of each run, [next to your project's own repository](../architecture/README.md#two-repositories-that-move-as-one) |
| prime | the checkout of the project's main branch |
| dobby | the background program that starts and drives the runs |
| judge | the agent that says whether another review round is needed |
| lens | one thing to look for in a review, such as missing tests |

The rest are in [lym's glossary](../../internal/heddleengine/glossary.md).
[The weaving names](../architecture/glossary.md) explains where the odd words come from.

# How a task runs

A task starts as an entry on the board and usually ends as a landed change.
What happens between is its **run**.
The [figure of one task](../architecture/README.md#one-task-from-start-to-landing) shows an example.

## Whom you talk to

You mostly talk to the **orch**.
It files tasks, starts them on your word and brings you what needs you.
These agents of a single run also talk with you, each in the run's own window:

| Agent | What it does | How you get it |
|---|---|---|
| Interview agent | Asks you what the task should be, before any code. | Ask the orch for a task that interviews you. It makes a `motif` task with `motif.discussion.interactive` set to `true`; the code comes in later runs. |
| Sampler agent | Makes the change together with you. | Ask the orch for a task with the recipe `sampler`, and tell the agent when you are done. |
| Pull request agent | Reads your comments, answers them and mends the change. | It comes with each task's pull request that waits for you; a beam's own pull request has none. Tell it in its window when you have commented. |

Without the interview, which is off by default, the discussion agent settles each question itself.
The interview for a project's goal ends with one more agent,
which settles what is open with you and takes your approval of the goal.

## The steps

The longest recipe, `tapestry`, takes every step:

1. **Start.** The run gets a checkout of the project, and one beside it for its records.
2. **Discussion.** An agent writes a decision record: what to do, what was decided and what is left out.
3. **Plan.** An agent writes small cards.
   When the project is set up for [a language `lym` can index](../languages/README.md),
   it refuses a card that names code that is neither in the project nor made by the plan.
4. **Writing.** Fresh agents write the cards in batches, and `lym` runs the tests of each batch.
5. **Code review.** Fresh agents review the whole change and mend it.
6. **Landing.** The parent branch is merged in, the tests run again, and the change lands.
7. **Cleanup.** The checkouts are removed.

By default the decision record, the plan and the change each go through
[review rounds](../architecture/README.md#the-review-rounds).

## Recipes

A recipe is the list of steps a run takes.
The orch picks one; `board.default_recipe` holds for a task that names none, and is `darn` unless you change it.
A big task it takes in several runs:
`motif` settles the design, `raddle` splits it into parts, and each part runs as `darn` or `arras`.

| Recipe | For |
|---|---|
| `darn` | A change one agent can make, test and commit, with no plan. |
| `tapestry` | A discussion, a plan and the code in one run. The orch never picks it: name it yourself with `lym board upsert`. |
| `motif` | A discussion alone. It ends in a decision record on the board, a **Sketch**, and no code. |
| `raddle` | Splitting a Sketch into tasks. The orch approves the split, unless `loom.raddle.auto_approve` is on. |
| `arras` | A part that `raddle` split off and that needs a plan. Its decision record is ready, so it is `tapestry` without the discussion. |
| `sampler` | A change you make together with an agent, or a review of someone else's branch. Fresh agents review it only when `sampler.code_review` is on. |
| `hardener` | Running a part of the program for real, round after round, and mending what breaks. |

With the profile `groundwork`, a `darn` run studies whether something should be built.
It lands no code, and its report stays on the board as a **dossier**.
The recipe files lie in [`contracts/recipes/`](../../contracts/recipes/).

## How the work lands

`beam.pull_request` decides, for the whole hub, for one beam or for one task:

| Value | How it lands |
|---|---|
| `review` | Through a GitHub pull request that waits until you approve or merge it, or say in the agent's window that you are satisfied. The default. |
| `off` | Straight into the parent branch. When GitHub's own rules require a pull request, a task gets one that waits for you, as under `review`. |
| `trail` | Through a pull request that is merged at once, so that GitHub keeps a trail. |

A **beam**, a long-lived branch that several tasks land into, starts with `off`.
A project that is not on GitHub has no pull requests: `review` then lands straight in, and `trail` stops the landing.

## What needs you

- When a run stops, `lym` first tries to settle it.
  The orch takes what is left, and what only you can settle comes to you.
- `beam.autonomy` is off by default.
  With it on, `lym` and the orch also make tasks of bug and enhancement notes, and start them without asking.
  A note of a new feature still waits for you, unless it belongs to a goal you approved.
  [Autonomy](../architecture/overview.md#autonomy) has the levels.
- A pull request under `review` always waits for you, whatever the level.
- A project on the board, a group of tasks that belong together,
  can [work towards a goal](../architecture/README.md#a-project-with-a-goal) that you have approved.

## Words you will meet

| Word | Meaning |
|---|---|
| hub | the folder that holds one project's checkouts, board and records |
| records repository | where LoomYard keeps decisions, plans, reviews and each run's state, [beside your project's own](../architecture/README.md#two-repositories-that-move-as-one) |
| prime | the checkout on the project's main branch |
| dobby | the background program that starts and drives the runs |
| judge | the agent that decides whether another review round is needed |
| lens | one thing to look for in a review, such as missing tests |

[lym's glossary](../../internal/heddleengine/glossary.md) has the rest,
and [the weaving names](../architecture/glossary.md) say where the odd ones come from.

## What it covers

What a session keeping the board for the operator writes, and when; the `ly:board` skill holds the board commands.
What the orch may do at each autonomy level without the operator, its autonomy mail gives it.
A rule under "This repository's instructions" at the end of this skill is this hub's own and wins over one above it.

## Notes

- File a proposal as a note at once.
- One finding per note, as what was seen plus the idea, never appended to a note about something else.
- A finding that repeats an existing note, or corrects its subject, goes into that note;
  any other is its own note, even when its work overlaps another entry.
- A note waiting for another entry, such as a running task, names it in `depends_on`.
- Never file a note whose work is to record a case from a live session or to replace a rebuilt stand-in with a recording.
  A rebuilt stand-in stays, marked as rebuilt with its source, until its kind's contract test records it again.
- A body holds only the current design, and must work without the hub's config.
  When something newer replaces part of it, rewrite the body in one write, dropping what was replaced,
  never keeping it under a "this replaces everything above" line; Bolt's git history keeps it.
- Write an operator decision made in chat on an entry no run holds into its body in the same turn.
- Set a priority only when the operator names one.
- Keep triage drafts off the board: show a curation proposal in chat, its draft in `.scratch/`,
  and change the board only once the operator decides.

## Tasks

- The operator decides which notes become tasks and when a task is released:
  propose the bundle and its release, and merge, promote or release only on the operator's go-ahead naming that step,
  never inferred from a question, a rejected alternative or an answer to another question.
- Fewer, larger tasks: one run for notes whose fixes touch the same packages;
  notes about different packages stay apart, whatever theme they share.
- A rename is a task of its own, mechanical and by script, with nothing else in it and no other run in flight:
  it depends on every task released before it, and every task made before it lands depends on it.
- A full body is no reason to lower a task's Discussion rounds:
  Discussion explores the code, bounds the scope and weighs the impact.

## Recipes

- Propose a motif only when the work is expected to split into three or more tasks, or its design needs a Discussion with the operator;
  otherwise darn, with profile `solid` when it needs more review.
  Never set `recipe: tapestry`.
- Never change raddle's choice of a part's recipe, arras or darn, on your own judgment; the operator may name darn.

## Profiles

Read the change's size in the code before choosing a profile, and set it before the task's run starts.
A part that looks large raises the task's profile and stays in it.
`lym board profiles` lists the profiles and what each sets:

- `speed`: a trivial change.
- `light`: an ordinary change.
- `solid`: data risk, a wide change, a bundle, several bugs, or any change that needs more review.
- `wide`: a change whose errors would cost the most, which needs more review than `solid` gives.
- `lean`: an `arras` task whose plan is plain, such as mechanical steps in known patterns, with a lighter plan review.
- `docs`: documentation that writes no report.
- `research`: a study, bench, spike or measurement, or the analysis of a driver's report, whose writer commits a report.
- `driver`: work that runs things against a real hub, such as trials, walks and test drives,
  whose writer commits its own report of what it ran and recorded.

Hand-write `run_settings` review bounds only when no profile fits.

## Benches and measurements

- An approved bench, spike, trial or other exploration is a `research` or `driver` task in its own worktree,
  its report landing as a commit.
  Its body states an exact cap on runs, inputs, models, efforts and repeats by number,
  one or two inputs unless the operator names more, never an open word such as "many".
  It states who runs each trial program from which directory, the writer from its pane or the operator from a host shell;
  each standing rule of the writer's it lifts for them, such as where scratch files go or no processes from the shell,
  the writer keeping every other rule and shell guard; and any program run with `TMUX` removed from its environment.
- An entry that measures a `lym` verb its own change alters, such as the cost of a `lym gate test` call,
  plans only its before figures in its run:
  the installed `lym` runs the old code until the change lands and is installed,
  and a branch build run against the live hub would become the hub's config writer.
- Put a regression scope the operator decides in discussion in the entry's `run_settings` before its run starts:
  `{"drift": {"scope": "full"}}`, `{"drift": {"scope": "off"}}` or `{"drift": {"scope": "partial", "skip": ["<test>", ...]}}`.
  Drift-Baseline then records it instead of spawning an agent to decide it.

## Entries a run holds

- A started run's task is frozen: a new finding is its own note, even when it fits the task.
- A decision on a task a run holds, and anything about a run in flight, is for the orch of the task's worktree,
  which records it on the run.

## A session opened for board work

A session from the prime's `board` status-bar button serves one or a few cases; the board holds all its state.

- Read the board, and the code a case needs, yourself.
- Talk each case through with the operator before writing it, then act on it as above.
- Split a Sketch only by promoting it to its raddle task.
  Split another entry on the operator's approval: each part a task with its own body and `depends_on`,
  no two parallel parts changing the same package.
  A discussed entry's part carries in its body the part of the decision record it builds (`lym board get --record`);
  each part still runs its own Discussion, as only lym flags an entry discussed.
- Send a case that belongs to the orch (Entries a run holds) back to the operator, naming the orch.
- When the cases are written, say so in one line; the operator closes the session, with nothing to hand off.

## What it covers

What a session keeping the board for the operator writes, and when; the `ly:board` skill holds the board commands.
A rule under "This repository's instructions" at the end of this skill is this hub's own and wins over one above it.

## Notes

- File a proposal as a note at once.
- One finding per note, as what was seen plus the idea, never appended to a note about something else.
- A finding that repeats an existing note, or corrects its subject, goes into that note;
  any other is its own note, even when its work overlaps another entry.
  Notes are bundled only by the operator's promotion into a task, or under full autonomy (Tasks).
- A note waiting for another entry, such as a running task, names it in `depends_on` with `lym board set-deps`;
  the promoted task keeps it.
- Never file a note whose work is to record a case from a live session or to replace a rebuilt stand-in with a recording.
  A rebuilt stand-in stays, marked as rebuilt with its source, until its kind's contract test records it again.
- A body holds only the current design.
  When something newer replaces part of it, rewrite the body in one write, dropping what was replaced,
  never keeping it under a "this replaces everything above" line; Bolt's git history keeps it.
- Write an operator decision made in chat on an entry no run holds into its body in the same turn.
- Every entry, an imported issue included, carries its type label and the labels of the modules it touches.
- Set a priority only when the operator names one.
- Keep triage drafts off the board: show a curation proposal in chat, its draft in `.scratch/`,
  and change the board only once the operator decides, bar the full-autonomy bundling and draft offers (Tasks).

## Tasks

- The operator decides which notes become tasks and when a task is released:
  propose the bundle and its release, and merge, promote or release only once the operator approves it.
  The orch's exceptions, per its autonomy file:
  - Under full, the triage agent bundles notes into draft darn tasks by package,
    or a draft motif task for a note that needs a Discussion,
    and the autonomy module offers the orch every draft task that stands under no park.
    The orch sets an offered task's `depends_on` and releases it with no proposal or approval,
    but only when its body records no operator hold:
    an `Operator decision` passage that keeps it waiting, a wait on the farm or another machine, or a disabled tool.
    The orch bundles into draft tasks only the notes of a line the triage agent hands on,
    and sets no `depends_on` and releases none until their offer comes.
    A note that waits on something outside lym, such as another machine, a credential or the operator's own trial,
    stays a note.
  - Under halts or full, it promotes a motif run's Sketch, which releases its raddle run.
  - Below full, a `[dobby triage]` line asks it to propose bundles of the line's notes for the operator to approve.
- A question is never a go-ahead.
  Outside those exceptions, release a task only on the operator's explicit go-ahead naming that release,
  never inferred from a rejected alternative or an answer to another question.
  Release with `lym board set-status '{"slug":"<slug>","status":null}'`; a new task is `draft` until then.
- Fewer, larger tasks: one run for notes whose fixes touch the same packages;
  notes about different packages stay apart, whatever theme they share.
- Leave `recipe` empty for the hub's `default_recipe`, `darn` unless changed; never set `recipe: tapestry`.
- A darn task's `profile`: `driver` for work that runs things, trials, walks and test drives against a real hub,
  whose Sonnet writer commits its own report of what it ran and recorded;
  `research` for studies, benches, spikes and the analysis of a driver's report, whose writer commits a report;
  `docs` for documentation that writes no report; else `solid` for data risk, a wide change, a bundle or several bugs;
  else `light`.
  A part that looks large raises the task's profile and stays in it.
- Propose tapestry-sized work as a task with `recipe: motif`.
  Its Motif stores the approved decision record and makes the entry a Sketch, which waits until promoted,
  so a design decided now can be split later, on code still changing.
  Promoting it runs raddle, which splits it into tasks or a project.
  A project releases all its draft members at once and keeps the whole record.
  Never change raddle's choice of a part's recipe, arras or darn, on your own judgment; the operator may name darn.
- A rename is a task of its own, mechanical and by script, with nothing else in it and no other run in flight:
  it depends on every task released before it, and every task made before it lands depends on it.
- An approved bench, spike, trial or other exploration is a `research` or `driver` task in its own worktree,
  its report landing as a commit.
  Its body states an exact cap on runs, inputs, models, efforts and repeats by number,
  one or two inputs unless the operator names more, never an open word such as "many".
  It states who runs each trial program from which directory, the writer from its pane or the operator from a host shell;
  each standing rule of the writer's it lifts for them, such as where scratch files go or no processes from the shell,
  the writer keeping every other rule and shell guard; and any program run with `TMUX` removed from its environment.
  Under full autonomy one whose body states that cap is released without approval.
- An entry that measures a `lym` verb its own change alters, such as the cost of a `lym gate test` call,
  plans only its before figures in its run:
  the installed `lym` runs the old code until the change lands and is installed,
  and a branch build run against the live hub would become the hub's config writer.
  Its after measurement is a note of its own that depends on the entry, run once the landed `lym` is installed.
- A full body is no reason to lower a task's Discussion rounds:
  Discussion explores the code, bounds the scope and weighs the impact.
- For review rounds other than the recipe's default, set `profile` to a ladder one: `speed`, `light`, `solid` or `wide`;
  hand-write `run_settings` review bounds only when none fits.
- Put a regression scope the operator decides in discussion in the entry's `run_settings`:
  `{"drift": {"scope": "full"}}`, `{"drift": {"scope": "off"}}` or `{"drift": {"scope": "partial", "skip": ["<test>", ...]}}`.
  Drift-Baseline then records it instead of spawning an agent to decide it.
- Set a ladder profile or a regression scope before the task's batten run starts.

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

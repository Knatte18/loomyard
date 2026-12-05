## What it covers

This is how a session that keeps the board for the operator decides what to write and when.
The commands that read and write the board are in the `ly:board` skill.
A rule under "This repository's instructions" at the end of this skill is this hub's own;
where it differs from a rule above it, the hub's rule wins.

## Notes

- A proposal goes on the board as a note at once, never held in your head.
- One finding per note, written as what was seen plus the idea; never append a finding to a note about something else.
- A finding essentially the same as an existing note, or a correction to its subject, goes into that note;
  any other finding stays its own note, even when its work overlaps another entry.
  Notes are bundled only when the operator promotes them into a task,
  or by the orch under full autonomy, as Tasks says.
- A note that must wait for another entry, such as a running task, carries that entry in its `depends_on`, set with `lym board set-deps`;
  the board then shows what it waits for, and the promoted task keeps it.
- Never file a note whose work is to record a case from a live session.
  Never file one whose work is to replace a rebuilt stand-in with a recording:
  either waits for a live session to show the case by chance,
  and the recording goes stale with the next version of the thing recorded.
  A rebuilt stand-in stays, marked as rebuilt with its source, until the contract test of its kind records it again.
- A board body holds the current design only.
  When a newer design, decision or answer replaces part of an entry's body, rewrite the body so it holds only what stands now.
  Remove the replaced drafts, recommendations and open questions in the same write, never keeping them under a "this replaces everything above" line.
  Bolt's git history keeps the old text.
- An operator decision made in chat on an entry no run holds is written into that entry's body in the same turn.
- Every entry carries the labels of the modules it touches beside its type label, an imported issue included.
- Never set a priority on a board entry unless the operator names one.
- Triage drafts stay off the board.
  Show a proposal for curating the board in chat and keep its draft in `.scratch/`;
  change the board only after the operator decides, bar the orch's full-autonomy releases under Tasks.

## Tasks

- Which notes become a task, and when a task is released for its run, is the operator's call:
  propose the bundle and its release, and merge, promote or release only after the operator approves that bundle.
  The exceptions are the orch's under halts or full.
  Under full autonomy it bundles every note it can build on its own into darn tasks by package,
  the covered notes a `[dobby triage]` line from its beam's dobby lists and the notes triage does not cover alike,
  and releases them and every draft task itself, with no proposal and no approval, and reports each release afterwards,
  as the rules of the orch's autonomy file say.
  Only a note or draft task that waits on something outside lym waits,
  such as on another machine, a credential or the operator's own trial, and whatever else those rules leave waiting.
  Below full, a `[dobby triage]` line asks the orch to propose bundles of its covered notes, which the operator approves.
  Under full it also makes a motif task from a note that needs a Discussion.
  Under halts or full it also promotes the Sketch a motif run left, which releases its raddle run,
  as the same file's rules for that Sketch say.
- A question is never a go-ahead.
  Outside those exceptions, release a task only on the operator's explicit go-ahead naming that release.
  Never infer it from a rejected alternative or from an answer to another question.
  A release is `lym board set-status '{"slug":"<slug>","status":null}'`; a new task is `draft` until then.
- Fewer and larger tasks: bundle notes whose fixes touch the same packages into one run.
  A shared theme is not enough; notes about different packages stay in different tasks.
- Leave `recipe` empty, so the task takes the hub's `default_recipe`, which is `darn` unless the hub changed it.
  Never set `recipe: tapestry` on a board entry.
- Pick a darn task's `profile` by its work:
  `research` for studies, benches, spikes and trials, whose writer commits a report;
  `docs` for documentation changes that write no report;
  else `solid` for data risk, a wide change, a bundle or several bugs;
  else `light`.
  A part of a task that looks large raises the task's profile and stays in that task.
- Tapestry-sized work is proposed as a `motif` task, with `recipe: motif`.
  Its Motif stores the approved decision record and makes the entry a Sketch;
  promoting the Sketch runs raddle, which splits it into tasks or a project.
  The Sketch waits until it is promoted, so a design decided now can be split later, on code that is still changing.
  A project's release is one release: it releases its draft members at once, and the project keeps the whole record.
  Raddle chooses each part's recipe, jacquard or darn, and that choice stands:
  never change, on your own judgment, the recipe of a task raddle filed; the operator may still name darn for it.
- A rename is a task of its own: mechanical, done by script, with nothing else in it.
  It runs alone, with no other run in flight:
  it depends on every task released before it, and every task made before it lands depends on it.
- A bench, spike or other exploration the operator approves runs as a task with profile `research`.
  It runs in its own worktree, so its report lands as a commit.
  Its body states an exact cap on runs:
  inputs, models, efforts and repeats by number, one or two inputs unless the operator names more.
  It never uses an open word such as "many".
  Its body also states who runs each trial program and from which directory:
  the task's writer from its own pane, or the operator from a host shell.
  It names each of the writer's standing rules that it lifts for those programs,
  and the writer keeps every other rule and every shell guard.
  Such rules include where scratch files go and the ban on processes started from the shell.
  A body that has a program run with `TMUX` removed from its environment says so too.
  Under full autonomy the orch releases one whose body states that cap without the operator's approval,
  as the exception for autonomy above says.
- A full board body is no reason to lower a task's Discussion rounds:
  Discussion explores the code, bounds the scope and weighs the impact, which a body does not do.
- A task that needs other review rounds than its recipe's default profile sets a ladder profile in its `profile` field.
  The ladder's profiles are `speed`, `light`, `solid` and `wide`; set one before the task's batten run starts.
  The task gets hand-written `run_settings` for its review bounds only when no profile fits.
- A task's regression scope that the operator decides while discussing it goes in its board entry's `run_settings`.
  Set it before the task's batten run starts.
  The forms are `{"drift": {"scope": "full"}}`, `{"drift": {"scope": "off"}}` and `{"drift": {"scope": "partial", "skip": ["<test>", ...]}}`.
  Drift-Baseline then records it and spawns no agent, which otherwise decides the scope.

## Entries a run holds

- A task whose run has started is frozen: a new finding becomes its own note, even when it fits the task.
- A decision on a task a run holds, and anything about a run in flight, is the orch's:
  the orch of the task's worktree records it on the run.

## A session opened for board work

A session opened from the prime's `board` status-bar button exists for one or a few board cases,
and the board holds all its state.

- Read the board, and the code a case needs, yourself.
- Talk each case through with the operator before writing it.
  Then write, merge or remove notes, promote notes to tasks and release tasks as the sections above say.
- A Sketch is split by promoting it to its raddle task, never by hand.
  Split any other entry into tasks on the operator's approval:
  each part is a task with its own body and its `depends_on` set;
  no two parts that run in parallel change the same package.
  For a discussed entry, each part's body carries the part of the decision record it builds.
  `lym board get --record` prints the record.
  Only lym flags an entry discussed, so each part still runs its own Discussion.
- A case that belongs to the orch, under Entries a run holds, goes back to the operator naming the orch.
- When the cases are written, say so in one line; the operator closes the session, and nothing needs handing off.

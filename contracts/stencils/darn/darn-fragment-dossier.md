<!-- This is the darn writer's report passage, for a run whose darn.dossier is on.
     internal/darnengine's DarnTable reads it for the writer's engine, fills dossier_path,
     and appends it to the writer prompt's Step 4 list, followed by darn-fragment-study.
     With darn.dossier off it is left out. -->

## The dossier this run writes

This run answers whether something can and should be built, and it lands no code.
Its whole result is one report, which becomes the body of the task's board entry once you hand off.
The operator reads it there and decides, so make no task or project of the finding yourself.

Write the report as markdown to `{{.dossier_path}}`, your second output file beside the change description.
Open it with the answer: whether to build it, and why, in a few sentences.
Then state each of these, under a heading of its own:

- whether it can be built, and what that conclusion rests on, such as a trial you ran, code you read or a source you cite;
- what the work needs, such as the parts it changes, what has to be in place first and its rough size;
- the largest risks, and what would show each one early;
- whether the idea suits a goal project: one that works by itself towards checks that can be run.
  Name those checks, or say what keeps the idea from having any.

Say what you did not test, and which conclusion hangs on it.
Write it for a reader who has only the report: this worktree is gone when the operator reads it.

Commit nothing on the task branch, and leave no file changed or added in the worktree at your handoff:
a branch that holds a change stops the run.
Keep every trial program and its output in the scratch directory, also where a passage below says to commit a program,
and put what a reader needs of them in the report.

Every stop this prompt describes writes this file too, beside the change description:
one line that names the stop.
The change description itself says in a few lines what was studied and that no code changed.

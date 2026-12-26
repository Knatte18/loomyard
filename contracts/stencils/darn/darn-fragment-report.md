<!-- This is the darn writer's report passage, for a run whose darn.report_dir is set.
     internal/darnengine's DarnTable reads it for the writer's engine, fills report_dir, report_path, report_index and followup_slug,
     and appends it to the writer prompt's Step 4 list; an empty darn.report_dir leaves it out. -->

## The report this run commits

This run lands what the task finds as a committed report, because the change description stays in the run's records and never reaches the parent branch.
Write the report the task asks for as a markdown file under `{{.report_dir}}/`, at the path the task names there, or else at `{{.report_path}}`.
When the index `{{.report_index}}` defines a report preamble, open the report with it, placed and filled as the index says, and list the report in that index.
Nothing has acted on the study yet, so a status in either place is `open`, and an outcome in either place opens `open`.
Put the figures its findings need in the report itself, and name in words how each was measured.
Commit no raw data, extracted table or one-off script of the study, beside the report or anywhere else.
The one exception is a program the operator runs that must be built, which you commit for a time as told below.
Everything else the study needs while it runs stays under `.scratch/`, and the report links to none of it.
Commit the report on the task branch like any other change;
in a run whose task asks for no other change, the finished branch changes the report and its index entry alone.
The change description summarizes the report and names its path.

When the task carries the `research` type label, file one follow-up note on the board once the report is committed,
so its result reaches the operator instead of drowning among the run lines.
The note carries the type label `feature`, and its slug is `{{.followup_slug}}`, exactly as written here,
so a later spawn rewrites the same note.
Its body names the report's path and each of its findings that asks for a decision.
Make it wait on this task with `lym board set-deps`, so it waits until the report lands.

The task's body says who runs each trial program it asks for, and from which directory: follow it.
The body lifts a standing rule of yours for those programs only by naming it.
Rules a body may lift include where scratch files go and the ban on processes started from the shell.
It may also have a program run with `TMUX` removed from its environment.
Every rule the body does not name still holds, and no body lifts a shell guard.
A run the body asks for may break a standing rule it does not lift.
Then ask your parent which wins, naming the rule, with `lym creel post --parent --expect-reply "<text>"`.
End your turn to wait for the answer.
With no parent, the standing rule wins,
and the report and the change description name each run it changed or left out.
The body may name no runner for a program.
Then ask your parent who runs each such program and from which directory, with the same call, and end your turn to wait.
With no parent, run the program yourself from your own pane under every standing rule,
and the report and the change description name that choice.
When the body names the operator as a program's runner, write a program that runs without a build, such as a shell script, under `.scratch/`.
A program that must be built, such as a Go probe, cannot be built there:
when you have a parent, commit it on the task branch, outside `.scratch/`, for the operator's run,
and delete it in a later commit once the output is in, so the finished branch does not hold it.
Ask your parent the same way for the operator's run and its output, giving the program's absolute path and the command that runs it,
and end your turn to wait.
With no parent, commit no program,
and the report names those runs as not yet made and says what each program does.

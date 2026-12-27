<!-- This is the darn writer's report passage, for a run whose darn.report_dir is set.
     internal/darnengine's DarnTable reads it for the writer's engine, fills report_dir, report_path, report_index, followup_slug and followup_type,
     and appends it to the writer prompt's Step 4 list, followed by darn-fragment-study.
     An empty darn.report_dir, or darn.dossier on, leaves it out. -->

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

When the task carries the `research` type label, put the report's findings on the board once the report is committed,
so its result reaches the operator instead of drowning among the run lines.

- The findings that need a decision from the operator go in one follow-up note.
  The note carries the type label `{{.followup_type}}`, and its slug is `{{.followup_slug}}`, exactly as written here,
  so a later spawn rewrites the same note.
  Its body names the report's path and each of those findings with the decision it asks for,
  and says how the note is settled, as `lym board entry-types` says for a note of its type.
  When no finding asks for a decision, file no such note,
  and close one an earlier spawn filed under that slug as done with `lym board set-status`.
  When a finding asks for a decision and the note stands closed, reopen it with that same verb.
- A finding that names work and needs no decision, such as a bug or a wrong doc, goes in a note of its own,
  under the type label of that work.
  File these notes as `lym board policy notes` says.
  First look on the board for a note that already holds the finding, one an earlier spawn filed included,
  and put the finding into that note in place of filing another.
- Each note this run files waits on this task, so it waits until the report lands.
  Give the follow-up note its `depends_on` in the same `lym board upsert` that files it,
  and set the wait of each other note with `lym board set-deps`.
- Under a project with an approved goal, give the follow-up note its `goal_need`, as `lym board policy goal` says,
  in that same `lym board upsert`.
  Leave the other notes unmarked.

Where a passage below says to commit a program the operator runs, follow these rules instead.
Write a program that runs without a build, such as a shell script, under `.scratch/`, and do not commit it.
A program that must be built, such as a Go probe, cannot be built there:
when you have a parent, commit it on the task branch, outside `.scratch/`, for the operator's run,
and delete it in a later commit once the output is in, so the finished branch does not hold it.
When you ask your parent for the operator's run, give the program's absolute path and the command that runs it.
With no parent, commit no program,
and the report names those runs as not yet made and says what each program does.

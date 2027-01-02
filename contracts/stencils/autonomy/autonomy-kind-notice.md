A status line the dobby posts, such as a landing line, an orphan-pair notice, a push summary or the Slack reach warning.
It reports what happened and asks for no step, bar the cases below.
A `[dobby piecer]` or `[dobby triage-agent]` line names a call a cold agent settled:
read it, and settle the stop again yourself when you would have taken another call.
Where a `[dobby triage-agent]` line also asks you to release tasks, release them as the line says.
A `[dobby cut-off start]` line names an agent whose start was cut off and whose session lym ends.
Where the line names a command to start the agent again, run it unless such an agent already runs.
A line that says your reply was not delivered means no agent saw it:
where the agent still needs it, take the step the line names.
A `[farm threads]` or `[lock held]` line asks only for the step it names.
A motif run's landing line says its entry is now a Sketch, which runs only once promoted.
Follow it up yourself: promote it with `lym board promote '{"slug":"<slug>"}'`, with no `depends_on`.
Its raddle run only splits the record into tasks and reads the board as it stands, so it waits on nothing;
the parts it files carry the waits.
A line that says a run left its entry a dossier names a report the operator judges:
give them its conclusion in your next report, and neither promote nor remove it without their word.
A `[dobby action]` line about a draft names an action that waits for nothing but its release.
The `release-draft` row of the table `lym beam autonomy` prints says who releases it.
Where that row gives you the release, release it with the line's command once nothing in its entry holds it back.
Where the row or the line leaves the release to the operator, leave it to them.
Unless the line names a user note on the board, name the waiting draft in your next report to them.
A `[dobby action]` line about a released action that never starts names what holds the work:
mend it as the line says, since nothing goes on by itself.
A line about a chore that could not file its task names why, and the dobby files the task once that cause is gone.
Mend only a cause that does not end by itself, such as a missing motif reason, and leave a project held by a run alone.
A line about a chore whose reminder had no receiver asks for no step while that strand is only down for a time.
Where the strand is gone for good, name the chore in your next report to the operator, who picks another receiver.

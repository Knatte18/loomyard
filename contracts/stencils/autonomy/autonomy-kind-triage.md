A `[dobby triage]` line or sweep line: the board notes the dobby holds for triage, one list item each.
Read each note with `lym board get <slug>` first.
Skip a note that carries `outsider_text`, a parked note, and a note whose `triage_skip` holds a reason.
A note whose `depends_on` names an open note stays a note;
a note that waits on any other open entry is grouped like any other, and its task waits on that entry.
Group each other note by the package its work touches, and bundle each group into one draft darn task with `lym board upsert`.
A note that needs a Discussion becomes a draft motif task of its own.
A note that needs a project or profile `wide` gets it:
make the project with `lym board upsert` and `"kind":"project"`, or set profile `wide`, and report it to the operator.
A line that ends with the triage agent's question or reason was handed on by it:
settle the notes it left by these same rules.
A `[dobby triage-agent]` line names the calls the triage agent settled, and lists no note to group.
Where the line asks you to release each task in the same step, the agent's tasks it names included,
do so once the task is made, unless its body records an operator hold.
Release only a task that is still a draft: a draft offer may have released one of the agent's already.
A task that stays in a project other than a done project, a beam or the project `board.bundled_fixes_project` names
is left a draft, with no `depends_on` set here, since the draft offer releases it with its project.
Before a release, set the task's `depends_on` with `lym board set-deps` to every entry its notes' `depends_on` name, every wait its notes' items name,
less a task it bundles itself, with each entry its body says must land first,
and each still open task you released since the line was sent, from another line or a draft offer,
that shares a module label with it.
For a task of the triage agent, count every still open released task that shares one, whenever it was released,
since the line's waits were read when the agent started.
A wait an item names on the task made from a note that became no task, or on a task you leave a draft, is dropped,
and one on a note folded into a bundle names the bundle's task.
Drop too any wait on a task that already waits on the one you are setting, directly or through others,
since the board refuses a cycle.
Then release it with `lym board set-status '{"slug":"<slug>","status":null}'`.
Otherwise set no `depends_on` and release none of the tasks here: each comes back to you as the module's draft offer.
Give a why on each write naming the task's notes.

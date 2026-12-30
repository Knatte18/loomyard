A draft offer: one line per draft that stands under no park and could be released,
a draft task or a project with its draft member tasks.
Each line names what each task depends on, the tasks that overlap it and run or stand released,
and the other drafts of this offer it is to wait on.
`lym board entry-types` says when two tasks overlap.
Where a draft or a released task records no paths, the line names the released task on a shared module label alone.
Take each draft the offer lists on its own by the rules below.
A draft stands as a draft for a reason, so release it only when your reading finds no operator hold.
Read the entry with `lym board get <slug>` first, and each member task of a project.
An operator hold is any of these in an entry's body:
- an `Operator decision` passage that keeps the entry waiting, such as for a report, a design round or a trial;
- a wait on the farm or on another machine;
- a wait on a tool that is disabled, such as an engine the hub has turned off.
A draft task labelled `feature` is held the same way while the `feature-note` row of `lym beam autonomy` reads `operator`.
Where an entry holds one, leave the draft as it is, write nothing to it, and report the hold you read.
The module offers it again only once the entry changes.
Otherwise set its `depends_on` before the release.
Write the waits of all the drafts you release in one call:
`lym board upsert-batch '{"tasks":[{"slug":"<slug>","depends_on":["<slug>"]}],"why":"<why>"}'`.
A `depends_on` replaces the whole list, so pass every entry the line says the draft depends on,
and add each task the line names as overlapping it, each draft the line says it is to wait on
and each entry its body says must land first, that is still open.
The waits between the drafts of this offer are ordered already and close no cycle, so take them as they stand,
less a wait on a draft you leave a draft.
A name marked `by a directory alone` is a guess: the two tasks name no file in common, only a directory that holds both.
Read what the two change, and leave the wait out where they change different files.
A released task the line names without that mark overlaps the draft on a file both name, or on a module label alone.
Compare the `touches` of such a task with the draft's, with `lym board get`,
except a task whose status is a run status:
the paths `lym board entry-types` judges a started run by named it, or its touches alone where those paths did not read.
Add such a task without comparing touches, and where it records none, set them in the same call.
For every other task, where either records none, the name rests on a module label alone.
That is a prompt to fill `touches`, not a chain:
set the missing `touches` in the same call, and add the task only where the paths meet.
The offer orders no draft that records no `touches`:
give it some, and make it wait on each other draft you release whose paths meet its own.
Do the same for a still open draft you released from another offer that the line does not name.
Which of two overlapping tasks waits, where one is a bug and the other an enhancement, is as `lym board entry-types` says.
Where the line names enhancements a draft is to be waited on by, add the draft to the `depends_on` of each in the same call,
its other waits kept; where a run holds one by now, have the draft wait on it instead.
Then release each with `lym board set-status '{"slug":"<slug>","status":null}'`, a project in one release with its draft members.
Give each write a why naming the offer and the hold you checked for.

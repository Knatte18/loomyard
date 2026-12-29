A draft offer: one line per draft that stands under no park and could be released,
a draft task or a project with its draft member tasks.
Each line names what each task depends on, and the tasks that overlap it and run or stand released.
`lym board entry-types` says when two tasks overlap.
Where either records no paths, the line names the other task on a shared module label alone.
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
Otherwise set its `depends_on` with `lym board set-deps` before the release.
set-deps replaces the whole list, so pass every entry the line says it depends on,
and add each task the line names as overlapping it and each entry its body says must land first,
that is still open.
Compare the `touches` of a task the line names with the draft's, with `lym board get`,
except a task whose status is a run status:
the paths `lym board entry-types` judges a started run by named it, or its touches alone where those paths did not read.
Add such a task without comparing touches, and where it records none, set them with `lym board upsert`.
For every other task, where either records none, the name rests on a module label alone.
That is a prompt to fill `touches`, not a chain:
set the missing `touches` with `lym board upsert`, then add the task only where the paths meet.
Drafts offered together name no wait on each other, so two drafts on the same paths need an order from you:
add each still open draft you released, from this offer or another, whose paths meet its own,
and where the paths of two member tasks of a project meet, make one wait on the other.
Which of two overlapping tasks waits, where one is a bug and the other an enhancement, is as `lym board entry-types` says.
Where the line names enhancements a draft is to be waited on by, add the draft to the `depends_on` of each before the release,
its other waits kept; where a run holds one by now, have the draft wait on it instead.
Then release it with `lym board set-status '{"slug":"<slug>","status":null}'`, a project in one release with its draft members.
Give each write a why naming the offer and the hold you checked for.

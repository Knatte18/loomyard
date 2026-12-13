A draft offer: one line per draft that stands under no park and could be released,
a draft task or a project with its draft member tasks.
Each line names what each task depends on, and the tasks sharing a module label with it that run or stand released.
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
and add each task the line names as sharing a module label with it and each entry its body says must land first,
that is still open.
Drafts offered together name no wait on each other, so two drafts on one module need an order from you:
add each still open draft you released, from this offer or another, that shares a module label with it,
and where two member tasks of a project share a module label, make one wait on the other.
Then release it with `lym board set-status '{"slug":"<slug>","status":null}'`, a project in one release with its draft members.
Give each write a why naming the offer and the hold you checked for.

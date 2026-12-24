# PATTERN-autonomy-module

Doing full autonomy's board work: only the autonomy module, run by the dobby at `full`,
through `lym` verbs as children and its own creel mail to the orch;
run machinery and the run relay run at every level, outside it.

## Only the module does full autonomy's board work

Rule: A step a settlement row gives the module at `full` is taken only by the autonomy module in
`internal/autonomyengine`.

The dobby always builds the module, and runs it only while `stopclass.RunsModule` says its worktree's reading runs it,
read at each call.
So a level change takes effect at the next tick with no restart, and no level compare lands outside `stopclass`.
The module carries the board path from note to released task, intake and the board tidy's note removals.
The dobby hands it, within its tick, each triage, sweep, triage conclusion, intake conclusion and tidy line
it would post the orch, and sets its triage memory by the outcome the module returns.
On each probe tick the dobby also runs the module's own timers: the intake interval and the release offers.
The module asks `stopclass.Decide` per item at the item's own level,
and names the operator's channel through `stopclass.OperatorReach`.

- Bound: while the module does not run, those lines reach the orch through the run relay, as `PATTERN-run-relay` says,
  and a step a `module` cell gives waits for the operator.
- Bound: the board admits from the module's name the removal of a note alone;
  every other write stays the orch's or the operator's.

## Only through lym verbs and its own mail

Rule: The module acts only by running `lym` verbs as children, under its unscoped `<shortname>:AUTONOMY`,
and mails the orch only through its own creel client, signed `<shortname>:AUTONOMY` or `<shortname>:<slug>:AUTONOMY`.

A verb runs under the unscoped name, never the scoped one, which the board would read as a run agent's,
and never the name of the session that started the dobby.
So every board write the module makes passes the board's own guards, and the event record names the module as its actor.
A module mail asks for no reply: its instruction has the orch act through verbs, and the module reads no mail.
The module imports no board, dobby, shuttle, creel-engine or tender package, so it cannot reach past the verbs.

## Run machinery stays outside the module

Rule: Run machinery, the stall chain and the run relay run at every level, and none of them lives in the module.

A run's stops are the orch's at every level, and the run relay brings them to it.
A step that moved into the module would stop at `halts`, where the module does not run.

## Enforcement

`TestModule_ImportsOnlyItsAllowlist` in `internal/autonomyengine` pins the module's import set.
Review holds the rest.
A violation is a board step of a `module` cell taken outside the module,
a module that writes the board or creel other than through its verbs and its own client,
or run machinery placed in the module.

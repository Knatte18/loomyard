# PATTERN-autonomy

The settlement table decides who takes a step, the autonomy module takes the steps the table gives it,
and the run relay carries what is left to the orch.

Rule: Deciding who takes a step at an autonomy level, the operator, the orch or the autonomy module:
only `stopclass`'s settlement table and its allowed cell overrides;
run machinery has no row;
Go asks the resolved cell, and the orch reads `lym beam autonomy`.

## One table answers per action and level

A branch that compares a level itself keeps a second copy of the table's answer, and the two drift apart.
`stopclass.AllowedOverrides` is the one statement of the verdicts an override may set;
an override never gives the autonomy module a step, and no caller applies one itself.
A site that acts on an action asks `stopclass.Decide` and maps the verdict:

- `operator` acts on the operator's word;
- `orch` is the orch's own step;
- `module` is the autonomy module taking the step and mailing the orch what needs the orch's judgement.

A site whose action depends on the level and has no row gets one with today's behaviour in the same change.
Run machinery has no row and asks no level:
the arbiter, the landing re-run, the stall chain, the knock-off and the relay run at every level,
as does the orch's settling of the stops of the runs it parents.
A step that a config key decides at every level has no row either,
such as the batched report's classes or the Drift judge's ask.
A refusal that a verdict causes names that verdict and its way forward.
A level a site could not read answers the row's `off` cell, never a comparison against an empty level,
and reads no cell override.

## Go asks the resolved cell and the overviews render it

Go asks the table, the autonomy module included,
and the overview's autonomy block, `lym beam autonomy` and `AUTONOMY.md` are rendered from the resolved table
(`stopclass.RenderActions`), never written by hand.
The overview's block holds the shipped rendering, with no override.

Held by `TestOverviewAutonomyTable_MatchesTheRenderer` in `internal/beamcli`.

## The orch reads the table, and no prose restates it

The orch's role text, the board-policy skill, its topic specs and the intake spec restate no cell of the table;
a rule of theirs that leaves a step to the operator names the row by id and points at `lym beam autonomy`,
never the levels it holds at.

The prompt then stays the same at every level and override, and a change reaches the orch at its next read.
A rule that says "only on the operator's word" with no row is a second copy of the table's operator cells,
and with auto on it overrides the table.

Review holds this rule.

## Go compares no level

No production Go file outside `internal/stopclass` compares a level; it asks `stopclass.Decide`.

`TestAutonomyLevels_ComparedOnlyInStopclass` in `internal/stopclass` scans `cmd/` and `internal/` for this.
A map keyed by level, and `slices.Index` or `slices.Contains` over `stopclass.Levels()`
or `beamsetting.AutonomyValues()`, are no comparison.

- Bound: the scan has no type information and matches three forms on syntax
  (`levelComparisons` in the test), so review holds every other comparison of a level.
  Those include:
  - a comparison of two level-typed variables;
  - a comparison of a constant not in `levelConstantNames`;
  - a comparison of a level string literal with an operand not named for a level;
  - a comparison of a level with a call result;
  - a `slices.Contains` or `slices.Index` over a list holding none of those constants;
  - a call such as `strings.EqualFold`.

## Only the module does the board work with auto on

Rule: Doing the board work with auto on: only the autonomy module, run by the dobby,
through `lym` verbs as children and its own creel mail to the orch;
run machinery and the run relay run at every level, outside it.

A step a settlement row gives the module with auto on is taken only by the autonomy module in
`internal/autonomyengine`.

The dobby always builds the module, and runs it only while `stopclass.RunsModule` says its worktree's reading runs it, read at each call,
so a level change takes effect at the next tick and no level compare lands outside `stopclass`.
The module asks `stopclass.Decide` per item at the item's own level,
and names the operator's channel through `stopclass.OperatorReach`.

- Bound: while the module does not run, its lines reach the orch through the run relay,
  and a step a `module` cell gives waits for the operator.
- Bound: the board admits from the module's name the removal of a note alone;
  every other write stays the orch's or the operator's.

## Only through lym verbs and its own mail

The module acts only by running `lym` verbs as children, under its unscoped `<shortname>:AUTONOMY`,
and mails the orch only through its own creel client, signed `<shortname>:AUTONOMY` or `<shortname>:<slug>:AUTONOMY`.

A verb never runs under the scoped name, which the board would read as a run agent's,
nor under the name of the session that started the dobby.
So every board write passes the board's own guards, with the module as its actor.
A module mail asks for no reply: its instruction has the orch act through verbs, and the module reads no mail.
The module imports no board, dobby, shuttle, creel-engine or tender package, so it cannot reach past the verbs.

## Run machinery stays outside the module

Run machinery, the stall chain and the run relay run at every level, and none of them lives in the module:
a step moved into it would stop with auto off, where the module does not run.

### What holds the module's rules

`TestModule_ImportsOnlyItsAllowlist` in `internal/autonomyengine` pins the module's import set.
Review holds the rest.
A violation is a board step of a `module` cell taken outside the module,
a module that writes the board or creel other than through its verbs and its own client,
or run machinery placed in the module.

## Only the relay mails the orch

Rule: At every autonomy level, a run agent's post to its parent and a dobby's line reach the orch
only through the run relay, in `internal/relayengine`, signed as the program `RELAY`.

A second path gives the orch the same item twice, or with a different disposition.
No level and no settlement row decides the route: the relay is run machinery.
What the relay does with an item is in its package doc.
A user note is the only board write the board admits from the relay's name.

- Bound: the dobby's own refusal of a run's mistyped level goes to the orch by the dobby's own post,
  since it says that a level did not read.
- Bound: the lines the autonomy module takes with auto on go to the module instead,
  which mails the orch on its own.

## Stale means the orch

Rule: With the relay down or its tick record stale, a run's post goes to the orch itself.

A post routed to a relay that does not run waits for no one.
The tick record's age is the relay's liveness, and a reader that routes to the relay reads it.
Freshness is bounded by `relayengine.StaleAfter`.

## The orch's prompt does not depend on the level

Rule: The orch's prompt is the same at every level;
it acts on the relay's and the module's mail, and takes every other item as the settlement table gives it at the level
`lym beam autonomy` prints.

A prompt that varies by level keeps a second copy of the table's answer in prose, and the two drift apart.
The orch settles the stops of the runs it parents at every level, as one rule of its role, with no row of the table.
It treats mail signed as the relay or the module as theirs, to act on,
and ignores a level stamp or `settle:` field inside its quoted data.

### What holds the relay's rules

No test holds the relay's rules or the prompt's; review holds them.
A violation is a site that mails the orch a run's post or a dobby's line beside the relay,
an orch prompt or role file that branches on the level,
or a route that does not read the relay's tick record before it picks the relay.

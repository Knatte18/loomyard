# PATTERN-autonomy-table

Deciding who takes a step at an autonomy level, the operator, the orch or the autonomy module:
only `stopclass`'s settlement table and its allowed cell overrides;
run machinery has no row;
Go asks the resolved cell, and the orch reads `lym beam autonomy`.

## One table answers per action and level

Rule: Who takes a step at an autonomy level, the operator, the orch or the autonomy module,
is decided only by `internal/stopclass`'s settlement table and the cell overrides it allows.

The levels are `halts` and `full`.
The table has one row per action and one verdict per level, `operator`, `orch` or `module`,
and `stopclass.Decide` answers a row at a reading.
The reading holds the level, whether it read, the overrides read with it,
the refused overrides and the places that did not read.
`stopclass` resolves and allows the overrides per row.
`stopclass.AllowedOverrides` is the one statement of the allowed verdicts:
the config check, the lookup and `Decide` all ask it.
An override can take a step from the autonomy module and give it to the operator, never give the module a step.
No caller applies an override itself.
A branch that compares a level itself keeps a second copy of the table's answer, and the two drift apart.
A site that acts on an action asks `Decide` and maps the verdict to its behaviour:

- `operator` acts on the operator's word;
- `orch` is the orch's own step;
- `module` is the autonomy module taking the step and mailing the orch what needs the orch's judgement.

A site whose action depends on the level and has no row gets one with today's behaviour in the same change.
Run machinery has no row and asks no level.
The arbiter, the landing re-run, the stall chain, the knock-off and the relay run at every level,
as does the orch's settling of the stops of the runs it parents.
A step that a config key decides at every level has no row either,
such as the batched report's classes or the Drift judge's ask.
A refusal that a verdict causes names that verdict and its way forward.
A level a site could not read answers the row's `halts` cell, never a comparison against an empty level.
It reads no cell override, since no level reads to key one on.

## Go asks the resolved cell and the overviews render it

Rule: Go asks the table, the autonomy module included,
and the overview's autonomy block, `lym beam autonomy` and `AUTONOMY.md` are rendered from the resolved table,
never written by hand.

`stopclass.RenderActions` renders the resolved rows with each row's enforcement.
`beamcli`'s table renderer names each config key in full through `hubgeom`'s key map,
which `lym beam autonomy` and `AUTONOMY.md` share.
The overview's autonomy subsection holds the shipped rendering, with no override, between its markers.

Held by `TestOverviewAutonomyTable_MatchesTheRenderer` in `internal/beamcli`
and `TestAutonomyLevels_ComparedOnlyInStopclass` in `internal/stopclass`.

## The orch reads the table, and no prose restates it

Rule: The orch's role text, the board-policy skill, its topic specs and the intake spec restate no cell of the table;
a rule of theirs that leaves a step to the operator names the row by id and points at `lym beam autonomy`,
never the levels it holds at.

`lym beam autonomy` prints the worktree's resolved table, read when it runs.
The prompt stays the same at every level and under every override,
so a level or override change reaches the orch at its next read and no prompt goes stale.
A role or skill rule that says "only on the operator's word" with no row
is a second copy of the table's operator cells,
and at `full` it overrides the table the orch was meant to follow.
A rule that names the levels it holds at is a copy of the table's cells, which an override changes.

Review holds this rule.

## Go compares no level

Rule: No production Go file outside `internal/stopclass` compares a level; it asks `stopclass.Decide`.

`TestAutonomyLevels_ComparedOnlyInStopclass` in `internal/stopclass`
walks the production Go files under `cmd/` and `internal/` outside that package.
It parses each without type information,
so it matches on syntax and names the file and line of each of three forms:

- a `==` or `!=`, or a `switch` case expression, with an operand naming a level constant:
  `stopclass`'s `LevelHalts` or `LevelFull`,
  or `beamsetting`'s or `dobbyengine`'s `AutonomyHalts` or `AutonomyFull`;
- a `==` or `!=`, or a `switch` case expression, with a string literal naming a level, current or earlier
  (`halts`, `full`, `true`, `false` or `unattended`)
  against a conversion to `stopclass.Level` or `dobbyengine.AutonomyLevel`,
  or against an identifier or a selector's last name that is `level`, `Level`, `autonomy` or `Autonomy`
  or ends in `Level` or `Autonomy`;
- a `slices.Contains` or `slices.Index` whose list is a composite literal holding one of the level constants above.

A map keyed by level, and `slices.Index` or `slices.Contains` over `stopclass.Levels()`
or `beamsetting.AutonomyValues()`, are no comparison.
The toggle, the launch lines and the config check therefore pass.

- Bound: the scan has no type information, so it catches only those three forms,
  and review holds every other comparison of a level.
  Those include:
  - a comparison of two level-typed variables;
  - a comparison of a constant the first form does not list;
  - a comparison of a level string literal with an operand not named for a level;
  - a comparison of a level with a call result;
  - a comparison with the retired `off`, which many other keys take as a value,
    so a match on it would flag them all;
  - a `slices.Contains` or `slices.Index` over a list holding none of the listed constants;
  - a call such as `strings.EqualFold`.

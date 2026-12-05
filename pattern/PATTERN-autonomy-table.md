# PATTERN-autonomy-table

Deciding what an autonomy level lets lym or the orch do without the operator: only `stopclass`'s settlement table;
Go branches ask it and the orch's autonomy text renders it.

## One table answers per action and level

Rule: What a level lets lym or the orch do without the operator is decided only by `internal/stopclass`'s settlement table.

The table has one row per action and one verdict per level, and `stopclass.Decide` answers a row at a level.
A branch that compares a level itself keeps a second copy of the table's answer, and the two drift apart.
A site that acts on an action asks `Decide` and maps the verdict to its behaviour:
`operator` acts on the operator's word, `held` refuses, `lym` is lym acting alone.
A site whose action the table lacks gets a row with today's behaviour in the same change.
A refusal that a verdict causes names that verdict and its way forward.
A level a site could not read answers the row's unread column, never a comparison against an empty level.

## The text renders the table

Rule: The orch's autonomy text and the overview's autonomy block are rendered from the table, never written by hand.

`stopclass.RenderActions` renders the rows, and `orchengine.AutonomyTable` fills `role-autonomy-levels.md`'s marker with them;
`stopclass.RenderActionsAt` renders one level's column, which `orchengine.AutonomyTableAt` fills `role-autonomy.md`'s marker with.
The overview's autonomy subsection holds the same rendering between its markers.

Held by `TestOverviewAutonomyTable_MatchesTheRenderer` in `internal/orchengine`.

## Go compares no level

Rule: No production Go file outside `internal/stopclass` compares a level; it asks `stopclass.Decide`.

`TestAutonomyLevels_ComparedOnlyInStopclass` in `internal/stopclass` walks the production Go files outside that package.
It parses each without type information, so it matches on syntax and names the file and line of each of three forms:

- a `==` or `!=`, or a `switch` case expression, with an operand naming a level constant:
  `stopclass`'s `LevelOff`, `LevelHalts` or `LevelFull`, or `beamsetting`'s or `dobbyengine`'s `AutonomyOff`, `AutonomyHalts` or `AutonomyFull`;
- a `==` or `!=`, or a `switch` case expression, with a string literal naming a level (`off`, `halts`, `full`, `true`, `false` or `unattended`)
  against a conversion to `stopclass.Level` or `dobbyengine.AutonomyLevel`,
  or against an identifier or a selector's last name that is `level`, `Level`, `autonomy` or `Autonomy` or ends in `Level` or `Autonomy`;
- a `slices.Contains` or `slices.Index` whose list is a composite literal holding one of the level constants above.

A map keyed by level, and `slices.Index` or `slices.Contains` over `stopclass.Levels()` or `beamsetting.AutonomyValues()`, are no comparison.
The toggle, the launch lines and the config check therefore pass.

- Bound: the scan has no type information, so it catches only those three forms, and review holds every other comparison of a level.
  Those include a comparison of two level-typed variables, of a constant the first form does not list,
  of a level string literal with an operand not named for a level, and of a level with a call result.
  They also include a `slices.Contains` or `slices.Index` over a list holding none of the listed constants, and a call such as `strings.EqualFold`.

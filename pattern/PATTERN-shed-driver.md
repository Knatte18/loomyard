# PATTERN-shed-driver

## Driver

Rule: Driving a shed run:
generic verb bodies only in `internal/shedverbs`,
the step-until-stop loop only in `internal/sheddriver`,
run paths, ids and `Seed` only in `internal/shedrun`. (test)

No `<module>cli` and no producer runs a step-until-stop loop of its own; review holds that.
Batten's InnerRun row checks a child run it does not step, once per pass, and yields when the check ends nothing.
It is no step loop and stays in `internal/battenshed`; a yield is logged at Debug.

The driver's rule table, waits and seams are in `internal/sheddriver`'s package doc.
A rule-table row matches its class by a named error kind, a Stuck cause or the bounce-budget prefix,
never by other message text.
A Stuck after the gate failed on an entry only the run's parent settles (the gate-parent cause),
whether its attempts ran out or the gate ended at once,
is always handed back as the parent's run question.

`sheddriver` is told geometry: it takes every path from its caller,
and reaches recipe behaviour only through `Deps` and `TacklerDeps`.
It imports no `lymcwd`, `loomengine`, `loomshed` or `internal/*cli` package,
and its other imports are the closed `sheddriverAllowedImports`.
Held by `TestToldGeometryInvariant_AllowlistOnly` in `internal/sheddriver`.

### The verb set

`internal/shedverbs` owns the generic `run`, `step`, `status`, `pause` and `goto` verb bodies;
no `<module>cli` reimplements one (review alone).
A recipe's `run` verb may be `internal/sheddriver`'s body,
which steps through `shedverbs`' `--until-stop` and goto bodies and restates neither.
`shedverbs` is no CLI module and is not counted in the cli-cobra entry's tally:
it exposes no `Command()`, only `Verbs(texts, spec)`.

`shedverbs` derives no path and imports no resolver: no `lymcwd`, no `os.Getwd`, no `git rev-parse`.
Nor does it import a `<module>cli`, which keeps `internal/shedcli`'s imports acyclic.
Every run-state path is told through `Spec`, and the loop's through `Spec.Loop`;
the loop reads and copies only the paths it is told there.
`logger.TraceFile` and `logger.TraceDir` are the only path sources admitted:
their results are reported verbatim, never joined, read, written or used to locate run state.
Its non-standard-library imports are the closed `shedverbsAllowedImports`.
Held by the tests in `internal/shedverbs/seam_enforcement_test.go`.

Neither `shedverbs` nor `shedcli` joins the told-geometry bound list in `PATTERN-cwd-resolution`,
which binds engines.
`shedcli` alone of the two resolves, because it reads a seed before it knows which recipe to arm;
every path it touches comes from an `internal/shedrun` constructor, none derived locally.

The `lym shed` recipe table lives in `internal/shedcli` alone, as one map literal reached through accessors.
Every name is armed by exactly one arming function, with no `init()` self-registration.
Held by `internal/shedcli/table_test.go`.

The `step` refusal-kind vocabulary (`shedverbs.StepKinds`) and the full and short envelopes' key sets are closed.
Held by `internal/shedverbs/step_test.go` and `steprecord_test.go`.

`goto` is a history-only outcome: `shedengine.OutcomeGoto`, which no producer returns.
Every reader that validates history outcomes accepts it.

### The run directory

`internal/shedrun` is the sole builder of the run paths under the `shed` segment,
the sole declarer of the run-id vocabulary, `self` included, and the sole parser and writer of `seed.json`.

- No other production file builds a path under the `shed` segment or names `seed.json` in path construction.
- No other package decodes or encodes `Seed`.
- A run-id is validated (`ValidateRunID`) as a single path segment before it is joined onto any anchor.
- Only `shedrun.ResolveRunID` interprets the `self` alias, as the told location's worktree slug.
  No other package resolves `self` or joins `SelfRunID` onto a path itself.

A freshly forked weft branch never carries its parent's shed run records:
`fabricengine.Add` drops them in the pair's first weft commit, and the adopt path drops nothing.

## Stop chain

Rule: A shed run's stop: rule table, tackler, arbiter, then parent, for every recipe;
a stop the driver's arbiter seam marks as judged first, by row and reason, skips the tackler;
the `shed.arbiter`, `shed.arbiter_timeout_min` and `shed.arbiter_max_spawns` keys,
batten's overridable by the `batten` keys of the same names, a loom recipe's own via its profile block.

Review alone holds it.

## Transient stop

Rule: Marking a failure transient:
only `internal/shedengine`'s mark, translated by `internal/shedtransient` at a producer or step-bootstrap boundary;
never on a gate verdict.

Review alone holds it.

## Shared machinery

Rule: Adding what every phase machine needs:
once, in shed's packages, never in one recipe's or module's own package.

Review alone holds it.

// Package shedbuild owns the recipe file format.
// It decodes a recipe document into a Recipe.
// It assembles a Recipe and a shedrecipe.Env into a []shedengine.ProducerDef.
//
// A recipe may set a top-level amendment_target, which Parse decodes without checking that it names a row.
// A top-level contract is empty or `loom`, and a top-level verify_source is empty, `plan` or `tree_scope`.
// Build checks a recipe declaring `contract: loom` against the loom contract.
// A new loom recipe needs no change to that check.
//
// # Block rows
//
// A block row (block or block_gate set) names a recipe to run inline and the check that gates it.
// It carries only name, block, block_gate and on_done, and no engine.
// Row.SkipTo and Row.BlockPath sit outside the format and are set only by expansion.
// Expand inlines each block row's sub-recipe at build time, and Build and RoutingFrom take the expanded recipe.
// A block row's entry gate is the check its block_gate names, never an entry_gate.
//
// # Plan-ahead facts
//
// An expanded Recipe answers what a start ahead of unlanded dependencies reads of its rows.
// HoldsRow finds a row by name.
// WritesDiscussion tells whether a run writes a Discussion of its own.
// PlannedRows lists the main line past the plan's approval.
// The answers come from the rows and their approve_seam values, never from the recipe's name.
//
// # Entry gate
//
// A row may carry an optional entry_gate, one check or a list of checks that must all hold.
// A check is one of three forms, with no or, no arithmetic and no other expression:
//
//	<operand>
//	<operand> == <literal>
//	<operand> != <literal>
//
// An operand is `module.key`, a key of a registered config module named by its dotted path.
// It may instead be `budget.<Segment>`, a review segment's resolved soft cap.
// A literal is a YAML scalar; an unquoted one holds no whitespace.
// A bare `module.key` operand must hold a bool and holds when it is true.
// A bare `budget.<Segment>` operand holds when it is non-zero.
// A gate skips only its own row.
//
// This package holds PATTERN-cwd-resolution:
// the package derives no path of its own.
// It defines no on-disk location for recipe files.
//
// Parse is filesystem-free, but Build is not: some registry constructors reach disk at construction time.
// Building a bouncer row creates its resolved run directory and probes its rubric stencil at once.
// Building a burler-round row only creates its run directory.
package shedbuild

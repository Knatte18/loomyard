// Package battenshed owns the task-worktree batten producers.
// The producers create the task worktree and seed its own inner run.
// They run that run inside the worktree to a terminal state, land it into the prime, and tear the pair down.
// Any producer list may name them by reference.
// The package also declares batten's config module, batten.yaml (config.go).
//
// Told-geometry tier: this package takes every absolute path it operates on from its caller,
// and it has no direct production import of internal/lymcwd, per PATTERN-cwd-resolution.
// Its seam_enforcement_test.go enforces that membership mechanically.
//
// This package describes one repository throughout.
// It is not in the Fabric Vocabulary Invariant's owner set.
// None of its identifiers, string literals, or comments may name either fabric-internal side;
// write "the task worktree" and "the pair" instead.
//
// A batten run is one pass after another:
// "lym batten run <slug>" runs one pass and exits.
// The InnerRun row never waits inside a Call: a Call is one pass.
// A running child is checked without a time limit;
// "lym batten pause" (honoured at the next pass), cancellation and the notices bound the wait.
// A halted child (blocked, paused or failed) is a budget-exempt wait, not a failure of the Run-Shed row,
// and the wait reason gives the resume command, "lym loom resume".
// A notice is one line, sent once per episode and informational: a delivery failure is only warned about.
//
// Besides the producers, the package offers what a caller outside the rows needs to read and clear a run's records.
// batten.yaml also holds the entry gates and commands of the rows that open, seed and close the task's windows.
// No row closes an IDE window, since VS Code's command line offers no way to close one.
//
// A driver that finishes normally leaves its strand and its run directory behind, by design.
// Only the whole-worktree teardown row cleans up, by removing the worktree they live in.
//
// The package never imports fabric, so the create closure its caller provides alone builds a PreconditionError.
// It keeps its own copy of its context-error and stuck-report helpers, as each producer-owning package does,
// so that no package depends on another only to share them.
package battenshed

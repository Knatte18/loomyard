// Package burlercli is the `lym burler` command tree: the debug-only CLI over internal/burlerengine.
//
// # The verbs
//
// `lym burler run` drives one review+fix round from a profile file, in hub mode or standalone.
// The round is two sequential sessions:
// the reviewer under the role burler-review, then the fixer under the role burler-fix.
// The fixer runs only when the review reached done and the engine accepted it.
// An unknown `fix-fan` is refused before any spawn.
// A review with no findings spawns no fixer, and the envelope reports `fixSkipped`.
// A reviewer that died or timed out is the envelope's outcome, and runs no fixer.
//
// Inside a tent the verb refuses, naming the host shell:
// it reads a profile file its caller names, which no broker request carries.
// Burler inside a loom step runs in that step's host runner and never reaches this verb.
//
// `lym burler validate-review <review-file>` is the review gate's read-only self-check.
// It needs no hub or mode, and resolves the worktree from the seam cwd.
//
// # Wiring
//
// The package is the module's claudeengine wiring point:
// wiring.go builds the engine stack for whichever mode wins, and cli.go holds the command tree alone.
package burlercli

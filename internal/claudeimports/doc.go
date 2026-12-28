// Package claudeimports expands the `@` imports of a Claude instruction file by Claude Code's rule.
// An import is an `@` that opens a line or follows whitespace, followed by a path.
// It imports the standard library and `internal/codefence` only.
package claudeimports

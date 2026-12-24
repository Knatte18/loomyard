// Package helpcli provides the cobra command tree for `lym help`.
// It replaces cobra's built-in help command on the root.
//
// For a command that exists, `lym help [<command>...]` keeps cobra's behaviour:
// bare `lym help` prints the root's help, and a command path prints that command's help.
// `lym help` also completes command names from the root.
//
// # Index
//
// `lym help index [--audience <audience>]` prints the command index.
// It is a nested markdown list of one line per command of the running binary.
// The audience annotation each invocable command carries filters it.
// The audience is `operator` by default; `role` and `internal` print the other two classes.
// A group appears only when a command under it is in the selected audience.
// The index cannot drift from the binary.
//
// # Wiring
//
// The module reads no stencils and carries the stencil-seed skip annotation, so it stays silent.
// Mount it on the root with `SetHelpCommand` followed by `InitDefaultHelpCmd`,
// which puts the command in the root's children before any execution.
package helpcli

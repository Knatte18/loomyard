// Package tierlint checks Go test files against the repository's test tier rule.
// Each test function opens with `tiergate.Require` naming its tier, and the test functions of one file name one tier.
// A test of the network module names its tier through `tiercheck.Require`.
// No test file holds an `Example` function, and no file's build constraint names a tier tag or a retired tier spelling.
// The check parses each file, so a function inside a string literal is not a function of the file.
//
// FileFailure checks the source of one file.
// Lint checks the `_test.go` files a worktree's working tree changes against a base, untracked files included,
// so a gate catches a break in the files a change touches without scanning the whole tree.
// A path under a directory whose name holds `testdata` is a fixture and is not checked.
// Nor is a path under `.git`, `_lym`, `.lym`, `_mill`, `.scratch`, `.wiki` or `_raddle`,
// and a changed path the working tree no longer holds, deleted or renamed away, is skipped.
// Lint is told the worktree and the base and resolves no cwd.
//
// The rule holds only in a repository whose tests select their tier through `tiergate`,
// so a gate key runs Lint only when its hub lists the lint step.
package tierlint

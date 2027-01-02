// Package golint runs golangci-lint over the Go lines a worktree changes.
//
// Lint returns one line per finding on a line the working tree changed since a base commit.
// Uncommitted edits and untracked files are included, and a finding on any older line is left out.
// Only the packages that hold a changed Go file are analysed, each in the module it belongs to.
//
// The repository chooses what is judged, in two files at the root of the worktree:
//   - ConfigFile names the linters and their settings.
//   - ModFile pins the program's version in a `tool` line, with its checksums in the `.sum` file beside it.
//     A machine therefore never judges with another version, whatever golangci-lint its PATH holds.
//
// Go builds the program from its module cache and keeps the built one in its build cache.
// A machine whose module cache lacks the program fetches it, and Lint returns an error that says so when it cannot.
//
// Bound: a file that this platform's build leaves out is not judged.
// Bound: a change that moves a fault to a line it does not touch is not seen.
// Bound: a file whose path git quotes, such as one with a non-ASCII name, is not judged.
package golint

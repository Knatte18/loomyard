// reader.go declares the Reader a language supplies to the derivation, and the Scope a derivation answers with.

package importimpact

import "github.com/Knatte18/loomyard/internal/langtable"

// SnapshotDirName is the directory that snapshot tests keep their expected values in, beside the test file.
const SnapshotDirName = "__snapshots__"

// Scope is the answer of a derivation.
type Scope struct {
	// Whole is set when the derivation cannot narrow the run,
	// and Fallback says why.
	Whole    bool
	Fallback string
	// Files are the selected test files, relative to the tier's dir, sorted.
	Files []string
	// NoTestFile is set when a non-empty change selected no test file.
	NoTestFile bool
	// Changes are the changed files that count, in path order; nil when Whole is set.
	Changes []Change
}

// Change is one changed file and the test files it selects.
type Change struct {
	// File is the changed file's worktree-relative slash path.
	File string
	// Tests are the test files the change selects, relative to the tier's dir, sorted; empty when it selects none.
	Tests []string
}

// Reader is a language's import reader: what the derivation needs of a language beyond its row's facts.
// S is the reader's specifier, one import as the reader reads it from a scanned file.
type Reader[S any] interface {
	// Imports returns the specifiers the source of file imports.
	// file is the file's slash path from the root of the scanned tree.
	Imports(file string, source []byte) []S
	// Resolver returns the resolution of a specifier to the files it names among files.
	// files are slash paths from the root of the scanned tree.
	// dir is that root's slash path from the worktree, "." for the worktree itself.
	Resolver(dir string, files []string) func(specifier S) []string
	// ForcesWhole reports whether a changed source file, by worktree-relative slash path, makes the derivation run whole.
	ForcesWhole(rel string) bool
	// SelectsBelow reports whether file, once in the closure, selects every test file in its directory and below.
	// file is a slash path from the root of the scanned tree.
	SelectsBelow(file string) bool
	// TestSide reports whether rel, a worktree-relative slash path, belongs to the tests rather than the code they test.
	// A run of a diff's changed tests on the diff's base keeps the working-tree text of such a file.
	TestSide(row langtable.Row, rel string) bool
	// DropsFile reports whether the file at the worktree-relative slash path rel is one the language's tools write.
	DropsFile(rel string) bool
	// DropsDir reports whether the directory at the absolute path dir holds only what the language's tools write.
	DropsDir(dir string) bool
}

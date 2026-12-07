// Package importimpact derives the test files a narrowed gate tier runs, by import closure over a language's source.
// A scope kind that narrows by imports supplies a Reader of its language and the hub's language row;
// the package holds what every such kind shares, and reads no file format of its own.
// It is told absolute paths and resolves no cwd.
//
// A derivation starts from a diff's changed files or from a plan's seeded files.
// DeriveDiff diffs a base to the working tree, untracked files included, and DeriveChanges takes the changed paths.
// Both first drop the paths a language's tools write.
// Such a path lies below a directory the row's tool paths name, or one the reader drops, or is a file the reader drops.
// They drop the inert paths next, and a change left empty is the empty scope.
// DeriveSeeds starts from a plan's seeds.
// A seed's file is a changed file, and its caller resolves a seed's name to files.
// It drops an inert seed file, and seeds left empty are the empty scope.
//
// The closure starts from the changed files, deleted and renamed-away paths included.
// It adds every scanned file that imports a file in it, until nothing changes.
// A file imports what the reader's specifiers of it resolve to, among the scanned files and the changed paths.
// A test file is one whose base name the row's test-file patterns name; a test file in the closure is selected.
// A file in the closure that the reader says selects below selects every test file in its directory and below.
// A non-empty change that selects no test file sets NoTestFile.
//
// A derivation returns the Whole scope, with the reason, when:
// the base is empty or is not an ancestor of HEAD;
// a changed path or seed file is neither inert nor of one of the row's source extensions;
// the reader says a changed source file forces a whole run;
// a changed source file lies outside the tier's `dir`;
// a seed names neither a file nor a name, or a seed's name resolves to no file;
// or a git read, the scan or a source read fails.
// The scan reads the source files below the tier's `dir`.
// It skips the row's tool paths, the directories the reader drops, `.git`, `_lym`, `.lym` and `.scratch`.
// Git runs through `impactset` only, and the package spawns nothing else.
// A cancelled ctx is the one error, checked before each git read.
//
// Bound: the closure misses a file imported only through a computed name, and a file a test reads by path.
// The whole gates catch those.
package importimpact

// Package importimpact derives the test files a narrowed gate tier runs, by import closure over a language's source.
// A derivation takes a Reader of the language and the language's row;
// the package holds what every language shares, and reads no file format of its own.
// It is told absolute paths and resolves no cwd.
//
// A derivation starts from a diff's changed files or from a plan's seeded files.
// DeriveDiff diffs a base to the working tree, untracked files included, and DeriveChanges takes the changed paths.
// Both drop the paths a language's tools write.
// Such a path is a file the reader drops or one below a directory the reader drops.
// A file git does not track is such a path too below a directory the row's tool paths name.
// A file git tracks there, now or at the base, is source like any other.
// They drop the inert paths too, and a change left empty is the empty scope.
// DeriveSeeds starts from a plan's seeds.
// A seed's file is a changed file that counts as tracked, and a seed's name stands for the files it resolves to.
// It drops an inert seed file, and seeds left empty are the empty scope.
//
// The closure starts from the changed files, deleted and renamed-away paths included.
// It holds too every scanned file that imports a file in it.
// A file imports what the reader's specifiers of it resolve to, among the scanned files and the changed paths.
// A test file is one whose base name the row's test-file patterns name; a test file in the closure is selected.
// A file in the closure that the reader says selects below selects every test file in its directory and below.
// A non-empty change that selects no test file sets NoTestFile.
// Changes names the test files each changed file selects by itself, so a caller can tell one that selects none.
//
// A derivation returns the Whole scope, with the reason, when:
// the base is empty or is not an ancestor of HEAD;
// a changed path or seed file is neither inert nor of one of the row's source extensions;
// the reader says a changed source file forces a whole run;
// a changed source file lies outside the tier's `dir`;
// a seed names neither a file nor a name, or a seed's name resolves to no file;
// or a git read, the scan or a source read fails.
// The scan reads the files below the tier's `dir` that have one of the row's source, runner or component extensions,
// so a chain of imports may pass through a file whose own change runs whole.
// It skips the directories the reader drops, `.git`, `_lym`, `.lym` and `.scratch`.
// Below the row's tool paths it reads only the files git tracks and the seeds' own.
// WalkFiles offers that walk to a reader that looks for other files.
// TestSupport scans the same way for the files that serve tests alone though they lie among the code.
// ChangedHelpers does for the test files that reach a changed file of the test side, through files of that side alone.
// The package spawns nothing but git.
// A cancelled ctx is the one error.
//
// Bound: the closure misses a file imported only through a computed name, and a file a test reads by path.
// It also misses an import chain that leaves the tier's `dir` and comes back.
// The whole gates catch those.
package importimpact

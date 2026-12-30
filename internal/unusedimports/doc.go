// Package unusedimports removes the imports a language's own tool calls unused from the files a branch changed.
// So no agent spends a turn on them, and no build need fail on one.
//
// A removal is a lint fix, not formatting: it changes code, and a wrong one breaks the build.
// So the step checks itself by building the worktree, with no test run.
// It runs each distinct build step of the languages it removed imports from once:
//
//   - When they all pass, the step commits the removal.
//     The commit joins the formatted-trees record, so a gate pass of the earlier tree carries over.
//     It does not join when the tool also changed a string literal, as by writing other line breaks.
//   - When one fails or cannot run, the step puts every file back and leaves a note.
//
// The step removes nothing from the files of a language no build step checks, and leaves a note.
//
// Step runs only on a clean worktree.
// It puts back every tracked file it or the build changed, bar the removal it commits.
// Bound: it leaves an untracked path that git does not ignore, such as a build output.
// Such a path leaves the tree dirty.
// Bound: a process killed between the removal and the commit leaves the removal uncommitted.
//
// # Files left alone
//
// The step leaves alone a file the caller's Leave names, for code outside the hub's own build.
// It leaves alone a file of any language under a `testdata` directory, which is a fixture a test reads.
// It leaves alone a file of a language whose row names the import remover kind `none`.
// Bound: any other file can lose an import that only code the build skips needs, and the build passes all the same.
// Code under another build property or an unset conditional symbol is such code.
//
// # Import removers
//
// A file's extension picks its language row, and the row's import remover kind picks its import remover.
//
//   - `dotnet-style` runs `dotnet format style` for the diagnostic IDE0005 alone, once per project.
//     Each file's project is the `.csproj` in the nearest directory above it.
//     A project whose files are too many for one command gets several runs, each over some of them.
//     A run loads and restores the project, so it is slow.
package unusedimports

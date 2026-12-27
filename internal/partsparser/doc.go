// Package partsparser is the SOLE parser of the parts file, `_lym/parts/parts.md`.
// It is also the SOLE declarer of the parts directory's paths.
// The file splits a task into parts, and each part has a contract.
// A contract names the decisions it covers, what it takes in, what it delivers and the exports other parts may use.
// The file also lists the shared spots no single part owns.
// The package reads the file into a Parts model and judges the model against the decision record's ids,
// with each export judged as something the cards create.
// It does so for a model in memory or for the files on disk.
// An export is a `plan:` handle or a file path the worktree does not hold yet.
// A handle is held to the plan's own name checks, under the language of the source file its unit names.
// A handle whose unit names no source file is checked under each language of its owner's other files.
// Its owner is the part or the shared spot that exports it.
// When those name no source file either, the handle is checked under the plan format's absent language.
// The package also names the paths under the parts directory.
// ArchivePrefix starts the name of every archive directory under it.
// A part directory holds a plan in the plan format.
// The format of the parts file is pinned in contracts/specs/loom-parts-spec.md.
package partsparser

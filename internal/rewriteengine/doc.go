// Package rewriteengine divides a repository-wide rewrite of comments and doc files among agents and checks their work.
//
// A rewrite goes in rounds: short comment blocks, then long ones with missing docstrings, then doc files.
// A round's files are packed into blocks, one per worker, and neighbouring blocks into areas, one per lead.
// A block of a source round has a reviewer besides its worker.
// A source file too large for the round's workers is the exception:
// one worker on a larger model takes it alone, for the text of every source round, without a reviewer.
// A finished block is judged by the transcripts of its agents and by whether its source files differ in comments alone.
// A directive comment, such as a build constraint or a lint suppression, counts as code.
// So does the comment directly above an import of "C" in a Go file, since it holds C code.
// So do the `>>>` examples of a Python docstring and the code blocks of a Rust doc comment, since test runners run them.
// Layout does not count, and the check formats the block's source files.
// The context a finished block's worker used is kept as a measurement,
// and the measurements of a round on one model and effort give the rate its later blocks are sized by.
// Blocks that no measurement covers are sized by the round's own default rate,
// and the block of a large file by a fixed rate of its own.
//
// The package also holds two edits that need no agent, and runs them over the files a caller names.
// One puts the prose of a Markdown text on one sentence or clause per line and changes whitespace alone.
// The other replaces a word by another in a text of any language, keeps its case and names each place it cannot judge.
// Neither is a part of a round or of the check of a block.
package rewriteengine

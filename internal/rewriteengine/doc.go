// Package rewriteengine divides a repository-wide rewrite of comments and doc files among agents and checks their work.
//
// A rewrite goes in rounds: short comment blocks, then long ones with missing docstrings, then doc files.
// A round's files are packed into blocks, one per worker, and neighbouring blocks into areas, one per lead.
// A block of a source round has a reviewer besides its worker.
// A source file too large for the round's workers is the exception:
// one worker on a larger model takes it alone, for the text of every source round, without a reviewer.
// A finished block is judged by the transcripts of its agents and by whether its source files differ in comments alone.
// A directive comment, such as a build constraint or a lint suppression, counts as code.
// Layout does not count: the check sets it right by formatting the block's source files.
// Each agent starts on a short prompt that names the file of its full one, and a block whose agent never read it fails.
// The context a finished block's worker used is kept as a measurement,
// and the measurements of a round on one model and effort give the rate its later blocks are sized by.
// Blocks that no measurement covers are sized by the round's own default rate,
// and the block of a large file by a fixed rate of its own.
package rewriteengine

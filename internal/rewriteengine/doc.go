// Package rewriteengine divides a repository-wide rewrite of comments and doc files among agents and checks their work.
//
// A rewrite goes in rounds: short comment blocks, then long ones with missing docstrings, then doc files.
// A round's files are packed into blocks, one per worker, and neighbouring blocks into areas, one per lead.
// A finished block is judged by its worker's transcript and by whether its source files differ in comments alone.
// A directive comment, such as a build constraint or a lint suppression, counts as code.
// The context a finished block's worker used is kept as a measurement,
// and the measurements of a round on one model and effort give the rate its later blocks are sized by.
// Blocks that no measurement covers are sized by the round's own default rate.
package rewriteengine

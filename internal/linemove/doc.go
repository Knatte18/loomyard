// doc.go carries the package godoc for linemove: what a move does to the moved block and to the blank lines around it.

// Package linemove moves a span of whole lines out of one text into another, or to another place in the same text,
// so a block of code changes files byte for byte without being retyped.
//
// The moved lines keep their bytes;
// only a last line that lacks a line break gains one, since it no longer ends its text.
// Each end of the block gets one blank line between it and its new neighbour.
// No blank line is added beside a neighbour that is blank already, or at an end that meets the edge of the text.
// Nor is one added in a move within a text when that end and its new neighbour were lines of one comment before the move.
// The caller tells which lines are one comment, since that depends on the text's language.
// The gap the block leaves closes to at most one blank line,
// and a cut at the end of a text leaves no blank last line behind.
// A line holding only white space counts as blank.
// A byte order mark stays at the start of the text it opens, whichever lines move.
//
// The package does no I/O: it takes texts and returns the new ones.
package linemove

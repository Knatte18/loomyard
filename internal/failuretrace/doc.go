// Package failuretrace traces a failed verify log to the plan cards whose targets hold the failing code.
// The log comes from a failed Finalize verify.
// The result is the landing failure record's `cards`, `later_range` and `untraced`,
// so a reviewer starts a fix from the commits that wrote the failing members.
//
// It stands apart from the landing and loom producer packages, so that they link no tree-sitter grammar.
//
// Only Go test and build output is read, and each location is placed relative to the repository root.
// A location that is a standard-library or dependency frame is dropped.
// An opaque identity carries no package, so its bare and `./`-relative locations are untraced as written.
// The number of placed locations is capped.
//
// A location inside a member matches every card with a target that holds one of its member glyphs or its file.
// A location inside no member, such as an unused import,
// matches every card with a target that holds the file or its self glyph,
// or a member target that resolves into that file at the head.
// A member target that resolves nowhere at the head, such as one its card deletes, renames or moves out,
// matches when it sat in that file at its batch's start.
// A rejected location is untraced, and so is a location that matches no card.
//
// A card the run state holds no record of reads as batch 0 with an empty range.
//
// The trace often names no card:
// a failure in code no card touched, or in a location the log does not print, lands in untraced,
// and the failure record is then as it was without a trace.
package failuretrace

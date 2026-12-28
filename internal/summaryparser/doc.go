// Package summaryparser is the sole declarer of the final-summary artifact's filename and the sole parser of its format.
// It takes told paths, or content read elsewhere, and declares no directory of its own:
// the containing directory is passed in, already resolved.
// It imports the standard library and `internal/codefence` only,
// so a second last-content producer can satisfy the same read contract without depending on any producer.
package summaryparser

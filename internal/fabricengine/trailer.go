// trailer.go holds TaskCommitOf, the read of the code-side commit a records commit message names.
// The rules of the commit trailers are in internal/fabriccore's trailer.go.

package fabricengine

import (
	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
)

// TaskCommitOf returns the code-side commit a records commit message names in its trailer.
// The bool is false when the message carries no such trailer.
func TaskCommitOf(message string) (string, bool) {
	return fabriccore.TrailerValue(message, fabriclayout.WarpSHATrailerKey)
}

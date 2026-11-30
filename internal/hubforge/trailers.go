// trailers.go holds the commit-trailer keys a test outside fabric's owner set plants or reads on a records commit.

package hubforge

import "github.com/Knatte18/loomyard/internal/fabriclayout"

// CodeTipTrailerKey is the trailer key of a records commit whose value is the code commit it was made at.
const CodeTipTrailerKey = fabriclayout.WarpSHATrailerKey

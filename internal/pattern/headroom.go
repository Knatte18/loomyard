// headroom.go holds the pure growth check of the overview against the headroom line.

package pattern

import "fmt"

// HeadroomLimit returns the size in bytes the overview may reach before its growth counts against a branch.
// base is the overview's content at the branch's base; a nil or empty base means the overview was absent there.
// mergedBytes is the size merges of the parent left the overview at, or 0 where no merge raised it.
// It raises the limit up to MaxOverviewBytes only, so a merged overview still answers to the hard cap.
func HeadroomLimit(base []byte, mergedBytes int) int {
	return max(len(base), HeadroomBytes, min(mergedBytes, MaxOverviewBytes))
}

// Headroom reports a finding when the overview grew past its HeadroomLimit.
// base and head are the overview's content at the base and at the head;
// a nil or empty base means the overview was absent there and counts as zero bytes.
// mergedBytes is the size merges of the parent left the overview at, or 0 where no merge raised it.
// The finding names the bytes to cut: the smallest cut that passes.
func Headroom(base, head []byte, mergedBytes int) (Finding, bool) {
	limit := HeadroomLimit(base, mergedBytes)
	if len(head) <= limit {
		return Finding{}, false
	}
	return Finding{
		Kind:    KindOverviewHeadroom,
		Subject: overviewFileName,
		Message: fmt.Sprintf("overview grew to %d bytes from %d, past the %d-byte headroom line; cut %d bytes", len(head), len(base), HeadroomBytes, len(head)-limit),
	}, true
}

// correspondence.go holds the rules of which warp and weft commits belong together.
// They rebuild the index of the pairs from the scanned trailers and find a surviving entry after warp was rewritten.
// They also find the weft commit that belongs to a warp commit.

package fabriccore

import "sort"

// CorrespondenceEntry records which weft commit corresponds to a warp commit.
type CorrespondenceEntry struct {
	WarpSHA string
	WeftSHA string
	// WarpSeq is the warp commit's first-parent commit count, the order of the index;
	// 0 means unknown.
	WarpSeq int
}

// ScannedTrailer is one weft commit that carries a Warp-SHA trailer.
type ScannedTrailer struct {
	WeftSHA string
	// WarpSHA is the trailer's value.
	WarpSHA string
}

// RebuiltCorrespondence returns the index entries of the scanned trailers, ordered by warp sequence.
// scanned lists the commits newest first in topological order.
// A warp SHA recorded by several weft commits keeps the newest one.
// seqs holds each warp SHA's sequence.
// A warp SHA missing from it, such as one a history rewrite removed, is kept and takes the sequence 0.
// Entries of equal sequence keep the order their warp SHAs were first recorded in, oldest first.
func RebuiltCorrespondence(scanned []ScannedTrailer, seqs map[string]int) []CorrespondenceEntry {
	// A warp SHA is often recorded by more than one weft commit.
	// A later tags-only or unchanged-content commit at the same warp HEAD is an empty commit.
	// Its tree equals its parent's, so letting it win loses nothing.
	byWarpSHA := make(map[string]CorrespondenceEntry, len(scanned))
	var order []string
	for i := len(scanned) - 1; i >= 0; i-- {
		trailer := scanned[i]
		if _, seen := byWarpSHA[trailer.WarpSHA]; !seen {
			order = append(order, trailer.WarpSHA)
		}
		byWarpSHA[trailer.WarpSHA] = CorrespondenceEntry{WarpSHA: trailer.WarpSHA, WeftSHA: trailer.WeftSHA, WarpSeq: seqs[trailer.WarpSHA]}
	}

	entries := make([]CorrespondenceEntry, 0, len(order))
	for _, warpSHA := range order {
		entries = append(entries, byWarpSHA[warpSHA])
	}
	sort.SliceStable(entries, func(i, j int) bool { return entries[i].WarpSeq < entries[j].WarpSeq })
	return entries
}

// NamedWeftCommit returns the weft commit whose trailer names the first warp commit of line that any trailer names.
// line is a warp commit and its first-parent ancestors, and scanned the weft commits, both newest first.
// Of several weft commits naming that warp commit, the newest answers.
// It returns false when no trailer names a commit of line.
func NamedWeftCommit(line []string, scanned []ScannedTrailer) (string, bool) {
	newest := make(map[string]string, len(scanned))
	for _, trailer := range scanned {
		if _, seen := newest[trailer.WarpSHA]; !seen {
			newest[trailer.WarpSHA] = trailer.WeftSHA
		}
	}
	for _, warpSHA := range line {
		if weftSHA, named := newest[warpSHA]; named {
			return weftSHA, true
		}
	}
	return "", false
}

// ReachableAnchor returns the newest of entries, which are ordered oldest first, whose warp SHA reachable reports true.
// reachable must answer ancestry, not object existence.
// When no entry is reachable, it returns a zero entry, false, and nil.
func ReachableAnchor(entries []CorrespondenceEntry, reachable func(warpSHA string) (bool, error)) (CorrespondenceEntry, bool, error) {
	for i := len(entries) - 1; i >= 0; i-- {
		ok, err := reachable(entries[i].WarpSHA)
		if err != nil {
			return CorrespondenceEntry{}, false, err
		}
		if ok {
			return entries[i], true, nil
		}
	}
	return CorrespondenceEntry{}, false, nil
}

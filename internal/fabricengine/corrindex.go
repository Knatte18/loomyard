// corrindex.go holds the correspondence index: a sorted, file-backed cache of the warp<->weft SHA correspondence.

package fabricengine

import (
	"sort"

	"github.com/Knatte18/loomyard/internal/state"
)

// corrEntry pairs a warp commit with its weft commit.
// WarpSeq is the warp commit's first-parent commit count, or 0 when a rebuild could not count it.
type corrEntry struct {
	WarpSHA string `json:"warp_sha"`
	WeftSHA string `json:"weft_sha"`
	WarpSeq int    `json:"warp_seq"`
}

// corrIndex is a file-backed cache of correspondence entries, ordered by WarpSeq.
// Derived state;
// weft trailers remain the sole source of truth.
type corrIndex struct {
	path string
	recs []corrEntry
}

// loadCorrIndex reads the index at path under a lock on path+".lock".
// A missing file yields an empty index.
func loadCorrIndex(path string) (*corrIndex, error) {
	recs, _, err := state.ReadJSON[[]corrEntry](path, path+".lock")
	if err != nil {
		return nil, err
	}
	// Re-sort defensively: the file may have been hand-edited.
	sort.SliceStable(recs, func(i, j int) bool { return recs[i].WarpSeq < recs[j].WarpSeq })
	return &corrIndex{path: path, recs: recs}, nil
}

// record upserts e by WarpSHA and re-sorts by WarpSeq, so the last recorded entry wins among equal WarpSeq.
// Entries another process wrote after ix was loaded are kept.
// The write serialises against other writes to the file, but not against the scan-to-write span of RebuildIndex:
// a scan that reads before this write and writes after it still loses this entry.
func (ix *corrIndex) record(e corrEntry) error {
	var next []corrEntry
	err := state.UpdateJSON(ix.path, ix.path+".lock", func(cur []corrEntry, _ bool) ([]corrEntry, error) {
		next = make([]corrEntry, 0, len(cur)+1)
		for _, existing := range cur {
			if existing.WarpSHA == e.WarpSHA {
				continue
			}
			next = append(next, existing)
		}
		next = append(next, e)
		sort.SliceStable(next, func(i, j int) bool { return next[i].WarpSeq < next[j].WarpSeq })
		return next, nil
	})
	if err != nil {
		return err
	}
	ix.recs = next
	return nil
}

// exact returns the entry for warpSHA, and reports whether the index holds one.
func (ix *corrIndex) exact(warpSHA string) (corrEntry, bool) {
	for _, e := range ix.recs {
		if e.WarpSHA == warpSHA {
			return e, true
		}
	}
	return corrEntry{}, false
}

// nearestAtOrBefore returns the entry with the greatest WarpSeq at or before seq.
// When several entries share that WarpSeq, it returns the last recorded one.
func (ix *corrIndex) nearestAtOrBefore(seq int) (corrEntry, bool) {
	idx := sort.Search(len(ix.recs), func(i int) bool { return ix.recs[i].WarpSeq > seq })
	if idx == 0 {
		return corrEntry{}, false
	}
	return ix.recs[idx-1], true
}

// entries returns a copy of the index's entries, ordered by WarpSeq.
func (ix *corrIndex) entries() []corrEntry {
	cp := make([]corrEntry, len(ix.recs))
	copy(cp, ix.recs)
	return cp
}

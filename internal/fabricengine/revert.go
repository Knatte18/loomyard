// revert.go resolves a warp SHA to the weft SHA it corresponds to, through the correspondence index.

package fabricengine

import (
	"fmt"
)

// revertResolution is the entry a warp SHA resolved to, and whether the SHA had an exact entry.
type revertResolution struct {
	Exact bool
	Entry corrEntry
}

// classifyCorrespondence resolves targetSHA, whose ordering position is targetSeq, against ix.
// An exact match wins; otherwise the nearest at-or-before entry is used and Exact is false.
// It returns a wrapped ErrNoCorrespondence when ix has no entry at or before targetSeq.
func classifyCorrespondence(ix *corrIndex, targetSeq int, targetSHA string) (revertResolution, error) {
	if entry, ok := ix.exact(targetSHA); ok {
		return revertResolution{Exact: true, Entry: entry}, nil
	}
	if entry, ok := ix.nearestAtOrBefore(targetSeq); ok {
		return revertResolution{Exact: false, Entry: entry}, nil
	}
	return revertResolution{}, fmt.Errorf("%w: warp SHA %s", ErrNoCorrespondence, targetSHA)
}

// resolveRevertTarget resolves warpSHA to the weft SHA that a diff since warpSHA bridges to.
// On a stale hit it rebuilds the index once and resolves again.
// It returns a wrapped ErrStaleSHA when the resolved weft SHA still does not exist after the rebuild.
func (f *Fabric) resolveRevertTarget(warpSHA string, targetSeq int) (revertResolution, error) {
	path, err := f.corrIndexPath()
	if err != nil {
		return revertResolution{}, err
	}
	ix, err := loadCorrIndex(path)
	if err != nil {
		return revertResolution{}, err
	}

	res, err := classifyCorrespondence(ix, targetSeq, warpSHA)
	if err != nil {
		return revertResolution{}, err
	}
	if f.records.SHAExists(res.Entry.WeftSHA) {
		return res, nil
	}

	staleWeftSHA := res.Entry.WeftSHA
	if err := f.RebuildIndex(); err != nil {
		return revertResolution{}, err
	}
	ix, err = loadCorrIndex(path)
	if err != nil {
		return revertResolution{}, err
	}
	if res, err = classifyCorrespondence(ix, targetSeq, warpSHA); err == nil && f.records.SHAExists(res.Entry.WeftSHA) {
		return res, nil
	}

	return revertResolution{}, fmt.Errorf("%w: warp SHA %s, weft SHA %s", ErrStaleSHA, warpSHA, staleWeftSHA)
}

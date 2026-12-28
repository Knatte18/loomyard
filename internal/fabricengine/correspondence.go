// correspondence.go reads which warp and weft commits belong together from the weft history's Warp-SHA trailers.

package fabricengine

import (
	"fmt"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitrepo"
)

// warpSeq returns warpSHA's first-parent commit count in the warp repo.
func (f *Fabric) warpSeq(warpSHA string) (int, error) {
	seq, err := f.code.CountCommits(gitrepo.CommitQuery{Tips: []string{warpSHA}, FirstParent: true})
	if err != nil {
		return 0, fmt.Errorf("fabricengine: count first-parent commits for warp SHA %s in %s: %w", warpSHA, f.warpPath, err)
	}
	return seq, nil
}

// scanWarpSHATrailers returns every commit in the weft repo's current branch history that carries a Warp-SHA trailer.
// An unborn HEAD yields no commits.
//
// Commits come in topological order, not by date:
// a snapshot commit can arrive from another machine whose skewed clock stamps an older baseline with a newer date,
// and a date-ordered scan would then pick it and under-report staleness, the one failure direction that loses data.
func (f *Fabric) scanWarpSHATrailers() ([]fabriccore.ScannedTrailer, error) {
	scanned, err := f.records.TrailerScan([]string{fabriclayout.WarpSHATrailerKey, fabriclayout.SnapshotTrailerKey})
	if err != nil {
		return nil, fmt.Errorf("fabricengine: git log --format trailers in %s: %w", f.weftPath, err)
	}

	var trailers []fabriccore.ScannedTrailer
	for _, commit := range scanned {
		weftSHA, warpSHA, _, ok := fabriccore.WarpSHATrailerOfCommit(commit.SHA, commit.Values[0], commit.Values[1])
		if !ok {
			continue
		}
		trailers = append(trailers, fabriccore.ScannedTrailer{WeftSHA: weftSHA, WarpSHA: warpSHA})
	}
	return trailers, nil
}

// correspondenceEntries returns the pairs the weft branch's Warp-SHA trailers name, ordered by warp sequence.
// A trailer naming a warp commit that no longer exists is included.
func (f *Fabric) correspondenceEntries() ([]fabriccore.CorrespondenceEntry, error) {
	scanned, err := f.scanWarpSHATrailers()
	if err != nil {
		return nil, err
	}

	seqs := make(map[string]int, len(scanned))
	for _, trailer := range scanned {
		if _, counted := seqs[trailer.WarpSHA]; counted {
			continue
		}
		// A trailer naming a warp SHA that a history rewrite removed fails the count and gets an unknown position.
		if seq, err := f.warpSeq(trailer.WarpSHA); err == nil {
			seqs[trailer.WarpSHA] = seq
		}
	}
	return fabriccore.OrderedCorrespondence(scanned, seqs), nil
}

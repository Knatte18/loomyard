// index.go is the git-owning wrapper around the git-free correspondence index.
// It records and rebuilds entries, and scans the weft history for Warp-SHA trailers.

package fabricengine

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/state"
)

// corrIndexFileName is the filename of the correspondence index, which lives in the weft worktree's gitdir.
const corrIndexFileName = "fabric-corrindex.json"

// weftGitDir returns the weft's per-worktree gitdir, not the shared common dir,
// so the correspondence index is scoped to one warp<->weft pair.
func (f *Fabric) weftGitDir() (string, error) {
	dir, err := f.records.GitDir()
	if err != nil {
		return "", fmt.Errorf("fabricengine: resolve weft gitdir in %s: %w", f.weftPath, err)
	}
	return dir, nil
}

// corrIndexPath returns the path of the pair's correspondence index file.
func (f *Fabric) corrIndexPath() (string, error) {
	gitDir, err := f.weftGitDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(gitDir, corrIndexFileName), nil
}

// warpSeq returns warpSHA's first-parent commit count in the warp repo.
// The count is the ordering key of the index.
func (f *Fabric) warpSeq(warpSHA string) (int, error) {
	seq, err := f.code.CountCommits(gitrepo.CommitQuery{Tips: []string{warpSHA}, FirstParent: true})
	if err != nil {
		return 0, fmt.Errorf("fabricengine: count first-parent commits for warp SHA %s in %s: %w", warpSHA, f.warpPath, err)
	}
	return seq, nil
}

// RecordCorrespondence upserts an entry mapping warpSHA to weftSHA into the correspondence index.
// Call it for every weft commit that carries a Warp-SHA trailer, so the index stays current without a rebuild.
func (f *Fabric) RecordCorrespondence(warpSHA, weftSHA string) error {
	seq, err := f.warpSeq(warpSHA)
	if err != nil {
		return err
	}

	path, err := f.corrIndexPath()
	if err != nil {
		return err
	}
	ix, err := loadCorrIndex(path)
	if err != nil {
		return err
	}

	return ix.record(corrEntry{WarpSHA: warpSHA, WeftSHA: weftSHA, WarpSeq: seq})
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

// refreshCorrIndexAfterSwitch discards and rebuilds the pair's correspondence index after a coordinated branch switch.
// The index file survives a checkout,
// and its entries from the previous branch are no part of the current branch's trailer history.
func refreshCorrIndexAfterSwitch(reader *snapshotReader, worktreeRoot, weftWorktree string) error {
	f, err := newPaired(reader, worktreeRoot, weftWorktree)
	if err != nil {
		return err
	}
	path, err := f.corrIndexPath()
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("fabricengine: discard correspondence index %s: %w", path, err)
	}
	return f.RebuildIndex()
}

// RebuildIndex reconstructs the correspondence index from scratch by scanning the weft branch's Warp-SHA trailers.
// That history is the sole source of truth, and the on-disk index file is atomically replaced.
// A trailer naming a warp commit that no longer exists is still recorded.
func (f *Fabric) RebuildIndex() error {
	path, err := f.corrIndexPath()
	if err != nil {
		return err
	}

	scanned, err := f.scanWarpSHATrailers()
	if err != nil {
		return err
	}

	seqs := make(map[string]int, len(scanned))
	for _, trailer := range scanned {
		if _, counted := seqs[trailer.WarpSHA]; counted {
			continue
		}
		// A trailer naming a warp SHA that a history rewrite removed fails the count and is recorded with an unknown position.
		if seq, err := f.warpSeq(trailer.WarpSHA); err == nil {
			seqs[trailer.WarpSHA] = seq
		}
	}

	rebuilt := fabriccore.RebuiltCorrespondence(scanned, seqs)
	entries := make([]corrEntry, len(rebuilt))
	for i, e := range rebuilt {
		entries[i] = corrEntry(e)
	}

	// One atomic replace rather than a record per entry, so a concurrent reader never sees a partial index.
	return state.WriteJSON(path, path+".lock", entries)
}

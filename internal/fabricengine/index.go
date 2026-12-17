// index.go is the git-owning wrapper around the git-free correspondence index.
// It holds RecordCorrespondence, WeftSHAForWarpSHA and RebuildIndex, and the weft trailer scan behind them.

package fabricengine

import (
	"errors"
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

// ErrNoCorrespondence is returned when the correspondence index has no entry for a warp SHA.
var ErrNoCorrespondence = errors.New("fabricengine: no recorded warp<->weft correspondence")

// ErrStaleSHA is returned when a correspondence index entry names a weft SHA that no longer exists.
// It is returned even after the index is rebuilt once from the trailer history.
// It means weft's history was rewritten under the recorded correspondence.
// Recovery is left to the caller.
var ErrStaleSHA = errors.New("fabricengine: stale SHA in correspondence index")

// weftGitDir resolves the per-worktree gitdir of f.records, not the shared common dir,
// so the correspondence index is scoped to one warp<->weft pair.
func (f *Fabric) weftGitDir() (string, error) {
	dir, err := f.records.GitDir()
	if err != nil {
		return "", fmt.Errorf("fabricengine: resolve weft gitdir in %s: %w", f.weftPath, err)
	}
	return dir, nil
}

func (f *Fabric) corrIndexPath() (string, error) {
	gitDir, err := f.weftGitDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(gitDir, corrIndexFileName), nil
}

// warpSeq returns warpSHA's first-parent commit count in the warp repo.
// The count is the ordering key of the index's "nearest older" lookup.
func (f *Fabric) warpSeq(warpSHA string) (int, error) {
	seq, err := f.code.CountCommits(gitrepo.CommitQuery{Tips: []string{warpSHA}, FirstParent: true})
	if err != nil {
		return 0, fmt.Errorf("fabricengine: count first-parent commits for warp SHA %s in %s: %w", warpSHA, f.warpPath, err)
	}
	return seq, nil
}

// RecordCorrespondence upserts an entry mapping warpSHA to weftSHA into the correspondence index.
// Callers call it for every weft commit that carries a Warp-SHA trailer, so the index stays current without a rebuild.
func (f *Fabric) RecordCorrespondence(warpSHA, weftSHA string) error {
	seq, err := f.warpSeq(warpSHA)
	if err != nil {
		return err
	}

	path, err := f.corrIndexPath()
	if err != nil {
		return err
	}
	entry := corrEntry{WarpSHA: warpSHA, WeftSHA: weftSHA, WarpSeq: seq}
	if f.hostRecords {
		return f.recordHostCorrespondence(path, entry)
	}
	ix, err := loadCorrIndex(path)
	if err != nil {
		return err
	}

	return ix.record(entry)
}

// WeftSHAForWarpSHA returns the weft SHA recorded as corresponding to warpSHA.
// On an index miss it returns an error wrapping ErrNoCorrespondence.
// On a cache hit whose weft SHA no longer exists, it rebuilds the index once and retries,
// and an answer that still fails to resolve returns an error wrapping ErrStaleSHA.
func (f *Fabric) WeftSHAForWarpSHA(warpSHA string) (string, error) {
	path, err := f.corrIndexPath()
	if err != nil {
		return "", err
	}
	ix, err := loadCorrIndex(path)
	if err != nil {
		return "", err
	}

	entry, ok := ix.exact(warpSHA)
	if !ok {
		return "", fmt.Errorf("%w: warp SHA %s", ErrNoCorrespondence, warpSHA)
	}
	if f.records.SHAExists(entry.WeftSHA) {
		return entry.WeftSHA, nil
	}

	// The cache may simply be behind, such as a pre-push SHA that a rebase-recovered push later rewrote,
	// so the trailer history is rebuilt before the entry is declared stale.
	staleWeftSHA := entry.WeftSHA
	if err := f.RebuildIndex(); err != nil {
		return "", err
	}
	ix, err = loadCorrIndex(path)
	if err != nil {
		return "", err
	}
	if entry, ok = ix.exact(warpSHA); ok && f.records.SHAExists(entry.WeftSHA) {
		return entry.WeftSHA, nil
	}

	return "", fmt.Errorf("%w: warp SHA %s, weft SHA %s", ErrStaleSHA, warpSHA, staleWeftSHA)
}

// warpSHATrailerCommit pairs one weft commit's SHA with the Warp-SHA trailer value it carries.
// snapshotTags holds its Snapshot trailer values, and is nil when there are none.
type warpSHATrailerCommit struct {
	weftSHA      string
	warpSHA      string
	snapshotTags []string
}

// scanWarpSHATrailers scans the weft repo's current branch history for every commit carrying a Warp-SHA trailer.
// An unborn HEAD yields no commits, and commits without a Warp-SHA trailer are omitted.
//
// Commits come in topological order, not by date:
// a snapshot commit can arrive from another machine whose skewed clock stamps an older baseline with a newer date,
// and a date-ordered scan would then pick it and under-report staleness, the one failure direction that loses data.
func (f *Fabric) scanWarpSHATrailers() ([]warpSHATrailerCommit, error) {
	scanned, err := f.records.TrailerScan([]string{fabriclayout.WarpSHATrailerKey, fabriclayout.SnapshotTrailerKey})
	if err != nil {
		return nil, fmt.Errorf("fabricengine: git log --format trailers in %s: %w", f.weftPath, err)
	}

	var commits []warpSHATrailerCommit
	for _, commit := range scanned {
		weftSHA, warpSHA, snapshotTags, ok := fabriccore.WarpSHATrailerOfCommit(commit.SHA, commit.Values[0], commit.Values[1])
		if !ok {
			continue
		}
		commits = append(commits, warpSHATrailerCommit{weftSHA: weftSHA, warpSHA: warpSHA, snapshotTags: snapshotTags})
	}
	return commits, nil
}

// refreshCorrIndexAfterSwitch discards and rebuilds the pair's correspondence index after a coordinated branch switch.
// The index file survives a checkout, and entries recorded on the previous branch still pass the existence check.
// Lookups would then answer with weft SHAs that the current branch's trailer history never produces.
// The file is deleted before the rebuild, so a failed rebuild makes lookups report no correspondence.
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
// A trailer naming a warp commit that no longer exists is still recorded; staleness surfaces at lookup time.
func (f *Fabric) RebuildIndex() error {
	path, err := f.corrIndexPath()
	if err != nil {
		return err
	}

	commits, err := f.scanWarpSHATrailers()
	if err != nil {
		return err
	}

	scanned := make([]fabriccore.ScannedTrailer, len(commits))
	seqs := make(map[string]int, len(commits))
	for i, c := range commits {
		scanned[i] = fabriccore.ScannedTrailer{WeftSHA: c.weftSHA, WarpSHA: c.warpSHA}
		if _, counted := seqs[c.warpSHA]; counted {
			continue
		}
		// A trailer naming a warp SHA that a history rewrite removed fails the count and is recorded with an unknown position.
		if seq, err := f.warpSeq(c.warpSHA); err == nil {
			seqs[c.warpSHA] = seq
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

// mergestate.go holds the on-disk per-pair merge-state record.
// It also holds the probes for git-level merge state fabric did not start,
// and the hub-wide scan for a record that names a branch as its merge source.

package fabricengine

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/weftname"
)

// mergeStateFileName is the merge-state record's fixed filename inside the weft worktree's gitdir.
const mergeStateFileName = "fabric-merge.json"

// weftGitDir returns the weft's per-worktree gitdir, not the shared common dir,
// so a file in it belongs to one warp<->weft pair.
func (f *Fabric) weftGitDir() (string, error) {
	dir, err := f.records.GitDir()
	if err != nil {
		return "", fmt.Errorf("fabricengine: resolve weft gitdir in %s: %w", f.weftPath, err)
	}
	return dir, nil
}

// mergeOutcomeString returns the string form of outcome, or an empty string for a value outside the known outcomes.
func mergeOutcomeString(outcome gitrepo.MergeOutcome) string {
	switch outcome {
	case gitrepo.MergeStaged:
		return fabriccore.MergeOutcomeStaged
	case gitrepo.MergeConflicted:
		return fabriccore.MergeOutcomeConflicted
	case gitrepo.MergeFastForwarded:
		return fabriccore.MergeOutcomeFastForwarded
	case gitrepo.MergeAlreadyUpToDate:
		return fabriccore.MergeOutcomeAlreadyUpToDate
	default:
		return ""
	}
}

// mergeStatePath returns the path of the pair's merge-state record, whether or not the record exists.
func (f *Fabric) mergeStatePath() (string, error) {
	gitDir, err := f.weftGitDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(gitDir, mergeStateFileName), nil
}

// loadMergeState reads the merge-state record, returning (nil, nil) when none exists.
// A corrupt file is a hard error, never adopted as "no merge in progress", which would mask a real recovery need.
// Write the record only as a locked, atomic replace, never with a raw os.WriteFile:
// other processes read it without a shared lock, and would see a torn or empty file as corrupt.
func (f *Fabric) loadMergeState() (*fabriccore.MergeRecord, error) {
	path, err := f.mergeStatePath()
	if err != nil {
		return nil, err
	}

	st, found, err := state.ReadJSON[fabriccore.MergeRecord](path, path+".lock")
	if err != nil {
		return nil, fmt.Errorf("fabricengine: read merge state %s: %w", path, err)
	}
	if !found {
		return nil, nil
	}
	return &st, nil
}

// saveMergeState writes st as the pair's merge-state record, replacing any earlier one.
func (f *Fabric) saveMergeState(st *fabriccore.MergeRecord) error {
	path, err := f.mergeStatePath()
	if err != nil {
		return err
	}
	if err := state.WriteJSON(path, path+".lock", *st); err != nil {
		return fmt.Errorf("fabricengine: write merge state %s: %w", path, err)
	}
	return nil
}

// deleteMergeState removes the merge-state record, tolerating its absence.
func (f *Fabric) deleteMergeState() error {
	path, err := f.mergeStatePath()
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("fabricengine: delete merge state %s: %w", path, err)
	}
	return nil
}

// mergeRecordExists reports whether the pair has a merge-state record.
func (f *Fabric) mergeRecordExists() (bool, error) {
	st, err := f.loadMergeState()
	if err != nil {
		return false, err
	}
	return st != nil, nil
}

// mergeBlocksMutation reports whether a fabric merge-state record exists for the pair at warpPath and weftPath.
// A pair that cannot be opened, or whose weft gitdir cannot be resolved, reports false rather than blocking:
// no recorded merge can exist without them, and refusing would make a half-broken pair impossible to finish tearing down.
func mergeBlocksMutation(reader *snapshotReader, warpPath, weftPath string) (bool, error) {
	f, err := newPaired(reader, warpPath, weftPath)
	if err != nil {
		return false, nil
	}
	if _, gitDirErr := f.weftGitDir(); gitDirErr != nil {
		return false, nil
	}
	return f.mergeRecordExists()
}

// mergeSourceHolder returns the name of a pair in the hub whose merge record names warpBranch as its source,
// and an empty name when there is none.
// Tearing down the pair on warpBranch would delete the branch that merge takes its commits from.
// Never read a record without its lock, since a raw read could observe it mid-write.
// A hub whose weft repo root cannot be resolved reports none rather than blocking,
// so a broken hub can still be torn down.
func mergeSourceHolder(l *lymcwd.Location, warpBranch string) (string, error) {
	weftRepoRoot, err := RecordsRepoRoot(l)
	if err != nil {
		return "", nil
	}

	primeRecord := filepath.Join(weftRepoRoot, ".git", mergeStateFileName)
	linkedRecords, err := filepath.Glob(filepath.Join(weftRepoRoot, ".git", "worktrees", "*", mergeStateFileName))
	if err != nil {
		return "", fmt.Errorf("fabricengine: scan merge records under %s: %w", weftRepoRoot, err)
	}

	for _, path := range append([]string{primeRecord}, linkedRecords...) {
		st, found, err := state.ReadJSON[fabriccore.MergeRecord](path, path+".lock")
		if err != nil {
			return "", fmt.Errorf("fabricengine: read merge state %s: %w", path, err)
		}
		if !found || st.Source != warpBranch {
			continue
		}
		weftWorktree := weftRepoRoot
		if path != primeRecord {
			registration := filepath.Dir(path)
			if weftWorktree, err = registeredWorktree(registration); err != nil {
				// The merge blocks the teardown even when its registration is broken, and git names one after its worktree.
				weftWorktree = registration
			}
		}
		return strings.TrimSuffix(filepath.Base(weftWorktree), weftname.Suffix), nil
	}
	return "", nil
}

// readForeignProbes returns each side's git-level merge state: whether MERGE_HEAD is present, and the conflicted files.
// The weft probes stay although the weft takes no part in a merge: they are the one weft-side guard.
func (f *Fabric) readForeignProbes() (fabriccore.ForeignProbes, error) {
	var r fabriccore.ForeignProbes
	var err error
	if r.CodeMergeHead, err = f.code.MergeHeadPresent(); err != nil {
		return fabriccore.ForeignProbes{}, fmt.Errorf("fabricengine: check merge head: %w", err)
	}
	if r.CodeConflicted, err = f.code.ConflictedFiles(); err != nil {
		return fabriccore.ForeignProbes{}, fmt.Errorf("fabricengine: check conflicted files: %w", err)
	}
	if r.RecordsMergeHead, err = f.records.MergeHeadPresent(); err != nil {
		return fabriccore.ForeignProbes{}, fmt.Errorf("fabricengine: check merge head: %w", err)
	}
	if r.RecordsConflicted, err = f.records.ConflictedFiles(); err != nil {
		return fabriccore.ForeignProbes{}, fmt.Errorf("fabricengine: check conflicted files: %w", err)
	}
	return r, nil
}

// MergeBlocked reports whether a fabric merge record exists.
// It also reports true when git-level merge state that fabric did not start sits on either side.
func (f *Fabric) MergeBlocked() (bool, error) {
	recordExists, err := f.mergeRecordExists()
	if err != nil {
		return false, err
	}
	if recordExists {
		return true, nil
	}
	probes, err := f.readForeignProbes()
	if err != nil {
		return false, err
	}
	return probes.Present(), nil
}

// mergestate.go holds the on-disk per-pair merge-state record.
// It also holds the probes for git-level merge state fabric did not start, and the hub-wide scan Remove consults.

package fabricengine

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/state"
)

// mergeStateFileName is the merge-state record's fixed filename inside the weft worktree's gitdir.
// The record never lives in the working tree.
const mergeStateFileName = "fabric-merge.json"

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

func (f *Fabric) mergeStatePath() (string, error) {
	gitDir, err := f.weftGitDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(gitDir, mergeStateFileName), nil
}

// loadMergeState reads the merge-state record, returning (nil, nil) when none exists.
// A corrupt file is a hard error, never adopted as "no merge in progress", which would mask a real recovery need.
// Reads and writes go through internal/state's locked, atomic-replace helpers rather than a raw os.WriteFile.
// Sibling verbs' guards read this record from other processes without a shared lock.
// They would see a torn or empty file as corrupt.
func (f *Fabric) loadMergeState() (*fabriccore.MergeRecord, error) {
	path, err := f.mergeStatePath()
	if err != nil {
		return nil, err
	}

	var st fabriccore.MergeRecord
	var found bool
	if f.hostRecords {
		st, found, err = readTentJSON[fabriccore.MergeRecord](filepath.Dir(path), mergeStateFileName)
	} else {
		st, found, err = state.ReadJSON[fabriccore.MergeRecord](path, path+".lock")
	}
	if err != nil {
		return nil, fmt.Errorf("fabricengine: read merge state %s: %w", path, err)
	}
	if !found {
		return nil, nil
	}
	return &st, nil
}

func (f *Fabric) saveMergeState(st *fabriccore.MergeRecord) error {
	path, err := f.mergeStatePath()
	if err != nil {
		return err
	}
	if f.hostRecords {
		err = writeTentJSON(filepath.Dir(path), mergeStateFileName, *st)
	} else {
		err = state.WriteJSON(path, path+".lock", *st)
	}
	if err != nil {
		return fmt.Errorf("fabricengine: write merge state %s: %w", path, err)
	}
	return nil
}

// deleteMergeState removes the merge-state record, tolerating its absence.
// internal/state has no delete primitive, so this call uses os.Remove directly.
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

func (f *Fabric) mergeRecordExists() (bool, error) {
	st, err := f.loadMergeState()
	if err != nil {
		return false, err
	}
	return st != nil, nil
}

// mergeBlocksMutation reports whether a fabric merge-state record exists for the pair at warpPath and weftPath.
// It builds the pair's state probe from the explicit paths, since topology verbs never open a Fabric handle.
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

// mergeSourceInFlight reports whether a merge record anywhere in the hub names warpBranch as its source.
// Tearing that pair down would delete the weft branch the merge resolves against.
// Records are globbed in the prime pair's .git and in every linked pair's .git/worktrees/<name>/.
// Each is read through internal/state's locked reader, since a raw read could observe a record mid-write.
// A hub whose weft repo root cannot be resolved reports false rather than blocking,
// so a broken hub can still be torn down.
func mergeSourceInFlight(l *lymcwd.Location, warpBranch string) (bool, error) {
	weftRepoRoot, err := RecordsRepoRoot(l)
	if err != nil {
		return false, nil
	}

	primeRecord := filepath.Join(weftRepoRoot, ".git", mergeStateFileName)
	linkedRecords, err := filepath.Glob(filepath.Join(weftRepoRoot, ".git", "worktrees", "*", mergeStateFileName))
	if err != nil {
		return false, fmt.Errorf("fabricengine: scan merge records under %s: %w", weftRepoRoot, err)
	}

	for _, path := range append([]string{primeRecord}, linkedRecords...) {
		st, found, err := state.ReadJSON[fabriccore.MergeRecord](path, path+".lock")
		if err != nil {
			return false, fmt.Errorf("fabricengine: read merge state %s: %w", path, err)
		}
		if found && st.Source == warpBranch {
			return true, nil
		}
	}
	return false, nil
}

// readForeignProbes runs the four git-level merge-state probes: MERGE_HEAD and conflicted files on each side.
// It evaluates all four unconditionally rather than short-circuiting on the first true result.
// The weft probes stay although the weft takes no part in a merge: they are the one weft-side guard.
func (f *Fabric) readForeignProbes() (fabriccore.ForeignProbes, error) {
	var r fabriccore.ForeignProbes
	var err error
	if f.host != nil {
		var heads []string
		heads, err = f.hostMergeHeads()
		r.CodeMergeHead = len(heads) > 0
	} else {
		r.CodeMergeHead, err = f.code.MergeHeadPresent()
	}
	if err != nil {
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
